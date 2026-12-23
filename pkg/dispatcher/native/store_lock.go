package native

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/gofrs/flock"
)

// The cross-process write lock of the file store
// (docs/features/board-task-sidebar/data-model.md, "Межпроцессная блокировка
// файлового хранилища"): one exclusive OS lock on <root>/issues.lock, held by
// every write of the store — cards, board.json, events.jsonl — whichever
// process or Store instance makes it.
//
// The order every writer follows:
//
//	wmu (writers of this Store) → the OS lock → mu (readers of this Store)
//
// The OS lock is taken BEFORE mu, so a writer waiting for another process never
// holds mu and a reader is never made to wait for it. Under the lock the
// writer re-reads what it changes from disk (readIssueLocked, reloadBoard)
// instead of trusting its memory, which is what keeps a write of another
// process from being overwritten.

const (
	// lockFileName is the lock file inside the store root. Empty, created by
	// the first write and never removed.
	lockFileName = "issues.lock"

	// LockWaitEnv names the setting that bounds a writer's wait for the lock.
	LockWaitEnv = "ITERION_NATIVE_LOCK_WAIT"

	// DefaultLockWait is the bound when LockWaitEnv is unset or unreadable.
	DefaultLockWait = 10 * time.Second

	// CodeStoreBusy is the stable error code of a write that ran out of wait.
	CodeStoreBusy = "native_store_busy"
)

// lockPollInterval is the pause between two attempts at the lock; a var so a
// test can shorten it.
var lockPollInterval = 5 * time.Millisecond

// StoreBusyError is the error of a write that did not get the board write lock
// within the wait. The write changed nothing: no card, no board file, no event.
// The text is the contract's (contracts/file-store-busy.md).
type StoreBusyError struct {
	// Path is the lock file, as the host spells it.
	Path string
	// Wait is the bound that ran out.
	Wait time.Duration
}

func (e *StoreBusyError) Error() string {
	return fmt.Sprintf("native store busy: the board write lock %s was not released within %s; nothing was written — retry", e.Path, e.Wait)
}

// Code is the stable error code, native_store_busy.
func (e *StoreBusyError) Code() string { return CodeStoreBusy }

// IsStoreBusy reports whether err is, or wraps, a StoreBusyError.
func IsStoreBusy(err error) bool {
	var busy *StoreBusyError
	return errors.As(err, &busy)
}

// LockWait resolves ITERION_NATIVE_LOCK_WAIT: a Go duration or a bare number of
// seconds; unset is DefaultLockWait; 0, 0s or "off" is 0, which means wait
// without a bound; anything else — a negative value included — is
// DefaultLockWait and its raw text, for the caller to name in a log line.
func LockWait() (wait time.Duration, unread string) {
	raw := os.Getenv(LockWaitEnv)
	if raw == "" {
		return DefaultLockWait, ""
	}
	if raw == "off" {
		return 0, ""
	}
	if d, err := time.ParseDuration(raw); err == nil {
		if d < 0 {
			return DefaultLockWait, raw
		}
		return d, ""
	}
	if n, err := strconv.Atoi(raw); err == nil {
		if n < 0 {
			return DefaultLockWait, raw
		}
		return time.Duration(n) * time.Second, ""
	}
	return DefaultLockWait, raw
}

// fileLocker is the OS lock the store takes: the part of gofrs/flock it uses,
// as a seam so a test can stand for a filesystem that cannot lock.
type fileLocker interface {
	TryLock() (bool, error)
	Unlock() error
}

// newFileLocker opens the lock on path. A var for the test seam only.
var newFileLocker = func(path string) fileLocker { return flock.New(path) }

// LockPath is the lock file of the store rooted at root.
func LockPath(root string) string { return filepath.Join(root, lockFileName) }

// lockWrite begins one write of the store: it takes the in-process writer
// slot, then the OS lock, and on return the caller holds both until
// unlockWrite. The wait is bounded by LockWait, counted from this call by the
// monotonic clock — every attempt starts the count afresh. A write that ran
// out of wait returns *StoreBusyError and holds nothing.
//
// On a filesystem that cannot lock (found out at open, probeFileLock, or by a
// lock attempt that fails later) the store says so once and orders its
// writes within the process only.
func (s *Store) lockWrite() error {
	s.wmu.Lock()
	if err := s.acquireFileLock(); err != nil {
		s.wmu.Unlock()
		return err
	}
	s.writeHeld.Store(true)
	s.reloadBoard()
	return nil
}

// unlockWrite ends the write lockWrite began.
func (s *Store) unlockWrite() {
	s.writeHeld.Store(false)
	if s.fileLock != nil {
		if err := s.fileLock.Unlock(); err != nil {
			s.getLogger().Warn("native store: releasing the board write lock %s: %v", LockPath(s.root), err)
		}
		s.fileLock = nil
	}
	s.wmu.Unlock()
	fireSeam(&writeReleased, s)
}

// writeReleased is a test seam, unset in production: called at the end of every
// write, after both locks are released. A test uses it to take the lock between
// the steps of a route that makes several writes.
var writeReleased atomic.Pointer[func(*Store)]

// SetWriteReleasedHookForTest installs f to run at the end of every write of
// every Store, after its locks are released, and returns the call that removes
// it. For tests of the routes that write in several steps; nil in production.
func SetWriteReleasedHookForTest(f func(*Store)) (restore func()) {
	if f == nil {
		writeReleased.Store(nil)
	} else {
		writeReleased.Store(&f)
	}
	return func() { writeReleased.Store(nil) }
}

// acquireFileLock takes the OS lock. Caller holds wmu.
func (s *Store) acquireFileLock() error {
	if s.lockUnavailable {
		return nil
	}
	path := LockPath(s.root)
	wait, unread := LockWait()
	if unread != "" && unread != s.lockWaitIgnored {
		s.lockWaitIgnored = unread
		s.getLogger().Warn("native store: %s=%q is neither a Go duration nor a number of seconds; using %s (0, 0s or \"off\" waits without a bound)", LockWaitEnv, unread, DefaultLockWait)
	}
	l := newFileLocker(path)
	start := time.Now()
	for {
		locked, err := l.TryLock()
		if err != nil {
			s.lockUnavailable = true
			s.getLogger().Warn("native store: cross-process write lock unavailable (%s: %v) — writes are ordered within this process only", path, err)
			return nil
		}
		if locked {
			s.fileLock = l
			return nil
		}
		if wait > 0 && time.Since(start) >= wait {
			return &StoreBusyError{Path: path, Wait: wait}
		}
		time.Sleep(lockPollInterval)
	}
}

// reloadBoard re-reads board.json under the write lock, so a card is
// validated against the columns another process may have just changed. The
// store's own board stays when the file cannot be read — a stale board beats
// refusing every write. Takes mu itself: the caller does not hold it yet.
func (s *Store) reloadBoard() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.board == nil {
		return
	}
	data, err := os.ReadFile(filepath.Join(s.root, boardFile))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.logger.Warn("native store: re-reading board.json under the write lock: %v — keeping the board in memory", err)
		}
		return
	}
	var b Board
	if err := json.Unmarshal(data, &b); err != nil {
		s.logger.Warn("native store: board.json does not parse (%v) — keeping the board in memory", err)
		return
	}
	if err := b.Validate(); err != nil {
		s.logger.Warn("native store: board.json is not a valid board (%v) — keeping the board in memory", err)
		return
	}
	s.board = &b
}

// probeFileLock finds out at open whether the filesystem under the store can
// hold an OS lock, and says so once if it cannot: the store then orders its
// writes within this process only. It locks a scratch file beside issues.lock,
// so the lock file itself is still created by the first write and a store that
// only reads leaves nothing behind. A directory the probe cannot create its
// scratch file in proves nothing about locking and is left to the first write.
func (s *Store) probeFileLock() {
	probe, err := os.CreateTemp(s.root, ".lock-probe-*")
	if err != nil {
		return
	}
	name := probe.Name()
	_ = probe.Close()
	defer os.Remove(name)
	l := newFileLocker(name)
	locked, err := l.TryLock()
	if err != nil {
		s.lockUnavailable = true
		s.logger.Warn("native store: cross-process write lock unavailable (%s: %v) — writes are ordered within this process only", LockPath(s.root), err)
		return
	}
	if locked {
		_ = l.Unlock()
	}
}
