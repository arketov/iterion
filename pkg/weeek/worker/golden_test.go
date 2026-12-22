package worker

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/reconcile"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

var updateGolden = flag.Bool("update-weeek-worker-golden", false, "rewrite testdata/pass_lines.golden after a deliberate change of the line of the pass")

const goldenPath = "testdata/pass_lines.golden"

// columnDoing is the column the map of the status passes gives to in_progress.
const columnDoing = int64(102)

// byNames turns the record of a status pass into its v2 form: the open tasks of
// "Todo" are imported into backlog, and the map names the columns.
func byNames(wd *world) binding.Settings {
	filter := false
	return binding.Settings{
		ProjectID: projID, IntervalSeconds: binding.SettingsOf(wd.record(teamOne)).IntervalSeconds,
		AssigneeFilter: &filter, MarkCompletedOnDone: true,
		ImportRules: []binding.ImportRule{{State: "backlog", ColumnName: "Todo"}},
		StatusMap: []binding.StatusRow{
			{State: "backlog", ColumnName: "Todo"},
			{State: "in_progress", ColumnName: "Doing"},
			{State: "done", ColumnName: "Finished"},
		},
	}
}

// Г1: the line of the log of a pass, byte for byte, for every outcome the
// architecture spec gives ("Строка прохода"): ok, cut at each step, partial
// (cut too), error with its class, suspended, and the repeat of a class
// without a request to WEEEK. The passes
// are real (the worker, the Reconciler, the client, the fake server), the
// clock is the controlled one, so `took` is stable. The golden file was
// written from the spec before the run; a changed line is a changed contract,
// so the spec and the operator document change in the same commit. The token
// is in no line.
func TestPassLines_MatchGoldenG1(t *testing.T) {
	var lines []string
	collect := func(name string, wd *world) {
		t.Helper()
		for _, l := range wd.logs.lines(t) {
			if strings.HasPrefix(l.Msg, "weeek sync: team=") && strings.Contains(l.Msg, " outcome=") {
				lines = append(lines, name+"\t"+l.Level+"\t"+l.Msg)
			}
		}
		raw := wd.logs.text()
		if weeektest.ContainsToken(raw, wd.tok) {
			t.Fatalf("%s: the token is in the log", name)
		}
	}
	onePass := func(name string, setup func(wd *world)) {
		t.Helper()
		wd := newWorld(t, memoryPair)
		wd.createBinding(teamOne, boardA)
		if setup != nil {
			setup(wd)
		}
		if n := wd.replica("replica-a", wd.a).worker.Tick(wd.ctx); n != 1 {
			t.Fatalf("%s: %d passes, want 1", name, n)
		}
		collect(name, wd)
	}

	onePass("ok", nil)
	// The deadline comes after the cards were read (P4 is passed) while a step
	// waits: the pass is truncated, its result is ok and the line names where.
	hang := func(c context.Context, _ *reconcile.Pass) error {
		<-c.Done()
		return c.Err()
	}
	for _, at := range []struct {
		name  string
		steps reconcile.Steps
	}{
		{"cut_import", reconcile.Steps{P5: hang}},
		{"cut_status", reconcile.Steps{P7: hang}},
		{"cut_labels", reconcile.Steps{Labels: hang}},
		{"cut_comments", reconcile.Steps{Comments: hang}},
	} {
		onePass(at.name, func(wd *world) {
			wd.budget = 500 * time.Millisecond
			wd.steps = at.steps
		})
	}
	// One board of the project cannot be read: partial, the other board is read.
	onePass("partial", func(wd *world) { wd.weeek.FailBoard(boardB, weeektest.Respond(500, "")) })
	onePass("partial_cut", func(wd *world) {
		wd.weeek.FailBoard(boardB, weeektest.Respond(500, ""))
		wd.budget = 500 * time.Millisecond
		wd.steps = reconcile.Steps{P5: hang}
	})
	onePass("error", func(wd *world) {
		wd.weeek.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(503, "")})
	})
	onePass("suspended", func(wd *world) { wd.weeek.OperatorRemoveProject(projID) })

	// The repeat: no token, so no request leaves; the second pass of the same
	// class is Info with `repeat=2`.
	{
		wd := newWorld(t, memoryPair)
		wd.createBinding(teamOne, boardA)
		m, err := token.New(wd.secretStore, wd.sealer, teamOne)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Delete(wd.ctx); err != nil {
			t.Fatalf("delete token: %v", err)
		}
		r := wd.replica("replica-a", wd.a)
		for i := 0; i < 2; i++ {
			if n := r.worker.Tick(wd.ctx); n != 1 {
				t.Fatalf("repeat: pass %d: %d passes started, want 1", i+1, n)
			}
			wd.clock.Advance(interval)
		}
		collect("repeat", wd)
	}

	// The passes of the status (stage B included): the worker over the real
	// steps, the real local board, an hour of controlled time between passes.
	// picks says which pass (1-based) is a line of the golden and under what
	// name; between runs after each pass.
	multi := func(passes int, picks map[int]string, between func(wd *world, done int)) {
		t.Helper()
		wd := newWorld(t, memoryPair)
		wd.createBinding(teamOne, boardA)
		wd.steps = reconcile.PassSteps()
		// A third column, mapped to in_progress: a card moved there is a
		// projection of exactly one write, the column (a move to done would
		// also set the flag, and an applied flag changes the next plan).
		wd.weeek.AddColumn(weeektest.ColumnSpec{ID: columnDoing, BoardID: boardA, Name: "Doing"})
		if _, err := wd.a.UpdateSettings(wd.ctx, teamOne, byNames(wd)); err != nil {
			t.Fatalf("update the map: %v", err)
		}
		r := wd.replica("replica-a", wd.a)
		seen := 0
		for i := 1; i <= passes; i++ {
			if n := r.worker.Tick(wd.ctx); n != 1 {
				t.Fatalf("pass %d: %d passes started, want 1", i, n)
			}
			var all []logLine
			for _, l := range wd.logs.lines(t) {
				if strings.HasPrefix(l.Msg, "weeek sync: team=") && strings.Contains(l.Msg, " outcome=") {
					all = append(all, l)
				}
			}
			if name, ok := picks[i]; ok {
				for _, l := range all[seen:] {
					lines = append(lines, name+"\t"+l.Level+"\t"+l.Msg)
				}
			}
			seen = len(all)
			if between != nil {
				between(wd, i)
			}
			wd.clock.Advance(time.Hour)
		}
		if weeektest.ContainsToken(wd.logs.text(), wd.tok) {
			t.Fatal("the token is in the log")
		}
	}
	// The card of the task of the first pass, moved to in_progress in iterion.
	moveToDoing := func(wd *world) {
		t.Helper()
		if _, err := wd.board.SetState(reconcile.CardID(teamOne, 5001), "in_progress"); err != nil {
			t.Fatalf("move the card to in_progress: %v", err)
		}
	}
	// created, then moved: the import creates the card, and the move of the
	// card is projected with its one write and one confirming read.
	multi(2, map[int]string{1: "created", 2: "moved"}, func(wd *world, done int) {
		if done == 1 {
			moveToDoing(wd)
		}
	})
	// unconfirmed: WEEEK answers the write with success and changes nothing;
	// the third pass in a row with the same write suspends the binding.
	multi(4, map[int]string{2: "unconfirmed", 4: "suspended_unconfirmed"}, func(wd *world, done int) {
		if done == 1 {
			moveToDoing(wd)
			wd.weeek.AddRule(weeektest.Rule{Path: "/tm/tasks/{id}/board-column", Action: weeektest.NoChange()})
		}
	})

	got := strings.Join(lines, "\n") + "\n"
	if *updateGolden {
		if err := os.WriteFile(goldenPath, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}
	raw, err := os.ReadFile(filepath.FromSlash(goldenPath))
	if err != nil {
		t.Fatalf("read the golden (-update-weeek-worker-golden writes it): %v", err)
	}
	want := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if got != want {
		t.Fatalf("the lines of the pass differ from %s (-update-weeek-worker-golden rewrites it after a deliberate change):\n--- got:\n%s--- want:\n%s", goldenPath, got, want)
	}
}

func TestPassLines_GoldenCarriesNoTokenValueAndTheScannerSeesOne(t *testing.T) {
	raw, err := os.ReadFile(filepath.FromSlash(goldenPath))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if weeektest.ContainsToken(string(raw), weeektest.RandomToken(t)) {
			t.Fatal("the golden file carries a token value")
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.Contains(line, "Bearer") || strings.Contains(line, "Authorization") {
			t.Fatalf("the golden line carries a header: %s", line)
		}
	}
	// Negative control: the scanner finds a token that is there.
	tok := weeektest.RandomToken(t)
	if !weeektest.ContainsToken("a line with "+tok+" in it", tok) {
		t.Fatal("the scanner does not see a token in a text that carries it")
	}
}
