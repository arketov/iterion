package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/ops"
	"github.com/arketov/iterion/pkg/weeek/token"
)

// problem is one row of the catalog of errors (contracts.md, "Каталог
// ошибок"): the status, the stable code, the text a 4xx carries, whether a
// retry helps (a 5xx tells it), the hint of WEEEK for a 429 and the violations
// of validation_failed.
type problem struct {
	status     int
	code       string
	text       string
	retryable  bool
	retryAfter int
	violations []binding.Violation
	// detail is the text of the failure for the log of a 5xx: the answer never
	// carries it.
	detail string
}

// The texts of the catalog.
const (
	textBindingNotFound = "no WEEEK binding for this team"
	textBindingExists   = "this team already has a WEEEK binding; change it instead of creating another one"
	textTokenNotSet     = "no WEEEK token is saved for this team; save one first"
	textTokenRejected   = "WEEEK did not accept the token"
	textForbidden       = "the token has no access to this in WEEEK"
	textUnreadable      = "the saved WEEEK token cannot be opened; save it again"
	textMismatch        = "the WEEEK API address differs from the one the token was saved for; save the token again"
	textRateLimited     = "WEEEK rate limit reached; retry later"
	textNotFound        = "WEEEK has not found what was asked for"
)

// invalid is the 400 of a request that could not be read.
func invalid(reason string) problem {
	return problem{status: http.StatusBadRequest, code: "invalid_request", text: "invalid request: " + reason}
}

// classify maps an error of an operation to the catalog. tokenRoute is true for
// R2, whose catalog has no weeek_not_found: a 404 of WEEEK on the check of a
// token is an answer not by the contract there.
func classify(err error, tokenRoute bool) problem {
	var ve *binding.ValidationError
	if errors.As(err, &ve) {
		return problem{
			status: http.StatusBadRequest, code: "validation_failed", violations: ve.Violations,
			text: fmt.Sprintf("the settings are invalid: %d violation%s", len(ve.Violations), plural(len(ve.Violations))),
		}
	}
	switch {
	case errors.Is(err, binding.ErrNotFound):
		return problem{status: http.StatusNotFound, code: "binding_not_found", text: textBindingNotFound}
	case errors.Is(err, binding.ErrExists):
		return problem{status: http.StatusConflict, code: "binding_exists", text: textBindingExists}
	case errors.Is(err, binding.ErrFileBusy):
		return problem{status: http.StatusServiceUnavailable, code: "binding_file_busy", retryable: true, detail: err.Error()}
	case errors.Is(err, binding.ErrFileUnreadable):
		return problem{status: http.StatusServiceUnavailable, code: "binding_file_unreadable", detail: err.Error()}
	case errors.Is(err, ops.ErrNativeBoardUnavailable):
		return problem{status: http.StatusServiceUnavailable, code: "native_board_unavailable", retryable: true, detail: err.Error()}
	}
	// The token failures come before the client's: a client error that wraps a
	// refusal of the lock is the lock's.
	var te *token.Error
	if errors.As(err, &te) {
		switch te.Code() {
		case token.CodeShapeInvalid:
			return problem{status: http.StatusBadRequest, code: "token_shape_invalid", text: te.Error()}
		case token.CodeNotSet:
			return problem{status: http.StatusConflict, code: "token_not_set", text: textTokenNotSet}
		case token.CodeUnreadable:
			return problem{status: http.StatusUnprocessableEntity, code: "token_unreadable", text: textUnreadable}
		case token.CodeAddressMismatch:
			return problem{status: http.StatusUnprocessableEntity, code: "api_address_mismatch", text: textMismatch}
		case token.CodeSecretsUnavailable:
			return problem{status: http.StatusServiceUnavailable, code: "secrets_unavailable", detail: te.Error()}
		default:
			return problem{status: http.StatusBadGateway, code: "weeek_bad_response", detail: te.Error()}
		}
	}
	var ce *client.Error
	if errors.As(err, &ce) {
		switch ce.Class {
		case client.ClassTokenRejected:
			return problem{status: http.StatusUnprocessableEntity, code: "token_rejected", text: textTokenRejected}
		case client.ClassForbidden:
			return problem{status: http.StatusUnprocessableEntity, code: "weeek_forbidden", text: textForbidden}
		case client.ClassRateLimited:
			return problem{status: http.StatusTooManyRequests, code: "weeek_rate_limited", text: textRateLimited, retryAfter: seconds(ce.RetryAfter)}
		case client.ClassNotFound:
			if tokenRoute {
				return problem{status: http.StatusBadGateway, code: "weeek_bad_response", detail: ce.Error()}
			}
			return problem{status: http.StatusNotFound, code: "weeek_not_found", text: textNotFound}
		case client.ClassUnavailable:
			return problem{status: http.StatusBadGateway, code: "weeek_unavailable", retryable: true, detail: ce.Error()}
		default:
			// request rejected, refused, contract violation, a misconfigured
			// client, a write class (not an operator's): the answer is not one
			// the client can use.
			return problem{status: http.StatusBadGateway, code: "weeek_bad_response", detail: ce.Error()}
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return problem{status: http.StatusBadGateway, code: "weeek_unavailable", retryable: true, detail: err.Error()}
	}
	// What is left is a failure of the store of the bindings (Mongo).
	return problem{status: http.StatusServiceUnavailable, code: "store_unavailable", retryable: true, detail: err.Error()}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// seconds rounds a wait hint up to whole seconds; 0 is "not named".
func seconds(d time.Duration) int {
	s := d.Seconds()
	if s <= 0 {
		return 0
	}
	return int(math.Ceil(s))
}

// fail writes a problem in the common shape. A 5xx text is the log's: the
// shared writer replaces it with `internal server error` in the answer.
func (a *API) fail(w http.ResponseWriter, r *http.Request, p problem) {
	body := map[string]any{"error": p.text, "error_code": p.code}
	if p.status >= 500 {
		body["error"] = p.detail
		body["retryable"] = p.retryable
	}
	if len(p.violations) > 0 {
		body["violations"] = p.violations
	}
	if p.retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(p.retryAfter))
	}
	a.d.WriteError(w, r, p.status, body)
}

// failErr classifies an error and writes it.
func (a *API) failErr(w http.ResponseWriter, r *http.Request, err error, tokenRoute bool) {
	a.fail(w, r, classify(err, tokenRoute))
}
