package cli

import (
	"context"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/episode"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/store"
)

// reconcileEpisodesAtStart is the start-up reconcile of the board outcome
// (point 9) for a process that runs the dispatcher on its own, `iterion
// dispatch` with or without its HTTP server: one pass over the run records of
// storeDir, handing every episode not older than episode.ReconcileWindow to
// the shared step, so what a crashed or restarted writer missed is written
// now. board is the task store the process already has open. A failure is a
// warning and never stops the start.
func reconcileEpisodesAtStart(ctx context.Context, storeDir string, board native.BoardStore, logger *iterlog.Logger) {
	runs, err := store.New(storeDir, store.WithLogger(logger))
	if err != nil {
		logger.Warn("episode: start-up reconcile: open the run store %s: %v", storeDir, err)
		return
	}
	boards := episode.NewLocalBoards()
	boards.Register(episode.BoardDir(storeDir), board)
	defer boards.Close()
	episode.ReconcileAtStart(ctx, episode.NewLocalStep(runs, storeDir, boards, logger), runs, time.Now())
}
