package weeek

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// The assembly over the real stores of the local mode (the file of the
// bindings, the native board, the file of the secrets) and the fake WEEEK
// server, on a controlled clock: the guards of ФТ-1 (О1) and the rollout checks
// Пв2 and Пв4 — a server that starts over a board that already has cards, with
// no binding, reads the binding store and nothing else.

var (
	ctx = context.Background()
	t0  = time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
)

const (
	pid     = int64(10)
	bid     = int64(20)
	colTodo = int64(100)
	colDone = int64(101)
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// logSink collects what the log wrote, JSON per line.
type logSink struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *logSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *logSink) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// local is a local studio's directory: the native board in `dispatcher/`, the
// file of the bindings beside it, the file of the secrets, a fake WEEEK.
type local struct {
	t        *testing.T
	dir      string
	world    *weeektest.World
	srv      *weeektest.Server
	tok      string
	clock    *fakeClock
	logs     *logSink
	board    *native.Store
	bindings *binding.LocalStore
	secrets  token.Store
	sealer   secrets.Sealer
}

func newLocal(t *testing.T) *local {
	t.Helper()
	dir := t.TempDir()
	w := weeektest.NewWorld()
	tok := weeektest.RandomToken(t)
	w.AcceptToken(tok, "token")
	w.AddProject(weeektest.ProjectSpec{ID: pid, Name: "Project"})
	w.AddBoard(weeektest.BoardSpec{ID: bid, ProjectID: pid, Name: "Board"})
	w.AddColumn(weeektest.ColumnSpec{ID: colTodo, BoardID: bid, Name: "Todo"})
	w.AddColumn(weeektest.ColumnSpec{ID: colDone, BoardID: bid, Name: "Finished"})
	w.AddTask(weeektest.TaskSpec{ID: 5001, Title: "Task", Places: []weeektest.Place{{Board: bid, Column: colTodo}}})
	srv := weeektest.NewServer(t, w)
	// Guard О10 over every test of the pass.
	weeektest.Watch(t, w, 1, tok)

	board, err := native.NewStore(filepath.Join(dir, "dispatcher"))
	if err != nil {
		t.Fatalf("native store: %v", err)
	}
	// A board that already has cards, none of them linked to WEEEK.
	for _, title := range []string{"first card", "second card", "third card"} {
		if _, err := board.Create(native.Issue{Title: title, State: "ready"}); err != nil {
			t.Fatalf("create card: %v", err)
		}
	}
	secretStore, err := token.NewLocalStore(dir)
	if err != nil {
		t.Fatalf("local secret store: %v", err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sealer, err := secrets.NewAESGCMSealer(key)
	if err != nil {
		t.Fatalf("sealer: %v", err)
	}
	clock := &fakeClock{t: t0}
	return &local{
		t: t, dir: dir, world: w, srv: srv, tok: tok, clock: clock, logs: &logSink{}, board: board,
		bindings: binding.NewFileStore(binding.FilePath(dir), binding.WithClock(clock.Now)),
		secrets:  secretStore, sealer: sealer,
	}
}

// sim is the clock of a worker run: every wait moves the controlled clock, and
// the run ends when the clock reaches the limit.
type sim struct {
	clock  *fakeClock
	limit  time.Time
	cancel context.CancelFunc
	ticks  int
}

func (s *sim) sleep(c context.Context, d time.Duration) error {
	if c.Err() != nil {
		return c.Err()
	}
	s.clock.Advance(d)
	if !s.clock.Now().Before(s.limit) {
		s.cancel()
		return c.Err()
	}
	s.ticks++
	return nil
}

// service builds the assembly over the directory; sleep drives its loop.
func (l *local) service(sleep func(context.Context, time.Duration) error) *Service {
	l.t.Helper()
	svc, err := New(Deps{
		Bindings: l.bindings,
		Boards:   func(string) native.BoardStore { return l.board },
		Secrets:  l.secrets, Sealer: l.sealer,
		Log:       log.NewWithFormat(log.LevelDebug, l.logs, log.FormatJSON),
		Now:       l.clock.Now,
		Sleep:     sleep,
		ReplicaID: "replica-test",
		Client: client.Options{
			Env: func(k string) string { return map[string]string{client.EnvAPIURL: l.srv.URL()}[k] },
		},
	})
	if err != nil {
		l.t.Fatalf("New: %v", err)
	}
	return svc
}

// runWith builds the service and drives its loop for d of controlled time.
func (l *local) runWith(d time.Duration) (svc *Service, ticks int) {
	l.t.Helper()
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	s := &sim{clock: l.clock, limit: l.clock.Now().Add(d), cancel: cancel}
	svc = l.service(s.sleep)
	svc.Run(c)
	return svc, s.ticks
}

func (l *local) saveToken() {
	l.t.Helper()
	m, err := token.New(l.secrets, l.sealer, token.LocalKey)
	if err != nil {
		l.t.Fatal(err)
	}
	if err := m.Save(ctx, token.SaveInput{Value: l.tok, APIHost: l.srv.Host()}); err != nil {
		l.t.Fatalf("save token: %v", err)
	}
}

func (l *local) createBinding(enabled bool) {
	l.t.Helper()
	filter := false
	if _, err := l.bindings.Create(ctx, binding.LocalKey, binding.Settings{
		ProjectID:      pid,
		ImportRules:    []binding.ImportRule{{State: "inbox", ColumnName: "Todo"}},
		AssigneeFilter: &filter,
		StatusMap: []binding.StatusRow{
			{State: "backlog", ColumnName: "Todo"},
			{State: "done", ColumnName: "Finished"},
		},
		IntervalSeconds: 120,
	}); err != nil {
		l.t.Fatalf("create binding: %v", err)
	}
	if enabled {
		if _, err := l.bindings.Enable(ctx, binding.LocalKey); err != nil {
			l.t.Fatalf("enable binding: %v", err)
		}
	}
}

// cards is the native board — the declaration and every card — as a text.
func (l *local) cards() string {
	l.t.Helper()
	b, err := l.board.Board()
	if err != nil {
		l.t.Fatalf("board: %v", err)
	}
	list, err := l.board.List(native.ListFilter{})
	if err != nil {
		l.t.Fatalf("list: %v", err)
	}
	raw, _ := json.Marshal(struct {
		Board *native.Board
		Cards []*native.Issue
	}{b, list})
	return string(raw)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

const tenMinutes = 10 * time.Minute

// О1 and ФТ-1.1: a server with no binding works ten minutes of controlled
// time and the client of WEEEK is never created: the counter of the client
// calls of the process stays 0, the journal of the fake server is empty, and
// neither the native board nor the store of the binding is written.
// Mutation: the client is built at start or on an empty tick → the clients
// built or the counter is above 0.
func TestService_NoBindingForTenMinutesMakesNoClientAndNoCall(t *testing.T) {
	l := newLocal(t)
	before := client.ProcessCounters()
	cards := l.cards()
	svc, ticks := l.runWith(tenMinutes)

	if ticks < 40 {
		t.Fatalf("only %d ticks in ten minutes of a tick every 8–12 seconds: the loop did not run", ticks)
	}
	if got := svc.ClientsBuilt(); got != 0 {
		t.Fatalf("%d clients were built with no binding", got)
	}
	if after := client.ProcessCounters(); after != before {
		t.Fatalf("the process counter of client calls went from %+v to %+v", before, after)
	}
	if n := len(l.world.Log()); n != 0 {
		t.Fatalf("the fake WEEEK saw %d requests", n)
	}
	if after := l.cards(); after != cards {
		t.Fatal("the native board changed")
	}
	if exists(binding.FilePath(l.dir)) {
		t.Fatal("the store of the binding was written")
	}
}

// О1, the second case of the guard: a binding that exists but is off.
func TestService_ADisabledBindingForTenMinutesMakesNoClientAndNoCall(t *testing.T) {
	l := newLocal(t)
	l.saveToken()
	l.createBinding(false)
	before := client.ProcessCounters()
	cards := l.cards()
	svc, ticks := l.runWith(tenMinutes)

	if ticks < 40 {
		t.Fatalf("only %d ticks: the loop did not run", ticks)
	}
	if got := svc.ClientsBuilt(); got != 0 {
		t.Fatalf("%d clients were built for a disabled binding", got)
	}
	if after := client.ProcessCounters(); after != before || len(l.world.Log()) != 0 {
		t.Fatalf("a disabled binding reached WEEEK: counters %+v → %+v, %d requests", before, after, len(l.world.Log()))
	}
	rec, err := l.bindings.Get(ctx, binding.LocalKey)
	if err != nil || !rec.LastSyncedAt.IsZero() || rec.SyncLeaseOwner != "" || rec.LastPass != nil {
		t.Fatalf("a disabled binding was claimed or passed: %+v (%v)", rec, err)
	}
	if after := l.cards(); after != cards {
		t.Fatal("the native board changed")
	}
}

// О1's negative control: the same ten minutes with the binding on. The client
// is then built, once per pass, and the counter is above 0 — so the zero of
// the two tests above means "no binding", not "a counter that never moves".
func TestService_AnEnabledBindingForTenMinutesBuildsAClientPerPass(t *testing.T) {
	l := newLocal(t)
	l.saveToken()
	l.createBinding(true)
	before := client.ProcessCounters()
	svc, _ := l.runWith(tenMinutes)

	passes := 0
	for _, e := range l.world.Log() {
		if e.Path == "/tm/projects" {
			passes++
		}
	}
	// Interval 120 s over 600 s: the pass at the first tick, then one per
	// interval; the exact count depends on where the waits land.
	if passes < 4 || passes > 6 {
		t.Fatalf("%d passes in ten minutes at an interval of 120 s, want 4 to 6", passes)
	}
	if got := svc.ClientsBuilt(); got != int64(passes) {
		t.Fatalf("%d clients for %d passes: one client per pass, none outside it", got, passes)
	}
	after := client.ProcessCounters()
	if after.Total() <= before.Total() || after.Structure-before.Structure != int64(4*passes) {
		t.Fatalf("the process counter went from %+v to %+v for %d passes of four reads", before, after, passes)
	}
	// And the first pass is the one at the first tick: the binding never
	// passed, so it is due at once.
	rec, err := l.bindings.Get(ctx, binding.LocalKey)
	if err != nil || rec.LastPass == nil || rec.LastPass.Outcome != binding.OutcomeOK || rec.SyncLeaseOwner != "" {
		t.Fatalf("record after the run: %+v (%v)", rec, err)
	}
}

// Пв2 and Пв4: a directory with an existing board and no binding. After the
// start the file of the bindings does not exist, the file of the secrets does
// not exist, the board is as it was, the worker has read the store and built no
// client, and nothing reached WEEEK.
func TestService_StartOverAnExistingBoardWritesNothingAnywhere(t *testing.T) {
	l := newLocal(t)
	cards := l.cards()
	before := client.ProcessCounters()

	svc, ticks := l.runWith(2 * time.Minute)

	if ticks < 8 {
		t.Fatalf("%d ticks in two minutes: the worker did not read the store", ticks)
	}
	if exists(binding.FilePath(l.dir)) {
		t.Fatal("the start created the file of the bindings")
	}
	if exists(filepath.Join(l.dir, secrets.LocalSecretsFileName)) {
		t.Fatal("the start created the file of the secrets (a token record)")
	}
	if after := l.cards(); after != cards {
		t.Fatalf("the start changed the native board:\n before %s\n after  %s", cards, after)
	}
	if svc.ClientsBuilt() != 0 || client.ProcessCounters() != before || len(l.world.Log()) != 0 {
		t.Fatal("the start reached WEEEK or built a client")
	}
	for _, c := range mustList(t, l.board) {
		if c.BoardLink != nil {
			t.Fatalf("card %s got a link to an external board", c.ID)
		}
	}
	// The worker is quiet when there is nothing to do: no warning, no error.
	for _, line := range strings.Split(strings.TrimSpace(l.logs.text()), "\n") {
		if line != "" && !strings.Contains(line, `"level":"info"`) && !strings.Contains(line, `"level":"debug"`) {
			t.Fatalf("a quiet start wrote %s", line)
		}
	}
}

func mustList(t *testing.T, b *native.Store) []*native.Issue {
	t.Helper()
	list, err := b.List(native.ListFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return list
}

// ФТ-1: after "disable" the next tick starts no pass; the cards stay.
func TestService_DisablingTheBindingStopsThePassesAndKeepsTheCards(t *testing.T) {
	l := newLocal(t)
	l.saveToken()
	l.createBinding(true)
	svc := l.service(nil)

	if n := svc.Tick(ctx); n != 1 {
		t.Fatalf("the first tick started %d passes, want 1", n)
	}
	built := svc.ClientsBuilt()
	if built != 1 {
		t.Fatalf("%d clients after the first pass", built)
	}
	requests := len(l.world.Log())
	cards := l.cards()

	if _, err := l.bindings.Disable(ctx, binding.LocalKey); err != nil {
		t.Fatalf("disable: %v", err)
	}
	l.clock.Advance(time.Hour)
	if n := svc.Tick(ctx); n != 0 {
		t.Fatalf("a pass started on a disabled binding")
	}
	if svc.ClientsBuilt() != built || len(l.world.Log()) != requests {
		t.Fatal("a disabled binding reached WEEEK")
	}
	if l.cards() != cards {
		t.Fatal("disabling touched the cards")
	}
}

// The pass of a team with no native board is dropped with a warning, and the
// lease is released all the same.
func TestService_ATeamWithoutANativeBoardDropsThePassAndReleasesTheLease(t *testing.T) {
	l := newLocal(t)
	l.saveToken()
	l.createBinding(true)
	svc, err := New(Deps{
		Bindings: l.bindings,
		Boards:   func(string) native.BoardStore { return nil },
		Secrets:  l.secrets, Sealer: l.sealer,
		Log: log.NewWithFormat(log.LevelDebug, l.logs, log.FormatJSON), Now: l.clock.Now, ReplicaID: "replica-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := svc.Tick(ctx); n != 1 {
		t.Fatalf("started %d passes", n)
	}
	rec, _ := l.bindings.Get(ctx, binding.LocalKey)
	if rec.SyncLeaseOwner != "" {
		t.Fatalf("the lease stayed held by %q", rec.SyncLeaseOwner)
	}
	if svc.ClientsBuilt() != 0 || len(l.world.Log()) != 0 {
		t.Fatal("a pass without a board reached WEEEK")
	}
	if !strings.Contains(l.logs.text(), "no native board for the team") {
		t.Fatalf("no warning: %s", l.logs.text())
	}
}

func TestNew_RequiresItsDependencies(t *testing.T) {
	l := newLocal(t)
	ok := Deps{
		Bindings: l.bindings, Boards: func(string) native.BoardStore { return l.board },
		Secrets: l.secrets, Sealer: l.sealer, ReplicaID: "r",
	}
	if _, err := New(ok); err != nil {
		t.Fatalf("the complete dependencies were refused: %v", err)
	}
	for name, mut := range map[string]func(*Deps){
		"no bindings": func(d *Deps) { d.Bindings = nil },
		"no boards":   func(d *Deps) { d.Boards = nil },
		"no secrets":  func(d *Deps) { d.Secrets = nil },
		"no replica":  func(d *Deps) { d.ReplicaID = "" },
	} {
		d := ok
		mut(&d)
		if _, err := New(d); err == nil {
			t.Errorf("%s: New accepted the dependencies", name)
		}
	}
}
