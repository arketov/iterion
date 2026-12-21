package runview

import (
	"context"
	"testing"

	"github.com/arketov/iterion/pkg/store"
)

// A detached runner and an in-process run are both Active in the manager, but
// only the in-process one can take an operator pause. The summary and the
// snapshot header carry that difference so the studio offers Pause only where
// POST /api/runs/{id}/pause can succeed.
func TestSummarizePausableInProcessOnly(t *testing.T) {
	svc, native, _ := newLiveEventsService(t)
	ctx := context.Background()
	for _, id := range []string{"inproc", "detached", "foreign"} {
		if err := seedOriginRun(ctx, native, id, "A", store.LegacyValueFormat, store.RunStatusRunning, 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.manager.Register(ctx, "inproc"); err != nil {
		t.Fatalf("Register: %v", err)
	}
	t.Cleanup(func() { svc.manager.Deregister("inproc") })
	done := make(chan struct{})
	if err := svc.manager.RegisterDetached("detached", 4242, func() {}, done); err != nil {
		t.Fatalf("RegisterDetached: %v", err)
	}
	t.Cleanup(func() { svc.manager.Deregister("detached") })

	for _, c := range []struct {
		id               string
		active, pausable bool
	}{
		{"inproc", true, true},
		{"detached", true, false},
		{"foreign", false, false},
	} {
		r, err := native.LoadRun(ctx, c.id)
		if err != nil {
			t.Fatal(err)
		}
		got := svc.summarize(r)
		if got.Active != c.active || got.Pausable != c.pausable {
			t.Errorf("%s summary active/pausable = %v/%v, want %v/%v", c.id, got.Active, got.Pausable, c.active, c.pausable)
		}
		snap, err := svc.SnapshotCtx(ctx, c.id)
		if err != nil {
			t.Fatal(err)
		}
		if snap.Run.Pausable != c.pausable {
			t.Errorf("%s snapshot pausable = %v, want %v", c.id, snap.Run.Pausable, c.pausable)
		}
	}
}
