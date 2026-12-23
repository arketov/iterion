package binding

import (
	"context"
	"time"
)

// Store is the binding store: one interface, two implementations (the local
// store — memory with an optional file — and Mongo) that pass one contract
// suite. The operations are named by role (data-model.md, "Операции
// хранилища"); every one is atomic and changes only the fields it owns.
//
// Besides the typed failures below an operation can end with an error of the
// storage itself (Mongo unavailable, the disk); it leaves no partial write.
//
// Records returned are copies. A pass operation (Suspend, RecordResult,
// Release) takes the owner of the lease and — for the first two — the address
// the pass holds; the check of the owner and of the address is one atomic
// condition with the write.
type Store interface {
	// Create writes a new binding disabled, with the defaults applied. A key
	// that already has a record is ErrExists and nothing changes; two
	// concurrent creates of one key give one record and one ErrExists. A
	// violation of the first layer is a *ValidationError.
	Create(ctx context.Context, key string, s Settings) (Binding, error)

	// UpdateSettings replaces the settings whole, stamping or erasing the
	// moments of the comment directions in the same atomic write. It does not
	// change `enabled`, the suspension or the lease; the rest follows
	// applySettings. ErrNotFound when there is no
	// binding; a *ValidationError on a violation. Two concurrent edits: the
	// last one wins, and neither loses a result write.
	UpdateSettings(ctx context.Context, key string, s Settings) (Binding, error)

	// Enable turns the binding on and, if it was disabled or suspended,
	// resumes it (the failure state erased, the watermark "never"). Enabling
	// an enabled binding changes nothing. ErrNotFound when there is none.
	Enable(ctx context.Context, key string) (Binding, error)

	// Disable turns the binding off, erasing the suspension, the streak, the
	// pause and the unconfirmed writes; the result, the last error and the
	// degradation stay as history. Disabling a disabled binding changes
	// nothing. ErrNotFound when there is none.
	Disable(ctx context.Context, key string) (Binding, error)

	// ClearSuspension lifts a suspension only when its current reason equals
	// reason (the token replacement uses it); it does not turn a disabled
	// binding on. applied says whether anything changed. ErrNotFound when
	// there is none; a *ValidationError for an unknown reason.
	ClearSuspension(ctx context.Context, key string, reason SuspendedReason) (b Binding, applied bool, err error)

	// Get returns a copy of the record, or ErrNotFound.
	Get(ctx context.Context, key string) (Binding, error)

	// List returns every record, by creation time and then by key.
	List(ctx context.Context) ([]Binding, error)

	// Due returns the enabled, not suspended bindings whose interval and retry
	// pause are over at now (a binding that never passed is due), ordered by
	// the instant from which they are overdue and then by key. A live lease
	// does not exclude a binding: the claim decides.
	Due(ctx context.Context, now time.Time) ([]Binding, error)

	// Claim is the election of a pass: a compare-and-set of the watermark the
	// caller read (`seen`, the zero time for "never"). On success the
	// watermark becomes `at` and the lease runs for `lease` (0 or less: the
	// default LeaseTTL); the returned record carries the address (the project)
	// the pass holds until its end. A lost claim is claimed == false, not an
	// error. ErrNotFound when there is no binding. A live lease refuses the
	// claim without moving the watermark. The owner must be non-empty.
	Claim(ctx context.Context, key string, seen, at time.Time, owner string, lease time.Duration) (b Binding, claimed bool, err error)

	// Suspend puts the suspension `reason` on the binding if it is enabled and
	// not suspended yet (the first reason stays); applied says whether it did.
	// ErrLeaseLost for a caller that does not own the lease, ErrAddressChanged
	// when the address of the pass is no longer the record's, ErrNotFound
	// when the binding is gone; a *ValidationError for a reason the record
	// does not take. Nothing is written on a refusal.
	Suspend(ctx context.Context, key string, pass PassRef, reason SuspendedReason, at time.Time) (applied bool, err error)

	// RecordResult writes the result of a pass. The same refusals as Suspend.
	// It does not move `updated_at` and does not touch the settings.
	RecordResult(ctx context.Context, key string, pass PassRef, r Result) error

	// Release drops the lease; conditional on the owner. A foreign or repeated
	// release is ErrLeaseLost and leaves the other owner's lease alone.
	Release(ctx context.Context, key, owner string) error

	// Delete removes the record with its lease and its health, without
	// looking at the lease; a pass still running meets ErrNotFound on its
	// next operation and ends without writing. ErrNotFound when there is
	// none. Cards and links are not touched.
	Delete(ctx context.Context, key string) error
}

// Option configures a store.
type Option func(*storeOptions)

type storeOptions struct {
	now      func() time.Time
	lockWait time.Duration
}

func buildOptions(opts []Option) storeOptions {
	o := storeOptions{now: time.Now}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// WithClock sets the clock the operator operations stamp `created_at` and
// `updated_at` with (the operations of a pass carry their own instants). The
// default is time.Now; tests set a fake clock.
func WithClock(now func() time.Time) Option {
	return func(o *storeOptions) {
		if now != nil {
			o.now = now
		}
	}
}

// WithLockWait sets how long a mutating operation of a file store waits for
// the cross-process lock before it fails with ErrFileBusy (default
// DefaultLockWait, one second). Tests shorten it.
func WithLockWait(d time.Duration) Option {
	return func(o *storeOptions) { o.lockWait = d }
}
