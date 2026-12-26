package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/tool"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/internal/proc"
	iterlog "github.com/arketov/iterion/pkg/log"
)

// noIterionBinary makes the lookup of the binary that serves claude_code's
// ask_user server find nothing.
func noIterionBinary(t *testing.T) {
	t.Helper()
	t.Cleanup(proc.SetInstallPathCandidates(func() []string { return nil }))
	t.Setenv("ITERION_BIN", "")
}

type askAnnouncement struct {
	backend string
	c       delegate.AskChannelCase
}

type askSink struct {
	got []askAnnouncement
	err error
}

func (s *askSink) context() context.Context {
	return WithAskChannelSink(context.Background(), func(backend string, c delegate.AskChannelCase) error {
		s.got = append(s.got, askAnnouncement{backend, c})
		return s.err
	})
}

// askRig is an executor over scripted backends, one per name, and the node
// under test with its system and user prompts.
type askRig struct {
	exec     *ClawExecutor
	node     *ir.AgentNode
	backends map[string]*backendScriptedBackend
	log      *bytes.Buffer
	started  int
}

func newAskRig(t *testing.T, backend, system, user string) *askRig {
	t.Helper()
	r := &askRig{backends: map[string]*backendScriptedBackend{}, log: &bytes.Buffer{}}
	reg := delegate.NewRegistry()
	for _, name := range []string{"claude_code", "claw", "codex", "kimi", "grok", "opencode", "pi"} {
		b := &backendScriptedBackend{name: name}
		r.backends[name] = b
		reg.Register(name, b)
	}
	wf := &ir.Workflow{
		Prompts: map[string]*ir.Prompt{"sys": {Body: system}, "usr": {Body: user}},
		Schemas: map[string]*ir.Schema{},
	}
	r.node = &ir.AgentNode{
		BaseNode:          ir.BaseNode{ID: "worker"},
		LLMFields:         ir.LLMFields{Backend: backend, Model: "test/test-model", SystemPrompt: "sys", UserPrompt: "usr"},
		InteractionFields: ir.InteractionFields{Interaction: ir.InteractionLLM},
	}
	// claw on an interaction mode grants ask_user from the tool registry.
	tools := tool.NewRegistry()
	if err := tool.RegisterAskUser(tools, nil); err != nil {
		t.Fatal(err)
	}
	if err := tools.RegisterBuiltin("todo_write", "todo_write", json.RawMessage(`{"type":"object"}`),
		func(context.Context, json.RawMessage) (string, error) { return "ok", nil }); err != nil {
		t.Fatal(err)
	}
	r.exec = NewClawExecutor(NewRegistry(), wf,
		WithToolRegistry(tools),
		WithBackendRegistry(reg),
		WithRetryPolicy(RetryPolicy{MaxAttempts: 2, BackoffBase: time.Millisecond}),
		WithLogger(iterlog.New(iterlog.LevelWarn, r.log)),
		WithEventHooks(EventHooks{OnDelegateStarted: func(string, DelegateInfo) { r.started++ }}),
	)
	return r
}

func (r *askRig) run(ctx context.Context, input map[string]any) (map[string]any, error) {
	if input == nil {
		input = map[string]any{}
	}
	return r.exec.executeBackend(ctx, r.node, input)
}

func wantAskRefusal(t *testing.T, err error, where string) {
	t.Helper()
	var refusal *delegate.ErrCapabilityUnsupported
	if !errors.As(err, &refusal) {
		t.Fatalf("got %v, want a capability refusal", err)
	}
	if want := "cannot serve ask_user (the " + where + " names it, but "; !strings.Contains(err.Error(), want) {
		t.Fatalf("%q does not contain %q", err.Error(), want)
	}
}

func TestAskChannel_RefusesBeforeTheBackendStartsWhenTheUserPromptNamesAskUser(t *testing.T) {
	noIterionBinary(t)
	cases := []struct {
		backend string
		c       delegate.AskChannelCase
		cause   string
	}{
		{"codex", delegate.AskChannelBackendWithoutSyncAsk, "this backend has no synchronous ask_user channel"},
		{"claude_code", delegate.AskChannelNoIterionBinary, "cannot be located on this host"},
	}
	for _, tc := range cases {
		t.Run(tc.backend, func(t *testing.T) {
			r := newAskRig(t, tc.backend, "Be careful.", "If unsure, call ask_user.")
			sink := &askSink{}
			_, err := r.run(sink.context(), nil)
			wantAskRefusal(t, err, "user prompt")
			for _, want := range []string{`node "worker"`, `backend "` + tc.backend + `"`, tc.cause, "on_ask_channel_missing: warn"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q does not contain %q", err.Error(), want)
				}
			}
			if n := len(r.backends[tc.backend].tasks); n != 0 || r.started != 0 {
				t.Errorf("backend ran %d time(s), started %d: the refusal precedes the CLI", n, r.started)
			}
			if len(sink.got) != 1 || sink.got[0] != (askAnnouncement{tc.backend, tc.c}) {
				t.Errorf("announcements = %+v, want one (%s, %s) before the error", sink.got, tc.backend, tc.c)
			}
		})
	}
}

func TestAskChannel_RefusesASandboxedClaudeCodeWithoutEndpoint(t *testing.T) {
	r := newAskRig(t, "claude_code", "Call ask_user when unsure.", "Work.")
	r.exec.SetSandbox(&recordingSandboxRun{})
	sink := &askSink{}
	_, err := r.run(sink.context(), nil)
	wantAskRefusal(t, err, "system prompt")
	if len(sink.got) != 1 || sink.got[0].c != delegate.AskChannelSandboxEndpointMissing {
		t.Fatalf("announcements = %+v", sink.got)
	}

	// With the endpoint and the run token the channel is there.
	r = newAskRig(t, "claude_code", "Call ask_user when unsure.", "Work.")
	r.exec.SetSandbox(&recordingSandboxRun{})
	r.exec.SetAskUserEndpoint("http://host.docker.internal:39000/ask", "tok")
	sink = &askSink{}
	if _, err := r.run(sink.context(), nil); err != nil {
		t.Fatal(err)
	}
	if len(sink.got) != 0 || len(r.backends["claude_code"].tasks) != 1 {
		t.Fatalf("announcements = %+v, runs = %d", sink.got, len(r.backends["claude_code"].tasks))
	}
}

func TestAskChannel_RefusalReadsTheRenderedSystemAndUserPrompts(t *testing.T) {
	cases := []struct {
		name, system, user, where string
		vars, input               map[string]any
	}{
		{name: "system only", system: "Use ask_user.", user: "Work.", where: "system prompt"},
		{name: "a var value only", system: "Be careful.", user: "Then {{vars.how}}.", vars: map[string]any{"how": "call ask_user"}, where: "user prompt"},
		{name: "an input value only", system: "Then {{input.how}}.", user: "Work.", input: map[string]any{"how": "call ask_user"}, where: "system prompt"},
		{name: "both prompts", system: "Use ask_user.", user: "Really, ask_user.", where: "system and user prompts"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newAskRig(t, "codex", tc.system, tc.user)
			r.exec.SetVars(tc.vars)
			_, err := r.run(context.Background(), tc.input)
			wantAskRefusal(t, err, tc.where)
			if len(r.backends["codex"].tasks) != 0 {
				t.Error("the backend ran")
			}
		})
	}
}

func TestAskChannel_NoRefusalWithoutAMentionByTheAuthor(t *testing.T) {
	cases := []struct {
		name, system, user string
		tools              []string
		input              map[string]any
	}{
		{name: "no mention", system: "Be careful.", user: "Work."},
		{name: "another case", system: "Never ASK_USER.", user: "Ask_User is not a tool."},
		{name: "only in tools", system: "Be careful.", user: "Work.", tools: []string{"ask_user"}},
		{
			// The reminder the engine prepends after an auto-answer names
			// ask_user itself.
			name: "only in the engine's prior-answer reminder", system: "Be careful.", user: "Work.",
			input: map[string]any{
				delegate.PriorAskUserQuestionKey: "Should I call ask_user again?",
				delegate.PriorAskUserAnswerKey:   "no, never ask_user twice",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newAskRig(t, "codex", tc.system, tc.user)
			r.node.Tools = tc.tools
			sink := &askSink{}
			if _, err := r.run(sink.context(), tc.input); err != nil {
				t.Fatalf("refused: %v", err)
			}
			if len(r.backends["codex"].tasks) != 1 {
				t.Errorf("backend ran %d time(s), want 1", len(r.backends["codex"].tasks))
			}
			// The node runs; only the announcement is added.
			if len(sink.got) != 1 {
				t.Errorf("announcements = %+v, want one", sink.got)
			}
		})
	}
}

func TestAskChannel_SerializedInputOfANodeWithoutUserPromptIsNotTheAuthorsText(t *testing.T) {
	r := newAskRig(t, "codex", "Be careful.", "unused")
	r.node.UserPrompt = ""
	if _, err := r.run(context.Background(), map[string]any{"note": "the last node said ask_user"}); err != nil {
		t.Fatalf("refused on data: %v", err)
	}
}

func TestAskChannel_WarnOverrideRunsTheNodeAndStillAnnounces(t *testing.T) {
	warn, fail := ir.AskChannelWarn, ir.AskChannelFail
	cases := []struct {
		name           string
		node, workflow *ir.AskChannelPolicy
		refused        bool
	}{
		{name: "warn on the node", node: &warn},
		{name: "warn on the workflow", workflow: &warn},
		{name: "fail on the node over warn on the workflow", node: &fail, workflow: &warn, refused: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newAskRig(t, "codex", "Call ask_user.", "Work.")
			r.node.Answerer.OnAskChannelMissing = tc.node
			r.exec.workflow.Answerer.OnAskChannelMissing = tc.workflow
			sink := &askSink{}
			_, err := r.run(sink.context(), nil)
			if tc.refused {
				wantAskRefusal(t, err, "system prompt")
			} else if err != nil {
				t.Fatalf("warn refused: %v", err)
			}
			if len(sink.got) != 1 {
				t.Errorf("announcements = %+v, want one", sink.got)
			}
			// The sink owns the console line: the executor adds none.
			if strings.Contains(r.log.String(), "Ask channel unavailable") {
				t.Errorf("second console line: %s", r.log.String())
			}
		})
	}
}

func TestAskChannel_LLMOrHumanAndJudgeAreInScope(t *testing.T) {
	r := newAskRig(t, "codex", "Call ask_user.", "Work.")
	r.node.Interaction = ir.InteractionLLMOrHuman
	_, err := r.run(context.Background(), nil)
	wantAskRefusal(t, err, "system prompt")

	r = newAskRig(t, "codex", "Call ask_user.", "Work.")
	judge := &ir.JudgeNode{
		BaseNode:          ir.BaseNode{ID: "worker"},
		LLMFields:         r.node.LLMFields,
		InteractionFields: ir.InteractionFields{Interaction: ir.InteractionLLM},
	}
	_, err = r.exec.executeBackend(context.Background(), judge, map[string]any{})
	wantAskRefusal(t, err, "system prompt")
}

func TestAskChannel_OtherInteractionModesAreUntouched(t *testing.T) {
	noIterionBinary(t)
	for _, mode := range []ir.InteractionMode{
		ir.InteractionNone, ir.InteractionHuman, ir.InteractionReview, ir.InteractionHumanOrHost,
	} {
		for _, backend := range []string{"codex", "claude_code"} {
			r := newAskRig(t, backend, "Call ask_user.", "Call ask_user.")
			r.node.Interaction = mode
			sink := &askSink{}
			if _, err := r.run(sink.context(), nil); err != nil {
				t.Errorf("%s/%s: %v", mode, backend, err)
			}
			if len(sink.got) != 0 || strings.Contains(r.log.String(), "Ask channel") {
				t.Errorf("%s/%s: announced %+v, log %q", mode, backend, sink.got, r.log.String())
			}
		}
	}

	// async keeps its own refusal on a backend that cannot post questions.
	r := newAskRig(t, "codex", "Call ask_user.", "Work.")
	r.node.Interaction = ir.InteractionAsync
	sink := &askSink{}
	_, err := r.run(sink.context(), nil)
	var refusal *delegate.ErrCapabilityUnsupported
	if !errors.As(err, &refusal) || refusal.Capability != "interaction: async" {
		t.Fatalf("got %v, want the interaction: async refusal", err)
	}
	if len(sink.got) != 0 {
		t.Fatalf("announcements = %+v", sink.got)
	}
}

func TestAskChannel_AvailableChannelChangesNothing(t *testing.T) {
	for _, backend := range []string{"claw", "pi"} {
		r := newAskRig(t, backend, "Call ask_user.", "Call ask_user.")
		sink := &askSink{}
		if _, err := r.run(sink.context(), nil); err != nil {
			t.Fatalf("%s: %v", backend, err)
		}
		if len(sink.got) != 0 || len(r.backends[backend].tasks) != 1 {
			t.Errorf("%s: announced %+v, runs %d", backend, sink.got, len(r.backends[backend].tasks))
		}
	}
}

// A sink that records nothing, or no sink at all, leaves the Warn line to the
// executor and never fails the node.
func TestAskChannel_ExecutorWritesTheLineWhenNothingRecordsTheFact(t *testing.T) {
	const line = "Ask channel unavailable: worker: backend codex, case backend_without_sync_ask"
	t.Run("the sink fails", func(t *testing.T) {
		r := newAskRig(t, "codex", "Be careful.", "Work.")
		sink := &askSink{err: errors.New("disk full")}
		if _, err := r.run(sink.context(), nil); err != nil {
			t.Fatalf("an observation failed the node: %v", err)
		}
		if got := r.log.String(); strings.Count(got, line) != 1 || !strings.Contains(got, "disk full") {
			t.Errorf("log = %q", got)
		}
	})
	t.Run("no sink", func(t *testing.T) {
		r := newAskRig(t, "codex", "Be careful.", "Work.")
		if _, err := r.run(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
		if got := r.log.String(); strings.Count(got, line) != 1 {
			t.Errorf("log = %q", got)
		}
	})
}

// onAny takes a fallback route after any failure of the one before it.
func onAny(name, backend, model string) ir.Fallback {
	return ir.Fallback{Name: name, Backend: backend, Model: model, On: []string{"any"}}
}

func TestAskChannel_EachFallbackRouteAnswersForItsOwnBackend(t *testing.T) {
	noIterionBinary(t)
	announced := func(got []askAnnouncement) []string {
		var out []string
		for _, a := range got {
			out = append(out, a.backend+"/"+string(a.c))
		}
		return out
	}
	cases := []struct {
		name  string
		route ir.Fallback
		want  []string
	}{
		{"claude_code without a binary", onAny("second", "claude_code", ""), []string{"codex/backend_without_sync_ask", "claude_code/no_iterion_binary"}},
		{"claw", onAny("second", "claw", ""), []string{"codex/backend_without_sync_ask"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newAskRig(t, "codex", "Be careful.", "Work.")
			r.backends["codex"].fail = errors.New("boom")
			r.node.Fallbacks = []ir.Fallback{tc.route}
			sink := &askSink{}
			if _, err := r.run(sink.context(), nil); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(announced(sink.got), " "); got != strings.Join(tc.want, " ") {
				t.Errorf("announcements = %q, want %q", got, strings.Join(tc.want, " "))
			}
		})
	}
}

// askModelBackend fails one model and serves every other.
type askModelBackend struct {
	failModel string
	models    []string
}

func (b *askModelBackend) Execute(_ context.Context, task delegate.Task) (delegate.Result, error) {
	b.models = append(b.models, task.Model)
	if task.Model == b.failModel {
		return delegate.Result{}, errors.New("boom")
	}
	return delegate.Result{BackendName: "codex", Output: map[string]any{"result": "ok"}}, nil
}

func TestAskChannel_SameBackendOnAnotherModelIsNotAnnouncedAgain(t *testing.T) {
	r := newAskRig(t, "codex", "Be careful.", "Work.")
	codex := &askModelBackend{failModel: "test/test-model"}
	reg := delegate.NewRegistry()
	reg.Register("codex", codex)
	r.exec.backendRegistry = reg
	r.node.Fallbacks = []ir.Fallback{onAny("second", "codex", "test/other-model")}
	sink := &askSink{}
	if _, err := r.run(sink.context(), nil); err != nil {
		t.Fatal(err)
	}
	if len(codex.models) < 2 || codex.models[len(codex.models)-1] != "test/other-model" {
		t.Fatalf("models run = %v, want the fallback's to serve", codex.models)
	}
	if len(sink.got) != 1 {
		t.Errorf("announcements = %+v, want one for the backend", sink.got)
	}
}

// The request to fix the answer's format reuses the assembled task.
func TestAskChannel_FormatCorrectionDoesNotAnnounceAgain(t *testing.T) {
	r := newAskRig(t, "codex", "Be careful.", "Work.")
	r.exec.schemas["out"] = &ir.Schema{Name: "out", Fields: []*ir.SchemaField{{Name: "answer", Type: ir.FieldTypeString}}}
	r.node.OutputSchema = "out"
	codex := &stubBackend{results: []delegate.Result{
		{Output: map[string]any{"wrong": true}},
		{Output: map[string]any{"answer": "ok"}},
	}}
	reg := delegate.NewRegistry()
	reg.Register("codex", codex)
	r.exec.backendRegistry = reg
	sink := &askSink{}
	out, err := r.run(sink.context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if codex.calls != 2 || out["answer"] != "ok" {
		t.Fatalf("calls = %d, output = %v, want one correction", codex.calls, out)
	}
	if len(sink.got) != 1 {
		t.Errorf("announcements = %+v, want one", sink.got)
	}
}

// A refusal on a fallback route is that route's build failure: the chain goes
// on by its own rules, and the primary keeps serving the node.
func TestAskChannel_RefusedFallbackRouteIsAnOrdinaryBuildFailureOfTheRoute(t *testing.T) {
	t.Run("the primary serves, the route is never built", func(t *testing.T) {
		r := newAskRig(t, "claw", "Call ask_user.", "Work.")
		r.node.Fallbacks = []ir.Fallback{onAny("second", "codex", "")}
		sink := &askSink{}
		if _, err := r.run(sink.context(), nil); err != nil {
			t.Fatal(err)
		}
		if len(sink.got) != 0 || len(r.backends["codex"].tasks) != 0 {
			t.Errorf("announced %+v, codex runs %d", sink.got, len(r.backends["codex"].tasks))
		}
	})
	t.Run("the chain walks past the refused route", func(t *testing.T) {
		r := newAskRig(t, "claw", "Call ask_user.", "Work.")
		r.backends["claw"].fail = errors.New("boom")
		r.node.Fallbacks = []ir.Fallback{onAny("second", "codex", ""), onAny("third", "pi", "")}
		if _, err := r.run(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
		if len(r.backends["codex"].tasks) != 0 || len(r.backends["pi"].tasks) != 1 {
			t.Errorf("codex runs %d, pi runs %d, want 0 and 1", len(r.backends["codex"].tasks), len(r.backends["pi"].tasks))
		}
	})
	t.Run("nowhere further to go", func(t *testing.T) {
		r := newAskRig(t, "claw", "Call ask_user.", "Work.")
		r.backends["claw"].fail = errors.New("boom")
		r.node.Fallbacks = []ir.Fallback{onAny("second", "codex", "")}
		_, err := r.run(context.Background(), nil)
		wantAskRefusal(t, err, "system prompt")
		if len(r.backends["codex"].tasks) != 0 {
			t.Error("the refused route ran")
		}
	})
	t.Run("a refused primary does not walk the chain", func(t *testing.T) {
		r := newAskRig(t, "codex", "Call ask_user.", "Work.")
		r.node.Fallbacks = []ir.Fallback{onAny("second", "claw", "")}
		_, err := r.run(context.Background(), nil)
		wantAskRefusal(t, err, "system prompt")
		if len(r.backends["claw"].tasks) != 0 {
			t.Error("the fallback served a refused primary")
		}
	})
}

func TestAskChannel_RouteFilteredByOnIsNotAnnounced(t *testing.T) {
	r := newAskRig(t, "claw", "Be careful.", "Work.")
	// The default triggers do not take an authentication failure. (An
	// unclassified one would pass any filter.)
	r.backends["claw"].fail = &delegate.ErrAuthFailed{Provider: "claw", Detail: "rejected"}
	r.node.Fallbacks = []ir.Fallback{{Name: "second", Backend: "codex"}}
	sink := &askSink{}
	if _, err := r.run(sink.context(), nil); err == nil {
		t.Fatal("want the primary's failure")
	}
	if len(sink.got) != 0 || len(r.backends["codex"].tasks) != 0 {
		t.Errorf("announced %+v, codex runs %d", sink.got, len(r.backends["codex"].tasks))
	}
}

// A route skipped because it is cooling down was assembled: it is announced
// once, and the node does not run on it.
func TestAskChannel_CooledRouteIsAnnouncedOnceAndNotRun(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 0, 0, 0, time.UTC)
	r := newAskRig(t, "codex", "Be careful.", "Work.")
	r.exec.now = func() time.Time { return now }
	r.backends["codex"].fail = &delegate.ErrRateLimited{
		Provider: "codex", Kind: delegate.RateLimitKindUsageWindow, ResetAt: now.Add(time.Hour),
	}
	r.node.Fallbacks = []ir.Fallback{onAny("second", "claw", "")}
	// The first execution records the cooldown.
	if _, err := r.run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	ran := len(r.backends["codex"].tasks)

	sink := &askSink{}
	if _, err := r.run(sink.context(), nil); err != nil {
		t.Fatal(err)
	}
	if got := len(r.backends["codex"].tasks); got != ran {
		t.Fatalf("the cooled route ran: %d calls, want %d", got, ran)
	}
	if len(sink.got) != 1 || sink.got[0].backend != "codex" {
		t.Errorf("announcements = %+v, want one for codex", sink.got)
	}
}

// With no ask_user in the text the node runs on the fallback protocol, and a
// question the model raises that way still reaches the node's interaction.
func TestAskChannel_ProtocolQuestionStillReachesTheInteraction(t *testing.T) {
	noIterionBinary(t)
	r := newAskRig(t, "claude_code", "Be careful.", "Work.")
	reg := delegate.NewRegistry()
	reg.Register("claude_code", &stubBackend{results: []delegate.Result{{
		BackendName: "claude_code",
		Output: map[string]any{
			"_needs_interaction":     true,
			"_interaction_questions": map[string]any{"q": "which database?"},
		},
	}}})
	r.exec.backendRegistry = reg
	sink := &askSink{}
	_, err := r.run(sink.context(), nil)
	var ni *ErrNeedsInteraction
	if !errors.As(err, &ni) || ni.Questions["q"] != "which database?" {
		t.Fatalf("got %v, want the interaction request", err)
	}
	if len(sink.got) != 1 {
		t.Errorf("announcements = %+v, want one", sink.got)
	}
}
