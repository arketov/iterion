package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeFileDialog records the parameters and call count of the replaced dialog
// and returns a canned result.
type fakeFileDialog struct {
	path   string
	err    error
	calls  int
	params openFileDialogParams
}

func (f *fakeFileDialog) show(p openFileDialogParams) (string, error) {
	f.calls++
	f.params = p
	return f.path, f.err
}

// pickOnce runs the logic once and asserts the dialog was shown exactly once.
func pickOnce(t *testing.T, initialDir string, f *fakeFileDialog) (string, error) {
	t.Helper()
	got, err := pickWorkflowFile(initialDir, f.show)
	if f.calls != 1 {
		t.Fatalf("dialog shown %d times, want exactly 1", f.calls)
	}
	return got, err
}

func TestPickWorkflowFile_ReturnsWindowsPathOfMissingFileAsIs(t *testing.T) {
	want := `C:\proj\absent\flow.bot`
	got, err := pickOnce(t, "", &fakeFileDialog{path: want})
	if err != nil || got != want {
		t.Fatalf("got (%q, %v), want (%q, nil)", got, err, want)
	}
}

func TestPickWorkflowFile_ReturnsPosixPathOfMissingFileAsIs(t *testing.T) {
	want := "/proj/absent/flow.bot"
	got, err := pickOnce(t, "", &fakeFileDialog{path: want})
	if err != nil || got != want {
		t.Fatalf("got (%q, %v), want (%q, nil)", got, err, want)
	}
}

func TestPickWorkflowFile_ReturnsOnlyPathOfExistingFileAndLeavesItUntouched(t *testing.T) {
	file := filepath.Join(t.TempDir(), "flow.bot")
	content := []byte("workflow demo:\n")
	if err := os.WriteFile(file, content, 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pickOnce(t, "", &fakeFileDialog{path: file})
	if err != nil || got != file {
		t.Fatalf("got (%q, %v), want (%q, nil)", got, err, file)
	}
	after, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Fatalf("file metadata changed: before %v/%d, after %v/%d",
			before.ModTime(), before.Size(), after.ModTime(), after.Size())
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != string(content) {
		t.Fatalf("file content changed: %q, %v", data, err)
	}
}

func TestPickWorkflowFile_CancelReturnsEmptyStringWithoutError(t *testing.T) {
	got, err := pickOnce(t, "", &fakeFileDialog{})
	if err != nil || got != "" {
		t.Fatalf("got (%q, %v), want (\"\", nil)", got, err)
	}
}

func TestPickWorkflowFile_DialogFailureReturnsWrappedError(t *testing.T) {
	got, err := pickOnce(t, "", &fakeFileDialog{err: errors.New("no display")})
	if got != "" {
		t.Fatalf("path = %q, want empty", got)
	}
	if err == nil || !strings.Contains(err.Error(), "open dialog:") || !strings.Contains(err.Error(), "no display") {
		t.Fatalf("err = %v, want it to contain \"open dialog:\" and the cause", err)
	}
	if err.Error() != "open dialog: no display" {
		t.Fatalf("err = %q, want exactly %q", err.Error(), "open dialog: no display")
	}
}

func TestPickWorkflowFile_DialogFailureDropsNonEmptyPath(t *testing.T) {
	got, err := pickOnce(t, "", &fakeFileDialog{path: "/tmp/leaked.bot", err: errors.New("boom")})
	if got != "" {
		t.Fatalf("path = %q, want empty on failure", got)
	}
	if err == nil {
		t.Fatal("err = nil, want a failure")
	}
}

func TestPickWorkflowFile_ExistingInitialDirIsPassedToDialog(t *testing.T) {
	dir := t.TempDir()
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeFileDialog{path: "/x/flow.bot"}
	if _, err := pickOnce(t, dir, f); err != nil {
		t.Fatal(err)
	}
	if f.params.DefaultDirectory != want {
		t.Fatalf("DefaultDirectory = %q, want %q", f.params.DefaultDirectory, want)
	}
}

func TestPickWorkflowFile_MissingInitialDirOpensWithoutIt(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone")
	want := "/x/flow.bot"
	f := &fakeFileDialog{path: want}
	got, err := pickOnce(t, missing, f)
	if f.params.DefaultDirectory != "" {
		t.Fatalf("DefaultDirectory = %q, want empty", f.params.DefaultDirectory)
	}
	if err != nil || got != want {
		t.Fatalf("got (%q, %v), want (%q, nil)", got, err, want)
	}
}

func TestPickWorkflowFile_EmptyInitialDirOpensWithoutIt(t *testing.T) {
	f := &fakeFileDialog{path: "/x/flow.bot"}
	if _, err := pickOnce(t, "", f); err != nil {
		t.Fatal(err)
	}
	if f.params.DefaultDirectory != "" {
		t.Fatalf("DefaultDirectory = %q, want empty", f.params.DefaultDirectory)
	}
}

func TestPickWorkflowFile_FileAsInitialDirOpensWithoutIt(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plain.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fakeFileDialog{path: "/x/flow.bot"}
	if _, err := pickOnce(t, file, f); err != nil {
		t.Fatal(err)
	}
	if f.params.DefaultDirectory != "" {
		t.Fatalf("DefaultDirectory = %q, want empty", f.params.DefaultDirectory)
	}
}

func TestPickWorkflowFile_RelativeInitialDirOpensWithoutIt(t *testing.T) {
	// "." exists relative to the process's current directory but is not
	// absolute, so it must be ignored.
	f := &fakeFileDialog{path: "/x/flow.bot"}
	if _, err := pickOnce(t, ".", f); err != nil {
		t.Fatal(err)
	}
	if f.params.DefaultDirectory != "" {
		t.Fatalf("DefaultDirectory = %q, want empty", f.params.DefaultDirectory)
	}
}

func TestPickWorkflowFile_SymlinkInitialDirIsResolvedBeforeDialog(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "real")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	want, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeFileDialog{path: "/x/flow.bot"}
	if _, err := pickOnce(t, link, f); err != nil {
		t.Fatal(err)
	}
	if f.params.DefaultDirectory != want {
		t.Fatalf("DefaultDirectory = %q, want the link target %q", f.params.DefaultDirectory, want)
	}
}

func TestPickWorkflowFile_DialogParameters(t *testing.T) {
	f := &fakeFileDialog{path: "/x/flow.bot"}
	if _, err := pickOnce(t, "", f); err != nil {
		t.Fatal(err)
	}
	p := f.params
	if p.Title != "Open workflow file" {
		t.Errorf("Title = %q, want %q", p.Title, "Open workflow file")
	}
	if len(p.Filters) != 1 {
		t.Fatalf("got %d filters, want exactly 1: %+v", len(p.Filters), p.Filters)
	}
	if p.Filters[0].DisplayName != "Workflow files (*.bot)" || p.Filters[0].Pattern != "*.bot" {
		t.Errorf("filter = %+v, want {Workflow files (*.bot) *.bot}", p.Filters[0])
	}
	if p.DefaultFilename != "" {
		t.Errorf("DefaultFilename = %q, want empty", p.DefaultFilename)
	}
}
