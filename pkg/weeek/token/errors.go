package token

import "errors"

// Error is a typed token failure. Its text is a FIXED template: it never
// carries the token, a part of it, a request header, a response body or the
// text of a transport error (rule З2 of the token spec). The cause, when
// there is one, is reachable through Unwrap for the server log only.
//
// Code is the stable machine name the REST catalog maps to (the same strings
// as the `error_code` values of the WEEEK contract); two errors match under
// errors.Is when their codes are equal, so the sentinels below work as
// targets whatever cause a returned error wraps.
type Error struct {
	code  string
	text  string
	cause error
}

// Error returns the fixed text.
func (e *Error) Error() string { return e.text }

// Code returns the stable machine name of the failure.
func (e *Error) Code() string { return e.code }

// Unwrap returns the underlying cause (a store or sealer failure), or nil.
func (e *Error) Unwrap() error { return e.cause }

// Is matches another *Error by code.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.code == e.code
}

// Codes of the token failures. They equal the `error_code` values of the
// WEEEK REST catalog, except CodeClientMisconfigured, which is the class name
// of the client spec ("ошибка настройки клиента").
const (
	CodeShapeInvalid        = "token_shape_invalid"
	CodeNotSet              = "token_not_set"
	CodeUnreadable          = "token_unreadable"
	CodeSecretsUnavailable  = "secrets_unavailable"
	CodeAddressMismatch     = "api_address_mismatch"
	CodeClientMisconfigured = "client_misconfigured"
)

// The sentinels. Compare with errors.Is.
var (
	// ErrShapeInvalid: the value failed the token form rule. A returned error
	// carries the rule and the position of the offending character, never the
	// value.
	ErrShapeInvalid = &Error{code: CodeShapeInvalid, text: "the WEEEK token has an invalid form"}
	// ErrNotSet: no token record exists for the binding key.
	ErrNotSet = &Error{code: CodeNotSet, text: "no WEEEK token is saved for this team; save one first"}
	// ErrUnreadable: the record exists but its sealed value does not open
	// (key changed, project file moved to another machine, blob damaged).
	ErrUnreadable = &Error{code: CodeUnreadable, text: "the saved WEEEK token cannot be opened; save it again"}
	// ErrSecretsUnavailable: the sealed secret store or the sealing mechanism
	// is unavailable (Mongo down, no server key, local secret store disabled).
	ErrSecretsUnavailable = &Error{code: CodeSecretsUnavailable, text: "the secret store is unavailable"}
	// ErrAddressMismatch: the host of a request is outside the lock of the
	// token record. No request is sent.
	ErrAddressMismatch = &Error{code: CodeAddressMismatch, text: "the WEEEK API address differs from the one the token was saved for; save the token again"}
	// ErrClientMisconfigured: the request could not leave for a reason other
	// than the lock (an address that is not https and not loopback, no host).
	ErrClientMisconfigured = &Error{code: CodeClientMisconfigured, text: "the WEEEK client is misconfigured: the API address must be an https URL (http is allowed only for a loopback address)"}
)

// wrap returns a copy of sentinel carrying cause.
func wrap(sentinel *Error, cause error) *Error {
	return &Error{code: sentinel.code, text: sentinel.text, cause: cause}
}

// shapeError builds the form failure with the rule text of the shared
// ingestion rule (which names the rule and the position, never the value).
func shapeError(rule string) *Error {
	return &Error{code: CodeShapeInvalid, text: rule}
}

// IsCode reports whether err is a token Error with the given code.
func IsCode(err error, code string) bool {
	var te *Error
	return errors.As(err, &te) && te.code == code
}
