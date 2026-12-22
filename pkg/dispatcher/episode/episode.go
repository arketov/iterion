// Package episode is the shared "record the outcome of a run episode" step:
// the ONE piece of code that turns a run's current record into the two things
// a board task keeps about it — the result on the card (last_run_status and
// friends, endings only) and the iterion auto-comment (one per episode).
//
// Every writer calls the same step with the same single input, the run id —
// the local write points (dispatcher, studio run service, `iterion resume`,
// the start-up reconcile) by direct call, the cloud outcome receiver from its
// event and its 60 s sweep. They differ only in WHEN they call. The step reads
// everything else from the run record at the moment of writing, never from an
// event or the caller's memory, and both of its writes are repeat-safe:
// the result write compares (last_run_id, last_run_at, the recorded tuple) and
// the comment is "append if the episode key is absent" — atomic in both board
// stores. Two callers racing on one episode leave one comment.
//
// A failure is a warning in the process log and nothing else: it never changes
// the run's status, a dispatcher decision, CLI output or an exit code, and the
// two writes are independent (a failed result does not stop the comment).
package episode

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/store"
)

// Author is the author of every auto-comment.
const Author = "iterion"

// nativeIssuePrefix marks a card of the native board; a foreign tracker's id
// ("github:repo#12") never carries it.
const nativeIssuePrefix = "native:"

// Kind says whether an episode is an ending or a pause.
type Kind int

const (
	// KindEnd is a run ending: finished, failed, failed_resumable, cancelled.
	// Endings also write the card's result.
	KindEnd Kind = iota + 1
	// KindPause is a pause: paused_waiting_human or paused_operator.
	KindPause
)

// Episode is what a run record says happened last.
type Episode struct {
	Kind Kind
	// Key is the episode key stored on the comment (data-model.md, the key
	// table): stable across redelivery, sweeps, replicas and processes.
	Key string
}

// IsForkStub reports whether run is the record a fork created and nobody has
// run yet: forked_from set, no recorded attempt, status cancelled, and no
// ending beyond the one the fork itself wrote (outcome_seq <= 1). It is an
// episode of nothing. A fork whose continuation started has an attempt; one
// whose continuation stopped before an attempt was written has outcome_seq > 1
// — both are ordinary episodes.
func IsForkStub(run *store.Run) bool {
	return run != nil &&
		run.ForkedFrom != "" &&
		len(run.Attempts) == 0 &&
		run.Status == store.RunStatusCancelled &&
		run.OutcomeSeq <= 1
}

// Of derives the episode of a run record, ok=false when there is none: a
// fork stub (checked before the key table), a status that is neither an ending
// nor a pause (queued, running), or a nil run.
func Of(run *store.Run) (Episode, bool) {
	if run == nil || IsForkStub(run) {
		return Episode{}, false
	}
	switch {
	case run.Status.IsTerminal():
		if run.OutcomeSeq >= 1 {
			return Episode{Kind: KindEnd, Key: fmt.Sprintf("run:%s:end:%d", run.ID, run.OutcomeSeq)}, true
		}
		// A run written before outcome_seq existed: status and the ending's
		// instant (finished_at, else updated_at).
		t := run.UpdatedAt
		if run.FinishedAt != nil && !run.FinishedAt.IsZero() {
			t = *run.FinishedAt
		}
		return Episode{Kind: KindEnd, Key: fmt.Sprintf("run:%s:end:%s:%s", run.ID, run.Status, unixSeconds(t))}, true
	case run.Status.IsPaused():
		if n := len(run.Attempts); n >= 1 {
			return Episode{Kind: KindPause, Key: fmt.Sprintf("run:%s:pause:%d", run.ID, n)}, true
		}
		interaction := "-"
		if run.Checkpoint != nil && run.Checkpoint.InteractionID != "" {
			interaction = run.Checkpoint.InteractionID
		}
		return Episode{Kind: KindPause, Key: fmt.Sprintf("run:%s:pause:%s:%s:%s", run.ID, run.Status, interaction, unixSeconds(run.UpdatedAt))}, true
	}
	return Episode{}, false
}

func unixSeconds(t time.Time) string {
	return strconv.FormatInt(t.UTC().Truncate(time.Second).Unix(), 10)
}

// ShortID is the run id as the studio shows it: the first 12 characters.
func ShortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// Comment renders the auto-comment of run's episode (FT-18, the closed list of
// six templates). The error text is the run's, whole and as is; the code part
// "<code> — " is dropped when the run has no failure code. ok=false for a
// status that has no template.
func Comment(run *store.Run) (string, bool) {
	if run == nil {
		return "", false
	}
	link := fmt.Sprintf("Run [%s](/runs/%s)", ShortID(run.ID), run.ID)
	switch run.Status {
	case store.RunStatusFinished:
		return link + " finished.", true
	case store.RunStatusFailed:
		return failureText(link+" failed", run), true
	case store.RunStatusFailedResumable:
		return failureText(link+" failed (resumable)", run), true
	case store.RunStatusCancelled:
		if run.Error != "" {
			return link + " was cancelled: " + run.Error, true
		}
		return link + " was cancelled.", true
	case store.RunStatusPausedWaitingHuman:
		return link + " is waiting for input.", true
	case store.RunStatusPausedOperator:
		return link + " was paused by an operator.", true
	}
	return "", false
}

// failureText is "<head>: <code> — <error>", with either part dropped when
// empty, and a bare "<head>." when the run carries neither.
func failureText(head string, run *store.Run) string {
	var detail string
	switch {
	case run.FailureCode != "" && run.Error != "":
		detail = string(run.FailureCode) + " — " + run.Error
	case run.FailureCode != "":
		detail = string(run.FailureCode)
	default:
		detail = run.Error
	}
	if detail == "" {
		return head + "."
	}
	return head + ": " + detail
}

// RunLoader is the read side of the run store the step needs.
type RunLoader interface {
	LoadRun(ctx context.Context, id string) (*store.Run, error)
}

// BoardFor picks the task store a run's episode is written to, from the run
// record: locally the board folder next to the runs folder the record lives
// in, in the cloud the board of the run's team. A nil store with a nil error
// means "no board for this run" — the step writes nothing, without a warning.
type BoardFor func(run *store.Run) (native.BoardStore, error)

// Logger is the slice of pkg/log the step uses; a nil Logger is silent.
type Logger interface {
	Warn(format string, args ...any)
	Debug(format string, args ...any)
}

// Step is the shared step. Runs and Board are required; Log is optional.
type Step struct {
	Runs  RunLoader
	Board BoardFor
	Log   Logger
}

// Result is what one Record call found and did.
type Result struct {
	// Episode is the episode of the run record, zero when there was none.
	Episode Episode
	// Confirmed is true when, afterwards, the episode's comment is on the
	// task — written by this call or found already written. A caller that
	// remembers confirmed episodes (the cloud receiver's pause memory) reads
	// it; false on every skip and every failure.
	Confirmed bool
	// Settled is true when the record in its current state needs nothing
	// more from the step, ever: the episode's comment is on the task, or the
	// record belongs to no task of this board (no task, a foreign tracker, no
	// board, a deleted task or record). Errors and non-episodes are not
	// settled. The cloud receiver remembers settled pauses so its sweep does
	// not read the same long pause every minute.
	Settled bool
	// Err is the joined failure of the step's writes and reads. It was
	// already logged as a warning; callers need not log it again, and must
	// not let it change anything else.
	Err error
}

// Record records the outcome of the episode run runID is in right now.
func (st *Step) Record(ctx context.Context, runID string) Result {
	runID = strings.TrimSpace(runID)
	if st == nil || st.Runs == nil || st.Board == nil || runID == "" {
		return Result{}
	}
	run, err := st.Runs.LoadRun(ctx, runID)
	if err != nil {
		// A run past its retention window is expected; any other load error
		// is an outage.
		if errors.Is(err, store.ErrRunNotFound) || errors.Is(err, store.ErrRunDeleted) {
			st.debug("episode: run %s: no record, nothing to write", runID)
			return Result{Settled: true}
		}
		return st.fail(runID, fmt.Errorf("load run: %w", err))
	}
	if run == nil {
		st.debug("episode: run %s: no record, nothing to write", runID)
		return Result{Settled: true}
	}
	return st.RecordRun(run)
}

// RecordRun is Record for a caller that has already read the run record (the
// cloud receiver's sweep reads it to decide whether to call at all): the same
// writes from the record it is handed. The record must be fresh — the step
// trusts it as the moment of writing.
func (st *Step) RecordRun(run *store.Run) Result {
	if st == nil || st.Board == nil || run == nil {
		return Result{}
	}
	runID := run.ID
	ep, ok := Of(run)
	if !ok {
		return Result{}
	}
	issueID := ""
	if run.Source != nil {
		issueID = run.Source.IssueID
	}
	if !strings.HasPrefix(issueID, nativeIssuePrefix) {
		// No task, or a foreign tracker's: not ours, not a problem.
		return Result{Episode: ep, Settled: true}
	}
	board, err := st.Board(run)
	if err != nil {
		return st.fail(runID, fmt.Errorf("open the task store: %w", err))
	}
	if board == nil {
		return Result{Episode: ep, Settled: true}
	}
	iss, err := board.Get(issueID)
	if err != nil {
		if errors.Is(err, tracker.ErrNotFound) {
			return Result{Episode: ep, Settled: true} // the task was deleted
		}
		return st.fail(runID, fmt.Errorf("read task %s: %w", issueID, err))
	}
	res := Result{Episode: ep}
	var errs []error
	// The cheap check, before any lock: what this process already knows of
	// the task (the store's memory, or one Mongo read) says whether each
	// write is still owed. Stale memory errs only toward "not written yet";
	// the write itself re-reads under the lock and decides again.
	if ep.Kind == KindEnd && outcomeOwed(iss, run) {
		o := outcomeOf(run)
		if err := board.SetRunOutcome(issueID, run.ID, o.status, o.errMsg, o.errCode, run.UpdatedAt); err != nil {
			errs = append(errs, fmt.Errorf("record the result on %s: %w", issueID, err))
		}
	}
	if hasEpisode(iss, ep.Key) {
		res.Confirmed = true
	} else if body, ok := Comment(run); ok {
		_, err := board.AddEpisodeComment(issueID, Author, body, ep.Key)
		switch {
		case err == nil:
			res.Confirmed = true
		case errors.Is(err, tracker.ErrNotFound):
			// Deleted between the read and the write: nothing is owed.
			res.Settled = true
		default:
			errs = append(errs, fmt.Errorf("comment on %s: %w", issueID, err))
		}
	}
	if len(errs) > 0 {
		res.Err = errors.Join(errs...)
		st.warn("episode: run %s: %v", runID, res.Err)
	}
	res.Settled = res.Err == nil && (res.Settled || res.Confirmed)
	return res
}

func (st *Step) fail(runID string, err error) Result {
	st.warn("episode: run %s: %v", runID, err)
	return Result{Err: err}
}

func (st *Step) warn(format string, args ...any) {
	if st.Log != nil {
		st.Log.Warn(format, args...)
	}
}

func (st *Step) debug(format string, args ...any) {
	if st.Log != nil {
		st.Log.Debug(format, args...)
	}
}

type outcome struct{ status, errMsg, errCode string }

// outcomeOf is the result tuple of an ending: a finished run carries no
// error, any other ending carries the run's error text and failure code.
func outcomeOf(run *store.Run) outcome {
	o := outcome{status: string(run.Status)}
	if run.Status != store.RunStatusFinished {
		o.errMsg = run.Error
		o.errCode = string(run.FailureCode)
	}
	return o
}

// outcomeOwed reports whether SetRunOutcome would change the card: it names
// this run, the recorded instant is not newer, and the tuple differs.
func outcomeOwed(iss *native.Issue, run *store.Run) bool {
	if iss.LastRunID == "" || iss.LastRunID != run.ID {
		return false
	}
	if iss.LastRunAt != nil && run.UpdatedAt.Before(*iss.LastRunAt) {
		return false
	}
	o := outcomeOf(run)
	return iss.LastRunStatus != o.status || iss.LastRunError != o.errMsg || iss.LastRunErrorCode != o.errCode
}

func hasEpisode(iss *native.Issue, key string) bool {
	for _, c := range iss.Comments {
		if c.Episode == key {
			return true
		}
	}
	return false
}
