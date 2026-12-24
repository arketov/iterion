package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/workspacetrack"
)

const (
	offByWorkflowCause = "workspace_tracking: off in the workflow"
	offByEnvCause      = "ITERION_WORKSPACE_TRACK on the process that ran it"
)

func wantG1(cause string) string {
	return "workspace tracking is off for the current part of this run (" + cause + "), so no review gate was " +
		"recorded for it — check the changes in the workspace itself"
}

func wantG1b(gate int, cause string) string {
	return fmt.Sprintf("the latest recorded review gate (%d) cannot be shown to come after the stretch of this run "+
		"with workspace tracking off (%s), so its range may be out of date — check the changes in the workspace itself",
		gate, cause)
}

func wantG2(cause string) string {
	return "the run started with workspace tracking off (" + cause + "), so the first gate has no starting " +
		"snapshot to compare against — check the changes in the workspace itself"
}

func wantG3(cause string) string {
	return "this run captured no workspace snapshots: it ran with workspace tracking off (" + cause + ")"
}

// gateRun drives an in-place run the way the engine records one: events in the
// run's log, and captures only while the current execution has tracking on.
type gateRun struct {
	t   *testing.T
	srv *Server
	hs  *httptest.Server
	st  store.RunStore
	// tr is the service's own tracker, the one an engine launched by the
	// service captures with. A second instance on the same store would not do:
	// a tracker reads a run's index once, so the panel would miss what another
	// one captures after the first request.
	tr    workspacetrack.Tracker
	ws    string
	id    string
	offBy string
}

func newGateRun(t *testing.T) *gateRun {
	t.Helper()
	srv, hs := newTestServer(t)
	st, err := store.New(srv.cfg.StoreDir)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	tr := srv.runs.WorkspaceTracker()
	if tr == nil {
		t.Fatal("the service has no workspace tracker")
	}
	f := &gateRun{t: t, srv: srv, hs: hs, st: st, tr: tr, ws: t.TempDir(), id: "run-gate-tracking"}
	if _, err := st.CreateRun(context.Background(), f.id, "wf", nil); err != nil {
		t.Fatalf("create run: %v", err)
	}
	f.update(func(r *store.Run) {
		r.WorkDir = f.ws
		r.Status = store.RunStatusPausedWaitingHuman
	})
	return f
}

func (f *gateRun) run() *store.Run {
	f.t.Helper()
	run, err := f.st.LoadRun(context.Background(), f.id)
	if err != nil {
		f.t.Fatalf("load run: %v", err)
	}
	return run
}

func (f *gateRun) update(change func(*store.Run)) {
	f.t.Helper()
	run := f.run()
	change(run)
	if err := f.st.SaveRun(context.Background(), run); err != nil {
		f.t.Fatalf("save run: %v", err)
	}
}

func (f *gateRun) event(typ store.EventType, data map[string]any) {
	f.t.Helper()
	if _, err := f.st.AppendEvent(context.Background(), f.id, store.Event{Type: typ, RunID: f.id, Data: data}); err != nil {
		f.t.Fatalf("append %s: %v", typ, err)
	}
}

// open starts an execution: offBy is "" for one that captures.
func (f *gateRun) open(typ store.EventType, offBy string) {
	f.t.Helper()
	f.offBy = offBy
	data := map[string]any{}
	if offBy != "" {
		data["workspace_tracking_off"] = offBy
	}
	f.event(typ, data)
}

func (f *gateRun) start(offBy string)  { f.t.Helper(); f.open(store.EventRunStarted, offBy) }
func (f *gateRun) resume(offBy string) { f.t.Helper(); f.open(store.EventRunResumed, offBy) }

func (f *gateRun) capture(label string) {
	f.t.Helper()
	if f.offBy != "" {
		return
	}
	if _, err := f.tr.Capture(f.id, f.ws, label); err != nil {
		f.t.Fatalf("capture %s: %v", label, err)
	}
}

// node runs a tool node that writes <name>.
func (f *gateRun) node(node, name string) {
	f.t.Helper()
	f.capture(workspacetrack.Label(workspacetrack.PhasePre, node, 0))
	writeIn(f.t, f.ws, name, name+" body\n")
	f.capture(workspacetrack.Label(workspacetrack.PhasePost, node, 0))
}

// recordGate anchors the next gate and returns its number; -1 with tracking off.
func (f *gateRun) recordGate() int {
	f.t.Helper()
	if f.offBy != "" {
		return -1
	}
	seq := workspacetrack.NextGateSeq(f.tr, f.id)
	f.capture(workspacetrack.GateLabel(seq))
	return seq
}

// gate is a human node's pause: it announces the gate it recorded.
func (f *gateRun) gate() {
	f.t.Helper()
	data := map[string]any{}
	if seq := f.recordGate(); seq >= 0 {
		data["review_gate_seq"] = seq
	}
	f.event(store.EventHumanInputRequested, data)
}

// reviewGate is an `interaction: review` pause: the gate is recorded but the
// pause does not carry its number.
func (f *gateRun) reviewGate() {
	f.t.Helper()
	f.recordGate()
	f.event(store.EventHumanInputRequested, map[string]any{})
}

func (f *gateRun) corruptLog() error {
	f.t.Helper()
	path := filepath.Join(f.srv.cfg.StoreDir, "runs", f.id, "events.jsonl")
	log, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		f.t.Fatalf("open event log: %v", err)
	}
	_, werr := log.WriteString(strings.Repeat("{not json\n", 10))
	if cerr := log.Close(); werr != nil || cerr != nil {
		f.t.Fatalf("corrupt event log: %v / %v", werr, cerr)
	}
	_, lerr := f.st.LoadEvents(context.Background(), f.id)
	if lerr == nil {
		f.t.Fatal("the corrupted log still reads")
	}
	return lerr
}

func (f *gateRun) get(path string) (int, []byte) {
	f.t.Helper()
	resp, err := http.Get(f.hs.URL + "/api/runs/" + f.id + path)
	if err != nil {
		f.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatalf("read %s: %v", path, err)
	}
	return resp.StatusCode, body
}

func (f *gateRun) scope(query string) reviewScopeResponse {
	f.t.Helper()
	code, body := f.get("/review/scope" + query)
	if code != http.StatusOK {
		f.t.Fatalf("scope%s: status %d: %s", query, code, body)
	}
	var out reviewScopeResponse
	if err := json.Unmarshal(body, &out); err != nil {
		f.t.Fatalf("scope%s: decode %q: %v", query, body, err)
	}
	return out
}

// wantNoRange asserts the whole shape of an answer without a range.
func (f *gateRun) wantNoRange(query string, gateSeq int, reason string) {
	f.t.Helper()
	got := f.scope(query)
	want := reviewScopeResponse{RunID: f.id, GateSeq: gateSeq, Reason: reason, Groups: []reviewScopeGroup{}}
	if !reflect.DeepEqual(got, want) {
		f.t.Errorf("scope%s:\n got %+v\nwant %+v", query, got, want)
	}
}

func (f *gateRun) wantRange(query string, gateSeq int, files ...string) {
	f.t.Helper()
	got := f.scope(query)
	if !got.Available {
		f.t.Errorf("scope%s unavailable: %s", query, got.Reason)
		return
	}
	var paths []string
	for _, g := range got.Groups {
		for _, file := range g.Files {
			paths = append(paths, file.Path)
		}
	}
	slices.Sort(paths)
	if got.GateSeq != gateSeq || !slices.Equal(paths, files) || got.TotalFiles != len(files) {
		f.t.Errorf("scope%s: gate %d files %v (total %d), want gate %d files %v",
			query, got.GateSeq, paths, got.TotalFiles, gateSeq, files)
	}
}

// Г1
func TestReviewScopeTracking_RunWithNoSnapshotSaysItCapturedNone(t *testing.T) {
	f := newGateRun(t)
	f.start("workflow")
	f.node("A", "a.txt")
	f.gate()

	f.wantNoRange("", 0, wantG3(offByWorkflowCause))
	f.wantNoRange("?gate=2", 2, wantG3(offByWorkflowCause))
}

// Г2, Г3
func TestReviewScopeTracking_CurrentPartOffHidesTheOlderGateUnlessRequested(t *testing.T) {
	f := newGateRun(t)
	f.start("")
	f.node("A", "a.txt")
	f.gate()
	f.resume("env")
	f.node("B", "b.txt")
	f.gate()

	f.wantNoRange("", 0, wantG1(offByEnvCause))
	code, body := f.get("/review/diff?path=b.txt")
	if code != http.StatusConflict || !strings.Contains(string(body), "no review range: workspace tracking is off") {
		t.Errorf("diff: %d %s, want 409 naming the reason", code, body)
	}

	f.wantRange("?gate=0", 0, "a.txt")
	if code, body := f.get("/review/diff?path=a.txt&gate=0"); code != http.StatusOK {
		t.Errorf("diff of a recorded gate: %d %s", code, body)
	}
	// A gate that was never recorded keeps the reason it always had.
	if got := f.scope("?gate=7"); got.Available || got.Reason != "gate 7 was never reached (recorded: [0])" {
		t.Errorf("unrecorded gate = %+v", got)
	}
}

// Г4, Г5
func TestReviewScopeTracking_FirstGateOfARunStartedOffHasNoRange(t *testing.T) {
	f := newGateRun(t)
	f.start("env")
	f.node("A", "a.txt")
	f.gate()
	f.resume("")
	f.node("B", "b.txt")
	f.gate()

	f.wantNoRange("", 0, wantG2(offByEnvCause))
	f.wantNoRange("?gate=0", 0, wantG2(offByEnvCause))

	f.resume("")
	f.node("C", "c.txt")
	f.gate()

	f.wantRange("", 1, "c.txt")
	f.wantNoRange("?gate=0", 0, wantG2(offByEnvCause))
}

// Г6: two recorded snapshots are a full before/after, stretch or not.
func TestReviewScopeTracking_RangeBetweenTwoSnapshotsSpansTheStretch(t *testing.T) {
	f := newGateRun(t)
	f.start("")
	f.node("A", "a.txt")
	f.gate()
	f.resume("env")
	f.node("B", "b.txt")
	f.gate()
	f.resume("")
	f.node("C", "c.txt")
	f.gate()

	f.wantRange("", 1, "b.txt", "c.txt")
	other := ""
	for _, g := range f.scope("").Groups {
		if g.NodeID == "" {
			for _, file := range g.Files {
				other += file.Path
			}
		}
	}
	if other != "b.txt" {
		t.Errorf("Other changes holds %q, want b.txt, which has no node boundary", other)
	}
}

// Г7
func TestReviewScopeTracking_GateOlderThanAStretchIsNotTheCurrentOne(t *testing.T) {
	f := newGateRun(t)
	f.start("")
	f.node("A", "a.txt")
	f.gate()
	f.resume("env")
	f.node("B", "b.txt")
	f.gate()
	f.resume("")
	f.node("C", "c.txt")
	f.update(func(r *store.Run) { r.Status = store.RunStatusFinished })

	f.wantNoRange("", 0, wantG1b(0, offByEnvCause))
	f.wantRange("?gate=0", 0, "a.txt")
}

// Г8, Г9
func TestReviewScopeTracking_LoopGateAfterAStretch(t *testing.T) {
	f := newGateRun(t)
	f.start("")
	f.node("W", "w0.txt")
	f.gate()
	f.resume("env")
	f.node("W", "w1.txt")
	f.gate()

	f.wantNoRange("", 0, wantG1(offByEnvCause))
	f.wantRange("?gate=0", 0, "w0.txt")

	f.resume("")
	f.node("W", "w2.txt")
	f.gate()

	f.wantRange("", 1, "w1.txt", "w2.txt")
}

// Г10: what was recorded stays readable whatever the studio's environment says.
func TestReviewScopeTracking_StudioStartedOffShowsARecordedRange(t *testing.T) {
	t.Setenv("ITERION_WORKSPACE_TRACK", "off")
	f := newGateRun(t)
	f.start("")
	f.node("A", "a.txt")
	f.gate()

	f.wantRange("", 0, "a.txt")
}

func TestReviewScopeTracking_ReviewGateWithoutANumberIsReadOnlyByGate(t *testing.T) {
	f := newGateRun(t)
	f.start("")
	f.node("A", "a.txt")
	f.resume("env")
	f.node("B", "b.txt")
	f.resume("")
	f.node("C", "c.txt")
	f.reviewGate()

	f.wantNoRange("", 0, wantG1b(0, offByEnvCause))
	f.wantRange("?gate=0", 0, "a.txt", "b.txt", "c.txt")
}

// A re-pause of the same gate repeats its number without a new capture, so it
// must not make an old gate look current.
func TestReviewScopeTracking_RepeatedGateNumberKeepsItsFirstDate(t *testing.T) {
	f := newGateRun(t)
	f.start("")
	f.node("A", "a.txt")
	f.gate()
	f.resume("env")
	f.node("B", "b.txt")
	f.resume("")
	f.event(store.EventHumanInputRequested, map[string]any{"review_gate_seq": 0})

	f.wantNoRange("", 0, wantG1b(0, offByEnvCause))
}

// A paused run without recorded gates is answered from its first capture.
func TestReviewScopeTracking_PausedRunWithoutGateLabels(t *testing.T) {
	t.Run("started off", func(t *testing.T) {
		f := newGateRun(t)
		f.start("env")
		f.resume("")
		f.node("B", "b.txt")

		f.wantNoRange("", 0, wantG2(offByEnvCause))
		f.wantNoRange("?gate=3", 3, wantG2(offByEnvCause))

		f.update(func(r *store.Run) { r.Status = store.RunStatusFinished })
		if got := f.scope(""); got.Available || got.Reason != "no review gate has been reached in this run yet" {
			t.Errorf("finished run = %+v, want the reason it always had", got)
		}
	})
	t.Run("current part off", func(t *testing.T) {
		f := newGateRun(t)
		f.start("")
		f.node("A", "a.txt")
		f.resume("workflow")
		f.node("B", "b.txt")

		f.wantNoRange("", 0, wantG1(offByWorkflowCause))
	})
	t.Run("started on, stretch in the past", func(t *testing.T) {
		f := newGateRun(t)
		f.start("")
		f.node("A", "a.txt")
		f.resume("env")
		f.resume("")
		f.node("C", "c.txt")

		f.wantRange("", 0, "a.txt", "c.txt")
	})
}

func TestReviewScopeTracking_RunThatAlwaysCapturedAnswersAsBefore(t *testing.T) {
	f := newGateRun(t)
	f.start("")
	f.node("A", "a.txt")
	same := func() {
		t.Helper()
		for query, gate := range map[string]int{"": -1, "?gate=0": 0, "?gate=1": 1, "?gate=9": 9} {
			want, err := json.Marshal(buildReviewScope(f.run(), gate, f.tr))
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var wantScope reviewScopeResponse
			if err := json.Unmarshal(want, &wantScope); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got := f.scope(query); !reflect.DeepEqual(got, wantScope) {
				t.Errorf("scope%s:\n got %+v\nwant %+v", query, got, wantScope)
			}
		}
	}

	same() // no gate label yet: the paused run's fallback range
	f.gate()
	f.resume("")
	f.node("B", "b.txt")
	f.reviewGate()
	same()
}

func TestReviewScopeTracking_DeletedFileWithoutARangeIsNotFound(t *testing.T) {
	f := newGateRun(t)
	f.start("")
	f.node("A", "a.txt")
	f.gate()
	f.resume("env")
	f.node("B", "b.txt")
	if err := os.Remove(filepath.Join(f.ws, "a.txt")); err != nil {
		t.Fatalf("remove: %v", err)
	}

	if code, body := f.get("/workspace-files/a.txt"); code != http.StatusNotFound {
		t.Errorf("deleted file without a range: %d %s, want 404", code, body)
	}
	if code, body := f.get("/workspace-files/a.txt?gate=0"); code != http.StatusOK || string(body) != "a.txt body\n" {
		t.Errorf("deleted file of a recorded gate: %d %q, want the snapshot's content", code, body)
	}
	if code, body := f.get("/workspace-files/b.txt"); code != http.StatusOK || string(body) != "b.txt body\n" {
		t.Errorf("file on disk: %d %q, want it served without a range", code, body)
	}
}

func TestReviewScopeTracking_UnreadableLogGivesNoRange(t *testing.T) {
	f := newGateRun(t)
	f.start("")
	f.node("A", "a.txt")
	f.gate()
	readErr := f.corruptLog()

	want := "could not determine whether this run had stretches without workspace tracking " +
		"(its event log could not be read: " + readErr.Error() + ")"
	f.wantNoRange("", 0, want)
	f.wantNoRange("?gate=0", 0, want)
	if code, body := f.get("/review/diff?path=a.txt"); code != http.StatusConflict {
		t.Errorf("diff: %d %s, want 409", code, body)
	}

	// The rules need a folder on this host and a tracker: without either, the
	// log is not read and the answer is the one it always was.
	run := f.run()
	if got := f.srv.reviewScope(context.Background(), run, -1, nil); !strings.Contains(got.Reason, "versioning is disabled") {
		t.Errorf("without a tracker: %q", got.Reason)
	}
	run.WorkDir = filepath.Join(f.ws, "gone")
	if got := f.srv.reviewScope(context.Background(), run, -1, f.tr); !strings.Contains(got.Reason, "no workspace on this host") {
		t.Errorf("without the folder: %q", got.Reason)
	}
}

func TestReviewScopeTracking_WorktreeRunIgnoresTheLog(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	f := newGateRun(t)
	gitIn(t, f.ws, "init", "-q", "-b", "main")
	gitIn(t, f.ws, "config", "user.email", "iterion@example.test")
	gitIn(t, f.ws, "config", "user.name", "iterion")
	writeIn(t, f.ws, "README.md", "base\n")
	gitIn(t, f.ws, "add", "-A")
	gitIn(t, f.ws, "commit", "-q", "-m", "base")
	base := gitIn(t, f.ws, "rev-parse", "HEAD")
	writeIn(t, f.ws, "a.txt", "produced\n")
	snapshotAs(t, f.ws, store.ReviewGateRef(f.id, 0))
	f.update(func(r *store.Run) { r.Worktree, r.BaseCommit = true, base })
	f.start("env")

	f.wantRange("", 0, "a.txt")
	f.corruptLog()
	f.wantRange("", 0, "a.txt")
}
