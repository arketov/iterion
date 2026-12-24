package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/arketov/iterion/pkg/dsl/ir"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/workspacetrack"
)

const trackingOffLogLine = "workspace captures are off for this execution"

// recordingTracker is a real tracker that remembers every call the engine
// makes to it, so "the engine never touches the tracker" is observable. Tests
// read the recorded chain through the embedded Native, which records nothing.
type recordingTracker struct {
	*workspacetrack.Native
	mu    sync.Mutex
	calls []string
}

func (r *recordingTracker) note(call string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
}

func (r *recordingTracker) recorded() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

func (r *recordingTracker) Capture(runID, dir, label string) (*workspacetrack.Snapshot, error) {
	r.note("Capture " + label)
	return r.Native.Capture(runID, dir, label)
}

func (r *recordingTracker) CaptureContext(ctx context.Context, runID, dir, label string) (*workspacetrack.Snapshot, error) {
	r.note("CaptureContext " + label)
	return r.Native.CaptureContext(ctx, runID, dir, label)
}

func (r *recordingTracker) Alias(runID, label, snapshotID string) error {
	r.note("Alias " + label)
	return r.Native.Alias(runID, label, snapshotID)
}

func (r *recordingTracker) Resolve(runID, label string) (string, bool) {
	r.note("Resolve " + label)
	return r.Native.Resolve(runID, label)
}

func (r *recordingTracker) Head(runID string) string {
	r.note("Head")
	return r.Native.Head(runID)
}

func (r *recordingTracker) Load(runID, snapshotID string) (*workspacetrack.Snapshot, error) {
	r.note("Load " + snapshotID)
	return r.Native.Load(runID, snapshotID)
}

func (r *recordingTracker) Labels(runID string) map[string]string {
	r.note("Labels")
	return r.Native.Labels(runID)
}

// trackingFixture is one in-place run driven across several engines, the way a
// launch and its resumes are: each call to engine builds a new one, which
// resolves the mode from the workflow and the environment of that moment.
type trackingFixture struct {
	t       *testing.T
	store   store.RunStore
	tracker *recordingTracker
	workDir string
	runID   string
	writes  int
}

func newTrackingFixture(t *testing.T) *trackingFixture {
	t.Helper()
	t.Setenv("ITERION_WORKSPACE_TRACK", "")
	return &trackingFixture{
		t:       t,
		store:   tmpStore(t),
		tracker: &recordingTracker{Native: workspacetrack.NewNative(t.TempDir())},
		workDir: t.TempDir(),
		runID:   "run-tracking",
	}
}

// write leaves a new file in the workspace, so each boundary that is captured
// has something of its own to record.
func (f *trackingFixture) write() {
	f.writes++
	name := filepath.Join(f.workDir, fmt.Sprintf("out-%d.txt", f.writes))
	if err := os.WriteFile(name, []byte(name), 0o600); err != nil {
		f.t.Errorf("write %s: %v", name, err)
	}
}

func (f *trackingFixture) executor() *stubExecutor {
	exec := newStubExecutor()
	exec.on("write", func(map[string]any) (map[string]any, error) {
		f.write()
		return map[string]any{}, nil
	})
	return exec
}

func (f *trackingFixture) engine(wf *ir.Workflow, opts ...EngineOption) *Engine {
	all := append([]EngineOption{WithWorkDir(f.workDir), WithWorkspaceTracker(f.tracker)}, opts...)
	return New(wf, f.store, f.executor(), all...)
}

// start launches the run, which stops at its first human gate.
func (f *trackingFixture) start(wf *ir.Workflow, opts ...EngineOption) {
	f.t.Helper()
	if err := f.engine(wf, opts...).Run(context.Background(), f.runID, nil); !errors.Is(err, ErrRunPaused) {
		f.t.Fatalf("Run = %v, want ErrRunPaused", err)
	}
}

// answer resumes the gate: a refusal loops back to another write and another
// gate, an approval finishes the run.
func (f *trackingFixture) answer(wf *ir.Workflow, approved bool, opts ...EngineOption) {
	f.t.Helper()
	err := f.engine(wf, opts...).Resume(context.Background(), f.runID, map[string]any{"approved": approved})
	if approved && err != nil {
		f.t.Fatalf("Resume (approve) = %v, want nil", err)
	}
	if !approved && !errors.Is(err, ErrRunPaused) {
		f.t.Fatalf("Resume (refuse) = %v, want ErrRunPaused", err)
	}
}

func (f *trackingFixture) labels() map[string]string { return f.tracker.Native.Labels(f.runID) }

// offKeys returns, for each event of typ in stream order, the value of the
// journal key, "" when the event does not carry it at all.
func (f *trackingFixture) offKeys(typ store.EventType) []string {
	f.t.Helper()
	var out []string
	for _, ev := range eventsOf(f.t, f.store, f.runID, typ) {
		v, present := ev.Data[WorkspaceTrackingOffKey]
		if !present {
			out = append(out, "")
			continue
		}
		s, ok := v.(string)
		if !ok || s == "" {
			f.t.Errorf("%s: %s = %#v, want a non-empty string or no key", typ, WorkspaceTrackingOffKey, v)
		}
		out = append(out, s)
	}
	return out
}

func (f *trackingFixture) wantOffKeys(started, resumed []string) {
	f.t.Helper()
	if got := f.offKeys(store.EventRunStarted); !slices.Equal(got, started) {
		f.t.Errorf("run_started %s = %q, want %q", WorkspaceTrackingOffKey, got, started)
	}
	if got := f.offKeys(store.EventRunResumed); !slices.Equal(got, resumed) {
		f.t.Errorf("run_resumed %s = %q, want %q", WorkspaceTrackingOffKey, got, resumed)
	}
}

// trackingWorkflow is write → gate, looping on a refusal.
func trackingWorkflow(mode string) *ir.Workflow {
	return &ir.Workflow{
		Name:              "tracking",
		Entry:             "write",
		WorkspaceTracking: mode,
		Nodes: map[string]ir.Node{
			"write": &ir.ToolNode{BaseNode: ir.BaseNode{ID: "write"}},
			"gate": &ir.HumanNode{
				BaseNode:          ir.BaseNode{ID: "gate"},
				InteractionFields: ir.InteractionFields{Interaction: ir.InteractionHuman},
			},
			"done": &ir.DoneNode{BaseNode: ir.BaseNode{ID: "done"}},
		},
		Edges: []*ir.Edge{
			{From: "write", To: "gate"},
			{From: "gate", To: "done", Condition: "approved"},
			{From: "gate", To: "write", Condition: "approved", Negated: true, LoopName: "cycle"},
		},
		Loops: map[string]*ir.Loop{"cycle": {Name: "cycle", MaxIterations: 5}},
	}
}

// flakyWorkflow is write → flaky → gate, for the stop boundary of a failure.
func flakyWorkflow(mode string) *ir.Workflow {
	return &ir.Workflow{
		Name:              "tracking_flaky",
		Entry:             "write",
		WorkspaceTracking: mode,
		Nodes: map[string]ir.Node{
			"write": &ir.ToolNode{BaseNode: ir.BaseNode{ID: "write"}},
			"flaky": &ir.ToolNode{BaseNode: ir.BaseNode{ID: "flaky"}},
			"gate": &ir.HumanNode{
				BaseNode:          ir.BaseNode{ID: "gate"},
				InteractionFields: ir.InteractionFields{Interaction: ir.InteractionHuman},
			},
			"done": &ir.DoneNode{BaseNode: ir.BaseNode{ID: "done"}},
		},
		Edges: []*ir.Edge{
			{From: "write", To: "flaky"},
			{From: "flaky", To: "gate"},
			{From: "gate", To: "done"},
		},
	}
}

// flakyEngine builds an engine whose `flaky` node writes, then fails when asked.
func (f *trackingFixture) flakyEngine(mode string, fail bool) *Engine {
	exec := f.executor()
	exec.on("flaky", func(map[string]any) (map[string]any, error) {
		f.write()
		if fail {
			return nil, errors.New("flaky node failed")
		}
		return map[string]any{}, nil
	})
	return New(flakyWorkflow(mode), f.store, exec, WithWorkDir(f.workDir), WithWorkspaceTracker(f.tracker))
}

func TestWorkspaceTrackingEnabled_ResolvesBlockThenEnvThenOn(t *testing.T) {
	cases := []struct {
		block, env string
		wantBy     string // "" = captures on
	}{
		{block: "on", env: ""},
		{block: "on", env: "off"},
		{block: "off", env: "", wantBy: WorkspaceTrackingOffByWorkflow},
		{block: "off", env: "off", wantBy: WorkspaceTrackingOffByWorkflow},
		{block: "off", env: "on", wantBy: WorkspaceTrackingOffByWorkflow},
		{block: "", env: "off", wantBy: WorkspaceTrackingOffByEnv},
		{block: "", env: "0", wantBy: WorkspaceTrackingOffByEnv},
		{block: "", env: "false", wantBy: WorkspaceTrackingOffByEnv},
		{block: "", env: "no", wantBy: WorkspaceTrackingOffByEnv},
		{block: "", env: "  OFF ", wantBy: WorkspaceTrackingOffByEnv},
		{block: "", env: ""},
		{block: "", env: "on"},
		{block: "", env: "1"},
		{block: "", env: "true"},
		{block: "", env: "yes"},
		{block: "", env: "disabled"},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("block=%q env=%q", tc.block, tc.env), func(t *testing.T) {
			t.Setenv("ITERION_WORKSPACE_TRACK", tc.env)
			enabled, offBy := WorkspaceTrackingEnabled(&ir.Workflow{WorkspaceTracking: tc.block})
			if enabled != (tc.wantBy == "") || offBy != tc.wantBy {
				t.Errorf("WorkspaceTrackingEnabled = (%v, %q), want (%v, %q)", enabled, offBy, tc.wantBy == "", tc.wantBy)
			}
		})
	}
}

// The priority scenarios: a launch up to the gate, then the answer and the
// resume to the end, under one environment.
func TestWorkspaceTracking_ModeDecidesCapturesAndJournalKey(t *testing.T) {
	cases := []struct {
		name, block, env, wantBy string
	}{
		{name: "block on, env unset", block: "on"},
		{name: "block on, env off", block: "on", env: "off"},
		{name: "block off, env unset", block: "off", wantBy: "workflow"},
		{name: "block off, env off", block: "off", env: "off", wantBy: "workflow"},
		{name: "block off, env on", block: "off", env: "on", wantBy: "workflow"},
		{name: "block unset, env off", env: "off", wantBy: "env"},
		{name: "block unset, env unset"},
		{name: "block unset, env on", env: "on"},
		{name: "block unset, env unrecognised", env: "disabled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newTrackingFixture(t)
			t.Setenv("ITERION_WORKSPACE_TRACK", tc.env)
			wf := trackingWorkflow(tc.block)
			f.start(wf)
			f.answer(wf, true)

			labels := f.labels()
			if tc.wantBy == "" {
				for _, want := range []string{"pre:write:0", "post:write:0", "gate:0", "resume:gate:0"} {
					if labels[want] == "" {
						t.Errorf("label %q missing from a capturing run: %v", want, labels)
					}
				}
			} else {
				if len(labels) != 0 || f.tracker.Native.Head(f.runID) != "" {
					t.Errorf("a run with captures off recorded snapshots: %v", labels)
				}
				if calls := f.tracker.recorded(); len(calls) != 0 {
					t.Errorf("tracker calls with captures off: %q", calls)
				}
			}
			f.wantOffKeys([]string{tc.wantBy}, []string{tc.wantBy})
		})
	}
}

// Every traversal point — a node's boundaries, a failure, a resume of it, a
// pause, a gate and the answer — against a control run that shows the points
// are really crossed.
func TestWorkspaceTrackingOff_NeverCallsTheTrackerAtAnyTraversalPoint(t *testing.T) {
	run := func(t *testing.T, mode string) *trackingFixture {
		t.Helper()
		f := newTrackingFixture(t)
		ctx := context.Background()
		if err := f.flakyEngine(mode, true).Run(ctx, f.runID, nil); err == nil || errors.Is(err, ErrRunPaused) {
			t.Fatalf("Run = %v, want the flaky node's failure", err)
		}
		if err := f.flakyEngine(mode, false).Resume(ctx, f.runID, nil); !errors.Is(err, ErrRunPaused) {
			t.Fatalf("Resume after failure = %v, want ErrRunPaused", err)
		}
		if err := f.flakyEngine(mode, false).Resume(ctx, f.runID, map[string]any{"approved": true}); err != nil {
			t.Fatalf("Resume with the answer = %v", err)
		}
		return f
	}
	gateSeqAnnounced := func(t *testing.T, f *trackingFixture) bool {
		t.Helper()
		for _, ev := range eventsOf(t, f.store, f.runID, store.EventHumanInputRequested) {
			b, err := json.Marshal(ev.Data)
			if err != nil {
				t.Fatalf("marshal pause payload: %v", err)
			}
			if strings.Contains(string(b), "review_gate_seq") {
				return true
			}
		}
		return false
	}

	t.Run("on", func(t *testing.T) {
		f := run(t, "")
		labels := f.labels()
		for _, want := range []string{
			"pre:write:0", "post:write:0",
			"pre:flaky:0", "fail:flaky:0", "resume:flaky:0", "post:flaky:0",
			"pause:gate:0", "gate:0", "resume:gate:0",
		} {
			if labels[want] == "" {
				t.Errorf("label %q missing: %v", want, labels)
			}
		}
		if !gateSeqAnnounced(t, f) {
			t.Error("the gate's pause does not carry review_gate_seq on a capturing run")
		}
		f.wantOffKeys([]string{""}, []string{"", ""})
	})
	t.Run("off", func(t *testing.T) {
		f := run(t, "off")
		if calls := f.tracker.recorded(); len(calls) != 0 {
			t.Errorf("tracker calls with captures off: %q", calls)
		}
		if labels := f.labels(); len(labels) != 0 {
			t.Errorf("labels = %v, want none", labels)
		}
		if gateSeqAnnounced(t, f) {
			t.Error("the gate's pause carries review_gate_seq with captures off")
		}
		f.wantOffKeys([]string{"workflow"}, []string{"workflow", "workflow"})
	})
}

func TestWorkspaceTracking_DefaultRunStartedCarriesNoNewData(t *testing.T) {
	f := newTrackingFixture(t)
	f.start(trackingWorkflow(""))

	started := eventsOf(t, f.store, f.runID, store.EventRunStarted)
	if len(started) != 1 {
		t.Fatalf("run_started events = %d, want 1", len(started))
	}
	for key := range started[0].Data {
		switch key {
		case "engine_version", "engine_commit", "workflow_hash", "launched_by_version", "loops", "attempt":
		default:
			t.Errorf("run_started of a default run carries an unexpected key %q", key)
		}
	}
}

// A path that attaches no tracker (the cloud runner, the dispatcher's own
// root engine) declines nothing, so its journal says nothing.
func TestWorkspaceTracking_HostWithoutTrackerWritesNoJournalKey(t *testing.T) {
	for _, tc := range []struct{ name, block, env string }{
		{name: "block on", block: "on"},
		{name: "block off", block: "off"},
		{name: "env off", env: "off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTrackingFixture(t)
			t.Setenv("ITERION_WORKSPACE_TRACK", tc.env)
			wf := trackingWorkflow(tc.block)
			ctx := context.Background()
			engine := func() *Engine { return New(wf, f.store, f.executor(), WithWorkDir(f.workDir)) }
			if err := engine().Run(ctx, f.runID, nil); !errors.Is(err, ErrRunPaused) {
				t.Fatalf("Run = %v, want ErrRunPaused", err)
			}
			if err := engine().Resume(ctx, f.runID, map[string]any{"approved": true}); err != nil {
				t.Fatalf("Resume = %v", err)
			}
			f.wantOffKeys([]string{""}, []string{""})
		})
	}
}

func TestWorkspaceTracking_ResumeResolvesTheModeAgain(t *testing.T) {
	t.Run("on to off by the environment keeps what was recorded", func(t *testing.T) {
		f := newTrackingFixture(t)
		wf := trackingWorkflow("")
		f.start(wf)
		before, head, calls := f.labels(), f.tracker.Native.Head(f.runID), len(f.tracker.recorded())
		if len(before) == 0 {
			t.Fatal("the first stretch recorded nothing")
		}

		t.Setenv("ITERION_WORKSPACE_TRACK", "off")
		f.answer(wf, false)

		if got := f.labels(); !maps.Equal(got, before) {
			t.Errorf("labels changed on the off stretch: %v, was %v", got, before)
		}
		if got := f.tracker.Native.Head(f.runID); got != head {
			t.Errorf("head moved on the off stretch: %q, was %q", got, head)
		}
		if got := f.tracker.recorded(); len(got) != calls {
			t.Errorf("tracker calls on the off stretch: %q", got[calls:])
		}
		f.wantOffKeys([]string{""}, []string{"env"})
	})

	t.Run("on to off by an edit needs force", func(t *testing.T) {
		f := newTrackingFixture(t)
		f.start(trackingWorkflow(""), WithWorkflowHash("rev-1"))
		before := f.labels()

		edited := trackingWorkflow("off")
		err := f.engine(edited, WithWorkflowHash("rev-2")).Resume(context.Background(), f.runID, map[string]any{"approved": false})
		if !errors.Is(err, ErrWorkflowSourceChanged) {
			t.Fatalf("Resume without force = %v, want ErrWorkflowSourceChanged", err)
		}
		f.answer(edited, false, WithWorkflowHash("rev-2"), WithForceResume(true))

		if got := f.labels(); !maps.Equal(got, before) {
			t.Errorf("labels changed on the off stretch: %v, was %v", got, before)
		}
		f.wantOffKeys([]string{""}, []string{"workflow"})
	})

	t.Run("off to on records from the first node marked after the resume", func(t *testing.T) {
		f := newTrackingFixture(t)
		wf := trackingWorkflow("")
		t.Setenv("ITERION_WORKSPACE_TRACK", "off")
		f.start(wf)
		if labels := f.labels(); len(labels) != 0 {
			t.Fatalf("labels on the off stretch = %v, want none", labels)
		}

		t.Setenv("ITERION_WORKSPACE_TRACK", "")
		f.answer(wf, false)

		labels := f.labels()
		if labels["resume:gate:0"] == "" || labels["pre:gate:0"] != labels["resume:gate:0"] {
			t.Errorf("the first node after the resume must get resume: and pre: at one snapshot: %v", labels)
		}
		for _, want := range []string{"pre:write:1", "post:write:1", "gate:0"} {
			if labels[want] == "" {
				t.Errorf("label %q missing after captures came back on: %v", want, labels)
			}
		}
		f.wantOffKeys([]string{"env"}, []string{""})
	})

	t.Run("on to off to on", func(t *testing.T) {
		f := newTrackingFixture(t)
		wf := trackingWorkflow("")
		f.start(wf) // pause 1, captured
		first := f.labels()

		t.Setenv("ITERION_WORKSPACE_TRACK", "off")
		f.answer(wf, false) // pause 2, nothing captured
		if got := f.labels(); !maps.Equal(got, first) {
			t.Errorf("labels changed on the off stretch: %v, was %v", got, first)
		}

		t.Setenv("ITERION_WORKSPACE_TRACK", "")
		f.answer(wf, false) // pause 3, captured

		labels := f.labels()
		for label, id := range first {
			if labels[label] != id {
				t.Errorf("label %q moved from %q to %q", label, id, labels[label])
			}
		}
		for _, absent := range []string{"pre:write:1", "post:write:1"} {
			if id, ok := labels[absent]; ok {
				t.Errorf("the node run on the off stretch has label %q = %q", absent, id)
			}
		}
		if labels["gate:1"] == "" || labels["gate:2"] != "" {
			t.Errorf("the third pause's gate must take the number after the first's: %v", labels)
		}
		f.wantOffKeys([]string{""}, []string{"env", ""})
	})
}

// The same (node, iteration) runs on all three stretches: the marker the first
// one wrote still names the state the node started from.
func TestWorkspaceTracking_PreMarkerSurvivesAnOffStretch(t *testing.T) {
	f := newTrackingFixture(t)
	ctx := context.Background()
	fails := func(err error) bool { return err != nil && !errors.Is(err, ErrRunPaused) }

	if err := f.flakyEngine("", true).Run(ctx, f.runID, nil); !fails(err) {
		t.Fatalf("Run = %v, want the flaky node's failure", err)
	}
	pre := f.labels()["pre:flaky:0"]
	if pre == "" {
		t.Fatal("pre:flaky:0 missing after the first stretch")
	}

	t.Setenv("ITERION_WORKSPACE_TRACK", "off")
	if err := f.flakyEngine("", true).Resume(ctx, f.runID, nil); !fails(err) {
		t.Fatalf("Resume with captures off = %v, want the flaky node's failure", err)
	}
	t.Setenv("ITERION_WORKSPACE_TRACK", "")
	if err := f.flakyEngine("", false).Resume(ctx, f.runID, nil); !errors.Is(err, ErrRunPaused) {
		t.Fatalf("Resume with captures on = %v, want ErrRunPaused", err)
	}

	labels := f.labels()
	if labels["pre:flaky:0"] != pre {
		t.Errorf("pre:flaky:0 was rewritten: %q, was %q", labels["pre:flaky:0"], pre)
	}
	if labels["resume:flaky:0"] == "" || labels["resume:flaky:0"] == pre {
		t.Errorf("resume:flaky:0 = %q, want a later state than pre:flaky:0 %q", labels["resume:flaky:0"], pre)
	}
}

func TestWorkspaceTracking_LogsAtLaunchAndEveryResumeNotAtConstruction(t *testing.T) {
	f := newTrackingFixture(t)
	var logs bytes.Buffer
	logger := iterlog.New(iterlog.LevelInfo, &logs)
	wf := trackingWorkflow("off")
	said := func() int { return strings.Count(logs.String(), trackingOffLogLine) }

	f.engine(wf, WithLogger(logger))
	if got := said(); got != 0 {
		t.Fatalf("New logged the disablement %d time(s), want none", got)
	}
	f.start(wf, WithLogger(logger))
	if got := said(); got != 1 {
		t.Errorf("after the launch the line was logged %d time(s), want 1", got)
	}
	f.answer(wf, false, WithLogger(logger))
	if got := said(); got != 2 {
		t.Errorf("after one resume the line was logged %d time(s), want 2", got)
	}
}
