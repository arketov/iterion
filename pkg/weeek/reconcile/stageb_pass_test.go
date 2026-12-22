package reconcile

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П of stage B (status-sync spec, "Проекция карточки в WEEEK"; the step
// P8): the pass over the real local store of the native board, the real binding
// store, the real client and the fake WEEEK server, with the cards whose plan
// writes to WEEEK: the order of the two writes, the one confirming read, the
// link advanced only after it, the partial failure, the write that WEEEK
// accepts and does not apply, and the alignment after a refused exit. The
// tasks and cards are synthetic.

// writeLog is the writes the fake server got so far, in order, as
// "<task>/<write>".
func (h *harness) writeLog() []string {
	var out []string
	for _, e := range h.w.Log() {
		if e.Kind == client.KindWrite {
			out = append(out, strings.TrimPrefix(e.Path, "/tm/tasks/"))
		}
	}
	return out
}

// wantWrites requires the writes after the first `since` to be exactly want.
func (h *harness) wantWrites(since int, want ...string) {
	h.t.Helper()
	got := h.writeLog()
	if len(got) < since {
		h.t.Fatalf("the journal has %d writes, fewer than the %d before", len(got), since)
	}
	if g, w := strings.Join(got[since:], ","), strings.Join(want, ","); g != w {
		h.t.Fatalf("writes = [%s], want [%s]", g, w)
	}
}

// weeekTask is the column and the flag of a task as WEEEK holds them.
func (h *harness) weeekTask(id int64) (col int64, done bool) {
	h.t.Helper()
	spec, ok := h.w.Task(id)
	if !ok || len(spec.Places) == 0 {
		h.t.Fatalf("task %d is not on the fake board", id)
	}
	return spec.Places[0].Column, spec.Completed
}

func (h *harness) wantTask(id, col int64, done bool) {
	h.t.Helper()
	if c, d := h.weeekTask(id); c != col || d != done {
		h.t.Fatalf("task %d: column %d completed %v, want %d and %v", id, c, d, col, done)
	}
}

func (h *harness) wantLink(task int64, state string, col int64, done bool) {
	h.t.Helper()
	l := h.card(task).BoardLink
	if l.State != state || l.ColumnID != col || l.Completed != done {
		h.t.Fatalf("link of task %d = %+v, want %s / %d / %v", task, *l, state, col, done)
	}
}

// quiet runs n passes over a state nothing changes and requires each of them
// to write nothing to either board and to read no task (НФТ-2).
func (h *harness) quiet(r *Reconciler, cards, n int) {
	h.t.Helper()
	before, c0 := h.fingerprint(), h.w.Counts()
	for i := 0; i < n; i++ {
		rep := h.run(r)
		requireStatus(h.t, rep, StatusOK)
		wantBuckets(h.t, rep, Stats{Processed: cards, Unchanged: cards})
		wantIdentity(h.t, rep)
		if got := h.fingerprint(); got != before {
			h.t.Fatalf("pass %d changed the native board:\nbefore %s\nafter  %s", i+1, before, got)
		}
	}
	if c := h.w.Counts(); c.Write != c0.Write || c.Task != c0.Task {
		h.t.Fatalf("the quiet passes made %d writes and %d task reads to WEEEK", c.Write-c0.Write, c.Task-c0.Task)
	}
}

func lastPassLine(t *testing.T, h *harness) string {
	t.Helper()
	l := h.logs.passLines()
	if len(l) == 0 {
		t.Fatal("no line of the pass in the log")
	}
	return l[len(l)-1]
}

// ---- the projection and its order --------------------------------------------

func TestStageB_ACardMovedInIterionPutsTheTaskInTheColumnOfItsStateWithOneConfirmingRead(t *testing.T) {
	// ФТ-6.1, ФТ-18.1 (one extra read per task in the usual case), НФТ-6.1.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.operatorMove(5001, native.StateInProgress)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, MovedToWeeek: 1})
	wantIdentity(t, rep)
	h.wantWrites(0, "5001/board-column")
	if got := h.w.Counts().Task; got != 1 {
		t.Fatalf("%d task reads, want exactly one confirming read", got)
	}
	h.wantTask(5001, colProg, false)
	h.wantLink(5001, native.StateInProgress, colProg, false)
	if c := h.card(5001); c.State != native.StateInProgress || c.StateReason != "" {
		t.Fatalf("the card itself was rewritten: %s / %q", c.State, c.StateReason)
	}
	if lp := h.get().LastPass; lp.Counters.Moved != 1 || lp.Counters.Errors != 0 {
		t.Fatalf("the record's counters = %+v", lp.Counters)
	}
	line := lastPassLine(t, h)
	for _, want := range []string{"processed=1 unchanged=0 moved=1 (to_card=0 to_weeek=1 reopened=0)", "requests=structure:4,task:1,comments:0,write:1"} {
		if !strings.Contains(line, want) {
			t.Fatalf("the line of the pass lacks %q: %s", want, line)
		}
	}
	h.quiet(r, 1, 3)
}

func TestStageB_AColumnAndTheFlagOfDoneAreWrittenColumnFirstAndTheFlagLast(t *testing.T) {
	// ФТ-15.1 and the order "the flag last".
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateInProgress, colProg, false)
	h.operatorMove(5001, native.StateDone)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, MovedToWeeek: 1})
	h.wantWrites(0, "5001/board-column", "5001/complete")
	if got := h.w.Counts().Task; got != 1 {
		t.Fatalf("%d task reads, want one", got)
	}
	h.wantTask(5001, colDone, true)
	h.wantLink(5001, native.StateDone, colDone, true)
	h.quiet(r, 1, 3)
}

func TestStageB_AReopenedCardClearsTheFlagFirstAndMovesTheColumnLast(t *testing.T) {
	// ФТ-15.2, ФТ-10.2: the order "the flag first"; the reopened card does not
	// return to done while the task is not completed, and returns by the
	// ordinary forced done once it is.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateDone, colDone, true)
	h.operatorReopen(5001, native.StateReady)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, MovedToWeeek: 1})
	h.wantWrites(0, "5001/un-complete", "5001/board-column")
	h.wantTask(5001, colReady, false)
	h.wantLink(5001, native.StateReady, colReady, false)
	if c := h.card(5001); c.State != native.StateReady {
		t.Fatalf("the reopened card went to %s", c.State)
	}
	h.quiet(r, 1, 3)

	h.w.OperatorComplete(5001)
	n := len(h.writeLog())
	rep = h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, ForcedDone: 1})
	if c := h.card(5001); c.State != native.StateDone || c.StateReason != tracker.ReasonWeeekCompleted {
		t.Fatalf("card = %s / %q, want done / weeek_completed", c.State, c.StateReason)
	}
	h.wantWrites(n) // the forced done writes nothing to WEEEK (ФТ-15.3)
}

func TestStageB_AReopenedCardWhoseTaskStaysInTheColumnOfDoneIsClosedAgainOnTheValuesAfterTheWrite(t *testing.T) {
	// С-2 then С-1 (ОВ-5.6): reopened into a state with no column, the card has
	// its flag cleared and the task stays in the column of done, which also
	// means "completed": the forced done is checked on the values after the
	// confirmed write and closes the card in the same stage.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateDone, colDone, true)
	h.operatorReopen(5001, native.StateInbox)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, ForcedDone: 1})
	wantIdentity(t, rep)
	h.wantWrites(0, "5001/un-complete")
	h.wantTask(5001, colDone, false)
	if c := h.card(5001); c.State != native.StateDone || c.StateReason != tracker.ReasonWeeekCompleted {
		t.Fatalf("card = %s / %q, want done / weeek_completed", c.State, c.StateReason)
	}
	h.wantLink(5001, native.StateDone, colDone, false)
	h.quiet(r, 1, 3)
}

func TestStageB_TheFlagOfDoneIsWrittenWhenDoneHasNoColumn(t *testing.T) {
	// ФТ-4 and ФТ-15: the flag does not depend on the map; the column is not
	// written for a state without a row.
	h := newStatusHarness(t, mapRows(native.StateDone))
	h.pair(5001, native.StateInProgress, colProg, false)
	h.operatorMove(5001, native.StateDone)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, MovedToWeeek: 1})
	h.wantWrites(0, "5001/complete")
	h.wantTask(5001, colProg, true)
	h.wantLink(5001, native.StateDone, colProg, true)
	h.quiet(r, 1, 3)
}

func TestStageB_ACardMovedToAStateWithoutAColumnWritesNothing(t *testing.T) {
	// ФТ-4.1 at the level of stage B: nothing to write, so no read either.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.operatorMove(5001, native.StateReview)
	r := h.reconciler()
	rep := h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, Unchanged: 1})
	h.wantWrites(0)
	if got := h.w.Counts().Task; got != 0 {
		t.Fatalf("%d task reads for a projection with nothing to write", got)
	}
}

// ---- conflicts won by the card ---------------------------------------------------

func TestStageB_TheCardWinsAConflictByItsLaterMoveAndTheTaskFollowsIt(t *testing.T) {
	// ФТ-8.1, the card's side: both moved; the task moved long ago.
	h := conflictHarness(t, mapRows(), time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC), nil)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Conflicts: 1})
	wantIdentity(t, rep)
	h.wantWrites(0, "5001/board-column")
	h.wantTask(5001, colProg, false)
	if c := h.card(5001); c.State != native.StateInProgress || c.StateReason != "" {
		t.Fatalf("the card moved: %s / %q", c.State, c.StateReason)
	}
	h.wantLink(5001, native.StateInProgress, colProg, false)
	if lp := h.get().LastPass; lp.Counters.Conflicts != 1 {
		t.Fatalf("the record's counters = %+v", lp.Counters)
	}
	log := h.logs.all()
	for _, want := range []string{"conflict resolved", "winner=card", "basis=newer", "task_time=2001-01-01T00:00:00Z"} {
		if !strings.Contains(log, want) {
			t.Fatalf("the line of the conflict lacks %q:\n%s", want, log)
		}
	}
	h.quiet(r, 1, 3) // a repeated pass: no new conflict, no write
}

// ---- the alignment after a refused exit ---------------------------------------

func TestStageB_ATaskMovedOutOfDoneIsPutBackInItsColumnAndTheRefusalIsRecorded(t *testing.T) {
	// С-6, ФТ-10.1, ФТ-7.5.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateDone, colDone, true)
	h.w.OperatorMove(5001, colReady)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Refused: 1})
	wantIdentity(t, rep)
	h.wantWrites(0, "5001/board-column")
	h.wantTask(5001, colDone, true)
	c := h.card(5001)
	if c.State != native.StateDone {
		t.Fatalf("the card left done: %s", c.State)
	}
	cf := c.BoardLink.Conflict
	if cf == nil || cf.From != native.StateDone || cf.To != native.StateReady || cf.ColumnID != colReady || cf.Reason != ReasonExitFromDone {
		t.Fatalf("the refusal on the link: %+v", cf)
	}
	if !strings.Contains(h.logs.all(), "terminal exit refused") {
		t.Fatalf("the refusal is not in the log:\n%s", h.logs.all())
	}
	first := cf.At
	h.quiet(r, 1, 3)
	if got := h.card(5001).BoardLink.Conflict; got == nil || !got.At.Equal(first) {
		t.Fatalf("the refusal changed on a quiet pass: %+v", got)
	}
}

func TestStageB_TheFlagAPersonClearedOnADoneCardIsSetAgain(t *testing.T) {
	// С-9, ФТ-10: no refusal block (it is not a refused move), the bucket
	// `refused`, a line of the log.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateDone, colDone, true)
	h.w.OperatorUncomplete(5001)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Refused: 1})
	h.wantWrites(0, "5001/complete")
	h.wantTask(5001, colDone, true)
	h.wantLink(5001, native.StateDone, colDone, true)
	if h.card(5001).BoardLink.Conflict != nil {
		t.Fatal("a refusal block was written for the flag")
	}
	if !strings.Contains(h.logs.all(), "completion flag of a done card restored") {
		t.Fatalf("the event is not in the log:\n%s", h.logs.all())
	}
	h.quiet(r, 1, 3)
}

func TestStageB_AParkedCardWithACompletedTaskPullsTheTaskBackToItsColumn(t *testing.T) {
	// С-8 with the alignment: the card stays parked, the column of the task is
	// put back; the flag is not touched.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateBlocked, colBlocked, false)
	h.w.OperatorMove(5001, colReady)
	h.w.OperatorComplete(5001)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Refused: 1})
	h.wantWrites(0, "5001/board-column")
	h.wantTask(5001, colBlocked, true)
	if c := h.card(5001); c.State != native.StateBlocked || c.BoardLink.Conflict == nil || c.BoardLink.Conflict.Reason != ReasonTaskCompleted {
		t.Fatalf("card %s, link %+v", c.State, *c.BoardLink)
	}
	h.quiet(r, 1, 3)
}

func TestStageB_ACardParkedByADecisionPullsTheTaskBackWhenAPersonMovedItOut(t *testing.T) {
	// С-12 with the alignment.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateInProgress, colProg, false)
	h.operatorMove(5001, native.StateBlocked)
	h.w.OperatorMove(5001, colReady)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Refused: 1})
	h.wantWrites(0, "5001/board-column")
	h.wantTask(5001, colBlocked, false)
	if c := h.card(5001); c.State != native.StateBlocked || c.BoardLink.Conflict == nil || c.BoardLink.Conflict.Reason != ReasonCardAlsoMoved {
		t.Fatalf("card %s, link %+v", c.State, *c.BoardLink)
	}
	h.quiet(r, 1, 3)
}

// ---- the write that is not confirmed ---------------------------------------------

func unconfirmedHarness(t *testing.T) (*harness, *Reconciler, *weeektest.Rule) {
	t.Helper()
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.operatorMove(5001, native.StateInProgress)
	rule := h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/board-column", Action: weeektest.NoChange()})
	return h, h.reconciler(), rule
}

// wantFailures requires the items of the failure list of a partial pass to be
// exactly these, as "<operation>:<task>:<class>".
func (h *harness) wantFailures(rep Report, want ...string) {
	h.t.Helper()
	requireStatus(h.t, rep, StatusPartial)
	lp := h.get().LastPass
	var got []string
	for _, f := range lp.Failures {
		got = append(got, fmt.Sprintf("%s:%d:%s", f.Operation, f.TaskID, f.Class))
	}
	if lp.Outcome != binding.OutcomePartial || strings.Join(got, ",") != strings.Join(want, ",") {
		h.t.Fatalf("outcome %s, failures = %v, want %v", lp.Outcome, got, want)
	}
}

func TestStageB_ASuccessThatChangedNothingIsNotConfirmedAndNothingAdvances(t *testing.T) {
	// ФТ-18.1: 200 success:true without a change of the task. The card is an
	// item of a partial pass, the card and the link are as they were, the count
	// of the series is 1 with the key of the write, and the next tick tries
	// again.
	h, r, _ := unconfirmedHarness(t)
	before := h.fingerprint()

	rep := h.run(r)
	h.wantFailures(rep, "confirm_task:5001:write_unconfirmed")
	wantBuckets(t, rep, Stats{Processed: 1, Errors: 1})
	if got := h.fingerprint(); got != before {
		t.Fatalf("the native board changed:\nbefore %s\nafter  %s", before, got)
	}
	h.wantTask(5001, colReady, false)
	b := h.get()
	if b.Unconfirmed == nil || b.Unconfirmed.Key != "5001:103:-" || b.Unconfirmed.Streak != 1 {
		t.Fatalf("unconfirmed = %+v", b.Unconfirmed)
	}
	if b.FailureStreak != 0 || !b.RetryNotBefore.IsZero() || b.SuspendedReason != "" {
		t.Fatalf("streak %d, retry %v, suspended %q: one task is no error of the pass", b.FailureStreak, b.RetryNotBefore, b.SuspendedReason)
	}
	if lp := b.LastPass; lp.Counters.Errors != 1 || lp.Counters.Moved != 0 {
		t.Fatalf("the record's counters = %+v", lp.Counters)
	}
	if rep.Requests.Write != 1 || rep.Requests.Task != 1 {
		t.Fatalf("requests = %+v, want one write and one confirming read", rep.Requests)
	}

	rep = h.later(r)
	h.wantFailures(rep, "confirm_task:5001:write_unconfirmed")
	if b := h.get(); b.Unconfirmed == nil || b.Unconfirmed.Streak != 2 {
		t.Fatalf("after the second pass: %+v", b.Unconfirmed)
	}
	if got := h.fingerprint(); got != before {
		t.Fatal("the native board changed on the second pass")
	}
}

func TestStageB_TheThirdPassInARowWithTheSameUnconfirmedWriteSuspendsTheBinding(t *testing.T) {
	// ФТ-18.2.
	h, r, _ := unconfirmedHarness(t)
	before := h.fingerprint()
	var rep Report
	for i := 1; i <= 3; i++ {
		rep = h.later(r)
		if i < 3 {
			h.wantFailures(rep, "confirm_task:5001:write_unconfirmed")
		} else {
			requireClass(t, rep, ClassWriteUnconfirmed)
		}
		if b := h.get(); b.Unconfirmed == nil || b.Unconfirmed.Streak != i {
			t.Fatalf("pass %d: unconfirmed = %+v", i, b.Unconfirmed)
		}
	}
	requireStatus(t, rep, StatusSuspended)
	b := h.get()
	if b.SuspendedReason != binding.SuspendedWriteUnconfirmed || !b.Enabled || !b.RetryNotBefore.IsZero() {
		t.Fatalf("suspended %q, enabled %v, retry %v", b.SuspendedReason, b.Enabled, b.RetryNotBefore)
	}
	if got := h.fingerprint(); got != before {
		t.Fatal("the native board changed over the three passes")
	}
	if n := len(h.writeLog()); n != 3 {
		t.Fatalf("%d writes over three passes, want one per pass", n)
	}
	if line := lastPassLine(t, h); !strings.Contains(line, "outcome=suspended") || !strings.Contains(line, "class=write_unconfirmed") {
		t.Fatalf("the line of the pass: %s", line)
	}
}

func TestStageB_AConfirmedWriteErasesTheCountOfTheSeries(t *testing.T) {
	// ФТ-18.2: the third pass would have suspended; the write is confirmed
	// before it, and the counter is gone.
	h, r, rule := unconfirmedHarness(t)
	requireStatus(t, h.run(r), StatusPartial)
	h.w.CancelRule(rule)

	rep := h.later(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, MovedToWeeek: 1})
	if b := h.get(); b.Unconfirmed != nil || b.FailureStreak != 0 {
		t.Fatalf("unconfirmed %+v, streak %d", b.Unconfirmed, b.FailureStreak)
	}
	h.wantTask(5001, colProg, false)
	h.wantLink(5001, native.StateInProgress, colProg, false)
}

func TestStageB_AConfirmedWriteErasesTheCountEvenWhenTheNextCardFailsTheSamePass(t *testing.T) {
	h := newStatusHarness(t, mapRows())
	for _, id := range []int64{5001, 5002} {
		h.pair(id, native.StateReady, colReady, false)
		h.operatorMove(id, native.StateInProgress)
	}
	rule := h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/5001/board-column", Action: weeektest.NoChange()})
	r := h.reconciler()
	// The card after the unconfirmed one is carried out in the same pass.
	rep := h.run(r)
	h.wantFailures(rep, "confirm_task:5001:write_unconfirmed")
	wantBuckets(t, rep, Stats{Processed: 2, MovedToWeeek: 1, Errors: 1})
	h.wantTask(5002, colProg, false)
	h.operatorMove(5002, native.StateReady)
	if b := h.get(); b.Unconfirmed == nil || b.Unconfirmed.Key != "5001:103:-" {
		t.Fatalf("unconfirmed = %+v", b.Unconfirmed)
	}
	h.w.CancelRule(rule)
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/5002/board-column", Action: weeektest.Respond(503, "")})

	rep = h.later(r)
	h.wantFailures(rep, "move_column:5002:weeek_unavailable")
	wantBuckets(t, rep, Stats{Processed: 2, MovedToWeeek: 1, Errors: 1})
	if b := h.get(); b.Unconfirmed != nil {
		t.Fatalf("the confirmed write left its count: %+v", b.Unconfirmed)
	}
}

func TestStageB_ADifferentWriteStartsTheCountAgain(t *testing.T) {
	// ФТ-18: the key carries the targets; a card moved once more is another
	// write.
	h, r, _ := unconfirmedHarness(t)
	requireStatus(t, h.run(r), StatusPartial)
	if b := h.get(); b.Unconfirmed == nil || b.Unconfirmed.Key != "5001:103:-" || b.Unconfirmed.Streak != 1 {
		t.Fatalf("unconfirmed = %+v", b.Unconfirmed)
	}
	h.operatorMove(5001, native.StateDone)

	requireStatus(t, h.later(r), StatusPartial)
	if b := h.get(); b.Unconfirmed == nil || b.Unconfirmed.Key != "5001:101:1" || b.Unconfirmed.Streak != 1 {
		t.Fatalf("unconfirmed = %+v, want the new key with a count of 1", b.Unconfirmed)
	}
}

func TestStageB_AnUnconfirmedFlagIsCountedByItsOwnKey(t *testing.T) {
	// The flag only: the key says `-` for the column and 1 for the flag.
	h := newStatusHarness(t, mapRows(native.StateDone))
	h.pair(5001, native.StateInProgress, colProg, false)
	h.operatorMove(5001, native.StateDone)
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/complete", Action: weeektest.NoChange()})
	rep := h.run(h.reconciler())
	h.wantFailures(rep, "confirm_task:5001:write_unconfirmed")
	if b := h.get(); b.Unconfirmed == nil || b.Unconfirmed.Key != "5001:-:1" {
		t.Fatalf("unconfirmed = %+v", b.Unconfirmed)
	}
}

// ---- the partial failure ---------------------------------------------------------

func TestStageB_AnInterruptionBetweenTheColumnAndTheFlagIsFinishedByTheNextPassWithTheFlagOnly(t *testing.T) {
	// "Частичный сбой", between the writes, setting: the next pass reads the
	// fact, sees the column reached (С-11) and writes the flag.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateInProgress, colProg, false)
	h.operatorMove(5001, native.StateDone)
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/complete", Nth: 1, Action: weeektest.Respond(503, "")})
	r := h.reconciler()

	rep := h.run(r)
	h.wantFailures(rep, "set_completed:5001:weeek_unavailable")
	wantBuckets(t, rep, Stats{Processed: 1, Errors: 1})
	h.wantWrites(0, "5001/board-column", "5001/complete")
	h.wantTask(5001, colDone, false)
	h.wantLink(5001, native.StateInProgress, colProg, false) // not advanced
	if got := h.w.Counts().Task; got != 0 {
		t.Fatalf("%d confirming reads after a failed write, want none", got)
	}

	n := len(h.writeLog())
	rep = h.later(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, MovedToWeeek: 1})
	h.wantWrites(n, "5001/complete")
	h.wantTask(5001, colDone, true)
	h.wantLink(5001, native.StateDone, colDone, true)
	h.quiet(r, 1, 3)
}

func TestStageB_AnInterruptionBetweenTheFlagAndTheColumnOfAReopenIsFinishedWithTheColumnOnly(t *testing.T) {
	// "Частичный сбой", between the writes, clearing.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateDone, colDone, true)
	h.operatorReopen(5001, native.StateReady)
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/board-column", Nth: 1, Action: weeektest.Respond(503, "")})
	r := h.reconciler()

	h.wantFailures(h.run(r), "move_column:5001:weeek_unavailable")
	h.wantWrites(0, "5001/un-complete", "5001/board-column")
	h.wantTask(5001, colDone, false)
	h.wantLink(5001, native.StateDone, colDone, true)

	n := len(h.writeLog())
	rep := h.later(r)
	requireStatus(t, rep, StatusOK)
	h.wantWrites(n, "5001/board-column")
	h.wantTask(5001, colReady, false)
	h.wantLink(5001, native.StateReady, colReady, false)
	h.quiet(r, 1, 3)
}

func TestStageB_TheFirstErrorOfTheClientEndsTheStageAndTheCardsAfterItAreLeftToTheNextPass(t *testing.T) {
	h := newStatusHarness(t, mapRows())
	for _, id := range []int64{5001, 5002} {
		h.pair(id, native.StateReady, colReady, false)
		h.operatorMove(id, native.StateInProgress)
	}
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/board-column", Nth: 1, Action: weeektest.Respond(429, "")})
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassRateLimited)
	wantBuckets(t, rep, Stats{Processed: 1, Errors: 1})
	h.wantWrites(0, "5001/board-column")
	h.wantTask(5002, colReady, false)

	rep = h.later(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 2, MovedToWeeek: 2})
	h.wantTask(5001, colProg, false)
	h.wantTask(5002, colProg, false)
	h.quiet(r, 2, 2)
}

func TestStageB_ATaskDeletedWhileTheWriteWasInFlightIsSkippedAndTheCardIsNotTouched(t *testing.T) {
	// ФТ-11: the confirming read returns the task as deleted: no error, no
	// bucket, no link; the next pass skips the task as gone (С-0).
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.operatorMove(5001, native.StateInProgress)
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/board-column", Nth: 1, After: func(w *weeektest.World) { w.OperatorDelete(5001) }})
	r := h.reconciler()
	before := h.fingerprint()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{})
	if got := h.fingerprint(); got != before {
		t.Fatal("the native board changed for a deleted task")
	}
	if b := h.get(); b.Unconfirmed != nil || b.FailureStreak != 0 {
		t.Fatalf("unconfirmed %+v, streak %d", b.Unconfirmed, b.FailureStreak)
	}
	n := len(h.writeLog())
	rep = h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{})
	h.wantWrites(n)
}

func TestStageB_NoWriteToWEEEKStartsAfterTheDeadline(t *testing.T) {
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.operatorMove(5001, native.StateInProgress)
	h.budget = time.Minute
	inner := h.steps.P6
	h.steps.P6 = func(c context.Context, p *Pass) error {
		err := inner(c, p)
		h.clock.Advance(2 * time.Minute)
		return err
	}
	r := h.reconciler()
	before := h.fingerprint()

	rep := h.run(r)
	requireStatus(t, rep, StatusCut)
	h.wantWrites(0)
	if got := h.fingerprint(); got != before {
		t.Fatal("the native board changed after the deadline")
	}
	h.wantTask(5001, colReady, false)
}
