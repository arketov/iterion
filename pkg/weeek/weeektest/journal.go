package weeektest

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// Log returns a copy of the journal: every request, in the order of
// handling.
func (w *World) Log() []Entry {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]Entry, len(w.log))
	for i, e := range w.log {
		e.Query = cloneQuery(e.Query)
		out[i] = e
	}
	return out
}

// Counts counts the journal by kind, the way the client counts its requests:
// the test compares the counters of a client with this directly. A request to
// an unknown route is in no kind (see UnknownRoutes).
func (w *World) Counts() client.Counters { return countEntries(w.Log()) }

func countEntries(entries []Entry) client.Counters {
	var c client.Counters
	for _, e := range entries {
		switch e.Kind {
		case client.KindStructure:
			c.Structure++
		case client.KindTask:
			c.Task++
		case client.KindWrite:
			c.Write++
		case client.KindComments:
			c.Comments++
		case client.KindScreen:
			c.Screen++
		}
	}
	return c
}

// UnknownRoutes returns the entries of the journal made to a route the fake
// does not reproduce. A client that is right leaves none: the guard of "the
// client writes nothing but the three writes".
func (w *World) UnknownRoutes() []Entry {
	var out []Entry
	for _, e := range w.Log() {
		if e.Decision == DecisionUnknownRoute {
			out = append(out, e)
		}
	}
	return out
}

// MaxConcurrent is the largest number of requests processed at the same time
// by one token, over the journal: 1 proves "no more than one request in
// flight".
func (w *World) MaxConcurrent() int {
	m := 0
	for _, e := range w.Log() {
		if e.Concurrent > m {
			m = e.Concurrent
		}
	}
	return m
}

// Violations are the breaches of guard О10 the journal shows: a request to a
// route outside the table of calls (a creation of a tag is one), a tag write
// with a body key besides `tags`, more than limit requests of one token in
// flight, and a token value anywhere in the journal. An overlap is not counted
// when a request got no answer (cut, hung): the server releases such a request
// a moment after the client moved on.
func (w *World) Violations(limit int, tokens ...string) []string {
	var out []string
	entries := w.Log()
	cut := false
	for _, e := range entries {
		cut = cut || e.Status == 0
	}
	for _, e := range entries {
		if e.Decision == DecisionUnknownRoute {
			out = append(out, fmt.Sprintf("a request to an unknown route: %s %s", e.Method, e.Path))
		}
		if len(e.ExtraKeys) > 0 {
			out = append(out, fmt.Sprintf("a tag write with the body keys %v besides tags: %s %s", e.ExtraKeys, e.Method, e.Path))
		}
		if e.Concurrent > limit && !cut {
			out = append(out, fmt.Sprintf("%d requests in flight at %s %s, %d allowed", e.Concurrent, e.Method, e.Path, limit))
		}
	}
	dump, err := json.Marshal(entries)
	if err != nil {
		return append(out, "the journal cannot be read: "+err.Error())
	}
	for _, tok := range tokens {
		if ContainsToken(string(dump), tok) {
			out = append(out, "a token value is in the journal")
		}
	}
	return out
}

// Watch holds guard О10 over a test of a pass: when the test ends, every
// violation of the journal fails it.
func Watch(t testing.TB, w *World, limit int, tokens ...string) {
	t.Helper()
	t.Cleanup(func() {
		for _, v := range w.Violations(limit, tokens...) {
			t.Errorf("guard О10: %s", v)
		}
	})
}
