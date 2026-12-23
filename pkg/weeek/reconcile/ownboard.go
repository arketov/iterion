package reconcile

import (
	"slices"

	"github.com/arketov/iterion/pkg/weeek/binding"
)

// The first rule of a task and its own board (project-snapshot spec, "Первая
// по порядку строка и доска по размещениям" and "Своя доска задачи"): the
// board whose column the status of the task is carried into. The places of a
// task are the ones of the read boards, by ascending board.

// firstRule is the first row of the import rules, in the order of the list as
// the operator saved it, whose column name is the name of some place of the
// task. Of several places of that name the one on the board with the lowest id
// is taken. A degraded row takes part like any other: the order is a property
// of the list.
func firstRule(rules []binding.ImportRule, places []place) (row int, at place, ok bool) {
	for i, r := range rules {
		key := binding.NameKey(r.ColumnName)
		if key == "" {
			continue
		}
		for _, pl := range places {
			if pl.key == key && (!ok || pl.board < at.board) {
				row, at, ok = i, pl, true
			}
		}
		if ok {
			return row, at, true
		}
	}
	return 0, place{}, false
}

// boardByPlaces is the board a task gets from its places alone: the board of
// the first rule, else the board with the lowest id, a board whose column has
// no name included.
func boardByPlaces(rules []binding.ImportRule, places []place) (place, bool) {
	if _, at, ok := firstRule(rules, places); ok {
		return at, true
	}
	if len(places) == 0 {
		return place{}, false
	}
	return slices.MinFunc(places, func(a, b place) int { return compareID(a.board, b.board) }), true
}

// ownBoard is the own board of a task with a card after this pass, from the
// board the link holds: the table of decisions, rows 2 to 6 and 8. The board
// stays while it is not read, while the task is on it, and while the task is
// seen nowhere; it changes only when the task left it.
func ownBoard(own int64, sv *survey, taskID int64, rules []binding.ImportRule) int64 {
	if sv.unread(own) {
		return own
	}
	t := sv.tasks[taskID]
	if t == nil {
		return own
	}
	if _, on := t.on(own); on {
		return own
	}
	at, ok := boardByPlaces(rules, t.places)
	if !ok {
		return own
	}
	return at.board
}
