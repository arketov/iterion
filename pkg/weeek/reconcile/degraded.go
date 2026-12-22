package reconcile

import (
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
)

// The degradation by names (project-snapshot spec, "Деградация по названиям"):
// the rows of the import rules and of the status map that name a column no
// board has, or a state the native board has not. It is a level, computed anew
// from every whole snapshot; the core of the pass keeps the record's block
// while a board is not read. The rows are never removed or edited, and no name
// is guessed.

// degradedInput is everything the rows are a function of.
type degradedInput struct {
	rules     []binding.ImportRule
	statusMap []binding.StatusRow
	union     ColumnUnion
	board     *native.Board
	sv        *survey
	// waiting is, per rule, the number of candidates that passed the filter and
	// whose first rule it is: what a rule without its state leaves behind.
	waiting map[int]int
	// linked are the cards of the class "with a card", by task.
	linked map[int64]*native.Issue
	// prior is the degradation of the record; since is the start of the pass.
	prior *binding.Degraded
	since time.Time
}

// degradedRows are the degraded rows, the import rules first, each list in its
// order. A row that lacks both its column and its state is `column_missing`.
func degradedRows(in degradedInput) []binding.DegradedRow {
	type rowID struct {
		list   binding.DegradedList
		state  string
		column string
		reason binding.DegradedReason
	}
	first := map[rowID]time.Time{}
	if in.prior != nil {
		for _, r := range in.prior.Rows {
			first[rowID{r.List, r.State, binding.NameKey(r.ColumnName), r.Reason}] = r.Since
		}
	}

	var out []binding.DegradedRow
	add := func(list binding.DegradedList, state, column string, affected func(reason binding.DegradedReason) int) {
		var reason binding.DegradedReason
		switch {
		case !in.union.Has(column):
			reason = binding.DegradedColumnMissing
		case in.board == nil || in.board.StateByName(state) == nil:
			reason = binding.DegradedStateMissing
		default:
			return
		}
		since := in.since
		if was := first[rowID{list, state, binding.NameKey(column), reason}]; !was.IsZero() {
			since = was
		}
		out = append(out, binding.DegradedRow{
			List: list, State: state, ColumnName: column, Reason: reason, Affected: affected(reason), Since: since,
		})
	}

	for i, r := range in.rules {
		add(binding.ListImportRules, r.State, r.ColumnName, func(reason binding.DegradedReason) int {
			// A column no board has leaves nothing to count: the tasks of the
			// renamed column are tasks of a column without a rule.
			if reason == binding.DegradedColumnMissing {
				return 0
			}
			return in.waiting[i]
		})
	}
	for _, r := range in.statusMap {
		add(binding.ListStatusMap, r.State, r.ColumnName, func(reason binding.DegradedReason) int {
			key := binding.NameKey(r.ColumnName)
			n := 0
			for task, card := range in.linked {
				if reason == binding.DegradedColumnMissing {
					if card.State == r.State {
						n++
					}
					continue
				}
				t := in.sv.tasks[task]
				if at, ok := t.on(ownBoard(card.BoardLink.BoardID, in.sv, task, in.rules)); ok && at.key == key {
					n++
				}
			}
			return n
		})
	}
	return out
}
