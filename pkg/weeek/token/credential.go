package token

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// DefaultAPIHost is the host of the WEEEK API (the read address of FT-3). The
// lock of a record saved without a base-address override carries it.
const DefaultAPIHost = "api.weeek.net"

// maxRedirects bounds the hops CheckRedirect lets through inside the lock.
const maxRedirects = 10

// Credential is an opened token: the value held in memory for the time of ONE
// request, together with the lock of the record it came from. It is the only
// way the value leaves the package, and it refuses to print: every fmt verb,
// JSON and text encoding renders a fixed marker, so an accidental `%v` or
// `json.Marshal` of a struct that holds one leaks nothing (rule З3).
//
// The lock rides with the value: AuthorizeRequest is the one place the
// `Authorization` header is set, and it sets it only for a request whose
// host is inside the lock (rule З9).
type Credential struct {
	value string
	hosts []string
	stamp string
}

const credentialMarker = "WEEEK token (redacted)"

// Value returns the token. Use it only to build the Authorization header of
// an outgoing request to the host under the lock — AuthorizeRequest does
// that — and never put it into a log, an error, an event or a response.
func (c Credential) Value() string { return c.value }

// Hosts returns a copy of the lock the record carries.
func (c Credential) Hosts() []string { return append([]string(nil), c.hosts...) }

// String renders a fixed marker, never the value.
func (c Credential) String() string { return credentialMarker }

// GoString renders a fixed marker for %#v.
func (c Credential) GoString() string { return credentialMarker }

// Format renders a fixed marker for every fmt verb (%v, %+v, %s, %q, %x…).
func (c Credential) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(credentialMarker)) }

// MarshalJSON renders a fixed marker, never the value.
func (c Credential) MarshalJSON() ([]byte, error) { return []byte(`"` + credentialMarker + `"`), nil }

// MarshalText renders a fixed marker, never the value.
func (c Credential) MarshalText() ([]byte, error) { return []byte(credentialMarker), nil }

// CheckURL applies the outgoing-address lock to a request URL. Rules, in the
// order of the token spec ("Замок исходящего адреса"):
//
//  2. the host must equal a host of the lock or lie under it (parent-domain
//     match; case, a trailing dot and the port are ignored), else
//     ErrAddressMismatch;
//  4. the scheme must be https; http is allowed only for a loopback address
//     (localhost, 127.0.0.0/8, ::1), which the test fakes need, else
//     ErrClientMisconfigured.
//
// A record with an empty lock matches nothing (fail closed).
func (c Credential) CheckURL(u *url.URL) error {
	if u == nil || u.Hostname() == "" {
		return ErrClientMisconfigured
	}
	host := canonicalHost(u.Hostname())
	if !hostCovered(c.hosts, host) {
		return ErrAddressMismatch
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(host) {
			return nil
		}
	}
	return ErrClientMisconfigured
}

// AuthorizeRequest sets `Authorization: Bearer <token>` on req after the lock
// accepted its URL. On a refusal nothing is set and the request must not be
// sent. The request URL must be built from the client's base address and its
// own paths only: an address that came out of a WEEEK response (a link in a
// task) is not a request address, and this refuses it anyway when its host is
// outside the lock.
func (c Credential) AuthorizeRequest(req *http.Request) error {
	if req == nil {
		return ErrClientMisconfigured
	}
	if err := c.CheckURL(req.URL); err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.value)
	return nil
}

// CheckRedirect is an http.Client.CheckRedirect: a redirect to a host outside
// the lock is not followed (the Authorization header never goes there, and
// the call ends with ErrAddressMismatch); a redirect inside the lock is
// followed up to ten hops.
func (c Credential) CheckRedirect(req *http.Request, via []*http.Request) error {
	if err := c.CheckURL(req.URL); err != nil {
		return err
	}
	if len(via) >= maxRedirects {
		return http.ErrUseLastResponse
	}
	return nil
}

// canonicalHost lower-cases a host name and drops a trailing dot, the port and
// IPv6 brackets, so lock comparisons are stable.
func canonicalHost(h string) string {
	h = strings.TrimSpace(strings.ToLower(h))
	if strings.HasPrefix(h, "[") {
		if i := strings.Index(h, "]"); i >= 0 {
			return strings.TrimSuffix(h[1:i], ".")
		}
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.TrimSuffix(h, ".")
}

// hostCovered is the general iterion rule for a secret's `allowed_hosts`:
// the exact host, or a parent domain of it ("weeek.net" permits
// "api.weeek.net"). Unlike the general rule, an EMPTY list matches nothing.
func hostCovered(hosts []string, host string) bool {
	if host == "" {
		return false
	}
	for _, h := range hosts {
		p := canonicalHost(h)
		if p == "" {
			continue
		}
		if p == host || strings.HasSuffix(host, "."+p) {
			return true
		}
	}
	return false
}

func isLoopbackHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// HostOf returns the lock host of an API base address: the host of the URL,
// lower-cased, without port. It is what a record is locked to when the token
// is saved (the process-configured override, or DefaultAPIHost).
func HostOf(baseURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Hostname() == "" {
		return "", ErrClientMisconfigured
	}
	return canonicalHost(u.Hostname()), nil
}
