package answererstand

import (
	"encoding/json"
	"sync/atomic"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
)

// HistoryBackend is the fake backend with claw's own reader of the question's
// conversation, counting its reads.
type HistoryBackend struct {
	*answeringBackend
	reads atomic.Int32
}

// QuestionHistory implements delegate.HistoryReader.
func (h *HistoryBackend) QuestionHistory(conversation json.RawMessage, pendingToolUseID string) ([]delegate.HistoryMessage, bool) {
	h.reads.Add(1)
	return (&model.ClawBackend{}).QuestionHistory(conversation, pendingToolUseID)
}

// Reads is the number of histories asked for.
func (h *HistoryBackend) Reads() int { return int(h.reads.Load()) }

// WithHistory makes the rig's claw backend read the question's conversation as
// claw does.
func (r *Rig) WithHistory() *HistoryBackend {
	h := &HistoryBackend{answeringBackend: r.answering(r.models())}
	registry := delegate.NewRegistry()
	registry.Register(delegate.BackendClaw, h)
	registry.Register(delegate.BackendClaudeCode, r.Backend)
	r.ExecutorOptions = append(r.ExecutorOptions, model.WithBackendRegistry(registry))
	return h
}

// PendingAskID names the unanswered ask_user call of Conversation.
const PendingAskID = "toolu_ask"

// Conversation is the snapshot a claw question carries: messages, then the
// assistant's unanswered ask_user call.
func Conversation(messages ...api.Message) json.RawMessage {
	ask := api.Message{Role: "assistant", Content: []api.ContentBlock{
		{Type: "tool_use", ID: PendingAskID, Name: "ask_user", Input: map[string]any{"question": "which database?"}},
	}}
	raw, err := json.Marshal(append(append([]api.Message(nil), messages...), ask))
	if err != nil {
		panic(err)
	}
	return raw
}

// Said is a message of one text block.
func Said(role, text string) api.Message {
	return api.Message{Role: role, Content: []api.ContentBlock{{Type: "text", Text: text}}}
}

// AskWith is Ask with the conversation the question was asked from.
func AskWith(questions map[string]any, conversation json.RawMessage) delegate.Result {
	result := Ask(questions)
	result.PendingConversation, result.PendingToolUseID = conversation, PendingAskID
	return result
}
