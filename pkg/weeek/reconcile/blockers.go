package reconcile

import (
	"context"
	"errors"
	"sort"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/weeek/binding"
)

// The links "a subtask blocks its parent" (task-import spec, "Зависимости:
// подзадача блокирует родителя"): the last write step of the import. The link is
// the card of the subtask in the `blockers` of the card of its parent. It is
// only added, once: after it the subtask carries `blocker_placed` and the pass
// does not touch it again, so a blocker the operator removed does not come back
// and a blocker the operator added is never removed.

// SkipCycle is the reason of a skipped link: the parent already depends on the
// subtask (directly or through a chain).
const SkipCycle = "cycle"

// linkGroup is the subtasks of one parent whose link is to be placed.
type linkGroup struct {
	parent int64
	subs   []int64
}

// placeBlockerLinks runs after the cards were written, and also when the writes
// ended with an error: what was created is linked all the same. It fills
// Pass.BlockerSkips with the links the cycle check refused. It returns the
// first refusal of the native board that is not a card gone since the read.
func placeBlockerLinks(ctx context.Context, p *Pass, plan *importPlan) (err error) {
	groups, links := linkGroups(plan)
	var skips []binding.BlockerSkip
	defer func() { p.BlockerSkips = blockerSkips(p, skips) }()

	for _, g := range groups {
		var gskips []binding.BlockerSkip
		gskips, err = placeGroup(ctx, p, plan, g, links)
		skips = append(skips, gskips...)
		if err != nil {
			return err
		}
	}
	return nil
}

// linkGroups are the groups of links that wait to be placed, by ascending parent
// and, inside the group, ascending subtask, and the links of the cards the pass
// holds (the ones of the class "with a card" read by P4, with what P5 wrote on
// top of them). A link waits when the subtask has an active link with a parent
// and no flag, and the card of the parent has an active link: both tasks are in
// the snapshot on some read board, neither unfit nor deleted, and neither has
// its own board unread, because only such tasks have a link in the plan.
// Whatever boards the two lie on, or move to, does not matter.
func linkGroups(plan *importPlan) ([]linkGroup, map[int64]native.BoardLink) {
	links := make(map[int64]native.BoardLink, len(plan.active)+len(plan.written))
	for task, c := range plan.active {
		if plan.lost[task] || c.BoardLink == nil {
			continue
		}
		l := *c.BoardLink
		if plan.dropped[task] {
			l.BlockerPlaced = false
		}
		links[task] = l
	}
	for task, l := range plan.written {
		links[task] = l
	}

	byParent := map[int64][]int64{}
	for task, l := range links {
		if l.ParentTaskID == 0 || l.BlockerPlaced {
			continue
		}
		if l.ParentTaskID != task {
			if _, ok := links[l.ParentTaskID]; !ok {
				continue // the card of the parent is not there yet: the link waits
			}
		}
		byParent[l.ParentTaskID] = append(byParent[l.ParentTaskID], task)
	}
	out := make([]linkGroup, 0, len(byParent))
	for parent, subs := range byParent {
		sort.Slice(subs, func(i, j int) bool { return subs[i] < subs[j] })
		out = append(out, linkGroup{parent: parent, subs: subs})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].parent < out[j].parent })
	return out, links
}

// placeGroup places the links of one parent: the list of its blockers is read
// fresh, the subtasks that would close a cycle are set aside, the rest is
// appended in one write of the list, and then each placed subtask gets its flag.
func placeGroup(ctx context.Context, p *Pass, plan *importPlan, g linkGroup, links map[int64]native.BoardLink) ([]binding.BlockerSkip, error) {
	parentID := CardID(plan.key, g.parent)
	parent, err := p.Native.Get(parentID)
	if err != nil {
		if errors.Is(err, tracker.ErrNotFound) {
			return nil, nil // the card of the parent is gone; the next pass decides again
		}
		return nil, Native("read the blockers of a parent", err)
	}

	have := make(map[string]bool, len(parent.Blockers))
	for _, b := range parent.Blockers {
		have[b] = true
	}
	next := append([]string(nil), parent.Blockers...)
	var accepted []int64 // the subtasks that count as linked after this group
	var added int
	var skips []binding.BlockerSkip
	for _, sub := range g.subs {
		subID := CardID(plan.key, sub)
		if have[subID] {
			accepted = append(accepted, sub) // already there: the flag only
			continue
		}
		if native.WouldCreateCycle(p.Native, parentID, append(append([]string(nil), next...), subID)) {
			skips = append(skips, binding.BlockerSkip{TaskID: sub, ParentTaskID: g.parent, Reason: SkipCycle})
			continue
		}
		next = append(next, subID)
		have[subID] = true
		accepted = append(accepted, sub)
		added++
	}

	if added > 0 {
		if err := mayWrite(ctx, p); err != nil {
			return skips, err
		}
		if _, err := p.Native.Update(parentID, native.Patch{Blockers: &next}); err != nil {
			switch {
			case errors.Is(err, tracker.ErrNotFound):
				return skips, nil
			case native.ValidateBlockers(p.Native, parentID, next) != nil:
				// The operator closed a cycle between the check and the write:
				// nothing is flagged, the next pass checks again.
				return skips, nil
			}
			return skips, Native("place the blockers of a parent", err)
		}
		p.Wrote = true
	}

	for _, sub := range accepted {
		if err := mayWrite(ctx, p); err != nil {
			return skips, err
		}
		link := links[sub]
		link.BlockerPlaced = true
		if _, err := p.Native.Update(CardID(plan.key, sub), native.Patch{BoardLink: &link}); err != nil {
			if errors.Is(err, tracker.ErrNotFound) {
				continue
			}
			return skips, Native("mark a blocker as placed", err)
		}
		p.Wrote = true
	}
	return skips, nil
}

// blockerSkips is the readout of the pass: nil without a skip, else the full
// count and the first MaxBlockerSkipItems by ascending task. A pair that was not
// in the readout of the previous pass is logged once.
func blockerSkips(p *Pass, skips []binding.BlockerSkip) *binding.BlockerSkips {
	if len(skips) == 0 {
		return nil
	}
	sort.Slice(skips, func(i, j int) bool { return skips[i].TaskID < skips[j].TaskID })

	known := map[[2]int64]bool{}
	if lp := p.Binding.LastPass; lp != nil && lp.BlockerSkips != nil {
		for _, it := range lp.BlockerSkips.Items {
			known[[2]int64{it.TaskID, it.ParentTaskID}] = true
		}
	}
	for _, s := range skips {
		if !known[[2]int64{s.TaskID, s.ParentTaskID}] {
			p.Log.Warn("weeek sync: team=%s project=%d the link of task %d to its parent task %d is skipped: %s",
				p.Binding.TeamID, p.Ref.ProjectID, s.TaskID, s.ParentTaskID, s.Reason)
		}
	}

	out := &binding.BlockerSkips{Total: len(skips), Items: skips}
	if len(out.Items) > binding.MaxBlockerSkipItems {
		out.Items = out.Items[:binding.MaxBlockerSkipItems]
	}
	return out
}
