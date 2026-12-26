package answererstand_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
)

// recorder stands for a test of the stand: it keeps the failures and the
// cleanups instead of acting on them.
type recorder struct {
	testing.TB
	failures []string
	cleanups []func()
}

func (r *recorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func (r *recorder) Cleanup(f func()) { r.cleanups = append(r.cleanups, f) }

func (r *recorder) finish() {
	for i := len(r.cleanups) - 1; i >= 0; i-- {
		r.cleanups[i]()
	}
}

// A provider call made past the fake, by claw's real client with its own
// transport, never leaves the machine and fails the test that made it.
func TestNoNetwork_ACallPastTheFakeProviderFailsTheTest(t *testing.T) {
	rec := &recorder{TB: t}
	answererstand.NoNetwork(rec)
	t.Cleanup(rec.finish)

	t.Setenv("ANTHROPIC_API_KEY", "fixture-key")
	client, err := model.NewRegistry().Resolve("anthropic/claude-haiku-4-5")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.StreamResponse(context.Background(), api.CreateMessageRequest{
		Model: "claude-haiku-4-5", MaxTokens: 16,
		Messages: []api.Message{answererstand.Said("user", "hello")},
	}); err == nil {
		t.Fatal("the call past the fake succeeded")
	}

	rec.finish()
	rec.cleanups = nil
	if len(rec.failures) != 1 || !strings.Contains(rec.failures[0], "a provider was called past the fake") ||
		!strings.Contains(rec.failures[0], "/v1/messages") {
		t.Errorf("failures = %q, want the call past the fake", rec.failures)
	}
}

// The stand refuses the default transport, holds no credential and offers no
// claude but its own.
func TestNoNetwork_HidesTheTransportTheCredentialsAndTheCLI(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "an-operator-key")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "an-operator-token")
	before, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	answererstand.NoNetwork(t)

	if resp, err := http.Get("http://provider.invalid/v1/models"); err == nil {
		resp.Body.Close()
		t.Error("the default transport let a request out")
	} else if !strings.Contains(err.Error(), "the stand has no network") {
		t.Errorf("err = %v", err)
	}
	for _, name := range []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"} {
		if os.Getenv(name) != "" {
			t.Errorf("%s is still set", name)
		}
	}
	if home, err := os.UserHomeDir(); err != nil || home == before {
		t.Errorf("home = %q (%v), want an empty one of the test's own", home, err)
	}
	found, err := exec.LookPath("claude")
	if err != nil {
		t.Fatalf("no claude stand-in on PATH: %v", err)
	}
	if first := filepath.SplitList(os.Getenv("PATH"))[0]; filepath.Dir(found) != filepath.Clean(first) {
		t.Errorf("claude resolves to %s, outside the stand's directory %s", found, first)
	}

	// A second call keeps what the test set after the first.
	t.Setenv("ANTHROPIC_API_KEY", "set-by-the-test")
	answererstand.NoNetwork(t)
	if got := os.Getenv("ANTHROPIC_API_KEY"); got != "set-by-the-test" {
		t.Errorf("the second call rewrote the key: %q", got)
	}
}
