package model_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/backend/secretguard"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

const agentAnswerBot = `prompt sys:
  Be careful.

prompt usr:
  Work.

prompt asks:
  Answer the question.

agent worker:
  backend: claw
  model: "test/test-model"
%s  system: sys
  user: usr

workflow w:
  worktree: none
  sandbox: none
  entry: worker
  worker -> done
`

var allNodeTools = []string{"tools: [read_file, grep, glob, bash, write_file, web_fetch]"}

// agentAnswer is one claw agent's question, answered at interaction_context
// agent over the fake provider.
type agentAnswer struct {
	t        *testing.T
	rig      *answererstand.Rig
	provider *answererstand.Provider
	options  []model.ClawExecutorOption
}

func newAgentAnswer(t *testing.T, nodeLines ...string) *agentAnswer {
	t.Helper()
	answererstand.NoNetwork(t)
	var lines strings.Builder
	for _, line := range nodeLines {
		lines.WriteString("  " + line + "\n")
	}
	provider := &answererstand.Provider{}
	rig, err := answererstand.NewRig(strings.Replace(agentAnswerBot, "%s", lines.String(), 1), t.TempDir(), provider)
	if err != nil {
		t.Fatal(err)
	}
	return &agentAnswer{t: t, rig: rig, provider: provider}
}

// request is a question the node asked from a conversation in which it said
// NODE-REPLY.
func (a *agentAnswer) request(mode ir.InteractionMode) model.AnswerRequest {
	return model.AnswerRequest{
		RunID:        "run",
		Node:         a.rig.Workflow.Nodes["worker"],
		Mode:         mode,
		Level:        ir.InteractionContextAgent,
		Questions:    map[string]any{delegate.AskUserQuestionKey: "which database?"},
		Model:        answererstand.ModelSpec,
		SystemPrompt: "asks",
		Session: model.AnswerSession{
			Backend: delegate.BackendClaw,
			Conversation: answererstand.Conversation(
				answererstand.Said("user", "Work."),
				answererstand.Said("assistant", "NODE-REPLY: I looked at the schema."),
			),
			PendingToolUseID: answererstand.PendingAskID,
		},
		Task: model.NodeTask{System: "Be careful.", User: "Work."},
	}
}

func (a *agentAnswer) answer(req model.AnswerRequest) model.AnswerResult {
	a.t.Helper()
	a.rig.ExecutorOptions = a.options
	return a.rig.Executor().Answer(context.Background(), req)
}

// calls scripts the loop: one turn making calls, then a turn without any.
func (a *agentAnswer) calls(calls ...answererstand.Call) {
	turn := 0
	a.provider.Loop = func(int, api.CreateMessageRequest) (answererstand.Step, error) {
		turn++
		if turn == 1 {
			return answererstand.Step{Calls: calls}, nil
		}
		return answererstand.Step{Text: "ready"}, nil
	}
}

func (a *agentAnswer) write(path, content string) {
	a.t.Helper()
	full := filepath.Join(a.rig.Dir(), path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		a.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		a.t.Fatal(err)
	}
}

// results are the tool results of the last message of the n-th request, in the
// order of the calls.
func (a *agentAnswer) results(n int) []api.ContentBlock {
	a.t.Helper()
	requests := a.provider.Requests()
	if len(requests) <= n {
		a.t.Fatalf("provider calls = %d, want more than %d", len(requests), n)
	}
	last := requests[n].Messages[len(requests[n].Messages)-1]
	var out []api.ContentBlock
	for _, block := range last.Content {
		if block.Type == "tool_result" {
			out = append(out, block)
		}
	}
	return out
}

func offeredTools(req api.CreateMessageRequest) []string {
	var names []string
	for _, tool := range req.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

func systemText(req api.CreateMessageRequest) string {
	if len(req.SystemBlocks) == 0 {
		return req.System
	}
	var parts []string
	for _, block := range req.SystemBlocks {
		parts = append(parts, block.Text)
	}
	return strings.Join(parts, "")
}

// wire is everything a request says, as text.
func wire(req api.CreateMessageRequest) string {
	var b strings.Builder
	b.WriteString(systemText(req))
	var write func(blocks []api.ContentBlock)
	write = func(blocks []api.ContentBlock) {
		for _, block := range blocks {
			b.WriteString("\n" + block.Text)
			for _, v := range block.Input {
				if s, ok := v.(string); ok {
					b.WriteString("\n" + s)
				}
			}
			write(block.Content)
		}
	}
	for _, m := range req.Messages {
		write(m.Content)
	}
	return b.String()
}

func TestAnswererAgent_ClawForksTheConversationAndReadsWithTheNodesTools(t *testing.T) {
	a := newAgentAnswer(t, allNodeTools...)
	a.write("notes.txt", "WORKSPACE-NOTE: postgres")
	a.calls(answererstand.Call{Name: "read_file", Input: map[string]any{"path": "notes.txt"}})
	req := a.request(ir.InteractionLLMOrHuman)
	var reported []model.AnswerCall
	req.OnCall = func(c model.AnswerCall) { reported = append(reported, c) }

	got := a.answer(req)
	if got.Outcome != model.AnswerAnswered {
		t.Fatalf("outcome = %q (%v)", got.Outcome, got.Err)
	}
	if got.Answers[delegate.AskUserQuestionKey] != "answer to "+delegate.AskUserQuestionKey || len(got.Answers) != 1 {
		t.Errorf("answers = %v", got.Answers)
	}

	// Two turns of the loop, then the structured pass: one call more than steps.
	requests := a.provider.Requests()
	if len(requests) != 3 {
		t.Fatalf("provider calls = %d, want 3", len(requests))
	}
	for i := range 2 {
		if names := offeredTools(requests[i]); !slices.Equal(names, []string{"glob", "grep", "read_file"}) {
			t.Errorf("turn %d offers %v", i+1, names)
		}
	}
	if names := offeredTools(requests[2]); !slices.Equal(names, []string{answererstand.SchemaTool}) {
		t.Errorf("the final pass offers %v", names)
	}
	for i, r := range requests {
		if text := systemText(r); text != "Answer the question." {
			t.Errorf("system of call %d = %q", i+1, text)
		}
	}
	// The history of the node, and its system prompt beside the question.
	first := wire(requests[0])
	for _, part := range []string{"NODE-REPLY", "<system>\nBe careful.", "which database?"} {
		if !strings.Contains(first, part) {
			t.Errorf("the first turn lacks %q:\n%s", part, first)
		}
	}
	// The node's user prompt is the history's first message, not a block again;
	// the call that asked is not replayed.
	if strings.Contains(first, "<user>") || strings.Contains(first, "<node_history") {
		t.Errorf("the first turn repeats the node's task:\n%s", first)
	}
	for _, m := range requests[0].Messages {
		for _, block := range m.Content {
			if block.Type == "tool_use" {
				t.Errorf("the unanswered call is replayed: %+v", block)
			}
		}
	}
	if results := a.results(1); len(results) != 1 || results[0].IsError || !strings.Contains(results[0].Content[0].Text, "WORKSPACE-NOTE") {
		t.Errorf("read_file = %+v", results)
	}

	// Every call reports its cost as it ends, and the bill is their sum.
	tokens := 0
	for _, c := range reported {
		tokens += c.Tokens
	}
	if len(reported) != 3 || tokens != 45 || got.Spend["_tokens"] != 45 {
		t.Errorf("reported = %+v, spend = %v", reported, got.Spend)
	}
}

func TestAnswererAgent_ToolSetIsTheIntersectionWithTheNodesTools(t *testing.T) {
	for name, tc := range map[string]struct {
		lines []string
		want  []string
	}{
		"writers, the shell and the network stay with the node": {allNodeTools, []string{"glob", "grep", "read_file"}},
		"one reading tool":            {[]string{"tools: [read_file, bash]"}, []string{"read_file"}},
		"authored spellings resolve":  {[]string{"tools: [Read, Grep]"}, []string{"grep", "read_file"}},
		"readonly changes nothing":    {append([]string{"readonly: true"}, allNodeTools...), []string{"glob", "grep", "read_file"}},
		"no board through the grants": {append([]string{"capabilities: [board.read]"}, allNodeTools...), []string{"glob", "grep", "read_file"}},
		"no tools line":               {nil, nil},
		"an empty list":               {[]string{"tools: []"}, nil},
		"only tools outside the list": {[]string{"tools: [workspace_grep]"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAgentAnswer(t, tc.lines...)
			got := a.answer(a.request(ir.InteractionLLM))
			if got.Outcome != model.AnswerAnswered {
				t.Fatalf("outcome = %q (%v)", got.Outcome, got.Err)
			}
			requests := a.provider.Requests()
			if tc.want == nil {
				// No loop: one structured call on the digest's request.
				if len(requests) != 1 || !slices.Equal(offeredTools(requests[0]), []string{answererstand.SchemaTool}) {
					t.Fatalf("requests = %d, want one carrying the answer's schema alone", len(requests))
				}
				if text := wire(requests[0]); !strings.Contains(text, "<node_task>") || !strings.Contains(text, "<user>\nWork.") {
					t.Errorf("message:\n%s", text)
				}
				return
			}
			if len(requests) != 2 {
				t.Fatalf("provider calls = %d, want the loop's turn and the final pass", len(requests))
			}
			if names := offeredTools(requests[0]); !slices.Equal(names, tc.want) {
				t.Errorf("offered = %v, want %v", names, tc.want)
			}
		})
	}
}

// A launch that turns codemode on reaches the node; the answerer is offered
// its reading tools and nothing else.
func TestAnswererAgent_ARunThatTurnsCodemodeOnOffersTheReadingToolsAlone(t *testing.T) {
	a := newAgentAnswer(t, allNodeTools...)
	a.options = []model.ClawExecutorOption{model.WithCodemodeOverride("on")}
	a.write("notes.txt", "note")
	a.calls(answererstand.Call{Name: "read_file", Input: map[string]any{"path": "notes.txt"}})

	got := a.answer(a.request(ir.InteractionLLM))
	if got.Outcome != model.AnswerAnswered {
		t.Fatalf("outcome = %q (%v)", got.Outcome, got.Err)
	}
	requests := a.provider.Requests()
	if len(requests) != 3 {
		t.Fatalf("provider calls = %d, want two turns of the loop and the final pass", len(requests))
	}
	for i := range 2 {
		if names := offeredTools(requests[i]); !slices.Equal(names, []string{"glob", "grep", "read_file"}) {
			t.Errorf("turn %d offers %v", i+1, names)
		}
		if text := systemText(requests[i]); text != "Answer the question." {
			t.Errorf("system of turn %d = %q", i+1, text)
		}
	}
}

// What the operator queued for the run is for the node: the answerer's loop
// neither reads it nor marks it delivered.
func TestAnswererAgent_LeavesTheOperatorsQueuedMessageToTheNode(t *testing.T) {
	a := newAgentAnswer(t, allNodeTools...)
	ctx := context.Background()
	if _, err := a.rig.Store.CreateRun(ctx, "run", "w", nil); err != nil {
		t.Fatal(err)
	}
	if err := a.rig.Store.AppendQueuedMessage(ctx, "run", store.QueuedUserMessage{
		ID: "msg", RunID: "run", Text: "OPERATOR-MESSAGE", QueuedAt: time.Now().UTC(), Status: store.QueuedMessageStatusQueued,
	}); err != nil {
		t.Fatal(err)
	}
	a.rig.ClawOptions = []model.ClawBackendOption{model.WithInbox(&model.StoreInboxBinder{Store: a.rig.Store})}
	a.write("notes.txt", "note")
	a.calls(answererstand.Call{Name: "read_file", Input: map[string]any{"path": "notes.txt"}})

	got := a.answer(a.request(ir.InteractionLLM))
	if got.Outcome != model.AnswerAnswered {
		t.Fatalf("outcome = %q (%v)", got.Outcome, got.Err)
	}
	requests := a.provider.Requests()
	if len(requests) != 3 {
		t.Fatalf("provider calls = %d, want two turns of the loop and the final pass", len(requests))
	}
	for i, r := range requests {
		if strings.Contains(wire(r), "OPERATOR-MESSAGE") {
			t.Errorf("call %d carries the operator's message:\n%s", i+1, wire(r))
		}
	}
	messages, err := a.rig.Store.ListQueuedMessages(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].Status != store.QueuedMessageStatusQueued {
		t.Errorf("messages = %+v, want the one still queued", messages)
	}
}

func TestAnswererAgent_ToolsOutsideTheSetAreUnknownToTheLoop(t *testing.T) {
	a := newAgentAnswer(t, allNodeTools...)
	a.write("kept.txt", "kept")
	before := workspaceFiles(t, a.rig.Dir())
	names := []string{"write_file", "file_edit", "bash", "web_fetch", "ask_user", "agent", "mcp__server__write"}
	var calls []answererstand.Call
	for _, name := range names {
		calls = append(calls, answererstand.Call{Name: name, Input: map[string]any{"path": "new.txt", "content": "x", "command": "echo x > new.txt"}})
	}
	a.calls(calls...)

	got := a.answer(a.request(ir.InteractionLLMOrHuman))
	if got.Outcome != model.AnswerAnswered {
		t.Fatalf("outcome = %q (%v)", got.Outcome, got.Err)
	}
	results := a.results(1)
	if len(results) != len(names) {
		t.Fatalf("results = %d, want one per call", len(results))
	}
	for i, result := range results {
		if !result.IsError || !strings.Contains(result.Content[0].Text, "unknown tool: "+names[i]) {
			t.Errorf("%s = %+v", names[i], result)
		}
	}
	if after := workspaceFiles(t, a.rig.Dir()); !slices.Equal(before, after) {
		t.Errorf("workspace = %v, was %v", after, before)
	}
}

// workspaceFiles lists every file below dir with its content.
func workspaceFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out = append(out, path+"="+string(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAnswererAgent_ReadsTheWorkspaceAndTheToolsRefuseWhatTheyRefuse(t *testing.T) {
	a := newAgentAnswer(t, allNodeTools...)
	a.write("made-by-the-node.txt", "WORKSPACE-NOTE")
	a.write(".npmrc", "//registry.example.invalid/:_authToken=NPMRC-CONTENT\n")
	a.calls(
		answererstand.Call{Name: "read_file", Input: map[string]any{"path": "made-by-the-node.txt"}},
		answererstand.Call{Name: "grep", Input: map[string]any{"pattern": "WORKSPACE", "path": "."}},
		answererstand.Call{Name: "glob", Input: map[string]any{"pattern": "*.txt", "path": "."}},
		answererstand.Call{Name: "read_file", Input: map[string]any{"path": ".npmrc"}},
		answererstand.Call{Name: "read_file", Input: map[string]any{"path": "../outside.txt"}},
	)
	if got := a.answer(a.request(ir.InteractionLLM)); got.Outcome != model.AnswerAnswered {
		t.Fatalf("outcome = %q (%v)", got.Outcome, got.Err)
	}
	results := a.results(1)
	if len(results) != 5 {
		t.Fatalf("results = %d", len(results))
	}
	for i, part := range []string{"WORKSPACE-NOTE", "made-by-the-node.txt", "made-by-the-node.txt"} {
		if results[i].IsError || !strings.Contains(results[i].Content[0].Text, part) {
			t.Errorf("result %d = %+v, want %q", i, results[i], part)
		}
	}
	for _, result := range results[3:] {
		if !result.IsError || strings.Contains(result.Content[0].Text, "NPMRC-CONTENT") {
			t.Errorf("refused read = %+v", result)
		}
	}
}

func TestAnswererAgent_PermissionPolicyRefusesInsteadOfAsking(t *testing.T) {
	a := newAgentAnswer(t, append([]string{
		"permission: ask", `allow: ["Read", "Glob"]`, `ask: ["Grep"]`, `deny: ["Read(private/**)"]`,
	}, allNodeTools...)...)
	a.write("private/notes.txt", "PRIVATE-NOTE")
	a.write("open.txt", "OPEN-NOTE")
	a.calls(
		answererstand.Call{Name: "read_file", Input: map[string]any{"path": "private/notes.txt"}},
		answererstand.Call{Name: "grep", Input: map[string]any{"pattern": "NOTE", "path": "."}},
		answererstand.Call{Name: "read_file", Input: map[string]any{"path": "open.txt"}},
	)
	got := a.answer(a.request(ir.InteractionLLMOrHuman))
	// The call that would ask is refused: the answer goes on, and nothing
	// pauses for an approval.
	if got.Outcome != model.AnswerAnswered {
		t.Fatalf("outcome = %q (%v)", got.Outcome, got.Err)
	}
	results := a.results(1)
	if len(results) != 3 {
		t.Fatalf("results = %d", len(results))
	}
	if denied := results[0].Content[0].Text; !results[0].IsError || !strings.Contains(denied, "Read(private/**)") || strings.Contains(denied, "PRIVATE-NOTE") {
		t.Errorf("deny = %+v", results[0])
	}
	if asked := results[1].Content[0].Text; !results[1].IsError || !strings.Contains(asked, "ask rule: Grep") ||
		!strings.Contains(asked, "cannot pause the run") {
		t.Errorf("ask = %+v", results[1])
	}
	if results[2].IsError || !strings.Contains(results[2].Content[0].Text, "OPEN-NOTE") {
		t.Errorf("allowed read = %+v", results[2])
	}
}

func TestAnswererAgent_ResultFollowsTheSchemaWithoutARepairRound(t *testing.T) {
	both := map[string]any{"db": "which database?", "port": "which port?"}
	for name, tc := range map[string]struct {
		mode    ir.InteractionMode
		reply   map[string]any
		outcome model.AnswerOutcome
	}{
		"both answered":           {ir.InteractionLLM, map[string]any{"db": "postgres", "port": "5432"}, model.AnswerAnswered},
		"the flag hands over":     {ir.InteractionLLMOrHuman, map[string]any{"db": "", "port": "", "needs_human_input": true}, model.AnswerNeedsHuman},
		"one question unanswered": {ir.InteractionLLM, map[string]any{"db": "postgres"}, model.AnswerFailed},
		"a value of another type": {ir.InteractionLLM, map[string]any{"db": "postgres", "port": 5432}, model.AnswerFailed},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAgentAnswer(t, allNodeTools...)
			a.provider.Reply = func(int, map[string]string) (map[string]any, error) { return tc.reply, nil }
			req := a.request(tc.mode)
			req.Questions = both
			got := a.answer(req)
			if got.Outcome != tc.outcome {
				t.Fatalf("outcome = %q (%v), want %q", got.Outcome, got.Err, tc.outcome)
			}
			if tc.outcome == model.AnswerAnswered && (got.Answers["db"] != "postgres" || got.Answers["port"] != "5432" || len(got.Answers) != 2) {
				t.Errorf("answers = %v", got.Answers)
			}
			if got := len(a.provider.Requests()); got != 2 {
				t.Errorf("provider calls = %d, want the loop's turn and one final pass", got)
			}
		})
	}
}

func TestAnswererAgent_StepLimitBoundsTheLoopNotTheHistory(t *testing.T) {
	a := newAgentAnswer(t, append([]string{"tool_max_steps: 2"}, allNodeTools...)...)
	a.write("notes.txt", "note")
	a.provider.Loop = func(int, api.CreateMessageRequest) (answererstand.Step, error) {
		return answererstand.Step{Calls: []answererstand.Call{{Name: "read_file", Input: map[string]any{"path": "notes.txt"}}}}, nil
	}
	// A history that made far more calls than the answerer may make.
	var history []api.Message
	for i := range 30 {
		id := "toolu_node_" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		history = append(history,
			api.Message{Role: "assistant", Content: []api.ContentBlock{{Type: "tool_use", ID: id, Name: "read_file", Input: map[string]any{"path": "a"}}}},
			api.Message{Role: "user", Content: []api.ContentBlock{{Type: "tool_result", ToolUseID: id, Content: []api.ContentBlock{{Type: "text", Text: "a"}}}}})
	}
	req := a.request(ir.InteractionLLM)
	req.Session.Conversation = answererstand.Conversation(history...)

	got := a.answer(req)
	if got.Outcome != model.AnswerAnswered {
		t.Fatalf("outcome = %q (%v)", got.Outcome, got.Err)
	}
	requests := a.provider.Requests()
	if len(requests) != 3 {
		t.Fatalf("provider calls = %d, want two turns of the loop and the final pass", len(requests))
	}
	if !slices.Equal(offeredTools(requests[2]), []string{answererstand.SchemaTool}) {
		t.Errorf("the last call offers %v", offeredTools(requests[2]))
	}
}

func TestAnswererAgent_HistorySecretsStayOffTheAnswerersWire(t *testing.T) {
	const secret = "s3cr3t-value-of-the-run-7f1c"
	const tokenLike = "ghp_1234567890abcdefghijklmnopqrstuvwxyz"
	a := newAgentAnswer(t, allNodeTools...)
	a.options = []model.ClawExecutorOption{model.WithSecretGuard(
		secretguard.New([]secretguard.Secret{{Name: "DB_PASSWORD", Value: secret}}, secretguard.DefaultConfig()))}
	req := a.request(ir.InteractionLLM)
	req.Session.Conversation = answererstand.Conversation(
		api.Message{Role: "assistant", Content: []api.ContentBlock{{Type: "tool_use", ID: "toolu_env", Name: "read_file", Input: map[string]any{"path": secret}}}},
		api.Message{Role: "user", Content: []api.ContentBlock{{Type: "tool_result", ToolUseID: "toolu_env",
			Content: []api.ContentBlock{{Type: "text", Text: "password=" + secret + " token " + tokenLike}}}}},
	)
	if got := a.answer(req); got.Outcome != model.AnswerAnswered {
		t.Fatalf("outcome = %q (%v)", got.Outcome, got.Err)
	}
	for i, r := range a.provider.Requests() {
		if text := wire(r); strings.Contains(text, secret) || strings.Contains(text, tokenLike) {
			t.Errorf("call %d carries a secret:\n%s", i+1, text)
		}
	}
}

func TestAssessFork_ClawNeedsAReadableSnapshot(t *testing.T) {
	a := newAgentAnswer(t, allNodeTools...)
	ex := a.rig.Executor()
	for name, tc := range map[string]struct {
		conversation []byte
		want         string
	}{
		"a snapshot":            {a.request(ir.InteractionLLM).Session.Conversation, ""},
		"none (the JSON reply)": {nil, store.DegradedNoTranscript},
		"unreadable":            {[]byte(`{"messages":1}`), store.DegradedNoTranscript},
		"the ask alone":         {answererstand.Conversation(), store.DegradedNoTranscript},
	} {
		t.Run(name, func(t *testing.T) {
			req := a.request(ir.InteractionLLM)
			req.Session.Conversation = tc.conversation
			first, second := ex.AssessFork(context.Background(), req), ex.AssessFork(context.Background(), req)
			if first.Reason != tc.want || second != first {
				t.Errorf("assessment = %+v then %+v, want %q", first, second, tc.want)
			}
		})
	}
	if got := len(a.provider.Requests()); got != 0 {
		t.Errorf("model calls = %d", got)
	}
}
