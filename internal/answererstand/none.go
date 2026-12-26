package answererstand

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
)

// NoneCase is one row of the level-none request matrix (answerer-digest.md):
// a bot whose answerer is called once, and what the asking backend asks.
type NoneCase struct {
	Name string
	Bot  string
	// Questions are what the asking node's backend asks on its first call;
	// nil for a human-node case.
	Questions map[string]any
}

const askBot = `prompt sys:
  Be careful.

prompt usr:
  Work.

prompt iprompt:
  Answer this: {{input.%s}}

agent worker:
  backend: claw
  model: "test/test-model"
  interaction: %s
  interaction_model: "test/test-model"
%s  system: sys
  user: usr

workflow w:
  worktree: none
  sandbox: none
  entry: worker
  worker -> done
`

const humanBot = `schema verdict:
  decision: string
  ok: bool

prompt sys:
  Be careful.

prompt usr:
  Work.

prompt hsys:
  Decide about {{input.ctx}}.

agent work:
  backend: claw
  model: "test/test-model"
  system: sys
  user: usr

human gate:
  interaction: %s
  model: "test/test-model"
  system: hsys
  output: verdict
%s
workflow w:
  worktree: none
  sandbox: none
  entry: work
  work -> gate with {
    ctx: "{{outputs.work.result}}",
    zeta: "last <b> & \"quoted\""
  }
  gate -> done
`

const emptyHumanBot = `schema verdict:
  decision: string
  ok: bool

prompt hsys:
  Decide.

human gate:
  interaction: llm
  model: "test/test-model"
  system: hsys
  output: verdict
%s
workflow w:
  worktree: none
  sandbox: none
  entry: gate
  gate -> done
`

// NoneCases is the matrix, rows 1 to 7. nodeLine is a property line added to
// the node that is answered for ("" for none): the same case written with
// `interaction_context: none` must give the same requests.
func NoneCases(nodeLine string) []NoneCase {
	line := ""
	if nodeLine != "" {
		line = "  " + nodeLine + "\n"
	}
	ask := func(ref, mode string, prompt bool) string {
		node := line
		if prompt {
			node += "  interaction_prompt: iprompt\n"
		}
		return fmt.Sprintf(askBot, ref, mode, node)
	}
	which := map[string]any{delegate.AskUserQuestionKey: "which database?"}
	return []NoneCase{
		{Name: "1_step_llm_prompt", Bot: ask(delegate.AskUserQuestionKey, "llm", true), Questions: which},
		{Name: "2_step_llm_or_human", Bot: ask(delegate.AskUserQuestionKey, "llm_or_human", true), Questions: which},
		{Name: "3_step_no_prompt", Bot: ask(delegate.AskUserQuestionKey, "llm", false), Questions: which},
		{Name: "4_step_sanitized_key", Bot: ask("_a__which_db_", "llm", true), Questions: map[string]any{"(a) which db?": "which db?"}},
		{Name: "5_human_llm", Bot: fmt.Sprintf(humanBot, "llm", line)},
		{Name: "6_human_llm_or_human", Bot: fmt.Sprintf(humanBot, "llm_or_human", line)},
		{Name: "7_human_empty_input", Bot: fmt.Sprintf(emptyHumanBot, line)},
	}
}

// Capture is what one run of a case sent its answerer.
type Capture struct {
	Requests []CapturedRequest `json:"requests"`
	Prompts  []CapturedPrompt  `json:"prompts"`
	RunError string            `json:"run_error,omitempty"`
}

// CapturedRequest is one provider request, the schema's unordered lists
// sorted.
type CapturedRequest struct {
	Model   string          `json:"model"`
	Request json.RawMessage `json:"request"`
}

// CapturedPrompt is one call of the executor's prompt hook.
type CapturedPrompt struct {
	NodeID string `json:"node_id"`
	System string `json:"system"`
	User   string `json:"user"`
}

// RunNone runs one case on a fresh store under dir and returns what the
// answerer was sent.
func RunNone(ctx context.Context, c NoneCase, dir string) (Capture, error) {
	provider := &Provider{}
	rig, err := NewRig(c.Bot, dir, provider)
	if err != nil {
		return Capture{}, err
	}
	rig.Backend.Script = AskOnce(c.Questions)

	var out Capture
	runErr := rig.Engine().Run(ctx, "run", nil)
	if runErr != nil {
		out.RunError = runErr.Error()
	}
	for _, req := range provider.Requests() {
		captured, err := capture(req)
		if err != nil {
			return Capture{}, err
		}
		out.Requests = append(out.Requests, captured)
	}
	for _, p := range rig.Prompts() {
		// The asking node's own prompts are not the answerer's.
		if p.NodeID == "gate" || strings.HasSuffix(p.NodeID, "_interaction") {
			out.Prompts = append(out.Prompts, p)
		}
	}
	return out, nil
}

// capture renders a request with its schema's order-free lists sorted: the
// order of a question map's fields is not part of the request's contract.
func capture(req api.CreateMessageRequest) (CapturedRequest, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return CapturedRequest{}, err
	}
	var tree map[string]any
	if err := json.Unmarshal(raw, &tree); err != nil {
		return CapturedRequest{}, err
	}
	sortRequired(tree)
	if len(req.SystemBlocks) != 0 {
		tree["system_blocks"] = req.SystemBlocks
	}
	norm, err := json.Marshal(tree)
	if err != nil {
		return CapturedRequest{}, err
	}
	return CapturedRequest{Model: req.Model, Request: norm}, nil
}

func sortRequired(v any) {
	switch t := v.(type) {
	case map[string]any:
		if list, ok := t["required"].([]any); ok {
			sort.Slice(list, func(i, j int) bool { return fmt.Sprint(list[i]) < fmt.Sprint(list[j]) })
		}
		for _, child := range t {
			sortRequired(child)
		}
	case []any:
		for _, child := range slices.Clone(t) {
			sortRequired(child)
		}
	}
}
