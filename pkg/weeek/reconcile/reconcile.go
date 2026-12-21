// Package reconcile is the pass of the WEEEK board sync: what runs over one
// binding after the worker (pkg/weeek/worker) has claimed it. The core in this
// file owns the steps P1…P3 and P9 of the architecture spec ("Единый порядок
// шагов") and the health automaton of the binding: what the pass writes at
// each outcome (the suspension, the result, the retry pause and the series of
// errors), how a deadline truncates a pass, how a panic is caught. The steps
// P4…P8 (the cards, the import, the status plan and its two stages of
// execution) are extension points, Steps, empty until the packages of those
// parts fill them; the order is fixed here. The import fills P4 and P5
// (import.go), the status fills P6, P7 and P8 (status.go, status_exec.go,
// stageb.go: the plan of the table of decisions as a pure function, stage A of
// its execution, and stage B, which writes the projection into WEEEK, confirms
// it by a read and advances the link); PassSteps is the assembly.
//
// The package depends on the client through the interface client.API, on the
// binding store, on the store of the native board and on the token record
// through a narrow interface. It does not import the worker: the worker
// declares the interface "run a pass" that Reconciler implements.
//
// What a pass writes without any step: nothing to WEEEK, nothing to the
// native board; the record of the binding gets the suspension (when WEEEK's
// answer asks for it) and the result, conditional on the owner of the lease
// and on the address the pass holds.
package reconcile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/token"
)

const (
	// PassBudget is the deadline of a pass counted from its claim: the lease
	// (5 minutes, no renewal) minus a reserve of 60 seconds for the result and
	// the release. No step of a write starts after it.
	PassBudget = binding.LeaseTTL - time.Minute

	// finishTimeout bounds the writes of the suspension and of the result,
	// which run on a context of their own: the deadline of the pass is over
	// by then, and only a cancellation of the server leaves them unwritten.
	finishTimeout = 45 * time.Second

	// failureThreshold is the number of passes in a row that leave one write
	// unconfirmed before the binding is suspended (ФТ-18).
	failureThreshold = 3
)

// Tokens is the record of the token of the binding key as the pass uses it:
// open it for a request, and tell after a 401 whether it was replaced.
type Tokens interface {
	token.Opener
	Unchanged(ctx context.Context, c token.Credential) (bool, error)
}

// ClientFactory builds the client of one pass over the opener that opens the
// token. A client that has a Close() is closed at the end of the pass.
type ClientFactory func(opener token.Opener) client.API

// Deps are what a Reconciler is made of.
type Deps struct {
	// Store is the binding store.
	Store binding.Store
	// Native is the store of the cards of the native board of the team.
	Native native.BoardStore
	// Tokens is the token record of the binding key.
	Tokens Tokens
	// NewClient builds the client of a pass. It is called inside the pass,
	// after the native board declaration was read: a pass that fails earlier,
	// and a tick with nothing due, create no client and make no request.
	NewClient ClientFactory
	// Log is the logger of the server; its fork with the redactor writes the
	// line of every pass.
	Log *log.Logger
	// Redactor masks the known token values in the log; may be nil.
	Redactor *token.Redactor
	// Now is the clock of the replica; time.Now by default. The deadline of a
	// pass is measured on it, but runs on the real timer of the context.
	Now func() time.Time
	// Env reads the environment; os.Getenv by default.
	Env func(string) string
	// Budget replaces PassBudget (tests); zero is PassBudget.
	Budget time.Duration
	// Steps are the extension points P4…P8.
	Steps Steps
}

// Reconciler runs passes. It keeps nothing between passes.
type Reconciler struct {
	store     binding.Store
	native    native.BoardStore
	tokens    Tokens
	newClient ClientFactory
	log       *log.Logger
	now       func() time.Time
	env       func(string) string
	budget    time.Duration
	steps     []step
}

// New returns a Reconciler. The store, the native board, the token record and
// the client factory are required.
func New(d Deps) (*Reconciler, error) {
	switch {
	case d.Store == nil:
		return nil, errors.New("reconcile: the binding store is required")
	case d.Native == nil:
		return nil, errors.New("reconcile: the native board store is required")
	case d.Tokens == nil:
		return nil, errors.New("reconcile: the token record is required")
	case d.NewClient == nil:
		return nil, errors.New("reconcile: the client factory is required")
	}
	r := &Reconciler{
		store: d.Store, native: d.Native, tokens: d.Tokens, newClient: d.NewClient,
		now: d.Now, env: d.Env, budget: d.Budget, steps: d.Steps.ordered(),
	}
	if r.now == nil {
		r.now = time.Now
	}
	if r.env == nil {
		r.env = os.Getenv
	}
	if r.budget <= 0 {
		r.budget = PassBudget
	}
	lg := d.Log
	if lg == nil {
		lg = log.Nop()
	}
	if d.Redactor != nil {
		lg = lg.WithRedactor(d.Redactor.Func())
	}
	r.log = lg
	return r, nil
}

// Status is how a pass ended, as the worker needs to know it.
type Status string

const (
	// StatusOK: the pass finished and recorded an `ok` result.
	StatusOK Status = "ok"
	// StatusCut: the deadline came after the snapshot; the result is `ok`
	// and the pass is not an error.
	StatusCut Status = "cut"
	// StatusError: the pass ended with an error and recorded it.
	StatusError Status = "error"
	// StatusSuspended: the pass suspended the binding (and recorded the error
	// that did it).
	StatusSuspended Status = "suspended"
	// StatusSkipped: the binding was turned off or suspended after the claim;
	// nothing is written (the operator was first).
	StatusSkipped Status = "skipped"
	// StatusGone: the binding was deleted; nothing is written.
	StatusGone Status = "gone"
	// StatusAddressChanged: the operator changed the project or the board;
	// the result and the suspension of the pass are not written.
	StatusAddressChanged Status = "address_changed"
	// StatusLeaseLost: another owner holds the lease; nothing is written.
	StatusLeaseLost Status = "lease_lost"
	// StatusCancelled: the server stops; nothing is written and the series
	// of errors does not change.
	StatusCancelled Status = "cancelled"
	// StatusStoreFailed: the binding store failed before the result could be
	// read or written; the next pass recomputes it.
	StatusStoreFailed Status = "store_failed"
)

// Report is what a pass tells the worker. The worker releases the lease
// whatever it says (step П10).
type Report struct {
	Status Status
	// Class is the class of the error that ended the pass, "" for ok and cut.
	Class Class
	// Err is the error that ended the pass: its text is the fixed template of
	// the class. For StatusStoreFailed it is the failure of the store.
	Err error
	// SuspendApplied says the suspension took effect.
	SuspendApplied bool
	// Suspension is the reason the pass asked for, "" when none.
	Suspension binding.SuspendedReason
	// Recorded says the result was written.
	Recorded bool
	// Stats are the counters of the pass.
	Stats Stats
	// Requests is the number of requests the client of the pass made.
	Requests client.Counters
	// Streak is the series of errors after this pass, when it was recorded.
	Streak int
	// RetryNotBefore is the pause written with the result, zero when none.
	RetryNotBefore time.Time
	// Took is the duration of the pass on the clock of the replica: the
	// monotonic reading of time.Now in production, the controlled clock in
	// tests (so the line of the log is stable).
	Took time.Duration
}

// Run executes one pass over a binding the caller has claimed. claimed is the
// record Store.Claim returned: it carries the owner of the lease, the moment
// of the claim (the watermark) and the address the pass holds until its end.
// Run never panics and never releases the lease. ctx is the context of the
// server: its cancellation ends the pass without a result.
func (r *Reconciler) Run(ctx context.Context, claimed binding.Binding) (rep Report) {
	n := &run{
		r: r, parent: ctx, began: r.now(), claimed: claimed,
		ref: binding.PassRef{Owner: claimed.SyncLeaseOwner, ProjectID: claimed.ProjectID, BoardID: claimed.BoardID},
	}
	defer func() {
		if v := recover(); v != nil {
			// A panic outside the guarded steps (the writes of the result):
			// the last resort, so the worker survives whatever happens.
			r.log.Error("weeek sync: team=%s board=%d outcome=error class=%s panic outside the steps: %v\n%s",
				claimed.TeamID, claimed.BoardID, ClassInternal, v, debug.Stack())
			rep = Report{Status: StatusError, Class: ClassInternal, Err: &passError{class: ClassInternal, text: textInternal}}
		}
		n.closeClient()
		rep.Took = r.now().Sub(n.began)
	}()
	return n.execute()
}

// run is the state of one pass.
type run struct {
	r       *Reconciler
	parent  context.Context
	pctx    context.Context
	began   time.Time
	claimed binding.Binding
	rec     binding.Binding
	ref     binding.PassRef
	p       *Pass

	opener *recordingOpener
	cl     client.API
	before client.Counters

	// snapshotComplete: the whole snapshot was read (the names are then
	// refreshed whatever the pass ended with).
	snapshotComplete bool
	// cardsRead: P4 is done, so a deadline now only cuts the pass.
	cardsRead bool
	unfit     int
}

type endKind int

const (
	endOK endKind = iota
	endCut
	endError
	endCancel
)

// ending is how the steps ended: the input of step P9.
type ending struct {
	kind endKind
	err  *passError
}

func (n *run) execute() Report {
	r := n.r
	key := n.claimed.TeamID
	claimedAt := n.claimed.LastSyncedAt
	if n.ref.Owner == "" || claimedAt.IsZero() || key == "" {
		return Report{Status: StatusStoreFailed, Err: errors.New("reconcile: the record is not a claimed binding")}
	}

	// П1: read the record again, check it, work out the deadline.
	rec, err := r.store.Get(n.parent, key)
	switch {
	case n.parent.Err() != nil:
		return Report{Status: StatusCancelled}
	case errors.Is(err, binding.ErrNotFound):
		r.log.Info("weeek sync: team=%s board=%d the binding is gone; nothing is written", key, n.claimed.BoardID)
		return Report{Status: StatusGone}
	case err != nil:
		r.log.Warn("weeek sync: team=%s board=%d the binding cannot be read, the pass is dropped: %v", key, n.claimed.BoardID, err)
		return Report{Status: StatusStoreFailed, Err: err}
	case !rec.Enabled || rec.Suspended():
		r.log.Info("weeek sync: team=%s board=%d the binding is off or suspended since the claim; nothing is written", key, n.claimed.BoardID)
		return Report{Status: StatusSkipped}
	case rec.ProjectID != n.ref.ProjectID || rec.BoardID != n.ref.BoardID:
		r.log.Info("weeek sync: team=%s board=%d the project or the board changed since the claim; nothing is written", key, n.claimed.BoardID)
		return Report{Status: StatusAddressChanged}
	}
	n.rec = rec
	deadline := claimedAt.Add(r.budget)
	pctx, cancel := context.WithTimeout(n.parent, deadline.Sub(r.now()))
	defer cancel()
	n.pctx = pctx
	n.p = &Pass{
		Binding: rec, Ref: n.ref, ClaimedAt: claimedAt, Deadline: deadline,
		Native: r.native, Now: r.now, Log: r.log,
	}

	end := n.steps()
	return n.finish(end)
}

// steps runs П1b…П8 and tells how they ended.
func (n *run) steps() ending {
	r := n.r

	// The ceiling of the retry pause is read at the start of the pass; a wrong
	// value is an error of the pass, and no request to WEEEK is made.
	if _, ok := parseRetryMaxPause(r.env(EnvRetryMaxPause)); !ok {
		return ending{kind: endError, err: &passError{class: ClassMisconfigured, text: textRetryPauseConfig}}
	}

	// П2: the declaration of the native board, before WEEEK is touched: a dead
	// board must not cost the requests of a snapshot.
	if err := n.guard("P2", func() error {
		b, err := r.native.Board()
		if err != nil {
			return Native("read the board declaration", err)
		}
		n.p.Board = b
		return nil
	}); err != nil {
		return n.endingOf(err)
	}

	// П3: the snapshot of the WEEEK board.
	var snap client.Snapshot
	if err := n.guard("P3", func() error {
		n.opener = &recordingOpener{inner: r.tokens}
		n.cl = r.newClient(n.opener)
		n.before = n.cl.Counters()
		n.p.WEEEK = n.cl
		var err error
		snap, err = n.cl.Snapshot(n.pctx, n.ref.ProjectID, n.ref.BoardID)
		return err
	}); err != nil {
		return n.endingOf(err)
	}
	switch snap.Outcome {
	case client.SnapshotProjectMissing:
		return ending{kind: endError, err: &passError{class: ClassBoardUnavailable, text: textProjectMissing}}
	case client.SnapshotBoardMissing:
		return ending{kind: endError, err: &passError{class: ClassBoardUnavailable, text: textBoardMissing}}
	}
	n.p.Snapshot = snap
	n.snapshotComplete = true
	n.unfit = len(snap.Skipped)

	// П4…П8, in the fixed order; each is empty until its package fills it.
	for _, s := range r.steps {
		if n.parent.Err() != nil {
			return ending{kind: endCancel}
		}
		if n.pctx.Err() != nil {
			return n.deadlineEnding()
		}
		if s.run != nil {
			if err := n.guard(s.name, func() error { return s.run(n.pctx, n.p) }); err != nil {
				return n.endingOf(err)
			}
		}
		if s.readsCards {
			n.cardsRead = true
		}
	}
	if n.parent.Err() != nil {
		return ending{kind: endCancel}
	}
	return ending{kind: endOK}
}

// guard runs a step under the catch of panics: a panic is the error
// internal_error of this pass, a line at Error level (which reaches the error
// tracker through the hook of the log) and nothing more; the worker and the
// other bindings go on.
func (n *run) guard(name string, fn func() error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			n.r.log.Error("weeek sync: team=%s board=%d panic in step %s: %v\n%s", n.rec.TeamID, n.ref.BoardID, name, v, debug.Stack())
			err = &passError{class: ClassInternal, text: textInternal, detail: fmt.Sprintf("panic in step %s: %v", name, v)}
		}
	}()
	return fn()
}

// endingOf turns the error a step returned into the end of the pass: a
// cancellation of the server, the deadline of the pass, or an error of a
// class.
func (n *run) endingOf(err error) ending {
	if n.parent.Err() != nil {
		return ending{kind: endCancel}
	}
	if (isContextEnd(err) && n.pctx.Err() != nil) || errors.Is(err, ErrDeadline) {
		return n.deadlineEnding()
	}
	return ending{kind: endError, err: classify(err)}
}

// deadlineEnding is the end of a pass whose deadline came. After the cards
// were read it only cuts the pass (a result `ok`: the pass advanced and the
// next one goes on); before that nothing was written and the pass is an error
// of class weeek_unavailable.
func (n *run) deadlineEnding() ending {
	if n.cardsRead {
		return ending{kind: endCut}
	}
	return ending{kind: endError, err: deadlineError()}
}

func (n *run) closeClient() {
	if c, ok := n.cl.(interface{ Close() }); ok {
		c.Close()
	}
}

// requests is the number of requests the client of the pass made.
func (n *run) requests() client.Counters {
	if n.cl == nil {
		return client.Counters{}
	}
	return n.cl.Counters().Sub(n.before)
}

// finish is step П9: the suspension, the result, the line of the log.
func (n *run) finish(end ending) Report {
	r := n.r
	key := n.rec.TeamID
	if end.kind == endCancel {
		r.log.Info("weeek sync: team=%s board=%d the pass is cancelled; nothing is written", key, n.ref.BoardID)
		return Report{Status: StatusCancelled, Stats: n.p.Stats, Requests: n.requests()}
	}

	fctx, cancel := context.WithTimeout(context.WithoutCancel(n.parent), finishTimeout)
	defer cancel()

	// The freshest record: the series and the counter of unconfirmed writes
	// are the ones the store holds now (an operator may have reset them since
	// the pass began). A failure to read it falls back on the record of П1.
	fresh := n.rec
	if g, err := r.store.Get(fctx, key); err == nil {
		fresh = g
	} else if errors.Is(err, binding.ErrNotFound) {
		return n.notRecorded(end, StatusGone, nil)
	}

	reqs := n.requests()
	now := r.now()
	res := binding.Result{
		LastPass: binding.LastPass{StartedAt: n.p.ClaimedAt, BlockerSkips: n.p.BlockerSkips},
	}
	var reason binding.SuspendedReason
	stats := n.p.Stats
	counters := binding.Counters{
		Created: stats.Created, Moved: stats.Moved(), ForcedDone: stats.ForcedDone,
		Conflicts: stats.Conflicts, Refused: stats.Refused,
	}
	streak := 0

	switch end.kind {
	case endOK:
		res.LastPass.Outcome = binding.OutcomeOK
		res.Unconfirmed = binding.Clear[binding.Unconfirmed]()
	case endCut:
		// A truncated pass advanced: no series, no pause, and the counter of
		// unconfirmed writes stays (the pass may not have reached the write),
		// unless this pass confirmed the very write it counts.
		res.LastPass.Outcome = binding.OutcomeOK
		n.clearConfirmed(fresh, &res)
	case endError:
		pe := end.err
		res.LastPass.Outcome = binding.OutcomeError
		streak = fresh.FailureStreak + 1
		switch pe.class {
		case ClassTokenRejected:
			pe, reason = n.tokenVerdict(fctx, pe)
			end.err = pe
		case ClassBoardUnavailable:
			reason = binding.SuspendedBoardUnavailable
		case ClassWriteUnconfirmed:
			key := n.p.UnconfirmedKey
			if key == "" {
				key = fmt.Sprintf("%d:-:-", pe.taskID)
			}
			count := 1
			if fresh.Unconfirmed != nil && fresh.Unconfirmed.Key == key {
				count = fresh.Unconfirmed.Streak + 1
			}
			res.Unconfirmed = binding.Replace(binding.Unconfirmed{Key: key, Streak: count})
			if count >= failureThreshold {
				reason = binding.SuspendedWriteUnconfirmed
			}
		}
		res.Error = &binding.LastError{Class: string(pe.class), Message: pe.text, At: now}
		// The pause: only when a request went to WEEEK in this pass, and not
		// when the pass suspends or the 401 was met with a replaced token
		// (the next call already carries the new one).
		if reason == "" && reqs.Total() > 0 && !(pe.class == ClassTokenRejected) {
			var hint time.Time
			if pe.retryAfter > 0 {
				hint = now.Add(pe.retryAfter)
			}
			ceil, _ := parseRetryMaxPause(r.env(EnvRetryMaxPause))
			res.RetryNotBefore = retryNotBefore(n.p.ClaimedAt, fresh.Interval(), streak, ceil, hint)
		}
		e := stats.Errors
		if !n.p.EndedOnCard {
			e++
		}
		if e < 1 {
			e = 1
		}
		counters.Errors = e
		if res.Unconfirmed.Op == binding.ChangeKeep {
			n.clearConfirmed(fresh, &res)
		}
	}
	res.LastPass.Counters = counters
	stats.Errors = counters.Errors
	res.LastPass.FinishedAt = now

	if n.snapshotComplete {
		res.Names = n.names()
	}
	// The degradation is computed by P4 from the whole snapshot and the cards:
	// a pass that did not get through P4 has nothing to replace it with, and the
	// block stays as it is.
	if n.cardsRead {
		res.Degraded = binding.Replace(cloneDegraded(n.p.Degraded))
	}

	rep := Report{Class: "", Stats: stats, Requests: reqs, Suspension: reason, RetryNotBefore: res.RetryNotBefore}
	if end.err != nil {
		rep.Class, rep.Err = end.err.class, end.err
	}
	switch end.kind {
	case endOK:
		rep.Status = StatusOK
	case endCut:
		rep.Status = StatusCut
	default:
		rep.Status = StatusError
	}

	// The suspension is written before the result: a failure between them
	// leaves the binding suspended without a fresh result, not the reverse.
	if reason != "" {
		applied, err := r.store.Suspend(fctx, key, n.ref, reason, now)
		switch {
		case err == nil:
			rep.SuspendApplied = applied
		case errors.Is(err, binding.ErrLeaseLost):
			return n.notRecorded(end, StatusLeaseLost, &rep)
		case errors.Is(err, binding.ErrAddressChanged):
			return n.notRecorded(end, StatusAddressChanged, &rep)
		case errors.Is(err, binding.ErrNotFound):
			return n.notRecorded(end, StatusGone, &rep)
		default:
			r.log.Warn("weeek sync: team=%s board=%d the suspension is not written: %v", key, n.ref.BoardID, err)
		}
	}
	if rep.SuspendApplied {
		rep.Status = StatusSuspended
	}

	if err := r.store.RecordResult(fctx, key, n.ref, res); err != nil {
		switch {
		case errors.Is(err, binding.ErrLeaseLost):
			return n.notRecorded(end, StatusLeaseLost, &rep)
		case errors.Is(err, binding.ErrAddressChanged):
			return n.notRecorded(end, StatusAddressChanged, &rep)
		case errors.Is(err, binding.ErrNotFound):
			return n.notRecorded(end, StatusGone, &rep)
		}
		// The store failed: the result is not saved, the line is written, the
		// next pass recomputes it.
		rep.Status, rep.Err = StatusStoreFailed, err
		r.log.Warn("weeek sync: team=%s board=%d the result is not written: %v", key, n.ref.BoardID, err)
		n.logLine(rep, end, streak)
		return rep
	}
	rep.Recorded = true
	rep.Streak = streak
	n.logLine(rep, end, streak)
	return rep
}

// clearConfirmed erases the counter of unconfirmed writes when this pass
// confirmed the very write it counts (status-sync spec, "Неподтверждённая
// запись", п. 3): a pass that ended otherwise, or was cut, still confirmed it.
func (n *run) clearConfirmed(fresh binding.Binding, res *binding.Result) {
	if fresh.Unconfirmed == nil {
		return
	}
	for _, k := range n.p.Confirmed {
		if k == fresh.Unconfirmed.Key {
			res.Unconfirmed = binding.Clear[binding.Unconfirmed]()
			return
		}
	}
}

// notRecorded ends a pass whose suspension or result the store refused: the
// pass writes its line and goes, and nothing of it reaches the record.
func (n *run) notRecorded(end ending, status Status, rep *Report) Report {
	var out Report
	if rep != nil {
		out = *rep
	} else {
		out = Report{Stats: n.p.Stats, Requests: n.requests()}
		if end.err != nil {
			out.Class, out.Err = end.err.class, end.err
		}
	}
	out.Status, out.Recorded = status, false
	n.logLine(out, end, 0)
	return out
}

// tokenVerdict decides what a 401 means. The record of the token is read
// again and compared with the one the request used: unchanged means the token
// is rejected for good and the binding is suspended; changed (or deleted)
// means the operator replaced it while the call was in flight, the pass ends
// with an error and the next call uses the new token. A failure of the secret
// store is an error of its own class and does not suspend.
func (n *run) tokenVerdict(ctx context.Context, pe *passError) (*passError, binding.SuspendedReason) {
	cred, ok := n.opener.last()
	if !ok {
		return pe, binding.SuspendedToken
	}
	same, err := n.r.tokens.Unchanged(ctx, cred)
	if err != nil {
		out := classify(err)
		if out.class == ClassInternal {
			out = &passError{class: ClassSecretsUnavailable, text: token.ErrSecretsUnavailable.Error(), cause: err}
		}
		return out, ""
	}
	if same {
		return pe, binding.SuspendedToken
	}
	return pe, ""
}

// names is the refresh of the cache of the names, from the whole snapshot.
func (n *run) names() *binding.Names {
	cols := make(map[int64]string, len(n.p.Snapshot.Columns))
	for _, c := range n.p.Snapshot.Columns {
		cols[c.ID] = c.Name
	}
	return &binding.Names{ProjectName: n.p.Snapshot.ProjectName, BoardName: n.p.Snapshot.BoardName, Columns: cols}
}

func cloneDegraded(d binding.Degraded) binding.Degraded {
	out := binding.Degraded{Rows: append([]binding.DegradedRow(nil), d.Rows...)}
	if d.Entry != nil {
		e := *d.Entry
		out.Entry = &e
	}
	return out
}
