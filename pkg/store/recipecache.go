package store

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

// The recipe cache of a run store: <store>/embedded-recipes/<name>, where an
// earlier release wrote the source of a recipe it launched by name, so the run
// remembers a relative name such as "feature-dev/main.bot". The format is
// frozen and only read: nothing writes, migrates or prunes it, and the cloud
// store has no twin of it. This file holds the one set of rules for reading it.

// RecipeCacheDirName is the directory of the recipe cache under a run store.
const RecipeCacheDirName = "embedded-recipes"

// RecipeCacheDir returns the recipe cache of the run store storeDir, or "" for
// an empty storeDir. It creates nothing.
func RecipeCacheDir(storeDir string) string {
	if storeDir == "" {
		return ""
	}
	return filepath.Join(storeDir, RecipeCacheDirName)
}

// CachedRecipePath returns the copy of the recipe name in the recipe cache of
// storeDir and whether there is one. name is the saved workflow path, relative
// and "/"-separated (Windows also reads "\"); "." and ".." are folded before
// the lookup. It misses — "", false — on an empty storeDir or name, an absolute
// or rooted name, a name that folds to "." or climbs out of the cache, and
// when there is no file there or it is a directory. The returned path is the
// cache directory joined with the folded name, relative when storeDir is. The
// file is neither opened nor compared with anything.
func CachedRecipePath(storeDir, name string) (string, bool) {
	cacheRoot := RecipeCacheDir(storeDir)
	if cacheRoot == "" || name == "" || filepath.IsAbs(name) {
		return "", false
	}
	rel := path.Clean(filepath.ToSlash(name))
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "/") {
		return "", false
	}
	dst := filepath.Join(cacheRoot, filepath.FromSlash(rel))
	if info, err := os.Stat(dst); err != nil || info.IsDir() {
		return "", false
	}
	return dst, true
}
