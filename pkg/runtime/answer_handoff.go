package runtime

import (
	"fmt"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/backend/permission"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

// The path of a question that got no answer: what a ceiling or an answerer
// failure says, and what the pause that hands the question to a person carries.

// answerHandoff is the attempt behind a pause that hands a question to a
// person: the question, what the answerer did, and why it did not answer.
type answerHandoff struct {
	attempt *answerAttempt
	// called is false when a ceiling refused the question before the answerer:
	// the attempt then has no model, level or bill.
	called bool
	// reason is the record's handoff_reason; empty when the answerer itself
	// decided a person is needed.
	reason string
}

// handoffOf is the hand-over of an answer the answerer did not give.
func handoffOf(a *answerAttempt) *answerHandoff {
	h := &answerHandoff{attempt: a, called: true}
	switch a.result.Outcome {
	case model.AnswerNeedsHuman:
	case model.AnswerLimitExceeded:
		h.reason = a.result.HandoffReason
	default:
		h.reason = store.HandoffAnswererFailed
	}
	return h
}

// stamp writes the attempt on the pause's record.
func (h *answerHandoff) stamp(i *store.Interaction) {
	i.QuestionKey, i.ChainDepth = h.attempt.key, h.attempt.depth
	i.AnsweredBy, i.HandoffReason = store.AnsweredByHuman, h.reason
	if !h.called {
		return
	}
	result := h.attempt.result
	i.AnswererModel = result.Model
	i.AnswerCostUSD = result.CostUSD()
	i.ContextLevel = result.Level.String()
	i.DegradedReason = result.DegradedReason
	i.HistoryTruncated = result.HistoryTruncated
	i.HistoryUnavailable = result.HistoryUnavailable
}

// describe adds the escalation mark and the attempt to the data of the pause's
// human_input_requested.
func (h *answerHandoff) describe(data map[string]any) {
	data["escalated_by_answerer"] = true
	data["question_key"] = h.attempt.key
	data["chain_depth"] = h.attempt.depth
	if h.reason != "" {
		data["handoff_reason"] = h.reason
	}
	if !h.called {
		return
	}
	result := h.attempt.result
	if result.Model != "" {
		data["answerer_model"] = result.Model
	}
	data["answer_cost_usd"] = result.CostUSD()
	data["context_level"] = result.Level.String()
	if result.DegradedReason != "" {
		data["degraded_reason"] = result.DegradedReason
	}
	if result.HistoryTruncated {
		data["history_truncated"] = true
	}
	if result.HistoryUnavailable {
		data["history_unavailable"] = true
	}
}

// takeHandoff returns the hand-over the human node being executed left on rs,
// and clears it.
func (rs *runState) takeHandoff(nodeID string) *answerHandoff {
	h := rs.pendingHandoff
	rs.pendingHandoff = nil
	if h == nil || h.attempt.nodeID != nodeID {
		return nil
	}
	return h
}

// The ceilings, as interaction_limit_exceeded names them: by the DSL property.
const (
	limitDepth   = "interaction_max_depth"
	limitCost    = "interaction_max_cost_usd"
	limitTimeout = "interaction_timeout"
)

// reportAnswerStop writes what an answer that failed or passed a ceiling says
// before the question is handed over (escalates) or the node fails:
// interaction_limit_exceeded for a ceiling, a Warn with the masked cause for an
// answerer failure.
func (e *Engine) reportAnswerStop(rs *runState, a *answerAttempt, escalates bool) {
	result := a.result
	if result.Outcome != model.AnswerLimitExceeded {
		if e.logger != nil {
			e.logger.Warn("node %q: the answerer failed: %s", a.nodeID, e.recordedFailureText(answerError(result).Error()))
		}
		return
	}
	limit, value := limitCost, any(a.settings.MaxCostUSD)
	if result.HandoffReason == store.HandoffLimitTimeout {
		limit, value = limitTimeout, a.settings.Timeout.Seconds()
	}
	data := limitEventData(a, limit, value, escalates)
	if result.Model != "" {
		data["answerer_model"] = result.Model
	}
	data["answer_cost_usd"] = result.CostUSD()
	data["context_level"] = result.Level.String()
	e.emitLimitExceeded(rs, a, data)
}

func limitEventData(a *answerAttempt, limit string, value any, escalates bool) map[string]any {
	outcome := "node_failed"
	if escalates {
		outcome = "escalated"
	}
	data := map[string]any{
		"question_key": a.key,
		"chain_depth":  a.depth,
		"iteration":    a.iteration,
		"limit":        limit,
		"limit_value":  value,
		"outcome":      outcome,
	}
	if a.iterationPath != "" {
		data["iteration_path"] = a.iterationPath
	}
	return data
}

// emitLimitExceeded writes the ceiling's event. A write failure is logged, not
// raised: the pause or the node's failure that follows names the ceiling too.
func (e *Engine) emitLimitExceeded(rs *runState, a *answerAttempt, data map[string]any) {
	if err := e.emitBranch(rs.ctx, rs.runID, a.branchID, store.EventInteractionLimitExceeded, a.nodeID, data); err != nil && e.logger != nil {
		e.logger.Warn("node %q: %v", a.nodeID, err)
	}
}

// answerStopError is the cause of an answer that was not given: a ceiling's own
// text, naming the property that lifts it, else the answerer's error.
func answerStopError(a *answerAttempt) error {
	if a.result.Outcome != model.AnswerLimitExceeded {
		return answerError(a.result)
	}
	if a.result.HandoffReason == store.HandoffLimitTimeout {
		return fmt.Errorf("node %q interaction answer exceeded interaction_timeout (%s) — raise interaction_timeout or set it to \"0s\" to remove the ceiling",
			a.nodeID, a.settings.Timeout)
	}
	return fmt.Errorf("node %q interaction answer exceeded interaction_max_cost_usd ($%.4f > $%.4f) — raise interaction_max_cost_usd or set it to 0 to remove the ceiling",
		a.nodeID, a.result.CostUSD(), a.settings.MaxCostUSD)
}

// refuseBeyondDepth ends a question deeper in its visit's chain than
// interaction_max_depth, before the answerer: llm_or_human hands it to a
// person, every other mode fails the node.
func (e *Engine) refuseBeyondDepth(rs *runState, node ir.Node, ni *model.ErrNeedsInteraction, depth, ceiling int) error {
	nodeID := node.NodeID()
	mode := nodeInteraction(node)
	// A permission request and an await_answers escalation are not the node's
	// question: they are neither marked nor reported as an escalation.
	_, isPermission := ni.Questions[permission.InteractionMarkerKey]
	_, isAwait := ni.Questions[delegate.AwaitPendingInteractionsKey]
	plain := !isPermission && !isAwait
	cause := fmt.Sprintf("node %q exceeded interaction recursion depth (%d > %d) — raise interaction_max_depth or set it to 0 to remove the ceiling",
		nodeID, depth, ceiling)

	escalates := mode == ir.InteractionLLMOrHuman
	if escalates && !plain {
		return e.pauseForBackendInteraction(rs, nodeID, ni)
	}
	if !plain || (mode != ir.InteractionLLM && mode != ir.InteractionLLMOrHuman) {
		return e.failRunWithCheckpoint(rs, nodeID, cause)
	}
	a, err := e.identifyQuestion(rs, node, ni.Questions, depth)
	if err != nil {
		return e.failRunErrWithCheckpoint(rs, nodeID, wrapNodeFailure(nodeID, err.Error(), err))
	}
	e.emitLimitExceeded(rs, a, limitEventData(a, limitDepth, ceiling, escalates))
	if escalates {
		return e.pauseForHandoff(rs, nodeID, ni, &answerHandoff{attempt: a, reason: store.HandoffLimitDepth})
	}
	return e.failRunWithCheckpoint(rs, nodeID, cause)
}
