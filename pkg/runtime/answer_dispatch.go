package runtime

import (
	"context"

	"github.com/arketov/iterion/pkg/backend/backendcaps"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

// The answerer's dispatcher: the rung of the degradation ladder one answer runs
// on. It acts at interaction_context agent alone, on every answer, and reads
// the backend capability registry: it compares no backend name, so a backend
// joins the level by its interaction-answerer-agent cell.

// answererDegradation is why the answer to req runs below its level, "" when
// it runs at it. In order: a human node has no conversation to fork
// (human_node); a backend that does not offer the cell — one the registry does
// not know among them — is answered by the digest without tools
// (backend_unsupported); a backend that offers it is asked whether it can fork
// this question's conversation (no_transcript). The assessment calls no model.
func (e *Engine) answererDegradation(ctx context.Context, answerer model.Answerer, req model.AnswerRequest) string {
	if req.Level != ir.InteractionContextAgent {
		return ""
	}
	if _, human := req.Node.(*ir.HumanNode); human {
		return store.DegradedHumanNode
	}
	offered := e.answererOffered
	if offered == nil {
		offered = offersAnswererAgent
	}
	if !offered(req.Session.Backend) {
		return store.DegradedBackendUnsupported
	}
	return answerer.AssessFork(ctx, req).Reason
}

func offersAnswererAgent(backend string) bool {
	return backendcaps.Offers(backend, backendcaps.InteractionAnswererAgent)
}

// reportDegraded writes interaction_context_degraded, before the answerer is
// asked. A write failure is logged, not raised: the answer goes on, and its
// record or its pause carries degraded_reason too.
func (e *Engine) reportDegraded(rs *runState, a *answerAttempt, backend, reason string) {
	data := map[string]any{
		"question_key":    a.key,
		"chain_depth":     a.depth,
		"iteration":       a.iteration,
		"context_level":   ir.InteractionContextAgent.String(),
		"degraded_reason": reason,
	}
	if a.iterationPath != "" {
		data["iteration_path"] = a.iterationPath
	}
	if backend != "" {
		data["backend"] = backend
	}
	if err := e.emitBranch(rs.ctx, rs.runID, a.branchID, store.EventInteractionContextDegraded, a.nodeID, data); err != nil && e.logger != nil {
		e.logger.Warn("node %q: %v", a.nodeID, err)
	}
}
