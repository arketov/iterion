package weeektest

import "github.com/arketov/iterion/pkg/weeek/client"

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
