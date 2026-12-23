package reconcile

import (
	"strconv"
	"strings"
	"time"
)

const (
	// EnvRetryMaxPause is the one override of the ceiling K of the retry
	// pause, in whole seconds from 1 to 315360000. Not set or empty: 1800. It
	// is read at the start of every pass; a wrong value does not fall back to
	// the default: the pass ends with a client_misconfigured error that names
	// the variable, without a request to WEEEK.
	EnvRetryMaxPause = "ITERION_WEEEK_RETRY_MAX_PAUSE_SECONDS"

	// DefaultRetryMaxPause is the ceiling K of the retry pause when the
	// variable is not set.
	DefaultRetryMaxPause = 30 * time.Minute

	maxRetryMaxPauseSeconds = 315360000
)

// parseRetryMaxPause reads the value of EnvRetryMaxPause. ok is false for a
// value that is set and wrong.
func parseRetryMaxPause(v string) (d time.Duration, ok bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return DefaultRetryMaxPause, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 || n > maxRetryMaxPauseSeconds {
		return 0, false
	}
	return time.Duration(n) * time.Second, true
}

// retryNotBefore is the retry pause of a pass that ended with an error after
// a request went to WEEEK (architecture spec, "Повтор после ошибки и
// пауза"): the instant before which the binding is not taken again, or the
// zero time when the ordinary term applies.
//
//	n     the streak after this pass (at least 1)
//	i     the interval of the binding
//	m     the claim of the pass
//	ceil  the ceiling K, raised to the interval when lower
//	hint  the instant WEEEK asked to wait until, zero when none was named
//
// The ordinary term is m+i. The growth term is m+min(i·2^(n−1), K). The pause
// is the later of the growth term and the hint when that is later than the
// ordinary term; otherwise there is none. The hint is not bounded by the
// ceiling.
func retryNotBefore(m time.Time, i time.Duration, n int, ceil time.Duration, hint time.Time) time.Time {
	if ceil < i {
		ceil = i
	}
	d := i
	for k := 1; k < n && d < ceil; k++ {
		d *= 2
	}
	if d > ceil {
		d = ceil
	}
	until := m.Add(d)
	if hint.After(until) {
		until = hint
	}
	if until.After(m.Add(i)) {
		return until
	}
	return time.Time{}
}
