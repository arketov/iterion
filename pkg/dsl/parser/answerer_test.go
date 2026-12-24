package parser_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dsl/ast"
	"github.com/arketov/iterion/pkg/dsl/parser"
	"github.com/arketov/iterion/pkg/dsl/parser/parsertest"
)

// answererKinds are the four declarations that take the answerer's controls.
var answererKinds = []string{"agent", "judge", "human", "workflow"}

// answererNames are the five properties, in their printed order.
var answererNames = []string{
	"interaction_context",
	"interaction_max_depth",
	"interaction_max_cost_usd",
	"interaction_timeout",
	"on_ask_channel_missing",
}

// parseAnswerer parses one declaration of kind holding the given property
// lines and returns what it wrote among the controls.
func parseAnswerer(t *testing.T, kind string, lines ...string) (ast.AnswererControls, []parser.Diagnostic) {
	t.Helper()
	var src strings.Builder
	src.WriteString(kind + " d:\n")
	for _, l := range lines {
		src.WriteString("  " + l + "\n")
	}
	if kind == "workflow" {
		src.WriteString("  entry: n\n  n -> done\n")
	}
	res := parsertest.Parse("t.bot", src.String())
	switch kind {
	case "agent":
		return res.File.Agents[0].AnswererControls, res.Diagnostics
	case "judge":
		return res.File.Judges[0].AnswererControls, res.Diagnostics
	case "human":
		return res.File.Humans[0].AnswererControls, res.Diagnostics
	}
	return res.File.Workflows[0].AnswererControls, res.Diagnostics
}

func ptr[T any](v T) *T { return &v }

func TestAnswererControlsReadEveryWrittenValue(t *testing.T) {
	cases := []struct {
		line string
		want ast.AnswererControls
	}{
		{"interaction_context: none", ast.AnswererControls{InteractionContext: ptr(ast.InteractionContextNone)}},
		{"interaction_context: digest", ast.AnswererControls{InteractionContext: ptr(ast.InteractionContextDigest)}},
		{`interaction_context: "agent"`, ast.AnswererControls{InteractionContext: ptr(ast.InteractionContextAgent)}},
		{`interaction_context: "none"`, ast.AnswererControls{InteractionContext: ptr(ast.InteractionContextNone)}},
		{`interaction_context: "digest"`, ast.AnswererControls{InteractionContext: ptr(ast.InteractionContextDigest)}},
		{"interaction_context: agent", ast.AnswererControls{InteractionContext: ptr(ast.InteractionContextAgent)}},
		{"interaction_max_depth: 0", ast.AnswererControls{InteractionMaxDepth: ptr(0)}},
		{"interaction_max_depth: 8", ast.AnswererControls{InteractionMaxDepth: ptr(8)}},
		{"interaction_max_cost_usd: 0", ast.AnswererControls{InteractionMaxCostUSD: ptr(0.0)}},
		{"interaction_max_cost_usd: 0.5", ast.AnswererControls{InteractionMaxCostUSD: ptr(0.5)}},
		{"interaction_max_cost_usd: 2", ast.AnswererControls{InteractionMaxCostUSD: ptr(2.0)}},
		{`interaction_timeout: "0"`, ast.AnswererControls{InteractionTimeout: ptr("0")}},
		{`interaction_timeout: "90s"`, ast.AnswererControls{InteractionTimeout: ptr("90s")}},
		{"on_ask_channel_missing: fail", ast.AnswererControls{OnAskChannelMissing: ptr(ast.AskChannelFail)}},
		{`on_ask_channel_missing: "warn"`, ast.AnswererControls{OnAskChannelMissing: ptr(ast.AskChannelWarn)}},
	}
	for _, kind := range answererKinds {
		for _, c := range cases {
			got, diags := parseAnswerer(t, kind, c.line)
			if len(diags) != 0 {
				t.Errorf("%s %q: %v", kind, c.line, diags)
				continue
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s %q read %+v, want %+v", kind, c.line, got, c.want)
			}
		}
	}
}

// A value that does not read refuses the file and leaves the property
// unwritten: a zero standing in for it would lift a ceiling.
func TestAnswererControlsRefuseAnUnreadableValue(t *testing.T) {
	cases := []struct {
		line string
		want []string
	}{
		{"interaction_context: everything", []string{"none", "digest", "agent", "everything"}},
		{"on_ask_channel_missing: ignore", []string{"fail", "warn", "ignore"}},
		{"interaction_max_depth: -1", nil},
		{"interaction_max_depth: 1.5", nil},
		{"interaction_max_cost_usd: -1", nil},
		{"interaction_timeout: 90s", nil},
	}
	for _, kind := range answererKinds {
		for _, c := range cases {
			got, diags := parseAnswerer(t, kind, c.line)
			if len(diags) == 0 {
				t.Errorf("%s %q is accepted", kind, c.line)
				continue
			}
			if diags[0].Severity != parser.SeverityError {
				t.Errorf("%s %q is not refused: %v", kind, c.line, diags[0])
			}
			if !reflect.DeepEqual(got, ast.AnswererControls{}) {
				t.Errorf("%s %q wrote %+v", kind, c.line, got)
			}
			if c.want == nil {
				continue
			}
			if diags[0].Code != parser.DiagInvalidValue {
				t.Errorf("%s %q: code %s, want %s", kind, c.line, diags[0].Code, parser.DiagInvalidValue)
			}
			for _, word := range c.want {
				if !strings.Contains(diags[0].Message, word) {
					t.Errorf("%s %q: message %q does not name %q", kind, c.line, diags[0].Message, word)
				}
			}
		}
	}
}

// A parser that does not take a property answers "unknown property" and the
// run never starts: what an older build does with a `.bot` that declares the
// controls, and what this one does on a kind that runs no answerer.
func TestAnswererControlsAreUnknownPropertiesWhereTheyAreNotTaken(t *testing.T) {
	for _, header := range []string{"router d:\n", "tool d:\n", "compute d:\n"} {
		for _, name := range answererNames {
			res := parsertest.Parse("t.bot", header+"  "+name+": 1\n")
			found := false
			for _, d := range res.Diagnostics {
				if d.Code == parser.DiagUnknownProperty && d.Severity == parser.SeverityError && strings.Contains(d.Message, name) {
					found = true
				}
			}
			if !found {
				t.Errorf("%q takes %s: %v", strings.TrimSpace(header), name, res.Diagnostics)
			}
		}
	}
}

// The five names are ordinary identifiers: a node, a schema field or a var
// that already carries one keeps parsing.
func TestAnswererNamesAreNotReservedWords(t *testing.T) {
	for _, name := range answererNames {
		src := "schema s:\n  " + name + ": string\n\n" +
			"agent " + name + ":\n  model: \"m\"\n  output: s\n\n" +
			"workflow w:\n  entry: " + name + "\n  " + name + " -> done\n"
		res := parsertest.Parse("t.bot", src)
		if len(res.Diagnostics) != 0 {
			t.Errorf("%s as a name: %v", name, res.Diagnostics)
		}
	}
}
