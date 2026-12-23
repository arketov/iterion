package dispatcher

import (
	"context"

	"github.com/arketov/iterion/pkg/dispatcher/episode"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/store"
)

// The dispatcher's three write points of the board outcome (points 4, 5, 6 of
// the local list): the end of an attempt, the Awaiting input pass, and the
// orphan watchdog. Each calls the shared step (pkg/dispatcher/episode)
// directly — never through the event bus — and a failure is a warning in the
// log and nothing else: no dispatch decision reads what the step did.

// episodeBoard is the task store the step writes to: the one the tracker
// wraps when it is the local file store, nil for an external tracker (GitHub,
// Forgejo, GitLab: nothing is written there) or a cloud board.
func (c *Dispatcher) episodeBoard() native.BoardStore {
	lb, ok := c.tracker.(interface{ LocalBoard() native.BoardStore })
	if !ok {
		return nil
	}
	return lb.LocalBoard()
}

// episodeStep builds the shared step over the dispatcher's own run store and
// task store. The run store is opened per call (openRunStore, like every other
// reader here), so a store that recovers is picked up.
func (c *Dispatcher) episodeStep() *episode.Step {
	c.episodeOnce.Do(func() {
		c.episodeStepVal = &episode.Step{
			Runs: episode.RunLoaderFunc(func(ctx context.Context, id string) (*store.Run, error) {
				rs, err := c.openRunStore()
				if err != nil {
					return nil, err
				}
				return rs.LoadRun(ctx, id)
			}),
			Board: func(*store.Run) (native.BoardStore, error) {
				return c.episodeBoard(), nil
			},
			Log: c.logger,
		}
	})
	return c.episodeStepVal
}

// recordEpisode records the episode run runID is in right now on its card.
// A missing run record (the attempt failed before a run was created) leaves
// the step silent.
func (c *Dispatcher) recordEpisode(runID string) {
	if runID == "" || c.storeDir == "" || c.episodeBoard() == nil {
		return
	}
	c.episodeStep().Record(context.Background(), runID)
}

// recordEpisodeRun is recordEpisode for a caller that has just read the run
// record itself (the Awaiting input pass).
func (c *Dispatcher) recordEpisodeRun(run *store.Run) {
	if run == nil || c.episodeBoard() == nil {
		return
	}
	c.episodeStep().RecordRun(run)
}

// finishAttempt is the end of a dispatch attempt on the worker goroutine
// (point 4): the card's comment is written first, then the actor is told the
// attempt ended and decides the card's fate. Done here, off the actor, so a
// board write lock held by another process stalls this attempt's tail and
// nothing else: polling and the other cards go on.
func (c *Dispatcher) finishAttempt(entry *runningEntry, err error) {
	c.recordEpisode(entry.RunID)
	c.postFinished(entry.IssueID, err)
}
