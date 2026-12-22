package reconcile

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/x/mongo/driver"

	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/token"
)

// Class is the stable identifier of a pass error: the value of
// `last_error.class` (architecture spec, "Классы ошибок прохода"). The set is
// closed: a value outside it is never written.
type Class string

// The classes the client names are the same strings (client.Class); the rest
// belong to the pass and to the token.
const (
	ClassTokenRejected     Class = Class(client.ClassTokenRejected)
	ClassForbidden         Class = Class(client.ClassForbidden)
	ClassUnavailable       Class = Class(client.ClassUnavailable)
	ClassRateLimited       Class = Class(client.ClassRateLimited)
	ClassNotFound          Class = Class(client.ClassNotFound)
	ClassRequestRejected   Class = Class(client.ClassRequestRejected)
	ClassRefused           Class = Class(client.ClassRefused)
	ClassContractViolation Class = Class(client.ClassContractViolation)
	ClassWriteUnconfirmed  Class = Class(client.ClassWriteUnconfirmed)
	ClassMisconfigured     Class = Class(client.ClassMisconfigured)
	// ClassContractUnconfirmed: a capability whose contract is not confirmed.
	// Only an item of the failure list carries it, never last_error.
	ClassContractUnconfirmed Class = Class(client.ClassContractUnconfirmed)

	// ClassProjectUnavailable: the project is absent from a successful project
	// list, or the board list of the project answers 404 (the pass suspends
	// the binding).
	ClassProjectUnavailable Class = "project_unavailable"
	// ClassBoardUnavailable: the board of a v1 record is absent from a
	// successful board list (the pass suspends the binding).
	//
	// Deprecated: v1 only, gone with the bridge (bridge.go).
	ClassBoardUnavailable Class = "board_unavailable"
	// ClassTokenNotSet, ClassTokenUnreadable and ClassSecretsUnavailable are
	// the token refusals (token spec, "Отказы"): no request left.
	ClassTokenNotSet        Class = Class(token.CodeNotSet)
	ClassTokenUnreadable    Class = Class(token.CodeUnreadable)
	ClassSecretsUnavailable Class = Class(token.CodeSecretsUnavailable)
	// ClassNativeBoardFailed: a read or a write of the native board failed
	// and is not a normal outcome.
	ClassNativeBoardFailed Class = "native_board_failed"
	// ClassInternal: a panic in the pass.
	ClassInternal Class = "internal_error"
)

// Fixed texts of the errors the pass makes itself. Like every error text of
// the integration they are templates: the token, a header, a response body, a
// path, a card or a task title never enter them (rule З2 of the token spec).
const (
	textProjectMissing   = "the WEEEK project of the binding is not in the project list of the token"
	textBoardMissing     = "the WEEEK board of the binding is not in the board list of the project"
	textNativeBoard      = "the native board failed"
	textCardTooLarge     = "the card of the task does not fit in its document"
	textInternal         = "internal error in the pass"
	textDeadline         = "the pass did not fit in its deadline"
	textRetryPauseConfig = "the value of " + EnvRetryMaxPause + " is not a whole number of seconds from 1 to 315360000"
	textPassLeaseConfig  = "the value of " + EnvPassLease + " is not a whole number of seconds from 120 to 86400"
)

// ErrDeadline is what a step returns when it found the deadline of the pass
// behind it by the clock of the replica before it started a write: the pass is
// truncated, not failed (the same end as the context's own deadline).
var ErrDeadline = errors.New("the pass deadline came")

// passError is the error that ends a pass: a class, a fixed text, and what
// the log may know besides.
type passError struct {
	class Class
	// text is the fixed text stored in `last_error.message`.
	text string
	// detail goes to the server log only: the message of WEEEK or the cause.
	detail string
	// retryAfter is the wait hint of the answer that ended the pass (429 or
	// 5xx); zero when none was named.
	retryAfter time.Duration
	// status is the HTTP status, 0 when no answer came.
	status int
	// level is the level of the failure of a client error: a 403 of the level
	// "binding" suspends the binding.
	level client.Level
	// taskID is the task of an unconfirmed write.
	taskID int64
	// cause is the underlying error, for the log.
	cause error
}

func (e *passError) Error() string { return e.text }

func (e *passError) Unwrap() error { return e.cause }

// NativeError is a failure of the native board that is not a normal outcome:
// a read of the declaration or of the cards, a write that was refused for a
// reason other than the ones of the spec ("Классификация исходов записи в
// нативную доску"). A step wraps such a failure with Native; the pass ends
// with the class native_board_failed.
type NativeError struct {
	// Op names the operation, for the log ("read the declaration", ...).
	Op  string
	Err error
}

func (e *NativeError) Error() string { return textNativeBoard + ": " + e.Op }

func (e *NativeError) Unwrap() error { return e.Err }

// Native wraps err as the failure of a native board operation.
func Native(op string, err error) error { return &NativeError{Op: op, Err: err} }

// documentTooLarge says the card store refused a write because the document of
// the card would pass the size limit of the database. It is the one refusal of
// the native board that is about a single task: the others mean the board
// cannot be written and end the pass. The database says it in several ways: the
// codes for a document or a command above the limit, "bad value" with its text
// for an insert, and the driver's own refusal of a document above the size of a
// message.
func documentTooLarge(err error) bool {
	if errors.Is(err, driver.ErrDocumentTooLarge) {
		return true
	}
	var se interface {
		HasErrorCode(int) bool
		HasErrorCodeWithMessage(int, string) bool
	}
	if !errors.As(err, &se) {
		return false
	}
	return slices.ContainsFunc([]int{10334, 17280, 17419, 17420}, se.HasErrorCode) ||
		se.HasErrorCodeWithMessage(2, "object to insert too large")
}

// classify maps any error a step or the client returned to the error of the
// pass. context errors are not handled here: the caller tells a deadline from
// a cancellation first.
func classify(err error) *passError {
	var pe *passError
	if errors.As(err, &pe) {
		return pe
	}
	var ce *client.Error
	if errors.As(err, &ce) {
		out := &passError{
			class: Class(ce.Class), text: ce.Error(), detail: ce.LogDetail(), cause: err,
			retryAfter: ce.RetryAfter, status: ce.Status, taskID: ce.TaskID, level: ce.Level,
		}
		// A 404 that takes down the binding is the board list of a project that
		// is gone ("проект пропал или 404 проекта").
		if ce.Status == http.StatusNotFound && ce.Level == client.LevelBinding {
			out.class = ClassProjectUnavailable
		}
		return out
	}
	var te *token.Error
	if errors.As(err, &te) {
		class := ClassMisconfigured
		switch te.Code() {
		case token.CodeNotSet:
			class = ClassTokenNotSet
		case token.CodeUnreadable:
			class = ClassTokenUnreadable
		case token.CodeSecretsUnavailable:
			class = ClassSecretsUnavailable
		}
		return &passError{class: class, text: te.Error(), cause: err}
	}
	var ne *NativeError
	if errors.As(err, &ne) {
		return &passError{class: ClassNativeBoardFailed, text: textNativeBoard, detail: detailOf(ne), cause: err}
	}
	return &passError{class: ClassInternal, text: textInternal, detail: detailOf(err), cause: err}
}

func detailOf(err error) string {
	if err == nil {
		return ""
	}
	var ne *NativeError
	if errors.As(err, &ne) && ne.Err != nil {
		return fmt.Sprintf("%s: %v", ne.Op, ne.Err)
	}
	return err.Error()
}

// isContextEnd reports whether err is the end of a context (a deadline or a
// cancellation) rather than an error of WEEEK or of the board.
func isContextEnd(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

// deadlineError is the error of a pass that ran out of time before it had the
// whole snapshot (or before it had read the cards): nothing was written.
func deadlineError() *passError {
	return &passError{class: ClassUnavailable, text: textDeadline}
}

// repeating reports whether a class is one whose retries without a request
// to WEEEK are logged at Info after the first (the token and the client
// settings, which the operator fixes).
func repeating(c Class) bool {
	switch c {
	case ClassMisconfigured, ClassTokenNotSet, ClassTokenUnreadable, ClassSecretsUnavailable:
		return true
	}
	return false
}

// ownFault reports whether a class is a defect or a failure of iterion's own
// infrastructure (logged at Error), as against a fault of the outside (WEEEK,
// the network, the limit, the token: Warn).
func ownFault(c Class) bool {
	switch c {
	case ClassNativeBoardFailed, ClassInternal, ClassContractViolation:
		return true
	}
	return false
}
