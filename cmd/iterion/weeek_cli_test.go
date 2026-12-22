package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/arketov/iterion/internal/httpx"
	"github.com/arketov/iterion/pkg/cli"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/errtrack"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/weeek/api"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/ops"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer A and golden Г4 of the CLI of the WEEEK binding (testing.md, "Golden-файлы"):
// the commands of both branches run as the real program does, in a child
// process, against the real operations over the fake WEEEK server — the remote
// branch against a server that mounts the real handlers, the local branch over
// a store directory. What is held: the --json of each command, the exit status,
// what goes to the standard output and to the standard error, the text of the
// errors, and the human output of `show`.

var updateWeeekCLIGolden = flag.Bool("update-weeek-cli-golden", false, "rewrite testdata/weeek_cli_*.golden after a deliberate change of the output of the CLI of the binding")

// compareWeeekCLIGolden holds got against the file byte for byte (line endings
// normalised). The file changes only with the flag; a changed file is a changed
// contract, and contracts.md changes in the same commit.
func compareWeeekCLIGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateWeeekCLIGolden {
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
		t.Fatalf("%v — the golden file is missing; write it with -update-weeek-cli-golden after checking the output against contracts.md", err)
	}
	want := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if got != want {
		t.Fatalf("%s differs from the output.\n--- want\n%s\n--- got\n%s", name, want, got)
	}
}

// ---- the child process ----

const (
	weeekChildEnv = "ITERION_WEEEK_CLI_TEST_CHILD"
	weeekArgsEnv  = "ITERION_WEEEK_CLI_TEST_ARGS"
)

// TestWeeekCLIChildProcess is the program itself: the tests below start the
// test binary again with this test selected, and it runs main() with the
// arguments of the call, so the exit status and the two streams are the real
// ones. It does nothing in an ordinary run.
func TestWeeekCLIChildProcess(t *testing.T) {
	if os.Getenv(weeekChildEnv) != "1" {
		t.Skip("the program of the WEEEK CLI tests: started by them")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv(weeekArgsEnv)), &args); err != nil {
		t.Fatalf("arguments: %v", err)
	}
	os.Args = append([]string{"iterion"}, args...)
	main()
	// A normal end of main is the status 0; the framework must not print its
	// own PASS line on the standard output of the program.
	os.Exit(0)
}

// run is one call of the program.
type run struct {
	out, err string
	code     int
}

// ---- the rig ----

// The fixture of the fake WEEEK: one project with two boards (one private) and
// three columns on the first.
const (
	rigProject = int64(101)
	rigBoard   = int64(202)
	rigBoard2  = int64(203)
)

type weeekRig struct {
	t         *testing.T
	world     *weeektest.World
	token     string
	storeDir  string
	cwd       string
	bindings  *binding.LocalStore
	remoteURL string
}

var stampPattern = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z`)

// normalize makes an output comparable: line endings and the instants (which
// the stores stamp with the clock of the machine).
func normalize(s string) string {
	return stampPattern.ReplaceAllString(strings.ReplaceAll(s, "\r\n", "\n"), "<time>")
}

func newWeeekRig(t *testing.T) *weeekRig {
	t.Helper()
	w := weeektest.NewWorld()
	tok := weeektest.RandomToken(t)
	w.AcceptToken(tok, "operator token")
	w.AddProject(weeektest.ProjectSpec{ID: rigProject, Name: "Разработка"})
	w.AddBoard(weeektest.BoardSpec{ID: rigBoard, ProjectID: rigProject, Name: "Спринт"})
	w.AddColumn(weeektest.ColumnSpec{ID: 301, BoardID: rigBoard, Name: "Backlog"})
	w.AddColumn(weeektest.ColumnSpec{ID: 302, BoardID: rigBoard, Name: "Todo"})
	w.AddColumn(weeektest.ColumnSpec{ID: 304, BoardID: rigBoard, Name: "Done"})
	w.AddBoard(weeektest.BoardSpec{ID: rigBoard2, ProjectID: rigProject, Name: "Архив", IsPrivate: true})
	w.AddColumn(weeektest.ColumnSpec{ID: 401, BoardID: rigBoard2, Name: "Old"})
	fake := weeektest.NewServer(t, w)

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("ITERION_HOME", filepath.Join(home, ".iterion"))
	t.Setenv("ITERION_SECRETS_KEY", base64.StdEncoding.EncodeToString(key))
	t.Setenv(client.EnvAPIURL, fake.URL())
	for _, name := range []string{"ITERION_REMOTE_URL", "ITERION_REMOTE_TOKEN", "ITERION_REMOTE_TEAM", "ITERION_REMOTE_ORG", "ITERION_TOKEN"} {
		t.Setenv(name, "")
	}

	r := &weeekRig{t: t, world: w, token: tok, storeDir: t.TempDir(), cwd: t.TempDir()}

	// The server of the remote branch: the real handlers over the real
	// operations, the memory store of the bindings, a native board of a
	// temporary directory and sealed secrets in memory; the local mode, so the
	// key of the binding is `local`.
	board, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = board.Close() })
	sealer, err := secrets.NewAESGCMSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	r.bindings = binding.NewMemoryStore()
	o, err := ops.New(ops.Deps{
		Bindings: r.bindings,
		Boards:   func(string) native.BoardStore { return board },
		Secrets:  secrets.NewMemoryGenericSecretStore(), Sealer: sealer,
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	api.New(api.Deps{
		Ops: o, Local: true,
		Actor: func(*http.Request) string { return "operator-1" },
		WriteJSON: func(w http.ResponseWriter, _ *http.Request, status int, v any) {
			if status == http.StatusNoContent {
				w.WriteHeader(status)
				return
			}
			httpx.WriteJSON(w, status, v)
		},
		WriteError: func(w http.ResponseWriter, req *http.Request, status int, body map[string]any) {
			httpx.WriteErrorJSON(errtrack.HTTPErrorWriter(w, req, log.Nop()), status, body)
		},
	}).Mount(muxRegistrar{mux})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	r.remoteURL = srv.URL
	t.Setenv("ITERION_REMOTE_URL", srv.URL)
	t.Setenv("ITERION_REMOTE_TOKEN", "test-"+tok)
	t.Setenv("ITERION_REMOTE_TEAM", api.LocalKey)
	return r
}

type muxRegistrar struct{ mux *http.ServeMux }

func (m muxRegistrar) Handle(pattern string, h http.Handler, _ api.RouteDoc) {
	m.mux.Handle(pattern, h)
}

// exec runs the program with the arguments, the standard input as given (a
// pipe, never a terminal) and the extra environment.
func (r *weeekRig) exec(stdin string, env []string, args ...string) run {
	r.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		r.t.Fatal(err)
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		r.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWeeekCLIChildProcess$")
	cmd.Dir = r.cwd
	cmd.Env = append(append(os.Environ(), weeekChildEnv+"=1", weeekArgsEnv+"="+string(encoded)), env...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	code := 0
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			r.t.Fatalf("run %v: %v", args, err)
		}
		code = ee.ExitCode()
	}
	return run{out: normalize(out.String()), err: normalize(errb.String()), code: code}
}

// branch is one of the two branches of the commands.
type branch struct {
	name string
	// prefix is what stands before the command and the flags that go after it.
	prefix []string
	flags  []string
	// store is the binding store the parent can reach, to give the binding a
	// state only a pass gives it.
	store func(r *weeekRig) binding.Store
}

var branches = []branch{
	{name: "remote", prefix: []string{"remote", "weeek"}, store: func(r *weeekRig) binding.Store { return r.bindings }},
	{name: "local", prefix: []string{"weeek"}, store: func(r *weeekRig) binding.Store {
		return binding.NewFileStore(binding.FilePath(r.storeDir))
	}},
}

// call runs `iterion <branch> <args…>`; asJSON adds --json.
func (b branch) call(r *weeekRig, asJSON bool, stdin string, env []string, args ...string) run {
	all := append(append([]string{}, b.prefix...), args...)
	if b.name == "local" {
		all = append(all, "--store-dir", r.storeDir)
	}
	if asJSON {
		all = append(all, "--json")
	}
	return r.exec(stdin, env, all...)
}

// suspend gives the binding of the branch a suspension the way a pass does.
func suspend(t *testing.T, s binding.Store, reason binding.SuspendedReason) {
	t.Helper()
	ctx := context.Background()
	b, err := s.Get(ctx, api.LocalKey)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	claimed, ok, err := s.Claim(ctx, api.LocalKey, b.LastSyncedAt, time.Now(), "replica-a", binding.LeaseTTL)
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	pass := binding.PassRef{Owner: "replica-a", ProjectID: claimed.ProjectID, BoardID: claimed.BoardID}
	if applied, err := s.Suspend(ctx, api.LocalKey, pass, reason, time.Now()); err != nil || !applied {
		t.Fatalf("suspend: %v %v", applied, err)
	}
	if err := s.Release(ctx, api.LocalKey, "replica-a"); err != nil {
		t.Fatalf("release: %v", err)
	}
}

const tokenEnvName = "WEEEK_CLI_TEST_TOKEN"

// ---- --json of every command of both branches (Г4) ----

// step is one command of the scenario and what it must say.
type step struct {
	label string
	args  []string
	env   []string
	stdin string
	// warns: the command reads a token and so writes the warning to the
	// standard error.
	warns bool
}

// The same scenario on both branches must give the same documents: the
// operations are the same, and the remote branch prints the body of the server
// unchanged (contracts.md, "Вывод").
func TestWeeekCLI_JSONOfEveryCommandMatchesGoldenG4OnBothBranches(t *testing.T) {
	for _, b := range branches {
		t.Run(b.name, func(t *testing.T) {
			r := newWeeekRig(t)
			steps := []step{
				{label: "show, nothing yet", args: []string{"show"}},
				{label: "token set --from-env", args: []string{"token", "set", "--from-env", tokenEnvName}, env: []string{tokenEnvName + "=" + r.token}, warns: true},
				{label: "projects", args: []string{"projects"}},
				{label: "boards --project 101", args: []string{"boards", "--project", "101"}},
				{label: "columns --board 202", args: []string{"columns", "--board", "202"}},
				{label: "bind", args: []string{"bind", "--project", "101", "--board", "202", "--map", "backlog=301", "--map", "done=304", "--interval", "5m"}},
				{label: "update", args: []string{"update", "--entry-state", "backlog", "--interval", "2m"}},
				{label: "enable", args: []string{"enable"}},
				{label: "show", args: []string{"show"}},
				{label: "disable", args: []string{"disable"}},
				{label: "unbind --yes", args: []string{"unbind", "--yes"}},
				{label: "show, after the unbind", args: []string{"show"}},
			}
			var transcript strings.Builder
			for _, s := range steps {
				got := b.call(r, true, "", s.env, s.args...)
				if got.code != 0 {
					t.Fatalf("%s: exit %d\nstdout: %s\nstderr: %s", s.label, got.code, got.out, got.err)
				}
				wantErr := ""
				if s.warns {
					wantErr = token.WarningEN + "\n"
				}
				if got.err != wantErr {
					t.Fatalf("%s: the standard error is %q, want %q", s.label, got.err, wantErr)
				}
				var doc any
				if err := json.Unmarshal([]byte(got.out), &doc); err != nil {
					t.Fatalf("%s: the standard output is not one JSON document: %v\n%s", s.label, err, got.out)
				}
				if strings.Contains(got.out, r.token) || strings.Contains(got.err, r.token) {
					t.Fatalf("%s: the token is in an output", s.label)
				}
				transcript.WriteString("== " + s.label + "\n" + got.out)
			}
			compareWeeekCLIGolden(t, "weeek_cli_json.golden", transcript.String())
		})
	}
}

// ---- errors and the exit statuses 0, 1, 2, 3 (Г4) ----

type errCase struct {
	label string
	args  []string
	json  bool
	stdin string
	env   []string
	code  int
	// before runs before the call (a rule of the fake, a suspension).
	before func(r *weeekRig, b branch)
}

func TestWeeekCLI_ErrorsAndExitStatusesMatchGoldenG4(t *testing.T) {
	const rejectedToken = "wkt_not_accepted_by_the_fake"
	for _, b := range branches {
		t.Run(b.name, func(t *testing.T) {
			r := newWeeekRig(t)
			var down *weeektest.Rule
			cases := []errCase{
				{label: "show --check, nothing to look at", args: []string{"show", "--check"}, json: true, code: 0},
				{label: "boards without --project", args: []string{"boards"}, code: 1},
				{label: "projects without a token", args: []string{"projects"}, json: true, code: 1},
				{label: "a token WEEEK does not accept", args: []string{"token", "set"}, json: true, stdin: rejectedToken + "\n", code: 1},
				{label: "WEEEK is down", args: []string{"token", "set"}, stdin: r.token, code: 1,
					before: func(r *weeekRig, _ branch) {
						down = r.world.AddRule(weeektest.Rule{Path: "/ws", Action: weeektest.Respond(503, "")})
					}},
				{label: "an empty variable", args: []string{"token", "set", "--from-env", "WEEEK_CLI_TEST_EMPTY"}, env: []string{"WEEEK_CLI_TEST_EMPTY="}, code: 2},
				{label: "a token saved from the standard input", args: []string{"token", "set"}, stdin: r.token + "\n", code: 0,
					before: func(r *weeekRig, _ branch) { r.world.CancelRule(down) }},
				{label: "unbind without --yes", args: []string{"unbind"}, code: 2},
				{label: "an identifier that is not one", args: []string{"bind", "--project", "abc", "--board", "202"}, code: 2},
				{label: "an interval of 30 seconds, as json", args: []string{"bind", "--project", "101", "--board", "202", "--interval", "30s"}, json: true, code: 1},
				{label: "an interval of 30 seconds", args: []string{"bind", "--project", "101", "--board", "202", "--interval", "30s"}, code: 1},
				{label: "an interval of 60 is accepted", args: []string{"bind", "--project", "101", "--board", "202", "--map", "backlog=301", "--map", "done=304", "--interval", "60"}, code: 0},
				{label: "a second binding", args: []string{"bind", "--project", "101", "--board", "202"}, json: true, code: 1},
				{label: "a board changes with no map", args: []string{"update", "--board", "203"}, json: true, code: 2},
				{label: "--map with --no-map", args: []string{"update", "--map", "done=304", "--no-map"}, code: 2},
				{label: "a board changes with --no-map", args: []string{"update", "--board", "203", "--no-map"}, json: true, code: 0},
				{label: "enable", args: []string{"enable"}, code: 0},
				{label: "a binding that needs attention, as json", args: []string{"show", "--check"}, json: true, code: 3,
					before: func(r *weeekRig, b branch) { suspend(r.t, b.store(r), binding.SuspendedToken) }},
				{label: "disable", args: []string{"disable"}, code: 0},
				{label: "show --check on a binding that is off", args: []string{"show", "--check"}, json: true, code: 0},
			}
			var transcript strings.Builder
			for _, c := range cases {
				if c.before != nil {
					c.before(r, b)
				}
				got := b.call(r, c.json, c.stdin, c.env, c.args...)
				if got.code != c.code {
					t.Fatalf("%s: exit %d, want %d\nstdout: %s\nstderr: %s", c.label, got.code, c.code, got.out, got.err)
				}
				for _, secret := range []string{r.token, rejectedToken} {
					if strings.Contains(got.out, secret) || strings.Contains(got.err, secret) {
						t.Fatalf("%s: a token is in an output", c.label)
					}
				}
				transcript.WriteString("== " + c.label + "\nexit " + strconv.Itoa(got.code) + "\n--- stdout\n" + got.out + "--- stderr\n" + got.err)
			}
			compareWeeekCLIGolden(t, "weeek_cli_errors_"+b.name+".golden", transcript.String())
		})
	}
}

// The suspended binding is the one that needs attention: the human output says
// why, and the status is 3 after the output.
func TestWeeekCLI_ShowCheckHumanOutputNamesTheSuspensionAndExitsWith3(t *testing.T) {
	for _, b := range branches {
		t.Run(b.name, func(t *testing.T) {
			r := newWeeekRig(t)
			must := func(got run, what string) {
				t.Helper()
				if got.code != 0 {
					t.Fatalf("%s: exit %d: %s%s", what, got.code, got.out, got.err)
				}
			}
			must(b.call(r, false, r.token, nil, "token", "set"), "token")
			must(b.call(r, false, "", nil, "bind", "--project", "101", "--board", "202", "--map", "done=304"), "bind")
			must(b.call(r, false, "", nil, "enable"), "enable")
			suspend(t, b.store(r), binding.SuspendedBoardUnavailable)
			got := b.call(r, false, "", nil, "show", "--check")
			if got.code != 3 {
				t.Fatalf("exit %d, want 3\n%s%s", got.code, got.out, got.err)
			}
			if !strings.Contains(got.out, "Health:       suspended — project or board unavailable\n") {
				t.Fatalf("the reason is not named:\n%s", got.out)
			}
			if got.err != "" {
				t.Fatalf("the status 3 follows the output and adds nothing to it: %q", got.err)
			}
			// Without --check the same read is a success.
			if again := b.call(r, false, "", nil, "show"); again.code != 0 {
				t.Fatalf("without --check: exit %d", again.code)
			}
		})
	}
}

// ---- the token: three ways in, never an argument, the warning off stdout ----

// ФТ-3: the CLI warns that writes are made on behalf of the creator of the
// token, on the standard error, so that --json stays parseable; the token is
// repeated nowhere.
func TestWeeekCLI_TokenWarningIsOnStandardErrorOnlyByEveryWayIn(t *testing.T) {
	for _, b := range branches {
		t.Run(b.name, func(t *testing.T) {
			r := newWeeekRig(t)
			ways := []struct {
				name  string
				stdin string
				env   []string
				args  []string
			}{
				{"standard input", r.token + "\n", nil, []string{"token", "set"}},
				{"environment variable", "", []string{tokenEnvName + "=" + r.token}, []string{"token", "set", "--from-env", tokenEnvName}},
			}
			for _, way := range ways {
				for _, asJSON := range []bool{true, false} {
					got := b.call(r, asJSON, way.stdin, way.env, way.args...)
					if got.code != 0 {
						t.Fatalf("%s json=%v: exit %d: %s%s", way.name, asJSON, got.code, got.out, got.err)
					}
					if got.err != token.WarningEN+"\n" {
						t.Errorf("%s json=%v: the standard error is %q", way.name, asJSON, got.err)
					}
					if strings.Contains(got.out, "behalf") {
						t.Errorf("%s json=%v: the warning is on the standard output: %q", way.name, asJSON, got.out)
					}
					if asJSON {
						var doc map[string]any
						if err := json.Unmarshal([]byte(got.out), &doc); err != nil || doc["token_set"] != true {
							t.Errorf("%s: the standard output is not the state document: %q", way.name, got.out)
						}
					} else if got.out != "WEEEK token saved.\n" {
						t.Errorf("%s: %q", way.name, got.out)
					}
					if strings.Contains(got.out+got.err, r.token) {
						t.Errorf("%s json=%v: the token is in an output", way.name, asJSON)
					}
				}
			}
		})
	}
}

// A token given as an argument or as a flag is refused, and what was typed is
// repeated in no message; nothing is saved.
func TestWeeekCLI_ATokenInAnArgumentIsRefusedWithoutRepeatingIt(t *testing.T) {
	for _, b := range branches {
		t.Run(b.name, func(t *testing.T) {
			r := newWeeekRig(t)
			typed := r.token
			for _, args := range [][]string{
				{"token", "set", typed},
				{"token", typed},
				{"token", "set", "--token", typed},
				{"token", "set", "--token=" + typed},
				{"token", "set", "-t" + typed},
				{"token", "set", "--from-env", tokenEnvName, typed},
			} {
				for _, asJSON := range []bool{false, true} {
					got := b.call(r, asJSON, "", nil, args...)
					if got.code != 1 {
						t.Errorf("%v json=%v: exit %d, want 1 (an argument that does not parse)", args, asJSON, got.code)
					}
					if strings.Contains(got.out+got.err, typed) {
						t.Errorf("%v json=%v: the typed token is repeated:\nstdout %s\nstderr %s", args, asJSON, got.out, got.err)
					}
					if !strings.Contains(got.out+got.err, "never accepted as an argument or a flag") {
						t.Errorf("%v json=%v: no refusal: %q %q", args, asJSON, got.out, got.err)
					}
				}
			}
			shown := b.call(r, true, "", nil, "show")
			var doc map[string]any
			if json.Unmarshal([]byte(shown.out), &doc) != nil || doc["token_set"] != false {
				t.Fatalf("a refused token was saved: %s", shown.out)
			}
		})
	}
}

// ФТ-3: a wrong token is "not accepted", an unreachable address is
// "WEEEK is unavailable", a working token shows the projects, the boards and
// the columns; ФТ-12: an interval of 30 s is refused by the rule of the server
// and 60 s is accepted — on both branches.
func TestWeeekCLI_AcceptanceOfTheTokenAndOfTheInterval(t *testing.T) {
	for _, b := range branches {
		t.Run(b.name, func(t *testing.T) {
			r := newWeeekRig(t)
			if got := b.call(r, false, "wkt_a_token_nobody_issued", nil, "token", "set"); got.code != 1 || !strings.Contains(got.err, "WEEEK did not accept the token") {
				t.Fatalf("a wrong token: exit %d %q", got.code, got.err)
			}
			if got := b.call(r, false, "", nil, "projects"); got.code != 1 || !strings.Contains(got.err, "token_not_set") {
				t.Fatalf("nothing was saved by the refused token: exit %d %q", got.code, got.err)
			}
			rule := r.world.AddRule(weeektest.Rule{Path: "/ws", Action: weeektest.Respond(503, "")})
			if got := b.call(r, false, r.token, nil, "token", "set"); got.code != 1 || !strings.Contains(got.err, "weeek_unavailable") || !strings.Contains(got.err, "WEEEK is unavailable") {
				t.Fatalf("an unavailable WEEEK: exit %d %q", got.code, got.err)
			}
			r.world.CancelRule(rule)
			if got := b.call(r, false, r.token, nil, "token", "set"); got.code != 0 {
				t.Fatalf("a working token: exit %d %s%s", got.code, got.out, got.err)
			}
			for _, c := range []struct {
				args []string
				want string
			}{
				{[]string{"projects"}, "Разработка"},
				{[]string{"boards", "--project", "101"}, "Спринт"},
				{[]string{"columns", "--board", "202"}, "Backlog"},
			} {
				if got := b.call(r, false, "", nil, c.args...); got.code != 0 || !strings.Contains(got.out, c.want) {
					t.Fatalf("%v: exit %d %q", c.args, got.code, got.out+got.err)
				}
			}

			short := b.call(r, true, "", nil, "bind", "--project", "101", "--board", "202", "--interval", "30s")
			if short.code != 1 || !strings.Contains(short.out, `"error_code": "validation_failed"`) || !strings.Contains(short.out, `"code": "interval_too_short"`) {
				t.Fatalf("30s: exit %d\n%s%s", short.code, short.out, short.err)
			}
			if short.err != "" {
				t.Fatalf("the body of the refusal is the only thing printed: %q", short.err)
			}
			ok := b.call(r, true, "", nil, "bind", "--project", "101", "--board", "202", "--interval", "60s")
			if ok.code != 0 || !strings.Contains(ok.out, `"interval_seconds": 60`) {
				t.Fatalf("60s: exit %d\n%s%s", ok.code, ok.out, ok.err)
			}
		})
	}
}

// The two branches give the same refusal for the same input (the rules of the
// check, the codes and the texts are the operations'), in the format of their
// own: `HTTP <code> <method> <path>: …` and `<error_code>: …`.
func TestWeeekCLI_BothBranchesRefuseTheSameInputWithTheSameCode(t *testing.T) {
	r := newWeeekRig(t)
	for _, b := range branches {
		got := b.call(r, false, "", nil, "enable")
		if got.code != 1 || !strings.Contains(got.err, "binding_not_found") || !strings.Contains(got.err, "no WEEEK binding for this team") {
			t.Errorf("%s: %d %q", b.name, got.code, got.err)
		}
		if b.name == "remote" && !strings.Contains(got.err, "HTTP 404 POST /api/teams/local/weeek-binding/enable: ") {
			t.Errorf("remote: the format of the remote errors is not kept: %q", got.err)
		}
		if b.name == "local" && !strings.HasPrefix(got.err, "error: binding_not_found: ") {
			t.Errorf("local: %q", got.err)
		}
	}
}

// ---- the human output of `show` (Г4) ----

// fakeBackend answers the one read `show` makes.
type fakeBackend struct {
	cli.WeeekBackend
	state string
	team  string
}

func (f fakeBackend) Team(context.Context) (string, error)  { return f.team, nil }
func (f fakeBackend) State(context.Context) ([]byte, error) { return []byte(f.state), nil }

func TestWeeekCLI_HumanShowMatchesGoldenG4(t *testing.T) {
	cases := []struct {
		name, state string
	}{
		{"the example of the contract", `{"token_set":true,"binding":{"project_id":101,"project_name":"Разработка","board_id":202,"board_name":"Спринт",` +
			`"mapping":[{"state":"backlog","column_id":301,"column_name":"Backlog"},{"state":"done","column_id":304,"column_name":"Done"}],` +
			`"entry_state":"inbox","interval_seconds":120,"enabled":true,"health":"ok","failure_streak":0,` +
			`"last_pass":{"started_at":"2026-03-01T10:00:00.000Z","finished_at":"2026-03-01T10:00:02.700Z","outcome":"ok","counters":{"created":2,"moved":1,"forced_done":0,"conflicts":0,"refused":0,"errors":0}},` +
			`"cards_with_conflict":0,"created_at":"2026-03-01T09:00:00.000Z","updated_at":"2026-03-01T09:00:00.000Z"}}`},
		{"suspended, degraded, a standing conflict", `{"token_set":true,"binding":{"project_id":101,"board_id":202,` +
			`"mapping":[{"state":"review","column_id":305,"column_name":"Review"}],"entry_state":"inbox","interval_seconds":120,"enabled":true,` +
			`"health":"suspended","suspended":{"reason":"token","since":"2026-03-01T10:00:00.000Z"},"failure_streak":0,` +
			`"degraded":{"rows":[{"state":"review","column_id":305,"reason":"column_missing","column_name":"Review","affected":3}],"entry":{"reason":"state_missing"}},` +
			`"cards_with_conflict":2,"created_at":"","updated_at":""}}`},
		{"a pass error with a pause", `{"token_set":true,"binding":{"project_id":101,"project_name":"P","board_id":202,"board_name":"B","mapping":[],` +
			`"entry_state":"ready","interval_seconds":60,"enabled":true,"health":"pass_error","retry_not_before":"2026-03-01T10:05:00.000Z","failure_streak":3,` +
			`"last_pass":{"started_at":"2026-03-01T10:00:00.000Z","finished_at":"2026-03-01T10:00:00.400Z","outcome":"error","counters":{"created":0,"moved":0,"forced_done":0,"conflicts":0,"refused":0,"errors":1}},` +
			`"last_error":{"class":"weeek_unavailable","message":"WEEEK is unavailable","at":"2026-03-01T10:00:00.400Z"},` +
			`"unconfirmed":{"streak":2},"cards_with_conflict":null,"created_at":"","updated_at":""}}`},
		{"off, never passed", `{"token_set":true,"binding":{"project_id":7,"board_id":8,"mapping":[],"entry_state":"inbox","interval_seconds":120,` +
			`"enabled":false,"health":"disabled","failure_streak":0,"cards_with_conflict":0,"created_at":"","updated_at":""}}`},
		{"no binding, no token", `{"token_set":false,"binding":null}`},
		{"no binding, the secret store did not answer", `{"token_set":null,"binding":null}`},
	}
	var transcript strings.Builder
	for _, c := range cases {
		root := newWeeekTree(weeekTree{
			use: "weeek", flags: func(*cobra.Command) {},
			open: func() cli.WeeekOpen {
				return func() (cli.WeeekBackend, func(), error) {
					return fakeBackend{state: c.state, team: "local"}, func() {}, nil
				}
			},
		})
		root.SetArgs([]string{"show"})
		root.SilenceErrors, root.SilenceUsage = true, true
		var err error
		out := captureStdoutAllowingError(t, func() error { err = root.Execute(); return err })
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		transcript.WriteString("== " + c.name + "\n" + out)
	}
	compareWeeekCLIGolden(t, "weeek_cli_show.golden", transcript.String())
}

// ---- reachability of the paths of the CLI ----

// Every path of the new commands is reached from the root of the catalog, on
// the branch where it belongs, with the flags the contract names.
func TestWeeekCLI_EveryPathOfBothBranchesIsReachableFromTheRoot(t *testing.T) {
	commands := [][]string{
		{"show"}, {"token", "set"}, {"projects"}, {"boards"}, {"columns"}, {"bind"}, {"update"}, {"enable"}, {"disable"}, {"unbind"},
	}
	flagsOf := map[string][]string{
		"show": {"check"}, "token set": {"from-env"}, "boards": {"project"}, "columns": {"board"},
		"bind":   {"project", "board", "map", "entry-state", "interval"},
		"update": {"project", "board", "map", "no-map", "entry-state", "interval"},
		"unbind": {"yes"},
	}
	for _, root := range [][]string{{"weeek"}, {"remote", "weeek"}} {
		branchFlag := "store-dir"
		if root[0] == "remote" {
			branchFlag = "team"
		}
		for _, c := range commands {
			path := append(append([]string{}, root...), c...)
			cmd, rest, err := rootCmd.Find(path)
			if err != nil || len(rest) != 0 || cmd.RunE == nil || cmd.Name() != c[len(c)-1] {
				t.Errorf("unreachable %v: %v %v", path, rest, err)
				continue
			}
			if cmd.InheritedFlags().Lookup(branchFlag) == nil {
				t.Errorf("%v has no --%s", path, branchFlag)
			}
			if cmd.InheritedFlags().Lookup("json") == nil {
				t.Errorf("%v has no common --json", path)
			}
			for _, name := range flagsOf[strings.Join(c, " ")] {
				if cmd.Flags().Lookup(name) == nil {
					t.Errorf("%v has no --%s", path, name)
				}
			}
		}
		// The flag of the other branch is not on this one.
		other := "team"
		if root[0] == "remote" {
			other = "store-dir"
		}
		cmd, _, _ := rootCmd.Find(append(append([]string{}, root...), "show"))
		if cmd.InheritedFlags().Lookup(other) != nil || cmd.Flags().Lookup(other) != nil {
			t.Errorf("%v has --%s of the other branch", root, other)
		}
	}
}
