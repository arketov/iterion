package ops

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/reconcile"
)

// The lists the settings screen chooses from (R3, R5, R11, R12) are read from
// WEEEK at every call, with the saved token; nothing is cached and nothing of
// them is written into the binding.

// Columns lists the names of the columns over all boards of a project (R5):
// the list of the boards, then the columns of each. A board whose columns are
// not read is named in the answer with its error and the union says it is not
// complete; a failure that concerns the token, the rate or the whole request
// is the failure of the operation.
func (o *Ops) Columns(ctx context.Context, key string, projectID int64) (reconcile.ColumnUnion, []UnreadBoard, error) {
	var union reconcile.ColumnUnion
	var unread []UnreadBoard
	err := o.reader(ctx, key, func(ctx context.Context, cl client.ProjectAPI) error {
		boards, err := cl.Boards(ctx, projectID)
		if err != nil {
			return err
		}
		reads := make([]client.BoardSnapshot, 0, len(boards))
		for _, b := range boards {
			read := client.BoardSnapshot{Board: b}
			columns, err := cl.Columns(ctx, b.ID)
			switch {
			case err == nil:
				read.Read, read.Columns = true, columns
			case ctx.Err() != nil:
				// The budget of the request ran out: there is no answer, not
				// half of one.
				return err
			default:
				if l := client.LevelOf(err); l != client.LevelBoard && l != client.LevelTask {
					return err
				}
				errors.As(err, &read.Err)
				unread = append(unread, UnreadBoard{ID: b.ID, Name: b.Name, Err: err})
			}
			reads = append(reads, read)
		}
		union = reconcile.UnionColumns(reads)
		slices.SortStableFunc(unread, func(a, b UnreadBoard) int { return cmp.Compare(a.ID, b.ID) })
		return nil
	})
	if err != nil {
		return reconcile.ColumnUnion{}, nil, err
	}
	return union, unread, nil
}

// UnreadBoard is a board of the project whose columns were not read, with the
// error of the read: the caller maps it to its catalog.
type UnreadBoard struct {
	ID   int64
	Name string
	Err  error
}

// Member is a participant of the workspace.
type Member struct {
	// ID is the identifier in the form the settings keep it.
	ID   string
	Name string
	// Owner marks the participant the saved token belongs to.
	Owner bool
}

// Members lists the participants of the workspace with the owner of the token
// marked (R11). Both reads are needed: a list without the mark would make the
// wrong participant look like the owner.
func (o *Ops) Members(ctx context.Context, key string) (out []Member, err error) {
	err = o.reader(ctx, key, func(ctx context.Context, cl client.ProjectAPI) error {
		members, err := cl.Members(ctx)
		if err != nil {
			return err
		}
		me, err := cl.Me(ctx)
		if err != nil {
			return err
		}
		me = binding.NormalizeMemberID(me)
		for _, m := range members {
			id := binding.NormalizeMemberID(m.ID)
			out = append(out, Member{ID: id, Name: memberName(m), Owner: id == me})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Tags lists the tags of the workspace (R12).
func (o *Ops) Tags(ctx context.Context, key string) (out []client.Tag, err error) {
	err = o.reader(ctx, key, func(ctx context.Context, cl client.ProjectAPI) (err error) {
		out, err = cl.Tags(ctx)
		return err
	})
	return out, err
}
