package reconcile

import (
	"context"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// Stats are the counters of one pass: the ones the record keeps (created,
// moved, forced_done, conflicts, refused, errors) and the ones only the log
// line shows. The steps P4…P8.2 fill them as the parts of the specification
// define; the core only reads them.
type Stats struct {
	// Cards is the number of cards of the native board (P4).
	Cards int
	// Created is the number of cards the import created.
	Created int
	// Import are the numbers of the import besides Created.
	Import ImportStats
	// Processed is the number of cards a status plan was made for; it equals
	// the sum of the buckets in a pass without an error.
	Processed int
	// Unchanged is the bucket of cards that needed nothing.
	Unchanged int
	// MovedToCard, MovedToWeeek and Reopened are the three kinds of a move;
	// the record's `moved` is their sum.
	MovedToCard  int
	MovedToWeeek int
	Reopened     int
	ForcedDone   int
	Conflicts    int
	Refused      int
	// SkippedMachine, SkippedColumn and Raced are the buckets only the log
	// shows. SkippedColumn: the column of the target is absent or ambiguous on
	// the board of the task.
	SkippedMachine int
	SkippedColumn  int
	Raced          int
	// Errors is the bucket of cards a step failed on. In the result of the
	// pass it is replaced by the counter `errors` (see the core).
	Errors int
	// Skips is the number of moves the status step left out (the readout
	// `degraded.skips`); SkipsAbsent and SkipsAmbiguous are its two reasons.
	Skips          int
	SkipsAbsent    int
	SkipsAmbiguous int
	// Labels are the numbers of the label step (P8.1).
	Labels LabelStats
	// Comments are the numbers of the comment step (P8.2) and of the copies of
	// the import.
	Comments CommentStats
}

// ImportStats are the numbers of the import: the candidates and why they did
// not become cards.
type ImportStats struct {
	Candidates, RuleMiss, FilterMiss, DeferredState, DeferredTags, DeferredComments int
}

// LabelStats are the numbers of the label step.
type LabelStats struct {
	Processed, Unchanged, Agreed, ToCard, ToWeeek, Conflicts, Skipped, Errors, InertRows int
}

// CommentStats are the numbers of the comment step: the tasks whose comments
// were read, the comments written to each side and copied at creation, the
// records "in flight" at the end of the step and "undelivered", and the WEEEK
// comments without a time that could be read.
type CommentStats struct {
	Tasks, ToCard, ToWeeek, Copied, InFlight, Undelivered, NoTime int
}

// Moved is the record's `moved`: the sum of the three kinds of a move.
func (s Stats) Moved() int { return s.MovedToCard + s.MovedToWeeek + s.Reopened }

// Pass is the state of one pass that the steps P4…P8.2 share. The core builds
// it before P3 and fills the snapshot after it; a step reads and fills the
// fields it owns; nothing in it survives the pass.
type Pass struct {
	// Binding is the record the pass read at P1: the settings the pass works
	// by (map, entry state, interval).
	Binding binding.Binding
	// Ref is the owner and the address the pass holds since its claim.
	Ref binding.PassRef
	// ClaimedAt is the moment of the claim; Deadline is ClaimedAt plus the
	// budget: no write starts after it.
	ClaimedAt time.Time
	Deadline  time.Time

	// Board is the declaration of the native board read at P2: its states and
	// which of them are terminal.
	Board *native.Board
	// Native is the store of the native board's cards.
	Native native.BoardStore
	// WEEEK is the client of this pass. After an error of the level "binding"
	// or "pass" it takes no further call.
	WEEEK client.ProjectAPI
	// Project is the snapshot of the project (P3): every board, read or not
	// read with its reason, and the tags when the binding has a tag map. No
	// decision is made about a task of a board that was not read.
	Project client.ProjectSnapshot
	// Snapshot is the board of a v1 record in the v1 form, built from Project.
	//
	// Deprecated: the bridge of the v1 steps (bridge.go); empty on a v2 record.
	Snapshot client.Snapshot

	// Now is the clock of the replica.
	Now func() time.Time
	// Log is the logger of the pass (masks the known token value).
	Log *log.Logger

	// Cards are the cards of the native board, read at P4 in one list. P6
	// plans over them; it re-reads the list only when Wrote says P5 changed
	// the board.
	Cards []*native.Issue
	// Wrote says P5 wrote to the native board (a card was created, a link was
	// restored or a flag was dropped).
	Wrote bool
	// imp is what P4 worked out for P5: the classes of the tasks.
	imp *importPlan
	// Plan is the status plan P6 made; P7 and P8 carry it out. Nil until P6
	// ran.
	Plan *Plan

	// Stats are the counters of the pass.
	Stats Stats
	// Failures is the list of what the pass could not do (failures.go): the
	// boards and the tags that were not read come first, then what the steps
	// add with Fail. A pass that ends without an error and has items here is
	// `partial`.
	Failures []binding.Failure
	// BlockerSkips is the readout of skipped blocker links (P5); nil when the
	// pass did not reach the placing of links or found no skip.
	BlockerSkips *binding.BlockerSkips
	// Degraded is the level P4 computed from the whole snapshot; it replaces
	// the record's on every pass that read all the boards it works over and ran
	// P4.
	Degraded binding.Degraded
	// SkipsDone says the status step went over every card of the pass, so
	// Degraded.Skips is the whole readout; otherwise the record keeps the skips
	// it has.
	SkipsDone bool
	// CommentCursor is the cursor of the comment walk. The core presets it with
	// the cursor of the last result (zero when both comment directions are off);
	// P8.2 sets it to the first task it did not process whole, or to zero when
	// its walk is complete.
	CommentCursor int64
	// commentsRead are the tasks whose comments the import already read: the
	// step of the comments does not read them a second time.
	commentsRead map[int64]bool
	// Positions is where the status step left each task it decided about on its
	// own board: the written and confirmed values, else the snapshot's. A task
	// without an entry is where the snapshot read it.
	Positions map[int64]TaskPosition
	// unplaced are the tasks stage B wrote to, or set out to, and did not
	// confirm: where they lie is unknown. vanished are the ones its confirming
	// read found deleted: the later steps take no decision about them.
	unplaced, vanished map[int64]bool
	// view is the working view of the cards: the card as the last write of the
	// pass into the native board returned it (architecture spec, "Рабочий вид
	// карточек и запись связи").
	view map[string]*native.Issue
	// pairs are the rows of the tag map in force, worked out once (tagPairs).
	pairs     []tagPair
	pairsDone bool
	// UnconfirmedKey is the key of "the same write" (part 5) a step sets
	// before it returns an unconfirmed-write error; the core counts the
	// passes in a row by it. A step that goes on to the other tasks records its
	// unconfirmed writes with noteUnconfirmed instead.
	UnconfirmedKey string
	// Confirmed are the keys of the writes of this pass the confirming read
	// confirmed (or found the task gone after): a counter of unconfirmed writes
	// with one of these keys ends with the pass, whatever else the pass ends
	// with.
	Confirmed []string
	// EndedOnCard says the error that ended the pass belongs to a card, which
	// the step has already counted in Stats.Errors. Without it the core adds 1
	// to `errors` for an error that belongs to no card.
	EndedOnCard bool

	// step is the name of the step that runs (the dedupe of Failures).
	step string
	// v1Read says Snapshot holds the whole board of a v1 record, and
	// keepDegraded that a v1 step was left out, so the degradation of the record
	// stays (bridge.go).
	v1Read       bool
	keepDegraded bool
	// added are the items of Failures already there, by their key.
	added map[failureKey]bool
	// unconfirmed is the unconfirmed write of the pass that counts towards the
	// suspension: the one of the smallest task. settled are the tasks decided
	// with no write left unconfirmed.
	unconfirmed *unconfirmedWrite
	settled     map[int64]bool
}

// TaskPosition is where a task lies on its own board: its column and its flag
// of completion.
type TaskPosition struct {
	Column    int64
	Completed bool
}

// noteCard keeps the card a write of the pass returned.
func (p *Pass) noteCard(c *native.Issue) {
	if c == nil {
		return
	}
	if p.view == nil {
		p.view = map[string]*native.Issue{}
	}
	p.view[c.ID] = c
}

// current is the card as the pass knows it now: a step that writes the link
// takes it from here, so it does not undo what an earlier step advanced.
func (p *Pass) current(c *native.Issue) *native.Issue {
	if u, ok := p.view[c.ID]; ok {
		return u
	}
	return c
}

// unconfirmedWrite is a write the confirming read did not confirm: the key of
// "the same write", its task and the error.
type unconfirmedWrite struct {
	key  string
	task int64
	err  error
}

// noteUnconfirmed records an unconfirmed write. Of several in one pass only the
// one of the smallest task counts (status-sync spec, "Неподтверждённая
// запись", п. 1).
func (p *Pass) noteUnconfirmed(key string, task int64, err error) {
	if p.unconfirmed == nil || task < p.unconfirmed.task {
		p.unconfirmed = &unconfirmedWrite{key: key, task: task, err: err}
	}
}

// StepFunc is one of the steps P4…P8.2. It returns nil when the step is done,
// the error that ends the pass otherwise: an error of the client of the level
// "binding" or "pass", an error wrapped by Native, or the end of ctx when the
// deadline came (the pass is then truncated, not failed). A failure of one task
// is not returned: the step records it (Pass.Fail) and goes on. A step stops
// starting writes as soon as ctx is done.
type StepFunc func(ctx context.Context, p *Pass) error

// Steps are the extension points P4…P8.2 of the pass, in the order the
// architecture spec ("Шаги П0…П10") fixes. A nil step is empty: it does
// nothing, so a pass with every step empty reads the declaration and the
// snapshot, writes nothing to WEEEK and nothing to the native board, and
// records its result.
type Steps struct {
	// P4 reads the cards of the board in one list, determines the classes of
	// the tasks and the rows of the map in force, and computes Pass.Degraded.
	P4 StepFunc
	// P5 is the import: links, cards, blocker links.
	P5 StepFunc
	// P6 plans the status.
	P6 StepFunc
	// P7 executes stage A: the cards whose plan has no write to WEEEK.
	P7 StepFunc
	// P8 executes stage B: the cards whose plan writes to WEEEK, with the
	// confirming read and the link.
	P8 StepFunc
	// Labels is P8.1: the labels of the cards against the tags of the tasks.
	Labels StepFunc
	// Comments is P8.2: the comments, from the cursor.
	Comments StepFunc
}

// The names of the steps in the line of a truncated pass (`cut=`).
const (
	cutImport   = "import"
	cutStatus   = "status"
	cutLabels   = "labels"
	cutComments = "comments"
)

// step is a named extension point; the order of the slice is the order of the
// pass.
type step struct {
	name string
	// cut is the name the line of a pass truncated at this step carries.
	cut string
	run StepFunc
	// readsCards marks P4: the cards and the degradation are known once it is
	// done, and a deadline after it only cuts the pass.
	readsCards bool
}

func (s Steps) ordered() []step {
	return []step{
		{name: "P4", cut: cutImport, run: s.P4, readsCards: true},
		{name: "P5", cut: cutImport, run: s.P5},
		{name: "P6", cut: cutStatus, run: s.P6},
		{name: "P7", cut: cutStatus, run: s.P7},
		{name: "P8", cut: cutStatus, run: s.P8},
		{name: "P8.1", cut: cutLabels, run: s.Labels},
		{name: "P8.2", cut: cutComments, run: s.Comments},
	}
}
