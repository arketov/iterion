package ops

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/reconcile"
	"github.com/arketov/iterion/pkg/weeek/token"
)

var (
	bg = context.Background()
	t0 = time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
)

// The readout of the health is the first condition that holds, top to bottom
// (architecture spec, "Показания здоровья"): the degradation is not one.
func TestHealthOf_TheFirstConditionThatHoldsTopToBottom(t *testing.T) {
	pass := &binding.LastPass{Outcome: binding.OutcomeOK}
	for name, c := range map[string]struct {
		b    binding.Binding
		want string
	}{
		"off":                           {binding.Binding{}, HealthDisabled},
		"off wins over a suspension":    {binding.Binding{SuspendedReason: binding.SuspendedToken}, HealthDisabled},
		"suspended":                     {binding.Binding{Enabled: true, SuspendedReason: binding.SuspendedProjectUnavailable, LastSyncedAt: t0, LastPass: pass}, HealthSuspended},
		"suspended wins over an error":  {binding.Binding{Enabled: true, SuspendedReason: binding.SuspendedToken, FailureStreak: 3}, HealthSuspended},
		"never passed":                  {binding.Binding{Enabled: true}, HealthWaiting},
		"watermark never, old result":   {binding.Binding{Enabled: true, LastPass: pass}, HealthWaiting},
		"claimed, no result yet":        {binding.Binding{Enabled: true, LastSyncedAt: t0}, HealthWaiting},
		"waiting wins over a streak":    {binding.Binding{Enabled: true, FailureStreak: 2}, HealthWaiting},
		"a streak":                      {binding.Binding{Enabled: true, LastSyncedAt: t0, LastPass: pass, FailureStreak: 1}, HealthPassError},
		"ok":                            {binding.Binding{Enabled: true, LastSyncedAt: t0, LastPass: pass}, HealthOK},
		"partial":                       {binding.Binding{Enabled: true, LastSyncedAt: t0, LastPass: &binding.LastPass{Outcome: binding.OutcomePartial}}, HealthPartial},
		"a streak wins over partial":    {binding.Binding{Enabled: true, LastSyncedAt: t0, LastPass: &binding.LastPass{Outcome: binding.OutcomePartial}, FailureStreak: 1}, HealthPassError},
		"a degradation is not a health": {binding.Binding{Enabled: true, LastSyncedAt: t0, LastPass: pass, Degraded: &binding.Degraded{Rows: []binding.DegradedRow{{List: binding.ListImportRules, State: "inbox", ColumnName: "Todo", Reason: binding.DegradedStateMissing}}}}, HealthOK},
	} {
		if got := HealthOf(c.b); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// The kind of link the count of the refused moves looks for is the one the pass
// writes.
func TestLinkKind_IsTheOneThePassWrites(t *testing.T) {
	if linkKind != reconcile.LinkKind {
		t.Fatalf("the count looks for %q, the pass writes %q", linkKind, reconcile.LinkKind)
	}
}

// The budget of an operator request is the timeout of one request of the client
// plus 15 seconds: 45 by default, following the variable of the process.
func TestBudget_IsTheClientTimeoutPlusFifteenSeconds(t *testing.T) {
	env := map[string]string{}
	o, err := New(Deps{Bindings: binding.NewMemoryStore(), Client: client.Options{Env: func(k string) string { return env[k] }}})
	if err != nil {
		t.Fatal(err)
	}
	if got := o.budget(); got != 45*time.Second {
		t.Fatalf("default budget %v, want 45s", got)
	}
	env[client.EnvRequestTimeout] = "10"
	if got := o.budget(); got != 25*time.Second {
		t.Fatalf("with a timeout of 10 s the budget is %v, want 25s", got)
	}
	env[client.EnvRequestTimeout] = "banana"
	if got := o.budget(); got != 45*time.Second {
		t.Fatalf("an invalid variable must not change the budget: %v", got)
	}
}

// The token is locked to the host of the address in effect: the default host,
// or the host of the override of the process.
func TestAPIHost_FollowsTheAddressInEffect(t *testing.T) {
	env := map[string]string{}
	o, _ := New(Deps{Bindings: binding.NewMemoryStore(), Client: client.Options{Env: func(k string) string { return env[k] }}})
	if got := o.apiHost(); got != token.DefaultAPIHost {
		t.Fatalf("default host %q", got)
	}
	env[client.EnvAPIURL] = "http://127.0.0.1:8123/public/v1"
	if got := o.apiHost(); got != "127.0.0.1" {
		t.Fatalf("override host %q", got)
	}
}

// The end of the budget is the error of an unavailable WEEEK; a cancellation of
// the caller and any other error stay as they are.
func TestDeadline_TheEndOfTheBudgetIsAnUnavailableWEEEK(t *testing.T) {
	o, _ := New(Deps{Bindings: binding.NewMemoryStore()})
	expired, cancel := context.WithTimeout(bg, time.Nanosecond)
	defer cancel()
	<-expired.Done()
	if got := o.deadline(expired, context.DeadlineExceeded); !client.IsClass(got, client.ClassUnavailable) {
		t.Fatalf("a spent budget gave %v", got)
	}
	other := errors.New("other")
	if got := o.deadline(expired, other); got != other {
		t.Fatalf("another error changed: %v", got)
	}
	live, stop := context.WithCancel(bg)
	stop()
	if got := o.deadline(live, context.Canceled); !errors.Is(got, context.Canceled) {
		t.Fatalf("a cancellation changed: %v", got)
	}
}

// ФТ-1: nothing of the operations that do not read WEEEK builds a client —
// the state, the enable, the disable and the delete — and constructing them
// builds none either.
func TestOperations_ThatDoNotReadWEEEKBuildNoClient(t *testing.T) {
	built := 0
	store := binding.NewMemoryStore()
	board, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	o, err := New(Deps{
		Bindings: store,
		Boards:   func(string) native.BoardStore { return board },
		NewClient: func(token.Opener) client.ProjectAPI {
			built++
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(bg, "k", binding.Settings{ProjectID: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.State(bg, "k"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := o.Enable(bg, "k"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := o.Disable(bg, "k"); err != nil {
		t.Fatal(err)
	}
	// With no secret store the delete reports it and still builds no client.
	_, _ = o.Delete(bg, "k")
	if built != 0 {
		t.Fatalf("%d clients were built", built)
	}
}

// A binding that does not exist is the typed error the REST maps to its code,
// for every operation that needs one.
func TestOperations_ANonexistentBindingIsTheTypedError(t *testing.T) {
	o, _ := New(Deps{Bindings: binding.NewMemoryStore()})
	if _, _, err := o.Enable(bg, "nobody"); !errors.Is(err, binding.ErrNotFound) {
		t.Errorf("enable: %v", err)
	}
	if _, _, err := o.Disable(bg, "nobody"); !errors.Is(err, binding.ErrNotFound) {
		t.Errorf("disable: %v", err)
	}
	if _, _, err := o.Update(bg, "nobody", Settings{ProjectID: 1, IntervalSeconds: 120}); !errors.Is(err, binding.ErrNotFound) {
		t.Errorf("update: %v", err)
	}
	doc, err := o.State(bg, "nobody")
	if err != nil || doc.Binding != nil {
		t.Errorf("the state of nobody: %+v %v", doc, err)
	}
}

// Settings that break a rule of the record are refused before anything is read
// and nothing is written; an interval of 0 is not the default here: the caller
// that means "not set" sends the default itself.
func TestCreate_SettingsThatBreakARuleWriteNothing(t *testing.T) {
	store := binding.NewMemoryStore()
	o, err := New(Deps{Bindings: store, NewClient: func(token.Opener) client.ProjectAPI {
		t.Error("a client was built for settings the first layer refuses")
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	for code, s := range map[string]Settings{
		binding.ViolationProjectIDInvalid: {IntervalSeconds: 120},
		binding.ViolationIntervalTooShort: {ProjectID: 1},
	} {
		_, _, err = o.Create(bg, "k", s)
		var ve *binding.ValidationError
		if !errors.As(err, &ve) || !ve.Has(code) {
			t.Errorf("error = %v, want %s", err, code)
		}
	}
	if _, err := store.Get(bg, "k"); !errors.Is(err, binding.ErrNotFound) {
		t.Fatalf("a record was written: %v", err)
	}
}

// The time of the document is RFC 3339 in UTC with milliseconds, whatever the
// zone of the record.
func TestStamp_IsRFC3339UTCWithMilliseconds(t *testing.T) {
	zone := time.FixedZone("x", 3*3600)
	got := stamp(time.Date(2026, 3, 1, 13, 0, 0, 7_000_000, zone))
	if got != "2026-03-01T10:00:00.007Z" {
		t.Fatalf("%q", got)
	}
	if stamp(time.Time{}) != "" {
		t.Fatal("the zero time is not empty")
	}
}
