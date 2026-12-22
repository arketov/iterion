package server

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gofrs/flock"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/store"
)

// The file store's refusal of a write that ran out of wait for the board write
// lock (contracts/file-store-busy.md): the studio's board routes answer 503
// native_store_busy in the project's 5xx shape, whatever status the route would
// have given a store error of its own.

func busyBoardEnv(t *testing.T) (*pipelineBoardTestEnv, string) {
	t.Helper()
	t.Setenv(native.LockWaitEnv, "40ms")
	env := newPipelineBoardTestEnv(t)
	return env, filepath.Join(env.storeDir, "dispatcher")
}

func holdBoardLock(t *testing.T, root string) (release func()) {
	t.Helper()
	l := flock.New(native.LockPath(root))
	ok, err := l.TryLock()
	if err != nil || !ok {
		t.Fatalf("hold the board lock: ok=%v err=%v", ok, err)
	}
	var once sync.Once
	release = func() { once.Do(func() { _ = l.Unlock() }) }
	t.Cleanup(release)
	return release
}

func busyRequest(t *testing.T, method, url, body string) (*http.Response, []byte) {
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

func assertBusy503(t *testing.T, what string, resp *http.Response, body []byte) {
	t.Helper()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("%s: status %d, want 503; body %s", what, resp.StatusCode, body)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("%s: body is not JSON: %s", what, body)
	}
	if m["error"] != "internal server error" || m["error_code"] != "native_store_busy" {
		t.Fatalf("%s: body %s, want error=internal server error and error_code=native_store_busy", what, body)
	}
	id, _ := m["request_id"].(string)
	if id == "" || resp.Header.Get("X-Request-ID") != id {
		t.Fatalf("%s: request_id %q vs X-Request-ID %q", what, id, resp.Header.Get("X-Request-ID"))
	}
	if _, has := m["retryable"]; has || resp.Header.Get("Retry-After") != "" {
		t.Fatalf("%s: retryable or Retry-After present: %s", what, body)
	}
	if strings.Contains(string(body), "board write lock") {
		t.Fatalf("%s: the error text leaked into the body: %s", what, body)
	}
}

// Every changing route of the pipeline board answers 503 on a busy store —
// including the ones that map their store errors to 500 or 409 — and changes
// nothing.
func TestPipelineBoardChangingRoutesAnswer503WhenTheStoreIsBusy(t *testing.T) {
	env, root := busyBoardEnv(t)
	inbox, err := env.board.Create(native.Issue{Title: "In the inbox", State: native.StateInbox, Bot: "review"})
	if err != nil {
		t.Fatal(err)
	}
	working, err := env.board.Create(native.Issue{Title: "Working", State: native.StateInProgress, Bot: "review"})
	if err != nil {
		t.Fatal(err)
	}
	// A dependent parked in waiting_deps whose blocker is done: the scan of
	// recompute-deps wants to promote it.
	blocker, err := env.board.Create(native.Issue{Title: "Blocker", State: native.StateDone, Bot: "review"})
	if err != nil {
		t.Fatal(err)
	}
	dependent, err := env.board.Create(native.Issue{Title: "Dependent", State: native.StateWaitingDeps, Bot: "review", Blockers: []string{blocker.ID}})
	if err != nil {
		t.Fatal(err)
	}
	cards := len(mustList(t, env.board))
	holdBoardLock(t, root)

	base := env.http.URL + "/api/v1/pipeline-board"
	routes := []struct{ name, method, path, body string }{
		{"create", http.MethodPost, "/tasks", `{"bot":"review","title":"New card"}`},
		{"update", http.MethodPatch, "/tasks/" + inbox.ID, `{"body":"edited"}`},
		{"ready", http.MethodPost, "/tasks/" + inbox.ID + "/ready", `{"ready":true}`},
		{"delete", http.MethodDelete, "/tasks/" + inbox.ID, ``},
		{"reset", http.MethodPost, "/tasks/" + working.ID + "/reset", `{}`},
		{"reset fresh", http.MethodPost, "/tasks/" + working.ID + "/reset", `{"fresh":true}`},
		{"close", http.MethodPost, "/tasks/" + working.ID + "/close", `{}`},
		{"bulk ready", http.MethodPost, "/bulk/ready", `{"ids":["` + inbox.ID + `"]}`},
		{"bulk delete", http.MethodPost, "/bulk/delete", `{"ids":["` + inbox.ID + `"]}`},
		{"recompute deps", http.MethodPost, "/bulk/recompute-deps", `{}`},
	}
	for _, r := range routes {
		resp, body := busyRequest(t, r.method, base+r.path, r.body)
		assertBusy503(t, r.name, resp, body)
	}

	for id, wantState := range map[string]string{
		inbox.ID: native.StateInbox, working.ID: native.StateInProgress,
		blocker.ID: native.StateDone, dependent.ID: native.StateWaitingDeps,
	} {
		got, err := env.board.Get(id)
		if err != nil || got.State != wantState || got.Body != "" {
			t.Fatalf("a refused route changed the card %s: %+v err=%v", id, got, err)
		}
	}
	if n := len(mustList(t, env.board)); n != cards {
		t.Fatalf("the board holds %d cards after refused routes, want %d", n, cards)
	}
}

func mustList(t *testing.T, b native.BoardStore) []*native.Issue {
	t.Helper()
	out, err := b.List(native.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Busy is answered where the store is asked: a request the route refuses before
// it writes anything (a blank title, a 400 of the route's own) never asks for the
// lock and keeps its status.
func TestPipelineBoardBusyDoesNotHideARequestErrorFoundBeforeTheWrite(t *testing.T) {
	env, root := busyBoardEnv(t)
	card, err := env.board.Create(native.Issue{Title: "Card", State: native.StateInbox, Bot: "review"})
	if err != nil {
		t.Fatal(err)
	}
	holdBoardLock(t, root)
	resp, body := busyRequest(t, http.MethodPatch, env.http.URL+"/api/v1/pipeline-board/tasks/"+card.ID, `{"title":"   "}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("an invalid request on a busy store = %d (%s), want its own 400: nothing was written, so the lock was never asked for", resp.StatusCode, body)
	}
}

// bulk/delete: a card whose delete finds the store busy ends the whole request
// with 503 — it is not an entry of skipped_why.
func TestPipelineBoardBulkDeleteBusyIs503NotASkippedWhyEntry(t *testing.T) {
	env, root := busyBoardEnv(t)
	card, err := env.board.Create(native.Issue{Title: "Deletable", State: native.StateInbox, Bot: "review"})
	if err != nil {
		t.Fatal(err)
	}
	holdBoardLock(t, root)
	resp, body := busyRequest(t, http.MethodPost, env.http.URL+"/api/v1/pipeline-board/bulk/delete",
		`{"ids":["native:00000000-0000-0000-0000-000000000000","`+card.ID+`"]}`)
	assertBusy503(t, "bulk delete", resp, body)
	if strings.Contains(string(body), "skipped_why") {
		t.Fatalf("the refusal was folded into skipped_why: %s", body)
	}
	if _, err := env.board.Get(card.ID); err != nil {
		t.Fatalf("the card was deleted: %v", err)
	}
}

// The step of close that clears the dispatcher's give-up stamp is one the route
// only logs: busy there leaves the stamp and the answer is the ordinary 200.
func TestPipelineBoardCloseBusyOnTheGiveUpClearIsLoggedNotRefused(t *testing.T) {
	env, root := busyBoardEnv(t)
	issue, err := env.board.Create(native.Issue{Title: "Given up on", State: native.StateInProgress, Bot: "review"})
	if err != nil {
		t.Fatal(err)
	}
	env.seedRun(t, "busy-ack-run", "review", store.RunStatusFailed, func(run *store.Run) {
		run.FilePath = env.botPath
		run.Error = "kaboom"
	})
	if err := env.board.SetLastRun(issue.ID, "busy-ack-run", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := env.board.SetState(issue.ID, native.StateBlocked); err != nil {
		t.Fatal(err)
	}
	if err := env.board.SetGaveUp(issue.ID, &native.GiveUp{RunID: "busy-ack-run", State: native.StateBlocked, Attempts: 3}); err != nil {
		t.Fatal(err)
	}

	// The lock is taken once the blocking step (the move) has finished, which
	// is the moment the clear of the stamp begins.
	var once sync.Once
	var release func()
	restore := native.SetWriteReleasedHookForTest(func(*native.Store) {
		once.Do(func() { release = holdBoardLock(t, root) })
	})
	defer func() {
		restore()
		if release != nil {
			release()
		}
	}()

	resp := closeTask(t, env, issue.ID)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		t.Fatalf("close with a busy clear step = %d (%s), want 200", resp.StatusCode, data)
	}
	restore()
	release()
	got, err := env.board.Get(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.GaveUp == nil {
		t.Fatal("the give-up stamp was cleared although its step found the store busy")
	}
	if got.State != native.StateBlocked {
		t.Fatalf("state = %q, want the filed state", got.State)
	}
}

// After the lock is let go the same request passes.
func TestPipelineBoardRetryAfterTheReleasePasses(t *testing.T) {
	env, root := busyBoardEnv(t)
	release := holdBoardLock(t, root)
	body := `{"bot":"review","title":"Later"}`
	resp, data := busyRequest(t, http.MethodPost, env.http.URL+"/api/v1/pipeline-board/tasks", body)
	assertBusy503(t, "create", resp, data)
	release()
	resp, data = busyRequest(t, http.MethodPost, env.http.URL+"/api/v1/pipeline-board/tasks", body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("the retry after the release = %d (%s), want 201", resp.StatusCode, data)
	}
}

// Reads of the board are not made to wait: the projection answers while a
// writer holds the lock.
func TestPipelineBoardProjectionAnswersWhileTheStoreIsBusy(t *testing.T) {
	env, root := busyBoardEnv(t)
	if _, err := env.board.Create(native.Issue{Title: "Card", State: native.StateInbox, Bot: "review"}); err != nil {
		t.Fatal(err)
	}
	holdBoardLock(t, root)
	resp, err := http.Get(env.http.URL + "/api/v1/pipeline-board")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET pipeline-board on a busy store = %d (%s), want 200", resp.StatusCode, data)
	}
}
