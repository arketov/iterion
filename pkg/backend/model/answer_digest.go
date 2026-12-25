package model

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

// The level digest: the one call of the level none, with the asking node's task
// and the tail of its history added to the user message:
//
//	<node_task> … </node_task>
//	<node_history> … </node_history>
//	<questions> … </questions>
//
// The system prompt, the answer schema and the question map are those of none.
// With neither a task nor a history to add, the message is none's, unwrapped.

const (
	// digestUnknownWindow is the window, in tokens, of an answerer model no
	// catalog knows.
	digestUnknownWindow = 32_000
	// digestReplyReserve is the part of the window left to the reply: the
	// output ceiling a direct call is made with.
	digestReplyReserve = defaultMaxTokens
	// historySeparator stands between two messages, and two sections, of the
	// history block.
	historySeparator = "\n\n"
	unavailableBlock = `<node_history unavailable="true"/>`
)

// NodeTask is the asking node's task as already rendered: a strategy that
// reads it renders nothing of the node's.
type NodeTask struct {
	// System and User are an agent's or a judge's declared prompts as the
	// asking step received them, without what the engine adds around them;
	// User is the serialized input when the node declares no user prompt.
	System string
	User   string
	// Instructions is a human node's instructions as the person would read
	// them.
	Instructions string
	// ServedTools are the registry names of the tools an agent's or a
	// judge's served task offered; nil when none were resolved.
	ServedTools []string
	// ProviderHint is the served task's provider hint: the answerer keeps it
	// while its own model is on the same provider.
	ProviderHint string
}

// askingNodeTask is the NodeTask of a step that asked a question: the
// authored prompts, and what the served task (nil when none was built) gave
// the node.
func askingNodeTask(sess *nodeBuildSession, served *delegate.Task) NodeTask {
	task := NodeTask{System: sess.authorSystem, User: sess.authorUser}
	if served == nil {
		return task
	}
	task.ProviderHint = served.ProviderHint
	for _, td := range served.ToolDefs {
		task.ServedTools = append(task.ServedTools, td.Name)
	}
	return task
}

// WithAnswererModelWindow sets the catalog the answerer reads its model's
// input window from, in tokens; 0 means unknown. The model catalogs otherwise.
func WithAnswererModelWindow(window func(modelSpec string) int) ClawExecutorOption {
	return func(e *ClawExecutor) { e.answererModelWindow = window }
}

// answerDigestKey carries the digest of one answer to the generation.
type answerDigestKey struct{}

// answerDigest is what one answer adds to the questions, and which history
// marks its message earned.
type answerDigest struct {
	// taskBlock is empty when the node has no task to show.
	taskBlock string
	// hasHistory is true for an agent and a judge: a human node's history is
	// its input, which the questions already are.
	hasHistory bool
	// available reports that the asking backend gave the history; messages are
	// its rendered messages, oldest first, masked.
	available bool
	messages  []string
	window    func(modelSpec string) int

	truncated, unavailable bool
}

// newAnswerDigest reads the task and the history of req.
func (e *ClawExecutor) newAnswerDigest(ctx context.Context, req AnswerRequest) *answerDigest {
	d := &answerDigest{window: func(modelSpec string) int { return e.answererWindow(ctx, modelSpec) }}
	if _, human := req.Node.(*ir.HumanNode); human {
		d.taskBlock = taskBlock(e.taskTag("instructions", req.Task.Instructions))
		return d
	}
	d.taskBlock = taskBlock(e.taskTag("system", req.Task.System), e.taskTag("user", req.Task.User))
	d.hasHistory = true
	// The rung below agent without tools has no history of the node either:
	// it is not read, and the message says it is unavailable.
	if req.DegradedReason == store.DegradedBackendUnsupported {
		return d
	}
	history, available := e.questionHistory(req.Session)
	d.available = available
	for _, message := range history {
		d.messages = append(d.messages, e.renderHistoryMessage(message))
	}
	return d
}

// questionHistory asks the adapter of the backend that served the question for
// the node's history.
func (e *ClawExecutor) questionHistory(session AnswerSession) ([]delegate.HistoryMessage, bool) {
	if e.backendRegistry == nil {
		return nil, false
	}
	backend, err := e.backendRegistry.Resolve(session.Backend)
	if err != nil {
		return nil, false
	}
	reader, ok := backend.(delegate.HistoryReader)
	if !ok {
		return nil, false
	}
	return reader.QuestionHistory(session.Conversation, session.PendingToolUseID)
}

// answererWindow is the input window of the answerer's model. A model no
// catalog knows gets digestUnknownWindow, never a failure.
func (e *ClawExecutor) answererWindow(ctx context.Context, modelSpec string) int {
	var window int
	if e.answererModelWindow != nil {
		window = e.answererModelWindow(modelSpec)
	} else {
		window = taskContextWindow(func(name string) string { return envGetenv(ctx, name) }, modelSpec)
	}
	if window <= 0 {
		return digestUnknownWindow
	}
	return window
}

// userMessage is the answerer's user message: questions, which is what the
// level none sends, between the blocks the digest adds. The history gets what
// the window of modelSpec leaves once the reply, the system prompt, the schema
// and the other blocks are counted; the task and the questions are never cut.
func (d *answerDigest) userMessage(modelSpec, system string, schema json.RawMessage, questions string) string {
	shown := questions
	if shown == "" {
		shown = "{}"
	}
	questionsBlock := "<questions>\n" + shown + "\n</questions>"

	var history string
	switch {
	case !d.hasHistory:
	case !d.available:
		history, d.unavailable = unavailableBlock, true
	case len(d.messages) > 0:
		// The block's own tags, at their longest, and the newlines that join
		// the blocks are part of what the history does not get.
		frame := historyBlock(nil, len(d.messages)) + "\n\n"
		fixed := len(system) + len(schema) + len(d.taskBlock) + len(questionsBlock) + len(frame)
		tail, omitted := historyTail(d.messages, d.window(modelSpec)-digestReplyReserve-answerTokens(fixed))
		history, d.truncated = historyBlock(tail, omitted), omitted > 0
	}
	if d.taskBlock == "" && history == "" {
		return questions
	}
	blocks := make([]string, 0, 3)
	for _, block := range []string{d.taskBlock, history, questionsBlock} {
		if block != "" {
			blocks = append(blocks, block)
		}
	}
	return strings.Join(blocks, "\n")
}

// answerTokens over-estimates the tokens of a text of n bytes: three bytes a
// token, rounded up.
func answerTokens(n int) int { return (n + 2) / 3 }

// historyTail is the longest run of whole messages, ending at the last one,
// that fits room tokens, and how many messages before it are left out.
func historyTail(messages []string, room int) (tail []string, omitted int) {
	start := len(messages)
	for start > 0 {
		cost := answerTokens(len(messages[start-1]) + len(historySeparator))
		if cost > room {
			break
		}
		room -= cost
		start--
	}
	return messages[start:], start
}

func historyBlock(tail []string, omitted int) string {
	var b strings.Builder
	b.WriteString("<node_history")
	if omitted > 0 {
		fmt.Fprintf(&b, " omitted_messages=%q", fmt.Sprint(omitted))
	}
	b.WriteString(">\n")
	if len(tail) > 0 {
		b.WriteString(strings.Join(tail, historySeparator))
		b.WriteString("\n")
	}
	b.WriteString("</node_history>")
	return b.String()
}

// taskBlock wraps the non-empty tags of a task; "" when there is none.
func taskBlock(tags ...string) string {
	var b strings.Builder
	for _, tag := range tags {
		b.WriteString(tag)
	}
	if b.Len() == 0 {
		return ""
	}
	return "<node_task>\n" + b.String() + "</node_task>"
}

// taskTag is one inner tag of the task block, "" for a blank text. The text
// takes the model boundary's pass before its block tags are defused: defusing
// first could break a known value apart and hide it from that pass.
func (e *ClawExecutor) taskTag(name, text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return "<" + name + ">\n" + defuseBlockTags(e.secretGuard.RedactForModel(text)) + "\n</" + name + ">\n"
}

var blockTagOpen = regexp.MustCompile(`<(/?(?:node_task|node_history|questions))`)

// defuseBlockTags keeps a text from closing or forging a block of the message.
func defuseBlockTags(s string) string { return blockTagOpen.ReplaceAllString(s, "&lt;$1") }

// renderHistoryMessage writes one message of the history. It is text the
// engine did not render, and it may leave the provider of the node's own model
// for the first time: it takes the pass of persisted text, before it is
// measured.
func (e *ClawExecutor) renderHistoryMessage(message delegate.HistoryMessage) string {
	mask := e.secretGuard.Redact
	sections := make([]string, 0, len(message))
	for _, s := range message {
		var header, body string
		switch s.Kind {
		case delegate.HistoryAssistant:
			header, body = "[assistant]", mask(s.Text)
		case delegate.HistoryToolCall:
			header, body = "[assistant tool_call "+mask(s.Tool)+"]", e.historyToolInput(s.Input)
		case delegate.HistoryToolResult:
			header, body = "[tool_result]", mask(s.Text)
			if s.Failed {
				header = "[tool_result error]"
			}
		default:
			header, body = "[user]", mask(s.Text)
		}
		sections = append(sections, header+"\n"+body)
	}
	return defuseBlockTags(strings.Join(sections, historySeparator))
}

// historyToolInput is a call's input as one line of JSON, masked leaf by leaf
// — an encoded string can hide a value from the pass — then as a whole, where
// a field's name tells what its value is.
func (e *ClawExecutor) historyToolInput(input map[string]any) string {
	if input == nil {
		return "{}"
	}
	raw, err := json.Marshal(e.secretGuard.RedactMap(input))
	if err != nil {
		return "{}"
	}
	return e.secretGuard.Redact(string(raw))
}
