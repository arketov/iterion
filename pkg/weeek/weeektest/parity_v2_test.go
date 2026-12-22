package weeektest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// Parity of the two fakes for the v2 operations (testing spec, "Состав"): one
// list of scenarios runs over the HTTP server with the real client and over the
// in-memory twin, and both must give the same results, the same errors with
// the same levels and gate marks, the same counters by the five kinds and the
// same journal. Every failure of a scenario is data of the world (a rule, a
// switch of the contract, a hook), never code of the twin.

func errLineV2(err error) string {
	if err == nil {
		return "ok"
	}
	var ce *client.Error
	if errors.As(err, &ce) {
		return fmt.Sprintf("%s %q status=%d task=%d hint=%v level=%s cap=%s closed=%v reason=%q",
			ce.Class, ce.Call, ce.Status, ce.TaskID, ce.RetryAfter, ce.Level, ce.Capability, ce.GateClosed, ce.Reason)
	}
	return "other: " + err.Error()
}

func taskLineV2(t client.Task) string {
	return fmt.Sprintf("%s/as=%v:%v/tags=%v:%v", taskLine(t), t.AssigneesKnown, t.Assignees, t.TagsKnown, t.Tags)
}

func projectSnapLines(s client.ProjectSnapshot, err error) []string {
	out := []string{"project snapshot " + errLineV2(err)}
	if err != nil {
		return out
	}
	out = append(out, fmt.Sprintf("outcome=%d name=%q boards=%d tagsRead=%v tags=%v", s.Outcome, s.ProjectName, len(s.Boards), s.TagsRead, s.Tags))
	if s.TagsErr != nil {
		out = append(out, "tags error "+errLineV2(s.TagsErr))
	}
	for _, b := range s.Boards {
		out = append(out, fmt.Sprintf("board %d %q read=%v columns=%d tasks=%d skipped=%d", b.Board.ID, b.Board.Name, b.Read, len(b.Columns), len(b.Tasks), len(b.Skipped)))
		if b.Err != nil {
			out = append(out, "  not read: "+errLineV2(b.Err))
		}
		for _, c := range b.Columns {
			out = append(out, fmt.Sprintf("  column %d %s board=%d", c.ID, c.Name, c.BoardID))
		}
		for _, t := range b.Tasks {
			out = append(out, "  "+taskLineV2(t))
		}
	}
	return out
}

type scenarioV2 struct {
	name  string
	tasks int
	setup func(w *World)
	run   func(api client.ProjectAPI) []string
}

// v2World adds to the world of the v1 scenarios two boards (22 with 130 tasks,
// 23 with two columns), members, tags and an owner of the token.
func v2World(w *World) {
	w.AddBoard(BoardSpec{ID: 22, ProjectID: pid, Name: "Sprint"})
	w.AddBoard(BoardSpec{ID: 23, ProjectID: pid, Name: "Next"})
	w.AddColumn(ColumnSpec{ID: 300, BoardID: 22, Name: "Todo"})
	w.AddColumn(ColumnSpec{ID: 400, BoardID: 23, Name: "Todo"})
	w.AddColumn(ColumnSpec{ID: 401, BoardID: 23, Name: "Done"})
	for i := 0; i < 130; i++ {
		w.AddTask(TaskSpec{ID: int64(1000 + i), Title: fmt.Sprintf("S%d", i), Places: []Place{{Board: 22, Column: 300}},
			Assignees: []string{"AB-1"}, Tags: []int64{1}})
	}
	w.AddMember(MemberSpec{ID: "AB-1", FirstName: "Ann"})
	w.AddMember(MemberSpec{ID: "cd-2", FirstName: "Bob", LastName: "Lee"})
	w.AddTag(TagSpec{ID: 1, Title: "bug"})
	w.AddTag(TagSpec{ID: 2, Title: "bug"})
	w.AddComment(1, CommentSpec{AuthorID: "AB-1", Text: "first", CreatedAt: time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)})
}

func snap(withTags bool) func(api client.ProjectAPI) []string {
	return func(api client.ProjectAPI) []string {
		s, err := api.ProjectSnapshot(context.Background(), pid, withTags)
		return projectSnapLines(s, err)
	}
}

// commentsThenWrites reads the comments of tasks 1..n and tries a creation
// after each; it shows the gates of the two capabilities.
func commentsThenWrites(n int) func(api client.ProjectAPI) []string {
	return func(api client.ProjectAPI) []string {
		ctx := context.Background()
		var out []string
		for id := int64(1); id <= int64(n); id++ {
			cs, err := api.Comments(ctx, id)
			out = append(out, fmt.Sprintf("read %d: %s %v", id, errLineV2(err), cs))
			res, err := api.CreateComment(ctx, id, fmt.Sprintf("text %d", id))
			out = append(out, fmt.Sprintf("create %d: %s confirmed=%v %v", id, errLineV2(err), res.Confirmed, res.Comment))
		}
		return out
	}
}

// tagsAndConfirm writes the tag set of tasks 1..n and confirms each write with
// the guard of the task as the pass read it.
func tagsAndConfirm(n int) func(api client.ProjectAPI) []string {
	return func(api client.ProjectAPI) []string {
		ctx := context.Background()
		var out []string
		for id := int64(1); id <= int64(n); id++ {
			err := api.SetTags(ctx, id, []int64{2, 1, 2})
			out = append(out, fmt.Sprintf("set %d: %s", id, errLineV2(err)))
			if err != nil {
				continue
			}
			g := &client.Guard{Title: fmt.Sprintf("Task %d", id), Column: colA}
			conf, err := api.Confirm(ctx, id, bid, client.Expect{TagsSet: true, Tags: []int64{1, 2}, Guard: g})
			out = append(out, fmt.Sprintf("confirm %d: %s gone=%v %s", id, errLineV2(err), conf.Gone, taskLineV2(conf.Task)))
		}
		return out
	}
}

var parityScenariosV2 = []scenarioV2{
	{name: "project snapshot with tags", tasks: 3, setup: v2World, run: snap(true)},
	{name: "project snapshot without tags", tasks: 3, setup: v2World, run: snap(false)},
	{name: "project missing", tasks: 3, setup: func(w *World) { v2World(w); w.OperatorRemoveProject(pid) }, run: snap(true)},
	{name: "a board that is not readable: 403 on its columns", tasks: 3,
		setup: func(w *World) { v2World(w); w.FailBoard(22, Respond(403, "")) }, run: snap(false)},
	{name: "a board that fails on its second page: 500", tasks: 3,
		setup: func(w *World) {
			v2World(w)
			w.AddRule(Rule{Path: "/tm/tasks", Query: map[string]string{"boardId": "22", "offset": "100"}, Action: Respond(500, "")})
		}, run: snap(false)},
	{name: "a board cut by the connection", tasks: 3,
		setup: func(w *World) { v2World(w); w.FailBoard(23, Abort(-1)) }, run: snap(false)},
	{name: "401 on the columns of a board ends the snapshot", tasks: 3,
		setup: func(w *World) { v2World(w); w.FailBoard(22, Respond(401, "")) },
		run: func(api client.ProjectAPI) []string {
			out := snap(false)(api)
			_, err := api.Projects(context.Background())
			return append(out, "then "+errLineV2(err))
		}},
	{name: "429 with a hint on a page", tasks: 3,
		setup: func(w *World) {
			v2World(w)
			w.AddRule(Rule{Path: "/tm/tasks", Query: map[string]string{"boardId": "22"}, Action: Respond(429, "", "Retry-After", "45")})
		},
		run: func(api client.ProjectAPI) []string {
			out := snap(true)(api)
			_, err := api.Projects(context.Background())
			return append(out, "then "+errLineV2(err))
		}},
	{name: "404 on the board list is an error of the binding", tasks: 3,
		setup: func(w *World) { v2World(w); w.AddRule(Rule{Path: "/tm/boards", Action: Respond(404, "")}) }, run: snap(true)},
	{name: "tags that cannot be read", tasks: 3,
		setup: func(w *World) { v2World(w); w.AddRule(Rule{Path: "/ws/tags", Action: Respond(404, "")}) },
		run: func(api client.ProjectAPI) []string {
			out := snap(true)(api)
			_, err := api.Projects(context.Background())
			return append(out, "then "+errLineV2(err))
		}},
	{name: "403 on the tag list is an error of the binding", tasks: 3,
		setup: func(w *World) { v2World(w); w.AddRule(Rule{Path: "/ws/tags", Action: Respond(403, "")}) }, run: snap(true)},
	{name: "three answers about assignees and tags", tasks: 0,
		setup: func(w *World) {
			p := []Place{{Board: bid, Column: colA}}
			w.AddTask(TaskSpec{ID: 1, Places: p, Assignees: []string{"A "}, Tags: []int64{2, 1}})
			w.AddTask(TaskSpec{ID: 2, Places: p, AssigneesNull: true, TagsAbsent: true})
			w.AddTask(TaskSpec{ID: 3, Places: p, AssigneesAbsent: true})
		}, run: snap(false)},
	{name: "a task on two boards", tasks: 0,
		setup: func(w *World) {
			w.AddTask(TaskSpec{ID: 1, Places: []Place{{Board: bid, Column: colA}, {Board: bid2, Column: colX}}})
		}, run: snap(false)},
	{name: "screen calls", tasks: 0, setup: v2World,
		run: func(api client.ProjectAPI) []string {
			ctx := context.Background()
			ms, e1 := api.Members(ctx)
			me, e2 := api.Me(ctx)
			ts, e3 := api.Tags(ctx)
			return []string{errLineV2(e1), fmt.Sprint(ms), errLineV2(e2), me, errLineV2(e3), fmt.Sprint(ts)}
		}},
	{name: "screen calls refused: 401 and 429", tasks: 0,
		setup: func(w *World) {
			w.AddRule(Rule{Path: "/ws/members", Action: Respond(401, "")})
			w.AddRule(Rule{Path: "/user/me", Action: Respond(429, "", "Retry-After", "5")})
		},
		run: func(api client.ProjectAPI) []string {
			ctx := context.Background()
			_, e1 := api.Members(ctx)
			_, e2 := api.Me(ctx)
			_, e3 := api.Projects(ctx)
			return []string{errLineV2(e1), errLineV2(e2), errLineV2(e3)}
		}},
	{name: "comments: the correct contract", tasks: 3, setup: v2World, run: commentsThenWrites(3)},
	{name: "comments read: no endpoint closes the gate", tasks: 4,
		setup: func(w *World) { v2World(w); w.SetContract(client.CapCommentsRead, CommentsReadNoEndpoint) }, run: commentsThenWrites(4)},
	{name: "comments read: a body not by the form", tasks: 4,
		setup: func(w *World) { v2World(w); w.SetContract(client.CapCommentsRead, CommentsReadBadBody) }, run: commentsThenWrites(4)},
	{name: "comments read: hasMore", tasks: 4,
		setup: func(w *World) { v2World(w); w.SetContract(client.CapCommentsRead, CommentsReadHasMore) }, run: commentsThenWrites(4)},
	{name: "comments write: 405", tasks: 4,
		setup: func(w *World) { v2World(w); w.SetContract(client.CapCommentsWrite, CommentsWriteNoEndpoint) }, run: commentsThenWrites(4)},
	{name: "comments write: 422", tasks: 4,
		setup: func(w *World) { v2World(w); w.SetContract(client.CapCommentsWrite, CommentsWriteRejects) }, run: commentsThenWrites(4)},
	{name: "comments write: no comment in the answer", tasks: 4,
		setup: func(w *World) { v2World(w); w.SetContract(client.CapCommentsWrite, CommentsWriteNoComment) }, run: commentsThenWrites(4)},
	{name: "comments write: accepted and not shown", tasks: 2,
		setup: func(w *World) { v2World(w); w.SetContract(client.CapCommentsWrite, CommentsWriteNotShown) }, run: commentsThenWrites(2)},
	{name: "comments write: the stored form is wrapped", tasks: 2,
		setup: func(w *World) { v2World(w); w.SetContract(client.CapCommentsWrite, CommentsWriteWrapped) }, run: commentsThenWrites(2)},
	{name: "comments write: the connection is cut after the write", tasks: 3,
		setup: func(w *World) {
			v2World(w)
			w.AddRule(Rule{Method: "POST", Path: "/tm/tasks/{id}/comments", Nth: 1, Action: Abort(-1)})
		},
		run: commentsThenWrites(3)},
	{name: "comments: a task deleted after a success is no event of the gate", tasks: 3,
		setup: func(w *World) {
			v2World(w)
			w.AddRule(Rule{Method: "GET", Path: "/tm/tasks/{id}/comments", Nth: 1, After: func(w *World) { w.OperatorVanish(1) }})
		},
		run: func(api client.ProjectAPI) []string {
			ctx := context.Background()
			var out []string
			for _, id := range []int64{1, 1, 1, 2} {
				cs, err := api.Comments(ctx, id)
				out = append(out, fmt.Sprintf("read %d: %s %d", id, errLineV2(err), len(cs)))
			}
			return out
		}},
	{name: "tags write and confirmation: the correct contract", tasks: 3, setup: v2World, run: tagsAndConfirm(2)},
	{name: "tags write: a side write closes the gate at once", tasks: 3,
		setup: func(w *World) { v2World(w); w.SetContract(client.CapTagsWrite, TagsWriteSideEffect) }, run: tagsAndConfirm(3)},
	{name: "tags write: 2xx without a change", tasks: 4,
		setup: func(w *World) { v2World(w); w.SetContract(client.CapTagsWrite, TagsWriteNoChange) }, run: tagsAndConfirm(4)},
	{name: "tags write: 405", tasks: 3,
		setup: func(w *World) { v2World(w); w.SetContract(client.CapTagsWrite, TagsWriteNoEndpoint) }, run: tagsAndConfirm(3)},
	{name: "tags write: the task is gone between the write and the read", tasks: 2,
		setup: func(w *World) {
			v2World(w)
			w.AddRule(Rule{Method: "PUT", Path: "/tm/tasks/{id}", Nth: 1, After: func(w *World) { w.OperatorDelete(1) }})
		}, run: tagsAndConfirm(2)},
	{name: "the contract is confirmed between the passes", tasks: 3,
		setup: func(w *World) {
			v2World(w)
			w.SetContract(client.CapCommentsRead, CommentsReadNoEndpoint)
			w.AddRule(Rule{Path: "/tm/tasks/{id}/comments", Method: "GET", Nth: 1, After: func(w *World) { w.SetContract(client.CapCommentsRead, ContractOK) }})
		}, run: commentsThenWrites(3)},
}

// runParityV2 runs a scenario over the HTTP server (the real client) and over
// the twin, each on a World of its own built the same way.
func runParityV2(t *testing.T, sc scenarioV2) (httpRes, memRes result) {
	t.Helper()
	build := func() (*World, string) {
		w, tok := newWorld(t, sc.tasks)
		w.SetTokenOwner(tok, ownerID)
		// One moment for every comment the two worlds create, so that their
		// traces can be equal.
		w.SetClock(func() time.Time { return time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC) })
		if sc.setup != nil {
			sc.setup(w)
		}
		return w, tok
	}
	wh, tok := build()
	srv := NewServer(t, wh)
	cl := client.New(NewTokenManager(t, tok, srv.Host()), client.Options{
		Env: func(k string) string { return map[string]string{client.EnvAPIURL: srv.URL()}[k] },
	})
	t.Cleanup(cl.Close)
	wm, tokM := build()
	mem := NewMemory(wm, tokM)

	httpRes = result{trace: sc.run(cl), counters: cl.Counters(), journal: journalShape(wh)}
	memRes = result{trace: sc.run(mem), counters: mem.Counters(), journal: journalShape(wm)}
	if got := wh.Counts(); got != httpRes.counters {
		t.Fatalf("%s: the client counted %+v, the journal of the server has %+v", sc.name, httpRes.counters, got)
	}
	if got := wm.Counts(); got != memRes.counters {
		t.Fatalf("%s: the twin counted %+v, its journal has %+v", sc.name, memRes.counters, got)
	}
	// The guard О10 on both journals: nothing outside the table of calls, no
	// body key of a tag write besides `tags`, no token value.
	for name, w := range map[string]*World{"server": wh, "twin": wm} {
		if u := w.UnknownRoutes(); len(u) > 0 {
			t.Fatalf("%s: unknown route in the journal of the %s: %+v", sc.name, name, u)
		}
		for _, e := range w.Log() {
			if len(e.ExtraKeys) > 0 {
				t.Fatalf("%s: a tag write with extra keys %v in the journal of the %s", sc.name, e.ExtraKeys, name)
			}
		}
	}
	return httpRes, memRes
}

func TestParityV2_BothFakesGiveTheSameResultsErrorsCountersAndJournal(t *testing.T) {
	for _, sc := range parityScenariosV2 {
		t.Run(sc.name, func(t *testing.T) {
			h, m := runParityV2(t, sc)
			if d := diff(h, m); d != "" {
				t.Fatalf("the HTTP client and the in-memory twin differ: %s", d)
			}
			if len(h.trace) == 0 || len(h.journal) == 0 {
				t.Fatal("the scenario produced no trace or no requests: it proves nothing")
			}
		})
	}
}

// The scenarios are not vacuous: the gate and the levels show in the traces.
func TestParityV2_TheScenariosReachTheInterestingOutcomes(t *testing.T) {
	want := map[string]string{
		"comments read: no endpoint closes the gate":       "closed=true",
		"tags write: a side write closes the gate at once": "contract_unconfirmed",
		"a board that is not readable: 403 on its columns": "level=board",
		"429 with a hint on a page":                        "hint=45s",
		"comments write: no comment in the answer":         "confirmed=false",
		"tags that cannot be read":                         "level=tags",
		"screen calls refused: 401 and 429":                "level=screen",
		"401 on the columns of a board ends the snapshot":  "then token_rejected",
	}
	for _, sc := range parityScenariosV2 {
		needle, ok := want[sc.name]
		if !ok {
			continue
		}
		h, _ := runParityV2(t, sc)
		if !strings.Contains(strings.Join(h.trace, "\n"), needle) {
			t.Fatalf("%s: the trace does not contain %q:\n%s", sc.name, needle, strings.Join(h.trace, "\n"))
		}
	}
}

// The negative control: the comparison sees a difference in the new counters,
// the error marks and the journal.
func TestParityV2_TheComparisonSeesADifferenceInTheNewKindsAndMarks(t *testing.T) {
	sc := scenarioV2{name: "control", tasks: 2, setup: v2World, run: commentsThenWrites(2)}
	h, m := runParityV2(t, sc)
	if d := diff(h, m); d != "" {
		t.Fatalf("the control scenario differs on its own: %s", d)
	}
	b := m
	b.counters.Comments++
	if diff(h, b) == "" {
		t.Fatal("a changed comments counter was not noticed")
	}
	b = m
	b.counters.Screen++
	if diff(h, b) == "" {
		t.Fatal("a changed screen counter was not noticed")
	}
	b = m
	b.trace = append([]string(nil), m.trace...)
	b.trace[0] += " closed=true"
	if diff(h, b) == "" {
		t.Fatal("a changed mark was not noticed")
	}
}

// The twin refuses what only a wire can reproduce, also in v2.
func TestMemoryV2_RefusesAnOverrideOfAMemberAndAWrongCommentTime(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(w *World)
		call  func(m *Memory)
	}{
		{"an Override of a member", func(w *World) { w.AddMember(MemberSpec{ID: "a", Override: map[string]string{"id": "5"}}) },
			func(m *Memory) { _, _ = m.Members(context.Background()) }},
		{"an Override of a comment", func(w *World) {
			w.AddComment(1, CommentSpec{Text: "x", Override: map[string]string{"createdAt": `"yesterday"`}})
		}, func(m *Memory) { _, _ = m.Comments(context.Background(), 1) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, tok := newWorld(t, 1)
			c.setup(w)
			defer func() {
				if recover() == nil {
					t.Fatal("the twin answered")
				}
			}()
			c.call(NewMemory(w, tok))
		})
	}
}
