package native

import "errors"

// ErrAmbiguousPrefix marks an issue id prefix that names more than one issue.
// Both stores' Resolve return an error that matches it (errors.Is) while
// keeping their own message, so a route can tell "the prefix is not an
// address" (400) from a store that failed to answer (500).
var ErrAmbiguousPrefix = errors.New("ambiguous issue id prefix")

// ErrBackendFailure marks a failure of the board's backing database (Mongo in
// the cloud) as opposed to a refusal of the request. A route that maps errors
// to statuses answers it 500; the file store has no such class — its write
// errors keep their historical 400.
var ErrBackendFailure = errors.New("board backend failure")

type markedError struct {
	msg    string
	marker error
}

func (e *markedError) Error() string        { return e.msg }
func (e *markedError) Is(target error) bool { return target == e.marker }

// NewAmbiguousPrefixError returns an error with message msg that matches
// ErrAmbiguousPrefix.
func NewAmbiguousPrefixError(msg string) error {
	return &markedError{msg: msg, marker: ErrAmbiguousPrefix}
}
