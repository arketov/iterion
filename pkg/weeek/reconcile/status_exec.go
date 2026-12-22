package reconcile

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/weeek/binding"
)

// The steps P6, P7 and P8 of the pass. P6 plans the status (status.go: a pure
// function); P7 carries out the cards whose plan writes nothing to WEEEK (stage
// A); P8 carries out the rest (stageb.go: stage B).
//
// What the status step leaves for the rest of the pass: the moves it skipped
// (Pass.Degraded.Skips, whole when Pass.SkipsDone), and the place of every task
// it decided about on its own board (Pass.Positions, for the labels).

// StageBFunc is the executor of stage B: the cards whose plan has a write to
// WEEEK (stageb.go: RunStageB). It carries the projection out in the order of the
// spec (the flag is set last and cleared first), confirms it by a read, writes
// the link with the confirmed values and moves the card the plan says moves
// after the write. The items come by ascending task. It is a seam so that a
// test can look at what the plan hands to stage B.
type StageBFunc func(ctx context.Context, p *Pass, items []*Item) error

// StatusSteps returns the steps P6, P7 and P8 of the status. A nil stageB is
// RunStageB.
func StatusSteps(stageB StageBFunc) Steps {
	if stageB == nil {
		stageB = RunStageB
	}
	return Steps{
		P6: stepPlanStatus,
		P7: stepStageA,
		P8: func(ctx context.Context, p *Pass) error {
			if p.Plan == nil {
				return nil
			}
			if err := stageB(ctx, p, p.Plan.Stage(StageB)); err != nil {
				return err
			}
			p.SkipsDone = true // every card of the plan was gone over
			return nil
		},
	}
}

// PassSteps returns every step of the pass that has a body: the import (P4,
// P5), the status (P6, P7, P8) and the labels (P8.1).
func PassSteps() Steps {
	s := ImportSteps()
	st := StatusSteps(nil)
	s.P6, s.P7, s.P8 = st.P6, st.P7, st.P8
	s.Labels = stepLabels
	s.Comments = stepComments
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

// stepPlanStatus is P6: the plan of the status over the snapshot of the project
// and the cards. The list of the cards is read again only when P5 wrote to the
// board. It writes nothing.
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
	b := p.Binding
	p.Plan = PlanStatus(PlanInput{
		Key: b.TeamID, Rules: b.ImportRules, StatusMap: b.StatusMap,
		MarkCompletedOnDone: b.MarkCompletedOnDone, CloseOnCompleted: b.CloseOnCompleted,
		Board: p.Board, Boards: p.Project.Boards, Cards: p.Cards, Now: p.Now(),
	})
	// A v1 record has no map by names: its whole degradation is its entry
	// state, and it stays as it was while its board is not read.
	if p.Ref.BoardID != 0 {
		p.Degraded = binding.Degraded{Entry: entryDegradation(p.Board, b.EntryState, b.Degraded, p.ClaimedAt)}
		p.keepDegraded = p.keepDegraded || !p.v1Read
	}
	// The skips are the readout of this pass alone: the cards put theirs back
	// as they are carried out.
	p.Degraded.Skips = nil
	for _, id := range p.Plan.Gone {
		p.settle(id)
	}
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
	if !it.Write.Writes() {
		// Nothing is written: the task is where the snapshot read it. Stage B
		// places a written one after its confirmation.
		p.place(it.TaskID, it.Task.ColumnID, it.Task.Completed)
	}

	switch it.Act {
	case ActMove:
		moved, changed, err := p.Native.SetStateFromReason(card.ID, it.From, it.To, it.Reason)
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
		p.noteCard(moved)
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
		if reopened, err := p.Native.Reopen(card.ID, it.To); err != nil {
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
				link, refusal = makeLink(f, it.Board, it.From, it.Task.ColumnID, it.Task.Completed, rf)
				linkChanged = !link.Equal(card.BoardLink)
			default:
				return fail("reopen a card", err)
			}
		} else {
			p.noteCard(reopened)
		}
	}

	if linkChanged {
		l := link
		updated, err := p.Native.Update(card.ID, native.Patch{BoardLink: &l})
		if err != nil {
			if errors.Is(err, tracker.ErrNotFound) {
				return raced() // the card was deleted: no link to write
			}
			return fail("write a link", err)
		}
		p.noteCard(updated)
	}

	p.Stats.add(bucket, move)
	p.settle(it.TaskID)
	logStageA(p, it, bucket, refusal)
	if it.Skip != nil {
		p.addSkip(*it.Skip)
		p.Log.Warn("weeek sync: team=%s task move skipped card=%s task=%d state=%s board=%d column=%q reason=%s",
			p.Binding.TeamID, card.ID, it.TaskID, card.State, it.Board, it.Skip.ColumnName, it.Skip.Reason)
	}
	return nil
}

// settle records that the pass decided about a task and left no write of it
// unconfirmed: a counter of unconfirmed writes of the task is over.
func (p *Pass) settle(task int64) {
	if p.settled == nil {
		p.settled = map[int64]bool{}
	}
	p.settled[task] = true
}

// unplace records that the place of a task is about to be changed and is not
// known until a confirming read tells it (place).
func (p *Pass) unplace(task int64) {
	if p.unplaced == nil {
		p.unplaced = map[int64]bool{}
	}
	p.unplaced[task] = true
}

// vanish records that the task was found deleted after the writes of the status.
func (p *Pass) vanish(task int64) {
	if p.vanished == nil {
		p.vanished = map[int64]bool{}
	}
	p.vanished[task] = true
}

// place records where the status step left a task on its own board, for the
// step of the labels.
func (p *Pass) place(task, column int64, completed bool) {
	delete(p.unplaced, task)
	if p.Positions == nil {
		p.Positions = map[int64]TaskPosition{}
	}
	p.Positions[task] = TaskPosition{Column: column, Completed: completed}
}

// addSkip adds a skipped move to the readout of the pass, one per task, by
// ascending task whatever the stage of the card.
func (p *Pass) addSkip(s binding.DegradedSkip) {
	i, found := slices.BinarySearchFunc(p.Degraded.Skips, s.TaskID, func(x binding.DegradedSkip, id int64) int {
		return compareID(x.TaskID, id)
	})
	if found {
		return
	}
	p.Degraded.Skips = slices.Insert(p.Degraded.Skips, i, s)
	p.Stats.Skips++
	switch s.Reason {
	case binding.SkipColumnAbsent:
		p.Stats.SkipsAbsent++
	case binding.SkipColumnAmbiguous:
		p.Stats.SkipsAmbiguous++
	}
}

// logStageA writes the lines of a resolved conflict and of a refusal at the
// level of a warning (spec, "Журнал конфликта", "Строка журнала"). The lines
// carry identifiers, states, columns and times; no title, no description, no
// token.
func logStageA(p *Pass, it *Item, bucket Bucket, refusal *native.BoardLinkConflict) {
	team, board := p.Binding.TeamID, it.Board
	if d := it.Decision; d != nil {
		p.Log.Warn("weeek sync: team=%s board=%d conflict resolved card=%s task=%d state=%s agreed_state=%s column=%d task_state=%s card_time=%s task_time=%s winner=%s basis=%s",
			team, board, it.Card.ID, it.TaskID, it.Card.State, it.Card.BoardLink.State, it.Task.ColumnID,
			orDash(it.TaskState), timeText(d.CardTime), timeText(d.TaskTime), d.Winner, d.Basis)
	}
	if bucket == BucketRefused && refusal == nil && it.Fired(Row9) {
		p.Log.Warn("weeek sync: team=%s board=%d completion flag of a done card restored card=%s task=%d column=%d",
			team, board, it.Card.ID, it.TaskID, it.Task.ColumnID)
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
	s.SkippedColumn += c.SkippedColumn
	s.Raced += c.Raced
	s.Errors += c.Errors
}
