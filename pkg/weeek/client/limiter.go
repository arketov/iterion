package client

import (
	"context"
	"sync"
)

// limiter bounds the requests in flight: at most limit reads at a time, and a
// write alone. It is a FIFO queue, so a write is not starved by a stream of
// reads. With limit 1 every request is alone, as in v1.
type limiter struct {
	mu     sync.Mutex
	limit  int
	active int
	excl   bool
	queue  []*waiter
}

type waiter struct {
	excl    bool
	ch      chan struct{}
	granted bool
}

func newLimiter(limit int) *limiter {
	if limit < 1 {
		limit = 1
	}
	return &limiter{limit: limit}
}

func (l *limiter) can(excl bool) bool {
	if l.excl {
		return false
	}
	if excl {
		return l.active == 0
	}
	return l.active < l.limit
}

func (l *limiter) take(excl bool) {
	l.active++
	l.excl = excl
}

// acquire waits for a place; it returns the error of ctx when the context
// ends first.
func (l *limiter) acquire(ctx context.Context, excl bool) error {
	l.mu.Lock()
	if len(l.queue) == 0 && l.can(excl) {
		l.take(excl)
		l.mu.Unlock()
		return nil
	}
	w := &waiter{excl: excl, ch: make(chan struct{})}
	l.queue = append(l.queue, w)
	l.mu.Unlock()
	select {
	case <-w.ch:
		return nil
	case <-ctx.Done():
		l.mu.Lock()
		if w.granted {
			l.releaseLocked()
		} else {
			for i, q := range l.queue {
				if q == w {
					l.queue = append(l.queue[:i], l.queue[i+1:]...)
					break
				}
			}
			l.grantLocked()
		}
		l.mu.Unlock()
		return ctx.Err()
	}
}

func (l *limiter) release() {
	l.mu.Lock()
	l.releaseLocked()
	l.mu.Unlock()
}

func (l *limiter) releaseLocked() {
	l.active--
	l.excl = false
	l.grantLocked()
}

func (l *limiter) grantLocked() {
	for len(l.queue) > 0 && l.can(l.queue[0].excl) {
		w := l.queue[0]
		l.queue = l.queue[1:]
		l.take(w.excl)
		w.granted = true
		close(w.ch)
	}
}
