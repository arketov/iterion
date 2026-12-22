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
// P4 reads the cards of the native board in one list and works out the class
// of every task of the snapshot; P5 writes: it restores lost links, drops the
// flags of the links of the subtasks of a parent whose card is created anew,
// and creates the cards, each in one write together with its link.

// LinkKind is the kind of the link the integration writes on a card.
const LinkKind = "weeek"

// cardIDNamespace is the namespace of the identifier of a card born of a task.
// It is a stored data format: changing it, or the name below, cuts the tie
// between the cards that exist and their tasks and makes the next pass create
// them all again (data model, "Идентификатор карточки").
var cardIDNamespace = uuid.MustParse("b6f1e3a4-5c2d-4e8f-9a17-3d0c82e4f951")

// CardID is the identifier of the card of a task: `native:` plus the UUID
// version 5 over `weeek:<binding key>:<board>:<task>` (the numbers are decimal,
// without padding) in the namespace above. The identifier is computed, not
// issued: the primary key of both stores refuses a second card of the same
// task, and the card of a task is found by reading it by this identifier.
func CardID(key string, boardID, taskID int64) string {
	name := fmt.Sprintf("weeek:%s:%d:%d", key, boardID, taskID)
	return "native:" + uuid.NewSHA1(cardIDNamespace, []byte(name)).String()
}

// substituteTitle is the title of a card whose task has none.
func substituteTitle(taskID int64) string { return fmt.Sprintf("WEEEK #%d", taskID) }

// importPlan is what P4 hands to P5. Nothing in it outlives the pass.
type importPlan struct {
	key     string
	boardID int64
	// entry is the entry state of the binding, read once at the start of the
	// pass; entryOnBoard says the native board has it. Without it no card is
	// created (the degradation of the entry state is part 5's reading).
	entry        string
	entryOnBoard bool

	// restore are the cards that carry a computed identifier and no link.
	restore []restoreItem
	// create are the open tasks without a card, in the order of creation.
	create []client.Task
	// resets are the cards of subtasks whose flag "the blocker is placed" is
	// dropped because the card of their parent is created anew.
	resets []*native.Issue
	// active are the cards with an active link of the binding board, by task.
	active map[int64]*native.Issue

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
}

// ImportSteps returns the steps P4 and P5 of the import. The assembly adds
// the steps of the other parts to them.
func ImportSteps() Steps { return Steps{P4: onV1Board(stepReadCards), P5: onV1Board(stepImport)} }

// stepReadCards is P4: the cards of the board in one list, the class of every
// task of the snapshot, the plan of the import. It writes nothing.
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
	// The degradation is part 5's to compute; until it does, the readout of
	// the record carries over unchanged.
	if p.Binding.Degraded != nil {
		p.Degraded = cloneDegraded(*p.Binding.Degraded)
	}

	for _, s := range p.Snapshot.Skipped {
		p.Log.Warn("weeek sync: team=%s board=%d task %d is skipped as a whole: %s", p.Binding.TeamID, p.Ref.BoardID, s.ID, s.Reason)
	}
	p.imp = planImport(p, cards)
	return nil
}

func planImport(p *Pass, cards []*native.Issue) *importPlan {
	key := p.Binding.TeamID
	plan := &importPlan{
		key: key, boardID: p.Ref.BoardID, entry: p.Binding.EntryState, active: map[int64]*native.Issue{},
		written: map[int64]native.BoardLink{}, dropped: map[int64]bool{}, lost: map[int64]bool{},
	}
	if plan.entry == "" {
		plan.entry = binding.DefaultEntryState
	}
	plan.entryOnBoard = p.Board != nil && p.Board.StateByName(plan.entry) != nil

	byID := make(map[string]*native.Issue, len(cards))
	for _, c := range cards {
		byID[c.ID] = c
	}

	seen := map[int64]bool{}
	var candidates []client.Task
	for _, t := range p.Snapshot.Tasks {
		if seen[t.ID] {
			continue // a task listed twice is one task
		}
		seen[t.ID] = true
		if t.Deleted {
			continue // skipped as a whole
		}
		card := byID[CardID(key, plan.boardID, t.ID)]
		switch {
		case card == nil:
			if !t.Completed {
				candidates = append(candidates, t)
			}
		case card.BoardLink == nil:
			plan.restore = append(plan.restore, restoreItem{card: card, task: t})
		case card.BoardLink.Kind == LinkKind && card.BoardLink.BoardID == plan.boardID && card.BoardLink.TaskID == t.ID:
			plan.active[t.ID] = card
		default:
			p.Log.Warn("weeek sync: team=%s board=%d the card of task %d carries a link that is not its own (kind %q); the task is skipped", key, plan.boardID, t.ID, card.BoardLink.Kind)
		}
	}
	sort.Slice(plan.restore, func(i, j int) bool { return plan.restore[i].task.ID < plan.restore[j].task.ID })

	if plan.entryOnBoard {
		plan.create = creationOrder(candidates)
		plan.resets = flagResets(cards, plan)
	}
	return plan
}

// creationOrder is the order the cards are created in (spec, "Порядок
// создания"): a subtask after its parent when the parent is created in this
// pass too, the rest by ascending task identifier; the tasks whose parents
// close a cycle go by ascending identifier among themselves.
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
// this pass (spec, "Пересоздание карточки родителя"). The order is the order of
// creation of the parents, then ascending task.
func flagResets(cards []*native.Issue, plan *importPlan) []*native.Issue {
	subs := map[int64][]*native.Issue{}
	for _, c := range cards {
		l := c.BoardLink
		if l == nil || l.Kind != LinkKind || l.BoardID != plan.boardID || !l.BlockerPlaced || l.ParentTaskID == 0 {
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
			Kind: LinkKind, BoardID: plan.boardID, TaskID: r.task.ID, State: r.card.State,
			ColumnID: r.task.ColumnID, Completed: r.task.Completed, ParentTaskID: r.task.ParentID,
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
		title := strings.TrimSpace(t.Title)
		if title == "" {
			title = substituteTitle(t.ID)
		}
		link := native.BoardLink{
			Kind: LinkKind, BoardID: plan.boardID, TaskID: t.ID, State: plan.entry,
			ColumnID: t.ColumnID, ParentTaskID: t.ParentID,
		}
		_, err := p.Native.Create(native.Issue{
			ID: CardID(plan.key, plan.boardID, t.ID), Title: title, Body: t.Description, State: plan.entry,
			BoardLink: &link,
		})
		if err != nil {
			return Native("create a card", err)
		}
		plan.written[t.ID] = link
		p.Wrote = true
		p.Stats.Created++
	}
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
