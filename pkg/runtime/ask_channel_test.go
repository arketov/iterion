package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/internal/enginefixture"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/backend/tool"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
	"github.com/arketov/iterion/pkg/internal/proc"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/runtime/recovery"
	"github.com/arketov/iterion/pkg/sandbox"
	"github.com/arketov/iterion/pkg/store"
)

const askChannelWorkerBot = `prompt sys:
  %s

prompt usr:
  Work.

agent worker:
  backend: %s
  model: "test/test-model"
%s  system: sys
  user: usr

workflow w:
  worktree: none
  sandbox: none
%s  entry: worker
  worker -> done
`

// askChannelBot is a one-agent bot: its system prompt, backend, the node's own
// property lines and the workflow's.
func askChannelBot(system, backend string, node, workflow []string) string {
	indent := func(lines []string) string {
		var out strings.Builder
		for _, l := range lines {
			out.WriteString("  " + l + "\n")
		}
		return out.String()
	}
	return fmt.Sprintf(askChannelWorkerBot, system, backend, indent(node), indent(workflow))
}

var askLLM = []string{"interaction: llm"}

// answererModel is the model that answers a node's questions.
const answererModel = `interaction_model: "test/test-model"`

type askChannelBackend struct {
	mu     sync.Mutex
	calls  int
	script func(call int, task delegate.Task) (delegate.Result, error)
}

func (b *askChannelBackend) Execute(_ context.Context, task delegate.Task) (delegate.Result, error) {
	b.mu.Lock()
	b.calls++
	call := b.calls
	b.mu.Unlock()
	if b.script != nil {
		return b.script(call, task)
	}
	return delegate.Result{BackendName: "stub", Output: map[string]any{"result": "ok"}}, nil
}

func (b *askChannelBackend) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls
}

func askQuestionResult() delegate.Result {
	return delegate.Result{Output: map[string]any{
		"_needs_interaction":     true,
		"_interaction_questions": map[string]any{delegate.AskUserQuestionKey: "which database?"},
	}}
}

type askAnswerClient struct{ escalate bool }

func (c askAnswerClient) StreamResponse(context.Context, api.CreateMessageRequest) (<-chan api.StreamEvent, error) {
	answer := fmt.Sprintf(`{"ask_user_response":"postgres","needs_human_input":%v}`, c.escalate)
	events := []api.StreamEvent{
		{Type: api.EventMessageStart, InputTokens: 10},
		{Type: api.EventContentBlockStart, ContentBlock: api.ContentBlockInfo{Type: "tool_use", ID: "answer", Name: "structured_output"}},
		{Type: api.EventContentBlockDelta, Delta: api.Delta{Type: "input_json_delta", PartialJSON: answer}},
		{Type: api.EventContentBlockStop},
		{Type: api.EventMessageDelta, StopReason: "tool_use", Usage: api.UsageDelta{Reported: true, OutputTokens: 5}},
		{Type: api.EventMessageStop},
	}
	ch := make(chan api.StreamEvent, len(events))
	for _, event := range events {
		ch <- event
	}
	close(ch)
	return ch, nil
}

// askChannelSandbox marks the executor as sandboxed without a container.
type askChannelSandbox struct{}

func (askChannelSandbox) Driver() string { return "stub" }
func (askChannelSandbox) Command(ctx context.Context, cmd []string, _ sandbox.ExecOpts) *exec.Cmd {
	return exec.CommandContext(ctx, cmd[0], cmd[1:]...)
}
func (askChannelSandbox) Exec(context.Context, []string, sandbox.ExecOpts) (sandbox.ExecResult, error) {
	return sandbox.ExecResult{}, nil
}
func (askChannelSandbox) Cleanup(context.Context) error { return nil }

// pinnedSandboxExecutor keeps the sandbox it was given: the engine of a run
// declared without one clears it otherwise.
type pinnedSandboxExecutor struct{ *model.ClawExecutor }

func (pinnedSandboxExecutor) SetSandbox(sandbox.Run) {}

type askChannelRig struct {
	t         *testing.T
	src       string
	backends  map[string]*askChannelBackend
	store     store.RunStore
	log       *bytes.Buffer
	logger    *iterlog.Logger
	answerer  askAnswerClient
	sandboxed bool
	recovery  runtime.RecoveryDispatch
	workDir   string
}

// newAskChannelRig prepares runs of one bot over stub backends, on a host
// where claude_code finds no iterion binary.
func newAskChannelRig(t *testing.T, src string) *askChannelRig {
	t.Helper()
	answererstand.NoNetwork(t)
	t.Cleanup(proc.SetInstallPathCandidates(func() []string { return nil }))
	t.Setenv("ITERION_BIN", "")
	r := &askChannelRig{
		t: t, src: src, store: enginefixture.TmpStore(t), log: &bytes.Buffer{},
		backends: map[string]*askChannelBackend{}, workDir: t.TempDir(),
	}
	r.logger = iterlog.NewWithFormat(iterlog.LevelInfo, r.log, iterlog.FormatJSON)
	for _, name := range []string{"codex", "claude_code", "claw"} {
		r.backends[name] = &askChannelBackend{}
	}
	return r
}

func (r *askChannelRig) engine() *runtime.Engine {
	r.t.Helper()
	wf := enginefixture.CompileBotText(r.t, r.src)
	registry := model.NewRegistry()
	registry.Register("test", func(string) (api.APIClient, error) { return r.answerer, nil })
	delegates := delegate.NewRegistry()
	for name, b := range r.backends {
		delegates.Register(name, b)
	}
	// claw on an interaction mode grants ask_user from the tool registry.
	tools := tool.NewRegistry()
	if err := tool.RegisterAskUser(tools, nil); err != nil {
		r.t.Fatal(err)
	}
	if err := tools.RegisterBuiltin("todo_write", "todo_write", json.RawMessage(`{"type":"object"}`),
		func(context.Context, json.RawMessage) (string, error) { return "ok", nil }); err != nil {
		r.t.Fatal(err)
	}
	ex := model.NewClawExecutor(registry, wf, model.WithBackendRegistry(delegates), model.WithLogger(r.logger),
		model.WithToolRegistry(tools),
		model.WithRetryPolicy(model.RetryPolicy{MaxAttempts: 1}))
	var executor runtime.NodeExecutor = ex
	if r.sandboxed {
		ex.SetSandbox(askChannelSandbox{})
		executor = pinnedSandboxExecutor{ex}
	}
	opts := []runtime.EngineOption{runtime.WithWorkDir(r.workDir), runtime.WithSandboxOverride("none"), runtime.WithLogger(r.logger)}
	if r.recovery != nil {
		opts = append(opts, runtime.WithRecoveryDispatch(r.recovery))
	}
	return runtime.New(wf, r.store, executor, opts...)
}

func (r *askChannelRig) run(runID string) error {
	r.t.Helper()
	return r.engine().Run(context.Background(), runID, nil)
}

func (r *askChannelRig) events(runID string, typ store.EventType) []*store.Event {
	r.t.Helper()
	all, err := r.store.LoadEvents(context.Background(), runID)
	if err != nil {
		r.t.Fatal(err)
	}
	var out []*store.Event
	for _, ev := range all {
		if typ == "" || ev.Type == typ {
			out = append(out, ev)
		}
	}
	return out
}

// logLines returns the level of every console record whose message holds
// substr.
func (r *askChannelRig) logLines(substr string) []string {
	r.t.Helper()
	var levels []string
	for _, line := range strings.Split(r.log.String(), "\n") {
		var rec struct{ Level, Msg string }
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		if strings.Contains(rec.Msg, substr) {
			levels = append(levels, rec.Level)
		}
	}
	return levels
}

func dataKeys(data map[string]any) string {
	var keys []string
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

func TestAskChannelUnavailable_OneEventAndOneLineBeforeTheBackendStarts(t *testing.T) {
	cases := []struct {
		backend, channelCase string
		sandboxed            bool
	}{
		{backend: "codex", channelCase: "backend_without_sync_ask"},
		{backend: "claude_code", channelCase: "no_iterion_binary"},
		{backend: "claude_code", channelCase: "sandbox_endpoint_missing", sandboxed: true},
	}
	for _, tc := range cases {
		t.Run(tc.channelCase, func(t *testing.T) {
			r := newAskChannelRig(t, askChannelBot("Be careful.", tc.backend, askLLM, nil))
			r.sandboxed = tc.sandboxed
			seenAtStart := -1
			r.backends[tc.backend].script = func(int, delegate.Task) (delegate.Result, error) {
				seenAtStart = len(r.events("run", store.EventAskChannelUnavailable))
				return delegate.Result{Output: map[string]any{"result": "ok"}}, nil
			}
			if err := r.run("run"); err != nil {
				t.Fatal(err)
			}
			got := r.events("run", store.EventAskChannelUnavailable)
			if len(got) != 1 {
				t.Fatalf("events = %d, want exactly one", len(got))
			}
			ev := got[0]
			if ev.NodeID != "worker" || ev.BranchID != "" || ev.Data["backend"] != tc.backend || ev.Data["channel_case"] != tc.channelCase {
				t.Errorf("event = node %q branch %q data %v", ev.NodeID, ev.BranchID, ev.Data)
			}
			// No error text and no path travels in the data.
			if keys := dataKeys(ev.Data); keys != "backend,channel_case,iteration" {
				t.Errorf("data keys = %s", keys)
			}
			started := r.events("run", store.EventNodeStarted)
			if len(started) == 0 || fmt.Sprint(ev.Data["iteration"]) != fmt.Sprint(started[0].Data["iteration"]) {
				t.Errorf("iteration %v, node_started %+v", ev.Data["iteration"], started)
			}
			if seenAtStart != 1 {
				t.Errorf("the backend started with %d event(s) on record, want 1", seenAtStart)
			}
			line := "Ask channel unavailable: worker: backend " + tc.backend + ", case " + tc.channelCase
			if levels := r.logLines(line); !slices.Equal(levels, []string{"warn"}) {
				t.Errorf("console line %q logged at %v, want one warn", line, levels)
			}
		})
	}
}

func TestAskChannelUnavailable_WorkflowLevelModePutsTheNodeInScope(t *testing.T) {
	for _, node := range [][]string{nil, {"interaction: none"}} {
		r := newAskChannelRig(t, askChannelBot("Be careful.", "codex", node, []string{"interaction: llm"}))
		if err := r.run("run"); err != nil {
			t.Fatal(err)
		}
		if got := len(r.events("run", store.EventAskChannelUnavailable)); got != 1 {
			t.Errorf("node lines %v: events = %d, want 1", node, got)
		}
	}
}

// Every re-execution of one visit — a recovery retry, a re-invocation after
// each of two auto-answers — keeps the one announcement.
func TestAskChannelUnavailable_OnePerVisitAcrossRetriesAndAutoAnswers(t *testing.T) {
	r := newAskChannelRig(t, askChannelBot("Be careful.", "codex", []string{"interaction: llm", answererModel}, nil))
	r.recovery = func(_ context.Context, _ error, prior func(runtime.ErrorCode) int) (runtime.RecoveryAction, runtime.ErrorCode) {
		if prior(runtime.ErrCodeExecutionFailed) == 0 {
			return runtime.RecoveryAction{Kind: runtime.RecoveryRetrySameNode}, runtime.ErrCodeExecutionFailed
		}
		return runtime.RecoveryAction{Kind: runtime.RecoveryFailTerminal}, runtime.ErrCodeExecutionFailed
	}
	codex := r.backends["codex"]
	codex.script = func(call int, _ delegate.Task) (delegate.Result, error) {
		switch call {
		case 1:
			return delegate.Result{}, errors.New("boom")
		case 2, 3:
			return askQuestionResult(), nil
		}
		return delegate.Result{Output: map[string]any{"result": "ok"}}, nil
	}
	if err := r.run("run"); err != nil {
		t.Fatal(err)
	}
	if codex.count() != 4 {
		t.Fatalf("backend calls = %d, want 4 (one retry, two auto-answers)", codex.count())
	}
	if got := len(r.events("run", store.EventAskChannelUnavailable)); got != 1 {
		t.Fatalf("events = %d, want 1", got)
	}
	if levels := r.logLines("Ask channel unavailable"); len(levels) != 1 {
		t.Fatalf("console lines = %v, want one", levels)
	}
}

// coordinates names where an event happened, as the run console reads it.
func coordinates(events []*store.Event) []string {
	var out []string
	for _, ev := range events {
		out = append(out, fmt.Sprintf("%s|%s|%v|%v", ev.BranchID, ev.NodeID, ev.Data["iteration"], ev.Data["iteration_path"]))
	}
	sort.Strings(out)
	return out
}

func TestAskChannelUnavailable_OnePerLoopIteration(t *testing.T) {
	r := newAskChannelRig(t, `schema out:
  finished: bool

prompt sys:
  Be careful.

agent worker:
  backend: codex
  model: "test/test-model"
  interaction: llm
  system: sys
  user: sys
  output: out

workflow w:
  worktree: none
  sandbox: none
  entry: worker
  worker -> done when finished
  worker -> worker when not finished as again(5)
`)
	r.backends["codex"].script = func(call int, _ delegate.Task) (delegate.Result, error) {
		return delegate.Result{Output: map[string]any{"finished": call >= 3}}, nil
	}
	if err := r.run("run"); err != nil {
		t.Fatal(err)
	}
	got := coordinates(r.events("run", store.EventAskChannelUnavailable))
	want := coordinates(r.events("run", store.EventNodeStarted))
	want = slices.DeleteFunc(want, func(s string) bool { return !strings.Contains(s, "|worker|") })
	if len(got) != 3 || !slices.Equal(got, want) {
		t.Fatalf("announced at %v, the node started at %v", got, want)
	}
}

func TestAskChannelUnavailable_OnePerParallelBranch(t *testing.T) {
	r := newAskChannelRig(t, `prompt sys:
  Be careful.

router fan:
  mode: fan_out_all

agent a:
  backend: codex
  model: "test/test-model"
  interaction: llm
  system: sys
  user: sys
  readonly: true

agent b:
  backend: codex
  model: "test/test-model"
  interaction: llm
  system: sys
  user: sys
  readonly: true

agent collect:
  backend: claw
  model: "test/test-model"
  system: sys
  user: sys
  await: wait_all

workflow w:
  worktree: none
  sandbox: none
  entry: fan
  fan -> a
  fan -> b
  a -> collect
  b -> collect
  collect -> done
`)
	if err := r.run("run"); err != nil {
		t.Fatal(err)
	}
	events := r.events("run", store.EventAskChannelUnavailable)
	got := coordinates(events)
	want := coordinates(r.events("run", store.EventNodeStarted))
	want = slices.DeleteFunc(want, func(s string) bool {
		return !strings.Contains(s, "|a|") && !strings.Contains(s, "|b|")
	})
	if len(got) != 2 || !slices.Equal(got, want) {
		t.Fatalf("announced at %v, the branches started at %v", got, want)
	}
	for _, ev := range events {
		if ev.BranchID == "" {
			t.Fatalf("a branch announcement without branch_id: %+v", ev)
		}
		line := "Ask channel unavailable: " + ev.BranchID + "/" + ev.NodeID + ": backend codex"
		if levels := r.logLines(line); !slices.Equal(levels, []string{"warn"}) {
			t.Errorf("console line %q logged at %v", line, levels)
		}
	}
}

// refusingAskEventStore refuses the first appends of the announcement.
type refusingAskEventStore struct {
	store.RunStore
	mu      sync.Mutex
	refusal int
}

func (s *refusingAskEventStore) AppendEvent(ctx context.Context, runID string, evt store.Event) (*store.Event, error) {
	if evt.Type == store.EventAskChannelUnavailable {
		s.mu.Lock()
		refuse := s.refusal > 0
		if refuse {
			s.refusal--
		}
		s.mu.Unlock()
		if refuse {
			return nil, errors.New("disk full")
		}
	}
	return s.RunStore.AppendEvent(ctx, runID, evt)
}

// A store refusing the event does not fail the node: the executor writes the
// line, no mark is kept, and the next assembly of the visit records the fact.
func TestAskChannelUnavailable_RefusedEventDoesNotFailTheNode(t *testing.T) {
	r := newAskChannelRig(t, askChannelBot("Be careful.", "codex", []string{"interaction: llm", answererModel}, nil))
	r.store = &refusingAskEventStore{RunStore: r.store, refusal: 1}
	codex := r.backends["codex"]
	codex.script = func(call int, _ delegate.Task) (delegate.Result, error) {
		if call == 1 {
			return askQuestionResult(), nil
		}
		return delegate.Result{Output: map[string]any{"result": "ok"}}, nil
	}
	if err := r.run("run"); err != nil {
		t.Fatalf("an observation failed the run: %v", err)
	}
	if got := len(r.events("run", store.EventAskChannelUnavailable)); got != 1 {
		t.Fatalf("events = %d, want the second assembly's", got)
	}
	if levels := r.logLines("the ask_channel_unavailable event was not recorded"); !slices.Equal(levels, []string{"warn"}) {
		t.Errorf("the failed write is logged at %v", levels)
	}
	if levels := r.logLines("Ask channel unavailable: worker: backend codex"); len(levels) != 2 {
		t.Errorf("lines = %v, want the executor's and then the event's", levels)
	}
}

// A new engine run — a resume after a pause — announces again, once.
func TestAskChannelUnavailable_ResumeAnnouncesAgain(t *testing.T) {
	r := newAskChannelRig(t, askChannelBot("Be careful.", "codex", []string{"interaction: llm_or_human", answererModel}, nil))
	r.answerer = askAnswerClient{escalate: true}
	r.backends["codex"].script = func(call int, _ delegate.Task) (delegate.Result, error) {
		if call == 1 {
			return askQuestionResult(), nil
		}
		return delegate.Result{Output: map[string]any{"result": "ok"}}, nil
	}
	if err := r.run("run"); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("got %v, want a pause", err)
	}
	if got := len(r.events("run", store.EventAskChannelUnavailable)); got != 1 {
		t.Fatalf("events before the pause = %d", got)
	}
	if err := r.engine().Resume(context.Background(), "run", map[string]any{delegate.AskUserQuestionKey: "postgres"}); err != nil {
		t.Fatal(err)
	}
	if got := len(r.events("run", store.EventAskChannelUnavailable)); got != 2 {
		t.Fatalf("events after the resume = %d, want 2", got)
	}
}

func TestAskChannelRefusal_IsCapabilityUnsupportedNotRetriedAndResumable(t *testing.T) {
	r := newAskChannelRig(t, askChannelBot("Call ask_user when unsure.", "codex", askLLM, nil))
	r.recovery = recovery.Dispatch(recovery.DefaultRecipes())
	err := r.run("run")
	var coded *runtime.RuntimeError
	if !errors.As(err, &coded) || coded.Code != runtime.ErrCodeCapabilityUnsupported {
		t.Fatalf("got %v, want CAPABILITY_UNSUPPORTED", err)
	}
	if !strings.Contains(err.Error(), "cannot serve ask_user (the system prompt names it") {
		t.Errorf("message = %q", err)
	}
	if n := r.backends["codex"].count(); n != 0 {
		t.Errorf("backend calls = %d, want none", n)
	}
	if got := len(r.events("run", store.EventNodeStarted)); got != 1 {
		t.Errorf("node_started = %d: a deterministic refusal is not retried", got)
	}
	announced := r.events("run", store.EventAskChannelUnavailable)
	failed := r.events("run", store.EventRunFailed)
	if len(announced) != 1 || len(failed) != 1 || announced[0].Seq >= failed[0].Seq {
		t.Fatalf("announced %+v, failed %+v: the event precedes the error", announced, failed)
	}
	run, err := r.store.LoadRun(context.Background(), "run")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != store.RunStatusFailedResumable || run.FailureCode != store.FailureCapabilityUnsupported {
		t.Fatalf("status %s, code %s", run.Status, run.FailureCode)
	}

	// Resumable after the prompt is fixed.
	r.src = askChannelBot("Be careful.", "codex", askLLM, nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := r.engine().Resume(ctx, "run", nil); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if n := r.backends["codex"].count(); n != 1 {
		t.Errorf("backend calls after the resume = %d, want 1", n)
	}
}

func TestAskChannelRefusal_WarnOverrideAndAvailableChannel(t *testing.T) {
	const system = "Call ask_user when unsure."
	t.Run("warn runs the node", func(t *testing.T) {
		r := newAskChannelRig(t, askChannelBot(system, "codex", []string{"interaction: llm", "on_ask_channel_missing: warn"}, nil))
		if err := r.run("run"); err != nil {
			t.Fatal(err)
		}
		if got := len(r.events("run", store.EventAskChannelUnavailable)); got != 1 {
			t.Fatalf("events = %d", got)
		}
		if levels := r.logLines("Ask channel unavailable"); len(levels) != 1 {
			t.Fatalf("console lines = %v", levels)
		}
	})
	t.Run("available channel", func(t *testing.T) {
		r := newAskChannelRig(t, askChannelBot(system, "claw", askLLM, nil))
		if err := r.run("run"); err != nil {
			t.Fatal(err)
		}
		if got := len(r.events("run", store.EventAskChannelUnavailable)); got != 0 {
			t.Fatalf("events = %d, want none", got)
		}
	})
}

// A workflow that names neither ask_user nor the override runs as before: the
// event and its line are all that is added.
func TestAskChannel_NodeWithoutMentionGainsOnlyTheEvent(t *testing.T) {
	types := func(backend string) []string {
		r := newAskChannelRig(t, askChannelBot("Be careful.", backend, askLLM, nil))
		if err := r.run("run"); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, ev := range r.events("run", "") {
			out = append(out, string(ev.Type))
		}
		return out
	}
	with, without := types("codex"), types("claw")
	stripped := slices.DeleteFunc(slices.Clone(with), func(s string) bool { return s == string(store.EventAskChannelUnavailable) })
	if len(stripped) != len(with)-1 || !slices.Equal(stripped, without) {
		t.Fatalf("events on codex %v, on claw %v", with, without)
	}
}
