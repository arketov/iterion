package unparse

import (
	"reflect"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dsl/ast"
	"github.com/arketov/iterion/pkg/dsl/parser/parsertest"
)

// answererSrc writes the controls on every kind that takes them, out of the
// printed order, with the zeros that lift a ceiling.
const answererSrc = `agent a:
  model: "m"
  on_ask_channel_missing: warn
  interaction_timeout: "0"
  interaction_max_cost_usd: 0
  interaction_max_depth: 0
  interaction_context: agent
  interaction: llm

judge j:
  model: "m"
  interaction: llm_or_human
  interaction_context: digest
  interaction_max_cost_usd: 0.5

human h:
  interaction: llm
  interaction_context: none
  on_ask_channel_missing: fail

workflow w:
  interaction_timeout: "90s"
  interaction_max_depth: 8
  interaction_max_cost_usd: 2
  on_ask_channel_missing: fail
  interaction_context: digest
  interaction: llm_or_human
  entry: a
  a -> j
  j -> h
  h -> done
`

func answererControlsOf(f *ast.File) []ast.AnswererControls {
	return []ast.AnswererControls{
		f.Agents[0].AnswererControls,
		f.Judges[0].AnswererControls,
		f.Humans[0].AnswererControls,
		f.Workflows[0].AnswererControls,
	}
}

func TestAnswererControlsRoundTripThroughUnparse(t *testing.T) {
	first := parsertest.Parse("t.bot", answererSrc)
	if len(first.Diagnostics) != 0 {
		t.Fatalf("parse: %v", first.Diagnostics)
	}
	printed := Unparse(first.File)
	second := parsertest.Parse("t.bot", printed)
	if len(second.Diagnostics) != 0 {
		t.Fatalf("reparse: %v\n%s", second.Diagnostics, printed)
	}
	if want, got := answererControlsOf(first.File), answererControlsOf(second.File); !reflect.DeepEqual(got, want) {
		t.Errorf("controls read back as %+v, want %+v\n%s", got, want, printed)
	}
	if again := Unparse(second.File); again != printed {
		t.Errorf("unparse is not stable:\n%s\n---\n%s", printed, again)
	}
}

// The five properties print after interaction, in one fixed order, whatever
// order the author wrote them in; a written 0 is printed.
func TestAnswererControlsPrintInAFixedOrder(t *testing.T) {
	printed := Unparse(parsertest.Parse("t.bot", answererSrc).File)
	block := func(header string) string {
		t.Helper()
		start := strings.Index(printed, header)
		if start < 0 {
			t.Fatalf("no %q in\n%s", header, printed)
		}
		rest := printed[start:]
		if end := strings.Index(rest, "\n\n"); end >= 0 {
			rest = rest[:end]
		}
		return rest
	}
	want := "  interaction: llm\n" +
		"  interaction_context: agent\n" +
		"  interaction_max_depth: 0\n" +
		"  interaction_max_cost_usd: 0\n" +
		"  interaction_timeout: \"0\"\n" +
		"  on_ask_channel_missing: warn\n"
	if got := block("agent a:") + "\n"; !strings.Contains(got, want) {
		t.Errorf("agent prints\n%s\nwant the run\n%s", got, want)
	}
	workflow := "  interaction: llm_or_human\n" +
		"  interaction_context: digest\n" +
		"  interaction_max_depth: 8\n" +
		"  interaction_max_cost_usd: 2\n" +
		"  interaction_timeout: \"90s\"\n" +
		"  on_ask_channel_missing: fail\n"
	if got := block("workflow w:") + "\n"; !strings.Contains(got, workflow) {
		t.Errorf("workflow prints\n%s\nwant the run\n%s", got, workflow)
	}
}

// A file that writes none of the controls prints none of them.
func TestUnparseAddsNoAnswererControl(t *testing.T) {
	printed := Unparse(parsertest.Parse("t.bot", "agent a:\n  model: \"m\"\n  interaction: llm\n\nworkflow w:\n  interaction: llm\n  entry: a\n  a -> done\n").File)
	for _, name := range []string{"interaction_context", "interaction_max_depth", "interaction_max_cost_usd", "interaction_timeout", "on_ask_channel_missing"} {
		if strings.Contains(printed, name) {
			t.Errorf("unparse wrote %s:\n%s", name, printed)
		}
	}
}
