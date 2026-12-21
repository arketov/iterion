package weeektest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// Parity of the two fakes (testing spec, "Состав"): one set of scenarios runs
// over the HTTP server with the real client and over the in-memory twin, and
// both must give the same results, the same counters by kind and the same
// journal. A twin that drifts from the client would let the tests of the pass
// pass on rules the client does not follow.

type result struct {
	trace    []string
	counters client.Counters
	journal  []string
}

func journalShape(w *World) []string {
	var out []string
	for _, e := range w.Log() {
		out = append(out, fmt.Sprintf("%d %s %s ?%s %q kind=%d %s %d token=%s", e.Seq, e.Method, e.Path, e.Query.Encode(), e.Body, e.Kind, e.Decision, e.Status, e.Token))
	}
	return out
}

// diff tells how two results differ; empty when they do not.
func diff(a, b result) string {
	var out []string
	if a.counters != b.counters {
		out = append(out, fmt.Sprintf("counters %+v vs %+v", a.counters, b.counters))
	}
	for _, p := range []struct {
		what string
		a, b []string
	}{{"trace", a.trace, b.trace}, {"journal", a.journal, b.journal}} {
		if len(p.a) != len(p.b) {
			out = append(out, fmt.Sprintf("%s has %d lines vs %d", p.what, len(p.a), len(p.b)))
			continue
		}
		for i := range p.a {
			if p.a[i] != p.b[i] {
				out = append(out, fmt.Sprintf("%s line %d: %q vs %q", p.what, i, p.a[i], p.b[i]))
				break
			}
		}
	}
	return strings.Join(out, "; ")
}

func errLine(err error) string {
	if err == nil {
		return "ok"
	}
	var ce *client.Error
	if errors.As(err, &ce) {
		return fmt.Sprintf("%s %q status=%d task=%d hint=%v", ce.Class, ce.Call, ce.Status, ce.TaskID, ce.RetryAfter)
	}
	return "other: " + err.Error()
}

func taskLine(t client.Task) string {
	return fmt.Sprintf("%d/%d/col%d/c=%v/d=%v/%s", t.ID, t.ParentID, t.ColumnID, t.Completed, t.Deleted, t.Title)
}

func snapLines(s client.Snapshot, err error) []string {
	out := []string{"snapshot " + errLine(err)}
	if err != nil {
		return out
	}
	out = append(out, fmt.Sprintf("outcome=%d columns=%d tasks=%d skipped=%d", s.Outcome, len(s.Columns), len(s.Tasks), len(s.Skipped)))
	for _, c := range s.Columns {
		out = append(out, fmt.Sprintf("column %d %s board=%d", c.ID, c.Name, c.BoardID))
	}
	for _, t := range s.Tasks {
		out = append(out, taskLine(t))
	}
	return out
}

type scenario struct {
	name     string
	tasks    int
	pageSize int
	setup    func(w *World)
	run      func(api client.API, tok string) []string
}

func boolPtr(v bool) *bool { return &v }

var parityScenarios = []scenario{
	{name: "snapshot of 250 tasks", tasks: 250, run: func(api client.API, tok string) []string {
		s, err := api.Snapshot(context.Background(), pid, bid)
		return snapLines(s, err)
	}},
	{name: "snapshot of 126 tasks", tasks: 126, run: func(api client.API, tok string) []string {
		s, err := api.Snapshot(context.Background(), pid, bid)
		return snapLines(s, err)
	}},
	{name: "snapshot of an empty board", tasks: 0, run: func(api client.API, tok string) []string {
		s, err := api.Snapshot(context.Background(), pid, bid)
		return snapLines(s, err)
	}},
	{name: "snapshot with a page size of 30", tasks: 100, pageSize: 30, run: func(api client.API, tok string) []string {
		s, err := api.Snapshot(context.Background(), pid, bid)
		return snapLines(s, err)
	}},
	{name: "project and board missing", tasks: 3,
		setup: func(w *World) { w.OperatorRemoveProject(pid) },
		run: func(api client.API, tok string) []string {
			s, err := api.Snapshot(context.Background(), pid, bid)
			return snapLines(s, err)
		}},
	{name: "board missing", tasks: 3,
		setup: func(w *World) { w.OperatorRemoveBoard(bid) },
		run: func(api client.API, tok string) []string {
			s, err := api.Snapshot(context.Background(), pid, bid)
			return snapLines(s, err)
		}},
	{name: "structure lists", tasks: 2, run: func(api client.API, tok string) []string {
		ctx := context.Background()
		ps, err1 := api.Projects(ctx)
		bs, err2 := api.Boards(ctx, pid)
		cs, err3 := api.Columns(ctx, bid)
		return []string{errLine(err1), fmt.Sprint(ps), errLine(err2), fmt.Sprint(bs), errLine(err3), fmt.Sprint(cs)}
	}},
	{name: "write, write and one confirming read", tasks: 3, run: func(api client.API, tok string) []string {
		ctx := context.Background()
		e1 := api.MoveToColumn(ctx, 1, colB)
		e2 := api.Complete(ctx, 1)
		c, e3 := api.Confirm(ctx, 1, bid, client.Expect{Column: colB, Completed: boolPtr(true)})
		e4 := api.Complete(ctx, 2)
		e5 := api.Uncomplete(ctx, 2)
		c2, e6 := api.Confirm(ctx, 2, bid, client.Expect{Completed: boolPtr(false)})
		return []string{errLine(e1), errLine(e2), errLine(e3), taskLine(c.Task), errLine(e4), errLine(e5), errLine(e6), taskLine(c2.Task)}
	}},
	{name: "success key sucess", tasks: 1,
		setup: func(w *World) {
			w.SetSuccessKey(WriteBoardColumn, "sucess")
			w.SetSuccessKey(WriteUncomplete, "sucess")
		},
		run: func(api client.API, tok string) []string {
			ctx := context.Background()
			return []string{errLine(api.MoveToColumn(ctx, 1, colB)), errLine(api.Complete(ctx, 1)), errLine(api.Uncomplete(ctx, 1))}
		}},
	{name: "success without change", tasks: 1,
		setup: func(w *World) {
			w.AddRule(Rule{Path: "/tm/tasks/{id}/complete", Nth: 1, Action: NoChange()})
		},
		run: func(api client.API, tok string) []string {
			ctx := context.Background()
			e1 := api.Complete(ctx, 1)
			_, e2 := api.Confirm(ctx, 1, bid, client.Expect{Completed: boolPtr(true)})
			_, e3 := api.Projects(ctx)
			return []string{errLine(e1), errLine(e2), errLine(e3)}
		}},
	{name: "move into another board's column", tasks: 1, run: func(api client.API, tok string) []string {
		return []string{errLine(api.MoveToColumn(context.Background(), 1, colX))}
	}},
	{name: "task gone between the write and the read", tasks: 2,
		setup: func(w *World) {
			w.AddRule(Rule{Path: "/tm/tasks/{id}/complete", Nth: 1, After: func(w *World) { w.OperatorDelete(1) }})
		},
		run: func(api client.API, tok string) []string {
			ctx := context.Background()
			e1 := api.Complete(ctx, 1)
			c, e2 := api.Confirm(ctx, 1, bid, client.Expect{Completed: boolPtr(true)})
			_, e3 := api.Projects(ctx)
			return []string{errLine(e1), errLine(e2), fmt.Sprint(c.Gone), errLine(e3)}
		}},
	{name: "404 on the confirming read", tasks: 1,
		setup: func(w *World) { w.AddRule(Rule{Path: "/tm/tasks/{id}", Action: Respond(404, "")}) },
		run: func(api client.API, tok string) []string {
			_, err := api.Confirm(context.Background(), 1, bid, client.Expect{Completed: boolPtr(true)})
			return []string{errLine(err)}
		}},
	{name: "read of another task", tasks: 2,
		setup: func(w *World) {
			w.AddRule(Rule{Path: "/tm/tasks/{id}", Action: ReplaceRead(TaskSpec{ID: 2, Places: []Place{{Board: bid, Column: colA}}})})
		},
		run: func(api client.API, tok string) []string {
			_, err := api.Confirm(context.Background(), 1, bid, client.Expect{Completed: boolPtr(true)})
			return []string{errLine(err)}
		}},
	{name: "429 with a hint", tasks: 1,
		setup: func(w *World) {
			w.AddRule(Rule{Path: "/tm/projects", Nth: 1, Action: Respond(429, "", "Retry-After", "120")})
		},
		run: func(api client.API, tok string) []string {
			ctx := context.Background()
			_, e1 := api.Projects(ctx)
			_, e2 := api.Projects(ctx)
			return []string{errLine(e1), errLine(e2)}
		}},
	{name: "401 for a token the server does not know", tasks: 1,
		setup: func(w *World) {
			for tok := range w.tokens {
				delete(w.tokens, tok)
			}
		},
		run: func(api client.API, tok string) []string {
			s, err := api.Snapshot(context.Background(), pid, bid)
			_, e2 := api.Projects(context.Background())
			return append(snapLines(s, err), errLine(e2))
		}},
	{name: "500 on the second page", tasks: 250,
		setup: func(w *World) {
			w.AddRule(Rule{Path: "/tm/tasks", Query: map[string]string{"offset": "100"}, Action: Respond(500, "")})
		},
		run: func(api client.API, tok string) []string {
			s, err := api.Snapshot(context.Background(), pid, bid)
			return snapLines(s, err)
		}},
	{name: "connection closed on the first page", tasks: 5,
		setup: func(w *World) { w.AddRule(Rule{Path: "/tm/tasks", Nth: 1, Action: Abort(-1)}) },
		run: func(api client.API, tok string) []string {
			s, err := api.Snapshot(context.Background(), pid, bid)
			return snapLines(s, err)
		}},
	{name: "redirect", tasks: 1,
		setup: func(w *World) {
			w.AddRule(Rule{Path: "/tm/projects", Nth: 1, Action: Respond(301, "", "Location", "http://elsewhere.invalid/")})
		},
		run: func(api client.API, tok string) []string {
			_, err := api.Projects(context.Background())
			return []string{errLine(err)}
		}},
	{name: "check of a token", tasks: 0,
		setup: func(w *World) { w.SetWorkspace("77", "Synthetic") },
		run: func(api client.API, tok string) []string {
			ws, err := api.CheckToken(context.Background(), tok)
			_, err2 := api.CheckToken(context.Background(), "wkt_not_accepted")
			return []string{errLine(err), fmt.Sprintf("%+v", ws), errLine(err2)}
		}},
}

// runParity runs a scenario over the HTTP server (the real client) and over
// the twin, each on a World of its own built the same way.
func runParity(t *testing.T, sc scenario) (httpRes, memRes result) {
	t.Helper()
	build := func() (*World, string) {
		w, tok := newWorld(t, sc.tasks)
		if sc.setup != nil {
			sc.setup(w)
		}
		return w, tok
	}

	wh, tok := build()
	srv := NewServer(t, wh)
	cl := client.New(NewTokenManager(t, tok, srv.Host()), client.Options{
		Env:      func(k string) string { return map[string]string{client.EnvAPIURL: srv.URL()}[k] },
		PageSize: sc.pageSize,
	})
	t.Cleanup(cl.Close)

	wm, tokM := build()
	mem := NewMemory(wm, tokM)
	if sc.pageSize > 0 {
		mem.WithPageSize(sc.pageSize)
	}

	httpRes = result{trace: sc.run(cl, tok), counters: cl.Counters(), journal: journalShape(wh)}
	memRes = result{trace: sc.run(mem, tokM), counters: mem.Counters(), journal: journalShape(wm)}
	if got := wh.Counts(); got != httpRes.counters {
		t.Fatalf("%s: the client counted %+v, the journal of the server has %+v", sc.name, httpRes.counters, got)
	}
	if got := wm.Counts(); got != memRes.counters {
		t.Fatalf("%s: the twin counted %+v, its journal has %+v", sc.name, memRes.counters, got)
	}
	if u := wh.UnknownRoutes(); len(u) > 0 {
		t.Fatalf("%s: unknown route in the journal of the server: %+v", sc.name, u)
	}
	return httpRes, memRes
}

func TestParity_BothFakesGiveTheSameResultsCountersAndJournal(t *testing.T) {
	for _, sc := range parityScenarios {
		t.Run(sc.name, func(t *testing.T) {
			h, m := runParity(t, sc)
			if d := diff(h, m); d != "" {
				t.Fatalf("the HTTP client and the in-memory twin differ: %s", d)
			}
			if len(h.trace) == 0 {
				t.Fatal("the scenario produced no trace: it proves nothing")
			}
		})
	}
}

// The negative control: the comparison does see a difference. The same
// scenario on worlds that differ in one rule is not equal.
func TestParity_TheComparisonSeesADifference(t *testing.T) {
	sc := scenario{name: "control", tasks: 3, run: func(api client.API, tok string) []string {
		s, err := api.Snapshot(context.Background(), pid, bid)
		return snapLines(s, err)
	}}
	h, m := runParity(t, sc)
	if d := diff(h, m); d != "" {
		t.Fatalf("the control scenario differs on its own: %s", d)
	}
	broken := m
	broken.trace = append([]string(nil), m.trace...)
	broken.trace[len(broken.trace)-1] += " (changed)"
	if diff(h, broken) == "" {
		t.Fatal("a changed trace was not noticed")
	}
	broken = m
	broken.counters.Structure++
	if diff(h, broken) == "" {
		t.Fatal("a changed counter was not noticed")
	}
	broken = m
	broken.journal = m.journal[:len(m.journal)-1]
	if diff(h, broken) == "" {
		t.Fatal("a changed journal was not noticed")
	}
}

// The twin refuses what only a wire can reproduce, loudly: it must not give an
// answer the client would give differently.
func TestMemory_RefusesWhatOnlyTheWireCanReproduce(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(w *World)
	}{
		{"a raw 2xx body", func(w *World) {
			w.AddRule(Rule{Path: "/tm/projects", Action: Respond(200, `{"success":true,"projects":[]}`)})
		}},
		{"an Override", func(w *World) { w.AddProject(ProjectSpec{ID: 7, Override: map[string]string{"id": "1.5"}}) }},
		{"foreign tasks in a list", func(w *World) { w.LeakForeignTasks(true) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, tok := newWorld(t, 1)
			c.setup(w)
			defer func() {
				if recover() == nil {
					t.Fatal("the twin answered")
				}
			}()
			_, _ = NewMemory(w, tok).Snapshot(context.Background(), pid, bid)
		})
	}
}
