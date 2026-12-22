package client_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П: the calls 9–14, the contract gate and every variant of the contract
// switch of the fake (client spec, "Заслонка контракта", "Записи"; testing
// spec, "Переключатель контракта"). The guard О10 of the fixture runs at the
// end of each test.

const owner = "0A0A0A0A-0000-4000-8000-0000000000AA"

// commentsFixture is a fixture with one task whose comments are read and
// written; the token owner is a known participant.
func commentsFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, 3)
	f.w.SetTokenOwner(f.tok, owner)
	return f
}

func gateErr(t *testing.T, err error, c client.Capability, closed bool) *client.Error {
	t.Helper()
	ce := requireAnyClass(t, err)
	if ce.Capability != c || ce.GateClosed != closed {
		t.Fatalf("error %+v: capability %q closed %v, want %q %v", ce, ce.Capability, ce.GateClosed, c, closed)
	}
	if ce.Level != client.LevelTask {
		t.Fatalf("a gate error is of the level task, got %s", ce.Level)
	}
	return ce
}

// ---- Calls 9, 10 and 11

func TestMembers_KeepNamesAndDropPersonalDataAndLowerCaseTheIdentifier(t *testing.T) {
	f := newFixture(t, 0)
	f.w.AddMember(weeektest.MemberSpec{ID: "ABC-1", FirstName: "Ann", LastName: "Lee", MiddleName: "J"})
	f.w.AddMember(weeektest.MemberSpec{ID: "abc-1", FirstName: "Ann", LastName: "Twin"})
	f.w.AddMember(weeektest.MemberSpec{ID: " def-2 ", FirstName: "Bob"})
	cl := f.client()
	got, err := cl.Members(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []client.Member{
		{ID: "abc-1", FirstName: "Ann", LastName: "Lee", MiddleName: "J"},
		{ID: "abc-1", FirstName: "Ann", LastName: "Twin"},
		{ID: "def-2", FirstName: "Bob"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("members = %+v", got)
	}
	// The mail, the position, the time zone and the logo are not in the type.
	if dump := fmt.Sprintf("%+v", got); strings.Contains(dump, "example.invalid") || strings.Contains(dump, "position") {
		t.Fatalf("personal data kept: %s", dump)
	}
	if got := cl.Counters(); got != (client.Counters{Screen: 1}) {
		t.Fatalf("counters %+v: the members are a call of the screen", got)
	}
}

func TestMembers_AnInvalidIdentifierOrMoreItemsIsAContractViolationOfTheWholeList(t *testing.T) {
	for _, body := range []string{
		`{"success":true,"members":[{"id":""}]}`,
		`{"success":true,"members":[{"id":null}]}`,
		`{"success":true,"members":[{"id":12}]}`,
		`{"success":true,"members":[{"id":"a"},"x"]}`,
		`{"success":true,"members":[],"hasMore":true}`,
		`{"success":true}`,
	} {
		f := newFixture(t, 0)
		f.w.AddRule(weeektest.Rule{Path: "/ws/members", Action: weeektest.Respond(200, body)})
		_, err := f.client().Members(ctx)
		requireClass(t, err, client.ClassContractViolation)
	}
}

func TestMe_ReturnsTheIdentifierOfTheOwnerOfTheTokenLowerCased(t *testing.T) {
	f := commentsFixture(t)
	cl := f.client()
	id, err := cl.Me(ctx)
	if err != nil || id != strings.ToLower(owner) {
		t.Fatalf("Me = %q, %v", id, err)
	}
	f.w.AddRule(weeektest.Rule{Path: "/user/me", Action: weeektest.Respond(200, `{"success":true,"user":{"id":""}}`)})
	_, err = f.client().Me(ctx)
	requireClass(t, err, client.ClassContractViolation)
}

func TestTags_ListTheTagsAndKeepRepeatedTitles(t *testing.T) {
	f := newFixture(t, 0)
	f.w.AddTag(weeektest.TagSpec{ID: 4, Title: "bug"})
	f.w.AddTag(weeektest.TagSpec{ID: 9, Title: "bug"})
	cl := f.client()
	got, err := cl.Tags(ctx)
	if err != nil || !reflect.DeepEqual(got, []client.Tag{{ID: 4, Title: "bug"}, {ID: 9, Title: "bug"}}) {
		t.Fatalf("tags = %+v, %v", got, err)
	}
	if got := cl.Counters(); got != (client.Counters{Structure: 1}) {
		t.Fatalf("counters %+v", got)
	}
	f.w.AddRule(weeektest.Rule{Path: "/ws/tags", Action: weeektest.Respond(200, `{"success":true,"tags":[{"id":0,"title":"x"}]}`)})
	_, err = f.client().Tags(ctx)
	requireClass(t, err, client.ClassContractViolation)
}

// ---- The five kinds of the count

func TestCounters_TheFiveKindsAgreeWithTheJournalAndAGateRefusalIsNotCounted(t *testing.T) {
	f := commentsFixture(t)
	f.w.AddMember(weeektest.MemberSpec{ID: "m"})
	cl := f.client()
	steps := []func() error{
		func() error { _, err := cl.CheckToken(ctx, f.tok); return err },                             // screen
		func() error { _, err := cl.Members(ctx); return err },                                       // screen
		func() error { _, err := cl.Me(ctx); return err },                                            // screen
		func() error { _, err := cl.Projects(ctx); return err },                                      // structure
		func() error { _, err := cl.Comments(ctx, 1); return err },                                   // comments
		func() error { _, err := cl.CreateComment(ctx, 1, "hello"); return err },                     // write
		func() error { return cl.SetTags(ctx, 1, nil) },                                              // write
		func() error { _, err := cl.Confirm(ctx, 1, bid, client.Expect{TagsSet: true}); return err }, // task
	}
	for i, s := range steps {
		if err := s(); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	want := client.Counters{Structure: 1, Task: 1, Write: 2, Comments: 1, Screen: 3}
	if got := cl.Counters(); got != want {
		t.Fatalf("client %+v, want %+v", got, want)
	}
	if got := f.w.Counts(); got != want {
		t.Fatalf("journal %+v, want %+v", got, want)
	}
	if want.Total() != 8 {
		t.Fatal("Total does not sum the five kinds")
	}
	// A call a closed gate refuses is not sent and not counted.
	f.w.SetContract(client.CapCommentsRead, weeektest.CommentsReadBadBody)
	_, _ = cl.Comments(ctx, 1)
	_, _ = cl.Comments(ctx, 1)
	before := cl.Counters()
	if _, err := cl.Comments(ctx, 1); err == nil {
		t.Fatal("a closed gate answered")
	}
	if cl.Counters() != before || f.w.Counts() != before {
		t.Fatalf("a refused call was counted: %+v / journal %+v", cl.Counters(), f.w.Counts())
	}
}

// ---- Comments: read

func TestComments_AreReturnedInTheOrderOfTheAnswerWithTheTextAsItCame(t *testing.T) {
	f := commentsFixture(t)
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	f.w.AddComment(1, weeektest.CommentSpec{ID: 9, AuthorID: "ABC", Text: "  **bold** <b>x</b>\nline  ", CreatedAt: at})
	f.w.AddComment(1, weeektest.CommentSpec{IDText: "c-2", AuthorID: "def", Text: "reply", CreatedAt: at.Add(time.Hour), ParentID: "9"})
	f.w.AddComment(1, weeektest.CommentSpec{ID: 3, AuthorID: "x", Text: "no time", Override: map[string]string{"createdAt": ""}})
	f.w.AddComment(1, weeektest.CommentSpec{ID: 4, AuthorID: "x", Text: "bad time", Override: map[string]string{"createdAt": `"yesterday"`}})
	cl := f.client()
	got, err := cl.Comments(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []client.Comment{
		{ID: "9", AuthorID: "abc", Text: "  **bold** <b>x</b>\nline  ", CreatedAt: at},
		{ID: `"c-2"`, AuthorID: "def", Text: "reply", CreatedAt: at.Add(time.Hour), ParentID: "9"},
		{ID: "3", AuthorID: "x", Text: "no time"},
		{ID: "4", AuthorID: "x", Text: "bad time"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("comments = %+v\nwant %+v", got, want)
	}
	if c := cl.Counters(); c != (client.Counters{Comments: 1}) {
		t.Fatalf("counters %+v", c)
	}
	if got, err := cl.Comments(ctx, 2); err != nil || len(got) != 0 {
		t.Fatalf("a task without comments: %+v %v", got, err)
	}
}

func TestComments_AnUnreadableAnswerIsAContractViolationOfTheCall(t *testing.T) {
	for _, body := range []string{
		`{"success":true}`, `{"hasMore":false,"comments":[{"id":1}]}`, `{"hasMore":false,"comments":[{"id":true,"markdown":"x"}]}`,
		`{"hasMore":false,"comments":[{"id":1,"markdown":"x","authorId":7}]}`, `{"comments":[{"id":1,"markdown":"x"}],"hasMore":true}`,
		// The shape the client assumed before the reference gave one, a list
		// without hasMore and a hasMore that is no boolean.
		`{"hasMore":false,"comments":[{"id":1,"text":"x"}]}`, `{"comments":[]}`, `{"comments":[],"hasMore":1}`,
	} {
		f := commentsFixture(t)
		f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/comments", Action: weeektest.Respond(200, body)})
		_, err := f.client().Comments(ctx, 1)
		if ce := requireClass(t, err, client.ClassContractViolation); ce.Capability != client.CapCommentsRead {
			t.Fatalf("%s: capability %q", body, ce.Capability)
		}
	}
}

// ---- Gate: the rules

func TestGates_TwoEventsInARowCloseASuccessZeroesTheCountAndAStatusCountsOnlyBeforeTheFirstSuccess(t *testing.T) {
	event404 := func() *client.Error { return &client.Error{Class: client.ClassNotFound, Status: 404, Call: "GET /x"} }

	g := client.NewGates()
	e1, e2 := event404(), event404()
	g.Observe(client.CapCommentsRead, e1)
	if e1.Capability != client.CapCommentsRead || e1.GateClosed || g.Blocked(client.CapCommentsRead, "c", 1) != nil {
		t.Fatalf("one event closed the gate or was not marked: %+v", e1)
	}
	g.Observe(client.CapCommentsRead, e2)
	if !e2.GateClosed || g.Blocked(client.CapCommentsRead, "c", 1) == nil {
		t.Fatalf("two events did not close the gate: %+v", e2)
	}
	if b := g.Blocked(client.CapCommentsRead, "GET /x", 5); b.Class != client.ClassContractUnconfirmed || !b.GateClosed || b.TaskID != 5 {
		t.Fatalf("closed gate error = %+v", b)
	}
	if g.Blocked(client.CapCommentsWrite, "c", 1) != nil || g.Blocked(client.CapTagsWrite, "c", 1) != nil {
		t.Fatal("another capability was closed")
	}

	// A success between two events zeroes the count.
	g = client.NewGates()
	g.Observe(client.CapCommentsWrite, &client.Error{Class: client.ClassWriteUnconfirmed, Status: 422})
	g.Succeeded(client.CapCommentsWrite)
	g.Observe(client.CapCommentsWrite, &client.Error{Class: client.ClassWriteUnconfirmed, Status: 422})
	// After a first success a status is a deleted task or a bad text, not an event.
	e := &client.Error{Class: client.ClassWriteUnconfirmed, Status: 422}
	g.Observe(client.CapCommentsWrite, e)
	if e.Capability != "" || g.Blocked(client.CapCommentsWrite, "c", 1) != nil {
		t.Fatalf("a status after a success counted: %+v", e)
	}

	// An unreadable 2xx read counts also after a success.
	g = client.NewGates()
	g.Succeeded(client.CapCommentsRead)
	bad := func() *client.Error { return &client.Error{Class: client.ClassContractViolation, Status: 200} }
	g.Observe(client.CapCommentsRead, bad())
	g.Observe(client.CapCommentsRead, bad())
	if g.Blocked(client.CapCommentsRead, "c", 1) == nil {
		t.Fatal("two unreadable answers did not close the gate")
	}

	// A side write of the tag write closes at once, without a count.
	g = client.NewGates()
	side := &client.Error{Class: client.ClassContractUnconfirmed}
	g.CloseNow(client.CapTagsWrite, side)
	if !side.GateClosed || g.Blocked(client.CapTagsWrite, "c", 1) == nil {
		t.Fatal("a side write did not close the gate")
	}

	// A send without a known answer is one event of the comment write.
	g = client.NewGates()
	if g.EventUnconfirmed(client.CapCommentsWrite) || !g.EventUnconfirmed(client.CapCommentsWrite) {
		t.Fatal("two unconfirmed sends must close the gate, one must not")
	}

	// The tag write counts 405 and 501 and the mismatch the judge marked, not a 404.
	g = client.NewGates()
	n404 := &client.Error{Class: client.ClassWriteUnconfirmed, Status: 404}
	g.Observe(client.CapTagsWrite, n404)
	g.Observe(client.CapTagsWrite, &client.Error{Class: client.ClassWriteUnconfirmed, Status: 404})
	if n404.Capability != "" || g.Blocked(client.CapTagsWrite, "c", 1) != nil {
		t.Fatal("a 404 on a tag write is a task gone, not an event")
	}
	g.Observe(client.CapTagsWrite, &client.Error{Class: client.ClassWriteUnconfirmed, Status: 405})
	g.Observe(client.CapTagsWrite, &client.Error{Class: client.ClassUnavailable, Status: 501})
	if g.Blocked(client.CapTagsWrite, "c", 1) == nil {
		t.Fatal("405 and 501 did not close the gate")
	}
}

// ---- Comments read: every variant of the switch and the closing of the gate

func TestCommentsRead_EveryBrokenVariantIsAnEventTwoCloseAndTheClosedGateSendsNothing(t *testing.T) {
	for _, c := range []struct {
		name    string
		variant weeektest.ContractVariant
		class   client.Class
	}{
		{"the endpoint is absent", weeektest.CommentsReadNoEndpoint, client.ClassNotFound},
		{"the body is not by the form", weeektest.CommentsReadBadBody, client.ClassContractViolation},
		{"hasMore is true", weeektest.CommentsReadHasMore, client.ClassContractViolation},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := commentsFixture(t)
			f.w.AddComment(1, weeektest.CommentSpec{AuthorID: "a", Text: "x"})
			f.w.SetContract(client.CapCommentsRead, c.variant)
			cl := f.client()
			e1 := requireClass(t, errOf(cl.Comments(ctx, 1)), c.class)
			if e1.Capability != client.CapCommentsRead || e1.GateClosed {
				t.Fatalf("first event = %+v", e1)
			}
			e2 := requireClass(t, errOf(cl.Comments(ctx, 2)), c.class)
			if !e2.GateClosed {
				t.Fatalf("second event = %+v", e2)
			}
			n := len(f.w.Log())
			e3 := requireClass(t, errOf(cl.Comments(ctx, 3)), client.ClassContractUnconfirmed)
			gateErr(t, e3, client.CapCommentsRead, true)
			if len(f.w.Log()) != n {
				t.Fatal("a closed gate sent a request")
			}
			// The other capabilities and calls work: the gate is not the latch.
			if _, err := cl.Projects(ctx); err != nil {
				t.Fatalf("Projects after a closed gate: %v", err)
			}
			if _, err := cl.CreateComment(ctx, 1, "still allowed"); err != nil {
				t.Fatalf("a comment write after a closed read gate: %v", err)
			}
			// The contract is fixed, but the gate stays closed for the life of the client.
			f.w.SetContract(client.CapCommentsRead, weeektest.ContractOK)
			n = len(f.w.Log())
			requireClass(t, errOf(cl.Comments(ctx, 1)), client.ClassContractUnconfirmed)
			if len(f.w.Log()) != n {
				t.Fatal("the closed gate opened inside the pass")
			}
			// The next pass makes a new client and tries again.
			if got, err := f.client().Comments(ctx, 1); err != nil || len(got) != 2 {
				t.Fatalf("a new client: %+v %v", got, err)
			}
		})
	}
}

func errOf[T any](_ T, err error) error { return err }

func TestCommentsRead_ASuccessZeroesTheCountAndLaterStatusesAreNotEvents(t *testing.T) {
	f := commentsFixture(t)
	cl := f.client()
	f.w.SetContract(client.CapCommentsRead, weeektest.CommentsReadNoEndpoint)
	requireClass(t, errOf(cl.Comments(ctx, 1)), client.ClassNotFound) // event 1
	f.w.SetContract(client.CapCommentsRead, weeektest.ContractOK)
	if _, err := cl.Comments(ctx, 1); err != nil { // success zeroes the count
		t.Fatal(err)
	}
	// After a success a 404 is a deleted task: any number of them is no event.
	for i := 0; i < 4; i++ {
		f.w.OperatorVanish(1)
		e := requireClass(t, errOf(cl.Comments(ctx, 1)), client.ClassNotFound)
		if e.Capability != "" || e.GateClosed {
			t.Fatalf("a 404 after a success counted as an event: %+v", e)
		}
	}
	if _, err := cl.Comments(ctx, 2); err != nil {
		t.Fatalf("the gate closed on deleted tasks: %v", err)
	}
	// The count restarts: one event, a success, one event do not close it.
	f2 := commentsFixture(t)
	cl2 := f2.client()
	f2.w.SetContract(client.CapCommentsRead, weeektest.CommentsReadNoEndpoint)
	requireClass(t, errOf(cl2.Comments(ctx, 1)), client.ClassNotFound)
	f2.w.SetContract(client.CapCommentsRead, weeektest.ContractOK)
	if _, err := cl2.Comments(ctx, 1); err != nil {
		t.Fatal(err)
	}
	f2.w.SetContract(client.CapCommentsRead, weeektest.CommentsReadBadBody)
	e := requireClass(t, errOf(cl2.Comments(ctx, 1)), client.ClassContractViolation)
	if e.GateClosed {
		t.Fatal("the gate closed on one event after a success")
	}
}

// ---- Comment creation

func TestCreateComment_ReturnsTheStoredFormAndTheAuthorIsTheOwnerOfTheToken(t *testing.T) {
	f := commentsFixture(t)
	cl := f.client()
	res, err := cl.CreateComment(ctx, 1, "hello **world**")
	if err != nil || !res.Confirmed {
		t.Fatalf("result %+v, %v", res, err)
	}
	if res.Comment.Text != "hello **world**" || res.Comment.AuthorID != strings.ToLower(owner) || res.Comment.ID == "" {
		t.Fatalf("comment = %+v", res.Comment)
	}
	read, err := cl.Comments(ctx, 1)
	if err != nil || len(read) != 1 || !reflect.DeepEqual(read[0], res.Comment) {
		t.Fatalf("the read %+v does not match the answer %+v (%v)", read, res.Comment, err)
	}
	// The body is {"markdown": ...} and nothing else.
	for _, e := range f.w.Log() {
		if e.Method == "POST" && e.Body != `{"markdown":"hello **world**"}` {
			t.Fatalf("body %s", e.Body)
		}
	}
}

func TestCreateComment_ATextThatComesBackWrappedIsReturnedInTheStoredForm(t *testing.T) {
	f := commentsFixture(t)
	f.w.SetContract(client.CapCommentsWrite, weeektest.CommentsWriteWrapped)
	res, err := f.client().CreateComment(ctx, 1, "plain")
	if err != nil || !res.Confirmed || res.Comment.Text != "<p>plain</p>" {
		t.Fatalf("result %+v, %v", res, err)
	}
}

func TestCreateComment_AnAnswerWithoutARecognisedCommentIsSentNotConfirmedAndTheRequestIsNotRepeated(t *testing.T) {
	for _, c := range []struct {
		name string
		prep func(f *fixture)
	}{
		{"the variant without a comment", func(f *fixture) { f.w.SetContract(client.CapCommentsWrite, weeektest.CommentsWriteNoComment) }},
		{"a 2xx body that is not JSON", func(f *fixture) {
			f.w.AddRule(weeektest.Rule{Method: "POST", Path: "/tm/tasks/{id}/comments", Action: weeektest.Respond(200, "ok")})
		}},
		{"a comment without an identifier", func(f *fixture) {
			f.w.AddRule(weeektest.Rule{Method: "POST", Path: "/tm/tasks/{id}/comments", Action: weeektest.Respond(200, `{"comment":{"markdown":"x"}}`)})
		}},
		{"the connection is cut after the server applied the write", func(f *fixture) {
			f.w.AddRule(weeektest.Rule{Method: "POST", Path: "/tm/tasks/{id}/comments", Action: weeektest.Abort(-1)})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := commentsFixture(t)
			c.prep(f)
			cl := f.client()
			res, err := cl.CreateComment(ctx, 1, "text")
			if err != nil || res.Confirmed {
				t.Fatalf("result %+v, %v: want sent, not confirmed, and no error", res, err)
			}
			if got := cl.Counters().Write; got != 1 {
				t.Fatalf("%d writes sent, want 1: the request is not repeated", got)
			}
			// It counts as one event of the gate, which one event does not close.
			if _, err := cl.Comments(ctx, 1); err != nil && client.ErrorClass(err) == client.ClassContractUnconfirmed {
				t.Fatalf("the read gate is closed: %v", err)
			}
		})
	}
}

func TestCreateComment_TwoUnconfirmedSendsCloseTheGateAndTheThirdSendsNothing(t *testing.T) {
	f := commentsFixture(t)
	f.w.SetContract(client.CapCommentsWrite, weeektest.CommentsWriteNoComment)
	cl := f.client()
	for i := 0; i < 2; i++ {
		if res, err := cl.CreateComment(ctx, 1, "x"); err != nil || res.Confirmed {
			t.Fatalf("send %d: %+v %v", i, res, err)
		}
	}
	n := len(f.w.Log())
	_, err := cl.CreateComment(ctx, 1, "x")
	gateErr(t, err, client.CapCommentsWrite, true)
	if len(f.w.Log()) != n {
		t.Fatal("a closed gate sent a write")
	}
	if _, err := cl.Comments(ctx, 1); err != nil {
		t.Fatalf("the read of comments after a closed write gate: %v", err)
	}
}

func TestCreateComment_EveryRefusingVariantIsAnEventOfTheWriteGate(t *testing.T) {
	for _, c := range []struct {
		name    string
		variant weeektest.ContractVariant
		status  int
	}{
		{"the endpoint is absent (405)", weeektest.CommentsWriteNoEndpoint, 405},
		{"422 on any text", weeektest.CommentsWriteRejects, 422},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := commentsFixture(t)
			f.w.SetContract(client.CapCommentsWrite, c.variant)
			cl := f.client()
			_, err := cl.CreateComment(ctx, 1, "x")
			e1 := requireClass(t, err, client.ClassWriteUnconfirmed)
			if e1.Status != c.status || e1.Capability != client.CapCommentsWrite || e1.GateClosed {
				t.Fatalf("first = %+v", e1)
			}
			_, err = cl.CreateComment(ctx, 2, "x")
			if e2 := requireClass(t, err, client.ClassWriteUnconfirmed); !e2.GateClosed {
				t.Fatalf("second = %+v", e2)
			}
			n := len(f.w.Log())
			_, err = cl.CreateComment(ctx, 3, "x")
			gateErr(t, err, client.CapCommentsWrite, true)
			if len(f.w.Log()) != n {
				t.Fatal("a closed gate sent a write")
			}
		})
	}
}

// A comment the server accepts and does not show is a success of the write as
// the client sees it; the pair is resolved by the next pass (part 5).
func TestCreateComment_AcceptedAndNotShownIsAConfirmedWriteAndTheReadDoesNotFindIt(t *testing.T) {
	f := commentsFixture(t)
	f.w.SetContract(client.CapCommentsWrite, weeektest.CommentsWriteNotShown)
	cl := f.client()
	res, err := cl.CreateComment(ctx, 1, "ghost")
	if err != nil || !res.Confirmed {
		t.Fatalf("result %+v, %v", res, err)
	}
	read, err := cl.Comments(ctx, 1)
	if err != nil || len(read) != 0 {
		t.Fatalf("the comment is shown: %+v %v", read, err)
	}
	if stored := f.w.Comments(1); len(stored) != 1 || stored[0].Text != "ghost" {
		t.Fatalf("the world holds %+v", stored)
	}
}

func TestCreateComment_AnErrorOfOneTaskStopsNothingAndOtherStatusesAreNotEvents(t *testing.T) {
	f := commentsFixture(t)
	cl := f.client()
	f.w.OperatorVanish(2)
	if _, err := cl.CreateComment(ctx, 1, "ok"); err != nil {
		t.Fatal(err)
	}
	// A success was seen: a 404 (task gone) and a 422 are not events any more.
	for i := 0; i < 3; i++ {
		_, err := cl.CreateComment(ctx, 2, "x")
		if e := requireClass(t, err, client.ClassWriteUnconfirmed); e.Capability != "" || e.Level != client.LevelTask {
			t.Fatalf("error = %+v", e)
		}
	}
	if _, err := cl.CreateComment(ctx, 3, "fine"); err != nil {
		t.Fatalf("the client stopped: %v", err)
	}
}

// ---- Tag write

func TestSetTags_SendsTheKeyTagsOnlyAsASetAndTheSetIsReadBack(t *testing.T) {
	f := newFixture(t, 2)
	f.w.AddTag(weeektest.TagSpec{ID: 1, Title: "a"})
	f.w.AddTag(weeektest.TagSpec{ID: 2, Title: "b"})
	f.w.AddTag(weeektest.TagSpec{ID: 3, Title: "c"})
	cl := f.client()
	if err := cl.SetTags(ctx, 1, []int64{3, 1, 3, 2}); err != nil {
		t.Fatal(err)
	}
	var body string
	for _, e := range f.w.Log() {
		if e.Method == "PUT" {
			body = e.Body
		}
	}
	if body != `{"tags":[1,2,3]}` {
		t.Fatalf("body %s", body)
	}
	conf, err := cl.Confirm(ctx, 1, bid, client.Expect{TagsSet: true, Tags: []int64{2, 3, 1}})
	if err != nil || !reflect.DeepEqual(conf.Task.Tags, []int64{1, 2, 3}) {
		t.Fatalf("confirmation %+v, %v", conf, err)
	}
	// An empty set clears the tags.
	if err := cl.SetTags(ctx, 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Confirm(ctx, 1, bid, client.Expect{TagsSet: true}); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.w.Task(1); len(st.Tags) != 0 {
		t.Fatalf("tags = %v", st.Tags)
	}
	// One confirming read per task for the group, not one per write.
	if got := cl.Counters(); got.Task != 2 || got.Write != 2 {
		t.Fatalf("counters %+v", got)
	}
}

func TestSetTags_ShareTheGroupOfWritesOfATaskWithOneConfirmingRead(t *testing.T) {
	f := newFixture(t, 1)
	f.w.AddTag(weeektest.TagSpec{ID: 5, Title: "t"})
	cl := f.client()
	if err := cl.MoveToColumn(ctx, 1, colDone); err != nil {
		t.Fatal(err)
	}
	if err := cl.Complete(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if err := cl.SetTags(ctx, 1, []int64{5}); err != nil {
		t.Fatal(err)
	}
	st, _ := f.w.Task(1)
	guard := &client.Guard{Title: st.Title, Description: st.Description, Column: colDone}
	conf, err := cl.Confirm(ctx, 1, bid, client.Expect{Column: colDone, Completed: boolp(true), TagsSet: true, Tags: []int64{5}, Guard: guard})
	if err != nil || conf.Gone {
		t.Fatalf("confirmation %+v, %v", conf, err)
	}
	if got := cl.Counters(); got.Task != 1 || got.Write != 3 {
		t.Fatalf("counters %+v", got)
	}
}

func TestSetTags_ATaskThatIsGoneIsAnErrorOfTheTaskAndNotAnEventOfTheGate(t *testing.T) {
	f := newFixture(t, 1)
	cl := f.client()
	f.w.OperatorVanish(1)
	e := requireClass(t, cl.SetTags(ctx, 1, []int64{1}), client.ClassWriteUnconfirmed)
	if e.Status != 404 || e.Level != client.LevelTask || e.Capability != "" {
		t.Fatalf("error = %+v", e)
	}
	if _, err := cl.Projects(ctx); err != nil {
		t.Fatalf("the client stopped: %v", err)
	}
}

func TestTagWrite_ASideWriteClosesTheGateAtOnceAndTheNextTagWriteSendsNothing(t *testing.T) {
	f := newFixture(t, 3)
	f.w.AddTag(weeektest.TagSpec{ID: 1, Title: "a"})
	f.w.SetContract(client.CapTagsWrite, weeektest.TagsWriteSideEffect)
	cl := f.client()
	st, _ := f.w.Task(1)
	guard := &client.Guard{Title: st.Title, Description: st.Description, Column: colTodo}
	if err := cl.SetTags(ctx, 1, []int64{1}); err != nil {
		t.Fatal(err)
	}
	_, err := cl.Confirm(ctx, 1, bid, client.Expect{TagsSet: true, Tags: []int64{1}, Guard: guard})
	e := requireClass(t, err, client.ClassContractUnconfirmed)
	if e.Capability != client.CapTagsWrite || !e.GateClosed || e.Level != client.LevelTask || e.TaskID != 1 {
		t.Fatalf("error = %+v", e)
	}
	n := len(f.w.Log())
	gateErr(t, cl.SetTags(ctx, 2, []int64{1}), client.CapTagsWrite, true)
	if len(f.w.Log()) != n {
		t.Fatal("a closed tag gate sent a write")
	}
	// Moves and flags still work: the gate is not the latch.
	if err := cl.Complete(ctx, 2); err != nil {
		t.Fatalf("a write of another kind after the gate closed: %v", err)
	}
}

func TestTagWrite_TheGuardNamesWhatMovedAndComparesTheColumnAndFlagOnlyWhenTheGroupDidNotWriteThem(t *testing.T) {
	st := func(t *testing.T) *fixture {
		f := newFixture(t, 1)
		f.w.AddTag(weeektest.TagSpec{ID: 1, Title: "a"})
		return f
	}
	for _, c := range []struct {
		name   string
		guard  func(task weeektest.TaskSpec) client.Guard
		expect func(e *client.Expect)
		moved  string
	}{
		{"title", func(k weeektest.TaskSpec) client.Guard {
			return client.Guard{Title: "other", Description: k.Description, Column: colTodo}
		}, nil, "the title of the task"},
		{"description", func(k weeektest.TaskSpec) client.Guard {
			return client.Guard{Title: k.Title, Description: "was", Column: colTodo}
		}, nil, "the description of the task"},
		{"parent", func(k weeektest.TaskSpec) client.Guard {
			return client.Guard{Title: k.Title, Description: k.Description, ParentID: 77, Column: colTodo}
		}, nil, "the parent of the task"},
		{"flag", func(k weeektest.TaskSpec) client.Guard {
			return client.Guard{Title: k.Title, Description: k.Description, Completed: true, Column: colTodo}
		}, nil, "the completion flag of the task"},
		{"column", func(k weeektest.TaskSpec) client.Guard {
			return client.Guard{Title: k.Title, Description: k.Description, Column: colDone}
		}, nil, "the column of the task"},
		{"flag written by the group is the group's own business", func(k weeektest.TaskSpec) client.Guard {
			return client.Guard{Title: k.Title, Description: k.Description, Completed: true, Column: colTodo}
		}, func(e *client.Expect) { e.Completed = boolp(false) }, ""},
		{"column written by the group is the group's own business", func(k weeektest.TaskSpec) client.Guard {
			return client.Guard{Title: k.Title, Description: k.Description, Column: colDone}
		}, func(e *client.Expect) { e.Column = colTodo }, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := st(t)
			cl := f.client()
			task, _ := f.w.Task(1)
			g := c.guard(task)
			if err := cl.SetTags(ctx, 1, []int64{1}); err != nil {
				t.Fatal(err)
			}
			expect := client.Expect{TagsSet: true, Tags: []int64{1}, Guard: &g}
			if c.expect != nil {
				c.expect(&expect)
			}
			_, err := cl.Confirm(ctx, 1, bid, expect)
			if c.moved == "" {
				if err != nil {
					t.Fatalf("unexpected error %v", err)
				}
				return
			}
			e := requireClass(t, err, client.ClassContractUnconfirmed)
			if !strings.Contains(e.Reason, c.moved) {
				t.Fatalf("reason %q does not name %q", e.Reason, c.moved)
			}
		})
	}
}

func TestTagWrite_ASetThatDiffersIsAMismatchAndAnEventTwoOfThemCloseTheGate(t *testing.T) {
	for _, c := range []struct {
		name    string
		variant weeektest.ContractVariant
	}{
		{"2xx without a change of the set", weeektest.TagsWriteNoChange},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, 4)
			f.w.AddTag(weeektest.TagSpec{ID: 1, Title: "a"})
			f.w.SetContract(client.CapTagsWrite, c.variant)
			cl := f.client()
			confirm := func(id int64) *client.Error {
				if err := cl.SetTags(ctx, id, []int64{1}); err != nil {
					t.Fatalf("write: %v", err)
				}
				task, _ := f.w.Task(id)
				guard := &client.Guard{Title: task.Title, Description: task.Description, Column: colTodo}
				_, err := cl.Confirm(ctx, id, bid, client.Expect{TagsSet: true, Tags: []int64{1}, Guard: guard})
				return requireClass(t, err, client.ClassWriteUnconfirmed)
			}
			if e := confirm(1); e.Capability != client.CapTagsWrite || e.GateClosed {
				t.Fatalf("first mismatch = %+v", e)
			}
			if e := confirm(2); !e.GateClosed {
				t.Fatalf("second mismatch = %+v", e)
			}
			n := len(f.w.Log())
			gateErr(t, cl.SetTags(ctx, 3, []int64{1}), client.CapTagsWrite, true)
			if len(f.w.Log()) != n {
				t.Fatal("a closed tag gate sent a write")
			}
		})
	}
}

func TestTagWrite_ANotAllowedEndpointIsAnEventTwoCloseAndASuccessOfTheConfirmationZeroesTheCount(t *testing.T) {
	f := newFixture(t, 4)
	f.w.AddTag(weeektest.TagSpec{ID: 1, Title: "a"})
	cl := f.client()
	f.w.SetContract(client.CapTagsWrite, weeektest.TagsWriteNoEndpoint)
	e1 := requireClass(t, cl.SetTags(ctx, 1, []int64{1}), client.ClassWriteUnconfirmed)
	if e1.Status != 405 || e1.Capability != client.CapTagsWrite || e1.GateClosed {
		t.Fatalf("first = %+v", e1)
	}
	// A confirmed write between the events zeroes the count.
	f.w.SetContract(client.CapTagsWrite, weeektest.ContractOK)
	if err := cl.SetTags(ctx, 2, []int64{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Confirm(ctx, 2, bid, client.Expect{TagsSet: true, Tags: []int64{1}}); err != nil {
		t.Fatal(err)
	}
	f.w.SetContract(client.CapTagsWrite, weeektest.TagsWriteNoEndpoint)
	if e := requireClass(t, cl.SetTags(ctx, 3, []int64{1}), client.ClassWriteUnconfirmed); e.GateClosed {
		t.Fatalf("the gate closed on one event after a success: %+v", e)
	}
	e3 := requireClass(t, cl.SetTags(ctx, 4, []int64{1}), client.ClassWriteUnconfirmed)
	if !e3.GateClosed {
		t.Fatalf("two events in a row did not close the gate: %+v", e3)
	}
}

func TestTagWrite_ATaskGoneBetweenTheWriteAndTheReadIsASkipAndNotAnEvent(t *testing.T) {
	f := newFixture(t, 1)
	f.w.AddTag(weeektest.TagSpec{ID: 1, Title: "a"})
	f.w.AddRule(weeektest.Rule{Method: "PUT", Path: "/tm/tasks/{id}", Nth: 1, After: func(w *weeektest.World) { w.OperatorDelete(1) }})
	cl := f.client()
	if err := cl.SetTags(ctx, 1, []int64{1}); err != nil {
		t.Fatal(err)
	}
	conf, err := cl.Confirm(ctx, 1, bid, client.Expect{TagsSet: true, Tags: []int64{9}})
	if err != nil || !conf.Gone {
		t.Fatalf("confirmation %+v, %v", conf, err)
	}
}

// An answer of the confirming read without the tags key cannot confirm the set.
func TestTagWrite_AnAnswerWithoutTheTagsKeyIsAMismatch(t *testing.T) {
	f := newFixture(t, 1)
	f.w.AddTask(weeektest.TaskSpec{ID: 9, Places: []weeektest.Place{{Board: bid, Column: colTodo}}, TagsAbsent: true})
	cl := f.client()
	if err := cl.SetTags(ctx, 9, []int64{1}); err != nil {
		t.Fatal(err)
	}
	f.w.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}", Action: weeektest.ReplaceRead(weeektest.TaskSpec{ID: 9, TagsAbsent: true, Places: []weeektest.Place{{Board: bid, Column: colTodo}}})})
	_, err := cl.Confirm(ctx, 9, bid, client.Expect{TagsSet: true, Tags: []int64{1}})
	requireClass(t, err, client.ClassWriteUnconfirmed)
}
