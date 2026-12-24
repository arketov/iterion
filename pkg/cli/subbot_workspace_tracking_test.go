package cli

import (
	"context"
	"io"
	"path/filepath"
	goruntime "runtime"
	"testing"

	"github.com/arketov/iterion/internal/gittest"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/runview"
	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/workspacetrack"
)

// A sub-bot working in its parent's tree decides from its own workflow whether
// it captures: the parent's `workspace_tracking` is not handed down, in either
// direction. Driven through the real `iterion run` sub-bot wiring.
func TestLocalSubbotChildResolvesItsOwnWorkspaceTracking(t *testing.T) {
	// The filesystem store births a sub-bot's run only where it can publish it
	// atomically (store/run_birth_fs_unsupported.go). Elsewhere the two cases
	// are held by TestSubbotChildEngineResolvesItsOwnWorkspaceTracking.
	if goruntime.GOOS != "linux" && goruntime.GOOS != "darwin" {
		t.Skipf("a filesystem store cannot start a sub-bot run on %s", goruntime.GOOS)
	}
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
			assertEachRunFollowsItsOwnTracking(t, s, storeDir,
				trackedRun{who: "parent", id: "run-tracking-parent", off: tc.parentOff},
				trackedRun{who: "child", id: children[0], off: tc.childOff})
		})
	}
}

// The same two cases through a `subbot` node on every platform: the runner
// builds the child's engine as `iterion run` does (its own workflow, the
// store's tracker, the parent's folder) and leaves out only the birth of the
// run as the parent's child.
func TestSubbotChildEngineResolvesItsOwnWorkspaceTracking(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		parentMode, childMode string
		parentOff, childOff   bool
	}{
		{name: "parent off, child unset", parentMode: "off", parentOff: true},
		{name: "parent unset, child off", childMode: "off", childOff: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ITERION_WORKSPACE_TRACK", "")
			workDir := t.TempDir()
			writeFile(t, filepath.Join(workDir, "input.txt"), "content\n")
			storeDir := filepath.Join(t.TempDir(), "store")
			s, err := store.New(storeDir)
			if err != nil {
				t.Fatalf("store.New: %v", err)
			}
			engine := func(wf *ir.Workflow, opts ...runtime.EngineOption) *runtime.Engine {
				opts = append(opts,
					runtime.WithWorkDir(workDir),
					runtime.WithWorkspaceTracker(runview.WorkspaceTrackerFor(storeDir)))
				return runtime.New(wf, s, &committingExecutor{dirs: map[string]string{}}, opts...)
			}
			step := func(name, entry, mode string, node ir.Node) *ir.Workflow {
				return &ir.Workflow{
					Name:              name,
					Entry:             entry,
					WorkspaceTracking: mode,
					Nodes: map[string]ir.Node{
						entry:  node,
						"done": &ir.DoneNode{BaseNode: ir.BaseNode{ID: "done"}},
					},
					Edges: []*ir.Edge{{From: entry, To: "done"}},
				}
			}
			child := step("child", "work", tc.childMode, &ir.ToolNode{BaseNode: ir.BaseNode{ID: "work"}})
			parent := step("parent", "produce", tc.parentMode,
				&ir.SubbotNode{BaseNode: ir.BaseNode{ID: "produce"}, Source: "child.bot"})

			runChild := func(context.Context, runtime.SubbotRequest) (map[string]any, error) {
				// A fresh context: the parent's is bound to the parent's run.
				return map[string]any{}, engine(child).Run(context.Background(), "run-child", nil)
			}
			if err := engine(parent, runtime.WithSubbotRunner(runChild)).Run(context.Background(), "run-parent", nil); err != nil {
				t.Fatalf("Run: %v", err)
			}

			assertEachRunFollowsItsOwnTracking(t, s, storeDir,
				trackedRun{who: "parent", id: "run-parent", off: tc.parentOff},
				trackedRun{who: "child", id: "run-child", off: tc.childOff})
		})
	}
}

// trackedRun names a run and whether its captures are expected to be off.
type trackedRun struct {
	who, id string
	off     bool
}

// assertEachRunFollowsItsOwnTracking holds each run to its own mode: with
// captures off it has no snapshot chain and its run_started names the workflow,
// with them on it has a chain and no such key.
func assertEachRunFollowsItsOwnTracking(t *testing.T, s store.RunStore, storeDir string, runs ...trackedRun) {
	t.Helper()
	tr := workspacetrack.NewNative(storeDir)
	for _, run := range runs {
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
}
