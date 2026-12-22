package reconcile

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/token"
)

// Layer М: the formulas and the maps of the health automaton, without a
// server or a store.

func TestRetryNotBefore_TheSpecFormula(t *testing.T) {
	const min = time.Minute
	m := t0
	cases := []struct {
		name string
		i    time.Duration
		n    int
		ceil time.Duration
		hint time.Duration // wait hint measured from m; 0 = not named
		want time.Duration // pause measured from m; 0 = none
	}{
		// "Для интервала 2 минуты сроки нарастания от метки: 2, 4, 8, 16, 30, 30 … минут."
		{"the first failure is the ordinary term", 2 * min, 1, 30 * min, 0, 0},
		{"second failure doubles", 2 * min, 2, 30 * min, 0, 4 * min},
		{"third", 2 * min, 3, 30 * min, 0, 8 * min},
		{"fourth", 2 * min, 4, 30 * min, 0, 16 * min},
		{"fifth is cut by the ceiling", 2 * min, 5, 30 * min, 0, 30 * min},
		{"sixth stays at the ceiling", 2 * min, 6, 30 * min, 0, 30 * min},
		{"a huge series does not overflow", 2 * min, 100000, 30 * min, 0, 30 * min},
		{"a ceiling below the interval is raised to it: no pause", 2 * min, 7, 1 * min, 0, 0},
		{"the interval of ten years does not overflow", 315360000 * time.Second, 50, 30 * min, 0, 0},
		// The hint is not bounded by the ceiling and wins when it is later.
		{"a hint later than the ordinary term", 2 * min, 1, 30 * min, 15 * min, 15 * min},
		{"a hint beyond the ceiling", 2 * min, 1, 30 * min, 120 * min, 120 * min},
		{"a hint that is earlier than the ordinary term is not a pause", 2 * min, 1, 30 * min, 30 * time.Second, 0},
		{"the growth wins over a short hint", 2 * min, 2, 30 * min, 3 * min, 4 * min},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var hint time.Time
			if c.hint > 0 {
				hint = m.Add(c.hint)
			}
			got := retryNotBefore(m, c.i, c.n, c.ceil, hint)
			var want time.Time
			if c.want > 0 {
				want = m.Add(c.want)
			}
			if !got.Equal(want) {
				t.Fatalf("retry_not_before = %v, want %v", got, want)
			}
		})
	}
}

func TestParseRetryMaxPause_TheCeilingVariable(t *testing.T) {
	for _, c := range []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"", DefaultRetryMaxPause, true},
		{"   ", DefaultRetryMaxPause, true},
		{"1", time.Second, true},
		{"300", 300 * time.Second, true},
		{"315360000", 315360000 * time.Second, true},
		{"0", 0, false},
		{"-5", 0, false},
		{"315360001", 0, false},
		{"abc", 0, false},
		{"1.5", 0, false},
		{"30m", 0, false},
	} {
		got, ok := parseRetryMaxPause(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("parseRetryMaxPause(%q) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestClassify_EveryClientClassKeepsItsIdentifier(t *testing.T) {
	for _, c := range []client.Class{
		client.ClassTokenRejected, client.ClassForbidden, client.ClassUnavailable, client.ClassRateLimited,
		client.ClassNotFound, client.ClassRequestRejected, client.ClassRefused, client.ClassContractViolation,
		client.ClassWriteUnconfirmed, client.ClassMisconfigured,
	} {
		ce := &client.Error{Class: c, Call: "GET /tm/projects", Status: 503, RetryAfter: 9 * time.Second}
		pe := classify(fmt.Errorf("wrapped: %w", ce))
		if string(pe.class) != string(c) {
			t.Errorf("client class %s became %s", c, pe.class)
		}
		if pe.text != ce.Error() || pe.retryAfter != 9*time.Second || pe.status != 503 {
			t.Errorf("class %s: text %q hint %v status %d", c, pe.text, pe.retryAfter, pe.status)
		}
	}
}

func TestClassify_TokenRefusalsNativeFailuresAndTheRest(t *testing.T) {
	for _, c := range []struct {
		err  error
		want Class
	}{
		{token.ErrNotSet, ClassTokenNotSet},
		{token.ErrUnreadable, ClassTokenUnreadable},
		{token.ErrSecretsUnavailable, ClassSecretsUnavailable},
		{token.ErrAddressMismatch, ClassMisconfigured},
		{token.ErrClientMisconfigured, ClassMisconfigured},
		{token.ErrShapeInvalid, ClassMisconfigured},
		{Native("list the cards", errors.New("io: C:\\data\\x")), ClassNativeBoardFailed},
		{errors.New("something nobody expected"), ClassInternal},
	} {
		if got := classify(c.err).class; got != c.want {
			t.Errorf("%v: class %s, want %s", c.err, got, c.want)
		}
	}
	// The text of a native failure is a fixed template: the cause (a path, a
	// message of the disk) reaches the log only.
	pe := classify(Native("list the cards", errors.New(`io: C:\data\x`)))
	if pe.text != textNativeBoard || pe.detail == "" {
		t.Fatalf("native failure: text %q detail %q", pe.text, pe.detail)
	}
	if pe := classify(errors.New("secret detail")); pe.text != textInternal {
		t.Fatalf("an unknown error leaked its text: %q", pe.text)
	}
}

func TestClassSet_IsTheClosedListOfTheArchitectureSpec(t *testing.T) {
	// The identifiers stored in last_error.class; a value outside the list is
	// never written (architecture spec, "Классы ошибок прохода").
	want := []Class{
		"token_rejected", "forbidden", "weeek_unavailable", "rate_limited", "not_found", "request_rejected",
		"weeek_refused", "contract_violation", "write_unconfirmed", "client_misconfigured",
		"token_not_set", "token_unreadable", "secrets_unavailable", "native_board_failed", "internal_error",
		// v2: an item of the failure list only, and the reason of the project.
		"contract_unconfirmed", "project_unavailable",
		// v1 records only, gone with the bridge of the v1 steps.
		"board_unavailable",
	}
	got := []Class{
		ClassTokenRejected, ClassForbidden, ClassUnavailable, ClassRateLimited, ClassNotFound, ClassRequestRejected,
		ClassRefused, ClassContractViolation, ClassWriteUnconfirmed, ClassMisconfigured,
		ClassTokenNotSet, ClassTokenUnreadable, ClassSecretsUnavailable, ClassNativeBoardFailed, ClassInternal,
		ClassContractUnconfirmed, ClassProjectUnavailable, ClassBoardUnavailable,
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("classes = %v, want %v", got, want)
	}
}

func TestStats_MovedIsTheSumOfTheThreeKinds(t *testing.T) {
	s := Stats{MovedToCard: 1, MovedToWeeek: 2, Reopened: 4}
	if s.Moved() != 7 {
		t.Fatalf("moved = %d", s.Moved())
	}
}

func TestNew_RefusesAMissingDependency(t *testing.T) {
	h := newHarness(t)
	good := Deps{
		Store: h.store, Native: h.board, Tokens: h.tm,
		NewClient: func(token.Opener) client.ProjectAPI { return nil },
	}
	if _, err := New(good); err != nil {
		t.Fatalf("New with every dependency: %v", err)
	}
	for name, mod := range map[string]func(*Deps){
		"store":  func(d *Deps) { d.Store = nil },
		"native": func(d *Deps) { d.Native = nil },
		"tokens": func(d *Deps) { d.Tokens = nil },
		"client": func(d *Deps) { d.NewClient = nil },
	} {
		d := good
		mod(&d)
		if _, err := New(d); err == nil {
			t.Errorf("New without the %s succeeded", name)
		}
	}
}
