package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П: the client over HTTP against the fake WEEEK. The tests here never
// read the environment of the process except the one that proves the real
// variable works: the address reaches the client through Options.Env, so they
// need no serialization among themselves.

const (
	pid     = int64(10)
	bid     = int64(20)
	bid2    = int64(21)
	colTodo = int64(100)
	colDone = int64(101)
	colX    = int64(900) // a column of the other board
)

var ctx = context.Background()

// fixture is a World with one project, two boards, three columns and n tasks
// on the binding board, a server, a token manager and the clients built on
// them. At the end of every test it checks three things at once: the journal
// has no "unknown route" (the client writes nothing but the three writes),
// the counters of all its clients equal the journal of the server, and the
// token value is nowhere in the journal.
type fixture struct {
	t       *testing.T
	w       *weeektest.World
	srv     *weeektest.Server
	tok     string
	tm      *weeektest.TokenManager
	clients []*client.Client
	// limit is the number of requests the clients may have in flight at the
	// server together: the sum of their read concurrency (guard О10).
	limit int
}

func newFixture(t *testing.T, tasks int) *fixture {
	t.Helper()
	w := weeektest.NewWorld()
	tok := weeektest.RandomToken(t)
	w.AcceptToken(tok, "old")
	w.AddProject(weeektest.ProjectSpec{ID: pid, Name: "Project"})
	w.AddBoard(weeektest.BoardSpec{ID: bid, ProjectID: pid, Name: "Board"})
	w.AddBoard(weeektest.BoardSpec{ID: bid2, ProjectID: pid, Name: "Other board", IsPrivate: true})
	w.AddColumn(weeektest.ColumnSpec{ID: colTodo, BoardID: bid, Name: "Todo"})
	w.AddColumn(weeektest.ColumnSpec{ID: colDone, BoardID: bid, Name: "Done"})
	w.AddColumn(weeektest.ColumnSpec{ID: colX, BoardID: bid2, Name: "Elsewhere"})
	for i := 1; i <= tasks; i++ {
		w.AddTask(weeektest.TaskSpec{ID: int64(i), Title: fmt.Sprintf("Task %d", i), Places: []weeektest.Place{{Board: bid, Column: colTodo}}})
	}
	srv := weeektest.NewServer(t, w)
	f := &fixture{t: t, w: w, srv: srv, tok: tok, tm: weeektest.NewTokenManager(t, tok, srv.Host())}
	t.Cleanup(f.verify)
	return f
}

// verify is the common end of every test of the layer.
func (f *fixture) verify() {
	f.t.Helper()
	if u := f.w.UnknownRoutes(); len(u) > 0 {
		f.t.Errorf("the journal has %d request(s) to an unknown route, first: %s %s", len(u), u[0].Method, u[0].Path)
	}
	var sum client.Counters
	for _, c := range f.clients {
		n := c.Counters()
		sum.Structure += n.Structure
		sum.Task += n.Task
		sum.Write += n.Write
		sum.Comments += n.Comments
		sum.Screen += n.Screen
	}
	if got := f.w.Counts(); got != sum {
		f.t.Errorf("the counters of the clients %+v differ from the journal of the server %+v", sum, got)
	}
	// Guard О10: a request outside the table of calls, a body key of a tag
	// write besides `tags` and more requests in flight than the clients are
	// allowed are violations. The token value is checked below.
	for _, e := range f.w.Log() {
		if len(e.ExtraKeys) > 0 {
			f.t.Errorf("the journal has a tag write with the body keys %v besides tags: %s %s", e.ExtraKeys, e.Method, e.Path)
		}
	}
	// A request whose answer never came (cut, hung) is released by the server
	// when it notices the closed connection, a moment after the client moved
	// on: an overlap with it is not the client's.
	cut := false
	for _, e := range f.w.Log() {
		cut = cut || e.Status == 0
	}
	if m := f.w.MaxConcurrent(); m > f.limit && !cut {
		f.t.Errorf("%d requests were in flight at the server, the clients allow %d", m, f.limit)
	}
	dump, _ := json.Marshal(f.w.Log())
	if weeektest.ContainsToken(string(dump), f.tok) {
		f.t.Error("the token value is in the journal of the server")
	}
}

// envFunc is the environment of a client: the address of the server and
// whatever the test adds.
func (f *fixture) envFunc(extra map[string]string) func(string) string {
	vals := map[string]string{client.EnvAPIURL: f.srv.URL()}
	for k, v := range extra {
		vals[k] = v
	}
	return func(k string) string { return vals[k] }
}

// client builds a client on the token manager and the server.
func (f *fixture) client(mod ...func(*client.Options)) *client.Client {
	f.t.Helper()
	return f.clientWith(f.tm, nil, mod...)
}

// clientWith builds a client on another opener and extra environment.
func (f *fixture) clientWith(opener token.Opener, extraEnv map[string]string, mod ...func(*client.Options)) *client.Client {
	f.t.Helper()
	opts := client.Options{Env: f.envFunc(extraEnv), Version: "vtest"}
	for _, m := range mod {
		m(&opts)
	}
	c := client.New(opener, opts)
	f.t.Cleanup(c.Close)
	f.clients = append(f.clients, c)
	n, _, err := client.ParseReadConcurrency(opts.Env(client.EnvReadConcurrency))
	if err != nil {
		n = 1
	}
	f.limit += n
	return c
}

// oneBoard leaves the project with the board of the binding alone: the tests
// that count requests or script the answers of a task list read a project of
// one board.
func (f *fixture) oneBoard() { f.w.OperatorRemoveBoard(bid2) }

// readBoard reads the project and returns the board of the id. The error is the
// one that ended the read of the project, else the one that left the board
// unread; an unread board carries no columns and no tasks.
func readBoard(cl client.ProjectAPI, id int64) (client.BoardSnapshot, error) {
	snap, err := cl.ProjectSnapshot(ctx, pid, false)
	if err != nil {
		return client.BoardSnapshot{}, err
	}
	for _, b := range snap.Boards {
		if b.Board.ID != id {
			continue
		}
		if b.Err != nil {
			return b, b.Err
		}
		return b, nil
	}
	return client.BoardSnapshot{}, fmt.Errorf("the project has no board %d", id)
}

// taskQueries returns the queries of the task-list requests in the journal.
func (f *fixture) taskQueries() []weeektest.Entry {
	var out []weeektest.Entry
	for _, e := range f.w.Log() {
		if e.Method == "GET" && e.Path == "/tm/tasks" {
			out = append(out, e)
		}
	}
	return out
}

// reads returns the journal entries of the reads of one task.
func (f *fixture) taskReads() []weeektest.Entry {
	var out []weeektest.Entry
	for _, e := range f.w.Log() {
		if e.Kind == client.KindTask {
			out = append(out, e)
		}
	}
	return out
}

func requireClass(t *testing.T, err error, want client.Class) *client.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want class %s", want)
	}
	var ce *client.Error
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a client Error, want class %s", err, want)
	}
	if ce.Class != want {
		t.Fatalf("class %s (%v), want %s", ce.Class, err, want)
	}
	return ce
}

func ids(tasks []client.Task) []int64 {
	out := make([]int64, len(tasks))
	for i, t := range tasks {
		out[i] = t.ID
	}
	return out
}

func rawTask(id, col int64) string {
	return fmt.Sprintf(`{"id":%d,"isCompleted":false,"isDeleted":false,"boardId":%d,"boardColumnId":%d}`, id, bid, col)
}

func rawPage(hasMore bool, tasks ...string) string {
	return `{"success":true,"tasks":[` + strings.Join(tasks, ",") + `],"hasMore":` + strconv.FormatBool(hasMore) + `}`
}

func boolp(v bool) *bool { return &v }

func within(t *testing.T, d time.Duration, what string, f func()) {
	t.Helper()
	start := time.Now()
	f()
	if el := time.Since(start); el > d {
		t.Fatalf("%s took %v, more than %v", what, el, d)
	}
}
