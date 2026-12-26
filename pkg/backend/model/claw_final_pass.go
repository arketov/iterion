package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/arketov/iterion/pkg/claw/pkg/api"

	"github.com/arketov/iterion/pkg/backend/delegate"
)

// The strategy of a [delegate.Task.SchemaFinalPass] task: the tool loop runs
// without the output schema, then one forced schema call over the whole loop
// conversation, with no tools, produces the result. It differs from the
// node's tools-and-schema strategy in what it leaves out: no tool-use nudge,
// no reading of the loop's text as the answer, no re-request at a lower
// effort and no parse fallback — an answer that does not fit the schema is a
// failure. The step limit running out is not one: the final pass answers from
// what the loop read.

// finalPassReminder closes the loop conversation before the schema call.
func finalPassReminder() api.Message {
	return api.Message{
		Role: "user",
		Content: []api.ContentBlock{{
			Type: "text",
			Text: systemReminder("You cannot run any more tools. Give your answer now, " +
				"from what you have actually read, as the structured result."),
		}},
	}
}

func (b *ClawBackend) generateLoopThenSchemaRetry(ctx context.Context, client api.APIClient, task delegate.Task, opts GenerationOptions) (delegate.Result, error) {
	return b.retryLoop(ctx, task.NodeID, func() (delegate.Result, error) {
		return b.generateLoopThenSchema(ctx, client, task, opts)
	})
}

func (b *ClawBackend) generateLoopThenSchema(ctx context.Context, client api.APIClient, task delegate.Task, opts GenerationOptions) (delegate.Result, error) {
	opts = toolLoopMessages(ctx, task, opts)
	result, ran, err := runToolLoop(ctx, client, opts, nil)
	snapshot := result
	defer func() { captureSessionMessages(ctx, taskSessionKey(task), snapshot) }()
	if err != nil {
		return meteredFailure(ctx, task, partialUsage(result)), fmt.Errorf("claw backend: tool loop: %w", err)
	}
	if !ran {
		// A retried call whose conversation already holds every tool turn
		// of the limit: the final pass answers from it.
		result = &TextResult{Messages: opts.Messages}
	}

	conversation := append([]api.Message(nil), result.Messages...)
	// The loop's result leaves out the text of its final turn; the schema
	// call reads the whole conversation.
	if final := lastStep(result); final.FinishReason != FinishToolCalls && len(final.ToolCalls) == 0 {
		conversation = terminalConversation(conversation, result.Text)
	}

	finalOpts := opts
	// The harness's own request, not a prompt somebody wrote.
	finalOpts.SkipUserPromptSubmit = true
	finalOpts.Messages = append(conversation, finalPassReminder())
	finalOpts.Tools = nil
	finalOpts.MaxSteps = 1
	finalOpts.ExplicitSchema = task.OutputSchema
	finalOpts.AnswerFromReasoning = true
	finalOpts.SingleStructuredTurn = true
	if b.hooks.OnLLMRequest != nil {
		b.hooks.OnLLMRequest(task.NodeID, LLMRequestInfo{
			Model:        task.Model,
			WireModel:    wireModelIfDistinct(task.Model),
			MessageCount: len(finalOpts.Messages),
			Timestamp:    time.Now(),
		})
	}
	obj, objErr := GenerateObjectDirect[map[string]any](ctx, client, finalOpts)

	billed := partialUsage(result)
	if obj != nil {
		accumulateUsage(&billed, obj.TotalUsage)
	}
	if objErr == nil && (obj == nil || obj.Object == nil) {
		objErr = errors.New("no structured object returned")
	}
	if objErr != nil {
		return meteredFailure(ctx, task, billed), fmt.Errorf("claw backend: final structured pass: %w", objErr)
	}
	snapshot = &TextResult{Messages: obj.Messages}
	tokens := annotateUsage(ctx, obj.Object, task.Model, billed)
	return delegate.Result{
		CostUSD:            estimateUsageCost(ctx, task.Model, billed),
		UnreportedCalls:    billed.UnreportedCalls,
		EffectiveModel:     task.Model,
		Output:             obj.Object,
		Tokens:             tokens,
		BackendName:        delegate.BackendClaw,
		FormattingPassUsed: true,
		ThinkingTokens:     billed.ReasoningTokens,
		ThinkingMs:         billed.ThinkingMs,
	}, nil
}

// taskHooks are the hooks one task's generation reports through. An agent
// answerer's task (SchemaFinalPass) records no turn checkpoint — its
// conversation is temporary and reaches no disk — and reports the cost of
// each call to the answer's ceilings, when the context carries that report.
func (b *ClawBackend) taskHooks(ctx context.Context, task delegate.Task) EventHooks {
	h := b.hooks
	if !task.SchemaFinalPass {
		return h
	}
	h.OnLLMTurnCapture = nil
	report, ok := ctx.Value(answerCallReportKey{}).(func(AnswerCall))
	if !ok {
		return h
	}
	next := h.OnLLMStepFinish
	h.OnLLMStepFinish = func(nodeID string, step LLMStepInfo) {
		if next != nil {
			next(nodeID, step)
		}
		report(AnswerCall{
			CostUSD: estimateUsageCost(ctx, task.Model, Usage{
				InputTokens:      step.InputTokens,
				OutputTokens:     step.OutputTokens,
				CacheReadTokens:  step.CacheReadTokens,
				CacheWriteTokens: step.CacheWriteTokens,
			}),
			Tokens:     step.InputTokens + step.OutputTokens,
			Unreported: step.UsageUnreported,
		})
	}
	return h
}
