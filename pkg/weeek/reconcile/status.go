package reconcile

import (
	"fmt"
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
	BucketRaced          Bucket = "raced"
	BucketErrors         Bucket = "errors"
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
	// Card is the card as the pass read it; Task is the task of the snapshot.
	Card *native.Issue
	Task client.Task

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
	// is missing from the snapshot (gone, deleted or unfit).
	Skipped []int64
	// Degraded is the degradation level computed from the same inputs.
	Degraded binding.Degraded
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
	Raced          int
	Errors         int
}

// Moved is the bucket `moved`: its three parts together.
func (c Counts) Moved() int { return c.MovedToCard + c.MovedToWeeek + c.Reopened }

// Sum is the sum of the buckets of the identity (spec, "Корзины").
func (c Counts) Sum() int {
	return c.Unchanged + c.Moved() + c.ForcedDone + c.Conflicts + c.Refused + c.SkippedMachine + c.Raced + c.Errors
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
	// Key is the binding key, the identifier of the card of a task is computed
	// from it; BoardID is the board of the v1 record: only the cards whose own
	// board it is are planned.
	Key     string
	BoardID int64
	// Mapping is the map of the binding and Entry its entry state.
	Mapping []binding.MapRow
	Entry   string
	// Board is the declaration of the native board.
	Board *native.Board
	// Columns, Tasks are the whole snapshot of the WEEEK board.
	Columns []client.Column
	Tasks   []client.Task
	// Cards are the cards of the native board.
	Cards []*native.Issue
	// Now is the moment a new refusal is stamped with, and the moment the
	// degradation noticed for the first time is.
	Now time.Time
	// Prior is the degradation of the previous pass: the moment a row was
	// first noticed survives while the row degrades.
	Prior *binding.Degraded
}

// effective is the map in force of one pass (spec, "Действующая строка
// карты"): a row acts when its state is on the native board and its column is
// in the full list of the columns of the board.
type effective struct {
	board   *native.Board
	columns map[int64]bool
	byState map[string]int64
	byCol   map[int64]string
}

func newEffective(in PlanInput) *effective {
	e := &effective{
		board: in.Board, columns: map[int64]bool{}, byState: map[string]int64{}, byCol: map[int64]string{},
	}
	for _, c := range in.Columns {
		e.columns[c.ID] = true
	}
	for _, r := range in.Mapping {
		if in.Board == nil || in.Board.StateByName(r.State) == nil || !e.columns[r.ColumnID] {
			continue // inert
		}
		e.byState[r.State] = r.ColumnID
		e.byCol[r.ColumnID] = r.State
	}
	return e
}

// column is `столбец(x)`: 0 when there is no row in force for the state.
func (e *effective) column(state string) int64 { return e.byState[state] }

// state is `состояние(y)`: "" when there is no row in force for the column.
func (e *effective) state(col int64) string { return e.byCol[col] }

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

// PlanStatus computes the plan: for every card with an active link, the row of
// the table and everything the row writes.
func PlanStatus(in PlanInput) *Plan {
	eff := newEffective(in)
	plan := &Plan{}

	tasks := make(map[int64]client.Task, len(in.Tasks))
	for _, t := range in.Tasks {
		if t.Deleted {
			continue
		}
		if _, dup := tasks[t.ID]; !dup {
			tasks[t.ID] = t
		}
	}

	cards := append([]*native.Issue(nil), in.Cards...)
	sort.SliceStable(cards, func(i, j int) bool { return linkTask(cards[i]) < linkTask(cards[j]) })
	for _, c := range cards {
		l := c.BoardLink
		if l == nil || l.BoardID != in.BoardID || !activeLink(in.Key, c) {
			continue // no link, a link of another board or kind: not a card of the pass
		}
		t, ok := tasks[l.TaskID]
		if !ok {
			plan.Skipped = append(plan.Skipped, l.TaskID) // С-0
			continue
		}
		plan.Items = append(plan.Items, decide(eff, in, c, t))
	}
	plan.Degraded = computeDegraded(eff, in, plan)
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
	c, c0 int64
	k, k0 bool
	m     string // состояние(c); "" when there is none
	u     time.Time
	cardT time.Time

	kc CardClass
	zc TaskClass
	// projectable: the card's value may be written into WEEEK (its last move
	// was not a machine one).
	projectable bool
}

func classifyPair(eff *effective, c *native.Issue, t client.Task) facts {
	l := c.BoardLink
	f := facts{
		s: c.State, s0: l.State, c: t.ColumnID, c0: l.ColumnID, k: t.Completed, k0: l.Completed,
		m: eff.state(t.ColumnID), u: t.UpdatedAt, cardT: c.StateAt,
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
	switch {
	case f.c == f.c0 && f.k == f.k0:
		f.zc = Z0
	case f.c != f.c0:
		c0Present := f.c0 == 0 || eff.columns[f.c0]
		if f.m != "" && c0Present {
			f.zc = Z1
		} else {
			f.zc = Z2
		}
	default:
		f.zc = Z3
	}
	return f
}

// completedInWeeek is "the task is completed in WEEEK" (ФТ-9).
func (f facts) completedInWeeek() bool { return f.k || f.m == native.StateDone }

// decide walks the table for one card (spec, "Порядок обработки одной
// карточки").
func decide(eff *effective, in PlanInput, c *native.Issue, t client.Task) *Item {
	f := classifyPair(eff, c, t)
	it := &Item{TaskID: t.ID, Card: c, Task: t, CardClass: f.kc, TaskClass: f.zc, TaskState: f.m}
	d := &decider{eff: eff, in: in, f: f, it: it}

	// С-1 stands before the table, with the one exception С-2.
	if notInWork(f.s) && f.completedInWeeek() && eff.hasDone() {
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
	in  PlanInput
	f   facts
	it  *Item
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

// finish builds the link to store: the state, the column and the flag after the
// item, the refusal recorded (or the one kept while the card stays in its
// state). The block is erased in the same write that moves the agreed state
// off its `from`.
func (d *decider) finish(state string, col int64, flag bool, refusal *native.BoardLinkConflict) {
	d.it.Link, d.it.Refusal = makeLink(d.it.Card.BoardLink, state, col, flag, refusal)
}

// makeLink is the link after a row: the old one with the agreed values
// replaced and the refusal block set (a new refusal replaces the block; one
// with the same from, to and column keeps the stored block and its first At)
// or erased (the agreed state left its `from`). It returns the refusal that is
// recorded in the link, nil when the row refuses nothing.
func makeLink(old *native.BoardLink, state string, col int64, flag bool, refusal *native.BoardLinkConflict) (native.BoardLink, *native.BoardLinkConflict) {
	l := *old.Clone()
	l.State, l.ColumnID, l.Completed = state, col, flag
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
// "Проекция карточки в WEEEK", п. 1–2): the column of the row in force, the
// flag set for done and cleared on a reopen.
func (d *decider) targets() (int64, Flag) {
	f := d.f
	col := d.eff.column(f.s)
	flag := FlagKeep
	switch {
	case f.s == native.StateDone:
		flag = FlagSet
	case d.eff.terminal(f.s0) && !d.eff.terminal(f.s):
		flag = FlagClear
	}
	return col, flag
}

// project makes the projection of the targets: a target is written only when
// the snapshot differs from it.
func (d *decider) project(col int64, flag Flag) Projection {
	f := d.f
	var p Projection
	if col != 0 && col != f.c {
		p.Column = col
	}
	if (flag == FlagSet && !f.k) || (flag == FlagClear && f.k) {
		p.Flag = flag
	}
	return p
}

// after are the values of the task after the projection is confirmed: the
// written ones, and the snapshot's for what was not touched.
func (d *decider) after(p Projection) (int64, bool) {
	col, k := d.f.c, d.f.k
	if p.Column != 0 {
		col = p.Column
	}
	switch p.Flag {
	case FlagSet:
		k = true
	case FlagClear:
		k = false
	}
	return col, k
}

// recheck is the second look of С-1 for the card reopened by a decision (С-2):
// on the values after the writes the card, when it is not in work, closes as
// soon as the task is completed (by its flag, or by lying in the column of
// done).
func (d *decider) recheck(state string, col int64, k bool) bool {
	return d.deferred && notInWork(state) && (k || d.eff.state(col) == native.StateDone) && d.eff.hasDone()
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
	if state == native.StateDone && f.k0 && !f.k && f.projectable {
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
// the refusal is written on the link. conditionalFlag is the flag of С-6: set
// only when a person cleared it.
func (d *decider) refuse(reason string, flag Flag, conditionalFlag bool) {
	f, it := d.f, d.it
	it.Bucket, it.Move = BucketRefused, ""
	var p Projection
	if f.projectable {
		col := d.eff.column(f.s)
		if conditionalFlag {
			if f.k0 && !f.k {
				flag = FlagSet
			}
		}
		p = d.project(col, flag)
	}
	it.Write = p
	col, k := d.after(p)
	d.finish(f.s, col, k, &native.BoardLinkConflict{
		From: f.s, To: f.m, ColumnID: f.c, Reason: reason, At: d.in.Now,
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

// projection is the projection of the card's state into the task (С-10, С-11
// and the win of the card in С-13), the buckets and the link of it. A card
// reopened by a decision gets its forced done on the values after the writes.
func (d *decider) projection() {
	f, it := d.f, d.it
	col, flag := d.targets()
	p := d.project(col, flag)
	it.Write = p
	if p.Writes() {
		it.Bucket, it.Move = BucketMoved, MoveToWeeek
	} else {
		it.Bucket = BucketUnchanged
	}
	acol, ak := d.after(p)
	if d.recheck(f.s, acol, ak) {
		it.Rows = append(it.Rows, Row1)
		it.Bucket, it.Move = BucketForcedDone, ""
		it.Act, it.From, it.To, it.Reason = ActMove, f.s, native.StateDone, tracker.ReasonWeeekCompleted
		it.ForcedAfterWrite = p.Writes()
		d.finish(native.StateDone, acol, ak, nil)
		return
	}
	d.finish(f.s, acol, ak, nil)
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
	it.Bucket = BucketConflicts

	if dec.Winner == WinnerCard {
		col, flag := d.targets()
		p := d.project(col, flag)
		it.Write = p
		acol, ak := d.after(p)
		if d.recheck(f.s, acol, ak) {
			it.Rows = append(it.Rows, Row1)
			it.Bucket = BucketForcedDone
			it.Act, it.From, it.To, it.Reason = ActMove, f.s, native.StateDone, tracker.ReasonWeeekCompleted
			it.ForcedAfterWrite = p.Writes()
			d.finish(native.StateDone, acol, ak, nil)
			return
		}
		d.finish(f.s, acol, ak, nil)
		return
	}

	// WEEEK wins: the card goes to the task's state. A card reopened by a
	// decision whose task is completed goes to done in the one move.
	if d.recheck(f.m, f.c, f.k) {
		it.Rows = append(it.Rows, Row1)
		it.Bucket = BucketForcedDone
		it.Act, it.From, it.To, it.Reason = ActMove, f.s, native.StateDone, tracker.ReasonWeeekCompleted
		d.finish(native.StateDone, f.c, f.k, nil)
		return
	}
	it.Act, it.From, it.To, it.Reason = ActMove, f.s, f.m, tracker.ReasonWeeekMoved
	d.finish(f.m, f.c, f.k, nil)
}

// computeDegraded is the readout of the degradation of the map (spec, "Карта,
// инертность и удалённый столбец", п. 7) and of the entry state, computed from
// the whole snapshot. A row whose column is not in the full list is
// `column_missing`; a row whose state is not on the native board is
// `state_missing`; a row lacking both is reported as `column_missing`. The
// moment a row was first noticed is kept while the row degrades.
func computeDegraded(eff *effective, in PlanInput, plan *Plan) binding.Degraded {
	var out binding.Degraded
	prior := map[[3]string]time.Time{}
	if in.Prior != nil {
		for _, r := range in.Prior.Rows {
			prior[[3]string{r.State, fmt.Sprint(r.ColumnID), string(r.Reason)}] = r.Since
		}
	}
	for _, r := range in.Mapping {
		stateOK := in.Board != nil && in.Board.StateByName(r.State) != nil
		colOK := eff.columns[r.ColumnID]
		if stateOK && colOK {
			continue
		}
		row := binding.DegradedRow{State: r.State, ColumnID: r.ColumnID, ColumnName: r.ColumnName}
		if !colOK {
			row.Reason = binding.DegradedColumnMissing
			for _, it := range plan.Items {
				if it.Card.State == r.State {
					row.Affected++
				}
			}
		} else {
			row.Reason = binding.DegradedStateMissing
			for _, it := range plan.Items {
				if it.Task.ColumnID == r.ColumnID {
					row.Affected++
				}
			}
		}
		row.Since = in.Now
		if since, ok := prior[[3]string{r.State, fmt.Sprint(r.ColumnID), string(row.Reason)}]; ok && !since.IsZero() {
			row.Since = since
		}
		out.Rows = append(out.Rows, row)
	}
	entry := in.Entry
	if entry == "" {
		entry = binding.DefaultEntryState
	}
	if in.Board != nil && in.Board.StateByName(entry) == nil {
		e := &binding.DegradedEntry{Reason: binding.DegradedStateMissing, Since: in.Now}
		if in.Prior != nil && in.Prior.Entry != nil && !in.Prior.Entry.Since.IsZero() {
			e.Since = in.Prior.Entry.Since
		}
		out.Entry = e
	}
	return out
}
