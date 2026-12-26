package delegate

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/arketov/iterion/pkg/internal/proc"
	iterlog "github.com/arketov/iterion/pkg/log"
)

func locatesBinary(path string) func() string { return func() string { return path } }

func TestAskChannel_ClaudeCodeOnTheHostNeedsTheIterionBinary(t *testing.T) {
	missing, bin := ResolveAskChannel(AskChannelRoute{Backend: BackendClaudeCode, LocateBinary: locatesBinary("")})
	if missing != AskChannelNoIterionBinary || bin != "" {
		t.Fatalf("no binary: got (%q, %q), want (no_iterion_binary, \"\")", missing, bin)
	}
	missing, bin = ResolveAskChannel(AskChannelRoute{Backend: BackendClaudeCode, LocateBinary: locatesBinary("/opt/iterion")})
	if missing != AskChannelAvailable || bin != "/opt/iterion" {
		t.Fatalf("binary found: got (%q, %q), want the channel over /opt/iterion", missing, bin)
	}
	// No locator reads as no binary, never as an available channel.
	if missing, _ = ResolveAskChannel(AskChannelRoute{Backend: BackendClaudeCode}); missing != AskChannelNoIterionBinary {
		t.Fatalf("no locator: got %q", missing)
	}
}

func TestAskChannel_SandboxedClaudeCodeNeedsEndpointAndRunToken(t *testing.T) {
	cases := []struct {
		name, endpoint, token string
		want                  AskChannelCase
	}{
		{"no endpoint", "", "tok", AskChannelSandboxEndpointMissing},
		{"no run token", "http://h:1/ask", "", AskChannelSandboxEndpointMissing},
		{"neither", "", "", AskChannelSandboxEndpointMissing},
		{"both", "http://h:1/ask", "tok", AskChannelAvailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			missing, bin := ResolveAskChannel(AskChannelRoute{
				Backend:   BackendClaudeCode,
				Sandboxed: true,
				Endpoint:  tc.endpoint,
				RunToken:  tc.token,
				LocateBinary: func() string {
					t.Fatal("the host binary does not serve a sandboxed run")
					return ""
				},
			})
			if missing != tc.want || bin != "" {
				t.Fatalf("got (%q, %q), want (%q, \"\")", missing, bin, tc.want)
			}
		})
	}
}

func TestAskChannel_BackendsWithoutSynchronousAsk(t *testing.T) {
	for _, backend := range []string{"codex", "kimi", "grok", "opencode"} {
		for _, sandboxed := range []bool{false, true} {
			missing, _ := ResolveAskChannel(AskChannelRoute{
				Backend: backend, Sandboxed: sandboxed, Endpoint: "http://h:1/ask", RunToken: "tok",
				LocateBinary: locatesBinary("/opt/iterion"),
			})
			if missing != AskChannelBackendWithoutSyncAsk {
				t.Errorf("%s (sandboxed=%v): got %q, want backend_without_sync_ask", backend, sandboxed, missing)
			}
		}
	}
}

func TestAskChannel_BackendsWithTheChannelOrUnknownAreAvailable(t *testing.T) {
	for _, r := range []AskChannelRoute{
		{Backend: "claw"},
		{Backend: "claw", Sandboxed: true},
		{Backend: "pi"},
		{Backend: "pi", Sandboxed: true},
		{Backend: BackendClaudeCode, LocateBinary: locatesBinary("/opt/iterion")},
		{Backend: BackendClaudeCode, Sandboxed: true, Endpoint: "http://h:1/ask", RunToken: "tok"},
		{Backend: "a-backend-the-registry-does-not-know"},
	} {
		if missing, _ := ResolveAskChannel(r); missing != AskChannelAvailable {
			t.Errorf("%s (sandboxed=%v): got %q, want available", r.Backend, r.Sandboxed, missing)
		}
	}
}

// The answer depends on the route alone: prompts, model and history of the
// task are not inputs.
func TestAskChannel_TaskDefinitionIgnoresPromptsAndModel(t *testing.T) {
	bare, _ := ResolveTaskAskChannel("codex", Task{})
	rich, _ := ResolveTaskAskChannel("codex", Task{
		SystemPrompt: "call ask_user", UserPrompt: "ask_user", Model: "other-model",
		SessionID: "s-1", InteractionEnabled: true,
	})
	if bare != rich || bare != AskChannelBackendWithoutSyncAsk {
		t.Fatalf("got %q and %q for the same route", bare, rich)
	}
	sandboxed, _ := ResolveTaskAskChannel(BackendClaudeCode, Task{Sandbox: stubSandboxRun{}})
	if sandboxed != AskChannelSandboxEndpointMissing {
		t.Fatalf("a task with a sandbox reads as sandboxed: got %q", sandboxed)
	}
}

// claude_code registers its native ask_user server on the same definition the
// executor refuses on.
func TestWireAskUserHook_HostRegistrationFollowsTheSharedDefinition(t *testing.T) {
	defer proc.SetInstallPathCandidates(func() []string { return nil })()
	wire := func(t *testing.T) (int, []string) {
		t.Helper()
		b := &ClaudeCodeBackend{Logger: iterlog.New(iterlog.LevelError, &bytes.Buffer{})}
		var extras []string
		var pending atomic.Value
		opts := b.wireAskUserHook(Task{InteractionEnabled: true}, nil, &extras, &pending, func() {})
		return len(opts), extras
	}

	t.Run("no binary", func(t *testing.T) {
		t.Setenv("ITERION_BIN", "")
		missing, _ := ResolveTaskAskChannel(BackendClaudeCode, Task{})
		opts, extras := wire(t)
		if missing != AskChannelNoIterionBinary || opts != 0 || len(extras) != 0 {
			t.Fatalf("missing=%q opts=%d extras=%v, want no registration", missing, opts, extras)
		}
	})

	t.Run("binary found", func(t *testing.T) {
		name := "iterion"
		if runtime.GOOS == "windows" {
			name = "iterion.exe"
		}
		bin := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("ITERION_BIN", bin)
		missing, served := ResolveTaskAskChannel(BackendClaudeCode, Task{})
		opts, extras := wire(t)
		if missing != AskChannelAvailable || served != bin {
			t.Fatalf("missing=%q served=%q, want the channel over %q", missing, served, bin)
		}
		if opts != 2 || len(extras) != 0 {
			t.Fatalf("opts=%d extras=%v, want the MCP server and its hook", opts, extras)
		}
	})
}

func TestAskChannelUnavailableLine_LeavesOutEmptyParts(t *testing.T) {
	cases := []struct {
		backend string
		c       AskChannelCase
		want    string
	}{
		{"codex", AskChannelBackendWithoutSyncAsk, "Ask channel unavailable: b1/worker: backend codex, case backend_without_sync_ask"},
		{"", AskChannelNoIterionBinary, "Ask channel unavailable: b1/worker: case no_iterion_binary"},
		{"codex", "", "Ask channel unavailable: b1/worker: backend codex"},
		{"", "", "Ask channel unavailable: b1/worker"},
	}
	for _, tc := range cases {
		if got := AskChannelUnavailableLine("b1/worker", tc.backend, tc.c); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestRefuseAskChannel_NamesNodeBackendPromptCauseAndRemedy(t *testing.T) {
	cases := []struct {
		c             AskChannelCase
		cause, remedy string
	}{
		{AskChannelNoIterionBinary, "the iterion binary that serves the native ask_user MCP server cannot be located on this host", "ITERION_BIN"},
		{AskChannelSandboxEndpointMissing, "this sandboxed run has no ask-user endpoint or run token for the node", "run the node outside the sandbox; route it to claw"},
		{AskChannelBackendWithoutSyncAsk, "this backend has no synchronous ask_user channel — the interaction protocol reaches it as prompt text only", "route the node to claw, claude_code or pi"},
	}
	for _, tc := range cases {
		err := RefuseAskChannel("worker", "some_backend", tc.c, "system prompt")
		var refusal *ErrCapabilityUnsupported
		if !errors.As(err, &refusal) {
			t.Fatalf("%s: %T is not a capability refusal", tc.c, err)
		}
		msg := err.Error()
		for _, want := range []string{
			`node "worker": backend "some_backend" cannot serve ask_user (the system prompt names it, but ` + tc.cause + `)`,
			tc.remedy,
			"remove the ask_user instruction from the prompt; or set on_ask_channel_missing: warn to run the node without the tool",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: %q does not contain %q", tc.c, msg, want)
			}
		}
	}
}
