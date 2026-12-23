package client

import (
	"net/http"
	"sync"
)

// Capability is a contract capability behind a gate: a part of the API whose
// contract no live read has confirmed (client spec, "Заслонка контракта").
type Capability string

const (
	// CapCommentsRead: the read of the comments of a task (call 13).
	CapCommentsRead Capability = "comments_read"
	// CapCommentsWrite: the creation of a comment (call 14).
	CapCommentsWrite Capability = "comments_write"
	// CapTagsWrite: the write of the tag set of a task (call 12).
	CapTagsWrite Capability = "tags_write"
)

// gateThreshold is the number of events in a row, without a success between
// them, that closes a gate: one task deleted in the window must not stop a
// capability, two in a row are the mark of a wrong contract.
const gateThreshold = 2

type gateState struct {
	succeeded bool
	strikes   int
	closed    bool
}

// Gates holds the contract gates of one client (and of one in-memory twin):
// one per capability. A gate closes after two events in a row, a success
// zeroes the count, a side write of the tag write closes at once, a closed
// gate is not opened again for the life of the client (a pass).
type Gates struct {
	mu sync.Mutex
	st map[Capability]*gateState
}

// NewGates returns gates that are all open.
func NewGates() *Gates { return &Gates{st: map[Capability]*gateState{}} }

func (g *Gates) state(c Capability) *gateState {
	s := g.st[c]
	if s == nil {
		s = &gateState{}
		g.st[c] = s
	}
	return s
}

// Blocked returns the error of a closed gate, or nil while it is open. The
// call that gets it is not sent and not counted.
func (g *Gates) Blocked(c Capability, call string, taskID int64) *Error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.state(c).closed {
		return nil
	}
	return &Error{Class: ClassContractUnconfirmed, Call: call, TaskID: taskID, Level: LevelTask,
		Capability: c, GateClosed: true, Reason: "the gate of " + string(c) + " is closed in this pass"}
}

// Succeeded records a success of the capability: the count of events is
// zeroed.
func (g *Gates) Succeeded(c Capability) {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.state(c)
	s.succeeded, s.strikes = true, 0
}

// Observe looks at an error of a call of the capability and counts it when it
// is an event of the gate. It marks the error with the capability and, when
// the gate is closed after it, with GateClosed. The error keeps its class: an
// event is the natural error of the call.
func (g *Gates) Observe(c Capability, e *Error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.state(c)
	if isEvent(c, e, s.succeeded) {
		e.Capability = c
		g.strike(s)
	}
	if e.Capability == c && s.closed && !e.GateClosed {
		e.GateClosed = true
	}
}

// EventUnconfirmed records the event of a send that left without a known
// answer (a comment sent, not confirmed); it tells whether the gate is closed
// after it.
func (g *Gates) EventUnconfirmed(c Capability) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.state(c)
	g.strike(s)
	return s.closed
}

// CloseNow closes the gate without counting (a side write of the tag write)
// and marks the error.
func (g *Gates) CloseNow(c Capability, e *Error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.state(c)
	s.closed, s.strikes = true, gateThreshold
	e.Capability, e.GateClosed = c, true
}

func (g *Gates) strike(s *gateState) {
	s.strikes++
	if s.strikes >= gateThreshold {
		s.closed = true
	}
}

// isEvent applies the list of events of the client spec ("Заслонка контракта",
// п. 1): the statuses of an absent or refused path count only until the
// capability had a success; an unreadable 2xx read always counts; the tag
// write counts a mismatch of the set (marked by the judge of the confirming
// read) and the answers 405 and 501.
func isEvent(c Capability, e *Error, succeeded bool) bool {
	st := e.Status
	absent := st == http.StatusNotFound || st == http.StatusMethodNotAllowed || st == http.StatusGone || st == http.StatusNotImplemented
	switch c {
	case CapCommentsRead:
		if st >= 200 && st < 300 {
			return e.Class == ClassContractViolation
		}
		return absent && !succeeded
	case CapCommentsWrite:
		return (absent || st == http.StatusUnprocessableEntity) && !succeeded
	case CapTagsWrite:
		if st == http.StatusMethodNotAllowed || st == http.StatusNotImplemented {
			return true
		}
		return e.Capability == CapTagsWrite && e.Class == ClassWriteUnconfirmed
	}
	return false
}
