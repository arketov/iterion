package binding

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/arketov/iterion/pkg/store"
)

// FileVersion is the version of the binding file format this build reads and
// writes. A file of another version is refused by name and left untouched.
const FileVersion = 2

// FileName is the name of the binding file in the dispatcher directory of the
// project store, next to the native board's `board.json`.
const FileName = "weeek-binding.json"

// FilePath returns the binding file of a project store directory:
// `<store-dir>/dispatcher/weeek-binding.json`. Its lock is the same path with
// the suffix `.lock`.
func FilePath(storeDir string) string {
	return filepath.Join(storeDir, "dispatcher", FileName)
}

// DefaultLockWait is how long a mutating operation waits for the
// cross-process lock of the file before it fails with ErrFileBusy.
const DefaultLockWait = time.Second

// LocalStore is the local binding store: the records in memory and, when it
// was given a path, mirrored into a file. Without a path (tests) there is no
// file. The local mode always has a path.
//
// With a file, a mutating operation takes the in-process mutex and the
// cross-process lock of `<path>.lock`, re-reads the file, changes the records
// and writes the file atomically (a temporary file next to it, synced and
// renamed over). A read re-reads the file without the lock: the replacement
// is atomic, so a reader sees the old file or the new one whole. A change by
// another process (the studio and a console command over one directory) is
// therefore visible at once, and a claim is a compare-and-set of the
// watermark between processes too.
//
// Nothing about the file is remembered: every operation reads it afresh, so a
// file the operator repaired starts working without a restart. A file that
// does not parse, breaks an invariant or cannot be read is ErrFileUnreadable;
// one of another format version is the same error with a text that says so.
// The file is never changed, deleted or "repaired" by such an operation.
type LocalStore struct {
	mu       sync.Mutex
	path     string
	lockWait time.Duration
	now      func() time.Time
	recs     map[string]*entry
}

// entry is a stored record together with the fields of the file record this
// build does not know (written by a later build of the same format version):
// a rewrite keeps them.
type entry struct {
	b     Binding
	extra map[string]json.RawMessage
}

var _ Store = (*LocalStore)(nil)

// NewMemoryStore returns a store with no file.
func NewMemoryStore(opts ...Option) *LocalStore { return NewFileStore("", opts...) }

// NewFileStore returns a store that mirrors itself into the file at path
// (created with its directory on the first mutation). An empty path gives a
// memory-only store. Nothing is read here.
func NewFileStore(path string, opts ...Option) *LocalStore {
	o := buildOptions(opts)
	s := &LocalStore{path: path, lockWait: o.lockWait, now: o.now, recs: map[string]*entry{}}
	if s.lockWait <= 0 {
		s.lockWait = DefaultLockWait
	}
	return s
}

// Path returns the file path, "" for a memory-only store.
func (s *LocalStore) Path() string { return s.path }

// view runs fn over the records under the in-process mutex, re-reading the
// file (without the cross-process lock) when there is one.
func (s *LocalStore) view(fn func(recs map[string]*entry) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path != "" {
		recs, err := loadFile(s.path)
		if err != nil {
			return err
		}
		s.recs = recs
	}
	return fn(s.recs)
}

// update runs fn under the in-process mutex and, with a file, the
// cross-process lock, after re-reading the file; when fn reports a change the
// file is written atomically. An error from fn writes nothing.
func (s *LocalStore) update(fn func(recs map[string]*entry) (changed bool, err error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		_, err := fn(s.recs)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return wrapErr(ErrFileUnreadable, fmt.Errorf("binding file directory: %w", err))
	}
	unlock, err := s.lockFile()
	if err != nil {
		return err
	}
	defer unlock()
	recs, err := loadFile(s.path)
	if err != nil {
		return err
	}
	s.recs = recs
	changed, err := fn(recs)
	if err != nil || !changed {
		return err
	}
	return writeFile(s.path, recs)
}

// lockFile takes the cross-process lock, retrying for lockWait (the holder's
// critical section is a few milliseconds).
func (s *LocalStore) lockFile() (func(), error) {
	lockPath := s.path + ".lock"
	deadline := time.Now().Add(s.lockWait)
	var last error
	for {
		lock, err := store.AcquireFileLock(lockPath, "weeek-binding")
		if err == nil {
			return func() { _ = lock.Unlock() }, nil
		}
		last = err
		if !time.Now().Before(deadline) {
			return nil, wrapErr(ErrFileBusy, fmt.Errorf("lock %s: %w", lockPath, last))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// mutate applies fn to a copy of the record under key and stores the copy when
// fn reports written fields. It returns the record after the call.
func (s *LocalStore) mutate(key string, fn func(b *Binding) (touched []string, err error)) (Binding, error) {
	var out Binding
	err := s.update(func(recs map[string]*entry) (bool, error) {
		e, ok := recs[key]
		if !ok {
			return false, ErrNotFound
		}
		b := e.b.Clone()
		touched, err := fn(&b)
		if err != nil {
			return false, err
		}
		out = b.Clone()
		if len(touched) == 0 {
			return false, nil
		}
		e.b = b
		return true, nil
	})
	return out, err
}

func (s *LocalStore) Create(_ context.Context, key string, settings Settings) (Binding, error) {
	var out Binding
	err := s.update(func(recs map[string]*entry) (bool, error) {
		if _, exists := recs[key]; exists {
			return false, ErrExists
		}
		b, err := newBinding(key, settings, s.now())
		if err != nil {
			return false, err
		}
		recs[key] = &entry{b: b}
		out = b.Clone()
		return true, nil
	})
	return out, err
}

func (s *LocalStore) UpdateSettings(_ context.Context, key string, settings Settings) (Binding, error) {
	return s.mutate(key, func(b *Binding) ([]string, error) { return b.applySettings(settings, s.now()) })
}

func (s *LocalStore) Enable(_ context.Context, key string) (Binding, error) {
	return s.mutate(key, func(b *Binding) ([]string, error) { return b.enable(s.now()), nil })
}

func (s *LocalStore) Disable(_ context.Context, key string) (Binding, error) {
	return s.mutate(key, func(b *Binding) ([]string, error) { return b.disable(s.now()), nil })
}

func (s *LocalStore) ClearSuspension(_ context.Context, key string, reason SuspendedReason) (Binding, bool, error) {
	if err := checkReason(reason); err != nil {
		return Binding{}, false, err
	}
	applied := false
	b, err := s.mutate(key, func(b *Binding) ([]string, error) {
		touched := b.clearSuspension(reason, s.now())
		applied = len(touched) > 0
		return touched, nil
	})
	return b, applied, err
}

func (s *LocalStore) Get(_ context.Context, key string) (Binding, error) {
	var out Binding
	err := s.view(func(recs map[string]*entry) error {
		e, ok := recs[key]
		if !ok {
			return ErrNotFound
		}
		out = e.b.Clone()
		return nil
	})
	return out, err
}

func (s *LocalStore) List(_ context.Context) ([]Binding, error) {
	var out []Binding
	err := s.view(func(recs map[string]*entry) error {
		for _, e := range recs {
			out = append(out, e.b.Clone())
		}
		return nil
	})
	sortByCreation(out)
	return out, err
}

func (s *LocalStore) Due(_ context.Context, now time.Time) ([]Binding, error) {
	var out []Binding
	err := s.view(func(recs map[string]*entry) error {
		for _, e := range recs {
			if e.b.Due(now) {
				out = append(out, e.b.Clone())
			}
		}
		return nil
	})
	sortByDue(out)
	return out, err
}

func (s *LocalStore) Claim(_ context.Context, key string, seen, at time.Time, owner string, lease time.Duration) (Binding, bool, error) {
	if err := checkOwner(owner); err != nil {
		return Binding{}, false, err
	}
	seen, at = Norm(seen), Norm(at)
	claimed := false
	b, err := s.mutate(key, func(b *Binding) ([]string, error) {
		touched, won := b.claim(seen, at, owner, lease)
		claimed = won
		return touched, nil
	})
	if err != nil || !claimed {
		return Binding{}, false, err
	}
	return b, true, nil
}

func (s *LocalStore) Suspend(_ context.Context, key string, pass PassRef, reason SuspendedReason, at time.Time) (bool, error) {
	if err := checkReason(reason); err != nil {
		return false, err
	}
	applied := false
	_, err := s.mutate(key, func(b *Binding) ([]string, error) {
		if err := b.checkPass(pass); err != nil {
			return nil, err
		}
		touched, ok, err := b.suspend(reason, at)
		applied = ok
		return touched, err
	})
	return applied, err
}

func (s *LocalStore) RecordResult(_ context.Context, key string, pass PassRef, r Result) error {
	_, err := s.mutate(key, func(b *Binding) ([]string, error) {
		if err := b.checkPass(pass); err != nil {
			return nil, err
		}
		return b.applyResult(r)
	})
	return err
}

func (s *LocalStore) Release(_ context.Context, key, owner string) error {
	_, err := s.mutate(key, func(b *Binding) ([]string, error) { return b.release(owner) })
	return err
}

func (s *LocalStore) Delete(_ context.Context, key string) error {
	return s.update(func(recs map[string]*entry) (bool, error) {
		if _, ok := recs[key]; !ok {
			return false, ErrNotFound
		}
		delete(recs, key)
		return true, nil
	})
}

func sortByCreation(bs []Binding) {
	sort.Slice(bs, func(i, j int) bool {
		if !bs[i].CreatedAt.Equal(bs[j].CreatedAt) {
			return bs[i].CreatedAt.Before(bs[j].CreatedAt)
		}
		return bs[i].TeamID < bs[j].TeamID
	})
}

func sortByDue(bs []Binding) {
	sort.Slice(bs, func(i, j int) bool {
		di, dj := bs[i].dueSince(), bs[j].dueSince()
		if !di.Equal(dj) {
			return di.Before(dj)
		}
		return bs[i].TeamID < bs[j].TeamID
	})
}
