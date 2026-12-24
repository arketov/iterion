package weeektest

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// APIPrefix is the path the fake serves the API under, as WEEEK does
// (https://api.weeek.net/public/v1): a client that drops the path of its base
// address reaches an unknown route.
const APIPrefix = "/public/v1"

// Server is the HTTP view of a World: a test server on the loopback.
type Server struct {
	World *World
	ts    *httptest.Server
	done  chan struct{}
}

// NewServer starts the fake on a free loopback port and stops it when the
// test ends.
func NewServer(t testing.TB, w *World) *Server {
	t.Helper()
	s := &Server{World: w, done: make(chan struct{})}
	s.ts = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

// Close stops the server; a request that hangs is released.
func (s *Server) Close() {
	select {
	case <-s.done:
		return
	default:
		close(s.done)
	}
	s.ts.CloseClientConnections()
	s.ts.Close()
}

// URL is the base address of the API: what ITERION_WEEEK_API_URL is set to.
func (s *Server) URL() string { return s.ts.URL + APIPrefix }

// Host is the host of the base address, which a token record is locked to.
func (s *Server) Host() string {
	u, _ := url.Parse(s.ts.URL)
	return u.Hostname()
}

// Port is the port of the server.
func (s *Server) Port() string {
	_, p, _ := net.SplitHostPort(strings.TrimPrefix(s.ts.URL, "http://"))
	return p
}

// Setenv points the client at the server for the test: it sets
// ITERION_WEEEK_API_URL and restores it when the test ends. A test that uses
// it must not run in parallel (the variable is one per process).
func (s *Server) Setenv(t testing.TB) {
	t.Helper()
	t.Setenv(client.EnvAPIURL, s.URL())
}

func (s *Server) handle(rw http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	path := r.URL.Path
	if rest, ok := strings.CutPrefix(path, APIPrefix); ok && (rest == "" || strings.HasPrefix(rest, "/")) {
		path = rest
	} else {
		// Outside the API prefix: a route the fake does not reproduce.
		path = "/outside-api-prefix" + path
	}
	var tok string
	auth, hasAuth := r.Header["Authorization"]
	if hasAuth && len(auth) > 0 {
		tok, _ = strings.CutPrefix(auth[0], "Bearer ")
	}
	rp := s.World.Serve(Req{Method: r.Method, Path: path, Query: r.URL.Query(), Body: body, Token: tok, HasAuth: hasAuth})
	// Done runs before the connection is closed on a cut or a hang, so the
	// next request of a client that saw the cut is not counted as concurrent.
	finished := false
	finish := func() {
		if !finished {
			finished = true
			s.World.Done(rp)
		}
	}
	defer finish()

	if rp.Delay > 0 {
		select {
		case <-time.After(rp.Delay):
		case <-r.Context().Done():
			return
		case <-s.done:
			return
		}
	}
	if rp.Hang {
		select {
		case <-r.Context().Done():
		case <-s.done:
		}
		finish()
		panic(http.ErrAbortHandler)
	}
	if rp.Abort {
		finish()
		s.abort(rw, rp)
		return
	}
	for k, vs := range rp.Header {
		for _, v := range vs {
			rw.Header().Add(k, v)
		}
	}
	rw.WriteHeader(rp.Status)
	_, _ = rw.Write(rp.Body)
}

// abort closes the connection before the headers, or after a part of the
// body of an answer that announces its whole length.
func (s *Server) abort(rw http.ResponseWriter, rp *Reply) {
	conn, buf, err := http.NewResponseController(rw).Hijack()
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	defer conn.Close()
	if rp.AbortAfter < 0 {
		return
	}
	n := rp.AbortAfter
	if n >= len(rp.Body) {
		n = len(rp.Body) - 1
	}
	if n < 0 {
		n = 0
	}
	_, _ = buf.WriteString("HTTP/1.1 " + strconv.Itoa(rp.Status) + " " + http.StatusText(rp.Status) + "\r\n" +
		"Content-Type: application/json\r\nContent-Length: " + strconv.Itoa(len(rp.Body)) + "\r\n\r\n")
	_, _ = buf.Write(rp.Body[:n])
	_ = buf.Flush()
}
