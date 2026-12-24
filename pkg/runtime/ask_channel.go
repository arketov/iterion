package runtime

import (
	"context"
	"sync"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

// askChannelMarks remembers which unavailable ask_user channels this engine
// run — one start or one resume — has announced. It lives in memory only and
// is shared by the trunk and every branch.
type askChannelMarks struct {
	mu        sync.Mutex
	announced map[askChannelMark]bool
}

// askChannelMark is one announcement: a visit of a node and a backend. The
// route's model and provider are not part of it.
type askChannelMark struct {
	nodeID        string
	branchID      string
	iteration     int
	iterationPath string
	backend       string
}

// askChannelContext hands the node execution the sink its executor announces
// an unavailable ask_user channel to, bound to this visit.
func (e *Engine) askChannelContext(ctx context.Context, rs *runState, node ir.Node) context.Context {
	if rs == nil {
		return ctx
	}
	mark := askChannelMark{nodeID: node.NodeID()}
	// The visit's coordinates, read as node_started reads them.
	if rs.branchLocal {
		mark.branchID = rs.correctionScope
		mark.iteration, mark.iterationPath = e.branchNodeIteration(mark.nodeID, rs)
	} else {
		mark.iteration = e.currentLoopIteration(mark.nodeID, rs.loopCounters)
		mark.iterationPath = e.currentLoopIterationPath(mark.nodeID, rs.loopCounters)
	}
	return model.WithAskChannelSink(ctx, func(backend string, channelCase delegate.AskChannelCase) error {
		visit := mark
		visit.backend = backend
		return e.announceAskChannel(rs, visit, channelCase)
	})
}

// announceAskChannel writes ask_channel_unavailable, and with it the console
// line, once per visit and backend. A failed write leaves no mark, so the next
// assembly tries again.
func (e *Engine) announceAskChannel(rs *runState, visit askChannelMark, channelCase delegate.AskChannelCase) error {
	marks := rs.askChannel
	if marks != nil {
		marks.mu.Lock()
		defer marks.mu.Unlock()
		if marks.announced[visit] {
			return nil
		}
	}
	data := map[string]any{
		"backend":      visit.backend,
		"channel_case": string(channelCase),
		"iteration":    visit.iteration,
	}
	if visit.iterationPath != "" {
		data["iteration_path"] = visit.iterationPath
	}
	if err := e.emitBranch(rs.ctx, rs.runID, visit.branchID, store.EventAskChannelUnavailable, visit.nodeID, data); err != nil {
		return err
	}
	if marks != nil {
		if marks.announced == nil {
			marks.announced = make(map[askChannelMark]bool)
		}
		marks.announced[visit] = true
	}
	return nil
}
