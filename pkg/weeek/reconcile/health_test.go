package reconcile

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П, the health automaton: the pause after an error, the suspension,
// the series, the truncated pass, the races with the operator.

// requirePause checks the pause of the record, and that the binding is not due
// before it and is due at it (the scan and the claim honour the pause).
func requirePause(t *testing.T, h *harness, want time.Time) {
	t.Helper()
	b := h.get()
	if !b.RetryNotBefore.Equal(want) {
		t.Fatalf("retry_not_before = %v, want %v", b.RetryNotBefore, want)
	}
	if b.Due(want.Add(-time.Millisecond)) {
		t.Fatalf("the binding is due before its pause ends")
	}
	if !b.Due(want) {
		t.Fatalf("the binding is not due when its pause ends")
	}
	if !b.Enabled || b.SuspendedReason != "" {
		t.Fatalf("enabled=%v suspended=%q: a pause is not a suspension", b.Enabled, b.SuspendedReason)
	}
}

func TestPass_429WithRetryAfterPausesUntilTheHintAndKeepsTheBindingOn(t *testing.T) {
	h := newHarness(t)
	h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(429, `{"success":false}`, "Retry-After", "900")})
	before := h.fingerprint()
	rep := h.pass(h.reconciler())

	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassRateLimited)
	requireNothingWritten(t, h, before)
	// The hint is measured from the answer; the clock of the replica stands
	// still, so the pause is exact: the hint is later than the ordinary term
	// (two minutes) and the ceiling does not bound it.
	requirePause(t, h, t0.Add(900*time.Second))
	if b := h.get(); b.FailureStreak != 1 || b.LastError.Class != "rate_limited" {
		t.Fatalf("streak %d last_error %+v", b.FailureStreak, b.LastError)
	}
	// No replica takes it earlier: the scan does not list it before the hint.
	if due, _ := h.store.Due(ctx, t0.Add(899*time.Second)); len(due) != 0 {
		t.Fatalf("due before the hint: %v", due)
	}
	if due, _ := h.store.Due(ctx, t0.Add(900*time.Second)); len(due) != 1 {
		t.Fatalf("not due at the hint: %v", due)
	}
}

func TestPass_5xxWithRetryAfterPausesUntilTheHint(t *testing.T) {
	h := newHarness(t)
	h.w.AddRule(weeektest.Rule{Path: "/tm/boards", Action: weeektest.Respond(503, ``, "Retry-After", "600")})
	requireClass(t, h.pass(h.reconciler()), ClassUnavailable)
	requirePause(t, h, t0.Add(600*time.Second))
}

func TestPass_AHintShorterThanTheIntervalIsNotAPause(t *testing.T) {
	h := newHarness(t)
	h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(429, ``, "Retry-After", "30")})
	requireClass(t, h.pass(h.reconciler()), ClassRateLimited)
	if b := h.get(); !b.RetryNotBefore.IsZero() {
		t.Fatalf("retry_not_before = %v: the ordinary term (the interval) is later", b.RetryNotBefore)
	}
}

func TestPass_5xxWithoutAHintPausesByTheGrowingSeriesUpToTheCeiling(t *testing.T) {
	h := newHarness(t)
	h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(502, ``)})
	r := h.reconciler()
	// Interval 120 s: the pauses from the claim are 2, 4, 8, 16, 30, 30 minutes;
	// the first is the ordinary term and is not stored.
	for n, want := range []time.Duration{0, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 30 * time.Minute, 30 * time.Minute} {
		h.clock.Advance(40 * time.Minute)
		h.pass(r)
		b := h.get()
		if b.FailureStreak != n+1 {
			t.Fatalf("pass %d: streak %d", n+1, b.FailureStreak)
		}
		if want == 0 {
			if !b.RetryNotBefore.IsZero() {
				t.Fatalf("pass 1: retry_not_before = %v, want none", b.RetryNotBefore)
			}
			continue
		}
		if got := b.RetryNotBefore.Sub(b.LastSyncedAt); got != want {
			t.Fatalf("pass %d: the pause is %v after the claim, want %v", n+1, got, want)
		}
		if !b.Enabled || b.SuspendedReason != "" {
			t.Fatalf("pass %d: enabled=%v suspended=%q", n+1, b.Enabled, b.SuspendedReason)
		}
	}
}

func TestPass_TheCeilingOfThePauseIsOverriddenByTheEnvironment(t *testing.T) {
	h := newHarness(t)
	h.env[EnvRetryMaxPause] = "300"
	h.seedErrors(2)
	h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(500, ``)})
	h.pass(h.reconciler())
	b := h.get()
	// The third failure would be 8 minutes; the ceiling is 5.
	if b.FailureStreak != 3 || b.RetryNotBefore.Sub(b.LastSyncedAt) != 300*time.Second {
		t.Fatalf("streak %d, the pause is %v after the claim", b.FailureStreak, b.RetryNotBefore.Sub(b.LastSyncedAt))
	}
}

func TestPass_ASuccessEndsTheSeriesAndErasesThePauseButKeepsTheLastError(t *testing.T) {
	h := newHarness(t)
	rule := h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(429, ``, "Retry-After", "900")})
	r := h.reconciler()
	h.pass(r)
	h.w.CancelRule(rule)
	h.clock.Advance(20 * time.Minute)
	requireStatus(t, h.pass(r), StatusOK)
	b := h.get()
	if b.FailureStreak != 0 || !b.RetryNotBefore.IsZero() || b.LastPass.Outcome != binding.OutcomeOK {
		t.Fatalf("streak %d retry %v last_pass %+v", b.FailureStreak, b.RetryNotBefore, b.LastPass)
	}
	if b.LastError == nil || b.LastError.Class != "rate_limited" {
		t.Fatalf("the last error was cleared by a success: %+v", b.LastError)
	}
}

func TestPass_ATruncatedPassByTheDeadlineIsNotAnError(t *testing.T) {
	h := newHarness(t)
	h.seedErrors(1)
	h.seed(binding.Result{
		Error:       &binding.LastError{Class: "rate_limited", Message: "earlier", At: t0},
		Unconfirmed: binding.Replace(binding.Unconfirmed{Key: "5001:101:1", Streak: 2}),
		Degraded: binding.Replace(binding.Degraded{Rows: []binding.DegradedRow{
			{List: binding.ListImportRules, State: "inbox", ColumnName: "Todo", Reason: binding.DegradedStateMissing, Since: t0},
		}}),
	})
	b0 := h.get()
	if b0.FailureStreak != 2 {
		t.Fatalf("setup: streak %d", b0.FailureStreak)
	}
	h.budget = 500 * time.Millisecond
	var wrote bool
	h.steps = Steps{
		P4: func(_ context.Context, p *Pass) error {
			p.Degraded = binding.Degraded{Rows: []binding.DegradedRow{{List: binding.ListStatusMap, State: "done", ColumnName: "Finished", Reason: binding.DegradedColumnMissing, Affected: 1, Since: t0}}}
			return nil
		},
		// The import is in progress when the deadline comes: the step stops at
		// the end of its context, the way a step that starts no write after it.
		P5: func(c context.Context, _ *Pass) error { <-c.Done(); return c.Err() },
		P7: func(context.Context, *Pass) error { wrote = true; return nil },
		P8: func(context.Context, *Pass) error { wrote = true; return nil },
	}
	before := h.fingerprint()
	rep := h.pass(h.reconciler())

	requireStatus(t, rep, StatusCut)
	if rep.Class != "" || rep.Err != nil || !rep.Recorded {
		t.Fatalf("a truncated pass is not an error: %+v", rep)
	}
	if wrote {
		t.Fatal("a step of a write started after the deadline")
	}
	requireNothingWritten(t, h, before)

	b := h.get()
	if b.LastPass.Outcome != binding.OutcomeOK || b.FailureStreak != 0 || !b.RetryNotBefore.IsZero() {
		t.Fatalf("last_pass %+v streak %d retry %v: neither the series nor the pause grows", b.LastPass, b.FailureStreak, b.RetryNotBefore)
	}
	if b.LastError == nil || b.LastError.Class != "rate_limited" {
		t.Fatalf("last_error = %+v: it stays", b.LastError)
	}
	// `unconfirmed` is not changed (the pass may not have reached the write);
	// `degraded` is replaced (it was computed from the whole snapshot).
	if b.Unconfirmed == nil || b.Unconfirmed.Streak != 2 {
		t.Fatalf("unconfirmed = %+v", b.Unconfirmed)
	}
	if b.Degraded == nil || len(b.Degraded.Rows) != 1 || b.Degraded.Rows[0].State != "done" {
		t.Fatalf("degraded = %+v", b.Degraded)
	}
	if b.ProjectName != "Project A" {
		t.Fatalf("names = %q", b.ProjectName)
	}
	// Warn, an `ok` pass cut in the import.
	lines := h.logs.hooked()
	if len(lines) != 1 || lines[0].level != log.LevelWarn || !strings.Contains(lines[0].msg, "outcome=ok cut=import ") {
		t.Fatalf("hooked = %+v", lines)
	}
}

func TestPass_ADeadlineBeforeTheWholeSnapshotIsWEEEKUnavailableAndWritesNothing(t *testing.T) {
	h := newHarness(t)
	h.budget = 300 * time.Millisecond
	// A slow WEEEK: the first request does not come back before the deadline.
	h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Hang()})
	stepRan := false
	h.steps = Steps{P4: func(context.Context, *Pass) error { stepRan = true; return nil }}
	before := h.fingerprint()
	rep := h.pass(h.reconciler())

	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassUnavailable)
	if stepRan {
		t.Fatal("a step ran without the whole snapshot")
	}
	requireNothingWritten(t, h, before)
	b := h.get()
	if b.LastError.Message != textDeadline || b.FailureStreak != 1 || b.SuspendedReason != "" || !b.Enabled {
		t.Fatalf("last_error %+v streak %d suspended %q", b.LastError, b.FailureStreak, b.SuspendedReason)
	}
	if b.ProjectName != "stale project" {
		t.Fatalf("the names changed without a whole snapshot: %q", b.ProjectName)
	}
}

func TestPass_ADeadlineAlreadyPastAtTheClaimEndsBeforeAnyRequest(t *testing.T) {
	h := newHarness(t)
	h.budget = time.Second
	claimed := h.claim()
	h.clock.Advance(time.Hour) // the worker was slow: the budget is gone
	rep := h.reconciler().Run(ctx, claimed)
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassUnavailable)
	if s, task, write := h.requests(); s+task+write != 0 {
		t.Fatalf("requests after the deadline: %d", s+task+write)
	}
	if rep.Requests.Total() != 0 || !h.get().RetryNotBefore.IsZero() {
		t.Fatalf("no request went, so no pause: %+v %v", rep.Requests, h.get().RetryNotBefore)
	}
}

func TestPass_TheCancellationOfTheServerEndsThePassWithoutAResult(t *testing.T) {
	h := newHarness(t)
	h.seedErrors(1)
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	wrote := false
	h.steps = Steps{
		P5: func(context.Context, *Pass) error { cancel(); return nil },
		P7: func(context.Context, *Pass) error { wrote = true; return nil },
	}
	claimed := h.claim()
	rep := h.reconciler().Run(cctx, claimed)

	requireStatus(t, rep, StatusCancelled)
	if wrote || rep.Recorded {
		t.Fatalf("a cancelled pass went on: %+v", rep)
	}
	b := h.get()
	if b.FailureStreak != 1 || b.LastPass.Outcome != binding.OutcomeError || b.LastError.Message != "earlier" {
		t.Fatalf("a cancelled pass touched the record: streak %d last_pass %+v", b.FailureStreak, b.LastPass)
	}
	if b.SuspendedReason != "" || !b.Enabled {
		t.Fatalf("suspended=%q", b.SuspendedReason)
	}
}

func TestPass_TheCancellationInTheMiddleOfAWEEEKCallIsNotAnErrorOfWEEEK(t *testing.T) {
	h := newHarness(t)
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The request is in flight and unanswered when the server stops.
	h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Hang(), Before: func(*weeektest.World) { cancel() }})
	rep := h.reconciler().Run(cctx, h.claim())
	requireStatus(t, rep, StatusCancelled)
	if b := h.get(); b.FailureStreak != 0 || b.LastPass != nil || b.LastError != nil || b.SuspendedReason != "" {
		t.Fatalf("the record changed: %+v", b)
	}
}

func unconfirmedStep(key string) StepFunc {
	return func(_ context.Context, p *Pass) error {
		p.UnconfirmedKey = key
		p.Stats.Errors, p.EndedOnCard = 1, true
		return &client.Error{Class: client.ClassWriteUnconfirmed, Call: "GET /tm/tasks/5001", TaskID: 5001,
			Write: &client.WriteDetail{Why: "the column differs"}}
	}
}

func TestPass_TheThirdUnconfirmedWriteInARowSuspendsWithWriteUnconfirmed(t *testing.T) {
	h := newHarness(t)
	h.steps = Steps{P8: unconfirmedStep("5001:101:1")}
	r := h.reconciler()

	for n := 1; n <= 2; n++ {
		h.clock.Advance(40 * time.Minute)
		rep := h.pass(r)
		requireStatus(t, rep, StatusError)
		requireClass(t, rep, ClassWriteUnconfirmed)
		b := h.get()
		if b.Unconfirmed == nil || b.Unconfirmed.Key != "5001:101:1" || b.Unconfirmed.Streak != n {
			t.Fatalf("pass %d: unconfirmed = %+v", n, b.Unconfirmed)
		}
		if b.SuspendedReason != "" || !b.Enabled || b.FailureStreak != n || b.LastPass.Counters.Errors != 1 {
			t.Fatalf("pass %d: suspended=%q streak=%d counters=%+v", n, b.SuspendedReason, b.FailureStreak, b.LastPass.Counters)
		}
		if b.Degraded != nil && !b.Degraded.Empty() {
			t.Fatalf("degraded = %+v", b.Degraded)
		}
	}
	h.clock.Advance(40 * time.Minute)
	rep := h.pass(r)
	requireStatus(t, rep, StatusSuspended)
	b := h.get()
	if b.SuspendedReason != binding.SuspendedWriteUnconfirmed || !b.Enabled || b.Unconfirmed.Streak != 3 || !b.RetryNotBefore.IsZero() {
		t.Fatalf("suspended=%q enabled=%v unconfirmed=%+v retry=%v", b.SuspendedReason, b.Enabled, b.Unconfirmed, b.RetryNotBefore)
	}
	if b.LastError.Class != "write_unconfirmed" || b.FailureStreak != 3 {
		t.Fatalf("last_error %+v streak %d", b.LastError, b.FailureStreak)
	}
}

func TestPass_TheUnconfirmedCountRestartsOnAnotherKeyIsKeptByOtherErrorsAndClearedBySuccess(t *testing.T) {
	h := newHarness(t)
	h.steps = Steps{P8: unconfirmedStep("5001:101:1")}
	r := h.reconciler()
	h.pass(r)
	h.clock.Advance(40 * time.Minute)
	h.pass(r)
	if got := h.get().Unconfirmed.Streak; got != 2 {
		t.Fatalf("setup: streak %d", got)
	}

	// Another write (the card was moved again): another key, count 1.
	h.steps = Steps{P8: unconfirmedStep("5001:100:-")}
	r = h.reconciler()
	h.clock.Advance(40 * time.Minute)
	h.pass(r)
	if u := h.get().Unconfirmed; u == nil || u.Key != "5001:100:-" || u.Streak != 1 {
		t.Fatalf("unconfirmed = %+v", u)
	}

	// An error of another class neither confirms nor refutes the write.
	rule := h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(503, ``)})
	h.steps = Steps{}
	r = h.reconciler()
	h.clock.Advance(40 * time.Minute)
	requireClass(t, h.pass(r), ClassUnavailable)
	if u := h.get().Unconfirmed; u == nil || u.Streak != 1 {
		t.Fatalf("unconfirmed after a 503 = %+v", u)
	}

	// A good pass erases the block.
	h.w.CancelRule(rule)
	h.clock.Advance(40 * time.Minute)
	requireStatus(t, h.pass(r), StatusOK)
	if u := h.get().Unconfirmed; u != nil {
		t.Fatalf("unconfirmed after a success = %+v", u)
	}
}

func TestPass_AnUnconfirmedWriteWithoutAKeyFromTheStepStillHasAKey(t *testing.T) {
	h := newHarness(t)
	h.steps = Steps{P8: func(context.Context, *Pass) error {
		return &client.Error{Class: client.ClassWriteUnconfirmed, TaskID: 77}
	}}
	h.pass(h.reconciler())
	if u := h.get().Unconfirmed; u == nil || u.Key != "77:-:-" || u.Streak != 1 {
		t.Fatalf("unconfirmed = %+v", u)
	}
}

// --- the pass and the operator -------------------------------------------

// otherProject is the project an operator moves the binding to.
const otherProject = int64(11)

func TestPass_AnOperatorThatTurnedTheBindingOffOrSuspendedItAfterTheClaimIsFirst(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(h *harness, claimed binding.Binding)
		want Status
	}{
		{"turned off", func(h *harness, _ binding.Binding) {
			if _, err := h.store.Disable(ctx, teamKey); err != nil {
				t.Fatal(err)
			}
		}, StatusSkipped},
		{"suspended", func(h *harness, b binding.Binding) {
			ref := binding.PassRef{Owner: b.SyncLeaseOwner, ProjectID: b.ProjectID}
			if ok, err := h.store.Suspend(ctx, teamKey, ref, binding.SuspendedToken, t0); err != nil || !ok {
				t.Fatalf("suspend: %v %v", ok, err)
			}
		}, StatusSkipped},
		{"deleted", func(h *harness, _ binding.Binding) {
			if err := h.store.Delete(ctx, teamKey); err != nil {
				t.Fatal(err)
			}
		}, StatusGone},
		{"changed the project", func(h *harness, _ binding.Binding) {
			if _, err := h.store.UpdateSettings(ctx, teamKey, binding.Settings{ProjectID: otherProject, IntervalSeconds: 120}); err != nil {
				t.Fatal(err)
			}
		}, StatusAddressChanged},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			before := h.fingerprint()
			claimed := h.claim()
			c.do(h, claimed)
			pre, preErr := h.store.Get(ctx, teamKey)

			rep := h.reconciler().Run(ctx, claimed)
			requireStatus(t, rep, c.want)
			if rep.Recorded || h.built != 0 {
				t.Fatalf("the pass went on: %+v, clients %d", rep, h.built)
			}
			requireNothingWritten(t, h, before)
			if s, _, _ := h.requests(); s != 0 {
				t.Fatalf("%d requests to WEEEK", s)
			}
			post, postErr := h.store.Get(ctx, teamKey)
			if (preErr == nil) != (postErr == nil) || (preErr == nil && (post.LastPass != nil || post.FailureStreak != pre.FailureStreak)) {
				t.Fatalf("the pass wrote into the record: %+v (%v)", post, postErr)
			}
		})
	}
}

func TestPass_TheOperatorTurnsTheBindingOffDuringThePassAndThePassWritesItsResultAsHistory(t *testing.T) {
	h := newHarness(t)
	h.steps = Steps{P5: func(context.Context, *Pass) error {
		_, err := h.store.Disable(ctx, teamKey)
		return err
	}}
	requireStatus(t, h.pass(h.reconciler()), StatusOK)
	b := h.get()
	if b.Enabled || b.LastPass == nil || b.LastPass.Outcome != binding.OutcomeOK {
		t.Fatalf("enabled=%v last_pass=%+v", b.Enabled, b.LastPass)
	}
}

func TestPass_TheOperatorChangesTheProjectDuringThePassAndItsResultIsRejectedByTheAddress(t *testing.T) {
	h := newHarness(t)
	h.steps = Steps{P5: func(context.Context, *Pass) error {
		_, err := h.store.UpdateSettings(ctx, teamKey, binding.Settings{ProjectID: otherProject, IntervalSeconds: 120})
		return err
	}}
	rep := h.pass(h.reconciler())
	requireStatus(t, rep, StatusAddressChanged)
	if rep.Recorded {
		t.Fatal("the result of the old project was recorded")
	}
	b := h.get()
	// The history of the new project is clean: no result, no series, the
	// watermark "never" stays, so the first pass of the new project goes at the
	// next tick.
	if b.LastPass != nil || b.FailureStreak != 0 || b.LastError != nil || !b.LastSyncedAt.IsZero() || b.ProjectName == "Project A" {
		t.Fatalf("the new project got the history of the old one: %+v", b)
	}
	if lines := h.logs.passLines(); len(lines) != 1 || !strings.Contains(lines[0], "not_recorded(address_changed)") {
		t.Fatalf("the pass must still write its line: %q", lines)
	}
}

func TestPass_ASuspensionOfTheOldProjectIsRejectedByTheAddressToo(t *testing.T) {
	h := newHarness(t)
	h.w.RevokeToken(h.tok)
	h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Nth: 1, Before: func(*weeektest.World) {
		if _, err := h.store.UpdateSettings(ctx, teamKey, binding.Settings{ProjectID: otherProject, IntervalSeconds: 120}); err != nil {
			t.Error(err)
		}
	}})
	rep := h.pass(h.reconciler())
	requireStatus(t, rep, StatusAddressChanged)
	if b := h.get(); b.SuspendedReason != "" || b.LastPass != nil || b.FailureStreak != 0 {
		t.Fatalf("the new project was suspended by the pass of the old one: %+v", b)
	}
}

func TestPass_ALeaseTakenByAnotherReplicaMeansNothingIsWritten(t *testing.T) {
	h := newHarness(t)
	h.steps = Steps{P5: func(_ context.Context, p *Pass) error {
		// The pass overran its lease: another replica took the binding.
		if err := h.store.Release(ctx, teamKey, p.Ref.Owner); err != nil {
			return err
		}
		cur, err := h.store.Get(ctx, teamKey)
		if err != nil {
			return err
		}
		_, ok, err := h.store.Claim(ctx, teamKey, cur.LastSyncedAt, t0.Add(time.Second), "replica-other", binding.LeaseTTL)
		if err != nil || !ok {
			return errors.New("the other replica did not get the binding")
		}
		return nil
	}}
	rep := h.reconciler().Run(ctx, h.claim())
	requireStatus(t, rep, StatusLeaseLost)
	b := h.get()
	if rep.Recorded || b.LastPass != nil || b.SyncLeaseOwner != "replica-other" {
		t.Fatalf("recorded=%v last_pass=%+v owner=%q", rep.Recorded, b.LastPass, b.SyncLeaseOwner)
	}
}

func TestPass_TheBindingDeletedDuringThePassEndsWithoutAWrite(t *testing.T) {
	h := newHarness(t)
	h.steps = Steps{P5: func(context.Context, *Pass) error { return h.store.Delete(ctx, teamKey) }}
	rep := h.pass(h.reconciler())
	requireStatus(t, rep, StatusGone)
	if rep.Recorded {
		t.Fatal("recorded into a deleted binding")
	}
	if _, err := h.store.Get(ctx, teamKey); !errors.Is(err, binding.ErrNotFound) {
		t.Fatalf("the binding came back: %v", err)
	}
}

func TestPass_ATurnOffAndOnDuringAFailingPassRecordsSeriesOneAndNoPause(t *testing.T) {
	h := newHarness(t)
	h.seedErrors(2)
	h.steps = Steps{P5: func(context.Context, *Pass) error {
		// The operator resumes: the series, the pause and the watermark are
		// erased; the pass that was running still ends with an error.
		if _, err := h.store.Disable(ctx, teamKey); err != nil {
			return err
		}
		if _, err := h.store.Enable(ctx, teamKey); err != nil {
			return err
		}
		return Native("create a card", errors.New("disk"))
	}}
	rep := h.pass(h.reconciler())
	requireClass(t, rep, ClassNativeBoardFailed)
	b := h.get()
	if b.FailureStreak != 1 || !b.RetryNotBefore.IsZero() || !b.LastSyncedAt.IsZero() {
		t.Fatalf("streak %d retry %v watermark %v: the series starts at 1 and the next tick takes the binding", b.FailureStreak, b.RetryNotBefore, b.LastSyncedAt)
	}
	if due, _ := h.store.Due(ctx, h.clock.Now()); len(due) != 1 {
		t.Fatalf("the binding is not due at once: %v", due)
	}
}

func TestPass_ThePassDoesNotReleaseTheLeaseThatIsTheWorkersStep(t *testing.T) {
	h := newHarness(t)
	claimed := h.claim()
	h.reconciler().Run(ctx, claimed)
	if b := h.get(); b.SyncLeaseOwner != claimed.SyncLeaseOwner || b.SyncLeaseUntil.IsZero() {
		t.Fatalf("the pass touched the lease: %+v", b)
	}
	if err := h.store.Release(ctx, teamKey, claimed.SyncLeaseOwner); err != nil {
		t.Fatalf("the worker cannot release after the pass: %v", err)
	}
}
