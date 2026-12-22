package reconcile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П of the status (status-sync spec): the pass with the steps P4…P8 over
// the real local store of the native board, the real binding store, the real
// client and the fake WEEEK server. These tests cover the rows that write
// nothing to WEEEK (stage A); stage B has its own file (stageb_pass_test.go).
// The tasks and cards are synthetic.

const (
	colReady   = int64(102)
	colProg    = int64(103)
	colBlocked = int64(104)
	colNone    = int64(105)
)

// columnNames are the names of the columns of the board of the status tests.
var columnNames = map[int64]string{
	colTodo: "Todo", colDone: "Finished", colReady: "Ready", colProg: "Doing", colBlocked: "Parked", colNone: "Misc",
}

// byName is a map written by the ids of the columns as a binding keeps it: by
// their names.
func byName(mapping []binding.MapRow) []binding.StatusRow {
	var out []binding.StatusRow
	for _, r := range mapping {
		out = append(out, binding.StatusRow{State: r.State, ColumnName: columnNames[r.ColumnID]})
	}
	return out
}

// mapRows is the map of the tests, without the rows of the given states.
func mapRows(without ...string) []binding.MapRow {
	all := []binding.MapRow{
		{State: native.StateBacklog, ColumnID: colTodo},
		{State: native.StateReady, ColumnID: colReady},
		{State: native.StateInProgress, ColumnID: colProg},
		{State: native.StateDone, ColumnID: colDone},
		{State: native.StateBlocked, ColumnID: colBlocked},
	}
	var out []binding.MapRow
	for _, r := range all {
		skip := false
		for _, s := range without {
			if r.State == s {
				skip = true
			}
		}
		if !skip {
			out = append(out, r)
		}
	}
	return out
}

// newStatusHarness is a world whose board has no tasks yet, with more columns
// than the base one, the status steps in the pass, and a binding with the map
// of mapRows by the names of the columns and both switches on.
func newStatusHarness(t *testing.T, mapping []binding.MapRow) *harness {
	t.Helper()
	h := newHarness(t)
	for _, id := range []int64{5001, 5002, 5003} {
		h.w.OperatorVanish(id)
	}
	for _, c := range []struct {
		id   int64
		name string
	}{{colReady, "Ready"}, {colProg, "Doing"}, {colBlocked, "Parked"}, {colNone, "Misc"}} {
		h.w.AddColumn(weeektest.ColumnSpec{ID: c.id, BoardID: bid, Name: c.name})
	}
	off := false
	h.makeV2(func(s *binding.Settings) {
		s.StatusMap, s.MarkCompletedOnDone, s.AssigneeFilter = byName(mapping), true, &off
	})
	h.steps = PassSteps()
	return h
}

// importColumn adds the import rule of a column: the open tasks of it get a
// card in the state.
func (h *harness) importColumn(col int64, state string) {
	h.t.Helper()
	s := binding.SettingsOf(h.get())
	s.ImportRules = append(s.ImportRules, binding.ImportRule{State: state, ColumnName: columnNames[col]})
	if _, err := h.store.UpdateSettings(ctx, teamKey, s); err != nil {
		h.t.Fatalf("add the import rule: %v", err)
	}
}

// addTask puts a task in a column of the WEEEK board.
func (h *harness) addTask(id, col int64, done bool) {
	h.t.Helper()
	h.w.AddTask(weeektest.TaskSpec{
		ID: id, Title: fmt.Sprintf("Task %d", id), Completed: done,
		Places: []weeektest.Place{{Board: bid, Column: col}},
	})
}

// linkCard puts a card with the link of the task, agreed at the given values.
func (h *harness) linkCard(task int64, state string, col int64, done bool) {
	h.t.Helper()
	_, err := h.board.Create(native.Issue{
		ID: CardID(teamKey, task), Title: fmt.Sprintf("Card %d", task), State: state,
		BoardLink: &native.BoardLink{Kind: LinkKind, BoardID: bid, TaskID: task, State: state, ColumnID: col, Completed: done},
	})
	if err != nil {
		h.t.Fatalf("create the card of task %d: %v", task, err)
	}
}

// pair is a task and its card at the agreed values.
func (h *harness) pair(task int64, state string, col int64, done bool) {
	h.t.Helper()
	h.addTask(task, col, done)
	h.linkCard(task, state, col, done)
}

// operatorMove is a person moving the card on the native board.
func (h *harness) operatorMove(task int64, to string) {
	h.t.Helper()
	if _, err := h.board.SetState(CardID(teamKey, task), to); err != nil {
		h.t.Fatalf("move the card of task %d to %s: %v", task, to, err)
	}
}

// operatorReopen is a person reopening a card on the native board.
func (h *harness) operatorReopen(task int64, to string) {
	h.t.Helper()
	if _, err := h.board.Reopen(CardID(teamKey, task), to); err != nil {
		h.t.Fatalf("reopen the card of task %d to %s: %v", task, to, err)
	}
}

// moveWithReason is a writer of the board moving a card with a reason.
func (h *harness) moveWithReason(task int64, from, to, reason string) {
	h.t.Helper()
	if _, ok, err := h.board.SetStateFromReason(CardID(teamKey, task), from, to, reason); err != nil || !ok {
		h.t.Fatalf("move the card of task %d %s → %s with %q: changed=%v err=%v", task, from, to, reason, ok, err)
	}
}

// weeekAt makes the clock of the fake server read the given moment.
func (h *harness) weeekAt(at time.Time) { h.w.SetClock(func() time.Time { return at }) }

func (h *harness) card(task int64) *native.Issue {
	h.t.Helper()
	c := h.cardOf(task)
	if c == nil {
		h.t.Fatalf("the card of task %d is gone", task)
	}
	return c
}

func wantBuckets(t *testing.T, rep Report, want Stats) {
	t.Helper()
	g := rep.Stats
	if g.Processed != want.Processed || g.Unchanged != want.Unchanged || g.MovedToCard != want.MovedToCard ||
		g.MovedToWeeek != want.MovedToWeeek || g.Reopened != want.Reopened || g.ForcedDone != want.ForcedDone ||
		g.Conflicts != want.Conflicts || g.Refused != want.Refused || g.SkippedMachine != want.SkippedMachine ||
		g.SkippedColumn != want.SkippedColumn || g.Raced != want.Raced || g.Errors != want.Errors {
		t.Fatalf("buckets = %+v, want %+v", g, want)
	}
}

// wantIdentity checks processed = the sum of the buckets on the report.
func wantIdentity(t *testing.T, rep Report) {
	t.Helper()
	s := rep.Stats
	sum := s.Unchanged + s.Moved() + s.ForcedDone + s.Conflicts + s.Refused + s.SkippedMachine + s.SkippedColumn + s.Raced + s.Errors
	if s.Processed != sum {
		t.Fatalf("processed = %d, the buckets add up to %d: %+v", s.Processed, sum, s)
	}
}

func noWeeekWrites(t *testing.T, h *harness) {
	t.Helper()
	if _, task, write := h.requests(); task != 0 || write != 0 {
		t.Fatalf("the passes made %d task reads and %d writes to WEEEK, want none", task, write)
	}
}

// restAfter runs two more passes and requires the native board as it was and
// every bucket zero but unchanged: the pass over a state without a new
// divergence writes nothing (НФТ-2).
func (h *harness) restAfter(r *Reconciler, cards int) {
	h.t.Helper()
	before := h.fingerprint()
	for i := 0; i < 2; i++ {
		rep := h.run(r)
		requireStatus(h.t, rep, StatusOK)
		wantBuckets(h.t, rep, Stats{Processed: cards, Unchanged: cards})
		requireNothingWritten(h.t, h, before)
	}
}

// ---- rest and НФТ-2 ----------------------------------------------------------

func TestStatus_AStateWithoutNewDivergencesWritesNothingToEitherBoard(t *testing.T) {
	// НФТ-2, ФТ-13.1: pass after pass over the same state writes nothing; a
	// title edited on either side is no shift.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.pair(5002, native.StateInProgress, colProg, false)
	r := h.reconciler()
	before := h.fingerprint()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 2, Unchanged: 2})
	wantIdentity(t, rep)
	requireNothingWritten(t, h, before)
	for i := 0; i < 20; i++ {
		rep = h.run(r)
		wantBuckets(t, rep, Stats{Processed: 2, Unchanged: 2})
		requireNothingWritten(t, h, before)
	}
	if lp := h.get().LastPass; lp.Counters != (binding.Counters{}) {
		t.Fatalf("a pass at rest recorded counters %+v", lp.Counters)
	}

	h.w.OperatorRename(5001, "Renamed in WEEEK")
	title := "Retitled on the card"
	if _, err := h.board.Update(CardID(teamKey, 5002), native.Patch{Title: &title}); err != nil {
		t.Fatalf("retitle: %v", err)
	}
	before = h.fingerprint()
	rep = h.run(r)
	wantBuckets(t, rep, Stats{Processed: 2, Unchanged: 2})
	requireNothingWritten(t, h, before)
	if c := h.card(5001); c.Title != "Card 5001" {
		t.Fatalf("the title of the card changed to %q", c.Title)
	}
	line := h.logs.passLines()
	if got := line[len(line)-1]; !strings.Contains(got, "processed=2 unchanged=2 moved=0 (to_card=0 to_weeek=0 reopened=0) forced_done=0 conflicts=0 refused=0 skipped_machine=0 skipped_column=0 raced=0 errors=0") {
		t.Fatalf("the line of the pass: %s", got)
	}
}

// ---- С-1 -------------------------------------------------------------------

func TestStatus_S1_ACardNotInWorkWhoseTaskIsCompletedIsClosedWithoutAWriteToWEEEK(t *testing.T) {
	// ФТ-9.1 for each of the four states.
	for _, s := range []string{native.StateInbox, native.StateBacklog, native.StateReady, native.StateWaitingDeps} {
		t.Run(s, func(t *testing.T) {
			h := newStatusHarness(t, mapRows())
			h.pair(5001, s, colReady, false)
			h.w.OperatorComplete(5001)
			r := h.reconciler()

			rep := h.run(r)
			requireStatus(t, rep, StatusOK)
			wantBuckets(t, rep, Stats{Processed: 1, ForcedDone: 1})
			wantIdentity(t, rep)
			c := h.card(5001)
			if c.State != native.StateDone || c.StateReason != tracker.ReasonWeeekCompleted {
				t.Fatalf("card = %s / %q, want done / weeek_completed", c.State, c.StateReason)
			}
			if l := c.BoardLink; l.State != native.StateDone || l.ColumnID != colReady || !l.Completed {
				t.Fatalf("link = %+v", *l)
			}
			noWeeekWrites(t, h)
			if lp := h.get().LastPass; lp.Counters.ForcedDone != 1 || lp.Counters.Moved != 0 {
				t.Fatalf("the record's counters = %+v", lp.Counters)
			}
			h.restAfter(r, 1)
		})
	}
}

func TestStatus_S1_TheStatesInWorkAreNotClosed(t *testing.T) {
	// ФТ-9.2.
	for _, s := range []string{native.StateInProgress, native.StateAwaitingInput, native.StateReview, native.StateBlocked, native.StateDone} {
		t.Run(s, func(t *testing.T) {
			h := newStatusHarness(t, mapRows())
			h.pair(5001, s, colProg, false)
			h.w.OperatorComplete(5001)
			rep := h.run(h.reconciler())
			requireStatus(t, rep, StatusOK)
			wantBuckets(t, rep, Stats{Processed: 1, Unchanged: 1})
			if got := h.card(5001); got.State != s {
				t.Fatalf("the card went to %s", got.State)
			}
			// Only the link took the flag: the card itself is not rewritten.
			if h.card(5001).StateReason != "" {
				t.Fatalf("a reason was set: %q", h.card(5001).StateReason)
			}
			noWeeekWrites(t, h)
		})
	}
}

func TestStatus_S1_ACardClosedByTheColumnOfDoneKeepsTheFlagAsRead(t *testing.T) {
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.w.OperatorMove(5001, colDone)
	rep := h.run(h.reconciler())
	wantBuckets(t, rep, Stats{Processed: 1, ForcedDone: 1})
	c := h.card(5001)
	if c.State != native.StateDone || c.BoardLink.Completed || c.BoardLink.ColumnID != colDone {
		t.Fatalf("card %s, link %+v", c.State, *c.BoardLink)
	}
	noWeeekWrites(t, h)
}

// ---- С-3, С-4 --------------------------------------------------------------

func TestStatus_S3_ATaskMovedToAColumnWithoutAStateDoesNotMoveTheCard(t *testing.T) {
	// ФТ-4.2.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.w.OperatorMove(5001, colNone)
	r := h.reconciler()
	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Unchanged: 1})
	c := h.card(5001)
	if c.State != native.StateReady || c.StateReason != "" {
		t.Fatalf("the card moved: %s / %q", c.State, c.StateReason)
	}
	if c.BoardLink.ColumnID != colNone {
		t.Fatalf("the column was not accepted: %+v", *c.BoardLink)
	}
	noWeeekWrites(t, h)
	h.restAfter(r, 1)
}

func TestStatus_S3_AMoveOfTheMachineIsAcceptedAndNotReflected(t *testing.T) {
	// ОВ-5.2: the card went back to backlog by the machine; the task stays.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.moveWithReason(5001, native.StateReady, native.StateBacklog, tracker.ReasonUnlaunchable)
	r := h.reconciler()
	rep := h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, SkippedMachine: 1})
	if c := h.card(5001); c.State != native.StateBacklog || c.BoardLink.State != native.StateBacklog {
		t.Fatalf("card %s, link %+v", c.State, *c.BoardLink)
	}
	noWeeekWrites(t, h)
	h.restAfter(r, 1)
}

func TestStatus_S4_AnEchoOfTheIntegrationThatMatchesTheTaskIsAcceptedWithoutAWrite(t *testing.T) {
	// The pass moved the card and broke off before it wrote the link: the card
	// is an echo and the task is where the card now is.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateBacklog, colTodo, false)
	h.moveWithReason(5001, native.StateBacklog, native.StateReady, tracker.ReasonWeeekMoved)
	h.w.OperatorMove(5001, colReady)
	r := h.reconciler()
	rep := h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, Unchanged: 1})
	if l := h.card(5001).BoardLink; l.State != native.StateReady || l.ColumnID != colReady {
		t.Fatalf("the link did not advance: %+v", *l)
	}
	noWeeekWrites(t, h)
	h.restAfter(r, 1)
}

// ---- С-5 -------------------------------------------------------------------

func TestStatus_S5_ATaskMovedIsCarriedToTheCardWithTheReasonWeeekMoved(t *testing.T) {
	// ФТ-7.1.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateBacklog, colTodo, false)
	h.w.OperatorMove(5001, colReady)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, MovedToCard: 1})
	wantIdentity(t, rep)
	c := h.card(5001)
	if c.State != native.StateReady || c.StateReason != tracker.ReasonWeeekMoved {
		t.Fatalf("card = %s / %q, want ready / weeek_moved", c.State, c.StateReason)
	}
	if l := c.BoardLink; l.State != native.StateReady || l.ColumnID != colReady || l.Completed || l.Conflict != nil {
		t.Fatalf("link = %+v", *l)
	}
	noWeeekWrites(t, h)
	if lp := h.get().LastPass; lp.Counters.Moved != 1 {
		t.Fatalf("the record's counters = %+v", lp.Counters)
	}
	if !strings.Contains(h.logs.passLines()[0], "moved=1 (to_card=1 to_weeek=0 reopened=0)") {
		t.Fatalf("the line of the pass: %s", h.logs.passLines()[0])
	}
	h.restAfter(r, 1)
}

func TestStatus_S5_ACardCloseByATaskMoveStillClosesThroughTheCommonPath(t *testing.T) {
	// The card in progress, the task moved to the column of done with the flag:
	// weeek_moved, and the cascade of the closing runs (the dependent is
	// promoted, ФТ-19).
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateInProgress, colProg, false)
	dep, err := h.board.Create(native.Issue{Title: "dependent", State: native.StateWaitingDeps, Blockers: []string{CardID(teamKey, 5001)}})
	if err != nil {
		t.Fatalf("create the dependent: %v", err)
	}
	h.w.OperatorMove(5001, colDone)
	h.w.OperatorComplete(5001)
	r := h.reconciler()
	rep := h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, MovedToCard: 1})
	if c := h.card(5001); c.State != native.StateDone || c.StateReason != tracker.ReasonWeeekMoved {
		t.Fatalf("card = %s / %q", c.State, c.StateReason)
	}
	got, err := h.board.Get(dep.ID)
	if err != nil || got.State == native.StateWaitingDeps {
		t.Fatalf("the dependent was not promoted: %v %v", got, err)
	}
	noWeeekWrites(t, h)
}

// ---- С-6, С-12 -------------------------------------------------------------

func TestStatus_S6_ATaskMovedOutOfDoneDoesNotReopenTheCard(t *testing.T) {
	// ФТ-7.5, ФТ-10.1: done and the task in Ready — the card stays done and the
	// refusal is on the card. Without a row for done there is nothing to align,
	// so no write goes to WEEEK.
	h := newStatusHarness(t, mapRows(native.StateDone))
	h.pair(5001, native.StateDone, colDone, true)
	h.w.OperatorMove(5001, colReady)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Refused: 1})
	wantIdentity(t, rep)
	c := h.card(5001)
	if c.State != native.StateDone || c.StateReason != "" {
		t.Fatalf("card = %s / %q: it must stay as it was", c.State, c.StateReason)
	}
	cf := c.BoardLink.Conflict
	if cf == nil || cf.From != native.StateDone || cf.To != native.StateReady || cf.ColumnID != colReady || cf.Reason != ReasonExitFromDone || cf.At.IsZero() {
		t.Fatalf("the block on the link = %+v", cf)
	}
	noWeeekWrites(t, h)
	if lp := h.get().LastPass; lp.Counters.Refused != 1 {
		t.Fatalf("the record's counters = %+v", lp.Counters)
	}
	if !strings.Contains(h.logs.all(), "terminal exit refused") || !strings.Contains(h.logs.all(), ReasonExitFromDone) {
		t.Fatalf("the refusal is not in the log:\n%s", h.logs.all())
	}
	// The refusal stays visible and the next passes write nothing, the card
	// included (the block is not rewritten).
	h.restAfter(r, 1)
	if got := h.card(5001).BoardLink.Conflict; got == nil || !got.At.Equal(cf.At) {
		t.Fatalf("the block changed on a pass at rest: %+v", got)
	}
}

func TestStatus_S12_ACardParkedByADecisionStaysParkedWhenTheTaskLeftTheParking(t *testing.T) {
	h := newStatusHarness(t, mapRows(native.StateBlocked))
	h.pair(5001, native.StateInProgress, colProg, false)
	h.operatorMove(5001, native.StateBlocked)
	h.w.OperatorMove(5001, colReady)
	r := h.reconciler()

	rep := h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, Refused: 1})
	c := h.card(5001)
	if c.State != native.StateBlocked {
		t.Fatalf("card = %s", c.State)
	}
	if cf := c.BoardLink.Conflict; cf == nil || cf.Reason != ReasonCardAlsoMoved || cf.From != native.StateBlocked || cf.To != native.StateReady {
		t.Fatalf("the block = %+v", cf)
	}
	noWeeekWrites(t, h)
	h.restAfter(r, 1)
}

// ---- С-7, С-8 --------------------------------------------------------------

func TestStatus_S7_AParkedCardWhoseTaskLeftTheParkingIsReopened(t *testing.T) {
	// ФТ-7.2.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateBlocked, colBlocked, false)
	h.w.OperatorMove(5001, colReady)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Reopened: 1})
	wantIdentity(t, rep)
	c := h.card(5001)
	if c.State != native.StateReady || c.StateReason != "" {
		t.Fatalf("card = %s / %q: the reopen carries no reason", c.State, c.StateReason)
	}
	if l := c.BoardLink; l.State != native.StateReady || l.ColumnID != colReady || l.Conflict != nil {
		t.Fatalf("link = %+v", *l)
	}
	noWeeekWrites(t, h)
	if lp := h.get().LastPass; lp.Counters.Moved != 1 {
		t.Fatalf("the record's counters = %+v", lp.Counters)
	}
	h.restAfter(r, 1)
}

func TestStatus_S8_AParkedCardWithACompletedTaskStaysParked(t *testing.T) {
	// ФТ-7.4.
	h := newStatusHarness(t, mapRows(native.StateBlocked))
	h.pair(5001, native.StateBlocked, colBlocked, false)
	h.w.OperatorMove(5001, colReady)
	h.w.OperatorComplete(5001)
	r := h.reconciler()

	rep := h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, Refused: 1})
	c := h.card(5001)
	if c.State != native.StateBlocked {
		t.Fatalf("card = %s", c.State)
	}
	if cf := c.BoardLink.Conflict; cf == nil || cf.Reason != ReasonTaskCompleted {
		t.Fatalf("the block = %+v", cf)
	}
	noWeeekWrites(t, h)
	h.restAfter(r, 1)
}

func TestStatus_S8_AParkedCardTheMachineMovedStaysParked(t *testing.T) {
	// ФТ-7.3: the card moved too, so the exit is not a one-sided shift.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateInProgress, colProg, false)
	h.moveWithReason(5001, native.StateInProgress, native.StateBlocked, tracker.ReasonLaunchRefused)
	h.w.OperatorMove(5001, colReady)
	r := h.reconciler()

	rep := h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, Refused: 1})
	c := h.card(5001)
	if c.State != native.StateBlocked {
		t.Fatalf("card = %s", c.State)
	}
	if cf := c.BoardLink.Conflict; cf == nil || cf.Reason != ReasonCardAlsoMoved {
		t.Fatalf("the block = %+v", cf)
	}
	noWeeekWrites(t, h) // the machine's value is not projected: the task stays where the person put it
	h.restAfter(r, 1)
}

func TestStatus_TheBlockIsErasedWhenTheOperatorReopensTheCardInIterion(t *testing.T) {
	h := newStatusHarness(t, mapRows(native.StateBlocked))
	h.pair(5001, native.StateBlocked, colBlocked, false)
	h.w.OperatorMove(5001, colReady)
	h.w.OperatorComplete(5001)
	r := h.reconciler()
	h.run(r)
	if h.card(5001).BoardLink.Conflict == nil {
		t.Fatal("no block after the refusal")
	}
	h.w.OperatorUncomplete(5001)
	h.operatorReopen(5001, native.StateReady)
	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	c := h.card(5001)
	if c.State != native.StateReady || c.BoardLink.Conflict != nil || c.BoardLink.State != native.StateReady {
		t.Fatalf("card %s, link %+v", c.State, *c.BoardLink)
	}
}

// ---- С-10, С-11, the inert state ------------------------------------------------

func TestStatus_S10_ACardMovedToAStateWithoutAColumnWritesNothingToWEEEK(t *testing.T) {
	// ФТ-4.1.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.operatorMove(5001, native.StateReview) // no row for review
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Unchanged: 1})
	if l := h.card(5001).BoardLink; l.State != native.StateReview || l.ColumnID != colReady {
		t.Fatalf("link = %+v", *l)
	}
	noWeeekWrites(t, h)
	h.restAfter(r, 1)
}

func TestStatus_S11_BothSidesMovedToTheSameStateAndNothingIsWritten(t *testing.T) {
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.operatorMove(5001, native.StateInProgress)
	h.w.OperatorMove(5001, colProg)
	r := h.reconciler()
	rep := h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, Unchanged: 1})
	if l := h.card(5001).BoardLink; l.State != native.StateInProgress || l.ColumnID != colProg {
		t.Fatalf("link = %+v", *l)
	}
	noWeeekWrites(t, h)
	h.restAfter(r, 1)
}

// ---- С-13 ------------------------------------------------------------------

// conflict builds a card moved by an operator to in_progress and its task moved
// in WEEEK to Ready, from the agreed backlog.
func conflictHarness(t *testing.T, mapping []binding.MapRow, taskTime time.Time, override map[string]string) *harness {
	t.Helper()
	h := newStatusHarness(t, mapping)
	h.w.AddTask(weeektest.TaskSpec{
		ID: 5001, Title: "Task", Places: []weeektest.Place{{Board: bid, Column: colTodo}}, Override: override,
	})
	h.linkCard(5001, native.StateBacklog, colTodo, false)
	h.operatorMove(5001, native.StateInProgress)
	if !taskTime.IsZero() {
		h.weeekAt(taskTime)
	}
	h.w.OperatorMove(5001, colReady)
	return h
}

func TestStatus_S13_WEEEKWinsWhenItsMoveIsLaterAndTheCardFollowsTheTask(t *testing.T) {
	// ФТ-8.1, one side of the conflict: the task's time is far in the future.
	h := conflictHarness(t, mapRows(), time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC), nil)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Conflicts: 1})
	wantIdentity(t, rep)
	c := h.card(5001)
	if c.State != native.StateReady || c.StateReason != tracker.ReasonWeeekMoved {
		t.Fatalf("card = %s / %q, want ready / weeek_moved", c.State, c.StateReason)
	}
	if l := c.BoardLink; l.State != native.StateReady || l.ColumnID != colReady {
		t.Fatalf("link = %+v", *l)
	}
	noWeeekWrites(t, h)
	if lp := h.get().LastPass; lp.Counters.Conflicts != 1 {
		t.Fatalf("the record's counters = %+v", lp.Counters)
	}
	log := h.logs.all()
	for _, want := range []string{"conflict resolved", "winner=weeek", "basis=newer", "card_time=", "task_time=2099-01-01T00:00:00Z", "agreed_state=backlog", "task_state=ready"} {
		if !strings.Contains(log, want) {
			t.Fatalf("the line of the conflict lacks %q:\n%s", want, log)
		}
	}
	// A repeated pass: no new conflict, the counter does not grow, no writes.
	h.restAfter(r, 1)
}

func TestStatus_S13_AnUnknownTimeOfTheTaskGoesToWEEEK(t *testing.T) {
	// ФТ-8.2.
	h := conflictHarness(t, mapRows(), time.Time{}, map[string]string{"updatedAt": `"not a time"`})
	rep := h.run(h.reconciler())
	wantBuckets(t, rep, Stats{Processed: 1, Conflicts: 1})
	if c := h.card(5001); c.State != native.StateReady || c.StateReason != tracker.ReasonWeeekMoved {
		t.Fatalf("card = %s / %q", c.State, c.StateReason)
	}
	log := h.logs.all()
	if !strings.Contains(log, "basis=unknown_time") || !strings.Contains(log, "task_time=unknown") {
		t.Fatalf("the unknown time is not in the log:\n%s", log)
	}
}

func TestStatus_S13_TheCardWinsWhenItsMoveIsLaterAndItsStateHasNoColumn(t *testing.T) {
	// ФТ-8.1, the other side: the task moved long ago; the card's state has no
	// column, so the winning value is in place and nothing is written.
	h := conflictHarness(t, mapRows(native.StateInProgress), time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC), nil)
	r := h.reconciler()
	rep := h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, Conflicts: 1})
	c := h.card(5001)
	if c.State != native.StateInProgress || c.StateReason != "" {
		t.Fatalf("the card moved: %s / %q", c.State, c.StateReason)
	}
	noWeeekWrites(t, h)
	if !strings.Contains(h.logs.all(), "winner=card") {
		t.Fatalf("the winner is not in the log:\n%s", h.logs.all())
	}
	h.restAfter(r, 1)
}

// ---- the seam of stage B ----------------------------------------------------

func TestStatus_AStageBThatDoesNothingLeavesItsCardsUntouchedAndStageAIsCarriedOut(t *testing.T) {
	// The card moved to in_progress: the projection (stage B) writes the column.
	// The seam is given an executor that does nothing, so the card is not
	// counted, the link is not advanced and nothing is written, pass after
	// pass; the other cards are processed as usual (the stages are independent).
	h := newStatusHarness(t, mapRows())
	h.steps = StatusSteps(func(context.Context, *Pass, []*Item) error { return nil })
	h.steps.P4, h.steps.P5 = ImportSteps().P4, ImportSteps().P5
	h.pair(5001, native.StateReady, colReady, false)
	h.pair(5002, native.StateReady, colReady, false)
	h.operatorMove(5001, native.StateInProgress)
	r := h.reconciler()
	before := h.fingerprint()
	for i := 0; i < 3; i++ {
		rep := h.run(r)
		requireStatus(t, rep, StatusOK)
		wantBuckets(t, rep, Stats{Processed: 1, Unchanged: 1}) // 5002 only
		wantIdentity(t, rep)
		requireNothingWritten(t, h, before)
	}
	if l := h.card(5001).BoardLink; l.State != native.StateReady || l.ColumnID != colReady {
		t.Fatalf("the link of the card of stage B advanced: %+v", *l)
	}
}

func TestStatus_TheSeamOfStageBGetsTheItemsOfThePlanByAscendingTask(t *testing.T) {
	h := newStatusHarness(t, mapRows())
	for _, id := range []int64{5003, 5001, 5002} {
		h.pair(id, native.StateReady, colReady, false)
		h.operatorMove(id, native.StateInProgress)
	}
	h.pair(5004, native.StateReady, colReady, false)
	var got []int64
	h.steps = StatusSteps(func(_ context.Context, p *Pass, items []*Item) error {
		for _, it := range items {
			got = append(got, it.TaskID)
		}
		return nil
	})
	h.steps.P4, h.steps.P5 = ImportSteps().P4, ImportSteps().P5
	rep := h.run(h.reconciler())
	requireStatus(t, rep, StatusOK)
	if fmt.Sprint(got) != "[5001 5002 5003]" {
		t.Fatalf("stage B got %v", got)
	}
	wantBuckets(t, rep, Stats{Processed: 1, Unchanged: 1})
}

// ---- the identity of the buckets over a mixed pass ----------------------------

func TestStatus_TheBucketsAddUpOverAPassWithEveryKindOfRow(t *testing.T) {
	h := newStatusHarness(t, mapRows(native.StateBlocked, native.StateDone))
	h.pair(5001, native.StateReady, colReady, false)  // С-1 below
	h.w.OperatorComplete(5001)                        // forced done
	h.pair(5002, native.StateBacklog, colTodo, false) // С-5
	h.w.OperatorMove(5002, colReady)                  //
	h.pair(5003, native.StateBlocked, colBlocked, false)
	h.w.OperatorMove(5003, colReady) // С-7
	h.pair(5004, native.StateBlocked, colBlocked, false)
	h.w.OperatorMove(5004, colReady)                 // С-8 (the task is completed)
	h.w.OperatorComplete(5004)                       //
	h.pair(5005, native.StateReady, colReady, false) // С-3 at rest
	h.pair(5006, native.StateReady, colReady, false) // С-3 machine
	h.moveWithReason(5006, native.StateReady, native.StateBacklog, tracker.ReasonUnlaunchable)
	h.pair(5007, native.StateReady, colReady, false) // С-10 without a column
	h.operatorMove(5007, native.StateReview)
	h.pair(5008, native.StateReady, colReady, false) // stage B: the projection
	h.operatorMove(5008, native.StateInProgress)
	h.pair(5009, native.StateDone, colDone, true) // С-6
	h.w.OperatorMove(5009, colReady)

	var plan *Plan
	h.steps = PassSteps()
	inner := h.steps.P7
	h.steps.P7 = func(c context.Context, p *Pass) error { plan = p.Plan; return inner(c, p) }
	rep := h.run(h.reconciler())
	requireStatus(t, rep, StatusOK)

	// At the level of the plan: every row, stage B included.
	cnt := plan.Counts()
	if cnt.Processed != 9 || cnt.Sum() != cnt.Processed {
		t.Fatalf("plan counts = %+v: the identity does not hold", cnt)
	}
	// At the level of the pass: the same, stage B included (the card 5008 is
	// carried to WEEEK: one write and the confirming read).
	wantBuckets(t, rep, Stats{Processed: 9, Unchanged: 2, MovedToCard: 1, MovedToWeeek: 1, Reopened: 1, ForcedDone: 1, Refused: 2, SkippedMachine: 1})
	wantIdentity(t, rep)
	if _, task, write := h.requests(); task != 1 || write != 1 {
		t.Fatalf("the pass made %d task reads and %d writes to WEEEK, want 1 and 1", task, write)
	}
}

// ---- races and failures of the native board -----------------------------------

// raceBoard hooks the guarded writes of the pass.
type raceBoard struct {
	native.BoardStore
	beforeMove func(id string)
	beforeGet  func(id string)
	moveErr    error
	moves      int
}

func (b *raceBoard) SetStateFromReason(id, from, to, reason string) (*native.Issue, bool, error) {
	b.moves++
	if b.beforeMove != nil {
		b.beforeMove(id)
	}
	if b.moveErr != nil {
		return nil, false, b.moveErr
	}
	return b.BoardStore.SetStateFromReason(id, from, to, reason)
}

func (b *raceBoard) Get(id string) (*native.Issue, error) {
	if b.beforeGet != nil {
		b.beforeGet(id)
	}
	return b.BoardStore.Get(id)
}

func TestStatus_AnOperatorMoveBetweenThePlanAndTheWriteWinsAndTheCardIsRaced(t *testing.T) {
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateBacklog, colTodo, false)
	h.w.OperatorMove(5001, colReady)
	rb := &raceBoard{BoardStore: h.board}
	rb.beforeMove = func(id string) {
		rb.beforeMove = nil
		if _, err := h.board.SetState(id, native.StateInProgress); err != nil {
			t.Errorf("operator move: %v", err)
		}
	}
	h.native = rb
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Raced: 1})
	wantIdentity(t, rep)
	c := h.card(5001)
	if c.State != native.StateInProgress || c.StateReason != "" {
		t.Fatalf("card = %s / %q: the operator's move must stand", c.State, c.StateReason)
	}
	if l := c.BoardLink; l.State != native.StateBacklog || l.ColumnID != colTodo {
		t.Fatalf("the link advanced after a lost check: %+v", *l)
	}
	noWeeekWrites(t, h)

	// The next pass reads the same divergence again, now as a conflict.
	rep = h.run(r)
	requireStatus(t, rep, StatusOK)
	wantIdentity(t, rep)
	if rep.Stats.Raced != 0 {
		t.Fatalf("the next pass raced again: %+v", rep.Stats)
	}
}

func TestStatus_AReopenIsNotMadeWhenTheCardMovedSinceTheRead(t *testing.T) {
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateBlocked, colBlocked, false)
	h.w.OperatorMove(5001, colReady)
	rb := &raceBoard{BoardStore: h.board}
	rb.beforeGet = func(id string) {
		rb.beforeGet = nil
		if _, err := h.board.Reopen(id, native.StateBacklog); err != nil {
			t.Errorf("operator reopen: %v", err)
		}
	}
	h.native = rb
	rep := h.run(h.reconciler())
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Raced: 1})
	if c := h.card(5001); c.State != native.StateBacklog {
		t.Fatalf("card = %s: the pass reopened a card the operator had moved", c.State)
	}
}

func TestStatus_AFailureOfTheNativeBoardEndsThePassAndLeavesTheLinkAsItWas(t *testing.T) {
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateBacklog, colTodo, false)
	h.w.OperatorMove(5001, colReady)
	h.native = &raceBoard{BoardStore: h.board, moveErr: errors.New(`disk is gone: /secret/path/card.json`)}
	rep := h.run(h.reconciler())

	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassNativeBoardFailed)
	wantBuckets(t, rep, Stats{Processed: 1, Errors: 1})
	wantIdentity(t, rep)
	if c := h.card(5001); c.State != native.StateBacklog || c.BoardLink.State != native.StateBacklog {
		t.Fatalf("card %s, link %+v", c.State, *c.BoardLink)
	}
	b := h.get()
	if b.LastPass.Counters.Errors != 1 || b.LastError == nil || strings.Contains(b.LastError.Message, "/secret") {
		t.Fatalf("record: counters %+v, error %+v", b.LastPass.Counters, b.LastError)
	}
	noWeeekWrites(t, h)
}

// ---- the plan reads the cards again after the import wrote ------------------------

func TestStatus_ACardCreatedByTheImportOfThePassTakesPartInItsPlan(t *testing.T) {
	// ОВ-6.4: a task open in WEEEK, in the column of done, with no card yet: the
	// import creates the card in the state of its rule and the forced done of the
	// same pass closes it, because the plan is made over the cards read again.
	h := newStatusHarness(t, mapRows())
	h.importColumn(colDone, native.StateBacklog)
	h.addTask(5001, colDone, false)
	r := h.reconciler()
	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	if rep.Stats.Created != 1 || rep.Stats.ForcedDone != 1 {
		t.Fatalf("stats = %+v", rep.Stats)
	}
	if c := h.card(5001); c.State != native.StateDone || c.StateReason != tracker.ReasonWeeekCompleted {
		t.Fatalf("card = %s / %q", c.State, c.StateReason)
	}
	noWeeekWrites(t, h)
	h.restAfter(r, 1)
}

// ---- the degradation ----------------------------------------------------------------

func TestStatus_ADeletedColumnIsRecordedAsDegradedAndMovesNoCard(t *testing.T) {
	// ОВ-5.5: the column of Ready is deleted and WEEEK lays its task into
	// Todo: the card of ready does not follow.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.w.OperatorMove(5001, colTodo)
	h.w.OperatorRemoveColumn(colReady)
	r := h.reconciler()
	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Unchanged: 1})
	if c := h.card(5001); c.State != native.StateReady {
		t.Fatalf("the card followed a task out of a deleted column: %s", c.State)
	}
	d := h.get().Degraded
	if d == nil || len(d.Rows) != 1 || d.Rows[0].State != native.StateReady || d.Rows[0].ColumnName != columnNames[colReady] ||
		d.Rows[0].Reason != binding.DegradedColumnMissing || d.Rows[0].Affected != 1 || d.Rows[0].Since.IsZero() {
		t.Fatalf("degraded = %+v", d)
	}
	first := d.Rows[0].Since
	h.run(r)
	if d2 := h.get().Degraded; d2 == nil || !d2.Rows[0].Since.Equal(first) {
		t.Fatalf("the first moment did not survive a second pass: %+v", d2)
	}
	noWeeekWrites(t, h)
}

// ---- the deadline --------------------------------------------------------------------

func TestStatus_AWriteDoesNotStartAfterTheDeadlineAndThePassIsCut(t *testing.T) {
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateBacklog, colTodo, false)
	h.w.OperatorMove(5001, colReady)
	h.budget = time.Minute
	// The clock of the replica passes the deadline between the plan and the
	// write: the planning step moves it.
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
	requireNothingWritten(t, h, before)
	if c := h.card(5001); c.State != native.StateBacklog {
		t.Fatalf("a card was written after the deadline: %s", c.State)
	}
}
