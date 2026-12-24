package runview

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/workspacetrack"
)

// The answers of every run, given where a stretch does not decide.
const (
	noBoundaryReason = "no boundary was recorded for this node — the run may predate workspace versioning, " +
		"or it ran off the main execution path (a fan-out branch records none)"
	unfinishedReason = "this node has not finished yet, so its closing boundary does not exist — " +
		"it appears once the node completes"
)

func kindReason(kind string) string {
	return "a " + kind + " node records no completion boundary, so its file changes cannot be attributed to it — " +
		"they appear in the run's overall changes instead"
}

func offReason(node, cause string) string {
	return `"` + node + `" ran with workspace tracking off (` + cause +
		`), so no file changes were recorded for this execution`
}

func unreadableNodeReason(node string) string {
	return `could not determine whether "` + node + `" ran with workspace tracking off ` +
		`(the run's event log could not be read: event log unavailable)`
}

func nodeChanges(t *testing.T, svc *Service, runID, node string, iteration int) *NodeChangeSet {
	t.Helper()
	set, err := svc.NodeChanges(context.Background(), runID, node, iteration)
	if err != nil {
		t.Fatalf("NodeChanges(%s, %d): %v", node, iteration, err)
	}
	return set
}

func wantUnavailable(t *testing.T, set *NodeChangeSet, reason string) {
	t.Helper()
	if set.Available || set.Reason != reason {
		t.Errorf("%s@%d = available %v, reason\n%s\nwant unavailable with\n%s",
			set.NodeID, set.Iteration, set.Available, set.Reason, reason)
	}
	if set.Files == nil || len(set.Files) != 0 {
		t.Errorf("%s@%d files = %#v, want an empty list", set.NodeID, set.Iteration, set.Files)
	}
}

func wantChanged(t *testing.T, set *NodeChangeSet, source string, paths ...string) {
	t.Helper()
	if !set.Available {
		t.Fatalf("%s@%d unavailable: %s", set.NodeID, set.Iteration, set.Reason)
	}
	if set.Source != source {
		t.Errorf("%s@%d source = %q, want %q", set.NodeID, set.Iteration, set.Source, source)
	}
	var got []string
	for _, f := range set.Files {
		got = append(got, f.Path)
	}
	if !slices.Equal(got, paths) {
		t.Errorf("%s@%d files = %v, want %v", set.NodeID, set.Iteration, got, paths)
	}
}

// unreadableLog fails every read of the event log. It unwraps to its store, so
// the capabilities a run load needs stay reachable.
type unreadableLog struct{ store.RunStore }

func (unreadableLog) LoadEvents(context.Context, string) ([]*store.Event, error) {
	return nil, errors.New("event log unavailable")
}

func (s unreadableLog) Unwrap() store.RunStore { return s.RunStore }

// wantNoNodeDiff checks the one-file diff refuses with the view's own reason,
// in the form it has for any missing boundary.
func wantNoNodeDiff(t *testing.T, svc *Service, runID, node, path, reason string) {
	t.Helper()
	payload, err := svc.NodeFileDiff(context.Background(), runID, node, -1, path)
	want := `no boundary for "` + node + `": ` + reason
	if payload != nil || err == nil || err.Error() != want {
		t.Errorf("NodeFileDiff(%s) = %v, %v, want the error\n%s", node, payload, err, want)
	}
}

// Н5: a run whose bot switched captures off names the cause.
func TestNodeChanges_RunWithCapturesOffNamesTheCause(t *testing.T) {
	r := newTrackedRun(t, strings.Replace(botLine, "  worktree: none\n", "  worktree: none\n  workspace_tracking: off\n", 1))
	r.launch("")
	svc := r.service("")

	wantUnavailable(t, nodeChanges(t, svc, r.runID, "a", -1), offReason("a", causeWorkflow))
	wantNoNodeDiff(t, svc, r.runID, "a", "a.txt", offReason("a", causeWorkflow))
}

// Н1, Н2, Н6: only the node that ran in the uncaptured stretch is unavailable.
func TestNodeChanges_CapturesSwitchedOffAndOnAgain(t *testing.T) {
	r := newTrackedRun(t, botLine)
	r.launch("")
	r.answer("off", true)
	svc := r.service("")

	wantUnavailable(t, nodeChanges(t, svc, r.runID, "b", -1), offReason("b", causeEnv))
	wantChanged(t, nodeChanges(t, svc, r.runID, "a", -1), "workspace", "a.txt")

	r.answer("", true)
	svc = r.service("")
	wantChanged(t, nodeChanges(t, svc, r.runID, "c", -1), "workspace", "c.txt")
	wantUnavailable(t, nodeChanges(t, svc, r.runID, "b", -1), offReason("b", causeEnv))
}

// Н3, Н4: in a loop each pass answers for itself, and the latest pass never
// falls back to an earlier one.
func TestNodeChanges_LoopPassWithoutCaptures(t *testing.T) {
	r := newTrackedRun(t, botCycle)
	r.launch("")
	r.answer("off", false)
	svc := r.service("")

	wantUnavailable(t, nodeChanges(t, svc, r.runID, "w", 1), offReason("w", causeEnv))
	wantUnavailable(t, nodeChanges(t, svc, r.runID, "w", -1), offReason("w", causeEnv))
	wantChanged(t, nodeChanges(t, svc, r.runID, "w", 0), "workspace", "w0.txt")
}

// inWorktree turns a tracked run into one of a bot that declares an isolated
// worktree: the workspace becomes a git repository with one commit, and write
// names the file each node leaves in the run's worktree.
func inWorktree(t *testing.T, r *trackedRun) (write func(name string)) {
	t.Helper()
	git(t, r.workDir, "init", "-q", "-b", "main")
	git(t, r.workDir, "config", "user.email", "iterion@example.test")
	git(t, r.workDir, "config", "user.name", "iterion")
	writeFile(t, r.workDir, "base.txt", "base\n")
	git(t, r.workDir, "add", "-A")
	git(t, r.workDir, "commit", "-q", "-m", "base")
	return func(name string) {
		run, err := r.st.LoadRun(context.Background(), r.runID)
		if err != nil {
			t.Errorf("load run: %v", err)
			return
		}
		writeFile(t, run.WorkDir, name, name)
	}
}

const botWorktreeCycle = `schema verdict:
  approved: bool

tool w:
  command: "true"

human h0:
  output: verdict
  interaction: human

human h:
  output: verdict
  interaction: human

workflow wcycle:
  worktree: auto
  sandbox: none
  entry: h0
  h0 -> w
  w -> h
  h -> done when approved
  h -> w as passes(5) when not approved
`

// Н7, Н8: a run with an isolated worktree records snapshots after a resume that
// answers a pause, and with captures off then it records nothing.
func TestNodeChanges_WorktreeRunAnsweringAPauseWithoutCaptures(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	r := newTrackedRun(t, botWorktreeCycle)
	write := inWorktree(t, r)
	passes := 0
	r.node = func(string) error {
		write("w" + string(rune('0'+passes)) + ".txt")
		passes++
		return nil
	}
	r.launch("")
	r.answer("", true)
	r.answer("off", false)
	svc := r.service("")

	wantUnavailable(t, nodeChanges(t, svc, r.runID, "w", 1), offReason("w", causeEnv))
	wantUnavailable(t, nodeChanges(t, svc, r.runID, "w", -1), offReason("w", causeEnv))
	wantChanged(t, nodeChanges(t, svc, r.runID, "w", 0), "workspace", "w0.txt")

	// With an unreadable log only the answer the snapshots would give is in
	// doubt.
	svc.store = unreadableLog{svc.store}
	wantUnavailable(t, nodeChanges(t, svc, r.runID, "w", 0), unreadableNodeReason("w"))
	wantUnavailable(t, nodeChanges(t, svc, r.runID, "w", 1), noBoundaryReason)
}

const botWorktreeKinds = `schema verdict:
  approved: bool

prompt sys:
  Ask before going on.

compute c0:
  output: verdict
  expr:
    approved: "true"

human h0:
  output: verdict
  interaction: human

compute c:
  output: verdict
  expr:
    approved: "true"

router pick:
  mode: condition

tool t:
  command: "true"

agent ask:
  model: "m"
  system: sys
  interaction: human

router fan:
  mode: fan_out_all

tool left:
  command: "true"

compute right:
  output: verdict
  expr:
    approved: "true"

compute join:
  output: verdict
  await: wait_all
  expr:
    approved: "true"

human h:
  output: verdict
  interaction: human

workflow kinds:
  worktree: auto
  sandbox: none
  entry: c0
  c0 -> h0
  h0 -> c
  c -> pick
  pick -> t when "outputs.c.approved"
  pick -> done
  t -> ask
  ask -> fan
  fan -> left
  fan -> right
  left -> join
  right -> join
  join -> h
  h -> done
`

// A run with an isolated worktree, captures off from the start: after a resume
// that answers a pause, only a node the engine would have closed with a
// boundary says captures were off. The events are the engine's own.
func TestNodeChanges_WorktreeRunSaysCapturesWereOffOnlyForNodesWithABoundary(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	r := newTrackedRun(t, botWorktreeKinds)
	write := inWorktree(t, r)
	asked := false
	r.node = func(nodeID string) error {
		switch nodeID {
		case "t":
			write("t.txt")
		case "ask":
			if !asked {
				asked = true
				return &model.ErrNeedsInteraction{NodeID: nodeID, Questions: map[string]any{"q": "go on?"}, SessionID: "s"}
			}
		}
		return nil
	}
	r.launch("off")
	r.wantPaused(r.engine("off").Resume(context.Background(), r.runID, map[string]any{"approved": true}))

	// Before the agent is answered its run is paused, and it has no boundary to
	// miss.
	wantUnavailable(t, nodeChanges(t, r.service(""), r.runID, "ask", -1), noBoundaryReason)

	r.wantPaused(r.engine("off").Resume(context.Background(), r.runID, map[string]any{"q": "yes"}))
	if err := r.engine("off").Resume(context.Background(), r.runID, map[string]any{"approved": true}); err != nil {
		t.Fatalf("Resume to the end: %v", err)
	}
	svc := r.service("")

	for node, want := range map[string]string{
		"t":     offReason("t", causeEnv),
		"pick":  offReason("pick", causeEnv),
		"c0":    kindReason("compute"),
		"c":     kindReason("compute"),
		"join":  kindReason("compute"),
		"fan":   kindReason("router"),
		"left":  noBoundaryReason,
		"ask":   noBoundaryReason,
		"h0":    noBoundaryReason,
		"h":     noBoundaryReason,
		"done":  noBoundaryReason,
		"right": kindReason("compute"),
	} {
		t.Run(node, func(t *testing.T) {
			wantUnavailable(t, nodeChanges(t, svc, r.runID, node, -1), want)
		})
	}
}

const botWorktreeFlaky = `schema verdict:
  approved: bool

human h0:
  output: verdict
  interaction: human

tool t1:
  command: "true"

tool t2:
  command: "true"

human h:
  output: verdict
  interaction: human

workflow wflaky:
  worktree: auto
  sandbox: none
  entry: h0
  h0 -> t1
  t1 -> t2
  t2 -> h
  h -> done
`

// A resume from a failure writes git refs whatever the mode, so the nodes it
// runs answer from them.
func TestNodeChanges_WorktreeRunResumedFromAFailureAnswersFromGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	r := newTrackedRun(t, botWorktreeFlaky)
	write := inWorktree(t, r)
	fail := true
	r.node = func(nodeID string) error {
		if nodeID == "t2" && fail {
			return errors.New("t2 failed")
		}
		write(nodeID + ".txt")
		return nil
	}
	r.launch("off")
	err := r.engine("off").Resume(context.Background(), r.runID, map[string]any{"approved": true})
	if err == nil || errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("Resume = %v, want the node's failure", err)
	}
	fail = false
	r.wantPaused(r.engine("off").Resume(context.Background(), r.runID, nil))
	svc := r.service("")

	wantUnavailable(t, nodeChanges(t, svc, r.runID, "t1", -1), offReason("t1", causeEnv))
	wantChanged(t, nodeChanges(t, svc, r.runID, "t2", -1), "git", "t2.txt")
}

// startedAs is a node_started of a kind; a negative iteration records none.
func startedAs(node, kind string, iteration int) store.Event {
	evt := launchOf(node, iteration, "")
	evt.Data["kind"] = kind
	return evt
}

func finishedEvent(node string) store.Event {
	return store.Event{Type: store.EventNodeFinished, NodeID: node}
}

func askedEvent(node string, async bool) store.Event {
	return store.Event{Type: store.EventHumanInputRequested, NodeID: node, Data: map[string]any{"async": async}}
}

func inBranch(branch string, evt store.Event) store.Event {
	evt.BranchID = branch
	return evt
}

// journaledRun is a parked run with a scripted event log, and a snapshot pair
// for n@0 that changed n.txt when withLabels is set.
func journaledRun(t *testing.T, worktree bool, status store.RunStatus, withLabels bool, events ...store.Event) (*Service, string) {
	t.Helper()
	svc, ws, runID := seedNodeChangesRun(t)
	ctx := context.Background()
	run, err := svc.store.LoadRun(ctx, runID)
	if err != nil {
		t.Fatalf("load run: %v", err)
	}
	run.Worktree = worktree
	run.Status = status
	if err := svc.store.SaveRun(ctx, run); err != nil {
		t.Fatalf("save run: %v", err)
	}
	if withLabels {
		for i, phase := range []string{workspacetrack.PhasePre, workspacetrack.PhasePost} {
			if i == 1 {
				writeFile(t, ws, "n.txt", "n")
			}
			if _, err := svc.workspaceTracker.Capture(runID, ws, workspacetrack.Label(phase, "n", 0)); err != nil {
				t.Fatalf("capture %s: %v", phase, err)
			}
		}
	}
	appendEvents(t, svc.store, runID, events...)
	return svc, runID
}

func TestNodeChanges_InPlaceExecutionWithoutCaptures(t *testing.T) {
	on := opening(store.EventRunStarted, "")
	offEnv := opening(store.EventRunResumed, "env")

	cases := []struct {
		name   string
		status store.RunStatus
		events []store.Event
		// want is the reason, or "" for the answer the labels give.
		want string
	}{
		{
			name:   "a run without the key answers from its labels",
			events: []store.Event{on, startedAs("n", "tool", 0), finishedEvent("n"), opening(store.EventRunResumed, "")},
		},
		{
			name:   "started with captures and finished without",
			events: []store.Event{on, startedAs("n", "human", 0), askedEvent("n", false), offEnv, finishedEvent("n")},
			want:   offReason("n", causeEnv),
		},
		{
			name: "the launch's stretch names the cause",
			events: []store.Event{
				opening(store.EventRunStarted, "workflow"), startedAs("n", "tool", 0), offEnv, finishedEvent("n"),
			},
			want: offReason("n", causeWorkflow),
		},
		{
			name:   "unfinished and the log ends without captures",
			status: store.RunStatusRunning,
			events: []store.Event{on, startedAs("n", "tool", 0), offEnv},
			want:   offReason("n", causeEnv),
		},
		{
			name:   "finished before the stretch",
			events: []store.Event{on, startedAs("n", "tool", 0), finishedEvent("n"), offEnv},
		},
		{
			name: "a fan-out launch is closed by its own branch",
			events: []store.Event{
				on, inBranch("b0", startedAs("n", "tool", 0)), inBranch("b1", startedAs("n", "tool", 0)),
				inBranch("b0", finishedEvent("n")), offEnv, inBranch("b1", finishedEvent("n")),
			},
			want: offReason("n", causeEnv),
		},
		{
			name: "a later launch of the same iteration decides",
			events: []store.Event{
				on, startedAs("n", "tool", 0), finishedEvent("n"), offEnv, startedAs("n", "tool", 0), finishedEvent("n"),
			},
			want: offReason("n", causeEnv),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status := tc.status
			if status == "" {
				status = store.RunStatusFinished
			}
			svc, runID := journaledRun(t, false, status, true, tc.events...)
			set := nodeChanges(t, svc, runID, "n", -1)
			if tc.want == "" {
				wantChanged(t, set, "workspace", "n.txt")
				return
			}
			wantUnavailable(t, set, tc.want)
		})
	}

	// The reason comes before the node's kind: the node needs no boundary for
	// captures to have been off.
	t.Run("a kind without a boundary", func(t *testing.T) {
		svc, runID := journaledRun(t, false, store.RunStatusFinished, false,
			opening(store.EventRunStarted, "env"), startedAs("calc", "compute", 0), finishedEvent("calc"))
		wantUnavailable(t, nodeChanges(t, svc, runID, "calc", -1), offReason("calc", causeEnv))
	})
}

func TestNodeChanges_ChecksTheExecutionTheIterationNames(t *testing.T) {
	on := opening(store.EventRunStarted, "")
	offEnv := opening(store.EventRunResumed, "env")

	t.Run("a launch without a number belongs to any iteration", func(t *testing.T) {
		svc, runID := journaledRun(t, false, store.RunStatusFinished, true,
			on, startedAs("n", "tool", 0), finishedEvent("n"), offEnv, startedAs("n", "tool", -1), finishedEvent("n"))
		wantUnavailable(t, nodeChanges(t, svc, runID, "n", 0), offReason("n", causeEnv))
		wantUnavailable(t, nodeChanges(t, svc, runID, "n", 3), offReason("n", causeEnv))
	})
	t.Run("an iteration the node never ran", func(t *testing.T) {
		svc, runID := journaledRun(t, false, store.RunStatusFinished, true,
			opening(store.EventRunStarted, "env"), startedAs("n", "tool", 0), finishedEvent("n"))
		wantUnavailable(t, nodeChanges(t, svc, runID, "n", 3), noBoundaryReason)
	})
}

func TestNodeChanges_WorktreeRunReadsStretchesOfPauseAnswersOnly(t *testing.T) {
	on := opening(store.EventRunStarted, "")
	answered := opening(store.EventRunResumed, "env")
	failed := opening(store.EventRunResumed, "env")
	failed.Data["resumed_from"] = "failed"

	cases := []struct {
		name   string
		status store.RunStatus
		events []store.Event
		want   string
	}{
		{
			name:   "a node with a boundary, over the labels of an earlier execution",
			events: []store.Event{on, answered, startedAs("n", "tool", 0), finishedEvent("n")},
			want:   offReason("n", causeEnv),
		},
		{
			name:   "a condition router",
			events: []store.Event{on, answered, startedAs("n", "router", 0), finishedEvent("n")},
			want:   offReason("n", causeEnv),
		},
		{
			name:   "an asynchronous question is no pause",
			events: []store.Event{on, answered, startedAs("n", "agent", 0), askedEvent("n", true), finishedEvent("n")},
			want:   offReason("n", causeEnv),
		},
		{
			name:   "unfinished node of a run that stopped",
			status: store.RunStatusFailedResumable,
			events: []store.Event{on, answered, startedAs("n", "tool", 0)},
			want:   offReason("n", causeEnv),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status := tc.status
			if status == "" {
				status = store.RunStatusFinished
			}
			svc, runID := journaledRun(t, true, status, true, tc.events...)
			wantUnavailable(t, nodeChanges(t, svc, runID, "n", -1), tc.want)
		})
	}

	// Everything else answers as it did: from the labels where there are any.
	review := store.Event{Type: store.EventReviewTurn, NodeID: "n"}
	mode := startedAs("n", "router", 0)
	mode.Data["mode"] = "round_robin"
	unchanged := []struct {
		name   string
		events []store.Event
	}{
		{"launch without captures", []store.Event{
			opening(store.EventRunStarted, "env"), startedAs("n", "tool", 0), finishedEvent("n"),
		}},
		{"resume from a failure", []store.Event{on, failed, startedAs("n", "tool", 0), finishedEvent("n")}},
		{"subbot", []store.Event{on, answered, startedAs("n", "subbot", 0), finishedEvent("n")}},
		{"router with a mode", []store.Event{on, answered, mode, finishedEvent("n")}},
		{"review gate merged without a human", []store.Event{
			on, answered, startedAs("n", "human", 0), review, finishedEvent("n"),
		}},
		{"agent answered after a pause", []store.Event{
			on, answered, startedAs("n", "agent", 0), askedEvent("n", false), answered, finishedEvent("n"),
		}},
		{"fan-out branch", []store.Event{
			on, answered, inBranch("b0", startedAs("n", "tool", 0)), inBranch("b0", finishedEvent("n")),
		}},
	}
	for _, tc := range unchanged {
		t.Run(tc.name, func(t *testing.T) {
			svc, runID := journaledRun(t, true, store.RunStatusFinished, true, tc.events...)
			wantChanged(t, nodeChanges(t, svc, runID, "n", -1), "workspace", "n.txt")
		})
	}

	t.Run("unfinished node of a running run", func(t *testing.T) {
		svc, runID := journaledRun(t, true, store.RunStatusRunning, false, on, answered, startedAs("n", "tool", 0))
		wantUnavailable(t, nodeChanges(t, svc, runID, "n", -1), unfinishedReason)
	})
}

func TestNodeChanges_UnreadableEventLog(t *testing.T) {
	t.Run("run in the folder", func(t *testing.T) {
		svc, runID := journaledRun(t, false, store.RunStatusFinished, true, opening(store.EventRunStarted, ""))
		svc.store = unreadableLog{svc.store}
		wantUnavailable(t, nodeChanges(t, svc, runID, "n", -1), unreadableNodeReason("n"))
		wantUnavailable(t, nodeChanges(t, svc, runID, "other", -1), unreadableNodeReason("other"))
		wantNoNodeDiff(t, svc, runID, "n", "n.txt", unreadableNodeReason("n"))
	})
	t.Run("worktree run without a snapshot pair", func(t *testing.T) {
		svc, runID := journaledRun(t, true, store.RunStatusFinished, false, opening(store.EventRunStarted, ""))
		svc.store = unreadableLog{svc.store}
		wantUnavailable(t, nodeChanges(t, svc, runID, "n", -1), noBoundaryReason)
	})
}
