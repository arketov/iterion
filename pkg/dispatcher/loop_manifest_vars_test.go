package dispatcher

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/arketov/iterion/pkg/bundle"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
)

// featureDevManifest carries the three dispatch_vars keys of the shipped
// bots/feature-dev/manifest.yaml.
const featureDevManifest = `name: feature-dev
dispatch_vars:
  feature_prompt: |-
    {{issue.title}}

    {{issue.body}}
  open_mr: "true"
  source_issue_ref: "{{issue.id}}"
`

// idleBot is the smallest workflow that compiles.
const idleBot = "workflow w:\n  entry: done\n"

// writeStaticBundle writes <root>/<name>/{manifest.yaml,main.bot} and returns
// the bundle directory.
func writeStaticBundle(t *testing.T, root, name, manifest string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	writeDispatcherBot(t, filepath.Join(dir, "manifest.yaml"), manifest)
	writeDispatcherBot(t, filepath.Join(dir, "main.bot"), idleBot)
	return dir
}

// routedDispatcher builds the dispatcher's runner from cfg the way production
// does (NewRoutingRunner), with a test-owned `.botz` extraction root.
func routedDispatcher(t *testing.T, cfg *Config) *Dispatcher {
	t.Helper()
	d := newMinimalDispatcher(t)
	runner, err := NewRoutingRunner(cfg, d.logger, WithBundleCacheRoot(filepath.Join(t.TempDir(), "bundles")))
	if err != nil {
		t.Fatalf("NewRoutingRunner: %v", err)
	}
	t.Cleanup(func() { _ = runner.Close() })
	d.setRunner(runner)
	return d
}

// globalVarsConfig is a config whose global dispatch.vars are told apart from
// any manifest set.
func globalVarsConfig() *Config {
	return &Config{Dispatch: DispatchConfig{Vars: map[string]string{"issue_title": "{{issue.title}}"}}}
}

func specVars(d *Dispatcher, cfg *Config, iss tracker.Issue) map[string]any {
	return d.buildSpec(cfg, iss, "run-"+iss.ID, "/tmp/ws", 0, nil).Vars
}

func assertVars(t *testing.T, got, want map[string]any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("vars mismatch:\n got %#v\nwant %#v", got, want)
	}
}

// featureDevVars is what the feature-dev manifest renders for a card.
func featureDevVars(iss tracker.Issue, prompt string) map[string]any {
	return map[string]any{"feature_prompt": prompt, "open_mr": "true", "source_issue_ref": iss.ID}
}

// routeSpellings are the two ways a card names the feature-dev route.
var routeSpellings = []string{"feature-dev", "feature_dev"}

func TestBuildSpec_DiscoveredBotPromptComesFromItsManifest(t *testing.T) {
	botsDir := filepath.Join(t.TempDir(), "bots")
	writeStaticBundle(t, botsDir, "feature-dev", featureDevManifest)
	d := varsDispatcher(t, botsDir)
	cfg := globalVarsConfig()

	for _, bot := range routeSpellings {
		iss := tracker.Issue{ID: "i-" + bot, Title: "T", Body: "B", Bot: bot}
		assertVars(t, specVars(d, cfg, iss), featureDevVars(iss, "T\n\nB"))
	}
}

func TestBuildSpec_BotArgsPromptOverridesManifestAndKeepsItsOtherVars(t *testing.T) {
	botsDir := filepath.Join(t.TempDir(), "bots")
	writeStaticBundle(t, botsDir, "feature-dev", featureDevManifest)
	d := varsDispatcher(t, botsDir)
	cfg := globalVarsConfig()

	for _, bot := range routeSpellings {
		iss := tracker.Issue{ID: "i-" + bot, Title: "T", Body: "B", Bot: bot,
			BotArgs: map[string]string{"feature_prompt": "X"}}
		assertVars(t, specVars(d, cfg, iss), featureDevVars(iss, "X"))
	}
}

// A static assignee_workflows entry on a bundle — a directory, a `.botz`
// archive or its main.bot — binds that bundle's dispatch_vars, wholesale.
func TestBuildSpec_StaticBundleRouteBindsItsManifestVars(t *testing.T) {
	sources := map[string]func(t *testing.T) string{
		"bundle directory": func(t *testing.T) string {
			return writeStaticBundle(t, t.TempDir(), "feature-dev", featureDevManifest)
		},
		"botz archive": func(t *testing.T) string {
			dir := writeStaticBundle(t, t.TempDir(), "feature-dev", featureDevManifest)
			archive := filepath.Join(t.TempDir(), "feature-dev.botz")
			if _, err := bundle.PackDir(dir, archive); err != nil {
				t.Fatalf("PackDir: %v", err)
			}
			return archive
		},
		"main.bot of a bundle": func(t *testing.T) string {
			dir := writeStaticBundle(t, t.TempDir(), "feature-dev", featureDevManifest)
			return filepath.Join(dir, "main.bot")
		},
	}
	for name, source := range sources {
		t.Run(name, func(t *testing.T) {
			cfg := globalVarsConfig()
			cfg.AssigneeWorkflows = map[string]string{"feature-dev": source(t)}
			d := routedDispatcher(t, cfg)

			for _, bot := range routeSpellings {
				iss := tracker.Issue{ID: "i-" + bot, Title: "T", Body: "B", Bot: bot}
				assertVars(t, specVars(d, cfg, iss), featureDevVars(iss, "T\n\nB"))
			}
		})
	}
}

// A static route with no manifest vars to report runs on the global
// dispatch.vars alone: nothing fills feature_prompt from the card.
func TestBuildSpec_StaticRouteWithoutManifestVarsUsesGlobalVars(t *testing.T) {
	sources := map[string]func(t *testing.T) string{
		"loose bot": func(t *testing.T) string {
			path := filepath.Join(t.TempDir(), "solo.bot")
			writeDispatcherBot(t, path, idleBot)
			return path
		},
		"bundle without dispatch_vars": func(t *testing.T) string {
			return writeStaticBundle(t, t.TempDir(), "feature-dev", "name: feature-dev\n")
		},
	}
	for name, source := range sources {
		t.Run(name, func(t *testing.T) {
			cfg := globalVarsConfig()
			cfg.AssigneeWorkflows = map[string]string{"feature-dev": source(t)}
			d := routedDispatcher(t, cfg)

			iss := tracker.Issue{ID: "i-1", Title: "T", Body: "B", Bot: "feature-dev"}
			assertVars(t, specVars(d, cfg, iss), map[string]any{"issue_title": "T"})
		})
	}
}

// The card's own value wins even when it is blank: it is never replaced by the
// card's text.
func TestBuildSpec_BlankBotArgsPromptIsPassedAsIs(t *testing.T) {
	botsDir := filepath.Join(t.TempDir(), "bots")
	writeStaticBundle(t, botsDir, "feature-dev", featureDevManifest)
	d := varsDispatcher(t, botsDir)
	cfg := globalVarsConfig()

	for _, blank := range []string{"  ", ""} {
		iss := tracker.Issue{ID: "i-1", Title: "T", Body: "B", Bot: "feature-dev",
			BotArgs: map[string]string{"feature_prompt": blank}}
		assertVars(t, specVars(d, cfg, iss), featureDevVars(iss, blank))
	}
}

// No assignee_dispatch entry and no manifest: the bot's name alone brings no
// feature_prompt.
func TestBuildSpec_FeatureDevWithoutManifestGetsNoPrompt(t *testing.T) {
	d := newMinimalDispatcher(t)
	cfg := globalVarsConfig()
	cfg.Workflow = "/tmp/default.bot"

	for _, bot := range routeSpellings {
		iss := tracker.Issue{ID: "i-" + bot, Title: "T", Body: "B", Bot: bot}
		assertVars(t, specVars(d, cfg, iss), map[string]any{"issue_title": "T"})
	}
}

// An assignee_dispatch entry replaces the vars wholesale: one without
// feature_prompt gets none, from the card or from the manifest.
func TestBuildSpec_AssigneeDispatchWithoutPromptGetsNone(t *testing.T) {
	botsDir := filepath.Join(t.TempDir(), "bots")
	writeStaticBundle(t, botsDir, "feature-dev", featureDevManifest)
	d := varsDispatcher(t, botsDir)
	cfg := globalVarsConfig()
	cfg.AssigneeDispatch = map[string]DispatchConfig{
		"feature-dev": {Vars: map[string]string{"workspace_dir": "{{dispatcher.workspace_path}}"}},
	}

	iss := tracker.Issue{ID: "i-1", Title: "T", Body: "B", Bot: "feature-dev"}
	assertVars(t, specVars(d, cfg, iss), map[string]any{"workspace_dir": "/tmp/ws"})
}

// The manifest template is rendered as written: an empty body leaves the
// trailing blank line in place.
func TestBuildSpec_ManifestPromptIsNotTrimmed(t *testing.T) {
	botsDir := filepath.Join(t.TempDir(), "bots")
	writeStaticBundle(t, botsDir, "feature-dev", featureDevManifest)
	d := varsDispatcher(t, botsDir)

	iss := tracker.Issue{ID: "i-1", Title: "T", Body: "", Bot: "feature-dev"}
	assertVars(t, specVars(d, globalVarsConfig(), iss), featureDevVars(iss, "T\n\n"))
}

// The shipped bot file and manifest, as a static route: an edit of the
// manifest's dispatch_vars that changes what a board card gets fails here.
func TestBuildSpec_StaticRouteOnShippedFeatureDevBindsItsManifestVars(t *testing.T) {
	mainBot, err := filepath.Abs(filepath.Join("..", "..", "bots", "feature-dev", "main.bot"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := globalVarsConfig()
	cfg.AssigneeWorkflows = map[string]string{"feature-dev": mainBot}
	d := routedDispatcher(t, cfg)

	iss := tracker.Issue{ID: "i-shipped", Title: "T", Body: "B", Bot: "feature-dev"}
	assertVars(t, specVars(d, cfg, iss), featureDevVars(iss, "T\n\nB"))
}
