package weeek

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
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
