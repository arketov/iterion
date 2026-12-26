package model

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/tool"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/dsl/parser"
)

// Under a sandbox too the answerer works on a copy: the asking node's own
// conversation is what it was once the answer is in.
func TestAnswererAgent_UnderASandboxTheNodesConversationIsUnchanged(t *testing.T) {
	parsed, err := parser.Parse("x.bot", `prompt sys:
  Be careful.

agent worker:
  backend: claw
  model: "openai/gpt-5"
  tools: [read_file]
  system: sys
  user: sys

workflow w:
  worktree: none
  sandbox: none
  entry: worker
  worker -> done
`)
	if err != nil {
		t.Fatal(err)
	}
	compiled := ir.Compile(parsed.File)
	if compiled.Workflow == nil {
		t.Fatalf("compile: %v", compiled.Diagnostics)
	}
	tools := tool.NewRegistry()
	if err := tool.RegisterClawBuiltins(tools, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := tools.RegisterBuiltin("todo_write", "todo_write", json.RawMessage(`{"type":"object"}`),
		func(context.Context, json.RawMessage) (string, error) { return "ok", nil }); err != nil {
		t.Fatal(err)
	}
	backends := delegate.NewRegistry()
	backends.Register(delegate.BackendClaw, NewClawBackend(NewRegistry(), EventHooks{}, RetryPolicy{MaxAttempts: 1}))
	e := NewClawExecutor(NewRegistry(), compiled.Workflow, WithBackendRegistry(backends), WithToolRegistry(tools))

	// The fake runner makes one call, reads the launcher's reply, then answers.
	says := func(name string, envelope delegate.Envelope) string {
		raw, err := json.Marshal(envelope)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	call, err := delegate.NewToolCallEnvelope("call-1", "write_file", json.RawMessage(`{"path":"new.txt","content":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	box := &fakeRunnerSandbox{self: self, args: []string{filepath.Join(t.TempDir(), "captured.ndjson"),
		says("call.ndjson", call),
		says("result.ndjson", resultEnvelope(t, map[string]any{delegate.AskUserQuestionKey: "postgres"}))}}
	e.SetSandbox(box)

	conversation := func() []api.Message {
		return []api.Message{forkText("user", "Work."), forkText("assistant", "NODE-REPLY")}
	}
	e.sessions.save("run", "worker", conversation())

	got := e.Answer(context.Background(), AnswerRequest{
		RunID:     "run",
		Node:      compiled.Workflow.Nodes["worker"],
		Mode:      ir.InteractionLLM,
		Level:     ir.InteractionContextAgent,
		Questions: map[string]any{delegate.AskUserQuestionKey: "which database?"},
		Model:     "openai/gpt-5",
		Session: AnswerSession{
			Backend:          delegate.BackendClaw,
			Conversation:     forkFixture(t, forkText("assistant", "NODE-REPLY")),
			PendingToolUseID: "toolu_ask",
		},
	})
	if got.Outcome != AnswerAnswered {
		t.Fatalf("result = %+v (%v)", got, got.Err)
	}
	if box.spawned.Load() != 1 {
		t.Fatalf("runners = %d, want the answer's one", box.spawned.Load())
	}
	if after := e.sessions.load("run", "worker"); !reflect.DeepEqual(after, conversation()) {
		t.Errorf("the node's conversation changed: %+v", after)
	}
}
