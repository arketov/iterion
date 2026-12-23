//go:build !windows

package delegate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	iterlog "github.com/arketov/iterion/pkg/log"
)

// A session that ends with no answer right after a rejected five_hour
// rate_limit_event is cut by the usage window: the node fails resumable
// (usage_window) and no formatting pass writes a result over the stump. A
// window that reports allowed again before the result is not a cut.
func TestClaudeCodeCutByUsageWindowSkipsTheFormattingPass(t *testing.T) {
	resets := time.Now().Add(3 * time.Hour).Unix()
	limitLine := func(status string) string {
		return fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"status":%q,"rateLimitType":"five_hour","resetsAt":%d},"uuid":"u1","session_id":"s1"}`, status, resets)
	}
	toolUse := []string{
		lnInit("2.1.280"),
		lnAssistant("m1", "", cToolUse("tu1", "Bash", map[string]any{"command": "ruff check"})),
		lnToolResult("tu1", "ok", false, ""),
	}

	run := func(t *testing.T, tail ...string) (Result, error) {
		t.Helper()
		dir := t.TempDir()
		fake := filepath.Join(dir, "fake-claude")
		if err := os.WriteFile(fake, []byte(fakeClaudeScripted), 0o755); err != nil {
			t.Fatal(err)
		}
		scriptPath := filepath.Join(dir, "script")
		script := append(append([]string{}, toolUse...), tail...)
		if err := os.WriteFile(scriptPath, []byte(strings.Join(script, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("FAKE_CLAUDE_SCRIPT", scriptPath)
		b := &ClaudeCodeBackend{Logger: iterlog.Nop()}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return b.Execute(ctx, Task{NodeID: "implement", Command: fake, WorkDir: dir, UserPrompt: "work", OutputSchema: []byte(`{"type":"object"}`)})
	}

	t.Run("rejected then an empty result fails as a usage window", func(t *testing.T) {
		res, err := run(t, limitLine("rejected"), lnResult(resultSpec{text: "", turns: 1}))
		var rl *ErrRateLimited
		if !errors.As(err, &rl) || rl.Kind != RateLimitKindUsageWindow {
			t.Fatalf("err = %v, want ErrRateLimited{Kind: usage_window}", err)
		}
		if want := time.Unix(resets, 0).UTC(); !rl.ResetAt.Equal(want) {
			t.Errorf("ResetAt = %v, want %v", rl.ResetAt, want)
		}
		if res.FormattingPassUsed {
			t.Error("a formatting pass ran over a session the usage window cut off")
		}
	})

	t.Run("rejected then allowed with an answer is not a cut", func(t *testing.T) {
		_, err := run(t, limitLine("rejected"), limitLine("allowed"),
			lnResult(resultSpec{text: `{"answer":"x"}`, turns: 1, structured: map[string]any{"answer": "x"}}))
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
	})
}
