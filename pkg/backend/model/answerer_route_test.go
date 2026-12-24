package model

import (
	"testing"

	"github.com/arketov/iterion/pkg/dsl/ir"
)

// interactionSpec is the model the site of kind asks, "" when no such site.
func interactionSpec(t *testing.T, n ir.Node, kind SiteKind) string {
	t.Helper()
	wf := &ir.Workflow{Nodes: map[string]ir.Node{n.NodeID(): n}}
	for _, s := range CallSites(RouteView{Workflow: wf}, nil) {
		if s.Kind == kind {
			return s.Model
		}
	}
	return ""
}

func TestCallSites_AnswererModelFallsBackAsDispatchDoes(t *testing.T) {
	agent := func(mdl, interactionModel string) ir.Node {
		return &ir.AgentNode{
			BaseNode:          ir.BaseNode{ID: "n"},
			LLMFields:         ir.LLMFields{Backend: "claw", Model: mdl},
			InteractionFields: ir.InteractionFields{Interaction: ir.InteractionLLM, InteractionModel: interactionModel},
		}
	}
	human := func(mdl, interactionModel string) ir.Node {
		h := humanWith("n", ir.InteractionLLM, mdl)
		h.InteractionModel = interactionModel
		return h
	}
	for name, tc := range map[string]struct {
		node ir.Node
		kind SiteKind
		want string
	}{
		"agent, its own interaction_model": {agent("anthropic/claude-sonnet-4", "openai/gpt-5.5"), SiteInteraction, "openai/gpt-5.5"},
		"agent, the node's model":          {agent("anthropic/claude-sonnet-4", ""), SiteInteraction, "anthropic/claude-sonnet-4"},
		"agent, a bare alias":              {agent("sonnet", ""), SiteInteraction, ""},
		"human, model first":               {human("anthropic/claude-sonnet-4", "openai/gpt-5.5"), SiteHumanLLM, "anthropic/claude-sonnet-4"},
		"human, interaction_model":         {human("", "openai/gpt-5.5"), SiteHumanLLM, "openai/gpt-5.5"},
		"human, a default of nothing":      {human("${ANSWERER_UNSET_MODEL:-}", "openai/gpt-5.5"), SiteHumanLLM, "openai/gpt-5.5"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ANSWERER_UNSET_MODEL", "")
			if got := interactionSpec(t, tc.node, tc.kind); got != tc.want {
				t.Errorf("site model = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEffectiveProviders_AnswererModelFallbackIsARoute(t *testing.T) {
	// A human node with no model spends its interaction_model.
	h := humanWith("h", ir.InteractionLLM, "")
	h.InteractionModel = "openai/gpt-5"
	wf := &ir.Workflow{Nodes: map[string]ir.Node{"a": agentWith("a", "zai", ""), "h": h}}
	got := EffectiveProviders(RouteView{Workflow: wf}, knownForTest)
	if !got.NarrowSafe || !slicesEqual(got.Providers, []string{"openai", "zai"}) {
		t.Fatalf("human node on its interaction_model: got %+v, want [openai zai]", got)
	}

	// An agent with no interaction_model is answered on its model as the
	// launch override leaves it.
	agent := agentWith("a", "", "anthropic/claude-sonnet-4")
	agent.Interaction = ir.InteractionLLM
	wf = &ir.Workflow{Nodes: map[string]ir.Node{"a": agent}}
	var ov ModelOverrides
	ov.SetModel("a", "openai/gpt-5")
	got = EffectiveProviders(RouteView{Workflow: wf, Overrides: ov}, knownForTest)
	if !got.NarrowSafe || !slicesEqual(got.Providers, []string{"openai"}) {
		t.Fatalf("overridden node model: got %+v, want [openai]", got)
	}
}
