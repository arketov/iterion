package dispatcher

import (
	"context"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/activeclock"
)

// A run silent only because the host slept is not stalled: the silence counts
// from the wake (2026-11-24: the reaper cancelled a feature-impl run the
// instant a laptop woke from a 17h sleep, atomic_lag=17h23m).
func TestReconcileStalled_HostSleepIsNotAStall(t *testing.T) {
	t.Cleanup(activeclock.ResetSimulationForTest)
	ft := newFakeTracker()
	c := newTestDispatcher(t, &StubRunner{}, ft, time.Hour)
	cfg := c.cfg.Load()
	cfg.Stall.TimeoutMS = new(60_000) // one minute

	runCtx, cancel := context.WithCancelCause(context.Background())
	silentSince := time.Now().Add(-17 * time.Hour)
	entry := &runningEntry{
		IssueID: "fake:1", Identifier: "fake#1", RunID: "r1", Cancel: cancel,
		StartedAt: silentSince, LastEventAt: silentSince,
	}
	entry.touchEvent(silentSince)
	c.state.running["fake:1"] = entry

	activeclock.SimulateSleepForTest(17 * time.Hour) // the host slept through the silence
	c.reconcileStalled(context.Background(), cfg)
	if runCtx.Err() != nil {
		t.Fatal("a run silent only across a host sleep was reaped as stalled")
	}
	if !entry.CancelIssuedAt.IsZero() {
		t.Fatal("cancel issued for a run silent only across a host sleep")
	}
}
