package model_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/backend/secretguard"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
	"github.com/arketov/iterion/pkg/dsl/ir"
)

// A known secret of a tool result in the history reaches the answerer's model
// as its placeholder, and a value that only looks like one is masked.
func TestAnswererAgent_HistorySecretArrivesAsAPlaceholderAndALookalikeMasked(t *testing.T) {
	const secret = "s3cr3t-value-of-the-run-7f1c"
	const tokenLike = "ghp_1234567890abcdefghijklmnopqrstuvwxyz"
	guard := secretguard.New([]secretguard.Secret{{Name: "DB_PASSWORD", Value: secret}}, secretguard.DefaultConfig())
	a := newAgentAnswer(t, allNodeTools...)
	a.options = []model.ClawExecutorOption{model.WithSecretGuard(guard)}
	req := a.request(ir.InteractionLLM)
	req.Session.Conversation = answererstand.Conversation(
		api.Message{Role: "assistant", Content: []api.ContentBlock{{Type: "tool_use", ID: "toolu_env", Name: "read_file", Input: map[string]any{"path": ".env"}}}},
		api.Message{Role: "user", Content: []api.ContentBlock{{Type: "tool_result", ToolUseID: "toolu_env",
			Content: []api.ContentBlock{{Type: "text", Text: "password=" + secret + " token " + tokenLike}}}}},
	)
	if got := a.answer(req); got.Outcome != model.AnswerAnswered {
		t.Fatalf("outcome = %q (%v)", got.Outcome, got.Err)
	}

	requests := a.provider.Requests()
	if len(requests) == 0 {
		t.Fatal("the answerer's model was not called")
	}
	var result string
	for _, message := range requests[0].Messages {
		for _, block := range message.Content {
			if block.Type == "tool_result" {
				raw, err := json.Marshal(block.Content)
				if err != nil {
					t.Fatal(err)
				}
				result += string(raw)
			}
		}
	}
	placeholder, err := json.Marshal("password=" + guard.Redact(secret))
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Trim(string(placeholder), `"`); !strings.Contains(result, want) {
		t.Errorf("the tool result lacks the placeholder %q: %s", want, result)
	}
	if strings.Contains(result, secret) || strings.Contains(result, tokenLike) {
		t.Errorf("the tool result carries the value: %s", result)
	}
	// Something stands where the token was.
	if _, after, ok := strings.Cut(result, " token "); !ok || strings.HasPrefix(after, `"`) {
		t.Errorf("the token was dropped without a mark: %s", result)
	}
}

// The loop of an agent answerer must start by reading: its first turn is a
// forced tool call, and the turns after a read choose freely.
func TestAnswererAgent_TheFirstTurnOfTheLoopIsAToolCall(t *testing.T) {
	a := newAgentAnswer(t, allNodeTools...)
	a.write("notes.txt", "WORKSPACE-NOTE: postgres")
	a.calls(answererstand.Call{Name: "read_file", Input: map[string]any{"path": "notes.txt"}})
	if got := a.answer(a.request(ir.InteractionLLM)); got.Outcome != model.AnswerAnswered {
		t.Fatalf("outcome = %q (%v)", got.Outcome, got.Err)
	}
	requests := a.provider.Requests()
	if len(requests) != 3 {
		t.Fatalf("provider calls = %d, want two turns and the structured pass", len(requests))
	}
	if choice := requests[0].ToolChoice; choice == nil || choice.Type != "any" {
		t.Errorf("first turn tool_choice = %+v, want any", choice)
	}
	if choice := requests[1].ToolChoice; choice != nil && choice.Type == "any" {
		t.Errorf("the turn after a read is still forced: %+v", choice)
	}
}
