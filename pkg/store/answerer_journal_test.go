package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func journalStore(t *testing.T) (*FilesystemRunStore, context.Context, string) {
	t.Helper()
	root := t.TempDir()
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.CreateRun(ctx, "run_1", "wf", nil); err != nil {
		t.Fatal(err)
	}
	return s, ctx, filepath.Join(root, "runs", "run_1")
}

// A record written without any answerer field is the file written before the
// fields existed, byte for byte.
func TestWriteInteraction_WithoutAnswererFieldsKeepsTheRecordBytes(t *testing.T) {
	s, ctx, runDir := journalStore(t)
	err := s.WriteInteraction(ctx, &Interaction{
		ID:          "run_1_gate",
		RunID:       "run_1",
		NodeID:      "gate",
		RequestedAt: time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC),
		Questions:   map[string]any{"approved": "Ship?"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(runDir, "interactions", "run_1_gate.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "id": "run_1_gate",
  "run_id": "run_1",
  "node_id": "gate",
  "requested_at": "2026-01-01T00:01:00Z",
  "questions": {
    "approved": "Ship?"
  }
}`
	if string(got) != want {
		t.Fatalf("record file changed:\n got %s\nwant %s", got, want)
	}
}

func TestLoadInteraction_ReadsEveryAnswererKey(t *testing.T) {
	s, ctx, runDir := journalStore(t)
	dir := filepath.Join(runDir, "interactions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{
  "id": "full", "run_id": "run_1", "node_id": "review", "kind": "auto_answer",
  "requested_at": "2026-01-01T00:01:00Z", "answered_at": "2026-01-01T00:01:07Z",
  "question_key": "abc", "chain_depth": 3, "answered_by": "llm",
  "answerer_model": "anthropic/claude-haiku-4-5", "answer_cost_usd": 0.0123,
  "context_level": "agent", "degraded_reason": "no_transcript",
  "history_truncated": true, "history_unavailable": true,
  "handoff_reason": "limit_timeout"
}`
	if err := os.WriteFile(filepath.Join(dir, "full.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadInteraction(ctx, "run_1", "full")
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != InteractionKindAutoAnswer || got.QuestionKey != "abc" || got.ChainDepth != 3 ||
		got.AnsweredBy != AnsweredByLLM || got.AnswererModel != "anthropic/claude-haiku-4-5" ||
		got.AnswerCostUSD != 0.0123 || got.ContextLevel != "agent" || got.DegradedReason != DegradedNoTranscript ||
		!got.HistoryTruncated || !got.HistoryUnavailable || got.HandoffReason != HandoffLimitTimeout {
		t.Fatalf("answerer fields lost: %+v", got)
	}
}

// The typed sentinel wraps the filesystem error rather than replacing it, and
// a record that cannot be read is not reported as absent.
func TestLoadInteraction_OnlyAnAbsentRecordIsNotFound(t *testing.T) {
	s, ctx, runDir := journalStore(t)
	_, err := s.LoadInteraction(ctx, "run_1", "absent")
	if !errors.Is(err, ErrInteractionNotFound) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("absent record = %v, want ErrInteractionNotFound wrapping os.ErrNotExist", err)
	}

	dir := filepath.Join(runDir, "interactions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "corrupt.json"), []byte(`{"id":`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = s.LoadInteraction(ctx, "run_1", "corrupt")
	if err == nil || errors.Is(err, ErrInteractionNotFound) {
		t.Fatalf("corrupt record = %v, want an error that is not ErrInteractionNotFound", err)
	}
}

// A checkpoint written before auto_answers existed reads without error, and a
// checkpoint with no carry writes no key.
func TestCheckpoint_WithoutAutoAnswersWritesNoKeyAndReadsAsNone(t *testing.T) {
	s, ctx, runDir := journalStore(t)
	if err := s.SaveCheckpoint(ctx, "run_1", &Checkpoint{NodeID: "review"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(runDir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "auto_answers") {
		t.Fatalf("an empty carry was written:\n%s", raw)
	}
	r, err := s.LoadRun(ctx, "run_1")
	if err != nil {
		t.Fatal(err)
	}
	if r.Checkpoint == nil || r.Checkpoint.NodeID != "review" || r.Checkpoint.AutoAnswers != nil {
		t.Fatalf("checkpoint = %+v", r.Checkpoint)
	}
}
