package reconcile

import (
	"context"
	"errors"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
)

// The steps P6 and P7 of the pass and the seam of P8. P6 plans the status
// (status.go: a pure function); P7 carries out the cards whose plan writes
// nothing to WEEEK (stage A); P8 is the seam stage B fills.

// StageBFunc is the executor of stage B: the cards whose plan has a write to
// WEEEK. It carries the projection out in the order of the spec (the flag is
// set last and cleared first), confirms it by a read, writes the link with the
// confirmed values and moves the card the plan says moves after the write.
// The items come by ascending task. Until the part that fills it is in, the
// pass runs StageBNotWired, which leaves the cards of stage B untouched.
type StageBFunc func(ctx context.Context, p *Pass, items []*Item) error

// StageBNotWired is the executor of stage B that does nothing: the card is not
// touched, the link is not advanced and no bucket counts it, so the next pass
// reads the same divergence again.
func StageBNotWired(context.Context, *Pass, []*Item) error { return nil }

// StatusSteps returns the steps P6, P7 and P8 of the status. A nil stageB is
// StageBNotWired.
func StatusSteps(stageB StageBFunc) Steps {
	if stageB == nil {
		stageB = StageBNotWired
	}
	return Steps{
		P6: stepPlanStatus,
		P7: stepStageA,
		P8: func(ctx context.Context, p *Pass) error {
			if p.Plan == nil {
				return nil
			}
			return stageB(ctx, p, p.Plan.Stage(StageB))
		},
	}
}

// PassSteps returns every step of the pass that has a body: the import (P4,
// P5) and the status (P6, P7, with the seam of P8 not wired).
func PassSteps() Steps {
	s := ImportSteps()
	st := StatusSteps(nil)
	s.P6, s.P7, s.P8 = st.P6, st.P7, st.P8
	return s
}

// Stage is the items of a stage, by ascending task.
func (p *Plan) Stage(s Stage) []*Item {
	var out []*Item
	for _, it := range p.Items {
		if it.Stage() == s {
			out = append(out, it)
		}
	}
	return out
}

// stepPlanStatus is P6: the plan of the status over the snapshot and the cards.
// The list of the cards is read again only when P5 wrote to the board. It
// writes nothing.
func stepPlanStatus(ctx context.Context, p *Pass) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.Wrote {
		cards, err := p.Native.List(native.ListFilter{})
		if err != nil {
			return Native("read the cards", err)
		}
		p.Cards = cards
		p.Stats.Cards = len(cards)
	}
	p.Plan = PlanStatus(PlanInput{
		Key: p.Binding.TeamID, BoardID: p.Ref.BoardID,
		Mapping: p.Binding.Mapping, Entry: p.Binding.EntryState,
		Board: p.Board, Columns: p.Snapshot.Columns, Tasks: p.Snapshot.Tasks,
		Cards: p.Cards, Now: p.Now(), Prior: p.Binding.Degraded,
	})
	p.Degraded = cloneDegraded(p.Plan.Degraded)
	return nil
}

// stepStageA is P7: the cards whose plan writes nothing to WEEEK. Each card is
// one bucket; the first failure of the native board ends the pass.
func stepStageA(ctx context.Context, p *Pass) error {
	if p.Plan == nil {
		return nil
	}
	for _, it := range p.Plan.Stage(StageA) {
		if err := runStageA(ctx, p, it); err != nil {
			return err
		}
	}
	return nil
}

// runStageA carries out one item: the move of the card (guarded: it lands only
// if the card is still in the state the pass read), then the link with the
// agreed values. A move that does not land leaves the link as it was and puts
// the card into `raced`; a move that fails is the error of the pass.
func runStageA(ctx context.Context, p *Pass, it *Item) error {
	card := it.Card
	bucket, move := it.Bucket, it.Move
	link, refusal := it.Link, it.Refusal

	linkChanged := !link.Equal(card.BoardLink)
	if it.Act != ActNone || linkChanged {
		if err := mayWrite(ctx, p); err != nil {
			return err
		}
	}

	raced := func() error {
		p.Stats.add(BucketRaced, "")
		return nil
	}
	fail := func(op string, err error) error {
		p.Stats.add(BucketErrors, "")
		p.EndedOnCard = true
		return Native(op, err)
	}

	switch it.Act {
	case ActMove:
		_, changed, err := p.Native.SetStateFromReason(card.ID, it.From, it.To, it.Reason)
		switch {
		case errors.Is(err, tracker.ErrNotFound), errors.Is(err, tracker.ErrTransitionRejected):
			// The card is gone, or the declaration of the board changed
			// between the read and the write (the guard of the terminal
			// states refuses a move the pass took for an ordinary one): the
			// next pass decides again.
			return raced()
		case err != nil:
			return fail("move a card", err)
		case !changed:
			return raced() // the operator was first
		}
	case ActReopen:
		cur, err := p.Native.Get(card.ID)
		switch {
		case errors.Is(err, tracker.ErrNotFound):
			return raced()
		case err != nil:
			return fail("read a card before the reopen", err)
		case cur.State != it.From:
			return raced() // the reopen does not check the source: the pass does
		}
		if _, err := p.Native.Reopen(card.ID, it.To); err != nil {
			switch {
			case errors.Is(err, tracker.ErrNotFound):
				return raced()
			case errors.Is(err, tracker.ErrTransitionRejected):
				// The board refuses the reopen at the unchanged state: a
				// refused move, recorded on the link; the task stays where the
				// person put it (stage A writes nothing to WEEEK).
				bucket, move = BucketRefused, ""
				f := card.BoardLink
				rf := &native.BoardLinkConflict{
					From: it.From, To: it.To, ColumnID: it.Task.ColumnID, Reason: ReasonBoardRefusedReopen, At: p.Now(),
				}
				link, refusal = makeLink(f, it.From, it.Task.ColumnID, it.Task.Completed, rf)
				linkChanged = !link.Equal(card.BoardLink)
			default:
				return fail("reopen a card", err)
			}
		}
	}

	if linkChanged {
		l := link
		if _, err := p.Native.Update(card.ID, native.Patch{BoardLink: &l}); err != nil {
			if errors.Is(err, tracker.ErrNotFound) {
				return raced() // the card was deleted: no link to write
			}
			return fail("write a link", err)
		}
	}

	p.Stats.add(bucket, move)
	logStageA(p, it, bucket, refusal)
	return nil
}

// logStageA writes the lines of a resolved conflict and of a refusal at the
// level of a warning (spec, "Журнал конфликта", "Строка журнала"). The lines
// carry identifiers, states, columns and times; no title, no description, no
// token.
func logStageA(p *Pass, it *Item, bucket Bucket, refusal *native.BoardLinkConflict) {
	team, board := p.Binding.TeamID, p.Ref.BoardID
	if d := it.Decision; d != nil && bucket == BucketConflicts {
		p.Log.Warn("weeek sync: team=%s board=%d conflict resolved card=%s task=%d state=%s agreed_state=%s column=%d task_state=%s card_time=%s task_time=%s winner=%s basis=%s",
			team, board, it.Card.ID, it.TaskID, it.Card.State, it.Card.BoardLink.State, it.Task.ColumnID,
			orDash(it.TaskState), timeText(d.CardTime), timeText(d.TaskTime), d.Winner, d.Basis)
	}
	if bucket == BucketRefused && refusal != nil {
		p.Log.Warn("weeek sync: team=%s board=%d terminal exit refused card=%s task=%d from=%s to=%s column=%d reason=%q",
			team, board, it.Card.ID, it.TaskID, refusal.From, refusal.To, refusal.ColumnID, refusal.Reason)
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func timeText(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.UTC().Format(time.RFC3339)
}

// add counts a card into its bucket of the pass.
func (s *Stats) add(b Bucket, m MoveKind) {
	var c Counts
	c.Add(b, m)
	s.Processed += c.Processed
	s.Unchanged += c.Unchanged
	s.MovedToCard += c.MovedToCard
	s.MovedToWeeek += c.MovedToWeeek
	s.Reopened += c.Reopened
	s.ForcedDone += c.ForcedDone
	s.Conflicts += c.Conflicts
	s.Refused += c.Refused
	s.SkippedMachine += c.SkippedMachine
	s.Raced += c.Raced
	s.Errors += c.Errors
}
