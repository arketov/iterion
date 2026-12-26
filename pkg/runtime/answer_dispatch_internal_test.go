package runtime

import (
	"context"
	"testing"

	"github.com/arketov/iterion/pkg/backend/backendcaps"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/dsl/ir"
)

// assessingAnswerer answers AssessFork with a fixed verdict and counts the
// times it was asked.
type assessingAnswerer struct {
	reason string
	asked  int
}

func (a *assessingAnswerer) AssessFork(context.Context, model.AnswerRequest) model.ForkAssessment {
	a.asked++
	return model.ForkAssessment{Reason: a.reason}
}

func (a *assessingAnswerer) Answer(context.Context, model.AnswerRequest) model.AnswerResult {
	return model.AnswerResult{}
}

// The dispatcher is the registry's consumer: at agent it lowers exactly the
// backends whose cell does not offer the level, and asks the answerer to assess
// the fork of those alone.
func TestAnswererDegradation_FollowsTheRegistryCell(t *testing.T) {
	e := &Engine{}
	ctx := context.Background()
	request := func(level ir.InteractionContext, backend string) model.AnswerRequest {
		return model.AnswerRequest{Node: &ir.AgentNode{}, Level: level, Session: model.AnswerSession{Backend: backend}}
	}
	for _, backend := range append(backendcaps.Names(), "", "custom_harness", "CLAW") {
		offered := backendcaps.Offers(backend, backendcaps.InteractionAnswererAgent)
		want := "backend_unsupported"
		if offered {
			want = ""
		}
		answerer := &assessingAnswerer{}
		if got := e.answererDegradation(ctx, answerer, request(ir.InteractionContextAgent, backend)); got != want {
			t.Errorf("%q at agent = %q, want %q", backend, got, want)
		}
		if (answerer.asked == 1) != offered {
			t.Errorf("%q: the fork was assessed %d times, offered=%t", backend, answerer.asked, offered)
		}
		for _, level := range []ir.InteractionContext{ir.InteractionContextNone, ir.InteractionContextDigest} {
			if got := e.answererDegradation(ctx, &assessingAnswerer{reason: "no_transcript"}, request(level, backend)); got != "" {
				t.Errorf("%q at %s = %q, want no degradation", backend, level, got)
			}
		}
	}
}

// The rungs in order: a human node has no conversation, and a backend that
// offers the level says itself whether this question's one can be forked.
func TestAnswererDegradation_HumanNodeThenTheBackendsVerdict(t *testing.T) {
	e := &Engine{answererOffered: func(string) bool { return true }}
	answerer := &assessingAnswerer{reason: "no_transcript"}
	human := model.AnswerRequest{Node: &ir.HumanNode{}, Level: ir.InteractionContextAgent}
	if got := e.answererDegradation(context.Background(), answerer, human); got != "human_node" || answerer.asked != 0 {
		t.Errorf("human node = %q (assessed %d times), want human_node without an assessment", got, answerer.asked)
	}
	agent := model.AnswerRequest{Node: &ir.AgentNode{}, Level: ir.InteractionContextAgent, Session: model.AnswerSession{Backend: "claw"}}
	if got := e.answererDegradation(context.Background(), answerer, agent); got != "no_transcript" || answerer.asked != 1 {
		t.Errorf("agent node = %q (assessed %d times), want the backend's no_transcript", got, answerer.asked)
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
