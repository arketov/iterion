package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/store"
)

// seedAnswererRun writes one execution of node "review" holding an auto-answer
// (named by its interaction_auto_answered event) and a plain pause record
// (named by human_input_requested).
func seedAnswererRun(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	s, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.CreateRun(ctx, "r", "wf", nil); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)
	for _, in := range []*store.Interaction{
		{
			ID: "r_review_auto_1", RunID: "r", NodeID: "review", Kind: store.InteractionKindAutoAnswer,
			RequestedAt: at, AnsweredAt: &at,
			Questions: map[string]any{"q1": "Which branch?"}, Answers: map[string]any{"q1": "main"},
			QuestionKey: "key-1", AnsweredBy: store.AnsweredByLLM, AnswererModel: "anthropic/claude-haiku-4-5",
			AnswerCostUSD: 0.0123, ContextLevel: "agent", DegradedReason: store.DegradedNoTranscript,
			HistoryTruncated: true,
		},
		{ID: "r_review", RunID: "r", NodeID: "review", RequestedAt: at, Questions: map[string]any{"q1": "Ship?"}},
	} {
		if err := s.WriteInteraction(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []store.Event{
		{Type: store.EventNodeStarted, NodeID: "review", Data: map[string]any{"iteration": 0, "kind": "agent"}},
		{Type: store.EventInteractionAutoAnswered, NodeID: "review", Data: map[string]any{"interaction_id": "r_review_auto_1"}},
		{Type: store.EventHumanInputRequested, NodeID: "review", Data: map[string]any{"interaction_id": "r_review"}},
		{Type: store.EventNodeFinished, NodeID: "review"},
	} {
		if _, err := s.AppendEvent(ctx, "r", e); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func inspectOutput(t *testing.T, format OutputFormat, opts InspectOptions) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RunInspect(opts, &Printer{Format: format, W: &buf}); err != nil {
		t.Fatalf("RunInspect: %v", err)
	}
	return buf.String()
}

var answererJSONKeys = []string{
	"kind", "question_key", "chain_depth", "answered_by", "answerer_model", "answer_cost_usd",
	"context_level", "degraded_reason", "history_truncated", "history_unavailable", "handoff_reason",
}

// The node's interaction section selects the auto-answer by its event and
// carries the record's answerer fields, omitting the empty ones.
func TestInspectNodeInteractions_ShowsAnswererFieldsAsJSON(t *testing.T) {
	dir := seedAnswererRun(t)
	out := inspectOutput(t, OutputJSON, InspectOptions{RunID: "r", StoreDir: dir, Node: "review", Section: SectionInteractions})
	var report struct {
		Interactions []map[string]any `json:"interactions"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode %s: %v", out, err)
	}
	byID := map[string]map[string]any{}
	for _, i := range report.Interactions {
		byID[i["id"].(string)] = i
	}
	auto, pause := byID["r_review_auto_1"], byID["r_review"]
	if auto == nil || pause == nil {
		t.Fatalf("interactions = %v, want the auto-answer and the pause", report.Interactions)
	}
	for key, want := range map[string]any{
		"kind": "auto_answer", "question_key": "key-1", "answered_by": "llm",
		"answerer_model": "anthropic/claude-haiku-4-5", "answer_cost_usd": 0.0123,
		"context_level": "agent", "degraded_reason": "no_transcript", "history_truncated": true,
	} {
		if auto[key] != want {
			t.Errorf("auto-answer %s = %v, want %v", key, auto[key], want)
		}
	}
	for _, key := range []string{"chain_depth", "history_unavailable", "handoff_reason"} {
		if _, ok := auto[key]; ok {
			t.Errorf("empty field %s was printed", key)
		}
	}
	for _, key := range answererJSONKeys {
		if _, ok := pause[key]; ok {
			t.Errorf("a record without an answerer carries %s", key)
		}
	}
}

func TestInspectNodeInteractions_ShowsAnswererLinesAsText(t *testing.T) {
	dir := seedAnswererRun(t)
	opts := InspectOptions{RunID: "r", StoreDir: dir, Node: "review", Section: SectionInteractions}
	requireAnswererLines(t, inspectOutput(t, OutputHuman, opts))
}

func TestInspectFull_ShowsAnswererFields(t *testing.T) {
	dir := seedAnswererRun(t)
	opts := InspectOptions{RunID: "r", StoreDir: dir, Full: true}
	requireAnswererLines(t, inspectOutput(t, OutputHuman, opts))

	out := inspectOutput(t, OutputJSON, opts)
	var result struct {
		Interactions []store.Interaction `json:"interactions"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode %s: %v", out, err)
	}
	var found bool
	for _, i := range result.Interactions {
		if i.ID == "r_review_auto_1" {
			found = i.AnsweredBy == store.AnsweredByLLM && i.QuestionKey == "key-1"
		}
	}
	if !found {
		t.Fatalf("--full JSON lost the answerer fields: %s", out)
	}
}

// requireAnswererLines checks the lines of the auto-answer, each printed once:
// the record without an answerer in the same output adds none.
func requireAnswererLines(t *testing.T, out string) {
	t.Helper()
	lines := map[string]int{}
	for _, line := range strings.Split(out, "\n") {
		lines[strings.Join(strings.Fields(line), " ")]++
	}
	for _, want := range []string{
		"Kind: auto_answer",
		"Answered by: llm",
		"Model: anthropic/claude-haiku-4-5",
		"Cost: $0.0123",
		"Context: agent (degraded: no_transcript, history truncated)",
	} {
		if lines[want] != 1 {
			t.Errorf("line %q printed %d times, want 1:\n%s", want, lines[want], out)
		}
	}
	if strings.Contains(out, "Handoff:") {
		t.Errorf("an empty hand-off reason was printed:\n%s", out)
	}
}

// The answerer's cost on its events is for reading: a node's total is summed
// from node_finished alone.
func TestInspect_DoesNotAddTheAnswerCostToTheNodesCost(t *testing.T) {
	_, usd := sumTokensCost([]*store.Event{
		{Type: store.EventInteractionLimitExceeded, Data: map[string]any{"answer_cost_usd": 0.6}},
		{Type: store.EventHumanInputRequested, Data: map[string]any{"escalated_by_answerer": true, "answer_cost_usd": 0.6}},
		{Type: store.EventInteractionAutoAnswered, Data: map[string]any{"answer_cost_usd": 0.2}},
		{Type: store.EventNodeFinished, Data: map[string]any{"_cost_usd": 0.1}},
	})
	if usd != 0.1 {
		t.Errorf("cost = %v, want the node's own 0.1", usd)
	}
}
