package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
	"github.com/arketov/iterion/pkg/store"
)

// The answerer's fork on claw: a temporary conversation in the backend's own
// session store, under a key no node and no slot holds. The asking node's
// session is never read or written — the history is the snapshot the question
// carries, which every claw node that asked through ask_user has, whether or
// not it declares `session: persist`.

var _ delegate.AnswerForker = (*ClawBackend)(nil)

var errNoTranscript = errors.New("claw: the question carries no readable conversation")

// AssessFork implements delegate.AnswerForker: no_transcript for a question
// without a snapshot (the JSON fallback protocol), with an unreadable one, or —
// sandboxed — with one the channel cannot carry even compacted.
func (b *ClawBackend) AssessFork(src delegate.ForkSource) string {
	if _, err := forkedConversation(src); err != nil {
		return store.DegradedNoTranscript
	}
	return ""
}

// ForkConversation implements delegate.AnswerForker.
func (b *ClawBackend) ForkConversation(ctx context.Context, sessionKey string, src delegate.ForkSource) (func(), error) {
	messages, err := forkedConversation(src)
	if err != nil {
		return nil, err
	}
	runID, sessions := runtimeContextFrom(ctx)
	if runID == "" || sessions == nil || sessionKey == "" {
		return nil, errors.New("claw: fork a conversation: no session store for the run")
	}
	sessions.save(runID, sessionKey, messages)
	return func() { sessions.evict(runID, sessionKey) }, nil
}

// forkedConversation is the history the answerer starts from: the snapshot with
// the unanswered call that asked, every other call or result without its pair,
// the provider's own blocks and the step accounting taken out, then masked.
// Sandboxed, it is also bounded as a slot's history is for the crossing.
func forkedConversation(src delegate.ForkSource) ([]api.Message, error) {
	if len(src.Conversation) == 0 {
		return nil, errNoTranscript
	}
	var messages []api.Message
	dec := json.NewDecoder(bytes.NewReader(src.Conversation))
	// A tool input's numbers are replayed as the model wrote them.
	dec.UseNumber()
	if err := dec.Decode(&messages); err != nil {
		return nil, errNoTranscript
	}
	for i := range messages {
		messages[i].Content = slices.DeleteFunc(messages[i].Content, func(block api.ContentBlock) bool {
			switch block.Type {
			case "text", "image", "tool_result":
				return false
			case "tool_use":
				return src.PendingToolUseID != "" && block.ID == src.PendingToolUseID
			}
			return true
		})
	}
	messages = slices.DeleteFunc(messages, func(m api.Message) bool { return len(m.Content) == 0 })
	messages, _ = sanitizeToolPairs(messages, nil, true)
	messages = withoutFoldRecord(messages)
	if len(messages) == 0 {
		return nil, errNoTranscript
	}
	for i := range messages {
		for j := range messages[i].Content {
			maskForkedBlock(&messages[i].Content[j], src)
		}
	}
	if src.Sandboxed {
		raw, err := json.Marshal(messages)
		if err != nil {
			return nil, errNoTranscript
		}
		bounded, reduced, err := constrainSessionSnapshotForWire(raw)
		if err != nil {
			return nil, errNoTranscript
		}
		if reduced {
			messages = nil
			if err := json.Unmarshal(bounded, &messages); err != nil {
				return nil, errNoTranscript
			}
			messages = withoutFoldRecord(messages)
		}
	}
	return messages, nil
}

// maskForkedBlock passes the text a block carries through the source's masks.
// An input is masked leaf by leaf — an encoded string can hide a value from
// the pass — then as a whole, where a field's name tells what its value is.
func maskForkedBlock(block *api.ContentBlock, src delegate.ForkSource) {
	if src.MaskText != nil && block.Text != "" {
		block.Text = src.MaskText(block.Text)
	}
	for i := range block.Content {
		maskForkedBlock(&block.Content[i], src)
	}
	if block.Input == nil {
		return
	}
	if src.MaskInput != nil {
		block.Input = src.MaskInput(block.Input)
	}
	if src.MaskText == nil {
		return
	}
	raw, err := json.Marshal(block.Input)
	if err != nil {
		block.Input = map[string]any{}
		return
	}
	masked := src.MaskText(string(raw))
	if masked == string(raw) {
		return
	}
	var input map[string]any
	dec := json.NewDecoder(bytes.NewReader([]byte(masked)))
	dec.UseNumber()
	if err := dec.Decode(&input); err != nil {
		// The pass cut across the JSON: the call keeps its name, and its
		// input is shown as the masked text.
		block.Input = map[string]any{"masked_input": masked}
		return
	}
	block.Input = input
}
