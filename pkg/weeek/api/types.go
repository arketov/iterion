package api

import (
	"net/http"

	"github.com/arketov/iterion/pkg/weeek/ops"
)

// RouteDoc is the description of the types of one route for the OpenAPI
// reference, handed to the registrar as data: the request, the answer, the
// query parameters and the errors with their statuses. The shared code adds it
// to its own registry without ever naming the types.
type RouteDoc struct {
	// Request is a zero value of the request body type; nil: no body.
	Request any
	// Response is a zero value of the answer type; nil with a ResponseStatus
	// is a success with no body.
	Response       any
	ResponseStatus int
	Description    string
	// Errors maps a status to what it means here (the error codes).
	Errors map[int]string
	// ErrorBody is a zero value of the body of an error answer.
	ErrorBody any
	// Query lists the query parameters the route reads.
	Query []QueryParam
}

// QueryParam is one query parameter of a route.
type QueryParam struct {
	Name        string
	Description string
	// Type is the OpenAPI primitive ("integer", "string").
	Type string
}

// WeeekTokenRequest is the body of R2: the one place a token is accepted.
type WeeekTokenRequest struct {
	// Token is the WEEEK API token. It is checked against WEEEK, stored sealed
	// and never shown again: the API only says that one is set.
	Token string `json:"token" openapi:"required"`
}

// WeeekSettings is the body of R6 and R7: the whole settings of the binding.
// R7 replaces them, it does not merge: a missing field takes its default. The
// names of the project, the board and the columns are not sent: the server
// writes them from the reads it makes while it checks.
type WeeekSettings struct {
	// ProjectID and BoardID are WEEEK identifiers, integers from 1 to
	// 9007199254740991.
	ProjectID *int64 `json:"project_id" openapi:"required"`
	BoardID   *int64 `json:"board_id" openapi:"required"`
	// Mapping is the map "native state ↔ WEEEK column"; absent or null is an
	// empty map.
	Mapping []WeeekMapRowInput `json:"mapping,omitempty"`
	// EntryState is the native state of a card created from a task; absent,
	// null or empty is `inbox`.
	EntryState string `json:"entry_state,omitempty"`
	// IntervalSeconds is the polling interval, 60 or more; absent or null is
	// 120. An explicit 0 is refused as interval_too_short.
	IntervalSeconds *int `json:"interval_seconds,omitempty"`
}

// WeeekMapRowInput is a row of the map in a request.
type WeeekMapRowInput struct {
	State    string `json:"state"`
	ColumnID int64  `json:"column_id"`
}

// WeeekProjects is the answer of R3.
type WeeekProjects struct {
	Projects []WeeekProject `json:"projects"`
}

// WeeekProject is a project of the token.
type WeeekProject struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// WeeekBoards is the answer of R4.
type WeeekBoards struct {
	Boards []WeeekBoard `json:"boards"`
}

// WeeekBoard is a board of a project.
type WeeekBoard struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	ProjectID int64  `json:"project_id"`
	IsPrivate bool   `json:"is_private"`
}

// WeeekColumns is the answer of R5.
type WeeekColumns struct {
	Columns []WeeekColumn `json:"columns"`
}

// WeeekColumn is a column of a board.
type WeeekColumn struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	BoardID int64  `json:"board_id"`
}

// WeeekViolation is one broken rule of the settings.
type WeeekViolation struct {
	Code    string `json:"code"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// WeeekErrorBody is the body of an error answer: the common shape with the
// stable error_code. A 5xx carries `internal server error` as the text and the
// retryable flag; validation_failed carries the violations.
type WeeekErrorBody struct {
	Error      string           `json:"error"`
	ErrorCode  string           `json:"error_code,omitempty"`
	Retryable  *bool            `json:"retryable,omitempty"`
	Violations []WeeekViolation `json:"violations,omitempty"`
}

// Errors common to the routes whose answer comes from the store of the
// bindings.
var storeErrors = map[int]string{
	503: "store_unavailable, binding_file_busy, binding_file_unreadable",
}

func merge(parts ...map[int]string) map[int]string {
	out := map[int]string{}
	for _, p := range parts {
		for k, v := range p {
			if old, ok := out[k]; ok {
				out[k] = old + "; " + v
			} else {
				out[k] = v
			}
		}
	}
	return out
}

var weeekReadErrors = map[int]string{
	409: "token_not_set",
	422: "token_rejected, weeek_forbidden, token_unreadable, api_address_mismatch",
	429: "weeek_rate_limited; Retry-After carries the hint of WEEEK when it named one",
	502: "weeek_unavailable, weeek_bad_response",
	503: "secrets_unavailable",
}

var rungMember = map[int]string{403: "not a member (no error_code)", 404: "unknown_team (local mode); no error_code: the route is not on this server"}
var rungManager = map[int]string{403: "not a member, admin or owner required (no error_code)", 404: "unknown_team (local mode); no error_code: the route is not on this server or the team does not exist"}

var (
	docShow = RouteDoc{
		Response:    ops.WeeekState{},
		Description: "The state document of the binding: whether a token is saved, the settings, the health, the last pass and error, the degradation. No binding is `binding: null` with a 200. Member of the team.",
		Errors:      merge(rungMember, storeErrors),
		ErrorBody:   WeeekErrorBody{},
	}
	docToken = RouteDoc{
		Request:     WeeekTokenRequest{},
		Response:    ops.WeeekState{},
		Description: "Check the token against WEEEK (the workspace is read with it), save it sealed, then lift the suspension \"token\" of the binding. Nothing is written when the check fails. The token is accepted by this route only and is never returned. Manager of the team.",
		Errors: merge(rungManager, storeErrors, map[int]string{
			400: "invalid_request, token_shape_invalid",
			422: "token_rejected, weeek_forbidden",
			429: "weeek_rate_limited",
			502: "weeek_unavailable, weeek_bad_response",
			503: "secrets_unavailable",
		}),
		ErrorBody: WeeekErrorBody{},
	}
	docProjects = RouteDoc{
		Response:    WeeekProjects{},
		Description: "The projects of the saved token, read from WEEEK on every call. Manager of the team.",
		Errors:      merge(rungManager, weeekReadErrors, map[int]string{404: "weeek_not_found"}),
		ErrorBody:   WeeekErrorBody{},
	}
	docBoards = RouteDoc{
		Response:    WeeekBoards{},
		Description: "The boards of a project, read from WEEEK on every call with the saved token. Manager of the team.",
		Query:       []QueryParam{{Name: "project_id", Description: "The WEEEK project, an integer from 1 to 9007199254740991. Required.", Type: "integer"}},
		Errors:      merge(rungManager, weeekReadErrors, map[int]string{400: "invalid_request", 404: "weeek_not_found"}),
		ErrorBody:   WeeekErrorBody{},
	}
	docColumns = RouteDoc{
		Response:    WeeekColumns{},
		Description: "The columns of a board, read from WEEEK on every call with the saved token. Manager of the team.",
		Query:       []QueryParam{{Name: "board_id", Description: "The WEEEK board, an integer from 1 to 9007199254740991. Required.", Type: "integer"}},
		Errors:      merge(rungManager, weeekReadErrors, map[int]string{400: "invalid_request", 404: "weeek_not_found"}),
		ErrorBody:   WeeekErrorBody{},
	}
	docCreate = RouteDoc{
		Request:        WeeekSettings{},
		Response:       ops.WeeekState{},
		ResponseStatus: http.StatusCreated,
		Description:    "Create the binding, disabled. The settings are checked in two layers (the record on its own, then WEEEK and the native board for the part that is new); every violation comes back in one list. A second binding for the team is binding_exists. Manager of the team.",
		Errors: merge(rungManager, storeErrors, weeekReadErrors, map[int]string{
			400: "invalid_request, validation_failed (violations)",
			404: "weeek_not_found",
			409: "binding_exists, token_not_set",
			503: "native_board_unavailable",
		}),
		ErrorBody: WeeekErrorBody{},
	}
	docUpdate = RouteDoc{
		Request:     WeeekSettings{},
		Response:    ops.WeeekState{},
		Description: "Replace the settings whole (a missing field takes its default). The enabled flag, the suspension and the results stay, except that a change of the project or the board ends the history of the old board. The last of two concurrent replacements wins. Manager of the team.",
		Errors: merge(rungManager, storeErrors, weeekReadErrors, map[int]string{
			400: "invalid_request, validation_failed (violations)",
			404: "binding_not_found, weeek_not_found",
			503: "native_board_unavailable",
		}),
		ErrorBody: WeeekErrorBody{},
	}
	docEnable = RouteDoc{
		Response:    ops.WeeekState{},
		Description: "Enable the binding, and resume it from any suspension. Enabling an enabled binding changes nothing. WEEEK is not asked anything. Manager of the team.",
		Errors:      merge(rungManager, storeErrors, map[int]string{404: "binding_not_found"}),
		ErrorBody:   WeeekErrorBody{},
	}
	docDisable = RouteDoc{
		Response:    ops.WeeekState{},
		Description: "Disable the binding. The result, the last error and the degradation stay as history; a pass that is running reaches its end. Disabling a disabled binding changes nothing. Manager of the team.",
		Errors:      merge(rungManager, storeErrors, map[int]string{404: "binding_not_found"}),
		ErrorBody:   WeeekErrorBody{},
	}
	docRemove = RouteDoc{
		ResponseStatus: http.StatusNoContent,
		Description:    "Delete the token, then the binding. It applies when only one of them exists or neither does, and repeating it is harmless: 204 whenever neither is left. Cards and links stay. Manager of the team.",
		Errors:         merge(rungManager, storeErrors, map[int]string{503: "secrets_unavailable"}),
		ErrorBody:      WeeekErrorBody{},
	}
)
