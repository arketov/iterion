package runtime

import (
	"context"
	"testing"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

func TestLimitExceededLine_LeavesOutWhatTheEventLacks(t *testing.T) {
	for name, tc := range map[string]struct {
		data map[string]any
		want string
	}{
		"all": {map[string]any{"limit": "interaction_max_depth", "limit_value": 2, "outcome": "escalated"},
			"Interaction limit exceeded: left/plan: interaction_max_depth=2; question handed to human"},
		"a stored number": {map[string]any{"limit": "interaction_max_cost_usd", "limit_value": 0.5, "outcome": "node_failed"},
			"Interaction limit exceeded: left/plan: interaction_max_cost_usd=0.5; node fails"},
		"no value":    {map[string]any{"limit": "interaction_timeout"}, "Interaction limit exceeded: left/plan: interaction_timeout"},
		"nothing":     {nil, "Interaction limit exceeded: left/plan"},
		"wrong types": {map[string]any{"limit": 3, "limit_value": "x", "outcome": true}, "Interaction limit exceeded: left/plan"},
	} {
		if got := limitExceededLine("left/plan", tc.data); got != tc.want {
			t.Errorf("%s: line = %q, want %q", name, got, tc.want)
		}
	}
}

func TestHumanInputLine_LeavesOutWhatTheEventLacks(t *testing.T) {
	for name, tc := range map[string]struct {
		data map[string]any
		want string
	}{
		"an ordinary pause": {map[string]any{"answerer_model": "m"}, "Human input requested: plan"},
		"nothing":           {nil, "Human input requested: plan"},
		"a bare hand-over":  {map[string]any{"escalated_by_answerer": true}, "Human input requested: plan: handed to human"},
		"wrong types": {map[string]any{"escalated_by_answerer": true, "answerer_model": 1, "context_level": "", "answer_cost_usd": "x", "handoff_reason": false},
			"Human input requested: plan: handed to human"},
		"all": {map[string]any{"escalated_by_answerer": true, "answerer_model": "m", "context_level": "agent", "answer_cost_usd": 0.01, "handoff_reason": "limit_cost"},
			"Human input requested: plan: handed to human (model m, context agent, $0.0100, reason limit_cost)"},
	} {
		if got := humanInputLine("plan", tc.data); got != tc.want {
			t.Errorf("%s: line = %q, want %q", name, got, tc.want)
		}
	}
}

// One visit of a node and a backend is announced once: a later assembly that
// finds the channel missing for another reason adds nothing, and the first
// reason stands.
func TestAskChannelAnnouncement_AChangedCauseKeepsTheFirstEvent(t *testing.T) {
	ctx := context.Background()
	s, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRun(ctx, "run", "wf", nil); err != nil {
		t.Fatal(err)
	}
	e := New(&ir.Workflow{}, s, nil)
	rs := &runState{ctx: ctx, runID: "run", askChannel: &askChannelMarks{}}
	visit := askChannelMark{nodeID: "plan", backend: delegate.BackendClaudeCode}
	for _, channelCase := range []delegate.AskChannelCase{"no_iterion_binary", "sandbox_endpoint_missing"} {
		if err := e.announceAskChannel(rs, visit, channelCase); err != nil {
			t.Fatal(err)
		}
	}

	events, err := s.LoadEvents(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	var causes []any
	for _, event := range events {
		if event.Type == store.EventAskChannelUnavailable {
			causes = append(causes, event.Data["channel_case"])
		}
	}
	if len(causes) != 1 || causes[0] != "no_iterion_binary" {
		t.Errorf("announced causes = %v, want the first one alone", causes)
	}
}
