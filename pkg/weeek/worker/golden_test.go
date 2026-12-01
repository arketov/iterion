package worker

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/weeek/reconcile"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

var updateGolden = flag.Bool("update-weeek-worker-golden", false, "rewrite testdata/pass_lines.golden after a deliberate change of the line of the pass")

const goldenPath = "testdata/pass_lines.golden"

// Г1: the line of the log of a pass, byte for byte, for every outcome the
// architecture spec gives ("Строка прохода"): ok, cut, error with its class,
// suspended, and the repeat of a class without a request to WEEEK. The passes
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
	onePass("cut", func(wd *world) {
		// The deadline comes after the cards were read (P4 is done) while a
		// step waits: the pass is truncated, its result is ok.
		wd.budget = 500 * time.Millisecond
		wd.steps = reconcile.Steps{P5: func(c context.Context, _ *reconcile.Pass) error {
			<-c.Done()
			return c.Err()
		}}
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
