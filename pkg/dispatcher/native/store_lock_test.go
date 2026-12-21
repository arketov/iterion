package native

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"

	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	iterlog "github.com/arketov/iterion/pkg/log"
)

// holdLock takes the store's OS lock the way another process would, and
// returns the call that lets it go.
func holdLock(t *testing.T, root string) (release func()) {
	t.Helper()
	l := flock.New(LockPath(root))
	ok, err := l.TryLock()
	if err != nil || !ok {
		t.Fatalf("hold the lock: ok=%v err=%v", ok, err)
	}
	var once sync.Once
	release = func() { once.Do(func() { _ = l.Unlock() }) }
	t.Cleanup(release)
	return release
}

func newLockedStore(t *testing.T, root string) *Store {
	t.Helper()
	s, err := NewStore(root)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func readEvents(t *testing.T, s *Store) []Event {
	t.Helper()
	var out []Event
	if err := s.ScanEvents(func(e *Event) bool { out = append(out, *e); return true }); err != nil {
		t.Fatalf("ScanEvents: %v", err)
	}
	return out
}

func logCapture(t *testing.T, s *Store) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	s.SetLogger(iterlog.NewFallback(iterlog.LevelWarn, &syncWriter{w: &buf}))
	return &buf
}

type syncWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func TestLockWait_Spellings(t *testing.T) {
	cases := []struct {
		raw        string
		want       time.Duration
		wantUnread string
	}{
		{"", DefaultLockWait, ""},
		{"10s", 10 * time.Second, ""},
		{"250ms", 250 * time.Millisecond, ""},
		{"3", 3 * time.Second, ""},
		{"1m", time.Minute, ""},
		{"0", 0, ""},
		{"0s", 0, ""},
		{"off", 0, ""},
		{"soon", DefaultLockWait, "soon"},
		{"-5s", DefaultLockWait, "-5s"},
		{"-1", DefaultLockWait, "-1"},
		{"1.5", DefaultLockWait, "1.5"},
	}
	for _, c := range cases {
		t.Run(c.raw, func(t *testing.T) {
			t.Setenv(LockWaitEnv, c.raw)
			got, unread := LockWait()
			if got != c.want || unread != c.wantUnread {
				t.Fatalf("LockWait(%q) = %v, %q; want %v, %q", c.raw, got, unread, c.want, c.wantUnread)
			}
		})
	}
}

func TestUnreadableLockWaitFallsBackToTheDefaultAndSaysSoOnce(t *testing.T) {
	root := t.TempDir()
	// Opening a root with no board.json writes the default board, and that
	// write is the first to read the setting — before a test can swap the
	// logger in. Open and close once so the store under test starts on a
	// root whose board already exists and says nothing at open.
	if first, err := NewStore(root); err != nil {
		t.Fatalf("NewStore: %v", err)
	} else if err := first.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	t.Setenv(LockWaitEnv, "soon")
	s := newLockedStore(t, root)
	logs := logCapture(t, s)
	for i := 0; i < 3; i++ {
		if _, err := s.Create(Issue{Title: fmt.Sprintf("card %d", i)}); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}
	text := logs.String()
	if n := strings.Count(text, LockWaitEnv); n != 1 {
		t.Fatalf("the ignored value was named %d times, want once:\n%s", n, text)
	}
	if !strings.Contains(text, `"soon"`) {
		t.Fatalf("the log does not name the ignored value:\n%s", text)
	}
}

func TestStoreBusyError_TextAndCode(t *testing.T) {
	err := error(&StoreBusyError{Path: filepath.Join("C:", "data", "dispatcher", "issues.lock"), Wait: 10 * time.Second})
	want := "native store busy: the board write lock " + filepath.Join("C:", "data", "dispatcher", "issues.lock") +
		" was not released within 10s; nothing was written — retry"
	if err.Error() != want {
		t.Fatalf("text = %q\nwant   %q", err.Error(), want)
	}
	var busy *StoreBusyError
	if !errors.As(fmt.Errorf("wrapped: %w", err), &busy) || busy.Code() != "native_store_busy" {
		t.Fatalf("the code is %q, want native_store_busy", busy.Code())
	}
	if !IsStoreBusy(fmt.Errorf("wrapped: %w", err)) || IsStoreBusy(errors.New("other")) || IsStoreBusy(nil) {
		t.Fatal("IsStoreBusy does not tell the refusal from other errors")
	}
}

func TestBusyWriteChangesNothingAndTheRetryAfterReleasePasses(t *testing.T) {
	t.Setenv(LockWaitEnv, "60ms")
	root := t.TempDir()
	s := newLockedStore(t, root)
	card, err := s.Create(Issue{Title: "existing"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	eventsBefore := len(readEvents(t, s))
	boardBefore, _ := os.ReadFile(filepath.Join(root, boardFile))

	release := holdLock(t, root)
	start := time.Now()
	_, err = s.Create(Issue{Title: "refused"})
	if !IsStoreBusy(err) {
		t.Fatalf("Create under a held lock = %v, want the busy refusal", err)
	}
	if waited := time.Since(start); waited < 50*time.Millisecond {
		t.Fatalf("gave up after %v, before the 60ms wait ran out", waited)
	}
	var busy *StoreBusyError
	if errors.As(err, &busy) {
		if busy.Path != LockPath(root) || busy.Wait != 60*time.Millisecond {
			t.Fatalf("busy error = %+v, want path %s and wait 60ms", busy, LockPath(root))
		}
	}

	refusals := map[string]func() error{
		"Update":     func() error { _, err := s.Update(card.ID, Patch{Body: ptr("x")}); return err },
		"SetState":   func() error { _, err := s.SetState(card.ID, StateReady); return err },
		"AddComment": func() error { _, _, err := s.AddComment(card.ID, "me", "hi"); return err },
		"Delete":     func() error { return s.Delete(card.ID) },
		"Claim":      func() error { _, err := s.Claim(card.ID, "m"); return err },
		"RenameLabel": func() error {
			_, err := s.RenameLabel("a", "b")
			return err
		},
		"SetBoard": func() error { b, _ := s.Board(); return s.SetBoard(b) },
	}
	for name, op := range refusals {
		if err := op(); !IsStoreBusy(err) {
			t.Errorf("%s under a held lock = %v, want the busy refusal", name, err)
		}
	}

	got, err := s.Get(card.ID)
	if err != nil || got.Title != "existing" || got.Body != "" || len(got.Comments) != 0 || got.Claim != "" || got.State != card.State {
		t.Fatalf("a refused write changed the card: %+v err=%v", got, err)
	}
	if all, _ := s.List(ListFilter{}); len(all) != 1 {
		t.Fatalf("a refused Create left %d cards, want 1", len(all))
	}
	if n := len(readEvents(t, s)); n != eventsBefore {
		t.Fatalf("a refused write appended %d event(s)", n-eventsBefore)
	}
	if boardAfter, _ := os.ReadFile(filepath.Join(root, boardFile)); !bytes.Equal(boardBefore, boardAfter) {
		t.Fatal("a refused write rewrote board.json")
	}
	files, _ := filepath.Glob(filepath.Join(root, issuesDir, "*"))
	if len(files) != 1 {
		t.Fatalf("issues/ holds %d files after refused writes, want 1: %v", len(files), files)
	}

	release()
	if _, err := s.Create(Issue{Title: "after release"}); err != nil {
		t.Fatalf("the retry after the release failed: %v", err)
	}
	if _, _, err := s.AddComment(card.ID, "me", "hi"); err != nil {
		t.Fatalf("AddComment after the release: %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestAnotherHolderIsWaitedForAndThenTheWritePasses(t *testing.T) {
	t.Setenv(LockWaitEnv, "5s")
	root := t.TempDir()
	s := newLockedStore(t, root)
	release := holdLock(t, root)
	go func() {
		time.Sleep(150 * time.Millisecond)
		release()
	}()
	start := time.Now()
	if _, err := s.Create(Issue{Title: "waited"}); err != nil {
		t.Fatalf("a write that waits within the bound failed: %v", err)
	}
	if time.Since(start) < 100*time.Millisecond {
		t.Fatal("the write did not wait for the holder")
	}
}

func TestWaitWithoutABoundNeverRefuses(t *testing.T) {
	t.Setenv(LockWaitEnv, "off")
	root := t.TempDir()
	s := newLockedStore(t, root)
	release := holdLock(t, root)
	go func() {
		time.Sleep(200 * time.Millisecond)
		release()
	}()
	if _, err := s.Create(Issue{Title: "patient"}); err != nil {
		t.Fatalf("an unbounded wait refused: %v", err)
	}
}

func TestReadsDoNotWaitForTheLock(t *testing.T) {
	t.Setenv(LockWaitEnv, "off")
	root := t.TempDir()
	s := newLockedStore(t, root)
	card, err := s.Create(Issue{Title: "readable"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	release := holdLock(t, root)

	// A writer is parked on the lock (no bound), and it must not hold the
	// readers up while it waits.
	writerDone := make(chan error, 1)
	go func() {
		_, err := s.Create(Issue{Title: "parked"})
		writerDone <- err
	}()
	time.Sleep(50 * time.Millisecond)

	reads := make(chan error, 1)
	go func() {
		if _, err := s.Get(card.ID); err != nil {
			reads <- err
			return
		}
		if _, err := s.List(ListFilter{}); err != nil {
			reads <- err
			return
		}
		if _, err := s.Board(); err != nil {
			reads <- err
			return
		}
		if _, err := s.AggregateLabels(); err != nil {
			reads <- err
			return
		}
		reads <- s.ScanEvents(func(*Event) bool { return true })
	}()
	select {
	case err := <-reads:
		if err != nil {
			t.Fatalf("a read failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a read waited for the write lock")
	}
	select {
	case <-writerDone:
		t.Fatal("the parked writer finished while the lock was held")
	default:
	}
	release()
	select {
	case err := <-writerDone:
		if err != nil {
			t.Fatalf("the parked writer failed after the release: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the parked writer did not finish after the release")
	}
}

func TestFilesystemWithoutLockingWarnsOnceAtOpenAndStillWrites(t *testing.T) {
	root := t.TempDir()
	restore := newFileLocker
	newFileLocker = func(string) fileLocker { return failingLocker{} }
	t.Cleanup(func() { newFileLocker = restore })

	// A new store logs to the stderr of the moment: stand a file in for it, so
	// what opening says can be read back.
	stderr, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	realStderr := os.Stderr
	os.Stderr = stderr
	s, openErr := NewStore(root)
	os.Stderr = realStderr
	if openErr != nil {
		t.Fatalf("NewStore on a filesystem that cannot lock: %v", openErr)
	}
	t.Cleanup(func() { _ = s.Close() })
	atOpen, _ := os.ReadFile(stderr.Name())
	_ = stderr.Close()

	want := "native store: cross-process write lock unavailable (" + LockPath(root) + ": no locks here) — writes are ordered within this process only"
	if !strings.Contains(string(atOpen), want) {
		t.Fatalf("opening the store did not say so, or reworded it:\n%s\nwant it to contain\n%s", atOpen, want)
	}
	if _, statErr := os.Stat(LockPath(root)); statErr == nil {
		t.Fatal("opening created issues.lock: the file belongs to the first write")
	}

	logs := logCapture(t, s)
	for i := 0; i < 3; i++ {
		if _, err := s.Create(Issue{Title: fmt.Sprintf("card %d", i)}); err != nil {
			t.Fatalf("Create on a filesystem that cannot lock: %v", err)
		}
	}
	if n := strings.Count(string(atOpen), "cross-process write lock unavailable"); n != 1 {
		t.Fatalf("the warning was written %d times at open, want once", n)
	}
	if strings.Contains(logs.String(), "write lock unavailable") {
		t.Fatalf("a write repeated the warning:\n%s", logs.String())
	}
	if all, _ := s.List(ListFilter{}); len(all) != 3 {
		t.Fatalf("%d cards after three writes, want 3", len(all))
	}
}

func TestOpeningAStoreOnAFilesystemThatLocksSaysNothingAndLeavesNoLockFile(t *testing.T) {
	root := t.TempDir()
	stderr, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	realStderr := os.Stderr
	os.Stderr = stderr
	s, openErr := NewStore(root)
	os.Stderr = realStderr
	if openErr != nil {
		t.Fatal(openErr)
	}
	_ = s.Close()
	text, _ := os.ReadFile(stderr.Name())
	_ = stderr.Close()
	if strings.Contains(string(text), "write lock unavailable") {
		t.Fatalf("a filesystem that locks was reported as one that cannot:\n%s", text)
	}
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".lock-probe") {
			t.Fatalf("the lock probe left %s behind", e.Name())
		}
	}
}

type failingLocker struct{}

func (failingLocker) TryLock() (bool, error) { return false, errors.New("no locks here") }
func (failingLocker) Unlock() error          { return nil }

func TestTwoStoresWritingOneCardLoseNoComment(t *testing.T) {
	root := t.TempDir()
	a := newLockedStore(t, root)
	b := newLockedStore(t, root)
	card, err := a.Create(Issue{Title: "shared"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	const each = 25
	var wg sync.WaitGroup
	for name, s := range map[string]*Store{"a": a, "b": b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				if _, _, err := s.AddComment(card.ID, name, fmt.Sprintf("%s-%d", name, i)); err != nil {
					t.Errorf("AddComment(%s): %v", name, err)
					return
				}
			}
		}()
	}
	wg.Wait()

	for label, s := range map[string]*Store{"a": a, "b": b, "fresh": newLockedStore(t, root)} {
		got, err := s.readIssueFromDisk(card.ID)
		if err != nil {
			t.Fatalf("read %s: %v", label, err)
		}
		if len(got.Comments) != 2*each {
			t.Fatalf("the card on disk holds %d comments, want %d: one writer's comments were lost", len(got.Comments), 2*each)
		}
	}
}

func TestAWriterBuildsOnTheCardAsTheDiskHoldsIt(t *testing.T) {
	root := t.TempDir()
	a := newLockedStore(t, root)
	b := newLockedStore(t, root)
	card, err := a.Create(Issue{Title: "original"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := b.Get(card.ID); err != nil {
		t.Fatalf("b.Get: %v", err)
	}
	if _, err := b.Update(card.ID, Patch{Title: ptr("renamed by b")}); err != nil {
		t.Fatalf("b.Update: %v", err)
	}
	// a's index is behind the title b wrote: put the old card back, whatever the
	// watcher did meanwhile.
	a.mu.Lock()
	a.setIndexLocked(card.ID, cloneIssue(card))
	a.mu.Unlock()
	if _, err := a.Update(card.ID, Patch{Body: ptr("body by a")}); err != nil {
		t.Fatalf("a.Update: %v", err)
	}
	got, err := a.readIssueFromDisk(card.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "renamed by b" || got.Body != "body by a" {
		t.Fatalf("card on disk = title %q body %q; want b's title kept and a's body added", got.Title, got.Body)
	}
}

func TestADeleteOfACardAnotherInstanceCreatedFindsItOnDisk(t *testing.T) {
	root := t.TempDir()
	a := newLockedStore(t, root)
	b := newLockedStore(t, root)
	card, err := b.Create(Issue{Title: "made by b"})
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.dropIndexLocked(card.ID) // a has not seen the card, whatever the watcher did
	a.mu.Unlock()
	if err := a.Delete(card.ID); err != nil {
		t.Fatalf("a.Delete of a card only the disk knew: %v", err)
	}
	if _, err := b.readIssueFromDisk(card.ID); !errors.Is(err, tracker.ErrNotFound) {
		t.Fatalf("the card is still on disk: %v", err)
	}
	if err := a.Delete(card.ID); !errors.Is(err, tracker.ErrNotFound) {
		t.Fatalf("a second Delete = %v, want not found", err)
	}
}

func TestEventNumbersGrowStrictlyAcrossInstances(t *testing.T) {
	root := t.TempDir()
	a := newLockedStore(t, root)
	b := newLockedStore(t, root)
	card, err := a.Create(Issue{Title: "events"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		s := a
		if i%2 == 1 {
			s = b
		}
		if _, _, err := s.AddComment(card.ID, "me", fmt.Sprint(i)); err != nil {
			t.Fatalf("AddComment %d: %v", i, err)
		}
	}
	events := readEvents(t, a)
	if len(events) != 11 {
		t.Fatalf("%d events, want 11 (one create and ten comments)", len(events))
	}
	for i, e := range events {
		if e.Seq != int64(i) {
			t.Fatalf("event %d carries seq %d: numbers must be 0,1,2,… in file order, got %v", i, e.Seq, seqsOf(events))
		}
	}
}

func seqsOf(events []Event) []int64 {
	out := make([]int64, len(events))
	for i, e := range events {
		out[i] = e.Seq
	}
	return out
}

func TestTheFirstEventOfAnEmptyLogIsNumberedZero(t *testing.T) {
	s := newLockedStore(t, t.TempDir())
	if _, err := s.Create(Issue{Title: "first"}); err != nil {
		t.Fatal(err)
	}
	events := readEvents(t, s)
	if len(events) == 0 || events[0].Seq != 0 {
		t.Fatalf("first event = %+v, want seq 0", events)
	}
}

func TestEventNumberFollowsTheHighestOfLogTailAndWhatTheInstanceHasSeen(t *testing.T) {
	root := t.TempDir()
	s := newLockedStore(t, root)
	// The instance has written 0..2.
	for i := 0; i < 3; i++ {
		if _, err := s.Create(Issue{Title: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	// Another writer appends 3..9 behind its back.
	other := newLockedStore(t, root)
	other.mu.Lock()
	other.seq = 3
	for i := 0; i < 7; i++ {
		if err := other.writeEventLineLocked(Event{Type: "external"}); err != nil {
			other.mu.Unlock()
			t.Fatal(err)
		}
	}
	other.mu.Unlock()
	if _, err := s.Create(Issue{Title: "after"}); err != nil {
		t.Fatal(err)
	}
	events := readEvents(t, s)
	if got := events[len(events)-1].Seq; got != 10 {
		t.Fatalf("the instance wrote seq %d after the log reached 9, want 10", got)
	}
}

func TestEventNumberIsNotBelowWhatTheInstanceHasWrittenWhenTheLogIsGone(t *testing.T) {
	root := t.TempDir()
	s := newLockedStore(t, root)
	for i := 0; i < 3; i++ {
		if _, err := s.Create(Issue{Title: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(root, eventsFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(Issue{Title: "after"}); err != nil {
		t.Fatal(err)
	}
	events := readEvents(t, s)
	if len(events) != 1 || events[0].Seq != 3 {
		t.Fatalf("events after the log vanished = %v, want one event numbered 3", seqsOf(events))
	}
}

func TestLastEventSeqSkipsAnUnreadableTailAndReadsLongLines(t *testing.T) {
	p := filepath.Join(t.TempDir(), eventsFile)
	if _, ok, err := lastEventSeq(p); ok || err != nil {
		t.Fatalf("missing log: ok=%v err=%v", ok, err)
	}
	long := strings.Repeat("x", 200<<10) // a record longer than the first read window
	body := `{"seq":4,"type":"a"}` + "\n" +
		`{"seq":5,"type":"b","payload":{"blob":"` + long + `"}}` + "\n" +
		`{"seq":6,"type":"tor`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	seq, ok, err := lastEventSeq(p)
	if err != nil || !ok || seq != 5 {
		t.Fatalf("lastEventSeq = %d, %v, %v; want 5 (the torn record 6 is not readable)", seq, ok, err)
	}
	if err := os.WriteFile(p, []byte("garbage\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := lastEventSeq(p); ok || err != nil {
		t.Fatalf("a log with no readable record: ok=%v err=%v", ok, err)
	}
}

func TestAnEventThatFailedToWriteIsAppendedByTheNextWrite(t *testing.T) {
	root := t.TempDir()
	s := newLockedStore(t, root)
	if _, err := s.Create(Issue{Title: "one"}); err != nil {
		t.Fatal(err)
	}
	// The log cannot be opened for appending: a directory stands in its place.
	p := filepath.Join(root, eventsFile)
	data, _ := os.ReadFile(p)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(Issue{Title: "event lost"}); err != nil {
		t.Fatalf("a card write whose event cannot be written must still succeed: %v", err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(Issue{Title: "three"}); err != nil {
		t.Fatal(err)
	}
	events := readEvents(t, s)
	if len(events) != 3 {
		t.Fatalf("%d events after the recovery, want the first, the buffered one and the new one", len(events))
	}
	for i := 1; i < len(events); i++ {
		if events[i].Seq <= events[i-1].Seq {
			t.Fatalf("event numbers do not grow: %v", seqsOf(events))
		}
	}
}

func TestBusyMultiCardOperationChangesNoCard(t *testing.T) {
	t.Setenv(LockWaitEnv, "40ms")
	root := t.TempDir()
	s := newLockedStore(t, root)
	for i := 0; i < 3; i++ {
		if _, err := s.Create(Issue{Title: fmt.Sprint(i), Labels: []string{"old"}}); err != nil {
			t.Fatal(err)
		}
	}
	events := len(readEvents(t, s))
	release := holdLock(t, root)
	if _, err := s.RenameLabel("old", "new"); !IsStoreBusy(err) {
		t.Fatalf("RenameLabel under a held lock = %v, want the busy refusal", err)
	}
	all, _ := s.List(ListFilter{})
	for _, c := range all {
		if len(c.Labels) != 1 || c.Labels[0] != "old" {
			t.Fatalf("a refused rename changed a card: %+v", c.Labels)
		}
	}
	if n := len(readEvents(t, s)); n != events {
		t.Fatalf("a refused rename appended %d event(s)", n-events)
	}
	release()
	n, err := s.RenameLabel("old", "new")
	if err != nil || n != 3 {
		t.Fatalf("RenameLabel after the release = %d, %v; want 3 cards", n, err)
	}
}

func TestOpeningAStoreThatNeedsABoardWaitsForTheLockToo(t *testing.T) {
	t.Setenv(LockWaitEnv, "40ms")
	root := t.TempDir()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	holdLock(t, root)
	_, err := NewStore(root)
	if !IsStoreBusy(err) {
		t.Fatalf("NewStore creating board.json under a held lock = %v, want the busy refusal", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, boardFile)); statErr == nil {
		t.Fatal("board.json was written without the lock")
	}
}

func TestOpeningAnExistingStoreTakesNoLock(t *testing.T) {
	root := t.TempDir()
	first := newLockedStore(t, root)
	_ = first
	holdLock(t, root)
	s, err := NewStore(root)
	if err != nil {
		t.Fatalf("a store that only reads must open while the lock is held: %v", err)
	}
	_ = s.Close()
}

// The child process of TestAChildProcessAndTheParentWriteOneCardWithoutLosingAComment.
func TestHelperNativeStoreWriter(t *testing.T) {
	root := os.Getenv("ITERION_TEST_NATIVE_CHILD_ROOT")
	if root == "" {
		t.Skip("helper process only")
	}
	id := os.Getenv("ITERION_TEST_NATIVE_CHILD_CARD")
	n, _ := strconv.Atoi(os.Getenv("ITERION_TEST_NATIVE_CHILD_COUNT"))
	s, err := NewStore(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "child NewStore:", err)
		os.Exit(3)
	}
	for i := 0; i < n; i++ {
		if _, _, err := s.AddComment(id, "child", fmt.Sprintf("child-%d", i)); err != nil {
			fmt.Fprintln(os.Stderr, "child AddComment:", err)
			os.Exit(4)
		}
	}
	_ = s.Close()
	os.Exit(0)
}

func TestAChildProcessAndTheParentWriteOneCardWithoutLosingAComment(t *testing.T) {
	root := t.TempDir()
	parent := newLockedStore(t, root)
	card, err := parent.Create(Issue{Title: "shared with a process"})
	if err != nil {
		t.Fatal(err)
	}
	const each = 30
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperNativeStoreWriter$")
	cmd.Env = append(os.Environ(),
		"ITERION_TEST_NATIVE_CHILD_ROOT="+root,
		"ITERION_TEST_NATIVE_CHILD_CARD="+card.ID,
		"ITERION_TEST_NATIVE_CHILD_COUNT="+strconv.Itoa(each),
		LockWaitEnv+"=off",
	)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the child: %v", err)
	}
	for i := 0; i < each; i++ {
		if _, _, err := parent.AddComment(card.ID, "parent", fmt.Sprintf("parent-%d", i)); err != nil {
			t.Fatalf("parent AddComment: %v", err)
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the child failed: %v\n%s", err, out.String())
	}
	got, err := newLockedStore(t, root).readIssueFromDisk(card.ID)
	if err != nil {
		t.Fatal(err)
	}
	var parentN, childN int
	for _, c := range got.Comments {
		switch c.Author {
		case "parent":
			parentN++
		case "child":
			childN++
		}
	}
	if parentN != each || childN != each {
		t.Fatalf("comments on disk: parent %d, child %d; want %d each — a writer lost the other's comments", parentN, childN, each)
	}
	events := readEvents(t, parent)
	for i := 1; i < len(events); i++ {
		if events[i].Seq <= events[i-1].Seq {
			t.Fatalf("event numbers of two processes repeat or fall at line %d: %v", i, seqsOf(events))
		}
	}
}

func TestBusyWaitingDepsSweepAndReasonedCASMoveChangeNothing(t *testing.T) {
	t.Setenv(LockWaitEnv, "40ms")
	root := t.TempDir()
	s := newLockedStore(t, root)
	card, err := s.Create(Issue{Title: "parked", State: StateBacklog})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	events := len(readEvents(t, s))

	release := holdLock(t, root)
	if err := s.PromoteSatisfiedWaitingDeps(); !IsStoreBusy(err) {
		t.Fatalf("PromoteSatisfiedWaitingDeps under a held lock = %v, want the busy refusal", err)
	}
	if _, _, err := s.SetStateFromReason(card.ID, StateBacklog, StateReady, "why"); !IsStoreBusy(err) {
		t.Fatalf("SetStateFromReason under a held lock = %v, want the busy refusal", err)
	}
	if _, _, err := s.SetStateFrom(card.ID, StateBacklog, StateReady); !IsStoreBusy(err) {
		t.Fatalf("SetStateFrom under a held lock = %v, want the busy refusal", err)
	}
	if got, _ := s.Get(card.ID); got == nil || got.State != StateBacklog {
		t.Fatalf("a refused move changed the card: %+v", got)
	}
	if n := len(readEvents(t, s)); n != events {
		t.Fatalf("a refused write appended %d event(s)", n-events)
	}

	release()
	if _, changed, err := s.SetStateFromReason(card.ID, StateBacklog, StateReady, "why"); err != nil || !changed {
		t.Fatalf("SetStateFromReason after the release = changed %v, %v", changed, err)
	}
}
