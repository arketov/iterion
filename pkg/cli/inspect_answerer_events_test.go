package cli

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/store"
)

// The event log of inspect lists every answerer event by its type and node, as
// text and as JSON.
func TestInspectEvents_ListsTheAnswererEventsByTypeAndNode(t *testing.T) {
	dir := t.TempDir()
	s, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.CreateRun(ctx, "r", "wf", nil); err != nil {
		t.Fatal(err)
	}
	written := []store.Event{
		{Type: store.EventInteractionAutoAnswered, NodeID: "auto_node"},
		{Type: store.EventInteractionContextDegraded, NodeID: "degraded_node"},
		{Type: store.EventInteractionLimitExceeded, NodeID: "limit_node"},
		{Type: store.EventAskChannelUnavailable, NodeID: "channel_node"},
		{Type: store.EventHumanInputRequested, NodeID: "handoff_node", Data: map[string]any{"escalated_by_answerer": true}},
	}
	var want []string
	for _, event := range written {
		if _, err := s.AppendEvent(ctx, "r", event); err != nil {
			t.Fatal(err)
		}
		want = append(want, string(event.Type)+" "+event.NodeID)
	}

	text := inspectOutput(t, OutputHuman, InspectOptions{RunID: "r", StoreDir: dir, Events: true})
	var rows []string
	for _, line := range strings.Split(text, "\n") {
		if fields := strings.Fields(line); len(fields) >= 3 && strings.HasSuffix(fields[2], "_node") {
			rows = append(rows, fields[1]+" "+fields[2])
		}
	}
	if !slices.Equal(rows, want) {
		t.Errorf("text rows = %v, want %v\n%s", rows, want, text)
	}

	out := inspectOutput(t, OutputJSON, InspectOptions{RunID: "r", StoreDir: dir, Events: true})
	var report struct {
		Events []*store.Event `json:"events"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode %s: %v", out, err)
	}
	var listed []string
	for _, event := range report.Events {
		listed = append(listed, string(event.Type)+" "+event.NodeID)
	}
	if !slices.Equal(listed, want) {
		t.Errorf("json events = %v, want %v", listed, want)
	}
}
