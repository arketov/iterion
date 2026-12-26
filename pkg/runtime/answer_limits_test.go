package runtime_test

// The path of a question that got no answer: the three ceilings, an answerer
// failure, a hand-over to a person, and the run being stopped meanwhile.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/backend/secretguard"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/runview"
	"github.com/arketov/iterion/pkg/store"
)

// pricedAnswerer costs 5 USD per million input tokens.
const pricedAnswerer = "anthropic/claude-opus-5"

// bill makes every reply of the answerer cost about 5 USD.
func (r *answerRig) bill() {
	r.MoreProviders = []string{"anthropic"}
	r.provider.InputTokens = 1_000_000
}

// timers puts the answer's time ceiling under the test's hand.
func (r *answerRig) timers() *answererstand.Timers {
	ts := &answererstand.Timers{}
	r.EngineOptions = append(r.EngineOptions, runtime.WithAnswererTimer(ts.After))
	return ts
}

func (r *answerRig) pauseRecord() *store.Interaction {
	r.t.Helper()
	var out []*store.Interaction
	for _, i := range r.interactions() {
		if i.Kind != store.InteractionKindAutoAnswer {
			out = append(out, i)
		}
	}
	if len(out) != 1 {
		r.t.Fatalf("pause records = %d, want 1", len(out))
	}
	return out[0]
}

func (r *answerRig) one(typ store.EventType) *store.Event {
	r.t.Helper()
	events := r.events(typ)
	if len(events) != 1 {
		r.t.Fatalf("%s events = %d, want 1", typ, len(events))
	}
	return events[0]
}

func (r *answerRig) checkpoint() *store.Checkpoint {
	r.t.Helper()
	run, err := r.Store.LoadRun(context.Background(), "run")
	if err != nil {
		r.t.Fatal(err)
	}
	if run.Checkpoint == nil {
		r.t.Fatal("the run has no checkpoint")
	}
	return run.Checkpoint
}

func withBudget(bot string, lines ...string) string {
	if len(lines) == 0 {
		lines = []string{"max_tokens: 100000000"}
	}
	return strings.Replace(bot, "workflow w:\n", "workflow w:\n  budget:\n    "+strings.Join(lines, "\n    ")+"\n", 1)
}

func askTimes(times int) func(int, delegate.Task) (delegate.Result, error) {
	return func(n int, _ delegate.Task) (delegate.Result, error) {
		if n <= times {
			return answererstand.Ask(question), nil
		}
		return answererstand.Success(), nil
	}
}

func agentMode(mode string, lines ...string) []string {
	return append([]string{"interaction: " + mode, `interaction_model: "test/test-model"`}, lines...)
}

var escalationKeys = []string{
	"escalated_by_answerer", "handoff_reason", "question_key", "chain_depth", "answerer_model",
	"answer_cost_usd", "context_level", "degraded_reason", "history_truncated", "history_unavailable",
}

// assertHandOver checks the event and the record of the pause that hands the
// question of nodeID to a person. called is false when no answerer ran.
func assertHandOver(r *answerRig, nodeID, reason string, called bool) (*store.Event, *store.Interaction) {
	t := r.t
	t.Helper()
	if got := r.status(); got != store.RunStatusPausedWaitingHuman {
		t.Fatalf("status = %s, want a pause", got)
	}
	ev, rec := r.one(store.EventHumanInputRequested), r.pauseRecord()
	if ev.NodeID != nodeID || ev.Data["escalated_by_answerer"] != true || store.IsAsyncHumanInput(*ev) {
		t.Errorf("event = %s %v", ev.NodeID, ev.Data)
	}
	if got, present := ev.Data["handoff_reason"]; present != (reason != "") || (present && got != reason) {
		t.Errorf("handoff_reason = %v, want %q", got, reason)
	}
	for _, key := range []string{"context_level", "answer_cost_usd", "answerer_model"} {
		if _, present := ev.Data[key]; present != called {
			t.Errorf("%s present = %v, want %v: %v", key, present, called, ev.Data)
		}
	}
	if rec.NodeID != nodeID || rec.AnsweredBy != store.AnsweredByHuman || rec.HandoffReason != reason || rec.AnsweredAt != nil {
		t.Errorf("record = %+v", rec)
	}
	if len(rec.QuestionKey) != 64 || ev.Data["question_key"] != rec.QuestionKey || ev.Data["interaction_id"] != rec.ID {
		t.Errorf("identifiers: event %v, record %q %q", ev.Data, rec.ID, rec.QuestionKey)
	}
	if ev.Data["chain_depth"] != float64(rec.ChainDepth) {
		t.Errorf("chain_depth: event %v, record %d", ev.Data["chain_depth"], rec.ChainDepth)
	}
	if called != (rec.ContextLevel != "") || called != (rec.AnswererModel != "") {
		t.Errorf("attempt fields of the record = %q %q, called %v", rec.ContextLevel, rec.AnswererModel, called)
	}
	order := r.events(store.EventHumanInputRequested, store.EventRunPaused)
	if len(order) != 2 || order[1].Type != store.EventRunPaused {
		t.Errorf("the pause events = %v", order)
	}
	return ev, rec
}

func TestInteractionMaxDepth_BoundsTheChainOfAutoAnswers(t *testing.T) {
	cases := map[string]struct {
		node, workflow []string
		asks           int
		answers        int
		// limit is the ceiling that refuses the next question; 0 refuses none.
		limit int
	}{
		"default, six questions":         {asks: 6, answers: 6},
		"default, the seventh question":  {asks: 100, answers: 6, limit: 5},
		"8 lets the chain go further":    {node: []string{"interaction_max_depth: 8"}, asks: 100, answers: 9, limit: 8},
		"the workflow's value":           {workflow: []string{"interaction_max_depth: 3"}, asks: 100, answers: 4, limit: 3},
		"0 lifts the ceiling":            {node: []string{"interaction_max_depth: 0"}, asks: 20, answers: 20},
		"0 on the node over 3 above it":  {node: []string{"interaction_max_depth: 0"}, workflow: []string{"interaction_max_depth: 3"}, asks: 20, answers: 20},
		"the node's value over the flow": {node: []string{"interaction_max_depth: 1"}, workflow: []string{"interaction_max_depth: 0"}, asks: 100, answers: 2, limit: 1},
	}
	for name, tc := range cases {
		for _, mode := range []string{"llm_or_human", "llm"} {
			t.Run(name+" "+mode, func(t *testing.T) {
				r := newAnswerRig(t, agentBot(agentMode(mode, tc.node...), tc.workflow...))
				r.Backend.Script = askTimes(tc.asks)
				err := r.run()

				if got := len(r.events(store.EventInteractionAutoAnswered)); got != tc.answers {
					t.Fatalf("auto-answers = %d, want %d (run: %v)", got, tc.answers, err)
				}
				// The refused question never reached the answerer.
				if got := len(r.provider.Requests()); got != tc.answers {
					t.Errorf("answerer calls = %d, want %d", got, tc.answers)
				}
				if tc.limit == 0 {
					if err != nil || len(r.events(store.EventInteractionLimitExceeded)) != 0 {
						t.Fatalf("run = %v, limit events = %d", err, len(r.events(store.EventInteractionLimitExceeded)))
					}
					return
				}
				depth := tc.limit + 1
				outcome := map[string]string{"llm_or_human": "escalated", "llm": "node_failed"}[mode]
				ev := r.one(store.EventInteractionLimitExceeded)
				wantKeys := []string{"chain_depth", "iteration", "limit", "limit_value", "outcome", "question_key"}
				if got := eventKeys(ev.Data); !slices.Equal(got, wantKeys) {
					t.Errorf("limit event keys = %v", got)
				}
				if ev.Data["limit"] != "interaction_max_depth" || ev.Data["limit_value"] != float64(tc.limit) ||
					ev.Data["chain_depth"] != float64(depth) || ev.Data["outcome"] != outcome {
					t.Errorf("limit event = %v", ev.Data)
				}
				if mode == "llm_or_human" {
					if !errors.Is(err, runtime.ErrRunPaused) {
						t.Fatalf("run = %v, want a pause", err)
					}
					paused, rec := assertHandOver(r, "worker", store.HandoffLimitDepth, false)
					if rec.ChainDepth != depth || rec.AnswerCostUSD != 0 || paused.Data["question_key"] != ev.Data["question_key"] {
						t.Errorf("record = %+v", rec)
					}
					lines := r.consoleLines("Human input requested")
					if len(lines) != 1 || !strings.Contains(lines[0], "Human input requested: worker: handed to human (reason limit_depth)") {
						t.Errorf("console = %q", lines)
					}
					return
				}
				want := fmt.Sprintf(`node "worker" exceeded interaction recursion depth (%d > %d) — raise interaction_max_depth or set it to 0 to remove the ceiling`, depth, tc.limit)
				if err == nil || errors.Is(err, runtime.ErrRunPaused) || !strings.Contains(err.Error(), want) {
					t.Fatalf("run = %v, want %q", err, want)
				}
				if got := r.status(); got != store.RunStatusFailedResumable {
					t.Errorf("status = %s", got)
				}
				if got := len(r.events(store.EventHumanInputRequested, store.EventRunPaused)); got != 0 {
					t.Errorf("pause events = %d", got)
				}
			})
		}
	}
}

// onClaudeCode moves the asking node to the claude_code backend.
func onClaudeCode(bot string) string {
	bot = strings.Replace(bot, "backend: claw", "backend: claude_code", 1)
	return strings.Replace(bot, "  model: \"test/test-model\"\n", "", 1)
}

func TestAnswererCeilings_CostAndTimeStopTheAnswer(t *testing.T) {
	ceilings := map[string]struct {
		limit  string
		value  float64
		reason string
		text   string
	}{
		"cost": {"interaction_max_cost_usd", 0.5, store.HandoffLimitCost,
			`node "worker" interaction answer exceeded interaction_max_cost_usd ($`},
		"time": {"interaction_timeout", 180, store.HandoffLimitTimeout,
			`node "worker" interaction answer exceeded interaction_timeout (3m0s) — raise interaction_timeout or set it to "0s" to remove the ceiling`},
	}
	for name, tc := range ceilings {
		for _, backend := range []string{"claw", "claude_code"} {
			for _, mode := range []string{"llm_or_human", "llm"} {
				t.Run(name+" "+backend+" "+mode, func(t *testing.T) {
					bot := agentBot([]string{"interaction: " + mode, `interaction_model: "` + pricedAnswerer + `"`, "interaction_context: agent"})
					if backend == "claude_code" {
						bot = onClaudeCode(bot)
					}
					r := newAnswerRig(t, withBudget(bot))
					r.MoreProviders = []string{"anthropic"}
					ts := r.timers()
					if name == "cost" {
						r.bill()
					} else {
						r.provider.Reply = func(_ int, fields map[string]string) (map[string]any, error) {
							ts.Advance(181 * time.Second)
							return answererstand.DefaultReply(fields), nil
						}
					}
					r.Backend.Script = answererstand.AskOnce(question)
					err := r.run()

					outcome := map[string]string{"llm_or_human": "escalated", "llm": "node_failed"}[mode]
					ev := r.one(store.EventInteractionLimitExceeded)
					if ev.Data["limit"] != tc.limit || ev.Data["limit_value"] != tc.value || ev.Data["outcome"] != outcome ||
						ev.Data["chain_depth"] != float64(0) || ev.Data["context_level"] != "agent" || ev.Data["answerer_model"] != pricedAnswerer {
						t.Errorf("limit event = %v", ev.Data)
					}
					cost, _ := ev.Data["answer_cost_usd"].(float64)
					if name == "cost" && cost <= 0.5 {
						t.Errorf("answer_cost_usd = %v, want above the ceiling", ev.Data["answer_cost_usd"])
					}
					// The answer is dropped whole: no trace of it, no second run of the node.
					if got := len(r.events(store.EventInteractionAutoAnswered)); got != 0 {
						t.Errorf("auto-answers = %d", got)
					}
					if got := len(r.Backend.Tasks()); got != 1 {
						t.Errorf("node executions = %d, want 1", got)
					}
					if got := r.checkpoint().BudgetCostUSD; math.Abs(got-cost) > 1e-9 {
						t.Errorf("booked %v, the event says %v", got, cost)
					}
					warned := r.consoleLines("Interaction limit exceeded: worker: " + tc.limit + "=")
					tail := map[string]string{"llm_or_human": "; question handed to human", "llm": "; node fails"}[mode]
					if len(warned) != 1 || !strings.HasPrefix(warned[0], "warn ") || !strings.HasSuffix(warned[0], tail) {
						t.Errorf("console = %q", warned)
					}
					if mode == "llm_or_human" {
						if !errors.Is(err, runtime.ErrRunPaused) {
							t.Fatalf("run = %v, want a pause", err)
						}
						_, rec := assertHandOver(r, "worker", tc.reason, true)
						if rec.ContextLevel != "agent" || math.Abs(rec.AnswerCostUSD-cost) > 1e-9 || len(rec.Answers) != 0 {
							t.Errorf("record = %+v", rec)
						}
						// The ceiling's warning says "handed to human" too: pick the pause's line.
						if lines := r.consoleLines("Human input requested"); len(lines) != 1 ||
							!strings.Contains(lines[0], "worker: handed to human (") || !strings.Contains(lines[0], "reason "+tc.reason+")") {
							t.Errorf("console = %q", lines)
						}
						return
					}
					if err == nil || errors.Is(err, runtime.ErrRunPaused) || !strings.Contains(err.Error(), tc.text) {
						t.Fatalf("run = %v, want %q", err, tc.text)
					}
					if got := r.status(); got != store.RunStatusFailedResumable {
						t.Errorf("status = %s", got)
					}
					if failed, _ := r.one(store.EventRunFailed).Data["error"].(string); !strings.Contains(failed, tc.text) {
						t.Errorf("run_failed error = %q", failed)
					}
				})
			}
		}
	}
}

func TestAnswererCeilings_OnAHumanNode(t *testing.T) {
	for _, mode := range []string{"llm_or_human", "llm"} {
		t.Run(mode, func(t *testing.T) {
			r := newAnswerRig(t, humanNodeBot(mode, `model: "`+pricedAnswerer+`"`, "interaction_context: agent"))
			r.bill()
			err := r.run()

			ev := r.one(store.EventInteractionLimitExceeded)
			if ev.NodeID != "gate" || ev.Data["limit"] != "interaction_max_cost_usd" {
				t.Errorf("limit event = %s %v", ev.NodeID, ev.Data)
			}
			if got := len(r.events(store.EventInteractionAutoAnswered)); got != 0 {
				t.Errorf("auto-answers = %d", got)
			}
			if mode == "llm_or_human" {
				if !errors.Is(err, runtime.ErrRunPaused) {
					t.Fatalf("run = %v, want a pause", err)
				}
				assertHandOver(r, "gate", store.HandoffLimitCost, true)
				return
			}
			const want = `node "gate" interaction answer exceeded interaction_max_cost_usd ($`
			if err == nil || errors.Is(err, runtime.ErrRunPaused) || !strings.Contains(err.Error(), want) {
				t.Fatalf("run = %v, want %q", err, want)
			}
		})
	}
}

func TestAnswererCeilings_ZeroLiftsThem(t *testing.T) {
	cases := map[string]struct{ node, workflow []string }{
		"cost 0":              {node: []string{"interaction_max_cost_usd: 0"}},
		"cost 0 over 0.1":     {node: []string{"interaction_max_cost_usd: 0"}, workflow: []string{"interaction_max_cost_usd: 0.1"}},
		`timeout "0s"`:        {node: []string{`interaction_timeout: "0s"`}},
		`timeout "0" over 1s`: {node: []string{`interaction_timeout: "0"`}, workflow: []string{`interaction_timeout: "1s"`}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			lines := append([]string{"interaction: llm", `interaction_model: "` + pricedAnswerer + `"`, "interaction_context: agent"}, tc.node...)
			r := newAnswerRig(t, agentBot(lines, tc.workflow...))
			r.MoreProviders = []string{"anthropic"}
			ts := r.timers()
			if strings.HasPrefix(name, "cost") {
				r.bill()
			} else {
				r.provider.Reply = func(_ int, fields map[string]string) (map[string]any, error) {
					ts.Advance(time.Hour)
					return answererstand.DefaultReply(fields), nil
				}
			}
			r.Backend.Script = answererstand.AskOnce(question)
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			r.one(store.EventInteractionAutoAnswered)
			if got := len(r.events(store.EventInteractionLimitExceeded)); got != 0 {
				t.Errorf("limit events = %d", got)
			}
		})
	}
}

func TestAnswererCeilings_OnlyTheAgentLevelHasThem(t *testing.T) {
	for _, level := range []string{"none", "digest"} {
		t.Run(level, func(t *testing.T) {
			r := newAnswerRig(t, agentBot([]string{"interaction: llm", `interaction_model: "` + pricedAnswerer + `"`, "interaction_context: " + level}))
			ts := r.timers()
			r.bill()
			r.provider.Reply = func(_ int, fields map[string]string) (map[string]any, error) {
				ts.Advance(time.Hour)
				return answererstand.DefaultReply(fields), nil
			}
			r.Backend.Script = answererstand.AskOnce(question)
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			r.one(store.EventInteractionAutoAnswered)
			if got := len(r.provider.Requests()); got != 1 || ts.Started() != 0 {
				t.Errorf("answerer calls = %d, timers = %d, want 1 and 0", got, ts.Started())
			}
		})
	}
}

// scriptedAnswerer replaces the answer of the claw executor it wraps.
type scriptedAnswerer struct {
	*model.ClawExecutor
	answer func(context.Context, model.AnswerRequest) model.AnswerResult
}

func (s scriptedAnswerer) Answer(ctx context.Context, req model.AnswerRequest) model.AnswerResult {
	return s.answer(ctx, req)
}

func scripted(req model.AnswerRequest, outcome model.AnswerOutcome, usd float64) model.AnswerResult {
	res := model.AnswerResult{
		Outcome: outcome, Level: req.Level, Model: answererstand.ModelSpec,
		Spend: map[string]any{"_tokens": 10, "_cost_usd": usd},
	}
	switch outcome {
	case model.AnswerAnswered:
		res.Answers = map[string]any{delegate.AskUserQuestionKey: "postgres"}
	case model.AnswerFailed:
		res.Err = errors.New("the stream broke")
	}
	return res
}

func TestAnswererCeilings_AreEnforcedAroundTheAnswerer(t *testing.T) {
	cases := map[string]struct {
		answer func(*testing.T, *answererstand.Timers, context.Context, model.AnswerRequest) model.AnswerResult
		// reason is the hand-over's; "" expects an accepted answer.
		reason string
	}{
		"the call crossing the cost ceiling is cancelled": {reason: store.HandoffLimitCost,
			answer: func(t *testing.T, _ *answererstand.Timers, ctx context.Context, req model.AnswerRequest) model.AnswerResult {
				req.OnCall(model.AnswerCall{CostUSD: 0.3})
				if ctx.Err() != nil {
					t.Error("cancelled below the ceiling")
				}
				req.OnCall(model.AnswerCall{CostUSD: 0.3})
				if ctx.Err() == nil {
					t.Error("not cancelled above the ceiling")
				}
				return scripted(req, model.AnswerFailed, 0.6)
			}},
		"the cost ceiling itself is accepted": {
			answer: func(_ *testing.T, _ *answererstand.Timers, _ context.Context, req model.AnswerRequest) model.AnswerResult {
				req.OnCall(model.AnswerCall{CostUSD: 0.5})
				return scripted(req, model.AnswerAnswered, 0.5)
			}},
		"a bill reported only at the end is judged whole": {reason: store.HandoffLimitCost,
			answer: func(_ *testing.T, _ *answererstand.Timers, _ context.Context, req model.AnswerRequest) model.AnswerResult {
				return scripted(req, model.AnswerAnswered, 0.6)
			}},
		"a wish for a person above the ceiling is the ceiling": {reason: store.HandoffLimitCost,
			answer: func(_ *testing.T, _ *answererstand.Timers, _ context.Context, req model.AnswerRequest) model.AnswerResult {
				return scripted(req, model.AnswerNeedsHuman, 0.6)
			}},
		"a failure whose bill is learnt after it stays a failure": {reason: store.HandoffAnswererFailed,
			answer: func(_ *testing.T, _ *answererstand.Timers, _ context.Context, req model.AnswerRequest) model.AnswerResult {
				req.OnCall(model.AnswerCall{CostUSD: 0.6, AfterReturn: true})
				return scripted(req, model.AnswerFailed, 0.6)
			}},
		"the ceiling seen first is the one named": {reason: store.HandoffLimitTimeout,
			answer: func(_ *testing.T, ts *answererstand.Timers, _ context.Context, req model.AnswerRequest) model.AnswerResult {
				ts.Advance(181 * time.Second)
				req.OnCall(model.AnswerCall{CostUSD: 0.6})
				return scripted(req, model.AnswerAnswered, 0.6)
			}},
		"the time ceiling itself is accepted": {
			answer: func(t *testing.T, ts *answererstand.Timers, ctx context.Context, req model.AnswerRequest) model.AnswerResult {
				ts.Advance(180 * time.Second)
				if ctx.Err() != nil {
					t.Error("cancelled at the ceiling")
				}
				return scripted(req, model.AnswerAnswered, 0.1)
			}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t, agentBot(agentMode("llm_or_human", "interaction_context: agent")))
			ts := r.timers()
			r.Backend.Script = answererstand.AskOnce(question)
			ex := scriptedAnswerer{ClawExecutor: r.Executor()}
			ex.answer = func(ctx context.Context, req model.AnswerRequest) model.AnswerResult {
				if req.MaxCostUSD != 0.5 || req.Timeout != 180*time.Second {
					t.Errorf("ceilings handed to the answerer = %v, %v", req.MaxCostUSD, req.Timeout)
				}
				return tc.answer(t, ts, ctx, req)
			}
			err := r.EngineWith(ex).Run(context.Background(), "run", nil)

			limits := len(r.events(store.EventInteractionLimitExceeded))
			if tc.reason == "" {
				if err != nil || limits != 0 {
					t.Fatalf("run = %v, limit events = %d", err, limits)
				}
				r.one(store.EventInteractionAutoAnswered)
				return
			}
			if !errors.Is(err, runtime.ErrRunPaused) {
				t.Fatalf("run = %v, want a pause", err)
			}
			want := 1
			if tc.reason == store.HandoffAnswererFailed {
				want = 0
			}
			if limits != want {
				t.Errorf("limit events = %d, want %d", limits, want)
			}
			assertHandOver(r, "worker", tc.reason, true)
		})
	}
}

func TestAnswererSpend_IsWhatTheJournalSays(t *testing.T) {
	r := newAnswerRig(t, withBudget(agentBot(agentMode("llm_or_human"))))
	r.Backend.Script = askTimes(100)
	calls := 0
	ex := scriptedAnswerer{ClawExecutor: r.Executor()}
	ex.answer = func(_ context.Context, req model.AnswerRequest) model.AnswerResult {
		calls++
		switch calls {
		case 1:
			return scripted(req, model.AnswerAnswered, 0.1)
		case 2:
			return scripted(req, model.AnswerAnswered, 0.2)
		}
		return scripted(req, model.AnswerFailed, 0.05)
	}
	if err := r.EngineWith(ex).Run(context.Background(), "run", nil); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want a pause", err)
	}
	var journalled float64
	for _, ev := range r.events(store.EventInteractionAutoAnswered, store.EventHumanInputRequested) {
		usd, _ := ev.Data["answer_cost_usd"].(float64)
		journalled += usd
	}
	if got := r.checkpoint().BudgetCostUSD; math.Abs(got-0.35) > 1e-9 || math.Abs(journalled-0.35) > 1e-9 {
		t.Errorf("booked %v, journalled %v, want 0.35 both", got, journalled)
	}
}

func TestAnswererStop_ACancelledRunIsNoFailureAndNoCeiling(t *testing.T) {
	for name, bot := range map[string]string{
		"agent": agentBot(agentMode("llm_or_human", "interaction_context: agent")),
		"human": humanNodeBot("llm_or_human", `model: "test/test-model"`, "interaction_context: agent"),
	} {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t, withBudget(bot))
			ts := r.timers()
			if name == "agent" {
				r.Backend.Script = answererstand.AskOnce(question)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ex := scriptedAnswerer{ClawExecutor: r.Executor()}
			ex.answer = func(_ context.Context, req model.AnswerRequest) model.AnswerResult {
				// The time ceiling runs out too: the cancellation is stronger.
				ts.Advance(181 * time.Second)
				cancel()
				return scripted(req, model.AnswerFailed, 0.2)
			}
			err := r.EngineWith(ex).Run(ctx, "run", nil)
			if err == nil || errors.Is(err, runtime.ErrRunPaused) {
				t.Fatalf("run = %v, want the cancellation", err)
			}
			if got := r.status(); got != store.RunStatusCancelled {
				t.Errorf("status = %s, want cancelled", got)
			}
			if got := len(r.events(store.EventInteractionLimitExceeded, store.EventHumanInputRequested, store.EventInteractionAutoAnswered)); got != 0 {
				t.Errorf("limit, escalation or auto-answer events = %d", got)
			}
			if got := r.consoleLines("the answerer failed"); len(got) != 0 {
				t.Errorf("console = %q", got)
			}
			if got := r.checkpoint().BudgetCostUSD; math.Abs(got-0.2) > 1e-9 {
				t.Errorf("booked %v, want the stopped answer's 0.2", got)
			}
		})
	}
}

func TestAnswererFailure_HandsOverInLLMOrHumanAndFailsTheNodeInLLM(t *testing.T) {
	failures := map[string]struct {
		model string
		reply func(int, map[string]string) (map[string]any, error)
	}{
		"the provider refuses": {answererstand.ModelSpec, func(int, map[string]string) (map[string]any, error) {
			return nil, errors.New("overloaded")
		}},
		"no provider for the model": {"nokey/some-model", nil},
	}
	for name, tc := range failures {
		for _, mode := range []string{"llm_or_human", "llm"} {
			t.Run("agent, "+name+", "+mode, func(t *testing.T) {
				r := newAnswerRig(t, agentBot([]string{"interaction: " + mode, `interaction_model: "` + tc.model + `"`}))
				r.provider.Reply = tc.reply
				r.Backend.Script = answererstand.AskOnce(question)
				err := r.run()

				warned := r.consoleLines(`node "worker": the answerer failed: `)
				if len(warned) != 1 || !strings.HasPrefix(warned[0], "warn ") {
					t.Errorf("console = %q", warned)
				}
				if got := len(r.events(store.EventInteractionLimitExceeded, store.EventNodeRecovery)); got != 0 {
					t.Errorf("limit or recovery events = %d", got)
				}
				if mode == "llm" {
					const want = `interaction LLM for node "worker" failed: `
					if err == nil || errors.Is(err, runtime.ErrRunPaused) || !strings.Contains(err.Error(), want) {
						t.Fatalf("run = %v, want %q", err, want)
					}
					if got := r.status(); got != store.RunStatusFailedResumable {
						t.Errorf("status = %s", got)
					}
					r.one(store.EventRunFailed)
					if got := len(r.events(store.EventHumanInputRequested, store.EventRunPaused)); got != 0 || len(r.interactions()) != 0 {
						t.Errorf("pause events = %d, records = %d", got, len(r.interactions()))
					}
					return
				}
				if !errors.Is(err, runtime.ErrRunPaused) {
					t.Fatalf("run = %v, want a pause", err)
				}
				_, rec := assertHandOver(r, "worker", store.HandoffAnswererFailed, true)
				if rec.ContextLevel != "none" || rec.AnswererModel != tc.model {
					t.Errorf("record = %+v", rec)
				}
				if lines := r.consoleLines("handed to human"); len(lines) != 1 || !strings.Contains(lines[0], "worker: handed to human (model "+tc.model) ||
					!strings.Contains(lines[0], "reason "+store.HandoffAnswererFailed+")") {
					t.Errorf("console = %q", lines)
				}
				// The person's answer joins the attempt on the same record.
				if err := r.Engine().Resume(context.Background(), "run", map[string]any{delegate.AskUserQuestionKey: "postgres"}); err != nil {
					t.Fatalf("resume: %v", err)
				}
				answered := r.pauseRecord()
				if answered.Answers[delegate.AskUserQuestionKey] != "postgres" || answered.HandoffReason != store.HandoffAnswererFailed ||
					answered.QuestionKey != rec.QuestionKey || answered.AnswererModel != tc.model {
					t.Errorf("answered record = %+v", answered)
				}
			})
			t.Run("human, "+name+", "+mode, func(t *testing.T) {
				r := newAnswerRig(t, humanNodeBot(mode, `model: "`+tc.model+`"`))
				r.provider.Reply = tc.reply
				err := r.run()
				if got := r.consoleLines(`node "gate": the answerer failed: `); len(got) != 1 {
					t.Errorf("console = %q", got)
				}
				if mode == "llm" {
					if err == nil || errors.Is(err, runtime.ErrRunPaused) {
						t.Fatalf("run = %v, want the node's failure", err)
					}
					if got := len(r.events(store.EventHumanInputRequested, store.EventRunPaused)); got != 0 {
						t.Errorf("pause events = %d", got)
					}
					return
				}
				if !errors.Is(err, runtime.ErrRunPaused) {
					t.Fatalf("run = %v, want a pause", err)
				}
				assertHandOver(r, "gate", store.HandoffAnswererFailed, true)
				if got := r.one(store.EventNodeRecovery).Data["strategy"]; got != "llm_or_human_fallback" {
					t.Errorf("recovery strategy = %v", got)
				}
			})
		}
	}
}

func TestAnswererDecision_HandsOverWithoutAReason(t *testing.T) {
	for name, tc := range map[string]struct {
		bot, node string
		reply     map[string]any
	}{
		"agent": {agentBot(answeredAgent), "worker", map[string]any{delegate.AskUserQuestionKey: "", "needs_human_input": true}},
		"human": {humanNodeBot("llm_or_human"), "gate", map[string]any{"decision": "", "ok": false, "needs_human_input": true}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t, tc.bot)
			r.provider.Reply = func(int, map[string]string) (map[string]any, error) { return tc.reply, nil }
			if name == "agent" {
				r.Backend.Script = answererstand.AskOnce(question)
			}
			if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
				t.Fatalf("run = %v, want a pause", err)
			}
			assertHandOver(r, tc.node, "", true)
			want := "Human input requested: " + tc.node + ": handed to human (model test/test-model, context none, $0.0000)"
			if lines := r.consoleLines("Human input requested"); len(lines) != 1 || !strings.HasSuffix(lines[0], want) {
				t.Errorf("console = %q, want %q", lines, want)
			}
		})
	}
}

// A hand-over reaches the person even when the answerer's own bill crossed the
// run's budget: the next check after the answer stops the run.
func TestAnswererHandOver_PausesPastTheBudget(t *testing.T) {
	r := newAnswerRig(t, withBudget(humanNodeBot("llm_or_human"), "max_tokens: 1"))
	r.provider.Reply = func(int, map[string]string) (map[string]any, error) {
		return map[string]any{"decision": "", "ok": false, "needs_human_input": true}, nil
	}
	if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want a pause", err)
	}
	if got := r.checkpoint().BudgetTokensUsed; got != 15 {
		t.Errorf("booked tokens = %d", got)
	}
}

func TestPauseWithoutAnAnswerer_CarriesNoEscalation(t *testing.T) {
	for name, tc := range map[string]struct {
		bot  string
		mute bool
		keys []string
	}{
		"human node": {bot: strings.Replace(humanNodeBot("human"), "  model: \"test/test-model\"\n  system: hsys\n", "", 1)},
		"ask_user in human mode": {bot: agentBot([]string{"interaction: human"}),
			keys: []string{"backend", "interaction_id", "questions", "source"}},
		"an executor that cannot answer": {bot: agentBot(answeredAgent), mute: true,
			keys: []string{"backend", "interaction_id", "questions", "source"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t, tc.bot)
			if name != "human node" {
				r.Backend.Script = answererstand.AskOnce(question)
			}
			engine := r.Engine()
			if tc.mute {
				engine = r.EngineWith(muteExecutor{r.Executor()})
			}
			if err := engine.Run(context.Background(), "run", nil); !errors.Is(err, runtime.ErrRunPaused) {
				t.Fatalf("run = %v, want a pause", err)
			}
			ev := r.one(store.EventHumanInputRequested)
			for _, key := range escalationKeys {
				if _, present := ev.Data[key]; present {
					t.Errorf("the pause carries %s: %v", key, ev.Data)
				}
			}
			if tc.keys != nil && !slices.Equal(eventKeys(ev.Data), tc.keys) {
				t.Errorf("event data keys = %v, want %v", eventKeys(ev.Data), tc.keys)
			}
			if rec := r.pauseRecord(); rec.QuestionKey != "" || rec.AnsweredBy != "" || rec.HandoffReason != "" || rec.ContextLevel != "" {
				t.Errorf("record = %+v", rec)
			}
			if lines := r.consoleLines("Human input requested"); len(lines) != 1 || strings.Contains(lines[0], "handed to human") {
				t.Errorf("console = %q", lines)
			}
		})
	}
}

func TestAnswererHandOver_MasksTheSecretExceptInTheRecord(t *testing.T) {
	const secret = "s3cr3t-value-of-the-run-7f1c"
	r := newAnswerRig(t, agentBot(answeredAgent))
	guard := secretguard.New([]secretguard.Secret{{Name: "DB_PASSWORD", Value: secret}}, secretguard.DefaultConfig())
	r.ExecutorOptions = []model.ClawExecutorOption{model.WithSecretGuard(guard)}
	r.Backend.Script = answererstand.AskOnce(map[string]any{delegate.AskUserQuestionKey: "use " + secret + "?"})
	r.provider.Reply = func(int, map[string]string) (map[string]any, error) {
		return map[string]any{delegate.AskUserQuestionKey: "", "needs_human_input": true}, nil
	}
	if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want a pause", err)
	}
	for name, v := range map[string]any{"event": r.one(store.EventHumanInputRequested).Data, "console": r.console.String()} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), secret) {
			t.Errorf("%s carries the secret: %s", name, raw)
		}
	}
	if q, _ := r.pauseRecord().Questions[delegate.AskUserQuestionKey].(string); !strings.Contains(q, secret) {
		t.Errorf("the record lost the value the resume reads: %q", q)
	}
	if err := r.Engine().Resume(context.Background(), "run", map[string]any{delegate.AskUserQuestionKey: "yes"}); err != nil {
		t.Fatalf("resume: %v", err)
	}
}

// A reader of the escalation's event sees an ordinary blocking pause: the run
// snapshot is the same with and without the new fields.
func TestAnswererHandOver_ReadsAsAnOrdinaryPause(t *testing.T) {
	r := newAnswerRig(t, agentBot(answeredAgent))
	r.provider.Reply = func(int, map[string]string) (map[string]any, error) { return nil, errors.New("overloaded") }
	r.Backend.Script = answererstand.AskOnce(question)
	if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want a pause", err)
	}
	run, err := r.Store.LoadRun(context.Background(), "run")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func(strip bool) string {
		b := runview.NewSnapshotBuilder(run)
		for _, ev := range r.events() {
			e := *ev
			if strip && e.Type == store.EventHumanInputRequested {
				data := map[string]any{}
				for k, v := range e.Data {
					if !slices.Contains(escalationKeys, k) {
						data[k] = v
					}
				}
				e.Data = data
			}
			b.Apply(&e)
		}
		raw, err := json.Marshal(b.Snapshot())
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if escalated, ordinary := snapshot(false), snapshot(true); escalated != ordinary {
		t.Errorf("snapshots differ:\n%s\n%s", escalated, ordinary)
	}
}

// NFR-1 (a): a trunk claude_code node with llm_or_human from the workflow and
// no interaction_model pauses where it used to fail; llm still fails.
func TestAnswererFailure_ClaudeCodeNodeWithoutInteractionModel(t *testing.T) {
	for _, mode := range []string{"llm_or_human", "llm"} {
		t.Run(mode, func(t *testing.T) {
			r := newAnswerRig(t, onClaudeCode(agentBot(nil, "interaction: "+mode)))
			r.Backend.Script = answererstand.AskOnce(question)
			err := r.run()
			if mode == "llm" {
				if err == nil || errors.Is(err, runtime.ErrRunPaused) {
					t.Fatalf("run = %v, want the node's failure", err)
				}
				return
			}
			if !errors.Is(err, runtime.ErrRunPaused) {
				t.Fatalf("run = %v, want a pause", err)
			}
			if rec := r.pauseRecord(); rec.HandoffReason != store.HandoffAnswererFailed {
				t.Errorf("record = %+v", rec)
			}
			if err := r.Engine().Resume(context.Background(), "run", map[string]any{delegate.AskUserQuestionKey: "postgres"}); err != nil {
				t.Fatalf("resume: %v", err)
			}
		})
	}
}

// NFR-1: a run parked before the change resumes on this engine.
func TestAnswerer_ResumesRunsParkedBefore(t *testing.T) {
	compile := func(t *testing.T, r *answerRig, mode string) {
		t.Helper()
		wf, err := answererstand.Compile(agentBot(agentMode(mode)))
		if err != nil {
			t.Fatal(err)
		}
		r.Workflow = wf
	}
	refuse := func(int, map[string]string) (map[string]any, error) { return nil, errors.New("overloaded") }

	t.Run("failed on the answerer", func(t *testing.T) {
		r := newAnswerRig(t, agentBot(agentMode("llm")))
		r.provider.Reply = refuse
		r.Backend.Script = askTimes(2)
		if err := r.run(); err == nil {
			t.Fatal("the run was supposed to fail")
		}
		compile(t, r, "llm_or_human")
		if err := r.Engine().Resume(context.Background(), "run", nil); !errors.Is(err, runtime.ErrRunPaused) {
			t.Fatalf("resume = %v, want a pause", err)
		}
		if got := len(r.Backend.Tasks()); got != 2 {
			t.Errorf("node executions = %d, want the node from its start", got)
		}
	})
	t.Run("paused for a person", func(t *testing.T) {
		r := newAnswerRig(t, agentBot(agentMode("human")))
		r.Backend.Script = answererstand.AskOnce(question)
		if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
			t.Fatalf("run = %v, want a pause", err)
		}
		compile(t, r, "llm_or_human")
		if err := r.Engine().Resume(context.Background(), "run", map[string]any{delegate.AskUserQuestionKey: "postgres"}); err != nil {
			t.Fatalf("resume: %v", err)
		}
	})
}

// A person's answer to the question the depth ceiling handed over starts the
// chain again: the next question is at depth 0, and the ceiling counts anew.
func TestInteractionMaxDepth_APersonsAnswerStartsANewChain(t *testing.T) {
	r := newAnswerRig(t, agentBot(agentMode("llm_or_human", "interaction_max_depth: 1")))
	// Every question differs, so no two share a key.
	r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
		return answererstand.Ask(map[string]any{delegate.AskUserQuestionKey: fmt.Sprintf("question %d?", n)}), nil
	}
	depths := func(typ store.EventType) []float64 {
		var out []float64
		for _, ev := range r.events(typ) {
			depth, _ := ev.Data["chain_depth"].(float64)
			out = append(out, depth)
		}
		return out
	}
	if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want a pause", err)
	}
	if got := depths(store.EventInteractionAutoAnswered); !slices.Equal(got, []float64{0, 1}) {
		t.Fatalf("auto-answer depths = %v", got)
	}

	err := r.Engine().Resume(context.Background(), "run", map[string]any{delegate.AskUserQuestionKey: "postgres"})
	if !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("resume = %v, want the second chain's pause", err)
	}
	if got := depths(store.EventInteractionAutoAnswered); !slices.Equal(got, []float64{0, 1, 0, 1}) {
		t.Errorf("auto-answer depths = %v, want a chain from 0 after the person's answer", got)
	}
	if got := depths(store.EventInteractionLimitExceeded); !slices.Equal(got, []float64{2, 2}) {
		t.Errorf("refused depths = %v", got)
	}
}
