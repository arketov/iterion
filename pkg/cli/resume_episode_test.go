package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/arketov/iterion/internal/clitest"
	"github.com/arketov/iterion/pkg/cli"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/store"
)

// resumeEpisodeRun leaves a paused_operator run (checkpoint at the entry's done
// node) tied to a card of the board beside storeDir, ready for `iterion resume`.
// boardFirst false leaves no board folder; the card id is then a made-up one.
func resumeEpisodeRun(t *testing.T, storeDir, runID string, boardFirst bool) (cardID string) {
	t.Helper()
	ctx := context.Background()
	cardID = "native:no-board"
	if boardFirst {
		ns, err := native.NewStore(filepath.Join(storeDir, "dispatcher"))
		if err != nil {
			t.Fatal(err)
		}
		card, err := ns.Create(native.Issue{Title: "resumed", State: native.StateAwaitingInput})
		if err != nil {
			t.Fatal(err)
		}
		if err := ns.SetLastRun(card.ID, runID, ""); err != nil {
			t.Fatal(err)
		}
		if err := ns.Close(); err != nil {
			t.Fatal(err)
		}
		cardID = card.ID
	}
	s, err := store.New(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRun(ctx, runID, "operator_resume", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCheckpoint(ctx, runID, &store.Checkpoint{NodeID: "done"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRunStatus(ctx, runID, store.RunStatusPausedOperator, "paused by operator"); err != nil {
		t.Fatal(err)
	}
	r, err := s.LoadRun(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Source = &store.RunSource{Kind: store.RunSourceKindDispatcher, IssueID: cardID}
	if err := s.SaveRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	return cardID
}

// Point 8: `iterion resume` writes the episode its engine ended in onto the
// run's task — one comment and the result — with the output and the exit code
// of a plain resume.
func TestResume_recordsTheEpisodeItEndedInOnTheRunsTask(t *testing.T) {
	hermeticSandbox(t)
	ctx := context.Background()
	dir := t.TempDir()
	botPath := writeFixture(t, dir, "operator.bot", `
workflow operator_resume:
  entry: done
`)
	storeDir := filepath.Join(dir, "store")
	const runID = "resume-episode"
	cardID := resumeEpisodeRun(t, storeDir, runID, true)

	p, _ := clitest.NewTestPrinter(cli.OutputHuman)
	if err := cli.RunResumeWithFile(ctx, botPath, cli.ResumeOptions{RunID: runID, StoreDir: storeDir}, p); err != nil {
		t.Fatalf("resume: %v", err)
	}

	// Read the card from disk with a store of our own: the command wrote
	// through its own.
	ns, err := native.NewStore(filepath.Join(storeDir, "dispatcher"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ns.Close() }()
	card, err := ns.Get(cardID)
	if err != nil {
		t.Fatal(err)
	}
	if len(card.Comments) != 1 {
		t.Fatalf("comments = %+v; want exactly one", card.Comments)
	}
	c := card.Comments[0]
	if c.Author != "iterion" || c.Body != "Run [resume-episo](/runs/resume-episode) finished." || c.Episode == "" {
		t.Errorf("comment = %+v; want the finished auto-comment with an episode key", c)
	}
	if card.LastRunStatus != "finished" {
		t.Errorf("last run result = %q; want finished", card.LastRunStatus)
	}
}

// A failing outcome write — here a board that cannot even be opened — is a
// warning: the resume still succeeds and the run is still finished.
func TestResume_aFailingOutcomeWriteChangesNeitherTheExitCodeNorTheRun(t *testing.T) {
	hermeticSandbox(t)
	ctx := context.Background()
	dir := t.TempDir()
	botPath := writeFixture(t, dir, "operator.bot", `
workflow operator_resume:
  entry: done
`)
	storeDir := filepath.Join(dir, "store")
	const runID = "resume-episode-fail"
	resumeEpisodeRun(t, storeDir, runID, true)
	if err := os.WriteFile(filepath.Join(storeDir, "dispatcher", "board.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	p, _ := clitest.NewTestPrinter(cli.OutputHuman)
	if err := cli.RunResumeWithFile(ctx, botPath, cli.ResumeOptions{RunID: runID, StoreDir: storeDir}, p); err != nil {
		t.Fatalf("resume with a broken board: %v; the write failure must not reach the exit code", err)
	}
	s, err := store.New(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := s.LoadRun(ctx, runID); err != nil || r.Status != store.RunStatusFinished {
		t.Fatalf("run after the resume = %v (%v); want finished", r.Status, err)
	}
}
