// Package client is the WEEEK API client: the only place iterion talks to the
// WEEEK API. It reads projects, boards, columns and tasks, and makes exactly
// three writes (move a task to a column, set and clear the completion flag).
// It knows nothing of cards, maps and bindings: its input is WEEEK numeric
// identifiers, its output is parsed values or a typed Error.
//
// The package is a leaf of pkg/weeek. It talks through the shared guarded
// HTTP client of the repository (pkg/secure/httpdial: no private addresses on
// the default address, no proxy from the environment, no redirects) and
// receives the token per request through token.Opener; it never stores the
// token. One Client allows at most one request in flight, makes one attempt
// per call and stops accepting calls after its first error.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/arketov/iterion/pkg/internal/appinfo"
	"github.com/arketov/iterion/pkg/secure/httpdial"
	"github.com/arketov/iterion/pkg/weeek/token"
)

// Kind is the kind of a request, as counted.
type Kind int

const (
	// KindStructure is the read of the structure or of the task list.
	KindStructure Kind = iota
	// KindTask is the read of one task.
	KindTask
	// KindWrite is a write.
	KindWrite
	numKinds
)

// Counters is the number of requests handed to the network, by kind.
type Counters struct {
	Structure int64
	Task      int64
	Write     int64
}

// Total is the number of all requests.
func (c Counters) Total() int64 { return c.Structure + c.Task + c.Write }

// Sub returns c minus o: the cost of a pass is the difference of the
// counters before and after it.
func (c Counters) Sub(o Counters) Counters {
	return Counters{Structure: c.Structure - o.Structure, Task: c.Task - o.Task, Write: c.Write - o.Write}
}

var processCounts [numKinds]atomic.Int64

// ProcessCounters returns the requests made by every client of the process
// since it started: the "WEEEK client call counter" of FT-1. It is 0 while no
// client was ever created, and no client is created without an enabled
// binding or an operator action on the settings screen.
func ProcessCounters() Counters {
	return Counters{
		Structure: processCounts[KindStructure].Load(),
		Task:      processCounts[KindTask].Load(),
		Write:     processCounts[KindWrite].Load(),
	}
}

// Expect is the picture a confirming read compares: only what is set. A zero
// Column means "the column was not moved"; a nil Completed means "the flag
// was not touched".
type Expect struct {
	Column    int64
	Completed *bool
}

// Confirmation is the outcome of a confirming read that did not end in an
// error.
type Confirmation struct {
	// Gone is true when WEEEK returned the same task with isDeleted = true:
	// not a mismatch and not an error, the task is skipped as deleted.
	Gone bool
	// Task is the task as read (the agreed values are taken from it).
	Task Task
}

// SnapshotOutcome tells what a board snapshot found.
type SnapshotOutcome int

const (
	// SnapshotOK: the project and the board are there; columns and tasks are
	// filled.
	SnapshotOK SnapshotOutcome = iota
	// SnapshotProjectMissing: the project list was read and the project is
	// not in it.
	SnapshotProjectMissing
	// SnapshotBoardMissing: the board list was read and the board is not in
	// it.
	SnapshotBoardMissing
)

// Snapshot is the result of one read of the board for a pass.
type Snapshot struct {
	Outcome SnapshotOutcome
	// ProjectName and BoardName are the names of the project and of the board
	// as the successful list answers gave them (a display cache; the pass
	// refreshes the names of the binding from them). Empty unless Outcome is
	// SnapshotOK.
	ProjectName string
	BoardName   string
	Columns     []Column
	Tasks       []Task
	Skipped     []SkippedTask
}

// API is the set of operations the pass and the settings screen depend on
// (client spec, "Интерфейс подмены"): the working implementation is *Client,
// the in-memory twin lives in weeektest. Every operation but Counters may
// return an error of any class.
type API interface {
	// CheckToken checks a candidate token before it is saved.
	CheckToken(ctx context.Context, candidate string) (Workspace, error)
	Projects(ctx context.Context) ([]Project, error)
	Boards(ctx context.Context, projectID int64) ([]Board, error)
	Columns(ctx context.Context, boardID int64) ([]Column, error)
	Snapshot(ctx context.Context, projectID, boardID int64) (Snapshot, error)
	MoveToColumn(ctx context.Context, taskID, columnID int64) error
	Complete(ctx context.Context, taskID int64) error
	Uncomplete(ctx context.Context, taskID int64) error
	// Confirm is the one confirming read of a task after its group of writes.
	Confirm(ctx context.Context, taskID, boardID int64, expect Expect) (Confirmation, error)
	Counters() Counters
}

// Options tunes a Client. The zero value is the production configuration.
type Options struct {
	// Env reads the environment; os.Getenv by default (tests).
	Env func(string) string
	// Now is the local clock the wait hint is measured from; time.Now by
	// default.
	Now func() time.Time
	// PageSize is the page size of the task list; 100 by default. A property
	// of the client, not an operator setting.
	PageSize int
	// Timeout is the timeout of one request when ITERION_WEEEK_REQUEST_
	// TIMEOUT_SECONDS is not set; 30 seconds by default. The variable wins.
	Timeout time.Duration
	// Redactor masks the known token values in the detail kept for the log.
	Redactor *token.Redactor
	// Version is the build version of the User-Agent; the build's by default.
	Version string
}

// Client is a WEEEK API client for one pass or one operator action.
type Client struct {
	opener    token.Opener
	base      *url.URL
	override  bool
	timeout   time.Duration
	pageSize  int
	userAgent string
	now       func() time.Time
	redactor  *token.Redactor
	http      *http.Client
	transport *http.Transport

	// mu serializes the calls: at most one request in flight. It also guards
	// failed and writes.
	mu     sync.Mutex
	failed *Error
	writes map[int64][]string
	counts [numKinds]atomic.Int64
}

var _ API = (*Client)(nil)

// New returns a Client that opens its token per request through opener
// (which may be nil for a client that only checks candidate tokens). A wrong
// ITERION_WEEEK_API_URL or ITERION_WEEEK_REQUEST_TIMEOUT_SECONDS does not
// make New fail: every call of the client then ends in a client_misconfigured
// error naming the variable, and the default is never substituted.
func New(opener token.Opener, opts Options) *Client {
	env := opts.Env
	if env == nil {
		env = os.Getenv
	}
	c := &Client{
		opener:   opener,
		pageSize: opts.PageSize,
		now:      opts.Now,
		redactor: opts.Redactor,
		writes:   map[int64][]string{},
	}
	if c.pageSize <= 0 {
		c.pageSize = DefaultPageSize
	}
	if c.now == nil {
		c.now = time.Now
	}
	version := opts.Version
	if version == "" {
		version = appinfo.Version
	}
	c.userAgent = "iterion/" + version

	c.timeout = opts.Timeout
	if c.timeout <= 0 {
		c.timeout = DefaultTimeout
	}
	if d, set, err := ParseTimeout(env(EnvRequestTimeout)); err != nil {
		c.failed = &Error{Class: ClassMisconfigured, Reason: ReasonTimeout}
	} else if set {
		c.timeout = d
	}
	base, override, err := ParseBaseURL(env(EnvAPIURL))
	if err != nil {
		if c.failed == nil {
			c.failed = &Error{Class: ClassMisconfigured, Reason: ReasonBaseURL}
		}
		return c
	}
	c.base, c.override = base, override

	// The shared transport bounds the connect and the response header; an
	// operator who raised the timeout must not meet its 15 second header
	// bound first.
	tr := httpdial.SafeTransport(!override)
	if c.timeout > 2*tr.ResponseHeaderTimeout {
		tr.ResponseHeaderTimeout = c.timeout
	}
	// One attempt per call, exactly: net/http silently retries a GET (and
	// resends on a stale idle connection) when a reused connection is closed
	// before the answer, which would make a second request the client does not
	// count and a spurious failure of a write. A connection per request costs a
	// handshake and buys the exact count of FT-1 and the single attempt.
	tr.DisableKeepAlives = true
	c.transport = tr
	c.http = &http.Client{
		Transport: tr,
		// A 3xx is a contract violation, never a hop: the token must not
		// reach a host the operator did not name.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return c
}

// Close releases the idle connections of the client.
func (c *Client) Close() {
	if c.transport != nil {
		c.transport.CloseIdleConnections()
	}
}

// Counters returns the requests this client made, by kind.
func (c *Client) Counters() Counters {
	return Counters{
		Structure: c.counts[KindStructure].Load(),
		Task:      c.counts[KindTask].Load(),
		Write:     c.counts[KindWrite].Load(),
	}
}

// call describes one request.
type call struct {
	method string
	path   string
	query  url.Values
	body   []byte
	kind   Kind
	// write selects the classification of the calls 6–9.
	write bool
	// ack: the answer is the acknowledgement of a write (success or sucess).
	ack    bool
	taskID int64
	// candidate is the token of a check before saving; empty for the opened
	// token.
	candidate string
}

func (cl call) name() string { return cl.method + " " + cl.path }

// exec makes the request and hands the decoded body object to decode under
// the call lock. A client Error (from the request or from decode) is latched:
// the client accepts no new call afterwards. A cancellation of ctx and a
// failure to open the token are returned as they are and latch nothing.
func (c *Client) exec(ctx context.Context, cl call, decode func(obj map[string]json.RawMessage) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failed != nil {
		return c.failed
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	value := cl.candidate
	var cred token.Credential
	if cl.candidate == "" {
		if c.opener == nil {
			return c.latch(&Error{Class: ClassMisconfigured, Call: cl.name(), Reason: ReasonNoToken})
		}
		var err error
		if cred, err = c.opener.Open(ctx); err != nil {
			return err
		}
		value = cred.Value()
	}
	if !headerSafe(value) {
		return c.latch(&Error{Class: ClassMisconfigured, Call: cl.name(), Reason: ReasonTokenForm})
	}

	rctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	u := *c.base
	u.Path = c.base.Path + cl.path
	if len(cl.query) > 0 {
		u.RawQuery = cl.query.Encode()
	}
	var body io.Reader
	if cl.body != nil {
		body = bytes.NewReader(cl.body)
	}
	req, err := http.NewRequestWithContext(rctx, cl.method, u.String(), body)
	if err != nil {
		return c.latch(&Error{Class: ClassMisconfigured, Call: cl.name(), Reason: ReasonBaseURL, cause: err})
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if cl.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cl.candidate != "" {
		req.Header.Set("Authorization", "Bearer "+value)
	} else if err := cred.AuthorizeRequest(req); err != nil {
		reason := ReasonScheme
		if errors.Is(err, token.ErrAddressMismatch) {
			reason = ReasonLock
		}
		return c.latch(&Error{Class: ClassMisconfigured, Call: cl.name(), Reason: reason, cause: err})
	}

	c.counts[cl.kind].Add(1)
	processCounts[cl.kind].Add(1)
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, httpdial.ErrNotPublic) {
			// The request never left: it is not counted.
			c.counts[cl.kind].Add(-1)
			processCounts[cl.kind].Add(-1)
			return c.latch(&Error{Class: ClassMisconfigured, Call: cl.name(), Reason: ReasonNotPublicHost, cause: err})
		}
		return c.transportError(ctx, cl, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return c.transportError(ctx, cl, err)
	}

	if e := StatusError(cl.write, cl.name(), resp.StatusCode, resp.Header.Get("Retry-After"), c.now()); e != nil {
		e.TaskID = cl.taskID
		e.detail = c.responseDetail(raw, value)
		return c.latch(e)
	}
	obj, err := parseObject(raw)
	if err == nil {
		err = c.checkSuccess(cl, obj)
	}
	if err == nil {
		err = decode(obj)
	}
	if err == nil {
		return nil
	}
	var ce *Error
	if errors.As(err, &ce) {
		return c.latch(ce)
	}
	e := &Error{Class: ClassContractViolation, Call: cl.name(), Status: resp.StatusCode, TaskID: cl.taskID, Reason: err.Error()}
	switch {
	case errors.Is(err, errAckFalse):
		e.Class, e.Reason = ClassRefused, ""
		if cl.write {
			e.Class = ClassWriteUnconfirmed
		}
	case cl.write:
		e.Class = ClassWriteUnconfirmed
	}
	e.detail = c.responseDetail(raw, value)
	return c.latch(e)
}

// checkSuccess evaluates the success flag of a 2xx answer.
func (c *Client) checkSuccess(cl call, obj map[string]json.RawMessage) error {
	if cl.ack {
		return parseAck(obj)
	}
	raw, ok := obj["success"]
	if !ok {
		return badResponse("the response has no success")
	}
	v, isBool := parseBool(raw)
	if !isBool || strings.TrimSpace(string(raw)) == "1" || strings.TrimSpace(string(raw)) == "0" {
		return badResponse("success is not a boolean")
	}
	if !v {
		return errAckFalse
	}
	return nil
}

// transportError maps a failure of the request or of the body read. A closed
// context of the caller is a cancellation, not an error of WEEEK.
func (c *Client) transportError(ctx context.Context, cl call, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	return c.latch(&Error{Class: ClassUnavailable, Call: cl.name(), TaskID: cl.taskID, cause: err})
}

// latch records the first error of the client and returns it.
func (c *Client) latch(e *Error) *Error {
	if c.failed == nil {
		c.failed = e
	}
	return e
}

// headerSafe reports whether the token can travel in a header: one run of
// visible ASCII characters.
func headerSafe(v string) bool {
	if token.ValidateShape(v) != nil {
		return false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < 0x21 || v[i] > 0x7e {
			return false
		}
	}
	return true
}

// responseDetail extracts the message of a WEEEK answer for the log: the
// "message" and, for a 422, the name of each field in "errors" with its first
// message; masked for the token, cleaned and cut to 200 characters.
func (c *Client) responseDetail(raw []byte, tokenValue string) string {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	var parts []string
	if m, ok := optString(obj, "message"); ok && m != "" {
		parts = append(parts, m)
	}
	if rawErrs, ok := obj["errors"]; ok {
		var errs map[string]json.RawMessage
		if json.Unmarshal(rawErrs, &errs) == nil {
			names := make([]string, 0, len(errs))
			for k := range errs {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				parts = append(parts, k+": "+firstMessage(errs[k]))
			}
		}
	}
	// Mask before cutting: a cut must not leave a prefix of the token behind.
	out := strings.Join(parts, "; ")
	if tokenValue != "" {
		r := token.NewRedactor()
		r.Add(tokenValue)
		out = r.Redact(out)
	}
	return cleanDetail(c.redactor.Redact(out))
}

// firstMessage returns the first message of a field's error: a string or the
// first element of a list.
func firstMessage(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
		return firstMessage(list[0])
	}
	return ""
}

func idText(id int64) string { return strconv.FormatInt(id, 10) }
