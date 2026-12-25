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

// SchemaTool is the name of the tool a forced structured request carries.
const SchemaTool = "structured_output"

// Step is one scripted turn of a tool loop: tool calls, else a text that ends
// the loop.
type Step struct {
	Text  string
	Calls []Call
}

// Call is one tool call of a Step.
type Call struct {
	Name  string
	Input map[string]any
}

// Provider is the fake model provider. Every request is recorded; the reply is
// the structured object the request's schema asks for, or, to a tool loop's
// request, the turn Loop scripts.
type Provider struct {
	// Reply, when set, replaces the default answer of the n-th request
	// (from 1). fields maps each property of the requested schema to its JSON
	// type. An error fails the call before anything is served.
	Reply func(n int, fields map[string]string) (map[string]any, error)
	// InputTokens is what each reply bills as input; 10 when zero.
	InputTokens int
	// Loop, when set, answers the n-th request (from 1) when it is a tool
	// loop's: one offering tools rather than the schema tool alone. Unset, the
	// loop ends on its first turn with a text. An error fails the call.
	Loop func(n int, req api.CreateMessageRequest) (Step, error)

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
	input := p.InputTokens
	if input == 0 {
		input = 10
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != SchemaTool {
		step := Step{Text: "ready"}
		if p.Loop != nil {
			scripted, err := p.Loop(n, req)
			if err != nil {
				return nil, err
			}
			step = scripted
		}
		return stream(input, step.events(n)), nil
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
	return stream(input, []api.StreamEvent{
		{Type: api.EventContentBlockStart, ContentBlock: api.ContentBlockInfo{Type: "tool_use", ID: "answer", Name: req.Tools[0].Name}},
		{Type: api.EventContentBlockDelta, Delta: api.Delta{Type: "input_json_delta", PartialJSON: string(raw)}},
		{Type: api.EventContentBlockStop},
		{Type: api.EventMessageDelta, StopReason: "tool_use", Usage: api.UsageDelta{Reported: true, OutputTokens: 5}},
	}), nil
}

// events are the content and closing events of one scripted turn.
func (s Step) events(n int) []api.StreamEvent {
	stop := "end_turn"
	var events []api.StreamEvent
	if len(s.Calls) == 0 {
		events = append(events,
			api.StreamEvent{Type: api.EventContentBlockStart, ContentBlock: api.ContentBlockInfo{Type: "text"}},
			api.StreamEvent{Type: api.EventContentBlockDelta, Delta: api.Delta{Type: "text_delta", Text: s.Text}},
			api.StreamEvent{Type: api.EventContentBlockStop})
	}
	for i, call := range s.Calls {
		stop = "tool_use"
		raw, err := json.Marshal(call.Input)
		if err != nil {
			panic(err)
		}
		events = append(events,
			api.StreamEvent{Type: api.EventContentBlockStart, Index: i, ContentBlock: api.ContentBlockInfo{Type: "tool_use", Index: i, ID: fmt.Sprintf("call-%d-%d", n, i), Name: call.Name}},
			api.StreamEvent{Type: api.EventContentBlockDelta, Index: i, Delta: api.Delta{Type: "input_json_delta", PartialJSON: string(raw)}},
			api.StreamEvent{Type: api.EventContentBlockStop, Index: i})
	}
	return append(events, api.StreamEvent{Type: api.EventMessageDelta, StopReason: stop, Usage: api.UsageDelta{Reported: true, OutputTokens: 5}})
}

// stream is one reply: the start event billing input, events and the stop.
func stream(input int, events []api.StreamEvent) <-chan api.StreamEvent {
	ch := make(chan api.StreamEvent, len(events)+2)
	ch <- api.StreamEvent{Type: api.EventMessageStart, InputTokens: input}
	for _, ev := range events {
		ch <- ev
	}
	ch <- api.StreamEvent{Type: api.EventMessageStop}
	close(ch)
	return ch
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
