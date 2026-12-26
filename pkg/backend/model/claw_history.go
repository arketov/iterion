package model

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
)

var _ delegate.HistoryReader = (*ClawBackend)(nil)

// omittedImage stands for an image of the history, which the answerer is not
// sent.
const omittedImage = "[image omitted]"

// QuestionHistory implements delegate.HistoryReader from the conversation a
// claw question carries: the messages as the tool loop held them, compaction
// already applied. Only that snapshot is read — never a session file or the
// stored session of a `session: persist` node.
func (b *ClawBackend) QuestionHistory(conversation json.RawMessage, pendingToolUseID string) ([]delegate.HistoryMessage, bool) {
	if len(conversation) == 0 {
		return nil, false
	}
	var messages []api.Message
	dec := json.NewDecoder(bytes.NewReader(conversation))
	// A tool input's numbers are shown as the model wrote them.
	dec.UseNumber()
	if err := dec.Decode(&messages); err != nil || messages == nil {
		return nil, false
	}
	history := make([]delegate.HistoryMessage, 0, len(messages))
	for _, m := range messages {
		if sections := historySections(m, pendingToolUseID); len(sections) > 0 {
			history = append(history, sections)
		}
	}
	return history, true
}

// historySections reads one message. Thinking and provider-specific blocks are
// dropped, as is the unanswered call that asked the question.
func historySections(m api.Message, pendingToolUseID string) delegate.HistoryMessage {
	speaker := delegate.HistoryUser
	if m.Role == "assistant" {
		speaker = delegate.HistoryAssistant
	}
	var out delegate.HistoryMessage
	for _, block := range m.Content {
		switch block.Type {
		case "text":
			if strings.TrimSpace(block.Text) != "" {
				out = append(out, delegate.HistorySection{Kind: speaker, Text: block.Text})
			}
		case "image":
			out = append(out, delegate.HistorySection{Kind: speaker, Text: omittedImage})
		case "tool_use":
			if pendingToolUseID != "" && block.ID == pendingToolUseID {
				continue
			}
			out = append(out, delegate.HistorySection{Kind: delegate.HistoryToolCall, Tool: block.Name, Input: block.Input})
		case "tool_result":
			out = append(out, delegate.HistorySection{Kind: delegate.HistoryToolResult, Text: historyResultText(block), Failed: block.IsError})
		}
	}
	return out
}

func historyResultText(result api.ContentBlock) string {
	var parts []string
	for _, block := range result.Content {
		switch block.Type {
		case "text":
			parts = append(parts, block.Text)
		case "image":
			parts = append(parts, omittedImage)
		}
	}
	if len(parts) == 0 {
		return result.Text
	}
	return strings.Join(parts, "\n")
}
