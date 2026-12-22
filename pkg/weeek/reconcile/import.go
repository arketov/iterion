package reconcile

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// The import of the tasks (task-import spec): the steps P4 and P5 of the pass.
// P4 reads the cards of the native board in one list, works out the class of
// every task of the project (classes.go), walks every candidate down the ladder
// of checks (ladder.go) and computes the degradation by names (degraded.go); P5
// writes: it restores lost links, drops the flags of the links of the subtasks
// of a parent whose card is created anew, and creates the cards, each in one
// write together with its link. The import writes nothing to WEEEK.

// LinkKind is the kind of the link the integration writes on a card.
const LinkKind = "weeek"

// cardIDNamespace is the namespace of the identifier of a card born of a task.
// It is a stored data format: changing it, or the name below, cuts the tie
// between the cards that exist and their tasks and makes the next pass create
// them all again (data model, "Идентификатор карточки").
var cardIDNamespace = uuid.MustParse("b6f1e3a4-5c2d-4e8f-9a17-3d0c82e4f951")

// CardID is the identifier of the card of a task: `native:` plus the UUID
// version 5 over `weeek:<binding key>:<task>` (the number is decimal, without
// padding) in the namespace above. The board takes no part: a task that moves to
// another board of the project keeps its one card. The identifier is computed,
// not issued: the primary key of both stores refuses a second card of the same
// task, and the card of a task is found by reading it by this identifier.
func CardID(key string, taskID int64) string {
	name := fmt.Sprintf("weeek:%s:%d", key, taskID)
	return "native:" + uuid.NewSHA1(cardIDNamespace, []byte(name)).String()
}

// substituteTitle is the title of a card whose task has none.
func substituteTitle(taskID int64) string { return fmt.Sprintf("WEEEK #%d", taskID) }

// importPlan is what P4 hands to P5. Nothing in it outlives the pass.
type importPlan struct {
	key string

	// restore are the cards that carry a computed identifier and no link.
	restore []restoreItem
	// create are the candidates that passed the ladder, in the order of
	// creation; choices says what each gets.
	create  []client.Task
	choices map[int64]choice
	// resets are the cards of subtasks whose flag "the blocker is placed" is
	// dropped because the card of their parent is created anew.
	resets []*native.Issue
	// active are the cards of the class "with a card", by task.
	active map[int64]*native.Issue

	// created are the tasks whose card this pass created: their labels and base
	// agreed at creation, the step of the labels leaves them alone.
	created map[int64]bool

	// What P5 wrote, for the placing of the blocker links: the links of the
	// cards it created or restored, the subtasks whose flag it dropped, and the
	// cards that turned out to be gone. Nothing of it needs a second read of
	// the list of the cards.
	written map[int64]native.BoardLink
	dropped map[int64]bool
	lost    map[int64]bool
}

type restoreItem struct {
	card *native.Issue
	task client.Task
	at   place
}

// ImportSteps returns the steps P4 and P5 of the import. The assembly adds
// the steps of the other parts to them.
func ImportSteps() Steps {
	return Steps{P4: unlessV1BoardUnread(stepReadCards), P5: unlessV1BoardUnread(stepImport)}
}

// stepReadCards is P4: the cards of the board in one list, the class of every
// task of the project, the plan of the import, the degradation by names. It
// writes nothing.
func stepReadCards(ctx context.Context, p *Pass) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cards, err := p.Native.List(native.ListFilter{})
	if err != nil {
		return Native("read the cards", err)
	}
	p.Cards = cards
	p.Stats.Cards = len(cards)

	sv := surveyProject(importBoards(p))
	for _, s := range sv.skipped {
		p.Log.Warn("weeek sync: team=%s project=%d board=%d task %d is skipped as a whole: %s",
			p.Binding.TeamID, p.Ref.ProjectID, s.board, s.task.ID, s.task.Reason)
	}
	plan, waiting := planImport(p, sv, cards)
	p.imp = plan

	if p.Ref.BoardID != 0 {
		// The degradation of a v1 record is the status step's; until it ran,
		// the readout of the record carries over unchanged.
		if p.Binding.Degraded != nil {
			p.Degraded = cloneDegraded(*p.Binding.Degraded)
		}
		return nil
	}
	p.Degraded = binding.Degraded{Rows: degradedRows(degradedInput{
		rules: p.Binding.ImportRules, statusMap: p.Binding.StatusMap, union: UnionColumns(sv.snapshots()),
		board: p.Board, sv: sv, waiting: waiting, linked: plan.active,
		prior: p.Binding.Degraded, since: p.ClaimedAt,
	})}
	return nil
}

// planImport classes every task of the project and walks the candidates down
// the ladder. waiting is, per rule, the number of candidates that passed the
// filter and whose first rule it is (the readout of a rule without its state).
func planImport(p *Pass, sv *survey, cards []*native.Issue) (plan *importPlan, waiting map[int]int) {
	key := p.Binding.TeamID
	plan = &importPlan{
		key: key, choices: map[int64]choice{}, active: map[int64]*native.Issue{}, created: map[int64]bool{},
		written: map[int64]native.BoardLink{}, dropped: map[int64]bool{}, lost: map[int64]bool{},
	}
	waiting = map[int]int{}

	byID := make(map[string]*native.Issue, len(cards))
	for _, c := range cards {
		byID[c.ID] = c
	}

	var candidates []client.Task
	var numbers ImportStats
	for _, id := range sv.taskIDs() {
		t := sv.tasks[id]
		card := byID[CardID(key, id)]
		switch classOf(key, sv, id, card) {
		case classCandidate:
			var ch choice
			var v verdict
			if p.Ref.BoardID != 0 {
				ch, v = v1Choice(p, t)
			} else {
				var row int
				ch, row, v = ruleLadder(p.Binding, p.Board, t)
				numbers.Candidates++
				switch v {
				case verdictRuleMiss:
					numbers.RuleMiss++
				case verdictFilterMiss:
					numbers.FilterMiss++
				case verdictStateMissing:
					numbers.DeferredState++
					waiting[row]++
				}
			}
			if v == verdictCreate && !tagsKnown(p, t.task) {
				v = verdictTagsUnknown
				numbers.DeferredTags++
			}
			if v == verdictCreate {
				candidates = append(candidates, t.task)
				plan.choices[id] = ch
			}
		case classLostLink:
			// A link restored without the tags would start with an empty base, and
			// the first divergence would take labels off the card: it waits too.
			if at, ok := boardByPlaces(p.Binding.ImportRules, t.places); ok && tagsKnown(p, t.task) {
				plan.restore = append(plan.restore, restoreItem{card: card, task: t.task, at: at})
			}
		case classForeignLink:
			p.Log.Warn("weeek sync: team=%s project=%d the card of task %d carries a link that is not its own (kind %q); the task is skipped",
				key, p.Ref.ProjectID, id, card.BoardLink.Kind)
		case classLinked:
			plan.active[id] = card
		}
	}
	p.Stats.Import = numbers

	plan.create = creationOrder(candidates)
	plan.resets = flagResets(cards, plan)
	return plan, waiting
}

// creationOrder is the order the cards are created in (spec, "Порядок
// создания"): a subtask after its parent when the parent is created in this
// pass too, the rest by ascending task identifier; the tasks whose parents
// close a cycle go by ascending identifier among themselves. The boards of the
// tasks take no part.
func creationOrder(candidates []client.Task) []client.Task {
	byID := make(map[int64]client.Task, len(candidates))
	ids := make([]int64, 0, len(candidates))
	for _, t := range candidates {
		byID[t.ID] = t
		ids = append(ids, t.ID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	// onCycle: the chain of parents of the task, within the candidates, comes
	// back to it.
	onCycle := make(map[int64]bool)
	for _, id := range ids {
		cur := byID[id].ParentID
		for steps := 0; steps <= len(ids); steps++ {
			t, ok := byID[cur]
			if !ok {
				break
			}
			if t.ID == id {
				onCycle[id] = true
				break
			}
			cur = t.ParentID
		}
	}

	out := make([]client.Task, 0, len(ids))
	done := make(map[int64]bool, len(ids))
	var visit func(id int64)
	visit = func(id int64) {
		if done[id] {
			return
		}
		done[id] = true
		t := byID[id]
		if _, ok := byID[t.ParentID]; ok && !onCycle[id] {
			visit(t.ParentID)
		}
		out = append(out, t)
	}
	for _, id := range ids {
		visit(id)
	}
	return out
}

// flagResets are the cards whose flag "the blocker is placed" is dropped: the
// active links with `parent_task_id` equal to a task whose card is created in
// this pass (spec, "Пересоздание карточки родителя"), wherever the subtask
// lies. The order is the order of creation of the parents, then ascending task.
func flagResets(cards []*native.Issue, plan *importPlan) []*native.Issue {
	subs := map[int64][]*native.Issue{}
	for _, c := range cards {
		l := c.BoardLink
		if !activeLink(plan.key, c) || !l.BlockerPlaced || l.ParentTaskID == 0 {
			continue
		}
		subs[l.ParentTaskID] = append(subs[l.ParentTaskID], c)
	}
	var out []*native.Issue
	for _, t := range plan.create {
		group := subs[t.ID]
		sort.Slice(group, func(i, j int) bool { return group[i].BoardLink.TaskID < group[j].BoardLink.TaskID })
		out = append(out, group...)
	}
	return out
}

// stepImport is P5: restore the lost links, drop the flags, create the cards,
// then place the blocker links. The first refusal of the native board ends the
// writes of the import; what was created stays.
func stepImport(ctx context.Context, p *Pass) error {
	plan := p.imp
	if plan == nil {
		return errors.New("import: the cards were not read before the import (P5 ran without P4)")
	}
	err := writeImport(ctx, p, plan)
	if perr := placeBlockerLinks(ctx, p, plan); err == nil {
		err = perr
	}
	return err
}

func writeImport(ctx context.Context, p *Pass, plan *importPlan) error {
	for _, r := range plan.restore {
		if err := mayWrite(ctx, p); err != nil {
			return err
		}
		link := &native.BoardLink{
			Kind: LinkKind, BoardID: r.at.board, TaskID: r.task.ID, State: r.card.State,
			ColumnID: r.at.column, Completed: r.task.Completed, ParentTaskID: r.task.ParentID,
		}
		// The base of a restored link is what both sides hold now.
		if _, tagged, pairs := p.creationLabels(r.task); len(pairs) > 0 {
			held := cardSet(pairs, r.card.Labels)
			for i := range held {
				held[i] = held[i] && tagged[i]
			}
			link.LabelBase = agreedBase(pairs, held)
		}
		if _, err := p.Native.Update(r.card.ID, native.Patch{BoardLink: link}); err != nil {
			if errors.Is(err, tracker.ErrNotFound) {
				plan.lost[r.task.ID] = true
				continue // the card is gone; the next pass decides again
			}
			return Native("restore a link", err)
		}
		plan.written[r.task.ID] = *link
		p.Wrote = true
	}
	for _, c := range plan.resets {
		if err := mayWrite(ctx, p); err != nil {
			return err
		}
		link := c.BoardLink.Clone()
		link.BlockerPlaced = false
		if _, err := p.Native.Update(c.ID, native.Patch{BoardLink: link}); err != nil {
			if errors.Is(err, tracker.ErrNotFound) {
				plan.lost[c.BoardLink.TaskID] = true
				continue
			}
			return Native("drop the flag of a link", err)
		}
		plan.dropped[c.BoardLink.TaskID] = true
		p.Wrote = true
	}
	for _, t := range plan.create {
		if err := mayWrite(ctx, p); err != nil {
			return err
		}
		var copies commentCopies
		if p.Binding.CommentsFromWeeek {
			var deferred bool
			var err error
			copies, deferred, err = p.copyComments(ctx, t.ID)
			if err != nil {
				return err
			}
			if deferred {
				p.Stats.Import.DeferredComments++
				continue // no card without its comments: the next pass tries again
			}
			// The read may have waited for the client's limit.
			if err := mayWrite(ctx, p); err != nil {
				return err
			}
		}
		if err := createCard(p, plan, t, copies); err != nil {
			return err
		}
	}
	return nil
}

// createCard creates the card of a candidate in one write, together with its
// labels, its link, the base of the labels and the copies of the comments with
// their pairs: a card without the link, with labels and no base, or with copies
// and no pairs, and a failure between the two, cannot happen.
func createCard(p *Pass, plan *importPlan, t client.Task, copies commentCopies) error {
	ch := plan.choices[t.ID]
	title := strings.TrimSpace(t.Title)
	if title == "" {
		title = substituteTitle(t.ID)
	}
	link := native.BoardLink{
		Kind: LinkKind, BoardID: ch.board, TaskID: t.ID, State: ch.state,
		ColumnID: ch.column, ParentTaskID: t.ParentID,
	}
	labels, held, pairs := p.creationLabels(t)
	link.LabelBase = agreedBase(pairs, held)
	link.CommentPairs = copies.pairs
	id := CardID(plan.key, t.ID)
	_, err := p.Native.Create(native.Issue{
		ID: id, Title: title, Body: t.Description, State: ch.state, Labels: labels, BoardLink: &link,
		Comments: copies.comments,
	})
	if err != nil {
		// The stores have no typed "the identifier is taken": the card is read.
		// It is there when another pass created it first, which is what this one
		// wanted; its link is that pass's and is not written over.
		if _, gerr := p.Native.Get(id); gerr == nil {
			return nil
		}
		// A card that is too large by its text or its copies says nothing about
		// the next one: it is listed and waits, the others are created.
		if documentTooLarge(err) {
			p.AddFailure(binding.Failure{
				Kind: binding.FailureTask, Operation: OpWriteCardLink, Class: string(ClassNativeBoardFailed),
				Message: textCardTooLarge, TaskID: t.ID,
			})
			return nil
		}
		return Native("create a card", err)
	}
	plan.written[t.ID] = link
	plan.created[t.ID] = true
	p.Wrote = true
	p.Stats.Created++
	p.Stats.Comments.Copied += len(copies.comments)
	return nil
}

// mayWrite is the check of the lease before every write of the import: the
// deadline of the pass is the lease's guarantee, so no write starts after it.
func mayWrite(ctx context.Context, p *Pass) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !p.Now().Before(p.Deadline) {
		return ErrDeadline
	}
	return nil
}
