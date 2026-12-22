package reconcile

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П, the pass: P1…P3 and P9 of the architecture spec over the fake
// WEEEK, the real local store of the native board and a clock the test moves.

func requireStatus(t *testing.T, rep Report, want Status) {
	t.Helper()
	if rep.Status != want {
		t.Fatalf("status = %q (class %q, err %v), want %q", rep.Status, rep.Class, rep.Err, want)
	}
}

func requireClass(t *testing.T, rep Report, want Class) {
	t.Helper()
	if rep.Class != want {
		t.Fatalf("class = %q (err %v), want %q", rep.Class, rep.Err, want)
	}
}

// requireNothingWritten checks the pass left the native board as it was and
// made no write to WEEEK.
func requireNothingWritten(t *testing.T, h *harness, before string) {
	t.Helper()
	if got := h.fingerprint(); got != before {
		t.Fatalf("the native board changed:\nbefore %s\nafter  %s", before, got)
	}
	if _, task, write := h.requests(); task != 0 || write != 0 {
		t.Fatalf("the pass made %d task reads and %d writes to WEEEK", task, write)
	}
}

func TestPass_EmptyStepsWriteNothingToWEEEKAndNothingToTheNativeBoard(t *testing.T) {
	h := newHarness(t)
	h.w.AddTask(weeektest.TaskSpec{ID: 5107, Places: []weeektest.Place{{Board: bid, Column: colTodo}}, Override: map[string]string{"isCompleted": `"yes"`}})
	before := h.fingerprint()
	rep := h.pass(h.reconciler())

	requireStatus(t, rep, StatusOK)
	if !rep.Recorded || rep.Class != "" || rep.Err != nil {
		t.Fatalf("report = %+v", rep)
	}
	// Four reads, no write: the lists of projects, boards and columns and one
	// page of the tasks. The native board is as it was, card for card.
	if s, task, write := h.requests(); s != 4 || task != 0 || write != 0 {
		t.Fatalf("requests: structure %d, task %d, write %d; want 4, 0, 0", s, task, write)
	}
	if rep.Requests != (client.Counters{Structure: 4}) {
		t.Fatalf("the report counts %+v", rep.Requests)
	}
	requireNothingWritten(t, h, before)
	if h.built != 1 {
		t.Fatalf("clients built = %d, want 1 (one per pass)", h.built)
	}

	b := h.get()
	lp := b.LastPass
	if lp == nil || lp.Outcome != binding.OutcomeOK || lp.Counters != (binding.Counters{}) || lp.BlockerSkips != nil {
		t.Fatalf("last_pass = %+v", lp)
	}
	if !lp.StartedAt.Equal(t0) || !lp.FinishedAt.Equal(t0) {
		t.Fatalf("started_at %v finished_at %v, want the fake clock %v", lp.StartedAt, lp.FinishedAt, t0)
	}
	if b.FailureStreak != 0 || !b.RetryNotBefore.IsZero() || b.LastError != nil || b.Unconfirmed != nil || b.Degraded != nil {
		t.Fatalf("a successful pass left health behind: %+v", b)
	}
	if b.SuspendedReason != "" || !b.Enabled {
		t.Fatalf("enabled=%v suspended=%q", b.Enabled, b.SuspendedReason)
	}
	// The names are the cache of the whole snapshot: the project, the board
	// and the columns that are still in the map.
	if b.ProjectName != "Project A" || b.BoardName != "Board A" ||
		b.Mapping[0].ColumnName != "Todo" || b.Mapping[1].ColumnName != "Finished" {
		t.Fatalf("names were not refreshed: %q %q %+v", b.ProjectName, b.BoardName, b.Mapping)
	}
	if !b.LastSyncedAt.Equal(t0) {
		t.Fatalf("the watermark is %v, the claim was %v", b.LastSyncedAt, t0)
	}
}

func TestPass_TheLineOfTheLogFollowsTheSpecAndCarriesNoToken(t *testing.T) {
	h := newHarness(t)
	h.w.AddTask(weeektest.TaskSpec{ID: 5107, Places: []weeektest.Place{{Board: bid, Column: colTodo}}, Override: map[string]string{"isCompleted": `"yes"`}})
	h.pass(h.reconciler())

	lines := h.logs.passLines()
	if len(lines) != 1 {
		t.Fatalf("%d lines of the pass, want 1: %q", len(lines), lines)
	}
	// Every key of the table of "Строка прохода", in its order.
	want := regexp.MustCompile(`weeek sync: team=team-1 project=10 outcome=ok boards=1/1 tasks=3 cards=0 tags=unused unfit=1` +
		` created=0 import_candidates=0 import_rule_miss=0 import_filter_miss=0 import_deferred_state=0 import_deferred_tags=0 import_deferred_comments=0` +
		` processed=0 unchanged=0 moved=0 \(to_card=0 to_weeek=0 reopened=0\) forced_done=0 conflicts=0 refused=0 skipped_machine=0 skipped_column=0 raced=0 errors=0 skips=0 \(column_absent=0 column_ambiguous=0\)` +
		` label_processed=0 label_unchanged=0 label_agreed=0 label_to_card=0 label_to_weeek=0 label_conflicts=0 label_skipped=0 label_errors=0 label_inert_rows=0` +
		` comment_tasks=0 comment_to_card=0 comment_to_weeek=0 comment_copied=0 comment_in_flight=0 comment_undelivered=0 comment_no_time=0` +
		` failed=0 cursor=- requests=structure:4,task:0,comments:0,write:0 took=\d+\.\ds$`)
	if !want.MatchString(lines[0]) {
		t.Fatalf("the line does not follow the spec:\n%s", lines[0])
	}
	if len(h.logs.hooked()) != 0 {
		t.Fatalf("a successful pass reached the error tracker: %v", h.logs.hooked())
	}
	if weeektest.ContainsToken(h.logs.all(), h.tok) {
		t.Fatal("the token is in the log")
	}
}

func TestPass_StepsP4ToP8RunInTheFixedOrderOverTheWholeSnapshot(t *testing.T) {
	h := newHarness(t)
	var order []string
	mk := func(name string) StepFunc {
		return func(c context.Context, p *Pass) error {
			order = append(order, name)
			if p.Board == nil || len(p.Snapshot.Tasks) != 3 || p.WEEEK == nil || p.Native == nil {
				t.Errorf("%s: the pass has no declaration, snapshot or stores: %+v", name, p)
			}
			if p.Ref.Owner == "" || p.Binding.TeamID != teamKey || !p.ClaimedAt.Equal(t0) || !p.Deadline.Equal(t0.Add(PassBudget)) {
				t.Errorf("%s: ref %+v claimed %v deadline %v", name, p.Ref, p.ClaimedAt, p.Deadline)
			}
			return nil
		}
	}
	h.steps = Steps{P4: mk("P4"), P5: mk("P5"), P6: mk("P6"), P7: mk("P7"), P8: mk("P8")}
	requireStatus(t, h.pass(h.reconciler()), StatusOK)
	if strings.Join(order, " ") != "P4 P5 P6 P7 P8" {
		t.Fatalf("order = %v", order)
	}
}

func TestPass_TheErrorOfAStepEndsThePassAndLaterStepsDoNotRun(t *testing.T) {
	h := newHarness(t)
	var ran []string
	h.steps = Steps{
		P4: func(context.Context, *Pass) error { ran = append(ran, "P4"); return nil },
		P5: func(context.Context, *Pass) error {
			ran = append(ran, "P5")
			return Native("create a card", errors.New("disk"))
		},
		P6: func(context.Context, *Pass) error { ran = append(ran, "P6"); return nil },
	}
	rep := h.pass(h.reconciler())
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassNativeBoardFailed)
	if strings.Join(ran, " ") != "P4 P5" {
		t.Fatalf("steps run = %v", ran)
	}
}

func TestPass_TheCountersOfTheStepsReachTheResult(t *testing.T) {
	h := newHarness(t)
	h.steps = Steps{
		P5: func(_ context.Context, p *Pass) error { p.Stats.Created = 2; return nil },
		P7: func(_ context.Context, p *Pass) error {
			p.Stats.MovedToCard, p.Stats.MovedToWeeek, p.Stats.Reopened = 1, 2, 3
			p.Stats.ForcedDone, p.Stats.Conflicts, p.Stats.Refused = 4, 5, 6
			// A bucket of errors on a pass that ends well is not recorded: a
			// result `ok` carries errors = 0.
			p.Stats.Errors = 9
			p.BlockerSkips = &binding.BlockerSkips{Total: 1, Items: []binding.BlockerSkip{{TaskID: 2, ParentTaskID: 1, Reason: "cycle"}}}
			return nil
		},
	}
	requireStatus(t, h.pass(h.reconciler()), StatusOK)
	lp := h.get().LastPass
	want := binding.Counters{Created: 2, Moved: 6, ForcedDone: 4, Conflicts: 5, Refused: 6}
	if lp.Counters != want {
		t.Fatalf("counters = %+v, want %+v", lp.Counters, want)
	}
	if lp.BlockerSkips == nil || lp.BlockerSkips.Total != 1 {
		t.Fatalf("blocker_skips = %+v", lp.BlockerSkips)
	}
}

func TestPass_ErrorsCountIsAtLeastOneAndCountsTheErrorOfNoCardOnce(t *testing.T) {
	for _, c := range []struct {
		name   string
		cards  int
		onCard bool
		want   int
	}{
		{"an error of no card", 0, false, 1},
		{"an error of no card besides the cards that failed", 2, false, 3},
		{"the ending error belongs to a card the step counted", 1, true, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			h.steps = Steps{P7: func(_ context.Context, p *Pass) error {
				p.Stats.Errors, p.EndedOnCard = c.cards, c.onCard
				return Native("write a card", errors.New("disk"))
			}}
			requireStatus(t, h.pass(h.reconciler()), StatusError)
			if got := h.get().LastPass.Counters.Errors; got != c.want {
				t.Fatalf("errors = %d, want %d", got, c.want)
			}
		})
	}
}

// ФТ-11.4: a 503 is an error of the pass, not a suspension.
func TestPass_503IsWEEEKUnavailableAndDoesNotSuspend(t *testing.T) {
	h := newHarness(t)
	h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(503, `{"success":false,"message":"down"}`)})
	before := h.fingerprint()
	rep := h.pass(h.reconciler())

	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassUnavailable)
	if rep.Suspension != "" || rep.SuspendApplied {
		t.Fatalf("a 503 suspended the binding: %+v", rep)
	}
	requireNothingWritten(t, h, before)

	b := h.get()
	if !b.Enabled || b.SuspendedReason != "" {
		t.Fatalf("enabled=%v suspended=%q: a 503 must keep the binding on", b.Enabled, b.SuspendedReason)
	}
	if b.FailureStreak != 1 || b.LastPass.Outcome != binding.OutcomeError || b.LastPass.Counters.Errors != 1 {
		t.Fatalf("streak %d, last_pass %+v", b.FailureStreak, b.LastPass)
	}
	if b.LastError == nil || b.LastError.Class != "weeek_unavailable" || !strings.Contains(b.LastError.Message, "HTTP 503") ||
		strings.Contains(b.LastError.Message, "down") {
		t.Fatalf("last_error = %+v: a fixed template with the class and the status, not the message of WEEEK", b.LastError)
	}
	// The snapshot was not read: the names stay as they were.
	if b.ProjectName != "stale project" || b.Mapping[0].ColumnName != "stale todo" {
		t.Fatalf("names changed without a snapshot: %q %+v", b.ProjectName, b.Mapping)
	}
	// Level: an outside fault is a warning, not an event of the error tracker.
	hooked := h.logs.hooked()
	if len(hooked) != 1 || hooked[0].level != log.LevelWarn || !strings.Contains(hooked[0].msg, "class=weeek_unavailable") {
		t.Fatalf("hooked lines = %+v", hooked)
	}
}

func TestPass_AnErrorBeforeTheWholeSnapshotKeepsTheDegradationAndTheUnconfirmedCount(t *testing.T) {
	h := newHarness(t)
	h.seed(binding.Result{
		Degraded:    binding.Replace(binding.Degraded{Rows: []binding.DegradedRow{{State: "done", ColumnID: colDone, Reason: binding.DegradedColumnMissing, Since: t0}}}),
		Unconfirmed: binding.Replace(binding.Unconfirmed{Key: "5001:101:1", Streak: 2}),
	})
	h.w.AddRule(weeektest.Rule{Path: "/tm/boards", Action: weeektest.Respond(500, ``)})
	requireStatus(t, h.pass(h.reconciler()), StatusError)
	b := h.get()
	if b.Degraded == nil || len(b.Degraded.Rows) != 1 {
		t.Fatalf("the degradation was replaced without a whole snapshot: %+v", b.Degraded)
	}
	if b.Unconfirmed == nil || b.Unconfirmed.Streak != 2 {
		t.Fatalf("an error of another class changed the unconfirmed count: %+v", b.Unconfirmed)
	}
}

func TestPass_AnErrorAfterTheWholeSnapshotReplacesTheDegradationAndTheNames(t *testing.T) {
	h := newHarness(t)
	h.steps = Steps{
		P4: func(_ context.Context, p *Pass) error {
			p.Degraded = binding.Degraded{Rows: []binding.DegradedRow{{State: "done", ColumnID: colDone, Reason: binding.DegradedStateMissing, Affected: 2, Since: t0}}}
			return nil
		},
		P6: func(context.Context, *Pass) error { return Native("plan", errors.New("disk")) },
	}
	requireStatus(t, h.pass(h.reconciler()), StatusError)
	b := h.get()
	if b.Degraded == nil || b.Degraded.Rows[0].Affected != 2 {
		t.Fatalf("degraded = %+v", b.Degraded)
	}
	if b.ProjectName != "Project A" {
		t.Fatalf("the names were not applied after a whole snapshot: %q", b.ProjectName)
	}
}

func seedDegraded(h *harness) {
	h.seed(binding.Result{Degraded: binding.Replace(binding.Degraded{
		Rows: []binding.DegradedRow{{State: "done", ColumnID: colDone, Reason: binding.DegradedColumnMissing, Affected: 3, Since: t0}},
	})})
}

func requireDegradedKept(t *testing.T, h *harness) {
	t.Helper()
	b := h.get()
	if b.Degraded == nil || len(b.Degraded.Rows) != 1 || b.Degraded.Rows[0].Affected != 3 ||
		b.Degraded.Rows[0].Reason != binding.DegradedColumnMissing {
		t.Fatalf("the degradation of the record was changed by a pass that did not finish P4: %+v", b.Degraded)
	}
}

func TestPass_AnErrorInsideP4KeepsTheDegradationOfTheRecord(t *testing.T) {
	h := newHarness(t)
	seedDegraded(h)
	h.steps = Steps{P4: func(context.Context, *Pass) error { return Native("list the cards", errors.New("disk")) }}
	rep := h.pass(h.reconciler())
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassNativeBoardFailed)
	requireDegradedKept(t, h)
	// The snapshot was whole, so the names are still refreshed.
	if b := h.get(); b.ProjectName != "Project A" {
		t.Fatalf("names = %q", b.ProjectName)
	}
}

func TestPass_ADeadlineBeforeTheEndOfP4KeepsTheDegradationOfTheRecord(t *testing.T) {
	h := newHarness(t)
	seedDegraded(h)
	h.budget = 500 * time.Millisecond
	h.steps = Steps{P4: func(c context.Context, _ *Pass) error { <-c.Done(); return c.Err() }}
	rep := h.pass(h.reconciler())
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassUnavailable)
	requireDegradedKept(t, h)
}

// The project (or the board of a v1 record) is absent from a successful
// answer: a suspension.
func TestPass_AMissingBoardOrProjectSuspendsTheBindingAndWritesNothing(t *testing.T) {
	for _, c := range []struct {
		name     string
		remove   func(*weeektest.World)
		requests int
		text     string
		class    Class
		reason   binding.SuspendedReason
	}{
		{"board", func(w *weeektest.World) { w.OperatorRemoveBoard(bid) }, 2, textBoardMissing,
			ClassBoardUnavailable, binding.SuspendedBoardUnavailable},
		{"project", func(w *weeektest.World) { w.OperatorRemoveProject(pid) }, 1, textProjectMissing,
			ClassProjectUnavailable, binding.SuspendedProjectUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			c.remove(h.w)
			before := h.fingerprint()
			rep := h.pass(h.reconciler())

			requireStatus(t, rep, StatusSuspended)
			requireClass(t, rep, c.class)
			if !rep.SuspendApplied || rep.Suspension != c.reason {
				t.Fatalf("report = %+v", rep)
			}
			requireNothingWritten(t, h, before)
			if s, _, _ := h.requests(); s != c.requests {
				t.Fatalf("structure requests = %d, want %d (the pass stops at the missing object)", s, c.requests)
			}
			b := h.get()
			if !b.Enabled || b.SuspendedReason != c.reason || b.SuspendedAt.IsZero() {
				t.Fatalf("enabled=%v suspended=%q at %v", b.Enabled, b.SuspendedReason, b.SuspendedAt)
			}
			if b.FailureStreak != 1 || b.LastPass.Outcome != binding.OutcomeError ||
				b.LastError.Class != string(c.class) || b.LastError.Message != c.text {
				t.Fatalf("streak %d, last_pass %+v, last_error %+v", b.FailureStreak, b.LastPass, b.LastError)
			}
			if !b.RetryNotBefore.IsZero() {
				t.Fatalf("a suspended binding has a pause: %v", b.RetryNotBefore)
			}
			if b.ProjectName != "stale project" {
				t.Fatalf("the names changed on a pass without a whole snapshot: %q", b.ProjectName)
			}
			// A suspended binding is not taken again by the scan.
			due, err := h.store.Due(ctx, h.clock.Now().Add(24*time.Hour))
			if err != nil || len(due) != 0 {
				t.Fatalf("due after a suspension: %v %v", due, err)
			}
			if lines := h.logs.hooked(); len(lines) != 1 || lines[0].level != log.LevelWarn ||
				!strings.Contains(lines[0].msg, "outcome=suspended") ||
				!strings.Contains(lines[0].msg, "class="+string(c.class)+" suspended="+string(c.reason)) {
				t.Fatalf("hooked = %+v", lines)
			}
		})
	}
}

func TestPass_AListThatCannotBeReadIsNotASuspension(t *testing.T) {
	// A failure of the call on the list of boards is not "the board is gone".
	h := newHarness(t)
	h.w.AddRule(weeektest.Rule{Path: "/tm/boards", Action: weeektest.Respond(422, `{}`)})
	rep := h.pass(h.reconciler())
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassRequestRejected)
	if b := h.get(); b.SuspendedReason != "" || !b.Enabled {
		t.Fatalf("suspended=%q enabled=%v", b.SuspendedReason, b.Enabled)
	}
}

// A 404 on the board list of the project is the project gone ("проект пропал
// или 404 проекта").
func TestPass_A404OnTheBoardListSuspendsWithProjectUnavailable(t *testing.T) {
	h := newHarness(t)
	h.w.AddRule(weeektest.Rule{Path: "/tm/boards", Action: weeektest.Respond(404, `{}`)})
	rep := h.pass(h.reconciler())
	requireStatus(t, rep, StatusSuspended)
	requireClass(t, rep, ClassProjectUnavailable)
	if b := h.get(); b.SuspendedReason != binding.SuspendedProjectUnavailable || b.LastError.Class != "project_unavailable" {
		t.Fatalf("suspended=%q last_error=%+v", b.SuspendedReason, b.LastError)
	}
}

func TestPass_401WithAnUnchangedTokenSuspendsWithTheTokenReasonAndLeaksNothing(t *testing.T) {
	h := newHarness(t)
	h.w.RevokeToken(h.tok)
	before := h.fingerprint()
	rep := h.pass(h.reconciler())

	requireStatus(t, rep, StatusSuspended)
	requireClass(t, rep, ClassTokenRejected)
	requireNothingWritten(t, h, before)
	b := h.get()
	if b.SuspendedReason != binding.SuspendedToken || !b.Enabled || b.FailureStreak != 1 || !b.RetryNotBefore.IsZero() {
		t.Fatalf("suspended=%q enabled=%v streak=%d retry=%v", b.SuspendedReason, b.Enabled, b.FailureStreak, b.RetryNotBefore)
	}
	if b.LastError.Class != "token_rejected" || b.LastPass.Outcome != binding.OutcomeError {
		t.Fatalf("last_error %+v last_pass %+v", b.LastError, b.LastPass)
	}
	if weeektest.ContainsToken(h.logs.all(), h.tok) || weeektest.ContainsToken(b.LastError.Message, h.tok) {
		t.Fatal("the token is in the log or in the record")
	}
}

func TestPass_401AfterTheTokenWasReplacedIsAnErrorWithoutASuspensionAndWithoutAPause(t *testing.T) {
	h := newHarness(t)
	newTok := weeektest.RandomToken(t)
	h.w.AcceptToken(newTok, "new")
	// The operator saves the new token while the first request is in flight;
	// the old one is refused.
	h.w.AddRule(weeektest.Rule{
		Path: "/tm/projects", Nth: 1, Action: weeektest.Respond(401, `{}`),
		Before: func(*weeektest.World) { h.tm.Replace(t, newTok) },
	})
	rep := h.pass(h.reconciler())
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassTokenRejected)
	b := h.get()
	if b.SuspendedReason != "" || b.FailureStreak != 1 || !b.RetryNotBefore.IsZero() {
		t.Fatalf("suspended=%q streak=%d retry=%v: the next call already carries the new token", b.SuspendedReason, b.FailureStreak, b.RetryNotBefore)
	}
	// The next pass reads with the new token and the series ends.
	h.clock.Advance(3 * time.Minute)
	requireStatus(t, h.pass(h.reconciler()), StatusOK)
	if got := h.get().FailureStreak; got != 0 {
		t.Fatalf("streak after a good pass = %d", got)
	}
}

func TestPass_TheTokenRefusalsMakeNoRequestSetNoPauseAndRepeatAtInfo(t *testing.T) {
	h := newHarness(t)
	if err := h.tm.Delete(ctx); err != nil {
		t.Fatalf("delete token: %v", err)
	}
	r := h.reconciler()
	rep := h.pass(r)
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassTokenNotSet)

	if s, task, write := h.requests(); s+task+write != 0 {
		t.Fatalf("a request left without a token: %d %d %d", s, task, write)
	}
	b := h.get()
	if b.FailureStreak != 1 || !b.RetryNotBefore.IsZero() || b.SuspendedReason != "" || !b.Enabled {
		t.Fatalf("streak %d retry %v suspended %q: the series grows, the pause is not set, the operator fixes it", b.FailureStreak, b.RetryNotBefore, b.SuspendedReason)
	}
	if b.LastError.Class != "token_not_set" {
		t.Fatalf("last_error = %+v", b.LastError)
	}
	// The first line is a warning that reaches the tracker as a breadcrumb.
	if hooked := h.logs.hooked(); len(hooked) != 1 || hooked[0].level != log.LevelWarn {
		t.Fatalf("hooked = %+v", hooked)
	}

	// The repetition of the same class without a request is Info with `repeat`,
	// and still no pause: the pass goes again at the ordinary term.
	h.clock.Advance(3 * time.Minute)
	h.pass(r)
	if got := h.logs.hooked(); len(got) != 1 {
		t.Fatalf("a repetition without a request reached the tracker: %+v", got)
	}
	lines := h.logs.passLines()
	if last := lines[len(lines)-1]; !strings.Contains(last, "repeat=2") || !strings.Contains(last, "class=token_not_set") {
		t.Fatalf("the repetition line = %s", last)
	}
	if b := h.get(); b.FailureStreak != 2 || !b.RetryNotBefore.IsZero() {
		t.Fatalf("streak %d retry %v", b.FailureStreak, b.RetryNotBefore)
	}
}

func TestPass_ANativeBoardThatCannotBeReadEndsThePassBeforeWEEEKIsTouched(t *testing.T) {
	h := newHarness(t)
	h.native = failBoard{h.board}
	before := h.fingerprint()
	rep := h.pass(h.reconciler())

	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassNativeBoardFailed)
	if h.built != 0 {
		t.Fatalf("a client was created for a dead native board")
	}
	if s, task, write := h.requests(); s+task+write != 0 {
		t.Fatalf("%d requests went to WEEEK before the declaration was read", s+task+write)
	}
	if h.fingerprint() != before {
		t.Fatal("the native board changed")
	}
	b := h.get()
	if b.LastError.Class != "native_board_failed" || b.LastError.Message != textNativeBoard ||
		strings.Contains(b.LastError.Message, "secret") {
		t.Fatalf("last_error = %+v: a fixed text, the cause stays in the log", b.LastError)
	}
	if b.FailureStreak != 1 || !b.RetryNotBefore.IsZero() || b.SuspendedReason != "" || !b.Enabled {
		t.Fatalf("streak %d retry %v suspended %q", b.FailureStreak, b.RetryNotBefore, b.SuspendedReason)
	}
	// An own failure is a defect: Error level, with the cause in the line.
	hooked := h.logs.hooked()
	if len(hooked) != 1 || hooked[0].level != log.LevelError || !strings.Contains(hooked[0].msg, "/secret/path/board.json") {
		t.Fatalf("hooked = %+v", hooked)
	}
}

func TestPass_ANativeFailureAfterRequestsWentGetsThePauseOfTheSeries(t *testing.T) {
	h := newHarness(t)
	h.seedErrors(1)
	h.steps = Steps{P4: func(context.Context, *Pass) error { return Native("list the cards", errors.New("disk")) }}
	rep := h.pass(h.reconciler())
	requireClass(t, rep, ClassNativeBoardFailed)
	b := h.get()
	// n = 2: the pause is M + 2·I; M is the moment of the claim.
	if want := b.LastSyncedAt.Add(2 * 120 * time.Second); !b.RetryNotBefore.Equal(want) {
		t.Fatalf("retry_not_before = %v, want %v", b.RetryNotBefore, want)
	}
}

func TestPass_APanicInAStepIsAnInternalErrorOfThisPassOnly(t *testing.T) {
	h := newHarness(t)
	reached := false
	h.steps = Steps{
		P6: func(context.Context, *Pass) error { panic("boom: nil card") },
		P7: func(context.Context, *Pass) error { reached = true; return nil },
	}
	r := h.reconciler()
	rep := h.pass(r)

	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassInternal)
	if reached {
		t.Fatal("a step ran after the panic")
	}
	b := h.get()
	if b.LastError.Class != "internal_error" || b.LastError.Message != textInternal || strings.Contains(b.LastError.Message, "boom") {
		t.Fatalf("last_error = %+v", b.LastError)
	}
	if b.FailureStreak != 1 || b.SuspendedReason != "" || !b.Enabled || b.LastPass.Outcome != binding.OutcomeError {
		t.Fatalf("the binding after a panic: %+v", b)
	}
	// The event: an Error line with the panic and the stack reaches the hook.
	found := false
	for _, l := range h.logs.hooked() {
		if l.level == log.LevelError && strings.Contains(l.msg, "panic in step P6") && strings.Contains(l.msg, "boom: nil card") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no event of the panic: %+v", h.logs.hooked())
	}
	// Nothing is left behind: the next pass, over the same Reconciler, goes.
	h.steps = Steps{}
	h.clock.Advance(3 * time.Minute)
	requireStatus(t, h.pass(h.reconciler()), StatusOK)
}

func TestPass_APanicInTheReadOfTheDeclarationIsCaughtToo(t *testing.T) {
	h := newHarness(t)
	h.native = panicBoard{h.board}
	rep := h.pass(h.reconciler())
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassInternal)
	if h.built != 0 {
		t.Fatal("WEEEK was touched after a panic in P2")
	}
}

func TestPass_AnInvalidCeilingOfThePauseEndsThePassWithoutARequest(t *testing.T) {
	for _, v := range []string{"abc", "0", "-1", "315360001", "1.5", "30m"} {
		t.Run(v, func(t *testing.T) {
			h := newHarness(t)
			h.env[EnvRetryMaxPause] = v
			rep := h.pass(h.reconciler())
			requireStatus(t, rep, StatusError)
			requireClass(t, rep, ClassMisconfigured)
			if h.built != 0 {
				t.Fatal("a client was created")
			}
			if s, task, write := h.requests(); s+task+write != 0 {
				t.Fatal("a request went to WEEEK")
			}
			b := h.get()
			if !strings.Contains(b.LastError.Message, EnvRetryMaxPause) || !b.RetryNotBefore.IsZero() || b.SuspendedReason != "" {
				t.Fatalf("last_error %+v retry %v suspended %q", b.LastError, b.RetryNotBefore, b.SuspendedReason)
			}
		})
	}
}

func TestPass_AClaimThatIsNotAClaimIsRefused(t *testing.T) {
	h := newHarness(t)
	r := h.reconciler()
	for name, rec := range map[string]binding.Binding{
		"no owner":     func() binding.Binding { b := h.get(); b.LastSyncedAt = t0; return b }(),
		"no watermark": func() binding.Binding { b := h.get(); b.SyncLeaseOwner = "x"; return b }(),
	} {
		if rep := r.Run(ctx, rec); rep.Status != StatusStoreFailed || rep.Err == nil {
			t.Errorf("%s: report %+v", name, rep)
		}
	}
}
