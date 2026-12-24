package dispatcher

import (
	"maps"
	"path/filepath"
	"testing"

	"github.com/arketov/iterion/pkg/bundle"
	iterlog "github.com/arketov/iterion/pkg/log"
)

// TestEngineRunnerManifestDispatchVars: a runner built on a bundle — a
// directory, a `.botz` archive or a promoted main.bot — reports the
// dispatch_vars of the manifest it opened; one with no manifest to report
// returns an empty set.
func TestEngineRunnerManifestDispatchVars(t *testing.T) {
	dir := writeStaticBundle(t, t.TempDir(), "feature-dev", featureDevManifest)
	archive := filepath.Join(t.TempDir(), "feature-dev.botz")
	if _, err := bundle.PackDir(dir, archive); err != nil {
		t.Fatalf("PackDir: %v", err)
	}
	loose := filepath.Join(t.TempDir(), "solo.bot")
	writeDispatcherBot(t, loose, idleBot)
	// A directory marked by skills/ alone is a bundle without a manifest.
	bare := filepath.Join(t.TempDir(), "bare")
	writeDispatcherBot(t, filepath.Join(bare, "main.bot"), idleBot)
	writeDispatcherBot(t, filepath.Join(bare, "skills", "note.md"), "# note\n")

	declared := map[string]string{
		"feature_prompt":   "{{issue.title}}\n\n{{issue.body}}",
		"open_mr":          "true",
		"source_issue_ref": "{{issue.id}}",
	}
	cacheRoot := filepath.Join(t.TempDir(), "bundles")
	logger := iterlog.New(iterlog.LevelError, nopWriter{})
	for _, tc := range []struct {
		name string
		path string
		want map[string]string
	}{
		{"bundle directory", dir, declared},
		{"botz archive", archive, declared},
		{"promoted main.bot", filepath.Join(dir, "main.bot"), declared},
		{"loose bot", loose, nil},
		{"bundle without a manifest", bare, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := NewEngineRunner(tc.path, logger, WithBundleCacheRoot(cacheRoot))
			if err != nil {
				t.Fatalf("NewEngineRunner(%s): %v", tc.path, err)
			}
			defer r.Close()
			if got := r.ManifestDispatchVars(); !maps.Equal(got, tc.want) {
				t.Fatalf("ManifestDispatchVars() = %#v, want %#v", got, tc.want)
			}
		})
	}
}
