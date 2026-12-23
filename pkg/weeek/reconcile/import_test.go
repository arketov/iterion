package reconcile

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П of the import (task-import spec): the pass with the steps P4 and P5
// over the real local store of the native board, the real client and the fake
// WEEEK server. The tasks of the fake are synthetic.

const (
	boardB = int64(21)
	colB   = int64(110)
	colB2  = int64(111)
	// colNoRule is a column of the first board no rule names.
	colNoRule = int64(106)
)

// newImportHarness is a world whose board has exactly the given tasks, with
// the import steps in the pass.
func newImportHarness(t *testing.T, tasks ...weeektest.TaskSpec) *harness {
	t.Helper()
	h := newHarness(t)
	for _, id := range []int64{5001, 5002, 5003} {
		h.w.OperatorVanish(id)
	}
	for _, ts := range tasks {
		h.w.AddTask(ts)
	}
	h.steps = ImportSteps()
	return h
}

// open is an open task of the board in the column "Todo".
func open(id int64) weeektest.TaskSpec {
	return weeektest.TaskSpec{
		ID: id, Title: fmt.Sprintf("Task %d", id), Description: fmt.Sprintf("Description of task %d", id),
		Places: []weeektest.Place{{Board: bid, Column: colTodo}},
	}
}

// completed is a task completed in WEEEK.
func completed(id int64) weeektest.TaskSpec {
	s := open(id)
	s.Completed = true
	return s
}

// sub is an open subtask of the task parent.
func sub(id, parent int64) weeektest.TaskSpec {
	s := open(id)
	s.ParentID = parent
	return s
}

// run is one pass a few minutes after the previous one.
func (h *harness) run(r *Reconciler) Report {
	h.t.Helper()
	h.clock.Advance(3 * time.Minute)
	return h.pass(r)
}

// later is one pass long after the previous one: the pause of an error is over.
func (h *harness) later(r *Reconciler) Report {
	h.t.Helper()
	h.clock.Advance(time.Hour)
	return h.pass(r)
}

// cardOf is the card of a task, nil when there is none.
func (h *harness) cardOf(task int64) *native.Issue {
	h.t.Helper()
	c, err := h.board.Get(CardID(teamKey, task))
	if err != nil {
		return nil
	}
	return c
}

// linked are the cards that carry a link, by task.
func (h *harness) linked() []*native.Issue {
	h.t.Helper()
	cards, err := h.board.List(native.ListFilter{})
	if err != nil {
		h.t.Fatalf("list: %v", err)
	}
	var out []*native.Issue
	for _, c := range cards {
		if c.BoardLink != nil {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].BoardLink.TaskID < out[j].BoardLink.TaskID })
	return out
}

// setImportState changes the state of every import rule the way the operator
// does.
func (h *harness) setImportState(state string) {
	h.t.Helper()
	s := binding.SettingsOf(h.get())
	for i := range s.ImportRules {
		s.ImportRules[i].State = state
	}
	if _, err := h.store.UpdateSettings(ctx, teamKey, s); err != nil {
		h.t.Fatalf("update settings: %v", err)
	}
}

// taskListRequests is the number of requests of the task list the server saw.
func (h *harness) taskListRequests() int {
	n := 0
	for _, e := range h.w.Log() {
		if e.Path == "/tm/tasks" {
			n++
		}
	}
	return n
}

// recBoard records the writes of the pass to the native board and can refuse or
// hook the creation of a card.
type recBoard struct {
	native.BoardStore
	ops []string
	// failCreateAt refuses the creation with this ordinal (from 1); 0 never.
	failCreateAt int
	creates      int
	// afterCreate runs after the creation with the ordinal n.
	afterCreate func(n int)
}

func (r *recBoard) Create(in native.Issue) (*native.Issue, error) {
	r.creates++
	if r.failCreateAt == r.creates {
		return nil, errors.New(`disk is full: /secret/path/cards`)
	}
	c, err := r.BoardStore.Create(in)
	if err == nil {
		r.ops = append(r.ops, "create:"+in.ID)
		if r.afterCreate != nil {
			r.afterCreate(r.creates)
		}
	}
	return c, err
}

func (r *recBoard) Update(id string, p native.Patch) (*native.Issue, error) {
	c, err := r.BoardStore.Update(id, p)
	if err == nil {
		r.ops = append(r.ops, "update:"+id)
	}
	return c, err
}

func (h *harness) recorded() *recBoard {
	rb := &recBoard{BoardStore: h.board}
	h.native = rb
	return rb
}

func ids(task ...int64) []string {
	out := make([]string, len(task))
	for i, id := range task {
		out[i] = CardID(teamKey, id)
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The formula and the namespace are a stored data format: the values below
// were computed independently of the code (RFC 4122 version 5). ФТ-21: the
// board takes no part.
func TestCardID_IsTheUUIDv5OfTheKeyAndTheTask(t *testing.T) {
	for _, c := range []struct {
		key  string
		task int64
		want string
	}{
		{"local", 5001, "native:e209e008-e45e-5a3b-9c6b-5ffd53274622"},
		{"team-1", 5001, "native:466838e9-f282-5202-b10a-c440dc35118f"},
		{"team-1", 5002, "native:05553012-b158-52e5-96a4-5314ccee64a6"},
		{"team-2", 5001, "native:de172c0c-7f33-5998-85a2-9e870bdbf27a"},
		{"team-1", 9007199254740991, "native:430bc4e6-2feb-581f-b735-f18626120ed2"},
	} {
		if got := CardID(c.key, c.task); got != c.want {
			t.Errorf("CardID(%q, %d) = %s, want %s", c.key, c.task, got, c.want)
		}
	}
}

// ФТ-5, first line: 5 open and 3 completed tasks give exactly 5 cards in the
// entry state; ФТ-13: no labels, no trust stamp; the card is created with its
// link in one write.
func TestImport_FiveOpenAndThreeCompletedTasksGiveExactlyFiveCardsInInbox(t *testing.T) {
	h := newImportHarness(t, open(1), open(2), open(3), open(4), open(5), completed(6), completed(7), completed(8))
	rep := h.pass(h.reconciler())

	if rep.Status != StatusOK || rep.Stats.Created != 5 {
		t.Fatalf("status %s, created %d, err %v", rep.Status, rep.Stats.Created, rep.Err)
	}
	if rep.Stats.Cards != 2 {
		t.Fatalf("P4 counted %d cards, the board had its own two", rep.Stats.Cards)
	}
	inbox, err := h.board.List(native.ListFilter{States: []string{"inbox"}})
	if err != nil || len(inbox) != 5 {
		t.Fatalf("%d cards in inbox (%v), want exactly 5", len(inbox), err)
	}
	for id := int64(1); id <= 5; id++ {
		c := h.cardOf(id)
		if c == nil {
			t.Fatalf("no card of task %d", id)
		}
		want := &native.BoardLink{Kind: "weeek", BoardID: bid, TaskID: id, State: "inbox", ColumnID: colTodo}
		if c.Title != fmt.Sprintf("Task %d", id) || c.Body != fmt.Sprintf("Description of task %d", id) || c.State != "inbox" {
			t.Errorf("card of task %d: %+v", id, c)
		}
		if !c.BoardLink.Equal(want) {
			t.Errorf("link of task %d = %+v, want %+v", id, c.BoardLink, want)
		}
		if len(c.Labels) != 0 || len(c.Blockers) != 0 || c.ParentID != "" || c.Assignee != "" || c.Priority != 0 ||
			c.StateReason != "" || c.External != nil || len(c.BotArgs) != 0 {
			t.Errorf("card of task %d carries more than the spec gives it: %+v", id, c)
		}
	}
	for id := int64(6); id <= 8; id++ {
		if h.cardOf(id) != nil {
			t.Errorf("a completed task %d got a card", id)
		}
	}
	if b := h.get(); b.LastPass == nil || b.LastPass.Counters.Created != 5 {
		t.Fatalf("last pass: %+v", b.LastPass)
	}
}

// ФТ-13, row 2: the card has no label at all: neither WEEEK's, nor a trust
// stamp, nor a mark of the source.
func TestImport_ACardHasNoLabelsNeitherATrustStampNorAMarkOfTheSource(t *testing.T) {
	h := newImportHarness(t, open(1), open(2))
	h.pass(h.reconciler())
	for _, c := range h.linked() {
		if c.Labels != nil && len(c.Labels) != 0 {
			t.Errorf("card %s has labels %v", c.ID, c.Labels)
		}
	}
	usage, err := h.board.AggregateLabels()
	if err != nil || len(usage) != 0 {
		t.Fatalf("the board's label vocabulary after the import: %v (%v)", usage, err)
	}
}

// The title is the task's title without the spaces at its ends, "WEEEK #id"
// when nothing is left; the description is copied as it is.
func TestImport_TitleIsTrimmedEmptyTitleGetsTheNumberAndTheDescriptionIsCopiedAsIs(t *testing.T) {
	a := open(1)
	a.Title = "  Fix <b>the</b> build \t"
	a.Description = "  <p>Line one</p>\n\n  line two  "
	b := open(2)
	b.Title = " \t "
	b.Description = ""
	c := open(3)
	c.Title = "Fix <b>the</b> build"
	h := newImportHarness(t, a, b, c)
	h.pass(h.reconciler())

	if got := h.cardOf(1); got.Title != "Fix <b>the</b> build" || got.Body != "  <p>Line one</p>\n\n  line two  " {
		t.Errorf("card 1: title %q body %q", got.Title, got.Body)
	}
	if got := h.cardOf(2); got.Title != "WEEEK #2" || got.Body != "" {
		t.Errorf("card 2: title %q body %q", got.Title, got.Body)
	}
	// Two tasks with one title are two cards.
	if h.cardOf(3) == nil || h.cardOf(3).ID == h.cardOf(1).ID || h.cardOf(3).Title != h.cardOf(1).Title {
		t.Errorf("the second card with the same title: %+v", h.cardOf(3))
	}
}

// ФТ-5, second line (and ФТ-17.2): the pass over an unchanged state writes
// nothing to the native board and nothing to WEEEK, many times.
func TestImport_APassOverAnUnchangedStateWritesNothingAnywhere(t *testing.T) {
	h := newImportHarness(t, open(1), open(2), sub(3, 1), completed(4))
	rb := h.recorded()
	r := h.reconciler()
	first := h.pass(r)
	if first.Stats.Created != 3 {
		t.Fatalf("the first pass created %d, want 3", first.Stats.Created)
	}
	before, writes := h.fingerprint(), len(rb.ops)

	for i := 0; i < 20; i++ {
		rep := h.run(r)
		if rep.Status != StatusOK || rep.Stats.Created != 0 {
			t.Fatalf("pass %d: status %s created %d", i+2, rep.Status, rep.Stats.Created)
		}
		if rep.Requests.Write != 0 {
			t.Fatalf("pass %d wrote to WEEEK", i+2)
		}
		if got := h.fingerprint(); got != before {
			t.Fatalf("pass %d changed the native board:\n before %s\n after  %s", i+2, before, got)
		}
		if len(rb.ops) != writes {
			t.Fatalf("pass %d made %d writes to the board", i+2, len(rb.ops)-writes)
		}
		if b := h.get(); b.LastPass.Counters.Created != 0 {
			t.Fatalf("pass %d recorded created=%d", i+2, b.LastPass.Counters.Created)
		}
	}
	if _, _, w := h.requests(); w != 0 {
		t.Fatalf("the server saw %d writes", w)
	}
}

// ФТ-5, third line: a change of the state of the rules between passes applies
// only to the cards created after it.
func TestImport_AChangeOfTheStateOfARuleBetweenPassesAppliesOnlyToNewCards(t *testing.T) {
	h := newImportHarness(t, open(1), open(2))
	r := h.reconciler()
	h.pass(r)
	for _, id := range []int64{1, 2} {
		if c := h.cardOf(id); c == nil || c.State != "inbox" {
			t.Fatalf("card %d after the first pass: %+v", id, c)
		}
	}
	old1, old2 := h.cardOf(1), h.cardOf(2)

	h.setImportState("backlog")
	h.w.OperatorCreate(open(3))
	rep := h.run(r)
	if rep.Stats.Created != 1 {
		t.Fatalf("created %d, want 1", rep.Stats.Created)
	}
	if c := h.cardOf(3); c == nil || c.State != "backlog" || c.BoardLink.State != "backlog" {
		t.Fatalf("the new card: %+v", c)
	}
	for _, o := range []*native.Issue{old1, old2} {
		now := h.cardOf(o.BoardLink.TaskID)
		if now.State != "inbox" || now.BoardLink.State != "inbox" || !now.UpdatedAt.Equal(o.UpdatedAt) {
			t.Errorf("an existing card moved or was rewritten: %+v", now)
		}
	}
}

// A state of a rule that is not on the native board: no card is created, the
// other work goes on, and the pass is not an error; the next pass after the
// operator picks an existing state creates what has piled up.
func TestImport_ARuleWhoseStateIsNotOnTheBoardCreatesNoCardAndIsNotAnError(t *testing.T) {
	h := newImportHarness(t, open(1), open(2))
	h.setImportState("no_such_state")
	r := h.reconciler()
	rep := h.pass(r)

	if rep.Status != StatusOK || rep.Stats.Created != 0 || len(h.linked()) != 0 {
		t.Fatalf("status %s created %d linked %d err %v", rep.Status, rep.Stats.Created, len(h.linked()), rep.Err)
	}
	h.setImportState("backlog")
	if rep := h.run(r); rep.Stats.Created != 2 {
		t.Fatalf("after the state was chosen: created %d, want 2", rep.Stats.Created)
	}
}

// ФТ-16, first line: 250 open tasks at a page of 100 are three requests of
// the list and exactly 250 cards.
func TestImport_TwoHundredFiftyTasksAtAPageOfHundredAreThreeListRequestsAndExactly250Cards(t *testing.T) {
	h := newImportHarness(t)
	for i := int64(1); i <= 250; i++ {
		h.w.AddTask(open(6000 + i))
	}
	rep := h.pass(h.reconciler())

	if rep.Status != StatusOK || rep.Stats.Created != 250 {
		t.Fatalf("status %s created %d err %v", rep.Status, rep.Stats.Created, rep.Err)
	}
	if n := h.taskListRequests(); n != 3 {
		t.Fatalf("%d requests of the task list, want 3", n)
	}
	if rep.Requests.Total() != 6 || rep.Requests.Write != 0 {
		t.Fatalf("requests of the pass: %+v, want three lists of the structure and three pages, no write", rep.Requests)
	}
	if n := len(h.linked()); n != 250 {
		t.Fatalf("%d cards with a link, want 250", n)
	}
}

// ФТ-16, second line: a cut, a body that is not JSON and a 500 on the second
// page leave the import with 0 cards created, and the pages read before the
// failure are not used; the next pass reads everything again. In v2 the failed
// board is an item of a `partial` pass, not an error of the pass.
func TestImport_AFailureOfAnyPageCreatesNoCardAndThePassAfterItCreatesAll(t *testing.T) {
	for name, action := range map[string]weeektest.Action{
		"cut":      weeektest.Abort(-1),
		"not JSON": weeektest.Respond(200, `this is not json`),
		"500":      weeektest.Respond(500, ``),
	} {
		t.Run(name, func(t *testing.T) {
			h := newImportHarness(t)
			for i := int64(1); i <= 150; i++ {
				h.w.AddTask(open(6000 + i))
			}
			rule := h.w.AddRule(weeektest.Rule{Path: "/tm/tasks", Nth: 2, Times: 50, Action: action})
			r := h.reconciler()
			before := h.fingerprint()
			rep := h.pass(r)

			if rep.Status != StatusPartial || rep.Stats.Created != 0 {
				t.Fatalf("status %s created %d", rep.Status, rep.Stats.Created)
			}
			if len(h.linked()) != 0 || h.fingerprint() != before {
				t.Fatal("the native board changed after a failed page")
			}
			b := h.get()
			if b.LastPass == nil || b.LastPass.Counters.Created != 0 || b.LastPass.Outcome != binding.OutcomePartial {
				t.Fatalf("last pass: %+v", b.LastPass)
			}
			if f := b.LastPass.Failures; len(f) != 1 || f[0].Kind != binding.FailureBoard || f[0].Operation != OpReadBoardTasks {
				t.Fatalf("failures: %+v", f)
			}

			h.w.CancelRule(rule)
			if rep := h.later(r); rep.Status != StatusOK || rep.Stats.Created != 150 {
				t.Fatalf("the pass after: status %s created %d", rep.Status, rep.Stats.Created)
			}
		})
	}
}

// ФТ-17, first line: 5 open tasks, two of them subtasks, are 5 cards in the
// entry state; a completed subtask gets none; the parent is another card, and
// the card has no `parent_id`.
func TestImport_SubtasksAreOrdinaryCardsAndACompletedSubtaskGetsNone(t *testing.T) {
	h := newImportHarness(t, open(10), open(11), open(12), sub(13, 10), sub(14, 10), func() weeektest.TaskSpec {
		s := sub(15, 10)
		s.Completed = true
		return s
	}())
	rep := h.pass(h.reconciler())

	if rep.Stats.Created != 5 {
		t.Fatalf("created %d, want 5", rep.Stats.Created)
	}
	inbox, _ := h.board.List(native.ListFilter{States: []string{"inbox"}})
	if len(inbox) != 5 {
		t.Fatalf("%d cards in inbox, want 5", len(inbox))
	}
	if h.cardOf(15) != nil {
		t.Fatal("a completed subtask got a card")
	}
	for _, id := range []int64{13, 14} {
		c := h.cardOf(id)
		if c.BoardLink.ParentTaskID != 10 || c.ParentID != "" || len(c.Blockers) != 0 || !c.BoardLink.BlockerPlaced {
			t.Errorf("subtask %d: parent_task_id %d, parent_id %q, blockers %v, placed %v",
				id, c.BoardLink.ParentTaskID, c.ParentID, c.Blockers, c.BoardLink.BlockerPlaced)
		}
	}
	// The parent is another card; its subtasks block it (ФТ-19), the completed
	// one has no card and so no blocker.
	if p := h.cardOf(10); p.BoardLink.ParentTaskID != 0 || p.ParentID != "" || !equalStrings(p.Blockers, ids(13, 14)) {
		t.Errorf("the parent: %+v", p)
	}
}

// The order of creation: a subtask after its parent when both are created, the
// rest by ascending task identifier.
func TestImport_ACardOfAParentIsCreatedBeforeTheCardsOfItsSubtasks(t *testing.T) {
	h := newImportHarness(t, sub(10, 20), open(15), open(20), sub(25, 20))
	rb := h.recorded()
	h.pass(h.reconciler())

	want := make([]string, 0, 7)
	for _, id := range ids(20, 10, 15, 25) {
		want = append(want, "create:"+id)
	}
	// After the creation: the blockers of the parent in one write, then the flag
	// of each of its subtasks.
	for _, id := range ids(20, 10, 25) {
		want = append(want, "update:"+id)
	}
	if !equalStrings(rb.ops, want) {
		t.Fatalf("order of creation:\n got  %v\n want %v", rb.ops, want)
	}
}

func TestCreationOrder_ParentsFirstThenAscendingAndACycleGoesByAscendingIdentifier(t *testing.T) {
	task := func(id, parent int64) client.Task { return client.Task{ID: id, ParentID: parent} }
	for name, c := range map[string]struct {
		in   []client.Task
		want []int64
	}{
		"independent tasks by ascending identifier": {[]client.Task{task(9, 0), task(3, 0), task(7, 0)}, []int64{3, 7, 9}},
		"parent with a larger identifier first":     {[]client.Task{task(1, 5), task(5, 0), task(2, 0)}, []int64{5, 1, 2}},
		"a chain":                                   {[]client.Task{task(1, 2), task(2, 3), task(3, 0)}, []int64{3, 2, 1}},
		"a parent that is not created":              {[]client.Task{task(4, 99), task(2, 99)}, []int64{2, 4}},
		"a cycle of two with a subtask":             {[]client.Task{task(7, 5), task(6, 5), task(5, 6), task(3, 0)}, []int64{3, 5, 6, 7}},
		"a task that is its own parent":             {[]client.Task{task(9, 9), task(8, 0)}, []int64{8, 9}},
	} {
		got := creationOrder(c.in)
		var ids []int64
		for _, g := range got {
			ids = append(ids, g.ID)
		}
		if fmt.Sprint(ids) != fmt.Sprint(c.want) {
			t.Errorf("%s: got %v, want %v", name, ids, c.want)
		}
	}
}

// A task in a column no rule names and a task without a column match no rule
// and get no card (ФТ-2); the card of the others carries the column its task is
// in.
func TestImport_ATaskInAColumnOfNoRuleOrWithoutAColumnGetsNoCard(t *testing.T) {
	noCol := open(2)
	noCol.Places = []weeektest.Place{{Board: bid, Column: 0}}
	done := open(3)
	done.Places = []weeektest.Place{{Board: bid, Column: colDone}}
	unruled := open(4)
	unruled.Places = []weeektest.Place{{Board: bid, Column: colNoRule}}
	h := newImportHarness(t, open(1), noCol, done, unruled)
	h.w.AddColumn(weeektest.ColumnSpec{ID: colNoRule, BoardID: bid, Name: "Misc"})
	rep := h.pass(h.reconciler())

	requireStatus(t, rep, StatusOK)
	if rep.Stats.Created != 2 || rep.Stats.Import.RuleMiss != 2 {
		t.Fatalf("created %d, import %+v", rep.Stats.Created, rep.Stats.Import)
	}
	for id, col := range map[int64]int64{1: colTodo, 3: colDone} {
		c := h.cardOf(id)
		if c == nil || c.BoardLink.ColumnID != col || c.State != "inbox" {
			t.Errorf("task %d: %+v", id, c)
		}
	}
	h.requireNoCard(2, 4)
}

// ФТ-11 and the classes: a deleted task gets no card, and neither a deleted
// nor a vanished task changes the card it has; the task that comes back is
// synchronised again and is not duplicated.
func TestImport_DeletedAndVanishedTasksLeaveTheirCardsAloneAndAReturnedTaskIsNotDuplicated(t *testing.T) {
	deleted := open(3)
	deleted.Deleted = true
	h := newImportHarness(t, open(1), open(2), deleted)
	rb := h.recorded()
	r := h.reconciler()
	h.pass(r)
	if len(h.linked()) != 2 || h.cardOf(3) != nil {
		t.Fatalf("the first pass: %d linked, card of the deleted task %+v", len(h.linked()), h.cardOf(3))
	}

	h.w.OperatorDelete(1)
	h.w.OperatorVanish(2)
	before, ops := h.fingerprint(), len(rb.ops)
	rep := h.run(r)
	if rep.Status != StatusOK || rep.Class != "" || rep.Stats.Errors != 0 {
		t.Fatalf("a deleted and a vanished task: status %s class %q", rep.Status, rep.Class)
	}
	if h.fingerprint() != before || len(rb.ops) != ops {
		t.Fatal("a deleted or vanished task changed the native board")
	}

	h.w.OperatorRestore(1)
	h.w.AddTask(open(2))
	if rep := h.run(r); rep.Stats.Created != 0 || len(h.linked()) != 2 {
		t.Fatalf("returned tasks: created %d, %d linked", rep.Stats.Created, len(h.linked()))
	}
}

// A task completed before it ever got a card stays without one until it is
// open again; then it is created.
func TestImport_ACompletedTaskGetsACardOnlyWhenItIsOpenAgain(t *testing.T) {
	h := newImportHarness(t, completed(1))
	r := h.reconciler()
	h.pass(r)
	if h.cardOf(1) != nil {
		t.Fatal("a completed task got a card")
	}
	h.w.OperatorUncomplete(1)
	if rep := h.run(r); rep.Stats.Created != 1 || h.cardOf(1) == nil {
		t.Fatalf("created %d", rep.Stats.Created)
	}
}

// The card the operator deleted comes back while the task is open, with the
// same identifier and the entry state; for a completed or deleted task it does
// not.
func TestImport_ACardTheOperatorDeletedComesBackWhileTheTaskIsOpen(t *testing.T) {
	h := newImportHarness(t, open(1), open(2), open(3))
	r := h.reconciler()
	h.pass(r)
	id := CardID(teamKey, 1)
	if err := h.board.Delete(id); err != nil {
		t.Fatal(err)
	}
	if err := h.board.Delete(CardID(teamKey, 2)); err != nil {
		t.Fatal(err)
	}
	h.w.OperatorComplete(2)
	if err := h.board.Delete(CardID(teamKey, 3)); err != nil {
		t.Fatal(err)
	}
	h.w.OperatorDelete(3)

	rep := h.run(r)
	if rep.Stats.Created != 1 {
		t.Fatalf("created %d, want 1", rep.Stats.Created)
	}
	if c, err := h.board.Get(id); err != nil || c.State != "inbox" || c.BoardLink == nil {
		t.Fatalf("the card of task 1 after the return: %+v (%v)", c, err)
	}
	if h.cardOf(2) != nil || h.cardOf(3) != nil {
		t.Fatal("a card of a completed or deleted task came back")
	}
}

// A lost link: the card with the computed identifier and no link is the
// card of the task, not a stranger. The link is written again with the
// values seen now, the card does not move, nothing is written to WEEEK, and
// no duplicate is created.
func TestImport_ALostLinkIsRestoredWithoutADuplicateAndWithoutAWriteToWEEEK(t *testing.T) {
	h := newImportHarness(t, open(1), completed(2), func() weeektest.TaskSpec {
		s := sub(3, 1)
		s.Places = []weeektest.Place{{Board: bid, Column: colDone}}
		return s
	}(), func() weeektest.TaskSpec {
		s := open(4)
		s.Deleted = true
		return s
	}())
	for _, c := range []struct {
		task  int64
		state string
	}{{1, "ready"}, {2, "review"}, {3, "inbox"}, {4, "inbox"}} {
		if _, err := h.board.Create(native.Issue{ID: CardID(teamKey, c.task), Title: "kept title", State: c.state}); err != nil {
			t.Fatalf("create a card without a link: %v", err)
		}
	}
	rb := h.recorded()
	before := len(mustCards(t, h.board))
	rep := h.pass(h.reconciler())

	if rep.Status != StatusOK || rep.Stats.Created != 0 {
		t.Fatalf("status %s created %d", rep.Status, rep.Stats.Created)
	}
	if n := len(mustCards(t, h.board)); n != before {
		t.Fatalf("%d cards after, %d before: a duplicate was made", n, before)
	}
	if rep.Requests.Write != 0 {
		t.Fatal("the restore wrote to WEEEK")
	}
	for task, want := range map[int64]*native.BoardLink{
		1: {Kind: "weeek", BoardID: bid, TaskID: 1, State: "ready", ColumnID: colTodo},
		2: {Kind: "weeek", BoardID: bid, TaskID: 2, State: "review", ColumnID: colTodo, Completed: true},
		// The subtask of a restored parent is linked in the same pass: the flag is set.
		3: {Kind: "weeek", BoardID: bid, TaskID: 3, State: "inbox", ColumnID: colDone, ParentTaskID: 1, BlockerPlaced: true},
	} {
		c := h.cardOf(task)
		if !c.BoardLink.Equal(want) {
			t.Errorf("link of task %d = %+v, want %+v", task, c.BoardLink, want)
		}
		if c.State != want.State || c.Title != "kept title" || c.StateReason != "" {
			t.Errorf("the restore touched the card of task %d: %+v", task, c)
		}
	}
	if c := h.cardOf(4); c.BoardLink != nil {
		t.Errorf("a link was written for a deleted task: %+v", c.BoardLink)
	}
	for _, op := range rb.ops {
		if !strings.HasPrefix(op, "update:") {
			t.Errorf("the restore made %s", op)
		}
	}
	// Three restored links, then the blocker of the parent and the flag of its
	// subtask.
	if len(rb.ops) != 5 {
		t.Errorf("%d writes, want 5 (three restored links, a blocker, a flag)", len(rb.ops))
	}
	if p := h.cardOf(1); !equalStrings(p.Blockers, ids(3)) {
		t.Errorf("blockers of the restored parent: %v", p.Blockers)
	}
}

func mustCards(t *testing.T, b native.BoardStore) []*native.Issue {
	t.Helper()
	l, err := b.List(native.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// A card with the computed identifier whose link is of another kind or names
// another task is not active: it is not touched, no duplicate is created, and
// the log carries a warning. The board of a link takes no part in this.
func TestImport_ACardWithAForeignLinkOnAComputedIdentifierIsSkippedWithAWarning(t *testing.T) {
	h := newImportHarness(t, open(1), open(2))
	for task, link := range map[int64]*native.BoardLink{
		1: {Kind: "other", BoardID: bid, TaskID: 1, State: "inbox"},
		2: {Kind: "weeek", BoardID: bid, TaskID: 99, State: "inbox"},
	} {
		if _, err := h.board.Create(native.Issue{ID: CardID(teamKey, task), Title: "strange", State: "inbox", BoardLink: link}); err != nil {
			t.Fatal(err)
		}
	}
	before := h.fingerprint()
	rep := h.pass(h.reconciler())

	if rep.Status != StatusOK || rep.Stats.Created != 0 {
		t.Fatalf("status %s created %d", rep.Status, rep.Stats.Created)
	}
	if h.fingerprint() != before {
		t.Fatal("the pass changed a card with a link that is not its own")
	}
	warns := 0
	for _, l := range h.logs.hooked() {
		if strings.Contains(l.msg, "carries a link that is not its own") {
			warns++
		}
	}
	if warns != 2 {
		t.Fatalf("%d warnings, want 2: %s", warns, h.logs.all())
	}
}

// A task the client could not parse is skipped as a whole: no card, a warning
// for each, the other tasks are imported.
func TestImport_AnUnfitTaskIsSkippedWithAWarningAndTheOthersAreImported(t *testing.T) {
	bad := open(2)
	bad.Override = map[string]string{"isCompleted": ""}
	h := newImportHarness(t, open(1), bad)
	rep := h.pass(h.reconciler())

	if rep.Status != StatusOK || rep.Stats.Created != 1 || h.cardOf(1) == nil || h.cardOf(2) != nil {
		t.Fatalf("status %s created %d", rep.Status, rep.Stats.Created)
	}
	found := false
	for _, l := range h.logs.hooked() {
		if strings.Contains(l.msg, "task 2 is skipped as a whole") {
			found = true
			if strings.Contains(l.msg, "Task 2") || strings.Contains(l.msg, "Description") {
				t.Errorf("the warning carries the text of the task: %s", l.msg)
			}
		}
	}
	if !found {
		t.Fatalf("no warning for the unfit task: %s", h.logs.all())
	}
}

// The flags of the subtasks of a parent whose card is created anew are dropped
// first and only then the parent's card is created; the flags of other
// subtasks stay.
func TestImport_TheFlagsOfTheSubtasksOfARecreatedParentAreDroppedBeforeItsCardIsCreated(t *testing.T) {
	h := newImportHarness(t, open(10), sub(11, 10), sub(12, 10), sub(13, 99), sub(14, 10))
	mk := func(task, parent int64, placed bool) {
		if _, err := h.board.Create(native.Issue{
			ID: CardID(teamKey, task), Title: "sub", State: "inbox",
			BoardLink: &native.BoardLink{Kind: "weeek", BoardID: bid, TaskID: task, State: "inbox", ColumnID: colTodo, ParentTaskID: parent, BlockerPlaced: placed},
		}); err != nil {
			t.Fatal(err)
		}
	}
	mk(11, 10, true)
	mk(12, 10, true)
	mk(13, 99, true) // another parent: stays
	mk(14, 10, false)
	rb := h.recorded()
	rep := h.pass(h.reconciler())

	if rep.Stats.Created != 1 {
		t.Fatalf("created %d, want 1", rep.Stats.Created)
	}
	// The flags drop first, the parent is created, and only then the blockers of
	// the new card are written and the subtasks are flagged again.
	want := []string{
		"update:" + CardID(teamKey, 11), "update:" + CardID(teamKey, 12), "create:" + CardID(teamKey, 10),
		"update:" + CardID(teamKey, 10), "update:" + CardID(teamKey, 11), "update:" + CardID(teamKey, 12), "update:" + CardID(teamKey, 14),
	}
	if !equalStrings(rb.ops, want) {
		t.Fatalf("writes:\n got  %v\n want %v", rb.ops, want)
	}
	if p := h.cardOf(10); !equalStrings(p.Blockers, ids(11, 12, 14)) {
		t.Fatalf("blockers of the recreated parent: %v", p.Blockers)
	}
	// 13 has another parent whose card is not there: it keeps its flag and waits.
	for task, placed := range map[int64]bool{11: true, 12: true, 13: true, 14: true} {
		c := h.cardOf(task)
		if c.BoardLink.BlockerPlaced != placed || c.BoardLink.ParentTaskID == 0 || c.BoardLink.State != "inbox" {
			t.Errorf("link of subtask %d: %+v", task, c.BoardLink)
		}
	}
	// With the parent's card there, the next pass drops nothing.
	n := len(rb.ops)
	h.run(h.reconciler())
	if len(rb.ops) != n {
		t.Fatalf("the pass after wrote %d more", len(rb.ops)-n)
	}
}

// The first refusal of the native board ends the creation: the rest stay
// candidates, the pass is an error of the class native_board_failed with the
// fixed text (the path of the cause goes to the log only), what was created
// stays, and the next pass goes on in the same order.
func TestImport_TheFirstRefusalOfTheBoardEndsTheCreationAndTheNextPassGoesOn(t *testing.T) {
	h := newImportHarness(t, open(1), open(2), open(3), open(4), open(5))
	rb := h.recorded()
	rb.failCreateAt = 3
	r := h.reconciler()
	rep := h.pass(r)

	if rep.Status != StatusError || rep.Class != ClassNativeBoardFailed || rep.Stats.Created != 2 {
		t.Fatalf("status %s class %s created %d", rep.Status, rep.Class, rep.Stats.Created)
	}
	if rb.creates != 3 {
		t.Fatalf("%d creations were tried, want 3 (the first refusal stops the rest)", rb.creates)
	}
	if got := h.linked(); len(got) != 2 || got[0].BoardLink.TaskID != 1 || got[1].BoardLink.TaskID != 2 {
		t.Fatalf("what stayed: %+v", got)
	}
	b := h.get()
	if b.LastError == nil || b.LastError.Class != string(ClassNativeBoardFailed) || strings.Contains(b.LastError.Message, "/secret") {
		t.Fatalf("last error: %+v", b.LastError)
	}
	if b.LastPass.Counters.Created != 2 || b.LastPass.Counters.Errors != 1 {
		t.Fatalf("counters: %+v", b.LastPass.Counters)
	}

	rb.failCreateAt = 0
	rep = h.later(r)
	if rep.Status != StatusOK || rep.Stats.Created != 3 || len(h.linked()) != 5 {
		t.Fatalf("the pass after: status %s created %d, %d linked", rep.Status, rep.Stats.Created, len(h.linked()))
	}
}

// Two replicas (spec, "Две реплики и занятый идентификатор"): a creation
// refused because the card of the computed identifier is there is not an error
// of the pass. The task is skipped, `created` does not count it, nothing of the
// card of the other pass is written over, and the rest of the tasks are
// created; the next pass sees a card with a link.
func TestImport_ACreationRefusedBecauseTheIdentifierIsTakenIsSkippedWithoutAnErrorAndCreatesNoDuplicate(t *testing.T) {
	h := newImportHarness(t, open(1), open(2))
	rb := h.recorded()
	// The other pass wins the creation of task 1 right after our list was read.
	taken := false
	h.native = &takeBefore{recBoard: rb, id: CardID(teamKey, 1), board: h.board, taken: &taken}
	r := h.reconciler()
	rep := h.pass(r)

	if rep.Status != StatusOK || rep.Stats.Created != 1 || rep.Err != nil {
		t.Fatalf("status %s created %d err %v", rep.Status, rep.Stats.Created, rep.Err)
	}
	if c := h.cardOf(1); c == nil || c.Title != "the other pass" {
		t.Fatalf("the card of the other pass was written over: %+v", c)
	}
	if n := len(h.linked()); n != 2 {
		t.Fatalf("%d cards with a link, want 2", n)
	}
	before := h.fingerprint()
	if rep = h.later(r); rep.Status != StatusOK || rep.Stats.Created != 0 || h.fingerprint() != before {
		t.Fatalf("the pass after: status %s created %d", rep.Status, rep.Stats.Created)
	}
}

// takeBefore creates the card of a task behind the pass's back before the
// pass's own first creation.
type takeBefore struct {
	*recBoard
	id    string
	board native.BoardStore
	taken *bool
}

func (b *takeBefore) Create(in native.Issue) (*native.Issue, error) {
	if !*b.taken {
		*b.taken = true
		if _, err := b.board.Create(native.Issue{ID: b.id, Title: "the other pass", State: "inbox", BoardLink: &native.BoardLink{Kind: "weeek", BoardID: bid, TaskID: 1, State: "inbox"}}); err != nil {
			return nil, err
		}
	}
	return b.recBoard.Create(in)
}

// The deadline of the pass is the check of the lease: no write starts after
// it. The pass is cut — an `ok` result, not an error — what was created stays
// and the next pass goes on in the same order.
func TestImport_TheDeadlineOfThePassStopsTheCreationAndTheNextPassGoesOnInTheSameOrder(t *testing.T) {
	h := newImportHarness(t, open(1), open(2), open(3), open(4), open(5))
	rb := h.recorded()
	// After the third creation the clock is past the deadline (4 minutes from
	// the claim) and before the end of the lease (5 minutes).
	rb.afterCreate = func(n int) {
		if n == 3 {
			h.clock.Advance(4*time.Minute + 30*time.Second)
		}
	}
	r := h.reconciler()
	rep := h.pass(r)

	if rep.Status != StatusCut || rep.Stats.Created != 3 || rep.Err != nil {
		t.Fatalf("status %s created %d err %v", rep.Status, rep.Stats.Created, rep.Err)
	}
	if b := h.get(); b.LastPass.Outcome != binding.OutcomeOK || b.LastPass.Counters.Created != 3 || b.FailureStreak != 0 {
		t.Fatalf("record: %+v streak %d", b.LastPass, b.FailureStreak)
	}
	if got := h.linked(); len(got) != 3 || got[2].BoardLink.TaskID != 3 {
		t.Fatalf("what the cut pass created: %+v", got)
	}

	rb.afterCreate = nil
	rep = h.run(r)
	if rep.Status != StatusOK || rep.Stats.Created != 2 || len(h.linked()) != 5 {
		t.Fatalf("the pass after: status %s created %d", rep.Status, rep.Stats.Created)
	}
	if !equalStrings(rb.ops, func() []string {
		var w []string
		for _, id := range ids(1, 2, 3, 4, 5) {
			w = append(w, "create:"+id)
		}
		return w
	}()) {
		t.Fatalf("the order of creation over both passes: %v", rb.ops)
	}
}

// The snapshot is read at the start and the creation comes later: a task
// completed in between gets its card (not a duplicate, not a loss), and the
// import itself does nothing about it in the next pass.
func TestImport_ATaskCompletedAfterTheSnapshotStillGetsItsCard(t *testing.T) {
	h := newImportHarness(t, open(1))
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks", After: func(w *weeektest.World) { w.OperatorComplete(1) }})
	r := h.reconciler()
	rep := h.pass(r)

	if rep.Stats.Created != 1 {
		t.Fatalf("created %d", rep.Stats.Created)
	}
	c := h.cardOf(1)
	if c == nil || c.BoardLink.Completed {
		t.Fatalf("the card: %+v", c)
	}
	before := h.fingerprint()
	if rep := h.run(r); rep.Stats.Created != 0 || h.fingerprint() != before {
		t.Fatalf("the pass after created %d or changed the board", rep.Stats.Created)
	}
}

// ФТ-21: a task keeps its one card whatever board of the project it is read
// on: a task on two boards, a move of tasks to the other board and the way back
// create nothing and leave the cards as they are.
func TestImport_ATaskOnTwoBoardsKeepsOneCardAndAMoveBetweenBoardsMakesNoDuplicates(t *testing.T) {
	h := newImportHarness(t)
	h.w.AddBoard(weeektest.BoardSpec{ID: boardB, ProjectID: pid, Name: "Board B"})
	h.w.AddColumn(weeektest.ColumnSpec{ID: colB, BoardID: boardB, Name: "Todo"})
	h.w.AddColumn(weeektest.ColumnSpec{ID: colB2, BoardID: boardB, Name: "Finished"})
	both := open(1)
	both.Places = []weeektest.Place{{Board: bid, Column: colTodo}, {Board: boardB, Column: colB}}
	onlyB := open(2)
	onlyB.Places = []weeektest.Place{{Board: boardB, Column: colB}}
	h.w.AddTask(both)
	h.w.AddTask(onlyB)
	h.w.AddTask(open(3)) // only on A
	r := h.reconciler()

	rep := h.pass(r)
	if rep.Stats.Created != 3 || len(h.linked()) != 3 {
		t.Fatalf("created %d, %d linked: the task on both boards has one card", rep.Stats.Created, len(h.linked()))
	}
	before := h.fingerprint()

	moved := open(3)
	moved.Places = []weeektest.Place{{Board: boardB, Column: colB}}
	h.w.AddTask(moved)
	h.w.AddTask(open(2)) // from B to A
	rep = h.run(r)
	if rep.Status != StatusOK || rep.Stats.Created != 0 || h.fingerprint() != before {
		t.Fatalf("after the moves: status %s created %d", rep.Status, rep.Stats.Created)
	}

	h.w.AddTask(open(3))
	h.w.AddTask(onlyB)
	rep = h.run(r)
	if rep.Status != StatusOK || rep.Stats.Created != 0 || h.fingerprint() != before {
		t.Fatalf("the way back: status %s created %d", rep.Status, rep.Stats.Created)
	}
}

// The import adds no request to WEEEK and writes nothing there: the cost of the
// first pass over N tasks is the structure and ⌈N/100⌉ pages whatever K cards it
// creates. The creation of 1000 cards by the real local store is the part of the
// measure of the first pass that is not the network (НФТ-7): the whole pass fits
// in 120 seconds, and the time is in the log of the test.
func TestImport_FirstPassOverAThousandTasksCosts13RequestsAndCreatesAThousandCards(t *testing.T) {
	if testing.Short() {
		t.Skip("the measure of the first pass: 1000 cards in the real local store")
	}
	h := newImportHarness(t)
	for i := int64(1); i <= 1000; i++ {
		h.w.AddTask(open(10000 + i))
	}
	r := h.reconciler()
	began := time.Now()
	rep := h.pass(r)
	took := time.Since(began)
	t.Logf("first pass over 1000 tasks: %s, %d requests, %d cards created", took, rep.Requests.Total(), rep.Stats.Created)

	if rep.Status != StatusOK || rep.Stats.Created != 1000 {
		t.Fatalf("status %s created %d err %v", rep.Status, rep.Stats.Created, rep.Err)
	}
	if rep.Requests.Total() != 13 || rep.Requests.Write != 0 {
		t.Fatalf("requests: %+v, want 13 reads and no write", rep.Requests)
	}
	if took > 120*time.Second {
		t.Fatalf("the first pass took %s, the budget of НФТ-7 is 120 s", took)
	}
	before := h.fingerprint()
	if rep := h.run(r); rep.Stats.Created != 0 || h.fingerprint() != before {
		t.Fatalf("the second pass created %d or wrote", rep.Stats.Created)
	}
}

// The skips of moves are computed by the status step, not by the import: a pass
// that runs no status step keeps the ones of the record, while the rows are
// computed anew from the whole read.
func TestImport_ThePassKeepsTheSkipsOfTheRecordUntilStatusComputesThem(t *testing.T) {
	h := newImportHarness(t, open(1))
	skip := binding.DegradedSkip{TaskID: 1, ColumnName: "Finished", Reason: binding.SkipColumnAbsent}
	h.seed(binding.Result{Degraded: binding.Replace(binding.Degraded{
		Rows:  []binding.DegradedRow{{List: binding.ListImportRules, State: "inbox", ColumnName: "Gone", Reason: binding.DegradedColumnMissing, Since: t0}},
		Skips: []binding.DegradedSkip{skip},
	})})
	h.clock.Advance(3 * time.Minute)
	requireStatus(t, h.pass(h.reconciler()), StatusOK)

	d := h.get().Degraded
	if d == nil || len(d.Rows) != 0 || len(d.Skips) != 1 || d.Skips[0] != skip {
		t.Fatalf("degraded = %+v, want the skip alone", d)
	}
}

// A P5 that runs without P4 is an error of the pass, not a panic and not a
// write.
func TestImport_P5WithoutP4IsAnInternalErrorOfThePass(t *testing.T) {
	h := newImportHarness(t, open(1))
	h.steps = Steps{P5: stepImport}
	rep := h.pass(h.reconciler())
	if rep.Status != StatusError || rep.Class != ClassInternal || len(h.linked()) != 0 {
		t.Fatalf("status %s class %s", rep.Status, rep.Class)
	}
}
