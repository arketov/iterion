package alert

import (
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/store"
)

// A pause that hands a question to a person is a wait like any other: the
// escalation's fields do not turn it into a stall.
func TestNoStallWhilePausedOnAnEscalation(t *testing.T) {
	base := time.Now()
	clock := base
	m := NewManager(WithStallTimeout(5*time.Minute), WithSinks(&captureSink{}))
	m.now = func() time.Time { return clock }

	m.Observe(store.Event{RunID: "r1", Type: store.EventNodeStarted, NodeID: "worker", Timestamp: base})
	m.Observe(store.Event{RunID: "r1", Type: store.EventHumanInputRequested, NodeID: "worker", Timestamp: base.Add(time.Second),
		Data: map[string]any{"escalated_by_answerer": true, "handoff_reason": store.HandoffAnswererFailed, "answer_cost_usd": 0.1}})

	clock = base.Add(30 * time.Minute)
	if fired := m.checkStalls(clock); len(fired) != 0 {
		t.Fatalf("escalation pause flagged as stalled: %+v", fired)
	}
}
