//go:build unix

package runview

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/gittest"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/store"
)

// The alert-registration seams that need a real process group (syscall.Kill,
// Setsid) and a POSIX shell; they cannot compile or run on Windows.

// TR6 (F3/M1c): the detached launch registers at its tailer seam, and the
// runner's exit releases through the termination pairing. A fake runner
// binary keeps the subprocess shape without a real iterion CLI.
func TestAlertRegistrationCoversTheDetachedSeam(t *testing.T) {
	dir := t.TempDir()
	botPath := filepath.Join(dir, "demo.bot")
	if err := os.WriteFile(botPath, []byte("workflow demo:\n  entry: done\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(dir, "fake-iterion")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ITERION_BIN", fake)
	t.Setenv("ITERION_RUNS_DETACHED", "1")
	svc, err := NewService(dir, WithLogger(iterlog.Nop()), WithWorkDir(gittest.SourceRepo(t)), WithAlerts(AlertSettings{}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		svc.Stop(ctx)
	})
	const runID = "detached-alert"
	res, err := svc.Launch(context.Background(), LaunchSpec{FilePath: botPath, RunID: runID})
	if err != nil {
		t.Fatal(err)
	}
	awaitObservation(t, svc, runID, true, 5*time.Second)
	// The runner's exit releases through the termination pairing — asserted
	// BEFORE any service stop, whose ReleaseAll would mask the pairing.
	pidRaw, err := os.ReadFile(filepath.Join(dir, "runs", runID, ".pid"))
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	if _, err := fmt.Sscanf(string(pidRaw), "%d", &pid); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	awaitObservation(t, svc, runID, false, 15*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	svc.Stop(ctx)
	_ = res
}

// TR6 (F3/M1d): the reattach seam registers at boot, and the runner's exit
// releases through the termination pairing.
func TestAlertRegistrationCoversTheReattachSeam(t *testing.T) {
	dir := t.TempDir()
	seed, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	const runID = "reattach-alert"
	if _, err := seed.CreateRun(context.Background(), runID, "wf", nil); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	reaped := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(reaped)
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		<-reaped
	})
	if err := seed.WritePIDFile(runID, pid); err != nil {
		t.Fatal(err)
	}
	// Constructing the service reconciles the orphan and reattaches: the
	// seam registers the run's alert origin.
	svc, err := NewService(dir, WithLogger(iterlog.Nop()), WithAlerts(AlertSettings{}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		svc.Stop(ctx)
	})
	awaitObservation(t, svc, runID, true, 5*time.Second)
	// The runner exits: the watcher releases through the pairing.
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	awaitObservation(t, svc, runID, false, 15*time.Second)
}
