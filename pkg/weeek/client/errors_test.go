package client_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/arketov/iterion/pkg/secure/httpdial"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// ---- Errors of HTTP (client spec, "Сценарии ошибок HTTP")

func TestErrors_TheClassFollowsTheStatusAndTheClientStopsAfterTheFirstError(t *testing.T) {
	for _, c := range []struct {
		status int
		class  client.Class
	}{
		{401, client.ClassTokenRejected},
		{403, client.ClassForbidden},
		{404, client.ClassNotFound},
		{408, client.ClassUnavailable},
		{422, client.ClassRequestRejected},
		{400, client.ClassRequestRejected},
		{429, client.ClassRateLimited},
		{500, client.ClassUnavailable},
		{502, client.ClassUnavailable},
		{503, client.ClassUnavailable},
		{301, client.ClassContractViolation},
		{302, client.ClassContractViolation},
	} {
		t.Run(fmt.Sprint(c.status), func(t *testing.T) {
			f := newFixture(t, 1)
			f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 1, Action: weeektest.Respond(c.status, `{"success":false}`)})
			cl := f.client()
			_, err := cl.Projects(ctx)
			ce := requireClass(t, err, c.class)
			if ce.Status != c.status || ce.Call != "GET /tm/projects" {
				t.Fatalf("error = %+v", ce)
			}
			// After the first error no call is accepted and none is sent.
			if _, err2 := cl.Projects(ctx); err2 != err {
				t.Fatalf("the second call answered %v", err2)
			}
			if _, err2 := cl.ProjectSnapshot(ctx, pid, false); err2 != err {
				t.Fatalf("the snapshot answered %v", err2)
			}
			if n := len(f.w.Log()); n != 1 {
				t.Fatalf("%d requests after the error, want 1", n)
			}
		})
	}
}

func TestErrors_ASuccessFalseOnAReadIsAFailureOfWEEEK(t *testing.T) {
	f := newFixture(t, 1)
	f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(200, `{"success":false,"message":"no"}`)})
	_, err := f.client().Projects(ctx)
	requireClass(t, err, client.ClassRefused)
}

func TestErrors_ABodyThatBreaksTheParsingRulesIsAContractViolationOfTheCall(t *testing.T) {
	for _, body := range []string{``, `not json`, `[]`, `{"projects":[]}`, `{"success":"yes","projects":[]}`, `{"success":true}`, `{"success":true,"projects":3}`} {
		f := newFixture(t, 1)
		f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(200, body)})
		_, err := f.client().Projects(ctx)
		ce := requireClass(t, err, client.ClassContractViolation)
		if ce.Call != "GET /tm/projects" {
			t.Fatalf("%q: call %q", body, ce.Call)
		}
	}
}

func TestErrors_ARedirectIsNeverFollowedAndTheTokenNeverReachesTheOtherHost(t *testing.T) {
	for _, status := range []int{301, 302, 307, 308} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			other := newFixture(t, 0)
			f := newFixture(t, 1)
			f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(status, "", "Location", other.srv.URL()+"/tm/projects")})
			cl := f.client()
			_, err := cl.Projects(ctx)
			requireClass(t, err, client.ClassContractViolation)
			if n := len(other.w.Log()); n != 0 {
				t.Fatalf("the other host received %d request(s): the redirect was followed", n)
			}
			if got := cl.Counters().Total(); got != 1 {
				t.Fatalf("%d requests", got)
			}
		})
	}
}

// The wait hint: seconds, an HTTP date, zero and rubbish; named only for the
// valid ones, on a 429 and on a 5xx. The pass stops at the error either way.
func TestErrors_TheWaitHintIsNamedOnlyForValidValuesOfRetryAfter(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, c := range []struct {
		name, header string
		status       int
		want         time.Duration
	}{
		{"429 seconds", "120", 429, 120 * time.Second},
		{"429 http date", now.Add(90 * time.Second).Format(http.TimeFormat), 429, 90 * time.Second},
		{"429 zero", "0", 429, 0},
		{"429 negative", "-3", 429, 0},
		{"429 rubbish", "soon", 429, 0},
		{"429 date in the past", now.Add(-time.Hour).Format(http.TimeFormat), 429, 0},
		{"429 over 31 days", "2678401", 429, 0},
		{"429 no header", "", 429, 0},
		{"503 seconds", "30", 503, 30 * time.Second},
		{"503 no header", "", 503, 0},
		{"502 http date", now.Add(2 * time.Minute).Format(http.TimeFormat), 502, 2 * time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, 1)
			var pairs []string
			if c.header != "" {
				pairs = []string{"Retry-After", c.header}
			}
			f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 1, Action: weeektest.Respond(c.status, "", pairs...)})
			cl := f.client(func(o *client.Options) { o.Now = func() time.Time { return now } })
			_, err := cl.Projects(ctx)
			ce := requireClass(t, err, map[int]client.Class{429: client.ClassRateLimited, 503: client.ClassUnavailable, 502: client.ClassUnavailable}[c.status])
			if ce.RetryAfter != c.want {
				t.Fatalf("hint %v, want %v", ce.RetryAfter, c.want)
			}
			if n := len(f.w.Log()); n != 1 {
				t.Fatalf("%d requests: the client did not stop", n)
			}
		})
	}
}

func TestErrors_ACutConnectionAndACutBodyAreUnavailableAndStopTheClient(t *testing.T) {
	for _, c := range []struct {
		name string
		act  weeektest.Action
	}{
		{"closed before the headers", weeektest.Abort(-1)},
		{"closed inside the body", weeektest.Abort(10)},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, 1)
			f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 1, Action: c.act})
			cl := f.client()
			_, err := cl.Projects(ctx)
			requireClass(t, err, client.ClassUnavailable)
			if _, err2 := cl.Projects(ctx); err2 != err {
				t.Fatalf("the next call answered %v", err2)
			}
			// Exactly one attempt: not even the transparent retry of net/http.
			if n := len(f.w.Log()); n != 1 {
				t.Fatalf("%d requests reached the server, want 1", n)
			}
		})
	}
}

func TestTimeout_AHangingAndASlowAnswerEndInUnavailableWithinTheTimeout(t *testing.T) {
	for _, c := range []struct {
		name string
		rule weeektest.Rule
	}{
		{"hang", weeektest.Rule{Path: "/tm/projects", Nth: 1, Action: weeektest.Hang()}},
		{"slower than the timeout", weeektest.Rule{Path: "/tm/projects", Nth: 1, Delay: 2 * time.Second}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, 1)
			f.w.AddRule(c.rule)
			cl := f.client(func(o *client.Options) { o.Timeout = 250 * time.Millisecond })
			start := time.Now()
			_, err := cl.Projects(ctx)
			requireClass(t, err, client.ClassUnavailable)
			if el := time.Since(start); el < 200*time.Millisecond || el > 1500*time.Millisecond {
				t.Fatalf("the call ended after %v, want about 250ms", el)
			}
			if n := len(f.w.Log()); n != 1 {
				t.Fatalf("%d requests: the call was retried", n)
			}
		})
	}
}

// The timeout override: 1 and 600 accepted, empty is the default, the wrong
// values are a misconfiguration of every call. The slow answer is cut by the
// value of the variable.
func TestTimeout_TheEnvironmentOverrideIsReadByTheClient(t *testing.T) {
	t.Run("a slow answer is cut by the value", func(t *testing.T) {
		f := newFixture(t, 1)
		f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 1, Delay: 1800 * time.Millisecond})
		cl := f.clientWith(f.tm, map[string]string{client.EnvRequestTimeout: "1"})
		start := time.Now()
		_, err := cl.Projects(ctx)
		requireClass(t, err, client.ClassUnavailable)
		if el := time.Since(start); el < 900*time.Millisecond || el > 1700*time.Millisecond {
			t.Fatalf("the call ended after %v, want about 1s", el)
		}
	})
	for _, v := range []string{"1", "600", "", "  "} {
		t.Run("accepted "+v, func(t *testing.T) {
			f := newFixture(t, 1)
			cl := f.clientWith(f.tm, map[string]string{client.EnvRequestTimeout: v})
			if _, err := cl.Projects(ctx); err != nil {
				t.Fatalf("value %q: %v", v, err)
			}
		})
	}
	for _, v := range []string{"0", "601", "abc", "-1", "1.5", "1e2"} {
		t.Run("refused "+v, func(t *testing.T) {
			f := newFixture(t, 1)
			cl := f.clientWith(f.tm, map[string]string{client.EnvRequestTimeout: v})
			for i := 0; i < 2; i++ {
				_, err := cl.Projects(ctx)
				ce := requireClass(t, err, client.ClassMisconfigured)
				if ce.Reason != client.ReasonTimeout || !strings.Contains(err.Error(), client.EnvRequestTimeout) {
					t.Fatalf("call %d: %v", i, err)
				}
			}
			if _, err := cl.ProjectSnapshot(ctx, pid, false); client.ErrorClass(err) != client.ClassMisconfigured {
				t.Fatalf("snapshot: %v", err)
			}
			if len(f.w.Log()) != 0 || cl.Counters().Total() != 0 {
				t.Fatal("a request left with a wrong timeout setting")
			}
		})
	}
}

// ---- Address and lock (client spec, "Сценарии структуры и адреса")

func TestBaseURL_AWrongOverrideIsAMisconfigurationOfEveryCallAndTheDefaultIsNotSubstituted(t *testing.T) {
	for _, bad := range []string{
		"ftp://127.0.0.1:1", "not a url", "https://user:pw@127.0.0.1:1/x", "https://127.0.0.1:1/x?a=1",
		"https://127.0.0.1:1/x#frag", "http://example.org/x", "http://10.1.2.3/x", "/relative",
	} {
		f := newFixture(t, 1)
		cl := client.New(f.tm, client.Options{Env: func(k string) string {
			if k == client.EnvAPIURL {
				return bad
			}
			return ""
		}})
		f.clients = append(f.clients, cl)
		t.Cleanup(cl.Close)
		for i := 0; i < 2; i++ {
			_, err := cl.Projects(ctx)
			ce := requireClass(t, err, client.ClassMisconfigured)
			if ce.Reason != client.ReasonBaseURL || !strings.Contains(err.Error(), client.EnvAPIURL) {
				t.Fatalf("%q call %d: %v", bad, i, err)
			}
		}
		if len(f.w.Log()) != 0 || cl.Counters().Total() != 0 {
			t.Fatalf("%q: a request left", bad)
		}
	}
}

// The token record is locked to the host it was saved for. A client whose
// effective base address is another host sends nothing.
func TestLock_ATokenSavedForAnotherHostIsNeverSent(t *testing.T) {
	f := newFixture(t, 1)
	other := weeektest.NewTokenManager(t, f.tok, "api.weeek.net")
	cl := f.clientWith(other, nil)
	for i := 0; i < 2; i++ {
		_, err := cl.Projects(ctx)
		ce := requireClass(t, err, client.ClassMisconfigured)
		if ce.Reason != client.ReasonLock || !errors.Is(err, token.ErrAddressMismatch) {
			t.Fatalf("call %d: reason %q, %v", i, ce.Reason, err)
		}
	}
	if len(f.w.Log()) != 0 || cl.Counters().Total() != 0 {
		t.Fatal("the token was sent to a host outside its lock")
	}
}

// On the default address the guard refuses a non-public destination before a
// packet leaves; the client reports a misconfiguration that names the variable
// to use on purpose, and does not count the request that never left.
func TestAddressGuard_ANonPublicHostOnTheDefaultAddressIsAMisconfigurationAndNothingLeaves(t *testing.T) {
	f := newFixture(t, 1)
	tm := weeektest.NewTokenManager(t, f.tok, "100.64.0.1")
	cl := client.New(tm, client.Options{Env: func(string) string { return "" }})
	t.Cleanup(cl.Close)
	u, _ := url.Parse("https://100.64.0.1:9/public/v1")
	cl.SetBaseURLForTest(u)
	_, err := cl.Projects(ctx)
	ce := requireClass(t, err, client.ClassMisconfigured)
	if ce.Reason != client.ReasonNotPublicHost || !strings.Contains(err.Error(), client.EnvAPIURL) || !errors.Is(err, httpdial.ErrNotPublic) {
		t.Fatalf("error = %v (reason %q)", err, ce.Reason)
	}
	if got := cl.Counters().Total(); got != 0 {
		t.Fatalf("a request that never left was counted: %d", got)
	}
	if _, err2 := cl.Projects(ctx); err2 != err {
		t.Fatalf("the client went on after the refusal: %v", err2)
	}
}

// A refusal to open the token is the business of the token package: it comes
// back as it is, no request leaves, nothing is counted, and the client is not
// stopped (the operator may save the token before the next call).
func TestToken_AFailureToOpenTheTokenIsReturnedAsItIsAndSendsNothing(t *testing.T) {
	f := newFixture(t, 1)
	if err := f.tm.Delete(ctx); err != nil {
		t.Fatal(err)
	}
	cl := f.client()
	_, err := cl.Projects(ctx)
	if !errors.Is(err, token.ErrNotSet) || client.ErrorClass(err) != "" {
		t.Fatalf("error = %v (class %q)", err, client.ErrorClass(err))
	}
	if len(f.w.Log()) != 0 || cl.Counters().Total() != 0 {
		t.Fatal("a request left without a token")
	}
	f.tm.Replace(t, f.tok)
	if _, err := cl.Projects(ctx); err != nil {
		t.Fatalf("after the token was saved: %v", err)
	}
}

// The token is opened per request: a replacement between the requests of one
// client takes effect on the next request, and the server sees both values in
// order.
func TestToken_AReplacementBetweenRequestsIsUsedByTheNextRequest(t *testing.T) {
	f := newFixture(t, 1)
	fresh := weeektest.RandomToken(t)
	f.w.AcceptToken(fresh, "new")
	f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 1, After: func(*weeektest.World) {
		_ = f.tm.Save(ctx, token.SaveInput{Value: fresh, APIHost: f.srv.Host()})
	}})
	cl := f.client()
	if _, err := cl.Projects(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Projects(ctx); err != nil {
		t.Fatal(err)
	}
	log := f.w.Log()
	if log[0].Token != "old" || log[1].Token != "new" {
		t.Fatalf("labels = %s, %s", log[0].Token, log[1].Token)
	}
}

// A 401 stops the client and is reported as "token not accepted". The pass
// decides about suspending by rereading the record (token.Unchanged): the
// record changed during the request - an error without suspension; it did not
// - the suspension. The next pass uses the new token and succeeds.
func TestToken_A401AfterAReplacementIsTokenRejectedAndTheRecordShowsItChanged(t *testing.T) {
	rec := func(f *fixture) (*recordingOpener, *client.Client) {
		ro := &recordingOpener{Opener: f.tm}
		return ro, f.clientWith(ro, nil)
	}
	t.Run("record not changed", func(t *testing.T) {
		f := newFixture(t, 1)
		f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 1, Action: weeektest.Respond(401, `{"success":false}`)})
		ro, cl := rec(f)
		_, err := cl.Projects(ctx)
		requireClass(t, err, client.ClassTokenRejected)
		if same, err := f.tm.Unchanged(ctx, ro.last); err != nil || !same {
			t.Fatalf("the record is reported changed: %v, %v", same, err)
		}
	})
	t.Run("record replaced while the request was in flight", func(t *testing.T) {
		f := newFixture(t, 1)
		fresh := weeektest.RandomToken(t)
		f.w.AcceptToken(fresh, "new")
		f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 1,
			Before: func(*weeektest.World) { _ = f.tm.Save(ctx, token.SaveInput{Value: fresh, APIHost: f.srv.Host()}) },
			Action: weeektest.Respond(401, `{"success":false}`)})
		ro, cl := rec(f)
		_, err := cl.Projects(ctx)
		requireClass(t, err, client.ClassTokenRejected)
		if same, err := f.tm.Unchanged(ctx, ro.last); err != nil || same {
			t.Fatalf("a replaced record is reported unchanged: %v, %v", same, err)
		}
		// The next pass opens the new token and goes through.
		if _, err := f.client().Projects(ctx); err != nil {
			t.Fatalf("the next client with the new token: %v", err)
		}
		log := f.w.Log()
		if log[len(log)-1].Token != "new" {
			t.Fatalf("the last request carried the %q token", log[len(log)-1].Token)
		}
	})
}

type recordingOpener struct {
	token.Opener
	last token.Credential
}

func (r *recordingOpener) Open(c context.Context) (token.Credential, error) {
	cred, err := r.Opener.Open(c)
	if err == nil {
		r.last = cred
	}
	return cred, err
}

func TestToken_ATokenTheServerDoesNotKnowIsRejectedOnTheFirstCall(t *testing.T) {
	f := newFixture(t, 1)
	f.w.RevokeToken(f.tok)
	cl := f.client()
	_, err := cl.ProjectSnapshot(ctx, pid, false)
	requireClass(t, err, client.ClassTokenRejected)
	if n := len(f.w.Log()); n != 1 {
		t.Fatalf("%d requests after the 401", n)
	}
	if f.w.Log()[0].Token != weeektest.LabelForeign {
		t.Fatalf("label %q", f.w.Log()[0].Token)
	}
}

// ---- Cancellation is not an error of WEEEK

func TestCancellation_AClosedContextIsNotAnErrorOfWEEEKAndDoesNotStopTheClient(t *testing.T) {
	t.Run("before the call", func(t *testing.T) {
		f := newFixture(t, 1)
		cl := f.client()
		c, cancel := context.WithCancel(ctx)
		cancel()
		_, err := cl.Projects(c)
		if !errors.Is(err, context.Canceled) || client.ErrorClass(err) != "" {
			t.Fatalf("error = %v", err)
		}
		if cl.Counters().Total() != 0 || len(f.w.Log()) != 0 {
			t.Fatal("a request left for a closed context")
		}
		if _, err := cl.Projects(ctx); err != nil {
			t.Fatalf("the client stopped after a cancellation: %v", err)
		}
	})
	t.Run("in flight", func(t *testing.T) {
		f := newFixture(t, 1)
		f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 1, Action: weeektest.Hang()})
		cl := f.client()
		c, cancel := context.WithCancel(ctx)
		time.AfterFunc(150*time.Millisecond, cancel)
		_, err := cl.Projects(c)
		if !errors.Is(err, context.Canceled) || client.ErrorClass(err) != "" {
			t.Fatalf("error = %v", err)
		}
		if _, err := cl.Projects(ctx); err != nil {
			t.Fatalf("the client stopped after a cancellation: %v", err)
		}
	})
}

// ---- Parallelism and counters

// At most one request in flight: six goroutines on one client never overlap
// at the server. The control proves the measure: two clients with the same
// token do overlap.
func TestConcurrency_OneClientNeverHasMoreThanOneRequestInFlight(t *testing.T) {
	f := newFixture(t, 1)
	f.w.SetDelay(25 * time.Millisecond)
	cl := f.client()
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := cl.Projects(ctx)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if m := f.w.MaxConcurrent(); m != 1 {
		t.Fatalf("MaxConcurrent = %d, want 1", m)
	}
	if got := cl.Counters().Structure; got != 6 {
		t.Fatalf("%d requests, want 6", got)
	}
}

func TestConcurrency_TwoClientsOfOneTokenDoOverlapAtTheServer(t *testing.T) {
	f := newFixture(t, 1)
	f.w.SetDelay(150 * time.Millisecond)
	a, b := f.client(), f.client()
	f.limit = 2 // the two clients run side by side
	var wg sync.WaitGroup
	for _, c := range []*client.Client{a, b} {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = c.Projects(ctx) }()
	}
	wg.Wait()
	if m := f.w.MaxConcurrent(); m < 2 {
		t.Fatalf("MaxConcurrent = %d: the measure cannot see an overlap", m)
	}
}

// The counters of the client, of the process and the journal of the server say
// the same: a failed request is counted, a request that did not leave is not.
// A cut answer of a write is an error of the level "task": it is counted and
// stops nothing; the error of the level "pass" stops the client, and the call
// it refuses is not sent and not counted.
func TestCounters_TheClientTheProcessAndTheServerAgree(t *testing.T) {
	before := client.ProcessCounters()
	f := newFixture(t, 120)
	f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/complete", Nth: 1, Action: weeektest.Abort(-1)})
	f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 2, Action: weeektest.Abort(-1)})
	f.oneBoard()
	cl := f.client()
	if got := client.ProcessCounters(); got != before {
		t.Fatalf("creating a client counted requests: %+v -> %+v", before, got)
	}
	if _, err := cl.ProjectSnapshot(ctx, pid, false); err != nil {
		t.Fatal(err)
	}
	if err := cl.MoveToColumn(ctx, 1, colDone); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Confirm(ctx, 1, bid, client.Expect{Column: colDone}); err != nil {
		t.Fatal(err)
	}
	if err := cl.Complete(ctx, 2); err == nil { // the answer is cut: still counted
		t.Fatal("the cut answer was accepted")
	}
	if err := cl.Complete(ctx, 3); err != nil { // an error of a task stops nothing
		t.Fatal(err)
	}
	if _, err := cl.Projects(ctx); err == nil { // the answer is cut: an error of the pass
		t.Fatal("the cut answer was accepted")
	}
	if err := cl.Complete(ctx, 4); err == nil { // stopped: not sent, not counted
		t.Fatal("the stopped client accepted a call")
	}
	want := client.Counters{Structure: 5 + 1, Task: 1, Write: 3}
	if got := cl.Counters(); got != want {
		t.Fatalf("client counters %+v, want %+v", got, want)
	}
	if got := f.w.Counts(); got != want {
		t.Fatalf("journal %+v, want %+v", got, want)
	}
	if got := client.ProcessCounters().Sub(before); got != want {
		t.Fatalf("process counters moved by %+v, want %+v", got, want)
	}
}

// ---- No token anywhere in the text of an error

// The text of an error is a fixed template; the message of WEEEK goes to the
// log detail only, cleaned, cut to 200 characters and masked.
func TestErrorText_NeverCarriesTheTokenAndTheLogDetailIsCleanedAndMasked(t *testing.T) {
	f := newFixture(t, 1)
	long := strings.Repeat("y", 400)
	body := fmt.Sprintf(`{"success":false,"message":"bad token %s","errors":{"title":["empty \u0000 %s"],"a":"x","zlong":%q}}`, f.tok, f.tok, long)
	f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 1, Action: weeektest.Respond(422, body)})
	cl := f.client()
	_, err := cl.Projects(ctx)
	ce := requireClass(t, err, client.ClassRequestRejected)

	for what, text := range map[string]string{
		"Error()": err.Error(), "%v": fmt.Sprintf("%v", err), "%+v": fmt.Sprintf("%+v", ce), "%#v": fmt.Sprintf("%#v", ce),
	} {
		if weeektest.ContainsToken(text, f.tok) {
			t.Errorf("%s carries the token: %s", what, text)
		}
	}
	if strings.Contains(err.Error(), "bad token") || strings.Contains(err.Error(), "empty") {
		t.Fatalf("the message of WEEEK is in the text of the error: %s", err.Error())
	}
	detail := ce.LogDetail()
	if weeektest.ContainsToken(detail, f.tok) || !strings.Contains(detail, token.Mask) {
		t.Fatalf("the detail is not masked: %q", detail)
	}
	if !strings.Contains(detail, "a: x") || !strings.Contains(detail, "title: empty") {
		t.Fatalf("the detail lacks the names of the fields and their messages: %q", detail)
	}
	if utf8.RuneCountInString(detail) > 200 || strings.ContainsAny(detail, "\x00\n\r\t") {
		t.Fatalf("the detail is not cut or cleaned (%d characters): %q", utf8.RuneCountInString(detail), detail)
	}
}

// The negative control of the scan above: the scanner does find the token in
// text where it is.
func TestErrorText_TheScannerFindsATokenThatIsThere(t *testing.T) {
	tok := weeektest.RandomToken(t)
	for _, text := range []string{"x " + tok, fmt.Sprintf("%q", tok), `{"t":"` + tok + `"}`} {
		if !weeektest.ContainsToken(text, tok) {
			t.Errorf("the scanner missed the token in %q", text)
		}
	}
}

func TestErrorText_ATransportErrorTextAndHeadersAreNotCopied(t *testing.T) {
	f := newFixture(t, 1)
	f.w.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 1, Action: weeektest.Abort(-1)})
	_, err := f.client().Projects(ctx)
	ce := requireClass(t, err, client.ClassUnavailable)
	if ce.Unwrap() == nil {
		t.Fatal("the cause is not kept for the log")
	}
	text := err.Error()
	for _, leak := range []string{"127.0.0.1", "EOF", "Bearer", "Authorization", f.tok} {
		if strings.Contains(text, leak) {
			t.Fatalf("the text of the error carries %q: %s", leak, text)
		}
	}
}
