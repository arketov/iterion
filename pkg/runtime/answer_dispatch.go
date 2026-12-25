package runtime

import (
	"github.com/arketov/iterion/pkg/backend/backendcaps"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

// The answerer's dispatcher: the rung of the degradation ladder one answer runs
// on. It acts at interaction_context agent alone, on every answer, and reads
// the backend capability registry: it compares no backend name, so a backend
// joins the level by its interaction-answerer-agent cell.

// answererDegradation is why the answer to a question served by backend runs
// below level, "" when it runs at it. A backend that does not offer the cell —
// one the registry does not know among them, and a human node, whose question
// no backend served — is lowered to the digest without tools.
func (e *Engine) answererDegradation(level ir.InteractionContext, backend string) string {
	if level != ir.InteractionContextAgent {
		return ""
	}
	offered := e.answererOffered
	if offered == nil {
		offered = offersAnswererAgent
	}
	if offered(backend) {
		return ""
	}
	return store.DegradedBackendUnsupported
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
