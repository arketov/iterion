package reconcile

import (
	"context"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// The temporary bridge of a v1 record over the snapshot of the project. A v1
// record names one board (its transitional field BoardID) and has no rules.
// The import is the one of the project, over that board alone, and takes every
// open task of it into the entry state (v1Choice). The status step has no v1
// form: it reads Pass.Project and the map by column names of every record, and
// a v1 record has none, so it carries no column of it. The bridge goes with the
// last writer of v1 records, with Pass.Snapshot, the v1 field of PassRef and
// the v1 branches of the import.

// v1Board finds the board of a v1 record in the snapshot of the project: found
// says it is in the board list, read that its columns and tasks were read.
func v1Board(s client.ProjectSnapshot, boardID int64) (snap client.Snapshot, found, read bool) {
	for _, b := range s.Boards {
		if b.Board.ID != boardID {
			continue
		}
		return client.Snapshot{
			Outcome: client.SnapshotOK, ProjectName: s.ProjectName, BoardName: b.Board.Name,
			Columns: b.Columns, Tasks: b.Tasks, Skipped: b.Skipped,
		}, true, b.Read
	}
	return client.Snapshot{}, false, false
}

// importBoards are the boards the import works over: every board of the
// project, or the one board of a v1 record.
func importBoards(p *Pass) []client.BoardSnapshot {
	if p.Ref.BoardID == 0 {
		return p.Project.Boards
	}
	for _, b := range p.Project.Boards {
		if b.Board.ID == p.Ref.BoardID {
			return []client.BoardSnapshot{b}
		}
	}
	return nil
}

// v1Choice is the ladder of a v1 record: every open task of its board, whoever
// it is assigned to and whatever its column, into the entry state, as long as
// the native board has it.
func v1Choice(p *Pass, t *surveyTask) (choice, verdict) {
	entry := p.Binding.EntryState
	if entry == "" {
		entry = binding.DefaultEntryState
	}
	if p.Board == nil || p.Board.StateByName(entry) == nil {
		return choice{}, verdictStateMissing
	}
	at, ok := t.on(p.Ref.BoardID)
	if !ok {
		return choice{}, verdictRuleMiss
	}
	return choice{state: entry, board: at.board, column: at.column}, verdictCreate
}

// entryDegradation says the entry state of a v1 record is not on the native
// board, nil when it is; the moment it was first noticed is kept while it is
// not. It is the whole degradation of a v1 record: its map of column ids no
// longer acts.
func entryDegradation(board *native.Board, entry string, prior *binding.Degraded, since time.Time) *binding.DegradedEntry {
	if entry == "" {
		entry = binding.DefaultEntryState
	}
	if board == nil || board.StateByName(entry) != nil {
		return nil
	}
	if prior != nil && prior.Entry != nil && !prior.Entry.Since.IsZero() {
		since = prior.Entry.Since
	}
	return &binding.DegradedEntry{Reason: binding.DegradedStateMissing, Since: since}
}

// unlessV1BoardUnread leaves a step out for a v1 record whose board was not
// read: nothing is decided about it.
func unlessV1BoardUnread(run StepFunc) StepFunc {
	return func(ctx context.Context, p *Pass) error {
		if p.Ref.BoardID != 0 && !p.v1Read {
			p.keepDegraded = true
			return nil
		}
		return run(ctx, p)
	}
}
