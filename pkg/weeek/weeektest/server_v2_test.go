package weeektest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// The tests of the fake for the calls 9–14 (testing spec, "Собственная проверка
// сервера"). The defaults of all of them repeat the public API reference of
// WEEEK, not a live observation: the tests say so in their names
// (TestServerReference_…).

const ownerID = "0000aaaa-0000-4000-8000-00000000000b"

func newWorldV2(t *testing.T, n int) (*World, *Server, string) {
	t.Helper()
	w, tok := newWorld(t, n)
	w.SetTokenOwner(tok, ownerID)
	return w, NewServer(t, w), tok
}

func jsonOf(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("not a JSON object: %q", body)
	}
	return m
}

func TestServerReference_MembersTagsAndTheProfileHaveTheShapeOfTheReferenceWithoutPagination(t *testing.T) {
	w, s, tok := newWorldV2(t, 0)
	w.AddMember(MemberSpec{ID: "ABC", FirstName: "Ann", LastName: "Lee", MiddleName: "J"})
	w.AddTag(TagSpec{ID: 3, Title: "bug"})
	w.AddTag(TagSpec{ID: 4, Title: "bug"})

	status, body, _ := do(t, s, "GET", "/ws/members", tok, "")
	m := jsonOf(t, body)
	members, _ := m["members"].([]any)
	if status != 200 || m["success"] != true || len(members) != 1 || m["hasMore"] != nil {
		t.Fatalf("members: %d %s", status, body)
	}
	first := members[0].(map[string]any)
	if first["id"] != "ABC" || first["firstName"] != "Ann" || first["email"] == nil {
		t.Fatalf("member = %v", first)
	}

	status, body, _ = do(t, s, "GET", "/user/me", tok, "")
	user, _ := jsonOf(t, body)["user"].(map[string]any)
	if status != 200 || user["id"] != ownerID {
		t.Fatalf("profile: %d %s", status, body)
	}

	status, body, _ = do(t, s, "GET", "/ws/tags", tok, "")
	m = jsonOf(t, body)
	tags, _ := m["tags"].([]any)
	if status != 200 || len(tags) != 2 || m["hasMore"] != nil || tags[1].(map[string]any)["title"] != "bug" {
		t.Fatalf("tags: %d %s", status, body)
	}
	// The profile and the lists need the token like every other call.
	for _, p := range []string{"/ws/members", "/user/me", "/ws/tags"} {
		if status, _, _ := do(t, s, "GET", p, "wkt_unknown", ""); status != 401 {
			t.Fatalf("%s with a foreign token: %d", p, status)
		}
	}
}

func TestServerReference_AProfileCanCarryAnIdentifierOfNoMember(t *testing.T) {
	w, s, tok := newWorldV2(t, 0)
	w.AddMember(MemberSpec{ID: "somebody-else"})
	_, body, _ := do(t, s, "GET", "/user/me", tok, "")
	if user, _ := jsonOf(t, body)["user"].(map[string]any); user["id"] != ownerID {
		t.Fatalf("profile %s", body)
	}
}

func TestServerReference_ATagWriteReplacesTheWholeSetAndRefusesAWrongBody(t *testing.T) {
	w, s, tok := newWorldV2(t, 2)
	w.OperatorAddTag(1, 9)
	if status, _, _ := do(t, s, "PUT", "/tm/tasks/1", tok, `{"tags":[3,1]}`); status != 200 {
		t.Fatalf("status %d", status)
	}
	if st, _ := w.Task(1); !reflect.DeepEqual(st.Tags, []int64{3, 1}) {
		t.Fatalf("the set was merged, not replaced: %v", st.Tags)
	}
	if status, _, _ := do(t, s, "PUT", "/tm/tasks/1", tok, `{"tags":[]}`); status != 200 {
		t.Fatalf("an empty set: %d", status)
	}
	if st, _ := w.Task(1); len(st.Tags) != 0 {
		t.Fatalf("the empty set did not clear the tags: %v", st.Tags)
	}
	for _, c := range []struct{ name, body string }{
		{"not an object", `[1,2]`}, {"no tags", `{}`}, {"tags is not a list", `{"tags":5}`},
		{"an element is not a number", `{"tags":[1,"x"]}`}, {"a zero", `{"tags":[0]}`}, {"a negative", `{"tags":[-1]}`},
		{"a float", `{"tags":[1.5]}`}, {"not JSON", `nope`},
	} {
		if status, _, _ := do(t, s, "PUT", "/tm/tasks/1", tok, c.body); status != 422 {
			t.Fatalf("%s: status %d, want 422", c.name, status)
		}
	}
	if status, _, _ := do(t, s, "PUT", "/tm/tasks/77", tok, `{"tags":[1]}`); status != 404 {
		t.Fatalf("a missing task: %d", status)
	}
	// A refused write changed nothing and is journaled as not applied.
	if last := w.Log()[len(w.Log())-1]; last.Applied {
		t.Fatalf("a refused write was applied: %+v", last)
	}
}

func TestServerReference_TheJournalMarksBodyKeysBesidesTagsAndTheAppliedFlag(t *testing.T) {
	w, s, tok := newWorldV2(t, 1)
	do(t, s, "PUT", "/tm/tasks/1", tok, `{"tags":[1]}`)
	do(t, s, "PUT", "/tm/tasks/1", tok, `{"tags":[1],"title":"oops","description":"x"}`)
	do(t, s, "PUT", "/tm/tasks/1", tok, `{"tags":"bad"}`)
	log := w.Log()
	if len(log[0].ExtraKeys) != 0 || !log[0].Applied {
		t.Fatalf("a clean write: %+v", log[0])
	}
	if !reflect.DeepEqual(log[1].ExtraKeys, []string{"description", "title"}) {
		t.Fatalf("extra keys = %v", log[1].ExtraKeys)
	}
	if log[2].Applied || log[2].Status != 422 {
		t.Fatalf("a refused write: %+v", log[2])
	}
	if log[0].TaskID != 1 || log[0].Kind != client.KindWrite {
		t.Fatalf("task id and kind: %+v", log[0])
	}
}

func TestServerReference_ACommentIsCreatedByTheOwnerOfTheTokenInTheStoredFormAndTheReadShowsIt(t *testing.T) {
	w, s, tok := newWorldV2(t, 1)
	status, body, _ := do(t, s, "POST", "/tm/tasks/1/comments", tok, `{"markdown":"hello"}`)
	m := jsonOf(t, body)
	c, _ := m["comment"].(map[string]any)
	if status != 200 || m["success"] != nil || c["markdown"] != "hello" || c["authorId"] != ownerID || c["id"] == nil || c["createdAt"] == nil {
		t.Fatalf("create: %d %s", status, body)
	}
	status, body, _ = do(t, s, "GET", "/tm/tasks/1/comments", tok, "")
	m = jsonOf(t, body)
	list, _ := m["comments"].([]any)
	if status != 200 || len(list) != 1 || m["hasMore"] != false || list[0].(map[string]any)["id"] != c["id"] {
		t.Fatalf("read: %d %s", status, body)
	}
	// Another token makes another author.
	tok2 := RandomToken(t)
	w.AcceptToken(tok2, "new")
	w.SetTokenOwner(tok2, "second-owner")
	do(t, s, "POST", "/tm/tasks/1/comments", tok2, `{"markdown":"two"}`)
	got := w.Comments(1)
	if len(got) != 2 || got[1].AuthorID != "second-owner" {
		t.Fatalf("comments = %+v", got)
	}
}

func TestServerReference_ACommentOfAnEmptyOrNonStringTextIs422AndAMissingTaskIs404(t *testing.T) {
	w, s, tok := newWorldV2(t, 1)
	for _, body := range []string{`{"markdown":""}`, `{"markdown":5}`, `{"text":"x"}`, `{}`, `[]`, `nope`} {
		if status, _, _ := do(t, s, "POST", "/tm/tasks/1/comments", tok, body); status != 422 {
			t.Fatalf("%s: %d", body, status)
		}
	}
	if status, _, _ := do(t, s, "POST", "/tm/tasks/9/comments", tok, `{"markdown":"x"}`); status != 404 {
		t.Fatalf("missing task on create: %d", status)
	}
	if status, _, _ := do(t, s, "GET", "/tm/tasks/9/comments", tok, ""); status != 404 {
		t.Fatalf("missing task on read: %d", status)
	}
	if len(w.Comments(1)) != 0 {
		t.Fatal("a refused comment was stored")
	}
}

func TestServerReference_CommentsComeInTheOrderOfTheWorldWithTheirTimesAndTypes(t *testing.T) {
	w, s, tok := newWorldV2(t, 1)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	w.OperatorAddComment(1, "a", "first", at)
	w.AddComment(1, CommentSpec{IDText: "str-id", AuthorID: "b", Text: "second", CreatedAt: at.Add(-time.Hour), ParentID: "1"})
	w.AddComment(1, CommentSpec{AuthorID: "c", Text: "no time", Override: map[string]string{"createdAt": ""}})
	_, body, _ := do(t, s, "GET", "/tm/tasks/1/comments", tok, "")
	list, _ := jsonOf(t, body)["comments"].([]any)
	if len(list) != 3 {
		t.Fatalf("%d comments", len(list))
	}
	c0, c1, c2 := list[0].(map[string]any), list[1].(map[string]any), list[2].(map[string]any)
	if c0["markdown"] != "first" || c0["createdAt"] != "2026-01-02T03:04:05Z" || c1["id"] != "str-id" || c1["parentId"] != float64(1) || c2["createdAt"] != nil {
		t.Fatalf("comments = %v", list)
	}
	// An operator edits and deletes.
	w.OperatorEditComment(1, 1, "edited")
	w.OperatorDeleteComment(1, 1)
	if got := w.Comments(1); len(got) != 2 {
		t.Fatalf("after the delete: %+v", got)
	}
}

// ---- The switch of the contract

func TestServerSwitch_EveryVariantBehavesAsTheTableSays(t *testing.T) {
	type step func(t *testing.T, w *World, s *Server, tok string)
	read := func(wantStatus int, wantBody string) step {
		return func(t *testing.T, w *World, s *Server, tok string) {
			status, body, _ := do(t, s, "GET", "/tm/tasks/1/comments", tok, "")
			if status != wantStatus || !strings.Contains(body, wantBody) {
				t.Fatalf("read: %d %s, want %d containing %q", status, body, wantStatus, wantBody)
			}
		}
	}
	create := func(wantStatus int, wantBody string, stored int, applied bool) step {
		return func(t *testing.T, w *World, s *Server, tok string) {
			status, body, _ := do(t, s, "POST", "/tm/tasks/1/comments", tok, `{"markdown":"hi"}`)
			if status != wantStatus || !strings.Contains(body, wantBody) {
				t.Fatalf("create: %d %s, want %d containing %q", status, body, wantStatus, wantBody)
			}
			if got := len(w.Comments(1)); got != stored {
				t.Fatalf("%d comments stored, want %d", got, stored)
			}
			if e := w.Log()[len(w.Log())-1]; e.Applied != applied {
				t.Fatalf("applied = %v, want %v", e.Applied, applied)
			}
		}
	}
	tags := func(wantStatus int, wantSet []int64, wantTitle string, applied bool) step {
		return func(t *testing.T, w *World, s *Server, tok string) {
			status, _, _ := do(t, s, "PUT", "/tm/tasks/1", tok, `{"tags":[5]}`)
			st, _ := w.Task(1)
			if status != wantStatus || len(st.Tags) != len(wantSet) || (len(wantSet) > 0 && !reflect.DeepEqual(st.Tags, wantSet)) || st.Title != wantTitle {
				t.Fatalf("tags: %d %v %q, want %d %v %q", status, st.Tags, st.Title, wantStatus, wantSet, wantTitle)
			}
			if e := w.Log()[len(w.Log())-1]; e.Applied != applied {
				t.Fatalf("applied = %v, want %v", e.Applied, applied)
			}
		}
	}
	for _, c := range []struct {
		name    string
		cap     client.Capability
		variant ContractVariant
		check   step
	}{
		{"the correct contract reads", client.CapCommentsRead, ContractOK, read(200, `"comments":[]`)},
		{"the comment endpoint is absent for the read: 404", client.CapCommentsRead, CommentsReadNoEndpoint, read(404, "Not found")},
		{"a 2xx read with a body that is not by the form", client.CapCommentsRead, CommentsReadBadBody, read(200, `"comments":"not a list"`)},
		{"a read with hasMore true", client.CapCommentsRead, CommentsReadHasMore, read(200, `"hasMore":true`)},
		{"the correct contract creates", client.CapCommentsWrite, ContractOK, create(200, `"comment"`, 1, true)},
		{"the create endpoint is absent: 405", client.CapCommentsWrite, CommentsWriteNoEndpoint, create(405, "Method not allowed", 0, false)},
		{"422 on any text", client.CapCommentsWrite, CommentsWriteRejects, create(422, "Validation failed", 0, false)},
		{"a 2xx without a recognisable comment", client.CapCommentsWrite, CommentsWriteNoComment, create(200, `{"success":true}`, 1, true)},
		{"accepted, not shown at the read", client.CapCommentsWrite, CommentsWriteNotShown, create(200, `"comment"`, 1, true)},
		{"the text comes back in a changed form", client.CapCommentsWrite, CommentsWriteWrapped, create(200, `"markdown"`, 1, true)},
		{"the correct tag write replaces the set", client.CapTagsWrite, ContractOK, tags(200, []int64{5}, "Task 1", true)},
		{"a side write erases the title", client.CapTagsWrite, TagsWriteSideEffect, tags(200, []int64{5}, "", true)},
		{"2xx without a change of the set", client.CapTagsWrite, TagsWriteNoChange, tags(200, nil, "Task 1", false)},
		{"the tag endpoint answers 405", client.CapTagsWrite, TagsWriteNoEndpoint, tags(405, nil, "Task 1", false)},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, s, tok := newWorldV2(t, 1)
			w.SetContract(c.cap, c.variant)
			c.check(t, w, s, tok)
		})
	}

	// "Accepted, not shown": the world holds the comment, the read does not show it.
	w, s, tok := newWorldV2(t, 1)
	w.SetContract(client.CapCommentsWrite, CommentsWriteNotShown)
	do(t, s, "POST", "/tm/tasks/1/comments", tok, `{"markdown":"ghost"}`)
	_, body, _ := do(t, s, "GET", "/tm/tasks/1/comments", tok, "")
	if list, _ := jsonOf(t, body)["comments"].([]any); len(list) != 0 {
		t.Fatalf("the hidden comment is shown: %s", body)
	}
	// The switch is changed between the passes.
	w.SetContract(client.CapCommentsWrite, ContractOK)
	do(t, s, "POST", "/tm/tasks/1/comments", tok, `{"markdown":"shown"}`)
	_, body, _ = do(t, s, "GET", "/tm/tasks/1/comments", tok, "")
	if list, _ := jsonOf(t, body)["comments"].([]any); len(list) != 1 {
		t.Fatalf("after the contract was confirmed: %s", body)
	}
}

func TestServerSwitch_ACutAfterAnAcceptedWriteLeavesItAppliedAndARefusedOneNot(t *testing.T) {
	w, s, tok := newWorldV2(t, 1)
	w.AddRule(Rule{Method: "POST", Path: "/tm/tasks/{id}/comments", Nth: 1, Action: Abort(-1)})
	w.AddRule(Rule{Method: "PUT", Path: "/tm/tasks/{id}", Nth: 1, Action: Abort(-1)})
	w.AddRule(Rule{Method: "PUT", Path: "/tm/tasks/{id}", Nth: 2, Action: Respond(500, "")})
	// The plain client of the test cannot read a cut answer: it is an error.
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/tm/tasks/1/comments", `{"markdown":"x"}`}, {"PUT", "/tm/tasks/1", `{"tags":[2]}`},
	} {
		resp, err := doRaw(c.method, s.URL()+c.path, tok, c.body)
		if err == nil {
			resp.Body.Close()
			t.Fatalf("%s %s: the cut answer was delivered", c.method, c.path)
		}
	}
	log := w.Log()
	if !log[0].Applied || !log[1].Applied {
		t.Fatalf("a write whose answer was lost must stay applied: %+v %+v", log[0], log[1])
	}
	if len(w.Comments(1)) != 1 {
		t.Fatal("the comment was not created")
	}
	if st, _ := w.Task(1); !reflect.DeepEqual(st.Tags, []int64{2}) {
		t.Fatalf("tags = %v", st.Tags)
	}
	// An injected 500 does not apply the write.
	do(t, s, "PUT", "/tm/tasks/1", tok, `{"tags":[7]}`)
	if e := w.Log()[2]; e.Applied || e.Status != 500 || e.Decision != DecisionInjected {
		t.Fatalf("an injected failure: %+v", e)
	}
	if st, _ := w.Task(1); !reflect.DeepEqual(st.Tags, []int64{2}) {
		t.Fatalf("an injected 500 applied the write: %v", st.Tags)
	}
}

func TestServerSwitch_AWrappedTextIsStoredAndReturnedInTheChangedForm(t *testing.T) {
	w, s, tok := newWorldV2(t, 1)
	w.SetContract(client.CapCommentsWrite, CommentsWriteWrapped)
	_, body, _ := do(t, s, "POST", "/tm/tasks/1/comments", tok, `{"markdown":"hi"}`)
	c, _ := jsonOf(t, body)["comment"].(map[string]any)
	if c["markdown"] != "**hi**" {
		t.Fatalf("the answer carries %v", c["markdown"])
	}
	if got := w.Comments(1); len(got) != 1 || got[0].Text != "**hi**" {
		t.Fatalf("stored %+v", got)
	}
}

// ---- Assignees and tags of a task

func TestServerReference_ThreeAnswersAboutAssigneesAndTagsOfATask(t *testing.T) {
	w, s, tok := newWorldV2(t, 0)
	place := []Place{{Board: bid, Column: colA}}
	w.AddTask(TaskSpec{ID: 1, Places: place, Assignees: []string{"A", "b"}, Tags: []int64{2}})
	w.AddTask(TaskSpec{ID: 2, Places: place, AssigneesNull: true, TagsAbsent: true})
	w.AddTask(TaskSpec{ID: 3, Places: place, AssigneesAbsent: true})
	_, body, _ := do(t, s, "GET", "/tm/tasks?boardId=20&perPage=10", tok, "")
	var out struct {
		Tasks []map[string]json.RawMessage `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	get := func(i int, k string) (string, bool) { v, ok := out.Tasks[i][k]; return string(v), ok }
	if v, _ := get(0, "assignees"); v != `["A","b"]` {
		t.Fatalf("assignees %s", v)
	}
	if v, _ := get(0, "tags"); v != `[2]` {
		t.Fatalf("tags %s", v)
	}
	if v, ok := get(1, "assignees"); !ok || v != "null" {
		t.Fatalf("null assignees: %q %v", v, ok)
	}
	if _, ok := get(1, "tags"); ok {
		t.Fatal("an absent tags key was written")
	}
	if _, ok := get(2, "assignees"); ok {
		t.Fatal("an absent assignees key was written")
	}
	if v, ok := get(2, "tags"); !ok || v != "[]" {
		t.Fatalf("default tags %q %v", v, ok)
	}
}

func TestOperatorV2_ActionsChangeWhatTheAnswersShowAndMoveUpdatedAt(t *testing.T) {
	w, _, _ := newWorldV2(t, 1)
	clock := time.Now().UTC().Add(24 * time.Hour)
	vc := NewVirtualClock(clock)
	w.SetVirtualDelay(vc)
	w.AddTag(TagSpec{ID: 2, Title: "t"})
	w.AddMember(MemberSpec{ID: "m1"})

	steps := []struct {
		name string
		do   func()
		ok   func(TaskSpec) bool
	}{
		{"assign", func() { w.OperatorAssign(1, "m1") }, func(k TaskSpec) bool { return reflect.DeepEqual(k.Assignees, []string{"m1"}) }},
		{"unassign", func() { w.OperatorUnassign(1, "M1") }, func(k TaskSpec) bool { return len(k.Assignees) == 0 }},
		{"add a tag", func() { w.OperatorAddTag(1, 2) }, func(k TaskSpec) bool { return reflect.DeepEqual(k.Tags, []int64{2}) }},
		{"remove a tag", func() { w.OperatorRemoveTag(1, 2) }, func(k TaskSpec) bool { return len(k.Tags) == 0 }},
		{"add a place", func() { w.OperatorAddPlace(1, Place{Board: bid2, Column: colX}) }, func(k TaskSpec) bool { return len(k.Places) == 2 }},
		{"remove a place", func() { w.OperatorRemovePlace(1, bid) }, func(k TaskSpec) bool { return len(k.Places) == 1 && k.Places[0].Board == bid2 }},
		{"move to another board", func() { w.OperatorMoveToBoard(1, Place{Board: bid, Column: colB}) }, func(k TaskSpec) bool { return len(k.Places) == 1 && k.Places[0] == Place{Board: bid, Column: colB} }},
	}
	last, _ := w.Task(1)
	for _, c := range steps {
		vc.Advance(time.Minute)
		c.do()
		got, _ := w.Task(1)
		if !c.ok(got) {
			t.Fatalf("%s: %+v", c.name, got)
		}
		if !got.UpdatedAt.After(last.UpdatedAt) {
			t.Fatalf("%s did not move updatedAt: %v -> %v", c.name, last.UpdatedAt, got.UpdatedAt)
		}
		last = got
	}

	// A tag of the workspace: renamed, then deleted from the list and from every task.
	w.OperatorAddTag(1, 2)
	w.OperatorRenameTag(2, "renamed")
	if w.tags[0].Title != "renamed" {
		t.Fatalf("tag = %+v", w.tags[0])
	}
	w.OperatorDeleteTag(2)
	if st, _ := w.Task(1); len(st.Tags) != 0 || len(w.tags) != 0 {
		t.Fatalf("a deleted tag is still there: %v %v", st.Tags, w.tags)
	}
	w.OperatorRemoveMember("m1")
	if len(w.members) != 0 {
		t.Fatal("the member stays")
	}
	w.OperatorRenameColumn(colA, "Renamed")
	if w.columns[0].Name != "Renamed" {
		t.Fatalf("column = %+v", w.columns[0])
	}
}

// ---- Journal, delay, rules

func TestServerJournalV2_KindsFollowTheFiveKindsOfTheClientsCount(t *testing.T) {
	w, s, tok := newWorldV2(t, 2)
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/ws", ""}, {"GET", "/ws/members", ""}, {"GET", "/user/me", ""}, // screen
		{"GET", "/tm/projects", ""}, {"GET", "/ws/tags", ""}, // structure
		{"GET", "/tm/tasks/1", ""},                                                                                                        // task
		{"GET", "/tm/tasks/1/comments", ""},                                                                                               // comments
		{"POST", "/tm/tasks/1/comments", `{"markdown":"x"}`}, {"PUT", "/tm/tasks/1", `{"tags":[]}`}, {"POST", "/tm/tasks/1/complete", ""}, // write
	} {
		do(t, s, c.method, c.path, tok, c.body)
	}
	want := client.Counters{Structure: 2, Task: 1, Write: 3, Comments: 1, Screen: 3}
	if got := w.Counts(); got != want {
		t.Fatalf("counts %+v, want %+v", got, want)
	}
	if n := len(w.UnknownRoutes()); n != 0 {
		t.Fatalf("%d unknown routes", n)
	}
	for _, e := range w.Log() {
		if e.At.IsZero() {
			t.Fatalf("entry %d has no moment", e.Seq)
		}
	}
}

// The guard О10 finds what it must: a creation of a tag, assignees, locations
// and a rename of a task are unknown routes. A control for the guard of the
// layer: a zero result of the guard means something only if the guard can see
// a violation.
func TestServerJournalV2_TheGuardSeesACreationOfATagAndOtherCallsOutsideTheTable(t *testing.T) {
	w, s, tok := newWorldV2(t, 1)
	for _, c := range []struct{ method, path string }{
		{"POST", "/ws/tags"}, {"DELETE", "/ws/tags/3"}, {"PUT", "/ws/tags/3"},
		{"POST", "/tm/tasks/1/assignees"}, {"POST", "/tm/tasks/1/locations"}, {"POST", "/tm/tasks"},
		{"GET", "/tm/tasks/1/comments/5"}, {"DELETE", "/tm/tasks/1/comments"}, {"PATCH", "/tm/tasks/1"},
	} {
		if status, _, _ := do(t, s, c.method, c.path, tok, `{}`); status != 404 {
			t.Fatalf("%s %s: %d", c.method, c.path, status)
		}
	}
	if n := len(w.UnknownRoutes()); n != 9 {
		t.Fatalf("%d unknown routes, want 9", n)
	}
	for _, e := range w.UnknownRoutes() {
		if e.Kind != KindUnknown || e.Decision != DecisionUnknownRoute {
			t.Fatalf("entry %+v", e)
		}
	}
}

// The negative controls of the watchdog every test of a pass runs (О10): each
// kind of violation planted in a journal is found, and a journal of lawful
// calls gives none.
func TestServerJournalV2_TheWatchdogFindsEachKindOfViolation(t *testing.T) {
	w, s, tok := newWorldV2(t, 1)
	do(t, s, "GET", "/tm/projects", tok, "")
	if v := w.Violations(1, tok); len(v) != 0 {
		t.Fatalf("a lawful call: %v", v)
	}
	want := func(what string, w *World, found []string) {
		t.Helper()
		for _, v := range found {
			if strings.Contains(v, what) {
				return
			}
		}
		t.Errorf("the watchdog does not see %q: %v", what, found)
	}

	do(t, s, "POST", "/ws/tags", tok, `{"title":"x"}`)
	want("unknown route: POST /ws/tags", w, w.Violations(1, tok))
	do(t, s, "PUT", "/tm/tasks/1", tok, `{"tags":[],"title":"renamed"}`)
	want("besides tags", w, w.Violations(1, tok))
	do(t, s, "GET", "/tm/projects?q="+tok, tok, "")
	want("a token value", w, w.Violations(1, tok))

	p, ps, ptok := newWorldV2(t, 1)
	p.SetDelay(60 * time.Millisecond)
	done := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() { st, _, _ := do(t, ps, "GET", "/ws/members", ptok, ""); done <- st }()
	}
	<-done
	<-done
	want("requests in flight", p, p.Violations(1, ptok))
}

func TestServerJournalV2_ConcurrentCountsParallelReadsAndNoTokenIsKept(t *testing.T) {
	w, s, tok := newWorldV2(t, 3)
	w.SetDelay(60 * time.Millisecond)
	errc := make(chan int, 4)
	for i := 0; i < 4; i++ {
		go func() { st, _, _ := do(t, s, "GET", "/ws/members", tok, ""); errc <- st }()
	}
	for i := 0; i < 4; i++ {
		if st := <-errc; st != 200 {
			t.Fatalf("status %d", st)
		}
	}
	if m := w.MaxConcurrent(); m < 2 || m > 4 {
		t.Fatalf("MaxConcurrent = %d", m)
	}
	dump, _ := json.Marshal(w.Log())
	if ContainsToken(string(dump), tok) {
		t.Fatal("the token value is in the journal")
	}
	// The negative control of the scanner.
	if !ContainsToken("Bearer "+tok, tok) {
		t.Fatal("the scanner does not find a token that is there")
	}
}

func TestServerDelay_AVirtualDelayMovesTheSharedClockExactlyAndDoesNotWait(t *testing.T) {
	w, s, tok := newWorldV2(t, 1)
	start := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	vc := NewVirtualClock(start)
	w.SetVirtualDelay(vc)
	w.SetDelay(10 * time.Second)
	w.AddRule(Rule{Path: "/tm/projects", Delay: 2 * time.Second})
	began := time.Now()
	for i := 0; i < 3; i++ {
		do(t, s, "GET", "/tm/projects", tok, "")
	}
	do(t, s, "GET", "/ws", tok, "")
	if took := time.Since(began); took > 3*time.Second {
		t.Fatalf("a virtual delay waited %v", took)
	}
	// 4 requests at 10 s, 3 of them with 2 s more.
	if got, want := vc.Now().Sub(start), 4*10*time.Second+3*2*time.Second; got != want {
		t.Fatalf("the clock moved by %v, want %v", got, want)
	}
	// The server clock is the shared clock: the moments of the journal and updatedAt follow it.
	if e := w.Log()[3]; !e.At.Equal(start.Add(3 * 12 * time.Second)) {
		t.Fatalf("moment of the fourth request %v", e.At)
	}
	w.OperatorRename(1, "later")
	if st, _ := w.Task(1); !st.UpdatedAt.Equal(vc.Now()) {
		t.Fatalf("updatedAt %v, clock %v", st.UpdatedAt, vc.Now())
	}
}

func TestServerMarks_AWindowIsTheEntriesBetweenTwoMarks(t *testing.T) {
	w, s, tok := newWorldV2(t, 1)
	do(t, s, "GET", "/tm/projects", tok, "")
	w.Mark("start")
	do(t, s, "GET", "/ws/members", tok, "")
	do(t, s, "GET", "/tm/tasks/1/comments", tok, "")
	w.Mark("end")
	do(t, s, "GET", "/tm/projects", tok, "")
	win := w.Window("start", "end")
	if len(win) != 2 || win[0].Path != "/ws/members" || win[1].Path != "/tm/tasks/1/comments" {
		t.Fatalf("window = %+v", win)
	}
	if got := WindowCounts(win); got != (client.Counters{Comments: 1, Screen: 1}) {
		t.Fatalf("window counts %+v", got)
	}
	if w.Window("end", "start") != nil || w.Window("start", "nope") != nil {
		t.Fatal("a reversed or unknown window must be empty")
	}
}

func TestServerRules_FailBoardFailsOneBoardOnlyAndATokenLabelFailsOneBinding(t *testing.T) {
	w, s, tok := newWorldV2(t, 1)
	other := RandomToken(t)
	w.AcceptToken(other, "new")
	rules := w.FailBoard(bid, Respond(503, ""))
	if st, _, _ := do(t, s, "GET", "/tm/board-columns?boardId=20", tok, ""); st != 503 {
		t.Fatalf("the failed board: %d", st)
	}
	if st, _, _ := do(t, s, "GET", "/tm/tasks?boardId=20", tok, ""); st != 503 {
		t.Fatalf("the failed board tasks: %d", st)
	}
	if st, _, _ := do(t, s, "GET", "/tm/board-columns?boardId=21", tok, ""); st != 200 {
		t.Fatalf("another board: %d", st)
	}
	for _, r := range rules {
		w.CancelRule(r)
	}
	if st, _, _ := do(t, s, "GET", "/tm/board-columns?boardId=20", tok, ""); st != 200 {
		t.Fatalf("after the rules were cancelled: %d", st)
	}
	w.AddRule(Rule{Path: "/tm/projects", Token: "new", Action: Respond(429, "", "Retry-After", "30")})
	if st, _, _ := do(t, s, "GET", "/tm/projects", tok, ""); st != 200 {
		t.Fatalf("the neighbour with the old token: %d", st)
	}
	if st, _, h := do(t, s, "GET", "/tm/projects", other, ""); st != 429 || h.Get("Retry-After") != "30" {
		t.Fatalf("the binding with the new token: %d", st)
	}
}

func TestServerRules_ASwitchAndARuleAndAHookComposeInTheJournalOrder(t *testing.T) {
	w, s, tok := newWorldV2(t, 1)
	var order []string
	w.AddRule(Rule{Path: "/tm/tasks/{id}/comments", Method: "GET", Nth: 1,
		Before: func(w *World) { order = append(order, "before") },
		After:  func(w *World) { order = append(order, "after"); w.SetContract(client.CapCommentsRead, ContractOK) }})
	w.SetContract(client.CapCommentsRead, CommentsReadNoEndpoint)
	st1, _, _ := do(t, s, "GET", "/tm/tasks/1/comments", tok, "")
	st2, _, _ := do(t, s, "GET", "/tm/tasks/1/comments", tok, "")
	if st1 != 404 || st2 != 200 || fmt.Sprint(order) != "[before after]" {
		t.Fatalf("statuses %d %d, order %v: a hook that changes the contract acts after the first answer was decided", st1, st2, order)
	}
}

// doRaw makes a request on a connection of its own: a cut answer is an error,
// and net/http does not repeat the request.
func doRaw(method, url, tok, body string) (*http.Response, error) {
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	hc := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	return hc.Do(req)
}
