package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/weeek/api"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/ops"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// ---- input: identifiers, interval ----

func TestParseWeeekID_AnIntegerFromOneToTheLargestOfAJSONNumber(t *testing.T) {
	for raw, want := range map[string]int64{"1": 1, "101": 101, "9007199254740991": 9007199254740991} {
		got, err := parseWeeekID("project", raw)
		if err != nil || got != want {
			t.Errorf("%q: %d, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "0", "-1", "+5", "1.5", "1e3", " 7", "abc", "9007199254740992", "99999999999999999999"} {
		_, err := parseWeeekID("project", raw)
		if !errors.Is(err, ErrUserInput) {
			t.Errorf("%q: %v is not an input error", raw, err)
		}
	}
}

func TestParseWeeekInterval_WholeSecondsAndNeverOff(t *testing.T) {
	for raw, want := range map[string]int{"2m": 120, "90s": 90, "30s": 30, "60": 60, "60s": 60, "1h": 3600, "0": 0, "0s": 0} {
		if got, err := parseWeeekInterval(raw); err != nil || got != want {
			t.Errorf("%q: %d, %v, want %d", raw, got, err, want)
		}
	}
	// `off` is not a duration and does not switch the sync off: `disable` does.
	for _, raw := range []string{"off", "", "banana", "1500ms", "1.5s", "-5s", "-1", "+60"} {
		_, err := parseWeeekInterval(raw)
		if !errors.Is(err, ErrUserInput) {
			t.Errorf("%q: %v is not an input error", raw, err)
		}
	}
	if _, err := parseWeeekInterval("off"); err == nil || !strings.Contains(err.Error(), "disable") {
		t.Errorf("the refusal of off must point to disable: %v", err)
	}
}

// ---- the input of the token ----

const warningProbe = "on behalf of the token's creator"

type tokenIO struct {
	in     WeeekTokenInput
	stderr *bytes.Buffer
}

func newTokenIO(stdin string, env map[string]string) *tokenIO {
	e := &bytes.Buffer{}
	return &tokenIO{stderr: e, in: WeeekTokenInput{
		Stdin: strings.NewReader(stdin), Stderr: e,
		LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok },
	}}
}

func TestWeeekTokenInput_FromStandardInputDropsOneTrailingLineBreak(t *testing.T) {
	value := weeektest.RandomToken(t)
	for _, tail := range []string{"", "\n", "\r\n"} {
		tio := newTokenIO(value+tail, nil)
		got, err := tio.in.read()
		if err != nil || got != value {
			t.Fatalf("tail %q: %q %v", tail, got, err)
		}
	}
	// Only one: a second line break is part of the value, and the form refuses it.
	tio := newTokenIO(value+"\n\n", nil)
	if _, err := tio.in.read(); !errors.Is(err, ErrUserInput) {
		t.Fatalf("two line breaks: %v", err)
	}
}

func TestWeeekTokenInput_FromAnEnvironmentVariable(t *testing.T) {
	value := weeektest.RandomToken(t)
	tio := newTokenIO("not read", map[string]string{"WEEEK_TEST_TOKEN": value + "\n"})
	tio.in.FromEnv = "WEEEK_TEST_TOKEN"
	got, err := tio.in.read()
	if err != nil || got != value {
		t.Fatalf("%q %v", got, err)
	}
}

func TestWeeekTokenInput_AnEmptyOrUnsetVariableIsAnInputError(t *testing.T) {
	for name, env := range map[string]map[string]string{"unset": nil, "empty": {"WEEEK_TEST_TOKEN": ""}, "a bare line break": {"WEEEK_TEST_TOKEN": "\n"}} {
		tio := newTokenIO("", env)
		tio.in.FromEnv = "WEEEK_TEST_TOKEN"
		_, err := tio.in.read()
		if !errors.Is(err, ErrUserInput) || !strings.Contains(err.Error(), "WEEEK_TEST_TOKEN") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestWeeekTokenInput_AnEmptyStandardInputIsAnInputError(t *testing.T) {
	tio := newTokenIO("", nil)
	if _, err := tio.in.read(); !errors.Is(err, ErrUserInput) {
		t.Fatalf("%v", err)
	}
}

func TestWeeekTokenInput_TheHiddenPromptOfATerminalReadsTheValue(t *testing.T) {
	value := weeektest.RandomToken(t)
	tio := newTokenIO("never read: the terminal is the source", nil)
	tio.in.Terminal = true
	tio.in.ReadPassword = func() ([]byte, error) { return []byte(value), nil }
	got, err := tio.in.read()
	if err != nil || got != value {
		t.Fatalf("%q %v", got, err)
	}
	if !strings.Contains(tio.stderr.String(), "input hidden") {
		t.Fatalf("the prompt is missing: %q", tio.stderr.String())
	}
	if strings.Contains(tio.stderr.String(), value) {
		t.Fatal("the prompt echoed the token")
	}
}

// The warning comes before the value is read, by every one of the three ways,
// and on the standard error alone (ФТ-3: the CLI warns; --json stays parseable).
func TestWeeekTokenInput_TheWarningIsPrintedBeforeTheValueIsReadByEveryWay(t *testing.T) {
	value := weeektest.RandomToken(t)
	read := func(tio *tokenIO) { _, _ = tio.in.read() }
	ways := map[string]func() *tokenIO{
		"stdin": func() *tokenIO { return newTokenIO(value, nil) },
		"env": func() *tokenIO {
			tio := newTokenIO("", map[string]string{"V": value})
			tio.in.FromEnv = "V"
			return tio
		},
		"terminal": func() *tokenIO {
			tio := newTokenIO("", nil)
			tio.in.Terminal = true
			tio.in.ReadPassword = func() ([]byte, error) { return []byte(value), nil }
			return tio
		},
		"a refused read still warns first": func() *tokenIO {
			tio := newTokenIO("", nil)
			tio.in.FromEnv = "UNSET"
			return tio
		},
	}
	for name, mk := range ways {
		tio := mk()
		read(tio)
		got := tio.stderr.String()
		if !strings.HasPrefix(got, token.WarningEN+"\n") || !strings.Contains(got, warningProbe) {
			t.Errorf("%s: the warning is not the first thing on the standard error: %q", name, got)
		}
		if strings.Contains(got, value) {
			t.Errorf("%s: the standard error carries the token", name)
		}
	}
}

func TestWeeekTokenInput_AFormRefusalNamesTheRuleAndNeverTheValue(t *testing.T) {
	for _, bad := range []string{"has a space", "tab\there", " leading", "trailing ", "bad\x00nul", "wkt_\xff\xfe"} {
		tio := newTokenIO(bad, nil)
		_, err := tio.in.read()
		if !errors.Is(err, ErrUserInput) || !strings.HasPrefix(err.Error(), "user input: token_shape_invalid: ") {
			t.Errorf("%q: %v", bad, err)
			continue
		}
		if strings.Contains(err.Error(), strings.TrimSpace(bad)) && len(strings.TrimSpace(bad)) > 4 {
			t.Errorf("%q: the message repeats the value: %v", bad, err)
		}
	}
}

// ---- the commands over a stand-in backend ----

// stubWeeek is a backend that records what it was asked and answers a prepared
// body.
type stubWeeek struct {
	state                []byte
	stateErr, createErr  error
	updateErr, setTokErr error
	team                 string

	columns  []byte
	asked    []int64
	setToken string
	created  []api.WeeekSettings
	updated  []api.WeeekSettings
	calls    []string
}

func (s *stubWeeek) Team(context.Context) (string, error) { return s.team, nil }
func (s *stubWeeek) State(context.Context) ([]byte, error) {
	s.calls = append(s.calls, "state")
	return s.state, s.stateErr
}
func (s *stubWeeek) SetToken(_ context.Context, v string) ([]byte, error) {
	s.calls = append(s.calls, "token")
	s.setToken = v
	return []byte(`{"token_set":true,"binding":null}`), s.setTokErr
}
func (s *stubWeeek) Projects(context.Context) ([]byte, error) { return []byte(`{"projects":[]}`), nil }
func (s *stubWeeek) Columns(_ context.Context, project int64) ([]byte, error) {
	s.asked = append(s.asked, project)
	if s.columns != nil {
		return s.columns, nil
	}
	return []byte(`{"columns":[],"complete":true}`), nil
}
func (s *stubWeeek) Members(context.Context) ([]byte, error) {
	return []byte(`{"members":[{"id":"3f0a9c1e","name":"Ann Lee","owner":true},{"id":"7b21d4aa","name":"Bo Chen","owner":false}]}`), nil
}
func (s *stubWeeek) Tags(context.Context) ([]byte, error) {
	return []byte(`{"tags":[{"id":31,"title":"bug"},{"id":32,"title":"design"}]}`), nil
}
func (s *stubWeeek) Create(_ context.Context, v api.WeeekSettings) ([]byte, error) {
	s.calls = append(s.calls, "create")
	s.created = append(s.created, v)
	return s.state, s.createErr
}
func (s *stubWeeek) Update(_ context.Context, v api.WeeekSettings) ([]byte, error) {
	s.calls = append(s.calls, "update")
	s.updated = append(s.updated, v)
	return s.state, s.updateErr
}
func (s *stubWeeek) Enable(context.Context) ([]byte, error)  { return s.state, nil }
func (s *stubWeeek) Disable(context.Context) ([]byte, error) { return s.state, nil }
func (s *stubWeeek) Delete(context.Context) error {
	s.calls = append(s.calls, "delete")
	return nil
}

func (s *stubWeeek) open() WeeekOpen {
	return func() (WeeekBackend, func(), error) { return s, func() {}, nil }
}

// neverOpened fails the test when a command opens its backend.
func neverOpened(t *testing.T) WeeekOpen {
	return func() (WeeekBackend, func(), error) {
		t.Helper()
		t.Fatal("the backend was opened: an input error must come before any open")
		return nil, nil, nil
	}
}

func printerTo(buf *bytes.Buffer, format OutputFormat) *Printer {
	return &Printer{W: buf, Format: format}
}

const boundState = `{"token_set":true,"binding":{"project_id":101,"project_name":"P",` +
	`"import_rules":[{"column_name":"Bugs","state":"inbox"}],"assignee_filter":false,` +
	`"assignee_members":[{"id":"3f0a9c1e-5b7d","name":"Ann Lee"}],` +
	`"status_map":[{"state":"ready","column_name":"Todo"},{"state":"done","column_name":"Done"}],` +
	`"tag_map":[{"tag_id":31,"tag_title":"bug","label":"defect"}],"mark_completed_on_done":true,"close_on_completed":false,` +
	`"comments_from_weeek":true,"comments_to_weeek":false,"comments_from_weeek_since":"2026-03-01T10:00:00.000Z",` +
	`"comment_prefix":"[{{bot}}] ","interval_seconds":300,"enabled":true,"health":"ok","failure_streak":0,"cards_with_conflict":0,` +
	`"created_at":"2026-03-01T10:00:00.000Z","updated_at":"2026-03-01T10:00:00.000Z"}}`

// boundSettings is the body that saves boundState as it is, with the project
// and the interval given.
func boundSettings(project, interval string) string {
	return `{"project_id":` + project + `,"import_rules":[{"column_name":"Bugs","state":"inbox"}],"assignee_filter":false,` +
		`"assignee_members":[{"id":"3f0a9c1e-5b7d"}],` +
		`"status_map":[{"state":"ready","column_name":"Todo"},{"state":"done","column_name":"Done"}],` +
		`"tag_map":[{"tag_id":31,"label":"defect"}],"mark_completed_on_done":true,"close_on_completed":false,` +
		`"comments_from_weeek":true,"comment_prefix":"[{{bot}}] ","interval_seconds":` + interval + `}`
}

// sent is the body a command handed to the backend, as it goes on the wire.
func sent(t *testing.T, s api.WeeekSettings) string {
	t.Helper()
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func ptr(s string) *string { return &s }

func TestRunWeeekTokenSet_SendsTheValueOnceAndPrintsNoToken(t *testing.T) {
	value := weeektest.RandomToken(t)
	stub := &stubWeeek{}
	var out bytes.Buffer
	tio := newTokenIO(value+"\n", nil)
	if err := RunWeeekTokenSet(context.Background(), stub.open(), printerTo(&out, OutputHuman), tio.in); err != nil {
		t.Fatal(err)
	}
	if stub.setToken != value {
		t.Fatalf("the backend got %q", stub.setToken)
	}
	if out.String() != "WEEEK token saved.\n" {
		t.Fatalf("stdout %q", out.String())
	}
	if strings.Contains(out.String()+tio.stderr.String(), value) {
		t.Fatal("the token is in an output")
	}
	if !strings.Contains(tio.stderr.String(), warningProbe) {
		t.Fatal("no warning on the standard error")
	}
}

func TestRunWeeekTokenSet_JSONPrintsTheStateDocumentAndTheWarningStaysOffStdout(t *testing.T) {
	value := weeektest.RandomToken(t)
	stub := &stubWeeek{}
	var out bytes.Buffer
	tio := newTokenIO(value, nil)
	if err := RunWeeekTokenSet(context.Background(), stub.open(), printerTo(&out, OutputJSON), tio.in); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || doc["token_set"] != true {
		t.Fatalf("stdout is not the state document: %q %v", out.String(), err)
	}
	if strings.Contains(out.String(), warningProbe) || strings.Contains(out.String(), value) {
		t.Fatalf("stdout carries the warning or the token: %q", out.String())
	}
}

func TestRunWeeekTokenSet_AMalformedTokenNeverReachesTheBackend(t *testing.T) {
	tio := newTokenIO("has a space", nil)
	err := RunWeeekTokenSet(context.Background(), neverOpened(t), printerTo(&bytes.Buffer{}, OutputHuman), tio.in)
	if !errors.Is(err, ErrUserInput) {
		t.Fatalf("%v", err)
	}
}

func TestRunWeeekShow_CheckSignalsAttentionAfterTheOutputAndOnlyWhenItIsNeeded(t *testing.T) {
	doc := func(binding string) *stubWeeek {
		return &stubWeeek{team: "t1", state: []byte(`{"token_set":true,"binding":` + binding + `}`)}
	}
	bind := func(health, extra string) string {
		return `{"project_id":1,"import_rules":[],"status_map":[],"interval_seconds":120,"enabled":true,"health":"` + health + `","failure_streak":0,"cards_with_conflict":0,"created_at":"","updated_at":""` + extra + `}`
	}
	degraded := `,"degraded":{"rows":[{"list":"status_map","state":"done","column_name":"Done","reason":"column_missing","affected":0}]}`
	skipped := `,"degraded":{"skips":[{"task_id":4802,"board_title":"B","column_name":"Ready","reason":"column_ambiguous"}]}`
	for _, tc := range []struct {
		name      string
		stub      *stubWeeek
		attention bool
	}{
		{"no binding", doc("null"), false},
		{"ok", doc(bind("ok", "")), false},
		{"waiting for a pass", doc(bind("waiting", "")), false},
		{"disabled", doc(`{"project_id":1,"interval_seconds":120,"enabled":false,"health":"disabled","failure_streak":0,"cards_with_conflict":0,"created_at":"","updated_at":""}`), false},
		{"a pass error", doc(bind("pass_error", "")), true},
		{"the last pass was partial", doc(bind("partial", "")), true},
		{"suspended", doc(bind("suspended", `,"suspended":{"reason":"token"}`)), true},
		{"degraded though ok", doc(bind("ok", degraded)), true},
		{"a skipped move though ok", doc(bind("ok", skipped)), true},
		{"degraded and disabled is history", doc(strings.Replace(bind("disabled", degraded), `"enabled":true`, `"enabled":false`, 1)), false},
	} {
		var out bytes.Buffer
		err := RunWeeekShow(context.Background(), tc.stub.open(), printerTo(&out, OutputJSON), true)
		var att *AttentionError
		got := errors.As(err, &att)
		if got != tc.attention || (got && !att.Quiet) {
			t.Errorf("%s: err %v, want attention %v (quiet)", tc.name, err, tc.attention)
		}
		if !strings.Contains(out.String(), `"token_set"`) {
			t.Errorf("%s: the output must come before the exit status: %q", tc.name, out.String())
		}
		// Without --check the same read is never an attention error.
		if err := RunWeeekShow(context.Background(), tc.stub.open(), printerTo(&bytes.Buffer{}, OutputJSON), false); err != nil {
			t.Errorf("%s without --check: %v", tc.name, err)
		}
	}
}

func TestRunWeeekUpdate_ReadsTheStateSendsAllTheSettingsAndChangesOnlyWhatIsNamed(t *testing.T) {
	for name, tc := range map[string]struct {
		flags WeeekSettingsFlags
		want  string
	}{
		"the interval": {WeeekSettingsFlags{Interval: ptr("10m")}, boundSettings("101", "600")},
		"the project":  {WeeekSettingsFlags{Project: ptr("102")}, boundSettings("102", "300")},
		"nothing":      {WeeekSettingsFlags{}, boundSettings("101", "300")},
	} {
		stub := &stubWeeek{state: []byte(boundState)}
		if err := RunWeeekUpdate(context.Background(), stub.open(), printerTo(&bytes.Buffer{}, OutputJSON), tc.flags); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Join(stub.calls, ",") != "state,update" || len(stub.updated) != 1 {
			t.Fatalf("%s: calls %v", name, stub.calls)
		}
		if got := sent(t, stub.updated[0]); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, tc.want)
		}
	}
}

// A replacement without the list of members is an empty one and a creation
// takes the owner: an empty list of the record is sent as an empty list.
func TestRunWeeekUpdate_AnEmptyListOfMembersIsSentAsEmpty(t *testing.T) {
	state := strings.Replace(boundState, `"assignee_members":[{"id":"3f0a9c1e-5b7d","name":"Ann Lee"}]`, `"assignee_members":[]`, 1)
	stub := &stubWeeek{state: []byte(state)}
	if err := RunWeeekUpdate(context.Background(), stub.open(), printerTo(&bytes.Buffer{}, OutputJSON), WeeekSettingsFlags{Interval: ptr("10m")}); err != nil {
		t.Fatal(err)
	}
	if got := sent(t, stub.updated[0]); !strings.Contains(got, `"assignee_members":[]`) {
		t.Fatalf("%s", got)
	}
}

func TestRunWeeekColumns_AsksForTheProjectAndShowsNamesBoardsAndDuplicates(t *testing.T) {
	body := `{"columns":[{"name":"Bugs","boards":[{"id":202,"name":"Sprint 12","count":2},{"id":203,"name":"Sprint 13","count":1}],"duplicate":true}],"complete":true}`
	stub := &stubWeeek{columns: []byte(body)}
	var out bytes.Buffer
	if err := RunWeeekColumns(context.Background(), stub.open(), printerTo(&out, OutputHuman), "101"); err != nil {
		t.Fatal(err)
	}
	if len(stub.asked) != 1 || stub.asked[0] != 101 {
		t.Fatalf("asked %v", stub.asked)
	}
	for _, want := range []string{"Bugs", "Sprint 12 (2), Sprint 13 (1)", "duplicate on one board"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}
	if err := RunWeeekColumns(context.Background(), neverOpened(t), printerTo(&out, OutputHuman), "0"); !errors.Is(err, ErrUserInput) {
		t.Fatalf("a project of zero: %v", err)
	}
}

func TestRunWeeekShow_TheHumanFormNamesTheSettingsTheFailuresAndTheSkips(t *testing.T) {
	state := strings.Replace(boundState, `"cards_with_conflict":0`, `"cards_with_conflict":0,`+
		`"last_pass":{"started_at":"2026-03-01T10:00:00.000Z","finished_at":"2026-03-01T10:00:02.000Z","outcome":"partial",`+
		`"counters":{"created":1,"moved":0,"forced_done":0,"conflicts":0,"refused":0,"errors":1},`+
		`"failures":[{"kind":"board","operation":"read","class":"unavailable","message":"no answer","board_title":"Sprint 13"}]},`+
		`"degraded":{"rows":[{"list":"import_rules","state":"inbox","column_name":"Bugs","reason":"column_missing","affected":0}],`+
		`"skips":[{"task_id":4802,"board_title":"Sprint 12","column_name":"Ready","reason":"column_ambiguous"}]}`, 1)
	var out bytes.Buffer
	if err := RunWeeekShow(context.Background(), (&stubWeeek{team: "t1", state: []byte(state)}).open(), printerTo(&out, OutputHuman), false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`project 101 "P"`, `inbox <- "Bugs"`, "filter off — Ann Lee (3f0a9c1e)", `ready <-> "Todo"`,
		"set on done: on; close on completed: off", `tag 31 "bug" <-> label defect`, `from WEEEK: on; to WEEEK: off; prefix "[{{bot}}] "`,
		`board "Sprint 13": unavailable (read): no answer`, `import rule inbox <- "Bugs": column is missing, 0 affected`,
		`task 4802 on board "Sprint 12": column "Ready" is ambiguous`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}
}

func TestRunWeeekUpdate_WithoutABindingIsNotAnInputError(t *testing.T) {
	stub := &stubWeeek{state: []byte(`{"token_set":true,"binding":null}`)}
	err := RunWeeekUpdate(context.Background(), stub.open(), printerTo(&bytes.Buffer{}, OutputJSON), WeeekSettingsFlags{Interval: ptr("5m")})
	if err == nil || errors.Is(err, ErrUserInput) || !strings.Contains(err.Error(), "binding_not_found") {
		t.Fatalf("%v", err)
	}
}

func TestRunWeeekBind_InputErrorsComeBeforeAnyOpen(t *testing.T) {
	for name, f := range map[string]WeeekSettingsFlags{
		"a project that is not an id": {Project: ptr("abc")},
		"a project of zero":           {Project: ptr("0")},
		"an interval that is off":     {Project: ptr("1"), Interval: ptr("off")},
		"no project":                  {},
	} {
		if err := RunWeeekBind(context.Background(), neverOpened(t), printerTo(&bytes.Buffer{}, OutputJSON), f); !errors.Is(err, ErrUserInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// ФТ-12.1 by the CLI: the interval goes to the server as it was given, even a
// 0, and the server's rule answers.
func TestRunWeeekBind_TheIntervalGoesToTheServerAsGivenAndZeroIsNotOff(t *testing.T) {
	for raw, want := range map[string]int{"30s": 30, "60": 60, "2m": 120, "0": 0} {
		stub := &stubWeeek{state: []byte(boundState)}
		err := RunWeeekBind(context.Background(), stub.open(), printerTo(&bytes.Buffer{}, OutputJSON),
			WeeekSettingsFlags{Project: ptr("1"), Interval: ptr(raw)})
		if err != nil || len(stub.created) != 1 || stub.created[0].IntervalSeconds == nil || *stub.created[0].IntervalSeconds != want {
			t.Fatalf("%q: %v %+v", raw, err, stub.created)
		}
	}
	// Absent: the field is not sent, so the server's default applies.
	stub := &stubWeeek{state: []byte(boundState)}
	if err := RunWeeekBind(context.Background(), stub.open(), printerTo(&bytes.Buffer{}, OutputJSON), WeeekSettingsFlags{Project: ptr("1")}); err != nil {
		t.Fatal(err)
	}
	if got := sent(t, stub.created[0]); got != `{"project_id":1}` {
		t.Fatalf("an absent flag must not be sent: %s", got)
	}
}

func TestRunWeeekUnbind_WithoutYesIsAnInputErrorAndDeletesNothing(t *testing.T) {
	stub := &stubWeeek{}
	err := RunWeeekUnbind(context.Background(), neverOpened(t), printerTo(&bytes.Buffer{}, OutputJSON), false)
	if !errors.Is(err, ErrUserInput) {
		t.Fatalf("%v", err)
	}
	var out bytes.Buffer
	if err := RunWeeekUnbind(context.Background(), stub.open(), printerTo(&out, OutputJSON), true); err != nil {
		t.Fatal(err)
	}
	if strings.Join(stub.calls, ",") != "delete" || strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(out.String(), " ", ""), "\n", "")) != `{"deleted":true}` {
		t.Fatalf("calls %v, out %q", stub.calls, out.String())
	}
}

// ---- the flags of the settings ----

func on(v bool) *bool { return &v }

// Every block of the settings has its flag; an update replaces the blocks the
// flags name, whole, and leaves the rest of the record as it was.
func TestRunWeeekUpdate_EachFlagReplacesItsBlockAlone(t *testing.T) {
	rules := `"import_rules":[{"column_name":"Bugs","state":"inbox"}],`
	members := `"assignee_members":[{"id":"3f0a9c1e-5b7d"}],`
	status := `"status_map":[{"state":"ready","column_name":"Todo"},{"state":"done","column_name":"Done"}],`
	tags := `"tag_map":[{"tag_id":31,"label":"defect"}],`
	base := boundSettings("101", "300")
	swap := func(old, new string) string {
		if !strings.Contains(base, old) {
			t.Fatalf("the base body has no %s", old)
		}
		return strings.Replace(base, old, new, 1)
	}
	for name, tc := range map[string]struct {
		flags WeeekSettingsFlags
		want  string
	}{
		"import rules, in the order given": {
			WeeekSettingsFlags{ImportRules: []string{"review=Zeta", "backlog=a=b, c", "inbox="}},
			swap(rules, `"import_rules":[{"column_name":"Zeta","state":"review"},{"column_name":"a=b, c","state":"backlog"},{"column_name":"","state":"inbox"}],`),
		},
		"import rules cleared": {WeeekSettingsFlags{NoImportRules: true}, swap(rules, "")},
		"assignee filter on":   {WeeekSettingsFlags{AssigneeFilter: on(true)}, swap(`"assignee_filter":false`, `"assignee_filter":true`)},
		"assignees": {
			WeeekSettingsFlags{Assignees: []string{"b", "a"}},
			swap(members, `"assignee_members":[{"id":"b"},{"id":"a"}],`),
		},
		"assignees cleared": {WeeekSettingsFlags{NoAssignees: true}, swap(members, `"assignee_members":[],`)},
		"status map": {
			WeeekSettingsFlags{StatusMap: []string{"review=Check"}},
			swap(status, `"status_map":[{"state":"review","column_name":"Check"}],`),
		},
		"status map cleared":         {WeeekSettingsFlags{NoStatusMap: true}, swap(status, "")},
		"mark completed off":         {WeeekSettingsFlags{MarkCompletedOnDone: on(false)}, swap(`"mark_completed_on_done":true,`, "")},
		"close on completed on":      {WeeekSettingsFlags{CloseOnCompleted: on(true)}, swap(`"close_on_completed":false`, `"close_on_completed":true`)},
		"tag map":                    {WeeekSettingsFlags{TagMap: []string{"32=x=y", "31="}}, swap(tags, `"tag_map":[{"tag_id":32,"label":"x=y"},{"tag_id":31,"label":""}],`)},
		"tag map cleared":            {WeeekSettingsFlags{NoTagMap: true}, swap(tags, "")},
		"comments from off":          {WeeekSettingsFlags{CommentsFromWeeek: on(false)}, swap(`"comments_from_weeek":true,`, "")},
		"comments to on":             {WeeekSettingsFlags{CommentsToWeeek: on(true)}, swap(`"comments_from_weeek":true,`, `"comments_from_weeek":true,"comments_to_weeek":true,`)},
		"the prefix":                 {WeeekSettingsFlags{CommentPrefix: ptr("{{author}}: ")}, swap(`"comment_prefix":"[{{bot}}] "`, `"comment_prefix":"{{author}}: "`)},
		"the default prefix":         {WeeekSettingsFlags{CommentPrefix: ptr("")}, swap(`"comment_prefix":"[{{bot}}] ",`, "")},
		"a no- flag given as =false": {WeeekSettingsFlags{NoImportRules: false, ImportRules: []string{"inbox=Bugs"}}, base},
	} {
		stub := &stubWeeek{state: []byte(boundState)}
		if err := RunWeeekUpdate(context.Background(), stub.open(), printerTo(&bytes.Buffer{}, OutputJSON), tc.flags); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := sent(t, stub.updated[0]); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, tc.want)
		}
	}
}

// A creation sends what the flags name and nothing else: the defaults and the
// owner of the token are the server's.
func TestRunWeeekBind_SendsOnlyWhatTheFlagsName(t *testing.T) {
	for name, tc := range map[string]struct {
		flags WeeekSettingsFlags
		want  string
	}{
		"every block": {WeeekSettingsFlags{
			Project: ptr("101"), ImportRules: []string{"backlog=All", "inbox=Bugs"}, AssigneeFilter: on(false), Assignees: []string{"m1"},
			StatusMap: []string{"done=Done"}, MarkCompletedOnDone: on(true), CloseOnCompleted: on(false), TagMap: []string{"31=bug"},
			CommentsFromWeeek: on(true), CommentsToWeeek: on(true), CommentPrefix: ptr("p "), Interval: ptr("90s"),
		}, `{"project_id":101,"import_rules":[{"column_name":"All","state":"backlog"},{"column_name":"Bugs","state":"inbox"}],` +
			`"assignee_filter":false,"assignee_members":[{"id":"m1"}],"status_map":[{"state":"done","column_name":"Done"}],` +
			`"tag_map":[{"tag_id":31,"label":"bug"}],"mark_completed_on_done":true,"close_on_completed":false,` +
			`"comments_from_weeek":true,"comments_to_weeek":true,"comment_prefix":"p ","interval_seconds":90}`},
		"an empty list of participants": {
			WeeekSettingsFlags{Project: ptr("101"), NoAssignees: true},
			`{"project_id":101,"assignee_members":[]}`,
		},
	} {
		stub := &stubWeeek{state: []byte(boundState)}
		if err := RunWeeekBind(context.Background(), stub.open(), printerTo(&bytes.Buffer{}, OutputJSON), tc.flags); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := sent(t, stub.created[0]); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, tc.want)
		}
	}
}

// The form of a flag is checked before anything is opened, on both commands.
func TestRunWeeekBindAndUpdate_AFlagInTheWrongFormIsAnInputErrorBeforeAnyOpen(t *testing.T) {
	for name, f := range map[string]WeeekSettingsFlags{
		"a rule without =":            {ImportRules: []string{"inbox"}},
		"a rule with an empty state":  {ImportRules: []string{"=Bugs"}},
		"an empty rule":               {ImportRules: []string{""}},
		"a second rule that is wrong": {ImportRules: []string{"inbox=Bugs", "x"}},
		"a status row without =":      {StatusMap: []string{"done"}},
		"a status row with no state":  {StatusMap: []string{"=Done"}},
		"a tag row without =":         {TagMap: []string{"31"}},
		"a tag row with no id":        {TagMap: []string{"=bug"}},
		"a tag id that is a name":     {TagMap: []string{"bug=31"}},
		"a tag id of zero":            {TagMap: []string{"0=bug"}},
		"a tag id above the largest":  {TagMap: []string{"9007199254740992=bug"}},
		"an empty assignee":           {Assignees: []string{"m1", ""}},
		"rules and no rules":          {ImportRules: []string{"inbox=Bugs"}, NoImportRules: true},
		"assignees and none":          {Assignees: []string{"m1"}, NoAssignees: true},
		"a status map and none":       {StatusMap: []string{"done=Done"}, NoStatusMap: true},
		"a tag map and none":          {TagMap: []string{"31=bug"}, NoTagMap: true},
		"a project that is not an id": {Project: ptr("-1")},
		"an interval that is not one": {Interval: ptr("soon")},
	} {
		update := RunWeeekUpdate(context.Background(), neverOpened(t), printerTo(&bytes.Buffer{}, OutputJSON), f)
		if !errors.Is(update, ErrUserInput) {
			t.Errorf("update, %s: %v", name, update)
		}
		if f.Project == nil {
			f.Project = ptr("1")
		}
		bind := RunWeeekBind(context.Background(), neverOpened(t), printerTo(&bytes.Buffer{}, OutputJSON), f)
		if !errors.Is(bind, ErrUserInput) {
			t.Errorf("bind, %s: %v", name, bind)
		}
	}
}

// ---- the lists to choose from ----

func TestRunWeeekMembersAndTags_PrintOneRowEachAndMarkTheOwner(t *testing.T) {
	stub := &stubWeeek{}
	var members, tags bytes.Buffer
	if err := RunWeeekMembers(context.Background(), stub.open(), printerTo(&members, OutputHuman)); err != nil {
		t.Fatal(err)
	}
	if err := RunWeeekTags(context.Background(), stub.open(), printerTo(&tags, OutputHuman)); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(members.String(), "\n") {
		if strings.Contains(line, "Ann Lee") != strings.Contains(line, "token owner") {
			t.Errorf("the owner mark is on the wrong row: %q", line)
		}
	}
	for _, want := range []string{"3f0a9c1e", "Ann Lee", "7b21d4aa", "Bo Chen"} {
		if !strings.Contains(members.String(), want) {
			t.Errorf("no %q in\n%s", want, members.String())
		}
	}
	for _, want := range []string{"31", "bug", "32", "design"} {
		if !strings.Contains(tags.String(), want) {
			t.Errorf("no %q in\n%s", want, tags.String())
		}
	}
}

// ---- failures ----

func violationFailure() *WeeekLocalError {
	return &WeeekLocalError{Failure: api.Failure{
		Status: 400, Code: "validation_failed", Text: "the settings are invalid: 1 violation",
		Violations: []binding.Violation{{Code: "interval_too_short", Field: "interval_seconds", Message: "the interval is 30 s; the shortest is 60 s"}},
	}}
}

func TestWeeekFail_AValidationRefusalPrintsTheBodyInJSONAndExitsWithoutASecondDocument(t *testing.T) {
	var out bytes.Buffer
	err := weeekFail(printerTo(&out, OutputJSON), violationFailure())
	if !errors.Is(err, ErrReported) {
		t.Fatalf("%v is not the already-reported failure", err)
	}
	var body struct {
		Error      string `json:"error"`
		ErrorCode  string `json:"error_code"`
		Violations []struct{ Code, Field, Message string }
	}
	if json.Unmarshal(out.Bytes(), &body) != nil || body.ErrorCode != "validation_failed" || len(body.Violations) != 1 || body.Violations[0].Code != "interval_too_short" {
		t.Fatalf("body %q", out.String())
	}
}

func TestWeeekFail_HumanModeListsTheViolationsOnePerLine(t *testing.T) {
	var out bytes.Buffer
	err := weeekFail(printerTo(&out, OutputHuman), violationFailure())
	if errors.Is(err, ErrReported) || out.Len() != 0 {
		t.Fatalf("human mode prints through the error: %v %q", err, out.String())
	}
	want := "validation_failed: the settings are invalid: 1 violation\n  interval_seconds: interval_too_short — the interval is 30 s; the shortest is 60 s"
	if err.Error() != want {
		t.Fatalf("%q", err.Error())
	}
}

func TestWeeekFail_AnotherFailureIsReturnedAsItIs(t *testing.T) {
	other := &WeeekLocalError{Failure: api.Failure{Status: 409, Code: "binding_exists", Text: "this team already has a WEEEK binding; change it instead of creating another one"}}
	if got := weeekFail(printerTo(&bytes.Buffer{}, OutputJSON), other); got != error(other) {
		t.Fatalf("%v", got)
	}
	if got := weeekFail(printerTo(&bytes.Buffer{}, OutputJSON), nil); got != nil {
		t.Fatalf("%v", got)
	}
}

func TestWeeekFail_ARemoteRefusalWithViolationsPrintsTheServersBodyAsItIs(t *testing.T) {
	body := `{"error":"the settings are invalid: 1 violation","error_code":"validation_failed","violations":[{"code":"state_duplicated","field":"mapping[1].state","message":"state done is mapped twice"}]}`
	var out bytes.Buffer
	err := weeekFail(printerTo(&out, OutputJSON), &APIError{Status: 400, Method: "POST", Path: "/api/teams/t/weeek-binding", Body: body})
	if !errors.Is(err, ErrReported) {
		t.Fatal(err)
	}
	var a, b any
	if json.Unmarshal(out.Bytes(), &a) != nil || json.Unmarshal([]byte(body), &b) != nil || !jsonEqual(a, b) {
		t.Fatalf("the body changed: %q", out.String())
	}
	human := weeekFail(printerTo(&bytes.Buffer{}, OutputHuman), &APIError{Status: 400, Method: "POST", Path: "/api/teams/t/weeek-binding", Body: body})
	if !strings.Contains(human.Error(), "HTTP 400 POST /api/teams/t/weeek-binding: the settings are invalid: 1 violation (error_code: validation_failed)") ||
		!strings.HasSuffix(human.Error(), "\n  mapping[1].state: state_duplicated — state done is mapped twice") {
		t.Fatalf("%q", human.Error())
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// A 5xx hides its text on the wire; the command prints the text of its code,
// and keeps the code, the retry flag and the ids of correlation.
func TestWeeekRemoteError_AHiddenTextOfA5xxIsTheTextOfItsCode(t *testing.T) {
	hidden := &APIError{Status: 502, Method: "GET", Path: "/api/teams/t/weeek-binding/projects",
		Body: `{"error":"internal server error","error_code":"weeek_unavailable","retryable":true,"request_id":"r-1"}`}
	got := weeekRemoteError(hidden)
	want := "HTTP 502 GET /api/teams/t/weeek-binding/projects: " + api.ServerErrorText("weeek_unavailable") + " (error_code: weeek_unavailable; retryable)"
	if got.Error() != want {
		t.Fatalf("%q\nwant %q", got.Error(), want)
	}
	if !strings.Contains(got.(*APIError).Body, "r-1") {
		t.Fatalf("the ids of correlation were lost: %s", got.(*APIError).Body)
	}
	for _, code := range []string{"weeek_unavailable", "weeek_bad_response", "secrets_unavailable", "store_unavailable", "native_board_unavailable", "binding_file_busy", "binding_file_unreadable"} {
		if api.ServerErrorText(code) == "" {
			t.Errorf("the 5xx code %s has no text", code)
		}
	}
	// A 4xx keeps its own text; a 5xx with no code of the catalog is left alone.
	four := &APIError{Status: 409, Method: "POST", Path: "/p", Body: `{"error":"this team already has a WEEEK binding","error_code":"binding_exists"}`}
	if weeekRemoteError(four) != error(four) {
		t.Fatal("a 4xx was rewritten")
	}
	plain := &APIError{Status: 500, Method: "GET", Path: "/p", Body: `{"error":"internal server error"}`}
	if weeekRemoteError(plain) != error(plain) {
		t.Fatal("a 5xx without a code was rewritten")
	}
	if e := io.EOF; weeekRemoteError(e) != e {
		t.Fatal("a network error was rewritten")
	}
}

func TestWeeekLocalError_PrintsTheCodeAndTheTextOfTheCatalog(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{binding.ErrNotFound, "binding_not_found: no WEEEK binding for this team"},
		{binding.ErrExists, "binding_exists: this team already has a WEEEK binding; change it instead of creating another one"},
		{binding.ErrFileBusy, "binding_file_busy: The binding file is busy: try again in a moment."},
		{ops.ErrNativeBoardUnavailable, "native_board_unavailable: " + api.ServerErrorText("native_board_unavailable")},
	} {
		le := &WeeekLocalError{Failure: api.Describe(tc.err, false), cause: tc.err}
		if le.Error() != tc.want {
			t.Errorf("%q, want %q", le.Error(), tc.want)
		}
		if !errors.Is(le, tc.err) {
			t.Errorf("%v does not unwrap to its cause", le)
		}
	}
}

// A refusal of the settings by the check of the rules ends the command with the
// body of the refusal in --json and nothing else, whichever command sent them.
func TestRunWeeekBindAndUpdate_ARefusalWithViolationsPrintsItsBodyAndIsAlreadyReported(t *testing.T) {
	for name, run := range map[string]func(stub *stubWeeek, out *bytes.Buffer) error{
		"bind": func(stub *stubWeeek, out *bytes.Buffer) error {
			return RunWeeekBind(context.Background(), stub.open(), printerTo(out, OutputJSON),
				WeeekSettingsFlags{Project: ptr("1"), Interval: ptr("30s")})
		},
		"update": func(stub *stubWeeek, out *bytes.Buffer) error {
			return RunWeeekUpdate(context.Background(), stub.open(), printerTo(out, OutputJSON), WeeekSettingsFlags{Interval: ptr("30s")})
		},
	} {
		stub := &stubWeeek{state: []byte(boundState), createErr: violationFailure(), updateErr: violationFailure()}
		var out bytes.Buffer
		err := run(stub, &out)
		if !errors.Is(err, ErrReported) || !strings.Contains(out.String(), `"error_code": "validation_failed"`) ||
			!strings.Contains(out.String(), `"code": "interval_too_short"`) {
			t.Errorf("%s: %v\n%s", name, err, out.String())
		}
	}
}

// A failure of the read an update starts with is the failure of the update.
func TestRunWeeekUpdate_AFailureOfTheReadEndsTheCommandBeforeAnyWrite(t *testing.T) {
	stub := &stubWeeek{stateErr: errors.New("network down")}
	err := RunWeeekUpdate(context.Background(), stub.open(), printerTo(&bytes.Buffer{}, OutputJSON), WeeekSettingsFlags{Interval: ptr("5m")})
	if err == nil || err.Error() != "network down" || len(stub.updated) != 0 {
		t.Fatalf("%v, updated %d", err, len(stub.updated))
	}
}
