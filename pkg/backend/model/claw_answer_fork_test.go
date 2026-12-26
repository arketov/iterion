package model

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/permission"
	"github.com/arketov/iterion/pkg/backend/tool"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/dsl/parser"
	"github.com/arketov/iterion/pkg/store"
)

func forkFixture(t *testing.T, messages ...api.Message) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(append(messages, api.Message{Role: "assistant", Content: []api.ContentBlock{
		{Type: "tool_use", ID: "toolu_ask", Name: "ask_user", Input: map[string]any{"question": "which database?"}},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func forkText(role, text string) api.Message {
	return api.Message{Role: role, Content: []api.ContentBlock{{Type: "text", Text: text}}}
}

func TestForkConversation_CleansMasksAndLivesOnlyUntilReleased(t *testing.T) {
	conversation := forkFixture(t,
		forkText("user", "Work."),
		api.Message{Role: "assistant", Content: []api.ContentBlock{
			{Type: "thinking", Text: "PROVIDER-ONLY"},
			{Type: "text", Text: "the value is hidden-value"},
			{Type: "tool_use", ID: "toolu_orphan", Name: "bash", Input: map[string]any{"command": "ORPHAN-CALL"}},
			{Type: "tool_use", ID: "toolu_read", Name: "read_file", Input: map[string]any{"path": "hidden-value"}},
		}},
		api.Message{Role: "user", Content: []api.ContentBlock{
			{Type: "tool_result", ToolUseID: "toolu_read", Content: []api.ContentBlock{{Type: "text", Text: "file holds hidden-value"}}},
		}},
	)
	before := slices.Clone(conversation)
	src := delegate.ForkSource{
		Conversation:     conversation,
		PendingToolUseID: "toolu_ask",
		MaskText:         func(s string) string { return strings.ReplaceAll(s, "hidden-value", "[MASKED]") },
	}
	b := NewClawBackend(NewRegistry(), EventHooks{}, RetryPolicy{})
	sessions := newNodeSessionStore()
	ctx := withRuntimeContext(context.Background(), "run", sessions)

	// Assessing reads the snapshot and writes nothing.
	if reason := b.AssessFork(src); reason != "" {
		t.Fatalf("assessment = %q", reason)
	}
	if got := sessions.LoadSnapshot("run", "worker_interaction#1"); got != nil {
		t.Fatalf("assessing wrote a conversation: %s", got)
	}

	release, err := b.ForkConversation(ctx, "worker_interaction#1", src)
	if err != nil {
		t.Fatal(err)
	}
	forked := string(sessions.LoadSnapshot("run", "worker_interaction#1"))
	for _, gone := range []string{"PROVIDER-ONLY", "ORPHAN-CALL", "toolu_ask", "hidden-value"} {
		if strings.Contains(forked, gone) {
			t.Errorf("the fork carries %q:\n%s", gone, forked)
		}
	}
	for _, kept := range []string{"Work.", "[MASKED]", "toolu_read"} {
		if !strings.Contains(forked, kept) {
			t.Errorf("the fork lacks %q:\n%s", kept, forked)
		}
	}
	if !slices.Equal(before, src.Conversation) {
		t.Error("the question's snapshot was changed")
	}
	// The node's own conversation is not the answerer's.
	if got := sessions.LoadSnapshot("run", "worker"); got != nil {
		t.Errorf("the node's conversation was written: %s", got)
	}
	release()
	if got := sessions.LoadSnapshot("run", "worker_interaction#1"); got != nil {
		t.Errorf("after the release: %s", got)
	}
}

func TestForkConversation_NeedsAStoreAndAKey(t *testing.T) {
	b := NewClawBackend(NewRegistry(), EventHooks{}, RetryPolicy{})
	src := delegate.ForkSource{Conversation: forkFixture(t, forkText("user", "Work."))}
	for name, ctx := range map[string]context.Context{
		"no run": context.Background(),
		"no key": withRuntimeContext(context.Background(), "run", newNodeSessionStore()),
	} {
		key := "worker_interaction#1"
		if name == "no key" {
			key = ""
		}
		if _, err := b.ForkConversation(ctx, key, src); err == nil {
			t.Errorf("%s: forked", name)
		}
	}
}

func TestAssessFork_SandboxedSnapshotOverTheChannelIsNoTranscript(t *testing.T) {
	b := NewClawBackend(NewRegistry(), EventHooks{}, RetryPolicy{})
	huge, err := json.Marshal(unshrinkableSlotConversation())
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		src  delegate.ForkSource
		want string
	}{
		"fits, sandboxed":      {delegate.ForkSource{Conversation: forkFixture(t, forkText("user", "Work.")), Sandboxed: true}, ""},
		"too big, on the host": {delegate.ForkSource{Conversation: huge}, ""},
		"too big, under a box": {delegate.ForkSource{Conversation: huge, Sandboxed: true}, store.DegradedNoTranscript},
	} {
		if got := b.AssessFork(tc.src); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// The sandboxed answerer: what crosses to the in-container runner, what the
// launcher refuses to execute, and what is left afterwards.
func TestAnswererAgent_UnderASandboxTheBoundaryCarriesTheSameRestrictions(t *testing.T) {
	const bot = `prompt sys:
  Be careful.

agent worker:
  backend: claw
  model: "openai/gpt-5"
  tools: [read_file, grep, glob, bash, write_file]
  permission: ask
  allow: ["Read", "Glob"]
  ask: ["Grep"]
  system: sys
  user: sys

workflow w:
  worktree: none
  sandbox: none
  entry: worker
  worker -> done
`
	parsed, err := parser.Parse("x.bot", bot)
	if err != nil {
		t.Fatal(err)
	}
	compiled := ir.Compile(parsed.File)
	if compiled.Workflow == nil {
		t.Fatalf("compile: %v", compiled.Diagnostics)
	}
	dir := t.TempDir()
	tools := tool.NewRegistry()
	if err := tool.RegisterClawBuiltins(tools, dir); err != nil {
		t.Fatal(err)
	}
	// The task's assembly appends claw's task list to a node's tools, as every
	// engine registers it.
	if err := tools.RegisterBuiltin("todo_write", "todo_write", json.RawMessage(`{"type":"object"}`),
		func(context.Context, json.RawMessage) (string, error) { return "ok", nil }); err != nil {
		t.Fatal(err)
	}
	backends := delegate.NewRegistry()
	backends.Register(delegate.BackendClaw, NewClawBackend(NewRegistry(), EventHooks{}, RetryPolicy{MaxAttempts: 1}))
	e := NewClawExecutor(NewRegistry(), compiled.Workflow, WithBackendRegistry(backends), WithToolRegistry(tools))

	// The runner: keeps what it is sent up to the task, asks the launcher to
	// run a tool the task never declared, keeps the reply and answers.
	says := func(envs ...delegate.Envelope) string {
		var lines strings.Builder
		for _, env := range envs {
			raw, err := json.Marshal(env)
			if err != nil {
				t.Fatal(err)
			}
			lines.Write(raw)
			lines.WriteByte('\n')
		}
		path := filepath.Join(t.TempDir(), "says.ndjson")
		if err := os.WriteFile(path, []byte(lines.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	call, err := delegate.NewToolCallEnvelope("call-1", "write_file", json.RawMessage(`{"path":"new.txt","content":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	captured := filepath.Join(t.TempDir(), "captured.ndjson")
	box := &scriptedSandbox{
		script: `while IFS= read -r line; do printf '%s\n' "$line" >>"$1"; case "$line" in *'"type":"task"'*) break;; esac; done; ` +
			`cat "$2"; IFS= read -r reply; printf '%s\n' "$reply" >>"$1"; cat "$3"`,
		args: []string{filepath.ToSlash(captured), filepath.ToSlash(says(call)),
			filepath.ToSlash(says(resultEnvelope(t, map[string]any{delegate.AskUserQuestionKey: "postgres", "needs_human_input": false})))},
	}
	e.SetSandbox(box)

	got := e.Answer(context.Background(), AnswerRequest{
		RunID:     "run",
		Node:      compiled.Workflow.Nodes["worker"],
		Mode:      ir.InteractionLLMOrHuman,
		Level:     ir.InteractionContextAgent,
		Questions: map[string]any{delegate.AskUserQuestionKey: "which database?"},
		Model:     "openai/gpt-5",
		Session: AnswerSession{
			Backend:          delegate.BackendClaw,
			Conversation:     forkFixture(t, forkText("assistant", "NODE-REPLY")),
			PendingToolUseID: "toolu_ask",
		},
	})
	if got.Outcome != AnswerAnswered || got.Answers[delegate.AskUserQuestionKey] != "postgres" {
		t.Fatalf("result = %+v (%v)", got, got.Err)
	}
	if n := box.spawned.Load(); n != 1 {
		t.Errorf("runners = %d, want the answer's one", n)
	}

	raw, err := os.ReadFile(captured)
	if err != nil {
		t.Fatal(err)
	}
	envs := map[delegate.EnvelopeType]delegate.Envelope{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var env delegate.Envelope
		if err := json.Unmarshal([]byte(line), &env); err != nil {
			t.Fatalf("captured %q: %v", line, err)
		}
		envs[env.Type] = env
	}
	if _, announced := envs[delegate.EnvelopeApprovalChannel]; announced {
		t.Error("an approval channel was announced to the answerer's runner")
	}
	if replay := string(envs[delegate.EnvelopeSessionReplay].Data); !strings.Contains(replay, "NODE-REPLY") || strings.Contains(replay, "toolu_ask") {
		t.Errorf("replayed history = %s", replay)
	}
	var policy permission.PolicyConfig
	if err := json.Unmarshal(envs[delegate.EnvelopePermissionPolicy].Data, &policy); err != nil || !policy.RefuseAsks {
		t.Errorf("policy = %+v (%v), want asks refused", policy, err)
	}
	var task delegate.IOTask
	if err := json.Unmarshal(envs[delegate.EnvelopeTask].Data, &task); err != nil {
		t.Fatal(err)
	}
	var declared []string
	for _, td := range task.ToolDefs {
		declared = append(declared, td.Name)
	}
	slices.Sort(declared)
	if !task.SchemaFinalPass || !slices.Equal(declared, []string{"glob", "grep", "read_file"}) || task.InteractionEnabled {
		t.Errorf("task: final pass = %v, tools = %v, interaction = %v", task.SchemaFinalPass, declared, task.InteractionEnabled)
	}
	if reply := string(envs[delegate.EnvelopeToolResult].Data); !strings.Contains(reply, "was not advertised") {
		t.Errorf("reply to the undeclared call = %s", reply)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
		t.Errorf("the undeclared tool ran on the host: %v", err)
	}
	if !strings.HasPrefix(task.SessionSlot, "worker_interaction#") {
		t.Errorf("session key = %q", task.SessionSlot)
	}
	if left := e.sessions.LoadSnapshot("run", task.SessionSlot); left != nil {
		t.Errorf("the answerer's conversation is left: %s", left)
	}
}
