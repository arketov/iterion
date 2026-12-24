package storetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/store"
)

// The storage contracts of the answerer journal (interaction: llm and
// llm_or_human): the Interaction record of an auto-answer and of an
// escalation, the auto-answer carry of the checkpoint, and the five journal
// events.

// journalInstant has whole milliseconds, the precision Mongo keeps.
var journalInstant = time.Date(2026, 1, 1, 0, 1, 0, 123_000_000, time.UTC)

func journalRun(t *testing.T, s store.RunStore, runID string) context.Context {
	t.Helper()
	ctx := testCtx()
	if _, err := s.CreateRun(ctx, runID, "demo", nil); err != nil {
		t.Fatalf("CreateRun %s: %v", runID, err)
	}
	return ctx
}

func journalWrite(t *testing.T, ctx context.Context, s store.RunStore, in *store.Interaction) {
	t.Helper()
	if err := s.WriteInteraction(ctx, in); err != nil {
		t.Fatalf("WriteInteraction %s/%s: %v", in.RunID, in.ID, err)
	}
}

func journalLoad(t *testing.T, ctx context.Context, s store.RunStore, runID, id string) *store.Interaction {
	t.Helper()
	in, err := s.LoadInteraction(ctx, runID, id)
	if err != nil {
		t.Fatalf("LoadInteraction %s/%s: %v", runID, id, err)
	}
	return in
}

// comparableInteraction drops what the backends legitimately differ on: the
// tenant stamp and the time precision.
func comparableInteraction(in *store.Interaction) store.Interaction {
	out := *in
	out.TenantID = ""
	ms := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		v := t.UTC().Truncate(time.Millisecond)
		return &v
	}
	out.RequestedAt = *ms(&in.RequestedAt)
	out.AnsweredAt = ms(in.AnsweredAt)
	out.RetiredAt = ms(in.RetiredAt)
	return out
}

func requireSameInteraction(t *testing.T, got, want *store.Interaction) {
	t.Helper()
	if g, w := comparableInteraction(got), comparableInteraction(want); !reflect.DeepEqual(g, w) {
		t.Fatalf("interaction record differs:\n got %+v\nwant %+v", g, w)
	}
}

func autoAnswerRecord(runID, nodeID, id string) *store.Interaction {
	answered := journalInstant.Add(7 * time.Second)
	return &store.Interaction{
		ID:                 id,
		RunID:              runID,
		NodeID:             nodeID,
		Kind:               store.InteractionKindAutoAnswer,
		RequestedAt:        journalInstant,
		AnsweredAt:         &answered,
		Questions:          map[string]any{"q1": "Which branch should the fix target?"},
		Answers:            map[string]any{"q1": "main"},
		QuestionKey:        strings.Repeat("2", 64),
		ChainDepth:         2,
		AnsweredBy:         store.AnsweredByLLM,
		AnswererModel:      "anthropic/claude-haiku-4-5",
		AnswerCostUSD:      0.0123,
		ContextLevel:       "agent",
		DegradedReason:     store.DegradedNoTranscript,
		HistoryTruncated:   true,
		HistoryUnavailable: true, // the store keeps what it is given
	}
}

func escalationRecord(runID, nodeID, id string) *store.Interaction {
	return &store.Interaction{
		ID:             id,
		RunID:          runID,
		NodeID:         nodeID,
		RequestedAt:    journalInstant,
		Questions:      map[string]any{"q1": "Which credentials may I use?"},
		QuestionKey:    strings.Repeat("e", 64),
		ChainDepth:     1,
		AnsweredBy:     store.AnsweredByHuman,
		AnswererModel:  "anthropic/claude-haiku-4-5",
		AnswerCostUSD:  0.31,
		ContextLevel:   "agent",
		DegradedReason: store.DegradedBackendUnsupported,
		HandoffReason:  store.HandoffLimitCost,
	}
}

// RunInteractionRecordsConformance covers the Interaction record of the
// answerer journal. factory is called once per case.
func RunInteractionRecordsConformance(t *testing.T, factory Factory) {
	t.Run("AutoAnswerRoundTrip", func(t *testing.T) {
		s := factory(t)
		ctx := journalRun(t, s, "run_j1")
		want := autoAnswerRecord("run_j1", "review", "run_j1_review_auto_2222222222222222")
		journalWrite(t, ctx, s, want)
		requireSameInteraction(t, journalLoad(t, ctx, s, "run_j1", want.ID), want)
	})

	t.Run("EscalationKeepsTheAttemptThroughBothAnswerPaths", func(t *testing.T) {
		s := factory(t)
		ctx := journalRun(t, s, "run_j2")
		answers := map[string]any{"q1": "the deploy key"}

		// The direct answer, with its "not yet answered" check.
		direct := escalationRecord("run_j2", "review", "run_j2_review")
		journalWrite(t, ctx, s, direct)
		requireSameInteraction(t, journalLoad(t, ctx, s, "run_j2", direct.ID), direct)
		if _, err := store.AnswerInteraction(ctx, s, "run_j2", direct.ID, answers); err != nil {
			t.Fatalf("AnswerInteraction: %v", err)
		}
		// Load, change, write: what a resume does.
		resumed := escalationRecord("run_j2", "plan", "run_j2_plan")
		journalWrite(t, ctx, s, resumed)
		loaded := journalLoad(t, ctx, s, "run_j2", resumed.ID)
		now := journalInstant.Add(time.Minute)
		loaded.Answers, loaded.AnsweredAt = answers, &now
		journalWrite(t, ctx, s, loaded)

		for _, want := range []*store.Interaction{direct, resumed} {
			got := journalLoad(t, ctx, s, "run_j2", want.ID)
			if got.AnsweredAt == nil || got.Answers["q1"] != "the deploy key" {
				t.Fatalf("%s: answer not recorded: %+v", want.ID, got)
			}
			expected := *want
			expected.Answers, expected.AnsweredAt = got.Answers, got.AnsweredAt
			requireSameInteraction(t, got, &expected)
		}
	})

	t.Run("RecordWithoutAnswererFields", func(t *testing.T) {
		s := factory(t)
		ctx := journalRun(t, s, "run_j3")
		old := &store.Interaction{
			ID: "run_j3_gate", RunID: "run_j3", NodeID: "gate", RequestedAt: journalInstant,
			Questions: map[string]any{"approved": "Ship?"},
		}
		journalWrite(t, ctx, s, old)
		got := journalLoad(t, ctx, s, "run_j3", old.ID)
		requireSameInteraction(t, got, old)
		if got.AnsweredBy != "" {
			t.Fatalf("answered_by = %q, want empty (unspecified)", got.AnsweredBy)
		}
	})

	t.Run("RewritingAnIDReplacesTheRecord", func(t *testing.T) {
		s := factory(t)
		ctx := journalRun(t, s, "run_j4")
		first := autoAnswerRecord("run_j4", "review", "run_j4_review_auto_1")
		journalWrite(t, ctx, s, first)
		second := autoAnswerRecord("run_j4", "review", first.ID)
		second.Answers = map[string]any{"q1": "release"}
		second.AnswerCostUSD = 0
		second.HistoryTruncated = false
		journalWrite(t, ctx, s, second)

		ids, err := s.ListInteractions(ctx, "run_j4")
		if err != nil {
			t.Fatalf("ListInteractions: %v", err)
		}
		if !reflect.DeepEqual(ids, []string{first.ID}) {
			t.Fatalf("ids = %v, want one record %s", ids, first.ID)
		}
		requireSameInteraction(t, journalLoad(t, ctx, s, "run_j4", first.ID), second)
	})

	t.Run("ConcurrentWritesOfOneIDLeaveOneWholeRecord", func(t *testing.T) {
		s := factory(t)
		ctx := journalRun(t, s, "run_j5")
		const writers = 8
		const id = "run_j5_review_auto_5"
		variant := func(n int) *store.Interaction {
			in := autoAnswerRecord("run_j5", "review", id)
			in.QuestionKey = strings.Repeat(fmt.Sprint(n), 64)
			in.ChainDepth = n + 1
			in.AnswererModel = fmt.Sprintf("model-%d", n)
			in.Answers = map[string]any{"q1": fmt.Sprintf("answer-%d", n)}
			return in
		}
		var wg sync.WaitGroup
		for n := range writers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := s.WriteInteraction(ctx, variant(n)); err != nil {
					t.Errorf("WriteInteraction #%d: %v", n, err)
				}
			}()
		}
		wg.Wait()

		ids, err := s.ListInteractions(ctx, "run_j5")
		if err != nil {
			t.Fatalf("ListInteractions: %v", err)
		}
		if !reflect.DeepEqual(ids, []string{id}) {
			t.Fatalf("ids = %v, want one record %s", ids, id)
		}
		got := journalLoad(t, ctx, s, "run_j5", id)
		winner := got.ChainDepth - 1
		if winner < 0 || winner >= writers {
			t.Fatalf("chain_depth = %d, written by no writer", got.ChainDepth)
		}
		requireSameInteraction(t, got, variant(winner))
	})

	t.Run("MissingRecordIsTyped", func(t *testing.T) {
		s := factory(t)
		ctx := journalRun(t, s, "run_j6")
		requireMissing := func(when string) {
			t.Helper()
			if _, err := s.LoadInteraction(ctx, "run_j6", "run_j6_absent"); !errors.Is(err, store.ErrInteractionNotFound) {
				t.Fatalf("%s: LoadInteraction of an unwritten id = %v, want ErrInteractionNotFound", when, err)
			}
			if _, err := store.AnswerInteraction(ctx, s, "run_j6", "run_j6_absent", map[string]any{"q1": "x"}); !errors.Is(err, store.ErrInteractionNotFound) {
				t.Fatalf("%s: answering an unwritten id = %v, want ErrInteractionNotFound", when, err)
			}
		}
		requireMissing("a run that holds no record")
		journalWrite(t, ctx, s, autoAnswerRecord("run_j6", "review", "run_j6_review_auto_6"))
		requireMissing("a run that holds another record")

		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		_, err := s.LoadInteraction(cancelled, "run_j6", "run_j6_absent")
		if err == nil || errors.Is(err, store.ErrInteractionNotFound) {
			t.Fatalf("a cancelled read = %v, want an error that is not ErrInteractionNotFound", err)
		}
	})

	t.Run("RewindRetiresAutoAnswers", func(t *testing.T) {
		s := factory(t)
		ctx := journalRun(t, s, "run_j7")
		record := func(id, nodeID, kind string) {
			t.Helper()
			journalWrite(t, ctx, s, &store.Interaction{
				ID: id, RunID: "run_j7", NodeID: nodeID, Kind: kind, RequestedAt: journalInstant,
				Questions: map[string]any{"q1": "?"},
			})
		}
		record("auto", "replayed", store.InteractionKindAutoAnswer)
		record("pause", "replayed", "")
		record("async", "replayed", store.InteractionKindAsync)
		record("await", "replayed", store.InteractionKindAwait)
		record("recovery", "replayed", store.InteractionKindRecovery)
		record("other", "kept", store.InteractionKindAutoAnswer)

		retired := func() map[string]bool {
			t.Helper()
			out := map[string]bool{}
			for _, id := range []string{"auto", "pause", "async", "await", "recovery", "other"} {
				if journalLoad(t, ctx, s, "run_j7", id).RetiredAt != nil {
					out[id] = true
				}
			}
			return out
		}
		nodes := map[string]bool{"replayed": true}
		if _, err := store.RetireInteractions(ctx, s, "run_j7", nodes, false); err != nil {
			t.Fatalf("RetireInteractions: %v", err)
		}
		if got, want := retired(), map[string]bool{"auto": true, "async": true}; !reflect.DeepEqual(got, want) {
			t.Fatalf("retired without blocking pauses = %v, want %v", got, want)
		}
		if _, err := store.RetireInteractions(ctx, s, "run_j7", nodes, true); err != nil {
			t.Fatalf("RetireInteractions(includeBlocking): %v", err)
		}
		if got, want := retired(), map[string]bool{"auto": true, "async": true, "pause": true}; !reflect.DeepEqual(got, want) {
			t.Fatalf("retired with blocking pauses = %v, want %v", got, want)
		}
	})

	t.Run("RewritingARetiredRecordRevivesIt", func(t *testing.T) {
		s := factory(t)
		ctx := journalRun(t, s, "run_j8")
		in := autoAnswerRecord("run_j8", "review", "run_j8_review_auto_8")
		journalWrite(t, ctx, s, in)
		if _, err := store.RetireInteractions(ctx, s, "run_j8", map[string]bool{"review": true}, false); err != nil {
			t.Fatalf("RetireInteractions: %v", err)
		}
		if journalLoad(t, ctx, s, "run_j8", in.ID).RetiredAt == nil {
			t.Fatal("the record was not retired")
		}
		journalWrite(t, ctx, s, in)
		got := journalLoad(t, ctx, s, "run_j8", in.ID)
		if got.RetiredAt != nil {
			t.Fatalf("retired_at = %v after the replacement, want empty", got.RetiredAt)
		}
		requireSameInteraction(t, got, in)
	})

	t.Run("RunsAreIsolated", func(t *testing.T) {
		s := factory(t)
		ctx := journalRun(t, s, "run_j9a")
		journalRun(t, s, "run_j9b")
		a := autoAnswerRecord("run_j9a", "review", "shared_id")
		b := autoAnswerRecord("run_j9b", "review", "shared_id")
		b.Answers = map[string]any{"q1": "release"}
		journalWrite(t, ctx, s, a)
		journalWrite(t, ctx, s, b)
		requireSameInteraction(t, journalLoad(t, ctx, s, "run_j9a", "shared_id"), a)
		requireSameInteraction(t, journalLoad(t, ctx, s, "run_j9b", "shared_id"), b)
	})

	t.Run("ClosedAutoAnswerCannotBeAnswered", func(t *testing.T) {
		s := factory(t)
		ctx := journalRun(t, s, "run_j10")
		in := autoAnswerRecord("run_j10", "review", "run_j10_review_auto_10")
		journalWrite(t, ctx, s, in)
		_, err := store.AnswerInteraction(ctx, s, "run_j10", in.ID, map[string]any{"q1": "overwritten"})
		if !errors.Is(err, store.ErrInteractionAlreadyAnswered) {
			t.Fatalf("answering an auto_answer record = %v, want ErrInteractionAlreadyAnswered", err)
		}
		requireSameInteraction(t, journalLoad(t, ctx, s, "run_j10", in.ID), in)
		pending, err := store.ListPendingAsyncInteractions(ctx, s, "run_j10", "")
		if err != nil {
			t.Fatalf("ListPendingAsyncInteractions: %v", err)
		}
		if len(pending) != 0 {
			t.Fatalf("an auto_answer record is listed as pending: %+v", pending)
		}
	})

	t.Run("DeleteRunRemovesTheRecords", func(t *testing.T) {
		s := factory(t)
		ctx := journalRun(t, s, "run_j11")
		journalRun(t, s, "run_j11_kept")
		journalWrite(t, ctx, s, autoAnswerRecord("run_j11", "review", "answer_11"))
		journalWrite(t, ctx, s, autoAnswerRecord("run_j11_kept", "review", "answer_11"))
		if err := s.DeleteRun(ctx, "run_j11"); err != nil {
			t.Fatalf("DeleteRun: %v", err)
		}
		if in, err := s.LoadInteraction(ctx, "run_j11", "answer_11"); err == nil {
			t.Fatalf("the record survived its run: %+v", in)
		}
		if ids, err := s.ListInteractions(ctx, "run_j11"); err == nil && len(ids) != 0 {
			t.Fatalf("ids of a deleted run = %v", ids)
		}
		journalLoad(t, ctx, s, "run_j11_kept", "answer_11")
	})
}

// requireSameJSON compares two values as their JSON, so that the integer and
// float decodings of the backends count as equal.
func requireSameJSON(t *testing.T, what string, got, want any) {
	t.Helper()
	g, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: marshal got: %v", what, err)
	}
	w, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("%s: marshal want: %v", what, err)
	}
	if string(g) != string(w) {
		t.Fatalf("%s differs:\n got %s\nwant %s", what, g, w)
	}
}

func testCheckpointAutoAnswers(t *testing.T, s store.RunStore) {
	t.Helper()
	const runID = "run_auto_answers"
	ctx := journalRun(t, s, runID)
	carry := func(nodeID, key string) []store.AutoAnswer {
		return []store.AutoAnswer{{
			QuestionKey: strings.Repeat(key, 64),
			NodeID:      nodeID,
			Answers: map[string]any{
				"q1": "main",
				"q2": map[string]any{"files": []any{"a.go", "b.go"}, "count": 2},
			},
			RequestedAt:      journalInstant,
			AnsweredAt:       journalInstant.Add(7 * time.Second),
			AnswererModel:    "anthropic/claude-haiku-4-5",
			AnswerCostUSD:    0.0123,
			ContextLevel:     "digest",
			DegradedReason:   store.DegradedHumanNode,
			HistoryTruncated: true,
		}, {
			QuestionKey: strings.Repeat("f", 64), NodeID: nodeID,
			Answers:     map[string]any{"q1": true},
			RequestedAt: journalInstant, AnsweredAt: journalInstant,
			HistoryUnavailable: true,
		}}
	}
	trunk, branch := carry("review", "a"), carry("work", "b")
	checkpoint := func() *store.Checkpoint {
		return &store.Checkpoint{
			NodeID:      "review",
			AutoAnswers: trunk,
			Parallel: &store.ParallelCheckpoint{
				RouterNodeID: "split",
				Branches: map[string]*store.BranchCheckpoint{
					"branch_split_0": {BranchID: "branch_split_0", StartNodeID: "work", AutoAnswers: branch},
				},
			},
		}
	}
	requireCarry := func(when string) {
		t.Helper()
		r, err := s.LoadRun(ctx, runID)
		if err != nil {
			t.Fatalf("%s: LoadRun: %v", when, err)
		}
		cp := r.Checkpoint
		if cp == nil || cp.Parallel == nil || cp.Parallel.Branches["branch_split_0"] == nil {
			t.Fatalf("%s: checkpoint lost: %+v", when, cp)
		}
		inUTC := func(in []store.AutoAnswer) []store.AutoAnswer {
			out := append([]store.AutoAnswer(nil), in...)
			for i := range out {
				out[i].RequestedAt = out[i].RequestedAt.UTC()
				out[i].AnsweredAt = out[i].AnsweredAt.UTC()
			}
			return out
		}
		requireSameJSON(t, when+": trunk auto_answers", inUTC(cp.AutoAnswers), trunk)
		requireSameJSON(t, when+": branch auto_answers", inUTC(cp.Parallel.Branches["branch_split_0"].AutoAnswers), branch)
	}

	if err := s.SaveCheckpoint(ctx, runID, checkpoint()); err != nil {
		t.Fatalf("SaveCheckpoint: %v", err)
	}
	requireCarry("saved at a boundary")
	// Neither a failure nor a pause drops the carry.
	if err := s.FailRunResumable(ctx, runID, checkpoint(), "the node failed", store.FailureExecutionFailed); err != nil {
		t.Fatalf("FailRunResumable: %v", err)
	}
	requireCarry("node failure")
	if err := s.PauseRun(ctx, runID, checkpoint()); err != nil {
		t.Fatalf("PauseRun: %v", err)
	}
	requireCarry("pause")

	// A checkpoint without the field replaces the carry, and reads as none.
	if err := s.SaveCheckpoint(ctx, runID, &store.Checkpoint{NodeID: "done"}); err != nil {
		t.Fatalf("SaveCheckpoint: %v", err)
	}
	r, err := s.LoadRun(ctx, runID)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if r.Checkpoint == nil || r.Checkpoint.AutoAnswers != nil {
		t.Fatalf("auto_answers = %+v, want none", r.Checkpoint)
	}
}

func testAnswererJournalEvents(t *testing.T, s store.RunStore) {
	t.Helper()
	const runID = "run_journal_events"
	ctx := journalRun(t, s, runID)
	key := strings.Repeat("2", 64)
	events := []store.Event{
		{Type: store.EventInteractionContextDegraded, NodeID: "plan", Data: map[string]any{
			"question_key": key, "chain_depth": 0, "iteration": 0, "iteration_path": "fix=2",
			"context_level": "agent", "degraded_reason": store.DegradedBackendUnsupported, "backend": "codex",
		}},
		{Type: store.EventInteractionAutoAnswered, NodeID: "review", BranchID: "branch_split_0", Data: map[string]any{
			"interaction_id": runID + "_review_auto_2222222222222222", "question_key": key,
			"chain_depth": 0, "iteration": 0,
			"questions":      map[string]any{"q1": "Which branch should the fix target?"},
			"answers":        map[string]any{"q1": "main"},
			"answerer_model": "anthropic/claude-haiku-4-5", "answer_cost_usd": 0.0123,
			"context_level": "digest", "history_truncated": true,
		}},
		{Type: store.EventInteractionLimitExceeded, NodeID: "review", Data: map[string]any{
			"question_key": key, "chain_depth": 1, "iteration": 0,
			"limit": "interaction_max_cost_usd", "limit_value": 0.3, "outcome": "escalated",
			"answerer_model": "anthropic/claude-haiku-4-5", "answer_cost_usd": 0.31, "context_level": "agent",
		}},
		{Type: store.EventAskChannelUnavailable, NodeID: "implement", Data: map[string]any{
			"backend": "codex", "channel_case": "backend_without_sync_ask", "iteration": 0,
		}},
		{Type: store.EventHumanInputRequested, NodeID: "review", Data: map[string]any{
			"interaction_id": runID + "_review", "questions": map[string]any{"q1": "Which credentials may I use?"},
			"escalated_by_answerer": true, "handoff_reason": store.HandoffLimitCost,
			"question_key": key, "chain_depth": 1, "answer_cost_usd": 0.31, "context_level": "agent",
		}},
	}
	for _, e := range events {
		if _, err := s.AppendEvent(ctx, runID, e); err != nil {
			t.Fatalf("AppendEvent %s: %v", e.Type, err)
		}
	}
	got, err := s.LoadEvents(ctx, runID)
	if err != nil {
		t.Fatalf("LoadEvents: %v", err)
	}
	if len(got) != len(events) {
		t.Fatalf("LoadEvents: %d events, want %d", len(got), len(events))
	}
	for i, want := range events {
		e := got[i]
		if e.Type != want.Type || e.NodeID != want.NodeID || e.BranchID != want.BranchID {
			t.Fatalf("event %d = %s/%s/%q, want %s/%s/%q", i, e.Type, e.NodeID, e.BranchID, want.Type, want.NodeID, want.BranchID)
		}
		requireSameJSON(t, string(want.Type)+" data", e.Data, want.Data)
	}
}
