package reconcile

import (
	"strconv"
	"strings"
	"time"

	"github.com/arketov/iterion/pkg/weeek/binding"
)

// The lease of a pass and its deadline (architecture spec, "Срок прохода и
// аренда"): the worker claims a binding for the length the environment names,
// and the deadline of the pass is the claim plus that length minus a reserve
// for the result and the release. The pass takes the length from the record it
// was claimed with, so the lease and the deadline of one pass agree.

const (
	// EnvPassLease is the length of the lease of a pass in seconds, from 120 to
	// 86400; not set or empty is binding.LeaseTTL (300). One value per process:
	// it is not a field of a binding.
	EnvPassLease = "ITERION_WEEEK_PASS_LEASE_SECONDS"

	minPassLeaseSeconds = 120
	maxPassLeaseSeconds = 86400

	// leaseReserve is the part of the lease kept for the result and the release.
	leaseReserve = time.Minute
)

// ParsePassLease reads the value of EnvPassLease. ok is false for a value that
// is set and wrong; d is then binding.LeaseTTL: the claim goes with it, and the
// pass ends with the error client_misconfigured before any request.
func ParsePassLease(v string) (d time.Duration, ok bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return binding.LeaseTTL, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < minPassLeaseSeconds || n > maxPassLeaseSeconds {
		return binding.LeaseTTL, false
	}
	return time.Duration(n) * time.Second, true
}

// budgetOf is the budget of a pass claimed with this record: the length of its
// lease (binding.LeaseTTL when the record names none) minus the reserve.
func budgetOf(claimed binding.Binding) time.Duration {
	lease := claimed.SyncLeaseUntil.Sub(claimed.LastSyncedAt)
	if claimed.SyncLeaseUntil.IsZero() || lease <= 0 {
		lease = binding.LeaseTTL
	}
	return lease - leaseReserve
}
