package server

import (
	"os"
	"path/filepath"
	"testing"
)

// The binary no longer carries recipes of its own, so a workflow path that is
// neither on disk nor in a cache an earlier release left is not resolved.
func TestResolveWorkflowPathHasNoBuiltInRecipes(t *testing.T) {
	srv := &Server{cfg: Config{StoreDir: t.TempDir()}}
	if got, err := srv.resolveWorkflowPath("feature-dev/main.bot", ""); err == nil {
		t.Fatalf("a built-in recipe name was resolved to %q: the binary carries none", got)
	}
}

// A run launched by name under an earlier release has its recipe cached under
// <store>/embedded-recipes/. It keeps resuming from those bytes; nothing new is
// ever written there.
func TestResolveWorkflowPathServesARecipeAnEarlierReleaseCached(t *testing.T) {
	store := t.TempDir()
	srv := &Server{cfg: Config{StoreDir: store}}
	cached := filepath.Join(store, "embedded-recipes", "feature-dev", "main.bot")
	if err := os.MkdirAll(filepath.Dir(cached), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cached, []byte("workflow x:\n  entry: done\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := srv.resolveWorkflowPath("feature-dev/main.bot", "")
	if err != nil {
		t.Fatalf("a cached recipe must still resolve: %v", err)
	}
	if got != cached {
		t.Fatalf("resolved to %q, want the cached copy %q", got, cached)
	}

	// A path that climbs out of the cache, or names a directory, is not served.
	for _, name := range []string{"../escape.bot", "feature-dev", "nope/main.bot"} {
		if got, ok := srv.resolveCachedEmbeddedRecipe(name); ok {
			t.Errorf("resolveCachedEmbeddedRecipe(%q) = %q, want a miss", name, got)
		}
	}
}

// A server with neither a store nor a work directory reads the recipe cache
// under the OS temp dir.
func TestResolveCachedEmbeddedRecipeFallsBackToTheTempDirWithoutAStore(t *testing.T) {
	tmp := t.TempDir()
	// os.TempDir reads TMP, then TEMP, on Windows and TMPDIR elsewhere.
	for _, name := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(name, tmp)
	}
	srv := &Server{cfg: Config{}}
	fallback := filepath.Join(tmp, "iterion-embedded-recipes")
	cached := filepath.Join(fallback, "embedded-recipes", "feature-dev", "main.bot")
	writeRecipeCopy(t, cached)
	writeRecipeCopy(t, filepath.Join(fallback, "escape.bot"))

	got, ok := srv.resolveCachedEmbeddedRecipe("feature-dev/main.bot")
	if !ok || got != cached {
		t.Fatalf("resolveCachedEmbeddedRecipe = %q, %v, want the copy %q", got, ok, cached)
	}
	for _, name := range []string{"../escape.bot", "feature-dev"} {
		if got, ok := srv.resolveCachedEmbeddedRecipe(name); ok {
			t.Errorf("resolveCachedEmbeddedRecipe(%q) = %q, want a miss", name, got)
		}
	}
}

// Legacy resume recovery trusts an absolute path only when it names a file
// inside a cache the server owns.
func TestIsServerOwnedWorkflowCacheTakesOnlyFilesInTheRecipeCache(t *testing.T) {
	store := t.TempDir()
	srv := &Server{cfg: Config{StoreDir: store}}
	cached := filepath.Join(store, "embedded-recipes", "feature-dev", "main.bot")
	outside := filepath.Join(store, "feature-dev", "main.bot")
	sibling := filepath.Join(store, "embedded-recipes-old", "feature-dev", "main.bot")
	for _, p := range []string{cached, outside, sibling} {
		writeRecipeCopy(t, p)
	}

	if !srv.isServerOwnedWorkflowCache(cached) {
		t.Errorf("isServerOwnedWorkflowCache(%q) = false, want true", cached)
	}
	for _, p := range []string{outside, sibling, filepath.Dir(cached), "feature-dev/main.bot"} {
		if srv.isServerOwnedWorkflowCache(p) {
			t.Errorf("isServerOwnedWorkflowCache(%q) = true, want false", p)
		}
	}
}

func writeRecipeCopy(t *testing.T, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("workflow x:\n  entry: done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
