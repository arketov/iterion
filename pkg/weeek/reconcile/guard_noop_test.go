package reconcile

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Guard О3 (testing spec, "Охранные тесты"; НФТ-2): a hundred passes over a
// state that does not change write nothing: 0 writes to WEEEK (the journal of
// the fake server), 0 writes to the native board (the counter of the store
// the pass is handed, and the board card for card), zero counters but
// `unchanged`. The state holds one card of every kind of divergence the table
// resolves, taken after its first resolution. Negative controls: the first
// pass over the same state does write, and so does a pass after one new
// divergence — so the zeros are "nothing to write", not a counter that never
// moves.

// countingBoard counts the writes a pass makes to the native board.
type countingBoard struct {
	native.BoardStore
	writes int
}

func (b *countingBoard) Create(in native.Issue) (*native.Issue, error) {
	b.writes++
	return b.BoardStore.Create(in)
}

func (b *countingBoard) Update(id string, p native.Patch) (*native.Issue, error) {
	b.writes++
	return b.BoardStore.Update(id, p)
}

func (b *countingBoard) SetState(id, to string) (*native.Issue, error) {
	b.writes++
	return b.BoardStore.SetState(id, to)
}

func (b *countingBoard) SetStateFrom(id, from, to string) (*native.Issue, bool, error) {
	b.writes++
	return b.BoardStore.SetStateFrom(id, from, to)
}

func (b *countingBoard) SetStateFromReason(id, from, to, reason string) (*native.Issue, bool, error) {
	b.writes++
	return b.BoardStore.SetStateFromReason(id, from, to, reason)
}

func (b *countingBoard) Reopen(id, to string) (*native.Issue, error) {
	b.writes++
	return b.BoardStore.Reopen(id, to)
}

func (b *countingBoard) Delete(id string) error {
	b.writes++
	return b.BoardStore.Delete(id)
}

func (b *countingBoard) AdjustLabels(id string, add, remove []string) (*native.Issue, bool, error) {
	b.writes++
	return b.BoardStore.AdjustLabels(id, add, remove)
}

// everyDivergence puts one pair of every kind of divergence into the harness
// (12 cards): the rows С-1, С-2, С-5, С-6, С-7, С-8, С-9, С-10 (with and
// without a column), С-12 and С-13 (both winners).
func everyDivergence(h *harness) (cards int) {
	h.pair(5001, native.StateReady, colReady, false) // С-10: to WEEEK
	h.operatorMove(5001, native.StateInProgress)

	h.pair(5002, native.StateBacklog, colTodo, false) // С-5: to the card
	h.w.OperatorMove(5002, colReady)

	h.pair(5003, native.StateReady, colReady, false) // С-1: forced done
	h.w.OperatorComplete(5003)

	h.pair(5004, native.StateDone, colDone, true) // С-6: exit from done refused
	h.w.OperatorMove(5004, colReady)

	h.pair(5005, native.StateDone, colDone, true) // С-9: the flag restored
	h.w.OperatorUncomplete(5005)

	h.pair(5006, native.StateBlocked, colBlocked, false) // С-8: parked, the task completed
	h.w.OperatorMove(5006, colReady)
	h.w.OperatorComplete(5006)

	h.pair(5007, native.StateInProgress, colProg, false) // С-12: parked by a decision
	h.operatorMove(5007, native.StateBlocked)
	h.w.OperatorMove(5007, colReady)

	h.pair(5008, native.StateBacklog, colTodo, false) // С-13: WEEEK wins
	h.operatorMove(5008, native.StateInProgress)
	h.weeekAt(time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC))
	h.w.OperatorMove(5008, colReady)

	h.pair(5009, native.StateBacklog, colTodo, false) // С-13: the card wins
	h.operatorMove(5009, native.StateInProgress)
	h.weeekAt(time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC))
	h.w.OperatorMove(5009, colReady)

	h.pair(5010, native.StateBlocked, colBlocked, false) // С-7: the reopen
	h.w.OperatorMove(5010, colReady)

	h.pair(5011, native.StateDone, colDone, true) // С-2 then С-1
	h.operatorReopen(5011, native.StateInbox)

	h.pair(5012, native.StateReady, colReady, false) // С-10 without a column
	h.operatorMove(5012, native.StateReview)
	return 12
}

// refusalLines counts the lines of the log that announce a refused exit.
func refusalLines(h *harness) int {
	n := 0
	for _, l := range strings.Split(h.logs.all(), "\n") {
		if strings.Contains(l, "terminal exit refused card=") {
			n++
		}
	}
	return n
}

func TestGuardO3_AHundredPassesOverAnUnchangedStateWriteNothingToEitherBoard(t *testing.T) {
	h := newStatusHarness(t, mapRows())
	cb := &countingBoard{BoardStore: h.board}
	h.native = cb
	cards := everyDivergence(h)
	r := h.reconciler()

	// Negative control: the first pass over the state writes to both boards.
	nativeBefore, fpBefore, wBefore := cb.writes, h.fingerprint(), len(h.writeLog())
	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{
		Processed: cards, Unchanged: 1, MovedToCard: 1, MovedToWeeek: 1, Reopened: 1,
		ForcedDone: 2, Conflicts: 2, Refused: 4,
	})
	wantIdentity(t, rep)
	h.wantWrites(wBefore,
		"5001/board-column", "5004/board-column", "5005/complete", "5006/board-column",
		"5007/board-column", "5009/board-column", "5011/un-complete")
	if cb.writes == nativeBefore || h.fingerprint() == fpBefore {
		t.Fatal("the first pass wrote nothing to the native board: the counter of the guard never moves")
	}
	refusals := refusalLines(h)
	if refusals != 3 {
		t.Fatalf("%d refusal lines after the first pass, want 3 (С-6, С-8, С-12)", refusals)
	}

	// A hundred passes over the state it left: nothing is written.
	nativeAfter := cb.writes
	h.quiet(r, cards, 100)
	if cb.writes != nativeAfter {
		t.Fatalf("the passes made %d writes to the native board", cb.writes-nativeAfter)
	}
	if got := refusalLines(h); got != refusals {
		t.Fatalf("a quiet pass logged a refusal again: %d lines, want %d", got, refusals)
	}
	if lp := h.get().LastPass; lp.Counters != (binding.Counters{}) {
		t.Fatalf("a pass at rest recorded counters %+v", lp.Counters)
	}

	// Negative control: one new divergence and the next pass writes again.
	h.operatorMove(5001, native.StateDone)
	n := len(h.writeLog())
	rep = h.run(r)
	wantBuckets(t, rep, Stats{Processed: cards, Unchanged: cards - 1, MovedToWeeek: 1})
	h.wantWrites(n, "5001/board-column", "5001/complete")
	h.quiet(r, cards, 2)
}

func TestGuardO3_AHundredPassesAfterTheImportCreateNoCardAndTouchNoBlocker(t *testing.T) {
	// ФТ-5.2, ФТ-17.3, ФТ-19.5: the second pass, and the hundredth, over a
	// board of 5 open tasks (2 of them subtasks of the first) and 3 completed
	// ones: no new card, no write, the blockers of the parent as the first pass
	// left them.
	h := newStatusHarness(t, mapRows())
	h.importColumn(colTodo, native.StateBacklog)
	cb := &countingBoard{BoardStore: h.board}
	h.native = cb
	for id := int64(6001); id <= 6005; id++ {
		spec := weeektest.TaskSpec{ID: id, Title: fmt.Sprintf("Task %d", id), Places: []weeektest.Place{{Board: bid, Column: colTodo}}}
		if id == 6002 || id == 6003 {
			spec.ParentID = 6001
		}
		h.w.AddTask(spec)
	}
	for id := int64(6006); id <= 6008; id++ {
		h.w.AddTask(weeektest.TaskSpec{ID: id, Title: fmt.Sprintf("Task %d", id), Completed: true, Places: []weeektest.Place{{Board: bid, Column: colTodo}}})
	}
	r := h.reconciler()

	// Negative control: the first pass creates the five cards and places the blockers.
	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	if rep.Stats.Created != 5 || len(h.linked()) != 5 {
		t.Fatalf("the first pass created %d cards, %d linked on the board; want 5", rep.Stats.Created, len(h.linked()))
	}
	blockers := fmt.Sprint(h.blockersOf(6001))
	if len(h.blockersOf(6001)) != 2 {
		t.Fatalf("the blockers of the parent: %v", h.blockersOf(6001))
	}

	before, writes, c0 := h.fingerprint(), cb.writes, h.w.Counts()
	for i := 0; i < 100; i++ {
		rep = h.run(r)
		requireStatus(t, rep, StatusOK)
		wantBuckets(t, rep, Stats{Processed: 5, Unchanged: 5})
		if rep.Stats.Created != 0 {
			t.Fatalf("pass %d created %d cards", i+2, rep.Stats.Created)
		}
	}
	if got := h.fingerprint(); got != before {
		t.Fatalf("the native board changed over the hundred passes:\nbefore %s\nafter  %s", before, got)
	}
	if cb.writes != writes {
		t.Fatalf("the passes made %d writes to the native board", cb.writes-writes)
	}
	if got := fmt.Sprint(h.blockersOf(6001)); got != blockers {
		t.Fatalf("the blockers of the parent changed: %s, was %s", got, blockers)
	}
	if c := h.w.Counts(); c.Write != c0.Write || c.Task != c0.Task {
		t.Fatalf("the passes made %d writes and %d task reads to WEEEK", c.Write-c0.Write, c.Task-c0.Task)
	}

	// Negative control: a new open task, and the next pass creates its card.
	h.w.AddTask(weeektest.TaskSpec{ID: 6009, Title: "Task 6009", Places: []weeektest.Place{{Board: bid, Column: colTodo}}})
	if rep = h.run(r); rep.Stats.Created != 1 || len(h.linked()) != 6 {
		t.Fatalf("a new task made %d cards, %d linked", rep.Stats.Created, len(h.linked()))
	}
}
