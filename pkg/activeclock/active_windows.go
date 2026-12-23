//go:build windows

package activeclock

import (
	"syscall"
	"time"
	"unsafe"
)

var procQueryUnbiasedInterruptTime = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryUnbiasedInterruptTime")

// activeSinceBoot is the unbiased interrupt time: the time since boot that
// excludes sleep and hibernation (100 ns units). Falls back to the monotonic
// clock if the call is unavailable.
func activeSinceBoot() time.Duration {
	var t uint64
	if r, _, _ := procQueryUnbiasedInterruptTime.Call(uintptr(unsafe.Pointer(&t))); r == 0 {
		return time.Since(fallbackBase)
	}
	return time.Duration(t) * 100
}

var fallbackBase = time.Now()
