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
// line shows. The steps P4…P8 fill them as part 5 and part 6 of the
// specification define; the core only reads them.
type Stats struct {
	// Cards is the number of cards of the native board (P4).
	Cards int
	// Created is the number of cards the import created.
	Created int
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
	// SkippedMachine and Raced are the buckets only the log shows.
	SkippedMachine int
	Raced          int
	// Errors is the bucket of cards a step failed on.
	Errors int
}

// Moved is the record's `moved`: the sum of the three kinds of a move.
func (s Stats) Moved() int { return s.MovedToCard + s.MovedToWeeek + s.Reopened }

// Pass is the state of one pass that the steps P4…P8 share. The core builds
// it after P3 (the snapshot is whole) and a step reads and fills the fields
// it owns; nothing in it survives the pass.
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
	// WEEEK is the client of this pass. It stops accepting calls after its
	// first error.
	WEEEK client.API
	// Snapshot is the whole snapshot of the WEEEK board (P3).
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
	// BlockerSkips is the readout of skipped blocker links (P5); nil when the
	// pass did not reach the placing of links or found no skip.
	BlockerSkips *binding.BlockerSkips
	// Degraded is the level P4 computed from the whole snapshot; it replaces
	// the record's on every pass that has the whole snapshot.
	Degraded binding.Degraded
	// UnconfirmedKey is the key of "the same write" (part 5) a step sets
	// before it returns an unconfirmed-write error; the core counts the
	// passes in a row by it.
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
}

// StepFunc is one of the steps P4…P8. It returns nil when the step is done,
// the error that ends the pass otherwise: an error of the client, an error
// wrapped by Native, or the end of ctx when the deadline came (the pass is
// then truncated, not failed). A step stops starting writes as soon as ctx is
// done.
type StepFunc func(ctx context.Context, p *Pass) error

// Steps are the extension points P4…P8 of the pass, in the order the
// architecture spec ("Единый порядок шагов") fixes. A nil step is empty: it
// does nothing, so a pass with every step empty reads the declaration and the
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
}

// step is a named extension point; the order of the slice is the order of the
// pass.
type step struct {
	name string
	run  StepFunc
	// readsCards marks P4: the cards and the degradation are known once it is
	// done, and a deadline after it only cuts the pass.
	readsCards bool
}

func (s Steps) ordered() []step {
	return []step{
		{name: "P4", run: s.P4, readsCards: true},
		{name: "P5", run: s.P5},
		{name: "P6", run: s.P6},
		{name: "P7", run: s.P7},
		{name: "P8", run: s.P8},
	}
}
