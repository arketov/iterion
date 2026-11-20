package server

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/eventbus"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/trigger"
	"github.com/arketov/iterion/pkg/usernotify"
)

// The board card's half of the run-outcome spine: the shared episode step
// (pkg/dispatcher/episode) behind the event fast path, the 60 s sweep and two
// replicas. The step's own table (keys, texts, no-ops) is pinned in its
// package; what is pinned here is the receiver's wiring.

const episodeTenant = "tenant-A"

// countingCloudBoard counts the reads and writes the receiver makes of a
// team's task store.
type countingCloudBoard struct {
	native.BoardStore
	gets, comments atomic.Int32
}

func (b *countingCloudBoard) Get(id string) (*native.Issue, error) {
	b.gets.Add(1)
	return b.BoardStore.Get(id)
}

func (b *countingCloudBoard) AddEpisodeComment(id, author, body, ep string) (bool, error) {
	b.comments.Add(1)
	return b.BoardStore.AddEpisodeComment(id, author, body, ep)
}

type episodeFixture struct {
	*spineFixture
	board *native.Store
	cb    *countingCloudBoard
	card  *native.Issue
	logs  *lockedBuffer
	asked []string // tenants CloudBoardFor was asked for
	mu    sync.Mutex
}

func newEpisodeFixture(t *testing.T) *episodeFixture {
	t.Helper()
	board, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = board.Close() })
	card, err := board.Create(native.Issue{Title: "episode card", State: native.StateReady})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	f := &episodeFixture{
		spineFixture: newSpineFixture(t),
		board:        board,
		cb:           &countingCloudBoard{BoardStore: board},
		card:         card,
		logs:         &lockedBuffer{},
	}
	f.srv.logger = iterlog.New(iterlog.LevelWarn, f.logs)
	f.srv.cfg.CloudBoardFor = func(tenant string) native.BoardStore {
		f.mu.Lock()
		f.asked = append(f.asked, tenant)
		f.mu.Unlock()
		if tenant != episodeTenant {
			return nil
		}
		return f.cb
	}
	if err := board.SetLastRun(card.ID, "run-ep", ""); err != nil {
		t.Fatalf("SetLastRun: %v", err)
	}
	return f
}

// put writes (or rewrites) run `runID` as the run store holds it.
func (f *episodeFixture) put(t *testing.T, runID, tenant string, status store.RunStatus, updated time.Time, mutate func(*store.Run)) usernotify.RunRef {
	t.Helper()
	rs := f.srv.runs.RunStore()
	rctx := store.WithTenant(context.Background(), tenant)
	r, err := rs.LoadRun(rctx, runID)
	if errors.Is(err, store.ErrRunNotFound) {
		if _, err = rs.CreateRun(rctx, runID, "fixer", nil); err == nil {
			r, err = rs.LoadRun(rctx, runID)
		}
	}
	if err != nil {
		t.Fatalf("load run %s: %v", runID, err)
	}
	r.TenantID = tenant
	r.Status = status
	r.UpdatedAt = updated
	r.Error, r.FailureCode, r.OutcomeSeq, r.Attempts, r.ForkedFrom = "", "", 0, nil, ""
	r.Source = &store.RunSource{Kind: store.RunSourceKindDispatcher, IssueID: f.card.ID}
	if mutate != nil {
		mutate(r)
	}
	if err := rs.SaveRun(rctx, r); err != nil {
		t.Fatalf("save run %s: %v", runID, err)
	}
	return usernotify.RunRef{ID: runID, Status: string(status), UpdatedAt: updated}
}

func attemptsN(n int) []store.RunAttempt {
	out := make([]store.RunAttempt, n)
	for i := range out {
		out[i] = store.RunAttempt{ID: string(rune('a' + i))}
	}
	return out
}

func (f *episodeFixture) event(t *testing.T, kind, runID string) {
	t.Helper()
	if err := f.srv.handleRunOutcomeEvent(context.Background(), trigger.Event{
		Source:  trigger.SourceRun,
		Kind:    kind,
		Subject: trigger.Subject{Type: "run", ID: runID},
	}); err != nil {
		t.Fatalf("handle %s: %v", kind, err)
	}
}

func (f *episodeFixture) comments(t *testing.T) []native.Comment {
	t.Helper()
	got, err := f.board.Get(f.card.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return got.Comments
}

func (f *episodeFixture) sweep(refs ...usernotify.RunRef) {
	f.listed = refs
	f.srv.runOutcomeSweepPass(context.Background(), time.Now().UTC())
}

var epOld = func() time.Time { return time.Now().UTC().Add(-10 * time.Minute) }

func TestBoardReceiverEndingEventWritesTheResultAndOneCommentAndASweepAddsNone(t *testing.T) {
	f := newEpisodeFixture(t)
	ref := f.put(t, "run-ep", episodeTenant, store.RunStatusFailed, epOld(), func(r *store.Run) {
		r.OutcomeSeq = 1
		r.FailureCode = "GAVE_UP"
		r.Error = "fixer gave up"
	})

	f.event(t, trigger.KindRunFailed, "run-ep")
	f.event(t, trigger.KindRunFailed, "run-ep") // redelivery
	f.sweep(ref)                                // and the sweep offers it too
	f.sweep(ref)

	cs := f.comments(t)
	if len(cs) != 1 {
		t.Fatalf("comments = %d; want exactly 1 after a redelivery and two sweeps", len(cs))
	}
	if cs[0].Author != "iterion" || cs[0].Episode != "run:run-ep:end:1" ||
		cs[0].Body != "Run [run-ep](/runs/run-ep) failed: GAVE_UP — fixer gave up" {
		t.Errorf("comment = %+v", cs[0])
	}
	got, _ := f.board.Get(f.card.ID)
	if got.LastRunStatus != "failed" || got.LastRunError != "fixer gave up" || got.LastRunErrorCode != "GAVE_UP" {
		t.Errorf("result = (%q, %q, %q); want the failure on the card", got.LastRunStatus, got.LastRunError, got.LastRunErrorCode)
	}
}

func TestBoardReceiverALateWriteToTheRunAfterTheEndingGivesNoSecondComment(t *testing.T) {
	f := newEpisodeFixture(t)
	f.put(t, "run-ep", episodeTenant, store.RunStatusFinished, epOld(), func(r *store.Run) { r.OutcomeSeq = 1 })
	f.event(t, trigger.KindRunFinished, "run-ep")
	// The bank's branch push moves updated_at minutes later; the sweep offers the run again.
	moved := f.put(t, "run-ep", episodeTenant, store.RunStatusFinished, epOld().Add(3*time.Minute), func(r *store.Run) { r.OutcomeSeq = 1 })
	f.sweep(moved)
	if n := len(f.comments(t)); n != 1 {
		t.Fatalf("comments = %d after updated_at moved; want 1", n)
	}
}

func TestBoardReceiverPauseEventWritesOneCommentAndNoResult(t *testing.T) {
	f := newEpisodeFixture(t)
	f.put(t, "run-ep", episodeTenant, store.RunStatusPausedWaitingHuman, epOld(), func(r *store.Run) { r.Attempts = attemptsN(1) })
	f.event(t, trigger.KindRunPaused, "run-ep")
	f.event(t, trigger.KindRunPaused, "run-ep")

	cs := f.comments(t)
	if len(cs) != 1 || cs[0].Body != "Run [run-ep](/runs/run-ep) is waiting for input." || cs[0].Episode != "run:run-ep:pause:1" {
		t.Fatalf("comments = %+v; want one template-5 comment under pause:1", cs)
	}
	if got, _ := f.board.Get(f.card.ID); got.LastRunStatus != "" {
		t.Errorf("a pause wrote the result %q", got.LastRunStatus)
	}

	// The operator pause is the other pause episode (template 6).
	f.put(t, "run-ep", episodeTenant, store.RunStatusPausedOperator, epOld().Add(time.Minute), func(r *store.Run) { r.Attempts = attemptsN(2) })
	f.event(t, trigger.KindRunPaused, "run-ep")
	cs = f.comments(t)
	if len(cs) != 2 || cs[1].Body != "Run [run-ep](/runs/run-ep) was paused by an operator." {
		t.Fatalf("comments = %+v; want the operator-pause comment second", cs)
	}
}

func TestBoardReceiverPauseEventForARunThatIsRunningByNowWritesNothing(t *testing.T) {
	f := newEpisodeFixture(t)
	f.put(t, "run-ep", episodeTenant, store.RunStatusRunning, epOld(), func(r *store.Run) { r.Attempts = attemptsN(2) })
	f.event(t, trigger.KindRunPaused, "run-ep")
	if n := len(f.comments(t)); n != 0 {
		t.Fatalf("comments = %d; want none", n)
	}
	if f.cb.comments.Load() != 0 {
		t.Errorf("the store was written for a running run")
	}
}

func TestBoardReceiverPauseAnswerPauseOnTheSameNodeGivesTwoComments(t *testing.T) {
	f := newEpisodeFixture(t)
	f.put(t, "run-ep", episodeTenant, store.RunStatusPausedWaitingHuman, epOld(), func(r *store.Run) { r.Attempts = attemptsN(1) })
	f.event(t, trigger.KindRunPaused, "run-ep")
	f.put(t, "run-ep", episodeTenant, store.RunStatusRunning, epOld().Add(time.Minute), func(r *store.Run) { r.Attempts = attemptsN(2) })
	f.event(t, trigger.KindRunPaused, "run-ep")
	f.put(t, "run-ep", episodeTenant, store.RunStatusPausedWaitingHuman, epOld().Add(2*time.Minute), func(r *store.Run) { r.Attempts = attemptsN(2) })
	f.event(t, trigger.KindRunPaused, "run-ep")
	f.event(t, trigger.KindRunPaused, "run-ep")

	cs := f.comments(t)
	if len(cs) != 2 {
		t.Fatalf("comments = %d; want 2 — one per pause", len(cs))
	}
	for _, c := range cs {
		if c.Body != "Run [run-ep](/runs/run-ep) is waiting for input." {
			t.Errorf("comment = %q; want template 5", c.Body)
		}
	}
}

func TestBoardReceiverFailedResumableThenContinuationThenFailedResumableGivesTwoComments(t *testing.T) {
	f := newEpisodeFixture(t)
	f.put(t, "run-ep", episodeTenant, store.RunStatusFailedResumable, epOld(), func(r *store.Run) {
		r.OutcomeSeq, r.Error, r.Attempts = 1, "first", attemptsN(1)
	})
	f.event(t, trigger.KindRunFailed, "run-ep")
	f.put(t, "run-ep", episodeTenant, store.RunStatusRunning, epOld().Add(time.Minute), func(r *store.Run) {
		r.OutcomeSeq, r.Attempts = 1, attemptsN(2)
	})
	f.event(t, trigger.KindRunFailed, "run-ep")
	f.put(t, "run-ep", episodeTenant, store.RunStatusFailedResumable, epOld().Add(2*time.Minute), func(r *store.Run) {
		r.OutcomeSeq, r.Error, r.Attempts = 2, "second", attemptsN(2)
	})
	f.event(t, trigger.KindRunFailed, "run-ep")
	f.event(t, trigger.KindRunFailed, "run-ep")

	cs := f.comments(t)
	if len(cs) != 2 || !strings.HasSuffix(cs[0].Body, "failed (resumable): first") || !strings.HasSuffix(cs[1].Body, "failed (resumable): second") {
		t.Fatalf("comments = %+v; want two, one per ending", cs)
	}
}

// The fast path lost the run.paused event: the sweep writes the comment while
// the run still waits for a human — however old the pause, but not a pause
// the event path may still be handling.
func TestBoardReceiverSweepWritesALostPauseForPausedWaitingHuman(t *testing.T) {
	f := newEpisodeFixture(t)
	ancient := time.Now().UTC().Add(-72 * time.Hour)
	ref := f.put(t, "run-ep", episodeTenant, store.RunStatusPausedWaitingHuman, ancient, func(r *store.Run) { r.Attempts = attemptsN(1) })
	f.sweep(ref)
	cs := f.comments(t)
	if len(cs) != 1 || cs[0].Episode != "run:run-ep:pause:1" {
		t.Fatalf("comments = %+v; want the lost pause written by the sweep, 72 hours on", cs)
	}
}

func TestBoardReceiverSweepLeavesAFreshPauseToTheEventPath(t *testing.T) {
	f := newEpisodeFixture(t)
	ref := f.put(t, "run-ep", episodeTenant, store.RunStatusPausedWaitingHuman, time.Now().UTC().Add(-30*time.Second),
		func(r *store.Run) { r.Attempts = attemptsN(1) })
	f.sweep(ref)
	if n := len(f.comments(t)); n != 0 {
		t.Fatalf("comments = %d; a pause touched under 2 minutes ago belongs to the event path", n)
	}
	// And a fresh pause is not remembered as settled: a later sweep writes it.
	f.srv.runOutcomeSweepPass(context.Background(), time.Now().UTC().Add(5*time.Minute))
	if n := len(f.comments(t)); n != 1 {
		t.Fatalf("comments = %d after the grace passed; want 1", n)
	}
}

// paused_operator is written only by the event: the sweep's listing never
// offers it (В-30), and a row that says so is not acted on.
func TestBoardReceiverSweepNeverWritesPausedOperator(t *testing.T) {
	f := newEpisodeFixture(t)
	ref := f.put(t, "run-ep", episodeTenant, store.RunStatusPausedOperator, epOld(), func(r *store.Run) { r.Attempts = attemptsN(1) })
	f.sweep(ref)
	if n := len(f.comments(t)); n != 0 {
		t.Fatalf("comments = %d; want none — the sweep does not write paused_operator", n)
	}
	if f.cb.gets.Load() != 0 {
		t.Errorf("the sweep read the task for a paused_operator row")
	}
	// The event, on the other hand, writes it.
	f.event(t, trigger.KindRunPaused, "run-ep")
	if n := len(f.comments(t)); n != 1 {
		t.Fatalf("comments = %d after the event; want 1", n)
	}
}

func TestBoardReceiverRemembersConfirmedPausesAndSkipsTheirReread(t *testing.T) {
	f := newEpisodeFixture(t)
	ref := f.put(t, "run-ep", episodeTenant, store.RunStatusPausedWaitingHuman, epOld(), func(r *store.Run) { r.Attempts = attemptsN(1) })

	f.sweep(ref)
	if len(f.comments(t)) != 1 {
		t.Fatalf("the first pass should have written the comment")
	}
	reads := f.cb.gets.Load()
	if reads == 0 {
		t.Fatalf("the first pass read nothing")
	}
	f.sweep(ref)
	f.sweep(ref)
	if f.cb.gets.Load() != reads {
		t.Errorf("task reads %d → %d on later passes; want the remembered pause skipped without reading run or task", reads, f.cb.gets.Load())
	}

	// A pause of a different episode (new updated_at) is read again.
	again := f.put(t, "run-ep", episodeTenant, store.RunStatusPausedWaitingHuman, epOld().Add(time.Minute), func(r *store.Run) { r.Attempts = attemptsN(2) })
	f.sweep(again)
	if f.cb.gets.Load() == reads {
		t.Errorf("a pause with a new updated_at was skipped")
	}
	if n := len(f.comments(t)); n != 2 {
		t.Errorf("comments = %d; want the second pause written", n)
	}

	// A pass whose listing no longer holds the pause forgets it: the memory
	// follows the waiting runs, not every pause ever seen.
	f.sweep()
	if got := len(f.srv.spinePauses.m); got != 0 {
		t.Errorf("the memory holds %d pauses after a pass that listed none; want 0", got)
	}

	// A replica restarted: its memory is empty, the pause is checked once.
	fresh := newSpineFixtureOver(t, f)
	before := f.cb.gets.Load()
	fresh.listed = []usernotify.RunRef{again}
	fresh.srv.runOutcomeSweepPass(context.Background(), time.Now().UTC())
	if f.cb.gets.Load() == before {
		t.Errorf("a restarted replica did not re-check the pause")
	}
	if n := len(f.comments(t)); n != 2 {
		t.Errorf("comments = %d after the restart; want still 2", n)
	}
}

// newSpineFixtureOver builds a second server — a second replica — that shares
// the run store and the task store of f.
func newSpineFixtureOver(t *testing.T, f *episodeFixture) *spineFixture {
	t.Helper()
	workDir := t.TempDir()
	srv := New(Config{
		WorkDir:                 workDir,
		StoreDir:                filepath.Join(workDir, ".iterion"),
		SkipProjectRegistration: true,
	}, iterlog.New(iterlog.LevelWarn, f.logs))
	srv.runs = f.srv.runs
	srv.cfg.CloudBoardFor = f.srv.cfg.CloudBoardFor
	g := &spineFixture{srv: srv, sched: f.sched}
	srv.cfg.NotifiableRuns = func(_ context.Context, _, _ time.Time, _ int) ([]usernotify.RunRef, error) {
		return g.listed, nil
	}
	return g
}

func TestBoardReceiverTwoReplicasHandlingOneEpisodeLeaveOneComment(t *testing.T) {
	f := newEpisodeFixture(t)
	other := newSpineFixtureOver(t, f)
	f.put(t, "run-ep", episodeTenant, store.RunStatusFinished, epOld(), func(r *store.Run) { r.OutcomeSeq = 1 })
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		srv := f.srv
		if i%2 == 1 {
			srv = other.srv
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = srv.handleRunOutcomeEvent(context.Background(), trigger.Event{
				Source: trigger.SourceRun, Kind: trigger.KindRunFinished,
				Subject: trigger.Subject{Type: "run", ID: "run-ep"},
			})
		}()
	}
	wg.Wait()
	if n := len(f.comments(t)); n != 1 {
		t.Fatalf("comments = %d; two replicas on one episode must leave one", n)
	}
}

// The pause is the board card's alone: the schedule record of a run is stamped
// by its ending, never by the pause event, even when the record the pause
// event finds is already terminal.
func TestBoardReceiverPauseEventDoesNotReachTheScheduleRecord(t *testing.T) {
	f := newEpisodeFixture(t)
	const scheduleID = "sched-ep"
	f.seedSchedule(t, scheduleID, episodeTenant)
	f.put(t, "run-ep", episodeTenant, store.RunStatusFinished, epOld(), func(r *store.Run) {
		r.OutcomeSeq = 1
		r.Source.ScheduleID = scheduleID
	})

	f.event(t, trigger.KindRunPaused, "run-ep")
	got, err := f.sched.Get(context.Background(), scheduleID)
	if err != nil {
		t.Fatalf("get schedule: %v", err)
	}
	if got.LastRunID != "" {
		t.Errorf("schedule LastRunID = %q after a PAUSE event; want empty — schedules never receive pauses", got.LastRunID)
	}
	if n := len(f.comments(t)); n != 1 {
		t.Errorf("comments = %d; the card still gets the record's episode", n)
	}

	f.event(t, trigger.KindRunFinished, "run-ep")
	if got, _ = f.sched.Get(context.Background(), scheduleID); got.LastRunID != "run-ep" {
		t.Errorf("schedule LastRunID = %q after the ending; want run-ep", got.LastRunID)
	}
}

type spineRecordedSub struct {
	name   string
	filter trigger.Matcher
	h      eventbus.Handler
}

// spineRecordingBus is an eventbus.Bus that only remembers what subscribed.
type spineRecordingBus struct {
	mu   sync.Mutex
	subs []spineRecordedSub
}

func (b *spineRecordingBus) Publish(context.Context, trigger.Event) error { return nil }

func (b *spineRecordingBus) Subscribe(name string, filter trigger.Matcher, h eventbus.Handler) (func(context.Context), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subs = append(b.subs, spineRecordedSub{name, filter, h})
	return func(context.Context) {}, nil
}

func TestBoardReceiverSubscribesToBothPausesAndKeepsThemFromTheOtherRecords(t *testing.T) {
	f := newEpisodeFixture(t)
	f.srv.cfg.NotifiableRuns = nil // no sweep goroutine in this test
	bus := &spineRecordingBus{}
	f.srv.cfg.EventsBus = bus
	f.srv.startRunOutcomeSpine()

	if len(bus.subs) != 1 {
		t.Fatalf("subscriptions = %d; want the spine's one", len(bus.subs))
	}
	kinds := map[string]bool{}
	for _, k := range bus.subs[0].filter.Kinds {
		kinds[k] = true
	}
	for _, want := range []string{trigger.KindRunFinished, trigger.KindRunFailed, trigger.KindRunCancelled, trigger.KindRunPaused} {
		if !kinds[want] {
			t.Errorf("the spine is not subscribed to %s", want)
		}
	}

	// Through the subscribed handler: a pause event comments the card and
	// leaves a schedule record alone.
	const scheduleID = "sched-sub"
	f.seedSchedule(t, scheduleID, episodeTenant)
	f.put(t, "run-ep", episodeTenant, store.RunStatusFinished, epOld(), func(r *store.Run) {
		r.OutcomeSeq = 1
		r.Source.ScheduleID = scheduleID
	})
	if err := bus.subs[0].h(context.Background(), trigger.Event{
		Source: trigger.SourceRun, Kind: trigger.KindRunPaused,
		Subject: trigger.Subject{Type: "run", ID: "run-ep"},
	}); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if got, _ := f.sched.Get(context.Background(), scheduleID); got.LastRunID != "" {
		t.Errorf("a pause reached the schedule record (LastRunID %q)", got.LastRunID)
	}
}

func TestBoardReceiverStartsWithOnlyTheBoardWired(t *testing.T) {
	f := newEpisodeFixture(t)
	f.srv.cfg.ScheduledBots = nil
	f.srv.cfg.NotifiableRuns = nil
	bus := &spineRecordingBus{}
	f.srv.cfg.EventsBus = bus
	f.srv.startRunOutcomeSpine()
	if len(bus.subs) != 1 {
		t.Fatalf("subscriptions = %d; a wired board alone must attach the spine", len(bus.subs))
	}
}

func TestBoardReceiverForkStubInTheSweepIsReadAndNothingIsWritten(t *testing.T) {
	f := newEpisodeFixture(t)
	ref := f.put(t, "run-ep", episodeTenant, store.RunStatusCancelled, epOld(), func(r *store.Run) {
		r.ForkedFrom, r.OutcomeSeq, r.Error = "parent", 1, "forked"
	})
	f.sweep(ref)
	f.sweep(ref)
	if n := len(f.comments(t)); n != 0 {
		t.Fatalf("comments = %d; a fork stub gets none", n)
	}
	if got, _ := f.board.Get(f.card.ID); got.LastRunStatus != "" {
		t.Errorf("a fork stub wrote the result %q", got.LastRunStatus)
	}
	if f.cb.comments.Load() != 0 {
		t.Errorf("the store was written for a fork stub")
	}
	// Continued (the run goes through running — the store counts outcome_seq
	// only on a transition into an ending) and cancelled again: an ordinary
	// ending under the next outcome_seq.
	f.put(t, "run-ep", episodeTenant, store.RunStatusRunning, epOld().Add(30*time.Second), func(r *store.Run) {
		r.ForkedFrom, r.OutcomeSeq, r.Attempts = "parent", 1, attemptsN(1)
	})
	again := f.put(t, "run-ep", episodeTenant, store.RunStatusCancelled, epOld().Add(time.Minute), func(r *store.Run) {
		r.ForkedFrom, r.OutcomeSeq, r.Attempts = "parent", 2, attemptsN(1)
	})
	f.sweep(again)
	if cs := f.comments(t); len(cs) != 1 || cs[0].Episode != "run:run-ep:end:2" {
		t.Fatalf("comments = %+v; want one under end:2", cs)
	}
}

func TestBoardReceiverWritesNothingAndWarnsNothingForAForeignTrackerAMissingTaskOrARun(t *testing.T) {
	f := newEpisodeFixture(t)
	f.put(t, "run-foreign", episodeTenant, store.RunStatusFinished, epOld(), func(r *store.Run) {
		r.OutcomeSeq, r.Source.IssueID = 1, "github:acme/repo#12"
	})
	f.put(t, "run-gone", episodeTenant, store.RunStatusFinished, epOld(), func(r *store.Run) {
		r.OutcomeSeq, r.Source.IssueID = 1, "native:00000000-0000-4000-8000-000000000000"
	})
	f.put(t, "run-none", episodeTenant, store.RunStatusFinished, epOld(), func(r *store.Run) {
		r.OutcomeSeq, r.Source = 1, nil
	})
	for _, id := range []string{"run-foreign", "run-gone", "run-none", "run-purged"} {
		f.event(t, trigger.KindRunFinished, id)
	}
	if n := len(f.comments(t)); n != 0 {
		t.Errorf("comments = %d; want none", n)
	}
	if out := f.logs.String(); out != "" {
		t.Errorf("log = %q; want no warning for a foreign tracker, a deleted task or a purged run", out)
	}
}

func TestBoardReceiverPicksTheTaskStoreOfTheRunsTeam(t *testing.T) {
	f := newEpisodeFixture(t)
	// The run belongs to a team that has no board store: nothing is written.
	f.put(t, "run-ep", "tenant-B", store.RunStatusFinished, epOld(), func(r *store.Run) { r.OutcomeSeq = 1 })
	f.event(t, trigger.KindRunFinished, "run-ep")
	if n := len(f.comments(t)); n != 0 {
		t.Fatalf("comments = %d; another team's run wrote to this team's task", n)
	}
	f.mu.Lock()
	asked := append([]string(nil), f.asked...)
	f.mu.Unlock()
	if len(asked) == 0 || asked[len(asked)-1] != "tenant-B" {
		t.Errorf("CloudBoardFor asked for %v; want the run's tenant tenant-B", asked)
	}
	// The same run in the card's team is written.
	f.put(t, "run-ep", episodeTenant, store.RunStatusFinished, epOld(), func(r *store.Run) { r.OutcomeSeq = 1 })
	f.event(t, trigger.KindRunFinished, "run-ep")
	if n := len(f.comments(t)); n != 1 {
		t.Fatalf("comments = %d; want 1 in the run's own team", n)
	}
}
