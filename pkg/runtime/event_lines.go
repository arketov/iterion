package runtime

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/arketov/iterion/pkg/backend/delegate"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/store"
)

// eventLine is the console line of one event type. text reads the event's
// redacted data only; a field that is absent or of another type is left out of
// the line, so a line never stops a run.
type eventLine struct {
	level iterlog.Level
	icon  string
	// text renders the line; prefix is "<branch>/<node>" inside a branch and
	// "<node>" outside one.
	text func(prefix string, data map[string]any) string
}

// eventLines is the event-to-console-line table logEvent reads first: a new
// event's line is a row here.
var eventLines = map[store.EventType]eventLine{
	store.EventAskChannelUnavailable: {level: iterlog.LevelWarn, icon: "⚠️ ", text: func(prefix string, data map[string]any) string {
		backend, _ := data["backend"].(string)
		channelCase, _ := data["channel_case"].(string)
		return delegate.AskChannelUnavailableLine(prefix, backend, delegate.AskChannelCase(channelCase))
	}},
	store.EventInteractionAutoAnswered:    {level: iterlog.LevelInfo, icon: "🤖 ", text: autoAnsweredLine},
	store.EventInteractionContextDegraded: {level: iterlog.LevelWarn, icon: "⚠️ ", text: contextDegradedLine},
	store.EventInteractionLimitExceeded:   {level: iterlog.LevelWarn, icon: "⚠️ ", text: limitExceededLine},
}

// contextDegradedLine names the node, the level the answerer was lowered from,
// why, and the backend when the node has one.
func contextDegradedLine(prefix string, data map[string]any) string {
	line := "Answerer context degraded: " + prefix
	if level, ok := data["context_level"].(string); ok && level != "" {
		line += ": " + level + " → digest"
	}
	var details []string
	if reason, ok := data["degraded_reason"].(string); ok && reason != "" {
		details = append(details, "reason "+reason)
	}
	if backend, ok := data["backend"].(string); ok && backend != "" {
		details = append(details, "backend "+backend)
	}
	if len(details) > 0 {
		line += " (" + strings.Join(details, ", ") + ")"
	}
	return line
}

// limitExceededLine names the node, the ceiling and what follows.
func limitExceededLine(prefix string, data map[string]any) string {
	line := "Interaction limit exceeded: " + prefix
	if limit, ok := data["limit"].(string); ok && limit != "" {
		line += ": " + limit
		switch v := data["limit_value"].(type) {
		case int:
			line += "=" + strconv.Itoa(v)
		case float64:
			line += "=" + strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	switch data["outcome"] {
	case "escalated":
		line += "; question handed to human"
	case "node_failed":
		line += "; node fails"
	}
	return line
}

// humanInputLine is the line of a human_input_requested. It names the node
// alone, never the branch; an answerer's hand-over adds the mark and what the
// attempt says.
func humanInputLine(nodeID string, data map[string]any) string {
	line := "Human input requested: " + nodeID
	if escalated, _ := data["escalated_by_answerer"].(bool); !escalated {
		return line
	}
	line += ": handed to human"
	var details []string
	if mdl, ok := data["answerer_model"].(string); ok && mdl != "" {
		details = append(details, "model "+mdl)
	}
	if level, ok := data["context_level"].(string); ok && level != "" {
		details = append(details, "context "+level)
	}
	if usd, ok := data["answer_cost_usd"].(float64); ok {
		details = append(details, fmt.Sprintf("$%.4f", usd))
	}
	if reason, ok := data["handoff_reason"].(string); ok && reason != "" {
		details = append(details, "reason "+reason)
	}
	if len(details) > 0 {
		line += " (" + strings.Join(details, ", ") + ")"
	}
	return line
}

// autoAnsweredLine names the node, the answerer's model, the context level
// and the cost; the questions and answers stay in the event.
func autoAnsweredLine(prefix string, data map[string]any) string {
	line := "Auto-answered: " + prefix + ": answered"
	if mdl, ok := data["answerer_model"].(string); ok && mdl != "" {
		line += " by model " + mdl
	}
	var details []string
	if level, ok := data["context_level"].(string); ok && level != "" {
		details = append(details, "context "+level)
	}
	if usd, ok := data["answer_cost_usd"].(float64); ok {
		details = append(details, fmt.Sprintf("$%.4f", usd))
	}
	if len(details) > 0 {
		line += " (" + strings.Join(details, ", ") + ")"
	}
	return line
}
