package runtime

import (
	"context"
	"errors"
	"testing"

	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/dsl/parser/parsertest"
	"github.com/arketov/iterion/pkg/store"
)

// A recovery pause and a review gate pause ask no answerer: their event carries
// nothing of an escalation.
func TestRecoveryAndReviewPauses_CarryNoEscalation(t *testing.T) {
	const reviewBot = `
schema v:
  decision: string

human gate:
  interaction: review
  model: "test-model"
  output: v

workflow wf:
  entry: gate
  gate -> done when "decision == 'approved'"
  gate -> fail
`
	cases := map[string]func(t *testing.T, s store.RunStore) *Engine{
		"recovery": func(_ *testing.T, s store.RunStore) *Engine {
			exec := &flakyExecutor{target: "agent_a", failErr: &RuntimeError{Code: ErrCodeBudgetExceeded}, failures: 99}
			return New(newRecoveryWorkflow(), s, exec, WithRecoveryDispatch(
				func(context.Context, error, func(ErrorCode) int) (RecoveryAction, ErrorCode) {
					return RecoveryAction{Kind: RecoveryPauseForHuman, Reason: "budget exhausted"}, ErrCodeBudgetExceeded
				}))
		},
		"review": func(t *testing.T, s store.RunStore) *Engine {
			cr := ir.Compile(parsertest.Parse("t.bot", reviewBot).File)
			if cr.Workflow == nil {
				t.Fatalf("compile failed: %+v", cr.Diagnostics)
			}
			return New(cr.Workflow, s, newStubExecutor())
		},
	}
	for name, engine := range cases {
		t.Run(name, func(t *testing.T) {
			s := tmpStore(t)
			if err := engine(t, s).Run(context.Background(), "run", nil); !errors.Is(err, ErrRunPaused) {
				t.Fatalf("run = %v, want a pause", err)
			}
			events, err := s.LoadEvents(context.Background(), "run")
			if err != nil {
				t.Fatal(err)
			}
			pauses := 0
			for _, ev := range events {
				if ev.Type != store.EventHumanInputRequested {
					continue
				}
				pauses++
				for _, key := range []string{
					"escalated_by_answerer", "handoff_reason", "question_key", "chain_depth", "answerer_model",
					"answer_cost_usd", "context_level", "degraded_reason", "history_truncated", "history_unavailable",
				} {
					if _, present := ev.Data[key]; present {
						t.Errorf("the pause carries %s: %v", key, ev.Data)
					}
				}
			}
			if pauses != 1 {
				t.Errorf("human_input_requested events = %d, want 1", pauses)
			}
		})
	}
}
