package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// preAnswererInteraction is the Interaction record as a replica built before
// the answerer fields declares it.
type preAnswererInteraction struct {
	ID          string            `json:"id"`
	RunID       string            `json:"run_id"`
	NodeID      string            `json:"node_id"`
	Kind        string            `json:"kind,omitempty"`
	RequestedAt time.Time         `json:"requested_at"`
	AnsweredAt  *time.Time        `json:"answered_at,omitempty"`
	Questions   map[string]any    `json:"questions,omitempty"`
	Answers     map[string]any    `json:"answers,omitempty"`
	Turns       []InteractionTurn `json:"turns,omitempty"`
	TenantID    string            `json:"tenant_id,omitempty"`
	RetiredAt   *time.Time        `json:"retired_at,omitempty"`
}

// An older replica reads an escalation pause of the new code, and the record it
// rewrites loses the answerer's attempt and nothing else.
func TestInteraction_AnOlderReplicasRewriteLosesOnlyTheAttempt(t *testing.T) {
	s, ctx, runDir := journalStore(t)
	written := &Interaction{
		ID: "run_1_gate", RunID: "run_1", NodeID: "gate",
		RequestedAt: time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC),
		Questions:   map[string]any{"approved": "Ship?"},
		QuestionKey: strings.Repeat("a", 64), ChainDepth: 1, AnsweredBy: AnsweredByHuman,
		AnswererModel: "anthropic/claude-haiku-4-5", AnswerCostUSD: 0.01, ContextLevel: "agent",
		DegradedReason: DegradedHumanNode, HistoryTruncated: true, HistoryUnavailable: true,
		HandoffReason: HandoffLimitCost,
	}
	if err := s.WriteInteraction(ctx, written); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(runDir, "interactions", "run_1_gate.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var old preAnswererInteraction
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatalf("an older replica cannot read the record: %v", err)
	}
	old.Answers = map[string]any{"approved": "yes"}
	rewritten, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, rewritten, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := s.LoadInteraction(ctx, "run_1", "run_1_gate")
	if err != nil {
		t.Fatal(err)
	}
	if got.NodeID != "gate" || got.Questions["approved"] != "Ship?" || got.Answers["approved"] != "yes" || !got.RequestedAt.Equal(written.RequestedAt) {
		t.Errorf("the pause lost more than the attempt: %+v", got)
	}
	if got.QuestionKey != "" || got.AnswererModel != "" || got.HandoffReason != "" || got.AnswerCostUSD != 0 {
		t.Errorf("the older shape kept answerer fields it does not declare: %+v", got)
	}
}

// A reader that does not know a checkpoint field reads the run all the same:
// the property an older replica relies on when it meets auto_answers.
func TestCheckpoint_AFieldUnknownToTheReaderIsIgnored(t *testing.T) {
	s, ctx, runDir := journalStore(t)
	if err := s.SaveCheckpoint(ctx, "run_1", &Checkpoint{NodeID: "review"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(runDir, "run.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var run map[string]any
	if err := json.Unmarshal(raw, &run); err != nil {
		t.Fatal(err)
	}
	checkpoint, ok := run["checkpoint"].(map[string]any)
	if !ok {
		t.Fatalf("run.json has no checkpoint object:\n%s", raw)
	}
	checkpoint["a_field_of_a_later_version"] = []any{map[string]any{"question_key": "k"}}
	if raw, err = json.Marshal(run); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadRun(ctx, "run_1")
	if err != nil {
		t.Fatalf("an unknown checkpoint field broke the read: %v", err)
	}
	if got.Checkpoint == nil || got.Checkpoint.NodeID != "review" {
		t.Errorf("checkpoint = %+v", got.Checkpoint)
	}
}
