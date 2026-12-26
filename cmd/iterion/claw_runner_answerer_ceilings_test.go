package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/sandbox"
	"github.com/arketov/iterion/pkg/store"
)

// The answerer's model is a priced one, so a cost ceiling below one call of it
// can be exceeded.
const answererBoxCeilingBot = `prompt sys:
  Be careful.

prompt usr:
  Work.

agent worker:
  backend: claw
  model: "test/test-model"
  tools: [read_file]
  interaction: llm_or_human
  interaction_model: "anthropic/claude-opus-5"
  interaction_context: agent
  interaction_max_cost_usd: %COST%
  system: sys
  user: usr

workflow w:
  worktree: none
  sandbox: none
  entry: worker
  worker -> done
`

// pinnedBoxExecutor keeps the sandbox it was given: the engine of a run
// declared without one clears it otherwise.
type pinnedBoxExecutor struct{ *model.ClawExecutor }

func (pinnedBoxExecutor) SetSandbox(sandbox.Run) {}

// The ceilings and an answerer failure hold around claw's agent loop when it
// runs in the box as they do on the host.
func TestClawRunnerAnswerer_CeilingsAndFailureHandOverInsideTheSandbox(t *testing.T) {
	for name, tc := range map[string]struct {
		cost    string
		elapse  time.Duration
		reply   map[string]any
		limit   string
		handoff string
	}{
		"cost":    {cost: "0.00001", limit: "interaction_max_cost_usd", handoff: store.HandoffLimitCost},
		"time":    {cost: "0", elapse: 181 * time.Second, limit: "interaction_timeout", handoff: store.HandoffLimitTimeout},
		"failure": {cost: "0", reply: map[string]any{"unrelated": "x"}, handoff: store.HandoffAnswererFailed},
	} {
		for _, sandboxed := range []bool{false, true} {
			placement := "host "
			if sandboxed {
				placement = "sandboxed "
			}
			t.Run(placement+name, func(t *testing.T) {
				endpoint, env, stand := answererStand(t)
				dir := stand.Dir()
				answererWorkspace(t, dir, map[string]string{"note.txt": "WORKSPACE-NOTE: postgres"})
				rig, err := answererstand.NewRig(strings.Replace(answererBoxCeilingBot, "%COST%", tc.cost, 1), dir, &answererstand.Provider{})
				if err != nil {
					t.Fatal(err)
				}
				rig.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
					if n == 1 {
						return answererstand.AskWith(map[string]any{delegate.AskUserQuestionKey: "which database?"},
							answererstand.Conversation(answererstand.Said("user", "Work."))), nil
					}
					return answererstand.Success(), nil
				}
				endpoint.script([]answererstand.Call{{Name: "read_file", Input: map[string]any{"path": "note.txt"}}}, tc.reply)
				timers := &answererstand.Timers{}
				rig.EngineOptions = []runtime.EngineOption{runtime.WithAnswererTimer(timers.After)}
				if tc.elapse > 0 {
					endpoint.onTurn = func() { timers.Advance(tc.elapse) }
				}

				executor := rig.Executor()
				executor.SetWorkDir(dir)
				var ex runtime.NodeExecutor = executor
				box := &answererBox{workspace: dir, env: env}
				if sandboxed {
					executor.SetSandbox(box)
					ex = pinnedBoxExecutor{executor}
				}
				ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
				defer cancel()
				if err := rig.EngineWith(ex).Run(ctx, "run", nil); !errors.Is(err, runtime.ErrRunPaused) {
					t.Fatalf("run = %v, want the question handed to a person", err)
				}

				if sandboxed && box.launches.Load() == 0 {
					t.Error("the answerer's loop never entered the box")
				}
				events, err := rig.Store.LoadEvents(context.Background(), "run")
				if err != nil {
					t.Fatal(err)
				}
				var limit, handoff any
				for _, event := range events {
					switch event.Type {
					case store.EventInteractionAutoAnswered:
						t.Errorf("the dropped answer was journalled: %v", event.Data)
					case store.EventInteractionContextDegraded:
						t.Errorf("degraded: %v", event.Data)
					case store.EventInteractionLimitExceeded:
						limit = event.Data["limit"]
					case store.EventHumanInputRequested:
						handoff = event.Data["handoff_reason"]
					}
				}
				wantLimit := any(nil)
				if tc.limit != "" {
					wantLimit = tc.limit
				}
				if limit != wantLimit || handoff != tc.handoff {
					t.Errorf("limit = %v, handoff = %v, want %v and %q", limit, handoff, wantLimit, tc.handoff)
				}
			})
		}
	}
}
