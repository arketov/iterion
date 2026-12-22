// Package reconcile is the pass of the WEEEK board sync: what runs over one
// binding after the worker (pkg/weeek/worker) has claimed it. The core in this
// file owns the steps P1…P3 and P9 of the architecture spec ("Шаги П0…П10"):
// the record, the declaration of the native board, the snapshot of the project,
// the outcome of the pass (`ok`, `partial` or `error`), the health automaton of
// the binding (the suspension, the failure list, the cursor of the comments,
// the retry pause and the series of errors), how a deadline truncates a pass,
// how a panic is caught. The steps P4…P8.2 (the cards, the import, the status
// plan and its two stages of execution, the labels, the comments) are extension
// points, Steps; the order is fixed here and the core does not branch on the
// kind of data a step works on. The import fills P4 and P5 (import.go), the
// status fills P6, P7 and P8 (status.go, status_exec.go, stageb.go: the plan of
// the table of decisions as a pure function, stage A of its execution, and
// stage B, which writes the projection into WEEEK, confirms it by a read and
// advances the link); the labels fill P8.1 (labels.go, over the sets of
// labelsets.go); the comments fill P8.2 (comments.go, over the texts of
// comment_text.go; the import copies the comments of a new card,
// comment_copy.go). PassSteps is the assembly. The
// import works over every board of the project (the survey and the classes of
// the tasks: survey.go, classes.go; the names of the columns: columns.go; the
// own board of a task: ownboard.go), and so does the status, which carries the
// state of a card into the column of that name on the own board of its task.
// The import of a v1 record still works over its one board (bridge.go).
//
// The package depends on the client through the interface client.ProjectAPI,
// on the binding store, on the store of the native board and on the token
// record through a narrow interface. It does not import the worker: the worker
// declares the interface "run a pass" that Reconciler implements.
//
// What a pass writes without any step: nothing to WEEEK, nothing to the
// native board; the record of the binding gets the suspension (when WEEEK's
// answer asks for it) and the result, conditional on the owner of the lease
// and on the project the pass holds.
package reconcile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/token"
)

const (
	// PassBudget is the deadline of a pass counted from its claim when the
	// lease is the default one: the lease (5 minutes, no renewal) minus a
	// reserve of 60 seconds for the result and the release. A lease of another
	// length (EnvPassLease) moves it with it. No step of a write starts after it.
	PassBudget = binding.LeaseTTL - leaseReserve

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
type ClientFactory func(opener token.Opener) client.ProjectAPI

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
	// Budget replaces the budget of the lease (tests); zero is the length of
	// the lease of the claim minus the reserve.
	Budget time.Duration
	// Steps are the extension points P4…P8.2.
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
	// StatusPartial: the pass went to its end, or to its deadline, but some
	// boards, tags, tasks or comments were not processed; the result is
	// `partial` with the list of them.
	StatusPartial Status = "partial"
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
	// StatusAddressChanged: the operator changed the project (or the board of
	// a v1 record);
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
	// Class is the class of the error that ended the pass, "" without one.
	Class Class
	// Cut is the step of a pass the deadline truncated: import, status, labels
	// or comments; "" for a pass that was not truncated.
	Cut string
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
			r.log.Error("weeek sync: team=%s project=%d outcome=error class=%s panic outside the steps: %v\n%s",
				claimed.TeamID, claimed.ProjectID, ClassInternal, v, debug.Stack())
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
	cl     client.ProjectAPI
	before client.Counters

	// snapshotComplete: the snapshot of the project was read (the names are
	// then refreshed whatever the pass ended with).
	snapshotComplete bool
	// cardsRead: P4 is passed, so a deadline now only cuts the pass; p4Ran:
	// the step was there and ran, so the degradation it computed is the pass's.
	cardsRead bool
	p4Ran     bool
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
	// cut is the name of the step a truncated pass stopped at.
	cut string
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
		r.log.Info("weeek sync: team=%s project=%d the binding is gone; nothing is written", key, n.claimed.ProjectID)
		return Report{Status: StatusGone}
	case err != nil:
		r.log.Warn("weeek sync: team=%s project=%d the binding cannot be read, the pass is dropped: %v", key, n.claimed.ProjectID, err)
		return Report{Status: StatusStoreFailed, Err: err}
	case !rec.Enabled || rec.Suspended():
		r.log.Info("weeek sync: team=%s project=%d the binding is off or suspended since the claim; nothing is written", key, n.claimed.ProjectID)
		return Report{Status: StatusSkipped}
	case rec.ProjectID != n.ref.ProjectID || rec.BoardID != n.ref.BoardID:
		r.log.Info("weeek sync: team=%s project=%d the project or the board changed since the claim; nothing is written", key, n.claimed.ProjectID)
		return Report{Status: StatusAddressChanged}
	}
	n.rec = rec
	budget := r.budget
	if budget <= 0 {
		budget = budgetOf(n.claimed)
	}
	deadline := claimedAt.Add(budget)
	pctx, cancel := context.WithTimeout(n.parent, deadline.Sub(r.now()))
	defer cancel()
	n.pctx = pctx
	n.p = &Pass{
		Binding: rec, Ref: n.ref, ClaimedAt: claimedAt, Deadline: deadline,
		Native: r.native, Now: r.now, Log: r.log, CommentCursor: priorCursor(rec),
	}

	end := n.steps()
	return n.finish(end)
}

// steps runs П1b…П8.2 and tells how they ended.
func (n *run) steps() ending {
	r := n.r

	// The ceiling of the retry pause and the length of the lease are read at
	// the start of the pass; a wrong value is an error of the pass, and no
	// request to WEEEK is made.
	if _, ok := parseRetryMaxPause(r.env(EnvRetryMaxPause)); !ok {
		return ending{kind: endError, err: &passError{class: ClassMisconfigured, text: textRetryPauseConfig}}
	}
	if _, ok := ParsePassLease(r.env(EnvPassLease)); !ok {
		return ending{kind: endError, err: &passError{class: ClassMisconfigured, text: textPassLeaseConfig}}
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
		return n.endingOf(err, "")
	}

	// П3: the snapshot of the project; the tags only when the binding maps
	// some.
	withTags := len(n.rec.TagMap) > 0
	var snap client.ProjectSnapshot
	if err := n.guard("P3", func() error {
		n.opener = &recordingOpener{inner: r.tokens}
		n.cl = r.newClient(n.opener)
		n.before = n.cl.Counters()
		n.p.WEEEK = n.cl
		var err error
		snap, err = n.cl.ProjectSnapshot(n.pctx, n.ref.ProjectID, withTags)
		return err
	}); err != nil {
		return n.endingOf(err, "")
	}
	if snap.Outcome == client.ProjectMissing {
		return ending{kind: endError, err: &passError{class: ClassProjectUnavailable, text: textProjectMissing}}
	}
	n.p.Project = snap
	if n.ref.BoardID != 0 {
		// The bridge of the v1 steps (bridge.go).
		v1, found, read := v1Board(snap, n.ref.BoardID)
		if !found {
			return ending{kind: endError, err: &passError{class: ClassBoardUnavailable, text: textBoardMissing}}
		}
		n.p.Snapshot, n.p.v1Read = v1, read
	}
	n.snapshotComplete = true
	n.p.snapshotFailures(withTags)

	// П4…П8.2, in the fixed order; each is empty until its package fills it.
	for _, s := range r.steps {
		if n.parent.Err() != nil {
			return ending{kind: endCancel}
		}
		if s.run != nil {
			if n.pctx.Err() != nil {
				return n.deadlineEnding(s.cut)
			}
			n.p.step = s.name
			if err := n.guard(s.name, func() error { return n.latched(s.run(n.pctx, n.p)) }); err != nil {
				return n.endingOf(err, s.cut)
			}
		}
		if s.readsCards {
			n.cardsRead, n.p4Ran = true, s.run != nil
		}
	}
	if n.parent.Err() != nil {
		return ending{kind: endCancel}
	}
	return ending{kind: endOK}
}

// latched is the error of a step, or the one that stopped the client during it:
// a step that went on past such an error still ends the pass with it (after a
// 429 no request is made and the pass is an error), and of several 429 answers
// the pass carries the largest hint.
func (n *run) latched(err error) error {
	l, ok := n.cl.(interface{ Latched() error })
	if !ok {
		return err
	}
	stopped := l.Latched()
	switch {
	case stopped == nil:
		return err
	case err == nil, client.IsClass(err, client.ClassRateLimited) && client.IsClass(stopped, client.ClassRateLimited):
		return stopped
	}
	return err
}

// guard runs a step under the catch of panics: a panic is the error
// internal_error of this pass, a line at Error level (which reaches the error
// tracker through the hook of the log) and nothing more; the worker and the
// other bindings go on.
func (n *run) guard(name string, fn func() error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			n.r.log.Error("weeek sync: team=%s project=%d panic in step %s: %v\n%s", n.rec.TeamID, n.ref.ProjectID, name, v, debug.Stack())
			err = &passError{class: ClassInternal, text: textInternal, detail: fmt.Sprintf("panic in step %s: %v", name, v)}
		}
	}()
	return fn()
}

// endingOf turns the error a step returned into the end of the pass: a
// cancellation of the server, the deadline of the pass, or an error of a
// class. cut names the step for a truncated pass.
func (n *run) endingOf(err error, cut string) ending {
	if n.parent.Err() != nil {
		return ending{kind: endCancel}
	}
	if (isContextEnd(err) && n.pctx.Err() != nil) || errors.Is(err, ErrDeadline) {
		return n.deadlineEnding(cut)
	}
	return ending{kind: endError, err: classify(err)}
}

// deadlineEnding is the end of a pass whose deadline came. After the cards
// were read it only cuts the pass (the pass advanced and the next one goes
// on); before that nothing was written and the pass is an error of class
// weeek_unavailable.
func (n *run) deadlineEnding(cut string) ending {
	if n.cardsRead {
		return ending{kind: endCut, cut: cut}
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
		r.log.Info("weeek sync: team=%s project=%d the pass is cancelled; nothing is written", key, n.ref.ProjectID)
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
		return n.notRecorded(end, StatusGone, nil, n.p.CommentCursor)
	}

	reqs := n.requests()
	now := r.now()
	res := binding.Result{
		LastPass: binding.LastPass{
			StartedAt: n.p.ClaimedAt, BlockerSkips: n.p.BlockerSkips, CommentCursor: n.p.CommentCursor,
		},
	}
	var reason binding.SuspendedReason
	stats := n.p.Stats
	counters := binding.Counters{
		Created: stats.Created, Moved: stats.Moved(), ForcedDone: stats.ForcedDone,
		Conflicts: stats.Conflicts, Refused: stats.Refused,
	}
	streak := 0

	// The unconfirmed write the pass counts, and how many passes in a row it
	// has now been unconfirmed: the third ends the pass with it.
	cand := n.p.unconfirmed
	count := 0
	if cand != nil {
		count = unconfirmedStreak(fresh, cand.key)
		if count >= failureThreshold && end.kind != endError {
			end = ending{kind: endError, err: classify(cand.err)}
			n.p.UnconfirmedKey, n.p.EndedOnCard = cand.key, true
		}
	}

	switch end.kind {
	case endOK, endCut:
		// A pass that went to its end, or was cut, is no error: the series
		// ends and there is no pause. What it could not do is its list.
		res.LastPass.Outcome = binding.OutcomeOK
		if len(n.p.Failures) > 0 {
			res.LastPass.Outcome = binding.OutcomePartial
			res.LastPass.Failures = n.p.Failures
		}
		counters.Errors = n.p.itemCount()
		// Only a whole `ok` pass clears the counter of unconfirmed writes: a
		// cut or partial one may not have reached the write, so it clears the
		// counter only of a write it confirmed.
		if end.kind == endOK && res.LastPass.Outcome == binding.OutcomeOK {
			res.Unconfirmed = binding.Clear[binding.Unconfirmed]()
		} else {
			n.clearSettled(fresh, &res)
		}
	case endError:
		pe := end.err
		res.LastPass.Outcome = binding.OutcomeError
		streak = fresh.FailureStreak + 1
		switch pe.class {
		case ClassTokenRejected:
			pe, reason = n.tokenVerdict(fctx, pe)
			end.err = pe
		case ClassForbidden:
			// A 403 of a list that no board or task is behind: the token has
			// no access to the project at all.
			if pe.level == client.LevelBinding {
				reason = binding.SuspendedToken
			}
		case ClassProjectUnavailable:
			reason = binding.SuspendedProjectUnavailable
		case ClassBoardUnavailable:
			reason = binding.SuspendedBoardUnavailable
		case ClassWriteUnconfirmed:
			key := n.p.UnconfirmedKey
			if key == "" {
				key = fmt.Sprintf("%d:-:-", pe.taskID)
			}
			streakOf := unconfirmedStreak(fresh, key)
			res.Unconfirmed = binding.Replace(binding.Unconfirmed{Key: key, Streak: streakOf})
			if streakOf >= failureThreshold {
				reason = binding.SuspendedWriteUnconfirmed
			}
		}
		// A third unconfirmed write suspends even when another error ended the
		// pass, unless that error has a suspension of its own.
		if cand != nil && count >= failureThreshold && reason == "" {
			reason = binding.SuspendedWriteUnconfirmed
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
		// A suspension and a refused token leave the cursor where it was.
		if reason != "" || pe.class == ClassTokenRejected {
			res.LastPass.CommentCursor = priorCursor(n.rec)
		}
		e := max(stats.Errors, n.p.itemCount())
		if !n.p.EndedOnCard {
			e++
		}
		counters.Errors = max(e, 1)
		if res.Unconfirmed.Op == binding.ChangeKeep {
			n.clearSettled(fresh, &res)
		}
	}
	if cand != nil {
		res.Unconfirmed = binding.Replace(binding.Unconfirmed{Key: cand.key, Streak: count})
	}
	res.LastPass.Counters = counters
	stats.Errors = counters.Errors
	res.LastPass.FinishedAt = now

	if n.snapshotComplete {
		res.Names = n.names()
	}
	// The degradation is computed by P4 from the whole snapshot and the cards:
	// a pass that did not get through P4, or did not read every board it works
	// over, has nothing to replace it with, and the block stays as it is. The
	// skips are the readout of a whole pass: a status step that did not go over
	// every card leaves the ones of the record.
	if n.p4Ran && !n.p.keepDegraded && n.boardsRead() {
		d := cloneDegraded(n.p.Degraded)
		if !n.p.SkipsDone && fresh.Degraded != nil {
			d.Skips = slices.Clone(fresh.Degraded.Skips)
		}
		res.Degraded = binding.Replace(d)
	}

	rep := Report{Cut: end.cut, Stats: stats, Requests: reqs, Suspension: reason, RetryNotBefore: res.RetryNotBefore}
	if end.err != nil {
		rep.Class, rep.Err = end.err.class, end.err
	}
	switch {
	case end.kind == endError:
		rep.Status = StatusError
	case res.LastPass.Outcome == binding.OutcomePartial:
		rep.Status = StatusPartial
	case end.kind == endCut:
		rep.Status = StatusCut
	default:
		rep.Status = StatusOK
	}

	// The suspension is written before the result: a failure between them
	// leaves the binding suspended without a fresh result, not the reverse.
	if reason != "" {
		applied, err := r.store.Suspend(fctx, key, n.ref, reason, now)
		switch {
		case err == nil:
			rep.SuspendApplied = applied
		case errors.Is(err, binding.ErrLeaseLost):
			return n.notRecorded(end, StatusLeaseLost, &rep, res.LastPass.CommentCursor)
		case errors.Is(err, binding.ErrAddressChanged):
			return n.notRecorded(end, StatusAddressChanged, &rep, res.LastPass.CommentCursor)
		case errors.Is(err, binding.ErrNotFound):
			return n.notRecorded(end, StatusGone, &rep, res.LastPass.CommentCursor)
		default:
			r.log.Warn("weeek sync: team=%s project=%d the suspension is not written: %v", key, n.ref.ProjectID, err)
		}
	}
	if rep.SuspendApplied {
		rep.Status = StatusSuspended
	}

	if err := r.store.RecordResult(fctx, key, n.ref, res); err != nil {
		switch {
		case errors.Is(err, binding.ErrLeaseLost):
			return n.notRecorded(end, StatusLeaseLost, &rep, res.LastPass.CommentCursor)
		case errors.Is(err, binding.ErrAddressChanged):
			return n.notRecorded(end, StatusAddressChanged, &rep, res.LastPass.CommentCursor)
		case errors.Is(err, binding.ErrNotFound):
			return n.notRecorded(end, StatusGone, &rep, res.LastPass.CommentCursor)
		}
		// The store failed: the result is not saved, the line is written, the
		// next pass recomputes it.
		rep.Status, rep.Err = StatusStoreFailed, err
		r.log.Warn("weeek sync: team=%s project=%d the result is not written: %v", key, n.ref.ProjectID, err)
		n.logLine(rep, end, streak, res.LastPass.CommentCursor)
		return rep
	}
	rep.Recorded = true
	rep.Streak = streak
	n.logLine(rep, end, streak, res.LastPass.CommentCursor)
	return rep
}

// boardsRead says the pass read every board it works over: the board of a v1
// record, else every board of the project.
func (n *run) boardsRead() bool {
	if n.ref.BoardID != 0 {
		return n.p.v1Read
	}
	return n.snapshotComplete && !slices.ContainsFunc(n.p.Project.Boards, func(b client.BoardSnapshot) bool { return !b.Read })
}

// priorCursor is the comment cursor of the last result that a pass carries on;
// zero when the step of the comments does not apply to the binding.
func priorCursor(rec binding.Binding) int64 {
	if rec.LastPass == nil || !(rec.CommentsFromWeeek || rec.CommentsToWeeek) {
		return 0
	}
	return rec.LastPass.CommentCursor
}

// unconfirmedStreak is the number of passes in a row the write with the key has
// been unconfirmed, this one included.
func unconfirmedStreak(fresh binding.Binding, key string) int {
	if fresh.Unconfirmed != nil && fresh.Unconfirmed.Key == key {
		return fresh.Unconfirmed.Streak + 1
	}
	return 1
}

// clearSettled erases the counter of unconfirmed writes when this pass is over
// with the task it counts (status-sync spec, "Неподтверждённая запись", п. 3):
// it confirmed the very write, or it decided about the task and left nothing of
// it unconfirmed. A pass that ended otherwise, or was cut, still did.
func (n *run) clearSettled(fresh binding.Binding, res *binding.Result) {
	if fresh.Unconfirmed == nil {
		return
	}
	key := fresh.Unconfirmed.Key
	id, _, _ := strings.Cut(key, ":")
	task, _ := strconv.ParseInt(id, 10, 64)
	if slices.Contains(n.p.Confirmed, key) || n.p.settled[task] {
		res.Unconfirmed = binding.Clear[binding.Unconfirmed]()
	}
}

// notRecorded ends a pass whose suspension or result the store refused: the
// pass writes its line and goes, and nothing of it reaches the record.
func (n *run) notRecorded(end ending, status Status, rep *Report, cursor int64) Report {
	var out Report
	if rep != nil {
		out = *rep
	} else {
		out = Report{Cut: end.cut, Stats: n.p.Stats, Requests: n.requests()}
		if end.err != nil {
			out.Class, out.Err = end.err.class, end.err
		}
	}
	out.Status, out.Recorded = status, false
	n.logLine(out, end, 0, cursor)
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

// names is the refresh of the cache of the names, from the snapshot of the
// project: the project and, when they were read, the tags of the workspace; on
// a v1 record also its board and, when the board was read, its columns.
func (n *run) names() *binding.Names {
	out := &binding.Names{ProjectName: n.p.Project.ProjectName}
	if n.p.Project.TagsRead {
		out.Tags = make(map[int64]string, len(n.p.Project.Tags))
		for _, t := range n.p.Project.Tags {
			out.Tags[t.ID] = t.Title
		}
	}
	if n.ref.BoardID == 0 {
		return out
	}
	out.BoardName = n.p.Snapshot.BoardName
	if n.p.v1Read {
		out.Columns = make(map[int64]string, len(n.p.Snapshot.Columns))
		for _, c := range n.p.Snapshot.Columns {
			out.Columns[c.ID] = c.Name
		}
	}
	return out
}

func cloneDegraded(d binding.Degraded) binding.Degraded {
	out := binding.Degraded{
		Rows:  append([]binding.DegradedRow(nil), d.Rows...),
		Skips: append([]binding.DegradedSkip(nil), d.Skips...),
	}
	if d.Entry != nil {
		e := *d.Entry
		out.Entry = &e
	}
	return out
}
