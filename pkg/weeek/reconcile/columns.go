package reconcile

import (
	"slices"
	"strings"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// The names of the columns of a project (project-snapshot spec, "Названия
// колонок"). A column is known to the settings of a binding by its name, so
// every comparison of a name goes through the one key the store checks the
// lists with, binding.NameKey: the edges trimmed, the case folded, inner
// spaces, punctuation and diacritics significant.

// ColumnUnion is the union of the names of the columns over all boards of a
// project: what the pass compares the rows of the lists with, and what the
// screen offers to choose from. It is a function of the boards and their
// columns alone (the tasks take no part), so one computation serves the pass,
// over its snapshot, and the screen, over its own read of the boards and the
// columns.
type ColumnUnion struct {
	// Boards are the boards of the project by ascending id, read or not.
	Boards []UnionBoard
	// Names are the distinct names by ascending key, in code point order.
	Names []ColumnName
	// Complete says every board was read: without it the union may miss names.
	Complete bool
}

// UnionBoard is one board of the project in the union.
type UnionBoard struct {
	ID   int64
	Name string
	// Read is false when the columns of the board are not known.
	Read bool
	// Columns are the columns of a read board as WEEEK gave them.
	Columns []client.Column
	// Class is the class of the error a board was not read for, "" when it
	// was read.
	Class client.Class
}

// ColumnName is one distinct name of the columns of the project.
type ColumnName struct {
	// Key is binding.NameKey of the name.
	Key string
	// Name is the name to show: the one of the column with the lowest id on
	// the board with the lowest id, the edges trimmed, the case as in WEEEK.
	Name string
	// Boards are the boards with a column of this name, by ascending id.
	Boards []NameOnBoard
	// Duplicate says a board has two columns or more of this name: a task is
	// not moved into such a column, the import works.
	Duplicate bool
}

// NameOnBoard is a board that has columns of a name.
type NameOnBoard struct {
	BoardID   int64
	BoardName string
	Columns   int
}

// UnionColumns computes the union of the names of the columns of the boards.
// A column whose name is empty once trimmed has no key: it is in no name and
// makes no duplicate. A board that was not read contributes no name.
func UnionColumns(boards []client.BoardSnapshot) ColumnUnion {
	sorted := slices.Clone(boards)
	slices.SortStableFunc(sorted, func(a, b client.BoardSnapshot) int { return compareID(a.Board.ID, b.Board.ID) })

	u := ColumnUnion{Complete: true}
	at := map[string]int{}
	for _, b := range sorted {
		ub := UnionBoard{ID: b.Board.ID, Name: b.Board.Name, Read: b.Read}
		if !b.Read {
			u.Complete = false
			if b.Err != nil {
				ub.Class = b.Err.Class
			}
			u.Boards = append(u.Boards, ub)
			continue
		}
		ub.Columns = b.Columns
		u.Boards = append(u.Boards, ub)

		cols := slices.Clone(b.Columns)
		slices.SortStableFunc(cols, func(a, b client.Column) int { return compareID(a.ID, b.ID) })
		for _, c := range cols {
			key := binding.NameKey(c.Name)
			if key == "" {
				continue
			}
			i, ok := at[key]
			if !ok {
				i = len(u.Names)
				at[key] = i
				u.Names = append(u.Names, ColumnName{Key: key, Name: strings.TrimSpace(c.Name)})
			}
			n := &u.Names[i]
			if last := len(n.Boards) - 1; last >= 0 && n.Boards[last].BoardID == b.Board.ID {
				n.Boards[last].Columns++
				n.Duplicate = true
				continue
			}
			n.Boards = append(n.Boards, NameOnBoard{BoardID: b.Board.ID, BoardName: b.Board.Name, Columns: 1})
		}
	}
	slices.SortStableFunc(u.Names, func(a, b ColumnName) int { return strings.Compare(a.Key, b.Key) })
	return u
}

// Has says a column of this name is on some read board.
func (u ColumnUnion) Has(name string) bool {
	key := binding.NameKey(name)
	return key != "" && slices.ContainsFunc(u.Names, func(n ColumnName) bool { return n.Key == key })
}

// columnNamed finds the column of a name on one board, for a write into WEEEK:
// the move of a task goes to a column of its own board. The reason is empty
// when the board has exactly one such column, and says why the move is skipped
// when it has none or several.
func columnNamed(board client.BoardSnapshot, name string) (int64, binding.SkipReason) {
	key := binding.NameKey(name)
	var found []int64
	if key != "" {
		for _, c := range board.Columns {
			if binding.NameKey(c.Name) == key {
				found = append(found, c.ID)
			}
		}
	}
	switch len(found) {
	case 0:
		return 0, binding.SkipColumnAbsent
	case 1:
		return found[0], ""
	}
	return 0, binding.SkipColumnAmbiguous
}

// skippedMove is the item of the readout "task — name of a column": a move the
// status asks for and the board of the task cannot take. name is the name of
// the row of the status map as the list has it.
func skippedMove(taskID int64, board client.Board, name string, reason binding.SkipReason) binding.DegradedSkip {
	return binding.DegradedSkip{TaskID: taskID, BoardTitle: boardTitle(board), ColumnName: name, Reason: reason}
}

func compareID(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
