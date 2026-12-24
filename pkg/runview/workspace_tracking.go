package runview

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"

	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
)

// This file is what the readers of workspace snapshots (rewind, node changes,
// the review gate panel) take from a run's event log: the stretches the run
// executed without captures. Nothing is cached — a run that is still going
// appends to its log — so a request loads the journal once and asks it
// everything it needs.

// UncapturedStretch is one execution of a run that took no snapshots: it opens
// at a run_started or run_resumed carrying runtime.WorkspaceTrackingOffKey and
// lasts until the next run_started or run_resumed. It is bounded by event
// sequence numbers; event times play no part. A rewind removes no event, so
// stretches passed before one still count.
type UncapturedStretch struct {
	// FromSeq is the seq of the event that opened the stretch; UntilSeq is the
	// seq of the event that closed it, exclusive, or 0 while nothing has.
	FromSeq  int64
	UntilSeq int64
	// OffBy is the value of the key: who switched the captures off.
	OffBy string
	// Opener is the run_started / run_resumed that opened the stretch.
	Opener *store.Event
}

// Contains reports whether the event of this seq belongs to the stretch.
func (s UncapturedStretch) Contains(seq int64) bool {
	return seq >= s.FromSeq && (s.UntilSeq == 0 || seq < s.UntilSeq)
}

// OpenedByPauseAnswer reports whether the stretch was opened by a resume that
// answered a pause. A run with an isolated worktree writes no git ref in such
// an execution either, whereas a launch and a resume from a failure, a cancel
// or an operator pause (resumed_from "failed") write them whatever the mode.
func (s UncapturedStretch) OpenedByPauseAnswer() bool {
	if s.Opener == nil || s.Opener.Type != store.EventRunResumed {
		return false
	}
	from, _ := s.Opener.Data["resumed_from"].(string)
	return from != "failed"
}

// Cause is the text every reader's reason names the stretch's origin with.
func (s UncapturedStretch) Cause() string {
	switch s.OffBy {
	case runtime.WorkspaceTrackingOffByWorkflow:
		return "workspace_tracking: off in the workflow"
	case runtime.WorkspaceTrackingOffByEnv:
		return "ITERION_WORKSPACE_TRACK on the process that ran it"
	}
	return s.OffBy
}

// NodeLaunch is one node_started of a node, with what its data says about the
// execution it opened.
type NodeLaunch struct {
	Event *store.Event
	// HasIteration is false for an event that records no iteration number,
	// and Iteration is then meaningless.
	Iteration    int
	HasIteration bool
	// IterationPath is empty for a node outside every loop, and for the
	// emitters that write none (human pause, review gate, router).
	IterationPath string
}

// WorkspaceTrackingJournal is one read of a run's event log: the events, and
// the stretches without captures they describe.
type WorkspaceTrackingJournal struct {
	// Events is the whole log, ordered by seq.
	Events []*store.Event
	// Stretches is ordered by FromSeq. It is empty for a run that always
	// captured, and for one recorded without the key.
	Stretches []UncapturedStretch

	// currentUncaptured is set when the latest run_started / run_resumed
	// opened a stretch.
	currentUncaptured bool
}

// LoadWorkspaceTrackingJournal reads a run's event log for its stretches
// without captures.
//
// A log that does not exist holds no stretch and is not an error. Every other
// read failure is returned as it is — readers quote it — because whether the
// run had stretches is then unknown; a single corrupt line is skipped, as the
// store's own read does.
func LoadWorkspaceTrackingJournal(ctx context.Context, s store.RunStore, runID string) (*WorkspaceTrackingJournal, error) {
	events, err := s.LoadEvents(ctx, runID)
	if errors.Is(err, fs.ErrNotExist) {
		return &WorkspaceTrackingJournal{}, nil
	}
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(events, func(a, b *store.Event) int { return cmp.Compare(a.Seq, b.Seq) })

	j := &WorkspaceTrackingJournal{Events: events}
	for _, evt := range events {
		if evt.Type != store.EventRunStarted && evt.Type != store.EventRunResumed {
			continue
		}
		if j.currentUncaptured {
			j.Stretches[len(j.Stretches)-1].UntilSeq = evt.Seq
		}
		offBy, _ := evt.Data[runtime.WorkspaceTrackingOffKey].(string)
		j.currentUncaptured = offBy != ""
		if j.currentUncaptured {
			j.Stretches = append(j.Stretches, UncapturedStretch{FromSeq: evt.Seq, OffBy: offBy, Opener: evt})
		}
	}
	return j, nil
}

// StretchAt returns the stretch the event of this seq belongs to.
func (j *WorkspaceTrackingJournal) StretchAt(seq int64) (UncapturedStretch, bool) {
	for _, s := range j.Stretches {
		if s.Contains(seq) {
			return s, true
		}
	}
	return UncapturedStretch{}, false
}

// RunStart returns the stretch the run was launched in, if it started without
// captures.
func (j *WorkspaceTrackingJournal) RunStart() (UncapturedStretch, bool) {
	for _, s := range j.Stretches {
		if s.Opener.Type == store.EventRunStarted {
			return s, true
		}
	}
	return UncapturedStretch{}, false
}

// CurrentExecution returns the stretch the run's latest execution is, if the
// last launch or resume took no captures.
func (j *WorkspaceTrackingJournal) CurrentExecution() (UncapturedStretch, bool) {
	if !j.currentUncaptured {
		return UncapturedStretch{}, false
	}
	return j.Latest()
}

// Latest returns the last stretch of the run, whether or not the run has
// executed with captures since.
func (j *WorkspaceTrackingJournal) Latest() (UncapturedStretch, bool) {
	if len(j.Stretches) == 0 {
		return UncapturedStretch{}, false
	}
	return j.Stretches[len(j.Stretches)-1], true
}

// BeganAfter reports whether a stretch opened after the event of this seq.
func (j *WorkspaceTrackingJournal) BeganAfter(seq int64) bool {
	last, ok := j.Latest()
	return ok && last.FromSeq > seq
}

// LastSeq is the seq of the log's last event, 0 for an empty log: what stands
// for the end of an execution that has not finished.
func (j *WorkspaceTrackingJournal) LastSeq() int64 {
	if len(j.Events) == 0 {
		return 0
	}
	return j.Events[len(j.Events)-1].Seq
}

// Launches returns every node_started of a node, oldest first.
func (j *WorkspaceTrackingJournal) Launches(nodeID string) []NodeLaunch {
	var out []NodeLaunch
	for _, evt := range j.Events {
		if evt.Type != store.EventNodeStarted || evt.NodeID != nodeID {
			continue
		}
		l := NodeLaunch{Event: evt}
		l.Iteration, l.HasIteration = eventIteration(evt.Data["iteration"])
		l.IterationPath, _ = evt.Data["iteration_path"].(string)
		out = append(out, l)
	}
	return out
}

// eventIteration reads a node_started's iteration number, telling an absent one
// from iteration 0. The type depends on how the store decoded the line.
func eventIteration(v any) (int, bool) {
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
