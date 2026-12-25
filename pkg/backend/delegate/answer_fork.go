package delegate

import (
	"context"
	"encoding/json"
)

// ForkSource is the conversation a question was asked from, as the answerer's
// fork reads it.
type ForkSource struct {
	// Conversation is the snapshot the question carries, in the backend's own
	// format, and PendingToolUseID the call in it that asked.
	Conversation     json.RawMessage
	PendingToolUseID string
	// Sandboxed marks a fork whose history crosses into the run's sandbox with
	// the answerer's task.
	Sandboxed bool
	// MaskText and MaskInput are the pass of persisted text the history takes
	// before the answerer's model reads it.
	MaskText  func(string) string
	MaskInput func(map[string]any) map[string]any
}

// AnswerForker is the optional interface of a backend whose registry row
// offers the answerer at interaction_context agent: it forks the asking node's
// conversation for the answerer's task. The answerer's other terms — tools,
// prompts, ceilings, result — travel on the Task it is then executed with.
type AnswerForker interface {
	// AssessFork reports why the conversation cannot be forked, as a value of
	// the interaction record's degraded_reason; "" when it can. It calls no
	// model, writes nothing and answers the same for the same source.
	AssessFork(src ForkSource) string
	// ForkConversation makes a copy of the conversation the history of the
	// tasks executed under ctx with SessionSlot sessionKey, leaving the source
	// and the asking node's session as they were. release deletes the copy and
	// whatever those tasks added to it.
	ForkConversation(ctx context.Context, sessionKey string, src ForkSource) (release func(), err error)
}
