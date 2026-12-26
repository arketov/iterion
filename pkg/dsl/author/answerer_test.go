package author

import (
	"reflect"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dsl/ast"
	"github.com/arketov/iterion/pkg/dsl/parser/parsertest"
)

const answererBot = `agent a:
  model: "m"
  interaction: llm
  interaction_context: agent
  interaction_max_depth: 0
  interaction_max_cost_usd: 0
  interaction_timeout: "0"
  on_ask_channel_missing: warn

judge j:
  model: "m"
  interaction: llm_or_human
  interaction_context: digest
  interaction_max_cost_usd: 0.5

human h:
  interaction: llm
  interaction_context: none

workflow w:
  interaction: llm_or_human
  interaction_context: digest
  interaction_max_depth: 8
  interaction_max_cost_usd: 2
  interaction_timeout: "90s"
  on_ask_channel_missing: fail
  entry: a
  a -> j
  j -> h
  h -> done
`

func answererControls(f *ast.File) []ast.AnswererControls {
	return []ast.AnswererControls{
		f.Agents[0].AnswererControls,
		f.Judges[0].AnswererControls,
		f.Humans[0].AnswererControls,
		f.Workflows[0].AnswererControls,
	}
}

// The YAML twin says the same controls as the .bot, written zeros included,
// and refuses the words the .bot refuses.
func TestAnswererControlsRoundTripThroughTheAuthorDocument(t *testing.T) {
	src := parsertest.Parse("t.bot", answererBot)
	if len(src.Diagnostics) != 0 {
		t.Fatalf("parse: %v", src.Diagnostics)
	}
	out, err := Write(src.File)
	if err != nil {
		t.Fatal(err)
	}
	back := Parse("t.bot.yaml", out)
	if back.HasErrors() {
		t.Fatalf("the written document does not read back: %v\n%s", back.Diagnostics, out)
	}
	if got, want := answererControls(back.File), answererControls(src.File); !reflect.DeepEqual(got, want) {
		t.Errorf("controls read back differently:\n%s", out)
	}

	for _, c := range []struct {
		from, to string
		want     []string
	}{
		{"interaction_context: agent", "interaction_context: everything", []string{"none", "digest", "agent"}},
		{"on_ask_channel_missing: warn", "on_ask_channel_missing: ignore", []string{"fail", "warn"}},
	} {
		if !strings.Contains(string(out), c.from) {
			t.Fatalf("the document does not write %q:\n%s", c.from, out)
		}
		res := Parse("t.bot.yaml", []byte(strings.Replace(string(out), c.from, c.to, 1)))
		if !res.HasErrors() {
			t.Errorf("%q is accepted", c.to)
			continue
		}
		var messages strings.Builder
		for _, d := range res.Diagnostics {
			messages.WriteString(d.Message + d.Hint + "\n")
		}
		for _, word := range c.want {
			if !strings.Contains(messages.String(), word) {
				t.Errorf("%q: %q does not list %q", c.to, messages.String(), word)
			}
		}
	}
}
