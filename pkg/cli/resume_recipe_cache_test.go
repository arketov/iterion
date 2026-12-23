package cli_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/arketov/iterion/internal/clitest"
	"github.com/arketov/iterion/pkg/bundle"
	"github.com/arketov/iterion/pkg/cli"
	iterruntime "github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/runview"
	"github.com/arketov/iterion/pkg/store"
)

// `iterion resume` without --file for a run launched by recipe name: the saved
// path as is when something is there, else the copy an earlier release left in
// <store>/embedded-recipes, else a refusal that says where it looked.

const cachedRecipeWorkflow = `
workflow recipe:
  worktree: none
  repo_devbox: off
  entry: done
`

// otherRecipeWorkflow compiles too, to another source hash.
const otherRecipeWorkflow = `
workflow other_recipe:
  worktree: none
  repo_devbox: off
  entry: done
`

const (
	recipeName  = "feature-dev/main.bot"
	recipeRunID = "recipe-run"
)

// recipeResume is one scenario: an empty working directory, so a relative saved
// path is not on disk by accident, and an explicit store holding the run.
type recipeResume struct {
	t     *testing.T
	store string
	s     *store.FilesystemRunStore
}

func newRecipeResume(t *testing.T) *recipeResume {
	t.Helper()
	hermeticSandbox(t)
	// Nested, so that a "../" name still resolves inside the test's own tree.
	cwd := filepath.Join(t.TempDir(), "outer", "cwd")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	storeDir := filepath.Join(t.TempDir(), "store")
	s, err := store.New(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	return &recipeResume{t: t, store: storeDir, s: s}
}

// cacheDir and cached spell the on-disk format out rather than asking the code
// under test for it.
func (f *recipeResume) cacheDir() string { return filepath.Join(f.store, "embedded-recipes") }

func (f *recipeResume) cached(name, body string) string {
	f.t.Helper()
	return f.write(filepath.Join(f.cacheDir(), filepath.FromSlash(name)), body)
}

func (f *recipeResume) write(path, body string) string {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return path
}

// hashOf is the source hash a launch of the workflow at path records.
func (f *recipeResume) hashOf(path string) string {
	f.t.Helper()
	_, hash, _, err := runview.CompileWorkflowPath(path, "", store.RunTrustDefault)
	if err != nil {
		f.t.Fatal(err)
	}
	return hash
}

// hashOfSource is hashOf for bytes that are nowhere the resume could look.
func (f *recipeResume) hashOfSource(body string) string {
	f.t.Helper()
	return f.hashOf(f.write(filepath.Join(f.t.TempDir(), "main.bot"), body))
}

// park leaves a failed_resumable run whose saved workflow path is filePath.
func (f *recipeResume) park(filePath, hash string) {
	f.t.Helper()
	ctx := context.Background()
	if _, err := f.s.CreateRun(ctx, recipeRunID, "recipe", nil); err != nil {
		f.t.Fatal(err)
	}
	if err := f.s.SaveCheckpoint(ctx, recipeRunID, &store.Checkpoint{NodeID: "done"}); err != nil {
		f.t.Fatal(err)
	}
	if err := f.s.UpdateRunStatus(ctx, recipeRunID, store.RunStatusFailedResumable, "interrupted"); err != nil {
		f.t.Fatal(err)
	}
	f.edit(func(r *store.Run) {
		r.FilePath = filePath
		r.WorkflowHash = hash
	})
}

func (f *recipeResume) edit(mutate func(*store.Run)) {
	f.t.Helper()
	r := f.run()
	mutate(r)
	if err := f.s.SaveRun(context.Background(), r); err != nil {
		f.t.Fatal(err)
	}
}

func (f *recipeResume) run() *store.Run {
	f.t.Helper()
	r, err := f.s.LoadRun(context.Background(), recipeRunID)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// resume runs `iterion resume` and holds it, in every scenario, to leaving the
// recipe cache as it found it — absent included.
func (f *recipeResume) resume(file string, force bool) error {
	f.t.Helper()
	before := f.cacheTree()
	p, out := clitest.NewTestPrinter(cli.OutputHuman)
	err := cli.RunResumeWithFile(context.Background(), file,
		cli.ResumeOptions{RunID: recipeRunID, StoreDir: f.store, Force: force}, p)
	if after := f.cacheTree(); (before == nil) != (after == nil) || !maps.Equal(before, after) {
		f.t.Errorf("the resume changed the recipe cache:\nbefore %v\nafter  %v", before, after)
	}
	if strings.Contains(out.String(), "embedded-recipes") {
		f.t.Errorf("a resume says nothing new about the cache:\n%s", out.String())
	}
	return err
}

// cacheTree is every entry of the recipe cache with its content, nil without a
// cache directory.
func (f *recipeResume) cacheTree() map[string]string {
	f.t.Helper()
	if _, err := os.Stat(f.cacheDir()); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	tree := map[string]string{}
	err := filepath.WalkDir(f.cacheDir(), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			tree[path+string(filepath.Separator)] = ""
			return nil
		}
		body, err := os.ReadFile(path)
		tree[path] = string(body)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return tree
}

func (f *recipeResume) wantFinished(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatalf("resume: %v", err)
	}
	if r := f.run(); r.Status != store.RunStatusFinished {
		f.t.Fatalf("run status = %s, want finished", r.Status)
	}
}

func (f *recipeResume) wantStillResumable() {
	f.t.Helper()
	if r := f.run(); r.Status != store.RunStatusFailedResumable {
		f.t.Errorf("run status = %s, want failed_resumable", r.Status)
	}
}

// wantMissingCopy holds err to the refusal, word for word and in its class: a
// missing file (exit code 1), not user input (exit code 2).
func (f *recipeResume) wantMissingCopy(err error, savedPath string) {
	f.t.Helper()
	want := fmt.Sprintf(`cannot read file: workflow "%s" of run %s is not on disk and has no copy in %s; pass --file <path to the workflow>`,
		savedPath, recipeRunID, f.cacheDir())
	if err == nil || err.Error() != want {
		f.t.Fatalf("resume: %v\nwant: %s", err, want)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		f.t.Errorf("the refusal must answer errors.Is(err, fs.ErrNotExist): %v", err)
	}
	if errors.Is(err, cli.ErrUserInput) {
		f.t.Errorf("the refusal must not be a user-input error: %v", err)
	}
}

// wantOpenError holds err to the workflow open's own refusal of path, which
// knows nothing of the recipe cache.
func (f *recipeResume) wantOpenError(err error, path string) {
	f.t.Helper()
	if err == nil {
		f.t.Fatalf("resume succeeded, want the open error of %s", path)
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "cannot read file: open ") || !strings.Contains(msg, path) {
		f.t.Errorf("err = %v, want the open error of %s", err, path)
	}
	if strings.Contains(msg, "pass --file") || strings.Contains(msg, f.cacheDir()) {
		f.t.Errorf("err = %v, want no word of the recipe cache", err)
	}
	if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, cli.ErrUserInput) {
		f.t.Errorf("err = %v, want a missing file that is not user input", err)
	}
}

func TestResume_takesTheCachedCopyOfARecipeThatIsNotOnDisk(t *testing.T) {
	f := newRecipeResume(t)
	f.park(recipeName, f.hashOf(f.cached(recipeName, cachedRecipeWorkflow)))
	before := f.run()

	f.wantFinished(f.resume("", false))

	after := f.run()
	if after.ID != before.ID || after.FilePath != recipeName || after.WorkflowHash != before.WorkflowHash {
		t.Errorf("resume rewrote the run: id %q, file_path %q, hash %q; want %q, %q, %q",
			after.ID, after.FilePath, after.WorkflowHash, before.ID, recipeName, before.WorkflowHash)
	}
}

func TestResume_theCachedCopyResolvesItsFragmentsBesideIt(t *testing.T) {
	f := newRecipeResume(t)
	f.cached("feature-dev/lib/part.bot", "schema verdict:\n  ok: bool\n")
	main := f.cached(recipeName, "import \"lib/part.bot\"\n"+cachedRecipeWorkflow)
	f.park(recipeName, f.hashOf(main))

	f.wantFinished(f.resume("", false))
}

func TestResume_aFileOnDiskWinsOverTheCachedCopy(t *testing.T) {
	f := newRecipeResume(t)
	f.write(filepath.FromSlash(recipeName), cachedRecipeWorkflow)
	f.cached(recipeName, otherRecipeWorkflow)
	f.park(recipeName, f.hashOf(recipeName))

	// Without --force the hash check would refuse the cached bytes.
	f.wantFinished(f.resume("", false))
}

func TestResume_readsARecipeNameWithBackslashesOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("a backslash is a file name character outside Windows")
	}
	t.Run("relative", func(t *testing.T) {
		f := newRecipeResume(t)
		f.park(`feature-dev\main.bot`, f.hashOf(f.cached(recipeName, cachedRecipeWorkflow)))

		f.wantFinished(f.resume("", false))
	})
	t.Run("rooted without a drive", func(t *testing.T) {
		f := newRecipeResume(t)
		const saved = `\feature-dev\main.bot`
		f.park(saved, f.hashOf(f.cached(recipeName, cachedRecipeWorkflow)))

		f.wantMissingCopy(f.resume("", false), saved)
	})
}

func TestResume_neverReadsOutsideTheRecipeCache(t *testing.T) {
	t.Run("a name climbing out", func(t *testing.T) {
		f := newRecipeResume(t)
		const saved = "../x/main.bot"
		// The bait: where the name leads from the cache directory.
		f.park(saved, f.hashOf(f.write(filepath.Join(f.store, "x", "main.bot"), cachedRecipeWorkflow)))

		f.wantMissingCopy(f.resume("", false), saved)
		f.wantStillResumable()
	})
	t.Run("a directory of the cache", func(t *testing.T) {
		f := newRecipeResume(t)
		f.park("feature-dev", f.hashOf(f.cached(recipeName, cachedRecipeWorkflow)))

		f.wantMissingCopy(f.resume("", false), "feature-dev")
		f.wantStillResumable()
	})
	t.Run("the working directory", func(t *testing.T) {
		f := newRecipeResume(t)
		f.park(".", f.hashOf(f.cached("main.bot", cachedRecipeWorkflow)))

		// "." exists, so it is opened as it is and refused as a directory.
		err := f.resume("", false)
		if err == nil || !strings.HasPrefix(err.Error(), "cannot read file:") {
			t.Fatalf("resume of %q: %v, want the open error of a directory", ".", err)
		}
		if strings.Contains(err.Error(), "pass --file") {
			t.Errorf("err = %v, want no recipe cache refusal", err)
		}
		f.wantStillResumable()
	})
}

// oldCLIPath is where an earlier CLI materialised a recipe and what it saved as
// FilePath: an absolute path inside an embedded-recipes directory that is not
// the run store's.
func oldCLIPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "iterion", "embedded-recipes", "feature-dev", "main.bot")
}

func TestResume_anAbsoluteSavedPathNeverReadsTheRecipeCache(t *testing.T) {
	t.Run("the file is there", func(t *testing.T) {
		f := newRecipeResume(t)
		saved := f.write(oldCLIPath(t), cachedRecipeWorkflow)
		f.cached(recipeName, otherRecipeWorkflow)
		f.park(saved, f.hashOf(saved))

		f.wantFinished(f.resume("", false))
	})
	t.Run("the file is gone", func(t *testing.T) {
		f := newRecipeResume(t)
		saved := oldCLIPath(t)
		f.park(saved, f.hashOf(f.cached(recipeName, cachedRecipeWorkflow)))

		f.wantOpenError(f.resume("", false), saved)
		f.wantStillResumable()
	})
}

func TestResume_refusesARecipeWithNoCopy(t *testing.T) {
	t.Run("no cache directory", func(t *testing.T) {
		f := newRecipeResume(t)
		// The bait: the name joined to the store instead of its cache.
		f.park(recipeName, f.hashOf(f.write(filepath.Join(f.store, filepath.FromSlash(recipeName)), cachedRecipeWorkflow)))

		f.wantMissingCopy(f.resume("", false), recipeName)
		f.wantStillResumable()
		if _, err := os.Stat(f.cacheDir()); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the refusal created the cache directory: %v", err)
		}
	})
	t.Run("only another recipe in the cache", func(t *testing.T) {
		f := newRecipeResume(t)
		f.park(recipeName, f.hashOf(f.cached("other/main.bot", cachedRecipeWorkflow)))

		f.wantMissingCopy(f.resume("", false), recipeName)
		f.wantStillResumable()
	})
	t.Run("the copy is in another store", func(t *testing.T) {
		f := newRecipeResume(t)
		// The store the working directory would resolve to, marker included,
		// while the run lives in the store --store-dir names.
		if err := os.MkdirAll(filepath.Join(".iterion", "runs"), 0o755); err != nil {
			t.Fatal(err)
		}
		bait := f.write(filepath.Join(".iterion", "embedded-recipes", filepath.FromSlash(recipeName)), cachedRecipeWorkflow)
		f.park(recipeName, f.hashOf(bait))

		f.wantMissingCopy(f.resume("", false), recipeName)
	})
	t.Run("again, the run untouched", func(t *testing.T) {
		f := newRecipeResume(t)
		f.park(recipeName, f.hashOfSource(cachedRecipeWorkflow))
		doc := filepath.Join(f.store, "runs", recipeRunID, "run.json")
		before, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}

		f.wantMissingCopy(f.resume("", false), recipeName)
		f.wantMissingCopy(f.resume("", false), recipeName)

		after, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		if string(before) != string(after) {
			t.Errorf("the refusal changed the run document:\nbefore %s\nafter  %s", before, after)
		}
	})
}

// The missing copy is refused where a missing file always was: what refused a
// resume before that still refuses it first, in its own words.
func TestResume_statusAndAnswersAreRefusedBeforeTheMissingCopy(t *testing.T) {
	for _, tc := range []struct {
		status store.RunStatus
		want   string
	}{
		{store.RunStatusFinished, `run "recipe-run" cannot be resumed (status: finished)`},
		{store.RunStatusPausedWaitingHuman, "no answers provided; use --answers-file or --answer key=value"},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			f := newRecipeResume(t)
			f.park(recipeName, f.hashOfSource(cachedRecipeWorkflow))
			f.edit(func(r *store.Run) { r.Status = tc.status })

			if err := f.resume("", false); err == nil || err.Error() != tc.want {
				t.Fatalf("resume: %v, want %q", err, tc.want)
			}
		})
	}
}

func TestResume_anExplicitFileBypassesTheRecipeCache(t *testing.T) {
	t.Run("an existing file", func(t *testing.T) {
		f := newRecipeResume(t)
		file := f.write(filepath.Join(t.TempDir(), "main.bot"), cachedRecipeWorkflow)
		f.cached(recipeName, otherRecipeWorkflow)
		f.park(recipeName, f.hashOf(file))

		f.wantFinished(f.resume(file, false))
	})
	t.Run("a missing file", func(t *testing.T) {
		f := newRecipeResume(t)
		file := filepath.Join(t.TempDir(), "main.bot")
		f.park(recipeName, f.hashOf(f.cached(recipeName, cachedRecipeWorkflow)))

		f.wantOpenError(f.resume(file, false), file)
		f.wantStillResumable()
	})
}

// parkBundle parks a recipe-named run that also recorded bundlePath.
func (f *recipeResume) parkBundle(bundlePath, hash string) {
	f.t.Helper()
	f.park(recipeName, hash)
	f.edit(func(r *store.Run) { r.BundlePath = bundlePath })
}

// recipeBundle is a bundle directory and the source hash of its entry.
func (f *recipeResume) recipeBundle() (dir, hash string) {
	f.t.Helper()
	dir = filepath.Join(f.t.TempDir(), "bundle")
	f.write(filepath.Join(dir, "manifest.yaml"), "name: recipe-bundle\nversion: 1.0.0\nschema_version: 1\n")
	main := f.write(filepath.Join(dir, "main.bot"), cachedRecipeWorkflow)
	b, err := bundle.OpenDir(dir)
	if err != nil {
		f.t.Fatal(err)
	}
	_, hash, err = runview.CompileBundleWorkflow(main, b, "", store.RunTrustDefault)
	if err != nil {
		f.t.Fatal(err)
	}
	return dir, hash
}

func TestResume_aBundleRunStillResumesFromItsBundle(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cached bool
	}{{"no copy in the cache", false}, {"a copy in the cache", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRecipeResume(t)
			if tc.cached {
				f.cached(recipeName, otherRecipeWorkflow)
			}
			f.parkBundle(f.recipeBundle())

			f.wantFinished(f.resume("", false))
			if r := f.run(); r.FilePath != recipeName {
				t.Errorf("file_path = %q, want %q", r.FilePath, recipeName)
			}
		})
	}
}

// A recorded bundle path that is a plain .bot file opens no bundle: the saved
// path is what compiles, so the copy stands in for it and a miss is left to the
// open.
func TestResume_aBundlePathThatIsNoBundleCompilesTheSavedPathOrItsCopy(t *testing.T) {
	t.Run("a copy in the cache", func(t *testing.T) {
		f := newRecipeResume(t)
		plain := f.write(filepath.Join(t.TempDir(), "launched.bot"), cachedRecipeWorkflow)
		f.parkBundle(plain, f.hashOf(f.cached(recipeName, cachedRecipeWorkflow)))

		f.wantFinished(f.resume("", false))
	})
	t.Run("no copy in the cache", func(t *testing.T) {
		f := newRecipeResume(t)
		plain := f.write(filepath.Join(t.TempDir(), "launched.bot"), cachedRecipeWorkflow)
		f.parkBundle(plain, f.hashOf(plain))

		f.wantOpenError(f.resume("", false), filepath.FromSlash(recipeName))
		f.wantStillResumable()
	})
}

func TestResume_aStaleCachedCopyNeedsForce(t *testing.T) {
	f := newRecipeResume(t)
	f.cached(recipeName, otherRecipeWorkflow)
	f.park(recipeName, f.hashOfSource(cachedRecipeWorkflow))

	if err := f.resume("", false); !iterruntime.IsWorkflowSourceChanged(err) {
		t.Fatalf("resume over a stale copy: %v, want the source refusal", err)
	}
	f.wantStillResumable()

	f.wantFinished(f.resume("", true))
	if r := f.run(); r.ID != recipeRunID || r.FilePath != recipeName {
		t.Errorf("the forced resume rewrote the run: id %q, file_path %q", r.ID, r.FilePath)
	}
}
