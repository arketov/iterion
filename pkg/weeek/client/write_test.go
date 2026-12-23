package client_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// ---- Writes and the confirming read (client spec, "Сценарии записи")

// FT-18.3: a normal write costs exactly one confirming read per task, not one
// per write. Three tasks with 2, 1 and 1 writes: 4 writes, 3 reads, and one
// GET /tm/tasks/{id} for each task; a task that was not written is not read.
func TestConfirm_ExactlyOneReadPerTaskWithWrites(t *testing.T) {
	f := newFixture(t, 4)
	f.w.OperatorComplete(2)
	cl := f.client()

	if err := cl.MoveToColumn(ctx, 1, colDone); err != nil {
		t.Fatalf("move: %v", err)
	}
	if err := cl.Complete(ctx, 1); err != nil {
		t.Fatalf("complete: %v", err)
	}
	c1, err := cl.Confirm(ctx, 1, bid, client.Expect{Column: colDone, Completed: boolp(true)})
	if err != nil || c1.Gone || c1.Task.ColumnID != colDone || !c1.Task.Completed {
		t.Fatalf("task 1: %+v, %v", c1, err)
	}
	if err := cl.Uncomplete(ctx, 2); err != nil {
		t.Fatalf("un-complete: %v", err)
	}
	c2, err := cl.Confirm(ctx, 2, bid, client.Expect{Completed: boolp(false)})
	if err != nil || c2.Task.Completed || c2.Task.ColumnID != colTodo {
		t.Fatalf("task 2: %+v, %v", c2, err)
	}
	if err := cl.Complete(ctx, 3); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if _, err := cl.Confirm(ctx, 3, bid, client.Expect{Completed: boolp(true)}); err != nil {
		t.Fatalf("task 3: %v", err)
	}

	if got, want := cl.Counters(), (client.Counters{Task: 3, Write: 4}); got != want {
		t.Fatalf("counters = %+v, want %+v", got, want)
	}
	reads := map[string]int{}
	for _, e := range f.taskReads() {
		reads[e.Path]++
	}
	if fmt.Sprint(reads) != "map[/tm/tasks/1:1 /tm/tasks/2:1 /tm/tasks/3:1]" {
		t.Fatalf("reads per task = %v", reads)
	}
	if st, _ := f.w.Task(4); st.Completed || st.Places[0].Column != colTodo {
		t.Fatalf("task 4 was touched: %+v", st)
	}
}

func TestWrites_AreSentToTheCallsOfTheTableAndChangeTheTask(t *testing.T) {
	f := newFixture(t, 1)
	cl := f.client()
	steps := []struct {
		do   func() error
		want string
	}{
		{func() error { return cl.MoveToColumn(ctx, 1, colDone) }, "POST /tm/tasks/1/board-column"},
		{func() error { return cl.Complete(ctx, 1) }, "POST /tm/tasks/1/complete"},
		{func() error { return cl.Uncomplete(ctx, 1) }, "POST /tm/tasks/1/un-complete"},
	}
	for i, s := range steps {
		if err := s.do(); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		e := f.w.Log()[i]
		if e.Method+" "+e.Path != s.want {
			t.Fatalf("step %d went to %s %s, want %s", i, e.Method, e.Path, s.want)
		}
	}
	if e := f.w.Log()[0]; e.Body != `{"boardColumnId":101}` {
		t.Fatalf("the move sent %q", e.Body)
	}
	if st, _ := f.w.Task(1); st.Completed || st.Places[0].Column != colDone {
		t.Fatalf("task = %+v", st)
	}
}

// FT-18.1: 200 with a success key that did not change the task. The write is
// accepted, the confirming read finds the difference: "write not confirmed"
// carrying the task, the writes, the expected and the read values. The write
// is not repeated. The failure is one of the task (client spec v2, "Защёлка"):
// the client takes the next calls.
func TestConfirm_SuccessWithoutChangeIsAWriteNotConfirmed(t *testing.T) {
	f := newFixture(t, 1)
	f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/complete", Nth: 1, Action: weeektest.NoChange()})
	cl := f.client()
	if err := cl.Complete(ctx, 1); err != nil {
		t.Fatalf("the answer of the write was refused: %v", err)
	}
	_, err := cl.Confirm(ctx, 1, bid, client.Expect{Completed: boolp(true)})
	ce := requireClass(t, err, client.ClassWriteUnconfirmed)
	if ce.TaskID != 1 || ce.Write == nil || fmt.Sprint(ce.Write.Writes) != "[complete]" ||
		ce.Write.Expected != "completed true" || ce.Write.Actual != "completed false" || ce.Write.Why == "" {
		t.Fatalf("error = %+v, write = %+v", ce, ce.Write)
	}
	if st, _ := f.w.Task(1); st.Completed {
		t.Fatal("the task was changed")
	}
	if ce.Level != client.LevelTask || cl.Latched() != nil {
		t.Fatalf("level = %q, latched = %v; want a failure of the task that stops nothing", ce.Level, cl.Latched())
	}
	n := len(f.w.Log())
	if _, err := cl.Projects(ctx); err != nil {
		t.Fatalf("the next call was refused: %v", err)
	}
	if len(f.w.Log()) != n+1 {
		t.Fatalf("the next call made %d requests, want 1", len(f.w.Log())-n)
	}
	writes := 0
	for _, e := range f.w.Log() {
		if e.Kind == client.KindWrite {
			writes++
		}
	}
	if writes != 1 {
		t.Fatalf("%d writes, want 1: the write was repeated", writes)
	}
}

func TestConfirm_TheColumnAndTheFlagAreComparedOnlyWhenExpected(t *testing.T) {
	t.Run("column not changed by the write", func(t *testing.T) {
		f := newFixture(t, 1)
		f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/board-column", Nth: 1, Action: weeektest.NoChange()})
		cl := f.client()
		if err := cl.MoveToColumn(ctx, 1, colDone); err != nil {
			t.Fatal(err)
		}
		_, err := cl.Confirm(ctx, 1, bid, client.Expect{Column: colDone})
		ce := requireClass(t, err, client.ClassWriteUnconfirmed)
		if ce.Write.Actual != fmt.Sprintf("column %d", colTodo) || ce.Write.Expected != fmt.Sprintf("column %d", colDone) {
			t.Fatalf("write = %+v", ce.Write)
		}
	})
	t.Run("a hand edit of what the write did not touch is no alarm", func(t *testing.T) {
		f := newFixture(t, 1)
		// A person moves the task in the pause between the write and the read.
		f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/complete", Nth: 1, After: func(w *weeektest.World) { w.OperatorMove(1, colDone) }})
		cl := f.client()
		if err := cl.Complete(ctx, 1); err != nil {
			t.Fatal(err)
		}
		conf, err := cl.Confirm(ctx, 1, bid, client.Expect{Completed: boolp(true)})
		if err != nil || conf.Task.ColumnID != colDone {
			t.Fatalf("a flag-only confirmation failed on the column: %+v, %v", conf, err)
		}
	})
}

func TestConfirm_SuccessKeySpellings(t *testing.T) {
	t.Run("the misspelt key is accepted", func(t *testing.T) {
		f := newFixture(t, 1)
		f.w.SetSuccessKey(weeektest.WriteBoardColumn, "sucess")
		f.w.SetSuccessKey(weeektest.WriteUncomplete, "sucess")
		cl := f.client()
		if err := cl.MoveToColumn(ctx, 1, colDone); err != nil {
			t.Fatalf("sucess on board-column: %v", err)
		}
		if err := cl.Complete(ctx, 1); err != nil {
			t.Fatalf("success on complete: %v", err)
		}
		if err := cl.Uncomplete(ctx, 1); err != nil {
			t.Fatalf("sucess on un-complete: %v", err)
		}
	})
	for _, c := range []struct {
		name string
		act  weeektest.Action
	}{
		{"success false", weeektest.Respond(200, `{"success":false}`)},
		{"sucess false", weeektest.Respond(200, `{"sucess":false}`)},
		{"no key", weeektest.Respond(200, `{"ok":true}`)},
		{"empty body", weeektest.Respond(200, ``)},
		{"204", weeektest.Respond(204, ``)},
		{"not JSON", weeektest.Respond(200, `done`)},
		{"success as a string", weeektest.Respond(200, `{"success":"true"}`)},
		{"redirect", weeektest.Respond(302, ``, "Location", "/elsewhere")},
		{"404", weeektest.Respond(404, `{"success":false}`)},
		{"422", weeektest.Respond(422, `{"success":false}`)},
	} {
		t.Run(c.name+" is not a confirmation", func(t *testing.T) {
			f := newFixture(t, 1)
			f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/complete", Action: c.act})
			cl := f.client()
			ce := requireClass(t, cl.Complete(ctx, 1), client.ClassWriteUnconfirmed)
			if ce.TaskID != 1 || ce.Call != "POST /tm/tasks/1/complete" {
				t.Fatalf("error = %+v", ce)
			}
			if st, _ := f.w.Task(1); st.Completed {
				t.Fatal("the task changed")
			}
		})
	}
}

// A move into a column of another board is refused by the fake with 422; the
// client reports "write not confirmed", not a request error.
func TestWrite_MoveIntoAColumnOfAnotherBoardIsAWriteNotConfirmed(t *testing.T) {
	f := newFixture(t, 1)
	err := f.client().MoveToColumn(ctx, 1, colX)
	ce := requireClass(t, err, client.ClassWriteUnconfirmed)
	if ce.Status != 422 {
		t.Fatalf("status %d", ce.Status)
	}
	if st, _ := f.w.Task(1); st.Places[0].Column != colTodo {
		t.Fatal("the task moved")
	}
}

// The task vanished between the write and the read: the fake serves it with
// isDeleted true. It is the outcome "task gone", not an error, and the client
// goes on.
func TestConfirm_ADeletedTaskIsTheOutcomeGoneAndNotAnError(t *testing.T) {
	f := newFixture(t, 2)
	f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/complete", Nth: 1, After: func(w *weeektest.World) { w.OperatorDelete(1) }})
	cl := f.client()
	if err := cl.Complete(ctx, 1); err != nil {
		t.Fatal(err)
	}
	conf, err := cl.Confirm(ctx, 1, bid, client.Expect{Completed: boolp(true)})
	if err != nil || !conf.Gone {
		t.Fatalf("confirmation = %+v, %v", conf, err)
	}
	if _, err := cl.Projects(ctx); err != nil {
		t.Fatalf("an outcome stopped the client: %v", err)
	}
}

func TestConfirm_EveryMismatchIsAWriteNotConfirmedWithItsReason(t *testing.T) {
	onBoard := []weeektest.Place{{Board: bid, Column: colTodo}}
	for _, c := range []struct {
		name   string
		act    weeektest.Action
		expect client.Expect
		why    string
	}{
		{"another task", weeektest.ReplaceRead(weeektest.TaskSpec{ID: 2, Places: onBoard}),
			client.Expect{Completed: boolp(true)}, "another task"},
		{"the task has no place on the board", weeektest.ReplaceRead(weeektest.TaskSpec{ID: 1, Places: []weeektest.Place{{Board: bid2, Column: colX}}}),
			client.Expect{Column: colDone}, "not defined"},
		{"the task has no column", weeektest.ReplaceRead(weeektest.TaskSpec{ID: 1, Places: []weeektest.Place{{Board: bid}}}),
			client.Expect{Column: colDone}, "not defined"},
		{"another column", weeektest.ReplaceRead(weeektest.TaskSpec{ID: 1, Places: onBoard}),
			client.Expect{Column: colDone}, "column differs"},
		{"another flag", weeektest.ReplaceRead(weeektest.TaskSpec{ID: 1, Completed: false, Places: onBoard}),
			client.Expect{Completed: boolp(true)}, "flag differs"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, 2)
			f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}", Action: c.act})
			cl := f.client()
			_, err := cl.Confirm(ctx, 1, bid, c.expect)
			ce := requireClass(t, err, client.ClassWriteUnconfirmed)
			if ce.Write == nil || !strings.Contains(ce.Write.Why, c.why) || ce.TaskID != 1 {
				t.Fatalf("error = %+v, write = %+v", ce, ce.Write)
			}
		})
	}
}

// A 404 on the confirming read cannot be told from a vanished route, so it is
// "write not confirmed", never "task deleted" and never "not found".
func TestConfirm_Answer404OnTheReadIsAWriteNotConfirmed(t *testing.T) {
	f := newFixture(t, 1)
	f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}", Action: weeektest.Respond(404, `{"success":false}`)})
	cl := f.client()
	_, err := cl.Confirm(ctx, 1, bid, client.Expect{Completed: boolp(true)})
	ce := requireClass(t, err, client.ClassWriteUnconfirmed)
	if ce.Status != 404 || ce.Write == nil {
		t.Fatalf("error = %+v", ce)
	}
}

// The classes of a failed write or read follow the status like the reads do:
// 401, 403, 429 and 5xx keep their own classes on the calls 6-9.
func TestWrite_TransportAndAuthFailuresKeepTheirOwnClasses(t *testing.T) {
	for _, c := range []struct {
		status int
		class  client.Class
	}{
		{401, client.ClassTokenRejected}, {403, client.ClassForbidden}, {429, client.ClassRateLimited},
		{408, client.ClassUnavailable}, {500, client.ClassUnavailable}, {502, client.ClassUnavailable},
	} {
		t.Run(fmt.Sprint(c.status), func(t *testing.T) {
			f := newFixture(t, 1)
			f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/complete", Action: weeektest.Respond(c.status, "")})
			requireClass(t, f.client().Complete(ctx, 1), c.class)

			f2 := newFixture(t, 1)
			f2.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}", Action: weeektest.Respond(c.status, "")})
			_, err := f2.client().Confirm(ctx, 1, bid, client.Expect{Completed: boolp(true)})
			requireClass(t, err, c.class)
		})
	}
}

// A lost answer of a write (the connection cut) leaves the write applied; the
// client does not know and reports "unavailable", and does not write again.
func TestWrite_ALostAnswerIsUnavailableAndTheWriteIsNotRepeated(t *testing.T) {
	f := newFixture(t, 1)
	f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/complete", Nth: 1, Action: weeektest.Abort(-1)})
	cl := f.client()
	requireClass(t, cl.Complete(ctx, 1), client.ClassUnavailable)
	if st, _ := f.w.Task(1); !st.Completed {
		t.Fatal("the fake did not apply the write whose answer was lost")
	}
	if got := cl.Counters().Write; got != 1 {
		t.Fatalf("%d writes sent", got)
	}
}
