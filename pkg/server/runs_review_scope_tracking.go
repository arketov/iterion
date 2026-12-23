package server

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/arketov/iterion/pkg/runview"
	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/workspacetrack"
)

// What the review gate panel answers for a run that executed stretches
// without workspace captures: it never presents a range as the change under
// review unless that range can be shown to cover it.

// reviewScope is buildReviewScope, unless the run's event log says the range
// it would resolve cannot be trusted; the answer then names why and carries no
// range. The log is read only for a run working straight in a folder on this
// host, with a tracker, and once per request.
func (s *Server) reviewScope(ctx context.Context, run *store.Run, gate int, tracker workspacetrack.Tracker) *reviewScopeResponse {
	if run.Worktree || tracker == nil || run.WorkDir == "" || !dirExists(run.WorkDir) {
		return buildReviewScope(run, gate, tracker)
	}
	reason := reviewStretchRefusal(ctx, s.runs.RunStore(), run, gate, tracker)
	if reason == "" {
		return buildReviewScope(run, gate, tracker)
	}
	return &reviewScopeResponse{
		RunID:   run.ID,
		GateSeq: max(gate, 0),
		Reason:  reason,
		Groups:  []reviewScopeGroup{},
	}
}

// reviewStretchRefusal says why the stretches without captures leave a request
// with no range, or "" to resolve it as for any run. gate is negative when the
// request names none. The checks run in the order written.
func reviewStretchRefusal(ctx context.Context, runs store.RunStore, run *store.Run, gate int, tracker workspacetrack.Tracker) string {
	journal, err := runview.LoadWorkspaceTrackingJournal(ctx, runs, run.ID)
	if err != nil {
		return fmt.Sprintf("could not determine whether this run had stretches without workspace tracking "+
			"(its event log could not be read: %v)", err)
	}
	latest, ok := journal.Latest()
	if !ok {
		return ""
	}
	if tracker.Head(run.ID) == "" {
		return fmt.Sprintf("this run captured no workspace snapshots: it ran with workspace tracking off (%s)",
			latest.Cause())
	}

	gates := workspacetrack.ListGates(tracker, run.ID)
	start, startedOff := journal.RunStart()
	noStartingSnapshot := func() string {
		return fmt.Sprintf("the run started with workspace tracking off (%s), so the first gate has no starting "+
			"snapshot to compare against — check the changes in the workspace itself", start.Cause())
	}

	// A requested gate is a before/after of its own, whatever ran since; only
	// the first one can lack its "before".
	if gate >= 0 && len(gates) > 0 {
		if gate == 0 && containsInt(gates, gate) && startedOff {
			return noStartingSnapshot()
		}
		return ""
	}

	if current, off := journal.CurrentExecution(); off {
		return fmt.Sprintf("workspace tracking is off for the current part of this run (%s), so no review gate "+
			"was recorded for it — check the changes in the workspace itself", current.Cause())
	}
	// Without a recorded gate, a paused run is answered from its first capture.
	fromRunStart := run.Status.IsPaused()
	if len(gates) > 0 {
		last := gates[len(gates)-1]
		if !gateFollowsStretches(journal, last) {
			return fmt.Sprintf("the latest recorded review gate (%d) cannot be shown to come after the stretch of "+
				"this run with workspace tracking off (%s), so its range may be out of date — check the changes "+
				"in the workspace itself", last, latest.Cause())
		}
		fromRunStart = last == 0
	}
	if fromRunStart && startedOff {
		return noStartingSnapshot()
	}
	return ""
}

// gateFollowsStretches reports whether the log shows that no stretch without
// captures began after the gate was taken. The first pause announcing the
// number dates it: a later pause of the same gate repeats it without a new
// capture. A gate no pause announces — an `interaction: review` one — cannot
// be dated.
func gateFollowsStretches(j *runview.WorkspaceTrackingJournal, gate int) bool {
	for _, evt := range j.Events {
		if evt.Type != store.EventHumanInputRequested {
			continue
		}
		if seq, ok := announcedGateSeq(evt.Data["review_gate_seq"]); ok && seq == gate {
			return !j.BeganAfter(evt.Seq)
		}
	}
	return false
}

// announcedGateSeq reads a pause's review_gate_seq, whose type depends on how
// the store decoded the line.
func announcedGateSeq(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return 0, false
}
