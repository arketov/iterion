package delegate

import "encoding/json"

// HistoryReader is the optional capability of a backend whose question carries
// the asking node's conversation: it reads that snapshot for the answerer of
// an llm / llm_or_human interaction. A backend without it has no history to
// give.
type HistoryReader interface {
	// QuestionHistory returns the node's messages before the question, oldest
	// first. conversation is the snapshot the question carried and
	// pendingToolUseID names the unanswered call that asked it, which is not
	// part of the history. ok is false when there is no source: no snapshot,
	// or one that cannot be read.
	QuestionHistory(conversation json.RawMessage, pendingToolUseID string) (history []HistoryMessage, ok bool)
}

// HistoryMessage is one message of a node's history; it has at least one
// section.
type HistoryMessage []HistorySection

// HistorySectionKind is what one section of a history message holds.
type HistorySectionKind int

const (
	HistoryUser HistorySectionKind = iota
	HistoryAssistant
	HistoryToolCall
	HistoryToolResult
)

// HistorySection is one part of a history message.
type HistorySection struct {
	Kind HistorySectionKind
	// Text is the text of a user, assistant or tool-result section.
	Text string
	// Tool and Input describe a tool call.
	Tool  string
	Input map[string]any
	// Failed marks the result of a call that ended in an error.
	Failed bool
}
