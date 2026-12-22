package runview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/gittest"
	"github.com/arketov/iterion/pkg/dispatcher/episode"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/store"
)

// The studio's write points of the board outcome (points 1, 2, 3, 7, 9): each
// leaves the run's task with exactly one auto-comment per episode and, for an
// ending, the result.

// outcomeBoard opens the board folder beside the runs folder dir, the way the
// studio has it open, and closes it with the test.
func outcomeBoard(t *testing.T, dir string) *native.Store {
	t.Helper()
	board, err := native.NewStore(episode.BoardDir(dir))
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = board.Close() })
	return board
}

// outcomeCard makes a card whose last run is runID.
func outcomeCard(t *testing.T, board *native.Store, runID string) *native.Issue {
	t.Helper()
	card, err := board.Create(native.Issue{Title: "card " + runID, State: native.StateReady})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := board.SetLastRun(card.ID, runID, ""); err != nil {
		t.Fatalf("SetLastRun: %v", err)
	}
	return card
}

// outcomeSeed leaves a run record behind the way an earlier process would: in
// status, tied to card (nil: tied to nothing), stamped with its last-update
// instant.
func outcomeSeed(t *testing.T, dir, runID string, card *native.Issue, status store.RunStatus, updated time.Time) {
	t.Helper()
	ctx := context.Background()
	st, err := store.New(dir, store.WithLogger(iterlog.Nop()))
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	if _, err := st.CreateRun(ctx, runID, "wf", nil); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if status.RequiresResumeAnswers() || status == store.RunStatusFailedResumable {
		if err := st.SaveCheckpoint(ctx, runID, &store.Checkpoint{NodeID: "n1"}); err != nil {
			t.Fatalf("SaveCheckpoint: %v", err)
		}
	}
	if status != store.RunStatusRunning {
		if err := st.UpdateRunStatus(ctx, runID, status, ""); err != nil {
			t.Fatalf("UpdateRunStatus: %v", err)
		}
	}
	r, err := st.LoadRun(ctx, runID)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if card != nil {
		r.Source = &store.RunSource{Kind: store.RunSourceKindDispatcher, IssueID: card.ID}
	}
	r.UpdatedAt = updated
	r.CreatedAt = updated.Add(-time.Hour)
	if r.Status.IsTerminal() {
		r.FinishedAt = &updated
	}
	if err := st.SaveRun(ctx, r); err != nil {
		t.Fatalf("SaveRun: %v", err)
	}
}

// outcomeCardOnDisk reads the card from disk with a store of its own, so a
// write another store made is seen without waiting for a watcher.
func outcomeCardOnDisk(t *testing.T, dir, cardID string) *native.Issue {
	t.Helper()
	ns, err := native.NewStore(episode.BoardDir(dir))
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	defer func() { _ = ns.Close() }()
	iss, err := ns.Get(cardID)
	if err != nil {
		t.Fatalf("Get %s: %v", cardID, err)
	}
	return iss
}

func outcomeStop(t *testing.T, svc *Service) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		svc.Stop(ctx)
	})
}

func outcomeBot(t *testing.T) string {
	t.Helper()
	botPath := filepath.Join(t.TempDir(), "demo.bot")
	if err := os.WriteFile(botPath, []byte("workflow demo:\n  entry: done\n"), 0o600); err != nil {
		t.Fatalf("write bot: %v", err)
	}
	return botPath
}

// Point 1: a run that ends in the studio's own process leaves its task one
// comment and the result, with nobody reading the event bus.
func TestEpisodeInProcessRunWritesOneCommentAndTheResultOnItsTask(t *testing.T) {
	dir := t.TempDir()
	board := outcomeBoard(t, dir)
	const runID = "ep-launch"
	card := outcomeCard(t, board, runID)
	svc, err := NewService(dir, WithLogger(iterlog.Nop()), WithWorkDir(gittest.SourceRepo(t)), WithEpisodeBoard(board.Root(), board))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	outcomeStop(t, svc)

	res, err := svc.Launch(context.Background(), LaunchSpec{
		FilePath: outcomeBot(t), RunID: runID,
		SourceRef: &store.RunSource{Kind: store.RunSourceKindDispatcher, IssueID: card.ID},
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	<-res.Done

	got, err := board.Get(card.ID)
	if err != nil {
		t.Fatal(err)
	}
	run, err := svc.store.LoadRun(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	ep, _ := episode.Of(run)
	if len(got.Comments) != 1 {
		t.Fatalf("comments = %+v; want exactly one", got.Comments)
	}
	c := got.Comments[0]
	if c.Author != episode.Author || c.Episode != ep.Key || c.Body != "Run [ep-launch](/runs/ep-launch) finished." {
		t.Errorf("comment = %+v; want the finished auto-comment of episode %s", c, ep.Key)
	}
	if got.LastRunStatus != "finished" {
		t.Errorf("last run result = %q; want finished", got.LastRunStatus)
	}
}

// Point 1 does not ride the event bus: 300 task runs end through one service
// while every run has a subscriber nobody reads and whose buffer (256) is long
// overrun — each run still has its own comment and result.
func TestEpisodeThreeHundredTaskRunsEachGetTheirOwnCommentWithAnUnreadBusSubscriber(t *testing.T) {
	const runs = 300
	dir := t.TempDir()
	board := outcomeBoard(t, dir)
	svc, err := NewService(dir, WithLogger(iterlog.Nop()), WithWorkDir(gittest.SourceRepo(t)), WithEpisodeBoard(board.Root(), board))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	outcomeStop(t, svc)
	bot := outcomeBot(t)

	cards := make([]*native.Issue, runs)
	done := make([]<-chan struct{}, runs)
	for i := 0; i < runs; i++ {
		runID := fmt.Sprintf("ep300-%03d", i)
		cards[i] = outcomeCard(t, board, runID)
		sub := svc.broker.Subscribe(runID) // never read
		t.Cleanup(sub.Cancel)
		for j := 0; j < 300; j++ {
			svc.broker.Publish(store.Event{RunID: runID, Type: store.EventNodeFinished, NodeID: "flood"})
		}
		res, err := svc.Launch(context.Background(), LaunchSpec{
			FilePath: bot, RunID: runID,
			SourceRef: &store.RunSource{Kind: store.RunSourceKindDispatcher, IssueID: cards[i].ID},
		})
		if err != nil {
			t.Fatalf("Launch %s: %v", runID, err)
		}
		done[i] = res.Done
	}
	for _, d := range done {
		<-d
	}
	for i, card := range cards {
		got, err := board.Get(card.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Comments) != 1 || got.LastRunStatus != "finished" {
			t.Fatalf("run %d: comments = %d, result = %q; want one comment and finished", i, len(got.Comments), got.LastRunStatus)
		}
	}
}

// Point 3: an operator cancel of a run with no process is an ending of the
// task's episode.
func TestEpisodeCancelOfAnInactiveRunRecordsTheCancellation(t *testing.T) {
	for _, from := range []store.RunStatus{store.RunStatusFailedResumable, store.RunStatusPausedWaitingHuman} {
		t.Run(string(from), func(t *testing.T) {
			dir := t.TempDir()
			board := outcomeBoard(t, dir)
			runID := "ep-cancel-" + string(from)
			card := outcomeCard(t, board, runID)
			outcomeSeed(t, dir, runID, card, from, time.Now().UTC())
			svc, err := NewService(dir, WithLogger(iterlog.Nop()), WithRecoveryPassive(), WithEpisodeBoard(board.Root(), board))
			if err != nil {
				t.Fatalf("NewService: %v", err)
			}
			outcomeStop(t, svc)

			if cancelled, err := svc.CancelInactive(runID); err != nil || !cancelled {
				t.Fatalf("CancelInactive = %v, %v", cancelled, err)
			}
			got, err := board.Get(card.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.LastRunStatus != "cancelled" {
				t.Errorf("last run result = %q; want cancelled", got.LastRunStatus)
			}
			var cancelledComments int
			for _, c := range got.Comments {
				if c.Author == episode.Author && c.Episode != "" {
					cancelledComments++
				}
			}
			if cancelledComments != 1 {
				t.Errorf("auto-comments = %+v; want exactly one (the cancellation)", got.Comments)
			}
		})
	}
}

// Point 7: the studio's orphan sweep writes a status, and the status gets its
// comment right then — not only at the next start.
func TestEpisodeOrphanSweepCommentsTheStatusItWrote(t *testing.T) {
	dir := t.TempDir()
	board := outcomeBoard(t, dir)
	const runID = "ep-orphan"
	card := outcomeCard(t, board, runID)
	outcomeSeed(t, dir, runID, card, store.RunStatusRunning, time.Now().UTC().Add(-time.Hour))
	svc, err := NewService(dir, WithLogger(iterlog.Nop()), WithRecoveryPassive(), WithEpisodeBoard(board.Root(), board))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	outcomeStop(t, svc)
	if got, _ := board.Get(card.ID); len(got.Comments) != 0 {
		t.Fatalf("a recovery-passive service wrote %d comment(s) before any sweep", len(got.Comments))
	}

	svc.reconcileOrphans(context.Background())

	got, err := board.Get(card.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Comments) != 1 || got.LastRunStatus != string(store.RunStatusFailed) {
		t.Fatalf("after the sweep: comments = %+v, result = %q; want one comment and failed", got.Comments, got.LastRunStatus)
	}
}

// Point 9 in the studio: a write point that fell over after the end is made
// good by the next start, while the episode is inside the 15-minute window.
func TestEpisodeStartReconcileWritesWhatARunWriterMissedInsideTheWindowOnly(t *testing.T) {
	for _, tc := range []struct {
		name string
		ago  time.Duration
		want int
	}{
		{"restarted after five minutes", 5 * time.Minute, 1},
		{"restarted after twenty minutes", 20 * time.Minute, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			seedBoard, err := native.NewStore(episode.BoardDir(dir))
			if err != nil {
				t.Fatal(err)
			}
			const runID = "ep-missed"
			card := outcomeCard(t, seedBoard, runID)
			if err := seedBoard.Close(); err != nil {
				t.Fatal(err)
			}
			outcomeSeed(t, dir, runID, card, store.RunStatusFinished, time.Now().UTC().Add(-tc.ago))

			// No registered store: the service opens the board folder beside
			// its runs folder itself.
			svc, err := NewService(dir, WithLogger(iterlog.Nop()))
			if err != nil {
				t.Fatalf("restart: %v", err)
			}
			svc.Stop(context.Background())

			got := outcomeCardOnDisk(t, dir, card.ID)
			if len(got.Comments) != tc.want {
				t.Fatalf("comments = %+v; want %d", got.Comments, tc.want)
			}
			if tc.want == 1 && got.LastRunStatus != "finished" {
				t.Errorf("last run result = %q; want finished", got.LastRunStatus)
			}
			if tc.want == 0 && got.LastRunStatus != "" {
				t.Errorf("last run result = %q for an episode outside the window; want none", got.LastRunStatus)
			}
		})
	}
}

// The reconcile runs after the orphan recovery, so the status the recovery
// itself wrote has its comment too, and a second start adds nothing.
func TestEpisodeStartReconcileCommentsTheStatusTheOrphanRecoveryWroteAndTwoStartsAreHarmless(t *testing.T) {
	dir := t.TempDir()
	board := outcomeBoard(t, dir)
	const runID = "ep-recovered"
	card := outcomeCard(t, board, runID)
	outcomeSeed(t, dir, runID, card, store.RunStatusRunning, time.Now().UTC().Add(-time.Hour))

	for i := 0; i < 2; i++ {
		svc, err := NewService(dir, WithLogger(iterlog.Nop()), WithEpisodeBoard(board.Root(), board))
		if err != nil {
			t.Fatalf("start %d: %v", i+1, err)
		}
		svc.Stop(context.Background())
	}
	got, err := board.Get(card.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Comments) != 1 {
		t.Fatalf("comments after two starts = %+v; want exactly one", got.Comments)
	}
	if got.LastRunStatus != string(store.RunStatusFailed) {
		t.Errorf("last run result = %q; want the recovery's failed", got.LastRunStatus)
	}
}

// A recovery-passive start touches no store, the board included.
func TestEpisodeStartReconcileIsSkippedWhenRecoveryIsPassive(t *testing.T) {
	dir := t.TempDir()
	board := outcomeBoard(t, dir)
	const runID = "ep-passive"
	card := outcomeCard(t, board, runID)
	outcomeSeed(t, dir, runID, card, store.RunStatusFinished, time.Now().UTC())
	svc, err := NewService(dir, WithLogger(iterlog.Nop()), WithRecoveryPassive(), WithEpisodeBoard(board.Root(), board))
	if err != nil {
		t.Fatal(err)
	}
	svc.Stop(context.Background())
	if got, _ := board.Get(card.ID); len(got.Comments) != 0 {
		t.Fatalf("a recovery-passive start wrote %d comment(s)", len(got.Comments))
	}
}

// With no board folder nothing is written and the folder is not created.
func TestEpisodeNoBoardFolderWritesNothingAndCreatesNoFolder(t *testing.T) {
	dir := t.TempDir()
	card := &native.Issue{ID: "native:no-such-board"}
	outcomeSeed(t, dir, "ep-noboard", card, store.RunStatusFinished, time.Now().UTC())
	svc, err := NewService(dir, WithLogger(iterlog.Nop()))
	if err != nil {
		t.Fatal(err)
	}
	outcomeStop(t, svc)
	svc.recordEpisode("ep-noboard")
	if _, err := os.Stat(episode.BoardDir(dir)); !os.IsNotExist(err) {
		t.Fatalf("the board folder was created (stat err = %v)", err)
	}
}

// A run with no task, or with a foreign tracker's task, is left alone.
func TestEpisodeRunsWithoutANativeTaskWriteNothing(t *testing.T) {
	dir := t.TempDir()
	board := outcomeBoard(t, dir)
	bystander := outcomeCard(t, board, "ep-bystander")
	outcomeSeed(t, dir, "ep-notask", nil, store.RunStatusFinished, time.Now().UTC())
	outcomeSeed(t, dir, "ep-github", &native.Issue{ID: "github:acme/repo#9"}, store.RunStatusFinished, time.Now().UTC())
	svc, err := NewService(dir, WithLogger(iterlog.Nop()), WithRecoveryPassive(), WithEpisodeBoard(board.Root(), board))
	if err != nil {
		t.Fatal(err)
	}
	outcomeStop(t, svc)
	svc.recordEpisode("ep-notask")
	svc.recordEpisode("ep-github")
	if got, _ := board.Get(bystander.ID); len(got.Comments) != 0 || got.LastRunStatus != "" {
		t.Fatalf("a bystander card was written: %+v", got)
	}
}

// A write that fails changes nothing the run or the operator sees: the cancel
// still succeeds and the run is cancelled.
func TestEpisodeAFailingWriteDoesNotChangeTheRunsStatusOrTheCallersResult(t *testing.T) {
	dir := t.TempDir()
	board := outcomeBoard(t, dir)
	const runID = "ep-failing"
	card := outcomeCard(t, board, runID)
	outcomeSeed(t, dir, runID, card, store.RunStatusFailedResumable, time.Now().UTC())

	// A service whose board folder cannot be opened: board.json is garbage.
	if err := os.WriteFile(filepath.Join(episode.BoardDir(dir), "board.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(dir, WithLogger(iterlog.Nop()), WithRecoveryPassive())
	if err != nil {
		t.Fatal(err)
	}
	outcomeStop(t, svc)

	if cancelled, err := svc.CancelInactive(runID); err != nil || !cancelled {
		t.Fatalf("CancelInactive = %v, %v; a failing outcome write must not reach the caller", cancelled, err)
	}
	r, err := svc.store.LoadRun(context.Background(), runID)
	if err != nil || r.Status != store.RunStatusCancelled {
		t.Fatalf("run after the cancel = %v (%v); want cancelled", r.Status, err)
	}
}
