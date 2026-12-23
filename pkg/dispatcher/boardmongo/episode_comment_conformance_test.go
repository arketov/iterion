package boardmongo_test

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
)

func countIssueEvents(t *testing.T, s native.BoardStore, id string, typ native.EventType) int {
	t.Helper()
	events, err := s.ListIssueEvents(id)
	if err != nil {
		t.Fatalf("ListIssueEvents: %v", err)
	}
	n := 0
	for _, e := range events {
		if e.Type == typ {
			n++
		}
	}
	return n
}

// runEpisodeCommentSuite pins BoardStore.AddEpisodeComment — "append if the
// episode key is absent" — on BOTH twins (the file store under its
// cross-process lock, the Mongo store as one conditional update).
//
// Properties: (1) a new key appends one comment with a fresh uuid, the key,
// the author, a created_at from the writer's clock, bumps the issue's
// updated_at and writes one issue_comment_added event; (2) the same key again
// is a success that changes nothing — no comment, no event, updated_at
// untouched; (3) a different key appends; (4) a plain comment carries no key
// and does not block a keyed one; (5) concurrent writers of one key leave one
// comment and exactly one of them reports added; (6) an unknown issue is
// tracker.ErrNotFound; (7) an empty body or key is refused; (8) a body that
// starts with "$" is stored as text.
//
// Mutation: drop the `issue.comments.episode: {$ne: key}` condition from the
// Mongo filter, or the key scan from the file store → row (2) reddens.
func runEpisodeCommentSuite(t *testing.T, store native.BoardStore) {
	t.Helper()
	iss, err := store.Create(native.Issue{Title: "episode card", State: native.StateReady})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	const key = "run:r1:end:1"
	before := time.Now().UTC().Add(-time.Second)

	// (1)
	added, err := store.AddEpisodeComment(iss.ID, "iterion", "Run [r1](/runs/r1) finished.", key)
	if err != nil || !added {
		t.Fatalf("AddEpisodeComment(new key) = (%v, %v); want (true, nil)", added, err)
	}
	got := mustGetIssue(t, store, iss.ID)
	if len(got.Comments) != 1 {
		t.Fatalf("comments = %d; want 1", len(got.Comments))
	}
	c := got.Comments[0]
	if c.Episode != key || c.Author != "iterion" || c.Body != "Run [r1](/runs/r1) finished." || c.ID == "" {
		t.Errorf("comment = %+v; want key %q, author iterion, the body, a uuid", c, key)
	}
	if c.CreatedAt.Before(before) || c.CreatedAt.After(time.Now().UTC().Add(time.Second)) {
		t.Errorf("created_at = %v; want the writer's clock at write time", c.CreatedAt)
	}
	if got.UpdatedAt.Before(c.CreatedAt.Truncate(time.Millisecond)) {
		t.Errorf("issue updated_at = %v; want bumped to the comment's %v", got.UpdatedAt, c.CreatedAt)
	}
	if n := countIssueEvents(t, store, iss.ID, native.EvtIssueComment); n != 1 {
		t.Fatalf("issue_comment_added events = %d; want 1", n)
	}
	events, _ := store.ListIssueEvents(iss.ID)
	for _, e := range events {
		if e.Type == native.EvtIssueComment {
			if e.Payload["comment_id"] != c.ID || e.Payload["author"] != "iterion" {
				t.Errorf("event payload = %v; want comment_id %s and author iterion", e.Payload, c.ID)
			}
		}
	}

	// (2) The same key again: success, nothing changes.
	updatedAt := got.UpdatedAt
	added, err = store.AddEpisodeComment(iss.ID, "iterion", "a second text for the same episode", key)
	if err != nil || added {
		t.Fatalf("AddEpisodeComment(known key) = (%v, %v); want (false, nil)", added, err)
	}
	got = mustGetIssue(t, store, iss.ID)
	if len(got.Comments) != 1 || got.Comments[0].Body != "Run [r1](/runs/r1) finished." {
		t.Errorf("comments = %+v after a repeat; want the single original", got.Comments)
	}
	if !got.UpdatedAt.Equal(updatedAt) {
		t.Errorf("updated_at moved %v → %v on a repeat; want untouched", updatedAt, got.UpdatedAt)
	}
	if n := countIssueEvents(t, store, iss.ID, native.EvtIssueComment); n != 1 {
		t.Errorf("issue_comment_added events = %d after a repeat; want still 1", n)
	}

	// (3) Another episode of the same run appends.
	if added, err = store.AddEpisodeComment(iss.ID, "iterion", "second", "run:r1:end:2"); err != nil || !added {
		t.Fatalf("AddEpisodeComment(second key) = (%v, %v); want (true, nil)", added, err)
	}

	// (4) A plain comment has no key and does not collide with one.
	_, plain, err := store.AddComment(iss.ID, "operator", "hello")
	if err != nil || plain.Episode != "" {
		t.Fatalf("AddComment = (%+v, %v); want a comment with no episode key", plain, err)
	}
	if added, err = store.AddEpisodeComment(iss.ID, "iterion", "third", "run:r1:pause:1"); err != nil || !added {
		t.Fatalf("AddEpisodeComment after a plain comment = (%v, %v); want (true, nil)", added, err)
	}
	if n := len(mustGetIssue(t, store, iss.ID).Comments); n != 4 {
		t.Errorf("comments = %d; want 4", n)
	}

	// (5) Concurrent writers of one key: one comment, one winner.
	race, err := store.Create(native.Issue{Title: "race card", State: native.StateReady})
	if err != nil {
		t.Fatalf("Create(race): %v", err)
	}
	var wg sync.WaitGroup
	var winners atomic.Int32
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := store.AddEpisodeComment(race.ID, "iterion", "raced", "run:race:end:1")
			if err != nil {
				errs <- err
				return
			}
			if ok {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent AddEpisodeComment: %v", err)
	}
	if n := len(mustGetIssue(t, store, race.ID).Comments); n != 1 {
		t.Errorf("comments = %d after 8 concurrent writers of one key; want 1", n)
	}
	if winners.Load() != 1 {
		t.Errorf("%d writers reported added; want exactly 1", winners.Load())
	}
	if n := countIssueEvents(t, store, race.ID, native.EvtIssueComment); n != 1 {
		t.Errorf("issue_comment_added events = %d after the race; want 1", n)
	}

	// (6)
	if _, err := store.AddEpisodeComment("native:00000000-0000-4000-8000-000000000000", "iterion", "x", "k"); !errors.Is(err, tracker.ErrNotFound) {
		t.Errorf("unknown issue: err = %v; want tracker.ErrNotFound", err)
	}

	// (7)
	if _, err := store.AddEpisodeComment(iss.ID, "iterion", "  ", "run:r1:end:9"); err == nil {
		t.Error("empty body accepted; want an error")
	}
	if _, err := store.AddEpisodeComment(iss.ID, "iterion", "x", ""); err == nil {
		t.Error("empty key accepted; want an error")
	}

	// (8) A "$"-prefixed body is text, not an aggregation field path.
	if added, err = store.AddEpisodeComment(iss.ID, "iterion", "$issue.labels", "run:r1:end:3"); err != nil || !added {
		t.Fatalf("AddEpisodeComment($ body) = (%v, %v)", added, err)
	}
	last := mustGetIssue(t, store, iss.ID).Comments
	if last[len(last)-1].Body != "$issue.labels" {
		t.Errorf("body = %q; want it stored as text", last[len(last)-1].Body)
	}
}

// runRunOutcomeOrderSuite pins the two rules SetRunOutcome gained on BOTH
// twins: an outcome whose updated_at is OLDER than the recorded last_run_at is
// not applied (a late write never moves the result backwards), and a repeat of
// the recorded outcome writes nothing — no event. The existing
// runRunOutcomeSuite keeps the rest (last_run_id match, success clears the
// error fields, re-dispatch clears the tuple).
//
// Mutation: drop the `at.Before(*iss.LastRunAt)` guard from either store →
// the older "finished" below overwrites the newer "failed" → red.
func runRunOutcomeOrderSuite(t *testing.T, store native.BoardStore) {
	t.Helper()
	at := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
	iss, err := store.Create(native.Issue{Title: "outcome order card", State: native.StateReady})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SetLastRun(iss.ID, "run-1", ""); err != nil {
		t.Fatalf("SetLastRun: %v", err)
	}
	updates := func() int { return countIssueEvents(t, store, iss.ID, native.EvtIssueUpdated) }

	if err := store.SetRunOutcome(iss.ID, "run-1", "failed", "boom", "CODE", at); err != nil {
		t.Fatalf("SetRunOutcome(failed): %v", err)
	}
	base := updates()

	// An older outcome, a different tuple: not applied, no event.
	if err := store.SetRunOutcome(iss.ID, "run-1", "finished", "", "", at.Add(-time.Minute)); err != nil {
		t.Fatalf("SetRunOutcome(older): %v", err)
	}
	got := mustGetIssue(t, store, iss.ID)
	if got.LastRunStatus != "failed" || got.LastRunError != "boom" || got.LastRunAt == nil || !got.LastRunAt.Equal(at) {
		t.Errorf("after an older outcome the card reads (%q, %q, %v); want it untouched (failed, boom, %v)",
			got.LastRunStatus, got.LastRunError, got.LastRunAt, at)
	}
	if updates() != base {
		t.Errorf("issue_updated events %d → %d for an older outcome; want none", base, updates())
	}

	// A different run than the card's pointer: nothing written, no event.
	if err := store.SetRunOutcome(iss.ID, "other-run", "cancelled", "late", "LATE", at.Add(time.Hour)); err != nil {
		t.Fatalf("SetRunOutcome(other run): %v", err)
	}
	if got = mustGetIssue(t, store, iss.ID); got.LastRunStatus != "failed" || updates() != base {
		t.Errorf("another run's outcome changed the card: status %q, events %d → %d", got.LastRunStatus, base, updates())
	}

	// A newer outcome applies and, being a success, clears the error fields.
	newer := at.Add(time.Minute)
	if err := store.SetRunOutcome(iss.ID, "run-1", "finished", "", "", newer); err != nil {
		t.Fatalf("SetRunOutcome(newer): %v", err)
	}
	got = mustGetIssue(t, store, iss.ID)
	if got.LastRunStatus != "finished" || got.LastRunError != "" || got.LastRunErrorCode != "" || got.LastRunAt == nil || !got.LastRunAt.Equal(newer) {
		t.Errorf("after a newer success the card reads (%q, %q, %q, %v); want finished, no error, at %v",
			got.LastRunStatus, got.LastRunError, got.LastRunErrorCode, got.LastRunAt, newer)
	}
	if updates() != base+1 {
		t.Errorf("issue_updated events = %d; want %d (one for the newer outcome)", updates(), base+1)
	}

	// The same outcome again — even with a later instant — writes nothing.
	if err := store.SetRunOutcome(iss.ID, "run-1", "finished", "", "", newer.Add(time.Second)); err != nil {
		t.Fatalf("SetRunOutcome(repeat): %v", err)
	}
	if updates() != base+1 {
		t.Errorf("issue_updated events = %d after a repeat; want still %d", updates(), base+1)
	}
}
