package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// This file holds the Wails-free logic of the PickWorkflowFile binding
// (bindings.go). It lives outside the `desktop` build tag so its tests run in
// the ordinary `go test` pass; the binding itself is a thin wrapper that
// supplies the real Wails dialog call.

const (
	workflowFileDialogTitle       = "Open workflow file"
	workflowFileFilterDisplayName = "Workflow files (*.bot)"
	workflowFileFilterPattern     = "*.bot"
	workflowFileDialogErrorPrefix = "open dialog: "
)

// fileDialogFilter is one entry of the dialog's file-type list. Pattern is a
// semicolon-separated list of "*.ext" globs (the Wails format).
type fileDialogFilter struct {
	DisplayName string
	Pattern     string
}

// openFileDialogParams are the parameters of a "pick one file" dialog.
// Hidden-file display and folder creation are deliberately absent: they are
// left to the platform defaults.
type openFileDialogParams struct {
	Title            string
	DefaultDirectory string
	DefaultFilename  string
	Filters          []fileDialogFilter
}

// openFileDialogFunc shows an OS dialog that picks exactly one file and
// returns the chosen path ("" on cancel) and an error on dialog failure. It
// is the single boundary with the OS and the seam tests replace.
type openFileDialogFunc func(params openFileDialogParams) (string, error)

// workflowDialogInitialDir returns the directory to seed the dialog with, or
// "" when initialDir is unusable. It is usable only when it is non-empty,
// absolute for the running OS and, after symlink resolution, an existing
// directory. The resolved path is returned because Wails checks the default
// directory without following links. Only directory metadata is read.
func workflowDialogInitialDir(initialDir string) string {
	if initialDir == "" || !filepath.IsAbs(initialDir) {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(initialDir)
	if err != nil {
		return ""
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return ""
	}
	return resolved
}

// pickWorkflowFile shows the "Open workflow file" dialog exactly once via
// show and interprets the result: a chosen path is returned unchanged, a
// cancel ("" with no error) yields "" and nil, and a dialog failure yields ""
// and an "open dialog: <cause>" error even if show also returned a path.
func pickWorkflowFile(initialDir string, show openFileDialogFunc) (string, error) {
	path, err := show(openFileDialogParams{
		Title:            workflowFileDialogTitle,
		DefaultDirectory: workflowDialogInitialDir(initialDir),
		Filters: []fileDialogFilter{{
			DisplayName: workflowFileFilterDisplayName,
			Pattern:     workflowFileFilterPattern,
		}},
	})
	if err != nil {
		return "", fmt.Errorf("%s%w", workflowFileDialogErrorPrefix, err)
	}
	return path, nil
}
