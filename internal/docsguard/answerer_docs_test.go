package docsguard

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

// Every name the answerer of `interaction: llm` / `llm_or_human` brings —
// properties, events, diagnostics — is findable both in the page that says what
// the mode is good for and in the reference of its kind.
func TestAnswererNamesAreDocumented(t *testing.T) {
	root := filepath.Join("..", "..")
	const home = "docs/human-in-the-loop.md"
	fields := []string{"docs/dsl.md", "docs/references/dsl-properties.md"}
	events := []string{"docs/persisted-formats.md"}
	codes := []string{"docs/references/diagnostics.md"}

	names := map[string][]string{
		"interaction_context":      fields,
		"interaction_max_depth":    fields,
		"interaction_max_cost_usd": fields,
		"interaction_timeout":      fields,
		"on_ask_channel_missing":   fields,

		string(store.EventInteractionAutoAnswered):    events,
		string(store.EventInteractionContextDegraded): events,
		string(store.EventInteractionLimitExceeded):   events,
		string(store.EventAskChannelUnavailable):      events,

		string(ir.DiagAskUserWithoutInteraction): codes,
		string(ir.DiagAnswererControlUnread):     codes,
	}
	pages := map[string]string{}
	page := func(rel string) string {
		if content, ok := pages[rel]; ok {
			return content
		}
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		pages[rel] = string(raw)
		return pages[rel]
	}
	for name, references := range names {
		whole := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
		for _, rel := range append([]string{home}, references...) {
			if !whole.MatchString(page(rel)) {
				t.Errorf("%s does not name %s", rel, name)
			}
		}
	}
}

// The pages that describe the answerer, and those that link to it, carry no
// broken link or anchor.
func TestAnswererDocsHaveNoBrokenLinks(t *testing.T) {
	pages := []string{
		"docs/adr/195-the-answerer-is-a-strategy-behind-one-seam-and-a-capability-row.md",
		"docs/agents/backends/gateway.md",
		"docs/agents/engine/dsl-and-runtime.md",
		"docs/agents/engine/dsl-errors-resume.md",
		"docs/async-interaction.md",
		"docs/backend-capability-registry.md",
		"docs/backends.md",
		"docs/cloud-llm-credentials.md",
		"docs/comparisons/feature-inventory.md",
		"docs/diagrams/data-model-runs.md",
		"docs/diagrams/flow-bot-to-running-graph.md",
		"docs/diagrams/flow-notifications-callbacks.md",
		"docs/diagrams/flow-pause-resume-rewind.md",
		"docs/dsl.md",
		"docs/forge-conversations.md",
		"docs/human-in-the-loop.md",
		"docs/permissions.md",
		"docs/persisted-formats.md",
		"docs/references/diagnostics.md",
		"docs/references/dsl-properties.md",
		"docs/references/patterns.md",
		"docs/resume.md",
		"docs/routers.md",
		"docs/sandbox.md",
	}
	broken, err := (&Checker{FS: OSFS{Root: filepath.Join("..", "..")}}).Check(pages)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range broken {
		t.Error(b.String())
	}
}
