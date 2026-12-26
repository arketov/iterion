package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	iterlog "github.com/arketov/iterion/pkg/log"
)

// indexStore opens a new filesystem store and returns it with what it warns.
func indexStore(t *testing.T) (*FilesystemRunStore, *bytes.Buffer) {
	t.Helper()
	warnings := &bytes.Buffer{}
	s, err := New(t.TempDir(), WithLogger(iterlog.New(iterlog.LevelWarn, warnings)))
	if err != nil {
		t.Fatal(err)
	}
	return s, warnings
}

// putRun creates run id and stamps its parent and source card ("" for none).
func putRun(t *testing.T, s *FilesystemRunStore, id, parent, issue string) {
	t.Helper()
	if _, err := s.CreateRun(t.Context(), id, "wf", nil); err != nil {
		t.Fatalf("CreateRun %s: %v", id, err)
	}
	editRun(t, s, id, func(r *Run) {
		r.ParentRunID = parent
		if issue != "" {
			r.Source = &RunSource{IssueID: issue}
		}
	})
}

func editRun(t *testing.T, s *FilesystemRunStore, id string, edit func(*Run)) {
	t.Helper()
	r, err := s.LoadRun(t.Context(), id)
	if err != nil {
		t.Fatalf("LoadRun %s: %v", id, err)
	}
	edit(r)
	if err := s.SaveRun(t.Context(), r); err != nil {
		t.Fatalf("SaveRun %s: %v", id, err)
	}
}

func requireChildren(t *testing.T, s *FilesystemRunStore, parent string, want ...string) {
	t.Helper()
	ids, err := s.ListChildRuns(t.Context(), parent)
	if err != nil || !slices.Equal(ids, want) {
		t.Fatalf("ListChildRuns(%s) = %v, %v; want %v", parent, ids, err, want)
	}
}

func requireIssueRuns(t *testing.T, s *FilesystemRunStore, issue string, want ...string) {
	t.Helper()
	ids, err := s.ListRunsBySourceIssue(t.Context(), issue)
	if err != nil || !slices.Equal(ids, want) {
		t.Fatalf("ListRunsBySourceIssue(%s) = %v, %v; want %v", issue, ids, err, want)
	}
}

// readProbe counts the records the index reads and can hold its first read.
type readProbe struct {
	mu    sync.Mutex
	reads map[string]int

	hold    bool
	first   sync.Once
	entered chan struct{}
	release chan struct{}
}

func probeReads(s *FilesystemRunStore) *readProbe {
	p := &readProbe{reads: map[string]int{}, entered: make(chan struct{}), release: make(chan struct{})}
	s.runIndex.beforeRead = p.read
	return p
}

// holdFirstRead stops the first record read until release is closed, with the
// refresh that makes it under way.
func holdFirstRead(s *FilesystemRunStore) *readProbe {
	p := probeReads(s)
	p.hold = true
	return p
}

func (p *readProbe) read(id string) {
	p.mu.Lock()
	p.reads[id]++
	p.mu.Unlock()
	if p.hold {
		p.first.Do(func() {
			close(p.entered)
			<-p.release
		})
	}
}

func (p *readProbe) count(id string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reads[id]
}

// queuedContext reports when its question reaches the wait for the index, the
// first place a question asks for Done.
type queuedContext struct {
	context.Context
	once   sync.Once
	queued chan struct{}
}

func (c *queuedContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.queued) })
	return c.Context.Done()
}

type childrenAnswer struct {
	ids []string
	err error
}

// askChildren asks for the children of "parent" in the background.
func askChildren(ctx context.Context, s *FilesystemRunStore) <-chan childrenAnswer {
	out := make(chan childrenAnswer, 1)
	go func() {
		ids, err := s.ListChildRuns(ctx, "parent")
		out <- childrenAnswer{ids, err}
	}()
	return out
}

// queueChildren is askChildren, returning once the question waits for the index.
func queueChildren(ctx context.Context, s *FilesystemRunStore) <-chan childrenAnswer {
	c := &queuedContext{Context: ctx, queued: make(chan struct{})}
	out := askChildren(c, s)
	<-c.queued
	return out
}

func requireAnswer(t *testing.T, name string, got childrenAnswer, want ...string) {
	t.Helper()
	if got.err != nil || !slices.Equal(got.ids, want) {
		t.Fatalf("%s = %v, %v; want %v", name, got.ids, got.err, want)
	}
}

// The index answers as a scan of every run does: the same runs, by creation
// time and then ID, without the unreadable, deleted and orphan ones.
func TestRunIndexAnswersAsAScanOfEveryRun(t *testing.T) {
	t.Parallel()
	s, _ := indexStore(t)
	putRun(t, s, "parent", "", "")
	for id, at := range map[string]int64{"z": 200, "a": 200, "m": 200, "y": 100, "corrupt": 50, "deleted": 60} {
		putRun(t, s, id, "parent", "native:card")
		editRun(t, s, id, func(r *Run) { r.CreatedAt = time.Unix(at, 0).UTC() })
	}
	putRun(t, s, "unrelated", "other", "native:other")
	if err := os.WriteFile(s.runJSONPath("corrupt"), []byte("{not json"), filePerm); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRun(t.Context(), "deleted"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.runDir("orphan"), dirPerm); err != nil {
		t.Fatal(err)
	}
	want := []string{"y", "a", "m", "z"}
	requireChildren(t, s, "parent", want...)
	requireIssueRuns(t, s, "native:card", want...)
	scanned, err := s.filterRunsSorted(t.Context(), func(r *Run) bool { return r.ParentRunID == "parent" })
	if err != nil || !slices.Equal(scanned, want) {
		t.Fatalf("scan of every run = %v, %v; want %v", scanned, err, want)
	}
	if ids, err := s.ListChildRuns(t.Context(), "nobody"); err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("ListChildRuns(nobody) = %#v, %v; want an empty slice", ids, err)
	}
}

func TestRunIndexSeesANewRun(t *testing.T) {
	t.Parallel()
	s, _ := indexStore(t)
	putRun(t, s, "parent", "", "")
	requireChildren(t, s, "parent")
	requireIssueRuns(t, s, "native:card")
	putRun(t, s, "child", "parent", "native:card")
	requireChildren(t, s, "parent", "child")
	requireIssueRuns(t, s, "native:card", "child")
}

// A record whose size or modification time differs from the remembered one is
// read again, an older time included.
func TestRunIndexReadsAChangedRunAgain(t *testing.T) {
	t.Parallel()
	s, _ := indexStore(t)
	putRun(t, s, "run", "", "")
	requireIssueRuns(t, s, "card-a")

	editRun(t, s, "run", func(r *Run) { r.Source = &RunSource{IssueID: "card-a"} })
	requireIssueRuns(t, s, "card-a", "run")

	raw, err := os.ReadFile(s.runJSONPath("run"))
	if err != nil {
		t.Fatal(err)
	}
	sameSize := bytes.Replace(raw, []byte("card-a"), []byte("card-b"), 1)
	if err := os.WriteFile(s.runJSONPath("run"), sameSize, filePerm); err != nil {
		t.Fatal(err)
	}
	older := time.Now().Add(-time.Hour)
	if err := os.Chtimes(s.runJSONPath("run"), older, older); err != nil {
		t.Fatal(err)
	}
	requireIssueRuns(t, s, "card-b", "run")
	requireIssueRuns(t, s, "card-a")
}

func TestRunIndexReadsNoUnchangedRecordAgain(t *testing.T) {
	t.Parallel()
	s, _ := indexStore(t)
	putRun(t, s, "parent", "", "")
	putRun(t, s, "child", "parent", "native:card")
	probe := probeReads(s)
	requireChildren(t, s, "parent", "child")
	requireChildren(t, s, "parent", "child")
	requireIssueRuns(t, s, "native:card", "child")
	for _, id := range []string{"parent", "child"} {
		if n := probe.count(id); n != 1 {
			t.Errorf("record %s read %d times over three questions, want once", id, n)
		}
	}
}

func TestRunIndexDropsADeletedRun(t *testing.T) {
	t.Parallel()
	s, warnings := indexStore(t)
	putRun(t, s, "parent", "", "")
	for _, id := range []string{"a", "b", "c", "d"} {
		putRun(t, s, id, "parent", "native:card")
	}
	requireChildren(t, s, "parent", "a", "b", "c", "d")

	if err := s.DeleteRun(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	requireChildren(t, s, "parent", "b", "c", "d")
	// A deletion begun and not finished: the marker beside the record.
	if err := os.WriteFile(filepath.Join(s.runDir("b"), deletionMarkerName), nil, filePerm); err != nil {
		t.Fatal(err)
	}
	requireChildren(t, s, "parent", "c", "d")
	if err := os.Remove(s.runJSONPath("c")); err != nil {
		t.Fatal(err)
	}
	requireChildren(t, s, "parent", "d")
	if err := os.RemoveAll(s.runDir("d")); err != nil {
		t.Fatal(err)
	}
	requireChildren(t, s, "parent")
	requireIssueRuns(t, s, "native:card")
	if strings.Contains(warnings.String(), "in the run index") {
		t.Errorf("deleted runs warned:\n%s", warnings)
	}
}

// An unreadable record is left out with a warning, fails no question and is
// read again by the next one.
func TestRunIndexLeavesOutAnUnreadableRecordAndReadsItAgain(t *testing.T) {
	t.Parallel()
	s, warnings := indexStore(t)
	putRun(t, s, "parent", "", "")
	putRun(t, s, "child-a", "parent", "")
	putRun(t, s, "child-b", "parent", "")
	requireChildren(t, s, "parent", "child-a", "child-b")
	path := s.runJSONPath("child-b")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	warned := func() int { return strings.Count(warnings.String(), "skip run child-b") }

	if err := os.WriteFile(path, []byte("{not json"), filePerm); err != nil {
		t.Fatal(err)
	}
	requireChildren(t, s, "parent", "child-a")
	requireChildren(t, s, "parent", "child-a")
	if n := warned(); n != 2 {
		t.Fatalf("an unparseable record warned %d times over two questions, want 2:\n%s", n, warnings)
	}
	if err := os.WriteFile(path, good, filePerm); err != nil {
		t.Fatal(err)
	}
	requireChildren(t, s, "parent", "child-a", "child-b")

	// An I/O failure: run.json is there and cannot be read.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, dirPerm); err != nil {
		t.Fatal(err)
	}
	requireChildren(t, s, "parent", "child-a")
	if n := warned(); n != 3 {
		t.Fatalf("an unreadable record warned %d times in all, want 3:\n%s", n, warnings)
	}
}

func TestRunIndexSeesTheWritesOfAnotherOpenedStore(t *testing.T) {
	t.Parallel()
	reader, _ := indexStore(t)
	writer, err := New(reader.Root())
	if err != nil {
		t.Fatal(err)
	}
	putRun(t, writer, "parent", "", "")
	requireChildren(t, reader, "parent")

	putRun(t, writer, "child", "parent", "native:card")
	requireChildren(t, reader, "parent", "child")
	requireIssueRuns(t, reader, "native:card", "child")

	editRun(t, writer, "child", func(r *Run) { r.Source = &RunSource{IssueID: "native:another-card"} })
	requireIssueRuns(t, reader, "native:card")
	requireIssueRuns(t, reader, "native:another-card", "child")

	if err := writer.DeleteRun(t.Context(), "child"); err != nil {
		t.Fatal(err)
	}
	requireChildren(t, reader, "parent")
}

func TestRunIndexConcurrentFirstQuestionsFillItOnce(t *testing.T) {
	t.Parallel()
	s, _ := indexStore(t)
	putRun(t, s, "parent", "", "")
	putRun(t, s, "child-a", "parent", "")
	putRun(t, s, "child-b", "parent", "")
	probe := holdFirstRead(s)

	answers := []<-chan childrenAnswer{askChildren(t.Context(), s)}
	<-probe.entered
	for range 3 {
		answers = append(answers, queueChildren(t.Context(), s))
	}
	close(probe.release)
	for _, answer := range answers {
		requireAnswer(t, "a concurrent first question", <-answer, "child-a", "child-b")
	}
	for _, id := range []string{"parent", "child-a", "child-b"} {
		if n := probe.count(id); n != 1 {
			t.Errorf("record %s read %d times by four first questions, want once", id, n)
		}
	}
}

// A question asked while a refresh runs is not answered by it, since that
// refresh may have listed the runs before a write the asker made. The questions
// that wait together share the next one.
func TestRunIndexQuestionAskedDuringARefreshSeesEarlierWrites(t *testing.T) {
	t.Parallel()
	s, _ := indexStore(t)
	putRun(t, s, "parent", "", "")
	putRun(t, s, "child-a", "parent", "")
	// An unreadable record is read once by every refresh: it counts them.
	putRun(t, s, "broken", "parent", "")
	if err := os.WriteFile(s.runJSONPath("broken"), []byte("{not json"), filePerm); err != nil {
		t.Fatal(err)
	}
	probe := holdFirstRead(s)

	first := askChildren(t.Context(), s)
	<-probe.entered
	putRun(t, s, "child-b", "parent", "")
	var waiting []<-chan childrenAnswer
	for range 3 {
		waiting = append(waiting, queueChildren(t.Context(), s))
	}
	close(probe.release)
	if got := <-first; got.err != nil {
		t.Fatalf("the first question: %v", got.err)
	}
	for _, answer := range waiting {
		requireAnswer(t, "a question asked after child-b was written", <-answer, "child-a", "child-b")
	}
	if n := probe.count("broken"); n != 2 {
		t.Errorf("%d refreshes for one question and three that waited together, want 2", n)
	}
}

func TestRunIndexCancellingOneQuestionLeavesTheOthersTheirAnswer(t *testing.T) {
	t.Parallel()
	fixture := func(t *testing.T) (*FilesystemRunStore, *bytes.Buffer, *readProbe) {
		s, warnings := indexStore(t)
		putRun(t, s, "parent", "", "")
		putRun(t, s, "child-a", "parent", "")
		putRun(t, s, "child-b", "parent", "")
		return s, warnings, holdFirstRead(s)
	}
	requireCancelled := func(t *testing.T, got childrenAnswer) {
		t.Helper()
		if !errors.Is(got.err, context.Canceled) || got.ids != nil {
			t.Fatalf("the cancelled question = %v, %v; want context.Canceled", got.ids, got.err)
		}
	}
	t.Run("one that waits", func(t *testing.T) {
		t.Parallel()
		s, _, probe := fixture(t)
		filling := askChildren(t.Context(), s)
		<-probe.entered
		ctx, cancel := context.WithCancel(t.Context())
		waiting := queueChildren(ctx, s)
		cancel()
		// Answered while the first read is still held.
		requireCancelled(t, <-waiting)
		close(probe.release)
		requireAnswer(t, "the question that fills the index", <-filling, "child-a", "child-b")
	})
	t.Run("the one that fills", func(t *testing.T) {
		t.Parallel()
		s, warnings, probe := fixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		filling := askChildren(ctx, s)
		<-probe.entered
		waiting := queueChildren(t.Context(), s)
		cancel()
		close(probe.release)
		requireCancelled(t, <-filling)
		requireAnswer(t, "the question that waited", <-waiting, "child-a", "child-b")
		if strings.Contains(warnings.String(), "in the run index") {
			t.Errorf("a cancelled read warned:\n%s", warnings)
		}
	})
}

// A runs directory that cannot be listed is an error, not an empty answer, and
// the next question tries again.
func TestRunIndexUnlistableRunsDirectoryIsAnError(t *testing.T) {
	t.Parallel()
	s, _ := indexStore(t)
	putRun(t, s, "parent", "", "")
	putRun(t, s, "child", "parent", "native:card")
	runs := filepath.Join(s.Root(), "runs")
	moved := filepath.Join(s.Root(), "runs-moved")
	for range 2 { // before the index is filled, then after
		if err := os.Rename(runs, moved); err != nil {
			t.Fatal(err)
		}
		if ids, err := s.ListChildRuns(t.Context(), "parent"); !errors.Is(err, os.ErrNotExist) || ids != nil {
			t.Fatalf("ListChildRuns without a runs directory = %v, %v; want the listing's error", ids, err)
		}
		if ids, err := s.ListRunsBySourceIssue(t.Context(), "native:card"); !errors.Is(err, os.ErrNotExist) || ids != nil {
			t.Fatalf("ListRunsBySourceIssue without a runs directory = %v, %v; want the listing's error", ids, err)
		}
		if err := os.Rename(moved, runs); err != nil {
			t.Fatal(err)
		}
		requireChildren(t, s, "parent", "child")
		requireIssueRuns(t, s, "native:card", "child")
	}
}
