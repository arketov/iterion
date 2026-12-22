package api

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
)

var updateGolden = flag.Bool("update-weeek-api-golden", false, "rewrite testdata/*.golden after a deliberate change of a body of the REST of the binding")

// compareGolden holds got against the file byte for byte (line endings
// normalised: a checkout on Windows may convert them). The file changes only
// with the flag, and a changed file is a changed contract: contracts.md and
// the reference change in the same commit.
func compareGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v — the golden file is missing; write it with -update-weeek-api-golden after checking the output against the contract", err)
	}
	want := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if got != want {
		t.Fatalf("%s differs from the output.\n--- want\n%s\n--- got\n%s", name, want, got)
	}
}

// compact renders a JSON body on one line, the way the encoder wrote it, with
// the ids of correlation of a 5xx removed (they are random).
func compact(t *testing.T, body string) string {
	t.Helper()
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(body), &m) == nil {
		_, hasRequest := m["request_id"]
		_, hasTrace := m["trace_id"]
		if hasRequest || hasTrace {
			delete(m, "request_id")
			delete(m, "trace_id")
			out, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			return string(out)
		}
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(body)); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, body)
	}
	return buf.String()
}

// ---- Г2: the state document ----

// step moves the controlled clock one minute, so that every instant of a
// document is distinct and known.
func (r *rig) step() { r.clock.Advance(time.Minute) }

// createG2 creates the binding of the examples of the contract, with the caches
// of the names a save writes.
func (r *rig) createG2() {
	r.t.Helper()
	if _, err := r.bindings.Create(bg, r.key(), binding.Settings{
		ProjectID: 101, ProjectName: "Разработка",
		ImportRules:       []binding.ImportRule{{ColumnName: "Баги", State: "inbox"}, {ColumnName: "Все задачи", State: "backlog"}},
		AssigneeMembers:   []binding.Member{{ID: memberA, Name: "Иван Петров"}},
		MemberNames:       []binding.Member{{ID: memberA, Name: "Иван Петров"}, {ID: memberB, Name: "Мария Сидорова"}},
		StatusMap:         []binding.StatusRow{{State: "ready", ColumnName: "Ready"}, {State: "done", ColumnName: "Done"}},
		TagMap:            []binding.TagRow{{TagID: tagBug, TagTitle: "bug", Label: "bug"}},
		CommentsFromWeeek: true, CommentsToWeeek: true, CommentPrefix: "[iterion · {{bot}}] ",
		IntervalSeconds: 120,
	}); err != nil {
		r.t.Fatalf("create: %v", err)
	}
}

func (r *rig) enableG2() {
	r.t.Helper()
	if _, err := r.bindings.Enable(bg, r.key()); err != nil {
		r.t.Fatalf("enable: %v", err)
	}
}

// Г2: the JSON of the answer of R1 for each example of the contract, for each of
// the six readouts and for each reason of the suspension, with the failures of a
// partial pass, the degradation, the skipped moves and the comment cursor. The
// bindings are built through the store operations a pass and an operator use, on
// a clock that moves a minute per step; the expected text was written from the
// contract ("Документ состояния") before the run. The token is in none of them,
// and neither is the cache of the names of the participants.
func TestStateDocuments_MatchGoldenG2(t *testing.T) {
	type tc struct {
		name  string
		token bool
		build func(r *rig)
	}
	enabled := func(r *rig) {
		r.createG2()
		r.step()
		r.enableG2()
		r.step()
	}
	okCounters := binding.Counters{Created: 2, Moved: 1}
	rows := func(at time.Time) []binding.DegradedRow {
		return []binding.DegradedRow{
			{List: binding.ListImportRules, State: "inbox", ColumnName: "Баги", Reason: binding.DegradedColumnMissing, Since: at},
			{List: binding.ListStatusMap, State: "done", ColumnName: "Done", Reason: binding.DegradedStateMissing, Affected: 2, Since: at},
		}
	}
	skips := []binding.DegradedSkip{{TaskID: 4802, BoardTitle: "Спринт 12", ColumnName: "Ready", Reason: binding.SkipColumnAmbiguous}}
	cases := []tc{
		{name: "no binding, no token"},
		{name: "no binding, token set", token: true},
		{name: "readout disabled", token: true, build: func(r *rig) { r.createG2() }},
		{name: "readout waiting", token: true, build: func(r *rig) { r.createG2(); r.step(); r.enableG2() }},
		{name: "readout ok: the example after a pass", token: true, build: func(r *rig) {
			enabled(r)
			r.pass(binding.OutcomeOK, func(res *binding.Result) { res.LastPass.Counters = okCounters })
		}},
		{name: "readout partial: the failures, the comment cursor, the degradation and a skipped move", token: true, build: func(r *rig) {
			enabled(r)
			r.pass(binding.OutcomePartial, func(res *binding.Result) {
				res.LastPass.Counters.Errors = 2
				res.LastPass.Failures = []binding.Failure{
					{Kind: binding.FailureBoard, Operation: "read", Class: "unavailable", Message: "WEEEK is unavailable (GET /tm/board-columns, HTTP 503)", BoardTitle: "Спринт 13"},
					{Kind: binding.FailureTask, Operation: "move", Class: "forbidden", Message: "WEEEK refused the write (HTTP 403)", TaskID: 4802},
				}
				res.LastPass.CommentCursor = 4810
				res.Degraded = binding.Replace(binding.Degraded{Rows: rows(r.clock.Now()), Skips: skips})
			})
		}},
		{name: "readout pass_error: a pause, a streak and an unconfirmed write", token: true, build: func(r *rig) {
			enabled(r)
			r.pass(binding.OutcomeError, func(res *binding.Result) {
				res.LastPass.Counters.Errors = 1
				res.Error = &binding.LastError{Class: "weeek_unavailable", Message: "WEEEK: WEEEK is unavailable (GET /tm/tasks, HTTP 503)", At: r.clock.Now().Add(1500 * time.Millisecond)}
				res.RetryNotBefore = r.clock.Now().Add(2 * time.Minute)
				res.Unconfirmed = binding.Replace(binding.Unconfirmed{Key: "opaque-key", Streak: 2})
			})
		}},
		{name: "readout suspended, reason token: with a refused move", token: true, build: func(r *rig) {
			enabled(r)
			r.pass(binding.OutcomeError, func(res *binding.Result) {
				res.LastPass.Counters.Errors = 1
				res.Error = &binding.LastError{Class: "token_rejected", Message: "WEEEK did not accept the token (HTTP 401)", At: r.clock.Now().Add(1500 * time.Millisecond)}
			})
			r.step()
			r.suspend(binding.SuspendedToken)
			if _, err := r.board.Create(native.Issue{Title: "refused", State: "ready", BoardLink: &native.BoardLink{
				Kind: "weeek", BoardID: 202, TaskID: 7, State: "ready",
				Conflict: &native.BoardLinkConflict{From: "done", To: "ready", ColumnID: 301, Reason: "terminal", At: t0},
			}}); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "readout suspended, reason project_unavailable", token: true, build: func(r *rig) {
			enabled(r)
			r.suspend(binding.SuspendedProjectUnavailable)
		}},
		{name: "readout suspended, reason write_unconfirmed", token: true, build: func(r *rig) {
			enabled(r)
			r.suspend(binding.SuspendedWriteUnconfirmed)
		}},
		{name: "readout ok with the skipped blocker links; a row the lists no longer say is not shown", token: true, build: func(r *rig) {
			enabled(r)
			r.pass(binding.OutcomeOK, func(res *binding.Result) {
				res.LastPass.BlockerSkips = &binding.BlockerSkips{Total: 2, Items: []binding.BlockerSkip{{TaskID: 11, ParentTaskID: 10, Reason: "cycle"}}}
				res.Degraded = binding.Replace(binding.Degraded{Rows: []binding.DegradedRow{
					{List: binding.ListStatusMap, State: "review", ColumnName: "Gone", Reason: binding.DegradedColumnMissing, Since: r.clock.Now()},
					{List: binding.ListStatusMap, State: "ready", ColumnName: "Ready", Reason: binding.DegradedColumnMissing, Affected: 1, Since: r.clock.Now()},
				}})
			})
		}},
	}
	var out strings.Builder
	for _, c := range cases {
		r := newRig(t, true)
		if c.token {
			r.saveToken()
		}
		if c.build != nil {
			c.build(r)
		}
		rp := r.do("GET", r.base(), "")
		if rp.Status != 200 {
			t.Fatalf("%s: %d %s", c.name, rp.Status, rp.Body)
		}
		r.noTokenIn(rp)
		out.WriteString("## " + c.name + "\n" + compact(t, rp.Body) + "\n\n")
	}
	compareGolden(t, "state_documents.golden", out.String())
}
