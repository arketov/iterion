package reconcile

import (
	"testing"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// Layer М of the classes of the tasks and of the board of a task
// (project-snapshot spec, "Классы задач" and "Своя доска задачи").

const (
	mBoard1 = int64(1)
	mBoard2 = int64(2)
	mBoard3 = int64(3)
	mLost   = int64(9) // a board in no list
)

// onColumn is a task as a board lists it.
func onColumn(id, col int64) client.Task { return client.Task{ID: id, ColumnID: col} }

// linkedCard is the card of the computed identifier of the task with a link on
// the board.
func linkedCard(task, board int64) *native.Issue {
	return &native.Issue{
		ID:        CardID(teamKey, task),
		BoardLink: &native.BoardLink{Kind: LinkKind, BoardID: board, TaskID: task, State: "inbox"},
	}
}

func TestSurvey_ATaskIsOneRecordWithItsPlacesAndTheFieldsOfTheLowestBoard(t *testing.T) {
	first := client.Task{ID: 1, Title: "from board 1", ColumnID: 11}
	second := client.Task{ID: 1, Title: "from board 2", ColumnID: 22}
	unnamed := []client.Task{onColumn(2, 0), onColumn(3, 99), onColumn(4, 12)}
	sv := surveyProject([]client.BoardSnapshot{
		boardRead(mBoard2, "two", []client.Column{column(22, "Todo")}, second),
		boardRead(mBoard1, "one", []client.Column{column(11, "Bugs"), column(12, "  ")}, append([]client.Task{first, first}, unnamed...)...),
	})

	got := sv.tasks[1]
	if got.task.Title != "from board 1" || len(got.places) != 2 {
		t.Fatalf("task 1 = %+v", got)
	}
	if got.places[0] != (place{board: mBoard1, column: 11, key: binding.NameKey("Bugs")}) ||
		got.places[1] != (place{board: mBoard2, column: 22, key: binding.NameKey("Todo")}) {
		t.Fatalf("places = %+v", got.places)
	}
	// No column, a column the board does not list, a column with an empty name:
	// a place without a name.
	for _, id := range []int64{2, 3, 4} {
		if pl := sv.tasks[id].places; len(pl) != 1 || pl[0].board != mBoard1 || pl[0].key != "" {
			t.Errorf("task %d places = %+v", id, pl)
		}
	}
	if ids := sv.taskIDs(); len(ids) != 4 || ids[0] != 1 || ids[3] != 4 {
		t.Fatalf("ids = %v", ids)
	}
}

func TestSurvey_ATaskUnfitOnOneBoardIsUnfitAsAWholeAndListedOnce(t *testing.T) {
	bad := boardRead(mBoard1, "one", nil, onColumn(1, 0))
	bad.Skipped = []client.SkippedTask{{ID: 5, Reason: client.SkipCompleted}, {Reason: client.SkipInvalidID}}
	again := boardRead(mBoard2, "two", nil, onColumn(5, 0))
	again.Skipped = []client.SkippedTask{{ID: 5, Reason: client.SkipCompleted}}

	sv := surveyProject([]client.BoardSnapshot{again, bad})
	if !sv.unfit[5] || len(sv.skipped) != 2 || sv.skipped[0].board != mBoard1 {
		t.Fatalf("unfit %v, skipped %+v", sv.unfit, sv.skipped)
	}
	if got := classOf(teamKey, sv, 5, nil); got != classUnfit {
		t.Fatalf("class = %d, want unfit although board 2 read the task", got)
	}
}

// The classes, from the top: the first condition that holds.
func TestClassOf_TheTableOfTheClasses(t *testing.T) {
	bad := boardRead(mBoard1, "one", nil,
		onColumn(2, 0), client.Task{ID: 3, Completed: true}, onColumn(4, 0), onColumn(5, 0),
		onColumn(6, 0), onColumn(7, 0), onColumn(8, 0),
		client.Task{ID: 12, Deleted: true}, client.Task{ID: 13, Completed: true},
		client.Task{ID: 14, Completed: true}, onColumn(15, 0))
	bad.Skipped = []client.SkippedTask{{ID: 1, Reason: client.SkipCompleted}}
	sv := surveyProject([]client.BoardSnapshot{bad, boardUnread(mBoard2, "two")})

	noLink := func(task int64) *native.Issue { return &native.Issue{ID: CardID(teamKey, task)} }
	otherKind := linkedCard(6, mBoard1)
	otherKind.BoardLink.Kind = "other"
	otherTask := linkedCard(7, mBoard1)
	otherTask.BoardLink.TaskID = 77

	for _, c := range []struct {
		name string
		task int64
		card *native.Issue
		want surveyClass
	}{
		{"unfit, with a card", 1, linkedCard(1, mBoard1), classUnfit},
		{"deleted, with a card", 12, linkedCard(12, mBoard1), classDeleted},
		{"completed without a card", 3, nil, classDoneNoCard},
		{"open without a card", 2, nil, classCandidate},
		{"a card without a link", 4, noLink(4), classLostLink},
		{"completed with a card without a link", 13, noLink(13), classLostLink},
		{"a link of another kind", 6, otherKind, classForeignLink},
		{"a link of another task", 7, otherTask, classForeignLink},
		{"linked on its own board", 5, linkedCard(5, mBoard1), classLinked},
		{"linked, the own board left the list", 8, linkedCard(8, mLost), classLinked},
		{"completed with a linked card", 14, linkedCard(14, mBoard1), classLinked},
		{"own board not read, the task seen on another", 15, linkedCard(15, mBoard2), classOwnBoardUnread},
		{"own board not read, the task seen nowhere", 20, linkedCard(20, mBoard2), classOwnBoardUnread},
		{"not in the snapshot", 21, linkedCard(21, mBoard1), classMissing},
		{"no task and no active link", 22, noLink(22), classNone},
		{"no task and no card", 23, nil, classNone},
	} {
		if got := classOf(teamKey, sv, c.task, c.card); got != c.want {
			t.Errorf("%s: class %d, want %d", c.name, got, c.want)
		}
	}
}

// The link is active by the identifier and the kind; the board takes no part
// (ФТ-21).
func TestActiveLink_TheBoardTakesNoPart(t *testing.T) {
	if !activeLink(teamKey, linkedCard(1, mBoard1)) || !activeLink(teamKey, linkedCard(1, mLost)) {
		t.Fatal("the board of a link changed its activity")
	}
	if activeLink("team-2", linkedCard(1, mBoard1)) {
		t.Fatal("a card of another binding key is active")
	}
	if activeLink(teamKey, &native.Issue{ID: CardID(teamKey, 1)}) {
		t.Fatal("a card without a link is active")
	}
}

// places builds the places of a task from pairs of board and column name.
func places(pairs ...any) []place {
	var out []place
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, place{board: int64(pairs[i].(int)), column: int64(100 + i), key: binding.NameKey(pairs[i+1].(string))})
	}
	return out
}

func rules(pairs ...string) []binding.ImportRule {
	var out []binding.ImportRule
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, binding.ImportRule{ColumnName: pairs[i], State: pairs[i+1]})
	}
	return out
}

// ФТ-2.3, В-2: the first row in the order of the list wins; of several places
// of its name the lowest board; places without a name match no row.
func TestFirstRule_AndTheBoardByThePlaces(t *testing.T) {
	list := rules("All", "backlog", "Bugs", "inbox")
	for _, c := range []struct {
		name  string
		rules []binding.ImportRule
		at    []place
		row   int // -1: no rule
		board int64
	}{
		{"the first row of the list, not of the places", list, places(1, "Bugs", 2, "All"), 0, 2},
		{"only the second name", list, places(1, "bugs"), 1, 1},
		{"the same name on two boards: the lowest", list, places(5, "All", 3, "all"), 0, 3},
		{"no rule: the lowest board, a place without a name included", list, places(5, "Other", 3, ""), -1, 3},
		{"no rules at all", nil, places(4, "All", 2, "Bugs"), -1, 2},
		{"no places", list, nil, -1, 0},
	} {
		row, _, ok := firstRule(c.rules, c.at)
		if ok != (c.row >= 0) || (ok && row != c.row) {
			t.Errorf("%s: row %d ok %v, want %d", c.name, row, ok, c.row)
		}
		at, ok := boardByPlaces(c.rules, c.at)
		if ok != (c.board != 0) || at.board != c.board {
			t.Errorf("%s: board %d ok %v, want %d", c.name, at.board, ok, c.board)
		}
	}
}

// The table of the own board of a task with a card (rows 2 to 6 and 8; rows 1
// and 7 are boardByPlaces above).
func TestOwnBoard_TheTableOfDecisions(t *testing.T) {
	list := rules("Bugs", "inbox")
	b1 := boardRead(mBoard1, "one", []client.Column{column(11, "Bugs"), column(12, "Other")},
		onColumn(1, 11), onColumn(2, 12))
	b2 := boardRead(mBoard2, "two", []client.Column{column(21, "Other")},
		onColumn(1, 21), onColumn(3, 21), onColumn(4, 21), onColumn(5, 0))
	b3 := boardRead(mBoard3, "three", []client.Column{column(31, "Bugs")},
		onColumn(3, 31), onColumn(5, 31))
	sv := surveyProject([]client.BoardSnapshot{b3, b2, b1})

	for _, c := range []struct {
		name string
		own  int64
		task int64
		want int64
	}{
		{"row 2: the task is on its own board, though another is better by the rules", mBoard2, 1, mBoard2},
		{"row 4: it left, a rule decides", mLost, 3, mBoard3},
		{"row 4: a board with the rules beats a lower one without", mBoard1, 3, mBoard3},
		{"row 5: it left, no rule: the lowest board", mBoard1, 4, mBoard2},
		{"row 5: a place without a column does not beat a rule", mBoard1, 5, mBoard3},
		{"row 6: seen nowhere: the board stays", mBoard1, 99, mBoard1},
		{"the board left the list and the task is on one", mLost, 2, mBoard1},
	} {
		if got := ownBoard(c.own, sv, c.task, list); got != c.want {
			t.Errorf("%s: board %d, want %d", c.name, got, c.want)
		}
	}

	// Rows 3 and 8: an own board that is not read stays; a move is decided by
	// the boards that are read although another is not.
	partial := surveyProject([]client.BoardSnapshot{b1, b2, boardUnread(mBoard3, "three")})
	if got := ownBoard(mBoard3, partial, 1, list); got != mBoard3 {
		t.Errorf("row 3: board %d, want the unread own board", got)
	}
	if got := ownBoard(mLost, partial, 3, list); got != mBoard2 {
		t.Errorf("row 8: board %d, want %d", got, mBoard2)
	}
}
