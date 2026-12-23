package dispatcher

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
)

// busyTracker is the fake tracker with a board whose write lock another
// process holds: the move and the give-up stamp each answer the busy refusal.
type busyTracker struct {
	*fakeTracker
	moveBusy  bool
	stampBusy bool
	stamped   bool
}

func (b *busyTracker) busy() error {
	return &native.StoreBusyError{Path: "issues.lock", Wait: 10 * time.Second}
}

func (b *busyTracker) UpdateState(ctx context.Context, id, newState string) error {
	if b.moveBusy {
		return b.busy()
	}
	return b.fakeTracker.UpdateState(ctx, id, newState)
}

func (b *busyTracker) SetGaveUp(id string, g *native.GiveUp) error {
	if b.stampBusy {
		b.stamped = true
		return b.busy()
	}
	return nil
}

func newBusyRetry(t *testing.T, bt func(*fakeTracker) *busyTracker) (*Dispatcher, *busyTracker) {
	t.Helper()
	ft := newFakeTracker()
	ft.issues["i1"] = &tracker.Issue{ID: "i1", Identifier: "T-i1", Title: "queued", WorkflowState: "ready"}
	b := bt(ft)
	c := routerTestDispatcher(t, b)
	e := &retryEntry{
		IssueID: "i1", Identifier: "T-i1", Attempt: 2,
		DueAt: time.Now().Add(time.Hour), PrevRunID: "run-prev",
		Timer: time.AfterFunc(time.Hour, func() {}),
	}
	c.state.retries["i1"] = e
	t.Cleanup(func() { e.Timer.Stop() })
	return c, b
}

func driveRetryDrop(t *testing.T, c *Dispatcher, applied int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodDelete, "/retries/i1", nil)
	req.SetPathValue("id", "i1")
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		c.serveRetryDrop(rec, req)
		close(done)
	}()
	for i := 0; i < applied; i++ {
		applyNextCmd(t, c, context.Background())
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("handler did not return")
	}
	return rec
}

// Step 1, the move to agent.failed_state, is a blocking step: busy there is
// 503 native_store_busy in the project's 5xx shape, nothing is filed, and the
// retry entry stays queued with its hold lifted — the client may repeat.
func TestServeRetryDrop_BusyOnTheMoveIs503AndKeepsTheEntryQueued(t *testing.T) {
	c, bt := newBusyRetry(t, func(ft *fakeTracker) *busyTracker { return &busyTracker{fakeTracker: ft, moveBusy: true} })
	rec := driveRetryDrop(t, c, 2) // cmdHoldRetry, cmdReleaseRetryHold

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d (%s), want 503", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if body["error"] != "internal server error" || body["error_code"] != "native_store_busy" {
		t.Fatalf("body = %s, want the 5xx shape with native_store_busy", rec.Body.String())
	}
	if id, _ := body["request_id"].(string); id == "" || rec.Header().Get("X-Request-ID") != id {
		t.Fatalf("request_id %v vs X-Request-ID %q", body["request_id"], rec.Header().Get("X-Request-ID"))
	}
	if _, has := body["retryable"]; has || rec.Header().Get("Retry-After") != "" || strings.Contains(rec.Body.String(), "write lock") {
		t.Fatalf("retryable, Retry-After or the error text is present: %s", rec.Body.String())
	}
	if bt.stamped {
		t.Fatal("the stamp was written although the move was refused")
	}
	cur, ok := c.state.retries["i1"]
	if !ok || cur.Removing {
		t.Fatalf("the retry entry must stay queued and unheld, got %+v ok=%v", cur, ok)
	}
	bt.fakeTracker.mu.Lock()
	state := bt.fakeTracker.issues["i1"].WorkflowState
	bt.fakeTracker.mu.Unlock()
	if state != "ready" {
		t.Fatalf("card state = %q, want it left where it was", state)
	}
}

// Step 2, the "dispatcher gave up" stamp, is non-blocking: busy there is only
// logged, the card stays filed without the stamp, the entry is dropped and the
// answer is the ordinary 200.
func TestServeRetryDrop_BusyOnTheStampIsLoggedAndTheAnswerIsStill200(t *testing.T) {
	c, bt := newBusyRetry(t, func(ft *fakeTracker) *busyTracker { return &busyTracker{fakeTracker: ft, stampBusy: true} })
	rec := driveRetryDrop(t, c, 2) // cmdHoldRetry, cmdDropRetry

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := c.cfg.Load().Agent.FailedState
	if body["issue_id"] != "i1" || body["status"] != "given_up" || body["state"] != want {
		t.Fatalf("body = %v, want issue_id i1, status given_up, state %q", body, want)
	}
	if !bt.stamped {
		t.Fatal("the stamp was never attempted")
	}
	if _, ok := c.state.retries["i1"]; ok {
		t.Fatal("the retry entry survived although the card was filed")
	}
	bt.fakeTracker.mu.Lock()
	state := bt.fakeTracker.issues["i1"].WorkflowState
	bt.fakeTracker.mu.Unlock()
	if state != want {
		t.Fatalf("card state = %q, want it filed under %q", state, want)
	}
}
