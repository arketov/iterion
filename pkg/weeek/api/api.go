// Package api is the REST of the WEEEK binding: the eleven routes of the family
// /api/teams/{id}/weeek-binding, numbered R1…R12 without R4 (contracts.md,
// "Маршруты"). A handler
// reads the request strictly, checks the right of the caller, calls one
// operation of pkg/weeek/ops, writes the answer or the error in the common
// shape {error, error_code}, and writes the line of the audit.
//
// The handlers live here and not in pkg/server so that the shared code names
// the integration in one place only (the point of connection that mounts
// them). What the shared code owns is handed over as functions in Deps: the
// wrapper of the sign-in, the two checks of the right, the writers of the
// answer and of the error, the audit line and the registrar of the routes,
// which also takes the description of the types of each route for the OpenAPI
// reference as data.
//
// The package starts no listener and receives no webhook: the sync polls, and
// the set of the routes is exactly these eleven (guard О7).
package api

import (
	"net/http"

	"github.com/arketov/iterion/pkg/weeek/ops"
)

// LocalKey is the binding key of the local mode, and the only value of {id}
// the local mode accepts.
const LocalKey = "local"

// Registrar mounts a route. The point of connection implements it over the mux
// of the server and keeps the description of the types for the reference.
type Registrar interface {
	Handle(pattern string, h http.Handler, doc RouteDoc)
}

// Deps are the functions the point of connection hands over.
type Deps struct {
	// Ops are the operations the handlers call.
	Ops *ops.Ops
	// Local is the local mode: no roles (every request has every right), the
	// key is `local`, and any other {id} is `404 unknown_team`.
	Local bool
	// Auth wraps a handler in the sign-in of the server (the session of the
	// studio or a personal access token). It also resolves a short name of a
	// team to its identifier before the handler reads {id}.
	Auth func(http.Handler) http.Handler
	// CanView and CanManage are the two rungs of the cloud: a member of the
	// team and its manager. They are not asked in the local mode.
	CanView   func(r *http.Request, team string) bool
	CanManage func(r *http.Request, team string) bool
	// Actor is the identifier of the operator of the request, for the creator
	// of a token; empty when there is none.
	Actor func(r *http.Request) string
	// WriteJSON writes a successful answer. Status 204 writes no body.
	WriteJSON func(w http.ResponseWriter, r *http.Request, status int, v any)
	// WriteError writes an error in the common shape; a 5xx loses its text
	// there and keeps error_code, retryable and the ids of correlation.
	WriteError func(w http.ResponseWriter, r *http.Request, status int, body map[string]any)
	// Audit writes the line of the audit of the team; nil when there is none
	// (the local mode). The names of the actions are this package's.
	Audit func(r *http.Request, team, action, target, targetID string, meta map[string]any)
}

// API is the handlers of the family.
type API struct{ d Deps }

// New builds the handlers.
func New(d Deps) *API { return &API{d: d} }

// Mount registers the eleven routes. The registrations are literal on purpose: the
// generator of the annex and the tests of the reference read them from this
// source (ОВ-8.1).
func (a *API) Mount(mux Registrar) {
	mux.Handle("GET /api/teams/{id}/weeek-binding", a.member(a.show), docShow)
	mux.Handle("PUT /api/teams/{id}/weeek-binding/token", a.manager(a.putToken), docToken)
	mux.Handle("GET /api/teams/{id}/weeek-binding/projects", a.manager(a.projects), docProjects)
	mux.Handle("GET /api/teams/{id}/weeek-binding/columns", a.manager(a.columns), docColumns)
	mux.Handle("GET /api/teams/{id}/weeek-binding/members", a.manager(a.members), docMembers)
	mux.Handle("GET /api/teams/{id}/weeek-binding/tags", a.manager(a.tags), docTags)
	mux.Handle("POST /api/teams/{id}/weeek-binding", a.manager(a.create), docCreate)
	mux.Handle("PUT /api/teams/{id}/weeek-binding", a.manager(a.update), docUpdate)
	mux.Handle("POST /api/teams/{id}/weeek-binding/enable", a.manager(a.enable), docEnable)
	mux.Handle("POST /api/teams/{id}/weeek-binding/disable", a.manager(a.disable), docDisable)
	mux.Handle("DELETE /api/teams/{id}/weeek-binding", a.manager(a.remove), docRemove)
}

// teamHandler is a handler that already has the key of the binding.
type teamHandler func(w http.ResponseWriter, r *http.Request, key string)

// member is the rung of R1: a member of the team.
func (a *API) member(h teamHandler) http.Handler { return a.guard(false, h) }

// manager is the rung of every other route: a manager of the team.
func (a *API) manager(h teamHandler) http.Handler { return a.guard(true, h) }

// guard puts the sign-in first, then the key of the binding, then the right.
// Locally {id} must be `local` (404 unknown_team otherwise) and nothing is
// asked of the roles; in the cloud a caller who is not a member of the team
// gets `403 not a member` on every route and a member who does not manage it
// `403 admin or owner required` on the routes that change anything.
func (a *API) guard(manage bool, h teamHandler) http.Handler {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("id")
		if a.d.Local {
			if key != LocalKey {
				a.d.WriteError(w, r, http.StatusNotFound, map[string]any{"error": "unknown team", "error_code": "unknown_team"})
				return
			}
			h(w, r, key)
			return
		}
		switch {
		case manage && a.d.CanManage(r, key):
		case !manage && a.d.CanView(r, key):
		case manage && a.d.CanView(r, key):
			a.d.WriteError(w, r, http.StatusForbidden, map[string]any{"error": "admin or owner required"})
			return
		default:
			a.d.WriteError(w, r, http.StatusForbidden, map[string]any{"error": "not a member"})
			return
		}
		h(w, r, key)
	})
	if a.d.Auth == nil {
		return inner
	}
	return a.d.Auth(inner)
}

// audit writes one line when the point of connection gave a writer.
func (a *API) audit(r *http.Request, key, action, target string, meta map[string]any) {
	if a.d.Audit == nil {
		return
	}
	a.d.Audit(r, key, action, target, key, meta)
}

// The audit actions of the family and their targets (contracts.md, "Аудит").
const (
	actionTokenSaved     = "weeek.token.saved"
	actionTokenDeleted   = "weeek.token.deleted"
	actionBindingCreated = "weeek.binding.created"
	actionBindingUpdated = "weeek.binding.updated"
	actionBindingEnabled = "weeek.binding.enabled"
	actionBindingOff     = "weeek.binding.disabled"
	actionBindingDeleted = "weeek.binding.deleted"
	targetToken          = "weeek_token"
	targetBinding        = "weeek_binding"
)
