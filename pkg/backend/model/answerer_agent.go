package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/arketov/iterion/pkg/backend/ambient"
	"github.com/arketov/iterion/pkg/backend/cost"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/toolcatalog"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

// The answerer at interaction_context: agent. A backend whose capability row
// for it ships answers with a task of its own: the node's conversation forked
// under a temporary key, the node's reading tools, the node's permission policy
// with `ask` refusing the call, and one structured result. The task is built by
// the assembly a node's task goes through and then held to what the answerer is
// allowed to take from the node.

// answererReadTools is the closed list of tools an agent answerer is offered,
// by registry name. It is an allow list: a tool the registry gains later is not
// in it until it is named here.
var answererReadTools = []string{"read_file", "grep", "glob"}

// AssessFork reports whether the backend that served the question can fork its
// conversation: it asks that backend's adapter, and answers no_transcript for a
// backend without one. It calls no model and writes nothing.
func (e *ClawExecutor) AssessFork(_ context.Context, req AnswerRequest) ForkAssessment {
	if e.backendRegistry != nil {
		if backend, err := e.backendRegistry.Resolve(req.Session.Backend); err == nil {
			if forker, ok := backend.(delegate.AnswerForker); ok {
				return ForkAssessment{Reason: forker.AssessFork(e.forkSource(req))}
			}
		}
	}
	return ForkAssessment{Reason: store.DegradedNoTranscript}
}

// forkSource is the question's snapshot with the passes of persisted text the
// history of an answer takes.
func (e *ClawExecutor) forkSource(req AnswerRequest) delegate.ForkSource {
	return delegate.ForkSource{
		Conversation:     req.Session.Conversation,
		PendingToolUseID: req.Session.PendingToolUseID,
		Sandboxed:        e.sandbox != nil,
		MaskText:         e.secretGuard.Redact,
		MaskInput:        e.secretGuard.RedactMap,
	}
}

// answerAgent is the strategy of the level agent: a task with tools on the
// node's route, or, for a node that holds no reading tool, one structured call
// on the digest request. It returns the digest whose history marks the record
// takes, nil when the answer read none.
func (e *ClawExecutor) answerAgent(ctx context.Context, req AnswerRequest) (AnswerResult, *answerDigest) {
	nodeID := req.Node.NodeID()
	var mdl string
	fail := func(err error, spend map[string]any) AnswerResult {
		return AnswerResult{Outcome: AnswerFailed, Model: mdl, Spend: spend,
			Err: fmt.Errorf("model: interaction answerer for node %q: %w", nodeID, err)}
	}
	ctx, err := withNodeValueContract(ctx)
	if err != nil {
		return fail(err, nil), nil
	}
	_, isHuman := req.Node.(*ir.HumanNode)
	backendName := req.Session.Backend
	if isHuman {
		backendName = delegate.BackendClaw
	}
	mdl, err = e.answererModelSpec(req, backendName)
	if err != nil {
		return fail(err, nil), nil
	}

	tools := e.answererTools(ctx, req)
	if len(tools) == 0 {
		return e.answerWithoutReadTools(ctx, req, backendName, mdl)
	}
	if e.backendRegistry == nil {
		return fail(errors.New("no backend registry"), nil), nil
	}
	backend, err := e.backendRegistry.Resolve(backendName)
	if err != nil {
		return fail(err, nil), nil
	}

	sessionKey := interactionNodeID(nodeID) + "#" + uuid.NewString()
	ctx = withRuntimeContext(WithRunID(ctx, req.RunID), req.RunID, e.sessions)
	// Nothing of the node's execution travels into the answerer's: not a
	// pending approval, not its usage collector, not its right to correct an
	// output.
	ctx = WithoutOutputCorrectionOwnership(WithExecutionUsageCollector(WithoutExactClawApproval(ctx), nil))
	defer e.sessions.evict(req.RunID, sessionKey)

	task, asked, schema, digest, err := e.answererTask(ctx, req, backendName, mdl, tools)
	if err != nil {
		return fail(err, nil), nil
	}
	task.SessionSlot = sessionKey

	// The fork: the node's history under the answerer's own key. Below the
	// first rung there is none, and the message carries the digest instead.
	if req.DegradedReason == "" && !isHuman {
		forker, ok := backend.(delegate.AnswerForker)
		if !ok {
			return fail(fmt.Errorf("backend %q forks no conversation", backendName), nil), digest
		}
		release, err := forker.ForkConversation(ctx, sessionKey, e.forkSource(req))
		if err != nil {
			return fail(err, nil), digest
		}
		defer release()
	}

	var observed answerObserved
	ctx = observed.watch(ctx)
	res, err := e.executeDelegate(ctx, backendName, backend, task)
	spend := observed.spend(res, mdl)
	if err != nil {
		return fail(err, spend), digest
	}
	if res.ParseFallback || res.Output == nil {
		return fail(errors.New("the answer is not a structured object"), spend), digest
	}

	result := AnswerResult{Outcome: AnswerAnswered, Model: mdl, Spend: spend}
	output := res.Output
	for _, key := range answerSpendKeys {
		delete(output, key)
	}
	if req.Mode == ir.InteractionLLMOrHuman {
		if needs, _ := output["needs_human_input"].(bool); needs {
			result.Outcome = AnswerNeedsHuman
		}
		delete(output, "needs_human_input")
	}
	stripInteractionMetadata(output, asked)
	if result.Outcome == AnswerAnswered {
		if err := ValidateOutputWithRegistry(output, schema, e.schemas); err != nil {
			return fail(fmt.Errorf("the answer does not fit the questions: %w", err), spend), digest
		}
	}
	result.Answers = output
	return result, digest
}

// answerObserved accumulates what the calls of one answer reported, which is
// what is billed when the answer's call ends without a result to read it from.
type answerObserved struct {
	usd        float64
	tokens     int
	unreported int
}

// watch chains the observation onto the context's per-call report. Reports
// arrive one at a time: from the loop's own goroutine, or from the sandbox
// channel's reader.
func (o *answerObserved) watch(ctx context.Context) context.Context {
	next, _ := ctx.Value(answerCallReportKey{}).(func(AnswerCall))
	return context.WithValue(ctx, answerCallReportKey{}, func(call AnswerCall) {
		o.usd += call.CostUSD
		o.tokens += call.Tokens
		if call.Unreported {
			o.unreported++
		}
		if next != nil {
			next(call)
		}
	})
}

// spend is the answer's bill in the output keys the engine books from: what
// the result carries, and never less than what the calls reported. Nil when
// nothing was observed.
func (o *answerObserved) spend(res delegate.Result, mdl string) map[string]any {
	tokens := max(res.Tokens, o.tokens)
	usd := max(res.CostUSD, cost.USDFromOutput(res.Output), o.usd)
	unreported := max(res.UnreportedCalls, o.unreported)
	if tokens <= 0 && usd <= 0 && unreported <= 0 {
		return nil
	}
	spend := map[string]any{"_tokens": tokens, "_model": mdl}
	if usd > 0 {
		spend["_cost_usd"] = usd
	}
	cost.SetUnreportedCalls(spend, unreported)
	return spend
}

// answererModelSpec is the model the answerer runs on: the request's, else its
// fallback, else for claw the detected one. claw takes a "provider/model" spec
// within the run's provider allowlist.
func (e *ClawExecutor) answererModelSpec(req AnswerRequest, backendName string) (string, error) {
	mdl := e.resolveRoutingField(req.Model)
	if strings.TrimSpace(mdl) == "" {
		mdl = e.resolveRoutingField(req.FallbackModel)
	}
	if backendName != delegate.BackendClaw {
		return mdl, nil
	}
	nodeID := interactionNodeID(req.Node.NodeID())
	if strings.TrimSpace(mdl) == "" {
		picked, err := e.DetectedClawSpec(nodeID)
		if err != nil {
			return "", err
		}
		mdl = picked
	}
	if _, _, err := ParseModelSpec(mdl); err != nil {
		return "", err
	}
	return allowlistedPick(e.allowedProviders, nodeID, mdl)
}

// answererTools is the answerer's tool set: the reading list whole for a human
// node, which holds no set of its own and executes nothing; else what of the
// list the asking node holds — the tools its served task offered, or, when
// none were recorded, its `tools:` names resolved as the node resolves them.
func (e *ClawExecutor) answererTools(ctx context.Context, req AnswerRequest) []string {
	if _, human := req.Node.(*ir.HumanNode); human {
		return slices.Clone(answererReadTools)
	}
	held := map[string]bool{}
	for _, name := range req.Task.ServedTools {
		held[name] = true
	}
	if len(held) == 0 {
		fields, err := extractBackendFields(req.Node)
		if err != nil {
			return nil
		}
		for _, name := range fields.tools {
			held[e.answererToolName(ctx, name)] = true
		}
	}
	var tools []string
	for _, name := range answererReadTools {
		if held[name] {
			tools = append(tools, name)
		}
	}
	return tools
}

// answererToolName is the registry name of an authored tool spelling; the
// spelling itself when nothing resolves it.
func (e *ClawExecutor) answererToolName(ctx context.Context, name string) string {
	if e.toolRegistry != nil {
		if td, err := e.resolveToolReference(ctx, name); err == nil {
			return td.QualifiedName
		}
	}
	if builtin := toolcatalog.BuiltinAlias(name); builtin != "" {
		return builtin
	}
	return name
}

// answerWithoutReadTools answers a node that holds no reading tool: one
// structured call on the digest request, on the same source of history. It is
// not a rung of the ladder — no degradation is recorded — and the run log says
// why the answerer read no code.
func (e *ClawExecutor) answerWithoutReadTools(ctx context.Context, req AnswerRequest, backendName, mdl string) (AnswerResult, *answerDigest) {
	if e.logger != nil {
		e.logger.Warn("node %q: the answerer at interaction_context: agent runs without tools on backend %s: the node has no reading tools",
			req.Node.NodeID(), backendName)
	}
	req.Model = mdl
	digest := e.newAnswerDigest(ctx, req)
	return e.answerDirect(context.WithValue(ctx, answerDigestKey{}, digest), req), digest
}

// answererTask builds the answerer's task: the node's assembly on the
// answerer's model, then everything the answerer does not take from the node
// removed. It also returns the keys asked for, the schema the answer must fit
// (without the escalation flag) and the digest the message was composed with.
func (e *ClawExecutor) answererTask(ctx context.Context, req AnswerRequest, backendName, mdl string, tools []string) (delegate.Task, map[string]any, *ir.Schema, *answerDigest, error) {
	var none delegate.Task
	nodeID := req.Node.NodeID()
	human, isHuman := req.Node.(*ir.HumanNode)

	// The questions, keyed and rendered as the level none sends them.
	input := make(map[string]any, len(req.Questions))
	for k, v := range req.Questions {
		input[sanitizeSchemaKey(k)] = v
	}
	td := TemplateDataFromContext(ctx)
	var system string
	if p, ok := e.prompts[req.SystemPrompt]; ok {
		system = e.resolveTemplate(p.Body, input, td)
	}

	var schema *ir.Schema
	asked := input
	if isHuman {
		declared, ok := e.schemas[human.OutputSchema]
		if !ok {
			return none, nil, nil, nil, fmt.Errorf("unknown schema %q", human.OutputSchema)
		}
		schema = declared
		asked = make(map[string]any, len(declared.Fields))
		for _, field := range declared.Fields {
			asked[field.Name] = true
		}
	} else {
		schema = &ir.Schema{Name: interactionNodeID(nodeID)}
		keys := make([]string, 0, len(input))
		for k := range input {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			schema.Fields = append(schema.Fields, &ir.SchemaField{Name: k, Type: ir.FieldTypeString})
		}
	}
	wire := schema
	if req.Mode == ir.InteractionLLMOrHuman {
		wire = wrapSchemaWithHumanFlag(schema)
	}
	jsonSchema, err := SchemaToJSON(wire)
	if err != nil {
		return none, nil, nil, nil, fmt.Errorf("schema conversion: %w", err)
	}

	// What the node gives the answerer's task: its tool loop's bound, its
	// compaction and its permission policy. A human node gives none, and the
	// workflow's apply. Codemode is withheld rather than declared "off": the
	// run-level override beats every declaration.
	f := backendFields{
		id:               interactionNodeID(nodeID),
		kind:             "interaction answerer",
		model:            mdl,
		backend:          backendName,
		tools:            tools,
		capabilities:     []string{},
		session:          ir.SessionFresh,
		interaction:      ir.InteractionNone,
		autoMemory:       "off",
		codemodeWithheld: true,
	}
	if !isHuman {
		fields, err := extractBackendFields(req.Node)
		if err != nil {
			return none, nil, nil, nil, err
		}
		f.toolMaxSteps, f.compaction = fields.toolMaxSteps, fields.compaction
		f.permission, f.permAllow, f.permAsk, f.permDeny = fields.permission, fields.permAllow, fields.permAsk, fields.permDeny
	}
	task, err := e.buildTask(ctx, req.Node, f, map[string]any{}, backendName, &nodeBuildSession{promptEmitted: true})
	if err != nil {
		return none, nil, nil, nil, err
	}

	digest := e.answererMessage(req, isHuman)
	user := digest.userMessage(mdl, system, jsonSchema, e.buildUserMessage("", input, td))

	task.NodeID = interactionNodeID(nodeID)
	task.SystemPrompt, task.SystemPromptMode = system, delegate.SystemPromptStandalone
	task.UserPrompt, task.UserContent = user, nil
	task.OutputSchema, task.SchemaFinalPass = jsonSchema, true
	task.Model = mdl
	task.ContextWindow = taskContextWindow(func(name string) string { return envGetenv(ctx, name) }, mdl)

	// The provider route that served the question, while the answerer's model
	// is on that provider.
	hint := ""
	if req.Task.ProviderHint != "" && keepsProviderHint(mdl, e.resolveRoutingField(req.FallbackModel)) {
		hint = req.Task.ProviderHint
	}
	task.ProviderHint = RouteProviderHint(ctx, backendName, hint, mdl)

	// The tools are the reading list and nothing the engine appends to a
	// node's: the definitions of the task are the whole surface.
	task.ToolDefs = slices.DeleteFunc(task.ToolDefs, func(d delegate.ToolDef) bool { return !slices.Contains(tools, d.Name) })
	task.AllowedTools = slices.Clone(tools)
	task.HasTools, task.ToolsDeclared = true, true
	task.Capabilities = nil
	task.MCPServers, task.MCPInheritDisabled = nil, true
	task.AmbientContext = ambient.None
	task.Readonly, task.FullAccess = false, false

	// No channel to a person, and none of the engine's additions to a node's
	// prompt.
	task.InteractionEnabled, task.PostAsyncQuestion, task.InboxDrain = false, nil, nil
	task.ReasoningEffort, task.ReasoningEffortSource, task.Ultracode, task.MaxTokens = "", "", false, 0
	task.SecretsHygiene, task.SecretFiles = false, nil
	task.PresetFragment, task.CursorFragments = "", nil
	task.SkillHints, task.MirroredSkills, task.SkillAllowlist, task.SkillChannelRoot = nil, nil, nil, ""
	task.Images = nil
	task.SessionID, task.ForkSession, task.SessionLedger = "", false, nil
	task.Command, task.ExtraEnv = "", nil

	// The node's policy, under which a call that would ask is refused.
	if task.Permission.Enabled() {
		task.Permission.RefuseAsks()
	}
	if e.hooks.OnLLMPrompt != nil {
		e.hooks.OnLLMPrompt(task.NodeID, system, user)
	}
	return task, asked, schema, digest, nil
}

// answererMessage is what surrounds the questions in the answerer's message: a
// human node's instructions; with the fork, the node's system prompt alone, its
// user prompt being the history's first message; without it, the whole task and
// the history marked unavailable.
func (e *ClawExecutor) answererMessage(req AnswerRequest, isHuman bool) *answerDigest {
	digest := &answerDigest{window: func(string) int { return digestUnknownWindow }}
	switch {
	case isHuman:
		digest.taskBlock = taskBlock(e.taskTag("instructions", req.Task.Instructions))
	case req.DegradedReason == "":
		digest.taskBlock = taskBlock(e.taskTag("system", req.Task.System))
	default:
		digest.taskBlock = taskBlock(e.taskTag("system", req.Task.System), e.taskTag("user", req.Task.User))
		digest.hasHistory = true
	}
	return digest
}
