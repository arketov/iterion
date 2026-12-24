package runview

import (
	"context"
	"fmt"

	"github.com/arketov/iterion/pkg/store"
)

// What the node changes view answers for an execution that ran without
// workspace captures. Such an execution wrote no labels, so whatever the
// snapshots hold under the same node and iteration belongs to another one.

// nodeChangesStretchReason is the reason that replaces the answer the snapshots
// would give for this node, or "" to leave the request to the checks made for
// every run. A negative iteration asks for the latest launch.
//
// A run with an isolated worktree writes git refs in every execution but one
// answering a pause, so only those count for it, and only for a launch the
// engine would have closed with a boundary.
func (s *Service) nodeChangesStretchReason(ctx context.Context, run *store.Run, nodeID string, iteration int) string {
	journal, err := LoadWorkspaceTrackingJournal(ctx, s.store, run.ID)
	if err != nil {
		// A run with an isolated worktree is only in doubt where the
		// snapshots would have answered.
		if run.Worktree {
			if _, ok := s.nodeChangesFromTracker(run.ID, nodeID, iteration); !ok {
				return ""
			}
		}
		return fmt.Sprintf("could not determine whether %q ran with workspace tracking off "+
			"(the run's event log could not be read: %v)", nodeID, err)
	}

	launch, ok := checkedLaunch(journal.Launches(nodeID), iteration)
	if !ok {
		return ""
	}
	finish, finished := finishSeqOf(journal, launch)
	if !finished {
		finish = journal.LastSeq()
	}
	uncaptured := func(seq int64) (UncapturedStretch, bool) {
		stretch, ok := journal.StretchAt(seq)
		return stretch, ok && (!run.Worktree || stretch.OpenedByPauseAnswer())
	}
	stretch, ok := uncaptured(launch.Event.Seq)
	if !ok {
		stretch, ok = uncaptured(finish)
	}
	if !ok {
		return ""
	}
	if run.Worktree {
		if !finished && run.Status == store.RunStatusRunning {
			return ""
		}
		if !closedWithBoundary(journal, launch) {
			return ""
		}
	}
	return fmt.Sprintf("%q ran with workspace tracking off (%s), so no file changes were recorded for this execution",
		nodeID, stretch.Cause())
}

// checkedLaunch picks the launch the request is about: the last one of the
// iteration, where a launch that records no number belongs to any of them, or
// the last one of all for a negative iteration.
func checkedLaunch(launches []NodeLaunch, iteration int) (NodeLaunch, bool) {
	for i := len(launches) - 1; i >= 0; i-- {
		if iteration < 0 || !launches[i].HasIteration || launches[i].Iteration == iteration {
			return launches[i], true
		}
	}
	return NodeLaunch{}, false
}

// finishSeqOf returns the seq of the node_finished that follows the launch.
// Fan-out branches run one node side by side, so it is matched by branch too.
func finishSeqOf(j *WorkspaceTrackingJournal, launch NodeLaunch) (int64, bool) {
	start := launch.Event
	for _, evt := range j.Events {
		if evt.Seq > start.Seq && evt.Type == store.EventNodeFinished &&
			evt.NodeID == start.NodeID && evt.BranchID == start.BranchID {
			return evt.Seq, true
		}
	}
	return 0, false
}

// closedWithBoundary reports whether the engine records a completion boundary
// for this launch, as far as the journal tells. It does not for a node in a
// fan-out branch, a specially dispatched kind, a review gate, or a launch that
// stopped on a pause. One case leaves no trace: a node re-invoked after a model
// answered its question is taken for closed.
func closedWithBoundary(j *WorkspaceTrackingJournal, launch NodeLaunch) bool {
	start := launch.Event
	if start.BranchID != "" {
		return false
	}
	switch kind, _ := start.Data["kind"].(string); kind {
	case "":
		// Only the terminal done and fail nodes are started without a kind.
		return false
	case "router":
		// Only the condition router is started without a mode.
		if _, special := start.Data["mode"]; special {
			return false
		}
	default:
		if !nodeKindRecordsBoundary(kind) {
			return false
		}
	}
	for _, evt := range j.Events {
		if evt.Seq <= start.Seq || evt.NodeID != start.NodeID {
			continue
		}
		switch evt.Type {
		case store.EventNodeStarted:
			return true
		case store.EventReviewTurn:
			return false
		case store.EventHumanInputRequested:
			if !store.IsAsyncHumanInput(*evt) {
				return false
			}
		}
	}
	return true
}
