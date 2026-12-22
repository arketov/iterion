package binding

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

// base is the instant the fake clock starts at. It has a sub-millisecond part
// on purpose: every store has to keep an instant to the millisecond only.
var base = time.Date(2026, 3, 1, 10, 0, 0, 123456789, time.UTC)

// clock is a settable clock the stores stamp `created_at` and `updated_at`
// with.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: base} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// harness is one store under test with its clock and its context.
type harness struct {
	store Store
	ctx   context.Context
	clock *clock
	// raw returns the serialized record of the key, read past the store's own
	// decoding: the file's JSON, the Mongo document. A key written and not read
	// back would otherwise go unnoticed.
	raw func(t *testing.T, key string) map[string]any
}

// rawFromStore is the serialized record of a store with no serialized form of
// its own (the memory store): the JSON of the record it returns.
func rawFromStore(s Store) func(t *testing.T, key string) map[string]any {
	return func(t *testing.T, key string) map[string]any {
		t.Helper()
		b, err := s.Get(context.Background(), key)
		if err != nil {
			t.Fatalf("Get(%q): %v", key, err)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(js(t, b)), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
}

// rawFromFile reads the record of the key from the binding file itself.
func rawFromFile(path string) func(t *testing.T, key string) map[string]any {
	return func(t *testing.T, key string) map[string]any {
		t.Helper()
		var doc struct {
			Bindings []map[string]any `json:"bindings"`
		}
		if err := json.Unmarshal(readRaw(t, path), &doc); err != nil {
			t.Fatal(err)
		}
		for _, b := range doc.Bindings {
			if b["team_id"] == key {
				return b
			}
		}
		t.Fatalf("the file has no record %q", key)
		return nil
	}
}

// newHarness builds the store of one implementation for one check.
type newHarness func(t *testing.T) *harness

func validSettings() Settings {
	return Settings{
		ProjectID: 101, ProjectName: "Development",
		BoardID: 202, BoardName: "Sprint",
		Mapping: []MapRow{
			{State: "backlog", ColumnID: 301, ColumnName: "Backlog"},
			{State: "done", ColumnID: 304, ColumnName: "Done"},
		},
		EntryState:      "inbox",
		IntervalSeconds: 120,
	}
}

func (h *harness) create(t *testing.T, key string) Binding {
	t.Helper()
	b, err := h.store.Create(h.ctx, key, validSettings())
	if err != nil {
		t.Fatalf("Create(%q): %v", key, err)
	}
	return b
}

func (h *harness) get(t *testing.T, key string) Binding {
	t.Helper()
	b, err := h.store.Get(h.ctx, key)
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	return b
}

// createEnabled creates and enables a binding.
func (h *harness) createEnabled(t *testing.T, key string) Binding {
	t.Helper()
	h.create(t, key)
	b, err := h.store.Enable(h.ctx, key)
	if err != nil {
		t.Fatalf("Enable(%q): %v", key, err)
	}
	return b
}

// claim claims a pass at `at` with the watermark the store holds now.
func (h *harness) claim(t *testing.T, key, owner string, at time.Time) (Binding, bool) {
	t.Helper()
	seen := h.get(t, key).LastSyncedAt
	b, ok, err := h.store.Claim(h.ctx, key, seen, at, owner, LeaseTTL)
	if err != nil {
		t.Fatalf("Claim(%q): %v", key, err)
	}
	return b, ok
}

// start enables a fresh binding and claims a pass on it; it returns the pass
// the claim hands out.
func (h *harness) start(t *testing.T, key, owner string, at time.Time) PassRef {
	t.Helper()
	h.createEnabled(t, key)
	return h.mustClaim(t, key, owner, at)
}

func (h *harness) mustClaim(t *testing.T, key, owner string, at time.Time) PassRef {
	t.Helper()
	b, ok := h.claim(t, key, owner, at)
	if !ok {
		t.Fatalf("Claim(%q) at %v was not won", key, at)
	}
	return PassRef{Owner: owner, ProjectID: b.ProjectID, BoardID: b.BoardID}
}

func (h *harness) release(t *testing.T, key, owner string) {
	t.Helper()
	if err := h.store.Release(h.ctx, key, owner); err != nil {
		t.Fatalf("Release(%q, %q): %v", key, owner, err)
	}
}

func (h *harness) record(t *testing.T, key string, pass PassRef, r Result) {
	t.Helper()
	if err := h.store.RecordResult(h.ctx, key, pass, r); err != nil {
		t.Fatalf("RecordResult(%q): %v", key, err)
	}
}

func okResult(at time.Time) Result {
	return Result{LastPass: LastPass{StartedAt: at, FinishedAt: at.Add(2 * time.Second), Outcome: OutcomeOK}}
}

func errResult(at time.Time) Result {
	return Result{
		LastPass: LastPass{StartedAt: at, FinishedAt: at.Add(time.Second), Outcome: OutcomeError, Counters: Counters{Errors: 1}},
		Error:    &LastError{Class: "weeek_unavailable", Message: "WEEEK is unavailable", At: at.Add(time.Second)},
	}
}

// js renders a record as JSON: the comparison of two records ignores the
// representation of an instant and of an empty slice.
func js(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func sameRecord(t *testing.T, got, want Binding, what string) {
	t.Helper()
	if g, w := js(t, got), js(t, want); g != w {
		t.Fatalf("%s:\n got  %s\n want %s", what, g, w)
	}
}

func wantErr(t *testing.T, err error, target *Error, what string) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("%s: error = %v, want %q", what, err, target.Code())
	}
}

func wantViolation(t *testing.T, err error, code, field string) *ValidationError {
	t.Helper()
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error = %v, want a *ValidationError with %s", err, code)
	}
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("a ValidationError does not match ErrValidation: %v", err)
	}
	for _, v := range ve.Violations {
		if v.Code == code && (field == "" || v.Field == field) {
			if v.Message == "" {
				t.Fatalf("violation %s has no explanation", code)
			}
			return ve
		}
	}
	t.Fatalf("violations %+v do not include %s on %q", ve.Violations, code, field)
	return nil
}

// allTimes returns every instant of a record, nested ones included.
func allTimes(b Binding) []time.Time {
	ts := []time.Time{b.SuspendedAt, b.LastSyncedAt, b.SyncLeaseUntil, b.RetryNotBefore, b.CreatedAt, b.UpdatedAt}
	if b.LastPass != nil {
		ts = append(ts, b.LastPass.StartedAt, b.LastPass.FinishedAt)
	}
	if b.LastError != nil {
		ts = append(ts, b.LastError.At)
	}
	if b.Degraded != nil {
		for _, r := range b.Degraded.Rows {
			ts = append(ts, r.Since)
		}
		if b.Degraded.Entry != nil {
			ts = append(ts, b.Degraded.Entry.Since)
		}
	}
	return ts
}

// parallel runs n goroutines that start together and waits for all of them.
// The concurrency checks use real goroutines: sequential calls prove nothing
// about atomicity.
func parallel(n int, fn func(i int)) {
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	ready.Add(n)
	done.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer done.Done()
			ready.Done()
			<-start
			fn(i)
		}(i)
	}
	ready.Wait()
	close(start)
	done.Wait()
}
