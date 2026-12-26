package store

import (
	"context"
	"errors"
	"os"
	"sort"
	"sync/atomic"
	"time"
)

// runIndex is the filesystem store's in-memory answer to "which runs did this
// card trigger" and "which runs are children of this one"
// (ListRunsBySourceIssue, ListChildRuns). Both are asked periodically, and
// reading every run for each takes longer than the period they are asked at.
//
// It lives as long as the opened store, is never persisted and is filled by the
// first question. Every question is answered from a refresh that listed the
// runs after the question was asked: each run.json is stat'ed, and only a new
// one, or one whose modification time or size changed, is read again. So the
// writes of other stores and processes are seen with no notification, and the
// answer is the one reading every run would give, with two exceptions: a
// rewrite that keeps both the time and the size, and a change of permissions
// that leaves the file as it was, are not noticed.
//
// It holds only what the two questions select and order by. A status, a
// checkpoint and everything else are read by ID from the store.
type runIndex struct {
	// gate holds one token while a question refreshes or reads entries. Unlike
	// a mutex, waiting for it is cancellable.
	gate chan struct{}
	// started counts the refreshes begun.
	started atomic.Uint64

	// The fields below are guarded by gate.

	// refreshed is the number of the last refresh that ran to completion.
	refreshed uint64
	// entries holds the runs whose record could be read.
	entries map[string]runIndexEntry

	// beforeRead, nil outside tests, is called before a record is read.
	beforeRead func(id string)
}

// runIndexEntry is one run as the index knows it.
type runIndexEntry struct {
	// modTime and size are run.json's, taken before the record was read: a
	// write landing in between differs from them and is read on the next
	// refresh.
	modTime time.Time
	size    int64

	sourceIssueID string
	parentRunID   string
	createdAt     time.Time
}

func newRunIndex() runIndex {
	return runIndex{gate: make(chan struct{}, 1), entries: make(map[string]runIndexEntry)}
}

// indexedRunIDs returns the ids of the runs match selects, sorted by
// created_at then ID. It fails when ctx is done or the runs directory cannot be
// listed; a run whose record cannot be read is left out.
//
// Questions that wait while a refresh runs share the next one: it lists the
// runs after all of them were asked. A cancelled question returns its own
// cancellation only, and what its refresh had already read is kept for the
// question that takes over.
func (s *FilesystemRunStore) indexedRunIDs(ctx context.Context, match func(runIndexEntry) bool) ([]string, error) {
	if ctx == nil {
		return nil, ErrInvalidValueFormat
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	x := &s.runIndex
	asked := x.started.Load()
	select {
	case x.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-x.gate }()

	// A refresh numbered past asked began after this question did.
	if x.refreshed <= asked {
		if err := s.refreshRunIndex(ctx); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	ids := []string{}
	for id, e := range x.entries {
		if match(e) {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := x.entries[ids[i]].createdAt, x.entries[ids[j]].createdAt
		if a.Equal(b) {
			return ids[i] < ids[j]
		}
		return a.Before(b)
	})
	return ids, nil
}

// refreshRunIndex brings the index up to date with the runs directory. The
// caller holds the index's gate.
func (s *FilesystemRunStore) refreshRunIndex(ctx context.Context) error {
	x := &s.runIndex
	number := x.started.Add(1)
	// Every run directory but the deleted ones: ListRuns would drop a run whose
	// run.json cannot be stat'ed before it could be reported.
	dirs, err := s.ListRunDirs(ctx)
	if err != nil {
		return err
	}
	listed := make(map[string]bool, len(dirs))
	for _, id := range dirs {
		if err := ctx.Err(); err != nil {
			return err
		}
		listed[id] = true
		if err := s.refreshRunIndexEntry(ctx, id); err != nil {
			return err
		}
	}
	for id := range x.entries {
		if !listed[id] {
			delete(x.entries, id)
		}
	}
	x.refreshed = number
	return nil
}

// refreshRunIndexEntry updates the index's entry of one run. A record that
// cannot be read holds no entry, so the next refresh reads it again; the only
// error is ctx's. The record is read as a listing reads it (ObserveListedRun),
// so the index judges a run as a scan of the store does.
func (s *FilesystemRunStore) refreshRunIndexEntry(ctx context.Context, id string) error {
	x := &s.runIndex
	info, err := os.Stat(s.runJSONPath(id))
	if err != nil {
		delete(x.entries, id)
		// A directory with no run.json is not a run (see ListRuns).
		if !os.IsNotExist(err) {
			s.warnRunNotIndexed(id, err)
		}
		return nil
	}
	if e, ok := x.entries[id]; ok && e.size == info.Size() && e.modTime.Equal(info.ModTime()) {
		return nil
	}
	delete(x.entries, id)
	if x.beforeRead != nil {
		x.beforeRead(id)
	}
	listed, err := ObserveListedRun(ctx, s, id, ListingProjection())
	if errors.Is(err, ErrRunDataIdentityChanged) {
		// Born again between the header read and the load: observed once more.
		listed, err = ObserveListedRun(ctx, s, id, ListingProjection())
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if !errors.Is(err, ErrRunNotFound) && !errors.Is(err, ErrRunDeleted) {
			s.warnRunNotIndexed(id, err)
		}
		return nil
	}
	r := listed.Run
	e := runIndexEntry{modTime: info.ModTime(), size: info.Size(), parentRunID: r.ParentRunID, createdAt: r.CreatedAt}
	if r.Source != nil {
		e.sourceIssueID = r.Source.IssueID
	}
	x.entries[id] = e
	return nil
}

func (s *FilesystemRunStore) warnRunNotIndexed(id string, err error) {
	if s.logger != nil {
		s.logger.Warn("store: skip run %s in the run index: %v", id, err)
	}
}
