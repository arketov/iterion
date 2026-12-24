package mongo

import (
	"os"
	"slices"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/arketov/iterion/pkg/internal/mongotest"
	"github.com/arketov/iterion/pkg/store"
)

var answererBSONKeys = []string{
	"question_key", "chain_depth", "answered_by", "answerer_model", "answer_cost_usd",
	"context_level", "degraded_reason", "history_truncated", "history_unavailable", "handoff_reason",
}

// The interaction document carries the answerer fields under their JSON names,
// and a record without them gains no key.
func TestInteractionDocument_AnswererFieldNames(t *testing.T) {
	full := &store.Interaction{
		ID: "i", RunID: "r", QuestionKey: "k", ChainDepth: 1, AnsweredBy: store.AnsweredByHuman,
		AnswererModel: "m", AnswerCostUSD: 0.5, ContextLevel: "agent", DegradedReason: store.DegradedHumanNode,
		HistoryTruncated: true, HistoryUnavailable: true, HandoffReason: store.HandoffAnswererFailed,
	}
	for name, format := range map[string]store.ValueFormat{"legacy": store.LegacyValueFormat, "exact": store.ExactValueFormat} {
		doc, err := valueRecordDocument(t.Context(), format, store.ExactInteraction, full)
		if err != nil {
			t.Fatal(name, err)
		}
		for _, key := range answererBSONKeys {
			if _, ok := doc[key]; !ok {
				t.Errorf("%s: document lacks %q", name, key)
			}
		}
		doc, err = valueRecordDocument(t.Context(), format, store.ExactInteraction, &store.Interaction{ID: "i", RunID: "r"})
		if err != nil {
			t.Fatal(name, err)
		}
		for _, key := range answererBSONKeys {
			if _, ok := doc[key]; ok {
				t.Errorf("%s: a record without an answerer carries %q", name, key)
			}
		}
	}
}

func TestInteractionDocument_OldShapeDecodes(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)
	raw, err := bson.Marshal(bson.D{
		{Key: "_id", Value: bson.D{{Key: "run_id", Value: "r"}, {Key: "interaction_id", Value: "i"}}},
		{Key: "interaction_id", Value: "i"},
		{Key: "run_id", Value: "r"},
		{Key: "node_id", Value: "gate"},
		{Key: "requested_at", Value: at},
		{Key: "questions", Value: bson.D{{Key: "approved", Value: "Ship?"}}},
		{Key: "tenant_id", Value: "t"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got store.Interaction
	if err := decodeValueBSON(t.Context(), store.LegacyValueFormat, store.ExactInteraction, raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.NodeID != "gate" || got.Questions["approved"] != "Ship?" || !got.RequestedAt.Equal(at) {
		t.Fatalf("old record decoded as %+v", got)
	}
	if got.QuestionKey != "" || got.AnsweredBy != "" || got.ChainDepth != 0 || got.AnswerCostUSD != 0 || got.HandoffReason != "" {
		t.Fatalf("answerer fields appeared from nothing: %+v", got)
	}
}

// The answerer journal adds no index: a record is read by its _id.
func TestInteractionIndexesAreUnchanged(t *testing.T) {
	uri := os.Getenv("ITERION_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("ITERION_TEST_MONGO_URI not set")
	}
	ctx, cancel := mongotest.Ctx(t)
	defer cancel()
	s, err := New(ctx, Config{URI: uri, Database: "iterion_conformance_" + bsonNonce(t), Blob: newInMemoryBlob(), RunFilesScratchDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		drop, dropCancel := mongotest.TeardownCtx()
		defer dropCancel()
		_ = s.db.Drop(drop)
		_ = s.Close(drop)
	})
	specs, err := s.db.Collection(colInteractions).Indexes().ListSpecifications(ctx)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(specs))
	for _, spec := range specs {
		names = append(names, spec.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"_id_", "run_id"}) {
		t.Fatalf("interactions indexes = %v, want [_id_ run_id]", names)
	}
}
