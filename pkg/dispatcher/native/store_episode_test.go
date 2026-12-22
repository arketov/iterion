package native

import (
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCommentEpisodeIsOmittedFromJSONWhenEmpty(t *testing.T) {
	plain, err := json.Marshal(Comment{ID: "c1", Body: "hi", CreatedAt: time.Now()})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(plain), "episode") {
		t.Errorf("a comment without a key marshals as %s; want no episode field", plain)
	}
	keyed, err := json.Marshal(Comment{ID: "c2", Body: "hi", CreatedAt: time.Now(), Episode: "run:r:end:1"})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !strings.Contains(string(keyed), `"episode":"run:r:end:1"`) {
		t.Errorf("a keyed comment marshals as %s; want the episode field", keyed)
	}
}

func TestAddEpisodeCommentWritesTheKeyToTheCardFileAndNothingOnARepeat(t *testing.T) {
	s := newLockedStore(t, t.TempDir())
	card, err := s.Create(Issue{Title: "episode"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if added, err := s.AddEpisodeComment(card.ID, "iterion", "Run [r](/runs/r) finished.", "run:r:end:1"); err != nil || !added {
		t.Fatalf("AddEpisodeComment = (%v, %v); want (true, nil)", added, err)
	}
	onDisk, err := s.readIssueFromDisk(card.ID)
	if err != nil {
		t.Fatalf("readIssueFromDisk: %v", err)
	}
	if len(onDisk.Comments) != 1 || onDisk.Comments[0].Episode != "run:r:end:1" {
		t.Fatalf("card file comments = %+v; want one carrying the key", onDisk.Comments)
	}
	eventsBefore := len(readEvents(t, s))

	if added, err := s.AddEpisodeComment(card.ID, "iterion", "again", "run:r:end:1"); err != nil || added {
		t.Fatalf("repeat AddEpisodeComment = (%v, %v); want (false, nil)", added, err)
	}
	if n := len(readEvents(t, s)); n != eventsBefore {
		t.Errorf("journal grew %d → %d on a repeat; want no event", eventsBefore, n)
	}
	if onDisk, _ = s.readIssueFromDisk(card.ID); len(onDisk.Comments) != 1 {
		t.Errorf("card file holds %d comments after a repeat; want 1", len(onDisk.Comments))
	}
}

// Two stores — two processes' worth of memory — write one episode at once:
// the second reads the key from DISK under the lock, so one comment lands.
func TestTwoStoresWritingOneEpisodeLeaveOneComment(t *testing.T) {
	root := t.TempDir()
	a := newLockedStore(t, root)
	b := newLockedStore(t, root)
	card, err := a.Create(Issue{Title: "shared episode"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	var wg sync.WaitGroup
	var winners atomic.Int32
	for _, s := range []*Store{a, b, a, b, a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			added, err := s.AddEpisodeComment(card.ID, "iterion", "Run [r](/runs/r) finished.", "run:r:end:1")
			if err != nil {
				t.Errorf("AddEpisodeComment: %v", err)
				return
			}
			if added {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()
	for label, s := range map[string]*Store{"a": a, "b": b, "fresh": newLockedStore(t, root)} {
		got, err := s.readIssueFromDisk(card.ID)
		if err != nil {
			t.Fatalf("read %s: %v", label, err)
		}
		if len(got.Comments) != 1 {
			t.Fatalf("%s: the card on disk holds %d comments; want exactly 1", label, len(got.Comments))
		}
	}
	if winners.Load() != 1 {
		t.Errorf("%d writers reported added; want 1", winners.Load())
	}
	var commentEvents int
	for _, e := range readEvents(t, a) {
		if e.Type == EvtIssueComment {
			commentEvents++
		}
	}
	if commentEvents != 1 {
		t.Errorf("issue_comment_added events = %d; want 1", commentEvents)
	}
}

// An operator's comment racing the auto-comment: both are kept.
func TestAnEpisodeCommentAndAnOperatorCommentBothSurviveARace(t *testing.T) {
	root := t.TempDir()
	a := newLockedStore(t, root)
	b := newLockedStore(t, root)
	card, err := a.Create(Issue{Title: "mixed"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := a.AddEpisodeComment(card.ID, "iterion", "auto", "run:r:end:1"); err != nil {
			t.Errorf("AddEpisodeComment: %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		if _, _, err := b.AddComment(card.ID, "operator", "by hand"); err != nil {
			t.Errorf("AddComment: %v", err)
		}
	}()
	wg.Wait()
	got, err := a.readIssueFromDisk(card.ID)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got.Comments) != 2 {
		t.Fatalf("card holds %d comments; want both the auto-comment and the operator's", len(got.Comments))
	}
}

func TestSetRunOutcomeDoesNotMoveTheResultBackwardsByLastRunAt(t *testing.T) {
	s := newLockedStore(t, t.TempDir())
	card, err := s.Create(Issue{Title: "outcome"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := s.SetLastRun(card.ID, "run-1", ""); err != nil {
		t.Fatalf("SetLastRun: %v", err)
	}
	at := time.Now().UTC().Add(-time.Minute)
	if err := s.SetRunOutcome(card.ID, "run-1", "failed", "boom", "CODE", at); err != nil {
		t.Fatalf("SetRunOutcome: %v", err)
	}
	if err := s.SetRunOutcome(card.ID, "run-1", "finished", "", "", at.Add(-time.Second)); err != nil {
		t.Fatalf("SetRunOutcome(older): %v", err)
	}
	got, _ := s.Get(card.ID)
	if got.LastRunStatus != "failed" || got.LastRunError != "boom" || got.LastRunErrorCode != "CODE" {
		t.Errorf("an older outcome moved the card to (%q, %q, %q); want it untouched", got.LastRunStatus, got.LastRunError, got.LastRunErrorCode)
	}
	if err := s.SetRunOutcome(card.ID, "run-1", "finished", "", "", at.Add(time.Second)); err != nil {
		t.Fatalf("SetRunOutcome(newer): %v", err)
	}
	got, _ = s.Get(card.ID)
	if got.LastRunStatus != "finished" || got.LastRunError != "" || got.LastRunErrorCode != "" {
		t.Errorf("a newer success left the card at (%q, %q, %q); want finished with the error fields cleared", got.LastRunStatus, got.LastRunError, got.LastRunErrorCode)
	}
}

func TestSetRunOutcomeWritesNothingForAnotherRunsPointer(t *testing.T) {
	s := newLockedStore(t, t.TempDir())
	card, err := s.Create(Issue{Title: "pointer"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := s.SetLastRun(card.ID, "run-2", ""); err != nil {
		t.Fatalf("SetLastRun: %v", err)
	}
	before := len(readEvents(t, s))
	if err := s.SetRunOutcome(card.ID, "run-1", "failed", "late", "LATE", time.Now().UTC()); err != nil {
		t.Fatalf("SetRunOutcome: %v", err)
	}
	if got, _ := s.Get(card.ID); got.LastRunStatus != "" {
		t.Errorf("LastRunStatus = %q; want empty — run-1 is not the run the card reports", got.LastRunStatus)
	}
	if n := len(readEvents(t, s)); n != before {
		t.Errorf("journal grew %d → %d; want no event", before, n)
	}
}
