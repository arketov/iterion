package catalogcorpus

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/arketov/iterion/internal/catalogtest"
	"github.com/arketov/iterion/pkg/dsl/ir"
)

// answererCorpus is the shipped workflows with the declaration fragments out.
// The fragment table is keyed by slash paths, so the path is compared in that
// spelling on every host.
func answererCorpus(t *testing.T) []string {
	t.Helper()
	return slices.DeleteFunc(catalogWorkflowFiles(t), func(path string) bool {
		return catalogtest.ExampleFragments[filepath.ToSlash(path)]
	})
}

// askUserWithoutInteractionNodes is the frozen list of shipped nodes whose
// prompt names ask_user while their interaction is none (C362). `survey` of
// the evolve bot is one: the list shrinks when a bot is fixed and grows only
// with a reason written here.
var askUserWithoutInteractionNodes = []string{"evolve/main.bot:survey"}

// The answerer's controls and their two warnings land on the shipped
// workflows without an error: C362 on exactly the frozen nodes, C363 on none.
func TestCatalogAnswererDiagnostics(t *testing.T) {
	var mentions []string
	for _, path := range answererCorpus(t) {
		cr := ir.Compile(catalogtest.ParseBotUnit(path).File)
		for _, d := range cr.Diagnostics {
			if d.Severity == ir.SeverityError {
				t.Errorf("%s: %s", path, d.Error())
			}
			switch d.Code {
			case ir.DiagAskUserWithoutInteraction:
				mentions = append(mentions, filepath.ToSlash(path)+":"+d.NodeID)
			case ir.DiagAnswererControlUnread:
				t.Errorf("%s: %s", path, d.Error())
			}
		}
	}
	slices.Sort(mentions)
	if !slices.Equal(mentions, askUserWithoutInteractionNodes) {
		t.Errorf("C362 on %v, want the frozen list %v", mentions, askUserWithoutInteractionNodes)
	}
}

// The names of the five controls name nothing else in the shipped workflows —
// no node, schema field, prompt, var or loop — so taking them as properties
// changes the reading of no shipped file.
func TestCatalogDeclaresNothingUnderAnAnswererName(t *testing.T) {
	taken := map[string]bool{
		"interaction_context":      true,
		"interaction_max_depth":    true,
		"interaction_max_cost_usd": true,
		"interaction_timeout":      true,
		"on_ask_channel_missing":   true,
	}
	for _, path := range answererCorpus(t) {
		w := catalogtest.CompileBotFile(t, path)
		var names []string
		for name := range w.Nodes {
			names = append(names, name)
		}
		for name := range w.Prompts {
			names = append(names, name)
		}
		for name := range w.Vars {
			names = append(names, name)
		}
		for name := range w.Loops {
			names = append(names, name)
		}
		for _, schema := range w.Schemas {
			for _, field := range schema.Fields {
				names = append(names, field.Name)
			}
		}
		for _, name := range names {
			if taken[name] {
				t.Errorf("%s declares %q", path, name)
			}
		}
	}
}
