package server

import (
	"net/http"

	"github.com/arketov/iterion/pkg/dispatcher/native"
)

// handleNativeIssueEvents serves GET /api/v1/native/issues/{id}/events — the
// journal events of one card, oldest first (contracts/issue-events-api.md).
// It is mounted on the recorded mux (registerPipelineBoardRoutes), beside the
// dependency graph, so the route is part of the published OpenAPI spec while
// the rest of the /api/v1/native subtree stays outside it. The store comes
// from the same resolver in both modes: the self-hosted board, or the active
// team's board in the cloud (an invisible card answers 404 like a missing
// one — the store of ANOTHER team is never consulted). A read: the route
// takes the viewer rung (boardWriteAuth is inert on GET) and never waits for
// the file store's write lock.
func (s *Server) handleNativeIssueEvents(w http.ResponseWriter, r *http.Request) {
	store, err := s.resolvePipelineBoardStore(r)
	if err != nil {
		s.httpErrorFor(w, r, http.StatusInternalServerError, "issue events: resolve store: %v", err)
		return
	}
	if store == nil {
		s.httpErrorFor(w, r, http.StatusNotFound, "board not available")
		return
	}
	native.ServeIssueEvents(w, r, store)
}
