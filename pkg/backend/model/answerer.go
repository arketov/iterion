package model

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/arketov/iterion/pkg/backend/cost"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

// The answerer seam (ADR-195): what answers a question of an llm /
// llm_or_human interaction in a person's place. The engine knows this
// contract, not the context levels behind it nor the backends.

// Answerer is the optional capability of an executor that answers a question
// without a pause. An executor without it leaves the question to a person.
//
// An implementation keeps no mutable state per node or per run: parallel
// branches call it concurrently. Cancelling ctx interrupts the call, which
// returns promptly with the spend made so far; a cancellation is the caller's
// to recognise on ctx, never an answerer failure.
type Answerer interface {
	// AssessFork reports, without a model call and without spend, whether the
	// asking node's conversation can be forked for this question. It changes
	// nothing and answers the same for the same question.
	AssessFork(ctx context.Context, req AnswerRequest) ForkAssessment
	// Answer runs the answerer. The result carries the spend on every
	// outcome.
	Answer(ctx context.Context, req AnswerRequest) AnswerResult
}

var _ Answerer = (*ClawExecutor)(nil)

// AnswerRequest is one question handed to the answerer. The working copy and
// the sandbox it runs in are the executor's own.
type AnswerRequest struct {
	RunID string
	// Node is the asking node: an agent or a judge stopped mid-step, or the
	// human node answered in the person's place. A human node's answer takes
	// its declared output schema; a mid-step question takes one string per
	// question.
	Node          ir.Node
	BranchID      string
	Iteration     int
	IterationPath string
	// ChainDepth counts the auto-answers before this one in the chain, from
	// 0; a human node's is always 0.
	ChainDepth int
	// Questions is the question map as the engine received it; a human node's
	// is the node's input.
	Questions map[string]any
	// Mode is llm or llm_or_human; only the second admits AnswerNeedsHuman.
	Mode ir.InteractionMode
	// Level is the effective interaction_context of the node, and
	// DegradedReason why the rung the answerer runs on is below it.
	Level          ir.InteractionContext
	DegradedReason string
	// Model is the answerer's model as written, FallbackModel the one that
	// applies when Model resolves to nothing: the node's own model for an
	// agent or a judge, interaction_model for a human node.
	Model         string
	FallbackModel string
	// SystemPrompt names the answerer's prompt: interaction_prompt mid-step,
	// system on a human node.
	SystemPrompt string
	// Task is the asking node's task, rendered by whoever ran the node.
	Task NodeTask
	// Session is the asking node's conversation; zero on a human node.
	Session AnswerSession
	// MaxCostUSD and Timeout are the ceilings of this one answer; 0 is none.
	MaxCostUSD float64
	Timeout    time.Duration
	// OnCall, when set, is told the cost of each model call as it returns.
	OnCall func(AnswerCall)
}

// RunsDigest reports that the request is answered by the call of the level
// digest: at that level, and below agent on a backend that does not serve it.
func (r AnswerRequest) RunsDigest() bool {
	return r.Level == ir.InteractionContextDigest || r.DegradedReason == store.DegradedBackendUnsupported
}

// AnswerSession refers to the conversation the question was asked from.
type AnswerSession struct {
	Backend          string
	SessionID        string
	Fingerprint      string
	Conversation     json.RawMessage
	PendingToolUseID string
}

// AnswerCall is the cost of one model call of an answer.
type AnswerCall struct {
	CostUSD float64
	// Unreported marks a call whose usage the provider did not report in
	// full: CostUSD is then a lower bound.
	Unreported bool
	// Tokens is the input and output tokens the call reported.
	Tokens int
	// AfterReturn marks what became known only once the answer's call had
	// ended (a stream that died, say): part of the bill, too late to stop.
	AfterReturn bool
}

// AnswerOutcome is how an answer ended.
type AnswerOutcome string

const (
	AnswerAnswered      AnswerOutcome = "answered"
	AnswerNeedsHuman    AnswerOutcome = "needs_human"
	AnswerFailed        AnswerOutcome = "failed"
	AnswerLimitExceeded AnswerOutcome = "limit_exceeded"
)

// AnswerResult is what the answerer returns.
type AnswerResult struct {
	Outcome AnswerOutcome
	// Answers is set on AnswerAnswered and AnswerNeedsHuman.
	Answers map[string]any
	// Spend is the bill, in the output keys the engine books from (_tokens,
	// _cost_usd, …); nil when nothing was observed. Set on every outcome.
	Spend map[string]any
	// Model is the model the answerer ran on.
	Model string
	// The context marks, in the vocabulary of the journal record.
	Level              ir.InteractionContext
	DegradedReason     string
	HistoryTruncated   bool
	HistoryUnavailable bool
	// HandoffReason is the record's code for a failed or ceiling-bound answer.
	HandoffReason string
	// Err is the cause of a failure.
	Err error
}

// CostUSD is the cost of the answer.
func (r AnswerResult) CostUSD() float64 { return cost.USDFromOutput(r.Spend) }

// ForkAssessment is AssessFork's verdict: an empty Reason means the fork is
// possible, else the degradation code that forbids it.
type ForkAssessment struct {
	Reason string
}

// Answer runs the strategy of the request's level.
func (e *ClawExecutor) Answer(ctx context.Context, req AnswerRequest) AnswerResult {
	var reportedUSD float64
	var reportedUnreported int
	if req.OnCall != nil {
		ctx = context.WithValue(ctx, answerCallReportKey{}, func(call AnswerCall) {
			reportedUSD += call.CostUSD
			if call.Unreported {
				reportedUnreported++
			}
			req.OnCall(call)
		})
	}
	// The level agent has a strategy of its own on a backend that offers it;
	// every other rung is the direct call, which the digest adds the node's
	// task and history to.
	var (
		digest *answerDigest
		result AnswerResult
	)
	if req.Level == ir.InteractionContextAgent && req.DegradedReason != store.DegradedBackendUnsupported {
		result, digest = e.answerAgent(ctx, req)
	} else {
		if req.RunsDigest() {
			digest = e.newAnswerDigest(ctx, req)
			ctx = context.WithValue(ctx, answerDigestKey{}, digest)
		}
		result = e.answerDirect(ctx, req)
	}
	result.Level, result.DegradedReason = req.Level, req.DegradedReason
	if digest != nil {
		result.HistoryTruncated, result.HistoryUnavailable = digest.truncated, digest.unavailable
	}
	if result.Outcome == AnswerFailed {
		result.HandoffReason = store.HandoffAnswererFailed
	}
	// A call that ended without a step report (a stream that died, say) is
	// still a call with a cost.
	if req.OnCall != nil {
		rest := result.CostUSD() - reportedUSD
		unreported := cost.UnreportedCalls(result.Spend) > reportedUnreported
		if rest > 1e-12 || unreported {
			req.OnCall(AnswerCall{CostUSD: max(0, rest), Unreported: unreported, AfterReturn: true})
		}
	}
	return result
}

// answerDirect is one structured call to the answerer's model with the
// questions and the system prompt, without tools: the level none as it stands,
// the level digest with the message ctx's digest composes.
func (e *ClawExecutor) answerDirect(ctx context.Context, req AnswerRequest) AnswerResult {
	mdl := req.Model
	if strings.TrimSpace(e.resolveRoutingField(mdl)) == "" {
		mdl = req.FallbackModel
	}
	if human, ok := req.Node.(*ir.HumanNode); ok {
		return e.answerHumanNode(ctx, req, human, mdl)
	}

	answers, spend, needsHuman, err := e.ExecuteHumanLLMForInteraction(ctx, req.Node.NodeID(),
		&ErrNeedsInteraction{NodeID: req.Node.NodeID(), Questions: req.Questions},
		ir.InteractionFields{Interaction: req.Mode, InteractionPrompt: req.SystemPrompt, InteractionModel: mdl})
	result := AnswerResult{Outcome: AnswerAnswered, Answers: answers, Spend: spend, Model: e.resolveRoutingField(mdl)}
	switch {
	case err != nil:
		result.Outcome, result.Err = AnswerFailed, err
	case needsHuman && req.Mode == ir.InteractionLLMOrHuman:
		result.Outcome = AnswerNeedsHuman
	}
	return result
}

// answerSpendKeys are the output keys a human node's generation bills under.
var answerSpendKeys = []string{"_tokens", "_model", "_cost_usd", cost.UnreportedCallsKey}

// answerHumanNode answers a human node through Execute, as the node runs
// when no seam stands in front of it, and splits the bill from the answers.
func (e *ClawExecutor) answerHumanNode(ctx context.Context, req AnswerRequest, human *ir.HumanNode, mdl string) AnswerResult {
	node := *human
	node.Model = mdl
	result := AnswerResult{Outcome: AnswerAnswered, Model: e.resolveRoutingField(mdl)}

	output, err := e.Execute(ctx, &node, req.Questions)
	if err != nil {
		// The map beside a human node's error is its bill alone.
		result.Outcome, result.Spend, result.Err = AnswerFailed, output, err
		return result
	}
	for _, key := range answerSpendKeys {
		v, ok := output[key]
		if !ok {
			continue
		}
		if result.Spend == nil {
			result.Spend = map[string]any{}
		}
		result.Spend[key] = v
		delete(output, key)
	}
	// The wrapper field llm_or_human adds to the node's schema.
	if req.Mode == ir.InteractionLLMOrHuman {
		if needs, _ := output["needs_human_input"].(bool); needs {
			result.Outcome = AnswerNeedsHuman
		}
		delete(output, "needs_human_input")
	}
	result.Answers = output
	return result
}

// answerCallReportKey carries the per-call cost report to the generation.
type answerCallReportKey struct{}

// reportAnswerCalls chains the answer's per-call report, when the context
// carries one, onto the generation's step hook.
func reportAnswerCalls(ctx context.Context, modelSpec string, opts *GenerationOptions) {
	report, ok := ctx.Value(answerCallReportKey{}).(func(AnswerCall))
	if !ok {
		return
	}
	next := opts.OnStepFinish
	opts.OnStepFinish = func(step StepResult) {
		if next != nil {
			next(step)
		}
		report(AnswerCall{
			CostUSD:    estimateUsageCost(ctx, modelSpec, step.Usage),
			Unreported: step.Usage.UnreportedCalls > 0,
		})
	}
}

// SanitizeAnswerKey is the key under which the answer to a question comes
// back: the question key, restricted to what a schema property name admits.
func SanitizeAnswerKey(key string) string { return sanitizeSchemaKey(key) }
