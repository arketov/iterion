package reconcile

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layers М and П of the pass: the core over the real local store of the
// native board, the real file-less binding store, the real client over the
// fake WEEEK server, and a clock the test moves. Nothing here reads the
// environment of the process: the address of the fake reaches the client and
// the ceiling of the pause reaches the pass through functions.

const (
	teamKey = "team-1"
	pid     = int64(10)
	bid     = int64(20)
	colTodo = int64(100)
	colDone = int64(101)
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
)

// fakeClock is the clock of the replica.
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

// logSink collects the lines of the log with their levels.
type logSink struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	lines []sinkLine
}

type sinkLine struct {
	level log.Level
	msg   string
}

func (s *logSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *logSink) hook(level log.Level, msg string, _ map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = append(s.lines, sinkLine{level, msg})
}

// all is everything written, as text.
func (s *logSink) all() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// passLines returns the lines of the pass ("weeek sync: team=…") of the text.
func (s *logSink) passLines() []string {
	var out []string
	for _, l := range strings.Split(s.all(), "\n") {
		if strings.Contains(l, "weeek sync: team=") {
			out = append(out, l)
		}
	}
	return out
}

// hooked returns the lines the hook saw: the Warn and Error ones, the ones the
// error tracker would get.
func (s *logSink) hooked() []sinkLine {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sinkLine(nil), s.lines...)
}

type harness struct {
	t     *testing.T
	w     *weeektest.World
	srv   *weeektest.Server
	tok   string
	tm    *weeektest.TokenManager
	store *binding.LocalStore
	board *native.Store
	clock *fakeClock
	logs  *logSink
	env   map[string]string
	// built counts the clients the pass created.
	built   int
	clients []*client.Client
	steps   Steps
	budget  time.Duration
	owners  int
	opener  Tokens
	native  native.BoardStore
}

// newHarness builds a world with one project, one board with two columns and
// three tasks, an enabled binding of the team, and a native board with two
// cards of its own.
func newHarness(t *testing.T) *harness {
	t.Helper()
	w := weeektest.NewWorld()
	tok := weeektest.RandomToken(t)
	w.AcceptToken(tok, "old")
	w.AddProject(weeektest.ProjectSpec{ID: pid, Name: "Project A"})
	w.AddBoard(weeektest.BoardSpec{ID: bid, ProjectID: pid, Name: "Board A"})
	w.AddColumn(weeektest.ColumnSpec{ID: colTodo, BoardID: bid, Name: "Todo"})
	w.AddColumn(weeektest.ColumnSpec{ID: colDone, BoardID: bid, Name: "Finished"})
	for i, col := range []int64{colTodo, colTodo, colDone} {
		w.AddTask(weeektest.TaskSpec{ID: int64(5001 + i), Title: "Task", Places: []weeektest.Place{{Board: bid, Column: col}}})
	}
	srv := weeektest.NewServer(t, w)
	// Guard О10 over every test of the pass.
	weeektest.Watch(t, w, 1, tok)

	board, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("native store: %v", err)
	}
	for _, title := range []string{"own card one", "own card two"} {
		if _, err := board.Create(native.Issue{Title: title, State: "ready"}); err != nil {
			t.Fatalf("create card: %v", err)
		}
	}

	clock := &fakeClock{t: t0}
	store := binding.NewMemoryStore(binding.WithClock(clock.Now))
	// Every open task of the two columns is imported into inbox, whoever it is
	// assigned to; the two columns also carry backlog and done.
	off := false
	if _, err := store.Create(ctx, teamKey, binding.Settings{
		ProjectID: pid, ProjectName: "stale project",
		ImportRules:    rules("Todo", "inbox", "Finished", "inbox"),
		AssigneeFilter: &off,
		StatusMap: []binding.StatusRow{
			{State: "backlog", ColumnName: "Todo"},
			{State: "done", ColumnName: "Finished"},
		},
		IntervalSeconds: 120,
	}); err != nil {
		t.Fatalf("create binding: %v", err)
	}
	if _, err := store.Enable(ctx, teamKey); err != nil {
		t.Fatalf("enable binding: %v", err)
	}

	return &harness{
		t: t, w: w, srv: srv, tok: tok, tm: weeektest.NewTokenManager(t, tok, srv.Host()),
		store: store, board: board, clock: clock, logs: &logSink{},
		env: map[string]string{},
	}
}

// reconciler builds the Reconciler over the harness; a test may change the
// steps, the budget, the environment or the native store first.
func (h *harness) reconciler() *Reconciler {
	h.t.Helper()
	lg := log.New(log.LevelInfo, h.logs)
	lg.SetHook(h.logs.hook)
	var opener Tokens = h.tm
	if h.opener != nil {
		opener = h.opener
	}
	var nb native.BoardStore = h.board
	if h.native != nil {
		nb = h.native
	}
	r, err := New(Deps{
		Store: h.store, Native: nb, Tokens: opener,
		NewClient: func(op token.Opener) client.ProjectAPI {
			h.built++
			c := client.New(op, client.Options{
				Env:     func(k string) string { return map[string]string{client.EnvAPIURL: h.srv.URL()}[k] },
				Version: "vtest",
			})
			h.clients = append(h.clients, c)
			return c
		},
		Log: lg, Now: h.clock.Now,
		Env:    func(k string) string { return h.env[k] },
		Budget: h.budget, Steps: h.steps,
	})
	if err != nil {
		h.t.Fatalf("New: %v", err)
	}
	return r
}

// claim claims the binding the way the worker does and returns the record.
func (h *harness) claim() binding.Binding {
	h.t.Helper()
	cur, err := h.store.Get(ctx, teamKey)
	if err != nil {
		h.t.Fatalf("get: %v", err)
	}
	h.owners++
	b, ok, err := h.store.Claim(ctx, teamKey, cur.LastSyncedAt, h.clock.Now(), "replica-"+string(rune('a'+h.owners)), binding.LeaseTTL)
	if err != nil || !ok {
		h.t.Fatalf("claim: claimed=%v err=%v", ok, err)
	}
	return b
}

// pass is one tick of the worker over the binding: claim, run, release.
func (h *harness) pass(r *Reconciler) Report {
	h.t.Helper()
	claimed := h.claim()
	rep := r.Run(ctx, claimed)
	_ = h.store.Release(ctx, teamKey, claimed.SyncLeaseOwner)
	return rep
}

// get returns the record.
func (h *harness) get() binding.Binding {
	h.t.Helper()
	b, err := h.store.Get(ctx, teamKey)
	if err != nil {
		h.t.Fatalf("get: %v", err)
	}
	return b
}

// seed writes a result the way an earlier pass would have, under a lease of
// its own, so a test starts from a record with a history.
func (h *harness) seed(res binding.Result) {
	h.t.Helper()
	claimed := h.claim()
	ref := binding.PassRef{Owner: claimed.SyncLeaseOwner, ProjectID: claimed.ProjectID}
	if res.LastPass.Outcome == "" {
		res.LastPass.Outcome = binding.OutcomeError
	}
	if res.LastPass.StartedAt.IsZero() {
		res.LastPass.StartedAt = h.clock.Now()
		res.LastPass.FinishedAt = h.clock.Now()
	}
	if err := h.store.RecordResult(ctx, teamKey, ref, res); err != nil {
		h.t.Fatalf("seed result: %v", err)
	}
	if err := h.store.Release(ctx, teamKey, claimed.SyncLeaseOwner); err != nil {
		h.t.Fatalf("seed release: %v", err)
	}
}

// seedErrors records n failed passes, so the record has a series of n.
func (h *harness) seedErrors(n int) {
	h.t.Helper()
	for i := 0; i < n; i++ {
		h.seed(binding.Result{Error: &binding.LastError{Class: "weeek_unavailable", Message: "earlier", At: h.clock.Now()}})
		h.clock.Advance(time.Minute)
	}
}

// fingerprint is the native board as a text: the declaration and every card.
func (h *harness) fingerprint() string {
	h.t.Helper()
	b, err := h.board.Board()
	if err != nil {
		h.t.Fatalf("board: %v", err)
	}
	cards, err := h.board.List(native.ListFilter{})
	if err != nil {
		h.t.Fatalf("list: %v", err)
	}
	raw, _ := json.Marshal(struct {
		Board *native.Board
		Cards []*native.Issue
	}{b, cards})
	return string(raw)
}

// requests returns the journal of the server counted by kind.
func (h *harness) requests() (structure, task, write int) {
	c := h.w.Counts()
	return int(c.Structure), int(c.Task), int(c.Write)
}

// failBoard is a native store whose declaration cannot be read; the text of
// its error carries a path on purpose: it must stay out of the record.
type failBoard struct{ native.BoardStore }

func (failBoard) Board() (*native.Board, error) {
	return nil, constErr(`disk is gone: /secret/path/board.json`)
}

type constErr string

func (e constErr) Error() string { return string(e) }

// panicBoard is a native store that panics on the read of the declaration.
type panicBoard struct{ native.BoardStore }

func (panicBoard) Board() (*native.Board, error) { panic("board exploded") }
