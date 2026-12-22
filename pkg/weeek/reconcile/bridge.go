package reconcile

import (
	"context"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// The temporary bridge of a v1 record over the snapshot of the project. A v1
// record names one board (its transitional field BoardID) and has no rules.
// The import is the one of the project, over that board alone, and takes every
// open task of it into the entry state (v1Choice). The status step is still the
// one of v1: it gets the board in the v1 form, built from the snapshot, and for
// a v2 record, which names none, does nothing. The status of v2 reads
// Pass.Project instead and removes this file, with Pass.Snapshot, the v1 field
// of PassRef and the v1 branches of the import.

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

// onV1Board runs a v1 step only when the pass holds the whole board of a v1
// record. A step left out for a v1 record computes no degradation, so the
// record keeps its own.
func onV1Board(run StepFunc) StepFunc {
	return func(ctx context.Context, p *Pass) error {
		if !p.v1Read {
			if p.Ref.BoardID != 0 {
				p.keepDegraded = true
			}
			return nil
		}
		return run(ctx, p)
	}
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
