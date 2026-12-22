package reconcile

import (
	"context"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// The temporary bridge of the v1 steps (the import and the status) over the
// snapshot of the project. A v1 record names one board (its transitional field
// BoardID); the bridge hands the v1 steps that board in the v1 form, built from
// the snapshot, and a v2 record names none, so for it the v1 steps do nothing.
// The import of v2 and the status of v2 read Pass.Project instead and remove
// this file, with Pass.Snapshot and the v1 field of PassRef.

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

// onV1Board runs a v1 step only when the pass holds the whole board of a v1
// record. A step left out computes no degradation, so the record keeps its own.
func onV1Board(run StepFunc) StepFunc {
	return func(ctx context.Context, p *Pass) error {
		if !p.v1Read {
			p.keepDegraded = true
			return nil
		}
		return run(ctx, p)
	}
}
