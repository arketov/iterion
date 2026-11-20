package native_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/gofrs/flock"

	"github.com/arketov/iterion/pkg/dispatcher/native"
)

// holdStoreLock takes the board write lock the way another process would.
func holdStoreLock(t *testing.T, root string) (release func()) {
	t.Helper()
	l := flock.New(native.LockPath(root))
	ok, err := l.TryLock()
	if err != nil || !ok {
		t.Fatalf("hold the lock: ok=%v err=%v", ok, err)
	}
	released := false
	release = func() {
		if !released {
			released = true
			_ = l.Unlock()
		}
	}
	t.Cleanup(release)
	return release
}

func busyTestServer(t *testing.T) (*httptest.Server, *native.Store, string) {
	t.Helper()
	t.Setenv(native.LockWaitEnv, "40ms")
	root := t.TempDir()
	s, err := native.NewStore(root)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	mux := http.NewServeMux()
	s.RegisterRoutes(mux, "")
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, s, root
}

func doJSON(t *testing.T, method, url, body string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

// assertBusyShape holds a refusal to the contract: 503, the project's 5xx body
// with the code and a request id, the matching header, and none of the text,
// Retry-After or retryable.
func assertBusyShape(t *testing.T, what string, resp *http.Response, body []byte) {
	t.Helper()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("%s: status %d, want 503; body %s", what, resp.StatusCode, body)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("%s: body is not JSON: %v: %s", what, err, body)
	}
	if m["error"] != "internal server error" || m["error_code"] != "native_store_busy" {
		t.Fatalf("%s: body %s, want error=internal server error and error_code=native_store_busy", what, body)
	}
	id, _ := m["request_id"].(string)
	if id == "" || resp.Header.Get("X-Request-ID") != id {
		t.Fatalf("%s: request_id %q does not match X-Request-ID %q", what, id, resp.Header.Get("X-Request-ID"))
	}
	if _, has := m["retryable"]; has || resp.Header.Get("Retry-After") != "" {
		t.Fatalf("%s: retryable or Retry-After present: %s %v", what, body, resp.Header)
	}
	if strings.Contains(string(body), "board write lock") || strings.Contains(string(body), "issues.lock") {
		t.Fatalf("%s: the error text leaked into the body: %s", what, body)
	}
}

func TestHTTPBusyWriteIs503WithTheProjectsFiveXXShape(t *testing.T) {
	srv, s, root := busyTestServer(t)
	card, err := s.Create(native.Issue{Title: "existing"})
	if err != nil {
		t.Fatal(err)
	}
	holdStoreLock(t, root)

	routes := []struct {
		name, method, path, body string
	}{
		{"create", http.MethodPost, "/issues", `{"title":"new"}`},
		{"patch", http.MethodPatch, "/issues/" + card.ID, `{"body":"x"}`},
		{"transition", http.MethodPost, "/issues/" + card.ID + "/transition", `{"to":"ready"}`},
		{"comment", http.MethodPost, "/issues/" + card.ID + "/comments", `{"body":"hello"}`},
		{"delete", http.MethodDelete, "/issues/" + card.ID, ``},
	}
	for _, r := range routes {
		resp, body := doJSON(t, r.method, srv.URL+r.path, r.body)
		assertBusyShape(t, r.name, resp, body)
	}
	got, err := s.Get(card.ID)
	if err != nil || got.Title != "existing" || got.Body != "" || len(got.Comments) != 0 {
		t.Fatalf("a refused request changed the card: %+v err=%v", got, err)
	}
}

// The refusal is checked before the route's own mapping of errors: a request
// that would be a 400 or a 409 on a free store is still a 503 on a busy one.
func TestHTTPBusyOutranksTheRoutesOwn400And409(t *testing.T) {
	srv, s, root := busyTestServer(t)
	card, err := s.Create(native.Issue{Title: "existing"})
	if err != nil {
		t.Fatal(err)
	}
	// On a free store these two are the 409 and the 400 the test is about.
	resp, body := doJSON(t, http.MethodPost, srv.URL+"/issues/"+card.ID+"/transition", `{"to":"no-such-state"}`)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("control: unknown state on a free store = %d (%s), want 409", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodPost, srv.URL+"/issues", `{"title":"x","state":"no-such-state"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("control: unknown state on create = %d (%s), want 400", resp.StatusCode, body)
	}

	holdStoreLock(t, root)
	resp, body = doJSON(t, http.MethodPost, srv.URL+"/issues/"+card.ID+"/transition", `{"to":"no-such-state"}`)
	assertBusyShape(t, "transition to an unknown state", resp, body)
	resp, body = doJSON(t, http.MethodPost, srv.URL+"/issues", `{"title":"x","state":"no-such-state"}`)
	assertBusyShape(t, "create into an unknown state", resp, body)
}

func TestHTTPReadsAnswerWhileTheStoreIsBusy(t *testing.T) {
	srv, s, root := busyTestServer(t)
	card, err := s.Create(native.Issue{Title: "existing"})
	if err != nil {
		t.Fatal(err)
	}
	holdStoreLock(t, root)
	for _, path := range []string{"/issues", "/issues/" + card.ID, "/board"} {
		resp, body := doJSON(t, http.MethodGet, srv.URL+path, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s on a busy store = %d (%s), want 200", path, resp.StatusCode, body)
		}
	}
}

func TestHTTPRetryAfterTheReleasePasses(t *testing.T) {
	srv, _, root := busyTestServer(t)
	release := holdStoreLock(t, root)
	resp, body := doJSON(t, http.MethodPost, srv.URL+"/issues", `{"title":"later"}`)
	assertBusyShape(t, "create", resp, body)
	release()
	resp, body = doJSON(t, http.MethodPost, srv.URL+"/issues", `{"title":"later"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("the retry after the release = %d (%s), want 201", resp.StatusCode, body)
	}
}

// A request that records a comment, stamps a bot and moves the card is three
// writes. Busy on the second ends the request with 503; the comment already
// written stays, the step after it is not run.
func TestHTTPCommentRouteStopsAtTheBusyStepAndKeepsTheWrittenOnes(t *testing.T) {
	srv, s, root := busyTestServer(t)
	card, err := s.Create(native.Issue{Title: "multi step", State: "inbox"})
	if err != nil {
		t.Fatal(err)
	}
	// The comment dispatcher runs between the comment and the bot stamp: that
	// is where another process takes the lock.
	s.SetCommentDispatcher(func(native.Issue, string) (string, map[string]string, string, bool) {
		holdStoreLock(t, root)
		return "review", map[string]string{"k": "v"}, "ready", true
	})
	resp, body := doJSON(t, http.MethodPost, srv.URL+"/issues/"+card.ID+"/comments", `{"body":"/review please"}`)
	assertBusyShape(t, "comment + bot + move", resp, body)

	got, err := s.Get(card.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Comments) != 1 || got.Comments[0].Body != "/review please" {
		t.Fatalf("the comment written before the busy step is gone: %+v", got.Comments)
	}
	if got.Bot != "" || got.State != "inbox" {
		t.Fatalf("a step after the busy one ran: bot %q state %q", got.Bot, got.State)
	}
}

func TestHTTPBoardSettingsWriteIsRefusedBusyToo(t *testing.T) {
	srv, s, root := busyTestServer(t)
	b, err := s.Board()
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(b)
	holdStoreLock(t, root)
	resp, body := doJSON(t, http.MethodPut, srv.URL+"/board", string(payload))
	assertBusyShape(t, "PUT /board", resp, body)
}

// A comment posted through the REST route (AddComment, then Get for the bot
// args, Update, SetStateOrReopen) races a second store instance in the same
// process and a child process that write the same card: every comment is on
// disk afterwards, none is overwritten by a writer working from its memory.
func TestHTTPCommentRouteRacingAnotherInstanceAndAProcessLosesNoComment(t *testing.T) {
	t.Setenv(native.LockWaitEnv, "off")
	root := t.TempDir()
	a, err := native.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	b, err := native.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	card, err := a.Create(native.Issue{Title: "shared with REST"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a.RegisterRoutes(mux, "")
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	const each = 20
	child := exec.Command(os.Args[0], "-test.run=^TestHelperNativeStoreWriter$")
	child.Env = append(os.Environ(),
		"ITERION_TEST_NATIVE_CHILD_ROOT="+root,
		"ITERION_TEST_NATIVE_CHILD_CARD="+card.ID,
		"ITERION_TEST_NATIVE_CHILD_COUNT="+strconv.Itoa(each),
	)
	var childOut bytes.Buffer
	child.Stdout, child.Stderr = &childOut, &childOut
	if err := child.Start(); err != nil {
		t.Fatalf("start the child: %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { // the REST writer, through the full multi-step route
		defer wg.Done()
		for i := 0; i < each; i++ {
			body := fmt.Sprintf(`{"author":"rest","body":"rest-%d","bot":"review","bot_args":{"n":"%d"}}`, i, i)
			resp, data := doJSON(t, http.MethodPost, srv.URL+"/issues/"+card.ID+"/comments", body)
			if resp.StatusCode != http.StatusOK {
				t.Errorf("REST comment %d = %d (%s)", i, resp.StatusCode, data)
				return
			}
		}
	}()
	go func() { // another instance of the store, this process
		defer wg.Done()
		for i := 0; i < each; i++ {
			if _, _, err := b.AddComment(card.ID, "instance", fmt.Sprintf("instance-%d", i)); err != nil {
				t.Errorf("instance AddComment %d: %v", i, err)
				return
			}
		}
	}()
	wg.Wait()
	if err := child.Wait(); err != nil {
		t.Fatalf("the child failed: %v\n%s", err, childOut.String())
	}

	fresh, err := native.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fresh.Close() })
	got, err := fresh.Get(card.ID)
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, c := range got.Comments {
		count[c.Author]++
	}
	if count["rest"] != each || count["instance"] != each || count["child"] != each {
		t.Fatalf("comments on disk by author = %v, want %d each: a writer lost another's", count, each)
	}
	if got.Bot != "review" {
		t.Fatalf("the REST route's bot stamp is gone: %q", got.Bot)
	}
}
