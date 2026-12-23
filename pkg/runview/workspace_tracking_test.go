package runview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/store"
)

// journalStore serves a scripted event log, or a read failure.
type journalStore struct {
	store.RunStore
	events []*store.Event
	err    error
}

func (s journalStore) LoadEvents(context.Context, string) ([]*store.Event, error) {
	return s.events, s.err
}

func opening(typ store.EventType, offBy string) store.Event {
	evt := store.Event{Type: typ, Data: map[string]any{}}
	if offBy != "" {
		evt.Data["workspace_tracking_off"] = offBy
	}
	return evt
}

// launchOf is a node_started; a negative iteration records none.
func launchOf(node string, iteration int, path string) store.Event {
	evt := store.Event{Type: store.EventNodeStarted, NodeID: node, Data: map[string]any{}}
	if iteration >= 0 {
		// The type a decoded JSON line carries.
		evt.Data["iteration"] = float64(iteration)
	}
	if path != "" {
		evt.Data["iteration_path"] = path
	}
	return evt
}

// journalOf numbers the events from 0 in the order given and loads them.
func journalOf(t *testing.T, events ...store.Event) *WorkspaceTrackingJournal {
	t.Helper()
	s := journalStore{}
	for i := range events {
		evt := events[i]
		evt.Seq = int64(i)
		s.events = append(s.events, &evt)
	}
	j, err := LoadWorkspaceTrackingJournal(context.Background(), s, "run")
	if err != nil {
		t.Fatalf("load journal: %v", err)
	}
	return j
}

func newJournalRun(t *testing.T) (store.RunStore, string, string) {
	t.Helper()
	storeDir := filepath.Join(t.TempDir(), "store")
	st, err := store.New(storeDir)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	const runID = "run-journal"
	if _, err := st.CreateRun(context.Background(), runID, "wf", nil); err != nil {
		t.Fatalf("create run: %v", err)
	}
	return st, runID, filepath.Join(storeDir, "runs", runID, "events.jsonl")
}

func appendEvents(t *testing.T, st store.RunStore, runID string, events ...store.Event) {
	t.Helper()
	for _, evt := range events {
		if _, err := st.AppendEvent(context.Background(), runID, evt); err != nil {
			t.Fatalf("append %s: %v", evt.Type, err)
		}
	}
}

func TestLoadWorkspaceTrackingJournal_BoundsStretchesBySeqNotTime(t *testing.T) {
	st, runID, _ := newJournalRun(t)
	events := []store.Event{
		opening(store.EventRunStarted, "workflow"), // 0: stretch
		launchOf("a", 0, ""),                       // 1
		opening(store.EventRunResumed, ""),         // 2
		launchOf("b", 0, ""),                       // 3
		opening(store.EventRunResumed, "env"),      // 4: stretch
		{Type: store.EventRunRewound, NodeID: "a"}, // 5: removes nothing
		opening(store.EventRunResumed, "env"),      // 6: stretch
		launchOf("a", 0, ""),                       // 7
	}
	events[4].Data["resumed_from"] = "failed"
	// Times run backwards: only the sequence may order the stretches.
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for i := range events {
		events[i].Timestamp = base.Add(-time.Duration(i) * time.Hour)
	}
	appendEvents(t, st, runID, events...)

	j, err := LoadWorkspaceTrackingJournal(context.Background(), st, runID)
	if err != nil {
		t.Fatalf("load journal: %v", err)
	}
	if len(j.Events) != len(events) {
		t.Fatalf("events read = %d, want %d", len(j.Events), len(events))
	}
	type bounds struct {
		from, until int64
		offBy       string
		answers     bool
	}
	var got []bounds
	for _, s := range j.Stretches {
		got = append(got, bounds{s.FromSeq, s.UntilSeq, s.OffBy, s.OpenedByPauseAnswer()})
	}
	want := []bounds{
		{0, 2, "workflow", false},
		{4, 6, "env", false},
		{6, 0, "env", true},
	}
	if len(got) != len(want) {
		t.Fatalf("stretches = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("stretch %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	for seq, uncaptured := range map[int64]bool{0: true, 1: true, 2: false, 3: false, 4: true, 7: true} {
		if _, ok := j.StretchAt(seq); ok != uncaptured {
			t.Errorf("StretchAt(%d) = %v, want %v", seq, ok, uncaptured)
		}
	}
	if s, ok := j.RunStart(); !ok || s.Cause() != "workspace_tracking: off in the workflow" {
		t.Errorf("RunStart = %+v, %v, want the workflow stretch", s, ok)
	}
	if s, ok := j.CurrentExecution(); !ok || s.FromSeq != 6 || s.Cause() != "ITERION_WORKSPACE_TRACK on the process that ran it" {
		t.Errorf("CurrentExecution = %+v, %v, want the last env stretch", s, ok)
	}
	if !j.BeganAfter(5) || j.BeganAfter(6) {
		t.Errorf("BeganAfter(5), BeganAfter(6) = %v, %v, want true, false", j.BeganAfter(5), j.BeganAfter(6))
	}
	if j.LastSeq() != 7 {
		t.Errorf("LastSeq = %d, want 7", j.LastSeq())
	}
	if launches := j.Launches("a"); len(launches) != 2 || launches[0].Event.Seq != 1 || launches[1].Event.Seq != 7 {
		t.Errorf("Launches(a) = %+v, want the launches at seq 1 and 7", launches)
	}
}

func TestWorkspaceTrackingJournal_TellsTheRunStartFromTheCurrentExecution(t *testing.T) {
	j := journalOf(t,
		opening(store.EventRunStarted, ""),
		opening(store.EventRunResumed, "env"),
		opening(store.EventRunResumed, ""),
	)
	if _, ok := j.RunStart(); ok {
		t.Error("RunStart reports a run launched with captures as uncaptured")
	}
	if _, ok := j.CurrentExecution(); ok {
		t.Error("CurrentExecution reports an execution with captures as uncaptured")
	}
	if s, ok := j.Latest(); !ok || s.FromSeq != 1 || s.UntilSeq != 2 {
		t.Errorf("Latest = %+v, %v, want the closed stretch [1, 2)", s, ok)
	}
}

func TestWorkspaceTrackingJournal_LaunchWithoutAnIterationIsNotIterationZero(t *testing.T) {
	j := journalOf(t, launchOf("a", 0, ""), launchOf("a", -1, ""), launchOf("a", 2, "loop=2"))
	got := j.Launches("a")
	if len(got) != 3 {
		t.Fatalf("launches = %d, want 3", len(got))
	}
	if !got[0].HasIteration || got[0].Iteration != 0 || got[1].HasIteration {
		t.Errorf("iterations = %+v, want 0 recorded then none", got[:2])
	}
	if got[2].Iteration != 2 || got[2].IterationPath != "loop=2" {
		t.Errorf("third launch = %+v, want iteration 2 on path loop=2", got[2])
	}
}

func TestLoadWorkspaceTrackingJournal_MissingLogHoldsNoStretch(t *testing.T) {
	st, runID, path := newJournalRun(t)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove event log: %v", err)
	}
	j, err := LoadWorkspaceTrackingJournal(context.Background(), st, runID)
	if err != nil {
		t.Fatalf("a missing event log is not an error: %v", err)
	}
	if len(j.Stretches) != 0 || len(j.Events) != 0 {
		t.Errorf("journal = %+v, want empty", j)
	}
}

func TestLoadWorkspaceTrackingJournal_SkipsOneCorruptLineAndFailsOnMassCorruption(t *testing.T) {
	st, runID, path := newJournalRun(t)
	appendEvents(t, st, runID, opening(store.EventRunStarted, "env"))
	corrupt := func(lines int) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatalf("open event log: %v", err)
		}
		defer f.Close()
		if _, err := f.WriteString(strings.Repeat("{not json\n", lines)); err != nil {
			t.Fatalf("corrupt event log: %v", err)
		}
	}

	corrupt(1)
	j, err := LoadWorkspaceTrackingJournal(context.Background(), st, runID)
	if err != nil {
		t.Fatalf("one corrupt line must be skipped: %v", err)
	}
	if len(j.Stretches) != 1 {
		t.Errorf("stretches = %+v, want the one of run_started", j.Stretches)
	}

	corrupt(3)
	if _, err := LoadWorkspaceTrackingJournal(context.Background(), st, runID); !errors.Is(err, store.ErrEventsCorrupted) {
		t.Errorf("err = %v, want the store's own corruption error", err)
	}
}

func TestAnchorRefusal_AcceptsOnlyAnAnchorEveryUncapturedLaunchPrecedes(t *testing.T) {
	loops := func(names ...string) *ir.Workflow {
		wf := &ir.Workflow{Loops: map[string]*ir.Loop{}}
		for _, name := range names {
			wf.Loops[name] = &ir.Loop{Name: name, Body: map[string]bool{"w": true}}
		}
		return wf
	}
	const (
		byEnv      = "ITERION_WORKSPACE_TRACK on the process that ran it"
		byWorkflow = "workspace_tracking: off in the workflow"
		tail       = " — the workspace was left as-is (see --list-snapshots, or rewind with --restore-scope none)"
	)
	ranAgain := func(n, m int, cause string) string {
		return fmt.Sprintf(`"w" ran again (iteration %d) with workspace tracking off (%s) after the pre-execution `+
			`snapshot of iteration %d was taken — restoring that one would discard work the checkpoint still claims, `+
			`so the workspace was left as-is (see --list-snapshots, or rewind with --restore-scope none)`, n, cause, m)
	}
	started := opening(store.EventRunStarted, "")
	off := opening(store.EventRunResumed, "env")
	on := opening(store.EventRunResumed, "")

	cases := []struct {
		name   string
		wf     *ir.Workflow
		m      int
		events []store.Event
		want   string
	}{
		{
			name:   "first launch of the iteration was uncaptured",
			wf:     loops(),
			events: []store.Event{opening(store.EventRunStarted, "workflow"), launchOf("w", 0, ""), on, launchOf("w", 0, "")},
			want: `"w" first ran iteration 0 with workspace tracking off (` + byWorkflow + `), so its pre-execution ` +
				`snapshot was taken after it had already run` + tail,
		},
		{
			name: "the latest uncaptured later iteration is named",
			wf:   loops("retry"),
			events: []store.Event{
				started, launchOf("w", 0, "retry=0"),
				off, launchOf("w", 1, "retry=1"),
				opening(store.EventRunResumed, "workflow"), launchOf("w", 2, "retry=2"),
			},
			want: ranAgain(2, 0, byWorkflow),
		},
		{
			name:   "nested loops repeat the number on another path",
			wf:     loops("inner", "outer"),
			m:      1,
			events: []store.Event{started, launchOf("w", 1, "inner=1;outer=0"), off, launchOf("w", 1, "inner=0;outer=1")},
			want:   ranAgain(1, 1, byEnv),
		},
		{
			name:   "no path under two loops cannot prove the same pass",
			wf:     loops("inner", "outer"),
			m:      1,
			events: []store.Event{started, launchOf("w", 1, ""), off, launchOf("w", 1, "")},
			want:   ranAgain(1, 1, byEnv),
		},
		{
			name:   "the same path under two loops is the same pass",
			wf:     loops("inner", "outer"),
			m:      1,
			events: []store.Event{started, launchOf("w", 1, "inner=1;outer=0"), off, launchOf("w", 1, "inner=1;outer=0")},
		},
		{
			name:   "no path under one loop repeats the same iteration",
			wf:     loops("retry"),
			m:      1,
			events: []store.Event{started, launchOf("w", 1, ""), off, launchOf("w", 1, "")},
		},
		{
			name:   "uncaptured launch without an iteration number",
			wf:     loops(),
			events: []store.Event{started, launchOf("w", 0, ""), off, launchOf("w", -1, "")},
			want: `"w" ran with workspace tracking off (` + byEnv + `) in an execution that records no iteration number, ` +
				`so its pre-execution snapshot cannot be shown to be current` + tail,
		},
		{
			name: "uncaptured launches all older than the anchor",
			wf:   loops("retry"),
			m:    2,
			events: []store.Event{
				started, launchOf("w", 0, "retry=0"),
				off, launchOf("w", 1, "retry=1"),
				on, launchOf("w", 2, "retry=2"),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := anchorRefusal(journalOf(t, tc.events...), tc.wf, "w", tc.m); got != tc.want {
				t.Errorf("anchorRefusal =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
