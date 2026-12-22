package weeektest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// The tests of the fake itself: it is part of the proof, so its defaults are
// pinned (testing spec, "Собственная проверка сервера"). They talk to it with
// the plain net/http client, not with the WEEEK client.

const (
	pid  = int64(10)
	bid  = int64(20)
	bid2 = int64(21)
	colA = int64(100)
	colB = int64(101)
	colX = int64(900) // a column of the other board
)

// newWorld builds a World with one project, two boards (bid has the columns
// colA and colB, bid2 has colX) and n tasks 1..n on bid in colA. The token
// accepted is returned.
func newWorld(t *testing.T, n int) (*World, string) {
	t.Helper()
	w := NewWorld()
	tok := RandomToken(t)
	w.AcceptToken(tok, "old")
	w.AddProject(ProjectSpec{ID: pid, Name: "Project"})
	w.AddBoard(BoardSpec{ID: bid, ProjectID: pid, Name: "Board"})
	w.AddBoard(BoardSpec{ID: bid2, ProjectID: pid, Name: "Other board", IsPrivate: true})
	w.AddColumn(ColumnSpec{ID: colA, BoardID: bid, Name: "Todo"})
	w.AddColumn(ColumnSpec{ID: colB, BoardID: bid, Name: "Done"})
	w.AddColumn(ColumnSpec{ID: colX, BoardID: bid2, Name: "Elsewhere"})
	for i := 1; i <= n; i++ {
		w.AddTask(TaskSpec{ID: int64(i), Title: fmt.Sprintf("Task %d", i), Places: []Place{{Board: bid, Column: colA}}})
	}
	return w, tok
}

func do(t *testing.T, s *Server, method, path, tok, body string) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(method, s.URL()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func decode(t *testing.T, body string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("not a JSON object: %q", body)
	}
	return m
}

func taskIDs(t *testing.T, body string) []int64 {
	t.Helper()
	var out struct {
		Tasks []struct {
			ID int64 `json:"id"`
		} `json:"tasks"`
		HasMore bool `json:"hasMore"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("tasks: %v", err)
	}
	ids := make([]int64, len(out.Tasks))
	for i, x := range out.Tasks {
		ids[i] = x.ID
	}
	return ids
}

// Without perPage the list is 20 tasks with hasMore true: the live
// observation FT-16 stands on. A fake that served everything would let a
// client that forgot perPage pass.
func TestServer_TaskListWithoutPerPageServesTwentyAndHasMore(t *testing.T) {
	w, tok := newWorld(t, 45)
	s := NewServer(t, w)
	status, body, _ := do(t, s, "GET", "/tm/tasks?boardId=20", tok, "")
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	if ids := taskIDs(t, body); len(ids) != 20 || ids[0] != 1 || ids[19] != 20 {
		t.Fatalf("ids = %v", ids)
	}
	if string(decode(t, body)["hasMore"]) != "true" {
		t.Fatalf("hasMore is not true: %s", body)
	}
}

func TestServer_TaskListPagesByPerPageAndOffsetUntilHasMoreIsFalse(t *testing.T) {
	w, tok := newWorld(t, 250)
	s := NewServer(t, w)
	var got []int64
	for offset, pages := 0, 0; ; pages++ {
		_, body, _ := do(t, s, "GET", fmt.Sprintf("/tm/tasks?boardId=20&perPage=100&offset=%d", offset), tok, "")
		ids := taskIDs(t, body)
		got = append(got, ids...)
		offset += len(ids)
		if string(decode(t, body)["hasMore"]) != "true" {
			if pages != 2 {
				t.Fatalf("pages = %d, want 3", pages+1)
			}
			break
		}
	}
	if len(got) != 250 {
		t.Fatalf("got %d tasks", len(got))
	}
}

func TestServer_ListsAreNotPaginated(t *testing.T) {
	w, tok := newWorld(t, 0)
	s := NewServer(t, w)
	_, body, _ := do(t, s, "GET", "/tm/projects", tok, "")
	if _, has := decode(t, body)["hasMore"]; has {
		t.Fatalf("projects carry hasMore: %s", body)
	}
}

func TestServer_StructureCallsWithoutTheirRequiredParameterAre422(t *testing.T) {
	w, tok := newWorld(t, 3)
	s := NewServer(t, w)
	for _, path := range []string{"/tm/boards", "/tm/board-columns", "/tm/tasks"} {
		status, body, _ := do(t, s, "GET", path, tok, "")
		if status != 422 {
			t.Fatalf("%s: status %d", path, status)
		}
		m := decode(t, body)
		if string(m["success"]) != "false" || m["errors"] == nil {
			t.Fatalf("%s: not the 422 shape: %s", path, body)
		}
	}
}

func TestServer_TaskListDoesNotServeOtherBoardsTasks(t *testing.T) {
	w, tok := newWorld(t, 3)
	w.AddTask(TaskSpec{ID: 77, Title: "Elsewhere", Places: []Place{{Board: bid2, Column: colX}}})
	s := NewServer(t, w)
	_, body, _ := do(t, s, "GET", "/tm/tasks?boardId=20&perPage=100", tok, "")
	if ids := taskIDs(t, body); len(ids) != 3 {
		t.Fatalf("ids = %v", ids)
	}
	w.LeakForeignTasks(true)
	_, body, _ = do(t, s, "GET", "/tm/tasks?boardId=20&perPage=100", tok, "")
	if ids := taskIDs(t, body); len(ids) != 4 {
		t.Fatalf("with the leak on, ids = %v", ids)
	}
}

func TestServer_MoveToAColumnOfAnotherBoardIs422AndTheTaskStays(t *testing.T) {
	w, tok := newWorld(t, 1)
	s := NewServer(t, w)
	status, _, _ := do(t, s, "POST", "/tm/tasks/1/board-column", tok, `{"boardColumnId":900}`)
	if status != 422 {
		t.Fatalf("status %d, want 422", status)
	}
	if got, _ := w.Task(1); got.Places[0].Column != colA {
		t.Fatalf("the task moved to %d", got.Places[0].Column)
	}
	for _, body := range []string{``, `not json`, `{}`, `{"boardColumnId":"x"}`, `{"boardColumnId":0}`, `{"boardColumnId":12345}`} {
		if status, _, _ := do(t, s, "POST", "/tm/tasks/1/board-column", tok, body); status != 422 {
			t.Fatalf("body %q: status %d, want 422", body, status)
		}
	}
}

func TestServer_MoveInsideTheBoardChangesTheColumnAndUpdatedAt(t *testing.T) {
	w, tok := newWorld(t, 1)
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	w.SetClock(func() time.Time { return at })
	s := NewServer(t, w)
	status, body, _ := do(t, s, "POST", "/tm/tasks/1/board-column", tok, `{"boardColumnId":101}`)
	if status != 200 || string(decode(t, body)["success"]) != "true" {
		t.Fatalf("status %d: %s", status, body)
	}
	got, _ := w.Task(1)
	if got.Places[0].Column != colB || !got.UpdatedAt.Equal(at) {
		t.Fatalf("task = %+v", got)
	}
}

func TestServer_CompleteAndUncompleteAreIdempotentAndIgnoreTheColumn(t *testing.T) {
	w, tok := newWorld(t, 1)
	s := NewServer(t, w)
	for i := 0; i < 2; i++ {
		if status, _, _ := do(t, s, "POST", "/tm/tasks/1/complete", tok, ""); status != 200 {
			t.Fatalf("complete #%d: %d", i, status)
		}
		if got, _ := w.Task(1); !got.Completed || got.Places[0].Column != colA {
			t.Fatalf("after complete #%d: %+v", i, got)
		}
	}
	for i := 0; i < 2; i++ {
		if status, _, _ := do(t, s, "POST", "/tm/tasks/1/un-complete", tok, ""); status != 200 {
			t.Fatalf("un-complete #%d: %d", i, status)
		}
		if got, _ := w.Task(1); got.Completed {
			t.Fatalf("after un-complete #%d: %+v", i, got)
		}
	}
}

func TestServer_SuccessKeySpellingIsPerWrite(t *testing.T) {
	w, tok := newWorld(t, 1)
	w.SetSuccessKey(WriteBoardColumn, "sucess")
	s := NewServer(t, w)
	_, body, _ := do(t, s, "POST", "/tm/tasks/1/board-column", tok, `{"boardColumnId":101}`)
	if body != `{"sucess":true}` {
		t.Fatalf("board-column body %s", body)
	}
	_, body, _ = do(t, s, "POST", "/tm/tasks/1/complete", tok, "")
	if body != `{"success":true}` {
		t.Fatalf("complete body %s", body)
	}
}

func TestServer_SingleTaskReadAndMissingTask(t *testing.T) {
	w, tok := newWorld(t, 2)
	s := NewServer(t, w)
	status, body, _ := do(t, s, "GET", "/tm/tasks/2", tok, "")
	if status != 200 || decode(t, body)["task"] == nil {
		t.Fatalf("status %d: %s", status, body)
	}
	if status, _, _ := do(t, s, "GET", "/tm/tasks/99", tok, ""); status != 404 {
		t.Fatalf("missing task: %d", status)
	}
}

func TestServer_UnknownTokenAndMissingHeaderGet401WithTheirLabels(t *testing.T) {
	w, tok := newWorld(t, 0)
	s := NewServer(t, w)
	if status, _, _ := do(t, s, "GET", "/ws", "", ""); status != 401 {
		t.Fatalf("no header: %d", status)
	}
	if status, _, _ := do(t, s, "GET", "/ws", "wkt_not_accepted", ""); status != 401 {
		t.Fatalf("foreign token: %d", status)
	}
	if status, _, _ := do(t, s, "GET", "/ws", tok, ""); status != 200 {
		t.Fatalf("accepted token: %d", status)
	}
	log := w.Log()
	labels := []string{log[0].Token, log[1].Token, log[2].Token}
	if fmt.Sprint(labels) != "[none foreign old]" || log[0].HasAuth || !log[1].HasAuth {
		t.Fatalf("labels = %v, entries %+v", labels, log)
	}
}

func TestServer_JournalKeepsNeitherTheTokenNorTheHeaders(t *testing.T) {
	w, tok := newWorld(t, 2)
	s := NewServer(t, w)
	do(t, s, "GET", "/ws", tok, "")
	do(t, s, "GET", "/tm/tasks?boardId=20", tok, "")
	do(t, s, "POST", "/tm/tasks/1/complete", tok, "")
	dump, err := json.Marshal(w.Log())
	if err != nil {
		t.Fatal(err)
	}
	if ContainsToken(string(dump), tok) || strings.Contains(string(dump), "Authorization") || strings.Contains(string(dump), "Bearer") {
		t.Fatalf("the journal carries the token or a header: %s", dump)
	}
	// Negative control: the scanner finds the value when it is there, in the
	// forms the masking knows.
	if !ContainsToken("x "+string(dump)+" "+tok, tok) {
		t.Fatal("the scanner does not find a token in plain text")
	}
	if !ContainsToken(fmt.Sprintf("%q", tok), tok) {
		t.Fatal("the scanner does not find a quoted token")
	}
}

func TestServer_UnknownRoutesAreMarkedAndAre404(t *testing.T) {
	w, tok := newWorld(t, 1)
	s := NewServer(t, w)
	for _, c := range []struct{ method, path string }{
		{"DELETE", "/tm/tasks/1"},
		{"POST", "/tm/tasks"},
		{"GET", "/tm/projects/10"},
		{"POST", "/tm/tasks/1/rename"},
		{"GET", "/crm/contacts"},
		{"GET", "/tm/tasks/abc"},
	} {
		if status, _, _ := do(t, s, c.method, c.path, tok, ""); status != 404 {
			t.Fatalf("%s %s: %d", c.method, c.path, status)
		}
	}
	if n := len(w.UnknownRoutes()); n != 6 {
		t.Fatalf("unknown routes = %d, want 6", n)
	}
	// A route outside the API prefix is unknown too.
	resp, err := http.Get(strings.TrimSuffix(s.URL(), APIPrefix) + "/ws")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if n := len(w.UnknownRoutes()); n != 7 {
		t.Fatalf("a path without the prefix was served: %d", n)
	}
}

func TestServer_JournalSeqHasNoGapsAndKindsFollowTheClientsCounters(t *testing.T) {
	w, tok := newWorld(t, 3)
	s := NewServer(t, w)
	do(t, s, "GET", "/ws", tok, "")
	do(t, s, "GET", "/tm/projects", tok, "")
	do(t, s, "GET", "/tm/tasks/1", tok, "")
	do(t, s, "POST", "/tm/tasks/1/complete", tok, "")
	do(t, s, "POST", "/tm/tasks/1/board-column", tok, `{"boardColumnId":101}`)
	for i, e := range w.Log() {
		if e.Seq != i+1 {
			t.Fatalf("entry %d has Seq %d", i, e.Seq)
		}
	}
	if got, want := w.Counts(), (client.Counters{Structure: 1, Task: 1, Write: 2, Screen: 1}); got != want {
		t.Fatalf("counts = %+v, want %+v", got, want)
	}
}

func TestRules_NthTimesQueryAndFirstMatchWins(t *testing.T) {
	w, tok := newWorld(t, 250)
	s := NewServer(t, w)
	// Second task-list request, twice: 503. A broader rule below must not
	// get the request the first one took.
	w.AddRule(Rule{Method: "GET", Path: "/tm/tasks", Nth: 2, Times: 2, Action: Respond(503, "")})
	w.AddRule(Rule{Method: "GET", Path: "/tm/tasks", Action: Respond(418, ""), Nth: 3})
	var got []int
	for i := 0; i < 5; i++ {
		status, _, _ := do(t, s, "GET", "/tm/tasks?boardId=20&perPage=100", tok, "")
		got = append(got, status)
	}
	// matched counts: request 3 is also the 3rd match of rule two, but rule
	// one fired first (the 3rd match is inside its Nth..Nth+Times window).
	if fmt.Sprint(got) != "[200 503 503 200 200]" {
		t.Fatalf("statuses = %v", got)
	}
	for _, e := range w.Log() {
		want := DecisionServed
		if e.Status == 503 {
			want = DecisionInjected
		}
		if e.Decision != want {
			t.Fatalf("entry %d (%d) decision %q, want %q", e.Seq, e.Status, e.Decision, want)
		}
	}
}

func TestRules_QueryParameterPatternSelectsOnePage(t *testing.T) {
	w, tok := newWorld(t, 250)
	s := NewServer(t, w)
	w.AddRule(Rule{Path: "/tm/tasks", Query: map[string]string{"offset": "100"}, Action: Respond(500, "")})
	for _, c := range []struct {
		offset string
		want   int
	}{{"0", 200}, {"100", 500}, {"200", 200}} {
		if status, _, _ := do(t, s, "GET", "/tm/tasks?boardId=20&perPage=100&offset="+c.offset, tok, ""); status != c.want {
			t.Fatalf("offset %s: %d, want %d", c.offset, status, c.want)
		}
	}
}

func TestRules_EveryRequestRuleStopsWhenCancelled(t *testing.T) {
	w, tok := newWorld(t, 1)
	s := NewServer(t, w)
	r := w.AddRule(Rule{Method: "GET", Path: "/ws", Action: Respond(429, "")})
	for i := 0; i < 3; i++ {
		if status, _, _ := do(t, s, "GET", "/ws", tok, ""); status != 429 {
			t.Fatalf("#%d: %d", i, status)
		}
	}
	w.CancelRule(r)
	if status, _, _ := do(t, s, "GET", "/ws", tok, ""); status != 200 {
		t.Fatalf("after cancel: %d", status)
	}
}

func TestRules_RespondCarriesStatusHeadersAndRawBody(t *testing.T) {
	w, tok := newWorld(t, 1)
	s := NewServer(t, w)
	w.AddRule(Rule{Path: "/tm/projects", Nth: 1, Action: Respond(429, "slow down", "Retry-After", "120", "X-Extra", "1")})
	status, body, h := do(t, s, "GET", "/tm/projects", tok, "")
	if status != 429 || body != "slow down" || h.Get("Retry-After") != "120" || h.Get("X-Extra") != "1" {
		t.Fatalf("status %d body %q headers %v", status, body, h)
	}
}

func TestRules_ReplaceReadServesTheGivenTaskAndNoChangeLeavesTheState(t *testing.T) {
	w, tok := newWorld(t, 1)
	s := NewServer(t, w)
	w.AddRule(Rule{Path: "/tm/tasks/{id}", Nth: 1, Action: ReplaceRead(TaskSpec{ID: 1, Deleted: true, Places: []Place{{Board: bid, Column: colA}}})})
	_, body, _ := do(t, s, "GET", "/tm/tasks/1", tok, "")
	if !strings.Contains(body, `"isDeleted":true`) {
		t.Fatalf("replaced read: %s", body)
	}
	if got, _ := w.Task(1); got.Deleted {
		t.Fatal("ReplaceRead changed the state")
	}
	w.AddRule(Rule{Path: "/tm/tasks/{id}/complete", Nth: 1, Action: NoChange()})
	status, body, _ := do(t, s, "POST", "/tm/tasks/1/complete", tok, "")
	if status != 200 || body != `{"success":true}` {
		t.Fatalf("no-change write: %d %s", status, body)
	}
	if got, _ := w.Task(1); got.Completed {
		t.Fatal("NoChange completed the task")
	}
}

// A hook runs synchronously in the order of the requests: the Before hook of
// request N is seen by request N, the After hook of request N by request N+1.
func TestHooks_RunBeforeAndAfterInTheOrderOfTheRequests(t *testing.T) {
	w, tok := newWorld(t, 1)
	s := NewServer(t, w)
	var (
		mu     sync.Mutex
		events []string
	)
	note := func(e string) { mu.Lock(); events = append(events, e); mu.Unlock() }
	w.AddRule(Rule{Path: "/tm/tasks/{id}", Nth: 1,
		After: func(w *World) { note("after-1"); w.OperatorRename(1, "after first read") }})
	w.AddRule(Rule{Path: "/tm/tasks/{id}", Nth: 2,
		Before: func(w *World) { note("before-2"); w.OperatorRename(1, "before second read") }})
	_, b1, _ := do(t, s, "GET", "/tm/tasks/1", tok, "")
	note("reply-1")
	_, b2, _ := do(t, s, "GET", "/tm/tasks/1", tok, "")
	note("reply-2")
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(b1, `"title":"Task 1"`) {
		t.Fatalf("the After hook of request 1 changed its own answer: %s", b1)
	}
	if !strings.Contains(b2, `"title":"before second read"`) {
		t.Fatalf("the Before hook of request 2 did not reach its answer: %s", b2)
	}
	if fmt.Sprint(events) != "[after-1 reply-1 before-2 reply-2]" {
		t.Fatalf("events = %v", events)
	}
}

func TestHooks_ReplaceTheTokenBetweenRequests(t *testing.T) {
	w, tok := newWorld(t, 0)
	s := NewServer(t, w)
	fresh := RandomToken(t)
	w.AddRule(Rule{Path: "/ws", Nth: 1, After: func(w *World) { w.AcceptToken(fresh, "new"); w.RevokeToken(tok) }})
	if status, _, _ := do(t, s, "GET", "/ws", tok, ""); status != 200 {
		t.Fatalf("first: %d", status)
	}
	if status, _, _ := do(t, s, "GET", "/ws", tok, ""); status != 401 {
		t.Fatalf("old token after replacement: %d", status)
	}
	if status, _, _ := do(t, s, "GET", "/ws", fresh, ""); status != 200 {
		t.Fatalf("new token: %d", status)
	}
	var labels []string
	for _, e := range w.Log() {
		labels = append(labels, e.Token)
	}
	if fmt.Sprint(labels) != "[old foreign new]" {
		t.Fatalf("labels = %v", labels)
	}
}

func TestServer_AbortClosesTheConnectionBeforeHeadersOrInsideTheBody(t *testing.T) {
	w, tok := newWorld(t, 5)
	s := NewServer(t, w)
	w.AddRule(Rule{Path: "/ws", Nth: 1, Action: Abort(-1)})
	if _, err := http.Get(s.URL() + "/ws"); err == nil {
		t.Fatal("the connection was not cut before the headers")
	}
	w.AddRule(Rule{Path: "/tm/tasks", Nth: 1, Action: Abort(20)})
	req, _ := http.NewRequest("GET", s.URL()+"/tm/tasks?boardId=20&perPage=100", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("headers expected: %v", err)
	}
	defer resp.Body.Close()
	if b, err := io.ReadAll(resp.Body); err == nil || len(b) != 20 {
		t.Fatalf("read %d bytes, err %v: the body must break after 20 bytes", len(b), err)
	}
	// The write of an aborted answer is applied: a lost answer.
	w.AddRule(Rule{Path: "/tm/tasks/{id}/complete", Nth: 1, Action: Abort(-1)})
	req, _ = http.NewRequest("POST", s.URL()+"/tm/tasks/1/complete", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	if _, err := http.DefaultClient.Do(req); err == nil {
		t.Fatal("the write answer was not cut")
	}
	if got, _ := w.Task(1); !got.Completed {
		t.Fatal("the aborted write was not applied")
	}
}

func TestServer_HangHoldsTheRequestUntilTheClientGivesUp(t *testing.T) {
	w, tok := newWorld(t, 0)
	s := NewServer(t, w)
	w.AddRule(Rule{Path: "/ws", Nth: 1, Action: Hang()})
	c := &http.Client{Timeout: 150 * time.Millisecond}
	req, _ := http.NewRequest("GET", s.URL()+"/ws", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	start := time.Now()
	if _, err := c.Do(req); err == nil {
		t.Fatal("the hanging request was answered")
	}
	if time.Since(start) < 100*time.Millisecond {
		t.Fatal("the request did not wait")
	}
}

func TestServer_DelayIsReal(t *testing.T) {
	w, tok := newWorld(t, 0)
	s := NewServer(t, w)
	w.SetDelay(80 * time.Millisecond)
	start := time.Now()
	do(t, s, "GET", "/ws", tok, "")
	if d := time.Since(start); d < 80*time.Millisecond {
		t.Fatalf("answered in %v", d)
	}
	w.SetDelay(0)
	w.AddRule(Rule{Path: "/tm/projects", Nth: 1, Delay: 300 * time.Millisecond})
	start = time.Now()
	do(t, s, "GET", "/tm/projects", tok, "")
	if d := time.Since(start); d < 300*time.Millisecond {
		t.Fatalf("the delay of the rule was not applied: %v", d)
	}
	start = time.Now()
	do(t, s, "GET", "/tm/projects", tok, "")
	if d := time.Since(start); d > 250*time.Millisecond {
		t.Fatalf("the delay of a rule stayed on the next request: %v", d)
	}
}

// The journal counts the requests handled at the same moment by one token:
// the proof of "no more than one request in flight" is the maximum.
func TestJournal_ConcurrentCountsRequestsInFlightPerToken(t *testing.T) {
	w, tok := newWorld(t, 0)
	s := NewServer(t, w)
	w.SetDelay(40 * time.Millisecond)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); do(t, s, "GET", "/ws", tok, "") }()
	}
	wg.Wait()
	if m := w.MaxConcurrent(); m < 2 {
		t.Fatalf("four parallel requests gave MaxConcurrent %d", m)
	}
	// Serial requests never overlap.
	w2, tok2 := newWorld(t, 0)
	s2 := NewServer(t, w2)
	for i := 0; i < 4; i++ {
		do(t, s2, "GET", "/ws", tok2, "")
	}
	if m := w2.MaxConcurrent(); m != 1 {
		t.Fatalf("serial requests gave MaxConcurrent %d", m)
	}
}

func TestServer_OrderIsAscendingByDefaultAndMayChangeBetweenPages(t *testing.T) {
	w, tok := newWorld(t, 6)
	s := NewServer(t, w)
	_, body, _ := do(t, s, "GET", "/tm/tasks?boardId=20&perPage=3", tok, "")
	if fmt.Sprint(taskIDs(t, body)) != "[1 2 3]" {
		t.Fatalf("default order: %s", body)
	}
	w.SetOrder(func(call int, ids []int64) []int64 {
		out := append([]int64(nil), ids...)
		if call >= 2 { // the second page of a walk sees a reversed list
			for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
				out[i], out[j] = out[j], out[i]
			}
		}
		return out
	})
	_, body, _ = do(t, s, "GET", "/tm/tasks?boardId=20&perPage=3&offset=3", tok, "")
	if fmt.Sprint(taskIDs(t, body)) != "[3 2 1]" {
		t.Fatalf("changed order: %s", body)
	}
}

func TestServer_LayoutsReportThePlaceAsChosen(t *testing.T) {
	w, tok := newWorld(t, 0)
	s := NewServer(t, w)
	places := []Place{{Board: bid, Column: colA}, {Board: bid2, Column: colX}}
	for _, l := range []struct {
		id        int64
		layout    Layout
		locations bool
		top       bool
	}{{1, LayoutBoth, true, true}, {2, LayoutTopOnly, false, true}, {3, LayoutLocationsOnly, true, false}, {4, LayoutDiverging, true, true}} {
		w.AddTask(TaskSpec{ID: l.id, Layout: l.layout, Places: places})
		_, body, _ := do(t, s, "GET", fmt.Sprintf("/tm/tasks/%d", l.id), tok, "")
		var task map[string]json.RawMessage
		if err := json.Unmarshal(decode(t, body)["task"], &task); err != nil {
			t.Fatal(err)
		}
		if _, has := task["locations"]; has != l.locations {
			t.Fatalf("layout %d: locations present = %v", l.layout, has)
		}
		if _, has := task["boardColumnId"]; has != l.top {
			t.Fatalf("layout %d: top-level column present = %v", l.layout, has)
		}
		if l.layout == LayoutDiverging && string(task["boardColumnId"]) == fmt.Sprint(colA) {
			t.Fatal("the top-level column does not diverge")
		}
	}
	// A column of null is reported as null in both places.
	w.AddTask(TaskSpec{ID: 5, Places: []Place{{Board: bid}}})
	_, body, _ := do(t, s, "GET", "/tm/tasks/5", tok, "")
	if !strings.Contains(body, `"boardColumnId":null`) || !strings.Contains(body, `"locations":[{"boardId":20,"boardColumnId":null}]`) {
		t.Fatalf("null column: %s", body)
	}
}

func TestServer_OverrideBreaksOrDeletesAFieldOfTheAnswer(t *testing.T) {
	w, tok := newWorld(t, 0)
	s := NewServer(t, w)
	w.AddTask(TaskSpec{ID: 1, Places: []Place{{Board: bid, Column: colA}},
		Override: map[string]string{"isCompleted": `"yes"`, "isDeleted": "", "id": "9007199254740993"}})
	_, body, _ := do(t, s, "GET", "/tm/tasks/1", tok, "")
	if !strings.Contains(body, `"isCompleted":"yes"`) || strings.Contains(body, "isDeleted") || !strings.Contains(body, `"id":9007199254740993`) {
		t.Fatalf("override: %s", body)
	}
}

func TestOperator_ActionsMoveUpdatedAtByTheServerClockAndVanishRemovesATask(t *testing.T) {
	w, tok := newWorld(t, 2)
	s := NewServer(t, w)
	now := time.Date(2031, 5, 6, 7, 8, 9, 0, time.UTC)
	w.SetClock(func() time.Time { return now })
	w.OperatorRename(1, "renamed")
	w.OperatorMove(1, colB)
	w.OperatorComplete(1)
	w.OperatorDelete(2)
	w.OperatorRestore(2)
	w.OperatorUncomplete(1)
	got, _ := w.Task(1)
	if got.Title != "renamed" || got.Places[0].Column != colB || got.Completed || !got.UpdatedAt.Equal(now) {
		t.Fatalf("task 1 = %+v", got)
	}
	w.OperatorCreate(TaskSpec{ID: 3, ParentID: 1, Places: []Place{{Board: bid, Column: colA}}})
	if sub, _ := w.Task(3); sub.ParentID != 1 || !sub.UpdatedAt.Equal(now) {
		t.Fatalf("subtask = %+v", sub)
	}
	w.OperatorVanish(2)
	if status, _, _ := do(t, s, "GET", "/tm/tasks/2", tok, ""); status != 404 {
		t.Fatalf("vanished task: %d", status)
	}
	w.OperatorRemoveColumn(colB)
	w.OperatorRemoveBoard(bid2)
	w.OperatorRemoveProject(pid)
	_, body, _ := do(t, s, "GET", "/tm/projects", tok, "")
	if strings.Contains(body, `"id":10`) {
		t.Fatalf("the project is still served: %s", body)
	}
}
