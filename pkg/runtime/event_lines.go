package runtime

import (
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
}
