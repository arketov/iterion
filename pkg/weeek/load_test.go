package weeek

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/reconcile"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// The load test of НФТ-7 (testing spec, "Нагрузочный тест НФТ-7"): a pass over
// a board of 1000 tasks, with the fake WEEEK answering after a real 200 ms
// per request, finishes within 120 seconds. The real worker and the real pass
// run over the real local store of the native board (the store that creates
// the 1000 cards, not a stand-in) and the real binding file. The measure runs
// from the entry into the pass (the claim) to the write of its result, on the
// real monotonic clock of the test; the controlled clock of the worker does not
// touch it and the delay of the server is in it. The 120 seconds guard a
// regression of the kind "the requests became parallel-waiting or quadratic",
// not the precision of the estimate (the load margins page of the repository
// says how to revise it, not to widen it blindly).
//
// Skipped under -short; under the race detector it runs with the same limit.

const (
	loadTasks     = 1000
	loadDelay     = 200 * time.Millisecond
	loadLimit     = 120 * time.Second
	loadFirstTask = int64(7001)
	colDoing      = int64(102)
)

// newLoad is the local world with a board of 1000 open tasks in the first
// column, a third column, a rule that imports the first one into backlog and a
// map of backlog, in_progress and done by the names of the columns, and the
// binding on; the delay of the fake server is not set yet.
func newLoad(t *testing.T) *local {
	t.Helper()
	l := newLocal(t)
	l.world.OperatorVanish(5001)
	l.world.AddColumn(weeektest.ColumnSpec{ID: colDoing, BoardID: bid, Name: "Doing"})
	for i := 0; i < loadTasks; i++ {
		l.world.AddTask(weeektest.TaskSpec{
			ID: loadFirstTask + int64(i), Title: fmt.Sprintf("Synthetic task %d", i),
			Places: []weeektest.Place{{Board: bid, Column: colTodo}},
		})
	}
	l.saveToken()
	filter := false
	if _, err := l.bindings.Create(ctx, binding.LocalKey, binding.Settings{
		ProjectID: pid, AssigneeFilter: &filter, MarkCompletedOnDone: true,
		ImportRules: []binding.ImportRule{{State: native.StateBacklog, ColumnName: "Todo"}},
		StatusMap: []binding.StatusRow{
			{State: native.StateBacklog, ColumnName: "Todo"},
			{State: native.StateInProgress, ColumnName: "Doing"},
			{State: native.StateDone, ColumnName: "Finished"},
		},
		IntervalSeconds: 120,
	}); err != nil {
		t.Fatalf("create binding: %v", err)
	}
	if _, err := l.bindings.Enable(ctx, binding.LocalKey); err != nil {
		t.Fatalf("enable binding: %v", err)
	}
	return l
}

// measuredPass runs one pass of the real worker with the delay of the fake
// server on, and returns the real time it took.
func measuredPass(t *testing.T, l *local) time.Duration {
	t.Helper()
	l.world.SetDelay(loadDelay)
	svc := l.service(nil)
	start := time.Now()
	n := svc.Tick(ctx)
	elapsed := time.Since(start)
	l.world.SetDelay(0)
	if n != 1 {
		t.Fatalf("the tick started %d passes, want 1", n)
	}
	return elapsed
}

// requireLoadShape checks the journal of the fake server against the
// calculation and against the line of the pass, and the one-request-in-flight
// bound.
func requireLoadShape(t *testing.T, l *local, structure, task, write int64) {
	t.Helper()
	c := l.world.Counts()
	if c.Structure != structure || c.Task != task || c.Write != write {
		t.Fatalf("requests by kind: read %d, task %d, write %d; the calculation gives %d, %d, %d", c.Structure, c.Task, c.Write, structure, task, write)
	}
	if n := len(l.world.Log()); int64(n) != structure+task+write {
		t.Fatalf("the journal has %d entries, want %d", n, structure+task+write)
	}
	if got := l.world.MaxConcurrent(); got != 1 {
		t.Fatalf("at most %d requests in flight, want exactly one at a time", got)
	}
	if u := l.world.UnknownRoutes(); len(u) != 0 {
		t.Fatalf("requests to routes the client has no business with: %+v", u)
	}
	want := fmt.Sprintf("requests=structure:%d,task:%d,comments:0,write:%d", structure, task, write)
	if !strings.Contains(l.logs.text(), want) {
		t.Fatalf("the line of the pass does not say %q:\n%s", want, l.logs.text())
	}
}

func TestLoadNFT7_AFirstPassOver1000OpenTasksWithoutCardsMakes13RequestsAndCreates1000Cards(t *testing.T) {
	if testing.Short() {
		t.Skip("the load test of НФТ-7 runs without -short")
	}
	l := newLoad(t)

	elapsed := measuredPass(t, l)

	requireLoadShape(t, l, 13, 0, 0) // 3 lists and 10 pages
	rec, err := l.bindings.Get(ctx, binding.LocalKey)
	if err != nil || rec.LastPass == nil || rec.LastPass.Outcome != binding.OutcomeOK {
		t.Fatalf("the result of the pass: %+v (%v)", rec.LastPass, err)
	}
	if got := rec.LastPass.Counters.Created; got != loadTasks {
		t.Fatalf("the pass created %d cards, want %d", got, loadTasks)
	}
	linked := 0
	for _, c := range mustList(t, l.board) {
		if c.BoardLink != nil {
			linked++
		}
	}
	if linked != loadTasks {
		t.Fatalf("%d linked cards on the board, want %d", linked, loadTasks)
	}
	if elapsed > loadLimit {
		t.Fatalf("the first pass took %s, the limit is %s", elapsed, loadLimit)
	}
	t.Logf("scenario A: %d cards created, 13 requests, %s", loadTasks, elapsed.Round(time.Millisecond))
}

func TestLoadNFT7_APassOver1000LinkedCardsWith100MovesMakes213Requests(t *testing.T) {
	if testing.Short() {
		t.Skip("the load test of НФТ-7 runs without -short")
	}
	l := newLoad(t)
	const moves = 100
	for i := 0; i < loadTasks; i++ {
		task := loadFirstTask + int64(i)
		_, err := l.board.Create(native.Issue{
			ID: reconcile.CardID(binding.LocalKey, task), Title: fmt.Sprintf("Synthetic card %d", i), State: native.StateBacklog,
			BoardLink: &native.BoardLink{Kind: reconcile.LinkKind, BoardID: bid, TaskID: task, State: native.StateBacklog, ColumnID: colTodo},
		})
		if err != nil {
			t.Fatalf("create the card of task %d: %v", task, err)
		}
	}
	for i := 0; i < moves; i++ {
		if _, err := l.board.SetState(reconcile.CardID(binding.LocalKey, loadFirstTask+int64(i)), native.StateInProgress); err != nil {
			t.Fatalf("move card %d: %v", i, err)
		}
	}

	elapsed := measuredPass(t, l)

	requireLoadShape(t, l, 13, moves, moves) // 13 reads, 100 writes, 100 confirming reads: 213
	rec, err := l.bindings.Get(ctx, binding.LocalKey)
	if err != nil || rec.LastPass == nil || rec.LastPass.Outcome != binding.OutcomeOK {
		t.Fatalf("the result of the pass: %+v (%v)", rec.LastPass, err)
	}
	if rec.LastPass.Counters.Moved != moves || rec.LastPass.Counters.Created != 0 || rec.LastPass.Counters.Errors != 0 {
		t.Fatalf("the counters of the pass: %+v", rec.LastPass.Counters)
	}
	for i := 0; i < loadTasks; i += 37 { // a sample on both sides of the 100
		task := loadFirstTask + int64(i)
		want := colTodo
		if i < moves {
			want = colDoing
		}
		if spec, ok := l.world.Task(task); !ok || spec.Places[0].Column != want {
			t.Fatalf("task %d: %+v, want column %d", task, spec, want)
		}
	}
	if elapsed > loadLimit {
		t.Fatalf("the pass took %s, the limit is %s", elapsed, loadLimit)
	}
	t.Logf("scenario B: %d moves, 213 requests, %s", moves, elapsed.Round(time.Millisecond))
}

// The load test of НФТ-6 (testing spec of the sync of a project, "Нагрузочный
// тест НФТ-6" and Т-5): a pass of the budget set Д-4 — 30 boards of 100 tasks,
// 1000 of them linked, 25 new comments on each side — with the fake WEEEK
// answering after a real 50 ms per request finishes within 120 seconds and
// makes exactly 1063 requests of reading. The real worker and the real pass run
// over the real local store of the native board. The measure is the tick: from
// the claim of the binding to the write of its result.
//
// Skipped under -short; under the race detector it runs with the same limit.

const (
	budgetDelay       = 50 * time.Millisecond
	budgetLinked      = 1000
	budgetNewComments = 25
	budgetReads       = 1063
	budgetMaxReads    = 1093
	budgetTag         = int64(31)
	budgetMember      = "3f0a9c1e-5b7d-4c2a-8e61-9d4b7a2c0f13"
)

// newBudget is a project of boards of the given sizes where 1000 tasks, spread
// evenly over the boards, lie in the column "Todo" the only rule names and the
// rest in "Misc"; the binding maps one tag and has both comment directions off,
// the preparing pass has created the 1000 cards, and then the directions are on
// and 25 new comments wait on each side. It returns the world and the linked
// tasks.
func newBudget(t *testing.T, sizes []int) (*local, []int64) {
	t.Helper()
	l := newLocal(t)
	l.world.OperatorVanish(5001)
	l.world.OperatorRemoveBoard(bid)
	l.world.AddTag(weeektest.TagSpec{ID: budgetTag, Title: "bug"})
	var linked []int64
	for i, size := range sizes {
		board, todo, misc := int64(2000+i), int64(3000+2*i), int64(3001+2*i)
		l.world.AddBoard(weeektest.BoardSpec{ID: board, ProjectID: pid, Name: fmt.Sprintf("Board %d", i)})
		l.world.AddColumn(weeektest.ColumnSpec{ID: todo, BoardID: board, Name: "Todo"})
		l.world.AddColumn(weeektest.ColumnSpec{ID: misc, BoardID: board, Name: "Misc"})
		share := budgetLinked / len(sizes)
		if i < budgetLinked%len(sizes) {
			share++
		}
		for j := 0; j < size; j++ {
			id, col := int64(100000+1000*i+j), misc
			if j < share {
				col = todo
				linked = append(linked, id)
			}
			l.world.AddTask(weeektest.TaskSpec{
				ID: id, Title: fmt.Sprintf("Synthetic task %d", id),
				Places: []weeektest.Place{{Board: board, Column: col}},
			})
		}
	}
	if len(linked) != budgetLinked {
		t.Fatalf("the set has %d tasks to link, want %d", len(linked), budgetLinked)
	}

	l.saveToken()
	filter := false
	if _, err := l.bindings.Create(ctx, binding.LocalKey, binding.Settings{
		ProjectID: pid, AssigneeFilter: &filter,
		ImportRules:     []binding.ImportRule{{State: native.StateBacklog, ColumnName: "Todo"}},
		StatusMap:       []binding.StatusRow{{State: native.StateBacklog, ColumnName: "Todo"}},
		TagMap:          []binding.TagRow{{TagID: budgetTag, Label: "bug"}},
		IntervalSeconds: 120,
	}); err != nil {
		t.Fatalf("create binding: %v", err)
	}
	if _, err := l.bindings.Enable(ctx, binding.LocalKey); err != nil {
		t.Fatalf("enable binding: %v", err)
	}
	if n := l.service(nil).Tick(ctx); n != 1 {
		t.Fatalf("the preparing tick started %d passes", n)
	}
	rec, err := l.bindings.Get(ctx, binding.LocalKey)
	if err != nil || rec.LastPass == nil || rec.LastPass.Outcome != binding.OutcomeOK || rec.LastPass.Counters.Created != budgetLinked {
		t.Fatalf("the preparing pass: %+v (%v)", rec.LastPass, err)
	}

	s := binding.SettingsOf(rec)
	s.CommentsFromWeeek, s.CommentsToWeeek = true, true
	if _, err := l.bindings.UpdateSettings(ctx, binding.LocalKey, s); err != nil {
		t.Fatalf("switch the comments on: %v", err)
	}
	for i := 0; i < budgetNewComments; i++ {
		l.world.OperatorAddComment(linked[i], budgetMember, fmt.Sprintf("Synthetic note %d", i), l.clock.Now().Add(time.Second))
		card := reconcile.CardID(binding.LocalKey, linked[budgetNewComments+i])
		if _, _, err := l.board.AddComment(card, "Operator", fmt.Sprintf("Synthetic answer %d", i)); err != nil {
			t.Fatalf("comment a card: %v", err)
		}
	}
	return l, linked
}

// budgetPass runs one pass a few minutes after the previous one, with the given
// delay of the fake server, and returns its real time, the requests it added to
// the journal by kind and the line of the pass.
func budgetPass(t *testing.T, l *local, delay time.Duration) (time.Duration, client.Counters, string) {
	t.Helper()
	l.clock.Advance(3 * time.Minute)
	before, logged := l.world.Counts(), len(l.logs.text())
	l.world.SetDelay(delay)
	svc := l.service(nil)
	start := time.Now()
	n := svc.Tick(ctx)
	elapsed := time.Since(start)
	l.world.SetDelay(0)
	if n != 1 {
		t.Fatalf("the tick started %d passes, want 1", n)
	}
	after := l.world.Counts()
	var line string
	for _, ln := range strings.Split(l.logs.text()[logged:], "\n") {
		if strings.Contains(ln, "weeek sync: team=") && strings.Contains(ln, " outcome=") {
			line = ln
		}
	}
	return elapsed, client.Counters{
		Structure: after.Structure - before.Structure, Task: after.Task - before.Task, Write: after.Write - before.Write,
		Comments: after.Comments - before.Comments, Screen: after.Screen - before.Screen,
	}, line
}

func readsOf(c client.Counters) int { return int(c.Structure + c.Task + c.Comments + c.Screen) }

func TestLoadNFT6_APassOfTheBudgetSetWith50msPerRequestMakes1063ReadsWithin120Seconds(t *testing.T) {
	if testing.Short() {
		t.Skip("the load test of НФТ-6 runs without -short")
	}
	sizes := make([]int, 30)
	for i := range sizes {
		sizes[i] = 100
	}
	l, linked := newBudget(t, sizes)

	mark := len(l.world.Log())
	elapsed, got, line := budgetPass(t, l, budgetDelay)
	t.Logf("the measured pass: %s, %+v", elapsed.Round(time.Millisecond), got)

	// Projects, boards, 30 lists of columns, 30 pages and the tags; a read of
	// the comments of every linked task; 25 creations.
	want := client.Counters{Structure: 63, Comments: budgetLinked, Write: budgetNewComments}
	if got != want || readsOf(got) != budgetReads || readsOf(got) > budgetMaxReads {
		t.Fatalf("requests %+v (%d reads), want %+v (%d reads)", got, readsOf(got), want, budgetReads)
	}
	created := 0
	for _, e := range l.world.Log()[mark:] {
		if e.Method == "POST" && strings.HasSuffix(e.Path, "/comments") {
			created++
		}
	}
	if created != budgetNewComments {
		t.Fatalf("%d creations of a comment, want %d", created, budgetNewComments)
	}
	for _, part := range []string{
		fmt.Sprintf("requests=structure:%d,task:0,comments:%d,write:%d ", want.Structure, want.Comments, want.Write),
		"comment_to_card=25 ", "comment_to_weeek=25 ",
	} {
		if !strings.Contains(line, part) {
			t.Fatalf("the line of the pass does not say %q: %s", part, line)
		}
	}
	for i := 0; i < budgetNewComments; i++ {
		for _, task := range []int64{linked[i], linked[budgetNewComments+i]} {
			card, err := l.board.Get(reconcile.CardID(binding.LocalKey, task))
			if err != nil || len(card.Comments) != 1 || len(l.world.Comments(task)) != 1 {
				t.Fatalf("task %d: one comment on each side expected (%v)", task, err)
			}
		}
	}
	if m := l.world.MaxConcurrent(); m != 1 {
		t.Fatalf("at most %d requests in flight, want exactly one at a time", m)
	}
	if elapsed >= loadLimit {
		t.Fatalf("the pass took %s, the limit is %s", elapsed, loadLimit)
	}

	// The second pass writes nothing anywhere and reads the same.
	cards := l.cards()
	_, got, _ = budgetPass(t, l, 0)
	if got.Write != 0 || readsOf(got) != budgetReads {
		t.Fatalf("the second pass: %+v, want %d reads and no write", got, budgetReads)
	}
	if l.cards() != cards {
		t.Fatal("the second pass wrote to the native board")
	}
}

// Т-5, the page boundary: 29 boards of 101 tasks and one of 71 are 59 pages of
// the task lists, the worst case of N = 3000, and still no more than 1093
// requests of reading.
func TestLoadNFT6_ThePageBoundarySetStaysWithin1093Reads(t *testing.T) {
	if testing.Short() {
		t.Skip("the set of the budget creates 1000 cards in the real local store")
	}
	sizes := make([]int, 30)
	for i := range sizes {
		sizes[i] = 101
	}
	sizes[29] = 71
	l, _ := newBudget(t, sizes)

	_, got, _ := budgetPass(t, l, 0)
	if reads := readsOf(got); reads != 1092 || reads > budgetMaxReads {
		t.Fatalf("%d reads (%+v), want 1092, within %d", reads, got, budgetMaxReads)
	}
}

// Т-7, truncation, the cursor and a change of replica on the budget set: a
// lease of 120 s leaves a pass 60 s, and every request moves the controlled
// clock by 200 ms, so that a pass reads only a part of the 1000 linked tasks.
// Each pass, run by a new worker over the same store, starts its comment reads
// at the cursor of the record, and in no more than six passes every task is
// read. The walk goes round from the cursor (architecture, "Срок, усечение и
// курсор"), so the cursor is erased by the first pass that reaches the end of
// the circle: the one that runs after the delay is gone.
func TestLoadNFT6_TruncatedPassesGoOnFromTheCursorUntilEveryTaskIsRead(t *testing.T) {
	if testing.Short() {
		t.Skip("the set of the budget creates 1000 cards in the real local store")
	}
	sizes := make([]int, 30)
	for i := range sizes {
		sizes[i] = 100
	}
	l, linked := newBudget(t, sizes)
	t.Setenv(reconcile.EnvPassLease, "120")
	// A rule names its path: one for each request a pass of this set makes.
	var slow []*weeektest.Rule
	for _, path := range []string{"/tm/projects", "/tm/boards", "/tm/board-columns", "/tm/tasks", "/ws/tags", "/tm/tasks/{id}/comments"} {
		slow = append(slow, l.world.AddRule(weeektest.Rule{Path: path,
			After: func(*weeektest.World) { l.clock.Advance(200 * time.Millisecond) }}))
	}

	pass := func() (reads []int64, cursor int64, line string) {
		t.Helper()
		mark := len(l.world.Log())
		_, _, line = budgetPass(t, l, 0)
		for _, e := range l.world.Log()[mark:] {
			if e.Method == "GET" && strings.HasSuffix(e.Path, "/comments") {
				reads = append(reads, e.TaskID)
			}
		}
		rec, err := l.bindings.Get(ctx, binding.LocalKey)
		if err != nil || rec.LastPass == nil || rec.LastPass.Outcome != binding.OutcomeOK || len(reads) == 0 {
			t.Fatalf("a truncated pass: %d reads of comments, %+v (%v)", len(reads), rec.LastPass, err)
		}
		return reads, rec.LastPass.CommentCursor, line
	}

	read := map[int64]bool{}
	next := linked[0]
	for n := 1; len(read) < budgetLinked; n++ {
		if n > 6 {
			t.Fatalf("%d of %d tasks read after six passes", len(read), budgetLinked)
		}
		reads, cursor, line := pass()
		if reads[0] != next {
			t.Fatalf("pass %d starts its reads at task %d, the cursor is %d", n, reads[0], next)
		}
		for _, id := range reads {
			read[id] = true
		}
		if cursor == 0 || len(reads) >= budgetLinked || !strings.Contains(line, " cut=comments") {
			t.Fatalf("pass %d was not cut in the comments: cursor %d, %d reads, %s", n, cursor, len(reads), line)
		}
		next = cursor
	}

	for _, rule := range slow {
		l.world.CancelRule(rule)
	}
	reads, cursor, _ := pass()
	if reads[0] != next || len(reads) != budgetLinked || cursor != 0 {
		t.Fatalf("the whole walk after the delay: starts at %d (cursor %d), %d reads, cursor %d after it",
			reads[0], next, len(reads), cursor)
	}
}
