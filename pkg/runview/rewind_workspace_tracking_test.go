package runview

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dsl/ir"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/workspacetrack"
)

// The acceptance bots of the reader scenarios. Their tool nodes' work is done
// by writingExecutor; the commands are never run.

// botLine: a writes a.txt, gate h1, b writes b.txt, gate h2, c writes c.txt,
// gate h3.
const botLine = `schema verdict:
  approved: bool

tool a:
  command: "true"

human h1:
  output: verdict
  interaction: human

tool b:
  command: "true"

human h2:
  output: verdict
  interaction: human

tool c:
  command: "true"

human h3:
  output: verdict
  interaction: human

workflow line:
  worktree: none
  entry: a
  a -> h1
  h1 -> b
  b -> h2
  h2 -> c
  c -> h3
  h3 -> done
`

// botCycle: w writes w<pass>.txt, gate h; a refusal runs another pass.
const botCycle = `schema verdict:
  approved: bool

tool w:
  command: "true"

human h:
  output: verdict
  interaction: human

workflow cycle:
  worktree: none
  entry: w
  w -> h
  h -> done when approved
  h -> w as passes(5) when not approved
`

// botNested: an inner loop w/h inside an outer loop closed by gate g.
const botNested = `schema verdict:
  approved: bool

tool w:
  command: "true"

human h:
  output: verdict
  interaction: human

human g:
  output: verdict
  interaction: human

workflow nested:
  worktree: none
  entry: w
  w -> h
  h -> g when approved
  h -> w as inner(3) when not approved
  g -> done when approved
  g -> w as outer(3) when not approved
`

// botFlaky: t writes partial.txt and fails once, then writes done.txt.
const botFlaky = `schema verdict:
  approved: bool

tool t:
  command: "true"

human h:
  output: verdict
  interaction: human

workflow flaky:
  worktree: none
  entry: t
  t -> h
  h -> done
`

type writingExecutor func(nodeID string) error

func (x writingExecutor) Execute(_ context.Context, node ir.Node, _ map[string]any) (map[string]any, error) {
	return map[string]any{}, x(node.NodeID())
}

// trackedRun is one in-place run driven across several processes: each launch,
// resume and rewind reads ITERION_WORKSPACE_TRACK as that process has it.
type trackedRun struct {
	t        *testing.T
	storeDir string
	workDir  string
	botPath  string
	runID    string
	st       store.RunStore
	wf       *ir.Workflow
	node     writingExecutor
}

func newTrackedRun(t *testing.T, botSrc string) *trackedRun {
	t.Helper()
	t.Setenv("ITERION_WORKSPACE_TRACK", "")
	dir := t.TempDir()
	r := &trackedRun{
		t:        t,
		storeDir: filepath.Join(dir, "store"),
		workDir:  filepath.Join(dir, "workspace"),
		botPath:  filepath.Join(dir, "main.bot"),
		runID:    "run-tracked",
	}
	if err := os.WriteFile(r.botPath, []byte(botSrc), 0o600); err != nil {
		t.Fatalf("write bot: %v", err)
	}
	if err := os.MkdirAll(r.workDir, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	var err error
	var trust store.RunTrust
	if r.wf, _, _, err = CompileWorkflowPath(r.botPath, r.workDir, trust); err != nil {
		t.Fatalf("compile bot: %v", err)
	}
	if r.st, err = store.New(r.storeDir, store.WithLogger(iterlog.Nop())); err != nil {
		t.Fatalf("store: %v", err)
	}
	passes := 0
	r.node = func(nodeID string) error {
		name := nodeID + ".txt"
		if nodeID == "w" {
			name = "w" + string(rune('0'+passes)) + ".txt"
			passes++
		}
		writeFile(t, r.workDir, name, name)
		return nil
	}
	return r
}

func (r *trackedRun) engine(env string) *runtime.Engine {
	r.t.Setenv("ITERION_WORKSPACE_TRACK", env)
	return runtime.New(r.wf, r.st, r.node,
		runtime.WithWorkDir(r.workDir),
		runtime.WithFilePath(r.botPath),
		runtime.WithWorkspaceTracker(workspacetrack.NewNative(r.storeDir)),
		runtime.WithLogger(iterlog.Nop()))
}

func (r *trackedRun) wantPaused(err error) {
	r.t.Helper()
	if !errors.Is(err, runtime.ErrRunPaused) {
		r.t.Fatalf("engine = %v, want a pause on a gate", err)
	}
}

func (r *trackedRun) launch(env string) {
	r.t.Helper()
	r.wantPaused(r.engine(env).Run(context.Background(), r.runID, nil))
}

// answer resumes the pending gate, which leads to the next one.
func (r *trackedRun) answer(env string, approved bool) {
	r.t.Helper()
	r.wantPaused(r.engine(env).Resume(context.Background(), r.runID, map[string]any{"approved": approved}))
}

// service is a reader process.
func (r *trackedRun) service(env string) *Service {
	r.t.Helper()
	r.t.Setenv("ITERION_WORKSPACE_TRACK", env)
	svc, err := NewService(r.storeDir, WithLogger(iterlog.Nop()))
	if err != nil {
		r.t.Fatalf("NewService: %v", err)
	}
	return svc
}

func rewindFiles(t *testing.T, svc *Service, spec RewindSpec) *FileRevertResult {
	t.Helper()
	res, err := svc.Rewind(context.Background(), spec)
	if err != nil {
		t.Fatalf("Rewind: %v", err)
	}
	if res.Status != string(store.RunStatusPausedOperator) {
		t.Errorf("status = %s, want the engine state rewound", res.Status)
	}
	return res.Files
}

func (r *trackedRun) rewind(node string) *FileRevertResult {
	r.t.Helper()
	return rewindFiles(r.t, r.service(""), RewindSpec{RunID: r.runID, NodeID: node})
}

func (r *trackedRun) snapshots() int {
	r.t.Helper()
	snaps, err := r.service("").ListWorkspaceSnapshots(context.Background(), r.runID)
	if err != nil {
		r.t.Fatalf("list snapshots: %v", err)
	}
	return len(snaps)
}

// wantFiles checks which files the workspace holds.
func wantFiles(t *testing.T, dir string, present, absent []string) {
	t.Helper()
	for _, name := range present {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s is gone, want it in place: %v", name, err)
		}
	}
	for _, name := range absent {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s survived, want it removed (stat: %v)", name, err)
		}
	}
}

func wantRefused(t *testing.T, files *FileRevertResult, reason string) {
	t.Helper()
	if files.Reverted || files.BackupRef != "" || files.Restored != nil {
		t.Errorf("files = %+v, want nothing banked or restored", files)
	}
	if files.SkipReason != reason {
		t.Errorf("skip_reason =\n%s\nwant\n%s", files.SkipReason, reason)
	}
}

func wantReverted(t *testing.T, files *FileRevertResult) {
	t.Helper()
	if !files.Reverted {
		t.Fatalf("files = %+v, want a restore", files)
	}
}

const (
	causeWorkflow = "workspace_tracking: off in the workflow"
	causeEnv      = "ITERION_WORKSPACE_TRACK on the process that ran it"
)

func noSnapshotsReason(cause string) string {
	return "this run has no workspace snapshots: it ran with workspace tracking off (" + cause +
		"), so there is nothing to restore its files from"
}

func noPreSnapshotReason(pivot, cause string) string {
	return `no workspace snapshot was taken before "` + pivot + `": it ran with workspace tracking off (` + cause +
		") — see --list-snapshots for the recorded states, or rewind with --restore-scope none to skip the workspace deliberately"
}

func ranAgainReason(pivot, n, m, cause string) string {
	return `"` + pivot + `" ran again (iteration ` + n + `) with workspace tracking off (` + cause +
		`) after the pre-execution snapshot of iteration ` + m + ` was taken — restoring that one would discard work ` +
		`the checkpoint still claims, so the workspace was left as-is (see --list-snapshots, or rewind with --restore-scope none)`
}

// Ч1, Ч2: a run whose bot switched captures off says so, and touches nothing.
func TestRewind_RunWithCapturesOffNamesTheCauseAndLeavesTheWorkspace(t *testing.T) {
	r := newTrackedRun(t, strings.Replace(botLine, "  worktree: none\n", "  worktree: none\n  workspace_tracking: off\n", 1))
	r.launch("")

	snaps, err := r.service("").ListWorkspaceSnapshots(context.Background(), r.runID)
	if err != nil || snaps != nil {
		t.Errorf("ListWorkspaceSnapshots = %v, %v, want none and no error", snaps, err)
	}
	files := r.rewind("a")
	wantRefused(t, files, noSnapshotsReason(causeWorkflow))
	wantFiles(t, r.workDir, []string{"a.txt"}, nil)
	if n := r.snapshots(); n != 0 {
		t.Errorf("snapshots after a refused rewind = %d, want 0", n)
	}
	events, err := r.st.LoadEvents(context.Background(), r.runID)
	if err != nil {
		t.Fatalf("load events: %v", err)
	}
	last := events[len(events)-1]
	if last.Type != store.EventRunRewound || last.Data["files_skip_reason"] != files.SkipReason {
		t.Errorf("last event = %s %v, want run_rewound carrying the reason", last.Type, last.Data["files_skip_reason"])
	}
}

// Ч5–Ч7: a later or earlier stretch does not refuse a sound anchor, and a node
// that only ran without captures has none.
func TestRewind_CapturesSwitchedOffAndOnAgain(t *testing.T) {
	onOff := func(t *testing.T) *trackedRun {
		r := newTrackedRun(t, botLine)
		r.launch("")
		r.answer("off", true)
		return r
	}
	onOffOn := func(t *testing.T) *trackedRun {
		r := onOff(t)
		r.answer("", true)
		return r
	}

	t.Run("on-off, rewind to a", func(t *testing.T) {
		r := onOff(t)
		files := r.rewind("a")
		wantReverted(t, files)
		wantFiles(t, r.workDir, []string{"b.txt"}, []string{"a.txt"})
		if !slices.Contains(files.LeftInPlace, "b.txt") {
			t.Errorf("left_in_place = %v, want b.txt", files.LeftInPlace)
		}
	})
	t.Run("on-off-on, rewind to a", func(t *testing.T) {
		r := onOffOn(t)
		files := r.rewind("a")
		wantReverted(t, files)
		wantFiles(t, r.workDir, []string{"b.txt"}, []string{"a.txt", "c.txt"})
		if !slices.Contains(files.LeftInPlace, "b.txt") {
			t.Errorf("left_in_place = %v, want b.txt", files.LeftInPlace)
		}
	})
	t.Run("on-off-on, rewind to b", func(t *testing.T) {
		r := onOffOn(t)
		before := r.snapshots()
		wantRefused(t, r.rewind("b"), noPreSnapshotReason("b", causeEnv))
		wantFiles(t, r.workDir, []string{"a.txt", "b.txt", "c.txt"}, nil)
		if n := r.snapshots(); n != before {
			t.Errorf("snapshots = %d, want %d: a refusal banks nothing", n, before)
		}
	})
}

// Ч8, Ч9.
func TestRewind_RunLaunchedWithCapturesOffAndResumedWithThem(t *testing.T) {
	offOn := func(t *testing.T) *trackedRun {
		r := newTrackedRun(t, botLine)
		r.launch("off")
		r.answer("", true)
		return r
	}
	t.Run("rewind to the uncaptured node", func(t *testing.T) {
		r := offOn(t)
		wantRefused(t, r.rewind("a"), noPreSnapshotReason("a", causeEnv))
		wantFiles(t, r.workDir, []string{"a.txt", "b.txt"}, nil)
	})
	t.Run("rewind to the captured node", func(t *testing.T) {
		r := offOn(t)
		wantReverted(t, r.rewind("b"))
		wantFiles(t, r.workDir, []string{"a.txt"}, []string{"b.txt"})
	})
}

// Ч4, Ч10: in a loop the anchor must not be older than a pass that ran without
// captures.
func TestRewind_LoopPassWithoutCaptures(t *testing.T) {
	t.Run("the newer pass was uncaptured", func(t *testing.T) {
		r := newTrackedRun(t, botCycle)
		r.launch("")
		r.answer("off", false)
		before := r.snapshots()

		files := r.rewind("w")
		wantRefused(t, files, ranAgainReason("w", "1", "0", causeEnv))
		if files.Scope != string(RestoreScopeProduced) {
			t.Errorf("scope = %q, want produced", files.Scope)
		}
		wantFiles(t, r.workDir, []string{"w0.txt", "w1.txt"}, nil)
		if n := r.snapshots(); n != before {
			t.Errorf("snapshots = %d, want %d", n, before)
		}
	})
	t.Run("the uncaptured pass is older than the anchor", func(t *testing.T) {
		r := newTrackedRun(t, botCycle)
		r.launch("")
		r.answer("off", false)
		r.answer("", false)

		wantReverted(t, r.rewind("w"))
		wantFiles(t, r.workDir, []string{"w0.txt", "w1.txt"}, []string{"w2.txt"})
	})
	t.Run("full scope is refused alike", func(t *testing.T) {
		r := newTrackedRun(t, botCycle)
		r.launch("")
		r.answer("off", false)
		files := rewindFiles(t, r.service(""), RewindSpec{RunID: r.runID, NodeID: "w", RestoreScope: RestoreScopeFull})
		wantRefused(t, files, ranAgainReason("w", "1", "0", causeEnv))
	})
}

// A nested loop repeats the iteration number for another pass, with another
// iteration_path for a tool node and none at all for a human one.
func TestRewind_NestedLoopRepeatsTheIterationNumberWithoutCaptures(t *testing.T) {
	for _, pivot := range []string{"w", "h"} {
		t.Run(pivot, func(t *testing.T) {
			r := newTrackedRun(t, botNested)
			r.launch("")        // w, h at outer 0 / inner 0
			r.answer("", false) // w, h at outer 0 / inner 1
			r.answer("", true)  // gate g
			r.answer("off", false)

			wantRefused(t, r.rewind(pivot), ranAgainReason(pivot, "1", "1", causeEnv))
			wantFiles(t, r.workDir, []string{"w0.txt", "w1.txt", "w2.txt"}, nil)
		})
	}
}

// Ч11: the pre-label of an iteration first run without captures was written
// after the node had already run.
func TestRewind_NodeFirstRunWithoutCapturesThenAgain(t *testing.T) {
	r := newTrackedRun(t, botFlaky)
	fail := true
	r.node = func(string) error {
		if fail {
			writeFile(t, r.workDir, "partial.txt", "partial")
			return errors.New("t failed")
		}
		writeFile(t, r.workDir, "done.txt", "done")
		return nil
	}
	if err := r.engine("off").Run(context.Background(), r.runID, nil); err == nil || errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("Run = %v, want the node's failure", err)
	}
	fail = false
	r.wantPaused(r.engine("").Resume(context.Background(), r.runID, nil))

	wantRefused(t, r.rewind("t"), `"t" first ran iteration 0 with workspace tracking off (`+causeEnv+
		`), so its pre-execution snapshot was taken after it had already run — the workspace was left as-is `+
		`(see --list-snapshots, or rewind with --restore-scope none)`)
	wantFiles(t, r.workDir, []string{"partial.txt", "done.txt"}, nil)
}

// Ч12: the reading process's environment does not hide what was recorded.
func TestRewind_ReaderWithCapturesOffRestoresWhatWasRecorded(t *testing.T) {
	r := newTrackedRun(t, botLine)
	r.launch("")
	svc := r.service("off")
	snaps, err := svc.ListWorkspaceSnapshots(context.Background(), r.runID)
	if err != nil || len(snaps) == 0 {
		t.Fatalf("ListWorkspaceSnapshots = %d, %v, want the recorded snapshots", len(snaps), err)
	}
	wantReverted(t, rewindFiles(t, svc, RewindSpec{RunID: r.runID, NodeID: "a"}))
	wantFiles(t, r.workDir, nil, []string{"a.txt"})
}

// countingEventStore counts the event log reads, and fails them on demand.
type countingEventStore struct {
	store.RunStore
	reads *int
	err   error
}

func (s countingEventStore) LoadEvents(ctx context.Context, runID string) ([]*store.Event, error) {
	*s.reads++
	if s.err != nil {
		return nil, s.err
	}
	return s.RunStore.LoadEvents(ctx, runID)
}

func countReads(svc *Service, err error) *int {
	reads := new(int)
	svc.store = countingEventStore{RunStore: svc.store, reads: reads, err: err}
	return reads
}

const unreadableReason = "could not determine whether this run had stretches without workspace tracking " +
	"(its event log could not be read: event log unavailable) — the workspace was left as-is " +
	"(rewind with --restore-scope none to skip the workspace deliberately)"

// The journal is read once, and only by a rewind that would touch files.
func TestRewind_ReadsTheEventLogOnlyToRestoreFiles(t *testing.T) {
	unreadable := errors.New("event log unavailable")

	t.Run("unreadable log", func(t *testing.T) {
		r := newTrackedRun(t, botLine) // no stretch at all
		r.launch("")
		svc := r.service("")
		reads := countReads(svc, unreadable)
		wantRefused(t, rewindFiles(t, svc, RewindSpec{RunID: r.runID, NodeID: "a"}), unreadableReason)
		wantFiles(t, r.workDir, []string{"a.txt"}, nil)
		if *reads != 1 {
			t.Errorf("event log reads = %d, want 1", *reads)
		}

		// Restoring a snapshot by id is the operator's own choice.
		snaps, err := svc.ListWorkspaceSnapshots(context.Background(), r.runID)
		if err != nil || len(snaps) == 0 {
			t.Fatalf("ListWorkspaceSnapshots = %d, %v", len(snaps), err)
		}
		if _, err := svc.RestoreWorkspaceSnapshot(context.Background(), r.runID, snaps[len(snaps)-1].ID); err != nil {
			t.Fatalf("RestoreWorkspaceSnapshot with an unreadable log: %v", err)
		}
		if *reads != 1 {
			t.Errorf("event log reads = %d, want listing and restoring to read none", *reads)
		}
	})
	for name, spec := range map[string]RewindSpec{
		"restore scope none": {NodeID: "w", RestoreScope: RestoreScopeNone},
		"keep files":         {NodeID: "w", KeepFiles: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTrackedRun(t, botCycle)
			r.launch("")
			r.answer("off", false)
			svc := r.service("")
			reads := countReads(svc, unreadable)
			spec.RunID = r.runID
			files := rewindFiles(t, svc, spec)
			wantRefused(t, files, `restore scope is "none" — the workspace was left exactly as it stands`)
			if *reads != 0 {
				t.Errorf("event log reads = %d, want none", *reads)
			}
		})
	}
}

// A workspace over the file cap has its own cause, stretches or not.
func TestRewind_OverflowKeepsItsReasonOnARunWithStretches(t *testing.T) {
	svc, st, runID := seedRun(t, linearBot, &store.Checkpoint{
		NodeID:  "verify",
		Outputs: outputsOf("survey", "plan", "implement", "verify"),
	}, store.RunStatusFailedResumable)
	ws := t.TempDir()
	writeFile(t, ws, "one.txt", "1")
	writeFile(t, ws, "two.txt", "2")
	run, err := st.LoadRun(context.Background(), runID)
	if err != nil {
		t.Fatalf("load run: %v", err)
	}
	run.WorkDir = ws
	if err := st.SaveRun(context.Background(), run); err != nil {
		t.Fatalf("save run: %v", err)
	}
	capped := workspacetrack.NewNative(st.(*store.FilesystemRunStore).Root())
	capped.MaxFiles = 1
	if _, err := capped.Capture(runID, ws, "pre:implement:0"); !errors.Is(err, workspacetrack.ErrWorkspaceTooLarge) {
		t.Fatalf("capture = %v, want the file cap", err)
	}
	appendEvents(t, st, runID, opening(store.EventRunStarted, "env"), launchOf("implement", 0, ""))

	files := rewindFiles(t, svc, RewindSpec{RunID: runID, NodeID: "implement"})
	if files.Reverted || !strings.Contains(files.SkipReason, "-file cap") {
		t.Errorf("files = %+v, want the file-cap reason", files)
	}
}

// The tracker fallback of a run with an isolated worktree: git's refs serve
// first, and the journal matters only where they cannot.
func TestRewind_WorktreeRunFallingBackToSnapshots(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	unreadable := errors.New("event log unavailable")
	type fixture struct {
		svc   *Service
		st    store.RunStore
		runID string
		wt    string
	}
	// park seeds a worktree run stopped on the second pass of botCycle's w.
	park := func(t *testing.T) fixture {
		t.Helper()
		t.Setenv("ITERION_WORKSPACE_TRACK", "")
		svc, st, runID := seedRun(t, strings.Replace(botCycle, "worktree: none", "worktree: auto", 1), &store.Checkpoint{
			NodeID:       "h",
			Outputs:      outputsOf("w", "h"),
			LoopCounters: map[string]int{"passes": 1},
		}, store.RunStatusPausedWaitingHuman)
		wt := t.TempDir()
		git(t, wt, "init", "-q", "-b", "main")
		git(t, wt, "config", "user.email", "iterion@example.test")
		git(t, wt, "config", "user.name", "iterion")
		writeFile(t, wt, "base.txt", "base\n")
		git(t, wt, "add", "-A")
		git(t, wt, "commit", "-q", "-m", "base")
		run, err := st.LoadRun(context.Background(), runID)
		if err != nil {
			t.Fatalf("load run: %v", err)
		}
		run.Worktree = true
		run.WorkDir = wt
		if err := st.SaveRun(context.Background(), run); err != nil {
			t.Fatalf("save run: %v", err)
		}
		return fixture{svc: svc, st: st, runID: runID, wt: wt}
	}
	capture := func(t *testing.T, f fixture, label string) {
		t.Helper()
		if _, err := f.svc.WorkspaceTracker().Capture(f.runID, f.wt, label); err != nil {
			t.Fatalf("capture %s: %v", label, err)
		}
	}
	rewind := func(t *testing.T, f fixture) *FileRevertResult {
		t.Helper()
		return rewindFiles(t, f.svc, RewindSpec{RunID: f.runID, NodeID: "w"})
	}
	// pass 0 captured after a resume answering a pause, pass 1 without.
	onOff := func(t *testing.T) fixture {
		f := park(t)
		appendEvents(t, f.st, f.runID,
			opening(store.EventRunStarted, ""), opening(store.EventRunResumed, ""))
		capture(t, f, "pre:w:0")
		writeFile(t, f.wt, "w0.txt", "0")
		capture(t, f, "post:w:0")
		appendEvents(t, f.st, f.runID,
			launchOf("w", 0, "passes=0"), opening(store.EventRunResumed, "env"), launchOf("w", 1, "passes=1"))
		writeFile(t, f.wt, "w1.txt", "1")
		return f
	}

	t.Run("the guard refuses the snapshot anchor", func(t *testing.T) {
		f := onOff(t)
		files := rewind(t, f)
		wantRefused(t, files, ranAgainReason("w", "1", "0", causeEnv))
		if files.Scope != string(RestoreScopeFull) {
			t.Errorf("scope = %q, want full", files.Scope)
		}
		wantFiles(t, f.wt, []string{"w0.txt", "w1.txt"}, nil)
	})
	t.Run("an anchor with an unreadable log", func(t *testing.T) {
		f := onOff(t)
		countReads(f.svc, unreadable)
		wantRefused(t, rewind(t, f), unreadableReason)
		wantFiles(t, f.wt, []string{"w0.txt", "w1.txt"}, nil)
	})
	t.Run("an anchor with no stretch restores", func(t *testing.T) {
		f := park(t)
		capture(t, f, "pre:w:0")
		writeFile(t, f.wt, "w0.txt", "0")
		capture(t, f, "post:w:0")
		appendEvents(t, f.st, f.runID, opening(store.EventRunStarted, ""), launchOf("w", 0, "passes=0"))
		wantReverted(t, rewind(t, f))
		wantFiles(t, f.wt, []string{"base.txt"}, []string{"w0.txt"})
	})
	t.Run("no state at all before the pivot", func(t *testing.T) {
		f := park(t)
		appendEvents(t, f.st, f.runID,
			opening(store.EventRunStarted, "env"), opening(store.EventRunResumed, "env"), launchOf("w", 0, "passes=0"))
		writeFile(t, f.wt, "w0.txt", "0")
		wantRefused(t, rewind(t, f), noPreSnapshotReason("w", causeEnv))
		wantFiles(t, f.wt, []string{"w0.txt"}, nil)
	})
	t.Run("no anchor and an unreadable log keeps git's reason", func(t *testing.T) {
		f := park(t)
		countReads(f.svc, unreadable)
		files := rewind(t, f)
		if files.Reverted || !strings.HasPrefix(files.SkipReason, `no pre-execution snapshot recorded for "w"`) {
			t.Errorf("files = %+v, want the git path's own reason", files)
		}
	})
	t.Run("a git ref restores without reading the log", func(t *testing.T) {
		f := park(t)
		git(t, f.wt, "update-ref", store.NodePreSnapshotRef(f.runID, "w", 0), "HEAD")
		appendEvents(t, f.st, f.runID, opening(store.EventRunStarted, "env"), launchOf("w", 0, "passes=0"))
		writeFile(t, f.wt, "w0.txt", "0")
		reads := countReads(f.svc, unreadable)
		wantReverted(t, rewind(t, f))
		wantFiles(t, f.wt, nil, []string{"w0.txt"})
		if *reads != 0 {
			t.Errorf("event log reads = %d, want none", *reads)
		}
	})
}
