package binding

import (
	"errors"
	"fmt"
	"strings"
)

// Error is a typed failure of the binding store. Its text is fixed: it never
// carries a file path (the path belongs to the server log, reachable through
// Unwrap) and never anything of the token. Code is the stable machine name
// the REST catalog maps to; two errors match under errors.Is when their codes
// are equal, so the sentinels below work as targets whatever cause a returned
// error wraps.
type Error struct {
	code  string
	text  string
	cause error
}

func (e *Error) Error() string { return e.text }

// Code returns the stable machine name of the failure.
func (e *Error) Code() string { return e.code }

// Unwrap returns the underlying cause (an I/O or parse failure), or nil.
func (e *Error) Unwrap() error { return e.cause }

// Is matches another *Error by code.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.code == e.code
}

// Codes of the failures; the first column of the REST error catalog
// (contracts.md, "Каталог ошибок") uses the same strings.
const (
	CodeNotFound       = "binding_not_found"
	CodeExists         = "binding_exists"
	CodeLeaseLost      = "binding_lease_lost"
	CodeAddressChanged = "binding_address_changed"
	CodeFileBusy       = "binding_file_busy"
	CodeFileUnreadable = "binding_file_unreadable"
	CodeValidation     = "validation_failed"
)

// The sentinels. Compare with errors.Is.
var (
	// ErrNotFound: there is no binding under the key.
	ErrNotFound = &Error{code: CodeNotFound, text: "no WEEEK binding for this team"}
	// ErrExists: the key already has a binding; create refuses and changes
	// nothing (ФТ-2).
	ErrExists = &Error{code: CodeExists, text: "a WEEEK binding already exists for this team"}
	// ErrLeaseLost: the lease on the pass is not held by the caller any more
	// (it expired and another replica took the binding, or the binding was
	// re-enabled and claimed again). Nothing was written.
	ErrLeaseLost = &Error{code: CodeLeaseLost, text: "the pass lease is no longer held"}
	// ErrAddressChanged: the operator changed the project (the board, on a v1
	// record) while the pass was running; the pass describes the previous one
	// and its suspension or result is rejected whole. Not an error of the pass.
	ErrAddressChanged = &Error{code: CodeAddressChanged, text: "the project or the board changed during the pass"}
	// ErrFileBusy: the cross-process lock of the binding file was not
	// obtained within the wait. The operation did nothing.
	ErrFileBusy = &Error{code: CodeFileBusy, text: "the binding file is busy"}
	// ErrFileUnreadable: the binding file cannot be read (not JSON, breaks an
	// invariant, I/O failure) or is of another format version. The file is
	// left as it is.
	ErrFileUnreadable = &Error{code: CodeFileUnreadable, text: "the binding file cannot be read"}
	// ErrValidation matches every *ValidationError.
	ErrValidation = &Error{code: CodeValidation, text: "the settings are invalid"}
)

func wrapErr(sentinel *Error, cause error) *Error {
	return &Error{code: sentinel.code, text: sentinel.text, cause: cause}
}

// olderVersionError is the failure of a file of a format this build replaced.
// It is an ErrFileUnreadable (one REST code) with a text that names both
// versions and the remedy.
func olderVersionError(found int) *Error {
	return &Error{
		code: CodeFileUnreadable,
		text: fmt.Sprintf("the binding file was written in format version %d, this build reads version %d; delete the file and set the binding up again", found, FileVersion),
	}
}

// newerVersionError is the failure of a file whose version is above the one
// this build reads. It is an ErrFileUnreadable (one REST code) with a text
// that names both versions and the remedy.
func newerVersionError(found int) *Error {
	return &Error{
		code: CodeFileUnreadable,
		text: fmt.Sprintf("the binding file was written by a newer iterion version (file format %d, this build reads up to %d); update iterion", found, FileVersion),
	}
}

// IsCode reports whether err is a binding Error with the given code.
func IsCode(err error, code string) bool {
	var be *Error
	return errors.As(err, &be) && be.code == code
}

// Codes of the first-layer violations (data-model.md, "Правила проверки"), and
// of the checks a result or a suspension carries.
const (
	ViolationTeamRequired         = "team_required"
	ViolationProjectIDInvalid     = "project_id_invalid"
	ViolationBoardIDInvalid       = "board_id_invalid"
	ViolationIntervalTooShort     = "interval_too_short"
	ViolationIntervalTooLong      = "interval_too_long"
	ViolationMappingStateEmpty    = "mapping_state_empty"
	ViolationMappingColumnInvalid = "mapping_column_invalid"
	ViolationStateDuplicated      = "state_duplicated"
	ViolationColumnDuplicated     = "column_duplicated"

	ViolationImportRuleColumnEmpty      = "import_rule_column_empty"
	ViolationImportRuleStateEmpty       = "import_rule_state_empty"
	ViolationImportRuleColumnDuplicated = "import_rule_column_duplicated"
	ViolationStatusMapStateEmpty        = "status_map_state_empty"
	ViolationStatusMapColumnEmpty       = "status_map_column_empty"
	ViolationStatusMapStateDuplicated   = "status_map_state_duplicated"
	ViolationStatusMapColumnDuplicated  = "status_map_column_duplicated"
	ViolationTagMapTagInvalid           = "tag_map_tag_invalid"
	ViolationTagMapLabelEmpty           = "tag_map_label_empty"
	ViolationTagMapTagDuplicated        = "tag_map_tag_duplicated"
	ViolationTagMapLabelDuplicated      = "tag_map_label_duplicated"
	ViolationAssigneeMemberInvalid      = "assignee_member_invalid"
	ViolationAssigneeMemberDuplicated   = "assignee_member_duplicated"
	ViolationMemberNameInvalid          = "member_name_invalid"
	ViolationMemberNameDuplicated       = "member_name_duplicated"
	ViolationCommentPrefixInvalid       = "comment_prefix_invalid"

	ViolationReasonInvalid   = "suspended_reason_invalid"
	ViolationOwnerRequired   = "lease_owner_required"
	ViolationResultInvalid   = "result_invalid"
	ViolationDegradedInvalid = "degraded_invalid"
)

// Violation is one broken rule: a code, the field and an explanation with
// the values that caused it.
type Violation struct {
	Code    string `json:"code"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// ValidationError lists every violation found (not the first one only).
// Nothing is written when there is one.
type ValidationError struct {
	Violations []Violation
}

func (e *ValidationError) Error() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "the settings are invalid: %d violation", len(e.Violations))
	if len(e.Violations) != 1 {
		sb.WriteByte('s')
	}
	for _, v := range e.Violations {
		fmt.Fprintf(&sb, "; %s (%s): %s", v.Code, v.Field, v.Message)
	}
	return sb.String()
}

// Is makes every ValidationError match ErrValidation.
func (e *ValidationError) Is(target error) bool { return target == ErrValidation }

// Has reports whether a violation with the code is listed.
func (e *ValidationError) Has(code string) bool {
	for _, v := range e.Violations {
		if v.Code == code {
			return true
		}
	}
	return false
}

// violationsError returns nil for an empty list, so a caller can return it as is.
func violationsError(vs []Violation) error {
	if len(vs) == 0 {
		return nil
	}
	return &ValidationError{Violations: vs}
}
