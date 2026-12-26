package ast

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func answererPtr[T any](v T) *T { return &v }

// answererDocument carries the controls on every kind that takes them, the
// ceilings written as 0.
func answererDocument() *File {
	zeros := AnswererControls{
		InteractionContext:    answererPtr(InteractionContextAgent),
		InteractionMaxDepth:   answererPtr(0),
		InteractionMaxCostUSD: answererPtr(0.0),
		InteractionTimeout:    answererPtr("0"),
		OnAskChannelMissing:   answererPtr(AskChannelWarn),
	}
	return &File{
		Agents:    []*AgentDecl{{Name: "a", LLMDecl: LLMDecl{AnswererControls: zeros}}},
		Judges:    []*JudgeDecl{{Name: "j", LLMDecl: LLMDecl{AnswererControls: zeros}}},
		Humans:    []*HumanDecl{{Name: "h", AnswererControls: zeros}},
		Workflows: []*WorkflowDecl{{Name: "w", Entry: "a", AnswererControls: zeros}},
	}
}

func answererWire(t *testing.T, data []byte) map[string]map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, key := range []string{"agents", "judges", "humans", "workflows"} {
		list, _ := doc[key].([]any)
		if len(list) != 1 {
			t.Fatalf("%s: %v", key, doc[key])
		}
		out[key], _ = list[0].(map[string]any)
	}
	return out
}

// A written 0 is a value: its key is on the wire and comes back.
func TestAnswererZerosKeepTheirKeysOnTheWire(t *testing.T) {
	src := answererDocument()
	data, err := MarshalFile(src)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"interaction_context":      "agent",
		"interaction_max_depth":    float64(0),
		"interaction_max_cost_usd": float64(0),
		"interaction_timeout":      "0",
		"on_ask_channel_missing":   "warn",
	}
	for kind, decl := range answererWire(t, data) {
		for key, value := range want {
			if got, ok := decl[key]; !ok || got != value {
				t.Errorf("%s: %s = %v (present %t), want %v", kind, key, got, ok, value)
			}
		}
	}
	back, err := UnmarshalFile(data)
	if err != nil {
		t.Fatal(err)
	}
	wantControls := src.Agents[0].AnswererControls
	for kind, got := range map[string]AnswererControls{
		"agent":    back.Agents[0].AnswererControls,
		"judge":    back.Judges[0].AnswererControls,
		"human":    back.Humans[0].AnswererControls,
		"workflow": back.Workflows[0].AnswererControls,
	} {
		if !reflect.DeepEqual(got, wantControls) {
			t.Errorf("%s came back as %+v, want %+v", kind, got, wantControls)
		}
	}
}

func TestAnUnwrittenAnswererControlHasNoKeyOnTheWire(t *testing.T) {
	src := answererDocument()
	src.Agents[0].AnswererControls = AnswererControls{}
	src.Judges[0].AnswererControls = AnswererControls{}
	src.Humans[0].AnswererControls = AnswererControls{}
	src.Workflows[0].AnswererControls = AnswererControls{}
	data, err := MarshalFile(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"interaction_context", "interaction_max_depth", "interaction_max_cost_usd", "interaction_timeout", "on_ask_channel_missing"} {
		if strings.Contains(string(data), name) {
			t.Errorf("the wire names %s: %s", name, data)
		}
	}
}

func TestAnswererJSONRefusesWhatTheParserRefuses(t *testing.T) {
	cases := []struct {
		field string
		want  []string
	}{
		{`"interaction_context":"everything"`, []string{"interaction_context", "none", "digest", "agent"}},
		{`"on_ask_channel_missing":"ignore"`, []string{"on_ask_channel_missing", "fail", "warn"}},
		{`"interaction_max_depth":-1`, []string{"interaction_max_depth"}},
		{`"interaction_max_depth":1.5`, []string{"interaction_max_depth"}},
		{`"interaction_max_cost_usd":-1`, []string{"interaction_max_cost_usd"}},
	}
	for _, list := range []string{"agents", "judges", "humans", "workflows"} {
		for _, c := range cases {
			_, err := UnmarshalFile([]byte(`{"` + list + `":[{"name":"d",` + c.field + `}]}`))
			if err == nil {
				t.Errorf("%s with %s is accepted", list, c.field)
				continue
			}
			for _, word := range c.want {
				if !strings.Contains(err.Error(), word) {
					t.Errorf("%s with %s: %v does not name %q", list, c.field, err, word)
				}
			}
		}
	}
}
