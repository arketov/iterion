package store

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// writeCachedRecipe lays a copy down the way an earlier release did,
// <store>/embedded-recipes/<name>, and returns its path. The directory name is
// spelled out: it is the on-disk format, not whatever the constant says.
func writeCachedRecipe(t *testing.T, store, name string) string {
	t.Helper()
	dst := filepath.Join(store, "embedded-recipes", filepath.FromSlash(name))
	writeRecipeFile(t, dst)
	return dst
}

func writeRecipeFile(t *testing.T, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("workflow x:\n  entry: done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// treeUnder lists every path under root, root excluded.
func treeUnder(t *testing.T, root string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != root {
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func wantRecipeMiss(t *testing.T, store, name string) {
	t.Helper()
	if got, ok := CachedRecipePath(store, name); ok || got != "" {
		t.Errorf("CachedRecipePath(%q, %q) = %q, %v, want a miss", store, name, got, ok)
	}
}

func TestCachedRecipePathServesTheCopy(t *testing.T) {
	store := t.TempDir()
	want := writeCachedRecipe(t, store, "feature-dev/main.bot")

	got, ok := CachedRecipePath(store, "feature-dev/main.bot")
	if !ok || got != want {
		t.Fatalf("CachedRecipePath = %q, %v, want %q, true", got, ok, want)
	}
}

func TestCachedRecipePathFoldsDotSegments(t *testing.T) {
	store := t.TempDir()
	deep := writeCachedRecipe(t, store, "a/b/c.bot")
	main := writeCachedRecipe(t, store, "feature-dev/main.bot")

	for name, want := range map[string]string{
		"a/b/c.bot":                 deep,
		"./feature-dev/main.bot":    main,
		"feature-dev/x/../main.bot": main,
	} {
		if got, ok := CachedRecipePath(store, name); !ok || got != want {
			t.Errorf("CachedRecipePath(%q) = %q, %v, want %q, true", name, got, ok, want)
		}
	}
}

func TestCachedRecipePathMissesWithoutACopyAndCreatesNothing(t *testing.T) {
	root := t.TempDir()

	noCopy := filepath.Join(root, "no-copy")
	writeCachedRecipe(t, noCopy, "other/main.bot")
	noCache := filepath.Join(root, "no-cache")
	if err := os.MkdirAll(noCache, 0o755); err != nil {
		t.Fatal(err)
	}
	noStore := filepath.Join(root, "no-store")
	fileStore := filepath.Join(root, "file-store")
	writeRecipeFile(t, fileStore)

	before := treeUnder(t, root)
	for _, store := range []string{noCopy, noCache, noStore, fileStore} {
		wantRecipeMiss(t, store, "feature-dev/main.bot")
	}
	if after := treeUnder(t, root); !slices.Equal(before, after) {
		t.Errorf("a miss changed the tree:\nbefore %v\nafter  %v", before, after)
	}
}

func TestCachedRecipePathNeverServesADirectory(t *testing.T) {
	store := t.TempDir()
	writeCachedRecipe(t, store, "feature-dev/main.bot")

	wantRecipeMiss(t, store, "feature-dev")
	wantRecipeMiss(t, store, "feature-dev/")
}

func TestCachedRecipePathMissesOnEmptyAndDotNames(t *testing.T) {
	store := t.TempDir()
	writeCachedRecipe(t, store, "feature-dev/main.bot")

	for _, name := range []string{"", ".", "./"} {
		wantRecipeMiss(t, store, name)
	}
}

func TestCachedRecipePathNeverClimbsOutOfTheCache(t *testing.T) {
	store := t.TempDir()
	writeCachedRecipe(t, store, "feature-dev/main.bot")
	// A real file one level above the cache: a climbing name would reach it.
	writeRecipeFile(t, filepath.Join(store, "x.bot"))

	for _, name := range []string{"..", "../x.bot", "feature-dev/../../x.bot"} {
		wantRecipeMiss(t, store, name)
	}
}

func TestCachedRecipePathNeverServesAnAbsoluteName(t *testing.T) {
	store := t.TempDir()
	inside := writeCachedRecipe(t, store, "feature-dev/main.bot")
	outside := filepath.Join(t.TempDir(), "main.bot")
	writeRecipeFile(t, outside)

	wantRecipeMiss(t, store, inside)
	wantRecipeMiss(t, store, outside)
}

func TestCachedRecipePathNeverServesARootedName(t *testing.T) {
	store := t.TempDir()
	writeCachedRecipe(t, store, "feature-dev/main.bot")

	wantRecipeMiss(t, store, "/feature-dev/main.bot")
}

// An empty store directory would make the cache relative to wherever the
// process stands. Not parallel: it changes the working directory.
func TestCachedRecipePathWithoutAStoreNeverReadsTheWorkingDirectory(t *testing.T) {
	cwd := t.TempDir()
	writeCachedRecipe(t, cwd, "feature-dev/main.bot")
	t.Chdir(cwd)

	wantRecipeMiss(t, "", "feature-dev/main.bot")
}

func TestRecipeCacheDirIsEmbeddedRecipesUnderTheStore(t *testing.T) {
	store := t.TempDir()

	if RecipeCacheDirName != "embedded-recipes" {
		t.Errorf("RecipeCacheDirName = %q, want embedded-recipes", RecipeCacheDirName)
	}
	if got, want := RecipeCacheDir(store), filepath.Join(store, "embedded-recipes"); got != want {
		t.Errorf("RecipeCacheDir(%q) = %q, want %q", store, got, want)
	}
	if got := RecipeCacheDir(""); got != "" {
		t.Errorf("RecipeCacheDir(\"\") = %q, want empty", got)
	}
}

func TestCachedRecipePathOnlyReads(t *testing.T) {
	store := t.TempDir()
	inside := writeCachedRecipe(t, store, "feature-dev/main.bot")
	writeCachedRecipe(t, store, "a/b/c.bot")
	writeRecipeFile(t, filepath.Join(store, "x.bot"))

	before := treeUnder(t, store)
	for _, name := range []string{
		"feature-dev/main.bot", "a/b/c.bot", "./feature-dev/main.bot", "feature-dev/x/../main.bot",
		"nope/main.bot", "feature-dev", "feature-dev/", "", ".", "./",
		"..", "../x.bot", "feature-dev/../../x.bot", inside, "/feature-dev/main.bot",
	} {
		CachedRecipePath(store, name)
	}
	if after := treeUnder(t, store); !slices.Equal(before, after) {
		t.Errorf("reading the cache changed the store:\nbefore %v\nafter  %v", before, after)
	}
}

func TestCachedRecipePathReadsWindowsNames(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip(`"\" separates path segments on Windows only`)
	}
	store := t.TempDir()
	want := writeCachedRecipe(t, store, "feature-dev/main.bot")

	if got, ok := CachedRecipePath(store, `feature-dev\main.bot`); !ok || got != want {
		t.Errorf(`CachedRecipePath(feature-dev\main.bot) = %q, %v, want %q, true`, got, ok, want)
	}
	// A drive-relative name has no copy; a rooted one is not absolute to Go on
	// Windows and would otherwise be read as a name inside the cache.
	wantRecipeMiss(t, store, "C:foo")
	wantRecipeMiss(t, store, `\feature-dev\main.bot`)
}
