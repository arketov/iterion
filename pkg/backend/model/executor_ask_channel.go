package model

import (
	"context"
	"strings"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/dsl/ir"
)

// AskChannelSink takes the announcement that a node's route runs without the
// native ask_user channel. The engine installs one on the context of each node
// execution: it knows the visit, so it keeps one announcement per visit and
// backend. An error means nothing was recorded.
type AskChannelSink func(backend string, channelCase delegate.AskChannelCase) error

type askChannelSinkKey struct{}

// WithAskChannelSink returns ctx carrying the node execution's sink.
func WithAskChannelSink(ctx context.Context, sink AskChannelSink) context.Context {
	return context.WithValue(ctx, askChannelSinkKey{}, sink)
}

// checkAskChannel is the one check of the ask_user channel, run as a route's
// task is assembled, before its backend starts. For an agent or judge on
// interaction llm / llm_or_human whose route has no channel it announces the
// fact, then refuses the node when its own prompt names ask_user and
// on_ask_channel_missing is not warn.
func (e *ClawExecutor) checkAskChannel(ctx context.Context, node ir.Node, f backendFields, task delegate.Task, backendName, systemText string, input map[string]any, td *TemplateData) error {
	if f.interaction != ir.InteractionLLM && f.interaction != ir.InteractionLLMOrHuman {
		return nil
	}
	missing, _ := delegate.ResolveTaskAskChannel(backendName, task)
	if missing == delegate.AskChannelAvailable {
		return nil
	}
	e.announceAskChannel(ctx, f.id, backendName, missing)

	where := e.askUserNamedIn(f, systemText, input, td)
	if where == "" {
		return nil
	}
	wf := e.workflow
	if wf == nil {
		wf = &ir.Workflow{}
	}
	if wf.AnswererSettings(node).OnAskChannelMissing == ir.AskChannelWarn {
		return nil
	}
	return delegate.RefuseAskChannel(f.id, backendName, missing, where)
}

// announceAskChannel hands the fact to the engine's sink. Without one, or when
// the sink records nothing, the Warn line is written here.
func (e *ClawExecutor) announceAskChannel(ctx context.Context, nodeID, backendName string, missing delegate.AskChannelCase) {
	sink, _ := ctx.Value(askChannelSinkKey{}).(AskChannelSink)
	if sink != nil {
		err := sink(backendName, missing)
		if err == nil {
			return
		}
		if e.logger != nil {
			e.logger.Warn("[%s] the ask_channel_unavailable event was not recorded: %v", nodeID, err)
		}
	}
	if e.logger != nil {
		e.logger.Warn("%s", delegate.AskChannelUnavailableLine(nodeID, backendName, missing))
	}
}

// askUserNamedIn names the prompts of the author that mention ask_user, ""
// when none does. It reads the rendered declared system and user prompts only:
// what the engine adds around them (protocol, prior-answer reminder, expanded
// workspace command, serialized input of a node with no user prompt) is not
// the author's instruction.
func (e *ClawExecutor) askUserNamedIn(f backendFields, systemText string, input map[string]any, td *TemplateData) string {
	const tool = "ask_user"
	system := strings.Contains(systemText, tool)
	user := false
	if p, ok := e.prompts[f.userPrompt]; ok {
		user = strings.Contains(e.resolveTemplate(p.Body, input, td), tool)
	}
	switch {
	case system && user:
		return "system and user prompts"
	case system:
		return "system prompt"
	case user:
		return "user prompt"
	}
	return ""
}
