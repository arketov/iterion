package reconcile

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П of the import of a project (task-import and project-snapshot specs):
// a v2 record — a project, rules by column name, the assignee filter — over the
// real local store of the native board, the real client and the fake WEEEK
// server. The dataset is the one of the examples of the import spec.

const (
	board2 = int64(21)
	board3 = int64(22)

	colAll   = int64(201)
	colBugs  = int64(202)
	colMisc  = int64(203)
	colAll2  = int64(211)
	colBugs2 = int64(212)
	colAll3  = int64(221)

	memberA = "0a0a0a0a-member-a"
	memberB = "0b0b0b0b-member-b"
)

// newProjectHarness is a project of two boards — "All", "Bugs" and "Misc" on
// the first, "All" and "bugs" on the second — with the given tasks, a v2 record
// with the rules "All" → backlog, "Bugs" → inbox, the filter off, and every
// step of the pass.
func newProjectHarness(t *testing.T, change func(*binding.Settings), tasks ...weeektest.TaskSpec) *harness {
	t.Helper()
	h := newHarness(t)
	for _, id := range []int64{5001, 5002, 5003} {
		h.w.OperatorVanish(id)
	}
	h.w.OperatorRemoveColumn(colTodo)
	h.w.OperatorRemoveColumn(colDone)
	h.w.AddBoard(weeektest.BoardSpec{ID: board2, ProjectID: pid, Name: "Board B"})
	for _, c := range []weeektest.ColumnSpec{
		{ID: colAll, BoardID: bid, Name: "All"}, {ID: colBugs, BoardID: bid, Name: "Bugs"},
		{ID: colMisc, BoardID: bid, Name: "Misc"},
		{ID: colAll2, BoardID: board2, Name: "All"}, {ID: colBugs2, BoardID: board2, Name: "bugs"},
	} {
		h.w.AddColumn(c)
	}
	for _, ts := range tasks {
		h.w.AddTask(ts)
	}
	off := false
	h.makeV2(func(s *binding.Settings) {
		s.ImportRules = rules("All", "backlog", "Bugs", "inbox")
		s.AssigneeFilter = &off
		if change != nil {
			change(s)
		}
	})
	h.steps = PassSteps()
	return h
}

// filterOn turns the assignee filter on with the chosen members.
func filterOn(members ...string) func(*binding.Settings) {
	return func(s *binding.Settings) {
		on := true
		s.AssigneeFilter = &on
		s.AssigneeMembers = nil
		for _, id := range members {
			s.AssigneeMembers = append(s.AssigneeMembers, binding.Member{ID: id})
		}
	}
}

// at is a task in the given columns, one of each board it is on.
func at(id int64, assignees []string, columns ...int64) weeektest.TaskSpec {
	s := weeektest.TaskSpec{ID: id, Title: "Task", Assignees: assignees}
	for _, c := range columns {
		board := bid
		switch {
		case c >= colAll3:
			board = board3
		case c >= colAll2:
			board = board2
		}
		s.Places = append(s.Places, weeektest.Place{Board: board, Column: c})
	}
	return s
}

// edit changes the settings of the v2 record between passes.
func (h *harness) edit(change func(*binding.Settings)) {
	h.t.Helper()
	s := binding.SettingsOf(h.get())
	change(&s)
	if _, err := h.store.UpdateSettings(ctx, teamKey, s); err != nil {
		h.t.Fatalf("update settings: %v", err)
	}
}

// requireCard checks the state, the own board and the agreed column of the card
// of a task.
func (h *harness) requireCard(task int64, state string, board, col int64) {
	h.t.Helper()
	c := h.cardOf(task)
	if c == nil {
		h.t.Fatalf("no card of task %d", task)
	}
	l := c.BoardLink
	if c.State != state || l == nil || l.State != state || l.BoardID != board || l.ColumnID != col {
		h.t.Fatalf("card of task %d: state %s link %+v; want state %s board %d column %d", task, c.State, l, state, board, col)
	}
}

func (h *harness) requireNoCard(tasks ...int64) {
	h.t.Helper()
	for _, id := range tasks {
		if c := h.cardOf(id); c != nil {
			h.t.Fatalf("task %d has a card: %+v", id, c)
		}
	}
}

// ФТ-2.1 to ФТ-2.4, ФТ-3.2, ФТ-4.1, ФТ-4.2, ФТ-20.1, ФТ-20.2, НФТ-2: the
// examples of the import spec.
func TestProjectImport_TheExamplesOfTheRulesAndTheFilter(t *testing.T) {
	h := newProjectHarness(t, filterOn(memberA),
		at(1, []string{memberA, memberB}, colAll),
		at(2, []string{memberB}, colAll2),
		at(3, []string{memberA}, colBugs, colAll2),
		at(4, nil, colBugs),
		at(5, []string{memberA}, colBugs2),
		at(6, []string{memberA}, colMisc),
	)
	r := h.reconciler()
	rep := h.pass(r)

	requireStatus(t, rep, StatusOK)
	if rep.Stats.Created != 3 {
		t.Fatalf("created %d, want 3 (tasks 1, 3, 5)", rep.Stats.Created)
	}
	want := ImportStats{Candidates: 6, RuleMiss: 1, FilterMiss: 2}
	if rep.Stats.Import != want {
		t.Fatalf("import = %+v, want %+v", rep.Stats.Import, want)
	}
	h.requireCard(1, "backlog", bid, colAll)
	h.requireCard(3, "backlog", board2, colAll2) // "All" is the first rule
	h.requireCard(5, "inbox", board2, colBugs2)  // "bugs" is "Bugs"
	h.requireNoCard(2, 4, 6)
	if rep.Requests.Write != 0 {
		t.Fatalf("the import wrote to WEEEK: %+v", rep.Requests)
	}

	before := h.fingerprint()
	if rep := h.run(r); rep.Stats.Created != 0 || h.fingerprint() != before {
		t.Fatalf("the second pass created %d or wrote to the board", rep.Stats.Created)
	}

	// Task 4 gets a chosen assignee, task 2 too: one card each. Task 1 loses
	// hers: the card stays and is linked.
	h.w.AddTask(at(4, []string{memberA}, colBugs))
	h.w.AddTask(at(2, []string{memberA, memberB}, colAll2))
	h.w.AddTask(at(1, []string{memberB}, colAll))
	card1 := h.cardOf(1)
	rep = h.run(r)
	if rep.Stats.Created != 2 {
		t.Fatalf("created %d, want 2", rep.Stats.Created)
	}
	h.requireCard(4, "inbox", bid, colBugs)
	h.requireCard(2, "backlog", board2, colAll2)
	if now := h.cardOf(1); !now.UpdatedAt.Equal(card1.UpdatedAt) || !now.BoardLink.Equal(card1.BoardLink) {
		t.Fatalf("the card of a reassigned task changed: %+v", now)
	}
	if n := len(h.linked()); n != 5 {
		t.Fatalf("%d cards, want 5", n)
	}
}

// ФТ-2.3: the order of the rules decides the state and the own board.
func TestProjectImport_TheOrderOfTheRulesDecides(t *testing.T) {
	h := newProjectHarness(t, func(s *binding.Settings) { s.ImportRules = rules("Bugs", "inbox", "All", "backlog") },
		at(3, nil, colBugs, colAll2))
	h.pass(h.reconciler())
	h.requireCard(3, "inbox", bid, colBugs)
}

// ФТ-2.5: an empty list of rules creates no card; the cards that are linked
// stay linked and untouched.
func TestProjectImport_NoRulesCreateNoCardAndLeaveTheLinkedOnes(t *testing.T) {
	h := newProjectHarness(t, nil, at(1, nil, colAll))
	r := h.reconciler()
	h.pass(r)
	before := h.fingerprint()

	h.edit(func(s *binding.Settings) { s.ImportRules = nil })
	h.w.AddTask(at(2, nil, colAll))
	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	if rep.Stats.Created != 0 || h.fingerprint() != before {
		t.Fatalf("created %d or changed the board", rep.Stats.Created)
	}
}

// ФТ-3.2 to ФТ-3.4: {A,B}, {B}, {} with A chosen give one card; nobody chosen
// gives none; with the filter off all three are cards.
func TestProjectImport_TheAssigneeFilter(t *testing.T) {
	for _, c := range []struct {
		name   string
		filter func(*binding.Settings)
		want   []int64
	}{
		{"A is chosen", filterOn(memberA), []int64{1}},
		{"nobody is chosen", filterOn(), nil},
		{"the filter is off", nil, []int64{1, 2, 3}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newProjectHarness(t, c.filter,
				at(1, []string{memberA, memberB}, colAll), at(2, []string{memberB}, colAll), at(3, nil, colAll))
			rep := h.pass(h.reconciler())
			requireStatus(t, rep, StatusOK)
			var got []int64
			for _, card := range h.linked() {
				got = append(got, card.BoardLink.TaskID)
			}
			if !slices.Equal(got, c.want) || rep.Stats.Created != len(c.want) {
				t.Fatalf("cards of %v (created %d), want %v", got, rep.Stats.Created, c.want)
			}
		})
	}
}

// The card is one write of creation with its starting link: the state of the
// rule, the board and the column of the place that won, the parent; no labels,
// no comments, no second write.
func TestProjectImport_ACardIsCreatedInOneWriteWithItsStartingLink(t *testing.T) {
	sub := at(2, nil, colBugs2)
	sub.ParentID = 90 // not in the project
	sub.Title, sub.Description = "  A bug  ", "text"
	h := newProjectHarness(t, nil, sub)
	rb := h.recorded()
	h.pass(h.reconciler())

	if want := []string{"create:" + CardID(teamKey, 2)}; !equalStrings(rb.ops, want) {
		t.Fatalf("writes = %v, want one creation", rb.ops)
	}
	c := h.cardOf(2)
	want := &native.BoardLink{Kind: LinkKind, BoardID: board2, TaskID: 2, State: "inbox", ColumnID: colBugs2, ParentTaskID: 90}
	if c.Title != "A bug" || c.Body != "text" || !c.BoardLink.Equal(want) {
		t.Fatalf("card = %+v link %+v", c, c.BoardLink)
	}
	if len(c.Labels) != 0 || len(c.Comments) != 0 || len(c.Blockers) != 0 || c.ParentID != "" {
		t.Fatalf("the card carries more than the spec gives it: %+v", c)
	}
}

// ФТ-1.2: a board that appears in the project between two passes is imported by
// the next one; the record is not touched by the operator.
func TestProjectImport_ABoardThatAppearsIsImportedWithoutAChangeOfTheSettings(t *testing.T) {
	h := newProjectHarness(t, nil, at(1, nil, colAll))
	r := h.reconciler()
	h.pass(r)
	before := binding.SettingsOf(h.get())

	h.w.AddBoard(weeektest.BoardSpec{ID: board3, ProjectID: pid, Name: "Sprint 2"})
	h.w.AddColumn(weeektest.ColumnSpec{ID: colAll3, BoardID: board3, Name: "All"})
	h.w.AddTask(at(7, nil, colAll3))
	rep := h.run(r)

	if rep.Stats.Created != 1 {
		t.Fatalf("created %d, want 1", rep.Stats.Created)
	}
	h.requireCard(7, "backlog", board3, colAll3)
	if after := binding.SettingsOf(h.get()); !reflect.DeepEqual(before, after) {
		t.Fatalf("the settings changed: %+v -> %+v", before, after)
	}
}

// ФТ-21.2, ФТ-21: a task on two boards is one card; moved to another board of
// the project it keeps that card and its identifier.
func TestProjectImport_ATaskOnTwoBoardsOrMovedToAnotherOneHasOneCard(t *testing.T) {
	h := newProjectHarness(t, nil, at(1, nil, colAll, colAll2), at(2, nil, colAll))
	r := h.reconciler()
	rep := h.pass(r)
	if rep.Stats.Created != 2 || len(h.linked()) != 2 {
		t.Fatalf("created %d, %d linked, want 2 cards", rep.Stats.Created, len(h.linked()))
	}
	h.requireCard(1, "backlog", bid, colAll)
	id := h.cardOf(2).ID

	h.w.AddTask(at(2, nil, colBugs2))
	rep = h.run(r)
	requireStatus(t, rep, StatusOK)
	if rep.Stats.Created != 0 || len(h.linked()) != 2 || h.cardOf(2).ID != id || h.cardOf(2).State != "backlog" {
		t.Fatalf("created %d, %d linked, card %+v", rep.Stats.Created, len(h.linked()), h.cardOf(2))
	}
}

// ФТ-18.2: a new title and description of a task after the creation leave the
// card as it is.
func TestProjectImport_ARenameOfTheTaskAfterTheCreationDoesNotTouchTheCard(t *testing.T) {
	h := newProjectHarness(t, nil, at(1, nil, colAll))
	r := h.reconciler()
	h.pass(r)
	before := h.fingerprint()

	h.w.OperatorRename(1, "Another title")
	if rep := h.run(r); rep.Stats.Created != 0 || h.fingerprint() != before {
		t.Fatalf("the rename reached the card (created %d)", rep.Stats.Created)
	}
}

// A subtask blocks its parent whatever boards the two lie on, and the blocker
// stays when one of them moves; a recreated parent gets it again.
func TestProjectImport_ASubtaskOnAnotherBoardBlocksItsParent(t *testing.T) {
	sub := at(2, nil, colBugs2)
	sub.ParentID = 1
	h := newProjectHarness(t, nil, at(1, nil, colAll), sub)
	r := h.reconciler()
	h.pass(r)

	parentID, subID := CardID(teamKey, 1), CardID(teamKey, 2)
	if got := h.blockersOf(1); !equalStrings(got, []string{subID}) || !h.placed(2) {
		t.Fatalf("blockers of the parent = %v, flag %v", got, h.placed(2))
	}

	moved := at(1, nil, colAll2)
	h.w.AddTask(moved)
	// The status writes the new own board of the parent on its link and nothing
	// else: the card and the blocker stay, and the next pass is at rest.
	if rep := h.run(r); rep.Status != StatusOK {
		t.Fatalf("status %s", rep.Status)
	}
	h.requireCard(1, "backlog", board2, colAll2)
	if got := h.blockersOf(1); !equalStrings(got, []string{subID}) || !h.placed(2) {
		t.Fatalf("after the move of the parent: blockers %v, flag %v", got, h.placed(2))
	}
	before := h.fingerprint()
	if rep := h.run(r); rep.Status != StatusOK || h.fingerprint() != before {
		t.Fatalf("a pass after the move changed the board (%s)", rep.Status)
	}

	if err := h.board.Delete(parentID); err != nil {
		t.Fatalf("delete the parent card: %v", err)
	}
	rep := h.run(r)
	if rep.Stats.Created != 1 {
		t.Fatalf("created %d", rep.Stats.Created)
	}
	if got := h.blockersOf(1); !equalStrings(got, []string{subID}) || !h.placed(2) {
		t.Fatalf("after the parent came back: blockers %v, flag %v", got, h.placed(2))
	}
}

// The link to a parent whose own board cannot be read waits; the first pass
// that reads it places it.
func TestProjectImport_ABlockerOfAParentOnAnUnreadBoardWaits(t *testing.T) {
	h := newProjectHarness(t, nil, at(1, nil, colAll2))
	r := h.reconciler()
	h.pass(r)

	// The parent is seen on board A too, and its own board B cannot be read.
	h.w.AddTask(at(1, nil, colAll2, colMisc))
	sub := at(2, nil, colAll)
	sub.ParentID = 1
	h.w.AddTask(sub)
	failing := h.w.FailBoard(board2, weeektest.Respond(500, ""))
	rep := h.run(r)
	requireStatus(t, rep, StatusPartial)
	if rep.Stats.Created != 1 {
		t.Fatalf("created %d, want the subtask", rep.Stats.Created)
	}
	if got := h.blockersOf(1); len(got) != 0 || h.placed(2) {
		t.Fatalf("a link was placed for a parent nothing is decided about: %v", got)
	}

	for _, rule := range failing {
		h.w.CancelRule(rule)
	}
	h.run(r)
	if got := h.blockersOf(1); !equalStrings(got, []string{CardID(teamKey, 2)}) || !h.placed(2) {
		t.Fatalf("blockers = %v, flag %v", got, h.placed(2))
	}
}

// ФТ-20.1, ФТ-20.6, ФТ-20.7: a renamed column degrades the rows that name it,
// its tasks are not imported and no card is deleted; the name back and the
// degradation is gone and the import goes on.
func TestProjectImport_ARenamedColumnDegradesItsRowsUntilTheNameIsBack(t *testing.T) {
	h := newProjectHarness(t, func(s *binding.Settings) {
		s.StatusMap = []binding.StatusRow{{State: "blocked", ColumnName: "Bugs"}}
	}, at(1, nil, colBugs))
	r := h.reconciler()
	h.pass(r)
	h.requireCard(1, "inbox", bid, colBugs)
	if d := h.get().Degraded; d != nil {
		t.Fatalf("degraded = %+v", d)
	}
	if _, err := h.board.SetState(CardID(teamKey, 1), "blocked"); err != nil {
		t.Fatalf("move the card: %v", err)
	}

	rename := func(name, name2 string) {
		for id, spec := range map[int64]weeektest.ColumnSpec{
			colBugs: {ID: colBugs, BoardID: bid, Name: name}, colBugs2: {ID: colBugs2, BoardID: board2, Name: name2},
		} {
			h.w.OperatorRemoveColumn(id)
			h.w.AddColumn(spec)
		}
	}
	rename("Errors", "Errors")
	h.w.AddTask(at(2, nil, colBugs))
	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	if rep.Stats.Created != 0 || rep.Stats.Import.RuleMiss != 1 || len(h.linked()) != 1 {
		t.Fatalf("created %d, import %+v", rep.Stats.Created, rep.Stats.Import)
	}
	d := h.get().Degraded
	if d == nil || len(d.Rows) != 2 {
		t.Fatalf("degraded = %+v, want the rule and the map row", d)
	}
	rule, status := d.Rows[0], d.Rows[1]
	if rule.List != binding.ListImportRules || rule.ColumnName != "Bugs" || rule.State != "inbox" ||
		rule.Reason != binding.DegradedColumnMissing || rule.Affected != 0 {
		t.Fatalf("rule row = %+v", rule)
	}
	if status.List != binding.ListStatusMap || status.Reason != binding.DegradedColumnMissing || status.Affected != 1 {
		t.Fatalf("status row = %+v", status)
	}

	// The next pass keeps the moment the rows were noticed.
	h.run(r)
	if again := h.get().Degraded; again == nil || !again.Rows[0].Since.Equal(rule.Since) {
		t.Fatalf("since changed: %+v", again)
	}

	rename("Bugs", "bugs")
	rep = h.run(r)
	if rep.Stats.Created != 1 || h.get().Degraded != nil {
		t.Fatalf("after the name is back: created %d, degraded %+v", rep.Stats.Created, h.get().Degraded)
	}
	h.requireCard(2, "inbox", bid, colBugs)
}

// ФТ-20: one rule acts on the columns of its name on every board; two columns
// of one name on one board do not stop the import.
func TestProjectImport_ADuplicateNameOnABoardDoesNotStopTheImport(t *testing.T) {
	const colBugsTwin = int64(204)
	h := newProjectHarness(t, nil)
	h.w.AddColumn(weeektest.ColumnSpec{ID: colBugsTwin, BoardID: bid, Name: "BUGS"})
	h.w.AddTask(at(1, nil, colBugsTwin))
	rep := h.pass(h.reconciler())

	if rep.Stats.Created != 1 || h.get().Degraded != nil {
		t.Fatalf("created %d, degraded %+v", rep.Stats.Created, h.get().Degraded)
	}
	h.requireCard(1, "inbox", bid, colBugsTwin)
}

// The state of the winning rule is not on the native board: the candidate
// waits, the next rule is not taken instead, and the row is degraded with the
// candidates that passed the filter.
func TestProjectImport_ARuleWhoseStateIsGoneLeavesItsCandidatesWaiting(t *testing.T) {
	h := newProjectHarness(t, func(s *binding.Settings) {
		filterOn(memberA)(s)
		s.ImportRules = rules("Bugs", "no_such_state", "All", "backlog")
	}, at(1, []string{memberA}, colBugs, colAll2), at(2, []string{memberB}, colBugs))
	r := h.reconciler()
	rep := h.pass(r)

	requireStatus(t, rep, StatusOK)
	if rep.Stats.Created != 0 || rep.Stats.Import.DeferredState != 1 {
		t.Fatalf("created %d, import %+v", rep.Stats.Created, rep.Stats.Import)
	}
	d := h.get().Degraded
	if d == nil || len(d.Rows) != 1 || d.Rows[0].Reason != binding.DegradedStateMissing || d.Rows[0].Affected != 1 {
		t.Fatalf("degraded = %+v", d)
	}

	h.edit(func(s *binding.Settings) { s.ImportRules = rules("Bugs", "inbox", "All", "backlog") })
	if rep := h.run(r); rep.Stats.Created != 1 {
		t.Fatalf("created %d after the rule was fixed", rep.Stats.Created)
	}
	h.requireCard(1, "inbox", bid, colBugs)
}

// An unread board: its tasks are not candidates, a task also seen on a read
// board is decided by what is read, and the degradation is not recomputed.
func TestProjectImport_AnUnreadBoardGivesNoCandidateAndKeepsTheDegradation(t *testing.T) {
	h := newProjectHarness(t, nil, at(1, nil, colAll2), at(2, nil, colBugs, colAll2))
	seeded := binding.DegradedRow{List: binding.ListImportRules, State: "inbox", ColumnName: "Old", Reason: binding.DegradedColumnMissing, Since: t0}
	h.seed(binding.Result{Degraded: binding.Replace(binding.Degraded{Rows: []binding.DegradedRow{seeded}})})
	h.clock.Advance(3 * time.Minute)
	h.w.FailBoard(board2, weeektest.Respond(500, ""))
	rep := h.pass(h.reconciler())

	requireStatus(t, rep, StatusPartial)
	if rep.Stats.Created != 1 {
		t.Fatalf("created %d, want task 2 only", rep.Stats.Created)
	}
	h.requireCard(2, "inbox", bid, colBugs)
	h.requireNoCard(1)
	if d := h.get().Degraded; d == nil || len(d.Rows) != 1 || d.Rows[0].ColumnName != "Old" {
		t.Fatalf("degraded = %+v, want the block as it was", d)
	}
}

// A lost link is restored on the board of the first rule of the task, without
// the filter, without a duplicate and without a write to WEEEK.
func TestProjectImport_ALostLinkIsRestoredOnTheBoardOfTheFirstRule(t *testing.T) {
	h := newProjectHarness(t, filterOn(memberA), at(1, []string{memberB}, colMisc, colBugs2))
	if _, err := h.board.Create(native.Issue{ID: CardID(teamKey, 1), Title: "kept", State: "ready"}); err != nil {
		t.Fatal(err)
	}
	rep := h.pass(h.reconciler())

	if rep.Status != StatusOK || rep.Stats.Created != 0 || rep.Requests.Write != 0 {
		t.Fatalf("status %s created %d requests %+v", rep.Status, rep.Stats.Created, rep.Requests)
	}
	h.requireCard(1, "ready", board2, colBugs2)
}
