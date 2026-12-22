package worker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/internal/mongotest"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/reconcile"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer Р: two or more replicas — real goroutines, each with its own worker,
// its own handle on the binding store and its own pass — over one binding
// store, one fake WEEEK server, one native board and one controlled clock. The
// store is memory (the replicas share one instance), a file (each replica has
// its own instance over one file, so the cross-process lock is what elects) or
// Mongo (gated on ITERION_TEST_MONGO_URI; the mongo-conformance job runs it).
// The claim "at most one pass per interval" is read from the journal of the
// fake server: the requests for the first page of the task list.
//
// Scenarios of the architecture spec, "Сценарии проверки НФТ-3" (1–5, the
// sixth is the contract suite of pkg/weeek/binding) and "Сценарии проверки
// НФТ-5" (1–3), over the three stores.

const (
	teamOne  = "team-1"
	teamA    = "team-a"
	teamB    = "team-b"
	projID   = int64(10)
	boardA   = int64(20) // the first board of the project
	boardB   = int64(21) // the second board of the project
	interval = 60 * time.Second
)

// storePair gives two handles on one binding store: what two replicas hold.
type storePair func(t *testing.T, clock *fakeClock) (c context.Context, a, b binding.Store)

func memoryPair(t *testing.T, clock *fakeClock) (context.Context, binding.Store, binding.Store) {
	s := binding.NewMemoryStore(binding.WithClock(clock.Now))
	return ctx, s, s
}

func filePair(t *testing.T, clock *fakeClock) (context.Context, binding.Store, binding.Store) {
	path := binding.FilePath(t.TempDir())
	open := func() binding.Store {
		return binding.NewFileStore(path, binding.WithClock(clock.Now), binding.WithLockWait(30*time.Second))
	}
	return ctx, open(), open()
}

func mongoPair(t *testing.T, clock *fakeClock) (context.Context, binding.Store, binding.Store) {
	t.Helper()
	uri := os.Getenv("ITERION_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("ITERION_TEST_MONGO_URI not set; skipping the Mongo run of the two-replica suite")
	}
	c, cancel := mongotest.Ctx(t)
	t.Cleanup(cancel)
	cl, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatalf("mongo connect: %v", err)
	}
	nonce := make([]byte, 6)
	_, _ = rand.Read(nonce)
	db := cl.Database("iterion_weeek_worker_" + hex.EncodeToString(nonce))
	t.Cleanup(func() {
		drop, dropCancel := mongotest.TeardownCtx()
		defer dropCancel()
		_ = db.Drop(drop)
		_ = cl.Disconnect(drop)
	})
	a := binding.NewMongoStore(db, binding.WithClock(clock.Now))
	if err := a.EnsureSchema(c); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}
	return c, a, binding.NewMongoStore(db, binding.WithClock(clock.Now))
}

// world is everything the replicas share.
type world struct {
	t     *testing.T
	ctx   context.Context
	a, b  binding.Store
	clock *fakeClock
	weeek *weeektest.World
	srv   *weeektest.Server
	tok   string

	secretStore *secrets.MemoryGenericSecretStore
	sealer      secrets.Sealer
	board       *native.Store
	logs        *capture

	// steps and budget are what a test puts into the pass (the steps P4…P8 are
	// empty in production code at this stage; a deadline needs a short budget).
	steps  reconcile.Steps
	budget time.Duration
}

func newWorld(t *testing.T, pair storePair) *world {
	t.Helper()
	clock := newClock()
	c, a, b := pair(t, clock)

	w := weeektest.NewWorld()
	tok := weeektest.RandomToken(t)
	w.AcceptToken(tok, "token")
	w.AddProject(weeektest.ProjectSpec{ID: projID, Name: "Project"})
	for _, bd := range []struct {
		id         int64
		todo, done int64
		task       int64
	}{{boardA, 100, 101, 5001}, {boardB, 110, 111, 6001}} {
		w.AddBoard(weeektest.BoardSpec{ID: bd.id, ProjectID: projID, Name: "Board"})
		w.AddColumn(weeektest.ColumnSpec{ID: bd.todo, BoardID: bd.id, Name: "Todo"})
		w.AddColumn(weeektest.ColumnSpec{ID: bd.done, BoardID: bd.id, Name: "Finished"})
		w.AddTask(weeektest.TaskSpec{ID: bd.task, Title: "Task", Places: []weeektest.Place{{Board: bd.id, Column: bd.todo}}})
	}
	srv := weeektest.NewServer(t, w)
	// Guard О10 over every test of the pass.
	weeektest.Watch(t, w, 1, tok)

	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sealer, err := secrets.NewAESGCMSealer(key)
	if err != nil {
		t.Fatalf("sealer: %v", err)
	}
	board, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("native store: %v", err)
	}
	for _, title := range []string{"own card one", "own card two"} {
		if _, err := board.Create(native.Issue{Title: title, State: "ready"}); err != nil {
			t.Fatalf("create card: %v", err)
		}
	}
	return &world{
		t: t, ctx: c, a: a, b: b, clock: clock, weeek: w, srv: srv, tok: tok,
		secretStore: secrets.NewMemoryGenericSecretStore(), sealer: sealer, board: board, logs: &capture{},
	}
}

// createBinding creates and enables a binding of a team over the project, with
// the team's token saved: the open tasks of "Todo" and "Finished" are imported
// into inbox, and the two columns carry backlog and done.
func (wd *world) createBinding(key string) {
	wd.t.Helper()
	off := false
	if _, err := wd.a.Create(wd.ctx, key, binding.Settings{
		ProjectID: projID,
		ImportRules: []binding.ImportRule{
			{State: "inbox", ColumnName: "Todo"},
			{State: "inbox", ColumnName: "Finished"},
		},
		AssigneeFilter: &off,
		StatusMap: []binding.StatusRow{
			{State: "backlog", ColumnName: "Todo"},
			{State: "done", ColumnName: "Finished"},
		},
		IntervalSeconds: int(interval / time.Second),
	}); err != nil {
		wd.t.Fatalf("create binding %s: %v", key, err)
	}
	if _, err := wd.a.Enable(wd.ctx, key); err != nil {
		wd.t.Fatalf("enable binding %s: %v", key, err)
	}
	m, err := token.New(wd.secretStore, wd.sealer, key)
	if err != nil {
		wd.t.Fatalf("token manager: %v", err)
	}
	if err := m.Save(wd.ctx, token.SaveInput{Value: wd.tok, APIHost: wd.srv.Host()}); err != nil {
		wd.t.Fatalf("save token of %s: %v", key, err)
	}
}

func (wd *world) record(key string) binding.Binding {
	wd.t.Helper()
	b, err := wd.a.Get(wd.ctx, key)
	if err != nil {
		wd.t.Fatalf("get %s: %v", key, err)
	}
	return b
}

// firstPages counts the requests for the first page of the task list of a
// board in the journal of the fake server: one per pass that got that far.
func (wd *world) firstPages(board int64) int {
	n := 0
	for _, e := range wd.weeek.Log() {
		if e.Path == "/tm/tasks" && e.Query.Get("offset") == "0" && e.Query.Get("boardId") == itoa(board) {
			n++
		}
	}
	return n
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// cards is the native board as a text, to prove a scenario left it alone.
func (wd *world) cards() string {
	wd.t.Helper()
	list, err := wd.board.List(native.ListFilter{})
	if err != nil {
		wd.t.Fatalf("list cards: %v", err)
	}
	raw, _ := json.Marshal(list)
	return string(raw)
}

// replica is one process: a worker over its own handle on the store, with a
// runner that builds the real pass.
type replica struct {
	name   string
	worker *Worker
	runner *passRunner
}

// passRunner builds a real reconcile.Reconciler per pass over the stores of
// the team (what pkg/weeek does) and counts its passes.
type passRunner struct {
	wd    *world
	store binding.Store
	runs  atomic.Int64
	built atomic.Int64
}

func (r *passRunner) Run(c context.Context, claimed binding.Binding) {
	r.runs.Add(1)
	m, err := token.New(r.wd.secretStore, r.wd.sealer, claimed.TeamID)
	if err != nil {
		r.wd.t.Errorf("token manager: %v", err)
		return
	}
	rec, err := reconcile.New(reconcile.Deps{
		Store: r.store, Native: r.wd.board, Tokens: m,
		NewClient: func(op token.Opener) client.ProjectAPI {
			r.built.Add(1)
			return client.New(op, client.Options{
				Env:     func(k string) string { return map[string]string{client.EnvAPIURL: r.wd.srv.URL()}[k] },
				Now:     r.wd.clock.Now,
				Version: "vtest",
			})
		},
		Log: r.wd.logs.logger(), Now: r.wd.clock.Now,
		Env:   func(string) string { return "" },
		Steps: r.wd.steps, Budget: r.wd.budget,
	})
	if err != nil {
		r.wd.t.Errorf("reconcile.New: %v", err)
		return
	}
	rec.Run(c, claimed)
}

func (wd *world) replica(name string, st binding.Store) *replica {
	wd.t.Helper()
	r := &passRunner{wd: wd, store: st}
	w, err := New(Config{Store: st, Runner: r, ReplicaID: name, Log: wd.logs.logger(), Now: wd.clock.Now})
	if err != nil {
		wd.t.Fatalf("worker %s: %v", name, err)
	}
	return &replica{name: name, worker: w, runner: r}
}

// tickAll runs a tick of every replica at the same moment, each in its own
// goroutine released by one gate, and returns the passes each started.
func tickAll(c context.Context, reps ...*replica) []int {
	gate := make(chan struct{})
	started := make([]int, len(reps))
	var wg sync.WaitGroup
	for i, r := range reps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			started[i] = r.worker.Tick(c)
		}()
	}
	close(gate)
	wg.Wait()
	return started
}

func sum(ns []int) int {
	t := 0
	for _, n := range ns {
		t += n
	}
	return t
}

func totalRuns(reps ...*replica) int64 {
	var n int64
	for _, r := range reps {
		n += r.runner.runs.Load()
	}
	return n
}

// waitFor fails the test when ch does not fire: a scenario that blocks a pass
// on purpose must not hang the run when the pass never gets there.
func waitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(60 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func runReplicaSuite(t *testing.T, pair storePair) {
	t.Run("two replicas, one binding, ten intervals: one pass per interval", func(t *testing.T) { scenarioTenIntervals(t, pair) })
	t.Run("six workers on one tick: one claim wins and the watermark moves once", func(t *testing.T) { scenarioOneTickManyWorkers(t, pair) })
	t.Run("a pass longer than the interval: the second replica waits for the lease", func(t *testing.T) { scenarioPassLongerThanInterval(t, pair) })
	t.Run("a replica stopped mid-pass without releasing: the binding is free after the lease", func(t *testing.T) { scenarioReplicaDies(t, pair) })
	t.Run("429 with a wait hint: no replica takes the binding earlier", func(t *testing.T) { scenarioRateLimitHint(t, pair) })
	t.Run("503 without a hint: the pause grows 1, 2, 4, 8, 16, 30 intervals", func(t *testing.T) { scenarioGrowingPause(t, pair) })
	t.Run("one binding fails, the neighbour passes in the same tick", func(t *testing.T) { scenarioNeighbourPasses(t, pair) })
}

func TestReplicas_Memory(t *testing.T) { runReplicaSuite(t, memoryPair) }

// Two replicas in one process over one file: each has its own handle, so the
// claim between them is the compare-and-set under the lock of the file, the
// way two processes over one directory elect (scenario 5).
func TestReplicas_File(t *testing.T) { runReplicaSuite(t, filePair) }

func TestReplicas_Mongo(t *testing.T) { runReplicaSuite(t, mongoPair) }

// Scenario 1 (НФТ-3.2): ten intervals give ten passes, by the journal of the
// fake server, and never a second pass inside an interval.
func scenarioTenIntervals(t *testing.T, pair storePair) {
	wd := newWorld(t, pair)
	wd.createBinding(teamOne)
	ra, rb := wd.replica("replica-a", wd.a), wd.replica("replica-b", wd.b)

	for k := 1; k <= 10; k++ {
		start := wd.clock.Now()
		if got := sum(tickAll(wd.ctx, ra, rb)); got != 1 {
			t.Fatalf("interval %d: %d passes started at the start of the interval, want exactly 1", k, got)
		}
		if n := wd.firstPages(boardA); n != k {
			t.Fatalf("interval %d: the journal of WEEEK holds %d first pages, want %d", k, n, k)
		}
		rec := wd.record(teamOne)
		if rec.SyncLeaseOwner != "" {
			t.Fatalf("interval %d: the lease is still held by %q after the pass", k, rec.SyncLeaseOwner)
		}
		if !rec.LastSyncedAt.Equal(binding.Norm(start)) {
			t.Fatalf("interval %d: the watermark is %v, the claim was at %v", k, rec.LastSyncedAt, start)
		}
		// Inside the interval, tick after tick, from both replicas: nothing.
		for i := 0; i < 5; i++ {
			wd.clock.Advance(10 * time.Second)
			if got := sum(tickAll(wd.ctx, ra, rb)); got != 0 {
				t.Fatalf("interval %d: a pass started %ds into the interval", k, (i+1)*10)
			}
		}
		wd.clock.Set(start.Add(interval))
	}
	if n := wd.firstPages(boardA); n != 10 {
		t.Fatalf("ten intervals gave %d first pages, want 10", n)
	}
	if got := totalRuns(ra, rb); got != 10 {
		t.Fatalf("ten intervals gave %d passes, want 10", got)
	}
}

// Scenario 2: N workers on one tick, one claim wins.
func scenarioOneTickManyWorkers(t *testing.T, pair storePair) {
	wd := newWorld(t, pair)
	wd.createBinding(teamOne)
	var reps []*replica
	for i, name := range []string{"r1", "r2", "r3", "r4", "r5", "r6"} {
		st := wd.a
		if i%2 == 1 {
			st = wd.b
		}
		reps = append(reps, wd.replica(name, st))
	}
	at := wd.clock.Now()
	if got := sum(tickAll(wd.ctx, reps...)); got != 1 {
		t.Fatalf("%d claims won on one tick, want 1", got)
	}
	if got := totalRuns(reps...); got != 1 {
		t.Fatalf("%d passes ran, want 1", got)
	}
	if rec := wd.record(teamOne); !rec.LastSyncedAt.Equal(binding.Norm(at)) {
		t.Fatalf("the watermark is %v, want the one claim at %v", rec.LastSyncedAt, at)
	}
	// The same instant again: the watermark is now, so nothing is due.
	if got := sum(tickAll(wd.ctx, reps...)); got != 0 {
		t.Fatalf("%d passes on a second tick of the same instant", got)
	}
}

// Scenario 3: the pass outlives the interval. The binding is overdue by its
// watermark while the pass runs, but the live lease refuses the claim without
// moving the watermark; after the release the next claim goes through.
func scenarioPassLongerThanInterval(t *testing.T, pair storePair) {
	wd := newWorld(t, pair)
	wd.createBinding(teamOne)
	ra, rb := wd.replica("replica-a", wd.a), wd.replica("replica-b", wd.b)

	started, release := make(chan struct{}), make(chan struct{})
	wd.weeek.AddRule(weeektest.Rule{Method: "GET", Path: "/tm/tasks", Nth: 1, Before: func(*weeektest.World) {
		close(started)
		<-release
	}})
	claimAt := wd.clock.Now()
	done := make(chan int, 1)
	go func() { done <- ra.worker.Tick(wd.ctx) }()
	waitFor(t, started, "the first pass to reach the task list")

	wd.clock.Advance(90 * time.Second) // longer than the 60 s interval
	if got := sum(tickAll(wd.ctx, rb)); got != 0 {
		t.Fatalf("the second replica started a pass while the first still held the lease")
	}
	rec := wd.record(teamOne)
	if !rec.LastSyncedAt.Equal(binding.Norm(claimAt)) {
		t.Fatalf("a refused claim moved the watermark to %v, want it at %v", rec.LastSyncedAt, claimAt)
	}
	if !strings.HasPrefix(rec.SyncLeaseOwner, "replica-a/") || !rec.SyncLeaseUntil.Equal(binding.Norm(claimAt.Add(binding.LeaseTTL))) {
		t.Fatalf("lease owner %q until %v, want replica-a until %v", rec.SyncLeaseOwner, rec.SyncLeaseUntil, claimAt.Add(binding.LeaseTTL))
	}

	close(release)
	if n := <-done; n != 1 {
		t.Fatalf("the first tick started %d passes", n)
	}
	if rec := wd.record(teamOne); rec.SyncLeaseOwner != "" {
		t.Fatalf("the lease was not released at the end of the pass: %q", rec.SyncLeaseOwner)
	}
	// Overdue since claim+interval, free since the release: the next claim goes.
	if got := sum(tickAll(wd.ctx, rb)); got != 1 {
		t.Fatalf("after the release the second replica started %d passes, want 1", got)
	}
	if n := wd.firstPages(boardA); n != 2 {
		t.Fatalf("%d first pages, want 2 (one per pass)", n)
	}
}

// crashStore is the handle of a replica that dies: the release of the lease
// never reaches the store.
type crashStore struct {
	binding.Store
	released atomic.Int64
}

func (c *crashStore) Release(context.Context, string, string) error {
	c.released.Add(1)
	return nil
}

// Scenario 4: a replica is stopped in the middle of a pass and does not
// release. Nobody takes the binding until the lease (5 minutes) is over; then
// one replica does; the cards are not duplicated or touched.
func scenarioReplicaDies(t *testing.T, pair storePair) {
	wd := newWorld(t, pair)
	wd.createBinding(teamOne)
	crash := &crashStore{Store: wd.a}
	ra, rb := wd.replica("replica-a", crash), wd.replica("replica-b", wd.b)
	before := wd.cards()

	started := make(chan struct{})
	wd.weeek.AddRule(weeektest.Rule{Method: "GET", Path: "/tm/tasks", Nth: 1, Action: weeektest.Hang(), Before: func(*weeektest.World) { close(started) }})
	actx, stop := context.WithCancel(wd.ctx)
	defer stop()
	claimAt := wd.clock.Now()
	done := make(chan int, 1)
	go func() { done <- ra.worker.Tick(actx) }()
	waitFor(t, started, "the first pass to reach the task list")
	stop() // the replica is stopped: its pass is cut, and its release goes nowhere
	if n := <-done; n != 1 {
		t.Fatalf("the stopped replica started %d passes", n)
	}
	if crash.released.Load() != 1 {
		t.Fatalf("the worker tried the release %d times, want 1: the release is made at any end", crash.released.Load())
	}
	rec := wd.record(teamOne)
	if !strings.HasPrefix(rec.SyncLeaseOwner, "replica-a/") || rec.LastPass != nil {
		t.Fatalf("owner %q last_pass %+v: the cut pass must leave the lease and no result", rec.SyncLeaseOwner, rec.LastPass)
	}

	// One second short of the lease: nobody takes the binding.
	wd.clock.Set(claimAt.Add(binding.LeaseTTL - time.Second))
	if got := sum(tickAll(wd.ctx, rb)); got != 0 {
		t.Fatalf("the binding was taken before its lease was over")
	}
	if rec := wd.record(teamOne); !rec.LastSyncedAt.Equal(binding.Norm(claimAt)) {
		t.Fatalf("a refused claim moved the watermark to %v", rec.LastSyncedAt)
	}

	// Past the lease: one replica takes it and the pass completes.
	wd.clock.Set(claimAt.Add(binding.LeaseTTL + time.Second))
	if got := sum(tickAll(wd.ctx, rb)); got != 1 {
		t.Fatalf("after the lease %d passes started, want 1", got)
	}
	rec = wd.record(teamOne)
	if rec.LastPass == nil || rec.LastPass.Outcome != binding.OutcomeOK || rec.SyncLeaseOwner != "" {
		t.Fatalf("the pass after the lease: last_pass %+v owner %q", rec.LastPass, rec.SyncLeaseOwner)
	}
	if after := wd.cards(); after != before {
		t.Fatalf("the native board changed:\n before %s\n after  %s", before, after)
	}
}

// Scenario 1 of НФТ-5: a 429 with a wait hint. `retry_not_before` is not
// earlier than the hint, and none of the two replicas takes the binding
// before it.
func scenarioRateLimitHint(t *testing.T, pair storePair) {
	wd := newWorld(t, pair)
	wd.createBinding(teamOne)
	ra, rb := wd.replica("replica-a", wd.a), wd.replica("replica-b", wd.b)
	wd.weeek.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 1, Action: weeektest.Respond(429, ``, "Retry-After", "600")})

	hintAt := wd.clock.Now().Add(600 * time.Second)
	if got := sum(tickAll(wd.ctx, ra, rb)); got != 1 {
		t.Fatalf("%d passes on the first tick, want 1", got)
	}
	rec := wd.record(teamOne)
	if rec.LastError == nil || rec.LastError.Class != "rate_limited" || rec.FailureStreak != 1 {
		t.Fatalf("last_error %+v streak %d", rec.LastError, rec.FailureStreak)
	}
	if rec.RetryNotBefore.Before(binding.Norm(hintAt)) {
		t.Fatalf("retry_not_before %v is earlier than the hint %v", rec.RetryNotBefore, hintAt)
	}

	wd.clock.Set(hintAt.Add(-time.Second))
	if got := sum(tickAll(wd.ctx, ra, rb)); got != 0 {
		t.Fatalf("a replica took the binding a second before the hint")
	}
	wd.clock.Set(hintAt)
	if got := sum(tickAll(wd.ctx, ra, rb)); got != 1 {
		t.Fatalf("%d passes at the hint, want 1", got)
	}
	if got := totalRuns(ra, rb); got != 2 {
		t.Fatalf("%d passes in all, want 2", got)
	}
	if rec := wd.record(teamOne); rec.FailureStreak != 0 || rec.LastPass.Outcome != binding.OutcomeOK {
		t.Fatalf("the pass after the pause: streak %d last_pass %+v", rec.FailureStreak, rec.LastPass)
	}
}

// Scenario 2 of НФТ-5: a 503 without a hint. The terms of the next pass grow
// 1, 2, 4, 8, 16, 30 intervals (the ceiling is 30 minutes) from the claim, and
// two replicas ticking at every boundary never take the binding a second
// early.
func scenarioGrowingPause(t *testing.T, pair storePair) {
	wd := newWorld(t, pair)
	wd.createBinding(teamOne)
	ra, rb := wd.replica("replica-a", wd.a), wd.replica("replica-b", wd.b)
	wd.weeek.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(503, ``)})

	want := []time.Duration{60, 120, 240, 480, 960, 1800, 1800} // seconds
	for n := 1; n <= len(want); n++ {
		if got := sum(tickAll(wd.ctx, ra, rb)); got != 1 {
			t.Fatalf("pass %d: %d passes started, want 1", n, got)
		}
		rec := wd.record(teamOne)
		if rec.FailureStreak != n || rec.LastError == nil || rec.LastError.Class != "weeek_unavailable" {
			t.Fatalf("pass %d: streak %d last_error %+v", n, rec.FailureStreak, rec.LastError)
		}
		dueAt := rec.LastSyncedAt.Add(interval)
		if rec.RetryNotBefore.After(dueAt) {
			dueAt = rec.RetryNotBefore
		}
		if got, w := dueAt.Sub(rec.LastSyncedAt), want[n-1]*time.Second; got != w {
			t.Fatalf("pass %d: the next pass is due %v after the claim, want %v", n, got, w)
		}
		wd.clock.Set(dueAt.Add(-time.Second))
		if got := sum(tickAll(wd.ctx, ra, rb)); got != 0 {
			t.Fatalf("pass %d: the binding was taken a second before its term", n)
		}
		wd.clock.Set(dueAt)
	}
}

// Scenario 3 of НФТ-5 (ФТ-14.2): two bindings, WEEEK answers 503 to one of
// them and well to the other. The failing one pauses, the neighbour passes in
// the same tick, and the native board stays usable. Both bindings are on one
// project, so the failure is told apart by the token of the binding: a pass
// reads every board of its project.
func scenarioNeighbourPasses(t *testing.T, pair storePair) {
	wd := newWorld(t, pair)
	wd.createBinding(teamA)
	wd.createBinding(teamB)
	other := weeektest.RandomToken(t)
	wd.weeek.AcceptToken(other, "token-b")
	m, err := token.New(wd.secretStore, wd.sealer, teamB)
	if err != nil {
		t.Fatalf("token manager: %v", err)
	}
	if err := m.Save(wd.ctx, token.SaveInput{Value: other, APIHost: wd.srv.Host()}); err != nil {
		t.Fatalf("save the token of %s: %v", teamB, err)
	}
	ra := wd.replica("replica-a", wd.a)
	wd.weeek.AddRule(weeektest.Rule{Path: "/tm/boards", Token: "token", Action: weeektest.Respond(503, ``)})

	if got := ra.worker.Tick(wd.ctx); got != 2 {
		t.Fatalf("the tick started %d passes, want 2: one failing binding must not stop the tick", got)
	}
	a, b := wd.record(teamA), wd.record(teamB)
	if a.LastError == nil || a.LastError.Class != "weeek_unavailable" || a.FailureStreak != 1 || a.LastPass.Outcome != binding.OutcomeError {
		t.Fatalf("the failing binding: streak %d last_error %+v last_pass %+v", a.FailureStreak, a.LastError, a.LastPass)
	}
	if b.FailureStreak != 0 || b.LastError != nil || b.LastPass == nil || b.LastPass.Outcome != binding.OutcomeOK {
		t.Fatalf("the neighbour: streak %d last_error %+v last_pass %+v", b.FailureStreak, b.LastError, b.LastPass)
	}
	if wd.firstPages(boardB) != 1 {
		t.Fatalf("the neighbour's board was not read")
	}
	if !a.Enabled || a.SuspendedReason != "" {
		t.Fatalf("a 503 must keep the binding on: enabled %v suspended %q", a.Enabled, a.SuspendedReason)
	}
	// The native board answers people and bots as before.
	c, err := wd.board.Create(native.Issue{Title: "made while WEEEK is down", State: "ready"})
	if err != nil {
		t.Fatalf("create on the native board: %v", err)
	}
	if _, err := wd.board.SetState(c.ID, native.StateInProgress); err != nil {
		t.Fatalf("move on the native board: %v", err)
	}
}
