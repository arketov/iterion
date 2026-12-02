package client

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Layer М: the rules of parsing, with no network.

func TestParseID_AcceptsPositiveWholeNumbersUpTo2To53Minus1(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want int64
		ok   bool
	}{
		{"1", 1, true},
		{"42", 42, true},
		{"9007199254740991", MaxID, true},
		{"9007199254740992", 0, false}, // 2^53
		{"9007199254740993", 0, false},
		{"99999999999999999999", 0, false},
		{"0", 0, false},
		{"-1", 0, false},
		{"1.5", 0, false},
		{"1.0", 0, false},
		{"1e3", 0, false},
		{`"7"`, 0, false},
		{"true", 0, false},
		{"null", 0, false},
		{"", 0, false},
		{"007", 0, false},
	} {
		got, ok := parseID(json.RawMessage(c.raw))
		if ok != c.ok || got != c.want {
			t.Errorf("parseID(%s) = %d, %v; want %d, %v", c.raw, got, ok, c.want, c.ok)
		}
	}
}

func TestParseBool_ReadsBooleansAndZeroOne(t *testing.T) {
	for _, c := range []struct {
		raw     string
		val, ok bool
	}{
		{"true", true, true}, {"false", false, true}, {"1", true, true}, {"0", false, true},
		{`"true"`, false, false}, {"2", false, false}, {"null", false, false}, {"", false, false},
	} {
		val, ok := parseBool(json.RawMessage(c.raw))
		if val != c.val || ok != c.ok {
			t.Errorf("parseBool(%q) = %v, %v; want %v, %v", c.raw, val, ok, c.val, c.ok)
		}
	}
}

func TestParseAck_AcceptsBothSpellingsAndEveryPresentKeyMustBeTrue(t *testing.T) {
	for _, c := range []struct {
		body string
		ok   bool
	}{
		{`{"success":true}`, true},
		{`{"sucess":true}`, true},
		{`{"success":true,"sucess":true}`, true},
		{`{"success":false}`, false},
		{`{"sucess":false}`, false},
		{`{"success":true,"sucess":false}`, false},
		{`{}`, false},
		{`{"ok":true}`, false},
		{`{"success":1}`, false},
		{`{"success":"true"}`, false},
	} {
		obj, err := parseObject([]byte(c.body))
		if err != nil {
			t.Fatalf("%s: %v", c.body, err)
		}
		if got := parseAck(obj) == nil; got != c.ok {
			t.Errorf("parseAck(%s) accepted = %v, want %v", c.body, got, c.ok)
		}
	}
}

func TestParseObject_RejectsWhatIsNotOneJSONObject(t *testing.T) {
	for _, body := range []string{``, `[]`, `null`, `"x"`, `{"a":1} {"b":2}`, `{"a":`, `<html>`} {
		if _, err := parseObject([]byte(body)); err == nil {
			t.Errorf("parseObject(%q) accepted", body)
		}
	}
}

func task(t *testing.T, body string, board int64) (Task, bool, string) {
	t.Helper()
	return parseTask(json.RawMessage(body), board)
}

func TestParseTask_ColumnComesFromLocationsThenTopFieldsAndLocationsWin(t *testing.T) {
	const board = 5
	for _, c := range []struct {
		name   string
		body   string
		col    int64
		placed bool
		skip   string
	}{
		{"locations and top agree",
			`{"id":1,"isCompleted":false,"isDeleted":false,"boardId":5,"boardColumnId":50,"locations":[{"boardId":5,"boardColumnId":50}]}`, 50, true, ""},
		{"two boards, the entry of the binding board wins",
			`{"id":1,"isCompleted":false,"isDeleted":false,"locations":[{"boardId":6,"boardColumnId":60},{"boardId":5,"boardColumnId":50}]}`, 50, true, ""},
		{"locations only",
			`{"id":1,"isCompleted":false,"isDeleted":false,"locations":[{"boardId":5,"boardColumnId":51}]}`, 51, true, ""},
		{"top fields only",
			`{"id":1,"isCompleted":false,"isDeleted":false,"boardId":5,"boardColumnId":52}`, 52, true, ""},
		{"locations and top diverge: locations win",
			`{"id":1,"isCompleted":false,"isDeleted":false,"boardId":5,"boardColumnId":99,"locations":[{"boardId":5,"boardColumnId":53}]}`, 53, true, ""},
		{"null column in locations: on the board without a column",
			`{"id":1,"isCompleted":false,"isDeleted":false,"locations":[{"boardId":5,"boardColumnId":null}]}`, 0, true, ""},
		{"null top column: on the board without a column",
			`{"id":1,"isCompleted":false,"isDeleted":false,"boardId":5,"boardColumnId":null}`, 0, true, ""},
		{"top board is another one",
			`{"id":1,"isCompleted":false,"isDeleted":false,"boardId":6,"boardColumnId":60}`, 0, false, SkipNotOnBoard},
		{"no place at all",
			`{"id":1,"isCompleted":false,"isDeleted":false}`, 0, false, SkipNotOnBoard},
		{"top board without a column key",
			`{"id":1,"isCompleted":false,"isDeleted":false,"boardId":5}`, 0, false, SkipNotOnBoard},
		{"locations is not a list",
			`{"id":1,"isCompleted":false,"isDeleted":false,"locations":"x"}`, 0, false, SkipLocationsFormat},
		{"invalid column id",
			`{"id":1,"isCompleted":false,"isDeleted":false,"locations":[{"boardId":5,"boardColumnId":"x"}]}`, 0, false, SkipFieldType},
	} {
		got, placed, skip := task(t, c.body, board)
		if skip != c.skip || placed != c.placed || got.ColumnID != c.col {
			t.Errorf("%s: column %d placed %v skip %q; want %d %v %q", c.name, got.ColumnID, placed, skip, c.col, c.placed, c.skip)
		}
	}
}

func TestParseTask_UnusableTasksAreNamedByTheirFirstDefect(t *testing.T) {
	const place = `"boardId":5,"boardColumnId":50`
	for _, c := range []struct{ name, body, skip string }{
		{"not an object", `[1]`, SkipNotObject},
		{"no id", `{"isCompleted":false,"isDeleted":false,` + place + `}`, SkipInvalidID},
		{"id above 2^53-1", `{"id":9007199254740993,"isCompleted":false,"isDeleted":false,` + place + `}`, SkipInvalidID},
		{"fractional id", `{"id":1.5,"isCompleted":false,"isDeleted":false,` + place + `}`, SkipInvalidID},
		{"zero id", `{"id":0,"isCompleted":false,"isDeleted":false,` + place + `}`, SkipInvalidID},
		{"string id", `{"id":"1","isCompleted":false,"isDeleted":false,` + place + `}`, SkipInvalidID},
		{"no isCompleted", `{"id":1,"isDeleted":false,` + place + `}`, SkipCompleted},
		{"null isCompleted", `{"id":1,"isCompleted":null,"isDeleted":false,` + place + `}`, SkipCompleted},
		{"string isCompleted", `{"id":1,"isCompleted":"no","isDeleted":false,` + place + `}`, SkipCompleted},
		{"no isDeleted", `{"id":1,"isCompleted":false,` + place + `}`, SkipDeleted},
		{"invalid parentId", `{"id":1,"parentId":"x","isCompleted":false,"isDeleted":false,` + place + `}`, SkipParent},
		{"zero parentId", `{"id":1,"parentId":0,"isCompleted":false,"isDeleted":false,` + place + `}`, SkipParent},
		{"title of a wrong type", `{"id":1,"title":5,"isCompleted":false,"isDeleted":false,` + place + `}`, SkipFieldType},
		{"description of a wrong type", `{"id":1,"description":[],"isCompleted":false,"isDeleted":false,` + place + `}`, SkipFieldType},
		{"updatedAt of a wrong type", `{"id":1,"updatedAt":7,"isCompleted":false,"isDeleted":false,` + place + `}`, SkipFieldType},
	} {
		if _, _, skip := task(t, c.body, 5); skip != c.skip {
			t.Errorf("%s: skip %q, want %q", c.name, skip, c.skip)
		}
	}
}

func TestParseTask_ZeroOneAreBooleansNullParentIsNoParentAndUnknownFieldsAreIgnored(t *testing.T) {
	got, placed, skip := task(t, `{"id":7,"parentId":null,"title":"T","description":null,"isCompleted":1,"isDeleted":0,
		"updatedAt":"2026-03-04T05:06:07.5+03:00","boardId":5,"boardColumnId":50,
		"tags":[1,2],"subTasks":[{"id":99}],"assignees":"x","customFields":{"a":1}}`, 5)
	if skip != "" || !placed {
		t.Fatalf("skip %q placed %v", skip, placed)
	}
	if got.ID != 7 || got.ParentID != 0 || got.Title != "T" || got.Description != "" || !got.Completed || got.Deleted || got.ColumnID != 50 {
		t.Fatalf("task = %+v", got)
	}
	want := time.Date(2026, 3, 4, 2, 6, 7, 500000000, time.UTC)
	if !got.UpdatedAt.Equal(want) {
		t.Fatalf("updatedAt = %v, want %v", got.UpdatedAt, want)
	}
}

func TestParseTask_UnparsableTimeIsUnknownNotAnError(t *testing.T) {
	got, _, skip := task(t, `{"id":7,"updatedAt":"yesterday","isCompleted":false,"isDeleted":false,"boardId":5,"boardColumnId":50}`, 5)
	if skip != "" || !got.UpdatedAt.IsZero() {
		t.Fatalf("skip %q, updatedAt %v", skip, got.UpdatedAt)
	}
}

func TestParseLists_InvalidIdentifierIsAContractViolationOfTheWholeList(t *testing.T) {
	projects := func(o map[string]json.RawMessage) error { _, err := parseProjects(o); return err }
	boards := func(o map[string]json.RawMessage) error { _, err := parseBoards(o, 1); return err }
	columns := func(o map[string]json.RawMessage) error { _, err := parseColumns(o, 1); return err }
	for _, c := range []struct {
		name, body string
		parse      func(map[string]json.RawMessage) error
	}{
		{"project id too big", `{"success":true,"projects":[{"id":1,"name":"a"},{"id":9007199254740993,"name":"b"}]}`, projects},
		{"project id fractional", `{"success":true,"projects":[{"id":1.5,"name":"a"}]}`, projects},
		{"board id string", `{"success":true,"boards":[{"id":"3","name":"a"}]}`, boards},
		{"board projectId zero", `{"success":true,"boards":[{"id":3,"projectId":0}]}`, boards},
		{"column id zero", `{"success":true,"boardColumns":[{"id":0,"name":"a"}]}`, columns},
		{"projects hasMore true", `{"success":true,"projects":[],"hasMore":true}`, projects},
		{"boards hasMore true", `{"success":true,"boards":[],"hasMore":true}`, boards},
		{"columns key missing", `{"success":true}`, columns},
		{"projects not a list", `{"success":true,"projects":{}}`, projects},
	} {
		obj, err := parseObject([]byte(c.body))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if err := c.parse(obj); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}

func TestParseProjects_EmptyNameBecomesProjectAndIdAndOrderIsKept(t *testing.T) {
	obj, _ := parseObject([]byte(`{"success":true,"projects":[{"id":9,"name":"Zed","title":"other"},{"id":3,"name":""},{"id":5}],"hasMore":false}`))
	got, err := parseProjects(obj)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Name != "Zed" || got[1].Name != "project 3" || got[2].Name != "project 5" || got[0].ID != 9 || got[2].ID != 5 {
		t.Fatalf("projects = %+v", got)
	}
}

func TestParseWorkspace_IdMayBeAStringOrANumber(t *testing.T) {
	for _, body := range []string{`{"workspace":{"id":"773","title":"W"}}`, `{"workspace":{"id":773,"title":"W"}}`} {
		obj, _ := parseObject([]byte(body))
		ws, err := parseWorkspace(obj)
		if err != nil || ws.ID != "773" || ws.Title != "W" {
			t.Errorf("%s: %+v, %v", body, ws, err)
		}
	}
	for _, body := range []string{`{}`, `{"workspace":null}`, `{"workspace":{"id":1.5}}`, `{"workspace":{"id":"1","title":3}}`} {
		obj, _ := parseObject([]byte(body))
		if _, err := parseWorkspace(obj); err == nil {
			t.Errorf("%s: accepted", body)
		}
	}
}

func TestParseRetryAfter_NamesOnlyAPositiveHintWithinThirtyOneDays(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	future := now.Add(90 * time.Second).UTC().Format(http.TimeFormat)
	past := now.Add(-time.Minute).UTC().Format(http.TimeFormat)
	far := now.Add(32 * 24 * time.Hour).UTC().Format(http.TimeFormat)
	for _, c := range []struct {
		value string
		want  time.Duration
	}{
		{"120", 120 * time.Second},
		{" 7 ", 7 * time.Second},
		{"2678400", 31 * 24 * time.Hour}, // exactly 31 days
		{"2678401", 0},                   // over 31 days
		{"0", 0}, {"-5", 0}, {"1.5", 0}, {"abc", 0}, {"", 0}, {"99999999999999999999", 0},
		{future, 90 * time.Second},
		{past, 0},
		{far, 0},
	} {
		if got := parseRetryAfter(c.value, now); got != c.want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", c.value, got, c.want)
		}
	}
}

func TestStatusError_ClassFollowsTheStatusAndTheKindOfCall(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		status int
		write  bool
		want   Class
	}{
		{200, false, ""}, {204, true, ""},
		{401, false, ClassTokenRejected}, {401, true, ClassTokenRejected},
		{403, false, ClassForbidden}, {403, true, ClassForbidden},
		{429, false, ClassRateLimited}, {429, true, ClassRateLimited},
		{408, false, ClassUnavailable}, {500, false, ClassUnavailable}, {503, true, ClassUnavailable},
		{404, false, ClassNotFound}, {404, true, ClassWriteUnconfirmed},
		{422, false, ClassRequestRejected}, {422, true, ClassWriteUnconfirmed},
		{400, false, ClassRequestRejected}, {409, true, ClassWriteUnconfirmed},
		{301, false, ClassContractViolation}, {302, true, ClassWriteUnconfirmed},
	} {
		e := StatusError(c.write, "GET /x", c.status, "", now)
		if c.want == "" {
			if e != nil {
				t.Errorf("status %d: error %v for a 2xx", c.status, e)
			}
			continue
		}
		if e == nil || e.Class != c.want || e.Status != c.status || e.Call != "GET /x" {
			t.Errorf("status %d write=%v: %+v, want class %s", c.status, c.write, e, c.want)
		}
	}
	if e := StatusError(false, "GET /x", 408, "30", now); e.RetryAfter != 0 {
		t.Errorf("a 408 carries a hint: %v", e.RetryAfter)
	}
	if e := StatusError(false, "GET /x", 502, "30", now); e.RetryAfter != 30*time.Second {
		t.Errorf("a 5xx lost its hint: %v", e.RetryAfter)
	}
}

func TestParseBaseURL_DefaultOverrideAndRefusals(t *testing.T) {
	u, override, err := ParseBaseURL("")
	if err != nil || override || u.String() != DefaultBaseURL {
		t.Fatalf("default: %v %v %v", u, override, err)
	}
	if _, override, err = ParseBaseURL("   "); err != nil || override {
		t.Fatalf("blank is not an override: %v %v", override, err)
	}
	for _, c := range []struct{ in, want string }{
		{"https://weeek.internal.example/public/v1/", "https://weeek.internal.example/public/v1"},
		{"https://mirror.example", "https://mirror.example"},
		{"http://127.0.0.1:8080/public/v1", "http://127.0.0.1:8080/public/v1"},
		{"http://localhost:9/x//", "http://localhost:9/x"},
		{"http://[::1]:7/p", "http://[::1]:7/p"},
		{"HTTPS://Mirror.Example/a", "https://Mirror.Example/a"},
	} {
		u, override, err := ParseBaseURL(c.in)
		if err != nil || !override || u.String() != c.want {
			t.Errorf("%q: %v %v %v, want %s", c.in, u, override, err, c.want)
		}
	}
	for _, bad := range []string{
		"http://api.weeek.net/public/v1", // http outside loopback
		"http://10.0.0.1/x",
		"ftp://mirror.example", "mirror.example", "/public/v1", "https://", "https:///x",
		"https://user@mirror.example", "https://user:pw@mirror.example",
		"https://mirror.example/x?a=1", "https://mirror.example/x?", "https://mirror.example/x#f",
		"https:opaque", "not a url",
	} {
		if _, _, err := ParseBaseURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		} else if !strings.Contains(err.Error(), EnvAPIURL) {
			t.Errorf("%q: the refusal does not name the variable: %v", bad, err)
		}
	}
}

func TestParseTimeout_BoundsAreOneAndSixHundredAndRubbishIsRefused(t *testing.T) {
	for _, c := range []struct {
		in  string
		d   time.Duration
		set bool
		ok  bool
	}{
		{"", 0, false, true}, {"  ", 0, false, true},
		{"1", time.Second, true, true}, {"600", 600 * time.Second, true, true}, {" 45 ", 45 * time.Second, true, true},
		{"0", 0, true, false}, {"601", 0, true, false}, {"-1", 0, true, false}, {"abc", 0, true, false},
		{"1.5", 0, true, false}, {"1e2", 0, true, false}, {"+5", 0, true, false}, {"99999999999", 0, true, false},
	} {
		d, set, err := ParseTimeout(c.in)
		if (err == nil) != c.ok || set != c.set || (c.ok && d != c.d) {
			t.Errorf("ParseTimeout(%q) = %v, %v, %v; want %v, %v, ok=%v", c.in, d, set, err, c.d, c.set, c.ok)
		}
		if err != nil && !strings.Contains(err.Error(), EnvRequestTimeout) {
			t.Errorf("ParseTimeout(%q): the refusal does not name the variable: %v", c.in, err)
		}
	}
}

func TestCleanDetail_CutsToTwoHundredAndRemovesControlCharacters(t *testing.T) {
	got := cleanDetail("a\x00b\nc\x1b[31md" + strings.Repeat("x", 500))
	if strings.ContainsAny(got, "\x00\n\x1b") {
		t.Fatalf("control characters left: %q", got)
	}
	if n := len([]rune(got)); n > 200 {
		t.Fatalf("detail has %d characters", n)
	}
	if !strings.HasPrefix(got, "a b c [31md") {
		t.Fatalf("detail = %q", got)
	}
}
