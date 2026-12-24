package delegate

import (
	"fmt"
	"strings"

	"github.com/arketov/iterion/pkg/backend/backendcaps"
	"github.com/arketov/iterion/pkg/internal/proc"
)

// AskChannelCase says why a route has no native ask_user channel. The set is
// closed; the empty value means the channel is there. The values are the
// `channel_case` of the ask_channel_unavailable event.
type AskChannelCase string

const (
	AskChannelAvailable AskChannelCase = ""
	// AskChannelNoIterionBinary: claude_code outside a sandbox, and no iterion
	// binary to serve the stdio `__mcp-ask-user` server.
	AskChannelNoIterionBinary AskChannelCase = "no_iterion_binary"
	// AskChannelSandboxEndpointMissing: claude_code in a sandbox without the
	// ask-user HTTP endpoint or the run token.
	AskChannelSandboxEndpointMissing AskChannelCase = "sandbox_endpoint_missing"
	// AskChannelBackendWithoutSyncAsk: a backend whose `interaction-sync`
	// verdict is inert.
	AskChannelBackendWithoutSyncAsk AskChannelCase = "backend_without_sync_ask"
)

// AskChannelRoute is everything the channel's availability depends on.
type AskChannelRoute struct {
	Backend   string
	Sandboxed bool
	// Endpoint and RunToken are the ask-user HTTP transport of a sandboxed run.
	Endpoint string
	RunToken string
	// LocateBinary finds the iterion binary on the host. It is called for
	// claude_code outside a sandbox only.
	LocateBinary func() string
}

// ResolveAskChannel is the one definition of an unavailable ask_user channel:
// the executor announces and refuses on it, claude_code registers its native
// server on it. serverBinary is the located iterion binary when claude_code
// serves the channel over stdio, "" otherwise.
func ResolveAskChannel(r AskChannelRoute) (missing AskChannelCase, serverBinary string) {
	if r.Backend == BackendClaudeCode {
		if r.Sandboxed {
			if r.Endpoint == "" || r.RunToken == "" {
				return AskChannelSandboxEndpointMissing, ""
			}
			return AskChannelAvailable, ""
		}
		if r.LocateBinary != nil {
			serverBinary = r.LocateBinary()
		}
		if serverBinary == "" {
			return AskChannelNoIterionBinary, ""
		}
		return AskChannelAvailable, serverBinary
	}
	// A backend the registry does not know reads as "unknown", not inert.
	if backendcaps.Verdict(r.Backend, backendcaps.InteractionSync) == backendcaps.Inert {
		return AskChannelBackendWithoutSyncAsk, ""
	}
	return AskChannelAvailable, ""
}

// ResolveTaskAskChannel is ResolveAskChannel over an assembled task, on this
// host. The task's sandbox and ask-user endpoint must already be set.
func ResolveTaskAskChannel(backend string, task Task) (AskChannelCase, string) {
	return ResolveAskChannel(AskChannelRoute{
		Backend:      backend,
		Sandboxed:    task.Sandbox != nil,
		Endpoint:     task.AskUserHTTPEndpoint,
		RunToken:     task.AskUserRunToken,
		LocateBinary: proc.LocateIterionBinary,
	})
}

// AskChannelUnavailableLine is the console line of an unavailable channel. An
// empty backend or case is left out.
func AskChannelUnavailableLine(node, backend string, c AskChannelCase) string {
	var parts []string
	if backend != "" {
		parts = append(parts, "backend "+backend)
	}
	if c != "" {
		parts = append(parts, "case "+string(c))
	}
	line := "Ask channel unavailable: " + node
	if len(parts) > 0 {
		line += ": " + strings.Join(parts, ", ")
	}
	return line
}

// RefuseAskChannel is the refusal of a node whose own prompt names ask_user on
// a route without the channel. where names the prompts that do: "system
// prompt", "user prompt" or "system and user prompts".
func RefuseAskChannel(nodeID, backend string, c AskChannelCase, where string) error {
	const warnRemedy = "remove the ask_user instruction from the prompt; or set on_ask_channel_missing: warn to run the node without the tool"
	var cause, remedy string
	switch c {
	case AskChannelNoIterionBinary:
		cause = "the iterion binary that serves the native ask_user MCP server cannot be located on this host"
		remedy = "put the iterion CLI next to this executable, on a standard install path or in ITERION_BIN; route the node to claw; " + warnRemedy
	case AskChannelSandboxEndpointMissing:
		cause = "this sandboxed run has no ask-user endpoint or run token for the node"
		remedy = "run the node outside the sandbox; route it to claw; " + warnRemedy
	default:
		cause = "this backend has no synchronous ask_user channel — the interaction protocol reaches it as prompt text only"
		remedy = "route the node to claw, claude_code or pi; " + warnRemedy
	}
	return &ErrCapabilityUnsupported{
		NodeID:     nodeID,
		Backend:    backend,
		Capability: fmt.Sprintf("ask_user (the %s names it, but %s)", where, cause),
		Remedy:     remedy,
	}
}
