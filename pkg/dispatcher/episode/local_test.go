package episode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/store"
)

// listedRuns is a run store the start-up reconcile can list: the records are
// handed in as they should be read, so a test controls every instant.
type listedRuns struct {
	order   []string
	runs    map[string]*store.Run
	loadErr map[string]error
	listErr error
}

func (l *listedRuns) ListRuns(context.Context) ([]string, error) { return l.order, l.listErr }

func (l *listedRuns) LoadRun(_ context.Context, id string) (*store.Run, error) {
	if err := l.loadErr[id]; err != nil {
		return nil, err
	}
	r, ok := l.runs[id]
	if !ok {
		return nil, store.ErrRunNotFound
	}
	cp := *r
	return &cp, nil
}

func (l *listedRuns) add(r *store.Run) {
	if l.runs == nil {
		l.runs = map[string]*store.Run{}
	}
	l.order = append(l.order, r.ID)
	l.runs[r.ID] = r
}

// localBoard is a runs folder with a board folder beside it and one registered
// store, the shape every process that already has its board open has.
type localBoard struct {
	t      *testing.T
	root   string
	board  *native.Store
	boards *LocalBoards
	runs   *listedRuns
	step   *Step
}

func newLocalBoard(t *testing.T) *localBoard {
	t.Helper()
	root := t.TempDir()
	board, err := native.NewStore(BoardDir(root))
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = board.Close() })
	lb := &localBoard{t: t, root: root, board: board, boards: NewLocalBoards(), runs: &listedRuns{}}
	lb.boards.Register(BoardDir(root), board)
	t.Cleanup(lb.boards.Close)
	lb.step = NewLocalStep(lb.runs, root, lb.boards, nil)
	return lb
}

// card makes a card whose last run is runID.
func (lb *localBoard) card(runID string) *native.Issue {
	lb.t.Helper()
	c, err := lb.board.Create(native.Issue{Title: "card " + runID, State: native.StateReady})
	if err != nil {
		lb.t.Fatalf("Create: %v", err)
	}
	if err := lb.board.SetLastRun(c.ID, runID, ""); err != nil {
		lb.t.Fatalf("SetLastRun: %v", err)
	}
	return c
}

func (lb *localBoard) comments(c *native.Issue) []native.Comment {
	lb.t.Helper()
	got, err := lb.board.Get(c.ID)
	if err != nil {
		lb.t.Fatalf("Get: %v", err)
	}
	return got.Comments
}

func endedRun(id string, card *native.Issue, status store.RunStatus, at time.Time) *store.Run {
	return &store.Run{
		ID: id, Status: status, OutcomeSeq: 1,
		UpdatedAt: at, FinishedAt: &at,
		Source: &store.RunSource{Kind: store.RunSourceKindDispatcher, IssueID: card.ID},
	}
}

func TestLocalBoardsNeverCreateABoardFolder(t *testing.T) {
	root := t.TempDir()
	boards := NewLocalBoards()
	t.Cleanup(boards.Close)
	got, err := boards.For(root)
	if err != nil || got != nil {
		t.Fatalf("For(no board folder) = %v, %v; want no board and no error", got, err)
	}
	if _, statErr := os.Stat(BoardDir(root)); !os.IsNotExist(statErr) {
		t.Fatalf("the board folder was created (stat err = %v)", statErr)
	}
}

func TestLocalBoardsAFolderWithoutIssuesIsNotABoard(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(BoardDir(root), "bots"), 0o755); err != nil {
		t.Fatal(err)
	}
	boards := NewLocalBoards()
	t.Cleanup(boards.Close)
	if got, err := boards.For(root); err != nil || got != nil {
		t.Fatalf("For(folder with bots only) = %v, %v; want no board", got, err)
	}
	if _, statErr := os.Stat(filepath.Join(BoardDir(root), "issues")); !os.IsNotExist(statErr) {
		t.Fatalf("an issues folder was created beside the bots (stat err = %v)", statErr)
	}
}

func TestLocalBoardsOpensAnExistingBoardOnceAndServesTheRegisteredStore(t *testing.T) {
	root := t.TempDir()
	seed, err := native.NewStore(BoardDir(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	boards := NewLocalBoards()
	t.Cleanup(boards.Close)
	first, err := boards.For(root)
	if err != nil || first == nil {
		t.Fatalf("For(existing board) = %v, %v; want the board", first, err)
	}
	second, err := boards.For(root)
	if err != nil || second != first {
		t.Fatalf("a second For opened another store (%v, %v)", second, err)
	}

	other := t.TempDir()
	registered, err := native.NewStore(BoardDir(other))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registered.Close() })
	boards.Register(BoardDir(other), registered)
	got, err := boards.For(other)
	if err != nil || got != native.BoardStore(registered) {
		t.Fatalf("For(registered folder) = %v, %v; want the registered store", got, err)
	}
}

func TestNewLocalStepWithoutBoardsWritesNothing(t *testing.T) {
	lb := newLocalBoard(t)
	card := lb.card("r-nb")
	lb.runs.add(endedRun("r-nb", card, store.RunStatusFinished, time.Now()))
	step := NewLocalStep(lb.runs, lb.root, nil, nil)
	if res := step.Record(context.Background(), "r-nb"); res.Err != nil || res.Confirmed {
		t.Fatalf("Record with no boards = %+v; want silence", res)
	}
	if n := len(lb.comments(card)); n != 0 {
		t.Fatalf("%d comment(s) written without a board registry", n)
	}
}

func TestReconcileAtStartTakesEpisodesInsideFifteenMinutesAndASkewedFuture(t *testing.T) {
	now := time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	lb := newLocalBoard(t)
	cases := []struct {
		id   string
		at   time.Time
		want int
	}{
		{"r-5m", now.Add(-5 * time.Minute), 1},
		{"r-14m", now.Add(-14 * time.Minute), 1},
		{"r-20m", now.Add(-20 * time.Minute), 0},
		{"r-1d", now.Add(-24 * time.Hour), 0},
		{"r-future", now.Add(3 * time.Hour), 1},
	}
	cards := map[string]*native.Issue{}
	for _, tc := range cases {
		cards[tc.id] = lb.card(tc.id)
		lb.runs.add(endedRun(tc.id, cards[tc.id], store.RunStatusFinished, tc.at))
	}
	if handed := ReconcileAtStart(context.Background(), lb.step, lb.runs, now); handed != 3 {
		t.Errorf("handed %d runs to the step; want the 3 inside the window", handed)
	}
	for _, tc := range cases {
		if got := len(lb.comments(cards[tc.id])); got != tc.want {
			t.Errorf("%s: %d comment(s); want %d", tc.id, got, tc.want)
		}
	}
}

func TestReconcileAtStartDatesAnEndingByItsFinishedAtAndAPauseByUpdatedAt(t *testing.T) {
	now := time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	lb := newLocalBoard(t)

	// Updated a minute ago, but it ended an hour ago: the key's instant is
	// finished_at, so this episode is outside the window.
	oldEnd := lb.card("r-old-end")
	r := endedRun("r-old-end", oldEnd, store.RunStatusFailed, now.Add(-time.Hour))
	r.UpdatedAt = now.Add(-time.Minute)
	lb.runs.add(r)

	// A pause is dated by updated_at.
	pause := lb.card("r-pause")
	lb.runs.add(&store.Run{
		ID: "r-pause", Status: store.RunStatusPausedWaitingHuman, UpdatedAt: now.Add(-2 * time.Minute),
		Attempts: []store.RunAttempt{{ID: "a1"}},
		Source:   &store.RunSource{Kind: store.RunSourceKindDispatcher, IssueID: pause.ID},
	})

	ReconcileAtStart(context.Background(), lb.step, lb.runs, now)
	if n := len(lb.comments(oldEnd)); n != 0 {
		t.Errorf("an ending older than the window by finished_at got %d comment(s)", n)
	}
	if got := lb.comments(pause); len(got) != 1 || got[0].Episode != "run:r-pause:pause:1" {
		t.Errorf("the pause's comments = %+v; want one with the pause key", got)
	}
}

func TestReconcileAtStartTwoPassesLeaveOneCommentAndOneResult(t *testing.T) {
	now := time.Now().UTC()
	lb := newLocalBoard(t)
	card := lb.card("r-twice")
	lb.runs.add(endedRun("r-twice", card, store.RunStatusFinished, now.Add(-time.Minute)))
	ReconcileAtStart(context.Background(), lb.step, lb.runs, now)
	ReconcileAtStart(context.Background(), lb.step, lb.runs, now)
	got, err := lb.board.Get(card.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Comments) != 1 || got.Comments[0].Author != Author {
		t.Errorf("comments after two passes = %+v; want exactly one by %s", got.Comments, Author)
	}
	if got.LastRunStatus != "finished" {
		t.Errorf("last run result = %q; want finished", got.LastRunStatus)
	}
}

func TestReconcileAtStartOneBrokenRunDoesNotStopThePass(t *testing.T) {
	now := time.Now().UTC()
	lb := newLocalBoard(t)
	bad := lb.card("r-unreadable")
	lb.runs.add(endedRun("r-unreadable", bad, store.RunStatusFinished, now))
	lb.runs.loadErr = map[string]error{"r-unreadable": errors.New("disk read failed")}
	good := lb.card("r-readable")
	lb.runs.add(endedRun("r-readable", good, store.RunStatusFailed, now))

	ReconcileAtStart(context.Background(), lb.step, lb.runs, now)
	if n := len(lb.comments(bad)); n != 0 {
		t.Errorf("the unreadable run got %d comment(s)", n)
	}
	if n := len(lb.comments(good)); n != 1 {
		t.Errorf("the run after the broken one got %d comment(s); want 1", n)
	}
}

func TestReconcileAtStartSkipsRunsWithoutATaskAndRunsOfForeignTrackers(t *testing.T) {
	now := time.Now().UTC()
	root := t.TempDir() // no board folder at all
	boards := NewLocalBoards()
	t.Cleanup(boards.Close)
	runs := &listedRuns{}
	runs.add(&store.Run{ID: "r-none", Status: store.RunStatusFinished, OutcomeSeq: 1, UpdatedAt: now})
	runs.add(&store.Run{ID: "r-gh", Status: store.RunStatusFinished, OutcomeSeq: 1, UpdatedAt: now,
		Source: &store.RunSource{Kind: store.RunSourceKindDispatcher, IssueID: "github:acme/repo#12"}})
	handed := ReconcileAtStart(context.Background(), NewLocalStep(runs, root, boards, nil), runs, now)
	if handed != 1 {
		t.Errorf("handed %d; want only the run with a task id (the foreign one is the step's to ignore)", handed)
	}
	if _, err := os.Stat(BoardDir(root)); !os.IsNotExist(err) {
		t.Errorf("a board folder was created for runs that belong to no native task (stat err = %v)", err)
	}
}

func TestReconcileAtStartWithoutABoardFolderCreatesNone(t *testing.T) {
	now := time.Now().UTC()
	root := t.TempDir()
	boards := NewLocalBoards()
	t.Cleanup(boards.Close)
	runs := &listedRuns{}
	runs.add(endedRun("r-nofolder", &native.Issue{ID: "native:gone"}, store.RunStatusFinished, now))
	ReconcileAtStart(context.Background(), NewLocalStep(runs, root, boards, nil), runs, now)
	if _, err := os.Stat(BoardDir(root)); !os.IsNotExist(err) {
		t.Fatalf("the reconcile created the board folder (stat err = %v)", err)
	}
}

func TestReconcileAtStartStopsWhenItsContextIsDone(t *testing.T) {
	now := time.Now().UTC()
	lb := newLocalBoard(t)
	card := lb.card("r-cancelled-pass")
	lb.runs.add(endedRun("r-cancelled-pass", card, store.RunStatusFinished, now))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if handed := ReconcileAtStart(ctx, lb.step, lb.runs, now); handed != 0 {
		t.Errorf("a cancelled pass handed %d runs to the step", handed)
	}
}
