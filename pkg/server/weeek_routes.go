package server

import (
	"net/http"

	"github.com/arketov/iterion/internal/httpx"
	"github.com/arketov/iterion/pkg/auth"
	"github.com/arketov/iterion/pkg/errtrack"
	"github.com/arketov/iterion/pkg/weeek"
	weekapi "github.com/arketov/iterion/pkg/weeek/api"
)

// registerWeeekRoutes mounts the REST of the WEEEK binding: the one call of
// the shared code that names the integration at the mounting of the routes
// (point of connection 3). Unlike the routes of the binding of a GitHub
// project board, which live inside the cloud block, these mount in both modes:
// the same path and the same bodies, one code. They do not mount without the
// binding store (a local studio whose native board did not open): then every
// path is the 404 of the general code, with no error_code.
//
// The handlers live in pkg/weeek/api. What this function hands over is what
// only the server owns: the sign-in, the two rungs of the right, the writers
// of the answer and of the error, the line of the audit and the registrar,
// which also receives the description of the types of each route as data for
// the OpenAPI reference.
func (s *Server) registerWeeekRoutes() {
	if s == nil || s.cfg.WeeekBindings == nil {
		return
	}
	// The seams are the worker's. A server that lacks one (no native board, no
	// secret store) still mounts the routes: the operations that need the
	// missing seam answer with the error of the catalog.
	boards, secretStore := s.weeekSeams()
	deps := weeek.Deps{
		Bindings: s.cfg.WeeekBindings,
		Boards:   boards,
		Secrets:  secretStore,
		Sealer:   s.sealer,
		Log:      s.logger,
	}
	env := weekapi.Deps{
		// The key of the cloud is the team; without the cloud board there are
		// no teams and the only key is `local`.
		Local:     s.cfg.CloudBoardFor == nil,
		Auth:      s.requireAuth,
		CanView:   s.weeekCanView,
		CanManage: s.weeekCanManage,
		Actor:     s.weeekActor,
		WriteJSON: func(w http.ResponseWriter, r *http.Request, status int, v any) {
			s.reflectAllowedOrigin(w, r)
			if status == http.StatusNoContent {
				w.WriteHeader(status)
				return
			}
			httpx.WriteJSON(w, status, v)
		},
		WriteError: func(w http.ResponseWriter, r *http.Request, status int, body map[string]any) {
			s.reflectAllowedOrigin(w, r)
			httpx.WriteErrorJSON(errtrack.HTTPErrorWriter(w, r, s.logger), status, body)
		},
		// Locally there is no audit store and the line is not written.
		Audit: s.auditTenant,
	}
	if err := weeek.Mount(deps, env, weeekRegistrar{mux: s.mux}); err != nil && s.logger != nil {
		s.logger.Error("server: WEEEK routes not mounted: %v", err)
	}
}

// The two rungs of the cloud are the ones every other route of a team asks: a
// member of the team (any role of the ladder from viewer up) reads the state,
// a manager of the team (admin or owner of it or of its organisation, or a
// super-admin) does the rest. The role config_editor and the synthetic
// principals pass neither (the checks are canViewTeam and canManageTeam).
func (s *Server) weeekCanView(r *http.Request, team string) bool {
	id, _ := auth.FromContext(r.Context())
	return s.canViewTeam(r.Context(), id, team)
}

func (s *Server) weeekCanManage(r *http.Request, team string) bool {
	id, _ := auth.FromContext(r.Context())
	return s.canManageTeam(r.Context(), id, team)
}

// weeekActor is the operator of the request, the creator of a saved token.
func (s *Server) weeekActor(r *http.Request) string {
	id, _ := auth.FromContext(r.Context())
	return id.UserID
}

// weeekRegistrar is the registrar the handlers mount through: it registers the
// route on the recording mux and files the description of its types in the
// registry of the reference, converted to the generator's own form.
type weeekRegistrar struct{ mux *recordingMux }

// Handle implements weekapi.Registrar.
func (g weeekRegistrar) Handle(pattern string, h http.Handler, doc weekapi.RouteDoc) {
	g.mux.Handle(pattern, h)
	op := routeOp{
		request: doc.Request, response: doc.Response, responseStatus: doc.ResponseStatus,
		description: doc.Description, errors: doc.Errors, errorBody: doc.ErrorBody,
	}
	for _, q := range doc.Query {
		op.query = append(op.query, queryParam{name: q.Name, description: q.Description, schemaType: q.Type})
	}
	g.mux.document(pattern, op)
}
