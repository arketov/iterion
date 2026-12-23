package native

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/tracker"
)

// appendJournal adds raw lines to events.jsonl the way a second process, an
// older version or a crash would have left them: the test controls seq,
// order, torn lines and the issue_id of every record.
func appendJournal(t *testing.T, root string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(root, eventsFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("open journal: %v", err)
	}
	defer f.Close()
	for _, l := range lines {
		if _, err := f.WriteString(l); err != nil {
			t.Fatalf("append journal: %v", err)
		}
	}
}

func jline(seq int64, typ, issueID string, payload map[string]any) string {
	e := Event{Seq: seq, Timestamp: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Type: EventType(typ), IssueID: issueID, Payload: payload}
	b, err := json.Marshal(e)
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

func typesOf(events []Event) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = string(e.Type)
	}
	return out
}

func newJournalStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	s := newLockedStore(t, root)
	// Start from an empty journal: what the test appends is all there is.
	if err := os.Remove(filepath.Join(root, eventsFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("clear journal: %v", err)
	}
	return s, root
}

func TestListIssueEvents_SelectsOneIssueInFileOrderNotSeqOrder(t *testing.T) {
	s, root := newJournalStore(t)
	a, err := s.Create(Issue{Title: "a"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Create(Issue{Title: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, eventsFile)); err != nil {
		t.Fatal(err)
	}
	appendJournal(t, root,
		jline(7, "issue_created", a.ID, nil),
		jline(1, "issue_created", b.ID, nil),
		// seq repeats and goes backwards in an old journal: file order decides.
		jline(7, "issue_state_changed", a.ID, map[string]any{"from": "inbox", "to": "ready"}),
		jline(3, "issue_comment_added", a.ID, map[string]any{"comment_id": "c1", "author": "alice"}),
		// a label event that carries this issue's id belongs to the issue
		jline(4, "label_rename", a.ID, map[string]any{"from": "x", "to": "y"}),
		// an event of no issue (board_updated) never enters
		jline(5, "board_updated", "", nil),
		// another issue's event that merely mentions this id in its payload
		jline(6, "issue_unblocked", b.ID, map[string]any{"from": "waiting_deps", "to": "ready", "closed_blocker": a.ID}),
		// an id that only starts with this one is another issue
		jline(8, "issue_updated", a.ID+"0", nil),
	)

	got, err := s.ListIssueEvents(a.ID)
	if err != nil {
		t.Fatalf("ListIssueEvents: %v", err)
	}
	want := []string{"issue_created", "issue_state_changed", "issue_comment_added", "label_rename"}
	if g := typesOf(got); strings.Join(g, ",") != strings.Join(want, ",") {
		t.Fatalf("types = %v, want %v", g, want)
	}
	if seqs := seqsOf(got); fmt.Sprint(seqs) != "[7 7 3 4]" {
		t.Errorf("seqs = %v, want [7 7 3 4] (file order, repeats kept)", seqs)
	}
	for _, e := range got {
		if e.IssueID != a.ID {
			t.Errorf("event %s carries issue_id %q, want %q", e.Type, e.IssueID, a.ID)
		}
	}
	if got[1].Payload["to"] != "ready" {
		t.Errorf("payload not decoded: %+v", got[1].Payload)
	}
}

func TestListIssueEvents_SkipsAnUnreadableLineAndATornTail(t *testing.T) {
	s, root := newJournalStore(t)
	a, err := s.Create(Issue{Title: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, eventsFile)); err != nil {
		t.Fatal(err)
	}
	appendJournal(t, root,
		jline(1, "issue_created", a.ID, nil),
		`{"seq":2,"type":"issue_updated","issue_id":"`+a.ID+`","payl`+"\n", // cut mid-record, newline kept
		jline(3, "issue_comment_added", a.ID, nil),
		`{"seq":4,"type":"issue_state_changed","issue_id":"`+a.ID+`"`, // torn tail, no newline
	)
	got, err := s.ListIssueEvents(a.ID)
	if err != nil {
		t.Fatalf("an unreadable line must not fail the read: %v", err)
	}
	if g := strings.Join(typesOf(got), ","); g != "issue_created,issue_comment_added" {
		t.Fatalf("types = %s, want the two readable records", g)
	}
}

func TestListIssueEvents_NoJournalFileIsAnEmptyListNotNil(t *testing.T) {
	s, _ := newJournalStore(t)
	got, err := s.ListIssueEvents("native:00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatalf("a missing journal is not an error: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want an empty non-nil slice", got)
	}
}

func TestListIssueEvents_IssueWithoutEventsIsAnEmptyList(t *testing.T) {
	s, root := newJournalStore(t)
	appendJournal(t, root, jline(0, "issue_created", "native:other", nil))
	got, err := s.ListIssueEvents("native:00000000-0000-0000-0000-000000000002")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("got %#v err=%v, want an empty non-nil slice", got, err)
	}
}

// NFT-4: the local read walks the whole journal; on the measured live log
// (2430 events, 504 KB) its 95th percentile stays within 200 ms.
func TestListIssueEvents_LocalReadOfA2430EventJournalIsWithin200msAtP95(t *testing.T) {
	s, root := newJournalStore(t)
	target, err := s.Create(Issue{Title: "target"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, eventsFile)); err != nil {
		t.Fatal(err)
	}
	const issues, perIssue = 90, 27 // 2430 events
	var buf bytes.Buffer
	seq := int64(0)
	wantTarget := 0
	for i := 0; i < perIssue; i++ {
		for n := 0; n < issues; n++ {
			id := fmt.Sprintf("native:%08d-0000-0000-0000-000000000000", n)
			if n == 0 {
				id = target.ID
				wantTarget++
			}
			buf.WriteString(jline(seq, "issue_updated", id, map[string]any{"fields": []string{"title", "labels"}, "note": strings.Repeat("x", 120)}))
			seq++
		}
	}
	appendJournal(t, root, buf.String())

	const runs = 40
	durs := make([]time.Duration, 0, runs)
	for i := 0; i < runs; i++ {
		start := time.Now()
		got, err := s.ListIssueEvents(target.ID)
		durs = append(durs, time.Since(start))
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != wantTarget {
			t.Fatalf("read %d events, want %d", len(got), wantTarget)
		}
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	p95 := durs[int(math.Ceil(0.95*float64(len(durs))))-1]
	if p95 > 200*time.Millisecond {
		t.Fatalf("p95 of the local read = %v, want <= 200ms", p95)
	}
}

func TestListIssueEvents_DoesNotWaitForTheWriteLock(t *testing.T) {
	root := t.TempDir()
	s := newLockedStore(t, root)
	card, err := s.Create(Issue{Title: "readable"})
	if err != nil {
		t.Fatal(err)
	}
	holdLock(t, root)

	done := make(chan error, 1)
	go func() {
		_, err := s.ListIssueEvents(card.ID)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ListIssueEvents under a held lock: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the events read waited for the write lock")
	}
}

// ---------------------------------------------------------------------------
// the route
// ---------------------------------------------------------------------------

func eventsMux(s BoardStore) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/native/issues/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		ServeIssueEvents(w, r, s)
	})
	return mux
}

func getEvents(t *testing.T, s BoardStore, id string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	eventsMux(s).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/native/issues/"+id+"/events", nil))
	return w
}

func TestServeIssueEvents_AnswersTheJournalForFullBareAndPrefixIds(t *testing.T) {
	s, root := newJournalStore(t)
	a, err := s.Create(Issue{Title: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, eventsFile)); err != nil {
		t.Fatal(err)
	}
	appendJournal(t, root, jline(0, "issue_created", a.ID, nil), jline(1, "issue_comment_added", a.ID, map[string]any{"comment_id": "c", "author": "x"}))

	bare := strings.TrimPrefix(a.ID, "native:")
	for _, id := range []string{a.ID, bare, bare[:8]} {
		w := getEvents(t, s, id)
		if w.Code != http.StatusOK {
			t.Fatalf("GET events by %q: %d %s", id, w.Code, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("Content-Type = %q", ct)
		}
		var body struct {
			Events []Event `json:"events"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("body: %v: %s", err, w.Body.String())
		}
		if g := strings.Join(typesOf(body.Events), ","); g != "issue_created,issue_comment_added" {
			t.Errorf("events by %q = %s", id, g)
		}
	}
}

func TestServeIssueEvents_ACardWithoutEventsAnswersAnEmptyArrayNeverNull(t *testing.T) {
	s, root := newJournalStore(t)
	a, err := s.Create(Issue{Title: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, eventsFile)); err != nil {
		t.Fatal(err)
	}
	_ = root
	w := getEvents(t, s, a.ID)
	if w.Code != http.StatusOK {
		t.Fatalf("code %d %s", w.Code, w.Body.String())
	}
	if got := strings.TrimSpace(w.Body.String()); got != `{"events":[]}` {
		t.Fatalf("body = %s, want {\"events\":[]}", got)
	}
}

func TestServeIssueEvents_MissingAndDeletedCardsAre404WithOneText(t *testing.T) {
	s, _ := newJournalStore(t)
	a, err := s.Create(Issue{Title: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(a.ID); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{
		"never existed": "native:00000000-0000-0000-0000-00000000dead",
		"deleted":       a.ID,
	} {
		w := getEvents(t, s, id)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: code %d, want 404 (the journal keeps the deleted card's events but the route does not serve them)", name, w.Code)
		}
		if !strings.Contains(w.Body.String(), "issue not found") {
			t.Errorf("%s: body %s, want the text 'issue not found'", name, w.Body.String())
		}
	}
}

func TestServeIssueEvents_AnAmbiguousPrefixIs400(t *testing.T) {
	s, _ := newJournalStore(t)
	for _, title := range []string{"a", "b"} {
		if _, err := s.Create(Issue{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	w := getEvents(t, s, "native:")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("code %d %s, want 400", w.Code, w.Body.String())
	}
	if !errors.Is(mustAmbiguous(t, s), ErrAmbiguousPrefix) {
		t.Fatal("Resolve of a shared prefix must match ErrAmbiguousPrefix")
	}
}

func mustAmbiguous(t *testing.T, s BoardStore) error {
	t.Helper()
	_, err := s.Resolve("native:")
	if err == nil {
		t.Fatal("Resolve of a shared prefix succeeded")
	}
	return err
}

// failingEventsStore resolves every id and fails the events read.
type failingEventsStore struct {
	BoardStore
	readErr error
}

func (f failingEventsStore) Resolve(prefix string) (string, error) { return "native:" + prefix, nil }
func (f failingEventsStore) ListIssueEvents(string) ([]Event, error) {
	return nil, f.readErr
}

func TestServeIssueEvents_AFailedReadIs500WithoutText(t *testing.T) {
	w := getEvents(t, failingEventsStore{readErr: errors.New("disk exploded: secret detail")}, "native:x")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("code %d, want 500", w.Code)
	}
	if strings.Contains(w.Body.String(), "secret detail") || strings.Contains(w.Body.String(), "disk exploded") {
		t.Fatalf("a 5xx body must carry no error text: %s", w.Body.String())
	}
}

func TestServeIssueEvents_NeverAnswers403Or503(t *testing.T) {
	root := t.TempDir()
	s := newLockedStore(t, root)
	a, err := s.Create(Issue{Title: "a"})
	if err != nil {
		t.Fatal(err)
	}
	holdLock(t, root) // another process is writing
	w := getEvents(t, s, a.ID)
	if w.Code != http.StatusOK {
		t.Fatalf("a read under a held write lock answered %d %s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// the author of a REST comment
// ---------------------------------------------------------------------------

func postComment(t *testing.T, api *BoardAPI, id, body string) Issue {
	t.Helper()
	mux := http.NewServeMux()
	api.RegisterRoutesWithMiddleware(mux, "/api/v1/native", nil)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/native/issues/"+id+"/comments", strings.NewReader(body))
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST comment: %d %s", w.Code, w.Body.String())
	}
	var iss Issue
	if err := json.Unmarshal(w.Body.Bytes(), &iss); err != nil {
		t.Fatalf("response: %v", err)
	}
	return iss
}

func TestAddCommentRoute_LocalKeepsTheBodyAuthor(t *testing.T) {
	s := newLockedStore(t, t.TempDir())
	card, _ := s.Create(Issue{Title: "c"})
	api := &BoardAPI{Resolve: func(*http.Request) (BoardStore, error) { return s, nil }}

	iss := postComment(t, api, card.ID, `{"body":"hi","author":"bob"}`)
	if got := iss.Comments[len(iss.Comments)-1].Author; got != "bob" {
		t.Errorf("local author = %q, want bob", got)
	}
	iss = postComment(t, api, card.ID, `{"body":"again"}`)
	if got := iss.Comments[len(iss.Comments)-1].Author; got != "operator" {
		t.Errorf("local author without a body author = %q, want operator", got)
	}
}

func TestAddCommentRoute_CloudAuthorComesFromTheCallerNotTheBody(t *testing.T) {
	s := newLockedStore(t, t.TempDir())
	card, _ := s.Create(Issue{Title: "c"})
	api := &BoardAPI{
		Resolve:       func(*http.Request) (BoardStore, error) { return s, nil },
		CommentAuthor: func(*http.Request) string { return "alice@example.com" },
	}
	iss := postComment(t, api, card.ID, `{"body":"hi","author":"bob"}`)
	if got := iss.Comments[len(iss.Comments)-1].Author; got != "alice@example.com" {
		t.Errorf("author = %q, want alice@example.com (the body's bob must not be used)", got)
	}
}

func TestAddCommentRoute_CloudWithoutAnIdentityIsOperatorNeverTheBodyAuthor(t *testing.T) {
	s := newLockedStore(t, t.TempDir())
	card, _ := s.Create(Issue{Title: "c"})
	api := &BoardAPI{
		Resolve:       func(*http.Request) (BoardStore, error) { return s, nil },
		CommentAuthor: func(*http.Request) string { return "" },
	}
	iss := postComment(t, api, card.ID, `{"body":"hi","author":"bob"}`)
	if got := iss.Comments[len(iss.Comments)-1].Author; got != "operator" {
		t.Errorf("author = %q, want operator", got)
	}
}

// backendFailStore fails AddComment the way the cloud store does on a Mongo
// error: with ErrBackendFailure.
type backendFailStore struct {
	BoardStore
	err error
}

func (b backendFailStore) Resolve(prefix string) (string, error) { return "native:" + prefix, nil }
func (b backendFailStore) AddComment(string, string, string) (*Issue, *Comment, error) {
	return nil, nil, b.err
}

func TestAddCommentRoute_BackendFailureIs500AndOtherWriteErrorsKeepTheirStatus(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"mongo failure", fmt.Errorf("%w: boardmongo: append comment: connection refused", ErrBackendFailure), http.StatusInternalServerError},
		{"not found", tracker.ErrNotFound, http.StatusNotFound},
		{"other write error", errors.New("comment: body required"), http.StatusBadRequest},
	}
	for _, c := range cases {
		api := &BoardAPI{Resolve: func(*http.Request) (BoardStore, error) { return backendFailStore{err: c.err}, nil }}
		mux := http.NewServeMux()
		api.RegisterRoutesWithMiddleware(mux, "/api/v1/native", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/native/issues/x/comments", strings.NewReader(`{"body":"hi"}`)))
		if w.Code != c.want {
			t.Errorf("%s: code %d, want %d (%s)", c.name, w.Code, c.want, w.Body.String())
		}
		if c.want == http.StatusInternalServerError && strings.Contains(w.Body.String(), "connection refused") {
			t.Errorf("%s: a 5xx body must carry no error text: %s", c.name, w.Body.String())
		}
	}
}
