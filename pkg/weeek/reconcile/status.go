package reconcile

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// The plan of the status (status-sync spec, "Таблица решений"): the step P6.
// Everything in this file is a pure function of the snapshot, the cards, the
// declaration of the native board and the settings of the binding: it reads
// nothing, writes nothing and asks no clock but the moment it is given. The
// execution (status_exec.go) and the projection into WEEEK (stage B) work from
// the Items it returns.
//
// The column of a status is known by its name and looked for on the own board
// of the task (ownboard.go): the board the link holds while the task is on it.
//
// Row numbers are the rows С-0…С-13 of the spec's table (the Latin S here
// stands for the Cyrillic С of the spec).

// Row is a row of the decision table.
type Row int

// The rows. Row0 is "nothing": it is not an item of the plan, the cards it
// covers are listed in Plan.Skipped.
const (
	Row0 Row = iota
	Row1
	Row2
	Row3
	Row4
	Row5
	Row6
	Row7
	Row8
	Row9
	Row10
	Row11
	Row12
	Row13
)

func (r Row) String() string { return fmt.Sprintf("S-%d", int(r)) }

// CardClass is the class of a card by its shift (spec, "Кто сдвинулся").
type CardClass int

const (
	// K0: the state is the one the link agreed on.
	K0 CardClass = iota
	// K1: moved by a decision (a person, a bot, the verdict of a run).
	K1
	// K2: moved by the machine.
	K2
	// K3: moved by this integration, the link not advanced yet (an echo).
	K3
)

func (k CardClass) String() string { return fmt.Sprintf("K%d", int(k)) }

// TaskClass is the class of a task by its shift.
type TaskClass int

const (
	// Z0: the column and the flag are the agreed ones.
	Z0 TaskClass = iota
	// Z1: moved to a column that expresses a state.
	Z1
	// Z2: moved to nowhere (no state, no column, or from a column that is
	// gone).
	Z2
	// Z3: only the flag changed.
	Z3
)

func (z TaskClass) String() string { return fmt.Sprintf("Z%d", int(z)) }

// Bucket is a bucket of the counters of a pass.
type Bucket string

const (
	BucketUnchanged      Bucket = "unchanged"
	BucketMoved          Bucket = "moved"
	BucketForcedDone     Bucket = "forced_done"
	BucketConflicts      Bucket = "conflicts"
	BucketRefused        Bucket = "refused"
	BucketSkippedMachine Bucket = "skipped_machine"
	// BucketSkippedColumn: the projection of the card waits for a column of the
	// own board of its task, and nothing was written.
	BucketSkippedColumn Bucket = "skipped_column"
	BucketRaced         Bucket = "raced"
	BucketErrors        Bucket = "errors"
)

// MoveKind is the part of the bucket `moved` an item belongs to.
type MoveKind string

const (
	MoveToCard  MoveKind = "to_card"
	MoveToWeeek MoveKind = "to_weeek"
	MoveReopen  MoveKind = "reopened"
)

// Stage is the stage of execution of a card (architecture spec, "Этапы
// исполнения"): B when its plan has a write to WEEEK, A otherwise.
type Stage int

const (
	StageA Stage = iota
	StageB
)

// NativeAct is what the plan does to the card on the native board.
type NativeAct int

const (
	// ActNone: the card is not moved.
	ActNone NativeAct = iota
	// ActMove: the move with the check of the source state and a descriptive
	// reason (the operation SetStateFromReason).
	ActMove
	// ActReopen: the sanctioned exit from a terminal state (Reopen). It
	// carries no reason and does not check the source.
	ActReopen
)

// Flag is the target of the completion flag of a task.
type Flag int

const (
	// FlagKeep: the flag is not touched.
	FlagKeep Flag = iota
	// FlagSet: the flag becomes set.
	FlagSet
	// FlagClear: the flag becomes cleared.
	FlagClear
)

// Projection is what a card writes into its task: a column and a flag, each
// only when it differs from what the snapshot read (ФТ-6: an equal value is not
// written). The zero value is "nothing to write". The order of the two writes
// and the confirming read are stage B's.
type Projection struct {
	// Column is the column to move the task to; 0 when the column is not
	// written.
	Column int64
	// Flag is the flag to set or clear; FlagKeep when it is not written.
	Flag Flag
}

// Writes reports whether the projection has at least one write to WEEEK.
func (p Projection) Writes() bool { return p.Column != 0 || p.Flag != FlagKeep }

// The reasons of a refused move written on the card (spec, "Запись отказа на
// карточке"): fixed texts, with nothing of a task or of WEEEK in them.
const (
	ReasonExitFromDone       = "terminal exit from done: reopen the card in iterion"
	ReasonTaskCompleted      = "terminal exit refused: the task is completed in WEEEK"
	ReasonCardAlsoMoved      = "terminal exit refused: the card also moved since the last pass"
	ReasonBoardRefusedReopen = "terminal exit refused: the board refused the reopen"
)

// Basis is why one side won a conflict.
type Basis string

const (
	BasisNewer       Basis = "newer"
	BasisTie         Basis = "tie"
	BasisUnknownTime Basis = "unknown_time"
)

// Winner is the side that won a conflict.
type Winner string

const (
	WinnerCard  Winner = "card"
	WinnerWeeek Winner = "weeek"
)

// Decision is the resolution of a conflict (row С-13) with what the log line
// of it needs.
type Decision struct {
	Winner Winner
	Basis  Basis
	// CardTime is the time of the transition of the card (zero: unknown);
	// TaskTime is the time of the change of the task as read (zero: unknown).
	CardTime time.Time
	TaskTime time.Time
}

// Item is the decision on one card: what row of the table fired, in what
// class the two sides are, and every write the decision makes, so that the
// executor does nothing but carry it out.
type Item struct {
	// TaskID is the task of the link.
	TaskID int64
	// Card is the card as the pass read it; Task is the task of the snapshot,
	// its column the one it has on its own board; Board is that board.
	Card  *native.Issue
	Task  client.Task
	Board int64

	CardClass CardClass
	TaskClass TaskClass
	// TaskState is the state the column of the task expresses (the row in
	// force of the column), "" when the column expresses none.
	TaskState string
	// Rows are the rows that fired, in the order they fired: [Row2, Row10] is
	// a card reopened by a decision whose projection runs first; [Row3,
	// Row9] a flag the operator cleared on a done card.
	Rows []Row

	Bucket Bucket
	// Move says which part of the bucket `moved` the item is, when it is.
	Move MoveKind

	// Act is the write to the native board; From and To are its states and
	// Reason the descriptive reason ("" for the reopen).
	Act    NativeAct
	From   string
	To     string
	Reason string

	// Write is the projection into WEEEK. Its presence puts the item into
	// stage B.
	Write Projection

	// Link is the link to store once the item is done: the agreed values
	// after it (the values written, confirmed, or the ones the snapshot read),
	// and the refusal block.
	Link native.BoardLink
	// Refusal is the refused move to record on the link; nil when the row
	// refuses nothing. It is already in Link.
	Refusal *native.BoardLinkConflict

	// Skip is the move of the task the decision asks for and its own board
	// cannot take; nil otherwise.
	Skip *binding.DegradedSkip

	// Decision is set on a conflict (С-13).
	Decision *Decision
	// ForcedAfterWrite says the forced done of the reopened card (С-2 then С-1)
	// follows the projection: the move to done is made after the writes to
	// WEEEK are confirmed.
	ForcedAfterWrite bool
}

// Stage is the stage of the item.
func (it *Item) Stage() Stage {
	if it.Write.Writes() {
		return StageB
	}
	return StageA
}

// Fired reports whether the row is among the rows that fired for the item.
func (it *Item) Fired(r Row) bool {
	for _, x := range it.Rows {
		if x == r {
			return true
		}
	}
	return false
}

// Plan is the status plan of a pass.
type Plan struct {
	// Items are the cards that reached the table, by ascending task.
	Items []*Item
	// Skipped are the tasks of linked cards that fell into row С-0: the task
	// is missing from the snapshot (gone, deleted or unfit) or its own board
	// was not read.
	Skipped []int64
	// Gone are those of Skipped that are deleted, or in no board of a whole
	// snapshot: nothing is left to write for them.
	Gone []int64
}

// Counts are the buckets of a plan.
type Counts struct {
	Processed      int
	Unchanged      int
	MovedToCard    int
	MovedToWeeek   int
	Reopened       int
	ForcedDone     int
	Conflicts      int
	Refused        int
	SkippedMachine int
	SkippedColumn  int
	Raced          int
	Errors         int
}

// Moved is the bucket `moved`: its three parts together.
func (c Counts) Moved() int { return c.MovedToCard + c.MovedToWeeek + c.Reopened }

// Sum is the sum of the buckets of the identity (spec, "Корзины").
func (c Counts) Sum() int {
	return c.Unchanged + c.Moved() + c.ForcedDone + c.Conflicts + c.Refused + c.SkippedMachine + c.SkippedColumn +
		c.Raced + c.Errors
}

// Add counts one card into its bucket.
func (c *Counts) Add(b Bucket, m MoveKind) {
	c.Processed++
	switch b {
	case BucketUnchanged:
		c.Unchanged++
	case BucketMoved:
		switch m {
		case MoveToCard:
			c.MovedToCard++
		case MoveToWeeek:
			c.MovedToWeeek++
		case MoveReopen:
			c.Reopened++
		}
	case BucketForcedDone:
		c.ForcedDone++
	case BucketConflicts:
		c.Conflicts++
	case BucketRefused:
		c.Refused++
	case BucketSkippedMachine:
		c.SkippedMachine++
	case BucketSkippedColumn:
		c.SkippedColumn++
	case BucketRaced:
		c.Raced++
	case BucketErrors:
		c.Errors++
	}
}

// Counts are the buckets of the whole plan as it would be carried out without
// a failure: the identity processed = sum of buckets holds on them for every
// row.
func (p *Plan) Counts() Counts {
	var c Counts
	for _, it := range p.Items {
		c.Add(it.Bucket, it.Move)
	}
	return c
}

// PlanInput is everything the plan is a function of.
type PlanInput struct {
	// Key is the binding key: the identifier of the card of a task is computed
	// from it.
	Key string
	// Rules are the import rules of the binding: they say which board a task
	// that left its own one gets (ownboard.go).
	Rules []binding.ImportRule
	// StatusMap is the map of the statuses: state of the native board to the
	// name of a column.
	StatusMap []binding.StatusRow
	// MarkCompletedOnDone and CloseOnCompleted are the two switches of the
	// binding: the flag of a task follows its card, and a completed task closes
	// its card.
	MarkCompletedOnDone bool
	CloseOnCompleted    bool
	// Board is the declaration of the native board.
	Board *native.Board
	// Boards are the boards of the project as the snapshot read them.
	Boards []client.BoardSnapshot
	// Cards are the cards of the native board.
	Cards []*native.Issue
	// Now is the moment a new refusal is stamped with.
	Now time.Time
}

// effective is the settings in force of one pass (status-sync spec,
// "Действующая строка карты и два поиска"): a row of the map acts when its
// state is on the native board. A row whose column no board has stays in force:
// the move it asks for is skipped.
type effective struct {
	board *native.Board
	// names is the column name of a state, as the list has it; states is the
	// state of the key of a column name.
	names  map[string]string
	states map[string]string
	// closeOnCompleted and markOnDone are the two switches.
	closeOnCompleted bool
	markOnDone       bool
}

func newEffective(in PlanInput) *effective {
	e := &effective{
		board: in.Board, names: map[string]string{}, states: map[string]string{},
		closeOnCompleted: in.CloseOnCompleted, markOnDone: in.MarkCompletedOnDone,
	}
	for _, r := range in.StatusMap {
		key := binding.NameKey(r.ColumnName)
		if key == "" || in.Board == nil || in.Board.StateByName(r.State) == nil {
			continue // inert
		}
		e.names[r.State] = r.ColumnName
		e.states[key] = r.State
	}
	return e
}

// state is `состояние(y)` for the key of the name of the column of a task: ""
// when no row in force names it.
func (e *effective) state(key string) string { return e.states[key] }

// columnTarget is what the state of a card asks of the column of its task on
// the own board of the task. The zero value is "nothing to write": no row in
// force for the state, or the task already lies in a column of the row's name.
type columnTarget struct {
	// write is the column to move the task to.
	write int64
	// skip says why the move cannot be made on this board; "" otherwise.
	skip binding.SkipReason
	// name is the column name of the row, as the list has it.
	name string
}

// target is the outcome of the column for a state: on the board, for a task
// that lies at the place. A task in any column of the name is where it should
// be, even when the board has two of them; a write needs exactly one.
func (e *effective) target(state string, board client.BoardSnapshot, at place) columnTarget {
	name, ok := e.names[state]
	if !ok || at.key == binding.NameKey(name) {
		return columnTarget{}
	}
	col, reason := columnNamed(board, name)
	return columnTarget{write: col, skip: reason, name: name}
}

func (e *effective) terminal(state string) bool {
	if e.board == nil {
		return false
	}
	st := e.board.StateByName(state)
	return st != nil && st.Terminal
}

func (e *effective) hasDone() bool {
	return e.board != nil && e.board.StateByName(native.StateDone) != nil
}

// notInWork is the list of the states a task completed in WEEEK closes a card
// from (ФТ-9); a state the operator made up is not in it.
func notInWork(state string) bool {
	switch state {
	case native.StateInbox, native.StateBacklog, native.StateReady, native.StateWaitingDeps:
		return true
	}
	return false
}

// PlanStatus computes the plan: for every card whose task takes part in the
// pass (the class "with a card"), the row of the table and everything the row
// writes. The task is read on its own board, the one of the link or the one it
// moved to.
func PlanStatus(in PlanInput) *Plan {
	eff := newEffective(in)
	sv := surveyProject(in.Boards)
	plan := &Plan{}

	allRead := !slices.ContainsFunc(in.Boards, func(b client.BoardSnapshot) bool { return !b.Read })
	cards := append([]*native.Issue(nil), in.Cards...)
	sort.SliceStable(cards, func(i, j int) bool { return linkTask(cards[i]) < linkTask(cards[j]) })
	for _, c := range cards {
		if !activeLink(in.Key, c) {
			continue // no link, or a link that is not active: not a card of the pass
		}
		id := c.BoardLink.TaskID
		class := classOf(in.Key, sv, id, c)
		if class != classLinked {
			plan.Skipped = append(plan.Skipped, id) // С-0
			// A task that is deleted, or in no board of a whole snapshot, has
			// nothing left to be written.
			if class == classDeleted || class == classMissing && allRead {
				plan.Gone = append(plan.Gone, id)
			}
			continue
		}
		t := sv.tasks[id]
		board := ownBoard(c.BoardLink.BoardID, sv, id, in.Rules)
		at, ok := t.on(board)
		if !ok {
			plan.Skipped = append(plan.Skipped, id)
			continue
		}
		task := t.task
		task.ColumnID = at.column
		plan.Items = append(plan.Items, decide(eff, in.Now, c, task, sv.boards[board], at))
	}
	return plan
}

func linkTask(c *native.Issue) int64 {
	if c.BoardLink == nil {
		return 0
	}
	return c.BoardLink.TaskID
}

// facts are the values of the table for one pair.
type facts struct {
	s, s0 string
	// c and o are the column of the task and its own board; c0 and o0 the ones
	// of the link.
	c, c0 int64
	o, o0 int64
	k, k0 bool
	// key is the key of the name of the column c.
	key   string
	m     string // состояние(c); "" when there is none
	u     time.Time
	cardT time.Time

	kc CardClass
	zc TaskClass
	// projectable: the card's value may be written into WEEEK (its last move
	// was not a machine one).
	projectable bool
}

func classifyPair(eff *effective, c *native.Issue, t client.Task, board client.BoardSnapshot, at place) facts {
	l := c.BoardLink
	f := facts{
		s: c.State, s0: l.State, c: at.column, c0: l.ColumnID, o: at.board, o0: l.BoardID,
		k: t.Completed, k0: l.Completed, key: at.key, m: eff.state(at.key), u: t.UpdatedAt, cardT: c.StateAt,
		projectable: !tracker.IsMachineReason(c.StateReason),
	}
	switch {
	case f.s == f.s0:
		f.kc = K0
	case tracker.IsMachineReason(c.StateReason):
		f.kc = K2
	case c.StateReason == tracker.ReasonWeeekMoved || c.StateReason == tracker.ReasonWeeekCompleted:
		f.kc = K3
	default:
		f.kc = K1
	}
	shifted := f.o != f.o0 || f.c != f.c0
	switch {
	case !shifted && f.k == f.k0:
		f.zc = Z0
	case !shifted:
		f.zc = Z3
	default:
		// On the same board a task whose column is gone was moved by WEEEK
		// itself, and takes no card along.
		c0Present := f.o != f.o0 || f.c0 == 0 ||
			slices.ContainsFunc(board.Columns, func(col client.Column) bool { return col.ID == f.c0 })
		if f.m != "" && c0Present {
			f.zc = Z1
		} else {
			f.zc = Z2
		}
	}
	return f
}

// completedInWeeek is "the task is completed in WEEEK" (ФТ-9).
func (f facts) completedInWeeek() bool { return f.k || f.m == native.StateDone }

// decide walks the table for one card (spec, "Порядок обработки одной
// карточки"). t is the task as it lies on its own board.
func decide(eff *effective, now time.Time, c *native.Issue, t client.Task, board client.BoardSnapshot, at place) *Item {
	f := classifyPair(eff, c, t, board, at)
	it := &Item{TaskID: t.ID, Card: c, Task: t, Board: at.board, CardClass: f.kc, TaskClass: f.zc, TaskState: f.m}
	d := &decider{eff: eff, now: now, board: board, at: at, f: f, it: it}

	// С-1 stands before the table, with the one exception С-2; both only while
	// a completed task closes its card.
	if eff.closeOnCompleted && notInWork(f.s) && f.completedInWeeek() && eff.hasDone() {
		if f.kc == K1 && eff.terminal(f.s0) && !eff.terminal(f.s) {
			d.deferred = true
			it.Rows = append(it.Rows, Row2)
		} else {
			d.forceDone(Row1)
			return it
		}
	}

	if f.kc == K1 {
		d.card()
	} else {
		d.task()
	}
	return it
}

type decider struct {
	eff *effective
	now time.Time
	// board is the own board of the task and at the place of the task on it.
	board client.BoardSnapshot
	at    place
	f     facts
	it    *Item
	// deferred: the card was reopened by a decision (С-2) and the forced done
	// is checked on the values after the projection.
	deferred bool
}

// forceDone is row С-1: the card to done with the reason weeek_completed;
// nothing is written to WEEEK. The agreed values are the ones the snapshot
// read.
func (d *decider) forceDone(r Row) {
	it, f := d.it, d.f
	it.Rows = append(it.Rows, r)
	it.Bucket = BucketForcedDone
	it.Act, it.From, it.To, it.Reason = ActMove, f.s, native.StateDone, tracker.ReasonWeeekCompleted
	it.Write = Projection{}
	it.Decision = nil
	it.Move = ""
	d.finish(native.StateDone, f.c, f.k, nil)
}

// finish builds the link to store: the own board, the state, the column and the
// flag after the item, the refusal recorded (or the one kept while the card
// stays in its state). The block is erased in the same write that moves the
// agreed state off its `from`.
func (d *decider) finish(state string, col int64, flag bool, refusal *native.BoardLinkConflict) {
	d.it.Link, d.it.Refusal = makeLink(d.it.Card.BoardLink, d.f.o, state, col, flag, refusal)
}

// makeLink is the link after a row: the old one with the agreed values
// replaced and the refusal block set (a new refusal replaces the block; one
// with the same from, to and column keeps the stored block and its first At)
// or erased (the agreed state left its `from`). It returns the refusal that is
// recorded in the link, nil when the row refuses nothing.
func makeLink(old *native.BoardLink, board int64, state string, col int64, flag bool, refusal *native.BoardLinkConflict) (native.BoardLink, *native.BoardLinkConflict) {
	l := *old.Clone()
	l.BoardID, l.State, l.ColumnID, l.Completed = board, state, col, flag
	switch {
	case refusal != nil:
		if o := l.Conflict; o != nil && o.From == refusal.From && o.To == refusal.To && o.ColumnID == refusal.ColumnID {
			refusal = o.Clone()
		}
		l.Conflict = refusal.Clone()
	case l.Conflict != nil && l.Conflict.From != state:
		l.Conflict = nil
	}
	return l, refusal
}

// targets are the targets of the projection of a card in state s (spec,
// "Цели и записи", п. 1–2): the column of the map, and, only while the flag
// follows the card, the flag set for done and cleared on a reopen.
func (d *decider) targets() (columnTarget, Flag) {
	f := d.f
	flag := FlagKeep
	switch {
	case !d.eff.markOnDone:
	case f.s == native.StateDone:
		flag = FlagSet
	case d.eff.terminal(f.s0) && !d.eff.terminal(f.s):
		flag = FlagClear
	}
	return d.eff.target(f.s, d.board, d.at), flag
}

// project makes the projection of the targets: a target is written only when
// the snapshot differs from it.
func (d *decider) project(col columnTarget, flag Flag) Projection {
	f := d.f
	p := Projection{Column: col.write}
	if (flag == FlagSet && !f.k) || (flag == FlagClear && f.k) {
		p.Flag = flag
	}
	return p
}

// after are the values of the task after the projection is confirmed: the
// written ones, and the snapshot's for what was not touched. key is the key of
// the name of the column the task is in then.
func (d *decider) after(p Projection, col columnTarget) (column int64, key string, k bool) {
	column, key, k = d.f.c, d.f.key, d.f.k
	if p.Column != 0 {
		column, key = p.Column, binding.NameKey(col.name)
	}
	switch p.Flag {
	case FlagSet:
		k = true
	case FlagClear:
		k = false
	}
	return column, key, k
}

// skipped records the move the decision asks for and the own board of the task
// cannot take.
func (d *decider) skipped(col columnTarget) {
	s := skippedMove(d.it.TaskID, d.board.Board, col.name, col.skip)
	d.it.Skip = &s
}

// recheck is the second look of С-1 for the card reopened by a decision (С-2):
// on the values after the writes the card, when it is not in work, closes as
// soon as the task is completed (by its flag, or by lying in the column of
// done).
func (d *decider) recheck(state, key string, k bool) bool {
	return d.deferred && notInWork(state) && (k || d.eff.state(key) == native.StateDone) && d.eff.hasDone()
}

// task handles the cards that were not moved by a decision (K0, K2, K3):
// rows С-3…С-9, the shift of the task carried to the card.
func (d *decider) task() {
	f, it := d.f, d.it
	if f.zc != Z1 {
		// С-3: the state is not expressed, nothing is written; a shifted card
		// of the machine or an echo, and a column to nowhere, are accepted.
		it.Rows = append(it.Rows, Row3)
		it.Bucket = BucketUnchanged
		if f.kc == K2 {
			it.Bucket = BucketSkippedMachine
		}
		d.accept(f.s)
		return
	}
	if f.m == f.s {
		// С-4: equal values.
		it.Rows = append(it.Rows, Row4)
		it.Bucket = BucketUnchanged
		d.accept(f.s)
		return
	}
	exit := d.eff.terminal(f.s) && !d.eff.terminal(f.m)
	switch {
	case !exit:
		// С-5: the task's move is carried to the card.
		it.Rows = append(it.Rows, Row5)
		it.Bucket, it.Move = BucketMoved, MoveToCard
		it.Act, it.From, it.To, it.Reason = ActMove, f.s, f.m, tracker.ReasonWeeekMoved
		d.accept(f.m)
	case f.s == native.StateDone:
		// С-6: no exit from done; the task goes back to the column of done.
		it.Rows = append(it.Rows, Row6)
		d.refuse(ReasonExitFromDone, FlagKeep, true)
	case f.kc == K0 && !f.k:
		// С-7: the parking is left by the sanctioned reopen.
		it.Rows = append(it.Rows, Row7)
		it.Bucket, it.Move = BucketMoved, MoveReopen
		it.Act, it.From, it.To = ActReopen, f.s, f.m
		d.accept(f.m)
	default:
		// С-8: the exit is refused.
		it.Rows = append(it.Rows, Row8)
		reason := ReasonCardAlsoMoved
		if f.k {
			reason = ReasonTaskCompleted
		}
		d.refuse(reason, FlagKeep, false)
	}
}

// accept finishes a row that writes nothing to WEEEK: the agreed values become
// the ones the snapshot read, the card ends in state; and row С-9 adds the
// restored flag when the card is done and the flag was cleared by a person.
func (d *decider) accept(state string) {
	f, it := d.f, d.it
	if d.eff.markOnDone && state == native.StateDone && f.k0 && !f.k && f.projectable {
		// С-9: the flag of a done card is set again (ФТ-10).
		it.Rows = append(it.Rows, Row9)
		it.Bucket, it.Move = BucketRefused, ""
		it.Write = Projection{Flag: FlagSet}
		d.finish(state, f.c, true, nil)
		return
	}
	d.finish(state, f.c, f.k, nil)
}

// refuse is a refused move of a card that stays where it is (С-6, С-8, С-12):
// the task is aligned to the card when the card's value may be projected, and
// the refusal is written on the link. The decision is taken and the agreed
// state advances even when the board of the task cannot take the column back:
// that alignment is not retried (ОВ-8.2). conditionalFlag is the flag of С-6:
// set only when a person cleared it.
func (d *decider) refuse(reason string, flag Flag, conditionalFlag bool) {
	f, it := d.f, d.it
	it.Bucket, it.Move = BucketRefused, ""
	var p Projection
	var col columnTarget
	if f.projectable {
		col = d.eff.target(f.s, d.board, d.at)
		if conditionalFlag && f.k0 && !f.k {
			flag = FlagSet
		}
		if !d.eff.markOnDone {
			flag = FlagKeep
		}
		p = d.project(col, flag)
		if col.skip != "" {
			d.skipped(col)
		}
	}
	it.Write = p
	column, _, k := d.after(p, col)
	d.finish(f.s, column, k, &native.BoardLinkConflict{
		From: f.s, To: f.m, ColumnID: f.c, Reason: reason, At: d.now,
	})
}

// card handles the cards moved by a decision (K1): rows С-10…С-13, the card's
// move carried to the task.
func (d *decider) card() {
	f, it := d.f, d.it
	switch {
	case f.zc != Z1:
		// С-10.
		it.Rows = append(it.Rows, Row10)
		d.projection()
	case f.m == f.s:
		// С-11: the states are equal; the flag goes by the projection.
		it.Rows = append(it.Rows, Row11)
		d.projection()
	case d.eff.terminal(f.s) && !d.eff.terminal(f.m):
		// С-12: the card was parked or closed by a decision and the task was
		// moved out by a person.
		it.Rows = append(it.Rows, Row12)
		reason := ReasonCardAlsoMoved
		flag := FlagKeep
		if f.s == native.StateDone {
			reason, flag = ReasonExitFromDone, FlagSet
		}
		d.refuse(reason, flag, false)
	default:
		d.conflict()
	}
}

// projection is the projection of the card's state into the task (С-10, С-11).
func (d *decider) projection() {
	p, pending := d.toWeeek()
	if d.it.Bucket == BucketForcedDone {
		return
	}
	switch {
	case p.Writes():
		d.it.Bucket, d.it.Move = BucketMoved, MoveToWeeek
	case pending:
		d.it.Bucket = BucketSkippedColumn
	default:
		d.it.Bucket = BucketUnchanged
	}
}

// toWeeek carries the card's state into the task (С-10, С-11 and the win of
// the card in С-13): the writes, the link and the forced done of a reopened
// card on the values after the writes, the only bucket it sets. When the own
// board of the task cannot take the column, the projection is pending: the
// agreed state stays as it was, so the next pass takes the same decision again.
func (d *decider) toWeeek() (p Projection, pending bool) {
	f, it := d.f, d.it
	col, flag := d.targets()
	p = d.project(col, flag)
	it.Write = p
	column, key, k := d.after(p, col)
	if d.recheck(f.s, key, k) {
		it.Rows = append(it.Rows, Row1)
		it.Bucket, it.Move = BucketForcedDone, ""
		it.Act, it.From, it.To, it.Reason = ActMove, f.s, native.StateDone, tracker.ReasonWeeekCompleted
		it.ForcedAfterWrite = p.Writes()
		d.finish(native.StateDone, column, k, nil)
		return p, false
	}
	state := f.s
	if col.skip != "" {
		state, pending = f.s0, true
		d.skipped(col)
	}
	d.finish(state, column, k, nil)
	return p, pending
}

// conflict is row С-13: both sides moved and they say different things; the
// newer wins, a tie and an unknown time go to WEEEK.
func (d *decider) conflict() {
	f, it := d.f, d.it
	it.Rows = append(it.Rows, Row13)
	dec := &Decision{CardTime: f.cardT, TaskTime: f.u}
	switch {
	case f.cardT.IsZero() || f.u.IsZero():
		dec.Winner, dec.Basis = WinnerWeeek, BasisUnknownTime
	case f.cardT.After(f.u):
		dec.Winner, dec.Basis = WinnerCard, BasisNewer
	case f.cardT.Equal(f.u):
		dec.Winner, dec.Basis = WinnerWeeek, BasisTie
	default:
		dec.Winner, dec.Basis = WinnerWeeek, BasisNewer
	}
	it.Decision = dec

	if dec.Winner == WinnerCard {
		p, pending := d.toWeeek()
		switch {
		case it.Bucket == BucketForcedDone:
		case pending && !p.Writes():
			it.Bucket = BucketSkippedColumn
		default:
			it.Bucket = BucketConflicts
		}
		return
	}
	it.Bucket = BucketConflicts

	// WEEEK wins: the card goes to the task's state. A card reopened by a
	// decision whose task is completed goes to done in the one move.
	if d.recheck(f.m, f.key, f.k) {
		it.Rows = append(it.Rows, Row1)
		it.Bucket = BucketForcedDone
		it.Act, it.From, it.To, it.Reason = ActMove, f.s, native.StateDone, tracker.ReasonWeeekCompleted
		d.finish(native.StateDone, f.c, f.k, nil)
		return
	}
	it.Act, it.From, it.To, it.Reason = ActMove, f.s, f.m, tracker.ReasonWeeekMoved
	d.finish(f.m, f.c, f.k, nil)
}
