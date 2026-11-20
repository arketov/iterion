package dispatcher

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/episode"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/store"
)

// The dispatcher's write points of the board outcome (points 4, 5 and 6): the
// end of an attempt, the Awaiting input pass, the orphan watchdog.

// epDispatcher builds an un-started dispatcher over a native board and a run
// store in dir. tr overrides the tracker (nil: the native adapter).
func epDispatcher(t *testing.T, dir string, ns *native.Store, tr tracker.Tracker, runner Runner, hooks Hooks) (*Dispatcher, *Workspaces) {
	t.Helper()
	cfg := &Config{
		Name:     "test",
		Workflow: filepath.Join(t.TempDir(), "fake.bot"),
		Tracker:  TrackerConfig{Kind: "native"},
		Polling:  PollingConfig{IntervalMS: 50},
		Agent: AgentConfig{
			MaxConcurrent:  4,
			RunningState:   "in_progress",
			CompletedState: "review",
			FailedState:    "blocked",
		},
		Workspace: WorkspaceConfig{Root: filepath.Join(dir, "ws")},
		Hooks:     hooks,
	}
	cfg.applyDefaults()
	ws, err := NewWorkspaces(cfg.Workspace.Root)
	if err != nil {
		t.Fatalf("NewWorkspaces: %v", err)
	}
	if tr == nil {
		tr = native.NewAdapter(ns)
	}
	if runner == nil {
		runner = &StubRunner{}
	}
	c, err := New(Options{
		Config:     cfg,
		Tracker:    tr,
		Runner:     runner,
		Workspaces: ws,
		Logger:     iterlog.New(iterlog.LevelError, &bytes.Buffer{}),
		HostMarker: "test-host-1",
		StoreDir:   dir,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c, ws
}

func epBoard(t *testing.T, dir string) *native.Store {
	t.Helper()
	ns, err := native.NewStore(filepath.Join(dir, "dispatcher"))
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = ns.Close() })
	return ns
}

// epWriteRun writes a run record in status, tied to card, the way the engine
// leaves it when it returns.
func epWriteRun(t *testing.T, dir, runID string, card *native.Issue, status store.RunStatus) {
	t.Helper()
	ctx := context.Background()
	rs, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	r, err := rs.CreateRun(ctx, runID, "wf", nil)
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	r.Status = status
	r.Source = &store.RunSource{Kind: store.RunSourceKindDispatcher, IssueID: card.ID}
	if err := rs.SaveRun(ctx, r); err != nil {
		t.Fatalf("SaveRun: %v", err)
	}
}

func epCard(t *testing.T, ns *native.Store, state string) *native.Issue {
	t.Helper()
	card, err := ns.Create(native.Issue{Title: "card", State: state})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return card
}

func epAutoComments(t *testing.T, ns *native.Store, id string) []native.Comment {
	t.Helper()
	got, err := ns.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	var out []native.Comment
	for _, c := range got.Comments {
		if c.Author == "iterion" && c.Episode != "" {
			out = append(out, c)
		}
	}
	return out
}

// Point 4: whatever way the engine returns, the attempt's episode is on the
// card before the actor is told the attempt ended — so the comment is written
// before the column change that follows.
func TestRunWorkerRecordsTheEpisodeBeforeTheActorHearsTheAttemptEnded(t *testing.T) {
	cases := []struct {
		name        string
		status      store.RunStatus
		dispatchErr error
		wantBody    string
		wantResult  string
	}{
		{"finished", store.RunStatusFinished, nil, "finished.", "finished"},
		{"failed", store.RunStatusFailed, errors.New("boom"), "failed", "failed"},
		{"failed resumable", store.RunStatusFailedResumable, errors.New("interrupted"), "failed (resumable)", "failed_resumable"},
		{"cancelled", store.RunStatusCancelled, errors.New("cancelled"), "was cancelled", "cancelled"},
		{"paused for a human", store.RunStatusPausedWaitingHuman, errors.New("paused"), "is waiting for input.", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ns := epBoard(t, dir)
			card := epCard(t, ns, native.StateReady)
			const runID = "ep-worker-run"
			runner := &StubRunner{Handler: func(context.Context, DispatchSpec) error {
				epWriteRun(t, dir, runID, card, tc.status)
				return tc.dispatchErr
			}}
			c, ws := epDispatcher(t, dir, ns, nil, runner, Hooks{})
			wsPath, _, err := ws.CreateForRun(card.ID, runID)
			if err != nil {
				t.Fatalf("CreateForRun: %v", err)
			}
			entry := hookLifecycleEntry(card.ID, runID, wsPath)
			go c.runWorker(context.Background(), entry, false, DispatchSpec{RunID: runID, WorkspacePath: wsPath})

			select {
			case m := <-c.cmds:
				if _, ok := m.(cmdRunFinished); !ok {
					t.Fatalf("got %T; want cmdRunFinished", m)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the worker never reported the attempt's end")
			}
			// The actor has just been told; the comment must already be there.
			got := epAutoComments(t, ns, card.ID)
			if len(got) != 1 || !strings.Contains(got[0].Body, tc.wantBody) {
				t.Fatalf("auto-comments when the actor heard of the end = %+v; want one containing %q", got, tc.wantBody)
			}
			iss, _ := ns.Get(card.ID)
			if iss.LastRunStatus != tc.wantResult {
				t.Errorf("last run result = %q; want %q", iss.LastRunStatus, tc.wantResult)
			}
		})
	}
}

// A run that was never created — a hook failed before the engine ran — leaves
// no record, and the step stays silent.
func TestRunWorkerWithoutACreatedRunWritesNothing(t *testing.T) {
	dir := t.TempDir()
	ns := epBoard(t, dir)
	card := epCard(t, ns, native.StateReady)
	failLog := filepath.Join(dir, "hook.log")
	c, ws := epDispatcher(t, dir, ns, nil, nil, Hooks{BeforeRun: scriptAppendThenFail("before_run", failLog)})
	const runID = "ep-never-created"
	wsPath, _, err := ws.CreateForRun(card.ID, runID)
	if err != nil {
		t.Fatalf("CreateForRun: %v", err)
	}
	entry := hookLifecycleEntry(card.ID, runID, wsPath)
	c.runWorker(context.Background(), entry, false, DispatchSpec{RunID: runID, WorkspacePath: wsPath})

	if cmd := popRunFinished(t, c); cmd.err == nil {
		t.Fatal("the failed hook did not fail the attempt")
	}
	if got := epAutoComments(t, ns, card.ID); len(got) != 0 {
		t.Fatalf("auto-comments = %+v; want none for a run that was never created", got)
	}
}

// An external tracker's card — or any tracker that is not the local board —
// is never written.
func TestRunWorkerWritesNothingWhenTheTrackerIsNotTheLocalBoard(t *testing.T) {
	dir := t.TempDir()
	ns := epBoard(t, dir)
	card := epCard(t, ns, native.StateReady)
	const runID = "ep-foreign-tracker"
	runner := &StubRunner{Handler: func(context.Context, DispatchSpec) error {
		epWriteRun(t, dir, runID, card, store.RunStatusFinished)
		return nil
	}}
	c, ws := epDispatcher(t, dir, ns, newFakeTracker(), runner, Hooks{})
	wsPath, _, err := ws.CreateForRun("github:acme/repo#7", runID)
	if err != nil {
		t.Fatalf("CreateForRun: %v", err)
	}
	entry := hookLifecycleEntry("github:acme/repo#7", runID, wsPath)
	c.runWorker(context.Background(), entry, false, DispatchSpec{RunID: runID, WorkspacePath: wsPath})
	popRunFinished(t, c)
	if got := epAutoComments(t, ns, card.ID); len(got) != 0 {
		t.Fatalf("a card was written through a tracker that is not the local board: %+v", got)
	}
}

// Point 5: the Awaiting input pass writes the episode of the last run of every
// parked card — any ending, any pause — also while dispatch is paused, and a
// second pass changes nothing.
func TestReconcileParkedRecordsTheLastRunsEpisodeWhateverItsStatus(t *testing.T) {
	cases := []struct {
		status     store.RunStatus
		wantBody   string
		wantResult string
	}{
		{store.RunStatusFinished, "finished.", "finished"},
		{store.RunStatusFailed, "failed", "failed"},
		{store.RunStatusFailedResumable, "failed (resumable)", "failed_resumable"},
		{store.RunStatusCancelled, "was cancelled", "cancelled"},
		{store.RunStatusPausedWaitingHuman, "is waiting for input.", ""},
		{store.RunStatusPausedOperator, "was paused by an operator.", ""},
	}
	for _, tc := range cases {
		t.Run(string(tc.status), func(t *testing.T) {
			dir := t.TempDir()
			ns := epBoard(t, dir)
			card := epCard(t, ns, native.StateAwaitingInput)
			if _, err := ns.Claim(card.ID, "test-host-1"); err != nil {
				t.Fatalf("Claim: %v", err)
			}
			const runID = "ep-parked-run"
			epWriteRun(t, dir, runID, card, tc.status)
			if err := ns.SetLastRun(card.ID, runID, ""); err != nil {
				t.Fatalf("SetLastRun: %v", err)
			}
			if err := ns.SetAwaitingInput(card.ID, true); err != nil {
				t.Fatalf("SetAwaitingInput: %v", err)
			}
			c, _ := epDispatcher(t, dir, ns, nil, nil, Hooks{})
			c.paused.Store(true)

			c.reconcileParked(context.Background())
			c.reconcileParked(context.Background())

			got := epAutoComments(t, ns, card.ID)
			if len(got) != 1 || !strings.Contains(got[0].Body, tc.wantBody) {
				t.Fatalf("auto-comments after two passes = %+v; want one containing %q", got, tc.wantBody)
			}
			iss, _ := ns.Get(card.ID)
			if iss.LastRunStatus != tc.wantResult {
				t.Errorf("last run result = %q; want %q", iss.LastRunStatus, tc.wantResult)
			}
		})
	}
}

// Point 5 does not double what point 4 already wrote: the pass finds the
// episode on the card and writes nothing more.
func TestReconcileParkedAddsNothingToAnEpisodeTheAttemptAlreadyRecorded(t *testing.T) {
	dir := t.TempDir()
	ns := epBoard(t, dir)
	card := epCard(t, ns, native.StateAwaitingInput)
	if _, err := ns.Claim(card.ID, "test-host-1"); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	const runID = "ep-parked-twice"
	epWriteRun(t, dir, runID, card, store.RunStatusPausedWaitingHuman)
	if err := ns.SetLastRun(card.ID, runID, ""); err != nil {
		t.Fatalf("SetLastRun: %v", err)
	}
	if err := ns.SetAwaitingInput(card.ID, true); err != nil {
		t.Fatalf("SetAwaitingInput: %v", err)
	}
	c, _ := epDispatcher(t, dir, ns, nil, nil, Hooks{})
	c.recordEpisode(runID) // what the end of the attempt did
	c.reconcileParked(context.Background())
	if got := epAutoComments(t, ns, card.ID); len(got) != 1 {
		t.Fatalf("auto-comments = %+v; want exactly one", got)
	}
}

// Point 6: the watchdog that finds a dead run and writes its status writes the
// episode right behind it.
func TestPromoteIfOrphanedRecordsTheStatusItWrote(t *testing.T) {
	dir := t.TempDir()
	ns := epBoard(t, dir)
	card := epCard(t, ns, native.StateInProgress)
	const runID = "ep-orphan-run"
	ctx := context.Background()
	rs, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	if _, err := rs.CreateRun(ctx, runID, "wf", nil); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if err := rs.SaveCheckpoint(ctx, runID, &store.Checkpoint{NodeID: "n1"}); err != nil {
		t.Fatalf("SaveCheckpoint: %v", err)
	}
	r, err := rs.LoadRun(ctx, runID)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	r.CreatedAt = time.Now().Add(-2 * orphanRunGraceWindow)
	r.Source = &store.RunSource{Kind: store.RunSourceKindDispatcher, IssueID: card.ID}
	if err := rs.SaveRun(ctx, r); err != nil {
		t.Fatalf("SaveRun: %v", err)
	}
	if err := ns.SetLastRun(card.ID, runID, ""); err != nil {
		t.Fatalf("SetLastRun: %v", err)
	}
	c, _ := epDispatcher(t, dir, ns, nil, nil, Hooks{})

	if got := c.promoteIfOrphaned(ctx, rs, r); got != store.RunStatusFailedResumable {
		t.Fatalf("promoteIfOrphaned = %q; want failed_resumable", got)
	}

	got := epAutoComments(t, ns, card.ID)
	if len(got) != 1 || !strings.Contains(got[0].Body, "failed (resumable)") {
		t.Fatalf("auto-comments = %+v; want one for the failed_resumable the watchdog wrote", got)
	}
	if iss, _ := ns.Get(card.ID); iss.LastRunStatus != "failed_resumable" {
		t.Errorf("last run result = %q; want failed_resumable", iss.LastRunStatus)
	}
}

// A card deleted under the writer is nothing to write to: the attempt still ends
// and the actor is still told, with the engine's own result.
func TestRunWorkerStillReportsTheEndWhenTheCardWasDeleted(t *testing.T) {
	dir := t.TempDir()
	ns := epBoard(t, dir)
	card := epCard(t, ns, native.StateReady)
	const runID = "ep-board-gone"
	runner := &StubRunner{Handler: func(context.Context, DispatchSpec) error {
		epWriteRun(t, dir, runID, card, store.RunStatusFinished)
		// The card disappears under the writer.
		if err := ns.Delete(card.ID); err != nil {
			t.Errorf("Delete: %v", err)
		}
		return nil
	}}
	c, ws := epDispatcher(t, dir, ns, nil, runner, Hooks{})
	wsPath, _, err := ws.CreateForRun(card.ID, runID)
	if err != nil {
		t.Fatalf("CreateForRun: %v", err)
	}
	c.runWorker(context.Background(), hookLifecycleEntry(card.ID, runID, wsPath), false, DispatchSpec{RunID: runID, WorkspacePath: wsPath})
	if cmd := popRunFinished(t, c); cmd.err != nil {
		t.Fatalf("cmdRunFinished.err = %v; the board write must not change the outcome", cmd.err)
	}
}

// Sequence В of the architecture: `iterion resume` (point 8) and the Awaiting
// input pass of a running dispatcher (point 5) write the same finished episode
// from two stores of one board folder while the studio's REST route adds an
// operator's comment through a third. One auto-comment, the operator's comment
// kept, the result written — read from disk.
func TestResumeAndReconcileParkedWriteOneFinishedEpisodeWhileAnOperatorComments(t *testing.T) {
	dir := t.TempDir()
	boardDir := filepath.Join(dir, "dispatcher")
	dispatcherStore := epBoard(t, dir) // the dispatcher's own store
	card := epCard(t, dispatcherStore, native.StateAwaitingInput)
	if _, err := dispatcherStore.Claim(card.ID, "test-host-1"); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	const runID = "ep-two-writers"
	epWriteRun(t, dir, runID, card, store.RunStatusFinished)
	if err := dispatcherStore.SetLastRun(card.ID, runID, ""); err != nil {
		t.Fatalf("SetLastRun: %v", err)
	}
	if err := dispatcherStore.SetAwaitingInput(card.ID, true); err != nil {
		t.Fatalf("SetAwaitingInput: %v", err)
	}
	c, _ := epDispatcher(t, dir, dispatcherStore, nil, nil, Hooks{})

	// The `iterion resume` process: its own run store, its own board store
	// opened from disk by the step's registry.
	resumeRuns, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	resumeBoards := episode.NewLocalBoards()
	t.Cleanup(resumeBoards.Close)
	resumeStep := episode.NewLocalStep(resumeRuns, dir, resumeBoards, nil)

	// The studio's REST route: a third store on the same folder.
	studioStore, err := native.NewStore(boardDir)
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = studioStore.Close() })

	start := make(chan struct{})
	done := make(chan struct{}, 3)
	go func() { <-start; resumeStep.Record(context.Background(), runID); done <- struct{}{} }()
	go func() { <-start; c.reconcileParked(context.Background()); done <- struct{}{} }()
	go func() {
		<-start
		if _, _, err := studioStore.AddComment(card.ID, "operator", "looks good, thanks"); err != nil {
			t.Errorf("operator comment: %v", err)
		}
		done <- struct{}{}
	}()
	close(start)
	for i := 0; i < 3; i++ {
		<-done
	}

	disk, err := native.NewStore(boardDir)
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	defer func() { _ = disk.Close() }()
	got, err := disk.Get(card.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	var auto, operator int
	for _, cm := range got.Comments {
		switch {
		case cm.Author == "iterion" && cm.Episode != "":
			auto++
		case cm.Author == "operator" && cm.Body == "looks good, thanks":
			operator++
		}
	}
	if auto != 1 || operator != 1 {
		t.Fatalf("comments = %+v; want exactly one auto-comment and the operator's comment", got.Comments)
	}
	if got.LastRunStatus != "finished" {
		t.Errorf("last run result = %q; want finished", got.LastRunStatus)
	}
}
