package runtime

import (
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/activeclock"
	"github.com/arketov/iterion/pkg/dsl/ir"
	iterlog "github.com/arketov/iterion/pkg/log"
)

// A host sleep is not run time: a laptop that slept overnight must not wake to
// a run failed on max_duration (2026-11-24: a feature-impl run "worked" 17.5h
// of a 4h budget while the machine slept, then failed on wake).
func TestBudgetDurationExcludesHostSleep(t *testing.T) {
	b := newSharedBudget(&ir.Budget{MaxDuration: "1h"}, iterlog.New(iterlog.LevelError, nil))
	if b == nil {
		t.Fatal("no budget built for max_duration 1h")
	}
	t.Cleanup(activeclock.ResetSimulationForTest)
	activeclock.SimulateSleepForTest(3 * time.Hour)
	for _, r := range b.Check() {
		if r.dimension == "duration" && (r.exceeded || r.hardLimited || r.warning) {
			t.Fatalf("duration check after a 3h sleep on a 1h budget = %+v, want untouched", r)
		}
	}
	if rem, bounded := b.RemainingDuration(); !bounded || rem < 59*time.Minute {
		t.Fatalf("RemainingDuration after a 3h sleep = %s (bounded %v), want about 1h", rem, bounded)
	}
}
