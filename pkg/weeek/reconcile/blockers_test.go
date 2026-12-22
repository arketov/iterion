package reconcile

import (
	"fmt"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П of the links "a subtask blocks its parent" (ФТ-19; task-import spec,
// "Зависимости"): the pass with the steps P4 and P5 over the real local store
// of the native board, so the admission of a launch is judged by the board's
// own CanLaunch. The tasks of the fake are synthetic.

// blockersOf is the blockers of the card of a task.
func (h *harness) blockersOf(task int64) []string {
	h.t.Helper()
	c := h.cardOf(task)
	if c == nil {
		h.t.Fatalf("task %d has no card", task)
	}
	return c.Blockers
}

// setBlockers writes the blockers of a card the way the operator does.
func (h *harness) setBlockers(task int64, blockers []string) {
	h.t.Helper()
	if _, err := h.board.Update(CardID(teamKey, bid, task), native.Patch{Blockers: &blockers}); err != nil {
		h.t.Fatalf("set blockers of %d: %v", task, err)
	}
}

// makeReady puts the card in `ready` with a bot, the way the operator does.
func (h *harness) makeReady(task int64) {
	h.t.Helper()
	id := CardID(teamKey, bid, task)
	bot := "some-bot"
	if _, err := h.board.Update(id, native.Patch{Bot: &bot}); err != nil {
		h.t.Fatalf("set the bot: %v", err)
	}
	if _, err := h.board.SetState(id, "ready"); err != nil {
		h.t.Fatalf("set the state: %v", err)
	}
}

// finish closes a card as the board's own flow does.
func (h *harness) finish(task int64) {
	h.t.Helper()
	if _, err := h.board.SetState(CardID(teamKey, bid, task), "done"); err != nil {
		h.t.Fatalf("close the card of %d: %v", task, err)
	}
}

// canLaunch is the admission of the card of a task by the board's rule.
func (h *harness) canLaunch(task int64) bool {
	h.t.Helper()
	return native.CanLaunch(h.board, h.cardOf(task))
}

// placed is the flag "the blocker is placed" on the link of a task.
func (h *harness) placed(task int64) bool {
	h.t.Helper()
	c := h.cardOf(task)
	if c == nil || c.BoardLink == nil {
		h.t.Fatalf("task %d has no link", task)
	}
	return c.BoardLink.BlockerPlaced
}

// skipWarnings counts the lines of the log that name a skipped link.
func (h *harness) skipWarnings() int {
	n := 0
	for _, l := range h.logs.hooked() {
		if l.level == log.LevelWarn && strings.Contains(l.msg, "is skipped: cycle") {
			n++
		}
	}
	return n
}

// withParent is a task with the parent set.
func withParent(s weeektest.TaskSpec, parent int64) weeektest.TaskSpec {
	s.ParentID = parent
	return s
}

// ФТ-19, first line: the parent P (10) and the open subtasks S1 (11) and S2
// (12) are three cards in `inbox`, the blockers of P are [S1, S2], those of S1
// and S2 are empty, `parent_id` is empty everywhere; S0 (9), completed before
// the first pass, has no card and gives no blocker; P keeps its state.
func TestBlockers_ParentAndTwoOpenSubtasksGiveThreeCardsAndTheParentBlockedByBoth(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10), sub(12, 10), withParent(completed(9), 10))
	rep := h.pass(h.reconciler())

	if rep.Status != StatusOK || rep.Stats.Created != 3 {
		t.Fatalf("status %s created %d", rep.Status, rep.Stats.Created)
	}
	inbox, _ := h.board.List(native.ListFilter{States: []string{"inbox"}})
	if len(inbox) != 3 {
		t.Fatalf("%d cards in inbox, want 3", len(inbox))
	}
	if got := h.blockersOf(10); !equalStrings(got, ids(11, 12)) {
		t.Fatalf("blockers of P = %v, want [S1 S2]", got)
	}
	for _, task := range []int64{11, 12} {
		if got := h.blockersOf(task); len(got) != 0 {
			t.Errorf("blockers of %d = %v, want none", task, got)
		}
		if !h.placed(task) {
			t.Errorf("the flag of %d is not set", task)
		}
	}
	for _, task := range []int64{10, 11, 12} {
		if pid := h.cardOf(task).ParentID; pid != "" {
			t.Errorf("parent_id of %d = %q, want empty", task, pid)
		}
	}
	if h.cardOf(9) != nil {
		t.Error("S0, completed before the first pass, got a card")
	}
	if c := h.cardOf(10); c.State != "inbox" {
		t.Errorf("the state of P = %q: the link must not change it", c.State)
	}
	if b := h.get(); b.LastPass.BlockerSkips != nil {
		t.Errorf("blocker_skips = %+v, want none", b.LastPass.BlockerSkips)
	}
}

// ФТ-19, second line: with P in `ready` and a bot, the admission is shut while a
// subtask is not in `done` and opens when both are; a forced or an ordinary
// `done` is the same state.
func TestBlockers_TheAdmissionOfTheParentIsShutUntilBothSubtasksAreDone(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10), sub(12, 10))
	h.pass(h.reconciler())
	h.makeReady(10)

	if h.canLaunch(10) {
		t.Fatal("P may launch with both subtasks open")
	}
	h.finish(11)
	if h.canLaunch(10) {
		t.Fatal("P may launch with S2 not in done")
	}
	h.finish(12)
	if !h.canLaunch(10) {
		t.Fatal("P may not launch with both subtasks in done")
	}
}

// ФТ-19, the state of the parent: the link does not change it; a parent in
// `ready` with an open subtask stays in `ready` (and is not admitted).
func TestBlockers_TheLinkLeavesTheStateOfAReadyParentAlone(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10))
	r := h.reconciler()
	h.pass(r)
	h.makeReady(10)
	h.w.OperatorCreate(sub(12, 10))
	h.run(r)

	if c := h.cardOf(10); c.State != "ready" {
		t.Fatalf("the state of P = %q, want ready", c.State)
	}
	if h.canLaunch(10) {
		t.Fatal("P may launch with open subtasks")
	}
}

// ФТ-19, the example of the acceptance, passes 2 to 5: a second pass writes
// nothing; a manual blocker of the operator stays and coexists with the ones of
// the integration; a new subtask is appended after it; a blocker the operator
// removed does not come back.
func TestBlockers_TheExampleOfTheAcceptance(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10), sub(12, 10), withParent(completed(9), 10))
	rb := h.recorded()
	r := h.reconciler()
	h.pass(r)
	h.makeReady(10)
	h.finish(11)
	h.finish(12)

	// Pass 2: nothing to create or place, no write to the board, the blockers as they were.
	before := len(rb.ops)
	fp := h.fingerprint()
	if rep := h.run(r); rep.Status != StatusOK || rep.Stats.Created != 0 {
		t.Fatalf("pass 2: status %s created %d", rep.Status, rep.Stats.Created)
	}
	if len(rb.ops) != before || h.fingerprint() != fp {
		t.Fatalf("pass 2 wrote %d times", len(rb.ops)-before)
	}
	if !h.canLaunch(10) {
		t.Fatal("the admission of P is shut with both subtasks in done")
	}

	// Pass 3: the operator adds the blocker M; it stays.
	m, err := h.board.Create(native.Issue{Title: "manual blocker", State: "backlog"})
	if err != nil {
		t.Fatal(err)
	}
	h.setBlockers(10, append(append([]string(nil), h.blockersOf(10)...), m.ID))
	h.run(r)
	if got, want := h.blockersOf(10), append(ids(11, 12), m.ID); !equalStrings(got, want) {
		t.Fatalf("pass 3: blockers of P = %v, want %v", got, want)
	}

	// Pass 4: S3 appears; the list of P is read again and S3 goes to its end.
	h.w.OperatorCreate(sub(13, 10))
	rep := h.run(r)
	if rep.Stats.Created != 1 {
		t.Fatalf("pass 4 created %d, want 1", rep.Stats.Created)
	}
	if got, want := h.blockersOf(10), append(append(ids(11, 12), m.ID), ids(13)...); !equalStrings(got, want) {
		t.Fatalf("pass 4: blockers of P = %v, want %v", got, want)
	}

	// Pass 5: the operator removes S2; its flag is set, so it does not come back.
	h.setBlockers(10, append(append(ids(11), m.ID), ids(13)...))
	n := len(rb.ops)
	h.run(r)
	if got, want := h.blockersOf(10), append(append(ids(11), m.ID), ids(13)...); !equalStrings(got, want) {
		t.Fatalf("pass 5: blockers of P = %v, want %v", got, want)
	}
	if len(rb.ops) != n {
		t.Fatalf("pass 5 wrote %d times", len(rb.ops)-n)
	}
}

// ФТ-19, a chain: each card blocks the card of its direct parent; the blocker
// of the grandparent is the parent, not the subtask.
func TestBlockers_NestedSubtasksFormAChain(t *testing.T) {
	h := newImportHarness(t, open(5), sub(10, 5), sub(11, 10))
	h.pass(h.reconciler())

	if got := h.blockersOf(5); !equalStrings(got, ids(10)) {
		t.Errorf("blockers of G = %v, want [P]", got)
	}
	if got := h.blockersOf(10); !equalStrings(got, ids(11)) {
		t.Errorf("blockers of P = %v, want [S]", got)
	}
	if got := h.blockersOf(11); len(got) != 0 {
		t.Errorf("blockers of S = %v, want none", got)
	}
}

// ФТ-19, the cycle of the example: the pass was cut after the cards, the
// operator made S2 depend on P by hand, and adding S2 to P would close the
// cycle. S1 is placed, S2 is skipped and shown in `blocker_skips`, the flag of
// S2 is not set, the line of the log is written once; after the operator removes
// the dependency the next pass places S2 and the block is gone.
func TestBlockers_ACycleSkipsTheLinkAndShowsItAsBlockerSkips(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10), sub(12, 10))
	for _, task := range []struct{ id, parent int64 }{{10, 0}, {11, 10}, {12, 10}} {
		if _, err := h.board.Create(native.Issue{
			ID: CardID(teamKey, bid, task.id), Title: "card", State: "inbox",
			BoardLink: &native.BoardLink{Kind: "weeek", BoardID: bid, TaskID: task.id, State: "inbox", ColumnID: colTodo, ParentTaskID: task.parent},
		}); err != nil {
			t.Fatal(err)
		}
	}
	h.setBlockers(12, ids(10)) // the operator's: S2 depends on P
	r := h.reconciler()
	rep := h.pass(r)

	if rep.Status != StatusOK {
		t.Fatalf("status %s: a cycle is not an error of the pass", rep.Status)
	}
	if got := h.blockersOf(10); !equalStrings(got, ids(11)) {
		t.Fatalf("blockers of P = %v, want [S1]", got)
	}
	if !h.placed(11) || h.placed(12) {
		t.Fatalf("flags: S1 %v, S2 %v; want true, false", h.placed(11), h.placed(12))
	}
	skips := h.get().LastPass.BlockerSkips
	want := binding.BlockerSkip{TaskID: 12, ParentTaskID: 10, Reason: "cycle"}
	if skips == nil || skips.Total != 1 || len(skips.Items) != 1 || skips.Items[0] != want {
		t.Fatalf("blocker_skips = %+v, want one item %+v", skips, want)
	}
	if n := h.skipWarnings(); n != 1 {
		t.Fatalf("%d warnings about the skip, want 1", n)
	}

	// The next pass checks again: the same readout, no second line of the log.
	h.run(r)
	if skips := h.get().LastPass.BlockerSkips; skips == nil || skips.Total != 1 {
		t.Fatalf("the second pass: blocker_skips = %+v", skips)
	}
	if n := h.skipWarnings(); n != 1 {
		t.Fatalf("%d warnings after the second pass, want 1 (the pair was in the earlier readout)", n)
	}

	// The operator removes the dependency: the link is placed, the block is gone.
	h.setBlockers(12, nil)
	h.run(r)
	if got := h.blockersOf(10); !equalStrings(got, ids(11, 12)) || !h.placed(12) {
		t.Fatalf("after the cycle is gone: blockers of P = %v, flag of S2 %v", got, h.placed(12))
	}
	if skips := h.get().LastPass.BlockerSkips; skips != nil {
		t.Fatalf("blocker_skips = %+v, want none", skips)
	}
}

// A `parentId` of the data of WEEEK that closes on itself or in a cycle gives
// skipped links too, in ascending order of the task, and the pass is not an
// error.
func TestBlockers_AParentIdThatClosesInACycleOrOnItselfIsSkipped(t *testing.T) {
	h := newImportHarness(t, withParent(open(20), 21), withParent(open(21), 20), withParent(open(30), 30))
	rep := h.pass(h.reconciler())

	if rep.Status != StatusOK || rep.Stats.Created != 3 {
		t.Fatalf("status %s created %d", rep.Status, rep.Stats.Created)
	}
	// Groups go by ascending parent: 20 takes 21; 21 would take 20 (a cycle).
	if got := h.blockersOf(20); !equalStrings(got, ids(21)) {
		t.Errorf("blockers of 20 = %v, want [21]", got)
	}
	if got := h.blockersOf(21); len(got) != 0 {
		t.Errorf("blockers of 21 = %v, want none", got)
	}
	if got := h.blockersOf(30); len(got) != 0 {
		t.Errorf("blockers of 30 = %v, want none (a self-reference is a cycle)", got)
	}
	skips := h.get().LastPass.BlockerSkips
	if skips == nil || skips.Total != 2 || len(skips.Items) != 2 ||
		skips.Items[0] != (binding.BlockerSkip{TaskID: 20, ParentTaskID: 21, Reason: "cycle"}) ||
		skips.Items[1] != (binding.BlockerSkip{TaskID: 30, ParentTaskID: 30, Reason: "cycle"}) {
		t.Fatalf("blocker_skips = %+v", skips)
	}
}

// The readout keeps the first 20 items in ascending order and the full total.
func TestBlockers_TheReadoutShowsTwentyItemsAndTheFullTotal(t *testing.T) {
	var tasks []weeektest.TaskSpec
	for i := int64(0); i < 22; i++ {
		id := 100 + i
		tasks = append(tasks, withParent(open(id), id)) // every one is its own parent
	}
	h := newImportHarness(t, tasks...)
	h.pass(h.reconciler())

	skips := h.get().LastPass.BlockerSkips
	if skips == nil || skips.Total != 22 || len(skips.Items) != binding.MaxBlockerSkipItems {
		t.Fatalf("blocker_skips = %+v, want total 22 and 20 items", skips)
	}
	for i, it := range skips.Items {
		if it.TaskID != int64(100+i) {
			t.Fatalf("item %d is task %d, want %d", i, it.TaskID, 100+i)
		}
	}
	if n := h.skipWarnings(); n != 22 {
		t.Fatalf("%d warnings, want 22: the log names every new pair", n)
	}
}

// Without the card of the parent the link waits, without errors and without
// writes; the pass that finds the card places it.
func TestBlockers_AParentWithoutACardMakesTheLinkWaitAndTheFirstPassWithItPlacesIt(t *testing.T) {
	h := newImportHarness(t, completed(10), sub(11, 10))
	rb := h.recorded()
	r := h.reconciler()
	rep := h.pass(r)

	if rep.Status != StatusOK || rep.Stats.Created != 1 {
		t.Fatalf("status %s created %d", rep.Status, rep.Stats.Created)
	}
	if h.placed(11) || len(rb.ops) != 1 {
		t.Fatalf("the link was not waiting: flag %v, writes %v", h.placed(11), rb.ops)
	}
	if h.get().LastPass.BlockerSkips != nil {
		t.Fatal("a waiting link is not a skip")
	}

	// The parent is open again: it gets its card and the link is placed.
	h.w.OperatorUncomplete(10)
	rep = h.run(r)
	if rep.Stats.Created != 1 {
		t.Fatalf("created %d, want 1", rep.Stats.Created)
	}
	if got := h.blockersOf(10); !equalStrings(got, ids(11)) || !h.placed(11) {
		t.Fatalf("blockers of the parent %v, flag %v", got, h.placed(11))
	}
}

// A parent completed in WEEEK that already has its card is linked all the same
// (the state of the cards does not matter to the link); a subtask deleted or
// vanished in WEEEK after the placement keeps its blocker.
func TestBlockers_ACompletedParentWithACardIsLinkedAndAGoneSubtaskKeepsItsBlocker(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10))
	r := h.reconciler()
	h.pass(r)
	h.w.OperatorComplete(10)
	h.w.OperatorDelete(11)
	h.w.OperatorCreate(sub(12, 10))
	h.run(r)

	if got := h.blockersOf(10); !equalStrings(got, ids(11, 12)) {
		t.Fatalf("blockers of P = %v, want [S1 S2]: the completed parent is linked, the deleted subtask keeps its blocker", got)
	}
}

// A deleted subtask is skipped as a whole: no card, no link; the same for a
// subtask the snapshot no longer has.
func TestBlockers_ADeletedSubtaskGetsNoLink(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10), func() weeektest.TaskSpec {
		s := sub(12, 10)
		s.Deleted = true
		return s
	}())
	h.pass(h.reconciler())

	if got := h.blockersOf(10); !equalStrings(got, ids(11)) {
		t.Fatalf("blockers of P = %v, want [S1]", got)
	}
	if h.cardOf(12) != nil {
		t.Fatal("a deleted subtask got a card")
	}
}

// The parent is created anew: its card comes back with no blockers, and the
// subtasks are linked again under the same identifiers.
func TestBlockers_ARecreatedParentGetsItsSubtasksAgain(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10), sub(12, 10))
	r := h.reconciler()
	h.pass(r)
	if err := h.board.Delete(CardID(teamKey, bid, 10)); err != nil {
		t.Fatal(err)
	}
	rep := h.run(r)

	if rep.Stats.Created != 1 {
		t.Fatalf("created %d, want 1", rep.Stats.Created)
	}
	if got := h.blockersOf(10); !equalStrings(got, ids(11, 12)) {
		t.Fatalf("blockers of the new P = %v, want [S1 S2]", got)
	}
	if !h.placed(11) || !h.placed(12) {
		t.Fatal("the flags of the subtasks were not set again")
	}
}

// A change of `parentId` in WEEEK after the creation does not rebuild the
// link: the old parent keeps the subtask, the new one does not get it.
func TestBlockers_AChangeOfParentIdAfterTheCreationDoesNotRebuildTheLink(t *testing.T) {
	h := newImportHarness(t, open(10), open(15), sub(11, 10))
	r := h.reconciler()
	h.pass(r)
	h.w.OperatorVanish(11)
	h.w.AddTask(sub(11, 15))
	fp := h.fingerprint()
	h.run(r)

	if h.fingerprint() != fp {
		t.Fatal("the pass rebuilt something after a change of parentId")
	}
	if got := h.blockersOf(10); !equalStrings(got, ids(11)) {
		t.Errorf("blockers of the old parent = %v, want [S]", got)
	}
	if got := h.blockersOf(15); len(got) != 0 {
		t.Errorf("blockers of the new parent = %v, want none", got)
	}
	if c := h.cardOf(11); c.BoardLink.ParentTaskID != 10 {
		t.Errorf("parent_task_id = %d, want 10 (the value of the creation)", c.BoardLink.ParentTaskID)
	}
}

// The cards created before a refusal of the board are linked all the same: the
// pass is an error, the placing runs after it, and the next pass completes
// the list.
func TestBlockers_ARefusedCreationDoesNotPutOffTheLinksOfWhatWasCreated(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10), sub(12, 10), sub(13, 10))
	rb := h.recorded()
	rb.failCreateAt = 3 // P and S1 are created, S2 is refused
	r := h.reconciler()
	rep := h.pass(r)

	if rep.Status != StatusError || rep.Class != ClassNativeBoardFailed || rep.Stats.Created != 2 {
		t.Fatalf("status %s class %s created %d", rep.Status, rep.Class, rep.Stats.Created)
	}
	if got := h.blockersOf(10); !equalStrings(got, ids(11)) || !h.placed(11) {
		t.Fatalf("after the refusal: blockers of P %v, flag of S1 %v", got, h.placed(11))
	}

	rb.failCreateAt = 0
	rep = h.later(r)
	if rep.Status != StatusOK || rep.Stats.Created != 2 {
		t.Fatalf("the pass after: status %s created %d", rep.Status, rep.Stats.Created)
	}
	if got := h.blockersOf(10); !equalStrings(got, ids(11, 12, 13)) {
		t.Fatalf("blockers of P = %v, want [S1 S2 S3]", got)
	}
}

// A break between the write of the blocker and the flag: the next pass sets the
// flag and does not write the parent.
func TestBlockers_ABreakBetweenTheBlockerAndTheFlagCostsOnlyTheFlag(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10))
	for _, task := range []struct{ id, parent int64 }{{10, 0}, {11, 10}} {
		if _, err := h.board.Create(native.Issue{
			ID: CardID(teamKey, bid, task.id), Title: "card", State: "inbox",
			BoardLink: &native.BoardLink{Kind: "weeek", BoardID: bid, TaskID: task.id, State: "inbox", ColumnID: colTodo, ParentTaskID: task.parent},
		}); err != nil {
			t.Fatal(err)
		}
	}
	h.setBlockers(10, ids(11))
	rb := h.recorded()
	h.pass(h.reconciler())

	if want := []string{"update:" + CardID(teamKey, bid, 11)}; !equalStrings(rb.ops, want) {
		t.Fatalf("writes %v, want only the flag of S1", rb.ops)
	}
	if !h.placed(11) || !equalStrings(h.blockersOf(10), ids(11)) {
		t.Fatalf("flag %v, blockers %v", h.placed(11), h.blockersOf(10))
	}
}

// A card that is gone between the read and the write is not an error: the
// group is skipped and the next pass decides again.
func TestBlockers_AParentCardGoneBeforeTheWriteIsNotAnError(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10))
	rb := h.recorded()
	// The operator deletes the parent right after the creation of S1.
	rb.afterCreate = func(n int) {
		if n == 2 {
			if err := h.board.Delete(CardID(teamKey, bid, 10)); err != nil {
				t.Fatal(err)
			}
		}
	}
	r := h.reconciler()
	rep := h.pass(r)

	if rep.Status != StatusOK || rep.Stats.Created != 2 {
		t.Fatalf("status %s created %d", rep.Status, rep.Stats.Created)
	}
	if h.placed(11) {
		t.Fatal("the flag was set for a link that was not placed")
	}
	// The next pass creates the parent anew and places the link.
	rb.afterCreate = nil
	h.run(r)
	if got := h.blockersOf(10); !equalStrings(got, ids(11)) || !h.placed(11) {
		t.Fatalf("blockers %v, flag %v", got, h.placed(11))
	}
}

// A refusal of the board at the write of the blockers is the error of the pass
// of the class native_board_failed and stops the placing.
func TestBlockers_AnOtherRefusalOfTheBoardAtTheWriteOfBlockersIsAnErrorOfThePass(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10))
	h.native = &failBlockers{BoardStore: h.board}
	rep := h.pass(h.reconciler())

	if rep.Status != StatusError || rep.Class != ClassNativeBoardFailed {
		t.Fatalf("status %s class %s", rep.Status, rep.Class)
	}
	if b := h.get(); b.LastError == nil || strings.Contains(b.LastError.Message, "/secret") {
		t.Fatalf("last error: %+v", b.LastError)
	}
	if h.placed(11) {
		t.Fatal("the flag was set though the blocker was refused")
	}
}

// failBlockers refuses every write of blockers.
type failBlockers struct{ native.BoardStore }

func (f *failBlockers) Update(id string, p native.Patch) (*native.Issue, error) {
	if p.Blockers != nil {
		return nil, fmt.Errorf(`disk is full: /secret/path/cards`)
	}
	return f.BoardStore.Update(id, p)
}

// A cycle the operator closed between the check and the write is refused by the
// board: nothing is flagged and nothing is shown, the next pass checks again.
func TestBlockers_ACycleClosedBetweenTheCheckAndTheWriteIsRetriedNotMarked(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10))
	h.native = &racingCycle{BoardStore: h.board, h: h}
	r := h.reconciler()
	rep := h.pass(r)

	if rep.Status != StatusOK {
		t.Fatalf("status %s: a lost race is not an error", rep.Status)
	}
	if h.placed(11) || len(h.blockersOf(10)) != 0 {
		t.Fatal("something was placed over a cycle")
	}
	if h.get().LastPass.BlockerSkips != nil {
		t.Fatal("a refused write is not shown as a skip")
	}
}

// racingCycle makes S1 depend on P right before the first write of P's blockers.
type racingCycle struct {
	native.BoardStore
	h    *harness
	done bool
}

func (r *racingCycle) Update(id string, p native.Patch) (*native.Issue, error) {
	if p.Blockers != nil && !r.done {
		r.done = true
		b := ids(10)
		if _, err := r.BoardStore.Update(CardID(teamKey, bid, 11), native.Patch{Blockers: &b}); err != nil {
			return nil, err
		}
	}
	return r.BoardStore.Update(id, p)
}
