package runtime

import (
	"testing"

	"github.com/arketov/iterion/pkg/backend/backendcaps"
	"github.com/arketov/iterion/pkg/dsl/ir"
)

// The dispatcher is the registry's consumer: at agent it lowers exactly the
// backends whose cell does not offer the level.
func TestAnswererDegradation_FollowsTheRegistryCell(t *testing.T) {
	e := &Engine{}
	for _, backend := range append(backendcaps.Names(), "", "custom_harness", "CLAW") {
		want := "backend_unsupported"
		if backendcaps.Offers(backend, backendcaps.InteractionAnswererAgent) {
			want = ""
		}
		if got := e.answererDegradation(ir.InteractionContextAgent, backend); got != want {
			t.Errorf("%q at agent = %q, want %q", backend, got, want)
		}
		for _, level := range []ir.InteractionContext{ir.InteractionContextNone, ir.InteractionContextDigest} {
			if got := e.answererDegradation(level, backend); got != "" {
				t.Errorf("%q at %s = %q, want no degradation", backend, level, got)
			}
		}
	}
}

func TestContextDegradedLine_LeavesOutWhatTheEventLacks(t *testing.T) {
	for name, tc := range map[string]struct {
		data map[string]any
		want string
	}{
		"all": {map[string]any{"context_level": "agent", "degraded_reason": "backend_unsupported", "backend": "codex"},
			"Answerer context degraded: plan: agent → digest (reason backend_unsupported, backend codex)"},
		"no backend": {map[string]any{"context_level": "agent", "degraded_reason": "human_node"},
			"Answerer context degraded: plan: agent → digest (reason human_node)"},
		"nothing":     {nil, "Answerer context degraded: plan"},
		"wrong types": {map[string]any{"context_level": 1, "degraded_reason": true, "backend": ""}, "Answerer context degraded: plan"},
	} {
		if got := contextDegradedLine("plan", tc.data); got != tc.want {
			t.Errorf("%s: line = %q, want %q", name, got, tc.want)
		}
	}
}
