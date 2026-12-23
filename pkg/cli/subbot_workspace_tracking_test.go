package cli

import (
	"context"
	"io"
	"path/filepath"
	"testing"

	"github.com/arketov/iterion/internal/gittest"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/workspacetrack"
)

// A sub-bot working in its parent's tree decides from its own workflow whether
// it captures: the parent's `workspace_tracking` is not handed down, in either
// direction. Driven through the real `iterion run` sub-bot wiring.
func TestLocalSubbotChildResolvesItsOwnWorkspaceTracking(t *testing.T) {
	const off = "  workspace_tracking: off\n"
	for _, tc := range []struct {
		name                  string
		parentProp, childProp string
		parentOff, childOff   bool
	}{
		{name: "parent off, child unset", parentProp: off, parentOff: true},
		{name: "parent unset, child off", childProp: off, childOff: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ITERION_SANDBOX_DEFAULT", "none")
			t.Setenv("ITERION_WORKSPACE_TRACK", "")
			t.Chdir(gittest.SourceRepo(t))

			botDir := t.TempDir()
			rootPath := filepath.Join(botDir, "root.bot")
			writeFile(t, rootPath, `schema child_result:
  value: string

subbot produce:
  source: "child.bot"
  output: child_result

tool after:
  command: "true"

workflow root:
  worktree: none
`+tc.parentProp+`  entry: produce
  produce -> after
  after -> done
`)
			writeFile(t, filepath.Join(botDir, "child.bot"), `schema child_result:
  value: string

tool commit_it:
  command: "true"
  output: child_result

workflow child:
  worktree: auto
`+tc.childProp+`  entry: commit_it
  commit_it -> done
`)

			storeDir := filepath.Join(t.TempDir(), "store")
			exec := &committingExecutor{commitIn: "commit_it", dirs: map[string]string{}}
			if err := RunRun(context.Background(), RunOptions{
				File:     rootPath,
				StoreDir: storeDir,
				RunID:    "run-tracking-parent",
				Executor: exec,
			}, &Printer{W: io.Discard, Format: OutputJSON}); err != nil {
				t.Fatalf("RunRun: %v", err)
			}

			s, err := store.New(storeDir)
			if err != nil {
				t.Fatalf("store.New: %v", err)
			}
			children, err := s.ListChildRuns(context.Background(), "run-tracking-parent")
			if err != nil || len(children) != 1 {
				t.Fatalf("ListChildRuns = %v, %v, want one child", children, err)
			}

			tr := workspacetrack.NewNative(storeDir)
			for _, run := range []struct {
				who, id string
				off     bool
			}{
				{who: "parent", id: "run-tracking-parent", off: tc.parentOff},
				{who: "child", id: children[0], off: tc.childOff},
			} {
				if got := tr.Head(run.id) == ""; got != run.off {
					t.Errorf("%s has no snapshot = %v, want %v", run.who, got, run.off)
				}
				events, err := s.LoadEvents(context.Background(), run.id)
				if err != nil {
					t.Fatalf("LoadEvents(%s): %v", run.who, err)
				}
				started := 0
				for _, ev := range events {
					if ev.Type != store.EventRunStarted {
						continue
					}
					started++
					got, present := ev.Data[runtime.WorkspaceTrackingOffKey]
					switch {
					case run.off && got != runtime.WorkspaceTrackingOffByWorkflow:
						t.Errorf("%s run_started %s = %v, want %q", run.who, runtime.WorkspaceTrackingOffKey, got, runtime.WorkspaceTrackingOffByWorkflow)
					case !run.off && present:
						t.Errorf("%s run_started carries %s = %v, want no key", run.who, runtime.WorkspaceTrackingOffKey, got)
					}
				}
				if started != 1 {
					t.Errorf("%s run_started events = %d, want 1", run.who, started)
				}
			}
		})
	}
}
