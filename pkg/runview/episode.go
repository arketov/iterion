package runview

import (
	"context"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/episode"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/store"
)

// The studio's run service writes the outcome of a run's episode onto the
// board task by calling the shared step (pkg/dispatcher/episode) directly —
// never through the event bus, which drops events when a subscriber's buffer
// is full. Points 1, 2, 3, 7 of the local write points live here and in their
// callers: in-process run end (spawnRun), detached runner exit
// (spawnDetached, watchDetachedExit), an operator cancel or rewind of a run
// with no process, and the orphan reconcile. A failure of the step is a
// warning in the process log and nothing else.

// WithEpisodeBoard hands the service the file task store of the board folder
// boardDir, so the step writes through the store the process already has open
// (its index, its watcher) instead of opening a second one. Without it the
// service opens the board folder beside its runs folder on first use — and
// only when that folder exists: nothing is ever created for the step.
func WithEpisodeBoard(boardDir string, board native.BoardStore) ServiceOption {
	return func(s *Service) { s.episodeBoards.Register(boardDir, board) }
}

// episodeStep is the shared step over this service's run store, nil when the
// store is not the local filesystem one (the cloud server has the outcome
// receiver instead).
func (s *Service) episodeStep() *episode.Step {
	fs, ok := s.store.(*store.FilesystemRunStore)
	if !ok {
		return nil
	}
	s.episodeStepOnce.Do(func() {
		s.episodeStepVal = episode.NewLocalStep(fs, fs.Root(), s.episodeBoards, s.logger)
	})
	return s.episodeStepVal
}

// recordEpisode records the episode run runID is in right now on the board
// task it belongs to. Safe to call from any goroutine; a no-op when the run
// has no task, no board folder, or no episode yet.
func (s *Service) recordEpisode(runID string) {
	st := s.episodeStep()
	if st == nil {
		return
	}
	st.Record(store.WithoutTenantFilter(context.Background()), runID)
}

// reconcileEpisodesAtStart is point 9 for the studio: one pass over the run
// records of this service's store, after the orphan recovery so a status it
// wrote gets its comment too.
func (s *Service) reconcileEpisodesAtStart(ctx context.Context) {
	st := s.episodeStep()
	if st == nil {
		return
	}
	fs, ok := s.store.(*store.FilesystemRunStore)
	if !ok {
		return
	}
	episode.ReconcileAtStart(store.WithoutTenantFilter(ctx), st, fs, time.Now())
}

// closeEpisodeBoards closes the task stores the service opened for itself.
func (s *Service) closeEpisodeBoards() { s.episodeBoards.Close() }
