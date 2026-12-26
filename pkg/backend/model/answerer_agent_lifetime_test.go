package model_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
)

// watchedExecutor is the executor with a look taken as each answer returns:
// before the run's own end evicts what the run still holds.
type watchedExecutor struct {
	*model.ClawExecutor
	answered func()
}

func (w watchedExecutor) Answer(ctx context.Context, req model.AnswerRequest) model.AnswerResult {
	result := w.ClawExecutor.Answer(ctx, req)
	w.answered()
	return result
}

// Whatever an answer comes to, the conversation forked for it is gone when the
// answer returns. A run cancelled in the middle of the loop is billed the
// steps it had finished.
func TestAnswererAgent_NoOutcomeLeavesTheAnswerersConversation(t *testing.T) {
	bot := strings.Replace(agentAnswerBot, "%s", `  interaction: llm_or_human
  interaction_model: "anthropic/claude-opus-5"
  interaction_context: agent
  interaction_max_cost_usd: 10
  tools: [read_file]
`, 1)
	bot = strings.Replace(bot, "workflow w:\n", "workflow w:\n  budget:\n    max_tokens: 100000000\n", 1)

	// second is what the loop's second call does; nil ends the loop.
	type second = func(ts *answererstand.Timers, cancel context.CancelFunc) error
	for name, tc := range map[string]struct {
		second second
		reply  map[string]any
		check  func(t *testing.T, err error, run *store.Run)
	}{
		"answered": {check: func(t *testing.T, err error, _ *store.Run) {
			if err != nil {
				t.Errorf("run = %v", err)
			}
		}},
		"a person is needed": {
			reply: map[string]any{delegate.AskUserQuestionKey: "", "needs_human_input": true},
			check: wantPause,
		},
		"the provider fails": {
			second: func(*answererstand.Timers, context.CancelFunc) error { return errors.New("provider down") },
			check:  wantPause,
		},
		"the time ceiling": {
			second: func(ts *answererstand.Timers, _ context.CancelFunc) error {
				ts.Advance(181 * time.Second)
				return context.Canceled
			},
			check: wantPause,
		},
		"the run is cancelled": {
			second: func(_ *answererstand.Timers, cancel context.CancelFunc) error {
				cancel()
				return context.Canceled
			},
			check: func(t *testing.T, err error, run *store.Run) {
				if err == nil || errors.Is(err, runtime.ErrRunPaused) || run.Status != store.RunStatusCancelled {
					t.Errorf("run = %v, status = %s, want the cancellation", err, run.Status)
				}
				// The one finished step: about 0.20 USD for its 40000 tokens.
				if run.Checkpoint == nil || run.Checkpoint.BudgetCostUSD < 0.2 || run.Checkpoint.BudgetCostUSD > 0.21 {
					t.Errorf("checkpoint = %+v, want the finished step booked", run.Checkpoint)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			answererstand.NoNetwork(t)
			provider := &answererstand.Provider{InputTokens: 40_000}
			if tc.reply != nil {
				provider.Reply = func(int, map[string]string) (map[string]any, error) { return tc.reply, nil }
			}
			rig, err := answererstand.NewRig(bot, t.TempDir(), provider)
			if err != nil {
				t.Fatal(err)
			}
			rig.MoreProviders = []string{"anthropic"}
			rig.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
				if n == 1 {
					return answererstand.AskWith(map[string]any{delegate.AskUserQuestionKey: "which database?"},
						answererstand.Conversation(answererstand.Said("user", "Work."))), nil
				}
				return answererstand.Success(), nil
			}
			timers := &answererstand.Timers{}
			rig.EngineOptions = append(rig.EngineOptions, runtime.WithAnswererTimer(timers.After))

			executor := rig.Executor()
			var during, after []string
			returned := 0
			watched := watchedExecutor{ClawExecutor: executor, answered: func() {
				returned++
				after = model.SessionKeys(executor, "run")
			}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			turns := 0
			provider.Loop = func(int, api.CreateMessageRequest) (answererstand.Step, error) {
				turns++
				if turns == 1 {
					during = model.SessionKeys(executor, "run")
					return answererstand.Step{Calls: []answererstand.Call{{Name: "read_file", Input: map[string]any{"path": "a.txt"}}}}, nil
				}
				if tc.second != nil {
					return answererstand.Step{}, tc.second(timers, cancel)
				}
				return answererstand.Step{Text: "ready"}, nil
			}

			runErr := rig.EngineWith(watched).Run(ctx, "run", nil)
			run, err := rig.Store.LoadRun(context.Background(), "run")
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, runErr, run)
			if returned != 1 || turns != 2 {
				t.Fatalf("answers = %d, turns of the loop = %d, want one answer of two turns", returned, turns)
			}
			// The key is neither a node's id nor a slot, and it held the fork
			// while the loop ran.
			if len(during) != 1 || !strings.HasPrefix(during[0], "worker_interaction#") {
				t.Errorf("conversations during the loop = %q", during)
			}
			if len(after) != 0 {
				t.Errorf("conversations left = %q", after)
			}
		})
	}
}

func wantPause(t *testing.T, err error, _ *store.Run) {
	t.Helper()
	if !errors.Is(err, runtime.ErrRunPaused) {
		t.Errorf("run = %v, want a pause", err)
	}
}
