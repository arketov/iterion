package answererstand

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/backend/tool"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/dsl/parser"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
)

// Backend is the fake backend of the asking node, registered as claw.
type Backend struct {
	// Script answers the n-th execution (from 1); nil succeeds every time.
	Script func(n int, task delegate.Task) (delegate.Result, error)

	mu    sync.Mutex
	tasks []delegate.Task
}

// Execute implements delegate.Backend.
func (b *Backend) Execute(_ context.Context, task delegate.Task) (delegate.Result, error) {
	b.mu.Lock()
	b.tasks = append(b.tasks, task)
	n := len(b.tasks)
	b.mu.Unlock()
	if b.Script != nil {
		return b.Script(n, task)
	}
	return Success(), nil
}

// Tasks returns the tasks the backend was handed.
func (b *Backend) Tasks() []delegate.Task {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]delegate.Task(nil), b.tasks...)
}

// Success is a node's plain successful result.
func Success() delegate.Result {
	return delegate.Result{BackendName: delegate.BackendClaw, Output: map[string]any{"result": "ok"}}
}

// Ask is a result that stops the node on questions.
func Ask(questions map[string]any) delegate.Result {
	copied := make(map[string]any, len(questions))
	for k, v := range questions {
		copied[k] = v
	}
	return delegate.Result{BackendName: delegate.BackendClaw, Output: map[string]any{
		"_needs_interaction":     true,
		"_interaction_questions": copied,
	}}
}

// AskOnce asks questions on the first execution and succeeds afterwards; with
// no question it always succeeds.
func AskOnce(questions map[string]any) func(int, delegate.Task) (delegate.Result, error) {
	return func(n int, _ delegate.Task) (delegate.Result, error) {
		if n == 1 && questions != nil {
			return Ask(questions), nil
		}
		return Success(), nil
	}
}

// Rig is one bot over the fake provider and backend, with a real claw
// executor, engine and filesystem store.
type Rig struct {
	Workflow *ir.Workflow
	Store    store.RunStore
	Provider api.APIClient
	Backend  *Backend
	// ProviderName is the registry name Provider answers under ("test").
	ProviderName string
	// MoreProviders are further registry names Provider answers under, for a
	// test that needs a priced model.
	MoreProviders []string
	// ExecutorOptions and EngineOptions are added to the rig's own.
	ExecutorOptions []model.ClawExecutorOption
	EngineOptions   []runtime.EngineOption

	dir     string
	tools   *tool.Registry
	mu      sync.Mutex
	prompts []CapturedPrompt
}

// NewRig compiles bot and prepares a store under dir.
func NewRig(bot, dir string, provider api.APIClient) (*Rig, error) {
	wf, err := Compile(bot)
	if err != nil {
		return nil, err
	}
	st, err := store.New(dir)
	if err != nil {
		return nil, err
	}
	// claw on an interaction mode grants ask_user from the tool registry.
	tools := tool.NewRegistry()
	if err := tool.RegisterAskUser(tools, nil); err != nil {
		return nil, err
	}
	if err := tools.RegisterBuiltin("todo_write", "todo_write", json.RawMessage(`{"type":"object"}`),
		func(context.Context, json.RawMessage) (string, error) { return "ok", nil }); err != nil {
		return nil, err
	}
	return &Rig{Workflow: wf, Store: st, Provider: provider, ProviderName: "test", Backend: &Backend{}, dir: dir, tools: tools}, nil
}

// Executor builds a claw executor over the rig's fakes.
func (r *Rig) Executor() *model.ClawExecutor {
	registry := model.NewRegistry()
	for _, name := range append([]string{r.ProviderName}, r.MoreProviders...) {
		registry.Register(name, func(string) (api.APIClient, error) { return r.Provider, nil })
	}
	delegates := delegate.NewRegistry()
	delegates.Register(delegate.BackendClaw, r.Backend)
	delegates.Register(delegate.BackendClaudeCode, r.Backend)
	opts := []model.ClawExecutorOption{
		model.WithBackendRegistry(delegates),
		model.WithToolRegistry(r.tools),
		model.WithRetryPolicy(model.RetryPolicy{MaxAttempts: 1}),
		model.WithEventHooks(model.EventHooks{OnLLMPrompt: func(nodeID, system, user string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.prompts = append(r.prompts, CapturedPrompt{NodeID: nodeID, System: system, User: user})
		}}),
	}
	return model.NewClawExecutor(registry, r.Workflow, append(opts, r.ExecutorOptions...)...)
}

// Engine builds an engine over the rig's store and a fresh executor.
func (r *Rig) Engine() *runtime.Engine {
	return r.EngineWith(r.Executor())
}

// EngineWith builds an engine over the rig's store and ex.
func (r *Rig) EngineWith(ex runtime.NodeExecutor) *runtime.Engine {
	opts := []runtime.EngineOption{runtime.WithWorkDir(r.dir), runtime.WithSandboxOverride("none")}
	return runtime.New(r.Workflow, r.Store, ex, append(opts, r.EngineOptions...)...)
}

// Prompts returns the executor's prompt hook calls so far.
func (r *Rig) Prompts() []CapturedPrompt {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]CapturedPrompt(nil), r.prompts...)
}

// Compile parses and compiles bot, failing on any error diagnostic.
func Compile(bot string) (*ir.Workflow, error) {
	pr, err := parser.Parse("x.bot", bot)
	if err != nil {
		return nil, err
	}
	for _, d := range pr.Diagnostics {
		if d.Severity == parser.SeverityError {
			return nil, fmt.Errorf("answererstand: parse: %s", d.Error())
		}
	}
	cr := ir.Compile(pr.File)
	for _, d := range cr.Diagnostics {
		if d.Severity == ir.SeverityError {
			return nil, fmt.Errorf("answererstand: compile: %s", d.Error())
		}
	}
	return cr.Workflow, nil
}
