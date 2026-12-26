package runtime_test

// The dispatcher of the answerer's degradation ladder: at interaction_context
// agent, a question served by a backend without the interaction-answerer-agent
// cell is answered by one call of the level digest without tools, loudly.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
)

var levelAgent = append(slices.Clone(answeredAgent), "interaction_context: agent")

const unavailableHistory = `<node_history unavailable="true"/>`

// onBackend moves the asking node to backend; claude_code takes no model with a
// provider prefix.
func onBackend(bot, backend string) string {
	if backend == delegate.BackendClaudeCode {
		return onClaudeCode(bot)
	}
	return strings.Replace(bot, "backend: claw", "backend: "+backend, 1)
}

// askedBy asks question on the first execution and succeeds afterwards, in the
// name of the backend that serves it.
func askedBy(backend string) func(int, delegate.Task) (delegate.Result, error) {
	return func(n int, _ delegate.Task) (delegate.Result, error) {
		result := answererstand.Success()
		if n == 1 {
			result = answererstand.Ask(question)
			result.SessionID = "sess-node"
		}
		result.BackendName = backend
		return result, nil
	}
}

// newBackendRig is an answerRig whose fake backend is registered as backend.
func newBackendRig(t *testing.T, bot, backend string) *answerRig {
	t.Helper()
	r := newAnswerRig(t, bot)
	registry := delegate.NewRegistry()
	registry.Register(backend, r.Backend)
	r.ExecutorOptions = append(r.ExecutorOptions, model.WithBackendRegistry(registry))
	r.Backend.Script = askedBy(backend)
	return r
}

// engineIn builds the rig's engine, its executor marked as sandboxed when
// asked.
func (r *answerRig) engineIn(sandboxed bool) *runtime.Engine {
	if !sandboxed {
		return r.Engine()
	}
	ex := r.Executor()
	ex.SetSandbox(askChannelSandbox{})
	return r.EngineWith(pinnedSandboxExecutor{ex})
}

// runIn runs the rig's bot under engineIn.
func (r *answerRig) runIn(sandboxed bool) error {
	r.t.Helper()
	return r.engineIn(sandboxed).Run(context.Background(), "run", nil)
}

func (r *answerRig) userMessage() string {
	r.t.Helper()
	requests := r.provider.Requests()
	if len(requests) != 1 {
		r.t.Fatalf("provider calls = %d, want one", len(requests))
	}
	if len(requests[0].Messages) != 1 || len(requests[0].Messages[0].Content) != 1 {
		r.t.Fatalf("messages = %+v", requests[0].Messages)
	}
	return requests[0].Messages[0].Content[0].Text
}

// toolNames are the names of the tools req offers, sorted.
func toolNames(req api.CreateMessageRequest) []string {
	var names []string
	for _, t := range req.Tools {
		names = append(names, t.Name)
	}
	slices.Sort(names)
	return names
}

// assertNoTools checks that the one request carries the answer's schema and
// nothing the answerer could act with.
func assertNoTools(t *testing.T, requests []api.CreateMessageRequest) {
	t.Helper()
	if len(requests) != 1 || len(requests[0].Tools) != 1 {
		t.Fatalf("requests = %d, want one carrying the answer's schema alone", len(requests))
	}
	if _, ok := requests[0].Tools[0].InputSchema.Properties[delegate.AskUserQuestionKey]; !ok {
		t.Errorf("the only tool is not the answer's schema: %+v", requests[0].Tools[0])
	}
}

// The sandbox is a fake one for claude_code: the direct call stays on the host.
func TestAnswererDispatch_ABackendWithoutTheRowAnswersAsDigestWithoutTools(t *testing.T) {
	cases := []struct {
		backend   string
		sandboxed bool
	}{
		{backend: "claude_code"},
		{backend: "claude_code", sandboxed: true},
		{backend: "pi"},
		{backend: "codex"},
		{backend: "kimi"},
		{backend: "grok"},
		{backend: "opencode"},
		{backend: "custom_harness"},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s sandboxed=%v", tc.backend, tc.sandboxed), func(t *testing.T) {
			r := newBackendRig(t, onBackend(agentBot(levelAgent), tc.backend), tc.backend)
			// What the run has written when the answerer's model is called.
			var eventsBefore, linesBefore int
			r.provider.Reply = func(_ int, fields map[string]string) (map[string]any, error) {
				eventsBefore = len(r.events(store.EventInteractionContextDegraded))
				linesBefore = len(r.consoleLines("Answerer context degraded"))
				return answererstand.DefaultReply(fields), nil
			}
			if err := r.runIn(tc.sandboxed); err != nil {
				t.Fatal(err)
			}
			if eventsBefore != 1 || linesBefore != 1 {
				t.Errorf("before the call: events = %d, console lines = %d, want one of each", eventsBefore, linesBefore)
			}

			record := r.interactions()[0]
			ev := r.one(store.EventInteractionContextDegraded)
			wantKeys := []string{"backend", "chain_depth", "context_level", "degraded_reason", "iteration", "question_key"}
			if got := eventKeys(ev.Data); !slices.Equal(got, wantKeys) {
				t.Errorf("degraded event keys = %v, want %v", got, wantKeys)
			}
			if ev.NodeID != "worker" || ev.BranchID != "" || ev.Data["backend"] != tc.backend || ev.Data["context_level"] != "agent" ||
				ev.Data["degraded_reason"] != "backend_unsupported" || ev.Data["chain_depth"] != float64(0) ||
				ev.Data["question_key"] != record.QuestionKey {
				t.Errorf("degraded event = %s %v", ev.NodeID, ev.Data)
			}
			lines := r.consoleLines("Answerer context degraded")
			want := "Answerer context degraded: worker: agent → digest (reason backend_unsupported, backend " + tc.backend + ")"
			if len(lines) != 1 || !strings.HasPrefix(lines[0], "warn ") || !strings.HasSuffix(lines[0], want) {
				t.Errorf("console = %q, want %q", lines, want)
			}

			// One call, the digest's message, no tools.
			assertNoTools(t, r.provider.Requests())
			message := r.userMessage()
			for _, part := range []string{"<node_task>", "Work.", unavailableHistory, "<questions>", "which database?"} {
				if !strings.Contains(message, part) {
					t.Errorf("message lacks %q:\n%s", part, message)
				}
			}

			if record.ContextLevel != "agent" || record.DegradedReason != "backend_unsupported" ||
				!record.HistoryUnavailable || record.HistoryTruncated {
				t.Errorf("record = %+v", record)
			}
			answered := r.one(store.EventInteractionAutoAnswered)
			if answered.Data["context_level"] != "agent" || answered.Data["degraded_reason"] != "backend_unsupported" ||
				answered.Data["history_unavailable"] != true {
				t.Errorf("auto-answer event = %v", answered.Data)
			}
			if order := r.events(store.EventInteractionContextDegraded, store.EventInteractionAutoAnswered); len(order) != 2 ||
				order[0].Type != store.EventInteractionContextDegraded {
				t.Errorf("event order = %v", order)
			}
			// The node asked and went on; the answerer ran no backend.
			if got := len(r.Backend.Tasks()); got != 2 {
				t.Errorf("backend executions = %d, want 2", got)
			}
		})
	}
}

// The cell stands lowered for claw: the rung reads no history even of a backend
// that could give it.
func TestAnswererDispatch_TheRungWithoutToolsReadsNoHistory(t *testing.T) {
	r := newAnswerRig(t, agentBot(levelAgent))
	history := r.WithHistory()
	r.EngineOptions = append(r.EngineOptions, runtime.WithAnswererOffered(func(string) bool { return false }))
	r.Backend.Script = askOnceWith(nodeHistory)
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	if message := r.userMessage(); history.Reads() != 0 || !strings.Contains(message, unavailableHistory) ||
		strings.Contains(message, "I looked at the schema.") {
		t.Errorf("history reads = %d, message:\n%s", history.Reads(), message)
	}
}

// shippedStub is a backend the engine has never heard of, with an answerer of
// its own: it runs the answerer's task itself and forks the question's
// conversation under the answerer's key.
type shippedStub struct {
	*answererstand.Backend
	cannotFork string

	forked   []string
	released int
	answers  []delegate.Task
}

func (s *shippedStub) Execute(ctx context.Context, task delegate.Task) (delegate.Result, error) {
	if !task.SchemaFinalPass {
		return s.Backend.Execute(ctx, task)
	}
	s.answers = append(s.answers, task)
	return delegate.Result{BackendName: "custom_harness", Output: map[string]any{
		delegate.AskUserQuestionKey: "postgres", "needs_human_input": false,
	}}, nil
}

func (s *shippedStub) AssessFork(delegate.ForkSource) string { return s.cannotFork }

func (s *shippedStub) ForkConversation(_ context.Context, sessionKey string, _ delegate.ForkSource) (func(), error) {
	s.forked = append(s.forked, sessionKey)
	return func() { s.released++ }, nil
}

// A cell that offers the level takes a backend off the ladder with no other
// change: the dispatcher reads the row, not the name, and the answerer runs on
// that backend's own adapter.
func TestAnswererDispatch_ABackendWithTheRowIsNotLowered(t *testing.T) {
	for _, cannotFork := range []string{"", store.DegradedNoTranscript} {
		t.Run(fmt.Sprintf("assessment=%q", cannotFork), func(t *testing.T) {
			bot := agentBot(append(slices.Clone(levelAgent), "tools: [read_file]"))
			r := newBackendRig(t, onBackend(bot, "custom_harness"), "custom_harness")
			stub := &shippedStub{Backend: r.Backend, cannotFork: cannotFork}
			registry := delegate.NewRegistry()
			registry.Register("custom_harness", stub)
			r.ExecutorOptions = append(r.ExecutorOptions, model.WithBackendRegistry(registry))
			r.EngineOptions = append(r.EngineOptions, runtime.WithAnswererOffered(func(string) bool { return true }))
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			record := r.interactions()[0]
			if record.ContextLevel != "agent" || record.DegradedReason != cannotFork {
				t.Errorf("record = %+v", record)
			}
			if len(stub.answers) != 1 || !slices.Equal(stub.answers[0].AllowedTools, []string{"read_file"}) {
				t.Fatalf("answerer tasks = %+v", stub.answers)
			}
			// The task holds no grant, no server and no channel to a person.
			if task := stub.answers[0]; task.Capabilities != nil || task.MCPServers != nil || !task.MCPInheritDisabled ||
				task.InteractionEnabled || task.PostAsyncQuestion != nil || task.InboxDrain != nil {
				t.Errorf("answerer task = %+v", task)
			}
			if got := len(r.provider.Requests()); got != 0 {
				t.Errorf("direct calls = %d, want none", got)
			}
			// A backend that cannot fork this question is asked for no fork.
			wantForks := 1
			if cannotFork != "" {
				wantForks = 0
			}
			if len(stub.forked) != wantForks || stub.released != wantForks {
				t.Errorf("forks = %v, released = %d, want %d", stub.forked, stub.released, wantForks)
			}
			if wantForks == 1 && stub.answers[0].SessionSlot != stub.forked[0] {
				t.Errorf("task slot = %q, forked under %q", stub.answers[0].SessionSlot, stub.forked[0])
			}
			if got := len(r.events(store.EventInteractionContextDegraded)); got != 1-wantForks {
				t.Errorf("degraded events = %d, want %d", got, 1-wantForks)
			}
		})
	}
}

func TestAnswererDispatch_LevelsBelowAgentDoNotConsultTheRegistry(t *testing.T) {
	for _, level := range []string{"none", "digest", "agent"} {
		t.Run(level, func(t *testing.T) {
			bot := agentBot(append(slices.Clone(answeredAgent), "interaction_context: "+level))
			r := newBackendRig(t, onClaudeCode(bot), "claude_code")
			consulted := 0
			r.EngineOptions = append(r.EngineOptions, runtime.WithAnswererOffered(func(string) bool {
				consulted++
				return false
			}))
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			want := 0
			if level == "agent" {
				want = 1
			}
			if got := len(r.events(store.EventInteractionContextDegraded)); consulted != want || got != want {
				t.Errorf("consultations = %d, degraded events = %d, want %d", consulted, got, want)
			}
		})
	}
}

func TestAnswererDispatch_DigestOnClaudeCodeIsMarkedUnavailableWithoutAWarning(t *testing.T) {
	for _, sandboxed := range []bool{false, true} {
		t.Run(fmt.Sprintf("sandboxed=%v", sandboxed), func(t *testing.T) {
			bot := agentBot(append(slices.Clone(answeredAgent), "interaction_context: digest"))
			r := newBackendRig(t, onClaudeCode(bot), "claude_code")
			if err := r.runIn(sandboxed); err != nil {
				t.Fatal(err)
			}
			message := r.userMessage()
			for _, part := range []string{"<node_task>", unavailableHistory, "which database?"} {
				if !strings.Contains(message, part) {
					t.Errorf("message lacks %q:\n%s", part, message)
				}
			}
			record := r.interactions()[0]
			if record.ContextLevel != "digest" || record.DegradedReason != "" || !record.HistoryUnavailable {
				t.Errorf("record = %+v", record)
			}
			if events, lines := r.events(store.EventInteractionContextDegraded), r.consoleLines("degraded"); len(events) != 0 || len(lines) != 0 {
				t.Errorf("degraded events = %d, console = %q", len(events), lines)
			}
		})
	}
}

// The answerer starts no CLI and reads or writes no session file: the node runs
// as often, and on the same session, as when a person answers.
func TestAnswererDispatch_ClaudeCodeSessionIsLeftAlone(t *testing.T) {
	for _, sandboxed := range []bool{false, true} {
		t.Run(fmt.Sprintf("sandboxed=%v", sandboxed), func(t *testing.T) {
			// Isolated before the session directory is named: the rigs below
			// keep it.
			answererstand.NoNetwork(t)
			sessions := t.TempDir()
			t.Setenv("CLAUDE_CONFIG_DIR", sessions)
			marker := filepath.Join(sessions, "projects", "node", "sess-node.jsonl")
			if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(marker, []byte("the node's own turns\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := filesUnder(t, sessions)

			person := newBackendRig(t, onClaudeCode(agentBot([]string{"interaction: human"})), "claude_code")
			if err := person.runIn(sandboxed); !errors.Is(err, runtime.ErrRunPaused) {
				t.Fatalf("run = %v, want a pause", err)
			}
			answers := map[string]any{delegate.AskUserQuestionKey: "postgres"}
			if err := person.engineIn(sandboxed).Resume(context.Background(), "run", answers); err != nil {
				t.Fatalf("resume: %v", err)
			}
			answerer := newBackendRig(t, onClaudeCode(agentBot(levelAgent)), "claude_code")
			if err := answerer.runIn(sandboxed); err != nil {
				t.Fatal(err)
			}

			asked, without := answerer.Backend.Tasks(), person.Backend.Tasks()
			if len(asked) != 2 || len(without) != 2 {
				t.Fatalf("executions = %d with the answerer, %d without, want 2 and 2", len(asked), len(without))
			}
			for _, task := range append(slices.Clone(asked), without...) {
				if (task.Sandbox != nil) != sandboxed {
					t.Errorf("task sandboxed = %v, want %v", task.Sandbox != nil, sandboxed)
				}
			}
			if asked[1].SessionID != without[1].SessionID || asked[1].ForkSession != without[1].ForkSession {
				t.Errorf("continuation session = %q fork=%v, without the answerer %q fork=%v",
					asked[1].SessionID, asked[1].ForkSession, without[1].SessionID, without[1].ForkSession)
			}
			if after := filesUnder(t, sessions); !maps.Equal(before, after) {
				t.Errorf("session directory changed: %v, was %v", after, before)
			}
		})
	}
}

// filesUnder is the content of every file below dir.
func filesUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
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

func TestAnswererDispatch_ModelWithoutAProviderFailsTheAnswererWithoutACall(t *testing.T) {
	for _, sandboxed := range []bool{false, true} {
		for _, mode := range []string{"llm_or_human", "llm"} {
			t.Run(fmt.Sprintf("%s sandboxed=%v", mode, sandboxed), func(t *testing.T) {
				bot := agentBot([]string{"interaction: " + mode, "interaction_context: agent"})
				bot = strings.Replace(bot, "backend: claw", "backend: claude_code", 1)
				bot = strings.Replace(bot, `model: "test/test-model"`, `model: "claude-sonnet-4"`, 1)
				r := newBackendRig(t, bot, "claude_code")
				err := r.runIn(sandboxed)
				if got := len(r.provider.Requests()); got != 0 {
					t.Errorf("provider calls = %d, want none", got)
				}
				r.one(store.EventInteractionContextDegraded)
				if mode == "llm" {
					if err == nil || errors.Is(err, runtime.ErrRunPaused) {
						t.Fatalf("run = %v, want the node's failure", err)
					}
					return
				}
				if !errors.Is(err, runtime.ErrRunPaused) {
					t.Fatalf("run = %v, want a pause", err)
				}
				if rec := r.pauseRecord(); rec.HandoffReason != store.HandoffAnswererFailed || rec.DegradedReason != "backend_unsupported" {
					t.Errorf("record = %+v", rec)
				}
			})
		}
	}
}

func TestAnswererDispatch_TheCeilingsHoldOnTheRungWithoutTools(t *testing.T) {
	for _, ceiling := range []string{"interaction_max_cost_usd", "interaction_timeout"} {
		t.Run(ceiling, func(t *testing.T) {
			bot := agentBot([]string{"interaction: llm_or_human", `interaction_model: "` + pricedAnswerer + `"`, "interaction_context: agent"})
			r := newBackendRig(t, onClaudeCode(bot), "claude_code")
			r.MoreProviders = []string{"anthropic"}
			ts := r.timers()
			if ceiling == "interaction_max_cost_usd" {
				r.bill()
			} else {
				r.provider.Reply = func(_ int, fields map[string]string) (map[string]any, error) {
					ts.Advance(181 * time.Second)
					return answererstand.DefaultReply(fields), nil
				}
			}
			if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
				t.Fatalf("run = %v, want a pause", err)
			}
			if ev := r.one(store.EventInteractionLimitExceeded); ev.Data["limit"] != ceiling || ev.Data["context_level"] != "agent" {
				t.Errorf("limit event = %v", ev.Data)
			}
			if got := len(r.events(store.EventInteractionAutoAnswered)); got != 0 {
				t.Errorf("auto-answers = %d", got)
			}
			if rec := r.pauseRecord(); rec.DegradedReason != "backend_unsupported" || rec.ContextLevel != "agent" {
				t.Errorf("record = %+v", rec)
			}
		})
	}
}

// The rung follows the backend that served the question, not the one the node
// writes: here the node's own route fails and its fallback asks. claw's cell
// is shipped; the last case lowers it, and the serving backend's row decides.
func TestAnswererDispatch_FollowsTheBackendThatServedTheQuestion(t *testing.T) {
	// The compiler refuses a literal claw node falling back onto a CLI (C176):
	// the bot is written one way and the other is set on the compiled node.
	bot := strings.Replace(agentBot(append(slices.Clone(levelAgent),
		"tools: []", "fallbacks:", "  spare:", "    backend: claw", `    model: "test/test-model"`, "    on: [any]")),
		"backend: claw\n", "backend: claude_code\n", 1)
	for _, tc := range []struct {
		primary, serving string
		// clawLowered stands in a cell that does not offer the level for claw.
		clawLowered, lowered bool
	}{
		{primary: "claude_code", serving: "claw"},
		{primary: "claw", serving: "claude_code", lowered: true},
		{primary: "claude_code", serving: "claw", clawLowered: true, lowered: true},
	} {
		t.Run(fmt.Sprintf("%s then %s, claw lowered=%v", tc.primary, tc.serving, tc.clawLowered), func(t *testing.T) {
			r := newAnswerRig(t, bot)
			worker := r.Workflow.Nodes["worker"].(*ir.AgentNode)
			worker.Backend, worker.Fallbacks[0].Backend = tc.primary, tc.serving
			broken := &answererstand.Backend{Script: func(int, delegate.Task) (delegate.Result, error) {
				return delegate.Result{}, errors.New("the route is down")
			}}
			registry := delegate.NewRegistry()
			registry.Register(tc.primary, broken)
			var serving delegate.Backend = r.Backend
			if tc.serving == delegate.BackendClaw {
				serving = &shippedStub{Backend: r.Backend}
			}
			registry.Register(tc.serving, serving)
			r.ExecutorOptions = append(r.ExecutorOptions, model.WithBackendRegistry(registry))
			r.Backend.Script = askedBy(tc.serving)
			if tc.clawLowered {
				r.EngineOptions = append(r.EngineOptions, runtime.WithAnswererOffered(func(string) bool { return false }))
			}
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			if len(broken.Tasks()) == 0 {
				t.Fatal("the node's own route was not tried")
			}
			events := r.events(store.EventInteractionContextDegraded)
			if !tc.lowered {
				if len(events) != 0 {
					t.Errorf("degraded events = %v", events[0].Data)
				}
				return
			}
			if len(events) != 1 || events[0].Data["backend"] != tc.serving {
				t.Fatalf("degraded events = %d, want one naming %s", len(events), tc.serving)
			}
		})
	}
}

func TestAnswererDispatch_HandOverKeepsTheReasonOnThePause(t *testing.T) {
	r := newBackendRig(t, onClaudeCode(agentBot(levelAgent)), "claude_code")
	r.provider.Reply = needsHuman
	if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want a pause", err)
	}
	if rec := r.pauseRecord(); rec.DegradedReason != "backend_unsupported" || rec.ContextLevel != "agent" || !rec.HistoryUnavailable {
		t.Errorf("record = %+v", rec)
	}
	if ev := r.one(store.EventHumanInputRequested); ev.Data["degraded_reason"] != "backend_unsupported" {
		t.Errorf("event = %v", ev.Data)
	}
	if order := r.events(store.EventInteractionContextDegraded, store.EventHumanInputRequested); len(order) != 2 ||
		order[0].Type != store.EventInteractionContextDegraded {
		t.Errorf("event order = %v", order)
	}
}

func TestAnswererDispatch_ARefusedDegradedEventDoesNotCostTheAnswer(t *testing.T) {
	r := newBackendRig(t, onClaudeCode(agentBot(levelAgent)), "claude_code")
	r.Store = &answererstand.FailingStore{RunStore: r.Store, Event: func(ev store.Event) error {
		if ev.Type == store.EventInteractionContextDegraded {
			return errors.New("disk full")
		}
		return nil
	}}
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	if record := r.interactions()[0]; record.DegradedReason != "backend_unsupported" {
		t.Errorf("record = %+v", record)
	}
	r.one(store.EventInteractionAutoAnswered)
	if lines := r.consoleLines("Answerer context degraded"); len(lines) != 0 {
		t.Errorf("a line without its event: %q", lines)
	}
}

// A human node has no conversation to fork and no backend: its event names
// none, and its answerer reads with the whole reading list.
func TestAnswererDispatch_HumanNodeEventHasNoBackend(t *testing.T) {
	for _, mode := range []string{"llm", "llm_or_human"} {
		t.Run(mode, func(t *testing.T) {
			r := newAnswerRig(t, humanNodeBot(mode, `model: "test/test-model"`, "interaction_context: agent", "instructions: hsys"))
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			ev := r.one(store.EventInteractionContextDegraded)
			wantKeys := []string{"chain_depth", "context_level", "degraded_reason", "iteration", "question_key"}
			if got := eventKeys(ev.Data); !slices.Equal(got, wantKeys) || ev.NodeID != "gate" || ev.Data["degraded_reason"] != "human_node" {
				t.Errorf("degraded event = %s %v", ev.NodeID, ev.Data)
			}
			const want = "Answerer context degraded: gate: agent → digest (reason human_node)"
			if lines := r.consoleLines("Answerer context degraded"); len(lines) != 1 || !strings.HasSuffix(lines[0], want) {
				t.Errorf("console = %q, want %q", lines, want)
			}
			record := r.interactions()[0]
			if record.ContextLevel != "agent" || record.DegradedReason != "human_node" ||
				record.HistoryUnavailable || record.HistoryTruncated {
				t.Errorf("record = %+v", record)
			}
			// The node's instructions are its task; one turn with the reading
			// tools, then the structured pass without them.
			requests := r.provider.Requests()
			if len(requests) != 2 {
				t.Fatalf("provider calls = %d, want the loop's turn and the final pass", len(requests))
			}
			if got := toolNames(requests[0]); !slices.Equal(got, []string{"glob", "grep", "read_file"}) {
				t.Errorf("tools = %v", got)
			}
			assertNoTools(t, requests[1:])
			if text := requests[0].Messages[0].Content[0].Text; !strings.Contains(text, "<instructions>") {
				t.Errorf("message:\n%s", text)
			}
		})
	}
}

func TestAnswererDispatch_BranchEventsCarryTheirBranch(t *testing.T) {
	bot := strings.ReplaceAll(answerBranchHumanBot, "  interaction: llm\n", "  interaction: llm\n  interaction_context: agent\n")
	r := newAnswerRig(t, bot)
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	// Each of the two human nodes is visited twice: its first reply is not ok.
	events := r.events(store.EventInteractionContextDegraded)
	if len(events) != 4 {
		t.Fatalf("degraded events = %d, want one per answer", len(events))
	}
	for _, ev := range events {
		want := "Answerer context degraded: " + ev.BranchID + "/" + ev.NodeID + ": agent → digest"
		if ev.BranchID == "" || len(r.consoleLines(want)) != 2 {
			t.Errorf("event %s/%s: console = %q", ev.BranchID, ev.NodeID, r.consoleLines("Answerer context degraded"))
		}
	}
}
