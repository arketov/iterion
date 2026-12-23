package episode

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/store"
)

const testRunID = "0123456789abcdef0123"

var at0 = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

func unix(t time.Time) string { return fmt.Sprint(t.Unix()) }

func run(status store.RunStatus, mutate func(*store.Run)) *store.Run {
	r := &store.Run{ID: testRunID, Status: status, UpdatedAt: at0}
	if mutate != nil {
		mutate(r)
	}
	return r
}

func attempts(n int) []store.RunAttempt {
	out := make([]store.RunAttempt, n)
	for i := range out {
		out[i] = store.RunAttempt{ID: fmt.Sprintf("a%d", i+1)}
	}
	return out
}

// ---------------------------------------------------------------------------
// the key table (data-model.md, "Ключ эпизода")
// ---------------------------------------------------------------------------

func TestEpisodeKeyTable(t *testing.T) {
	finishedAt := at0.Add(-90 * time.Second)
	cases := []struct {
		name     string
		run      *store.Run
		wantKey  string
		wantKind Kind
		wantNone bool
	}{
		{name: "ending with outcome_seq", run: run(store.RunStatusFinished, func(r *store.Run) { r.OutcomeSeq = 1 }),
			wantKey: "run:" + testRunID + ":end:1", wantKind: KindEnd},
		{name: "second ending of the same run", run: run(store.RunStatusFailedResumable, func(r *store.Run) { r.OutcomeSeq = 2 }),
			wantKey: "run:" + testRunID + ":end:2", wantKind: KindEnd},
		{name: "cancelled ending", run: run(store.RunStatusCancelled, func(r *store.Run) { r.OutcomeSeq = 1 }),
			wantKey: "run:" + testRunID + ":end:1", wantKind: KindEnd},
		{name: "fallback ending uses finished_at", run: run(store.RunStatusFailed, func(r *store.Run) { r.FinishedAt = &finishedAt }),
			wantKey: "run:" + testRunID + ":end:failed:" + unix(finishedAt), wantKind: KindEnd},
		{name: "fallback ending without finished_at uses updated_at", run: run(store.RunStatusFinished, nil),
			wantKey: "run:" + testRunID + ":end:finished:" + unix(at0), wantKind: KindEnd},
		{name: "fallback ending truncates to the second", run: run(store.RunStatusFinished, func(r *store.Run) { r.UpdatedAt = at0.Add(999 * time.Millisecond) }),
			wantKey: "run:" + testRunID + ":end:finished:" + unix(at0), wantKind: KindEnd},
		{name: "pause after one attempt", run: run(store.RunStatusPausedWaitingHuman, func(r *store.Run) { r.Attempts = attempts(1) }),
			wantKey: "run:" + testRunID + ":pause:1", wantKind: KindPause},
		{name: "pause after the answer, second attempt", run: run(store.RunStatusPausedWaitingHuman, func(r *store.Run) { r.Attempts = attempts(2) }),
			wantKey: "run:" + testRunID + ":pause:2", wantKind: KindPause},
		{name: "operator pause", run: run(store.RunStatusPausedOperator, func(r *store.Run) { r.Attempts = attempts(3) }),
			wantKey: "run:" + testRunID + ":pause:3", wantKind: KindPause},
		{name: "fallback pause carries the pending interaction", run: run(store.RunStatusPausedWaitingHuman, func(r *store.Run) {
			r.Checkpoint = &store.Checkpoint{InteractionID: "int-7"}
		}), wantKey: "run:" + testRunID + ":pause:paused_waiting_human:int-7:" + unix(at0), wantKind: KindPause},
		{name: "fallback pause without an interaction", run: run(store.RunStatusPausedOperator, nil),
			wantKey: "run:" + testRunID + ":pause:paused_operator:-:" + unix(at0), wantKind: KindPause},
		{name: "queued is no episode", run: run(store.RunStatusQueued, nil), wantNone: true},
		{name: "running is no episode", run: run(store.RunStatusRunning, func(r *store.Run) { r.Attempts = attempts(1) }), wantNone: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ep, ok := Of(tc.run)
			if tc.wantNone {
				if ok {
					t.Fatalf("Of = %+v; want no episode", ep)
				}
				return
			}
			if !ok || ep.Key != tc.wantKey || ep.Kind != tc.wantKind {
				t.Fatalf("Of = (%+v, %v); want key %q kind %v", ep, ok, tc.wantKey, tc.wantKind)
			}
		})
	}
	if _, ok := Of(nil); ok {
		t.Error("Of(nil) reported an episode")
	}
}

func TestForkStubIsNoEpisodeAndOnlyWhenAllFourConditionsHold(t *testing.T) {
	stub := func(mutate func(*store.Run)) *store.Run {
		return run(store.RunStatusCancelled, func(r *store.Run) {
			r.ForkedFrom = "parent-run"
			r.OutcomeSeq = 1
			if mutate != nil {
				mutate(r)
			}
		})
	}
	// The stub: forked_from, no attempt, cancelled, outcome_seq <= 1.
	if ep, ok := Of(stub(nil)); ok {
		t.Errorf("a fork stub gave the episode %+v; want none", ep)
	}
	// A stub of an older version (no outcome_seq) gives no fallback-form episode either.
	if ep, ok := Of(stub(func(r *store.Run) { r.OutcomeSeq = 0 })); ok {
		t.Errorf("a legacy fork stub gave the episode %+v; want none — the stub check runs before the key table", ep)
	}
	// Rolling the stub back or cancelling it again leaves the record as it was: still a stub.
	if _, ok := Of(stub(nil)); ok {
		t.Error("a rolled-back stub became an episode")
	}

	notStubs := []struct {
		name string
		run  *store.Run
		key  string
	}{
		{"an attempt was recorded (the continuation started)", stub(func(r *store.Run) { r.Attempts = attempts(1) }), "run:" + testRunID + ":end:1"},
		{"outcome_seq above 1 (the continuation stopped before an attempt)", stub(func(r *store.Run) { r.OutcomeSeq = 2 }), "run:" + testRunID + ":end:2"},
		{"no forked_from", run(store.RunStatusCancelled, func(r *store.Run) { r.OutcomeSeq = 1 }), "run:" + testRunID + ":end:1"},
		{"status is not cancelled", run(store.RunStatusFailed, func(r *store.Run) { r.ForkedFrom = "parent-run"; r.OutcomeSeq = 1 }), "run:" + testRunID + ":end:1"},
	}
	for _, tc := range notStubs {
		t.Run("not a stub: "+tc.name, func(t *testing.T) {
			ep, ok := Of(tc.run)
			if !ok || ep.Key != tc.key {
				t.Fatalf("Of = (%+v, %v); want the ordinary episode %q", ep, ok, tc.key)
			}
		})
	}

	// The continuation of a stub: a paused episode, then the next ending whose
	// outcome_seq is one above the stub's.
	paused := run(store.RunStatusPausedWaitingHuman, func(r *store.Run) {
		r.ForkedFrom = "parent-run"
		r.OutcomeSeq = 1
		r.Attempts = attempts(1)
	})
	if ep, ok := Of(paused); !ok || ep.Key != "run:"+testRunID+":pause:1" {
		t.Errorf("continued stub pause = (%+v, %v); want pause:1", ep, ok)
	}
	cancelled := run(store.RunStatusCancelled, func(r *store.Run) {
		r.ForkedFrom = "parent-run"
		r.OutcomeSeq = 2
		r.Attempts = attempts(1)
	})
	if ep, ok := Of(cancelled); !ok || ep.Key != "run:"+testRunID+":end:2" {
		t.Errorf("continued stub ending = (%+v, %v); want end:2", ep, ok)
	}
}

// ---------------------------------------------------------------------------
// the six texts (FT-18)
// ---------------------------------------------------------------------------

func TestCommentTexts(t *testing.T) {
	link := "Run [0123456789ab](/runs/" + testRunID + ")"
	cases := []struct {
		name string
		run  *store.Run
		want string
	}{
		{"finished", run(store.RunStatusFinished, func(r *store.Run) { r.Error = "ignored" }), link + " finished."},
		{"failed with code and error", run(store.RunStatusFailed, func(r *store.Run) {
			r.FailureCode = "SANDBOX_DRIVER_UNAVAILABLE"
			r.Error = "sandbox: strict mode requested\nbut no runtime available"
		}), link + " failed: SANDBOX_DRIVER_UNAVAILABLE — sandbox: strict mode requested\nbut no runtime available"},
		{"failed without a code drops the code part", run(store.RunStatusFailed, func(r *store.Run) { r.Error = "boom" }), link + " failed: boom"},
		{"failed resumable", run(store.RunStatusFailedResumable, func(r *store.Run) { r.FailureCode = "RATE_LIMIT"; r.Error = "slow down" }),
			link + " failed (resumable): RATE_LIMIT — slow down"},
		{"cancelled without a reason", run(store.RunStatusCancelled, nil), link + " was cancelled."},
		{"cancelled with a reason", run(store.RunStatusCancelled, func(r *store.Run) { r.Error = "stopped by an operator" }), link + " was cancelled: stopped by an operator"},
		{"waiting for input", run(store.RunStatusPausedWaitingHuman, nil), link + " is waiting for input."},
		{"paused by an operator", run(store.RunStatusPausedOperator, nil), link + " was paused by an operator."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Comment(tc.run)
			if !ok || got != tc.want {
				t.Fatalf("Comment = (%q, %v); want %q", got, ok, tc.want)
			}
		})
	}
	if got, ok := Comment(run(store.RunStatusRunning, nil)); ok {
		t.Errorf("Comment(running) = %q; want no text", got)
	}
	r := run(store.RunStatusFinished, func(r *store.Run) { r.ID = "short" })
	if got, _ := Comment(r); got != "Run [short](/runs/short) finished." {
		t.Errorf("short id: %q", got)
	}
}

// ---------------------------------------------------------------------------
// the step
// ---------------------------------------------------------------------------

type fakeRuns map[string]*store.Run

func (f fakeRuns) LoadRun(_ context.Context, id string) (*store.Run, error) {
	r, ok := f[id]
	if !ok {
		return nil, store.ErrRunNotFound
	}
	c := *r
	return &c, nil
}

type captureLog struct {
	mu            sync.Mutex
	warns, debugs []string
}

func (l *captureLog) Warn(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.warns = append(l.warns, fmt.Sprintf(format, args...))
}

func (l *captureLog) Debug(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.debugs = append(l.debugs, fmt.Sprintf(format, args...))
}

func (l *captureLog) warnCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.warns)
}

// countingBoard counts the writes the step makes and can fail either.
type countingBoard struct {
	native.BoardStore
	outcomes, comments atomic.Int32
	failOutcome        error
	failComment        error
}

func (b *countingBoard) SetRunOutcome(id, runID, status, errMsg, errCode string, at time.Time) error {
	b.outcomes.Add(1)
	if b.failOutcome != nil {
		return b.failOutcome
	}
	return b.BoardStore.SetRunOutcome(id, runID, status, errMsg, errCode, at)
}

func (b *countingBoard) AddEpisodeComment(id, author, body, episode string) (bool, error) {
	b.comments.Add(1)
	if b.failComment != nil {
		return false, b.failComment
	}
	return b.BoardStore.AddEpisodeComment(id, author, body, episode)
}

type fixture struct {
	t     *testing.T
	root  string
	board *native.Store
	cb    *countingBoard
	runs  fakeRuns
	log   *captureLog
	step  *Step
	card  *native.Issue
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	board, err := native.NewStore(root)
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = board.Close() })
	card, err := board.Create(native.Issue{Title: "card", State: native.StateReady})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := board.SetLastRun(card.ID, testRunID, ""); err != nil {
		t.Fatalf("SetLastRun: %v", err)
	}
	f := &fixture{t: t, root: root, board: board, cb: &countingBoard{BoardStore: board}, runs: fakeRuns{}, log: &captureLog{}, card: card}
	f.step = &Step{
		Runs:  f.runs,
		Board: func(*store.Run) (native.BoardStore, error) { return f.cb, nil },
		Log:   f.log,
	}
	return f
}

// put stores the run record as the step will read it, tied to the card.
func (f *fixture) put(status store.RunStatus, mutate func(*store.Run)) {
	f.t.Helper()
	f.runs[testRunID] = run(status, func(r *store.Run) {
		r.Source = &store.RunSource{Kind: store.RunSourceKindDispatcher, IssueID: f.card.ID}
		if mutate != nil {
			mutate(r)
		}
	})
}

func (f *fixture) comments() []native.Comment {
	f.t.Helper()
	got, err := f.board.Get(f.card.ID)
	if err != nil {
		f.t.Fatalf("Get: %v", err)
	}
	return got.Comments
}

func (f *fixture) eventTypes() []native.EventType {
	f.t.Helper()
	events, err := f.board.ListIssueEvents(f.card.ID)
	if err != nil {
		f.t.Fatalf("ListIssueEvents: %v", err)
	}
	out := make([]native.EventType, len(events))
	for i, e := range events {
		out[i] = e.Type
	}
	return out
}

func countType(types []native.EventType, want native.EventType) int {
	n := 0
	for _, ty := range types {
		if ty == want {
			n++
		}
	}
	return n
}

func TestRecordFinishedWritesTheResultThenOneCommentAndARepeatWritesNothing(t *testing.T) {
	f := newFixture(t)
	f.put(store.RunStatusFinished, func(r *store.Run) { r.OutcomeSeq = 1 })

	res := f.step.Record(context.Background(), testRunID)
	if res.Err != nil || !res.Confirmed || !res.Settled || res.Episode.Key != "run:"+testRunID+":end:1" {
		t.Fatalf("Record = %+v; want a confirmed, settled ending", res)
	}
	cs := f.comments()
	if len(cs) != 1 {
		t.Fatalf("comments = %d; want 1", len(cs))
	}
	want := "Run [0123456789ab](/runs/" + testRunID + ") finished."
	if cs[0].Body != want || cs[0].Author != "iterion" || cs[0].Episode != "run:"+testRunID+":end:1" {
		t.Errorf("comment = %+v; want %q by iterion with the episode key", cs[0], want)
	}
	got, _ := f.board.Get(f.card.ID)
	if got.LastRunStatus != "finished" || got.LastRunAt == nil || !got.LastRunAt.Equal(at0) {
		t.Errorf("result = (%q, %v); want finished at %v", got.LastRunStatus, got.LastRunAt, at0)
	}
	// The result first, the comment second.
	types := f.eventTypes()
	iUpd, iCom := -1, -1
	for i, ty := range types {
		switch ty {
		case native.EvtIssueUpdated:
			iUpd = i
		case native.EvtIssueComment:
			iCom = i
		}
	}
	if iUpd < 0 || iCom < 0 || iUpd > iCom {
		t.Errorf("events %v; want the result's issue_updated before issue_comment_added", types)
	}

	// The same ending delivered again, then offered by a sweep: nothing is
	// written and — the cheap check — neither write is even attempted.
	outcomes, comments := f.cb.outcomes.Load(), f.cb.comments.Load()
	eventsBefore := len(types)
	for i := 0; i < 2; i++ {
		if res := f.step.Record(context.Background(), testRunID); res.Err != nil || !res.Confirmed {
			t.Fatalf("repeat Record = %+v", res)
		}
	}
	if len(f.comments()) != 1 {
		t.Errorf("comments = %d after a repeat; want 1", len(f.comments()))
	}
	if n := len(f.eventTypes()); n != eventsBefore {
		t.Errorf("journal grew %d → %d on a repeat", eventsBefore, n)
	}
	if f.cb.outcomes.Load() != outcomes || f.cb.comments.Load() != comments {
		t.Errorf("a repeat reached the store (result calls %d → %d, comment calls %d → %d); the in-memory check should have stopped it before the lock",
			outcomes, f.cb.outcomes.Load(), comments, f.cb.comments.Load())
	}
}

func TestRecordFailedCarriesTheCodeAndTheWholeErrorOnTheCardAndInTheComment(t *testing.T) {
	f := newFixture(t)
	f.put(store.RunStatusFailed, func(r *store.Run) {
		r.OutcomeSeq = 1
		r.FailureCode = "GAVE_UP"
		r.Error = "fixer gave up after 3 tries\nlast: timeout"
	})
	f.step.Record(context.Background(), testRunID)
	got, _ := f.board.Get(f.card.ID)
	if got.LastRunStatus != "failed" || got.LastRunError != "fixer gave up after 3 tries\nlast: timeout" || got.LastRunErrorCode != "GAVE_UP" {
		t.Errorf("result = (%q, %q, %q)", got.LastRunStatus, got.LastRunError, got.LastRunErrorCode)
	}
	if cs := f.comments(); len(cs) != 1 || !strings.HasSuffix(cs[0].Body, "failed: GAVE_UP — fixer gave up after 3 tries\nlast: timeout") {
		t.Errorf("comments = %+v", cs)
	}
}

func TestRecordALateWriteToTheRunAfterTheEndingDoesNotAddAComment(t *testing.T) {
	f := newFixture(t)
	f.put(store.RunStatusFinished, func(r *store.Run) { r.OutcomeSeq = 1 })
	f.step.Record(context.Background(), testRunID)
	// The branch push refreshes updated_at minutes after the status: the key
	// does not move, because outcome_seq did not.
	f.runs[testRunID].UpdatedAt = at0.Add(7 * time.Minute)
	f.step.Record(context.Background(), testRunID)
	if n := len(f.comments()); n != 1 {
		t.Fatalf("comments = %d after updated_at moved; want 1", n)
	}
}

func TestRecordPauseAnswerPauseOnTheSameNodeGivesTwoWaitingComments(t *testing.T) {
	f := newFixture(t)
	f.put(store.RunStatusPausedWaitingHuman, func(r *store.Run) { r.OutcomeSeq = 0; r.Attempts = attempts(1) })
	f.step.Record(context.Background(), testRunID)
	f.step.Record(context.Background(), testRunID) // same pause again

	// The answer resumes the run: another attempt, running, no episode.
	f.put(store.RunStatusRunning, func(r *store.Run) { r.Attempts = attempts(2) })
	if res := f.step.Record(context.Background(), testRunID); res.Confirmed || res.Err != nil {
		t.Errorf("a running run gave %+v; want nothing", res)
	}
	f.put(store.RunStatusPausedWaitingHuman, func(r *store.Run) { r.Attempts = attempts(2); r.UpdatedAt = at0.Add(time.Hour) })
	f.step.Record(context.Background(), testRunID)

	cs := f.comments()
	if len(cs) != 2 {
		t.Fatalf("comments = %d; want 2 (one per pause)", len(cs))
	}
	want := "Run [0123456789ab](/runs/" + testRunID + ") is waiting for input."
	if cs[0].Body != want || cs[1].Body != want || cs[0].Episode == cs[1].Episode {
		t.Errorf("comments = %+v; want template 5 twice under two keys", cs)
	}
	if got, _ := f.board.Get(f.card.ID); got.LastRunStatus != "" {
		t.Errorf("a pause wrote the result %q; pauses write no result", got.LastRunStatus)
	}
}

func TestRecordFailedResumableContinuationFailedResumableGivesTwoComments(t *testing.T) {
	f := newFixture(t)
	f.put(store.RunStatusFailedResumable, func(r *store.Run) { r.OutcomeSeq = 1; r.Error = "e1"; r.FailureCode = "C1"; r.Attempts = attempts(1) })
	f.step.Record(context.Background(), testRunID)
	f.put(store.RunStatusRunning, func(r *store.Run) { r.OutcomeSeq = 1; r.Attempts = attempts(2) })
	f.step.Record(context.Background(), testRunID)
	f.put(store.RunStatusFailedResumable, func(r *store.Run) {
		r.OutcomeSeq = 2
		r.Error = "e2"
		r.FailureCode = "C2"
		r.Attempts = attempts(2)
		r.UpdatedAt = at0.Add(time.Minute)
	})
	f.step.Record(context.Background(), testRunID)
	f.step.Record(context.Background(), testRunID)

	cs := f.comments()
	if len(cs) != 2 {
		t.Fatalf("comments = %d; want 2", len(cs))
	}
	if !strings.HasSuffix(cs[0].Body, "failed (resumable): C1 — e1") || !strings.HasSuffix(cs[1].Body, "failed (resumable): C2 — e2") {
		t.Errorf("comments = %+v", cs)
	}
	if got, _ := f.board.Get(f.card.ID); got.LastRunError != "e2" || got.LastRunErrorCode != "C2" {
		t.Errorf("the card reads (%q, %q); want the second ending's result", got.LastRunError, got.LastRunErrorCode)
	}
}

func TestRecordForkStubWritesNothingAndItsContinuationIsAnOrdinaryEpisode(t *testing.T) {
	f := newFixture(t)
	f.put(store.RunStatusCancelled, func(r *store.Run) {
		r.ForkedFrom = "parent"
		r.OutcomeSeq = 1
		r.Error = "forked"
	})
	if res := f.step.Record(context.Background(), testRunID); res.Confirmed || res.Err != nil {
		t.Fatalf("stub Record = %+v; want nothing", res)
	}
	if len(f.comments()) != 0 {
		t.Errorf("a fork stub got a comment")
	}
	if got, _ := f.board.Get(f.card.ID); got.LastRunStatus != "" {
		t.Errorf("a fork stub wrote the result %q", got.LastRunStatus)
	}
	if f.cb.outcomes.Load() != 0 || f.cb.comments.Load() != 0 {
		t.Errorf("the step touched the store for a stub")
	}

	// Continued, then cancelled again: outcome_seq is one above the stub's.
	f.put(store.RunStatusCancelled, func(r *store.Run) {
		r.ForkedFrom = "parent"
		r.OutcomeSeq = 2
		r.Attempts = attempts(1)
	})
	f.step.Record(context.Background(), testRunID)
	cs := f.comments()
	if len(cs) != 1 || cs[0].Episode != "run:"+testRunID+":end:2" {
		t.Fatalf("comments = %+v; want one under end:2", cs)
	}
}

func TestRecordIsASilentNoOpWithoutATaskOrARecord(t *testing.T) {
	f := newFixture(t)

	// no run record
	if res := f.step.Record(context.Background(), "missing-run"); res.Err != nil || res.Confirmed {
		t.Errorf("missing record: %+v", res)
	}
	// no source
	f.put(store.RunStatusFinished, func(r *store.Run) { r.OutcomeSeq = 1; r.Source = nil })
	f.step.Record(context.Background(), testRunID)
	// empty issue id
	f.put(store.RunStatusFinished, func(r *store.Run) { r.OutcomeSeq = 1; r.Source.IssueID = "" })
	f.step.Record(context.Background(), testRunID)
	// a foreign tracker
	f.put(store.RunStatusFinished, func(r *store.Run) { r.OutcomeSeq = 1; r.Source.IssueID = "github:acme/repo#12" })
	if res := f.step.Record(context.Background(), testRunID); !res.Settled {
		t.Errorf("a foreign tracker's run should be settled (nothing will ever be owed): %+v", res)
	}
	// a task that is not there
	f.put(store.RunStatusFinished, func(r *store.Run) {
		r.OutcomeSeq = 1
		r.Source.IssueID = "native:00000000-0000-4000-8000-000000000000"
	})
	f.step.Record(context.Background(), testRunID)
	// no board for the run
	f.put(store.RunStatusFinished, func(r *store.Run) { r.OutcomeSeq = 1 })
	none := &Step{Runs: f.runs, Board: func(*store.Run) (native.BoardStore, error) { return nil, nil }, Log: f.log}
	none.Record(context.Background(), testRunID)
	// an empty id and a nil step
	f.step.Record(context.Background(), "  ")
	var nilStep *Step
	nilStep.Record(context.Background(), testRunID)

	if f.log.warnCount() != 0 {
		t.Errorf("warnings = %v; want none for a missing record, task or foreign tracker", f.log.warns)
	}
	if len(f.comments()) != 0 || f.cb.outcomes.Load() != 0 || f.cb.comments.Load() != 0 {
		t.Errorf("a no-op case wrote something")
	}
}

func TestRecordNonEpisodicStatusWritesNothing(t *testing.T) {
	f := newFixture(t)
	for _, st := range []store.RunStatus{store.RunStatusQueued, store.RunStatusRunning} {
		f.put(st, func(r *store.Run) { r.Attempts = attempts(1) })
		if res := f.step.Record(context.Background(), testRunID); res.Confirmed || res.Settled || res.Err != nil {
			t.Errorf("%s: %+v; want nothing and not settled", st, res)
		}
	}
	if len(f.comments()) != 0 || f.cb.comments.Load() != 0 {
		t.Error("a non-episodic status wrote a comment")
	}
}

func TestRecordWritesTheCommentButNotTheResultWhenTheCardNamesAnotherRun(t *testing.T) {
	f := newFixture(t)
	if err := f.board.SetLastRun(f.card.ID, "a-newer-run", ""); err != nil {
		t.Fatalf("SetLastRun: %v", err)
	}
	f.put(store.RunStatusFailed, func(r *store.Run) { r.OutcomeSeq = 1; r.Error = "boom" })
	f.step.Record(context.Background(), testRunID)
	if len(f.comments()) != 1 {
		t.Errorf("comments = %d; want the comment even when the card moved on", len(f.comments()))
	}
	if got, _ := f.board.Get(f.card.ID); got.LastRunStatus != "" {
		t.Errorf("the result %q was written for a run the card no longer reports", got.LastRunStatus)
	}
}

func TestRecordTheTwoWritesAreIndependentAndAFailureIsOnlyAWarning(t *testing.T) {
	t.Run("the result fails, the comment still lands", func(t *testing.T) {
		f := newFixture(t)
		f.cb.failOutcome = errors.New("disk full")
		f.put(store.RunStatusFinished, func(r *store.Run) { r.OutcomeSeq = 1 })
		res := f.step.Record(context.Background(), testRunID)
		if res.Err == nil || res.Settled {
			t.Errorf("Record = %+v; want the failure reported and the record not settled", res)
		}
		if len(f.comments()) != 1 {
			t.Errorf("comments = %d; the comment must not wait for the result", len(f.comments()))
		}
		if f.log.warnCount() != 1 || !strings.Contains(f.log.warns[0], "disk full") {
			t.Errorf("warnings = %v; want one naming the cause", f.log.warns)
		}
		// The next attempt completes it.
		f.cb.failOutcome = nil
		if res := f.step.Record(context.Background(), testRunID); res.Err != nil || !res.Settled {
			t.Fatalf("retry = %+v", res)
		}
		if got, _ := f.board.Get(f.card.ID); got.LastRunStatus != "finished" {
			t.Errorf("result after the retry = %q", got.LastRunStatus)
		}
		if len(f.comments()) != 1 {
			t.Errorf("comments = %d after the retry; want 1", len(f.comments()))
		}
	})
	t.Run("the comment fails, the result still lands", func(t *testing.T) {
		f := newFixture(t)
		f.cb.failComment = errors.New("store busy")
		f.put(store.RunStatusFinished, func(r *store.Run) { r.OutcomeSeq = 1 })
		res := f.step.Record(context.Background(), testRunID)
		if res.Err == nil || res.Confirmed {
			t.Errorf("Record = %+v; want the failure reported", res)
		}
		if got, _ := f.board.Get(f.card.ID); got.LastRunStatus != "finished" {
			t.Errorf("result = %q; want it written despite the comment failing", got.LastRunStatus)
		}
		if f.log.warnCount() != 1 {
			t.Errorf("warnings = %v; want exactly one", f.log.warns)
		}
	})
	t.Run("the task store does not open", func(t *testing.T) {
		f := newFixture(t)
		f.put(store.RunStatusFinished, func(r *store.Run) { r.OutcomeSeq = 1 })
		broken := &Step{Runs: f.runs, Log: f.log, Board: func(*store.Run) (native.BoardStore, error) { return nil, errors.New("board.json is corrupt") }}
		res := broken.Record(context.Background(), testRunID)
		if res.Err == nil || f.log.warnCount() != 1 {
			t.Errorf("Record = %+v, warnings %v; want one warning", res, f.log.warns)
		}
	})
	t.Run("the run record cannot be read", func(t *testing.T) {
		f := newFixture(t)
		bad := &Step{Runs: failingRuns{}, Board: f.step.Board, Log: f.log}
		res := bad.Record(context.Background(), testRunID)
		if res.Err == nil || f.log.warnCount() != 1 {
			t.Errorf("Record = %+v, warnings %v; want one warning", res, f.log.warns)
		}
	})
}

type failingRuns struct{}

func (failingRuns) LoadRun(context.Context, string) (*store.Run, error) {
	return nil, errors.New("mongo unreachable")
}

// A deleted task between the read and the write is not a failure.
type vanishingBoard struct{ native.BoardStore }

func (vanishingBoard) AddEpisodeComment(string, string, string, string) (bool, error) {
	return false, tracker.ErrNotFound
}

func TestRecordATaskDeletedBeforeTheCommentIsNotAWarning(t *testing.T) {
	f := newFixture(t)
	f.put(store.RunStatusPausedWaitingHuman, func(r *store.Run) { r.Attempts = attempts(1) })
	step := &Step{Runs: f.runs, Log: f.log, Board: func(*store.Run) (native.BoardStore, error) { return vanishingBoard{f.board}, nil }}
	res := step.Record(context.Background(), testRunID)
	if res.Err != nil || f.log.warnCount() != 0 || !res.Settled || res.Confirmed {
		t.Errorf("Record = %+v, warnings %v; want a settled no-op", res, f.log.warns)
	}
}

// Two writers of one episode — here two stores over one board folder, as two
// processes would be — leave one comment and one result write.
func TestRecordTwoWritersOnTwoStoresLeaveOneComment(t *testing.T) {
	f := newFixture(t)
	other, err := native.NewStore(f.root)
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = other.Close() })
	f.put(store.RunStatusFinished, func(r *store.Run) { r.OutcomeSeq = 1 })
	boards := []native.BoardStore{f.board, other}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		b := boards[i%2]
		wg.Add(1)
		go func() {
			defer wg.Done()
			step := &Step{Runs: f.runs, Log: f.log, Board: func(*store.Run) (native.BoardStore, error) { return b, nil }}
			if res := step.Record(context.Background(), testRunID); res.Err != nil {
				t.Errorf("Record: %v", res.Err)
			}
		}()
	}
	wg.Wait()
	disk, err := native.NewStore(f.root)
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = disk.Close() })
	got, err := disk.Get(f.card.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(got.Comments) != 1 {
		t.Fatalf("comments = %d; want 1", len(got.Comments))
	}
	if got.LastRunStatus != "finished" {
		t.Errorf("result = %q", got.LastRunStatus)
	}
}
