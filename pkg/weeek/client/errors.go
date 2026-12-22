package client

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Class is the stable identifier of a client failure. The values are the
// identifiers of the pass error classes (architecture spec, "Классы ошибок
// прохода"); the operator-facing name of each is in the client spec, "Классы
// и реакции".
type Class string

const (
	// ClassTokenRejected: 401 on any call ("токен не принят").
	ClassTokenRejected Class = "token_rejected"
	// ClassForbidden: 403 ("нет доступа").
	ClassForbidden Class = "forbidden"
	// ClassUnavailable: network, DNS, TLS, timeout, a cut body, 408 or 5xx
	// ("WEEEK недоступен").
	ClassUnavailable Class = "weeek_unavailable"
	// ClassRateLimited: 429 ("лимит запросов").
	ClassRateLimited Class = "rate_limited"
	// ClassNotFound: 404 on a structure or task-list read ("не найдено").
	ClassNotFound Class = "not_found"
	// ClassRequestRejected: 422 and the other 4xx on a read ("запрос
	// отклонён").
	ClassRequestRejected Class = "request_rejected"
	// ClassRefused: a 2xx read with success=false ("WEEEK ответил отказом").
	ClassRefused Class = "weeek_refused"
	// ClassContractViolation: a response that breaks the parsing rules, or a
	// 3xx ("ответ не по контракту").
	ClassContractViolation Class = "contract_violation"
	// ClassWriteUnconfirmed: a write or its confirming read did not end in
	// success ("запись в WEEEK не подтверждена").
	ClassWriteUnconfirmed Class = "write_unconfirmed"
	// ClassMisconfigured: the request could not leave ("ошибка настройки
	// клиента").
	ClassMisconfigured Class = "client_misconfigured"
	// ClassContractUnconfirmed: a side write of a tag write, or a call refused
	// by a closed contract gate ("контракт не подтверждён").
	ClassContractUnconfirmed Class = "contract_unconfirmed"
)

var classText = map[Class]string{
	ClassTokenRejected:     "WEEEK did not accept the token",
	ClassForbidden:         "the token has no access to this in WEEEK",
	ClassUnavailable:       "WEEEK is unavailable",
	ClassRateLimited:       "the WEEEK rate limit was reached",
	ClassNotFound:          "WEEEK has no such object",
	ClassRequestRejected:   "WEEEK rejected the request",
	ClassRefused:           "WEEEK answered a read with a failure",
	ClassContractViolation: "WEEEK answered in a way the client cannot use",
	ClassWriteUnconfirmed:  "the write to WEEEK was not confirmed",
	ClassMisconfigured:     "the WEEEK client is misconfigured",

	ClassContractUnconfirmed: "the WEEEK contract of this capability is not confirmed",
}

// Fixed reasons of a misconfiguration. They are constants: no value of the
// environment, of the token or of a response enters a reason.
const (
	ReasonBaseURL         = "the value of ITERION_WEEEK_API_URL is not a valid API address (an absolute https URL without user, query or fragment; http only for a loopback address)"
	ReasonTimeout         = "the value of ITERION_WEEEK_REQUEST_TIMEOUT_SECONDS is not a whole number of seconds from 1 to 600"
	ReasonLock            = "the API address does not match the address the token was saved for"
	ReasonScheme          = "the API address must be https (http is allowed only for a loopback address)"
	ReasonTokenForm       = "the token cannot be sent in a request header"
	ReasonNoToken         = "the client has no token source"
	ReasonReadConcurrency = "the value of ITERION_WEEEK_READ_CONCURRENCY is not a whole number of at least 1"
	ReasonNotPublicHost   = "the API host is not a public address; ITERION_WEEEK_API_URL points the client at an internal server on purpose"
)

// Error is a typed client failure. Its text is a fixed template of the class,
// the call and the HTTP status: it never carries the token, a header, the
// body of a response or the text of a transport error (rule З2 of the token
// spec). The details a log may carry are reachable through LogDetail and
// Unwrap only.
type Error struct {
	// Class is the stable identifier of the failure.
	Class Class
	// Call names the call: method and path without the query string.
	Call string
	// Status is the HTTP status, 0 when no response arrived.
	Status int
	// RetryAfter is the wait hint of a 429 or 5xx response; zero when not
	// named.
	RetryAfter time.Duration
	// TaskID is the task of a write or of its confirming read.
	TaskID int64
	// Reason is a fixed reason (misconfiguration, contract violation).
	Reason string
	// Write describes an unconfirmed write.
	Write *WriteDetail
	// Level is the level of the failure, set by the client from the class and
	// the kind of call (client spec, "Уровни"). Empty on an error that did not
	// come from a call (a misuse in a test).
	Level Level
	// Capability names the contract capability an error belongs to: set on an
	// event of a contract gate and on the error of a closed gate.
	Capability Capability
	// GateClosed is true when the gate of Capability is closed after this
	// error (the error of a closed gate itself included).
	GateClosed bool

	detail string
	cause  error
}

// WriteDetail is what an unconfirmed write carries: the set of writes made to
// the task, the expected and the read values, and the reason.
type WriteDetail struct {
	Writes   []string
	Expected string
	Actual   string
	Why      string
}

// Error returns the fixed text.
func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("WEEEK: ")
	b.WriteString(classText[e.Class])
	if e.Reason != "" {
		b.WriteString(": ")
		b.WriteString(e.Reason)
	}
	var parts []string
	if e.Call != "" {
		parts = append(parts, e.Call)
	}
	if e.Status != 0 {
		parts = append(parts, "HTTP "+strconv.Itoa(e.Status))
	}
	if len(parts) > 0 {
		b.WriteString(" (")
		b.WriteString(strings.Join(parts, ", "))
		b.WriteString(")")
	}
	return b.String()
}

// Unwrap returns the underlying cause (a transport error, a token lock
// refusal), for the server log only.
func (e *Error) Unwrap() error { return e.cause }

// LogDetail returns the message of WEEEK for the log: cut to 200 characters,
// cleaned of control characters and masked for the token value (rule З4).
// Empty when the response carried none.
func (e *Error) LogDetail() string { return e.detail }

// ErrorClass returns the class of a client error, "" for any other error.
func ErrorClass(err error) Class {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Class
	}
	return ""
}

// IsClass reports whether err is a client Error of the class.
func IsClass(err error, c Class) bool { return ErrorClass(err) == c }

// StatusError maps a non-2xx HTTP status to the error of its class; it
// returns nil for a 2xx status. write is true for the calls 6–9 (the
// confirming read and the three writes), whose 404, 3xx and other 4xx are
// "write not confirmed" rather than "not found", "contract violation" and
// "request rejected" (client spec, "Запись и подтверждающее чтение: что к
// чему относится"). retryAfter is the value of the Retry-After header; now
// is the local clock the hint is measured from. The class depends on the
// status alone; the body is never consulted.
func StatusError(write bool, call string, status int, retryAfter string, now time.Time) *Error {
	if status >= 200 && status < 300 {
		return nil
	}
	e := &Error{Call: call, Status: status}
	switch {
	case status == http.StatusUnauthorized:
		e.Class = ClassTokenRejected
	case status == http.StatusForbidden:
		e.Class = ClassForbidden
	case status == http.StatusTooManyRequests:
		e.Class = ClassRateLimited
		e.RetryAfter = parseRetryAfter(retryAfter, now)
	case status == http.StatusRequestTimeout:
		e.Class = ClassUnavailable
	case status >= 500:
		e.Class = ClassUnavailable
		e.RetryAfter = parseRetryAfter(retryAfter, now)
	case write:
		e.Class = ClassWriteUnconfirmed
	case status >= 300 && status < 400, status < 200:
		e.Class = ClassContractViolation
	case status == http.StatusNotFound:
		e.Class = ClassNotFound
	default:
		e.Class = ClassRequestRejected
	}
	return e
}

// maxRetryAfter is the longest wait hint accepted: 31 days.
const maxRetryAfter = 31 * 24 * time.Hour

// parseRetryAfter reads the Retry-After header like the forge clients do: a
// whole number of seconds or an HTTP date. Zero, a negative value, a date in
// the past, a hint over 31 days and rubbish are "not named" (zero).
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if isDigits(v) {
		secs, err := strconv.ParseInt(v, 10, 64)
		if err != nil || secs <= 0 || secs > int64(maxRetryAfter/time.Second) {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	t, err := http.ParseTime(v)
	if err != nil {
		return 0
	}
	d := t.Sub(now)
	if d <= 0 || d > maxRetryAfter {
		return 0
	}
	return d
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// maxDetail is the length of the WEEEK message kept for the log.
const maxDetail = 200

// cleanDetail cuts a message to 200 characters and replaces control
// characters by a space.
func cleanDetail(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= maxDetail {
			break
		}
		if unicode.IsControl(r) {
			r = ' '
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}
