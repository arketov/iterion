// Package weeektest is the fake WEEEK of the tests: an HTTP server on the
// loopback that implements the call table of the client spec, and an
// in-memory twin of the client's operations over the same state.
//
// Both are views of one World: the projects, boards, columns and tasks a test
// sets, the tokens the server accepts, the journal of every request, the
// rules that inject failures and the hooks that act between requests. The
// journal and the state are consistent with the order of processing: the
// requests are processed one at a time, so the order of the journal is the
// order of handling.
//
// All identifiers, names and tokens a test puts into a World are synthetic.
// The package is test support: production code never imports it.
package weeektest

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// Place is the position of a task on a board; Column 0 is "no column"
// (JSON null).
type Place struct {
	Board  int64
	Column int64
}

// Layout is how a task reports its place (client spec, "Столбец задачи на
// доске привязки").
type Layout int

const (
	// LayoutBoth reports locations and the top-level boardId/boardColumnId.
	LayoutBoth Layout = iota
	// LayoutTopOnly reports the top-level fields only.
	LayoutTopOnly
	// LayoutLocationsOnly reports locations only.
	LayoutLocationsOnly
	// LayoutDiverging reports a top-level column that differs from the one in
	// locations.
	LayoutDiverging
)

// TaskSpec is a task of the fake. Override replaces the raw JSON of a field
// of the answer after it was built; an empty value deletes the field. It is
// how a test makes a task the client cannot parse (no id, an id above 2^53−1,
// isCompleted as a string, a time that is not a time).
type TaskSpec struct {
	ID          int64
	ParentID    int64
	Title       string
	Description string
	Completed   bool
	Deleted     bool
	// UpdatedAt is the modification time; the server clock when zero at
	// creation.
	UpdatedAt time.Time
	Places    []Place
	Layout    Layout
	Override  map[string]string

	// Assignees are the participant identifiers, as written (the client lower-
	// cases them). Three answers exist ([client spec], "Новые расхождения
	// источников"): a list (also empty), null (AssigneesNull) and no key at
	// all (AssigneesAbsent).
	Assignees       []string
	AssigneesNull   bool
	AssigneesAbsent bool
	// Tags are the identifiers of the workspace tags of the task; TagsAbsent
	// leaves the key out of the answer.
	Tags       []int64
	TagsAbsent bool
}

// ProjectSpec is a project of the fake.
type ProjectSpec struct {
	ID       int64
	Name     string
	Override map[string]string
}

// BoardSpec is a board of the fake.
type BoardSpec struct {
	ID        int64
	ProjectID int64
	Name      string
	IsPrivate bool
	Override  map[string]string
}

// ColumnSpec is a column of the fake.
type ColumnSpec struct {
	ID       int64
	BoardID  int64
	Name     string
	Override map[string]string
}

// The three writes, as the success spelling is chosen per write.
const (
	WriteBoardColumn = "board-column"
	WriteComplete    = "complete"
	WriteUncomplete  = "un-complete"
)

// World is the state of the fake WEEEK. It is safe for concurrent use.
type World struct {
	// seq makes the processing of requests one at a time, in arrival order;
	// mu guards the state and the journal. A hook runs under seq and not
	// under mu, so it may call the methods of the World.
	seq sync.Mutex
	mu  sync.Mutex

	wsID, wsTitle string
	tokens        map[string]string
	projects      []*ProjectSpec
	boards        []*BoardSpec
	columns       []*ColumnSpec
	tasks         map[int64]*TaskSpec
	clock         func() time.Time
	order         func(listCall int, ids []int64) []int64
	leakForeign   bool
	successKey    map[string]string
	delay         time.Duration
	listCalls     int

	rules    []*Rule
	log      []Entry
	inflight map[string]int

	// The state of v2 (world_v2.go).
	members     []*MemberSpec
	tags        []*TagSpec
	owners      map[string]string
	comments    map[int64][]*CommentSpec
	nextComment int64
	contracts   map[client.Capability]ContractVariant
	virtual     *VirtualClock
	marks       map[string]int
}

// NewWorld returns an empty World: the workspace "Test workspace", no token
// accepted, the server clock real.
func NewWorld() *World {
	return &World{
		wsID: "1", wsTitle: "Test workspace",
		tokens:     map[string]string{},
		tasks:      map[int64]*TaskSpec{},
		clock:      func() time.Time { return time.Now().UTC() },
		successKey: map[string]string{},
		inflight:   map[string]int{},
		owners:     map[string]string{},
		comments:   map[int64][]*CommentSpec{},
		contracts:  map[client.Capability]ContractVariant{},
		marks:      map[string]int{},
	}
}

// SetWorkspace sets the workspace the token check returns.
func (w *World) SetWorkspace(id, title string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wsID, w.wsTitle = id, title
}

// AcceptToken makes the server accept a token value under a label ("old",
// "new"). Any other value, and a request without the header, gets 401.
func (w *World) AcceptToken(value, label string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tokens[value] = label
}

// RevokeToken makes the server refuse a token value again.
func (w *World) RevokeToken(value string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.tokens, value)
}

// SetClock sets the clock of the server: the source of updatedAt of every
// change made by an operator or by a write. It is independent of the clocks
// of the worker.
func (w *World) SetClock(now func() time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.clock = now
}

// SetOrder sets the order of the task list: f gets the number of the list
// request (from 1) and the ids of the board's tasks in ascending order, and
// returns the order to serve. It may change the order between the pages of one
// walk. nil restores ascending ids.
func (w *World) SetOrder(f func(listCall int, ids []int64) []int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.order = f
}

// LeakForeignTasks makes the task list of a board also carry the tasks of
// other boards (the scenario "a task of another board in the list").
func (w *World) LeakForeignTasks(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.leakForeign = on
}

// SetSuccessKey sets the spelling of the success key of one write: "success"
// (the default) or "sucess" (the spelling of the reference).
func (w *World) SetSuccessKey(write, key string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.successKey[write] = key
}

// SetDelay sets a fixed delay of every response (zero by default). The delay
// is real time.
func (w *World) SetDelay(d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.delay = d
}

// AddProject adds a project.
func (w *World) AddProject(p ProjectSpec) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.projects = append(w.projects, &p)
}

// AddBoard adds a board.
func (w *World) AddBoard(b BoardSpec) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.boards = append(w.boards, &b)
}

// AddColumn adds a column.
func (w *World) AddColumn(c ColumnSpec) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.columns = append(w.columns, &c)
}

// AddTask adds a task, stamping updatedAt from the server clock when the spec
// has none (an Override of "updatedAt" decides what is reported).
func (w *World) AddTask(t TaskSpec) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t.UpdatedAt.IsZero() {
		t.UpdatedAt = w.clock()
	}
	t.Places = append([]Place(nil), t.Places...)
	w.tasks[t.ID] = &t
}

// The actions of an operator in WEEEK, by hand, between the passes. Each one
// moves updatedAt by the server clock.

// OperatorCreate creates a task (also a subtask: set ParentID).
func (w *World) OperatorCreate(t TaskSpec) { t.UpdatedAt = time.Time{}; w.AddTask(t) }

// OperatorRename renames a task.
func (w *World) OperatorRename(id int64, title string) {
	w.touch(id, func(t *TaskSpec) { t.Title = title })
}

// OperatorMove moves a task to a column of the board the column belongs to.
func (w *World) OperatorMove(id, column int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.moveLocked(id, column)
}

// OperatorComplete sets the completion flag.
func (w *World) OperatorComplete(id int64) { w.touch(id, func(t *TaskSpec) { t.Completed = true }) }

// OperatorUncomplete clears the completion flag.
func (w *World) OperatorUncomplete(id int64) { w.touch(id, func(t *TaskSpec) { t.Completed = false }) }

// OperatorDelete marks a task deleted (it stays in the list, isDeleted true).
func (w *World) OperatorDelete(id int64) { w.touch(id, func(t *TaskSpec) { t.Deleted = true }) }

// OperatorRestore brings a deleted task back.
func (w *World) OperatorRestore(id int64) { w.touch(id, func(t *TaskSpec) { t.Deleted = false }) }

// OperatorVanish removes a task from the lists altogether (the task that
// disappears from the answer).
func (w *World) OperatorVanish(id int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.tasks, id)
}

// OperatorRemoveColumn removes a column from the answers.
func (w *World) OperatorRemoveColumn(id int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, c := range w.columns {
		if c.ID == id {
			w.columns = append(w.columns[:i], w.columns[i+1:]...)
			return
		}
	}
}

// OperatorRemoveBoard removes a board from the answers.
func (w *World) OperatorRemoveBoard(id int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, b := range w.boards {
		if b.ID == id {
			w.boards = append(w.boards[:i], w.boards[i+1:]...)
			return
		}
	}
}

// OperatorRemoveProject removes a project from the answers.
func (w *World) OperatorRemoveProject(id int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, p := range w.projects {
		if p.ID == id {
			w.projects = append(w.projects[:i], w.projects[i+1:]...)
			return
		}
	}
}

// Task returns a copy of the task of the World.
func (w *World) Task(id int64) (TaskSpec, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	t, ok := w.tasks[id]
	if !ok {
		return TaskSpec{}, false
	}
	cp := *t
	cp.Places = append([]Place(nil), t.Places...)
	return cp, true
}

func (w *World) touch(id int64, f func(*TaskSpec)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t, ok := w.tasks[id]; ok {
		f(t)
		t.UpdatedAt = w.clock()
	}
}

// moveLocked moves a task to a column; false when the column does not exist
// or is not a column of a board the task is on.
func (w *World) moveLocked(taskID, column int64) bool {
	t, ok := w.tasks[taskID]
	if !ok {
		return false
	}
	var board int64 = -1
	for _, c := range w.columns {
		if c.ID == column {
			board = c.BoardID
			break
		}
	}
	if board < 0 {
		return false
	}
	for i := range t.Places {
		if t.Places[i].Board == board {
			t.Places[i].Column = column
			t.UpdatedAt = w.clock()
			return true
		}
	}
	return false
}

func (w *World) columnExistsLocked(id int64) bool {
	for _, c := range w.columns {
		if c.ID == id {
			return true
		}
	}
	return false
}

// sortedTaskIDs lists the ids of the tasks on a board (all tasks when board
// is 0), ascending.
func (w *World) sortedTaskIDs(board int64, includeForeign bool) []int64 {
	var ids []int64
	for id, t := range w.tasks {
		on := board == 0
		for _, p := range t.Places {
			if p.Board == board {
				on = true
			}
		}
		if on || includeForeign {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (w *World) stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// raw builds the JSON of an object from raw field values, applying an
// Override.
func rawObject(fields map[string]json.RawMessage, override map[string]string) json.RawMessage {
	for k, v := range override {
		if v == "" {
			delete(fields, k)
		} else {
			fields[k] = json.RawMessage(v)
		}
	}
	b, err := json.Marshal(fields)
	if err != nil {
		panic("weeektest: an Override is not valid JSON: " + err.Error())
	}
	return b
}

func jstr(s string) json.RawMessage { b, _ := json.Marshal(s); return b }
func jint(n int64) json.RawMessage  { return json.RawMessage(strconv.FormatInt(n, 10)) }
func jbool(v bool) json.RawMessage {
	if v {
		return json.RawMessage("true")
	}
	return json.RawMessage("false")
}

var jnull = json.RawMessage("null")

func (w *World) successBody(write string) []byte {
	key := w.successKey[write]
	if key == "" {
		key = "success"
	}
	return []byte(`{"` + key + `":true}`)
}

func jsonHeader() http.Header {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	return h
}
