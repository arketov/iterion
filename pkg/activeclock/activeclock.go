// Package activeclock measures the time the host was awake.
//
// A run's duration budget, the deadline that cuts a node at that budget and
// the reapers that cancel a silent run all mean "time spent working". On
// Linux and macOS Go's monotonic clock already stops while the machine
// sleeps, so time.Now differences are that. On Windows it does not: the
// monotonic clock and every Go timer keep running through sleep and
// hibernation, so a laptop that slept overnight woke to runs that had
// "worked" 17 hours — failed on max_duration, cut at the node deadline the
// instant it woke, reaped by the stall reaper as silent. Sleep is normal; it
// must not break a run.
//
// This package is the one place that knows the difference:
//
//   - Now is a clock that does not advance while the host sleeps. Only
//     differences between two Now values mean anything; never compare a Now
//     value with time.Now.
//   - WithTimeout bounds a context by awake time: a timer that fires on wake
//     re-arms for the awake time still owed.
//   - LastWake is the wall time this process first observed the end of a
//     sleep, for code that measures silence on wall timestamps (persisted
//     event times): silence that spans a sleep counts from the wake.
package activeclock

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// minSuspend is the smallest gap between awake time and wall time taken as a
// sleep, not as clock jitter between the two counters.
const minSuspend = 30 * time.Second

var (
	baseWall   = time.Now()
	baseActive = activeSinceBoot()

	mu           sync.Mutex
	seenSuspend  time.Duration
	lastWakeWall time.Time
)

// simulatedSleep is subtracted from the awake time: tests use it (through
// SimulateSleepForTest) to make the host look as if it had slept.
var simulatedSleep atomic.Int64

// SimulateSleepForTest makes the clock behave as if the host had slept for d
// just now: the awake time stops short of the wall time by d more. Tests only.
func SimulateSleepForTest(d time.Duration) { simulatedSleep.Add(int64(d)) }

// ResetSimulationForTest undoes SimulateSleepForTest and forgets the wake it
// produced, so one test's sleep does not leak into the next. Tests only.
func ResetSimulationForTest() {
	simulatedSleep.Store(0)
	s := Suspended()
	mu.Lock()
	defer mu.Unlock()
	seenSuspend = s
	lastWakeWall = time.Time{}
}

// active is the awake time since this process started.
func active() time.Duration {
	return activeSinceBoot() - baseActive - time.Duration(simulatedSleep.Load())
}

// Now returns a time that does not advance while the host sleeps. It carries
// a monotonic reading, so Sub between two Now values is the awake time
// between them.
func Now() time.Time { return baseWall.Add(active()) }

// Since is the awake time elapsed since t, a value Now returned.
func Since(t time.Time) time.Duration { return Now().Sub(t) }

// Suspended is the total time the host slept since this process started
// (always 0 where the monotonic clock already excludes sleep).
func Suspended() time.Duration {
	s := time.Since(baseWall) - active()
	if s < 0 {
		return 0
	}
	return s
}

// LastWake returns the wall time at which this process first observed that
// the host had slept again, or the zero time when no sleep was seen. The
// observation is made by the call itself (and by Observe), so a caller that
// polls — a reaper on its tick — sees the wake on its first tick after it.
func LastWake() time.Time {
	Observe()
	mu.Lock()
	defer mu.Unlock()
	return lastWakeWall
}

// Observe records a sleep that ended since the previous observation.
func Observe() {
	s := Suspended()
	mu.Lock()
	defer mu.Unlock()
	if s-seenSuspend >= minSuspend {
		lastWakeWall = time.Now()
	}
	if s > seenSuspend {
		seenSuspend = s
	}
}

// SilenceSince returns how long a wall-clock timestamp has been silent,
// counting a silence that spans a sleep from the wake instead of from last.
func SilenceSince(last, now time.Time) time.Duration {
	if w := LastWake(); w.After(last) {
		last = w
	}
	return now.Sub(last)
}

// WithTimeout returns a copy of parent that is cancelled once d of AWAKE time
// has passed, with Err() == context.DeadlineExceeded and the same cause. Its
// Deadline() reports the wall deadline as of the call (what it would be
// without a sleep). Cancelling the returned func releases the timer.
func WithTimeout(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	inner, cancel := context.WithCancelCause(parent)
	c := &awakeCtx{Context: inner, deadline: time.Now().Add(d), expiresAt: Now().Add(d)}
	go c.watch(cancel)
	return c, func() { cancel(context.Canceled) }
}

type awakeCtx struct {
	context.Context // the inner cancel context: Done, Value and Cause come from it
	deadline        time.Time
	expiresAt       time.Time // on the Now clock

	mu      sync.Mutex
	expired bool
}

func (c *awakeCtx) Deadline() (time.Time, bool) {
	if pd, ok := c.Context.Deadline(); ok && pd.Before(c.deadline) {
		return pd, true
	}
	return c.deadline, true
}

func (c *awakeCtx) Err() error {
	c.mu.Lock()
	expired := c.expired
	c.mu.Unlock()
	if expired {
		return context.DeadlineExceeded
	}
	return c.Context.Err()
}

func (c *awakeCtx) watch(cancel context.CancelCauseFunc) {
	for {
		rem := c.expiresAt.Sub(Now())
		if rem <= 0 {
			if c.Context.Err() == nil {
				c.mu.Lock()
				c.expired = true
				c.mu.Unlock()
				cancel(context.DeadlineExceeded)
			}
			return
		}
		t := time.NewTimer(rem)
		select {
		case <-c.Context.Done():
			t.Stop()
			return
		case <-t.C:
			// On Windows a timer also counts sleep: re-check the awake time.
		}
	}
}
