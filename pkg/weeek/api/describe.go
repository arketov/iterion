package api

import "github.com/arketov/iterion/pkg/weeek/binding"

// Failure is the row of the catalog of errors an operation failure maps to
// (contracts.md, "Каталог ошибок"), for the callers that are not the handlers:
// the local branch of the CLI, which runs the same operations without a
// server, prints the same codes and the same texts.
type Failure struct {
	// Status is the status the handler answers with.
	Status int
	// Code is the stable error_code.
	Code string
	// Text is the English text. A 4xx row has its own; a 5xx row has none in the
	// answer (the server hides it), so this is the text of its code that a
	// command prints in the place of the hidden one.
	Text string
	// Retryable says whether a retry helps (set for a 5xx row).
	Retryable bool
	// RetryAfter is the hint of WEEEK of a 429 in seconds; 0 is "not named".
	RetryAfter int
	// Violations are the broken rules of validation_failed.
	Violations []binding.Violation
}

// serverErrorTexts are the texts a client prints for the codes of a 5xx row: the
// answer carries none ("internal server error"), and the catalog gives the code
// alone. The wording is the one of the screen ("Ошибки", problem.*), so the
// studio and the CLI say the same thing.
var serverErrorTexts = map[string]string{
	"weeek_unavailable":        "WEEEK is unavailable: try again later.",
	"weeek_bad_response":       "WEEEK answered in a way this client cannot use.",
	"secrets_unavailable":      "The secret store is unavailable, or no sealing key could be obtained.",
	"store_unavailable":        "The binding store is unavailable: try again later.",
	"native_board_unavailable": "The states of the native board could not be read, so nothing was saved: try again.",
	"binding_file_busy":        "The binding file is busy: try again in a moment.",
	"binding_file_unreadable":  "The binding file cannot be read, or it was written by a newer version.",
}

// ServerErrorText is the text of the code of a 5xx row of the catalog, or ""
// for a code that has none.
func ServerErrorText(code string) string { return serverErrorTexts[code] }

// Describe maps the error of an operation to its row of the catalog, the way
// the handlers do. tokenRoute is true for R2 (token set), whose catalog has no
// weeek_not_found.
func Describe(err error, tokenRoute bool) Failure {
	p := classify(err, tokenRoute)
	f := Failure{
		Status: p.status, Code: p.code, Text: p.text, Retryable: p.retryable,
		RetryAfter: p.retryAfter, Violations: p.violations,
	}
	if p.status >= 500 {
		f.Text = ServerErrorText(p.code)
	}
	return f
}
