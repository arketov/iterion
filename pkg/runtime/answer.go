package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/backend/permission"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

// The one path of a question answered without a pause, for both of its
// callers: a question an agent or a judge asked mid-step, and a human node
// with interaction llm or llm_or_human. It gives the question its key, hands
// it to the answerer and writes the answer's trace; the answerer itself is
// behind the model.Answerer seam, and the caller books the spend. A question
// already answered — its answer carried on the checkpoint (answer_carry.go) —
// is not put to the answerer again.

// WithAnswererClock sets the clock an auto-answer's requested_at and
// answered_at are read from; the wall clock otherwise.
func WithAnswererClock(now func() time.Time) EngineOption {
	return func(e *Engine) { e.answererClock = now }
}

func (e *Engine) answererNow() time.Time {
	if e.answererClock != nil {
		return e.answererClock().UTC()
	}
	return time.Now().UTC()
}

// answerAttempt is one question handed to the answerer, with what its trace
// is written from.
type answerAttempt struct {
	nodeID        string
	branchID      string
	iteration     int
	iterationPath string
	depth         int
	key           string
	// questions is the masked copy of what was asked, without the reserved
	// keys.
	questions   map[string]any
	settings    ir.AnswererSettings
	requestedAt time.Time
	answeredAt  time.Time
	result      model.AnswerResult
	// carried is the answer the checkpoint already holds for the question:
	// the answerer is not asked, and result carries no bill.
	carried *store.AutoAnswer
	// recorded reports a live auto-answer record of the question.
	recorded bool
	// instructions is a human node's instructions when they were rendered for
	// the answerer; the pause that follows shows the same text.
	instructions *string
}

// answeredHuman reports whether node is a human node the answerer answers in
// the person's place. A dry run answers every human node in the executor's
// place instead, and no answer of it is journalled.
func (e *Engine) answeredHuman(node ir.Node) (*ir.HumanNode, model.Answerer, bool) {
	human, ok := node.(*ir.HumanNode)
	if !ok || e.simulation.AnswerHumans || (human.Interaction != ir.InteractionLLM && human.Interaction != ir.InteractionLLMOrHuman) {
		return nil, nil, false
	}
	answerer, ok := e.executor.(model.Answerer)
	return human, answerer, ok
}

// visitCoordinates places the running visit of nodeID as node_started does.
func (e *Engine) visitCoordinates(rs *runState, nodeID string) (branchID string, iteration int, iterationPath string) {
	if rs.branchLocal {
		iteration, iterationPath = e.branchNodeIteration(nodeID, rs)
		return rs.correctionScope, iteration, iterationPath
	}
	return "", e.currentLoopIteration(nodeID, rs.loopCounters), e.currentLoopIterationPath(nodeID, rs.loopCounters)
}

// identifyQuestion places a question in its visit and gives it its key.
func (e *Engine) identifyQuestion(rs *runState, node ir.Node, questions map[string]any, depth int) (*answerAttempt, error) {
	a := &answerAttempt{nodeID: node.NodeID(), depth: depth, settings: e.workflow.AnswererSettings(node)}
	a.branchID, a.iteration, a.iterationPath = e.visitCoordinates(rs, a.nodeID)
	a.questions = e.scrubForEvent(withoutReservedKeys(questions))
	key, err := questionKey(rs.runID, a.nodeID, a.iterationPath, a.branchID, depth, a.questions)
	if err != nil {
		return nil, fmt.Errorf("node %q: identify the question: %w", a.nodeID, err)
	}
	a.key = key
	return a, nil
}

// answerQuestion gives the question its key and runs the answerer on it, under
// the node's cost and time ceilings. task and servingModel are the prompts and
// the model the asking step ran with; both empty on a human node, whose
// instructions are rendered here when the answerer reads them.
func (e *Engine) answerQuestion(ctx context.Context, rs *runState, answerer model.Answerer, node ir.Node, questions map[string]any, task model.NodeTask, depth int, session model.AnswerSession, servingModel string) (*answerAttempt, error) {
	a, err := e.identifyQuestion(rs, node, questions, depth)
	if err != nil {
		return nil, err
	}
	if err := e.findAnswer(rs, a); err != nil {
		return nil, err
	}
	if a.carried != nil {
		a.result = model.AnswerResult{Outcome: model.AnswerAnswered, Answers: maps.Clone(a.carried.Answers)}
		return a, nil
	}
	settings := a.settings
	req := model.AnswerRequest{
		RunID:         rs.runID,
		Node:          node,
		BranchID:      a.branchID,
		Iteration:     a.iteration,
		IterationPath: a.iterationPath,
		ChainDepth:    depth,
		Questions:     questions,
		Mode:          nodeInteraction(node),
		Level:         settings.Context,
		Task:          task,
		Session:       session,
	}
	if human, ok := node.(*ir.HumanNode); ok {
		req.Model, req.FallbackModel, req.SystemPrompt = human.Model, human.InteractionModel, human.SystemPrompt
		// Every level but none reads the instructions.
		if settings.Context != ir.InteractionContextNone {
			text := e.humanInstructions(human.ID, questions, rs)
			a.instructions, req.Task.Instructions = &text, text
		}
	} else {
		fields := interactionFields(node)
		req.Model, req.FallbackModel, req.SystemPrompt = fields.InteractionModel, servingModel, fields.InteractionPrompt
	}
	// The ceilings bound the level agent on every rung of its ladder; the
	// other levels have none.
	if settings.Context == ir.InteractionContextAgent {
		req.MaxCostUSD, req.Timeout = settings.MaxCostUSD, settings.Timeout
	}
	req.DegradedReason = e.answererDegradation(ctx, answerer, req)
	if req.DegradedReason != "" {
		e.reportDegraded(rs, a, session.Backend, req.DegradedReason)
	}

	a.requestedAt = e.answererNow()
	a.result = e.answerWithinCeilings(rs.withModelEffect(ctx), answerer, req)
	a.answeredAt = e.answererNow()
	return a, nil
}

// answerHumanNode is a human node's execution through the answerer, in the
// shape the node's execution returns: the answers and the bill in one map,
// the bill alone beside an error. An answer is held on rs until the node's
// caller has booked and validated it (commitAnswer); an attempt that leaves
// the question to a person, until the pause is written (takeHandoff).
func (e *Engine) answerHumanNode(ctx context.Context, rs *runState, answerer model.Answerer, node *ir.HumanNode, input map[string]any) (map[string]any, error) {
	rs.pendingAnswer, rs.pendingHandoff = nil, nil
	a, err := e.answerQuestion(ctx, rs, answerer, node, input, model.NodeTask{}, 0, model.AnswerSession{}, "")
	if err != nil {
		return nil, err
	}
	result := a.result
	if result.Outcome != model.AnswerAnswered {
		// A run being stopped is neither a failure nor a hand-over.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return result.Spend, ctxErr
		}
		escalates := node.Interaction == ir.InteractionLLMOrHuman
		if escalates {
			rs.pendingHandoff = handoffOf(a)
		}
		if result.Outcome != model.AnswerNeedsHuman {
			e.reportAnswerStop(rs, a, escalates)
			return result.Spend, answerStopError(a)
		}
	}
	output := make(map[string]any, len(result.Answers)+len(result.Spend)+1)
	for k, v := range result.Answers {
		output[k] = v
	}
	for k, v := range result.Spend {
		output[k] = v
	}
	if result.Outcome == model.AnswerNeedsHuman {
		output["needs_human_input"] = true
	} else {
		rs.pendingAnswer = a
	}
	return output, nil
}

// answerError is the cause of an answer that is neither given nor handed to a
// person.
func answerError(result model.AnswerResult) error {
	if result.Err != nil {
		return result.Err
	}
	return fmt.Errorf("the answerer ended with outcome %q", result.Outcome)
}

// commitAnswer saves the answer the node just produced and writes its trace,
// when its execution went through the answerer. output is the node's validated
// output, save the carry save of the scope the node ran in. The caller books
// the spend first and continues the node after.
func (e *Engine) commitAnswer(rs *runState, nodeID string, output map[string]any, save carrySave) error {
	a := rs.pendingAnswer
	if a == nil || a.nodeID != nodeID {
		return nil
	}
	rs.pendingAnswer = nil
	return e.journalAutoAnswer(rs, a, withoutReservedKeys(output), save)
}

// replayedAnswer reports whether the pending answer of nodeID came from the
// carry and output bills nothing: the node's execution books nothing again.
func (rs *runState) replayedAnswer(nodeID string, output map[string]any) bool {
	a := rs.pendingAnswer
	return a != nil && a.nodeID == nodeID && a.carried != nil && extractSpend(output).empty()
}

// journalAutoAnswer saves an auto-answer before the node continues, in this
// order: the carry on the checkpoint, the record, then the event and its
// console line. The record and the event are masked, the carry is not. A
// failed write is the node's failure. A carried answer is not saved again, and
// only what it lacks of its trace is written.
func (e *Engine) journalAutoAnswer(rs *runState, a *answerAttempt, answers map[string]any, save carrySave) error {
	notSaved := func(cause error) error { return e.answerNotSaved(a.nodeID, cause) }

	carried := a.carried
	if carried == nil {
		result := a.result
		carried = &store.AutoAnswer{
			QuestionKey:        a.key,
			NodeID:             a.nodeID,
			Answers:            answers,
			RequestedAt:        a.requestedAt,
			AnsweredAt:         a.answeredAt,
			AnswererModel:      result.Model,
			AnswerCostUSD:      result.CostUSD(),
			ContextLevel:       result.Level.String(),
			DegradedReason:     result.DegradedReason,
			HistoryTruncated:   result.HistoryTruncated,
			HistoryUnavailable: result.HistoryUnavailable,
		}
		if err := save(withCarried(rs.autoAnswers, *carried)); err != nil {
			return notSaved(err)
		}
	}

	answers = e.scrubForEvent(carried.Answers)
	interactionID := autoAnswerID(rs.runID, a.nodeID, a.key)
	answeredAt := carried.AnsweredAt
	// A fresh answer replaces whatever record its question left behind.
	if a.carried == nil || !a.recorded {
		if err := e.store.WriteInteraction(rs.ctx, &store.Interaction{
			ID:                 interactionID,
			RunID:              rs.runID,
			NodeID:             a.nodeID,
			Kind:               store.InteractionKindAutoAnswer,
			RequestedAt:        carried.RequestedAt,
			AnsweredAt:         &answeredAt,
			Questions:          a.questions,
			Answers:            answers,
			QuestionKey:        a.key,
			ChainDepth:         a.depth,
			AnsweredBy:         store.AnsweredByLLM,
			AnswererModel:      carried.AnswererModel,
			AnswerCostUSD:      carried.AnswerCostUSD,
			ContextLevel:       carried.ContextLevel,
			DegradedReason:     carried.DegradedReason,
			HistoryTruncated:   carried.HistoryTruncated,
			HistoryUnavailable: carried.HistoryUnavailable,
		}); err != nil {
			return notSaved(err)
		}
	}

	// A question seen before may have its event already: one per question.
	if a.carried != nil || a.recorded {
		exists, err := e.answerEventExists(rs, a)
		if err != nil {
			return notSaved(err)
		}
		if exists {
			return nil
		}
	}
	data := map[string]any{
		"interaction_id":  interactionID,
		"question_key":    a.key,
		"chain_depth":     a.depth,
		"iteration":       a.iteration,
		"questions":       a.questions,
		"answers":         answers,
		"answerer_model":  carried.AnswererModel,
		"answer_cost_usd": carried.AnswerCostUSD,
		"context_level":   carried.ContextLevel,
	}
	if a.iterationPath != "" {
		data["iteration_path"] = a.iterationPath
	}
	if carried.DegradedReason != "" {
		data["degraded_reason"] = carried.DegradedReason
	}
	if carried.HistoryTruncated {
		data["history_truncated"] = true
	}
	if carried.HistoryUnavailable {
		data["history_unavailable"] = true
	}
	if err := e.emitBranch(rs.ctx, rs.runID, a.branchID, store.EventInteractionAutoAnswered, a.nodeID, data); err != nil {
		return notSaved(err)
	}
	return nil
}

// answerNotSaved is the failure of a step that keeps a node's answer.
func (e *Engine) answerNotSaved(nodeID string, cause error) error {
	return &answerNotSavedError{
		message: fmt.Sprintf("node %q interaction answer was not saved: %s", nodeID, e.recordedFailureText(cause.Error())),
		cause:   cause,
	}
}

// answerNotSavedError is the failure of an auto-answer's carry, record or
// event, its text carrying the masked cause.
type answerNotSavedError struct {
	message string
	cause   error
}

func (e *answerNotSavedError) Error() string { return e.message }
func (e *answerNotSavedError) Unwrap() error { return e.cause }

// failAnswerNotSaved ends the run at a node whose answer could not be saved —
// never with a pause: the question has its answer. A write the run's own stop
// broke is that stop.
func (e *Engine) failAnswerNotSaved(ctx context.Context, rs *runState, nodeID string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return e.handleContextDoneWithCheckpoint(rs, nodeID, ctxErr)
	}
	return e.failRunErrWithCheckpoint(rs, nodeID, wrapNodeFailure(nodeID, err.Error(), err))
}

// answerMidStepQuestion is the llm / llm_or_human handling of a question an
// agent or a judge asked mid-step: answer and run the node again, or — when no
// answer came — pause for a person (llm_or_human) or fail the node (llm).
func (e *Engine) answerMidStepQuestion(ctx context.Context, rs *runState, nodeID string, node ir.Node, ni *model.ErrNeedsInteraction, depth int) error {
	answerer, ok := e.executor.(model.Answerer)
	if !ok {
		// An executor that cannot answer leaves the question to a person.
		return e.pauseForBackendInteraction(rs, nodeID, ni)
	}
	a, err := e.answerQuestion(ctx, rs, answerer, node, ni.Questions, ni.Task, depth,
		model.AnswerSession{
			Backend:          ni.Backend,
			SessionID:        ni.SessionID,
			Fingerprint:      ni.SessionFingerprint,
			Conversation:     ni.Conversation,
			PendingToolUseID: ni.PendingToolUseID,
		}, ni.Model)
	if err != nil {
		var notSaved *answerNotSavedError
		if errors.As(err, &notSaved) {
			return e.failAnswerNotSaved(ctx, rs, nodeID, err)
		}
		return e.failRunErrWithCheckpoint(rs, nodeID, wrapNodeFailure(nodeID, err.Error(), err))
	}
	result := a.result
	// This generation ends here on every outcome. Book its independent bill
	// before re-invoking the delegate or persisting a failure checkpoint.
	e.recordUnsettledNodeSpend(rs, nodeID, result.Spend)

	if result.Outcome != model.AnswerAnswered {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return e.handleContextDoneWithCheckpoint(rs, nodeID, ctxErr)
		}
		if result.Outcome == model.AnswerNeedsHuman {
			return e.pauseForHandoff(rs, nodeID, ni, handoffOf(a))
		}
		escalates := nodeInteraction(node) == ir.InteractionLLMOrHuman
		e.reportAnswerStop(rs, a, escalates)
		if escalates {
			return e.pauseForHandoff(rs, nodeID, ni, handoffOf(a))
		}
		cause := answerStopError(a).Error()
		if result.Outcome != model.AnswerLimitExceeded {
			cause = fmt.Sprintf("interaction LLM for node %q failed: %s", nodeID, e.recordedFailureText(cause))
		}
		return e.failRunWithCheckpoint(rs, nodeID, cause)
	}

	// The reserved keys of the question are the engine's: their answers are
	// relayed to the node, not journalled.
	answers := make(map[string]any, len(result.Answers))
	for k, v := range result.Answers {
		answers[k] = v
	}
	for k := range ni.Questions {
		if strings.HasPrefix(k, "_") {
			delete(answers, model.SanitizeAnswerKey(k))
		}
	}
	if err := e.journalAutoAnswer(rs, a, answers, e.saveAnswerCarry(rs, nodeID)); err != nil {
		return e.failAnswerNotSaved(ctx, rs, nodeID, err)
	}
	return e.reInvokeBackend(ctx, rs, nodeID, node, ni, result.Answers, depth+1, nil)
}

// withoutReservedKeys is m without the engine's `_` namespace.
func withoutReservedKeys(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if !strings.HasPrefix(k, "_") {
			out[k] = v
		}
	}
	return out
}

// branchQuestionError refuses the question an agent or a judge asked inside a
// parallel branch: nothing there can answer it or pause on it. It replaces
// the question's own error, so that no question text reaches the failure.
type branchQuestionError struct {
	nodeID   string
	branchID string
	cause    error
}

func (e *branchQuestionError) Error() string {
	return fmt.Sprintf("node %q in branch %s: a question from the agent is not supported inside a parallel branch — move the node to the trunk, before the fan-out or after the join", e.nodeID, e.branchID)
}
func (e *branchQuestionError) Unwrap() error { return e.cause }

// branchQuestion is the refusal of err when err is such a question. A
// tool-permission request and an await_answers escalation are not questions
// of the node and keep their own errors.
func branchQuestion(nodeID, branchID string, err error) (*branchQuestionError, bool) {
	var ni *model.ErrNeedsInteraction
	if !errors.As(err, &ni) {
		return nil, false
	}
	if _, ok := ni.Questions[permission.InteractionMarkerKey]; ok {
		return nil, false
	}
	if _, ok := ni.Questions[delegate.AwaitPendingInteractionsKey]; ok {
		return nil, false
	}
	return &branchQuestionError{nodeID: nodeID, branchID: branchID, cause: err}, true
}
