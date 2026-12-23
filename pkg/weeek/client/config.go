package client

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// EnvAPIURL is the one override of the base address: a process-wide
	// variable for a test server or an internal WEEEK mirror. Its name ends
	// in _URL, so a project `.env` cannot set it.
	EnvAPIURL = "ITERION_WEEEK_API_URL"
	// EnvRequestTimeout is the one override of the request timeout, in whole
	// seconds from 1 to 600.
	EnvRequestTimeout = "ITERION_WEEEK_REQUEST_TIMEOUT_SECONDS"
	// EnvReadConcurrency is the number of read requests the client may have in
	// flight: a whole number of at least 1, 1 by default (strictly one request
	// at a time, as in v1). Writes are always alone. There is no upper bound.
	EnvReadConcurrency = "ITERION_WEEEK_READ_CONCURRENCY"

	// DefaultBaseURL is the base address of the WEEEK API.
	DefaultBaseURL = "https://api.weeek.net/public/v1"
	// DefaultTimeout is the timeout of one request.
	DefaultTimeout = 30 * time.Second
	// DefaultPageSize is the page size of the task list (FT-16).
	DefaultPageSize = 100

	minTimeoutSeconds = 1
	maxTimeoutSeconds = 600
)

// ParseBaseURL applies the rules of the base-address override to the value of
// ITERION_WEEEK_API_URL. An empty value (after trimming) is the default
// address. Otherwise: an absolute URL without user and password, query and
// fragment; https, or http for a loopback host only; the path is part of the
// address and a trailing slash is dropped. It reports whether the value is an
// override (an override lifts the private-address guard, the default does
// not).
func ParseBaseURL(raw string) (base *url.URL, override bool, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		u, _ := url.Parse(DefaultBaseURL)
		return u, false, nil
	}
	if strings.ContainsAny(raw, "?#") {
		return nil, true, errBaseURL
	}
	u, perr := url.Parse(raw)
	if perr != nil || !u.IsAbs() || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return nil, true, errBaseURL
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return nil, true, errBaseURL
		}
	default:
		return nil, true, errBaseURL
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u, true, nil
}

// ParseTimeout applies the rules of the timeout override to the value of
// ITERION_WEEEK_REQUEST_TIMEOUT_SECONDS: empty is "not set" (ok = false);
// otherwise a whole number of seconds from 1 to 600.
func ParseTimeout(raw string) (d time.Duration, set bool, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false, nil
	}
	if !isDigits(raw) || len(raw) > 4 {
		return 0, true, errTimeout
	}
	n, perr := strconv.Atoi(raw)
	if perr != nil || n < minTimeoutSeconds || n > maxTimeoutSeconds {
		return 0, true, errTimeout
	}
	return time.Duration(n) * time.Second, true, nil
}

// ParseReadConcurrency applies the rules of ITERION_WEEEK_READ_CONCURRENCY:
// empty is "not set" (1); otherwise a whole number of at least 1 written with
// digits. A value that does not fit an int is not an error: the bound is the
// largest int.
func ParseReadConcurrency(raw string) (n int, set bool, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 1, false, nil
	}
	if !isDigits(raw) {
		return 0, true, errReadConcurrency
	}
	v, perr := strconv.Atoi(raw)
	if perr != nil {
		if ne, ok := perr.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return int(^uint(0) >> 1), true, nil
		}
		return 0, true, errReadConcurrency
	}
	if v < 1 {
		return 0, true, errReadConcurrency
	}
	return v, true, nil
}

type configError string

func (e configError) Error() string { return string(e) }

const (
	errBaseURL configError = ReasonBaseURL
	errTimeout configError = ReasonTimeout

	errReadConcurrency configError = ReasonReadConcurrency
)

func isLoopbackHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
