package main

// The agent answerer under a sandbox against the same answerer without one.
// Only the process launch is simulated: the box is this test binary running
// the real __claw-runner loop, and the model is a Messages API endpoint on
// loopback that both placements call.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/sandbox"
)

const answererBoxBot = `prompt sys:
  Be careful.

prompt usr:
  Work.

prompt asks:
  Answer the question.

agent worker:
  backend: claw
  model: "test/test-model"
  tools: [read_file, grep, glob, bash, write_file, web_fetch]
  system: sys
  user: usr

workflow w:
  worktree: none
  sandbox: none
  entry: worker
  worker -> done
`

const answererBoxModel = "anthropic/claude-test-model"

// answererBox is the sandbox double: its runner command is this test binary,
// started in workspace with the env a container would hold.
type answererBox struct {
	workspace string
	env       []string
	launches  atomic.Int32
}

func (*answererBox) Driver() string { return "answerer-box" }

func (s *answererBox) Command(ctx context.Context, argv []string, _ sandbox.ExecOpts) *exec.Cmd {
	// The launcher also asks the sandbox to sweep its node session.
	if n := len(argv); n < 2 || argv[n-2] != "iterion" || argv[n-1] != "__claw-runner" {
		return &exec.Cmd{Err: errors.New("unexpected sandbox command")}
	}
	s.launches.Add(1)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestClawRunnerACPHelperProcess$") // #nosec G204 -- the test binary itself
	cmd.Dir = s.workspace
	cmd.Env = s.env
	return cmd
}

func (*answererBox) Exec(context.Context, []string, sandbox.ExecOpts) (sandbox.ExecResult, error) {
	return sandbox.ExecResult{}, nil
}

func (*answererBox) Cleanup(context.Context) error { return nil }

// modelTurn is what one request to the endpoint offered and said.
type modelTurn struct {
	tools []string
	// text is every text the messages carry.
	text string
	// results are the tool results of the last message, in the order of the
	// calls.
	results []modelResult
}

type modelResult struct {
	failed bool
	text   string
}

// answererEndpoint serves the Messages API to both placements. A tool loop's
// first turn makes calls; its next one ends the loop. The structured pass is
// answered by the requested schema, or by reply.
type answererEndpoint struct {
	t     *testing.T
	mu    sync.Mutex
	calls []answererstand.Call
	reply map[string]any
	turns []modelTurn
	ids   int
	// onTurn, when set, runs as each request arrives, before it is answered.
	onTurn func()
}

func (e *answererEndpoint) script(calls []answererstand.Call, reply map[string]any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls, e.reply, e.turns = calls, reply, nil
}

func (e *answererEndpoint) seen() []modelTurn {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]modelTurn(nil), e.turns...)
}

// blockText is the text of a message content, which the wire carries as a
// string or as blocks.
func blockText(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var b strings.Builder
		for _, item := range c {
			block, _ := item.(map[string]any)
			if text, ok := block["text"].(string); ok {
				b.WriteString(text + "\n")
			}
			if nested, ok := block["content"]; ok {
				b.WriteString(blockText(nested))
			}
		}
		return b.String()
	}
	return ""
}

func (e *answererEndpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tools []struct {
			Name        string `json:"name"`
			InputSchema struct {
				Properties map[string]struct {
					Type string `json:"type"`
				} `json:"properties"`
			} `json:"input_schema"`
		} `json:"tools"`
		Messages []struct {
			Content any `json:"content"`
		} `json:"messages"`
	}
	if !strings.HasSuffix(r.URL.Path, "/v1/messages") || json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) == 0 {
		http.NotFound(w, r)
		return
	}
	var turn modelTurn
	for _, tool := range body.Tools {
		turn.tools = append(turn.tools, tool.Name)
	}
	slices.Sort(turn.tools)
	for _, m := range body.Messages {
		turn.text += blockText(m.Content) + "\n"
	}
	last, _ := body.Messages[len(body.Messages)-1].Content.([]any)
	for _, item := range last {
		block, _ := item.(map[string]any)
		if block["type"] == "tool_result" {
			failed, _ := block["is_error"].(bool)
			turn.results = append(turn.results, modelResult{failed: failed, text: blockText(block["content"])})
		}
	}

	if e.onTurn != nil {
		e.onTurn()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.turns = append(e.turns, turn)
	var blocks []answererstand.Call
	switch {
	case len(body.Tools) == 1 && body.Tools[0].Name == answererstand.SchemaTool:
		input := e.reply
		if input == nil {
			input = map[string]any{}
			for name, property := range body.Tools[0].InputSchema.Properties {
				if property.Type == "boolean" {
					input[name] = false
				} else {
					input[name] = "answer to " + name
				}
			}
		}
		blocks = []answererstand.Call{{Name: answererstand.SchemaTool, Input: input}}
	case len(turn.results) == 0:
		blocks = e.calls
	}
	e.stream(w, blocks)
}

// stream writes one assistant turn: the calls, or the text that ends a loop.
func (e *answererEndpoint) stream(w http.ResponseWriter, calls []answererstand.Call) {
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(kind string, fields map[string]any) {
		fields["type"] = kind
		data, err := json.Marshal(fields)
		if err != nil {
			e.t.Errorf("encode %s: %v", kind, err)
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)
	}
	send("message_start", map[string]any{"message": map[string]any{
		"id": "msg", "type": "message", "role": "assistant", "model": "claude-test-model", "content": []any{},
		"stop_reason": nil, "usage": map[string]any{"input_tokens": 10, "output_tokens": 0},
	}})
	stop := "tool_use"
	for i, call := range calls {
		e.ids++
		input, err := json.Marshal(call.Input)
		if err != nil {
			e.t.Errorf("encode the input of %s: %v", call.Name, err)
		}
		send("content_block_start", map[string]any{"index": i, "content_block": map[string]any{
			"type": "tool_use", "id": fmt.Sprintf("toolu_%d", e.ids), "name": call.Name, "input": map[string]any{},
		}})
		send("content_block_delta", map[string]any{"index": i, "delta": map[string]any{"type": "input_json_delta", "partial_json": string(input)}})
		send("content_block_stop", map[string]any{"index": i})
	}
	if len(calls) == 0 {
		stop = "end_turn"
		send("content_block_start", map[string]any{"index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
		send("content_block_delta", map[string]any{"index": 0, "delta": map[string]any{"type": "text_delta", "text": "ready"}})
		send("content_block_stop", map[string]any{"index": 0})
	}
	send("message_delta", map[string]any{"delta": map[string]any{"stop_reason": stop, "stop_sequence": nil},
		"usage": map[string]any{"output_tokens": 5}})
	send("message_stop", map[string]any{})
}

// answererStand is the endpoint, the environment both placements read, and the
// bot.
func answererStand(t *testing.T) (*answererEndpoint, []string, *answererstand.Rig) {
	t.Helper()
	// The stand's isolation first: the loopback endpoint below is then the one
	// address the placements are given.
	answererstand.NoNetwork(t)
	endpoint := &answererEndpoint{t: t}
	server := httptest.NewServer(endpoint)
	t.Cleanup(server.Close)

	home := t.TempDir()
	for _, name := range []string{"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_CUSTOM_HEADERS", "CLAUDE_CODE_OAUTH_TOKEN"} {
		t.Setenv(name, "")
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("ANTHROPIC_API_KEY", "fixture-key")
	t.Setenv("ANTHROPIC_BASE_URL", server.URL)
	env := []string{
		acpRunnerHelperEnv + "=complete", "PATH=" + os.Getenv("PATH"),
		"HOME=" + home, "USERPROFILE=" + home, "TMPDIR=" + home, "TEMP=" + home, "TMP=" + home,
		"ANTHROPIC_API_KEY=fixture-key", "ANTHROPIC_BASE_URL=" + server.URL,
	}

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rig, err := answererstand.NewRig(answererBoxBot, dir, &answererstand.Provider{})
	if err != nil {
		t.Fatal(err)
	}
	return endpoint, env, rig
}

func answererBoxRequest(rig *answererstand.Rig) model.AnswerRequest {
	return model.AnswerRequest{
		RunID:        "run",
		Node:         rig.Workflow.Nodes["worker"],
		Mode:         ir.InteractionLLM,
		Level:        ir.InteractionContextAgent,
		Questions:    map[string]any{delegate.AskUserQuestionKey: "which database?"},
		Model:        answererBoxModel,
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

// answererSeen is what one answer came to, as far as a placement may not
// change it.
type answererSeen struct {
	assessment string
	outcome    model.AnswerOutcome
	answers    map[string]any
	tools      [][]string
	// results are the loop's tool results: whether each failed and, of one
	// that did not, what it gave.
	results     []modelResult
	nodeReply   bool
	unavailable bool
}

// answerAt runs one answer, in box when it is set, and reads it back.
func answerAt(t *testing.T, endpoint *answererEndpoint, rig *answererstand.Rig, box *answererBox, req model.AnswerRequest) (answererSeen, []modelTurn) {
	t.Helper()
	executor := rig.Executor()
	executor.SetWorkDir(rig.Dir())
	if box != nil {
		executor.SetSandbox(box)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	seen := answererSeen{assessment: executor.AssessFork(ctx, req).Reason}
	req.DegradedReason = seen.assessment
	got := executor.Answer(ctx, req)
	if got.Outcome == model.AnswerFailed {
		t.Fatalf("sandboxed=%v: the answer failed: %v", box != nil, got.Err)
	}
	seen.outcome, seen.answers = got.Outcome, got.Answers

	turns := endpoint.seen()
	for _, turn := range turns {
		seen.tools = append(seen.tools, turn.tools)
		seen.nodeReply = seen.nodeReply || strings.Contains(turn.text, "NODE-REPLY")
		seen.unavailable = seen.unavailable || strings.Contains(turn.text, `<node_history unavailable="true"/>`)
		for _, result := range turn.results {
			// A refusal's words are the tool's own; that it refused is what a
			// placement may not change.
			if result.failed {
				result.text = ""
			}
			seen.results = append(seen.results, result)
		}
	}
	return seen, turns
}

func answererWorkspace(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// workspaceContent is every file of dir outside the run store, with its
// content.
func workspaceContent(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "runs" || d.Name() == ".iterion" {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[path] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The scenarios of the answerer give the same results without a sandbox and
// under one.
func TestClawRunnerAnswerer_GivesTheSameResultsAsWithoutASandbox(t *testing.T) {
	readingTools := []string{"glob", "grep", "read_file"}
	read := func(path string) answererstand.Call {
		return answererstand.Call{Name: "read_file", Input: map[string]any{"path": path}}
	}
	unknown := []string{"write_file", "file_edit", "bash", "web_fetch", "ask_user", "agent", "mcp__server__write"}
	var attempts []answererstand.Call
	for _, name := range unknown {
		attempts = append(attempts, answererstand.Call{Name: name, Input: map[string]any{"path": "new.txt", "content": "x", "command": "echo x > new.txt"}})
	}
	both := func(req *model.AnswerRequest) {
		req.Questions = map[string]any{"db": "which database?", "port": "which port?"}
	}

	for name, tc := range map[string]struct {
		calls   []answererstand.Call
		reply   map[string]any
		request func(*model.AnswerRequest)
		check   func(t *testing.T, seen answererSeen, loop []modelTurn)
	}{
		"8.1 the node's reading tools and no other": {
			calls: []answererstand.Call{read("made-by-the-node.txt")},
			check: func(t *testing.T, seen answererSeen, _ []modelTurn) {
				if len(seen.tools) != 3 || !slices.Equal(seen.tools[0], readingTools) || !slices.Equal(seen.tools[1], readingTools) {
					t.Errorf("tools = %v", seen.tools)
				}
			},
		},
		"8.4 a tool outside the set is unknown": {
			calls: attempts,
			check: func(t *testing.T, seen answererSeen, loop []modelTurn) {
				if len(loop) < 2 || len(loop[1].results) != len(unknown) {
					t.Fatalf("turns = %+v, want one result per call", loop)
				}
				for i, result := range loop[1].results {
					if !result.failed || !strings.Contains(result.text, "unknown tool: "+unknown[i]) {
						t.Errorf("%s = %+v", unknown[i], result)
					}
				}
			},
		},
		"8.5 the workspace is read and the tools refuse what they refuse": {
			calls: []answererstand.Call{
				read("made-by-the-node.txt"),
				{Name: "grep", Input: map[string]any{"pattern": "WORKSPACE", "path": "."}},
				{Name: "glob", Input: map[string]any{"pattern": "*.txt", "path": "."}},
				read(".npmrc"),
				read("../outside.txt"),
			},
			check: func(t *testing.T, seen answererSeen, loop []modelTurn) {
				if len(seen.results) != 5 {
					t.Fatalf("results = %+v", seen.results)
				}
				for i, part := range []string{"WORKSPACE-NOTE", "made-by-the-node.txt", "made-by-the-node.txt"} {
					if seen.results[i].failed || !strings.Contains(seen.results[i].text, part) {
						t.Errorf("result %d = %+v, want %q", i, seen.results[i], part)
					}
				}
				for i, result := range loop[1].results[3:] {
					if !result.failed || strings.Contains(result.text, "NPMRC-CONTENT") || strings.Contains(result.text, "OUTSIDE-CONTENT") {
						t.Errorf("refused read %d = %+v", i, result)
					}
				}
			},
		},
		"8.10 the history is the node's conversation": {
			calls: []answererstand.Call{read("made-by-the-node.txt")},
			check: func(t *testing.T, seen answererSeen, _ []modelTurn) {
				if seen.assessment != "" || !seen.nodeReply || seen.unavailable {
					t.Errorf("seen = %+v", seen)
				}
			},
		},
		"8.13 no snapshot is answered on the digest": {
			calls:   []answererstand.Call{read("made-by-the-node.txt")},
			request: func(req *model.AnswerRequest) { req.Session.Conversation = nil },
			check: func(t *testing.T, seen answererSeen, _ []modelTurn) {
				if seen.assessment != "no_transcript" || !seen.unavailable || seen.nodeReply ||
					len(seen.tools) == 0 || !slices.Equal(seen.tools[0], readingTools) {
					t.Errorf("seen = %+v", seen)
				}
			},
		},
		"8.21 one answer per question": {
			request: both,
			check: func(t *testing.T, seen answererSeen, _ []modelTurn) {
				want := map[string]any{"db": "answer to db", "port": "answer to port"}
				if seen.outcome != model.AnswerAnswered || !reflect.DeepEqual(seen.answers, want) {
					t.Errorf("outcome = %q, answers = %v", seen.outcome, seen.answers)
				}
			},
		},
		"8.21 the flag hands over to a person": {
			reply: map[string]any{"db": "", "port": "", "needs_human_input": true},
			request: func(req *model.AnswerRequest) {
				both(req)
				req.Mode = ir.InteractionLLMOrHuman
			},
			check: func(t *testing.T, seen answererSeen, _ []modelTurn) {
				if seen.outcome != model.AnswerNeedsHuman {
					t.Errorf("outcome = %q", seen.outcome)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			endpoint, env, rig := answererStand(t)
			answererWorkspace(t, rig.Dir(), map[string]string{
				"made-by-the-node.txt": "WORKSPACE-NOTE",
				".npmrc":               "//registry.example.invalid/:_authToken=NPMRC-CONTENT\n",
			})
			answererWorkspace(t, filepath.Dir(rig.Dir()), map[string]string{"outside.txt": "OUTSIDE-CONTENT"})
			before := workspaceContent(t, rig.Dir())
			box := &answererBox{workspace: rig.Dir(), env: env}

			var seen []answererSeen
			for _, placement := range []*answererBox{nil, box} {
				endpoint.script(tc.calls, tc.reply)
				req := answererBoxRequest(rig)
				if tc.request != nil {
					tc.request(&req)
				}
				got, loop := answerAt(t, endpoint, rig, placement, req)
				tc.check(t, got, loop)
				seen = append(seen, got)
			}
			if !reflect.DeepEqual(seen[0], seen[1]) {
				t.Errorf("without a sandbox: %+v\nunder one:        %+v", seen[0], seen[1])
			}
			if n := box.launches.Load(); n != 1 {
				t.Errorf("runner launches = %d, want one", n)
			}
			if after := workspaceContent(t, rig.Dir()); !reflect.DeepEqual(before, after) {
				t.Errorf("workspace = %v, was %v", after, before)
			}
		})
	}
}

// Under a sandbox the file is read in the box: the launcher's workspace does
// not hold it, and nothing but the one runner is started there.
func TestClawRunnerAnswerer_ReadsTheNodesWorkspaceInsideTheSandbox(t *testing.T) {
	endpoint, env, rig := answererStand(t)
	inside := t.TempDir()
	answererWorkspace(t, inside, map[string]string{"only-in-the-box.txt": "BOX-NOTE"})
	box := &answererBox{workspace: inside, env: env}
	endpoint.script([]answererstand.Call{{Name: "read_file", Input: map[string]any{"path": "only-in-the-box.txt"}}}, nil)

	seen, _ := answerAt(t, endpoint, rig, box, answererBoxRequest(rig))
	if len(seen.results) != 1 || seen.results[0].failed || !strings.Contains(seen.results[0].text, "BOX-NOTE") {
		t.Errorf("read_file = %+v", seen.results)
	}
	if n := box.launches.Load(); n != 1 {
		t.Errorf("runner launches = %d, want one", n)
	}
}
