package runtime_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
)

// Another replica holds no session of the node: an agent answerer on claw reads
// the history from the question itself, and nothing is lowered.
func TestAnswererAgent_AnotherReplicaReadsTheHistoryFromTheQuestion(t *testing.T) {
	bot := agentBot(agentMode("llm_or_human", "interaction_context: agent", "tools: [read_file]"))
	asks := func(q map[string]any, reply string) func(int, delegate.Task) (delegate.Result, error) {
		return func(n int, _ delegate.Task) (delegate.Result, error) {
			if n == 1 {
				return answererstand.AskWith(q, answererstand.Conversation(
					answererstand.Said("user", "Work."),
					answererstand.Said("assistant", reply),
				)), nil
			}
			return answererstand.Success(), nil
		}
	}

	first := newAnswerRig(t, bot)
	first.Backend.Script = asks(question, "FIRST-REPLY")
	first.provider.Reply = func(int, map[string]string) (map[string]any, error) {
		return map[string]any{delegate.AskUserQuestionKey: "", "needs_human_input": true}, nil
	}
	if err := first.run(); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want the question handed to a person", err)
	}

	provider := &answererstand.Provider{}
	rig, err := answererstand.NewRig(bot, first.Dir(), provider)
	if err != nil {
		t.Fatal(err)
	}
	second := &answerRig{Rig: rig, t: t, provider: provider}
	logger := iterlog.NewWithFormat(iterlog.LevelInfo, &second.console, iterlog.FormatJSON)
	second.EngineOptions = []runtime.EngineOption{runtime.WithLogger(logger)}
	second.Backend.Script = asks(map[string]any{delegate.AskUserQuestionKey: "which port?"}, "SECOND-REPLY")
	if err := second.Engine().Resume(context.Background(), "run", map[string]any{delegate.AskUserQuestionKey: "postgres"}); err != nil {
		t.Fatalf("resume: %v", err)
	}

	requests := provider.Requests()
	if len(requests) == 0 {
		t.Fatal("the answerer of the second replica was not called")
	}
	var history []string
	for _, message := range requests[0].Messages {
		for _, block := range message.Content {
			history = append(history, block.Text)
		}
	}
	if !slices.ContainsFunc(history, func(text string) bool { return strings.Contains(text, "SECOND-REPLY") }) {
		t.Errorf("the answerer did not read the node's history: %q", history)
	}
	if got := len(second.events(store.EventInteractionContextDegraded)); got != 0 {
		t.Errorf("degraded events = %d", got)
	}
	answered := second.one(store.EventInteractionAutoAnswered)
	if answered.Data["context_level"] != "agent" || answered.Data["degraded_reason"] != nil {
		t.Errorf("auto-answer = %v", answered.Data)
	}
	// The answerer's copy of the conversation is kept nowhere.
	if text := storedText(t, first.Dir()); strings.Contains(text, "worker_interaction#") {
		t.Error("the answerer's session key reached the store")
	}
}
