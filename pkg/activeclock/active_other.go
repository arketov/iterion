//go:build !windows

package activeclock

import "time"

// activeSinceBoot is Go's monotonic clock, which already stops while the
// machine sleeps on Linux (CLOCK_MONOTONIC) and macOS.
func activeSinceBoot() time.Duration { return time.Since(fallbackBase) }

var fallbackBase = time.Now()
