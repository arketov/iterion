package spec_test

import (
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dsl/spec"
)

// Every override of an answerer limit is found by search: each place that takes
// a ceiling says how it is lifted, and each that takes on_ask_channel_missing
// names the value that lifts the refusal.
func TestAnswererControlDocsNameTheirOverride(t *testing.T) {
	override := map[string]string{
		"interaction_max_depth":    "0 lifts",
		"interaction_max_cost_usd": "0 lifts",
		"interaction_timeout":      `"0" lifts`,
		"on_ask_channel_missing":   "warn",
	}
	seen := map[string]int{}
	for _, kind := range spec.Kinds {
		for _, property := range kind.Properties {
			want, ok := override[property.Name]
			if !ok {
				continue
			}
			seen[property.Name]++
			if !strings.Contains(property.Doc, want) {
				t.Errorf("%s.%s: the description does not name its override %q: %s", kind.Name, property.Name, want, property.Doc)
			}
		}
	}
	for name := range override {
		if seen[name] == 0 {
			t.Errorf("no kind takes %s", name)
		}
	}
}
