package episode

// The local wiring of the shared step: the nine local write points and the
// start-up reconcile all call the step through the helpers in this file, so
// "which board folder", "never create one" and "the 15-minute window" are
// decided in one place.

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/store"
)

// ReconcileWindow is how old an episode may be and still be picked up by the
// start-up reconcile (architecture.md, "Сверка при старте").
const ReconcileWindow = 15 * time.Minute

// boardDirName is the board folder beside the runs folder
// (<store-dir>/dispatcher).
const boardDirName = "dispatcher"

// BoardDir is the board folder that belongs to the runs folder runsRoot.
func BoardDir(runsRoot string) string { return filepath.Join(runsRoot, boardDirName) }

// RunLoaderFunc adapts a function to RunLoader, for a writer that opens the
// run store per call (the dispatcher) rather than holding one.
type RunLoaderFunc func(ctx context.Context, id string) (*store.Run, error)

// LoadRun implements RunLoader.
func (f RunLoaderFunc) LoadRun(ctx context.Context, id string) (*store.Run, error) {
	return f(ctx, id)
}

// LocalBoards hands the step the file task store of a board folder, opening
// each folder at most once per process and never creating one: a folder that
// does not exist yields no board, and so no write (the step stays silent).
//
// A process that already has the store open registers it (Register), so its
// own store — and its index and watcher — serves the step too; every other
// folder is opened lazily and closed by Close.
type LocalBoards struct {
	mu     sync.Mutex
	boards map[string]native.BoardStore
	owned  []*native.Store
}

// NewLocalBoards returns an empty registry.
func NewLocalBoards() *LocalBoards {
	return &LocalBoards{boards: map[string]native.BoardStore{}}
}

func boardKey(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return filepath.Clean(dir)
}

// Register makes b the store of the board folder boardDir. The registry does
// not close it.
func (l *LocalBoards) Register(boardDir string, b native.BoardStore) {
	if l == nil || b == nil || boardDir == "" {
		return
	}
	l.mu.Lock()
	l.boards[boardKey(boardDir)] = b
	l.mu.Unlock()
}

// For returns the task store of the board folder beside the runs folder
// runsRoot: the registered one, else one opened from disk. nil with a nil
// error when there is no board folder (nothing exists, nothing is created).
func (l *LocalBoards) For(runsRoot string) (native.BoardStore, error) {
	if l == nil || runsRoot == "" {
		return nil, nil
	}
	dir := BoardDir(runsRoot)
	key := boardKey(dir)
	l.mu.Lock()
	defer l.mu.Unlock()
	if b, ok := l.boards[key]; ok {
		return b, nil
	}
	// native.NewStore creates the folder; look first. The issues/ folder is
	// the one NewStore makes before anything else and the one a board with a
	// card always has.
	if fi, err := os.Stat(filepath.Join(dir, "issues")); err != nil || !fi.IsDir() {
		return nil, nil
	}
	ns, err := native.NewStore(dir)
	if err != nil {
		return nil, err
	}
	l.boards[key] = ns
	l.owned = append(l.owned, ns)
	return ns, nil
}

// Close closes the stores the registry opened itself, and only those.
func (l *LocalBoards) Close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	owned := l.owned
	l.owned = nil
	for k, b := range l.boards {
		for _, o := range owned {
			if b == native.BoardStore(o) {
				delete(l.boards, k)
			}
		}
	}
	l.mu.Unlock()
	for _, o := range owned {
		_ = o.Close()
	}
}

// NewLocalStep is the step over a local run store: runs reads the run
// records, runsRoot is the runs folder they live in (the board folder is
// beside it), boards supplies the task store. A nil boards writes nothing.
func NewLocalStep(runs RunLoader, runsRoot string, boards *LocalBoards, log Logger) *Step {
	return &Step{
		Runs: runs,
		Board: func(*store.Run) (native.BoardStore, error) {
			return boards.For(runsRoot)
		},
		Log: log,
	}
}

// RunLister is the read side the start-up reconcile needs.
type RunLister interface {
	RunLoader
	ListRuns(ctx context.Context) ([]string, error)
}

// Moment is the instant an episode is dated by for the reconcile windows: the
// "<t>" of its key — an ending's finished_at, else updated_at; a pause's
// updated_at.
func Moment(run *store.Run) time.Time {
	if run.Status.IsTerminal() && run.FinishedAt != nil && !run.FinishedAt.IsZero() {
		return *run.FinishedAt
	}
	return run.UpdatedAt
}

// ReconcileAtStart is the start-up reconcile (point 9): one pass over every
// run record of the store, no upper bound, no cursor and no state. A record
// whose task is set and whose episode is not older than ReconcileWindow by
// now's clock goes to the step (a moment in the future counts as inside the
// window); the step itself does nothing for what is already written. A
// failure on one run never stops the pass. Returns how many runs it handed to
// the step.
func ReconcileAtStart(ctx context.Context, st *Step, runs RunLister, now time.Time) int {
	if st == nil || runs == nil {
		return 0
	}
	ids, err := runs.ListRuns(ctx)
	if err != nil {
		st.warn("episode: start-up reconcile: list runs: %v", err)
		return 0
	}
	cutoff := now.Add(-ReconcileWindow)
	handed := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return handed
		}
		run, err := runs.LoadRun(ctx, id)
		if err != nil || run == nil {
			st.debug("episode: start-up reconcile: run %s not read: %v", id, err)
			continue
		}
		if run.Source == nil || run.Source.IssueID == "" {
			continue
		}
		if Moment(run).Before(cutoff) {
			continue
		}
		handed++
		st.RecordRun(run)
	}
	return handed
}
