// Package answererstand is the offline stand of the llm / llm_or_human
// answerer's tests: a model provider that records every request and answers by
// the requested schema, a claw executor and an engine wired to it, and the
// scenarios of the level-none request matrix.
package answererstand

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"github.com/arketov/iterion/pkg/claw/pkg/api"
)

// ModelSpec is the model the stand's provider serves. It has no price.
const ModelSpec = "test/test-model"

// Provider is the fake model provider. Every request is recorded; the reply is
// the structured object the request's schema asks for.
type Provider struct {
	// Reply, when set, replaces the default answer of the n-th request
	// (from 1). fields maps each property of the requested schema to its JSON
	// type. An error fails the call before anything is served.
	Reply func(n int, fields map[string]string) (map[string]any, error)
	// InputTokens is what each reply bills as input; 10 when zero.
	InputTokens int

	mu       sync.Mutex
	requests []api.CreateMessageRequest
}

// Requests returns the requests received so far.
func (p *Provider) Requests() []api.CreateMessageRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]api.CreateMessageRequest(nil), p.requests...)
}

// StreamResponse implements api.APIClient.
func (p *Provider) StreamResponse(_ context.Context, req api.CreateMessageRequest) (<-chan api.StreamEvent, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	n := len(p.requests)
	p.mu.Unlock()

	if len(req.Tools) == 0 {
		return nil, fmt.Errorf("answererstand: request %d carries no schema tool", n)
	}
	fields := map[string]string{}
	for name, prop := range req.Tools[0].InputSchema.Properties {
		fields[name] = prop.Type
	}
	reply := DefaultReply(fields)
	if p.Reply != nil {
		scripted, err := p.Reply(n, fields)
		if err != nil {
			return nil, err
		}
		reply = scripted
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		return nil, err
	}
	input := p.InputTokens
	if input == 0 {
		input = 10
	}
	events := []api.StreamEvent{
		{Type: api.EventMessageStart, InputTokens: input},
		{Type: api.EventContentBlockStart, ContentBlock: api.ContentBlockInfo{Type: "tool_use", ID: "answer", Name: req.Tools[0].Name}},
		{Type: api.EventContentBlockDelta, Delta: api.Delta{Type: "input_json_delta", PartialJSON: string(raw)}},
		{Type: api.EventContentBlockStop},
		{Type: api.EventMessageDelta, StopReason: "tool_use", Usage: api.UsageDelta{Reported: true, OutputTokens: 5}},
		{Type: api.EventMessageStop},
	}
	ch := make(chan api.StreamEvent, len(events))
	for _, ev := range events {
		ch <- ev
	}
	close(ch)
	return ch, nil
}

// DefaultReply answers every string property with "answer to <name>", every
// boolean with false and anything else with zero.
func DefaultReply(fields map[string]string) map[string]any {
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make(map[string]any, len(names))
	for _, name := range names {
		switch fields[name] {
		case "string":
			out[name] = "answer to " + name
		case "boolean":
			out[name] = false
		default:
			out[name] = 0
		}
	}
	return out
}
