package worker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/weeek/binding"
)

// The scheduler on its own: a store and a runner that only record what the
// worker asks of them. What a real pass and a real store do under it is the
// layer Р (replicas_test.go) and the golden of the line (golden_test.go).

// script is a binding store and a pass runner in one, recording the calls of
// the worker in the order they came.
type script struct {
	mu sync.Mutex

	due     []binding.Binding
	dueErr  error
	lost    map[string]bool // keys whose claim is lost to another replica
	leases  []time.Duration // the lease length every claim asked for
	claimEr map[string]error
	relErr  map[string]error
	onRun   func(ctx context.Context, b binding.Binding)

	events  []string
	owners  map[string]string // key -> owner of the claim
	claimAt []claimCall
	rel     []releaseCall
}

// releaseCall is the state of the context a release ran on, read at the moment
// of the call (the worker cancels it when the release is over).
type releaseCall struct {
	err      error
	deadline time.Time
	hasLimit bool
}

type claimCall struct {
	key       string
	seen, at  time.Time
	owner     string
	releaseOf string
}

func newScript(keys ...string) *script {
	s := &script{lost: map[string]bool{}, claimEr: map[string]error{}, relErr: map[string]error{}, owners: map[string]string{}}
	for _, k := range keys {
		s.due = append(s.due, binding.Binding{TeamID: k, ProjectID: 10, LastSyncedAt: t0.Add(-time.Hour)})
	}
	return s
}

func (s *script) note(format string, args ...any) {
	s.events = append(s.events, fmt.Sprintf(format, args...))
}

func (s *script) Due(context.Context, time.Time) ([]binding.Binding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("due")
	if s.dueErr != nil {
		return nil, s.dueErr
	}
	return append([]binding.Binding(nil), s.due...), nil
}

func (s *script) Claim(_ context.Context, key string, seen, at time.Time, owner string, lease time.Duration) (binding.Binding, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("claim:%s", key)
	s.leases = append(s.leases, lease)
	s.claimAt = append(s.claimAt, claimCall{key: key, seen: seen, at: at, owner: owner})
	if err := s.claimEr[key]; err != nil {
		return binding.Binding{}, false, err
	}
	if s.lost[key] {
		return binding.Binding{}, false, nil
	}
	s.owners[key] = owner
	return binding.Binding{TeamID: key, ProjectID: 10, LastSyncedAt: at, SyncLeaseOwner: owner}, true, nil
}

func (s *script) Release(c context.Context, key, owner string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("release:%s", key)
	s.claimAt = append(s.claimAt, claimCall{key: key, owner: owner, releaseOf: key})
	dl, ok := c.Deadline()
	s.rel = append(s.rel, releaseCall{err: c.Err(), deadline: dl, hasLimit: ok})
	return s.relErr[key]
}

func (s *script) Run(c context.Context, b binding.Binding) {
	s.mu.Lock()
	s.note("run:%s", b.TeamID)
	fn := s.onRun
	s.mu.Unlock()
	if fn != nil {
		fn(c, b)
	}
}

func (s *script) trace() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.events, " ")
}

func newWorker(t *testing.T, s *script, c *fakeClock, cap *capture) *Worker {
	t.Helper()
	w, err := New(Config{Store: s, Runner: s, ReplicaID: "replica-1", Log: cap.logger(), Now: c.Now})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return w
}

func TestWait_SpreadsTheTickPeriodByTwentyPercent(t *testing.T) {
	const us = time.Microsecond
	if got := Wait(0); !within(got, 8*time.Second, us) {
		t.Fatalf("Wait(0) = %v, want 8s", got)
	}
	if got := Wait(0.5); !within(got, 10*time.Second, us) {
		t.Fatalf("Wait(0.5) = %v, want 10s", got)
	}
	if got := Wait(0.999999); got <= 11900*time.Millisecond || got >= 12*time.Second {
		t.Fatalf("Wait(0.999999) = %v, want just below 12s", got)
	}
	// A value outside [0, 1) is clamped, never a wait outside 8s…12s.
	if got := Wait(-3); !within(got, 8*time.Second, us) {
		t.Fatalf("Wait(-3) = %v, want 8s", got)
	}
	if got := Wait(7); got < 11900*time.Millisecond || got >= 12*time.Second {
		t.Fatalf("Wait(7) = %v, want just below 12s", got)
	}
}

func TestRun_TheFirstTickComesAfterTheFirstWait(t *testing.T) {
	s := newScript()
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var waits []time.Duration
	var dueBefore []int
	w, err := New(Config{
		Store: s, Runner: s, ReplicaID: "r", Now: newClock().Now,
		Spread: func() float64 { return 0.5 },
		Sleep: func(c context.Context, d time.Duration) error {
			s.mu.Lock()
			dueBefore = append(dueBefore, len(s.events))
			s.mu.Unlock()
			waits = append(waits, d)
			if len(waits) == 2 {
				cancel()
				return c.Err()
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	w.Run(cancelCtx)

	if len(waits) != 2 || dueBefore[0] != 0 || dueBefore[1] != 1 {
		t.Fatalf("waits %v, scans before each wait %v: the start must wait first, then scan, with no special first tick", waits, dueBefore)
	}
	if !within(waits[0], 10*time.Second, time.Microsecond) {
		t.Fatalf("first wait = %v, want the period 10s for a spread of 0.5", waits[0])
	}
}

func TestRun_EveryWaitTakesItsOwnSpread(t *testing.T) {
	s := newScript()
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	spreads := []float64{0, 0.999999, 0.5}
	var waits []time.Duration
	w, err := New(Config{
		Store: s, Runner: s, ReplicaID: "r", Now: newClock().Now,
		Spread: func() float64 { v := spreads[len(waits)]; return v },
		Sleep: func(c context.Context, d time.Duration) error {
			waits = append(waits, d)
			if len(waits) == len(spreads) {
				cancel()
				return c.Err()
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	w.Run(cancelCtx)
	if len(waits) != 3 || !within(waits[0], 8*time.Second, time.Microsecond) ||
		waits[1] < 11900*time.Millisecond || waits[1] >= 12*time.Second ||
		!within(waits[2], 10*time.Second, time.Microsecond) {
		t.Fatalf("waits = %v", waits)
	}
}

func TestRun_StopsWhenTheContextEndsDuringTheWait(t *testing.T) {
	s := newScript("a")
	cancelCtx, cancel := context.WithCancel(ctx)
	w, err := New(Config{Store: s, Runner: s, ReplicaID: "r", Now: newClock().Now})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	cancel() // the default Sleep is a real timer: it must give way to the context
	done := make(chan struct{})
	go func() { w.Run(cancelCtx); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context ended")
	}
	if got := s.trace(); got != "" {
		t.Fatalf("a stopped worker touched the store: %q", got)
	}
}

func TestTick_NothingDueMakesNoClaimAndNoPass(t *testing.T) {
	s := newScript()
	cap := &capture{}
	w := newWorker(t, s, newClock(), cap)
	if n := w.Tick(ctx); n != 0 {
		t.Fatalf("Tick started %d passes with nothing due", n)
	}
	if got := s.trace(); got != "due" {
		t.Fatalf("calls = %q, want the scan alone", got)
	}
	if lines := cap.lines(t); len(lines) != 0 {
		t.Fatalf("an empty tick wrote to the log: %v", lines)
	}
}

func TestTick_ClaimsRightBeforeEachPassAndKeepsTheOrderOfTheStore(t *testing.T) {
	// The store orders by the instant of overdue, then by key: the worker
	// takes the bindings in that order, claiming each one only when its turn
	// comes — not all at the start of the tick.
	s := newScript("zeta", "alpha", "mid")
	w := newWorker(t, s, newClock(), &capture{})
	if n := w.Tick(ctx); n != 3 {
		t.Fatalf("Tick started %d passes, want 3", n)
	}
	want := "due claim:zeta run:zeta release:zeta claim:alpha run:alpha release:alpha claim:mid run:mid release:mid"
	if got := s.trace(); got != want {
		t.Fatalf("order of calls\n got: %s\nwant: %s", got, want)
	}
}

func TestTick_ClaimCarriesTheWatermarkTheScanReadAndTheClockOfTheReplica(t *testing.T) {
	s := newScript("a")
	clock := newClock()
	w := newWorker(t, s, clock, &capture{})
	clock.Advance(90 * time.Second)
	w.Tick(ctx)

	c := s.claimAt[0]
	if !c.seen.Equal(t0.Add(-time.Hour)) {
		t.Fatalf("the claim presented the watermark %v, the scan read %v", c.seen, t0.Add(-time.Hour))
	}
	if !c.at.Equal(clock.Now()) {
		t.Fatalf("the claim moves the watermark to %v, the clock of the replica reads %v", c.at, clock.Now())
	}
}

// The length of the lease is asked at every claim; without the setting the
// claim asks for the default.
func TestTick_EveryClaimAsksForTheLeaseLengthOfItsMoment(t *testing.T) {
	s := newScript("a")
	clock := newClock()
	newWorker(t, s, clock, &capture{}).Tick(ctx)

	length := 2 * time.Minute
	w, err := New(Config{Store: s, Runner: s, ReplicaID: "replica-1", Now: clock.Now, Lease: func() time.Duration { return length }})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	w.Tick(ctx)
	length = time.Hour
	w.Tick(ctx)

	want := []time.Duration{binding.LeaseTTL, 2 * time.Minute, time.Hour}
	if fmt.Sprint(s.leases) != fmt.Sprint(want) {
		t.Fatalf("the claims asked for %v, want %v", s.leases, want)
	}
}

func TestTick_TheOwnerIsTheReplicaAndANewRandomPartOnEveryPass(t *testing.T) {
	s := newScript("a", "b")
	w := newWorker(t, s, newClock(), &capture{})
	w.Tick(ctx)
	w.Tick(ctx)

	seen := map[string]bool{}
	for _, c := range s.claimAt {
		if c.releaseOf != "" {
			// The release names the owner of the claim of the same pass.
			continue
		}
		rest, ok := strings.CutPrefix(c.owner, "replica-1/")
		if !ok || len(rest) < 8 {
			t.Fatalf("owner %q is not <replica>/<random part>", c.owner)
		}
		if seen[c.owner] {
			t.Fatalf("owner %q was used by two passes: a pass that overran its lease could release the lease of the next", c.owner)
		}
		seen[c.owner] = true
	}
	if len(seen) != 4 {
		t.Fatalf("%d distinct owners over four passes", len(seen))
	}
	// Each release presents the owner that the claim of the same pass made.
	var claimOwner string
	for _, c := range s.claimAt {
		if c.releaseOf == "" {
			claimOwner = c.owner
			continue
		}
		if c.owner != claimOwner {
			t.Fatalf("release of %s by %q, its claim was by %q", c.releaseOf, c.owner, claimOwner)
		}
	}
}

func TestTick_ALostClaimMeansNoPassAndNoRelease(t *testing.T) {
	s := newScript("a", "b")
	s.lost["a"] = true
	w := newWorker(t, s, newClock(), &capture{})
	if n := w.Tick(ctx); n != 1 {
		t.Fatalf("Tick started %d passes, want 1 (b)", n)
	}
	if got := s.trace(); got != "due claim:a claim:b run:b release:b" {
		t.Fatalf("calls = %s", got)
	}
}

func TestTick_ABindingDeletedBetweenTheScanAndTheClaimIsSkippedSilently(t *testing.T) {
	s := newScript("a", "b")
	s.claimEr["a"] = binding.ErrNotFound
	cap := &capture{}
	w := newWorker(t, s, newClock(), cap)
	if n := w.Tick(ctx); n != 1 {
		t.Fatalf("Tick started %d passes, want 1", n)
	}
	if lines := cap.lines(t); len(lines) != 0 {
		t.Fatalf("a deleted binding was logged: %v", lines)
	}
}

func TestTick_AFailedClaimSkipsThatBindingOnlyAndWarns(t *testing.T) {
	s := newScript("a", "b")
	s.claimEr["a"] = errors.New("mongo is down")
	cap := &capture{}
	w := newWorker(t, s, newClock(), cap)
	if n := w.Tick(ctx); n != 1 {
		t.Fatalf("Tick started %d passes, want 1: one failing binding must not stop the tick", n)
	}
	warns := cap.at(t, "warn")
	if len(warns) != 1 || !strings.Contains(warns[0], "team=a") || !strings.Contains(warns[0], "mongo is down") {
		t.Fatalf("warnings = %q", warns)
	}
}

func TestTick_TheLeaseIsReleasedWhenThePassPanicsAndTheNextBindingGoesOn(t *testing.T) {
	s := newScript("a", "b")
	s.onRun = func(_ context.Context, b binding.Binding) {
		if b.TeamID == "a" {
			panic("pass exploded")
		}
	}
	cap := &capture{}
	w := newWorker(t, s, newClock(), cap)
	if n := w.Tick(ctx); n != 2 {
		t.Fatalf("Tick started %d passes, want 2", n)
	}
	if got := s.trace(); got != "due claim:a run:a release:a claim:b run:b release:b" {
		t.Fatalf("calls = %s: the panicking pass must still release, and b must still run", got)
	}
	errs := cap.at(t, "error")
	if len(errs) != 1 || !strings.Contains(errs[0], "team=a") || !strings.Contains(errs[0], "pass exploded") {
		t.Fatalf("error lines = %q", errs)
	}
}

func TestTick_TheLeaseIsReleasedAfterTheStopOnAContextTheStopDoesNotCancel(t *testing.T) {
	s := newScript("a", "b")
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.onRun = func(context.Context, binding.Binding) { cancel() } // the server stops during the pass
	w := newWorker(t, s, newClock(), &capture{})
	if n := w.Tick(cancelCtx); n != 1 {
		t.Fatalf("Tick started %d passes, want 1: no pass starts after the stop", n)
	}
	if got := s.trace(); got != "due claim:a run:a release:a" {
		t.Fatalf("calls = %s", got)
	}
	rc := s.rel[0]
	if rc.err != nil {
		t.Fatalf("the release ran on a cancelled context: %v", rc.err)
	}
	if !rc.hasLimit {
		t.Fatal("the release has no limit")
	}
	if left := time.Until(rc.deadline); left > ReleaseTimeout || left < ReleaseTimeout-5*time.Second {
		t.Fatalf("the release limit is %v away, want about %v", left, ReleaseTimeout)
	}
}

func TestTick_AnOverrunLeaseIsWarnedAboutAndAReleaseFailureIsOnlyAWarning(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string // substring of the single warning, "" for none
	}{
		{"lease lost", binding.ErrLeaseLost, "did not fit in the lease"},
		{"store failure", errors.New("disk full"), "expires on its own"},
		{"binding gone", binding.ErrNotFound, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newScript("a")
			s.relErr["a"] = c.err
			cap := &capture{}
			w := newWorker(t, s, newClock(), cap)
			if n := w.Tick(ctx); n != 1 {
				t.Fatalf("Tick started %d passes", n)
			}
			warns := cap.at(t, "warn")
			if c.want == "" {
				if len(warns) != 0 {
					t.Fatalf("warnings = %q", warns)
				}
				return
			}
			if len(warns) != 1 || !strings.Contains(warns[0], c.want) || !strings.Contains(warns[0], "team=a") {
				t.Fatalf("warnings = %q, want one with %q", warns, c.want)
			}
		})
	}
}

func TestTick_AFailingScanWarnsOnceThenEveryTenMinutesAndTellsWhenItRecovers(t *testing.T) {
	s := newScript("a")
	s.dueErr = errors.New("the binding file is busy")
	clock := newClock()
	cap := &capture{}
	w := newWorker(t, s, clock, cap)

	for i := 0; i < 3; i++ {
		if n := w.Tick(ctx); n != 0 {
			t.Fatalf("a failing scan started %d passes", n)
		}
	}
	if warns := cap.at(t, "warn"); len(warns) != 1 {
		t.Fatalf("%d warnings for one reason in three ticks, want 1: %q", len(warns), warns)
	}

	clock.Advance(9 * time.Minute)
	w.Tick(ctx)
	if warns := cap.at(t, "warn"); len(warns) != 1 {
		t.Fatalf("a warning again after 9 minutes: %q", warns)
	}

	clock.Advance(2 * time.Minute) // 11 minutes since the first
	w.Tick(ctx)
	if warns := cap.at(t, "warn"); len(warns) != 2 {
		t.Fatalf("no warning after 11 minutes: %q", warns)
	}

	// Another reason is a new first reason: warned at once.
	s.dueErr = errors.New("the binding file cannot be read")
	w.Tick(ctx)
	if warns := cap.at(t, "warn"); len(warns) != 3 {
		t.Fatalf("a new reason was not warned about: %q", warns)
	}

	// The store answers again: one Info line, and no more of them.
	s.dueErr = nil
	s.due = nil
	w.Tick(ctx)
	w.Tick(ctx)
	infos := cap.at(t, "info")
	if len(infos) != 1 || !strings.Contains(infos[0], "answers again") {
		t.Fatalf("info lines = %q, want exactly one recovery line", infos)
	}
}

func TestTick_ACancelledScanIsNotAFailureOfTheStore(t *testing.T) {
	s := newScript("a")
	s.dueErr = context.Canceled
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	cap := &capture{}
	w := newWorker(t, s, newClock(), cap)
	w.Tick(cancelCtx)
	if lines := cap.lines(t); len(lines) != 0 {
		t.Fatalf("a stop was logged as a failure: %v", lines)
	}
}

func TestNew_RequiresTheStoreTheRunnerAndTheReplica(t *testing.T) {
	s := newScript()
	for name, c := range map[string]Config{
		"no store":   {Runner: s, ReplicaID: "r"},
		"no runner":  {Store: s, ReplicaID: "r"},
		"no replica": {Store: s, Runner: s},
	} {
		if _, err := New(c); err == nil {
			t.Errorf("%s: New accepted the configuration", name)
		}
	}
}
