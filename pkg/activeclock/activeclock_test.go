package activeclock

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSleepIsNotAwakeTime(t *testing.T) {
	t0 := Now()
	before := Suspended()
	SimulateSleepForTest(time.Hour)
	if got := Since(t0); got > time.Second {
		t.Fatalf("awake time across a one-hour sleep = %s, want under a second", got)
	}
	if got := Suspended() - before; got < time.Hour {
		t.Fatalf("Suspended grew by %s across a one-hour sleep, want at least 1h", got)
	}
}

func TestSilenceSpanningASleepCountsFromTheWake(t *testing.T) {
	last := time.Now().Add(-5 * time.Hour) // silent since long before the sleep
	SimulateSleepForTest(4 * time.Hour)
	w := LastWake()
	if w.IsZero() || time.Since(w) > time.Second {
		t.Fatalf("LastWake = %v, want the observation just made", w)
	}
	if got := SilenceSince(last, time.Now()); got > time.Second {
		t.Fatalf("silence that spans a sleep = %s, want counted from the wake (under a second)", got)
	}
	// A timestamp after the wake is measured as is.
	after := time.Now()
	time.Sleep(20 * time.Millisecond)
	if got := SilenceSince(after, time.Now()); got < 20*time.Millisecond {
		t.Fatalf("silence after the wake = %s, want at least 20ms", got)
	}
}

func TestWithTimeoutReArmsAfterASleep(t *testing.T) {
	start := time.Now()
	ctx, cancel := WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	time.Sleep(50 * time.Millisecond)
	// 200ms of the next wall time is "sleep": the wall timer fires at ~300ms
	// with only ~100ms awake, and must re-arm for the ~200ms still owed.
	SimulateSleepForTest(200 * time.Millisecond)
	select {
	case <-ctx.Done():
		t.Fatalf("expired after %s of wall time; awake time owed was not honoured", time.Since(start))
	case <-time.After(400 * time.Millisecond):
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("did not expire after the awake time passed")
	}
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("Err = %v, want DeadlineExceeded", ctx.Err())
	}
	if !errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
		t.Fatalf("Cause = %v, want DeadlineExceeded", context.Cause(ctx))
	}
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("Deadline reports no deadline")
	}
}

func TestWithTimeoutCancelAndParent(t *testing.T) {
	ctx, cancel := WithTimeout(context.Background(), time.Hour)
	cancel()
	<-ctx.Done()
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("Err after cancel = %v, want Canceled", ctx.Err())
	}

	parent, pcancel := context.WithCancel(context.Background())
	child, cancel2 := WithTimeout(parent, time.Hour)
	defer cancel2()
	pcancel()
	select {
	case <-child.Done():
	case <-time.After(time.Second):
		t.Fatal("parent cancel did not reach the child")
	}
	if !errors.Is(child.Err(), context.Canceled) {
		t.Fatalf("Err after parent cancel = %v, want Canceled", child.Err())
	}

	// A child of the awake context sees its expiry.
	ctx3, cancel3 := WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel3()
	grand, gcancel := context.WithCancel(ctx3)
	defer gcancel()
	select {
	case <-grand.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("expiry did not reach a derived context")
	}
	if !errors.Is(context.Cause(grand), context.DeadlineExceeded) {
		t.Fatalf("derived Cause = %v, want DeadlineExceeded", context.Cause(grand))
	}
}
