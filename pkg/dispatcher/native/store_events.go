package native

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// ScanEvents streams events from events.jsonl through visit, in file
// order. Returning false from visit stops the scan. Safe to call
// concurrently with writes — the file is append-only.
func (s *Store) ScanEvents(visit func(*Event) bool) error {
	p := filepath.Join(s.root, eventsFile)
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1<<16), 10*1024*1024)
	for scanner.Scan() {
		var e Event
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			continue
		}
		if !visit(&e) {
			return nil
		}
	}
	return scanner.Err()
}

// ListIssueEvents returns every event of events.jsonl whose issue_id is exactly
// id, in file order (the journal order; seq may repeat in old logs). A missing
// file is an empty list; a line that does not parse is skipped. The slice is
// never nil. Reads take no write lock — the file is append-only — so the call
// never waits for a writer (contracts/issue-events-api.md).
func (s *Store) ListIssueEvents(id string) ([]Event, error) {
	out := []Event{}
	if id == "" {
		return out, nil
	}
	// A cheap byte filter before the JSON decode: an id never needs escaping,
	// so every record of the issue carries it verbatim, and the live journal
	// (thousands of lines of other cards) is mostly skipped undecoded. The
	// decoded issue_id is still compared exactly — the id can also ride in
	// another record's payload (closed_blocker).
	needle := []byte(id)
	p := filepath.Join(s.root, eventsFile)
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return out, nil
		}
		return nil, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1<<16), 10*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if !bytes.Contains(line, needle) {
			continue
		}
		var e Event
		if err := json.Unmarshal(line, &e); err != nil {
			continue
		}
		if e.IssueID != id {
			continue
		}
		out = append(out, e)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// internals — must be called with s.mu held
// ---------------------------------------------------------------------------

// writeEventLineLocked formats an event and appends a single line to
// events.jsonl with fsync. Under the write lock the number is one more than the
// larger of the log's last readable record and the highest number this store
// has read or written (s.seq - 1), so writers of several processes never repeat
// a number; s.seq follows it on success.
func (s *Store) writeEventLineLocked(evt Event) error {
	seq := s.seq
	if last, ok, err := lastEventSeq(filepath.Join(s.root, eventsFile)); err != nil {
		return fmt.Errorf("native store: read the events tail: %w", err)
	} else if ok && last+1 > seq {
		seq = last + 1
	}
	evt.Seq = seq
	if evt.Timestamp.IsZero() {
		evt.Timestamp = time.Now().UTC()
	}
	line, err := json.Marshal(evt)
	if err != nil {
		return fmt.Errorf("native store: marshal event: %w", err)
	}
	line = append(line, '\n')
	p := filepath.Join(s.root, eventsFile)
	// O_RDWR (not O_WRONLY) so the torn-tail repair below can ReadAt the
	// final byte (ReadAt on a write-only fd returns EBADF). O_APPEND
	// still forces every write to EOF, so append semantics are unchanged.
	// Mirrors the runs-store hardening (a79ffa76).
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR|os.O_APPEND, filePerm)
	if err != nil {
		return fmt.Errorf("native store: open events: %w", err)
	}
	defer f.Close()

	// Repair a torn final line left by a prior crash (a partial JSONL
	// record with no trailing newline). Without this the next append
	// concatenates onto the torn bytes, merging two records into one
	// corrupt line — so a tailer skips it and loses BOTH the torn tail
	// AND this event. Runs under s.mu, so seq seeding + repair are atomic
	// within this process.
	info, statErr := f.Stat()
	var preSize int64
	if statErr == nil {
		preSize = info.Size()
	}
	if statErr == nil && preSize > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, preSize-1); err != nil {
			return fmt.Errorf("native store: inspect events tail: %w", err)
		}
		if last[0] != '\n' {
			if _, err := f.Write([]byte("\n")); err != nil {
				return fmt.Errorf("native store: separate torn event tail: %w", err)
			}
			preSize++
		}
	}

	n, writeErr := f.Write(line)
	if writeErr != nil || n != len(line) {
		// Roll back a short write (typically ENOSPC mid-line) to the
		// captured size so the file stays JSONL-clean. Only safe when
		// Stat succeeded; otherwise leaving the partial line is the
		// lesser evil (a guessed offset could drop prior good lines).
		if statErr == nil {
			_ = f.Truncate(preSize)
		}
		if writeErr != nil {
			return fmt.Errorf("native store: write event: %w", writeErr)
		}
		return fmt.Errorf("native store: short write on event (wrote %d of %d bytes)", n, len(line))
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("native store: sync event: %w", err)
	}
	s.seq = seq + 1
	return nil
}

// appendEventLocked drains any previously-buffered events whose append
// failed before writing the new one. A transient fsync hiccup that
// previously left a gap in events.jsonl now self-heals on the next
// successful operation — external tailers see every transition in
// the correct seq order, just delayed.
func (s *Store) appendEventLocked(evt Event) error {
	if len(s.pendingEvents) > 0 {
		drained := s.pendingEvents
		s.pendingEvents = nil
		for i, p := range drained {
			if err := s.writeEventLineLocked(p); err != nil {
				// Still flaky — re-buffer the failed entry, every
				// entry after it, and the new one. The caller can
				// retry; state on disk is consistent because the
				// issue file was already updated by the mutator.
				s.pendingEvents = append(s.pendingEvents, drained[i:]...)
				s.pendingEvents = append(s.pendingEvents, evt)
				return err
			}
		}
	}
	if err := s.writeEventLineLocked(evt); err != nil {
		s.pendingEvents = append(s.pendingEvents, evt)
		return err
	}
	return nil
}

// emitPostCommitEvent appends an event after a successful issue write.
// The issue file is the authoritative source for state recovery
// (populateIndex reads them at startup, not events.jsonl), so an event
// write failure here doesn't corrupt state. The buffered-replay path
// in appendEventLocked ensures external tailers still see every
// transition once the filesystem cooperates again.
func (s *Store) emitPostCommitEvent(evt Event) error {
	if err := s.appendEventLocked(evt); err != nil {
		// The issue file + in-memory index are already updated (the
		// authoritative state) and appendEventLocked buffered the event in
		// pendingEvents for replay. events.jsonl is non-authoritative, so we
		// must NOT propagate this as a mutation failure: a caller that maps it
		// to a 4xx/5xx for a write that actually succeeded would, on retry,
		// create a duplicate issue (Create generates a fresh UUID) or re-emit
		// the mutation. Warn and swallow. (Always returns nil; the error
		// return is kept only for the call-site signatures.)
		//
		// s.logger read directly, not via getLogger(): every caller holds
		// s.mu (post-commit internals), and getLogger would re-lock it.
		s.logger.Warn("native store: event log fsync failed; buffered for replay on next operation: %v", err)
	}
	return nil
}

// lastEventSeq is the number of the last readable record of the log at path:
// the one a torn tail or a malformed line does not hide, which ScanEvents skips
// the same way. ok is false for a missing, empty or wholly unreadable log. It
// reads a window from the end and widens it until a record fits, so the cost
// follows the tail, not the log.
func lastEventSeq(path string) (seq int64, ok bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, false, err
	}
	size := info.Size()
	for window := int64(64 << 10); ; window *= 2 {
		start := size - window
		if start < 0 {
			start = 0
		}
		buf := make([]byte, size-start)
		if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
			return 0, false, err
		}
		// A window that starts inside a line cannot vouch for that line's head.
		if start > 0 {
			if i := bytes.IndexByte(buf, '\n'); i >= 0 {
				buf = buf[i+1:]
			} else {
				buf = nil
			}
		}
		lines := bytes.Split(buf, []byte{'\n'})
		for i := len(lines) - 1; i >= 0; i-- {
			if len(bytes.TrimSpace(lines[i])) == 0 {
				continue
			}
			var e Event
			if json.Unmarshal(lines[i], &e) == nil {
				return e.Seq, true, nil
			}
		}
		if start == 0 {
			return 0, false, nil
		}
	}
}
