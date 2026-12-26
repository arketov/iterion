package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/dsl/parser"
)

// The recipe of docs/human-in-the-loop.md that answers with a node of its own,
// the shape a bot outside this repository (bugfix) already uses, is left alone
// by the answerer: it takes none of the new fields and draws none of the new
// diagnostics. Naming ask_user in a node that has no interaction draws the
// warning, never an error.
func TestAnswererNodeRecipe_CompilesWithoutTheNewFields(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "docs", "human-in-the-loop.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(strings.ReplaceAll(string(raw), "\r\n", "\n"),
		"\n### The alternative: the answerer as a node of its own\n")
	if !ok {
		t.Fatal("docs/human-in-the-loop.md has no answerer-node section")
	}
	_, section, ok = strings.Cut(section, "\n```iter fragment\n")
	if !ok {
		t.Fatal("the section shows no workflow")
	}
	recipe, _, ok := strings.Cut(section, "\n```")
	if !ok {
		t.Fatal("unclosed fragment")
	}
	recipe += "\n"
	for _, field := range []string{
		"interaction_context", "interaction_max_depth", "interaction_max_cost_usd",
		"interaction_timeout", "on_ask_channel_missing",
	} {
		if strings.Contains(recipe, field) {
			t.Errorf("the recipe takes %s", field)
		}
	}

	compile := func(source string) []ir.Diagnostic {
		t.Helper()
		parsed, err := parser.Parse("recipe.bot", source)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range parsed.Diagnostics {
			if d.Severity == parser.SeverityError {
				t.Fatalf("parse: %s", d.Error())
			}
		}
		result := ir.Compile(parsed.File)
		for _, d := range result.Diagnostics {
			if d.Severity == ir.SeverityError {
				t.Errorf("compile: %s", d.Error())
			}
		}
		return result.Diagnostics
	}

	for _, d := range compile(recipe) {
		if d.Code == ir.DiagAskUserWithoutInteraction || d.Code == ir.DiagAnswererControlUnread {
			t.Errorf("the recipe draws %s", d.Error())
		}
	}

	const prompt = "prompt implement_task:\n"
	if !strings.Contains(recipe, prompt) {
		t.Fatal("the recipe has no implement_task prompt")
	}
	var warned []string
	for _, d := range compile(strings.Replace(recipe, prompt, prompt+"  Call ask_user when unsure.\n", 1)) {
		if d.Code == ir.DiagAskUserWithoutInteraction {
			warned = append(warned, d.NodeID)
		}
	}
	if len(warned) != 1 || warned[0] != "implement" {
		t.Errorf("ask_user named without interaction warns on %v, want implement alone", warned)
	}
}
