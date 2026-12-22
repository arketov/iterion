package reconcile

import (
	"context"
	"errors"
	"slices"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// The step of the labels, P8.1 (label-sync spec): for every card whose task
// takes part in the pass, the set of the tags of the task and the set of the
// labels of the card are compared with the base of the link (labelsets.go), the
// side that did not move takes the set of the one that did, and the base is
// advanced only once both sides hold the same set. Labels are written with the
// relative write of the board only, never as a whole list: a one-shot trigger
// label that a subscription took off since the pass read the card stays off.

// stepLabels is P8.1. It works over the cards the status plan was made for; a
// card created in this pass agreed its labels at creation and takes no part.
func stepLabels(ctx context.Context, p *Pass) error {
	if len(p.Binding.TagMap) == 0 || p.Plan == nil {
		return nil // nothing is mapped: no tag, label or base is touched
	}
	pairs, read := p.tagPairs()
	for _, it := range p.Plan.Items {
		if p.vanished[it.TaskID] || (p.imp != nil && p.imp.created[it.TaskID]) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		l := &p.Stats.Labels
		card := p.current(it.Card)
		// Without the tags of the workspace or of the task there is no decision
		// (Л-0г, Л-0д).
		if !read || !it.Task.TagsKnown {
			l.count(&l.Skipped)
			continue
		}
		base := baseSet(pairs, card.BoardLink.LabelBase)
		weeek := taskSet(pairs, it.Task.Tags)
		held := cardSet(pairs, card.Labels)

		var err error
		switch decideLabels(base, weeek, held) {
		case labelsUnchanged:
			l.count(&l.Unchanged)
		case labelsAgreed:
			err = p.advanceBase(ctx, card, pairs, weeek, &l.Agreed)
		case labelsToCard:
			err = p.labelsIntoCard(ctx, it, card, pairs, weeek, held, false)
		case labelsConflict:
			err = p.labelsIntoCard(ctx, it, card, pairs, weeek, held, true)
		case labelsToWeeek:
			err = p.labelsIntoTask(ctx, it, card, pairs, weeek, held)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// labelsIntoCard carries the set of WEEEK onto the card (Л-3, Л-5): one
// relative write, confirmed by the card it returns. Nothing is written into
// WEEEK. A card whose mapped labels somebody changed in the meantime does not
// hold the set: the base stays and the next pass decides again.
func (p *Pass) labelsIntoCard(ctx context.Context, it *Item, card *native.Issue, pairs []tagPair, weeek, held pairSet, conflict bool) error {
	l := &p.Stats.Labels
	add, remove := labelDelta(pairs, weeek, held)
	if err := mayWrite(ctx, p); err != nil {
		return err
	}
	updated, _, err := p.Native.AdjustLabels(card.ID, add, remove)
	switch {
	case errors.Is(err, tracker.ErrNotFound):
		l.count(&l.Skipped) // the card was deleted since the pass read it
		return nil
	case err != nil:
		l.count(&l.Errors)
		return Native("write the labels of a card", err)
	}
	p.noteCard(updated)
	if updated.BoardLink == nil || !slices.Equal(cardSet(pairs, updated.Labels), weeek) {
		l.count(&l.Skipped)
		return nil
	}
	bucket := &l.ToCard
	if conflict {
		bucket = &l.Conflicts
		p.Log.Warn("weeek sync: team=%s project=%d label conflict resolved card=%s task=%d winner=weeek added=%d removed=%d",
			p.Binding.TeamID, p.Ref.ProjectID, card.ID, it.TaskID, len(add), len(remove))
	}
	return p.advanceBase(ctx, updated, pairs, weeek, bucket)
}

// labelsIntoTask carries the set of the card into the tags of the task (Л-4):
// one write of the whole tag set and one confirming read, which also checks
// that the write moved nothing else of the task.
func (p *Pass) labelsIntoTask(ctx context.Context, it *Item, card *native.Issue, pairs []tagPair, weeek, held pairSet) error {
	l := &p.Stats.Labels
	// A status write of this pass that was not confirmed leaves the place of the
	// task unknown, and the guard of the confirming read would take the status
	// write for a side effect of the tag write: the tags wait for the next pass.
	if p.unplaced[it.TaskID] {
		l.count(&l.Skipped)
		return nil
	}
	at, ok := p.Positions[it.TaskID]
	if !ok {
		at = TaskPosition{Column: it.Task.ColumnID, Completed: it.Task.Completed}
	}
	tags := wantedTags(pairs, weeek, held, it.Task.Tags)

	if err := mayWrite(ctx, p); err != nil {
		return err
	}
	if err := p.WEEEK.SetTags(ctx, it.TaskID, tags); err != nil {
		return p.failLabels(ctx, it.TaskID, OpWriteTags, err)
	}
	if err := mayWrite(ctx, p); err != nil {
		return err
	}
	conf, err := p.WEEEK.Confirm(ctx, it.TaskID, it.Board, client.Expect{
		TagsSet: true, Tags: tags,
		Guard: &client.Guard{
			Title: it.Task.Title, Description: it.Task.Description, ParentID: it.Task.ParentID,
			Completed: at.Completed, Column: at.Column,
		},
	})
	if err != nil {
		var ce *client.Error
		if errors.As(err, &ce) && ce.Class == client.ClassContractUnconfirmed && ce.Write != nil {
			p.Log.Error("weeek sync: team=%s project=%d the tag write had a side effect task=%d: %s",
				p.Binding.TeamID, p.Ref.ProjectID, it.TaskID, ce.Reason)
		}
		// An unconfirmed tag set does not count towards the suspension of the
		// binding (noteUnconfirmed): the labels must not stop the statuses.
		return p.failLabels(ctx, it.TaskID, OpConfirmTask, err)
	}
	if conf.Gone {
		l.count(&l.Skipped)
		return nil
	}
	return p.advanceBase(ctx, card, pairs, held, &l.ToWeeek)
}

// advanceBase makes the base of the link the set both sides hold and counts the
// card into the bucket. The pairs of rows that are not in force leave the base;
// a base equal to the stored one is not written. The link is the one of the
// working view, so what an earlier step of the pass advanced stays.
func (p *Pass) advanceBase(ctx context.Context, card *native.Issue, pairs []tagPair, held pairSet, bucket *int) error {
	l := &p.Stats.Labels
	link := card.BoardLink.Clone()
	link.LabelBase = agreedBase(pairs, held)
	if link.Equal(card.BoardLink) {
		l.count(bucket)
		return nil
	}
	if err := mayWrite(ctx, p); err != nil {
		return err
	}
	updated, err := p.Native.Update(card.ID, native.Patch{BoardLink: link})
	switch {
	case errors.Is(err, tracker.ErrNotFound):
		l.count(&l.Skipped)
		return nil
	case err != nil:
		l.count(&l.Errors)
		return Native("write a link", err)
	}
	p.noteCard(updated)
	l.count(bucket)
	return nil
}

// failLabels counts a card whose tag write or confirming read failed and records
// the item of the task. An error that ends the pass is handed up.
func (p *Pass) failLabels(ctx context.Context, task int64, operation string, err error) error {
	if isContextEnd(err) || errors.Is(err, ErrDeadline) || ctx.Err() != nil {
		return err
	}
	l := &p.Stats.Labels
	l.count(&l.Errors)
	return p.Fail(binding.FailureTask, operation, task, err)
}

// count puts one card into a bucket of the step: `processed` is the sum of the
// buckets.
func (s *LabelStats) count(bucket *int) {
	s.Processed++
	*bucket++
}

// tagPairs are the rows of the tag map in force in this pass; read is false when
// the tags of the workspace were not read, and nothing is decided by them then.
// The rows are worked out once per pass, with one warning line per inert row.
func (p *Pass) tagPairs() (pairs []tagPair, read bool) {
	if !p.Project.TagsRead {
		return nil, false
	}
	if !p.pairsDone {
		var inert []inertRow
		p.pairs, inert = pairsInForce(p.Binding.TagMap, p.Project.Tags)
		p.pairsDone = true
		p.Stats.Labels.InertRows = len(inert)
		for _, r := range inert {
			p.Log.Warn("weeek sync: team=%s project=%d a row of the tag map is inert tag=%d label=%q reason=%s",
				p.Binding.TeamID, p.Ref.ProjectID, r.row.TagID, r.row.Label, r.reason)
		}
	}
	return p.pairs, true
}

// tagsKnown says the pass may decide about a task by its tags: the binding maps
// none, or the tags of the workspace and of the task were read. A card is a
// decision about state, so it waits otherwise.
func tagsKnown(p *Pass, t client.Task) bool {
	return len(p.Binding.TagMap) == 0 || p.Project.TagsRead && t.TagsKnown
}

// creationLabels are the labels a new link starts with: the ones of the rows in
// force whose tag the task carries, in the order of the map.
func (p *Pass) creationLabels(t client.Task) (labels []string, held pairSet, pairs []tagPair) {
	if len(p.Binding.TagMap) == 0 {
		return nil, nil, nil
	}
	pairs, _ = p.tagPairs()
	held = taskSet(pairs, t.Tags)
	for i, r := range pairs {
		if held[i] {
			labels = append(labels, r.label)
		}
	}
	return labels, held, pairs
}
