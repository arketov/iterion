package e2e

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/dsl/ir"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/store"
)

// The live answerer target needs the node's ask_user to leave the tool: with the
// harness's auto-answer the answerer is never called and the paid run can only
// fail. Proved on the executor that target builds, over a loopback Messages API.
// Not parallel: it sets the process environment.
func TestLiveExecutor_AskUserPauseOptionLeavesTheQuestionToTheInteraction(t *testing.T) {
	const question = "What is the release marker?"
	for name, tc := range map[string]struct {
		opts   []liveExecutorOption
		pauses bool
	}{
		"by default the harness answers inside the tool": {},
		"with the option the question pauses the node":   {opts: []liveExecutorOption{withLiveAskUserPause()}, pauses: true},
	} {
		t.Run(name, func(t *testing.T) {
			knobProbeEnv(t, nil)
			answererstand.NoNetwork(t)
			stub := &hostCapStub{call: "ask_user", input: `{"question":"` + question + `"}`}
			server := httptest.NewServer(stub)
			t.Cleanup(server.Close)
			t.Setenv("ANTHROPIC_API_KEY", "fixture-key")
			t.Setenv("ANTHROPIC_BASE_URL", server.URL)

			wf := compileFixture(t, "feat_answerer_agent.bot")
			node, ok := wf.Nodes["worker"].(*ir.AgentNode)
			if !ok {
				t.Fatalf("worker = %T, want an agent", wf.Nodes["worker"])
			}
			// The stub only ends the loop; the question is raised inside it.
			node.OutputSchema = ""
			s, err := store.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			quiet := iterlog.New(iterlog.LevelError, io.Discard)
			executor := newLiveExecutor(t, wf, s, "ask-user", t.TempDir(), append(tc.opts, withLiveLogger(quiet))...)
			t.Cleanup(func() { _ = executor.Close() })

			_, err = executor.Execute(context.Background(), node, map[string]any{})

			var asked *model.ErrNeedsInteraction
			if tc.pauses {
				if !errors.As(err, &asked) {
					t.Fatalf("err = %v, want the node waiting for an answer", err)
				}
				if got := asked.Questions[delegate.AskUserQuestionKey]; got != question {
					t.Errorf("question = %v, want %q", got, question)
				}
				return
			}
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			stub.mu.Lock()
			defer stub.mu.Unlock()
			if !strings.Contains(strings.Join(stub.results, "\n"), "Auto-answer (live e2e test") {
				t.Errorf("tool results = %v, want the harness's auto-answer", stub.results)
			}
		})
	}
}
