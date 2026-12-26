package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/native/boardops"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/dsl/unit"
	"github.com/arketov/iterion/pkg/dsl/unit/unittest"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
)

// The board-comment example of docs/human-in-the-loop.md: an agent asks under
// llm_or_human, and the bot — never the engine — writes the question, the
// answer, the model and the cost on a card.
const boardCommentExample = "llm_or_human_comment.bot"

func TestBoardCommentExample_CompilesWithOnlyTheSandboxOptOutWarning(t *testing.T) {
	t.Parallel()
	u := unittest.Whole(unit.LoadDir(resolveFixturePath(t, boardCommentExample)))
	for _, d := range u.Diagnostics {
		t.Errorf("parse diagnostic: %s", d.Error())
	}
	if u.Merged == nil {
		t.Fatal("parse returned nil AST")
	}
	cr := ir.Compile(u.Merged)
	var codes []ir.DiagCode
	for _, d := range cr.Diagnostics {
		codes = append(codes, d.Code)
		if d.Code != ir.DiagSandboxOptOut {
			t.Errorf("unexpected diagnostic: %s", d.Error())
		}
	}
	if !slices.Equal(codes, []ir.DiagCode{ir.DiagSandboxOptOut}) {
		t.Errorf("diagnostics = %v, want the sandbox opt-out alone", codes)
	}
}

func TestBoardCommentExample_CallsBoardCommentFromOneNode(t *testing.T) {
	t.Parallel()
	wf := compileFixture(t, boardCommentExample)

	if slices.Contains(wf.Capabilities, "board.comment") {
		t.Error("board.comment is granted to the whole workflow, want it on the commenting node alone")
	}
	var granted, commenting []string
	for id, node := range wf.Nodes {
		switch n := node.(type) {
		case *ir.AgentNode:
			if slices.Contains(n.Capabilities, "board.comment") {
				granted = append(granted, id)
			}
		case *ir.JudgeNode:
			if slices.Contains(n.Capabilities, "board.comment") {
				granted = append(granted, id)
			}
		case *ir.ToolNode:
			if slices.Contains(n.Capabilities, "board.comment") {
				granted = append(granted, id)
			}
			if n.Action == "board.issue.comment" {
				commenting = append(commenting, id)
			}
		}
	}
	if !slices.Equal(commenting, []string{"comment_card"}) || !slices.Equal(granted, []string{"comment_card"}) {
		t.Fatalf("commenting nodes = %v, board.comment on %v, want comment_card alone", commenting, granted)
	}

	// The comment is what collect_answers built, and it reads the four facts.
	var carried bool
	for _, edge := range wf.Edges {
		if edge.From != "collect_answers" || edge.To != "comment_card" {
			continue
		}
		for _, m := range edge.With {
			carried = carried || (m.Key == "body" && strings.Contains(m.Raw, "outputs.collect_answers.body"))
		}
	}
	if !carried {
		t.Error("no edge carries collect_answers.body to comment_card")
	}
	collect, ok := wf.Nodes["collect_answers"].(*ir.ToolNode)
	if !ok {
		t.Fatal("collect_answers is not a tool node")
	}
	for _, key := range []string{`"questions"`, `"answers"`, `"answerer_model"`, `"answer_cost_usd"`} {
		if !strings.Contains(collect.Script, key) {
			t.Errorf("collect_answers reads no %s", key)
		}
	}
}

// collectingExecutor is the claw executor with collect_answers run as the
// example writes it, `iterion inspect` answered from the run's own events.
type collectingExecutor struct {
	*model.ClawExecutor
	collect func(ctx context.Context, node *ir.ToolNode) (map[string]any, error)
}

func (c *collectingExecutor) Execute(ctx context.Context, node ir.Node, input map[string]any) (map[string]any, error) {
	if tool, ok := node.(*ir.ToolNode); ok && tool.ID == "collect_answers" {
		return c.collect(ctx, tool)
	}
	return c.ClawExecutor.Execute(ctx, node, input)
}

func TestBoardCommentExample_TheBotPostsTheAutoAnswerOnTheCard(t *testing.T) {
	const question = "Which database should the service use?"

	for _, tc := range []struct {
		name       string
		asks       bool
		needsHuman bool
		status     store.RunStatus
		comments   int
	}{
		{name: "an auto-answer is posted once", asks: true, status: store.RunStatusFinished, comments: 1},
		{name: "no question, no comment", status: store.RunStatusFinished},
		{name: "a question left to a person posts nothing", asks: true, needsHuman: true, status: store.RunStatusPausedWaitingHuman},
	} {
		t.Run(tc.name, func(t *testing.T) {
			python := pythonInterpreter(t)
			answererstand.NoNetwork(t)
			source, err := os.ReadFile(resolveFixturePath(t, boardCommentExample))
			if err != nil {
				t.Fatal(err)
			}
			provider := &answererstand.Provider{InputTokens: 4000}
			if tc.needsHuman {
				provider.Reply = func(_ int, fields map[string]string) (map[string]any, error) {
					reply := answererstand.DefaultReply(fields)
					reply["needs_human_input"] = true
					return reply, nil
				}
			}
			r, err := answererstand.NewRig(string(source), t.TempDir(), provider)
			if err != nil {
				t.Fatal(err)
			}
			// The example names a priced Anthropic model: the cost it posts is
			// the one the engine computed.
			r.MoreProviders = []string{"anthropic"}
			r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
				if n == 1 && tc.asks {
					return answererstand.AskWith(map[string]any{delegate.AskUserQuestionKey: question},
						answererstand.Conversation(answererstand.Said("user", "Implement the task."))), nil
				}
				return delegate.Result{BackendName: delegate.BackendClaw, Output: map[string]any{"summary": "done"}}, nil
			}

			board, err := native.NewStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { board.Close() })
			card, err := board.Create(native.Issue{Title: "Source card"})
			if err != nil {
				t.Fatal(err)
			}
			r.ExecutorOptions = append(r.ExecutorOptions,
				model.WithActionTransports(boardops.NewActionTransport(board, boardops.CallEnv{})))

			const runID = "run-comment-example"
			executor := &collectingExecutor{ClawExecutor: r.Executor()}
			executor.collect = func(ctx context.Context, node *ir.ToolNode) (map[string]any, error) {
				events, err := r.Store.LoadEvents(ctx, runID)
				if err != nil {
					return nil, err
				}
				inspected, err := json.Marshal(map[string]any{"events": events})
				if err != nil {
					return nil, err
				}
				return runCollectScript(t, python, node.Script, runID, "", inspected, 0)
			}
			err = r.EngineWith(executor).Run(context.Background(), runID,
				map[string]any{"card_id": card.ID, "task": "Add persistence."})
			if tc.needsHuman {
				if !errors.Is(err, runtime.ErrRunPaused) {
					t.Fatalf("run = %v, want a pause", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			run, err := r.Store.LoadRun(context.Background(), runID)
			if err != nil {
				t.Fatal(err)
			}
			if run.Status != tc.status {
				t.Fatalf("status = %q (%s), want %q", run.Status, run.Error, tc.status)
			}

			got, err := board.Get(card.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Comments) != tc.comments {
				t.Fatalf("comments = %+v, want %d", got.Comments, tc.comments)
			}
			if tc.comments == 0 {
				return
			}
			body := got.Comments[0].Body
			for _, part := range []string{
				"Question: " + question,
				"Answer: answer to " + delegate.AskUserQuestionKey,
				"Model: anthropic/claude-sonnet-4-6",
				"Cost (USD): ",
			} {
				if !strings.Contains(body, part) {
					t.Errorf("comment lacks %q:\n%s", part, body)
				}
			}
			if strings.Contains(body, "Cost (USD): 0.0000") {
				t.Errorf("comment carries no cost:\n%s", body)
			}
		})
	}
}

func TestBoardCommentExample_CollectsOnlyTheAutoAnswersOfTheAskingNode(t *testing.T) {
	t.Parallel()
	python := pythonInterpreter(t)
	wf := compileFixture(t, boardCommentExample)
	script := wf.Nodes["collect_answers"].(*ir.ToolNode).Script

	answered := func(node string, questions, answers map[string]any) map[string]any {
		return map[string]any{"type": "interaction_auto_answered", "node_id": node, "data": map[string]any{
			"questions": questions, "answers": answers,
			"answerer_model": "anthropic/claude-haiku-4-5", "answer_cost_usd": 0.0123,
		}}
	}
	// inspected is an `iterion inspect --events` reply: its events are a list,
	// empty included — a nil slice would print null, which is a reply without one.
	inspected := func(events ...map[string]any) []byte {
		raw, err := json.Marshal(map[string]any{"events": append([]map[string]any{}, events...)})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	t.Run("one block per question, under the key the answer comes back on", func(t *testing.T) {
		t.Parallel()
		out, err := runCollectScript(t, python, script, "r1", "", inspected(
			answered("implement", map[string]any{"which db?": "Which db?", "region": "Which region?"},
				map[string]any{"which_db_": "postgres", "region": "eu"}),
			answered("another", map[string]any{"q": "Not this one?"}, map[string]any{"q": "no"}),
			map[string]any{"type": "human_input_requested", "node_id": "implement", "data": map[string]any{
				"questions": map[string]any{"q": "Left to a person?"},
			}},
		), 0)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := out["body"].(string)
		if out["has_answers"] != true || strings.Count(body, "Question: ") != 2 {
			t.Fatalf("output = %v, want two answered questions", out)
		}
		for _, part := range []string{
			"Question: Which db?\nAnswer: postgres\nModel: anthropic/claude-haiku-4-5\nCost (USD): 0.0123",
			"Question: Which region?\nAnswer: eu\n",
		} {
			if !strings.Contains(body, part) {
				t.Errorf("body lacks %q:\n%s", part, body)
			}
		}
	})

	t.Run("no auto-answer, nothing to post", func(t *testing.T) {
		t.Parallel()
		out, err := runCollectScript(t, python, script, "r1", "", inspected(), 0)
		if err != nil {
			t.Fatal(err)
		}
		if out["has_answers"] != false || out["body"] != "" {
			t.Errorf("output = %v, want no answers", out)
		}
	})

	t.Run("a store directory is passed on", func(t *testing.T) {
		t.Parallel()
		if _, err := runCollectScript(t, python, script, "r1", "some/store", inspected(), 0); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("a failed inspect fails the node", func(t *testing.T) {
		t.Parallel()
		if out, err := runCollectScript(t, python, script, "r1", "", inspected(), 1); err == nil {
			t.Errorf("output = %v, want an error", out)
		}
	})

	t.Run("a reply without events fails the node", func(t *testing.T) {
		t.Parallel()
		if out, err := runCollectScript(t, python, script, "r1", "", []byte(`{"run":{}}`), 0); err == nil {
			t.Errorf("output = %v, want an error", out)
		}
	})
}

// The documentation shows the example in fragments: each declaration it prints,
// and the edges, stand in the file as printed, the indentation apart.
func TestBoardCommentExample_TheDocumentShowsTheFile(t *testing.T) {
	t.Parallel()
	read := func(path string) string {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(raw), "\r\n", "\n")
	}
	file := strings.Split(read(resolveFixturePath(t, boardCommentExample)), "\n")
	_, section, ok := strings.Cut(read(filepath.Join("..", "docs", "human-in-the-loop.md")),
		"\n### Posting the question and answer on a board card\n")
	if !ok {
		t.Fatal("docs/human-in-the-loop.md has no board-comment section")
	}
	section, _, _ = strings.Cut(section, "\n## ")

	var shown []string
	for _, block := range strings.Split(section, "\n```iter ")[1:] {
		info, body, _ := strings.Cut(block, "\n")
		body, _, closed := strings.Cut(body, "\n```")
		if !closed {
			t.Fatalf("unclosed fragment %q", info)
		}
		lines := strings.Split(body, "\n")
		parts := [][]string{lines}
		if info != "fragment:edges" {
			parts = topLevelDeclarations(lines)
		}
		for _, part := range parts {
			shown = append(shown, part[0])
			if !containsIndented(file, part) {
				t.Errorf("the file does not contain the fragment the document shows:\n%s", strings.Join(part, "\n"))
			}
		}
	}
	want := []string{
		"schema answers_report:", "schema comment_input:", "tool collect_answers:", "tool comment_card:",
		"implement -> collect_answers",
	}
	if !slices.Equal(shown, want) {
		t.Errorf("the section shows %v, want %v", shown, want)
	}
}

// topLevelDeclarations splits lines where a line starts at the margin, and
// drops the blank lines that end a declaration.
func topLevelDeclarations(lines []string) [][]string {
	var parts [][]string
	for _, line := range lines {
		if line != "" && !strings.HasPrefix(line, " ") {
			parts = append(parts, []string{line})
		} else if len(parts) > 0 {
			parts[len(parts)-1] = append(parts[len(parts)-1], line)
		}
	}
	for i, part := range parts {
		for len(part) > 1 && part[len(part)-1] == "" {
			part = part[:len(part)-1]
		}
		parts[i] = part
	}
	return parts
}

// containsIndented reports whether file holds part as consecutive lines under
// one common indentation.
func containsIndented(file, part []string) bool {
	for i := 0; i+len(part) <= len(file); i++ {
		indent, ok := strings.CutSuffix(file[i], part[0])
		if !ok || strings.TrimSpace(indent) != "" {
			continue
		}
		matches := true
		for j, line := range part {
			if line == "" {
				matches = file[i+j] == ""
			} else {
				matches = file[i+j] == indent+line
			}
			if !matches {
				break
			}
		}
		if matches {
			return true
		}
	}
	return false
}

var python struct {
	once sync.Once
	path string
}

// pythonInterpreter is a python 3 that runs: a PATH entry alone may be the
// Windows store's placeholder.
func pythonInterpreter(t *testing.T) string {
	t.Helper()
	python.once.Do(func() {
		for _, name := range []string{"python3", "python"} {
			path, err := exec.LookPath(name)
			if err == nil && exec.Command(path, "-c", "import sys; sys.exit(sys.version_info[0] != 3)").Run() == nil {
				python.path = path
				return
			}
		}
	})
	if python.path == "" {
		t.Skip("no python 3 on PATH")
	}
	return python.path
}

// runCollectScript runs the script of collect_answers with its two references
// rendered as the engine renders them, and `iterion inspect` replaced by a reply
// of inspected under the exit code. It fails the test when the script calls
// inspect with other arguments.
func runCollectScript(t *testing.T, interpreter, script, runID, storeDir string, inspected []byte, exit int) (map[string]any, error) {
	t.Helper()
	literal := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	argv := []string{"iterion", "--json", "inspect", "--run-id", runID, "--events"}
	if storeDir != "" {
		argv = append(argv, "--store-dir", storeDir)
	}
	stub := fmt.Sprintf(`import subprocess
def _inspect(argv, **kwargs):
    if argv != %s:
        raise SystemExit("unexpected inspect call: %%r" %% (argv,))
    return subprocess.CompletedProcess(argv, %d, stdout=%s, stderr="inspect failed")
subprocess.run = _inspect
`, literal(argv), exit, literal(string(inspected)))
	body := strings.NewReplacer("{{run.id}}", literal(runID), "{{vars.store_dir}}", literal(storeDir)).Replace(script)

	dir := t.TempDir()
	path := filepath.Join(dir, "collect.py")
	if err := os.WriteFile(path, []byte(stub+body), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(interpreter, "-I", path)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if strings.Contains(stderr.String(), "unexpected inspect call") {
			t.Error(stderr.String())
		}
		return nil, fmt.Errorf("collect script: %w: %s", err, stderr.String())
	}
	var out map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return nil, fmt.Errorf("collect script output %q: %w", stdout.String(), err)
	}
	return out, nil
}
