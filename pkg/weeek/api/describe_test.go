package api

import (
	"errors"
	"net/http"
	"testing"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/ops"
	"github.com/arketov/iterion/pkg/weeek/token"
)

// The local branch of the CLI prints the rows of the catalog without a server:
// Describe is the handlers' own classification, with the text a 5xx hides on the
// wire supplied by its code.
func TestDescribe_GivesTheRowOfTheCatalogOfAnError(t *testing.T) {
	violations := []binding.Violation{{Code: "interval_too_short", Field: "interval_seconds", Message: "interval 30 s is below the minimum of 60 s"}}
	for _, tc := range []struct {
		name      string
		err       error
		tokenPath bool
		status    int
		code      string
		text      string
		retryable bool
	}{
		{"no binding", binding.ErrNotFound, false, 404, "binding_not_found", textBindingNotFound, false},
		{"a binding exists", binding.ErrExists, false, 409, "binding_exists", textBindingExists, false},
		{"WEEEK rejected the token", &client.Error{Class: client.ClassTokenRejected}, true, 422, "token_rejected", textTokenRejected, false},
		{"WEEEK forbids", &client.Error{Class: client.ClassForbidden}, false, 422, "weeek_forbidden", textForbidden, false},
		{"not found on a list", &client.Error{Class: client.ClassNotFound}, false, 404, "weeek_not_found", textNotFound, false},
		{"not found on the token check is not by the contract", &client.Error{Class: client.ClassNotFound}, true, 502, "weeek_bad_response", ServerErrorText("weeek_bad_response"), false},
		{"WEEEK down", &client.Error{Class: client.ClassUnavailable}, false, 502, "weeek_unavailable", ServerErrorText("weeek_unavailable"), true},
		{"no secret store", token.ErrSecretsUnavailable, false, 503, "secrets_unavailable", ServerErrorText("secrets_unavailable"), false},
		{"the file is busy", binding.ErrFileBusy, false, 503, "binding_file_busy", ServerErrorText("binding_file_busy"), true},
		{"the file cannot be read", binding.ErrFileUnreadable, false, 503, "binding_file_unreadable", ServerErrorText("binding_file_unreadable"), false},
		{"the native board cannot be read", ops.ErrNativeBoardUnavailable, false, 503, "native_board_unavailable", ServerErrorText("native_board_unavailable"), true},
		{"the store failed", errors.New("mongo is down"), false, 503, "store_unavailable", ServerErrorText("store_unavailable"), true},
	} {
		got := Describe(tc.err, tc.tokenPath)
		if got.Status != tc.status || got.Code != tc.code || got.Text != tc.text || got.Retryable != tc.retryable {
			t.Errorf("%s: got %+v, want %d %s %q retryable=%v", tc.name, got, tc.status, tc.code, tc.text, tc.retryable)
		}
		if tc.text == "" {
			t.Errorf("%s: the row has no text to print", tc.name)
		}
	}

	got := Describe(&binding.ValidationError{Violations: violations}, false)
	if got.Status != http.StatusBadRequest || got.Code != "validation_failed" || got.Text != "the settings are invalid: 1 violation" ||
		len(got.Violations) != 1 || got.Violations[0] != violations[0] {
		t.Errorf("validation: %+v", got)
	}
	two := Describe(&binding.ValidationError{Violations: append(violations, violations[0])}, false)
	if two.Text != "the settings are invalid: 2 violations" {
		t.Errorf("plural: %q", two.Text)
	}
}

// Every code a 5xx row of the catalog can carry has a text, so a command never
// prints a bare code where the server hides the message.
func TestServerErrorText_EveryCodeOfA5xxRowHasAText(t *testing.T) {
	for _, code := range []string{
		"weeek_unavailable", "weeek_bad_response", "secrets_unavailable", "store_unavailable",
		"native_board_unavailable", "binding_file_busy", "binding_file_unreadable",
	} {
		if ServerErrorText(code) == "" {
			t.Errorf("%s has no text", code)
		}
	}
	if ServerErrorText("binding_exists") != "" {
		t.Error("a 4xx row keeps its own text: the table of the hidden ones must not hold it")
	}
}
