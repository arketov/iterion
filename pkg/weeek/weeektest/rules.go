package weeektest

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

type actionKind int

const (
	actNone actionKind = iota
	actRespond
	actAbort
	actHang
	actNoChange
	actReplaceRead
)

// Action is what a rule makes the server do instead of serving by state. The
// zero Action does nothing: a rule with it only carries hooks.
type Action struct {
	kind       actionKind
	status     int
	header     http.Header
	body       string
	abortAfter int
	replace    TaskSpec
}

// Respond answers with a given status, headers (key, value pairs, `Retry-After`
// among them in any spelling the test wants: seconds, an HTTP date, zero,
// negative, rubbish) and a raw body: JSON, not JSON, empty, a success false, a
// 204, a 3xx with `Location`. The state is not touched.
func Respond(status int, body string, headerPairs ...string) Action {
	h := http.Header{}
	for i := 0; i+1 < len(headerPairs); i += 2 {
		h.Add(headerPairs[i], headerPairs[i+1])
	}
	return Action{kind: actRespond, status: status, header: h, body: body}
}

// Abort serves the request by state (a write is applied) and then closes the
// connection: before the headers when afterBytes is negative, else after that
// many bytes of the body. It is the lost answer of a write and the cut page.
func Abort(afterBytes int) Action { return Action{kind: actAbort, abortAfter: afterBytes} }

// Hang does not answer until the client cancels the request (or the server
// closes). The state is not touched.
func Hang() Action { return Action{kind: actHang} }

// NoChange answers a write with 200 and the success key and leaves the state
// as it is (success without change).
func NoChange() Action { return Action{kind: actNoChange} }

// ReplaceRead answers the read of one task with the given task: a deleted
// one, another one, one without a column.
func ReplaceRead(t TaskSpec) Action { return Action{kind: actReplaceRead, replace: t} }

// Rule injects a failure, or hooks, on a request chosen by a pattern and a
// number. Rules are checked in the order they were added; every rule whose
// pattern matches counts the request, and the first rule that fires with an
// Action decides the answer; the hooks of every firing rule run.
type Rule struct {
	// Method is the HTTP method; empty matches any.
	Method string
	// Path is the path below the API root; a segment `{id}` matches any one
	// segment: `/tm/tasks/{id}`.
	Path string
	// Query lists parameters that must have the given value (`offset=100`).
	Query map[string]string
	// Token is the label of the token the request came with ("old", "new",
	// "foreign", "none"); empty matches any. It fails one binding while a
	// neighbour with another token goes on.
	Token string
	// Nth is the ordinal of the matching request (the second request of the
	// task list); 0 means every matching request.
	Nth int
	// Times is how many requests fire from Nth on (1 by default); for Nth = 0
	// it is the number of firings, unlimited when 0 (until the rule is
	// cancelled).
	Times int
	// Action is the injected answer; the zero Action leaves the service to
	// the state and only runs the hooks.
	Action Action
	// Delay delays the answer of a firing rule, in addition to the fixed
	// delay of the World.
	Delay time.Duration
	// Before runs before the server decides the answer, After right after it
	// was decided and before it is sent, both in order and synchronously: they
	// change the state, the tokens or the clock as a person would at that
	// moment. They may call the methods of the World.
	Before, After func(*World)

	matched, fired int
	cancelled      bool
}

// AddRule adds a rule and returns it, for CancelRule.
func (w *World) AddRule(r Rule) *Rule {
	w.mu.Lock()
	defer w.mu.Unlock()
	r.matched, r.fired, r.cancelled = 0, 0, false
	w.rules = append(w.rules, &r)
	return &r
}

// FailBoard makes every read of one board (its columns and its task pages)
// answer with the action, by the identifier of the board: the other boards
// are served by the state. It returns the rules, for CancelRule.
func (w *World) FailBoard(board int64, act Action) []*Rule {
	id := strconv.FormatInt(board, 10)
	return []*Rule{
		w.AddRule(Rule{Method: "GET", Path: "/tm/board-columns", Query: map[string]string{"boardId": id}, Action: act}),
		w.AddRule(Rule{Method: "GET", Path: "/tm/tasks", Query: map[string]string{"boardId": id}, Action: act}),
	}
}

// CancelRule stops a rule (the "every request" rule is cancelled this way).
func (w *World) CancelRule(r *Rule) {
	w.mu.Lock()
	defer w.mu.Unlock()
	r.cancelled = true
}

func (r *Rule) patternMatches(method, path string, query map[string][]string, label string) bool {
	if r.Method != "" && !strings.EqualFold(r.Method, method) {
		return false
	}
	if r.Token != "" && r.Token != label {
		return false
	}
	if !pathMatches(r.Path, path) {
		return false
	}
	for k, want := range r.Query {
		vals := query[k]
		if len(vals) == 0 || vals[0] != want {
			return false
		}
	}
	return true
}

// fires counts the request and tells whether the rule fires on it.
func (r *Rule) fires() bool {
	r.matched++
	if r.cancelled {
		return false
	}
	if r.Nth == 0 {
		if r.Times > 0 && r.fired >= r.Times {
			return false
		}
		r.fired++
		return true
	}
	times := r.Times
	if times <= 0 {
		times = 1
	}
	if r.matched >= r.Nth && r.matched < r.Nth+times {
		r.fired++
		return true
	}
	return false
}

func pathMatches(pattern, path string) bool {
	ps, ts := strings.Split(strings.Trim(pattern, "/"), "/"), strings.Split(strings.Trim(path, "/"), "/")
	if len(ps) != len(ts) {
		return false
	}
	for i := range ps {
		if ps[i] == "{id}" {
			continue
		}
		if ps[i] != ts[i] {
			return false
		}
	}
	return true
}
