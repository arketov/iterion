package usernotify

import (
	"context"
	"reflect"
	"testing"

	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/trigger"
)

// A pause that hands a question to a person notifies as an ordinary pause with
// the same questions: the attempt on its record reaches no line of the message.
func TestDispatcherEscalationPause_NotifiesAsAnOrdinaryPause(t *testing.T) {
	notify := func(t *testing.T, questions map[string]any, attempt func(*store.Interaction)) Notification {
		t.Helper()
		ctx := context.Background()
		st, err := store.New(t.TempDir())
		if err != nil {
			t.Fatalf("store.New: %v", err)
		}
		r, err := st.CreateRun(ctx, "run-esc", "wf", nil)
		if err != nil {
			t.Fatalf("CreateRun: %v", err)
		}
		r.TenantID, r.OwnerID, r.Name = "team-1", "owner-1", "Review release"
		if err := st.SaveRun(ctx, r); err != nil {
			t.Fatalf("SaveRun: %v", err)
		}
		interaction := &store.Interaction{ID: "run-esc_ask", RunID: "run-esc", NodeID: "ask", Questions: questions}
		if attempt != nil {
			attempt(interaction)
		}
		if err := st.WriteInteraction(ctx, interaction); err != nil {
			t.Fatalf("WriteInteraction: %v", err)
		}
		if err := st.PauseRun(ctx, "run-esc", &store.Checkpoint{NodeID: "ask", InteractionID: interaction.ID}); err != nil {
			t.Fatalf("PauseRun: %v", err)
		}
		sink := &captureSink{name: "capture"}
		d := NewDispatcher(st, NewMemPrefsStore(), NewMemSentStore(), "https://iterion.example/", nil, sink)
		ev := trigger.BuildRunOutcome(ctx, st, "run-esc", runtime.ErrRunPaused)
		if err := d.Handle(ctx, ev); err != nil {
			t.Fatalf("Handle: %v", err)
		}
		return sink.last(t)
	}
	escalated := func(i *store.Interaction) {
		i.QuestionKey, i.ChainDepth = "k", 1
		i.AnsweredBy, i.HandoffReason = store.AnsweredByHuman, store.HandoffLimitCost
		i.AnswererModel, i.AnswerCostUSD = "test/test-model", 0.6
		i.ContextLevel, i.DegradedReason = "agent", "session_lost"
		i.HistoryTruncated, i.HistoryUnavailable = true, true
	}
	for name, questions := range map[string]map[string]any{
		"with authored instructions": {"instructions": "Please approve the release notes before shipping."},
		"a question asked mid-step":  {"ask_user": "Which database?"},
	} {
		t.Run(name, func(t *testing.T) {
			want, got := notify(t, questions, nil), notify(t, questions, escalated)
			if got.Title != want.Title || got.Body != want.Body {
				t.Errorf("escalation reads %q / %q, ordinary %q / %q", got.Title, got.Body, want.Title, want.Body)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("notifications differ:\n%+v\n%+v", want, got)
			}
		})
	}
}
