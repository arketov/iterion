package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/store"
)

func reconcileSeed(t *testing.T, storeDir string, ago time.Duration) (ns *native.Store, cardID string) {
	t.Helper()
	ctx := context.Background()
	ns, err := native.NewStore(filepath.Join(storeDir, "dispatcher"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ns.Close() })
	card, err := ns.Create(native.Issue{Title: "missed", State: native.StateInProgress})
	if err != nil {
		t.Fatal(err)
	}
	const runID = "reconcile-run"
	if err := ns.SetLastRun(card.ID, runID, ""); err != nil {
		t.Fatal(err)
	}
	s, err := store.New(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRun(ctx, runID, "wf", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRunStatus(ctx, runID, store.RunStatusFinished, ""); err != nil {
		t.Fatal(err)
	}
	r, err := s.LoadRun(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-ago)
	r.Source = &store.RunSource{Kind: store.RunSourceKindDispatcher, IssueID: card.ID}
	r.UpdatedAt, r.FinishedAt = at, &at
	if err := s.SaveRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	return ns, card.ID
}

// Point 9 for `iterion dispatch`: what a stopped writer missed is written when
// the process starts, inside the 15-minute window.
func TestReconcileEpisodesAtStartWritesAMissedEpisodeOfTheLastFiveMinutes(t *testing.T) {
	storeDir := t.TempDir()
	ns, cardID := reconcileSeed(t, storeDir, 5*time.Minute)
	reconcileEpisodesAtStart(context.Background(), storeDir, ns, iterlog.Nop())
	reconcileEpisodesAtStart(context.Background(), storeDir, ns, iterlog.Nop()) // a second start is harmless
	card, err := ns.Get(cardID)
	if err != nil {
		t.Fatal(err)
	}
	if len(card.Comments) != 1 || card.LastRunStatus != "finished" {
		t.Fatalf("comments = %+v, result = %q; want one comment and finished", card.Comments, card.LastRunStatus)
	}
}

func TestReconcileEpisodesAtStartLeavesAnEpisodeOlderThanTheWindowAlone(t *testing.T) {
	storeDir := t.TempDir()
	ns, cardID := reconcileSeed(t, storeDir, 20*time.Minute)
	reconcileEpisodesAtStart(context.Background(), storeDir, ns, iterlog.Nop())
	card, err := ns.Get(cardID)
	if err != nil {
		t.Fatal(err)
	}
	if len(card.Comments) != 0 || card.LastRunStatus != "" {
		t.Fatalf("comments = %+v, result = %q; want nothing for a 20-minute-old episode", card.Comments, card.LastRunStatus)
	}
}

// `iterion dispatch` does the pass with and without its HTTP server. The
// workspace root is a file, so RunDispatch stops right after the pass (the
// workspace folder cannot be made) without starting a dispatcher.
func TestRunDispatchWithoutAServerRunsTheStartReconcile(t *testing.T) {
	dir := t.TempDir()
	storeDir := filepath.Join(dir, "store")
	_, cardID := reconcileSeed(t, storeDir, 3*time.Minute)

	notAFolder := filepath.Join(dir, "a-file")
	if err := os.WriteFile(notAFolder, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wf.bot"), []byte("workflow x:\n  done\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "iterion.dispatcher.yaml")
	cfg := "workflow: wf.bot\ntracker:\n  kind: native\nworkspace:\n  root: " + filepath.ToSlash(filepath.Join(notAFolder, "ws")) + "\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ITERION_LOG_LEVEL", "error")

	p := NewPrinter(OutputHuman)
	err := RunDispatch(p, DispatchOptions{ConfigPath: cfgPath, StoreDir: storeDir, NoServer: true})
	if err == nil {
		t.Fatal("RunDispatch returned nil; the workspace root under a file should have stopped it")
	}

	// RunDispatch wrote through a store of its own; read the disk.
	disk, openErr := native.NewStore(filepath.Join(storeDir, "dispatcher"))
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer func() { _ = disk.Close() }()
	card, getErr := disk.Get(cardID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if len(card.Comments) != 1 || card.LastRunStatus != "finished" {
		t.Fatalf("after RunDispatch --no-server: comments = %+v, result = %q; want the missed episode written", card.Comments, card.LastRunStatus)
	}
}
