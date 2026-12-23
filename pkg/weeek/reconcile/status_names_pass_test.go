package reconcile

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П of the status by the names of the columns (status-sync spec,
// "Приёмка"): the own board of a task, the move that is skipped for want of a
// column, the two switches and the isolation of one task's failure. The harness
// is the one of the status passes: board A with the columns of columnNames.

// The columns of board B of these tests: the names of board A.
const (
	bTodo  = int64(301)
	bReady = int64(302)
	bDoing = int64(303)
	bDone  = int64(304)
)

// addBoardB gives the project a second board with columns named as on board A.
func (h *harness) addBoardB() {
	h.w.AddBoard(weeektest.BoardSpec{ID: board2, ProjectID: pid, Name: "Board B"})
	for _, c := range []struct {
		id   int64
		name string
	}{{bTodo, "Todo"}, {bReady, "Ready"}, {bDoing, "Doing"}, {bDone, "Finished"}} {
		h.w.AddColumn(weeektest.ColumnSpec{ID: c.id, BoardID: board2, Name: c.name})
	}
}

// settings changes the settings of the binding.
func (h *harness) settings(change func(*binding.Settings)) {
	h.t.Helper()
	s := binding.SettingsOf(h.get())
	change(&s)
	if _, err := h.store.UpdateSettings(ctx, teamKey, s); err != nil {
		h.t.Fatalf("update settings: %v", err)
	}
}

// places is where a task lies, as "<board>:<column>" by board.
func (h *harness) places(task int64) string {
	h.t.Helper()
	spec, ok := h.w.Task(task)
	if !ok {
		h.t.Fatalf("task %d is not on the fake server", task)
	}
	at := map[int64]int64{}
	for _, p := range spec.Places {
		at[p.Board] = p.Column
	}
	return fmt.Sprint(at)
}

func wantPlaces(t *testing.T, h *harness, task int64, want map[int64]int64) {
	t.Helper()
	if got := h.places(task); got != fmt.Sprint(want) {
		t.Fatalf("task %d lies at %s, want %v", task, got, want)
	}
}

func (h *harness) wantOwnBoard(task, board, col int64) {
	h.t.Helper()
	if l := h.card(task).BoardLink; l.BoardID != board || l.ColumnID != col {
		h.t.Fatalf("link of task %d = %+v, want board %d column %d", task, *l, board, col)
	}
}

// wantSkips requires the readout of skipped moves of the record to be exactly
// these, as "<task>:<board title>:<column>:<reason>".
func (h *harness) wantSkips(want ...string) {
	h.t.Helper()
	var got []string
	if d := h.get().Degraded; d != nil {
		for _, s := range d.Skips {
			got = append(got, fmt.Sprintf("%d:%s:%s:%s", s.TaskID, s.BoardTitle, s.ColumnName, s.Reason))
		}
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		h.t.Fatalf("skips = %v, want %v", got, want)
	}
}

// ---- the own board ---------------------------------------------------------

func TestStatusNames_ATaskOnTwoBoardsIsMovedOnlyOnItsOwnBoard(t *testing.T) {
	// ФТ-5.1, ФТ-5.4, А-1, Т-10 (places on both boards).
	h := newStatusHarness(t, mapRows())
	h.addBoardB()
	h.pair(5001, native.StateReady, colReady, false)
	h.w.OperatorAddPlace(5001, weeektest.Place{Board: board2, Column: bReady})
	h.operatorMove(5001, native.StateInProgress)

	rep := h.run(h.reconciler())
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, MovedToWeeek: 1})
	h.wantWrites(0, "5001/board-column")
	wantPlaces(t, h, 5001, map[int64]int64{bid: colProg, board2: bReady})
	h.wantOwnBoard(5001, bid, colProg)
}

func TestStatusNames_ATaskThatLeftItsBoardIsFollowedOnTheNewOneByItsOneCard(t *testing.T) {
	// ФТ-5.2, ФТ-21.1, А-2, Т-10 (moved to board B).
	h := newStatusHarness(t, mapRows())
	h.addBoardB()
	h.pair(5001, native.StateInProgress, colProg, false)
	r := h.reconciler()
	h.run(r)
	id := h.card(5001).ID

	h.w.OperatorMoveToBoard(5001, weeektest.Place{Board: board2, Column: bDoing})
	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, Unchanged: 1})
	h.wantWrites(0)
	h.wantOwnBoard(5001, board2, bDoing)
	if rep.Stats.Created != 0 || len(h.linked()) != 1 || h.card(5001).ID != id {
		t.Fatalf("created %d, %d linked cards", rep.Stats.Created, len(h.linked()))
	}

	// The status goes on on board B, with the id of its column.
	h.operatorMove(5001, native.StateReady)
	rep = h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, MovedToWeeek: 1})
	wantPlaces(t, h, 5001, map[int64]int64{board2: bReady})
	h.wantLink(5001, native.StateReady, bReady, false)
}

func TestStatusNames_AMoveToAnUnreadBoardKeepsTheOwnBoardAndWritesNothing(t *testing.T) {
	// Т-10 (board B is not read on the pass of the move), НФТ-4.
	h := newStatusHarness(t, mapRows())
	h.addBoardB()
	h.pair(5001, native.StateInProgress, colProg, false)
	r := h.reconciler()
	h.run(r)
	before := h.fingerprint()

	h.w.OperatorMoveToBoard(5001, weeektest.Place{Board: board2, Column: bDoing})
	failing := h.w.FailBoard(board2, weeektest.Respond(500, ""))
	rep := h.run(r)
	requireStatus(t, rep, StatusPartial)
	wantBuckets(t, rep, Stats{})
	requireNothingWritten(t, h, before)
	h.wantWrites(0)

	for _, rule := range failing {
		h.w.CancelRule(rule)
	}
	requireStatus(t, h.run(r), StatusOK)
	h.wantOwnBoard(5001, board2, bDoing)
}

func TestStatusNames_AnUnreadBoardOfThreeLeavesTheTasksOfTheOthersToBeMoved(t *testing.T) {
	// НФТ-7.1: one of three boards answers 500.
	h := newStatusHarness(t, mapRows())
	h.addBoardB()
	h.w.AddBoard(weeektest.BoardSpec{ID: board3, ProjectID: pid, Name: "Board C"})
	h.w.AddColumn(weeektest.ColumnSpec{ID: 401, BoardID: board3, Name: "Ready"})
	h.w.AddColumn(weeektest.ColumnSpec{ID: 402, BoardID: board3, Name: "Doing"})
	h.pair(5001, native.StateReady, colReady, false)
	for task, at := range map[int64]weeektest.Place{5002: {Board: board2, Column: bReady}, 5003: {Board: board3, Column: 401}} {
		h.w.AddTask(weeektest.TaskSpec{ID: task, Title: "Task", Places: []weeektest.Place{at}})
		h.linkCard(task, native.StateReady, at.Column, false)
		h.settleBoard(task, at.Board)
	}
	for _, task := range []int64{5001, 5002, 5003} {
		h.operatorMove(task, native.StateInProgress)
	}
	failing := h.w.FailBoard(board3, weeektest.Respond(500, ""))
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusPartial)
	wantBuckets(t, rep, Stats{Processed: 2, MovedToWeeek: 2})
	wantIdentity(t, rep)
	wantPlaces(t, h, 5001, map[int64]int64{bid: colProg})
	wantPlaces(t, h, 5002, map[int64]int64{board2: bDoing})
	wantPlaces(t, h, 5003, map[int64]int64{board3: 401})
	if l := h.card(5003).BoardLink; l.State != native.StateReady {
		t.Fatalf("the link of the task of the unread board advanced: %+v", *l)
	}
	if f := h.get().LastPass.Failures; len(f) != 1 || f[0].BoardTitle != "Board C" {
		t.Fatalf("failures = %+v", f)
	}

	for _, rule := range failing {
		h.w.CancelRule(rule)
	}
	rep = h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 3, Unchanged: 2, MovedToWeeek: 1})
	wantPlaces(t, h, 5003, map[int64]int64{board3: 402})
}

// settleBoard makes a board the own board of a linked task.
func (h *harness) settleBoard(task, board int64) {
	h.t.Helper()
	c := h.card(task)
	l := c.BoardLink.Clone()
	l.BoardID = board
	if _, err := h.board.Update(c.ID, native.Patch{BoardLink: l}); err != nil {
		h.t.Fatalf("set the own board of task %d: %v", task, err)
	}
}

// ---- the skipped move --------------------------------------------------------

func TestStatusNames_ABoardWithoutTheColumnSkipsTheMoveUntilTheColumnAppears(t *testing.T) {
	// ФТ-5.6, ФТ-5.7, А-6.
	h := newStatusHarness(t, mapRows())
	h.addBoardB()
	h.w.AddColumn(weeektest.ColumnSpec{ID: 305, BoardID: board2, Name: "In review"})
	h.settings(func(s *binding.Settings) {
		s.StatusMap = append(s.StatusMap, binding.StatusRow{State: native.StateReview, ColumnName: "In review"})
	})
	h.pair(5001, native.StateReady, colReady, false)
	h.w.AddTask(weeektest.TaskSpec{ID: 5002, Title: "Task", Places: []weeektest.Place{{Board: board2, Column: bReady}}})
	h.linkCard(5002, native.StateReady, bReady, false)
	h.settleBoard(5002, board2)
	h.operatorMove(5001, native.StateReview)
	h.operatorMove(5002, native.StateReview)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK) // a skip is a degradation, not a failure
	wantBuckets(t, rep, Stats{Processed: 2, MovedToWeeek: 1, SkippedColumn: 1})
	wantIdentity(t, rep)
	h.wantWrites(0, "5002/board-column")
	wantPlaces(t, h, 5002, map[int64]int64{board2: 305})
	h.wantSkips("5001:Board A:In review:column_absent")
	h.wantLink(5001, native.StateReady, colReady, false) // the projection waits
	if b := h.get(); b.FailureStreak != 0 || b.LastPass.Counters.Errors != 0 {
		t.Fatalf("streak %d, counters %+v", b.FailureStreak, b.LastPass.Counters)
	}
	line := lastPassLine(t, h)
	for _, want := range []string{"skipped_column=1", "skips=1 (column_absent=1 column_ambiguous=0)"} {
		if !strings.Contains(line, want) {
			t.Fatalf("the line of the pass lacks %q: %s", want, line)
		}
	}
	if !strings.Contains(h.logs.all(), "task move skipped card=") {
		t.Fatalf("no line of the skipped move:\n%s", h.logs.all())
	}

	// While the column is missing every pass takes the same decision and
	// writes nothing (НФТ-2).
	before := h.fingerprint()
	for i := 0; i < 3; i++ {
		rep = h.run(r)
		wantBuckets(t, rep, Stats{Processed: 2, Unchanged: 1, SkippedColumn: 1})
		if got := h.fingerprint(); got != before {
			t.Fatalf("a pass with a skipped move changed the native board:\nbefore %s\nafter  %s", before, got)
		}
	}
	h.wantWrites(1)

	h.w.AddColumn(weeektest.ColumnSpec{ID: 106, BoardID: bid, Name: "In review"})
	rep = h.run(r)
	wantBuckets(t, rep, Stats{Processed: 2, Unchanged: 1, MovedToWeeek: 1})
	wantPlaces(t, h, 5001, map[int64]int64{bid: 106})
	h.wantLink(5001, native.StateReview, 106, false)
	h.wantSkips()
}

func TestStatusNames_ADuplicateNameSkipsTheMoveUnlessTheTaskAlreadyLiesInOne(t *testing.T) {
	// ФТ-5.3, А-3, А-4.
	h := newStatusHarness(t, mapRows())
	h.w.AddColumn(weeektest.ColumnSpec{ID: 106, BoardID: bid, Name: " ready "})
	h.pair(5001, native.StateInProgress, colProg, false)
	h.operatorMove(5001, native.StateReady)
	h.pair(5002, native.StateInProgress, 106, false) // already in one of the two
	h.operatorMove(5002, native.StateReady)

	rep := h.run(h.reconciler())
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 2, Unchanged: 1, SkippedColumn: 1})
	h.wantWrites(0)
	h.wantSkips("5001:Board A:Ready:column_ambiguous")
	h.wantLink(5001, native.StateInProgress, colProg, false)
	h.wantLink(5002, native.StateReady, 106, false)
}

func TestStatusNames_TheFlagOfDoneIsWrittenWhileTheColumnIsSkipped(t *testing.T) {
	// ОВ-8.1: the flag does not wait for the column; the agreed state does.
	h := newStatusHarness(t, mapRows())
	h.w.AddColumn(weeektest.ColumnSpec{ID: 106, BoardID: bid, Name: "Finished"})
	h.pair(5001, native.StateInProgress, colProg, false)
	h.operatorMove(5001, native.StateDone)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, MovedToWeeek: 1})
	h.wantWrites(0, "5001/complete")
	h.wantLink(5001, native.StateInProgress, colProg, true)
	h.wantSkips("5001:Board A:Finished:column_ambiguous")

	before := h.fingerprint()
	rep = h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, SkippedColumn: 1})
	if got := h.fingerprint(); got != before {
		t.Fatalf("a pass with a skipped move changed the native board:\nbefore %s\nafter  %s", before, got)
	}
	h.wantWrites(1)
}

func TestStatusNames_AnAlignmentWithoutItsColumnIsNotRetried(t *testing.T) {
	// ОВ-8.2: the refusal is recorded and the agreed state advances; the skip
	// is the readout of that one pass.
	h := newStatusHarness(t, mapRows())
	h.w.AddColumn(weeektest.ColumnSpec{ID: 106, BoardID: bid, Name: "Finished"})
	h.pair(5001, native.StateDone, colDone, true)
	h.w.OperatorMove(5001, colReady)
	r := h.reconciler()

	rep := h.run(r)
	wantBuckets(t, rep, Stats{Processed: 1, Refused: 1})
	h.wantWrites(0)
	h.wantSkips("5001:Board A:Finished:column_ambiguous")
	h.wantLink(5001, native.StateDone, colReady, true)
	if c := h.card(5001).BoardLink.Conflict; c == nil || c.Reason != ReasonExitFromDone {
		t.Fatalf("the refusal = %+v", c)
	}
	h.restAfter(r, 1)
	h.wantSkips()
}

// ---- the map and the two switches ---------------------------------------------

func TestStatusNames_AnEmptyMapMovesNothingAndTheSwitchesStillAct(t *testing.T) {
	// ФТ-5.8, ОВ-8.6, А-7.
	h := newStatusHarness(t, nil)
	h.pair(5001, native.StateReady, colReady, false) // the card moves
	h.operatorMove(5001, native.StateInProgress)
	h.pair(5002, native.StateReady, colReady, false) // the task moves
	h.w.OperatorMove(5002, colProg)
	h.pair(5003, native.StateReady, colReady, false) // closed by the flag
	h.w.OperatorComplete(5003)
	h.pair(5004, native.StateInProgress, colProg, false) // the flag of done
	h.operatorMove(5004, native.StateDone)

	rep := h.run(h.reconciler())
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 4, Unchanged: 2, MovedToWeeek: 1, ForcedDone: 1})
	h.wantWrites(0, "5004/complete")
	if c := h.card(5002); c.State != native.StateReady {
		t.Fatalf("an empty map moved a card: %s", c.State)
	}
	if c := h.card(5003); c.State != native.StateDone || c.StateReason != tracker.ReasonWeeekCompleted {
		t.Fatalf("card = %s / %q", c.State, c.StateReason)
	}
}

func TestStatusNames_WithTheFlagSwitchOffNeitherDoneNorAReopenWritesTheFlag(t *testing.T) {
	// ФТ-6.1, А-8; ФТ-6.2, А-9 with the switch on. The columns follow the map
	// either way.
	for _, c := range []struct {
		on                bool
		done, reopened    []string
		completedWhenDone bool
	}{
		{false, []string{"5001/board-column"}, []string{"5001/board-column"}, false},
		{true, []string{"5001/board-column", "5001/complete"}, []string{"5001/un-complete", "5001/board-column"}, true},
	} {
		t.Run(fmt.Sprintf("on=%v", c.on), func(t *testing.T) {
			h := newStatusHarness(t, mapRows())
			h.settings(func(s *binding.Settings) { s.MarkCompletedOnDone = c.on })
			h.pair(5001, native.StateInProgress, colProg, false)
			h.operatorMove(5001, native.StateDone)
			r := h.reconciler()
			h.run(r)
			h.wantWrites(0, c.done...)
			h.wantTask(5001, colDone, c.completedWhenDone)

			n := len(h.writeLog())
			h.operatorReopen(5001, native.StateReady)
			h.run(r)
			h.wantWrites(n, c.reopened...)
			h.wantTask(5001, colReady, false)
			h.quiet(r, 1, 2)
		})
	}
}

func TestStatusNames_TurningTheFlagSwitchOnMarksNothingOfTheCardsAlreadyDone(t *testing.T) {
	// ОВ-8.3.
	h := newStatusHarness(t, mapRows())
	h.settings(func(s *binding.Settings) { s.MarkCompletedOnDone = false })
	h.pair(5001, native.StateInProgress, colProg, false)
	h.operatorMove(5001, native.StateDone)
	r := h.reconciler()
	h.run(r)
	h.settings(func(s *binding.Settings) { s.MarkCompletedOnDone = true })
	h.quiet(r, 1, 2)
	h.wantTask(5001, colDone, false)
}

func TestStatusNames_ACompletedTaskClosesOnlyACardNotInWorkAndOnlyWithTheSwitchOn(t *testing.T) {
	// ФТ-7.1, ФТ-7.2, ФТ-7.3, А-10…А-12.
	idle := []string{native.StateInbox, native.StateBacklog, native.StateReady, native.StateWaitingDeps}
	busy := []string{native.StateInProgress, native.StateAwaitingInput, native.StateReview, native.StateBlocked, native.StateDone}
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprintf("on=%v", on), func(t *testing.T) {
			h := newStatusHarness(t, mapRows())
			closeOn := on
			h.settings(func(s *binding.Settings) { s.CloseOnCompleted = &closeOn })
			states := append(append([]string(nil), idle...), busy...)
			for i, state := range states {
				task := int64(5001 + i)
				h.pair(task, state, colTodo, false)
				h.w.OperatorComplete(task)
			}
			rep := h.run(h.reconciler())
			requireStatus(t, rep, StatusOK)
			want := Stats{Processed: len(states), Unchanged: len(states)}
			if on {
				want = Stats{Processed: len(states), Unchanged: len(busy), ForcedDone: len(idle)}
			}
			wantBuckets(t, rep, want)
			h.wantWrites(0)
			for i, state := range states {
				closed := on && i < len(idle)
				got := h.card(int64(5001 + i)).State
				if closed && got != native.StateDone || !closed && got != state {
					t.Errorf("card of %s is %s with the switch %v", state, got, on)
				}
			}
		})
	}
}

// ---- the isolation of one task -------------------------------------------------

func TestStatusNames_AFailedWriteOfOneTaskLeavesTheOthersMovedAndThePassPartial(t *testing.T) {
	// НФТ-7.2, А-21.
	h := newStatusHarness(t, mapRows())
	for _, id := range []int64{5001, 5002, 5003} {
		h.pair(id, native.StateReady, colReady, false)
		h.operatorMove(id, native.StateInProgress)
	}
	rule := h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/5002/board-column", Action: weeektest.Respond(500, "")})
	r := h.reconciler()

	rep := h.run(r)
	h.wantFailures(rep, "move_column:5002:weeek_unavailable")
	wantBuckets(t, rep, Stats{Processed: 3, MovedToWeeek: 2, Errors: 1})
	wantIdentity(t, rep)
	h.wantTask(5001, colProg, false)
	h.wantTask(5002, colReady, false)
	h.wantTask(5003, colProg, false)
	h.wantLink(5002, native.StateReady, colReady, false)
	if b := h.get(); b.FailureStreak != 0 || b.LastPass.Counters.Errors != 1 || b.LastPass.Counters.Moved != 2 {
		t.Fatalf("streak %d, counters %+v", b.FailureStreak, b.LastPass.Counters)
	}

	h.w.CancelRule(rule)
	rep = h.later(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 3, Unchanged: 2, MovedToWeeek: 1})
	h.wantTask(5002, colProg, false)
}

// ---- the count of the unconfirmed write -----------------------------------------

func TestStatusNames_OfSeveralUnconfirmedWritesTheSmallestTaskIsCounted(t *testing.T) {
	// ОВ-8.4, А-20.
	h := newStatusHarness(t, mapRows())
	for _, id := range []int64{5001, 5002} {
		h.pair(id, native.StateReady, colReady, false)
		h.operatorMove(id, native.StateInProgress)
	}
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/board-column", Action: weeektest.NoChange()})
	r := h.reconciler()
	for i := 1; i <= 2; i++ {
		rep := h.later(r)
		h.wantFailures(rep, "confirm_task:5001:write_unconfirmed", "confirm_task:5002:write_unconfirmed")
		wantBuckets(t, rep, Stats{Processed: 2, Errors: 2})
		if u := h.get().Unconfirmed; u == nil || u.Key != "5001:103:-" || u.Streak != i {
			t.Fatalf("pass %d: unconfirmed = %+v", i, u)
		}
	}
	rep := h.later(r)
	requireStatus(t, rep, StatusSuspended)
	requireClass(t, rep, ClassWriteUnconfirmed)
}

func TestStatusNames_TheCountIsErasedWhenTheTaskHasNothingLeftToWrite(t *testing.T) {
	// The card is moved back: the block of its task goes, although the pass is
	// partial for another task.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.operatorMove(5001, native.StateInProgress)
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/5001/board-column", Action: weeektest.NoChange()})
	r := h.reconciler()
	requireStatus(t, h.run(r), StatusPartial)

	h.operatorMove(5001, native.StateReady)
	h.pair(5002, native.StateReady, colReady, false)
	h.operatorMove(5002, native.StateInProgress)
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/5002/board-column", Action: weeektest.Respond(500, "")})
	requireStatus(t, h.later(r), StatusPartial)
	if u := h.get().Unconfirmed; u != nil {
		t.Fatalf("unconfirmed = %+v", u)
	}
}

func TestStatusNames_AThirdUnconfirmedWriteSuspendsAlsoWhenAnotherErrorEndsThePass(t *testing.T) {
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false)
	h.operatorMove(5001, native.StateInProgress)
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/5001/board-column", Action: weeektest.NoChange()})
	r := h.reconciler()
	h.later(r)
	h.later(r)
	h.pair(5002, native.StateReady, colReady, false)
	h.operatorMove(5002, native.StateInProgress)
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/5002/board-column", Action: weeektest.Respond(429, "")})

	rep := h.later(r)
	requireStatus(t, rep, StatusSuspended)
	requireClass(t, rep, ClassRateLimited)
	if b := h.get(); b.SuspendedReason != binding.SuspendedWriteUnconfirmed || b.Unconfirmed == nil || b.Unconfirmed.Streak != 3 {
		t.Fatalf("suspended %q, unconfirmed %+v", b.SuspendedReason, b.Unconfirmed)
	}
}

// ---- the hand-off to the labels -------------------------------------------------

func TestStatusNames_TheLabelStepGetsTheConfirmedPositionOfEveryTask(t *testing.T) {
	// "Передача шагу меток": the column and the flag the status step left the
	// task with; nothing for a task whose write failed.
	h := newStatusHarness(t, mapRows())
	h.pair(5001, native.StateReady, colReady, false) // moved
	h.operatorMove(5001, native.StateInProgress)
	h.pair(5002, native.StateInProgress, colProg, false) // moved and marked
	h.operatorMove(5002, native.StateDone)
	h.pair(5003, native.StateReady, colReady, false) // at rest
	h.pair(5004, native.StateReady, colReady, false) // its write fails
	h.operatorMove(5004, native.StateInProgress)
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/5004/board-column", Action: weeektest.Respond(500, "")})
	var seen *Pass
	h.steps.Labels = observe(&seen)

	requireStatus(t, h.run(h.reconciler()), StatusPartial)
	if seen == nil {
		t.Fatal("the step of the labels did not run")
	}
	want := map[int64]TaskPosition{
		5001: {Column: colProg},
		5002: {Column: colDone, Completed: true},
		5003: {Column: colReady},
	}
	if !maps.Equal(seen.Positions, want) {
		t.Fatalf("positions = %+v, want %+v", seen.Positions, want)
	}
}
