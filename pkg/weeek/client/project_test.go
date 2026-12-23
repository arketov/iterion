package client_test

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П for the v2 client: the project snapshot, its isolation of a board,
// the levels of failure and the latch (client spec, "Снимок проекта", "Классы
// ошибок и уровни отказа"). Every test ends with the guard О10 of the fixture:
// no unknown route, no token in the journal, no more requests in flight than
// the clients are allowed, the counters of the clients equal to the journal.

const (
	bid3    = int64(22)
	bid4    = int64(23)
	colB3   = int64(300)
	colB4   = int64(400)
	colB4b  = int64(401)
	firstB3 = int64(1000) // the first task id on board 22
)

// addBoards adds two boards to the project of the fixture: board 22 with n3
// tasks in one column and board 23 with a column pair and no task.
func addBoards(f *fixture, n3 int) {
	f.w.AddBoard(weeektest.BoardSpec{ID: bid3, ProjectID: pid, Name: "Sprint"})
	f.w.AddBoard(weeektest.BoardSpec{ID: bid4, ProjectID: pid, Name: "Next sprint"})
	f.w.AddColumn(weeektest.ColumnSpec{ID: colB3, BoardID: bid3, Name: "Todo"})
	f.w.AddColumn(weeektest.ColumnSpec{ID: colB4, BoardID: bid4, Name: "Todo"})
	f.w.AddColumn(weeektest.ColumnSpec{ID: colB4b, BoardID: bid4, Name: "Done"})
	for i := 0; i < n3; i++ {
		f.w.AddTask(weeektest.TaskSpec{ID: firstB3 + int64(i), Title: fmt.Sprintf("Sprint task %d", i),
			Places: []weeektest.Place{{Board: bid3, Column: colB3}}})
	}
}

func boardByID(t *testing.T, s client.ProjectSnapshot, id int64) client.BoardSnapshot {
	t.Helper()
	for _, b := range s.Boards {
		if b.Board.ID == id {
			return b
		}
	}
	t.Fatalf("board %d is not in the snapshot", id)
	return client.BoardSnapshot{}
}

func TestProjectSnapshot_ReadsEveryBoardWithItsColumnsAndFullTaskListAndCostsTheFormulaOfNFT1(t *testing.T) {
	f := newFixture(t, 3)
	addBoards(f, 130)
	f.w.AddTag(weeektest.TagSpec{ID: 7, Title: "bug"})
	cl := f.client()
	snap, err := cl.ProjectSnapshot(ctx, pid, true)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Outcome != client.ProjectOK || snap.ProjectName != "Project" {
		t.Fatalf("snapshot = %+v", snap)
	}
	// The order of the boards is the order of the list.
	var order []int64
	for _, b := range snap.Boards {
		order = append(order, b.Board.ID)
		if !b.Read || b.Err != nil {
			t.Fatalf("board %d is not read: %+v", b.Board.ID, b.Err)
		}
	}
	if want := []int64{bid, bid2, bid3, bid4}; !reflect.DeepEqual(order, want) {
		t.Fatalf("boards %v, want %v", order, want)
	}
	if n := len(boardByID(t, snap, bid3).Tasks); n != 130 {
		t.Fatalf("board 22: %d tasks, want 130", n)
	}
	if n := len(boardByID(t, snap, bid4).Columns); n != 2 {
		t.Fatalf("board 23: %d columns", n)
	}
	if !snap.TagsRead || len(snap.Tags) != 1 || snap.Tags[0] != (client.Tag{ID: 7, Title: "bug"}) {
		t.Fatalf("tags = %+v read=%v", snap.Tags, snap.TagsRead)
	}
	// 1 (projects) + 1 (boards) + B (columns) + pages of every board + 1 (tags).
	pages := 1 + 1 + 2 + 1
	want := client.Counters{Structure: int64(1 + 1 + 4 + pages + 1)}
	if got := cl.Counters(); got != want {
		t.Fatalf("counters %+v, want %+v", got, want)
	}
	if got := f.w.Counts(); got != want {
		t.Fatalf("journal %+v, want %+v", got, want)
	}
}

func TestProjectSnapshot_TagsAreReadOnlyWhenAskedAndAtMostOncePerCall(t *testing.T) {
	f := newFixture(t, 2)
	f.w.AddTag(weeektest.TagSpec{ID: 1, Title: "a"})
	cl := f.client()
	snap, err := cl.ProjectSnapshot(ctx, pid, false)
	if err != nil || snap.TagsRead || snap.Tags != nil {
		t.Fatalf("without the request: %+v, %v", snap, err)
	}
	if n := journalCount(f, "/ws/tags"); n != 0 {
		t.Fatalf("%d tag reads without the request", n)
	}
	if _, err := cl.ProjectSnapshot(ctx, pid, true); err != nil {
		t.Fatal(err)
	}
	if n := journalCount(f, "/ws/tags"); n != 1 {
		t.Fatalf("%d tag reads in one snapshot, want 1", n)
	}
}

// journalCount counts the requests of the journal made to a path.
func journalCount(f *fixture, path string) int {
	n := 0
	for _, e := range f.w.Log() {
		if e.Path == path {
			n++
		}
	}
	return n
}

func TestProjectSnapshot_AProjectThatIsNotInTheListIsAnOutcomeAndStopsTheReads(t *testing.T) {
	f := newFixture(t, 2)
	f.w.OperatorRemoveProject(pid)
	cl := f.client()
	snap, err := cl.ProjectSnapshot(ctx, pid, true)
	if err != nil || snap.Outcome != client.ProjectMissing || len(snap.Boards) != 0 {
		t.Fatalf("snapshot = %+v, %v", snap, err)
	}
	if got := cl.Counters(); got != (client.Counters{Structure: 1}) {
		t.Fatalf("counters %+v: the reads went on after the outcome", got)
	}
}

// A board that cannot be read is "not read" with the class of the error and
// the call; no partial list of its tasks is given; the rest of the project is
// read and the client takes the next call (NFT-7).
func TestProjectSnapshot_ABoardThatFailsIsNotReadAndTheRestOfTheProjectIsRead(t *testing.T) {
	for _, c := range []struct {
		name  string
		rule  func(f *fixture)
		class client.Class
		call  string
	}{
		{"403 on the columns", func(f *fixture) {
			f.w.AddRule(weeektest.Rule{Path: "/tm/board-columns", Query: map[string]string{"boardId": "22"}, Action: weeektest.Respond(403, "")})
		}, client.ClassForbidden, "GET /tm/board-columns"},
		{"404 on the columns", func(f *fixture) {
			f.w.AddRule(weeektest.Rule{Path: "/tm/board-columns", Query: map[string]string{"boardId": "22"}, Action: weeektest.Respond(404, "")})
		}, client.ClassNotFound, "GET /tm/board-columns"},
		{"422 on a page", func(f *fixture) {
			f.w.AddRule(weeektest.Rule{Path: "/tm/tasks", Query: map[string]string{"boardId": "22", "offset": "100"}, Action: weeektest.Respond(422, "")})
		}, client.ClassRequestRejected, "GET /tm/tasks"},
		{"500 on the first page", func(f *fixture) {
			f.w.AddRule(weeektest.Rule{Path: "/tm/tasks", Query: map[string]string{"boardId": "22"}, Action: weeektest.Respond(500, "")})
		}, client.ClassUnavailable, "GET /tm/tasks"},
		{"cut connection on the second page", func(f *fixture) {
			f.w.AddRule(weeektest.Rule{Path: "/tm/tasks", Query: map[string]string{"boardId": "22", "offset": "100"}, Action: weeektest.Abort(-1)})
		}, client.ClassUnavailable, "GET /tm/tasks"},
		{"a page that is not JSON", func(f *fixture) {
			f.w.AddRule(weeektest.Rule{Path: "/tm/tasks", Query: map[string]string{"boardId": "22", "offset": "100"}, Action: weeektest.Respond(200, "not json")})
		}, client.ClassContractViolation, "GET /tm/tasks"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, 3)
			addBoards(f, 130)
			c.rule(f)
			cl := f.client()
			snap, err := cl.ProjectSnapshot(ctx, pid, false)
			if err != nil {
				t.Fatalf("an error of one board is not an error of the snapshot: %v", err)
			}
			bad := boardByID(t, snap, bid3)
			if bad.Read || bad.Err == nil || bad.Err.Class != c.class || bad.Err.Call != c.call {
				t.Fatalf("board 22 = read %v err %+v, want class %s of %s", bad.Read, bad.Err, c.class, c.call)
			}
			if bad.Tasks != nil || bad.Columns != nil {
				t.Fatalf("a not-read board carries data: %d tasks, %d columns", len(bad.Tasks), len(bad.Columns))
			}
			if bad.Err.Level != client.LevelBoard {
				t.Fatalf("level %s, want board", bad.Err.Level)
			}
			for _, id := range []int64{bid, bid2, bid4} {
				if b := boardByID(t, snap, id); !b.Read {
					t.Fatalf("board %d was not read after the failure of board 22", id)
				}
			}
			// The client is not stopped.
			if _, err := cl.Projects(ctx); err != nil {
				t.Fatalf("the client stopped after the error of a board: %v", err)
			}
		})
	}
}

// Many unavailable boards in a row stay errors of their boards: the client has
// no threshold of a series, so the boards after three sick ones are read too.
func TestProjectSnapshot_ManyUnavailableBoardsInARowDoNotRaiseTheLevel(t *testing.T) {
	f := newFixture(t, 1)
	addBoards(f, 1)
	f.w.FailBoard(bid, weeektest.Respond(503, ""))
	f.w.FailBoard(bid2, weeektest.Respond(503, ""))
	f.w.FailBoard(bid3, weeektest.Respond(503, ""))
	snap, err := f.client().ProjectSnapshot(ctx, pid, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{bid, bid2, bid3} {
		if b := boardByID(t, snap, id); b.Read || b.Err.Class != client.ClassUnavailable {
			t.Fatalf("board %d = %+v", id, b)
		}
	}
	if !boardByID(t, snap, bid4).Read {
		t.Fatal("the board after three sick ones was not read")
	}
}

func TestProjectSnapshot_AnErrorOfTheBindingOrPassLevelIsTheOnlyResultAndStopsTheClient(t *testing.T) {
	for _, c := range []struct {
		name   string
		rule   weeektest.Rule
		class  client.Class
		level  client.Level
		hint   time.Duration
		reqMax int
	}{
		{"401 on the columns of a board", weeektest.Rule{Path: "/tm/board-columns", Query: map[string]string{"boardId": "22"}, Action: weeektest.Respond(401, "")}, client.ClassTokenRejected, client.LevelBinding, 0, 0},
		{"429 on a page", weeektest.Rule{Path: "/tm/tasks", Query: map[string]string{"boardId": "22"}, Action: weeektest.Respond(429, "", "Retry-After", "45")}, client.ClassRateLimited, client.LevelPass, 45 * time.Second, 0},
		{"403 on the project list", weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(403, "")}, client.ClassForbidden, client.LevelBinding, 0, 1},
		{"500 on the project list", weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(500, "")}, client.ClassUnavailable, client.LevelPass, 0, 1},
		{"404 on the board list", weeektest.Rule{Path: "/tm/boards", Action: weeektest.Respond(404, "")}, client.ClassNotFound, client.LevelBinding, 0, 2},
		{"500 on the board list", weeektest.Rule{Path: "/tm/boards", Action: weeektest.Respond(500, "")}, client.ClassUnavailable, client.LevelPass, 0, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, 2)
			addBoards(f, 2)
			f.w.AddRule(c.rule)
			cl := f.client()
			snap, err := cl.ProjectSnapshot(ctx, pid, true)
			ce := requireClass(t, err, c.class)
			if ce.Level != c.level || ce.RetryAfter != c.hint {
				t.Fatalf("level %s hint %v, want %s %v", ce.Level, ce.RetryAfter, c.level, c.hint)
			}
			if len(snap.Boards) != 0 || snap.Tags != nil {
				t.Fatalf("the boards read before the error were handed out: %+v", snap)
			}
			n := len(f.w.Log())
			if c.reqMax > 0 && n != c.reqMax {
				t.Fatalf("%d requests, want %d", n, c.reqMax)
			}
			if _, err2 := cl.Projects(ctx); err2 != err {
				t.Fatalf("the next call answered %v, want the same error", err2)
			}
			if len(f.w.Log()) != n {
				t.Fatal("the stopped client sent a request")
			}
		})
	}
}

func TestProjectSnapshot_TagsThatCannotBeReadAreAStateNotReadAndTheRestWorks(t *testing.T) {
	for _, status := range []int{404, 500, 422} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			f := newFixture(t, 2)
			f.w.AddRule(weeektest.Rule{Path: "/ws/tags", Action: weeektest.Respond(status, "")})
			cl := f.client()
			snap, err := cl.ProjectSnapshot(ctx, pid, true)
			if err != nil {
				t.Fatal(err)
			}
			if snap.TagsRead || snap.TagsErr == nil || snap.TagsErr.Level != client.LevelTags {
				t.Fatalf("tags: read %v err %+v", snap.TagsRead, snap.TagsErr)
			}
			if !boardByID(t, snap, bid).Read {
				t.Fatal("the boards were not read")
			}
			if _, err := cl.Projects(ctx); err != nil {
				t.Fatalf("the client stopped after an error of the tag list: %v", err)
			}
		})
	}
	for _, c := range []struct {
		status int
		class  client.Class
		level  client.Level
	}{
		{401, client.ClassTokenRejected, client.LevelBinding},
		{403, client.ClassForbidden, client.LevelBinding},
		{429, client.ClassRateLimited, client.LevelPass},
	} {
		t.Run(fmt.Sprintf("%d is an error of the snapshot", c.status), func(t *testing.T) {
			f := newFixture(t, 2)
			f.w.AddRule(weeektest.Rule{Path: "/ws/tags", Action: weeektest.Respond(c.status, "")})
			_, err := f.client().ProjectSnapshot(ctx, pid, true)
			if ce := requireClass(t, err, c.class); ce.Level != c.level {
				t.Fatalf("level %s, want %s", ce.Level, c.level)
			}
		})
	}
}

// A task on several boards is in the list of each of them with its column on
// that board; nothing is merged by the client.
func TestProjectSnapshot_ATaskOnSeveralBoardsIsInTheListOfEveryBoardWithItsOwnColumn(t *testing.T) {
	f := newFixture(t, 0)
	addBoards(f, 0)
	f.w.AddTask(weeektest.TaskSpec{ID: 5, Title: "Shared", Places: []weeektest.Place{{Board: bid, Column: colDone}, {Board: bid3, Column: colB3}}})
	snap, err := f.client().ProjectSnapshot(ctx, pid, false)
	if err != nil {
		t.Fatal(err)
	}
	a, b := boardByID(t, snap, bid).Tasks, boardByID(t, snap, bid3).Tasks
	if len(a) != 1 || a[0].ColumnID != colDone || len(b) != 1 || b[0].ColumnID != colB3 {
		t.Fatalf("board 20: %+v, board 22: %+v", a, b)
	}
}

func TestProjectSnapshot_TasksCarryAssigneesTagsAndTheThreeAnswersAboutAssignees(t *testing.T) {
	f := newFixture(t, 0)
	place := []weeektest.Place{{Board: bid, Column: colTodo}}
	f.w.AddTask(weeektest.TaskSpec{ID: 1, Places: place, Assignees: []string{" ABC-1 ", "def-2"}, Tags: []int64{3, 1}})
	f.w.AddTask(weeektest.TaskSpec{ID: 2, Places: place, AssigneesNull: true, Tags: []int64{}})
	f.w.AddTask(weeektest.TaskSpec{ID: 3, Places: place, AssigneesAbsent: true, TagsAbsent: true})
	f.w.AddTask(weeektest.TaskSpec{ID: 4, Places: place, Override: map[string]string{"assignees": `["ok", 5]`}})
	f.w.AddTask(weeektest.TaskSpec{ID: 6, Places: place, Override: map[string]string{"tags": `[1, "x"]`}})
	f.w.AddTask(weeektest.TaskSpec{ID: 7, Places: place, Override: map[string]string{"assignees": `[""]`}})
	snap, err := f.client().ProjectSnapshot(ctx, pid, false)
	if err != nil {
		t.Fatal(err)
	}
	tasks := map[int64]client.Task{}
	for _, tk := range boardByID(t, snap, bid).Tasks {
		tasks[tk.ID] = tk
	}
	if got := tasks[1]; !got.AssigneesKnown || !reflect.DeepEqual(got.Assignees, []string{"abc-1", "def-2"}) || !got.TagsKnown || !reflect.DeepEqual(got.Tags, []int64{3, 1}) {
		t.Fatalf("task 1 = %+v", got)
	}
	if got := tasks[2]; !got.AssigneesKnown || len(got.Assignees) != 0 || !got.TagsKnown || len(got.Tags) != 0 {
		t.Fatalf("a null assignees is known and empty: %+v", got)
	}
	if got := tasks[3]; got.AssigneesKnown || got.TagsKnown {
		t.Fatalf("an absent key is no data: %+v", got)
	}
	skipped := map[int64]string{}
	for _, s := range boardByID(t, snap, bid).Skipped {
		skipped[s.ID] = s.Reason
	}
	want := map[int64]string{4: client.SkipAssignees, 6: client.SkipTags, 7: client.SkipAssignees}
	if !reflect.DeepEqual(skipped, want) {
		t.Fatalf("skipped %v, want %v", skipped, want)
	}
}

// ---- Levels: the table "class × kind of call" of the client spec

func TestLevels_FollowTheTableOfClassAndKindOfCall(t *testing.T) {
	type callFn func(c *client.Client) error
	projects := func(c *client.Client) error { _, err := c.Projects(ctx); return err }
	boards := func(c *client.Client) error { _, err := c.Boards(ctx, pid); return err }
	columns := func(c *client.Client) error { _, err := c.Columns(ctx, bid); return err }
	tags := func(c *client.Client) error { _, err := c.Tags(ctx); return err }
	complete := func(c *client.Client) error { return c.Complete(ctx, 1) }
	comments := func(c *client.Client) error { _, err := c.Comments(ctx, 1); return err }
	confirm := func(c *client.Client) error {
		_, err := c.Confirm(ctx, 1, bid, client.Expect{Completed: boolp(true)})
		return err
	}
	me := func(c *client.Client) error { _, err := c.Me(ctx); return err }
	members := func(c *client.Client) error { _, err := c.Members(ctx); return err }
	checkToken := func(c *client.Client) error { _, err := c.CheckToken(ctx, weeektest.RandomToken(t)); return err }

	B, P, D, K, G, S := client.LevelBinding, client.LevelPass, client.LevelBoard, client.LevelTask, client.LevelTags, client.LevelScreen
	table := []struct {
		name   string
		path   string
		call   callFn
		levels map[int]client.Level // 401, 403, 429, 404 and 500
	}{
		{"project list", "/tm/projects", projects, map[int]client.Level{401: B, 403: B, 429: P, 404: P, 500: P}},
		{"board list", "/tm/boards", boards, map[int]client.Level{401: B, 403: B, 429: P, 404: B, 500: P}},
		{"columns of a board", "/tm/board-columns", columns, map[int]client.Level{401: B, 403: D, 429: P, 404: D, 500: D}},
		{"tag list", "/ws/tags", tags, map[int]client.Level{401: B, 403: B, 429: P, 404: G, 500: G}},
		{"write of a task", "/tm/tasks/{id}/complete", complete, map[int]client.Level{401: B, 403: K, 429: P, 404: K, 500: K}},
		{"confirming read of a task", "/tm/tasks/{id}", confirm, map[int]client.Level{401: B, 403: K, 429: P, 404: K, 500: K}},
		{"comments of a task", "/tm/tasks/{id}/comments", comments, map[int]client.Level{401: B, 403: K, 429: P, 404: K, 500: K}},
		{"profile", "/user/me", me, map[int]client.Level{401: S, 403: S, 429: S, 404: S, 500: S}},
		{"members", "/ws/members", members, map[int]client.Level{401: S, 403: S, 429: S, 404: S, 500: S}},
		{"token check", "/ws", checkToken, map[int]client.Level{401: S, 403: S, 429: S, 404: S, 500: S}},
	}
	for _, row := range table {
		for status, want := range row.levels {
			t.Run(fmt.Sprintf("%s %d", row.name, status), func(t *testing.T) {
				f := newFixture(t, 1)
				f.w.AddRule(weeektest.Rule{Path: row.path, Nth: 1, Action: weeektest.Respond(status, "")})
				cl := f.client()
				err := row.call(cl)
				var ce *client.Error
				if err == nil {
					t.Fatal("no error")
				}
				ce = requireAnyClass(t, err)
				if ce.Level != want || client.LevelOf(err) != want {
					t.Fatalf("level %s, want %s (%v)", ce.Level, want, err)
				}
				// The client stops exactly on the two upper levels.
				n := len(f.w.Log())
				err2 := projects(cl)
				stopped := len(f.w.Log()) == n
				if stopped != want.Latches() {
					t.Fatalf("stopped = %v after an error of the level %s", stopped, want)
				}
				if stopped && err2 == nil {
					t.Fatal("a stopped client answered without an error")
				}
			})
		}
	}
	// A misconfiguration is an error of the pass on every kind of call.
	for name, call := range map[string]callFn{"projects": projects, "comments": comments, "members": members, "write": complete} {
		f := newFixture(t, 1)
		cl := f.clientWith(f.tm, map[string]string{client.EnvRequestTimeout: "0"})
		if ce := requireAnyClass(t, call(cl)); ce.Class != client.ClassMisconfigured || ce.Level != client.LevelPass {
			t.Fatalf("%s: %+v", name, ce)
		}
	}
}

func requireAnyClass(t *testing.T, err error) *client.Error {
	t.Helper()
	var ce *client.Error
	if !errors.As(err, &ce) {
		t.Fatalf("%v is not a client Error", err)
	}
	return ce
}

// ---- 429

func TestRateLimit_NoRequestStartsAfter429AndTheErrorCarriesTheHint(t *testing.T) {
	f := newFixture(t, 3)
	f.w.AddRule(weeektest.Rule{Path: "/tm/boards", Nth: 1, Action: weeektest.Respond(429, "", "Retry-After", "90")})
	cl := f.client()
	_, err := cl.ProjectSnapshot(ctx, pid, true)
	ce := requireClass(t, err, client.ClassRateLimited)
	if ce.RetryAfter != 90*time.Second || ce.Level != client.LevelPass {
		t.Fatalf("429 = %+v", ce)
	}
	n := len(f.w.Log())
	for _, call := range []func() error{
		func() error { _, err := cl.Projects(ctx); return err },
		func() error { return cl.Complete(ctx, 1) },
		func() error { _, err := cl.Comments(ctx, 1); return err },
		func() error { _, err := cl.Members(ctx); return err },
	} {
		if err := call(); err != ce {
			t.Fatalf("a call after the 429 answered %v", err)
		}
	}
	if len(f.w.Log()) != n {
		t.Fatal("a request was started after the 429")
	}
	// The moment of the answer is in the journal for the check "not before the hint".
	if e := f.w.Log()[n-1]; e.Status != 429 || e.At.IsZero() {
		t.Fatalf("the 429 entry = %+v", e)
	}
}

func TestRateLimit_OfSeveralAnswersInFlightTheErrorCarriesTheLargestHint(t *testing.T) {
	f := newFixture(t, 1)
	addBoards(f, 1)
	f.w.SetDelay(80 * time.Millisecond)
	f.w.AddRule(weeektest.Rule{Path: "/tm/board-columns", Query: map[string]string{"boardId": "20"}, Action: weeektest.Respond(429, "", "Retry-After", "10")})
	f.w.AddRule(weeektest.Rule{Path: "/tm/board-columns", Query: map[string]string{"boardId": "21"}, Action: weeektest.Respond(429, "", "Retry-After", "60")})
	f.w.AddRule(weeektest.Rule{Path: "/tm/board-columns", Query: map[string]string{"boardId": "22"}, Action: weeektest.Respond(429, "", "Retry-After", "20")})
	f.w.AddRule(weeektest.Rule{Path: "/tm/board-columns", Query: map[string]string{"boardId": "23"}, Action: weeektest.Respond(429, "", "Retry-After", "5")})
	cl := f.clientWith(f.tm, map[string]string{client.EnvReadConcurrency: "8"})
	_, err := cl.ProjectSnapshot(ctx, pid, false)
	ce := requireClass(t, err, client.ClassRateLimited)
	if ce.RetryAfter != 60*time.Second {
		t.Fatalf("hint %v, want the largest, 60s", ce.RetryAfter)
	}
	if got := cl.Latched(); got == nil {
		t.Fatal("the client is not stopped")
	}
	// The column reads of the four boards were in flight together; no page was
	// started after the first answer.
	if got := cl.Counters(); got.Structure != 2+4 {
		t.Fatalf("counters %+v: want the two lists and the four column reads", got)
	}
}

// ---- Parallel reading

func TestReadConcurrency_NeverMoreRequestsInFlightThanStatedAndWritesAreAlone(t *testing.T) {
	f := newFixture(t, 4)
	for i := int64(0); i < 6; i++ {
		id := 30 + i
		f.w.AddBoard(weeektest.BoardSpec{ID: id, ProjectID: pid, Name: fmt.Sprintf("Sprint %d", id)})
		f.w.AddColumn(weeektest.ColumnSpec{ID: 3000 + id, BoardID: id, Name: "Todo"})
		f.w.AddTask(weeektest.TaskSpec{ID: 500 + id, Title: "T", Places: []weeektest.Place{{Board: id, Column: 3000 + id}}})
	}
	f.w.SetDelay(40 * time.Millisecond)
	cl := f.clientWith(f.tm, map[string]string{client.EnvReadConcurrency: "3"})
	done := make(chan error, 1)
	go func() { _, err := cl.ProjectSnapshot(ctx, pid, true); done <- err }()
	for i := 1; i <= 3; i++ {
		if err := cl.Complete(ctx, int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if m := f.w.MaxConcurrent(); m > 3 || m < 2 {
		t.Fatalf("MaxConcurrent = %d, want 2 or 3 (the stated bound is 3)", m)
	}
	for _, e := range f.w.Log() {
		if e.Kind == client.KindWrite && e.Concurrent != 1 {
			t.Fatalf("a write ran with %d requests in flight: %s %s", e.Concurrent, e.Method, e.Path)
		}
	}
}

// The request count is the formula, whatever the concurrency: the same
// requests, in another order, and the same result in the order of the list.
func TestReadConcurrency_DoesNotChangeTheRequestsOrTheResult(t *testing.T) {
	f := newFixture(t, 120)
	addBoards(f, 230)
	f.w.AddTag(weeektest.TagSpec{ID: 1, Title: "x"})
	f.w.SetDelay(5 * time.Millisecond)
	run := func(cl *client.Client, from, to string) (client.ProjectSnapshot, []string, client.Counters) {
		f.w.Mark(from)
		snap, err := cl.ProjectSnapshot(ctx, pid, true)
		if err != nil {
			t.Fatal(err)
		}
		f.w.Mark(to)
		var lines []string
		for _, e := range f.w.Window(from, to) {
			lines = append(lines, e.Method+" "+e.Path+"?"+e.Query.Encode())
		}
		sort.Strings(lines)
		return snap, lines, cl.Counters()
	}
	s1, l1, c1 := run(f.client(), "a", "b")
	s2, l2, c2 := run(f.clientWith(f.tm, map[string]string{client.EnvReadConcurrency: "4"}), "b", "c")
	if !reflect.DeepEqual(l1, l2) || c1 != c2 {
		t.Fatalf("the requests differ: %d vs %d lines, %+v vs %+v", len(l1), len(l2), c1, c2)
	}
	if !reflect.DeepEqual(s1, s2) {
		t.Fatal("the snapshot differs with the concurrency")
	}
}

func TestReadConcurrency_AWrongValueIsAMisconfigurationOfEveryCallAndNothingLeaves(t *testing.T) {
	for _, bad := range []string{"0", "-1", "abc", "1.5", "2x", "+3"} {
		t.Run(bad, func(t *testing.T) {
			f := newFixture(t, 1)
			cl := f.clientWith(f.tm, map[string]string{client.EnvReadConcurrency: bad})
			for _, call := range []func() error{
				func() error { _, err := cl.Projects(ctx); return err },
				func() error { _, err := cl.ProjectSnapshot(ctx, pid, true); return err },
				func() error { return cl.Complete(ctx, 1) },
			} {
				ce := requireClass(t, call(), client.ClassMisconfigured)
				if ce.Reason != client.ReasonReadConcurrency || !strings.Contains(ce.Error(), client.EnvReadConcurrency) || ce.Level != client.LevelPass {
					t.Fatalf("error = %+v", ce)
				}
			}
			if len(f.w.Log()) != 0 || cl.Counters().Total() != 0 {
				t.Fatal("a request left a misconfigured client")
			}
		})
	}
}

func TestParseReadConcurrency_DefaultOneNoUpperBound(t *testing.T) {
	for _, c := range []struct {
		in  string
		n   int
		set bool
		ok  bool
	}{
		{"", 1, false, true}, {"  ", 1, false, true}, {"1", 1, true, true}, {" 7 ", 7, true, true},
		{"1000000", 1000000, true, true}, {"0", 0, true, false}, {"-2", 0, true, false}, {"x", 0, true, false},
	} {
		n, set, err := client.ParseReadConcurrency(c.in)
		if (err == nil) != c.ok || (c.ok && (n != c.n || set != c.set)) {
			t.Fatalf("%q: %d %v %v", c.in, n, set, err)
		}
	}
	if n, _, err := client.ParseReadConcurrency("99999999999999999999999"); err != nil || n < 1<<30 {
		t.Fatalf("an enormous value is a bound, not an error: %d %v", n, err)
	}
}
