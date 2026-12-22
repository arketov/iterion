package reconcile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П, the outcome of a pass of v2: the four levels of failure, the
// failure list, the answer 429, the suspensions, the comment cursor and the
// lease (architecture spec, "Отказы и исход прохода", "Здоровье привязки",
// "Срок прохода и аренда").

const (
	bid2 = int64(21)
	bid3 = int64(22)
)

// addBoards gives the project of the harness two more boards with one open
// task each.
func addBoards(h *harness) {
	for i, board := range []int64{bid2, bid3} {
		col := int64(110 + 10*i)
		h.w.AddBoard(weeektest.BoardSpec{ID: board, ProjectID: pid, Name: fmt.Sprintf("Board %d", board)})
		h.w.AddColumn(weeektest.ColumnSpec{ID: col, BoardID: board, Name: "Todo"})
		h.w.AddTask(weeektest.TaskSpec{ID: int64(6001 + i), Title: "Task", Places: []weeektest.Place{{Board: board, Column: col}}})
	}
}

// makeV2 turns the binding of the harness into a v2 record: no board, the
// settings of the change applied, enabled.
func (h *harness) makeV2(change func(*binding.Settings)) {
	h.t.Helper()
	s := binding.Settings{ProjectID: pid, IntervalSeconds: 120}
	if change != nil {
		change(&s)
	}
	if _, err := h.store.UpdateSettings(ctx, teamKey, s); err != nil {
		h.t.Fatalf("make a v2 record: %v", err)
	}
	if b := h.get(); b.BoardID != 0 || len(b.Mapping) != 0 {
		h.t.Fatalf("not a v2 record: %+v", b)
	}
}

// observe is a step that keeps what the pass held when it ran.
func observe(into **Pass) StepFunc {
	return func(_ context.Context, p *Pass) error { *into = p; return nil }
}

// loggedPaths are the paths of the requests of the fake server, in order.
func (h *harness) loggedPaths() []string {
	var out []string
	for _, e := range h.w.Log() {
		out = append(out, e.Path)
	}
	return out
}

func (h *harness) failureLines() []string {
	var out []string
	for _, l := range h.logs.hooked() {
		if strings.HasPrefix(l.msg, "weeek sync: failure ") {
			if l.level != log.LevelWarn {
				h.t.Errorf("an item line at %v: %s", l.level, l.msg)
			}
			out = append(out, l.msg)
		}
	}
	return out
}

// НФТ-7.1, НФТ-7.2: one of three boards answers 500; the other two are read,
// the pass is `partial` with the title of the board, neither the series nor the
// pause grows, and the next pass reads the board.
func TestOutcome_ABoardThatCannotBeReadMakesThePassPartialAndTheNextPassReadsIt(t *testing.T) {
	h := newHarness(t)
	addBoards(h)
	h.makeV2(nil)
	h.seedErrors(1)
	rules := h.w.FailBoard(bid2, weeektest.Respond(500, `{"success":false,"message":"boom"}`))
	var p *Pass
	h.steps = Steps{P5: observe(&p)}
	r := h.reconciler()
	rep := h.pass(r)

	requireStatus(t, rep, StatusPartial)
	read := map[int64]bool{}
	for _, b := range p.Project.Boards {
		read[b.Board.ID] = b.Read
	}
	if !read[bid] || read[bid2] || !read[bid3] {
		t.Fatalf("boards read = %v", read)
	}
	b := h.get()
	lp := b.LastPass
	if lp.Outcome != binding.OutcomePartial || len(lp.Failures) != 1 {
		t.Fatalf("last_pass = %+v", lp)
	}
	want := binding.Failure{Kind: binding.FailureBoard, Operation: OpReadBoardColumns, Class: "weeek_unavailable",
		Message: "WEEEK: WEEEK is unavailable (GET /tm/board-columns, HTTP 500)", BoardTitle: "Board 21"}
	if lp.Failures[0] != want {
		t.Fatalf("item = %+v, want %+v", lp.Failures[0], want)
	}
	if lp.Counters.Errors != 0 {
		t.Fatalf("errors = %d: a board is not a card", lp.Counters.Errors)
	}
	if b.FailureStreak != 0 || !b.RetryNotBefore.IsZero() || b.SuspendedReason != "" || b.LastError == nil {
		t.Fatalf("streak %d retry %v suspended %q last_error %+v: partial zeroes the series, sets no pause, keeps the error",
			b.FailureStreak, b.RetryNotBefore, b.SuspendedReason, b.LastError)
	}
	if lines := h.failureLines(); len(lines) != 1 || !strings.Contains(lines[0], `board="Board 21"`) {
		t.Fatalf("item lines = %q", lines)
	}
	if line := h.logs.passLines(); !strings.Contains(line[len(line)-1], "outcome=partial boards=2/3") ||
		!strings.Contains(line[len(line)-1], "failed=1") {
		t.Fatalf("pass line = %s", line[len(line)-1])
	}

	for _, rule := range rules {
		h.w.CancelRule(rule)
	}
	h.clock.Advance(3 * time.Minute)
	requireStatus(t, h.pass(r), StatusOK)
	if lp := h.get().LastPass; lp.Outcome != binding.OutcomeOK || len(lp.Failures) != 0 {
		t.Fatalf("the pass after: %+v", lp)
	}
	for _, board := range p.Project.Boards {
		if !board.Read {
			t.Fatalf("board %d was not read by the next pass", board.Board.ID)
		}
	}
}

// ОВ-2.5, ОВ-9.1: every board fails; `partial` with one item per board and no
// pause.
func TestOutcome_EveryBoardUnreadIsPartialWithAnItemPerBoardAndNoPause(t *testing.T) {
	h := newHarness(t)
	addBoards(h)
	h.makeV2(nil)
	for _, board := range []int64{bid, bid2, bid3} {
		h.w.FailBoard(board, weeektest.Respond(500, ""))
	}
	rep := h.pass(h.reconciler())
	requireStatus(t, rep, StatusPartial)
	b := h.get()
	if len(b.LastPass.Failures) != 3 {
		t.Fatalf("failures = %+v", b.LastPass.Failures)
	}
	titles := map[string]bool{}
	for _, f := range b.LastPass.Failures {
		titles[f.BoardTitle] = f.Kind == binding.FailureBoard
	}
	if !titles["Board A"] || !titles["Board 21"] || !titles["Board 22"] {
		t.Fatalf("titles = %v", titles)
	}
	if b.FailureStreak != 0 || !b.RetryNotBefore.IsZero() {
		t.Fatalf("streak %d retry %v", b.FailureStreak, b.RetryNotBefore)
	}
}

// A v1 record whose own board cannot be read: its steps decide nothing about
// it, and the degradation of the record stays.
func TestOutcome_AV1RecordWithItsBoardUnreadRunsNoV1StepAndKeepsItsDegradation(t *testing.T) {
	h := newHarness(t)
	seedDegraded(h)
	h.clock.Advance(3 * time.Minute)
	h.w.FailBoard(bid, weeektest.Respond(503, ""))
	h.steps = PassSteps()
	before := h.fingerprint()
	rep := h.pass(h.reconciler())

	requireStatus(t, rep, StatusPartial)
	requireNothingWritten(t, h, before)
	requireDegradedKept(t, h)
}

// A v2 record with a board unread: the degradation is not recomputed; with
// every board read it is, and the skips stay until a status step went over
// every card.
func TestOutcome_TheDegradationIsReplacedOnlyByAWholeReadAndTheSkipsOnlyByAWholeStatus(t *testing.T) {
	h := newHarness(t)
	addBoards(h)
	h.makeV2(nil)
	skip := binding.DegradedSkip{TaskID: 5001, ColumnName: "Todo", Reason: binding.SkipColumnAbsent}
	h.seed(binding.Result{Degraded: binding.Replace(binding.Degraded{Skips: []binding.DegradedSkip{skip}})})
	h.clock.Advance(time.Hour)
	whole := false
	h.steps = Steps{
		P4: func(_ context.Context, p *Pass) error { p.Degraded = binding.Degraded{}; return nil },
		P8: func(_ context.Context, p *Pass) error { p.SkipsDone = whole; return nil },
	}
	skips := func() int {
		if d := h.get().Degraded; d != nil {
			return len(d.Skips)
		}
		return 0
	}

	rules := h.w.FailBoard(bid3, weeektest.Respond(500, ""))
	whole = true
	requireStatus(t, h.pass(h.reconciler()), StatusPartial)
	if skips() != 1 {
		t.Fatalf("a board unread replaced the degradation: %+v", h.get().Degraded)
	}
	for _, rule := range rules {
		h.w.CancelRule(rule)
	}

	whole = false
	h.clock.Advance(time.Hour)
	requireStatus(t, h.pass(h.reconciler()), StatusOK)
	if skips() != 1 {
		t.Fatalf("a status step that did not finish dropped the skips: %+v", h.get().Degraded)
	}

	whole = true
	h.clock.Advance(time.Hour)
	requireStatus(t, h.pass(h.reconciler()), StatusOK)
	if skips() != 0 {
		t.Fatalf("a whole status kept old skips: %+v", h.get().Degraded)
	}
}

// The tags are asked for only with a tag map; a list that cannot be read is an
// item `resource`, and the names of the tags stay.
func TestOutcome_TagsThatCannotBeReadAreAResourceItem(t *testing.T) {
	h := newHarness(t)
	h.makeV2(func(s *binding.Settings) { s.TagMap = []binding.TagRow{{TagID: 31, Label: "bug"}} })
	h.w.AddTag(weeektest.TagSpec{ID: 31, Title: "Bug"})
	rule := h.w.AddRule(weeektest.Rule{Path: "/ws/tags", Action: weeektest.Respond(500, "")})
	r := h.reconciler()
	rep := h.pass(r)

	requireStatus(t, rep, StatusPartial)
	b := h.get()
	if f := b.LastPass.Failures; len(f) != 1 || f[0].Kind != binding.FailureResource || f[0].Operation != OpReadTags ||
		f[0].TaskID != 0 || f[0].BoardTitle != "" {
		t.Fatalf("failures = %+v", f)
	}
	if line := h.logs.passLines(); !strings.Contains(line[0], "tags=unread") {
		t.Fatalf("line = %s", line[0])
	}

	h.w.CancelRule(rule)
	h.clock.Advance(3 * time.Minute)
	requireStatus(t, h.pass(r), StatusOK)
	if b := h.get(); b.TagMap[0].TagTitle != "Bug" {
		t.Fatalf("tag_map = %+v: the title is refreshed from the tags read", b.TagMap)
	}
	if line := h.logs.passLines(); !strings.Contains(line[1], "tags=read") {
		t.Fatalf("line = %s", line[1])
	}
}

// НФТ-4: after a 429 on any read of the pass no further request is made, the
// pass is an error `rate_limited`, the binding stays on and is not taken before
// the hint.
func TestOutcome_429OnAnyReadStopsTheRequestsAndPausesUntilTheHint(t *testing.T) {
	for _, path := range []string{"/tm/projects", "/tm/boards", "/tm/board-columns", "/tm/tasks", "/ws/tags"} {
		t.Run(path, func(t *testing.T) {
			h := newHarness(t)
			addBoards(h)
			h.makeV2(func(s *binding.Settings) { s.TagMap = []binding.TagRow{{TagID: 31, Label: "bug"}} })
			h.w.AddRule(weeektest.Rule{Path: path, Nth: 1, Action: weeektest.Respond(429, ``, "Retry-After", "900")})
			ran := false
			h.steps = Steps{P4: func(context.Context, *Pass) error { ran = true; return nil }}
			rep := h.pass(h.reconciler())

			requireStatus(t, rep, StatusError)
			requireClass(t, rep, ClassRateLimited)
			paths := h.loggedPaths()
			if paths[len(paths)-1] != path {
				t.Fatalf("a request went after the 429: %v", paths)
			}
			if ran {
				t.Fatal("a step ran after the 429")
			}
			b := h.get()
			if b.SuspendedReason != "" || !b.Enabled || b.LastPass.Outcome != binding.OutcomeError || len(b.LastPass.Failures) != 0 {
				t.Fatalf("binding = %+v", b)
			}
			if b.RetryNotBefore.Before(t0.Add(900 * time.Second)) {
				t.Fatalf("retry_not_before = %v, earlier than the hint", b.RetryNotBefore)
			}
		})
	}
}

// A step that goes on past a 429 does not make the pass succeed: the client
// stopped, so the pass ends `rate_limited`.
func TestOutcome_A429TheStepWentOnPastStillEndsThePass(t *testing.T) {
	h := newHarness(t)
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/comments", Action: weeektest.Respond(429, ``, "Retry-After", "700")})
	next := false
	h.steps = Steps{
		Labels: func(c context.Context, p *Pass) error {
			_, _ = p.WEEEK.Comments(c, 5001)
			return nil
		},
		Comments: func(context.Context, *Pass) error { next = true; return nil },
	}
	rep := h.pass(h.reconciler())
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassRateLimited)
	if next {
		t.Fatal("a step ran after the 429")
	}
	if b := h.get(); !b.RetryNotBefore.Equal(t0.Add(700 * time.Second)) {
		t.Fatalf("retry_not_before = %v", b.RetryNotBefore)
	}
}

// НФТ-7.4: a 401 on any request of the pass suspends the binding with the
// reason `token`.
func TestOutcome_401OnAnyRequestSuspendsWithTheTokenReason(t *testing.T) {
	comments := Steps{Comments: func(c context.Context, p *Pass) error {
		_, err := p.WEEEK.Comments(c, 5001)
		return p.Fail(binding.FailureComments, OpReadComments, 5001, err)
	}}
	for _, c := range []struct {
		path  string
		steps Steps
	}{
		{path: "/tm/projects"}, {path: "/tm/boards"}, {path: "/tm/board-columns"}, {path: "/tm/tasks"},
		{path: "/ws/tags"}, {path: "/tm/tasks/{id}/comments", steps: comments},
	} {
		t.Run(c.path, func(t *testing.T) {
			h := newHarness(t)
			h.makeV2(func(s *binding.Settings) { s.TagMap = []binding.TagRow{{TagID: 31, Label: "bug"}} })
			h.w.AddRule(weeektest.Rule{Path: c.path, Action: weeektest.Respond(401, `{}`)})
			h.steps = c.steps
			rep := h.pass(h.reconciler())

			requireStatus(t, rep, StatusSuspended)
			requireClass(t, rep, ClassTokenRejected)
			b := h.get()
			if b.SuspendedReason != binding.SuspendedToken || b.LastPass.Outcome != binding.OutcomeError || !b.RetryNotBefore.IsZero() {
				t.Fatalf("suspended=%q last_pass=%+v retry=%v", b.SuspendedReason, b.LastPass, b.RetryNotBefore)
			}
		})
	}
}

// A 403 on a list behind which no board is takes down the binding; on one
// board it is a failure of the board.
func TestOutcome_403OnAListSuspendsAndOnABoardIsAFailureOfTheBoard(t *testing.T) {
	for _, c := range []struct {
		path      string
		suspended bool
	}{
		{"/tm/projects", true}, {"/tm/boards", true}, {"/ws/tags", true}, {"/tm/board-columns", false}, {"/tm/tasks", false},
	} {
		t.Run(c.path, func(t *testing.T) {
			h := newHarness(t)
			h.makeV2(func(s *binding.Settings) { s.TagMap = []binding.TagRow{{TagID: 31, Label: "bug"}} })
			h.w.AddRule(weeektest.Rule{Path: c.path, Action: weeektest.Respond(403, `{}`)})
			rep := h.pass(h.reconciler())
			b := h.get()
			if c.suspended {
				requireStatus(t, rep, StatusSuspended)
				requireClass(t, rep, ClassForbidden)
				if b.SuspendedReason != binding.SuspendedToken || b.LastError.Class != "forbidden" {
					t.Fatalf("suspended=%q last_error=%+v", b.SuspendedReason, b.LastError)
				}
				return
			}
			requireStatus(t, rep, StatusPartial)
			if b.SuspendedReason != "" || len(b.LastPass.Failures) != 1 || b.LastPass.Failures[0].Class != "forbidden" {
				t.Fatalf("suspended=%q failures=%+v", b.SuspendedReason, b.LastPass.Failures)
			}
		})
	}
}

// "Ошибка, частично, ошибка" is a series of 1, not 2; the partial pass keeps
// the error and sets no pause.
func TestOutcome_ErrorPartialErrorGivesASeriesOfOne(t *testing.T) {
	h := newHarness(t)
	addBoards(h)
	h.makeV2(nil)
	r := h.reconciler()
	outage := h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(503, "")})
	requireStatus(t, h.pass(r), StatusError)
	h.w.CancelRule(outage)

	rules := h.w.FailBoard(bid2, weeektest.Respond(500, ""))
	h.clock.Advance(time.Hour)
	requireStatus(t, h.pass(r), StatusPartial)
	if b := h.get(); b.FailureStreak != 0 || !b.RetryNotBefore.IsZero() {
		t.Fatalf("partial: streak %d retry %v", b.FailureStreak, b.RetryNotBefore)
	}
	for _, rule := range rules {
		h.w.CancelRule(rule)
	}

	h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(503, "")})
	h.clock.Advance(time.Hour)
	requireStatus(t, h.pass(r), StatusError)
	if got := h.get().FailureStreak; got != 1 {
		t.Fatalf("series = %d, want 1", got)
	}
	if lp := h.get().LastPass; len(lp.Failures) != 0 {
		t.Fatalf("an error keeps a failure list: %+v", lp.Failures)
	}
}

// The items the steps record: one per task, step and operation; `errors`
// counts the tasks and the comments; the pass is `partial` and only a warning.
func TestOutcome_TheFailuresOfTheStepsMakeThePassPartialAndCountAsErrors(t *testing.T) {
	h := newHarness(t)
	notFound := func(id int64) error {
		return &client.Error{Class: client.ClassNotFound, Call: "GET /tm/tasks/x/comments", Status: 404, TaskID: id, Level: client.LevelTask}
	}
	h.steps = Steps{
		P8: func(_ context.Context, p *Pass) error {
			for _, id := range []int64{5001, 5001, 5002} {
				if err := p.Fail(binding.FailureTask, OpMoveColumn, id, notFound(id)); err != nil {
					return err
				}
			}
			return nil
		},
		Comments: func(_ context.Context, p *Pass) error {
			return p.Fail(binding.FailureComments, OpReadComments, 5001, notFound(5001))
		},
	}
	rep := h.pass(h.reconciler())

	requireStatus(t, rep, StatusPartial)
	b := h.get()
	if len(b.LastPass.Failures) != 3 || b.LastPass.Counters.Errors != 3 || rep.Stats.Errors != 3 {
		t.Fatalf("failures %+v errors %d", b.LastPass.Failures, b.LastPass.Counters.Errors)
	}
	if got := len(h.failureLines()); got != 3 {
		t.Fatalf("%d item lines", got)
	}
	for _, l := range h.logs.hooked() {
		if l.level != log.LevelWarn {
			t.Fatalf("a partial pass logged at %v: %s", l.level, l.msg)
		}
	}
}

func TestOutcome_NoMoreThanTwentyItemLinesAndTheRestAsANumber(t *testing.T) {
	h := newHarness(t)
	h.steps = Steps{P8: func(_ context.Context, p *Pass) error {
		for id := int64(1); id <= 25; id++ {
			e := &client.Error{Class: client.ClassNotFound, Status: 404, TaskID: id, Level: client.LevelTask}
			if err := p.Fail(binding.FailureTask, OpConfirmTask, id, e); err != nil {
				return err
			}
		}
		return nil
	}}
	requireStatus(t, h.pass(h.reconciler()), StatusPartial)
	if got := len(h.failureLines()); got != maxFailureLines {
		t.Fatalf("%d item lines, want %d", got, maxFailureLines)
	}
	if line := h.logs.passLines(); !strings.Contains(line[0], "failed=25 ") {
		t.Fatalf("line = %s", line[0])
	}
	if n := len(h.get().LastPass.Failures); n != 25 {
		t.Fatalf("the record holds %d items: no limit on the list", n)
	}
}

// A closed contract gate is one item `capability`; the calls it refused add no
// item of a task.
func TestOutcome_AClosedGateIsOneCapabilityItem(t *testing.T) {
	h := newHarness(t)
	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/comments", Action: weeektest.Respond(404, `{}`)})
	h.steps = Steps{Comments: func(c context.Context, p *Pass) error {
		for _, id := range []int64{5001, 5002, 5003, 5004} {
			_, err := p.WEEEK.Comments(c, id)
			if err := p.Fail(binding.FailureComments, OpReadComments, id, err); err != nil {
				return err
			}
		}
		return nil
	}}
	rep := h.pass(h.reconciler())

	requireStatus(t, rep, StatusPartial)
	var kinds []string
	for _, f := range h.get().LastPass.Failures {
		kinds = append(kinds, fmt.Sprintf("%s:%s:%d", f.Kind, f.Operation, f.TaskID))
	}
	want := "[comments:read_comments:5001 capability:read_comments:0 comments:read_comments:5002]"
	if fmt.Sprint(kinds) != want {
		t.Fatalf("items = %v, want %v", kinds, want)
	}
	if rep.Requests.Comments != 2 {
		t.Fatalf("%d comment requests: the closed gate sends none", rep.Requests.Comments)
	}
	if got := h.get().LastPass.Counters.Errors; got != 2 {
		t.Fatalf("errors = %d", got)
	}
}

// Fail hands back an error that ends the pass, and records nothing of it.
func TestOutcome_FailReturnsTheErrorsThatEndThePass(t *testing.T) {
	p := &Pass{}
	for name, err := range map[string]error{
		"binding level": &client.Error{Class: client.ClassTokenRejected, Level: client.LevelBinding},
		"pass level":    &client.Error{Class: client.ClassRateLimited, Level: client.LevelPass},
		"native board":  Native("write a card", errors.New("disk")),
		"deadline":      context.DeadlineExceeded,
		"cancelled":     context.Canceled,
	} {
		if got := p.Fail(binding.FailureTask, OpWriteCardLink, 5001, err); !errors.Is(got, err) {
			t.Errorf("%s: %v", name, got)
		}
	}
	if len(p.Failures) != 0 {
		t.Fatalf("failures = %+v", p.Failures)
	}
	if err := p.Fail(binding.FailureTask, OpWriteCardLink, 5001, nil); err != nil || len(p.Failures) != 0 {
		t.Fatalf("nil: %v %+v", err, p.Failures)
	}
}

// Every record "undelivered" is its own item.
func TestOutcome_UndeliveredRecordsAreNeverFolded(t *testing.T) {
	p := &Pass{}
	for range 2 {
		p.AddFailure(binding.Failure{Kind: binding.FailureComments, Operation: OpUndelivered, Class: "not_found", Message: "m", TaskID: 7})
	}
	if len(p.Failures) != 2 {
		t.Fatalf("failures = %+v", p.Failures)
	}
}

// The cursor of the comment walk: carried by a pass that did not reach the
// step or suspended, written by the step, cleared when both directions are off.
func TestOutcome_TheCommentCursorIsCarriedWrittenAndCleared(t *testing.T) {
	h := newHarness(t)
	h.makeV2(func(s *binding.Settings) { s.CommentsFromWeeek = true })
	h.seed(binding.Result{LastPass: binding.LastPass{Outcome: binding.OutcomeOK, CommentCursor: 5002}})
	cursor := func() int64 { return h.get().LastPass.CommentCursor }
	next := func(steps Steps) {
		h.clock.Advance(time.Hour)
		h.steps = steps
		h.pass(h.reconciler())
	}

	next(Steps{})
	if cursor() != 5002 {
		t.Fatalf("a pass without the step: cursor %d", cursor())
	}
	outage := h.w.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(503, "")})
	next(Steps{})
	if cursor() != 5002 {
		t.Fatalf("an error before the step: cursor %d", cursor())
	}
	h.w.CancelRule(outage)

	var saw int64
	next(Steps{Comments: func(_ context.Context, p *Pass) error {
		saw, p.CommentCursor = p.CommentCursor, 5003
		return nil
	}})
	if saw != 5002 || cursor() != 5003 {
		t.Fatalf("the step saw %d and left %d", saw, cursor())
	}
	if line := h.logs.passLines(); !strings.Contains(line[len(line)-1], " cursor=5003 ") {
		t.Fatalf("line = %s", line[len(line)-1])
	}

	h.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/comments", Action: weeektest.Respond(401, `{}`)})
	next(Steps{Comments: func(c context.Context, p *Pass) error {
		p.CommentCursor = 5001
		_, err := p.WEEEK.Comments(c, 5001)
		return err
	}})
	if got := h.get(); got.SuspendedReason != binding.SuspendedToken || cursor() != 5003 {
		t.Fatalf("a suspension moved the cursor: %q %d", got.SuspendedReason, cursor())
	}

	h.makeV2(nil)
	if _, err := h.store.Disable(ctx, teamKey); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Enable(ctx, teamKey); err != nil {
		t.Fatal(err)
	}
	next(Steps{})
	if cursor() != 0 {
		t.Fatalf("both directions off: cursor %d", cursor())
	}
}

func TestParsePassLease(t *testing.T) {
	for _, c := range []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"", 5 * time.Minute, true},
		{"  ", 5 * time.Minute, true},
		{"120", 2 * time.Minute, true},
		{"86400", 24 * time.Hour, true},
		{"119", 5 * time.Minute, false},
		{"86401", 5 * time.Minute, false},
		{"0", 5 * time.Minute, false},
		{"-300", 5 * time.Minute, false},
		{"300s", 5 * time.Minute, false},
		{"1.5", 5 * time.Minute, false},
	} {
		if d, ok := ParsePassLease(c.in); d != c.want || ok != c.ok {
			t.Errorf("%q: %v %v, want %v %v", c.in, d, ok, c.want, c.ok)
		}
	}
}

// The deadline of a pass is its claim plus the length of the lease it was
// claimed with, minus 60 seconds.
func TestOutcome_TheDeadlineFollowsTheLeaseOfTheClaim(t *testing.T) {
	for _, lease := range []time.Duration{2 * time.Minute, 10 * time.Minute} {
		h := newHarness(t)
		var p *Pass
		h.steps = Steps{P4: observe(&p)}
		cur := h.get()
		claimed, ok, err := h.store.Claim(ctx, teamKey, cur.LastSyncedAt, t0, "replica-a", lease)
		if err != nil || !ok {
			t.Fatalf("claim: %v %v", ok, err)
		}
		requireStatus(t, h.reconciler().Run(ctx, claimed), StatusOK)
		if want := t0.Add(lease - time.Minute); !p.Deadline.Equal(want) {
			t.Fatalf("lease %v: deadline %v, want %v", lease, p.Deadline, want)
		}
	}
}

func TestOutcome_AWrongLeaseVariableEndsThePassWithoutARequestOrAPause(t *testing.T) {
	for _, v := range []string{"abc", "119", "86401"} {
		t.Run(v, func(t *testing.T) {
			h := newHarness(t)
			h.env[EnvPassLease] = v
			rep := h.pass(h.reconciler())
			requireStatus(t, rep, StatusError)
			requireClass(t, rep, ClassMisconfigured)
			if h.built != 0 || len(h.w.Log()) != 0 {
				t.Fatalf("a request went: clients %d", h.built)
			}
			b := h.get()
			if !strings.Contains(b.LastError.Message, EnvPassLease) || !b.RetryNotBefore.IsZero() || b.SuspendedReason != "" {
				t.Fatalf("last_error %+v retry %v suspended %q", b.LastError, b.RetryNotBefore, b.SuspendedReason)
			}
		})
	}
}

// --- the failures of iterion's own store ------------------------------------

// flakyStore fails the writes it is told to.
type flakyStore struct {
	binding.Store
	suspend, result error
}

func (s flakyStore) Suspend(c context.Context, key string, ref binding.PassRef, reason binding.SuspendedReason, at time.Time) (bool, error) {
	if s.suspend != nil {
		return false, s.suspend
	}
	return s.Store.Suspend(c, key, ref, reason, at)
}

func (s flakyStore) RecordResult(c context.Context, key string, ref binding.PassRef, res binding.Result) error {
	if s.result != nil {
		return s.result
	}
	return s.Store.RecordResult(c, key, ref, res)
}

func (h *harness) reconcilerOver(store binding.Store) *Reconciler {
	h.t.Helper()
	r := h.reconciler()
	r.store = store
	return r
}

// A result the store refuses leaves the earlier one; the line says so and the
// lease is the worker's to release.
func TestOutcome_AResultTheStoreRefusesKeepsTheEarlierOne(t *testing.T) {
	h := newHarness(t)
	h.seed(binding.Result{LastPass: binding.LastPass{Outcome: binding.OutcomeOK, Counters: binding.Counters{Created: 4}}})
	h.clock.Advance(time.Hour)
	rep := h.pass(h.reconcilerOver(flakyStore{Store: h.store, result: errors.New("the document is too large")}))

	requireStatus(t, rep, StatusStoreFailed)
	if rep.Recorded || rep.Err == nil {
		t.Fatalf("report = %+v", rep)
	}
	if lp := h.get().LastPass; lp.Counters.Created != 4 {
		t.Fatalf("last_pass = %+v", lp)
	}
	if line := h.logs.passLines(); !strings.Contains(line[len(line)-1], "result=not_recorded(store_failed)") {
		t.Fatalf("line = %s", line[len(line)-1])
	}
}

func TestOutcome_ASuspensionTheStoreRefusesStillRecordsTheResult(t *testing.T) {
	h := newHarness(t)
	h.w.RevokeToken(h.tok)
	rep := h.pass(h.reconcilerOver(flakyStore{Store: h.store, suspend: errors.New("disk")}))

	requireStatus(t, rep, StatusError)
	b := h.get()
	if rep.SuspendApplied || b.SuspendedReason != "" || b.LastPass.Outcome != binding.OutcomeError || b.LastError.Class != "token_rejected" {
		t.Fatalf("report %+v binding %+v", rep, b)
	}
}
