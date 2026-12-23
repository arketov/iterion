package reconcile

import (
	"slices"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// What the pass knows about the project once it is read (project-snapshot
// spec, "Что проход знает о проекте"): one record per task with its places on
// the read boards, and the tasks no decision is taken about. Nothing of it is
// stored; it is built from the snapshot on every pass.

// place is one placement of a task: a read board and the column of the task on
// it. key is the key of the name of the column (binding.NameKey); it is empty
// for a placement without a name: a task on the board without a column, a
// column the board did not list, a column with an empty name. Such a placement
// matches no row of a list, and its board is still a board of the task.
type place struct {
	board  int64
	column int64
	key    string
}

// surveyTask is a task of the project: its fields as the copy on the board with
// the lowest id gave them, and its places by ascending board.
type surveyTask struct {
	task   client.Task
	places []place
}

// on finds the place of the task on a board.
func (t *surveyTask) on(board int64) (place, bool) {
	for _, pl := range t.places {
		if pl.board == board {
			return pl, true
		}
	}
	return place{}, false
}

// survey is the reading of one snapshot of the project.
type survey struct {
	// boards are the boards of the project by id, read or not.
	boards map[int64]client.BoardSnapshot
	// tasks are the tasks of the read boards, unfit ones included.
	tasks map[int64]*surveyTask
	// unfit are the tasks some read board could not parse: they are skipped as
	// a whole, whatever their copies on the other boards say.
	unfit map[int64]bool
	// skipped are the entries of the unfit tasks, one per task (and every entry
	// without a readable id), by ascending board: what the log tells about.
	skipped []skippedEntry
}

type skippedEntry struct {
	board int64
	task  client.SkippedTask
}

// surveyProject reads the boards of a snapshot. The order of the boards of the
// snapshot does not matter: every tie goes by ascending id.
func surveyProject(boards []client.BoardSnapshot) *survey {
	sorted := slices.Clone(boards)
	slices.SortStableFunc(sorted, func(a, b client.BoardSnapshot) int { return compareID(a.Board.ID, b.Board.ID) })

	sv := &survey{
		boards: make(map[int64]client.BoardSnapshot, len(sorted)),
		tasks:  map[int64]*surveyTask{},
		unfit:  map[int64]bool{},
	}
	for _, b := range sorted {
		sv.boards[b.Board.ID] = b
		if !b.Read {
			continue
		}
		names := make(map[int64]string, len(b.Columns))
		for _, c := range b.Columns {
			names[c.ID] = binding.NameKey(c.Name)
		}
		for _, s := range b.Skipped {
			if s.ID != 0 {
				if sv.unfit[s.ID] {
					continue
				}
				sv.unfit[s.ID] = true
			}
			sv.skipped = append(sv.skipped, skippedEntry{board: b.Board.ID, task: s})
		}
		for _, t := range b.Tasks {
			st := sv.tasks[t.ID]
			if st == nil {
				st = &surveyTask{task: t}
				sv.tasks[t.ID] = st
			}
			if _, listed := st.on(b.Board.ID); listed {
				continue // a task listed twice is one task
			}
			st.places = append(st.places, place{board: b.Board.ID, column: t.ColumnID, key: names[t.ColumnID]})
		}
	}
	return sv
}

// unread says the board is in the list of the project and its tasks were not
// read: nothing is decided about a card whose own board is such a one. A board
// that left the list is not unread: it has no tasks.
func (sv *survey) unread(board int64) bool {
	b, ok := sv.boards[board]
	return ok && !b.Read
}

// taskIDs are the tasks of the survey, ascending.
func (sv *survey) taskIDs() []int64 {
	ids := make([]int64, 0, len(sv.tasks))
	for id := range sv.tasks {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// snapshots are the boards of the survey, in no particular order.
func (sv *survey) snapshots() []client.BoardSnapshot {
	out := make([]client.BoardSnapshot, 0, len(sv.boards))
	for _, b := range sv.boards {
		out = append(out, b)
	}
	return out
}
