package runview

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/arketov/iterion/pkg/store"
)

// The tracker is access to the store's snapshots: what an earlier run recorded
// stays listed by a process that itself declines to capture.
func TestWorkspaceTracker_EnvOffStillReadsWhatWasRecorded(t *testing.T) {
	t.Setenv("ITERION_WORKSPACE_TRACK", "")
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspace")
	writeFile(t, ws, "docs/intro.md", "intro v1\n")

	storeDir := filepath.Join(dir, "store")
	st, err := store.New(storeDir)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	const runID = "run-recorded"
	if _, err := st.CreateRun(context.Background(), runID, "linear", nil); err != nil {
		t.Fatalf("create run: %v", err)
	}
	recorder := WorkspaceTrackerFor(storeDir)
	if recorder == nil {
		t.Fatal("WorkspaceTrackerFor = nil for a local store dir")
	}
	if _, err := recorder.Capture(runID, ws, "pre:implement:0"); err != nil {
		t.Fatalf("capture: %v", err)
	}

	t.Setenv("ITERION_WORKSPACE_TRACK", "off")

	reader := WorkspaceTrackerFor(storeDir)
	if reader == nil {
		t.Fatal("WorkspaceTrackerFor = nil with ITERION_WORKSPACE_TRACK=off")
	}
	if _, ok := reader.Resolve(runID, "pre:implement:0"); !ok {
		t.Error("the recorded label does not resolve with ITERION_WORKSPACE_TRACK=off")
	}
	svc, err := NewService(storeDir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	snaps, err := svc.ListWorkspaceSnapshots(context.Background(), runID)
	if err != nil {
		t.Fatalf("ListWorkspaceSnapshots with ITERION_WORKSPACE_TRACK=off: %v", err)
	}
	if len(snaps) != 1 {
		t.Errorf("snapshots listed = %d, want 1", len(snaps))
	}
}

// A host's refusal is not an environment setting: it attaches no tracker, so
// neither a workflow's `on` nor the variable can turn captures on.
func TestWithoutWorkspaceTracking_AttachesNoTracker(t *testing.T) {
	t.Setenv("ITERION_WORKSPACE_TRACK", "on")
	svc, err := NewService(t.TempDir(), WithoutWorkspaceTracking())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	if svc.WorkspaceTracker() != nil {
		t.Error("a service that refuses workspace tracking holds a tracker")
	}
	if tr := WorkspaceTrackerFor(""); tr != nil {
		t.Errorf("WorkspaceTrackerFor without a store dir = %v, want nil", tr)
	}
}
