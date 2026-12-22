package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/weeek"
	weekbinding "github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// О2, НФТ-1.1, ФТ-14.3: the acceptance algorithm of the token (spec
// token-secrets.md, "Проверка приёмки НФТ-1"), run over a real local server:
// the real REST handlers, the real worker passes on controlled time, the file
// stores of a local studio and a fake WEEEK. The test value of the token is
// found NOWHERE the algorithm looks:
//
//	step 3  every answer of the binding's routes, errors included (body and headers)
//	step 4  the log at its most detailed level
//	step 5  what the tracker of errors would receive: every record that reaches
//	        the log hook (the one seam pkg/errtrack hangs on; the tracker itself
//	        is a once-per-process global, so a test of a shared package leaves it off)
//	step 6  every byte under the directories of a local studio
//	step 8  the output of a panic in the handler of the token and in a pass
//	step 10 the text of the error of every class the scenario meets
//
// The steps that need other surfaces are held where those surfaces are:
// the CLI output and the process list (step 3, cmd/iterion and pkg/cli),
// Mongo (step 7, pkg/weeek/token on mongo-conformance), the browser (step 9,
// the studio tests C3), the runs and the secret routes (step 11,
// pkg/weeek/token), the lock of the address (step 12, pkg/weeek/client and
// pkg/weeek/token), the blob (step 13, pkg/weeek/token). Step 14, the negative
// control, is here: the scanner must find the value in a planted file, a
// planted answer and each of its forms, or a clean result proves nothing.
// Mutation that reddens the test: the value in an error text, in a log line or
// in a file.

// o2Sealer is the sealing mechanism of the scenario: its key can be swapped
// (the "key was changed" case) and it can fail loudly while the plain value is
// in memory (the panic case).
type o2Sealer struct {
	mu    sync.Mutex
	inner secrets.Sealer
	boom  bool
}

func (s *o2Sealer) Seal(plaintext, aad []byte) ([]byte, error) {
	s.mu.Lock()
	inner, boom := s.inner, s.boom
	s.mu.Unlock()
	if boom {
		panic("the sealing mechanism exploded")
	}
	return inner.Seal(plaintext, aad)
}

func (s *o2Sealer) Open(sealed, aad []byte) ([]byte, error) {
	s.mu.Lock()
	inner := s.inner
	s.mu.Unlock()
	return inner.Open(sealed, aad)
}

func (s *o2Sealer) swap(inner secrets.Sealer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inner = inner
}

func (s *o2Sealer) setBoom(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.boom = on
}

type o2Clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *o2Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *o2Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// o2Output is one thing the algorithm searches: a name for the report and its
// text.
type o2Output struct{ name, text string }

type o2Hook struct {
	mu  sync.Mutex
	got []o2Output
}

func (h *o2Hook) hook(level iterlog.Level, msg string, fields map[string]any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.got = append(h.got, o2Output{name: "the intake of the error tracker", text: fmt.Sprintf("%v %s %v", level, msg, fields)})
}

func (h *o2Hook) outputs() []o2Output {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]o2Output(nil), h.got...)
}

// o2Scanner searches one or more values in every form of the algorithm (the
// raw value, base64 standard and URL with and without padding, hex in both
// cases, URL-escaped, JSON-escaped), the last four characters as the value of
// a field, and the 16-character hex fingerprint of the SHA-256 of the value.
type o2Scanner struct{ values []string }

func (sc o2Scanner) find(text string) []string {
	var hits []string
	for _, v := range sc.values {
		if weeektest.ContainsToken(text, v) {
			hits = append(hits, "a form of the value ending "+v[len(v)-4:])
		}
		tail := v[len(v)-4:]
		if strings.Contains(text, `":"`+tail+`"`) {
			hits = append(hits, "the last four characters as the value of a field")
		}
		sum := sha256.Sum256([]byte(v))
		if strings.Contains(text, hex.EncodeToString(sum[:])[:16]) {
			hits = append(hits, "the 16-character fingerprint")
		}
	}
	return hits
}

func (sc o2Scanner) scan(outs []o2Output) []string {
	var found []string
	for _, o := range outs {
		for _, h := range sc.find(o.text) {
			found = append(found, o.name+": "+h)
		}
	}
	return found
}

// scanDir reads every file under the directories (the temporary and lock files
// included) and the names of the files.
func (sc o2Scanner) scanDir(t *testing.T, dirs ...string) []string {
	t.Helper()
	var found []string
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			for _, h := range sc.find(path) {
				found = append(found, "the name of "+path+": "+h)
			}
			if d.IsDir() {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, h := range sc.find(string(raw)) {
				found = append(found, path+": "+h)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("scan %s: %v", dir, err)
		}
	}
	return found
}

func TestGuardO2_TheTokenIsFoundNowhereAfterTheWholeScenario(t *testing.T) {
	ctx := context.Background()
	clock := &o2Clock{t: time.Now().UTC().Truncate(time.Second)}

	// The values: T is the token, T2 its replacement, T3 a value the fake
	// WEEEK refuses. All random, none in the code or the configuration.
	tokenT, tokenT2, tokenT3 := weeektest.RandomToken(t), weeektest.RandomToken(t), weeektest.RandomToken(t)
	scan := o2Scanner{values: []string{tokenT, tokenT2, tokenT3}}

	world := weeektest.NewWorld()
	world.SetClock(clock.Now)
	world.AcceptToken(tokenT, "operator")
	world.AddProject(weeektest.ProjectSpec{ID: 10, Name: "Project"})
	world.AddBoard(weeektest.BoardSpec{ID: 20, ProjectID: 10, Name: "Board"})
	world.AddColumn(weeektest.ColumnSpec{ID: 100, BoardID: 20, Name: "Todo"})
	world.AddColumn(weeektest.ColumnSpec{ID: 101, BoardID: 20, Name: "Finished"})
	const owner = "3f0a9c1e-5b7d-4c2a-8e61-9d4b7a2c0f13"
	world.AddMember(weeektest.MemberSpec{ID: owner, FirstName: "Test", LastName: "Owner"})
	world.SetTokenOwner(tokenT, owner)
	world.AddTask(weeektest.TaskSpec{ID: 5001, Title: "First", Places: []weeektest.Place{{Board: 20, Column: 100}}})
	world.AddTask(weeektest.TaskSpec{ID: 5002, Title: "Second", Places: []weeektest.Place{{Board: 20, Column: 100}}})
	fake := weeektest.NewServer(t, world)
	fake.Setenv(t)

	// The directories of a local studio: everything the server may write.
	root := t.TempDir()
	for _, d := range []string{"board", "global", "project", "store", "work"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	board, err := native.NewStore(filepath.Join(root, "board"))
	if err != nil {
		t.Fatalf("native store: %v", err)
	}
	t.Cleanup(func() { _ = board.Close() })
	layered, err := secrets.NewLocalLayeredStore(filepath.Join(root, "global"), filepath.Join(root, "project"))
	if err != nil {
		t.Fatalf("local secrets: %v", err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	first, err := secrets.NewAESGCMSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	sealer := &o2Sealer{inner: first}
	bindings := weekbinding.NewMemoryStore(weekbinding.WithClock(clock.Now))

	logSink := &weeekSyncLog{}
	logger := iterlog.NewWithFormat(iterlog.LevelTrace, logSink, iterlog.FormatJSON)
	tracker := &o2Hook{}
	logger.SetHook(tracker.hook)

	srv := New(Config{
		DisableAuth: true, WorkDir: filepath.Join(root, "work"), StoreDir: filepath.Join(root, "store"),
		NativeTrackerStore: board, GenericSecrets: layered, WeeekBindings: bindings, Sealer: sealer,
	}, logger)
	shutdownOnCleanup(t, srv)

	boards, secretStore := srv.weeekSeams()
	if boards == nil || secretStore == nil {
		t.Fatal("the server has no seams for the sync")
	}
	newService := func(boards func(string) native.BoardStore) *weeek.Service {
		svc, err := weeek.New(weeek.Deps{
			Bindings: bindings, Boards: boards, Secrets: secretStore, Sealer: sealer,
			Log: logger, Now: clock.Now, ReplicaID: "replica-o2",
		})
		if err != nil {
			t.Fatalf("weeek.New: %v", err)
		}
		return svc
	}
	svc := newService(boards)

	var answers []o2Output // step 3 (REST) and step 10 (the texts of the errors)
	record := func(label string, rec *httptest.ResponseRecorder) {
		answers = append(answers, o2Output{
			name: "the answer of " + label,
			text: fmt.Sprintf("%d\n%v\n%s", rec.Code, rec.Result().Header, rec.Body.String()),
		})
	}
	const base = "/api/teams/local/weeek-binding"
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		rec := weeekDo(srv, method, base+path, body)
		record(method+" "+path, rec)
		return rec
	}
	put := func(value string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]string{"token": value})
		return call("PUT", "/token", string(b))
	}
	state := func() map[string]any {
		t.Helper()
		rec := call("GET", "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("R1: %d %s", rec.Code, rec.Body.String())
		}
		var doc map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("R1 is not JSON: %v", err)
		}
		return doc
	}
	bindingOf := func() map[string]any {
		t.Helper()
		b, _ := state()["binding"].(map[string]any)
		if b == nil {
			t.Fatal("R1 carries no binding")
		}
		return b
	}
	lastErrorClass := func() string {
		le, _ := bindingOf()["last_error"].(map[string]any)
		cls, _ := le["class"].(string)
		return cls
	}
	// pass lets the controlled time run past any pause and runs one tick.
	pass := func() int {
		clock.Advance(2 * time.Hour)
		return svc.Tick(ctx)
	}

	// 1. Enter the token and read the lists; create and enable the binding.
	if rec := put(tokenT); rec.Code != http.StatusOK {
		t.Fatalf("R2: %d %s", rec.Code, rec.Body.String())
	}
	// The record of the token is in the file of the project, under its own name,
	// and the plain value is not (step 6; the sealed field is checked by the
	// suite of pkg/weeek/token).
	secretsFile, err := os.ReadFile(filepath.Join(root, "project", secrets.LocalSecretsFileName))
	if err != nil || !strings.Contains(string(secretsFile), token.RecordID(token.LocalKey)) {
		t.Fatalf("the file of the secrets of the project does not hold the record of the token: %v", err)
	}
	for _, p := range []string{"/projects", "/columns?project_id=10", "/members", "/tags"} {
		if rec := call("GET", p, ""); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", p, rec.Code, rec.Body.String())
		}
	}
	// The assignee filter is off: the tasks of this scenario have no assignees.
	// Both comment directions are on, with a prefix template: the texts that
	// cross are among the outputs searched below.
	if rec := call("POST", "", `{"project_id":10,"comments_from_weeek":true,"comments_to_weeek":true,"comment_prefix":"[{{author}}] ","assignee_filter":false,"import_rules":[{"column_name":"Todo","state":"inbox"}],"status_map":[{"state":"backlog","column_name":"Todo"},{"state":"done","column_name":"Finished"}]}`); rec.Code != http.StatusCreated {
		t.Fatalf("R6: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call("POST", "/enable", ""); rec.Code != http.StatusOK {
		t.Fatalf("R8: %d %s", rec.Code, rec.Body.String())
	}

	// 2. Three passes with changes on both sides.
	if n := pass(); n != 1 {
		t.Fatalf("the first tick ran %d passes, want 1", n)
	}
	cards, err := board.List(native.ListFilter{})
	if err != nil || len(cards) != 2 {
		t.Fatalf("the import left %d cards (%v), want 2", len(cards), err)
	}
	state()
	world.OperatorMove(5001, 101)
	world.OperatorCreate(weeektest.TaskSpec{ID: 5003, Title: "Third", Places: []weeektest.Place{{Board: 20, Column: 100}}})
	if _, err := board.SetState(cards[0].ID, native.StateInProgress); err != nil {
		t.Fatalf("move a card: %v", err)
	}
	// A comment on each side, written after the directions were switched on.
	world.OperatorAddComment(5001, owner, "a note written in WEEEK", clock.Now().Add(time.Minute))
	if _, _, err := board.AddComment(cards[1].ID, "Operator", "a note written on the card"); err != nil {
		t.Fatalf("comment a card: %v", err)
	}
	pass()
	pass()
	state()

	// 3. A 401 of the fake WEEEK: the suspension "token".
	world.RevokeToken(tokenT)
	pass()
	if got, _ := bindingOf()["suspended"].(map[string]any); got["reason"] != "token" {
		t.Fatalf("a 401 did not suspend the binding by the token: %v", bindingOf())
	}

	// 4. The replacement T2 resumes it; then 403, 429, 5xx and a cut connection
	// on the pass, each of them one pass long.
	world.AcceptToken(tokenT2, "operator")
	if rec := put(tokenT2); rec.Code != http.StatusOK {
		t.Fatalf("R2 with the replacement: %d %s", rec.Code, rec.Body.String())
	}
	if _, suspended := bindingOf()["suspended"]; suspended {
		t.Fatalf("the replacement did not resume the binding: %v", bindingOf())
	}
	for _, failure := range []struct {
		action weeektest.Action
		class  string
		// suspends: a 403 of the project list suspends the binding by the token
		// (ОВ-1.1), and saving the token again resumes it.
		suspends bool
	}{
		{weeektest.Respond(403, `{"success":false,"message":"forbidden"}`), "forbidden", true},
		{weeektest.Respond(429, `{"success":false}`, "Retry-After", "120"), "rate_limited", false},
		{weeektest.Respond(500, ``), "weeek_unavailable", false},
		{weeektest.Abort(-1), "weeek_unavailable", false},
	} {
		world.AddRule(weeektest.Rule{Path: "/tm/projects", Times: 1, Action: failure.action})
		if n := pass(); n != 1 {
			t.Fatalf("the tick before the %s failure ran %d passes, want 1", failure.class, n)
		}
		if got := lastErrorClass(); got != failure.class {
			t.Fatalf("a failing pass left the last error %q, want %q", got, failure.class)
		}
		suspended, _ := bindingOf()["suspended"].(map[string]any)
		if !failure.suspends {
			if suspended != nil {
				t.Fatalf("a %s failure suspended the binding: %v", failure.class, suspended)
			}
			continue
		}
		if suspended["reason"] != "token" {
			t.Fatalf("a %s failure did not suspend the binding by the token: %v", failure.class, bindingOf())
		}
		if rec := put(tokenT2); rec.Code != http.StatusOK {
			t.Fatalf("R2 after the %s failure: %d %s", failure.class, rec.Code, rec.Body.String())
		}
	}
	if n := pass(); n != 1 {
		t.Fatalf("the tick after the failures ran %d passes, want 1", n)
	}

	// 5. A value of the wrong shape and a value the fake refuses: refused, and
	// nowhere kept.
	for _, bad := range []string{"has spaces in it", tokenT3} {
		rec := put(bad)
		if rec.Code < 400 || rec.Code >= 500 {
			t.Fatalf("R2 with a bad value answered %d: %s", rec.Code, rec.Body.String())
		}
	}
	state()

	// 6. The record is gone, then the sealing key is swapped: the two errors
	// "not set" and "cannot be opened".
	if err := secretStore.Delete(ctx, token.RecordID(token.LocalKey)); err != nil {
		t.Fatalf("delete the token record: %v", err)
	}
	pass()
	if got := lastErrorClass(); got != token.CodeNotSet {
		t.Fatalf("with no record the last error is %q, want %q", got, token.CodeNotSet)
	}
	if rec := put(tokenT2); rec.Code != http.StatusOK {
		t.Fatalf("R2 after the record was deleted: %d %s", rec.Code, rec.Body.String())
	}
	other := make([]byte, 32)
	_, _ = rand.Read(other)
	swapped, err := secrets.NewAESGCMSealer(other)
	if err != nil {
		t.Fatal(err)
	}
	sealer.swap(swapped)
	pass()
	if got := lastErrorClass(); got != token.CodeUnreadable {
		t.Fatalf("with another sealing key the last error is %q, want %q", got, token.CodeUnreadable)
	}
	sealer.swap(first)
	if rec := put(tokenT2); rec.Code != http.StatusOK {
		t.Fatalf("R2 after the key came back: %d %s", rec.Code, rec.Body.String())
	}
	pass()
	state()

	// 7. The panic output, from the handler of the token and from a pass.
	var crashes []o2Output
	sealer.setBoom(true)
	func() {
		defer func() {
			if r := recover(); r != nil {
				crashes = append(crashes, o2Output{name: "the panic of the handler of the token", text: fmt.Sprint(r) + "\n" + string(debug.Stack())})
			}
		}()
		b, _ := json.Marshal(map[string]string{"token": tokenT2})
		rec := weeekDo(srv, "PUT", base+"/token", string(b))
		// The server recovered the panic itself: what it answered is the output.
		record("PUT /token that panics", rec)
		crashes = append(crashes, o2Output{name: "the answer to the panic of the handler", text: fmt.Sprint(rec.Code) + rec.Body.String()})
	}()
	sealer.setBoom(false)
	clock.Advance(2 * time.Hour)
	newService(func(string) native.BoardStore { return o2PanicBoard{} }).Tick(ctx)

	// 8. Off and gone.
	if rec := call("POST", "/disable", ""); rec.Code != http.StatusOK {
		t.Fatalf("R9: %d %s", rec.Code, rec.Body.String())
	}
	state()
	if rec := call("DELETE", "", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("R10: %d %s", rec.Code, rec.Body.String())
	}
	state()

	// The negative control (step 14), before the verdict: the scanner finds the
	// value planted in a canary file, in a canary answer, and in each form.
	canaryDir := t.TempDir()
	canaryFile := filepath.Join(canaryDir, "canary.txt")
	if err := os.WriteFile(canaryFile, []byte("prefix "+tokenT+" suffix"), 0o600); err != nil {
		t.Fatal(err)
	}
	if hits := scan.scanDir(t, canaryDir); len(hits) == 0 {
		t.Fatal("the negative control failed: the scanner did not find the value in a planted file")
	}
	if hits := scan.scan([]o2Output{{name: "canary answer", text: `{"token":"` + tokenT + `"}`}}); len(hits) == 0 {
		t.Fatal("the negative control failed: the scanner did not find the value in a planted answer")
	}
	sum := sha256.Sum256([]byte(tokenT))
	forms := map[string]string{
		"raw":                tokenT,
		"base64":             base64.StdEncoding.EncodeToString([]byte(tokenT)),
		"base64 without pad": base64.RawStdEncoding.EncodeToString([]byte(tokenT)),
		"base64 URL":         base64.URLEncoding.EncodeToString([]byte(tokenT)),
		"hex":                hex.EncodeToString([]byte(tokenT)),
		"HEX":                strings.ToUpper(hex.EncodeToString([]byte(tokenT))),
		"URL-escaped":        url.QueryEscape(tokenT),
		"JSON-escaped":       fmt.Sprintf("%q", tokenT),
		"the last four":      `{"last4":"` + tokenT[len(tokenT)-4:] + `"}`,
		"the fingerprint":    `{"fingerprint":"` + hex.EncodeToString(sum[:])[:16] + `"}`,
	}
	for name, form := range forms {
		if hits := scan.scan([]o2Output{{name: name, text: "x " + form + " y"}}); len(hits) == 0 {
			t.Errorf("the negative control failed: the scanner is blind to the %s form", name)
		}
	}

	// The texts of the comments on both sides, the carried copies with their
	// prefix included.
	var inWEEEK, onCards []o2Output
	for _, task := range []int64{5001, 5002, 5003} {
		for _, c := range world.Comments(task) {
			inWEEEK = append(inWEEEK, o2Output{name: fmt.Sprintf("a comment of task %d in WEEEK", task), text: c.Text})
		}
	}
	all, err := board.List(native.ListFilter{})
	if err != nil {
		t.Fatalf("list the cards: %v", err)
	}
	for _, card := range all {
		for _, c := range card.Comments {
			onCards = append(onCards, o2Output{name: "a comment of the card " + card.ID, text: c.Author + " " + c.Body})
		}
	}
	// Each side holds its own note and the copy of the other one, or the search
	// of the comments proves nothing.
	if len(inWEEEK) < 2 || len(onCards) < 2 {
		t.Fatalf("the comments did not cross: %d in WEEEK, %d on the cards", len(inWEEEK), len(onCards))
	}

	// The verdict: steps 3, 4, 5, 6, 8 and 10 find nothing.
	files := scan.scanDir(t, root)
	logs := []o2Output{{name: "the log of the server and of the passes", text: logSink.text()}}
	for _, group := range []struct {
		step string
		outs []o2Output
	}{
		{"steps 3 and 10 (the answers)", answers},
		{"step 4 (the log)", logs},
		{"step 5 (the intake of the tracker)", tracker.outputs()},
		{"step 8 (the panic output)", crashes},
		{"the comments in WEEEK", inWEEEK},
		{"the comments on the cards", onCards},
	} {
		if len(group.outs) == 0 {
			t.Fatalf("%s: nothing was collected, the search proves nothing", group.step)
		}
		if hits := scan.scan(group.outs); len(hits) != 0 {
			t.Errorf("%s: the token is there: %v", group.step, hits)
		}
	}
	if len(files) != 0 {
		t.Errorf("step 6 (the files of the studio): the token is there: %v", files)
	}
}

// o2PanicBoard is a native store that panics when the pass reads the
// declaration of the board.
type o2PanicBoard struct{ native.BoardStore }

func (o2PanicBoard) Board() (*native.Board, error) { panic("the native board exploded") }
