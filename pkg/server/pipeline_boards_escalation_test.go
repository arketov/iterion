package server

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/store"
)

// A pause that hands a question to a person reads on the pipeline board as an
// ordinary pause: the escalation's fields change nothing on the card.
func TestPipelineBoardPendingReview_ReadsAnEscalationAsAnOrdinaryPause(t *testing.T) {
	review := func(extra map[string]any) PipelineBoardPendingReview {
		env := newPipelineBoardTestEnv(t)
		env.seedRun(t, "run-esc", "esc", store.RunStatusPausedWaitingHuman, func(run *store.Run) {
			run.FilePath = env.botPath
			run.Checkpoint = &store.Checkpoint{NodeID: "gate", InteractionID: "int-esc"}
		})
		data := map[string]any{"interaction_id": "int-esc", "instructions": "Which database?"}
		for k, v := range extra {
			data[k] = v
		}
		if _, err := env.runStore(t).AppendEvent(context.Background(), "run-esc", store.Event{
			Type: store.EventHumanInputRequested, RunID: "run-esc", NodeID: "gate", Timestamp: time.Now().UTC(), Data: data,
		}); err != nil {
			t.Fatalf("AppendEvent: %v", err)
		}
		card := findPipelineCard(t, env.projection(t).Cards, "run:run-esc")
		if len(card.PendingReviews) != 1 {
			t.Fatalf("pending_reviews = %+v", card.PendingReviews)
		}
		got := card.PendingReviews[0]
		got.UpdatedAt = time.Time{}
		return got
	}
	ordinary := review(nil)
	escalated := review(map[string]any{
		"escalated_by_answerer": true, "handoff_reason": store.HandoffLimitCost, "question_key": "k", "chain_depth": 1,
		"answerer_model": "test/test-model", "answer_cost_usd": 0.6, "context_level": "agent",
	})
	if !reflect.DeepEqual(ordinary, escalated) {
		t.Errorf("pending review differs:\n%+v\n%+v", ordinary, escalated)
	}
}
