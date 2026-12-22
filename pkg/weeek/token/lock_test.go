package token

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/arketov/iterion/pkg/secrets"
)

// credentialFor saves a token locked to host and opens it.
func credentialFor(t *testing.T, host string) (Credential, string) {
	t.Helper()
	ctx := context.Background()
	m := mustManager(t, secrets.NewMemoryGenericSecretStore(), testSealer(t), LocalKey)
	tok := testToken(t)
	if err := m.Save(ctx, SaveInput{Value: tok, APIHost: host}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	cred, err := m.Open(ctx)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return cred, tok
}

func mustParse(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return u
}

// Rule 2: exact host or parent domain; case, port and a trailing dot are not
// considered.
func TestCheckURL_HostRule(t *testing.T) {
	cred, _ := credentialFor(t, "api.weeek.net")
	cases := []struct {
		url  string
		want error
	}{
		{"https://api.weeek.net/public/v1/ws", nil},
		{"https://API.Weeek.NET:443/public/v1/ws", nil},
		{"https://api.weeek.net./public/v1/ws", nil},
		{"https://sub.api.weeek.net/x", nil},
		{"https://weeek.net/x", ErrAddressMismatch},
		{"https://evil-api.weeek.net/x", ErrAddressMismatch},
		{"https://api.weeek.net.evil.example/x", ErrAddressMismatch},
		{"https://evil.example/x", ErrAddressMismatch},
	}
	for _, c := range cases {
		if err := cred.CheckURL(mustParse(t, c.url)); !errors.Is(err, c.want) && (c.want != nil || err != nil) {
			t.Errorf("CheckURL(%s) = %v, want %v", c.url, err, c.want)
		}
	}
}

// A lock on a parent domain covers its subdomains, as `allowed_hosts` does
// everywhere else.
func TestCheckURL_ParentDomainLock(t *testing.T) {
	cred, _ := credentialFor(t, "weeek.net")
	if err := cred.CheckURL(mustParse(t, "https://api.weeek.net/x")); err != nil {
		t.Fatalf("a subdomain of the locked domain: %v", err)
	}
}

// Rule 4: https only; http only for a loopback address.
func TestCheckURL_SchemeRule(t *testing.T) {
	api, _ := credentialFor(t, "api.weeek.net")
	if err := api.CheckURL(mustParse(t, "http://api.weeek.net/x")); !errors.Is(err, ErrClientMisconfigured) {
		t.Fatalf("http to a non-loopback host = %v, want ErrClientMisconfigured", err)
	}
	if err := api.CheckURL(mustParse(t, "ftp://api.weeek.net/x")); !errors.Is(err, ErrClientMisconfigured) {
		t.Fatalf("ftp = %v, want ErrClientMisconfigured", err)
	}
	for _, host := range []string{"localhost", "127.0.0.1", "127.9.8.7", "::1"} {
		cred, _ := credentialFor(t, host)
		u := "http://" + host + ":8080/x"
		if strings.Contains(host, ":") {
			u = "http://[" + host + "]:8080/x"
		}
		if err := cred.CheckURL(mustParse(t, u)); err != nil {
			t.Errorf("http to loopback %s = %v", host, err)
		}
	}
	if err := api.CheckURL(nil); !errors.Is(err, ErrClientMisconfigured) {
		t.Fatalf("a nil URL = %v", err)
	}
	if err := api.CheckURL(&url.URL{Path: "/relative"}); !errors.Is(err, ErrClientMisconfigured) {
		t.Fatalf("a URL without a host = %v", err)
	}
}

// A record with an empty lock (edited by hand) matches nothing.
func TestCheckURL_EmptyLockRefusesEverything(t *testing.T) {
	cred := Credential{value: "x"}
	if err := cred.CheckURL(mustParse(t, "https://api.weeek.net/x")); !errors.Is(err, ErrAddressMismatch) {
		t.Fatalf("empty lock = %v, want ErrAddressMismatch", err)
	}
}

func TestAuthorizeRequest_SetsBearerOnlyInsideTheLock(t *testing.T) {
	cred, tok := credentialFor(t, "api.weeek.net")
	req, _ := http.NewRequest(http.MethodGet, "https://api.weeek.net/public/v1/ws", nil)
	if err := cred.AuthorizeRequest(req); err != nil {
		t.Fatalf("AuthorizeRequest: %v", err)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer "+tok {
		t.Fatal("the Authorization header is not the bearer token")
	}
	out, _ := http.NewRequest(http.MethodGet, "https://evil.example/x", nil)
	if err := cred.AuthorizeRequest(out); !errors.Is(err, ErrAddressMismatch) {
		t.Fatalf("AuthorizeRequest outside the lock = %v", err)
	}
	if out.Header.Get("Authorization") != "" {
		t.Fatal("a refused request carries the Authorization header")
	}
	if err := cred.AuthorizeRequest(nil); !errors.Is(err, ErrClientMisconfigured) {
		t.Fatalf("AuthorizeRequest(nil) = %v", err)
	}
}

// foreign counts every request that reaches it and every one that carries an
// Authorization header: the "foreign host" of step 12.
type foreign struct {
	srv   *httptest.Server
	total atomic.Int64
	authd atomic.Int64
}

func newForeign(t *testing.T) *foreign {
	t.Helper()
	f := &foreign{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.total.Add(1)
		if r.Header.Get("Authorization") != "" {
			f.authd.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// URL returns the address of the foreign server under a host name that is
// outside any lock on 127.0.0.1 (the lock is checked before any dial, so the
// name never needs to resolve).
func (f *foreign) URL(path string) string {
	u := mustParseNoT(f.srv.URL)
	return "http://localhost:" + u.Port() + path
}

func mustParseNoT(s string) *url.URL { u, _ := url.Parse(s); return u }

// send does what a client does for one call: authorise the request against
// the lock, then send it with a redirect policy bound to the same lock.
func send(cred Credential, rawURL string) error {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	if err := cred.AuthorizeRequest(req); err != nil {
		return err
	}
	client := &http.Client{CheckRedirect: cred.CheckRedirect}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

// Step 12, case 1: the WEEEK fake answers with a redirect to the foreign
// host. The redirect is not followed; the foreign host gets 0 requests, 0 of
// them with an Authorization header.
func TestLock_RedirectToAForeignHostIsNotFollowed(t *testing.T) {
	f := newForeign(t)
	weeek := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, f.URL("/stolen"), http.StatusFound)
	}))
	defer weeek.Close()
	cred, _ := credentialFor(t, "127.0.0.1")

	err := send(cred, weeek.URL+"/public/v1/ws")
	if !errors.Is(err, ErrAddressMismatch) {
		t.Fatalf("a redirect off the lock = %v, want ErrAddressMismatch", err)
	}
	if f.total.Load() != 0 || f.authd.Load() != 0 {
		t.Fatalf("the foreign host received %d requests, %d with Authorization", f.total.Load(), f.authd.Load())
	}
}

// Step 12, case 2: a base-address override is active that was not active when
// the token was saved. The token saved for the real API is not sent to the
// override host; a token saved while the override was active is.
func TestLock_OverrideActiveAfterTheTokenWasSavedGetsNoRequest(t *testing.T) {
	f := newForeign(t)
	override := mustParseNoT(f.srv.URL)

	saved, err := HostOf("https://api.weeek.net/public/v1")
	if err != nil || saved != DefaultAPIHost {
		t.Fatalf("HostOf = %q, %v", saved, err)
	}
	cred, _ := credentialFor(t, saved)
	if err := send(cred, f.srv.URL+"/public/v1/ws"); !errors.Is(err, ErrAddressMismatch) {
		t.Fatalf("a token saved without the override, sent to the override = %v", err)
	}
	if f.total.Load() != 0 {
		t.Fatalf("the override host received %d requests", f.total.Load())
	}

	overrideHost, err := HostOf(override.String())
	if err != nil {
		t.Fatalf("HostOf(override): %v", err)
	}
	locked, tok := credentialFor(t, overrideHost)
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got <- r.Header.Get("Authorization") }))
	defer srv.Close()
	if err := send(locked, srv.URL+"/public/v1/ws"); err != nil {
		t.Fatalf("a token saved under the override, sent to it = %v", err)
	}
	if <-got != "Bearer "+tok {
		t.Fatal("the override host did not get the bearer token of a token locked to it")
	}
}

// Step 12, case 3: a task's data carries a link to the foreign host. A
// request address built from a response is refused; the foreign host gets 0
// requests. The negative control proves the counter counts.
func TestLock_AddressFromATaskIsNotARequestAddress(t *testing.T) {
	f := newForeign(t)
	cred, _ := credentialFor(t, "127.0.0.1")
	link := f.URL("/attachment")

	if err := send(cred, link); !errors.Is(err, ErrAddressMismatch) {
		t.Fatalf("a link out of task data = %v, want ErrAddressMismatch", err)
	}
	if f.total.Load() != 0 {
		t.Fatalf("the foreign host received %d requests", f.total.Load())
	}

	// Negative control: an unguarded request reaches the foreign host and is
	// counted, so a zero above is evidence and not a broken counter.
	resp, err := http.Get(f.srv.URL)
	if err != nil {
		t.Fatalf("control request: %v", err)
	}
	_ = resp.Body.Close()
	if f.total.Load() != 1 {
		t.Fatalf("the control request was not counted: %d", f.total.Load())
	}
}

// A redirect inside the lock is followed; the chain stops at ten requests.
func TestCheckRedirect_FollowsInsideTheLockAndStopsAtTenRequests(t *testing.T) {
	cred, _ := credentialFor(t, "127.0.0.1")
	var hops atomic.Int64
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hops.Add(1)
		http.Redirect(w, r, srv.URL+"/again", http.StatusFound)
	}))
	defer srv.Close()
	if err := send(cred, srv.URL+"/start"); err != nil {
		t.Fatalf("an endless redirect inside the lock = %v", err)
	}
	if hops.Load() != maxRedirects {
		t.Fatalf("%d requests for an endless redirect, want %d", hops.Load(), maxRedirects)
	}
}
