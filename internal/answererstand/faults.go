package answererstand

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/store"
)

// Clock is a manual clock: each reading advances it by Step.
type Clock struct {
	Step time.Duration

	mu  sync.Mutex
	now time.Time
}

// NewClock starts a clock at start, advancing by one second per reading.
func NewClock(start time.Time) *Clock { return &Clock{Step: time.Second, now: start} }

// Now reads the clock.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now
	c.now = c.now.Add(c.Step)
	return now
}

// Timers is a manual timer for the answer's time ceiling: nothing expires
// until Advance passes it.
type Timers struct {
	mu      sync.Mutex
	elapsed time.Duration
	started int
	pending []*timer
}

type timer struct {
	due    time.Duration
	expire func()
	done   bool
}

// After is a runtime.AnswererTimer.
func (ts *Timers) After(d time.Duration, expire func()) func() bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	t := &timer{due: ts.elapsed + d, expire: expire}
	ts.pending = append(ts.pending, t)
	ts.started++
	return func() bool {
		ts.mu.Lock()
		defer ts.mu.Unlock()
		kept := !t.done
		t.done = true
		return kept
	}
}

// Advance moves the time by d and expires, on the caller's goroutine, every
// timer it went past.
func (ts *Timers) Advance(d time.Duration) {
	ts.mu.Lock()
	ts.elapsed += d
	var due []func()
	for _, t := range ts.pending {
		if !t.done && ts.elapsed > t.due {
			t.done = true
			due = append(due, t.expire)
		}
	}
	ts.mu.Unlock()
	for _, expire := range due {
		expire()
	}
}

// Started is the number of timers asked for so far.
func (ts *Timers) Started() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.started
}

// FailingStore is a run store whose chosen writes fail.
type FailingStore struct {
	store.RunStore
	// Interaction and Event, when set, decide which writes are refused.
	Interaction func(*store.Interaction) error
	Event       func(store.Event) error
}

// WriteInteraction implements store.RunStore.
func (s *FailingStore) WriteInteraction(ctx context.Context, i *store.Interaction) error {
	if s.Interaction != nil {
		if err := s.Interaction(i); err != nil {
			return err
		}
	}
	return s.RunStore.WriteInteraction(ctx, i)
}

// AppendEvent implements store.RunStore.
func (s *FailingStore) AppendEvent(ctx context.Context, runID string, evt store.Event) (*store.Event, error) {
	if s.Event != nil {
		if err := s.Event(evt); err != nil {
			return nil, err
		}
	}
	return s.RunStore.AppendEvent(ctx, runID, evt)
}

type refusingTransport struct{}

func (refusingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return nil, errors.New("answererstand: the stand has no network: " + req.URL.Host)
}

// NoNetwork keeps a test off the network and off the operator's credentials:
// the default HTTP transport refuses, the provider keys are unset and the home
// directory is an empty one. The test cannot run in parallel.
func NoNetwork(t testing.TB) {
	t.Helper()
	for _, name := range []string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL",
		"CLAUDE_CODE_OAUTH_TOKEN", "OPENAI_API_KEY", "OPENAI_BASE_URL",
		"OPENROUTER_API_KEY", "ZAI_API_KEY", "GEMINI_API_KEY",
	} {
		t.Setenv(name, "")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	transport := http.DefaultTransport
	http.DefaultTransport = refusingTransport{}
	t.Cleanup(func() { http.DefaultTransport = transport })
}
