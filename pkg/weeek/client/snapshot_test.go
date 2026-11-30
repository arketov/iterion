package client_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// ---- Scenarios of lists and pages (client spec, "Сценарии списков и страниц")

// FT-16.1: 250 open tasks at page size 100 are read in 3 task-list requests,
// every task once. Volume cases: 250, 126, an empty board (and the edges 100
// and 101): 3, 2, 1 (1, 2) list requests, a full list without repeats.
func TestSnapshot_ReadsTheWholeBoardInPagesOf100AndCountsTheRequests(t *testing.T) {
	for _, c := range []struct{ tasks, pages int }{{250, 3}, {126, 2}, {0, 1}, {100, 1}, {101, 2}, {1, 1}} {
		t.Run(fmt.Sprintf("%d tasks", c.tasks), func(t *testing.T) {
			f := newFixture(t, c.tasks)
			cl := f.client()
			snap, err := cl.Snapshot(ctx, pid, bid)
			if err != nil {
				t.Fatalf("Snapshot: %v", err)
			}
			if snap.Outcome != client.SnapshotOK || len(snap.Tasks) != c.tasks || len(snap.Columns) != 2 || len(snap.Skipped) != 0 {
				t.Fatalf("snapshot = outcome %d, %d tasks, %d columns, %d skipped", snap.Outcome, len(snap.Tasks), len(snap.Columns), len(snap.Skipped))
			}
			seen := map[int64]bool{}
			for i, task := range snap.Tasks {
				if seen[task.ID] || task.ID != int64(i+1) || task.ColumnID != colTodo {
					t.Fatalf("task %d of the list: %+v", i, task)
				}
				seen[task.ID] = true
			}
			q := f.taskQueries()
			if len(q) != c.pages {
				t.Fatalf("%d task-list requests, want %d", len(q), c.pages)
			}
			for i, e := range q {
				if e.Query.Get("boardId") != "20" || e.Query.Get("perPage") != "100" || e.Query.Get("offset") != strconv.Itoa(i*100) {
					t.Fatalf("request %d: query %v", i, e.Query)
				}
			}
			// Three lists of the structure plus the pages; nothing else.
			if got, want := cl.Counters(), (client.Counters{Structure: int64(3 + c.pages)}); got != want {
				t.Fatalf("counters = %+v, want %+v", got, want)
			}
			if got := f.w.Log()[1].Query.Get("projectId"); got != "10" {
				t.Fatalf("boards asked for project %q", got)
			}
			if got := f.w.Log()[2].Query.Get("boardId"); got != "20" {
				t.Fatalf("columns asked for board %q", got)
			}
		})
	}
}

func TestSnapshot_PageSizeIsAPropertyOfTheClient(t *testing.T) {
	f := newFixture(t, 10)
	cl := f.client(func(o *client.Options) { o.PageSize = 4 })
	snap, err := cl.Snapshot(ctx, pid, bid)
	if err != nil || len(snap.Tasks) != 10 {
		t.Fatalf("snapshot: %d tasks, %v", len(snap.Tasks), err)
	}
	q := f.taskQueries()
	if len(q) != 3 || q[0].Query.Get("perPage") != "4" || q[1].Query.Get("offset") != "4" || q[2].Query.Get("offset") != "8" {
		t.Fatalf("queries: %+v", q)
	}
}

// A page shorter than perPage while hasMore is true: the next offset grows by
// the tasks received, so none is skipped.
func TestWalk_ShortPageAdvancesTheOffsetByTheTasksReceived(t *testing.T) {
	f := newFixture(t, 10)
	f.w.AddRule(weeektest.Rule{Method: "GET", Path: "/tm/tasks", Query: map[string]string{"offset": "0"},
		Action: weeektest.Respond(200, rawPage(true, rawTask(1, colTodo), rawTask(2, colTodo), rawTask(3, colTodo)))})
	snap, err := f.client().Snapshot(ctx, pid, bid)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Tasks) != 10 {
		t.Fatalf("%d tasks: %v", len(snap.Tasks), ids(snap.Tasks))
	}
	q := f.taskQueries()
	if len(q) != 2 || q[0].Query.Get("offset") != "0" || q[1].Query.Get("offset") != "3" {
		t.Fatalf("offsets: %+v", q)
	}
}

// A walk that does not advance is a contract violation: an empty page with
// hasMore, a page with no task not seen before, a page without hasMore. The
// result is no task at all, and the client takes no further call.
func TestWalk_AWalkThatDoesNotAdvanceIsAContractViolation(t *testing.T) {
	for _, c := range []struct {
		name  string
		rules []weeektest.Rule
	}{
		{"empty page with hasMore", []weeektest.Rule{
			{Path: "/tm/tasks", Query: map[string]string{"offset": "0"}, Action: weeektest.Respond(200, rawPage(true))},
		}},
		{"a page without a new task", []weeektest.Rule{
			{Path: "/tm/tasks", Query: map[string]string{"offset": "0"}, Action: weeektest.Respond(200, rawPage(true, rawTask(1, colTodo)))},
			{Path: "/tm/tasks", Query: map[string]string{"offset": "1"}, Action: weeektest.Respond(200, rawPage(true, rawTask(1, colTodo)))},
		}},
		{"no hasMore key", []weeektest.Rule{
			{Path: "/tm/tasks", Query: map[string]string{"offset": "0"}, Action: weeektest.Respond(200, `{"success":true,"tasks":[]}`)},
		}},
		{"hasMore is not a boolean", []weeektest.Rule{
			{Path: "/tm/tasks", Query: map[string]string{"offset": "0"}, Action: weeektest.Respond(200, `{"success":true,"tasks":[],"hasMore":"no"}`)},
		}},
		{"no tasks key", []weeektest.Rule{
			{Path: "/tm/tasks", Query: map[string]string{"offset": "0"}, Action: weeektest.Respond(200, `{"success":true,"hasMore":false}`)},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, 5)
			for _, r := range c.rules {
				f.w.AddRule(r)
			}
			cl := f.client()
			snap, err := cl.Snapshot(ctx, pid, bid)
			requireClass(t, err, client.ClassContractViolation)
			if snap.Tasks != nil || snap.Skipped != nil {
				t.Fatalf("a partial list was returned: %+v", snap)
			}
			n := len(f.w.Log())
			if _, err2 := cl.Projects(ctx); err2 != err {
				t.Fatalf("the next call answered %v, want the same error", err2)
			}
			if len(f.w.Log()) != n {
				t.Fatal("the client made a request after its first error")
			}
		})
	}
}

// FT-16.2: a failure of any page ends the walk with an error of its class and
// no task: no partial list reaches the pass.
func TestWalk_AFailureOfTheSecondPageEndsTheWalkWithNoTasks(t *testing.T) {
	for _, c := range []struct {
		name  string
		act   weeektest.Action
		class client.Class
	}{
		{"cut body", weeektest.Abort(50), client.ClassUnavailable},
		{"connection closed", weeektest.Abort(-1), client.ClassUnavailable},
		{"invalid JSON", weeektest.Respond(200, "not json"), client.ClassContractViolation},
		{"500", weeektest.Respond(500, ""), client.ClassUnavailable},
		{"success false", weeektest.Respond(200, `{"success":false}`), client.ClassRefused},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, 250)
			f.w.AddRule(weeektest.Rule{Path: "/tm/tasks", Query: map[string]string{"offset": "100"}, Action: c.act})
			cl := f.client()
			snap, err := cl.Snapshot(ctx, pid, bid)
			requireClass(t, err, c.class)
			if len(snap.Tasks) != 0 {
				t.Fatalf("%d tasks returned from a broken walk", len(snap.Tasks))
			}
			if got := cl.Counters().Structure; got != 5 { // 3 lists + 2 pages
				t.Fatalf("%d structure requests, want 5: the walk went on after the failure", got)
			}
		})
	}
}

// The same id on two pages (the order moved between the requests) is one
// task, and the copy of the later page wins as the fresher one. The task the
// move pushed beyond the pages is missing in this pass.
func TestWalk_TheSameTaskOnTwoPagesIsOneTaskAndTheLaterCopyWins(t *testing.T) {
	f := newFixture(t, 5)
	f.w.SetOrder(func(call int, all []int64) []int64 {
		if call >= 2 {
			return []int64{1, 2, 4, 3, 5} // page 2 (offset 3) is now [3 5]
		}
		return all
	})
	f.w.AddRule(weeektest.Rule{Path: "/tm/tasks", Nth: 2, Before: func(w *weeektest.World) { w.OperatorRename(3, "later copy") }})
	snap, err := f.client(func(o *client.Options) { o.PageSize = 3 }).Snapshot(ctx, pid, bid)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if fmt.Sprint(ids(snap.Tasks)) != "[1 2 3 5]" {
		t.Fatalf("ids = %v", ids(snap.Tasks))
	}
	if snap.Tasks[2].Title != "later copy" {
		t.Fatalf("task 3 has the title %q, the copy of the first page", snap.Tasks[2].Title)
	}
}

// ---- Tasks (client spec, "Сценарии задач")

func TestSnapshot_PlacementFollowsTheRuleOfTheBindingBoard(t *testing.T) {
	f := newFixture(t, 0)
	add := func(id int64, l weeektest.Layout, places ...weeektest.Place) {
		f.w.AddTask(weeektest.TaskSpec{ID: id, Layout: l, Places: places})
	}
	add(1, weeektest.LayoutBoth, weeektest.Place{Board: bid, Column: colTodo})
	add(2, weeektest.LayoutTopOnly, weeektest.Place{Board: bid, Column: colDone})
	add(3, weeektest.LayoutLocationsOnly, weeektest.Place{Board: bid, Column: colDone})
	add(4, weeektest.LayoutDiverging, weeektest.Place{Board: bid, Column: colTodo})
	add(5, weeektest.LayoutBoth, weeektest.Place{Board: bid})
	add(6, weeektest.LayoutBoth, weeektest.Place{Board: bid2, Column: colX}, weeektest.Place{Board: bid, Column: colDone})
	add(7, weeektest.LayoutBoth, weeektest.Place{Board: bid2, Column: colX}) // another board's task in the list
	f.w.LeakForeignTasks(true)
	snap, err := f.client().Snapshot(ctx, pid, bid)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	want := map[int64]int64{1: colTodo, 2: colDone, 3: colDone, 4: colTodo, 5: 0, 6: colDone}
	if len(snap.Tasks) != len(want) {
		t.Fatalf("tasks = %v", ids(snap.Tasks))
	}
	for _, task := range snap.Tasks {
		if task.ColumnID != want[task.ID] {
			t.Errorf("task %d is in column %d, want %d", task.ID, task.ColumnID, want[task.ID])
		}
	}
	if len(snap.Skipped) != 1 || snap.Skipped[0].ID != 7 || snap.Skipped[0].Reason != client.SkipNotOnBoard {
		t.Fatalf("skipped = %+v", snap.Skipped)
	}
}

func TestSnapshot_UnusableTasksAreSkippedWithAReasonAndZeroOneAreBooleans(t *testing.T) {
	f := newFixture(t, 2)
	for _, c := range []struct {
		id       int64
		override map[string]string
	}{
		{101, map[string]string{"id": ""}},
		{102, map[string]string{"id": "9007199254740993"}},
		{103, map[string]string{"id": "1.5"}},
		{104, map[string]string{"id": `"7"`}},
		{105, map[string]string{"id": "0"}},
		{106, map[string]string{"isCompleted": "null"}},
		{107, map[string]string{"isCompleted": `"yes"`}},
		{108, map[string]string{"isDeleted": ""}},
		{109, map[string]string{"parentId": `"x"`}},
		{110, map[string]string{"isCompleted": "1"}},
		{111, map[string]string{"isDeleted": "0"}},
		{112, map[string]string{"title": "5"}},
	} {
		f.w.AddTask(weeektest.TaskSpec{ID: c.id, Places: []weeektest.Place{{Board: bid, Column: colTodo}}, Override: c.override})
	}
	snap, err := f.client().Snapshot(ctx, pid, bid)
	if err != nil {
		t.Fatalf("a task that cannot be parsed stopped the pass: %v", err)
	}
	if fmt.Sprint(ids(snap.Tasks)) != "[1 2 110 111]" {
		t.Fatalf("ids = %v", ids(snap.Tasks))
	}
	if !snap.Tasks[2].Completed || snap.Tasks[3].Deleted {
		t.Fatalf("0 and 1 were not read as booleans: %+v %+v", snap.Tasks[2], snap.Tasks[3])
	}
	want := []client.SkippedTask{
		{ID: 0, Reason: client.SkipInvalidID}, {ID: 0, Reason: client.SkipInvalidID}, {ID: 0, Reason: client.SkipInvalidID},
		{ID: 0, Reason: client.SkipInvalidID}, {ID: 0, Reason: client.SkipInvalidID},
		{ID: 106, Reason: client.SkipCompleted}, {ID: 107, Reason: client.SkipCompleted}, {ID: 108, Reason: client.SkipDeleted},
		{ID: 109, Reason: client.SkipParent}, {ID: 112, Reason: client.SkipFieldType},
	}
	if fmt.Sprint(snap.Skipped) != fmt.Sprint(want) {
		t.Fatalf("skipped = %+v\nwant     %+v", snap.Skipped, want)
	}
}

func TestSnapshot_SubtasksAreOrdinaryTasksWithTheirParentIdAndNothingIsResolved(t *testing.T) {
	f := newFixture(t, 0)
	on := []weeektest.Place{{Board: bid, Column: colTodo}}
	f.w.AddTask(weeektest.TaskSpec{ID: 1, Places: on})
	f.w.AddTask(weeektest.TaskSpec{ID: 2, ParentID: 1, Places: on})
	f.w.AddTask(weeektest.TaskSpec{ID: 3, ParentID: 2, Places: on})
	f.w.AddTask(weeektest.TaskSpec{ID: 4, ParentID: 999, Places: on}) // the parent is not on the board
	cl := f.client()
	snap, err := cl.Snapshot(ctx, pid, bid)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	var parents []int64
	for _, task := range snap.Tasks {
		parents = append(parents, task.ParentID)
	}
	if fmt.Sprint(parents) != "[0 1 2 999]" {
		t.Fatalf("parents = %v", parents)
	}
	if got := cl.Counters(); got != (client.Counters{Structure: 4}) {
		t.Fatalf("the client went to find a parent: %+v", got)
	}
}

func TestSnapshot_DeletedTasksAreReturnedAndVanishedOnesAreNot(t *testing.T) {
	f := newFixture(t, 3)
	f.w.OperatorDelete(2)
	f.w.OperatorVanish(3)
	snap, err := f.client().Snapshot(ctx, pid, bid)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if fmt.Sprint(ids(snap.Tasks)) != "[1 2]" || snap.Tasks[0].Deleted || !snap.Tasks[1].Deleted {
		t.Fatalf("tasks = %+v", snap.Tasks)
	}
}

func TestSnapshot_UpdatedAtIsParsedToAMomentAndUnknownWhenNotATime(t *testing.T) {
	f := newFixture(t, 0)
	on := []weeektest.Place{{Board: bid, Column: colTodo}}
	f.w.AddTask(weeektest.TaskSpec{ID: 1, Places: on, Override: map[string]string{"updatedAt": `"2026-03-04T05:06:07+03:00"`}})
	f.w.AddTask(weeektest.TaskSpec{ID: 2, Places: on, Override: map[string]string{"updatedAt": `"not a time"`}})
	f.w.AddTask(weeektest.TaskSpec{ID: 3, Places: on, Override: map[string]string{"updatedAt": ""}})
	snap, err := f.client().Snapshot(ctx, pid, bid)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if got := snap.Tasks[0].UpdatedAt.UTC().Format("2006-01-02T15:04:05Z"); got != "2026-03-04T02:06:07Z" {
		t.Fatalf("updatedAt = %s", got)
	}
	if !snap.Tasks[1].UpdatedAt.IsZero() || !snap.Tasks[2].UpdatedAt.IsZero() {
		t.Fatalf("an unusable time was not read as unknown: %v %v", snap.Tasks[1].UpdatedAt, snap.Tasks[2].UpdatedAt)
	}
}

// ---- Structure (client spec, "Сценарии структуры и адреса")

func TestSnapshot_AMissingProjectOrBoardIsAnOutcomeAndStopsTheReads(t *testing.T) {
	t.Run("project", func(t *testing.T) {
		f := newFixture(t, 3)
		f.w.OperatorRemoveProject(pid)
		cl := f.client()
		snap, err := cl.Snapshot(ctx, pid, bid)
		if err != nil || snap.Outcome != client.SnapshotProjectMissing || cl.Counters().Total() != 1 {
			t.Fatalf("outcome %d, %v, %d requests", snap.Outcome, err, cl.Counters().Total())
		}
		if _, err := cl.Projects(ctx); err != nil {
			t.Fatalf("an outcome is not an error, yet the client stopped: %v", err)
		}
	})
	t.Run("board", func(t *testing.T) {
		f := newFixture(t, 3)
		f.w.OperatorRemoveBoard(bid)
		cl := f.client()
		snap, err := cl.Snapshot(ctx, pid, bid)
		if err != nil || snap.Outcome != client.SnapshotBoardMissing || cl.Counters().Total() != 2 {
			t.Fatalf("outcome %d, %v, %d requests", snap.Outcome, err, cl.Counters().Total())
		}
	})
}

func TestSnapshot_AVanishedColumnIsLeftOutOfTheFullListOfColumns(t *testing.T) {
	f := newFixture(t, 2)
	f.w.OperatorRemoveColumn(colDone)
	snap, err := f.client().Snapshot(ctx, pid, bid)
	if err != nil || snap.Outcome != client.SnapshotOK || len(snap.Columns) != 1 || snap.Columns[0].ID != colTodo {
		t.Fatalf("columns = %+v, %v", snap.Columns, err)
	}
}

// An unreadable list never makes an outcome: 404 and 403 on a list are errors
// (FT-11), and only a successful answer can say that the project or the board
// is gone.
func TestSnapshot_AnUnreadableListIsAnErrorAndNeverAnOutcome(t *testing.T) {
	for _, c := range []struct {
		name, path string
		status     int
		class      client.Class
	}{
		{"404 on the boards", "/tm/boards", 404, client.ClassNotFound},
		{"403 on the projects", "/tm/projects", 403, client.ClassForbidden},
		{"404 on the columns", "/tm/board-columns", 404, client.ClassNotFound},
		{"404 on the task list", "/tm/tasks", 404, client.ClassNotFound},
		{"422 on the columns", "/tm/board-columns", 422, client.ClassRequestRejected},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, 2)
			f.w.AddRule(weeektest.Rule{Path: c.path, Action: weeektest.Respond(c.status, `{"success":false}`)})
			_, err := f.client().Snapshot(ctx, pid, bid)
			requireClass(t, err, c.class)
		})
	}
}

func TestStructure_AnInvalidIdentifierOrHasMoreInAListIsAContractViolation(t *testing.T) {
	for _, bad := range []string{"9007199254740993", "1.5", "0", `"3"`} {
		t.Run("project id "+bad, func(t *testing.T) {
			f := newFixture(t, 1)
			f.w.AddProject(weeektest.ProjectSpec{ID: 77, Name: "Bad", Override: map[string]string{"id": bad}})
			cl := f.client()
			if _, err := cl.Snapshot(ctx, pid, bid); err == nil {
				t.Fatal("the snapshot was taken from a list with an invalid id")
			} else {
				requireClass(t, err, client.ClassContractViolation)
			}
		})
		t.Run("board id "+bad, func(t *testing.T) {
			f := newFixture(t, 1)
			f.w.AddBoard(weeektest.BoardSpec{ID: 77, ProjectID: pid, Name: "Bad", Override: map[string]string{"id": bad}})
			_, err := f.client().Boards(ctx, pid)
			requireClass(t, err, client.ClassContractViolation)
		})
		t.Run("column id "+bad, func(t *testing.T) {
			f := newFixture(t, 1)
			f.w.AddColumn(weeektest.ColumnSpec{ID: 77, BoardID: bid, Name: "Bad", Override: map[string]string{"id": bad}})
			_, err := f.client().Columns(ctx, bid)
			requireClass(t, err, client.ClassContractViolation)
		})
	}
	t.Run("hasMore true in the board list", func(t *testing.T) {
		f := newFixture(t, 1)
		f.w.AddRule(weeektest.Rule{Path: "/tm/boards", Action: weeektest.Respond(200, `{"success":true,"boards":[],"hasMore":true}`)})
		_, err := f.client().Snapshot(ctx, pid, bid)
		requireClass(t, err, client.ClassContractViolation)
	})
}

func TestStructure_TheListsReturnWhatTheServerHoldsInItsOrder(t *testing.T) {
	f := newFixture(t, 0)
	f.w.AddProject(weeektest.ProjectSpec{ID: 5, Name: ""})
	cl := f.client()
	ps, err := cl.Projects(ctx)
	if err != nil || len(ps) != 2 || ps[0].ID != pid || ps[0].Name != "Project" || ps[1].ID != 5 || ps[1].Name != "project 5" {
		t.Fatalf("projects = %+v, %v", ps, err)
	}
	bs, err := cl.Boards(ctx, pid)
	if err != nil || len(bs) != 2 || bs[0].ID != bid || bs[0].ProjectID != pid || bs[0].IsPrivate || !bs[1].IsPrivate {
		t.Fatalf("boards = %+v, %v", bs, err)
	}
	cs, err := cl.Columns(ctx, bid)
	if err != nil || len(cs) != 2 || cs[0].ID != colTodo || cs[0].BoardID != bid || cs[1].Name != "Done" {
		t.Fatalf("columns = %+v, %v", cs, err)
	}
}

func TestCheckToken_ReturnsTheWorkspaceAndRefusesAForeignCandidate(t *testing.T) {
	f := newFixture(t, 0)
	f.w.SetWorkspace("773", "Synthetic workspace")
	// A client that only checks candidates needs no token source and no lock.
	cl := f.clientWith(nil, nil)
	ws, err := cl.CheckToken(ctx, f.tok)
	if err != nil || ws.ID != "773" || ws.Title != "Synthetic workspace" {
		t.Fatalf("CheckToken = %+v, %v", ws, err)
	}
	cl2 := f.clientWith(nil, nil)
	_, err = cl2.CheckToken(ctx, weeektest.RandomToken(t))
	requireClass(t, err, client.ClassTokenRejected)
	labels := []string{f.w.Log()[0].Token, f.w.Log()[1].Token}
	if fmt.Sprint(labels) != "[old foreign]" {
		t.Fatalf("labels = %v", labels)
	}
}

func TestCheckToken_ACandidateThatCannotTravelInAHeaderIsAMisconfigurationAndSendsNothing(t *testing.T) {
	for _, bad := range []string{"", "has space", "line\nbreak", "tab\there", " lead", "trail ", "café", "nul\x00"} {
		f := newFixture(t, 0)
		cl := f.clientWith(nil, nil)
		_, err := cl.CheckToken(ctx, bad)
		ce := requireClass(t, err, client.ClassMisconfigured)
		if ce.Reason != client.ReasonTokenForm {
			t.Fatalf("%q: reason %q", bad, ce.Reason)
		}
		if len(f.w.Log()) != 0 || cl.Counters().Total() != 0 {
			t.Fatalf("%q: a request left", bad)
		}
	}
}

// ---- Wire contract

func TestWire_HeadersMethodsPathsAndBodiesOfTheNineCalls(t *testing.T) {
	type seen struct{ method, path, query, auth, accept, ua, ctype, body string }
	var (
		mu  sync.Mutex
		log []seen
	)
	ts := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		b := make([]byte, 256)
		n, _ := r.Body.Read(b)
		mu.Lock()
		log = append(log, seen{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("Accept"),
			r.Header.Get("User-Agent"), r.Header.Get("Content-Type"), string(b[:n])})
		mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/ws":
			_, _ = rw.Write([]byte(`{"success":true,"workspace":{"id":"1","title":"W"}}`))
		case r.URL.Path == "/api/v1/tm/projects":
			_, _ = rw.Write([]byte(`{"success":true,"projects":[{"id":10,"name":"P"}]}`))
		case r.URL.Path == "/api/v1/tm/boards":
			_, _ = rw.Write([]byte(`{"success":true,"boards":[{"id":20,"name":"B","projectId":10}]}`))
		case r.URL.Path == "/api/v1/tm/board-columns":
			_, _ = rw.Write([]byte(`{"success":true,"boardColumns":[]}`))
		case r.URL.Path == "/api/v1/tm/tasks":
			_, _ = rw.Write([]byte(`{"success":true,"tasks":[],"hasMore":false}`))
		case r.Method == "GET":
			_, _ = rw.Write([]byte(`{"success":true,"task":{"id":5,"isCompleted":true,"isDeleted":false,"boardId":20,"boardColumnId":101}}`))
		case r.URL.Path == "/api/v1/tm/tasks/5/board-column":
			_, _ = rw.Write([]byte(`{"sucess":true}`))
		default:
			_, _ = rw.Write([]byte(`{"success":true}`))
		}
	}))
	t.Cleanup(ts.Close)

	tok := weeektest.RandomToken(t)
	tm := weeektest.NewTokenManager(t, tok, "127.0.0.1")
	cl := client.New(tm, client.Options{
		Env:     func(k string) string { return map[string]string{client.EnvAPIURL: ts.URL + "/api/v1/"}[k] },
		Version: "vtest",
	})
	t.Cleanup(cl.Close)
	if _, err := cl.CheckToken(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Snapshot(ctx, 10, 20); err != nil {
		t.Fatal(err)
	}
	if err := cl.MoveToColumn(ctx, 5, 101); err != nil {
		t.Fatal(err)
	}
	if err := cl.Complete(ctx, 5); err != nil {
		t.Fatal(err)
	}
	if err := cl.Uncomplete(ctx, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Confirm(ctx, 5, 20, client.Expect{Column: 101}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []struct{ method, path, query, ctype, body string }{
		{"GET", "/api/v1/ws", "", "", ""},
		{"GET", "/api/v1/tm/projects", "", "", ""},
		{"GET", "/api/v1/tm/boards", "projectId=10", "", ""},
		{"GET", "/api/v1/tm/board-columns", "boardId=20", "", ""},
		{"GET", "/api/v1/tm/tasks", "boardId=20&offset=0&perPage=100", "", ""},
		{"POST", "/api/v1/tm/tasks/5/board-column", "", "application/json", `{"boardColumnId":101}`},
		{"POST", "/api/v1/tm/tasks/5/complete", "", "", ""},
		{"POST", "/api/v1/tm/tasks/5/un-complete", "", "", ""},
		{"GET", "/api/v1/tm/tasks/5", "", "", ""},
	}
	if len(log) != len(want) {
		t.Fatalf("%d requests, want %d: %+v", len(log), len(want), log)
	}
	for i, w := range want {
		g := log[i]
		if g.method != w.method || g.path != w.path || g.query != w.query || g.ctype != w.ctype || g.body != w.body {
			t.Errorf("request %d = %+v, want %+v", i, g, w)
		}
		if g.auth != "Bearer "+tok || g.accept != "application/json" || g.ua != "iterion/vtest" {
			t.Errorf("request %d headers: auth ok=%v accept %q user-agent %q", i, g.auth == "Bearer "+tok, g.accept, g.ua)
		}
	}
}

// The one test that reads the real environment variable: the fake server
// points the client at itself through ITERION_WEEEK_API_URL. It does not run
// in parallel (t.Setenv).
func TestBaseURL_TheEnvironmentVariableOfTheProcessPointsTheClientAtTheServer(t *testing.T) {
	f := newFixture(t, 3)
	f.srv.Setenv(t)
	cl := client.New(f.tm, client.Options{})
	t.Cleanup(cl.Close)
	f.clients = append(f.clients, cl)
	snap, err := cl.Snapshot(ctx, pid, bid)
	if err != nil || len(snap.Tasks) != 3 {
		t.Fatalf("snapshot through the process environment: %d tasks, %v", len(snap.Tasks), err)
	}
}
