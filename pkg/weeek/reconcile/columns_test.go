package reconcile

import (
	"errors"
	"reflect"
	"testing"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// Layer М of the names of the columns (project-snapshot spec, "Названия
// колонок"): pure functions over boards and columns.

// boardRead is a board of a snapshot that was read.
func boardRead(id int64, name string, columns []client.Column, tasks ...client.Task) client.BoardSnapshot {
	return client.BoardSnapshot{
		Board: client.Board{ID: id, Name: name}, Read: true, Columns: columns, Tasks: tasks,
	}
}

// boardUnread is a board of a snapshot that could not be read.
func boardUnread(id int64, name string) client.BoardSnapshot {
	return client.BoardSnapshot{
		Board: client.Board{ID: id, Name: name},
		Err:   &client.Error{Class: client.ClassUnavailable, Call: "GET /tm/tasks"},
	}
}

func column(id int64, name string) client.Column { return client.Column{ID: id, Name: name} }

// ОВ-3.1: the key of the union is the key the store refuses duplicate rows by.
func TestColumnKey_BugsInThreeSpellingsIsOneNameByTheRuleOfTheStore(t *testing.T) {
	spellings := []string{"баги", " Баги ", "БАГИ"}

	u := UnionColumns([]client.BoardSnapshot{
		boardRead(1, "one", []client.Column{column(10, spellings[0])}),
		boardRead(2, "two", []client.Column{column(20, spellings[1])}),
		boardRead(3, "three", []client.Column{column(30, spellings[2])}),
	})
	if len(u.Names) != 1 || len(u.Names[0].Boards) != 3 {
		t.Fatalf("union = %+v, want one name on three boards", u.Names)
	}
	for _, s := range spellings {
		if !u.Has(s) {
			t.Errorf("the union has no %q", s)
		}
	}

	for _, other := range spellings[1:] {
		err := binding.Settings{
			ProjectID: 1, IntervalSeconds: 120,
			ImportRules: []binding.ImportRule{{ColumnName: spellings[0], State: "inbox"}, {ColumnName: other, State: "backlog"}},
		}.Validate("team")
		var invalid *binding.ValidationError
		if !errors.As(err, &invalid) || !invalid.Has(binding.ViolationImportRuleColumnDuplicated) {
			t.Errorf("the store takes %q and %q as two rules: %v", spellings[0], other, err)
		}
	}
}

// Inner spaces, punctuation and diacritics tell names apart.
func TestUnionColumns_InnerSpacesPunctuationAndDiacriticsAreSignificant(t *testing.T) {
	u := UnionColumns([]client.BoardSnapshot{boardRead(1, "one", []client.Column{
		column(1, "To do"), column(2, "Todo"), column(3, "To  do"), column(4, "To do."), column(5, "Résumé"), column(6, "Resume"),
	})})
	if len(u.Names) != 6 {
		t.Fatalf("%d names, want 6: %+v", len(u.Names), u.Names)
	}
}

// The name to show is the one of the lowest board and, on it, of the lowest
// column; the boards and the counts are listed; two columns of one name on a
// board are a duplicate; a column without a name takes no part; the names go by
// their key; the order of the boards and columns as given does not matter.
func TestUnionColumns_NamesBoardsCountsAndDuplicates(t *testing.T) {
	boards := []client.BoardSnapshot{
		boardRead(2, "Second", []client.Column{column(21, "bugs"), column(22, " "), column(23, "")}),
		boardRead(1, "First", []client.Column{column(12, "BUGS"), column(11, "  Bugs  "), column(13, "All")}),
	}
	u := UnionColumns(boards)

	want := []ColumnName{
		{Key: binding.NameKey("All"), Name: "All", Boards: []NameOnBoard{{BoardID: 1, BoardName: "First", Columns: 1}}},
		{Key: binding.NameKey("Bugs"), Name: "Bugs", Duplicate: true, Boards: []NameOnBoard{
			{BoardID: 1, BoardName: "First", Columns: 2}, {BoardID: 2, BoardName: "Second", Columns: 1},
		}},
	}
	if !reflect.DeepEqual(u.Names, want) {
		t.Fatalf("names = %+v, want %+v", u.Names, want)
	}
	if !u.Complete || len(u.Boards) != 2 || u.Boards[0].ID != 1 || len(u.Boards[1].Columns) != 3 {
		t.Fatalf("boards = %+v complete %v", u.Boards, u.Complete)
	}
	reversed := []client.BoardSnapshot{boards[1], boards[0]}
	if !reflect.DeepEqual(UnionColumns(reversed), u) {
		t.Fatal("the union depends on the order of the boards")
	}
}

// A board that was not read gives no name, makes the union incomplete and is
// listed with the class of its error.
func TestUnionColumns_AnUnreadBoardMakesTheUnionIncomplete(t *testing.T) {
	u := UnionColumns([]client.BoardSnapshot{
		boardRead(1, "First", []client.Column{column(1, "Todo")}),
		boardUnread(2, "Second"),
	})
	if u.Complete || len(u.Names) != 1 {
		t.Fatalf("union = %+v", u)
	}
	if b := u.Boards[1]; b.Read || b.Name != "Second" || b.Class != client.ClassUnavailable || len(b.Columns) != 0 {
		t.Fatalf("unread board = %+v", b)
	}
	if empty := UnionColumns(nil); len(empty.Names) != 0 || !empty.Complete {
		t.Fatalf("a project without boards: %+v", empty)
	}
}

// ФТ-5 (the column): one column of the name on the board is the target of a
// move, none and two are a skip with their reasons.
func TestColumnNamed_OneNoneOrSeveralColumnsOfTheBoard(t *testing.T) {
	b := boardRead(7, "Sprint", []client.Column{column(1, "Ready"), column(2, "Doing"), column(3, " doing ")})
	for _, c := range []struct {
		name   string
		want   int64
		reason binding.SkipReason
	}{
		{"  READY ", 1, ""},
		{"Review", 0, binding.SkipColumnAbsent},
		{"Doing", 0, binding.SkipColumnAmbiguous},
		{"  ", 0, binding.SkipColumnAbsent},
	} {
		id, reason := columnNamed(b, c.name)
		if id != c.want || reason != c.reason {
			t.Errorf("columnNamed(%q) = %d, %q; want %d, %q", c.name, id, reason, c.want, c.reason)
		}
	}
	got := skippedMove(5001, b.Board, "Review", binding.SkipColumnAbsent)
	want := binding.DegradedSkip{TaskID: 5001, BoardTitle: "Sprint", ColumnName: "Review", Reason: binding.SkipColumnAbsent}
	if got != want {
		t.Fatalf("skip = %+v, want %+v", got, want)
	}
}
