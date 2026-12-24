package runtime

import (
	"os"

	"github.com/arketov/iterion/pkg/dsl/ir"
)

// WorkspaceTrackingOffKey is the run_started / run_resumed data key that names
// who switched the run's workspace captures off. It is written only when the
// engine declined a tracker it was given: a run that captures, and a path that
// attaches no tracker, carry no such key. Readers of the journal take it from
// here to tell a stretch without captures from one that was never attached.
const WorkspaceTrackingOffKey = "workspace_tracking_off"

// The values of WorkspaceTrackingOffKey.
const (
	WorkspaceTrackingOffByWorkflow = "workflow"
	WorkspaceTrackingOffByEnv      = "env"
)

// WorkspaceTrackingEnabled reports whether a run captures its workspace,
// resolving the precedence chain: workflow block → ITERION_WORKSPACE_TRACK →
// on. offBy names the level that switched the captures off, and is empty when
// enabled.
//
// The answer is about declining: it attaches no tracker, so `on` changes
// nothing on a path that wires none. Each engine resolves it for its own
// workflow — a sub-bot does not inherit its parent's — and every resume
// resolves it again, from the workflow it executes and its own environment.
func WorkspaceTrackingEnabled(wf *ir.Workflow) (enabled bool, offBy string) {
	if wf != nil {
		if v, ok := parseOnOff(wf.WorkspaceTracking); ok {
			if v {
				return true, ""
			}
			return false, WorkspaceTrackingOffByWorkflow
		}
	}
	if v, ok := parseOnOff(os.Getenv("ITERION_WORKSPACE_TRACK")); ok && !v {
		return false, WorkspaceTrackingOffByEnv
	}
	return true, ""
}

// applyWorkspaceTracking drops the attached tracker when the mode is off, so
// that every capture point takes its existing "no tracker" path: no walk, no
// label, no read of the chain. New calls it once the options are applied.
func (e *Engine) applyWorkspaceTracking() {
	if e.workspaceTracker == nil {
		return
	}
	if enabled, offBy := WorkspaceTrackingEnabled(e.workflow); !enabled {
		e.workspaceTracker = nil
		e.workspaceTrackingOff = offBy
	}
}

// noteWorkspaceTrackingOff records, on the event that opens an execution (a
// launch or a resume), that this engine declined its tracker, and says so in
// the run log. data is returned untouched when it did not. It is not part of
// New, which also serves callers that execute nothing (LaunchPreimageOf).
func (e *Engine) noteWorkspaceTrackingOff(data map[string]any) map[string]any {
	if e.workspaceTrackingOff == "" {
		return data
	}
	if e.logger != nil {
		source := "workspace_tracking: off in the workflow"
		if e.workspaceTrackingOff == WorkspaceTrackingOffByEnv {
			source = "ITERION_WORKSPACE_TRACK"
		}
		e.logger.Info("workspace captures are off for this execution (%s): no snapshot is taken, so a rewind cannot restore files from it", source)
	}
	data[WorkspaceTrackingOffKey] = e.workspaceTrackingOff
	return data
}
