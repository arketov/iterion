package reconcile

import (
	"slices"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// The ladder of checks of a candidate (task-import spec, "Лестница проверок"):
// whether an open task without a card becomes one, in what state and on which
// board of its own. The decision is taken anew on every pass and a refusal is
// kept nowhere: a task that does not pass today passes once the operator
// changes the rules or the filter, or the task gets another assignee or column.
// The filter acts on the import only: a task that has a card is synchronized
// whoever it is assigned to.

// choice is what a candidate that passes gets.
type choice struct {
	// state is the state of the card; board and column are the own board of the
	// task and the column of the task on it.
	state         string
	board, column int64
}

// verdict is the step of the ladder a candidate stopped at.
type verdict int

const (
	verdictCreate verdict = iota
	// verdictRuleMiss: no rule names a column of the task.
	verdictRuleMiss
	// verdictFilterMiss: the filter keeps the task out.
	verdictFilterMiss
	// verdictStateMissing: the state of the first rule is not on the native
	// board; the task waits, and the next rule is not taken instead.
	verdictStateMissing
	// verdictTagsUnknown: the binding maps tags and the ones of the task are not
	// known; the task waits (import.go: tagsKnown).
	verdictTagsUnknown
)

// ruleLadder walks the steps that need no request: the first rule of the task,
// the assignee filter, the state of the rule. row is the index of the first
// rule, meaningful from the filter on.
func ruleLadder(rec binding.Binding, board *native.Board, t *surveyTask) (ch choice, row int, v verdict) {
	row, at, ok := firstRule(rec.ImportRules, t.places)
	if !ok {
		return choice{}, 0, verdictRuleMiss
	}
	if !passesFilter(rec.AssigneeFilter, rec.AssigneeMembers, t.task) {
		return choice{}, row, verdictFilterMiss
	}
	state := rec.ImportRules[row].State
	if board == nil || board.StateByName(state) == nil {
		return choice{}, row, verdictStateMissing
	}
	return choice{state: state, board: at.board, column: at.column}, row, verdictCreate
}

// passesFilter is the assignee filter: when it is on, at least one assignee of
// the task is a chosen member. A task whose answer carried no assignees has
// none, and an empty choice keeps every task out.
func passesFilter(on bool, members []binding.Member, t client.Task) bool {
	if !on {
		return true
	}
	if !t.AssigneesKnown {
		return false
	}
	return slices.ContainsFunc(t.Assignees, func(a string) bool {
		id := binding.NormalizeMemberID(a)
		return slices.ContainsFunc(members, func(m binding.Member) bool { return binding.NormalizeMemberID(m.ID) == id })
	})
}
