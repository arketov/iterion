package model_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

const seamBot = `schema verdict:
  decision: string
  ok: bool

prompt hsys:
  Decide.

agent worker:
  backend: claw
  model: "test/test-model"
  system: hsys
  user: hsys

human gate:
  interaction: llm_or_human
  model: "test/claude-haiku-4-5"
  system: hsys
  output: verdict

workflow w:
  worktree: none
  sandbox: none
  entry: worker
  worker -> gate
  gate -> done
`

func seam(t *testing.T) (*answererstand.Rig, *answererstand.Provider, *model.ClawExecutor) {
	t.Helper()
	answererstand.NoNetwork(t)
	provider := &answererstand.Provider{}
	rig, err := answererstand.NewRig(seamBot, t.TempDir(), provider)
	if err != nil {
		t.Fatal(err)
	}
	return rig, provider, rig.Executor()
}

func midStep(rig *answererstand.Rig, mode ir.InteractionMode) model.AnswerRequest {
	return model.AnswerRequest{
		RunID:     "run",
		Node:      rig.Workflow.Nodes["worker"],
		Mode:      mode,
		Questions: map[string]any{delegate.AskUserQuestionKey: "which database?"},
		Model:     answererstand.ModelSpec,
	}
}

func TestAnswer_MidStepOutcomes(t *testing.T) {
	for name, tc := range map[string]struct {
		mode    ir.InteractionMode
		model   string
		reply   map[string]any
		fail    error
		outcome model.AnswerOutcome
	}{
		"answered":             {mode: ir.InteractionLLM, model: answererstand.ModelSpec, outcome: model.AnswerAnswered},
		"handed to a person":   {mode: ir.InteractionLLMOrHuman, model: answererstand.ModelSpec, reply: map[string]any{delegate.AskUserQuestionKey: "", "needs_human_input": true}, outcome: model.AnswerNeedsHuman},
		"llm never hands over": {mode: ir.InteractionLLM, model: answererstand.ModelSpec, reply: map[string]any{delegate.AskUserQuestionKey: "a", "needs_human_input": true}, outcome: model.AnswerAnswered},
		"provider refuses":     {mode: ir.InteractionLLM, model: answererstand.ModelSpec, fail: errors.New("refused"), outcome: model.AnswerFailed},
		"no model named":       {mode: ir.InteractionLLM, outcome: model.AnswerFailed},
	} {
		t.Run(name, func(t *testing.T) {
			rig, provider, ex := seam(t)
			provider.Reply = func(_ int, fields map[string]string) (map[string]any, error) {
				if tc.fail != nil {
					return nil, tc.fail
				}
				if tc.reply != nil {
					return tc.reply, nil
				}
				return answererstand.DefaultReply(fields), nil
			}
			req := midStep(rig, tc.mode)
			req.Model = tc.model
			req.Level = ir.InteractionContextDigest
			got := ex.Answer(context.Background(), req)
			if got.Outcome != tc.outcome {
				t.Fatalf("outcome = %q (%v), want %q", got.Outcome, got.Err, tc.outcome)
			}
			if got.Level != ir.InteractionContextDigest {
				t.Errorf("level = %v, want the configured one", got.Level)
			}
			switch got.Outcome {
			case model.AnswerFailed:
				if got.Err == nil || !strings.Contains(got.Err.Error(), `interaction LLM for node "worker"`) || got.HandoffReason != store.HandoffAnswererFailed || got.Answers != nil {
					t.Errorf("failure = %+v", got)
				}
			default:
				if got.Spend["_tokens"] != 15 || got.Model != answererstand.ModelSpec || got.HandoffReason != "" {
					t.Errorf("result = %+v", got)
				}
				if _, reserved := got.Answers["_tokens"]; reserved {
					t.Errorf("the bill is among the answers: %v", got.Answers)
				}
			}
		})
	}
}

func TestAnswer_HumanNodeSplitsTheBillFromTheAnswers(t *testing.T) {
	rig, provider, ex := seam(t)
	gate := rig.Workflow.Nodes["gate"].(*ir.HumanNode)
	written := *gate
	written.Model = ""
	got := ex.Answer(context.Background(), model.AnswerRequest{
		RunID: "run", Node: &written, Mode: ir.InteractionLLMOrHuman,
		Questions: map[string]any{"ctx": "x"}, FallbackModel: answererstand.ModelSpec,
	})
	if got.Outcome != model.AnswerAnswered || got.Model != answererstand.ModelSpec {
		t.Fatalf("result = %+v", got)
	}
	if len(got.Answers) != 2 || got.Answers["decision"] != "answer to decision" || got.Answers["ok"] != false {
		t.Errorf("answers = %v", got.Answers)
	}
	if got.Spend["_tokens"] != 15 {
		t.Errorf("spend = %v", got.Spend)
	}
	if written.Model != "" {
		t.Errorf("the node was rewritten: model = %q", written.Model)
	}
	if requests := provider.Requests(); len(requests) != 1 || requests[0].Model != "test-model" {
		t.Errorf("requests = %v", requests)
	}
}

func TestAnswer_ReportsTheCostOfEachCall(t *testing.T) {
	rig, _, ex := seam(t)
	gate := rig.Workflow.Nodes["gate"].(*ir.HumanNode)
	mid := midStep(rig, ir.InteractionLLM)
	mid.Model = gate.Model
	for name, req := range map[string]model.AnswerRequest{
		"mid-step": mid,
		"human":    {RunID: "run", Node: gate, Mode: gate.Interaction, Questions: map[string]any{"ctx": "x"}, Model: gate.Model},
	} {
		var calls []model.AnswerCall
		req.OnCall = func(c model.AnswerCall) { calls = append(calls, c) }
		got := ex.Answer(context.Background(), req)
		if got.Outcome != model.AnswerAnswered {
			t.Fatalf("%s: outcome = %q (%v)", name, got.Outcome, got.Err)
		}
		if len(calls) != 1 || calls[0].Unreported || math.Abs(calls[0].CostUSD-got.CostUSD()) > 1e-12 {
			t.Errorf("%s: calls = %+v, total = %v", name, calls, got.CostUSD())
		}
	}
}

func TestAnswer_CancellationReturnsPromptly(t *testing.T) {
	rig, provider, ex := seam(t)
	ctx, cancel := context.WithCancel(context.Background())
	provider.Reply = func(int, map[string]string) (map[string]any, error) {
		cancel()
		return nil, ctx.Err()
	}
	got := ex.Answer(ctx, midStep(rig, ir.InteractionLLM))
	if got.Outcome != model.AnswerFailed || !errors.Is(got.Err, context.Canceled) {
		t.Fatalf("result = %+v", got)
	}
}

func TestAssessFork_AQuestionWithoutAConversationIsNoTranscript(t *testing.T) {
	rig, provider, ex := seam(t)
	req := midStep(rig, ir.InteractionLLM)
	req.Session.Backend = delegate.BackendClaw
	first, second := ex.AssessFork(context.Background(), req), ex.AssessFork(context.Background(), req)
	if first != second || first.Reason != store.DegradedNoTranscript {
		t.Errorf("assessment = %+v then %+v", first, second)
	}
	if got := len(provider.Requests()); got != 0 {
		t.Errorf("model calls = %d", got)
	}
}
