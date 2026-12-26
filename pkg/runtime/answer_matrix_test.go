package runtime_test

// The scenarios of the levels, the ceilings and a failed answerer on claw and
// claude_code, without a sandbox and under one. What may differ between the two
// backends is written down here: claw's history is in the digest, claude_code's
// is marked unavailable. The sandbox is a fake one that marks the node's tasks;
// claw's own agent loop inside a box is in cmd/iterion.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
)

type placement struct {
	backend   string
	sandboxed bool
}

func (p placement) String() string {
	return fmt.Sprintf("%s sandboxed=%v", p.backend, p.sandboxed)
}

var placements = []placement{
	{delegate.BackendClaw, false},
	{delegate.BackendClaw, true},
	{delegate.BackendClaudeCode, false},
	{delegate.BackendClaudeCode, true},
}

// newPlacedRig is bot on the backend of p, whose node asks its question times
// over from a conversation. claw reads that conversation as claw does; the
// history is nil on claude_code, which has no reader of one. providers are the
// further names the fake provider answers under.
func newPlacedRig(t *testing.T, p placement, bot string, times int, providers ...string) (*answerRig, *answererstand.HistoryBackend) {
	t.Helper()
	var (
		r       *answerRig
		history *answererstand.HistoryBackend
	)
	if p.backend == delegate.BackendClaudeCode {
		r = newBackendRig(t, onClaudeCode(bot), p.backend)
		r.MoreProviders = providers
	} else {
		r = newAnswerRig(t, bot)
		r.MoreProviders = providers
		history = r.WithHistory()
	}
	r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
		result := answererstand.Success()
		if n <= times {
			result = answererstand.AskWith(question, nodeHistory)
			result.SessionID = "sess-node"
		}
		result.BackendName = p.backend
		return result, nil
	}
	return r, history
}

// assertPlacement checks that every execution of the node ran where p says.
func assertPlacement(t *testing.T, r *answerRig, p placement) {
	t.Helper()
	tasks := r.Backend.Tasks()
	if len(tasks) == 0 {
		t.Fatal("the node never ran")
	}
	for i, task := range tasks {
		if (task.Sandbox != nil) != p.sandboxed {
			t.Errorf("execution %d sandboxed = %v, want %v", i+1, task.Sandbox != nil, p.sandboxed)
		}
	}
}

func TestAnswererMatrix_LevelNoneSendsTheSameRequestEverywhere(t *testing.T) {
	for _, p := range placements {
		t.Run(p.String(), func(t *testing.T) {
			r, history := newPlacedRig(t, p, agentBot(answeredAgent), 1)
			if err := r.runIn(p.sandboxed); err != nil {
				t.Fatal(err)
			}
			assertPlacement(t, r, p)
			assertNoTools(t, r.provider.Requests())
			if got, want := r.userMessage(), `{"ask_user_response":"which database?"}`; got != want {
				t.Errorf("message = %q, want %q", got, want)
			}
			if history != nil && history.Reads() != 0 {
				t.Errorf("history reads = %d at level none", history.Reads())
			}
			record := r.interactions()[0]
			if record.ContextLevel != "none" || record.DegradedReason != "" || record.HistoryUnavailable || record.HistoryTruncated {
				t.Errorf("record = %+v", record)
			}
			if got := len(r.events(store.EventInteractionContextDegraded)); got != 0 {
				t.Errorf("degraded events = %d", got)
			}
		})
	}
}

func TestAnswererMatrix_DigestHistoryIsTheOnlyDifferenceBetweenBackends(t *testing.T) {
	for _, p := range placements {
		t.Run(p.String(), func(t *testing.T) {
			r, _ := newPlacedRig(t, p, agentBot(digestAgent), 1)
			if err := r.runIn(p.sandboxed); err != nil {
				t.Fatal(err)
			}
			assertPlacement(t, r, p)
			assertNoTools(t, r.provider.Requests())
			message := r.userMessage()
			for _, part := range []string{"<node_task>", "Be careful.", "Work.", "<questions>", "which database?"} {
				if !strings.Contains(message, part) {
					t.Errorf("message lacks %q:\n%s", part, message)
				}
			}
			unavailable := p.backend == delegate.BackendClaudeCode
			if got := strings.Contains(message, unavailableHistory); got != unavailable {
				t.Errorf("history marked unavailable = %v, want %v:\n%s", got, unavailable, message)
			}
			if got := strings.Contains(message, "I looked at the schema."); got == unavailable {
				t.Errorf("history shown = %v, want %v:\n%s", got, !unavailable, message)
			}
			record := r.interactions()[0]
			if record.ContextLevel != "digest" || record.HistoryUnavailable != unavailable || record.DegradedReason != "" {
				t.Errorf("record = %+v", record)
			}
			if got := len(r.events(store.EventInteractionContextDegraded)); got != 0 {
				t.Errorf("degraded events = %d", got)
			}
		})
	}
}

func TestAnswererMatrix_TheDepthCeilingHoldsEverywhere(t *testing.T) {
	for _, p := range placements {
		for _, mode := range []string{"llm_or_human", "llm"} {
			t.Run(p.String()+" "+mode, func(t *testing.T) {
				r, _ := newPlacedRig(t, p, agentBot(agentMode(mode, "interaction_max_depth: 1")), 100)
				err := r.runIn(p.sandboxed)
				assertPlacement(t, r, p)
				if got := len(r.events(store.EventInteractionAutoAnswered)); got != 2 {
					t.Fatalf("auto-answers = %d, want 2 (run: %v)", got, err)
				}
				if ev := r.one(store.EventInteractionLimitExceeded); ev.Data["limit"] != "interaction_max_depth" {
					t.Errorf("limit event = %v", ev.Data)
				}
				if mode == "llm_or_human" {
					if !errors.Is(err, runtime.ErrRunPaused) {
						t.Fatalf("run = %v, want a pause", err)
					}
					assertHandOver(r, "worker", store.HandoffLimitDepth, false)
					return
				}
				if err == nil || errors.Is(err, runtime.ErrRunPaused) || r.status() != store.RunStatusFailedResumable {
					t.Fatalf("run = %v (%s), want the node to fail", err, r.status())
				}
			})
		}
	}
}

// claw's agent level under a sandbox runs its loop in the box, which the fake
// sandbox cannot stand for: that cell is TestClawRunnerAnswerer_* in
// cmd/iterion.
func TestAnswererMatrix_TheCostAndTimeCeilingsDropTheAnswer(t *testing.T) {
	for _, p := range placements {
		if p.backend == delegate.BackendClaw && p.sandboxed {
			continue
		}
		for _, limit := range []string{"interaction_max_cost_usd", "interaction_timeout"} {
			for _, mode := range []string{"llm_or_human", "llm"} {
				t.Run(p.String()+" "+limit+" "+mode, func(t *testing.T) {
					bot := withBudget(agentBot([]string{"interaction: " + mode,
						`interaction_model: "` + pricedAnswerer + `"`, "interaction_context: agent"}))
					r, _ := newPlacedRig(t, p, bot, 1, "anthropic")
					timers := r.timers()
					if limit == "interaction_max_cost_usd" {
						r.bill()
					} else {
						r.provider.Reply = func(_ int, fields map[string]string) (map[string]any, error) {
							timers.Advance(181 * time.Second)
							return answererstand.DefaultReply(fields), nil
						}
					}
					err := r.runIn(p.sandboxed)
					assertPlacement(t, r, p)

					if ev := r.one(store.EventInteractionLimitExceeded); ev.Data["limit"] != limit || ev.Data["context_level"] != "agent" {
						t.Errorf("limit event = %v", ev.Data)
					}
					if got := len(r.events(store.EventInteractionAutoAnswered)); got != 0 {
						t.Errorf("auto-answers = %d", got)
					}
					// A dropped answer is not carried to a resume either.
					if carried := r.checkpoint().AutoAnswers; len(carried) != 0 {
						t.Errorf("carried answers = %+v", carried)
					}
					if mode == "llm_or_human" {
						if !errors.Is(err, runtime.ErrRunPaused) {
							t.Fatalf("run = %v, want a pause", err)
						}
						return
					}
					if err == nil || errors.Is(err, runtime.ErrRunPaused) || r.status() != store.RunStatusFailedResumable {
						t.Fatalf("run = %v (%s), want the node to fail", err, r.status())
					}
				})
			}
		}
	}
}

func TestAnswererMatrix_AFailedAnswererHandsOverOrFailsEverywhere(t *testing.T) {
	for _, p := range placements {
		for _, mode := range []string{"llm_or_human", "llm"} {
			t.Run(p.String()+" "+mode, func(t *testing.T) {
				r, _ := newPlacedRig(t, p, agentBot(agentMode(mode)), 1)
				r.provider.Reply = func(int, map[string]string) (map[string]any, error) {
					return nil, errors.New("overloaded")
				}
				err := r.runIn(p.sandboxed)
				assertPlacement(t, r, p)
				if mode == "llm_or_human" {
					if !errors.Is(err, runtime.ErrRunPaused) {
						t.Fatalf("run = %v, want a pause", err)
					}
					assertHandOver(r, "worker", store.HandoffAnswererFailed, true)
					if err := r.engineIn(p.sandboxed).Resume(context.Background(), "run",
						map[string]any{delegate.AskUserQuestionKey: "postgres"}); err != nil {
						t.Fatalf("resume: %v", err)
					}
					return
				}
				if err == nil || errors.Is(err, runtime.ErrRunPaused) || r.status() != store.RunStatusFailedResumable {
					t.Fatalf("run = %v (%s), want the node to fail", err, r.status())
				}
			})
		}
	}
}
