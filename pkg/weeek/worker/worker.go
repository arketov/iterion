// Package worker is the scheduler of the WEEEK board sync: a tick every ten
// seconds (spread by ±20 %), the scan of the due bindings, the claim of one
// binding right before its pass, the pass itself (through the narrow
// interface Runner, which pkg/weeek/reconcile implements) and the release of
// the lease, always, on a context of its own. Architecture spec, "Планировщик"
// and "Избрание владельца прохода". The length of the lease is given by the
// assembly (Config.Lease).
//
// The worker remembers nothing between ticks but the way it logs a failing
// scan (a warning once and again every ten minutes, one line when the store
// answers again). It never creates a WEEEK client: the client is the
// business of a pass, so a server that has no enabled binding, and a tick with
// nothing due, make no call to WEEEK (ФТ-1).
//
// One worker serves one process: the processes of a replica set elect among
// themselves by claiming the record of each binding (a compare-and-set of the
// watermark plus a lease in the record), so a binding is passed by one replica
// at a time and at most once per interval (НФТ-3). The package depends on the
// binding store and on the log only.
package worker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	mathrand "math/rand/v2"
	"runtime/debug"
	"sync"
	"time"

	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/weeek/binding"
)

const (
	// TickPeriod is the period of the tick. A constant of the server: not a
	// setting of the operator and not a field of a binding.
	TickPeriod = 10 * time.Second

	// TickSpread is the spread of every wait: ±20 % of TickPeriod (from 8 to
	// 12 seconds), so replicas started by one rollout do not walk to the store
	// in step.
	TickSpread = 0.2

	// ReleaseTimeout bounds the release of the lease, which runs on a context
	// of its own: the stop of the server must not leave the binding held for
	// the whole lease.
	ReleaseTimeout = 10 * time.Second

	// ScanWarnEvery is how often a scan that keeps failing for the same reason
	// is warned about again.
	ScanWarnEvery = 10 * time.Minute
)

// Store is what the worker needs of the binding store: the scan, the claim
// and the release.
type Store interface {
	Due(ctx context.Context, now time.Time) ([]binding.Binding, error)
	Claim(ctx context.Context, key string, seen, at time.Time, owner string, lease time.Duration) (binding.Binding, bool, error)
	Release(ctx context.Context, key, owner string) error
}

// Runner is "run a pass" over a binding the worker has claimed. The record it
// receives is the one Store.Claim returned: it carries the owner of the lease,
// the claim as the watermark and the address the pass holds until its end.
// Run reports how the pass ended through the log and the record; it returns
// when the pass is over. It must not release the lease: the worker does.
type Runner interface {
	Run(ctx context.Context, claimed binding.Binding)
}

// Config is what a Worker is made of.
type Config struct {
	// Store is the binding store.
	Store Store
	// Runner runs the pass of a claimed binding.
	Runner Runner
	// ReplicaID names this process as an owner of leases: the host with a
	// random suffix, the way the other elected nets of the server name it.
	ReplicaID string
	// Log is the logger of the server; nil is silent.
	Log *log.Logger
	// Now is the clock of the replica: the scan, the claim and the watermark
	// use it. time.Now by default.
	Now func() time.Time
	// Sleep waits for d or for the end of ctx (it returns ctx.Err() then).
	// A timer by default; tests move a clock instead.
	Sleep func(ctx context.Context, d time.Duration) error
	// Spread returns a number in [0, 1) that places a wait inside its ±20 %
	// spread. math/rand by default.
	Spread func() float64
	// Lease is the length of the lease of a claim, asked at every claim; the
	// pass works out its deadline from the lease it was claimed with. nil or a
	// length of zero is binding.LeaseTTL.
	Lease func() time.Duration
}

// Worker is the scheduler of one process.
type Worker struct {
	store   Store
	runner  Runner
	replica string
	log     *log.Logger
	now     func() time.Time
	sleep   func(ctx context.Context, d time.Duration) error
	spread  func() float64
	lease   func() time.Duration

	// scan is the memory of the log about a failing scan, the only state the
	// worker keeps between ticks.
	mu   sync.Mutex
	scan scanState
}

type scanState struct {
	failing  bool
	reason   string
	warnedAt time.Time
}

// New returns a Worker. The store, the runner and the replica identifier are
// required.
func New(c Config) (*Worker, error) {
	switch {
	case c.Store == nil:
		return nil, errors.New("weeek worker: the binding store is required")
	case c.Runner == nil:
		return nil, errors.New("weeek worker: the pass runner is required")
	case c.ReplicaID == "":
		return nil, errors.New("weeek worker: the replica identifier is required")
	}
	w := &Worker{
		store: c.Store, runner: c.Runner, replica: c.ReplicaID, log: c.Log,
		now: c.Now, sleep: c.Sleep, spread: c.Spread, lease: c.Lease,
	}
	if w.log == nil {
		w.log = log.Nop()
	}
	if w.now == nil {
		w.now = time.Now
	}
	if w.sleep == nil {
		w.sleep = sleepTimer
	}
	if w.spread == nil {
		w.spread = mathrand.Float64
	}
	return w, nil
}

func sleepTimer(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Wait is the length of the wait before a tick whose spread is u in [0, 1):
// TickPeriod moved by up to ±TickSpread of itself.
func Wait(u float64) time.Duration {
	if u < 0 {
		u = 0
	}
	if u >= 1 {
		u = 0.999999999
	}
	return time.Duration(float64(TickPeriod) * (1 + TickSpread*(2*u-1)))
}

// Run ticks until ctx ends. It blocks; the caller starts it in a goroutine
// the server's own mechanism stops. The first tick comes after the first wait:
// start is not a special case. Neither a failing scan nor a failing pass ends
// the loop.
func (w *Worker) Run(ctx context.Context) {
	for {
		if err := w.sleep(ctx, Wait(w.spread())); err != nil || ctx.Err() != nil {
			return
		}
		w.Tick(ctx)
	}
}

// Tick runs one sweep and returns how many passes this process started
// (claims it won). The due bindings come in the order the store gives them:
// by the instant from which each is overdue, then by key. Each one is claimed
// right before its pass, not in a batch at the start of the tick: a binding
// waiting for its turn stays free for the other replicas.
func (w *Worker) Tick(ctx context.Context) int {
	due, err := w.store.Due(ctx, w.now())
	if err != nil {
		if ctx.Err() == nil {
			w.scanFailed(err)
		}
		return 0
	}
	w.scanRecovered()
	started := 0
	for _, b := range due {
		if ctx.Err() != nil {
			break
		}
		if w.claimAndRun(ctx, b) {
			started++
		}
	}
	return started
}

// claimAndRun is steps П0 and П10 around one pass.
func (w *Worker) claimAndRun(ctx context.Context, b binding.Binding) bool {
	owner := w.replica + "/" + randomPart()
	lease := binding.LeaseTTL
	if w.lease != nil {
		lease = w.lease()
	}
	claimed, won, err := w.store.Claim(ctx, b.TeamID, b.LastSyncedAt, w.now(), owner, lease)
	switch {
	case errors.Is(err, binding.ErrNotFound):
		return false // deleted between the scan and the claim
	case err != nil:
		if ctx.Err() == nil {
			w.log.Warn("weeek sync: team=%s the claim failed, the binding is skipped in this tick: %v", b.TeamID, err)
		}
		return false
	case !won:
		return false // another replica owns this pass
	}
	w.pass(ctx, claimed, owner)
	return true
}

// pass runs the pass and releases the lease however it ends: a normal end, a
// cancellation, a panic.
func (w *Worker) pass(ctx context.Context, claimed binding.Binding, owner string) {
	defer w.release(ctx, claimed, owner)
	defer func() {
		// The pass catches its own panics; this is the last resort that keeps
		// the worker, and the next binding, alive whatever the runner does.
		if v := recover(); v != nil {
			w.log.Error("weeek sync: team=%s project=%d outcome=error class=internal_error panic in the pass: %v\n%s",
				claimed.TeamID, claimed.ProjectID, v, debug.Stack())
		}
	}()
	w.runner.Run(ctx, claimed)
}

// release drops the lease on a context of its own, with the limit of
// ReleaseTimeout: the context of the server may be over already.
func (w *Worker) release(ctx context.Context, claimed binding.Binding, owner string) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ReleaseTimeout)
	defer cancel()
	switch err := w.store.Release(rctx, claimed.TeamID, owner); {
	case err == nil:
	case errors.Is(err, binding.ErrNotFound):
		// deleted by the operator: nothing to release
	case errors.Is(err, binding.ErrLeaseLost):
		w.log.Warn("weeek sync: team=%s project=%d the pass did not fit in the lease and another replica took the binding; the writes of both passes are idempotent",
			claimed.TeamID, claimed.ProjectID)
	default:
		// Not fatal: the lease expires on its own.
		w.log.Warn("weeek sync: team=%s project=%d the lease is not released, it expires on its own: %v",
			claimed.TeamID, claimed.ProjectID, err)
	}
}

// scanFailed warns of a failing scan at the first reason and again at most
// every ScanWarnEvery while the same reason lasts.
func (w *Worker) scanFailed(err error) {
	now := w.now()
	reason := err.Error()
	w.mu.Lock()
	again := w.scan.failing && w.scan.reason == reason && now.Sub(w.scan.warnedAt) < ScanWarnEvery
	if !again {
		w.scan = scanState{failing: true, reason: reason, warnedAt: now}
	}
	w.mu.Unlock()
	if !again {
		w.log.Warn("weeek sync: the binding store cannot be read, the tick is skipped: %v", err)
	}
}

// scanRecovered writes the one line that tells the store answers again.
func (w *Worker) scanRecovered() {
	w.mu.Lock()
	was := w.scan.failing
	w.scan = scanState{}
	w.mu.Unlock()
	if was {
		w.log.Info("weeek sync: the binding store answers again")
	}
}

// randomPart is the part of the owner of a lease that is new on every pass:
// a pass of this replica that overran its lease must not release the lease of
// its own next pass.
func randomPart() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on the supported systems; the fallback keeps
		// the owner unique enough for the compare-and-set of the lease.
		return fmt.Sprintf("%016x", mathrand.Uint64())
	}
	return hex.EncodeToString(b[:])
}
