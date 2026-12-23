package runview

import (
	"context"
	"fmt"

	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/workspacetrack"
)

// What a rewind refuses to restore because part of the run executed without
// workspace captures. Each function answers with the files.skip_reason to
// give, or "" to leave the rewind to the checks it makes for every run. A
// refusal comes before anything is banked or walked.

// inPlaceStretchRefusal is for a run with no isolated worktree, whose only
// source of files is the tracker.
func (s *Service) inPlaceStretchRefusal(ctx context.Context, run *store.Run, wf *ir.Workflow, cp *store.Checkpoint, pivot string) string {
	if s.workspaceTracker == nil {
		return ""
	}
	journal, err := LoadWorkspaceTrackingJournal(ctx, s.store, run.ID)
	if err != nil {
		return unreadableJournalReason(err)
	}
	latest, ok := journal.Latest()
	if !ok {
		return ""
	}
	if s.workspaceTracker.Head(run.ID) == "" {
		// Over the file cap is its own cause, with its own reason.
		if over, ok := s.workspaceTracker.(interface{ Overflowed(string) bool }); ok && over.Overflowed(run.ID) {
			return ""
		}
		return fmt.Sprintf("this run has no workspace snapshots: it ran with workspace tracking off (%s), "+
			"so there is nothing to restore its files from", latest.Cause())
	}
	anchor, found := preSnapshotAnchor(s.workspaceTracker, run.ID, pivot, loopIterationOf(wf, pivot, cp.LoopCounters))
	if !found {
		return unrecordedPivotReason(journal, pivot)
	}
	return anchorRefusal(journal, wf, pivot, anchor)
}

// worktreeStretchRefusal is for the tracker fallback of a run with an isolated
// worktree, taken once git's refs could not serve. The journal only matters
// where the answer would otherwise come from snapshots, or where neither git
// nor the tracker holds a state from before the pivot.
func (s *Service) worktreeStretchRefusal(ctx context.Context, run *store.Run, wf *ir.Workflow, cp *store.Checkpoint, pivot string) string {
	if s.workspaceTracker == nil {
		return ""
	}
	want := loopIterationOf(wf, pivot, cp.LoopCounters)
	anchor, found := preSnapshotAnchor(s.workspaceTracker, run.ID, pivot, want)
	if !found && hasPreNodeGitRef(run, pivot, want) {
		return ""
	}
	journal, err := LoadWorkspaceTrackingJournal(ctx, s.store, run.ID)
	switch {
	case err != nil && found:
		return unreadableJournalReason(err)
	case err != nil:
		return ""
	case found:
		return anchorRefusal(journal, wf, pivot, anchor)
	}
	return unrecordedPivotReason(journal, pivot)
}

// preSnapshotAnchor returns the iteration of the highest pre:<pivot> label at
// or below want.
func preSnapshotAnchor(tr workspacetrack.Tracker, runID, pivot string, want int) (int, bool) {
	for iter := want; iter >= 0; iter-- {
		if _, ok := tr.Resolve(runID, workspacetrack.Label(workspacetrack.PhasePre, pivot, iter)); ok {
			return iter, true
		}
	}
	return 0, false
}

// hasPreNodeGitRef reports whether git holds a pre-execution ref of the pivot
// for any iteration at or below want.
func hasPreNodeGitRef(run *store.Run, pivot string, want int) bool {
	for iter := want; iter >= 0; iter-- {
		ref := store.NodePreSnapshotRef(run.ID, pivot, iter)
		if _, err := runtime.RunGitIn(run.WorkDir, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
			return true
		}
	}
	return false
}

// anchorRefusal decides whether the journal still allows restoring the
// pre-execution snapshot of iteration m: every launch of the pivot without
// captures must be provably the execution that snapshot precedes, or an older
// one. The checks run in the order written, and where several launches answer
// one, the latest is named.
func anchorRefusal(j *WorkspaceTrackingJournal, wf *ir.Workflow, pivot string, m int) string {
	launches := j.Launches(pivot)
	var first *NodeLaunch // the first launch of iteration m
	for i := range launches {
		if launches[i].HasIteration && launches[i].Iteration == m {
			first = &launches[i]
			break
		}
	}
	if first != nil {
		if stretch, ok := j.StretchAt(first.Event.Seq); ok {
			// The label was written by a later launch, after this one had run.
			return fmt.Sprintf("%q first ran iteration %d with workspace tracking off (%s), so its pre-execution "+
				"snapshot was taken after it had already run — the workspace was left as-is "+
				"(see --list-snapshots, or rewind with --restore-scope none)", pivot, m, stretch.Cause())
		}
	}

	uncaptured := func(match func(NodeLaunch) bool) (NodeLaunch, UncapturedStretch, bool) {
		for i := len(launches) - 1; i >= 0; i-- {
			if stretch, ok := j.StretchAt(launches[i].Event.Seq); ok && match(launches[i]) {
				return launches[i], stretch, true
			}
		}
		return NodeLaunch{}, UncapturedStretch{}, false
	}
	ranAgain := func(l NodeLaunch, stretch UncapturedStretch) string {
		return fmt.Sprintf("%q ran again (iteration %d) with workspace tracking off (%s) after the pre-execution "+
			"snapshot of iteration %d was taken — restoring that one would discard work the checkpoint still claims, "+
			"so the workspace was left as-is (see --list-snapshots, or rewind with --restore-scope none)",
			pivot, l.Iteration, stretch.Cause(), m)
	}

	if l, stretch, ok := uncaptured(func(l NodeLaunch) bool { return l.HasIteration && l.Iteration > m }); ok {
		return ranAgain(l, stretch)
	}
	if first != nil {
		after := func(l NodeLaunch) bool { return l.HasIteration && l.Event.Seq > first.Event.Seq }
		// Nested loops repeat an iteration number for a different pass.
		if l, stretch, ok := uncaptured(func(l NodeLaunch) bool {
			return after(l) && l.IterationPath != "" && first.IterationPath != "" && l.IterationPath != first.IterationPath
		}); ok {
			return ranAgain(l, stretch)
		}
		// Without both paths, only a number a single loop counts names one pass.
		if countingLoops(wf, pivot) > 1 {
			if l, stretch, ok := uncaptured(func(l NodeLaunch) bool {
				return after(l) && (l.IterationPath == "" || first.IterationPath == "")
			}); ok {
				return ranAgain(l, stretch)
			}
		}
	}
	if _, stretch, ok := uncaptured(func(l NodeLaunch) bool { return !l.HasIteration }); ok {
		return fmt.Sprintf("%q ran with workspace tracking off (%s) in an execution that records no iteration number, "+
			"so its pre-execution snapshot cannot be shown to be current — the workspace was left as-is "+
			"(see --list-snapshots, or rewind with --restore-scope none)", pivot, stretch.Cause())
	}
	return ""
}

// countingLoops is how many loops count the node's iteration number: the set
// loopIterationOf takes the maximum over.
func countingLoops(wf *ir.Workflow, nodeID string) int {
	names := map[string]bool{}
	for name, loop := range wf.Loops {
		if loop != nil && loop.Body[nodeID] {
			names[name] = true
		}
	}
	for _, edge := range wf.Edges {
		if edge != nil && edge.LoopName != "" && (edge.From == nodeID || edge.To == nodeID) {
			names[edge.LoopName] = true
		}
	}
	return len(names)
}

// unrecordedPivotReason answers a pivot with no pre-execution state at all,
// when that is because it ran without captures.
func unrecordedPivotReason(j *WorkspaceTrackingJournal, pivot string) string {
	launches := j.Launches(pivot)
	for i := len(launches) - 1; i >= 0; i-- {
		if stretch, ok := j.StretchAt(launches[i].Event.Seq); ok {
			return fmt.Sprintf("no workspace snapshot was taken before %q: it ran with workspace tracking off (%s) — "+
				"see --list-snapshots for the recorded states, or rewind with --restore-scope none to skip "+
				"the workspace deliberately", pivot, stretch.Cause())
		}
	}
	return ""
}

func unreadableJournalReason(err error) string {
	return fmt.Sprintf("could not determine whether this run had stretches without workspace tracking "+
		"(its event log could not be read: %v) — the workspace was left as-is "+
		"(rewind with --restore-scope none to skip the workspace deliberately)", err)
}
