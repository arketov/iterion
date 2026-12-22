package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Wrappers that fail one seam (testing spec, "Подмены хранилищ"): the store of
// the bindings, the secrets, the native board.

type failStore struct {
	binding.Store
	err error
}

func (f failStore) Get(context.Context, string) (binding.Binding, error) {
	return binding.Binding{}, f.err
}

func (f failStore) Delete(context.Context, string) error { return f.err }

type failSecrets struct {
	token.Store
	getErr, deleteErr error
}

func (f failSecrets) Get(ctx context.Context, id string) (secrets.GenericSecret, error) {
	if f.getErr != nil {
		return secrets.GenericSecret{}, f.getErr
	}
	return f.Store.Get(ctx, id)
}

func (f failSecrets) Delete(ctx context.Context, id string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	return f.Store.Delete(ctx, id)
}

type failBoard struct {
	native.BoardStore
	listErr, boardErr error
}

func (f failBoard) List(filter native.ListFilter) ([]*native.Issue, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.BoardStore.List(filter)
}

func (f failBoard) Board() (*native.Board, error) {
	if f.boardErr != nil {
		return nil, f.boardErr
	}
	return f.BoardStore.Board()
}

// noTokenIn fails the test when any of the replies carries the token in a form
// the masking knows. The control proves the scanner finds it.
func (r *rig) noTokenIn(replies ...reply) {
	r.t.Helper()
	if !weeektest.ContainsToken("x "+r.tok+" y", r.tok) {
		r.t.Fatal("the scanner does not find a token it was given")
	}
	for _, rp := range replies {
		if weeektest.ContainsToken(rp.Body, r.tok) || weeektest.ContainsToken(strings.Join(rp.Header.Values("Retry-After"), ""), r.tok) {
			r.t.Fatalf("the token is in an answer: %s", rp.Body)
		}
	}
	for _, l := range r.lines() {
		for k, v := range l.Meta {
			if s, ok := v.(string); ok && weeektest.ContainsToken(s, r.tok) {
				r.t.Fatalf("the token is in the audit meta %s", k)
			}
		}
	}
}

func str(m map[string]any, keys ...string) any {
	var cur any = m
	for _, k := range keys {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[k]
	}
	return cur
}

// ФТ-2.2: the whole scenario "token → project → board → map → enable" on the
// real handlers, as the screen drives it, with no CLI and no hand-made request.
// ФТ-3.1: with a working token the projects, the boards and the columns of the
// workspace are there. The token is in no answer.
func TestSequence_TokenListsBindEnable_OnTheRealHandlers(t *testing.T) {
	r := newRig(t, true)
	var all []reply
	note := func(rp reply) reply { all = append(all, rp); return rp }

	// R1 before anything: a 200 that says "nothing is set".
	rp := note(r.do("GET", r.base(), ""))
	if rp.Status != 200 {
		t.Fatalf("R1: %d %s", rp.Status, rp.Body)
	}
	doc := rp.json(t)
	if doc["token_set"] != false || doc["binding"] != nil {
		t.Fatalf("R1 with nothing set: %s", rp.Body)
	}
	// The lists need the saved token.
	if rp := note(r.do("GET", r.base()+"/projects", "")); rp.Status != 409 || rp.code(t) != "token_not_set" {
		t.Fatalf("R3 without a token: %d %s", rp.Status, rp.Body)
	}

	// R2.
	rp = note(r.putToken(r.tok))
	if rp.Status != 200 || rp.json(t)["token_set"] != true || rp.json(t)["binding"] != nil {
		t.Fatalf("R2: %d %s", rp.Status, rp.Body)
	}

	// R3, R4, R5.
	rp = note(r.do("GET", r.base()+"/projects", ""))
	if rp.Status != 200 || !strings.Contains(rp.Body, `{"id":10,"name":"Разработка"}`) {
		t.Fatalf("R3: %d %s", rp.Status, rp.Body)
	}
	rp = note(r.do("GET", r.base()+"/boards?project_id=10", ""))
	if rp.Status != 200 || !strings.Contains(rp.Body, `{"id":20,"name":"Спринт","project_id":10,"is_private":false}`) {
		t.Fatalf("R4: %d %s", rp.Status, rp.Body)
	}
	rp = note(r.do("GET", r.base()+"/columns?board_id=20", ""))
	if rp.Status != 200 || !strings.Contains(rp.Body, `{"id":100,"name":"Todo","board_id":20}`) {
		t.Fatalf("R5: %d %s", rp.Status, rp.Body)
	}

	// R6: created disabled, the names recorded from the reads of the check.
	before := r.requests()
	rp = note(r.bind(settingsBody))
	if rp.Status != 201 {
		t.Fatalf("R6: %d %s", rp.Status, rp.Body)
	}
	if n := r.requests() - before; n != 3 {
		t.Fatalf("the check of R6 made %d reads of WEEEK, want 3 (projects, boards, columns)", n)
	}
	b := rp.json(t)["binding"].(map[string]any)
	if b["health"] != "disabled" || b["enabled"] != false || b["project_name"] != "Разработка" || b["board_name"] != "Спринт" ||
		b["interval_seconds"] != float64(120) || b["entry_state"] != "inbox" || b["cards_with_conflict"] != float64(0) {
		t.Fatalf("R6 document: %s", rp.Body)
	}
	if _, has := b["last_pass"]; has {
		t.Fatalf("a new binding has no last_pass: %s", rp.Body)
	}
	if !strings.Contains(rp.Body, `"column_name":"Todo"`) {
		t.Fatalf("the names of the columns are not recorded: %s", rp.Body)
	}

	// R8: enabled, waiting for the first pass; WEEEK is not asked.
	before = r.requests()
	rp = note(r.do("POST", r.base()+"/enable", ""))
	if rp.Status != 200 {
		t.Fatalf("R8: %d %s", rp.Status, rp.Body)
	}
	if n := r.requests() - before; n != 0 {
		t.Fatalf("R8 made %d requests to WEEEK", n)
	}
	b = rp.json(t)["binding"].(map[string]any)
	if b["enabled"] != true || b["health"] != "waiting" {
		t.Fatalf("R8 document: %s", rp.Body)
	}

	// R1 agrees with what R8 answered.
	rp = note(r.do("GET", r.base(), ""))
	if rp.json(t)["binding"].(map[string]any)["health"] != "waiting" {
		t.Fatalf("R1 after R8: %s", rp.Body)
	}
	r.noTokenIn(all...)
	want := []string{"weeek.token.saved", "weeek.binding.created", "weeek.binding.enabled"}
	if got := r.actions(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("audit actions %v, want %v", got, want)
	}
}

// ФТ-2.2: a second binding for the team is refused with an explicit error, and
// nothing is read from WEEEK for it.
func TestR6_ASecondBindingIsRefusedBeforeAnyRead(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	if rp := r.bind(settingsBody); rp.Status != 201 {
		t.Fatalf("first: %d %s", rp.Status, rp.Body)
	}
	before := r.requests()
	rp := r.bind(settingsBody)
	if rp.Status != 409 || rp.code(t) != "binding_exists" ||
		rp.json(t)["error"] != "this team already has a WEEEK binding; change it instead of creating another one" {
		t.Fatalf("second: %d %s", rp.Status, rp.Body)
	}
	if r.requests() != before {
		t.Fatal("the refused creation read WEEEK")
	}
	if got := r.actions(); len(got) != 2 { // the token and the one creation
		t.Fatalf("audit %v: a refused creation writes none", got)
	}
}

// ФТ-12.1 and ФТ-12.2: an interval of 30 seconds is refused; without one it is
// two minutes; an explicit 0 is neither "off" nor "not set".
func TestR6_TheIntervalDefaultAndTheFloor(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()

	rp := r.bind(`{"project_id":10,"board_id":20,"interval_seconds":30}`)
	if rp.Status != 400 || rp.code(t) != "validation_failed" {
		t.Fatalf("30 s: %d %s", rp.Status, rp.Body)
	}
	if v := rp.json(t)["violations"].([]any)[0].(map[string]any); v["code"] != "interval_too_short" ||
		v["field"] != "interval_seconds" || !strings.Contains(v["message"].(string), "30") || !strings.Contains(v["message"].(string), "60") {
		t.Fatalf("violation: %v", v)
	}
	rp = r.bind(`{"project_id":10,"board_id":20,"interval_seconds":0}`)
	if rp.Status != 400 || !strings.Contains(rp.Body, `"interval_too_short"`) {
		t.Fatalf("an explicit 0 must be refused as too short: %d %s", rp.Status, rp.Body)
	}
	if _, err := r.bindings.Get(bg, r.key()); !errors.Is(err, binding.ErrNotFound) {
		t.Fatalf("a refused request wrote a binding: %v", err)
	}

	for name, body := range map[string]string{
		"absent": `{"project_id":10,"board_id":20}`,
		"null":   `{"project_id":10,"board_id":20,"interval_seconds":null}`,
	} {
		r2 := newRig(t, true)
		r2.saveToken()
		rp := r2.bind(body)
		if rp.Status != 201 || rp.json(t)["binding"].(map[string]any)["interval_seconds"] != float64(120) {
			t.Fatalf("%s interval: %d %s", name, rp.Status, rp.Body)
		}
	}
}

// The body is read strictly: an unknown field is refused and named.
func TestRequestBodies_AreStrict(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	before := r.requests()
	for name, c := range map[string]struct{ body, want string }{
		"an unknown field":        {`{"project_id":10,"board_id":20,"colour":"red"}`, `"colour"`},
		"a name of the project":   {`{"project_id":10,"board_id":20,"project_name":"x"}`, `"project_name"`},
		"enabled is not a field":  {`{"project_id":10,"board_id":20,"enabled":true}`, `"enabled"`},
		"a string id":             {`{"project_id":"10","board_id":20}`, `"project_id"`},
		"a fractional id":         {`{"project_id":10.5,"board_id":20}`, `"project_id"`},
		"a name in a map row":     {`{"project_id":10,"board_id":20,"mapping":[{"state":"done","column_id":101,"column_name":"x"}]}`, `"column_name"`},
		"a missing project":       {`{"board_id":20}`, "project_id is required"},
		"a null board":            {`{"project_id":10,"board_id":null}`, "board_id is required"},
		"an empty body":           {``, "the body is empty"},
		"not JSON":                {`{"project_id":`, "not valid JSON"},
		"a second value":          {`{"project_id":10,"board_id":20}{}`, "after the JSON body"},
		"an array":                {`[]`, "wrong type"},
		"an id past the integers": {`{"project_id":99999999999999999999,"board_id":20}`, "wrong type"},
	} {
		rp := r.bind(c.body)
		if rp.Status != 400 || rp.code(t) != "invalid_request" || !strings.Contains(rp.json(t)["error"].(string), c.want) {
			t.Errorf("%s: %d %s (want invalid_request naming %q)", name, rp.Status, rp.Body, c.want)
		}
		if !strings.HasPrefix(rp.json(t)["error"].(string), "invalid request: ") {
			t.Errorf("%s: the text is %q", name, rp.json(t)["error"])
		}
	}
	if r.requests() != before {
		t.Fatal("a refused body read WEEEK")
	}
	// An explicit null of an optional field is the field absent.
	rp := r.bind(`{"project_id":10,"board_id":20,"mapping":null,"entry_state":null,"interval_seconds":null}`)
	if rp.Status != 201 {
		t.Fatalf("nulls of optional fields: %d %s", rp.Status, rp.Body)
	}
}

// The first layer lists every violation at once, in the order of the record,
// before any read: no token is needed and nothing is asked of WEEEK.
func TestR6_TheFirstLayerListsEveryViolationAndReadsNothing(t *testing.T) {
	r := newRig(t, true)
	body := `{"project_id":0,"board_id":-3,"interval_seconds":999999999,
	 "mapping":[{"state":"","column_id":5},{"state":"a","column_id":7},{"state":"a","column_id":7},{"state":"b","column_id":0}]}`
	rp := r.bind(body)
	if rp.Status != 400 || rp.code(t) != "validation_failed" {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	var codes []string
	for _, v := range rp.json(t)["violations"].([]any) {
		codes = append(codes, v.(map[string]any)["code"].(string))
	}
	want := []string{"project_id_invalid", "board_id_invalid", "interval_too_long", "mapping_state_empty", "state_duplicated", "column_duplicated", "mapping_column_invalid"}
	if strings.Join(codes, ",") != strings.Join(want, ",") {
		t.Fatalf("violations %v, want %v", codes, want)
	}
	if !strings.HasPrefix(rp.json(t)["error"].(string), "the settings are invalid: 7 violations") {
		t.Fatalf("text: %v", rp.json(t)["error"])
	}
	if r.requests() != 0 {
		t.Fatal("the first layer read WEEEK")
	}
}

// The second layer checks what is new against WEEEK and the native board and
// lists the violations together; a WEEEK failure is an error, not a violation.
func TestR6_TheSecondLayerFindsWhatIsNotThere(t *testing.T) {
	r := newRig(t, true)

	// No token: one error of the catalog, not an item of a list.
	if rp := r.bind(settingsBody); rp.Status != 409 || rp.code(t) != "token_not_set" {
		t.Fatalf("no token: %d %s", rp.Status, rp.Body)
	}
	r.saveToken()

	violations := func(rp reply) []string {
		t.Helper()
		if rp.Status != 400 || rp.code(t) != "validation_failed" {
			t.Fatalf("%d %s", rp.Status, rp.Body)
		}
		var out []string
		for _, v := range rp.json(t)["violations"].([]any) {
			m := v.(map[string]any)
			out = append(out, m["code"].(string)+"@"+m["field"].(string))
		}
		return out
	}
	join := func(v []string) string { return strings.Join(v, " ") }

	if got := join(violations(r.bind(`{"project_id":999,"board_id":20}`))); got != "project_not_found@project_id" {
		t.Fatalf("a project that is not there: %s", got)
	}
	if got := join(violations(r.bind(`{"project_id":10,"board_id":21}`))); got != "board_not_in_project@board_id" {
		t.Fatalf("a board of another project: %s", got)
	}
	got := violations(r.bind(`{"project_id":10,"board_id":20,"entry_state":"nowhere","mapping":[
	  {"state":"backlog","column_id":100},{"state":"done","column_id":555},{"state":"made_up","column_id":101}]}`))
	if join(got) != "column_not_on_board@mapping[1].column_id state_not_on_board@mapping[2].state state_not_on_board@entry_state" {
		t.Fatalf("columns and states: %v", got)
	}
	// Nothing was written by any of them.
	if _, err := r.bindings.Get(bg, r.key()); !errors.Is(err, binding.ErrNotFound) {
		t.Fatalf("a refused creation wrote a binding: %v", err)
	}

	// WEEEK refusing the token while the check reads is an error, not a violation.
	r.world.RevokeToken(r.tok)
	if rp := r.bind(settingsBody); rp.Status != 422 || rp.code(t) != "token_rejected" {
		t.Fatalf("a revoked token: %d %s", rp.Status, rp.Body)
	}
}

// A state that was not verified never enters the map: without the native board
// the settings that need it are refused with a 503.
func TestR6_ANativeBoardThatCannotBeReadRefusesTheSettings(t *testing.T) {
	for name, set := range map[string]func(*rig){
		"no board":           func(r *rig) { r.noBoard = true },
		"a board that fails": func(r *rig) { r.boardOverride = failBoard{BoardStore: r.board, boardErr: errors.New("disk")} },
	} {
		r := newRig(t, true)
		r.saveToken()
		set(r)
		r.mount()
		rp := r.bind(settingsBody)
		m := rp.json(t)
		if rp.Status != 503 || m["error_code"] != "native_board_unavailable" || m["retryable"] != true || m["error"] != "internal server error" {
			t.Fatalf("%s: %d %s", name, rp.Status, rp.Body)
		}
		if _, err := r.bindings.Get(bg, r.key()); !errors.Is(err, binding.ErrNotFound) {
			t.Fatalf("%s: nothing may be written: %v", name, err)
		}
	}
}

// R7 replaces the settings whole and asks WEEEK and the native board only for
// what changed.
func TestR7_ReadsOnlyWhatChanged(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	if rp := r.bind(settingsBody); rp.Status != 201 {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	paths := func(from int) []string {
		var out []string
		for _, e := range r.world.Log()[from:] {
			out = append(out, e.Path)
		}
		return out
	}
	put := func(body string) reply {
		t.Helper()
		rp := r.do("PUT", r.base(), body)
		if rp.Status != 200 {
			t.Fatalf("R7 %s: %d %s", body, rp.Status, rp.Body)
		}
		return rp
	}

	// Only the order of the rows and the interval: no read at all.
	mark := r.requests()
	rp := put(`{"project_id":10,"board_id":20,"interval_seconds":300,"mapping":[{"state":"done","column_id":101},{"state":"backlog","column_id":100}]}`)
	if got := paths(mark); len(got) != 0 {
		t.Fatalf("a reorder and a new interval read WEEEK: %v", got)
	}
	b := rp.json(t)["binding"].(map[string]any)
	if b["interval_seconds"] != float64(300) || b["mapping"].([]any)[0].(map[string]any)["state"] != "done" {
		t.Fatalf("not replaced: %s", rp.Body)
	}
	// The names of the rows that stayed are kept.
	if !strings.Contains(rp.Body, `"column_name":"Finished"`) {
		t.Fatalf("a row that stayed lost its name: %s", rp.Body)
	}

	// A new row: the columns of the board are read, nothing else.
	mark = r.requests()
	rp = put(`{"project_id":10,"board_id":20,"interval_seconds":300,"mapping":[{"state":"done","column_id":101},{"state":"backlog","column_id":100},{"state":"review","column_id":102}]}`)
	if got := paths(mark); strings.Join(got, " ") != "/tm/board-columns" {
		t.Fatalf("a new row read %v, want the columns of the board only", got)
	}
	if !strings.Contains(rp.Body, `"column_name":"Review"`) {
		t.Fatalf("the name of the new column is not recorded: %s", rp.Body)
	}
	// A row that is new and wrong is refused as a list, and nothing changes.
	rp = r.do("PUT", r.base(), `{"project_id":10,"board_id":20,"mapping":[{"state":"done","column_id":999}]}`)
	if rp.Status != 400 || !strings.Contains(rp.Body, "column_not_on_board") {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	if got := len(r.binding().Mapping); got != 3 {
		t.Fatalf("a refused replacement changed the map: %d rows", got)
	}
}

// Replacing is not merging: a missing field takes its default.
func TestR7_ReplacesWholeAndAMissingFieldTakesItsDefault(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	if rp := r.bind(`{"project_id":10,"board_id":20,"interval_seconds":600,"entry_state":"backlog","mapping":[{"state":"done","column_id":101}]}`); rp.Status != 201 {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	rp := r.do("PUT", r.base(), `{"project_id":10,"board_id":20}`)
	if rp.Status != 200 {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	b := rp.json(t)["binding"].(map[string]any)
	if b["interval_seconds"] != float64(120) || b["entry_state"] != "inbox" || len(b["mapping"].([]any)) != 0 {
		t.Fatalf("a missing field kept the old value: %s", rp.Body)
	}
}

// R7 without a binding is the coded 404, and a change of the address starts the
// history of the new board; the project name is kept when only the board moves.
func TestR7_ANewBoardStartsItsHistoryAndKeepsWhatDidNotChange(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	if rp := r.do("PUT", r.base(), settingsBody); rp.Status != 404 || rp.code(t) != "binding_not_found" ||
		rp.json(t)["error"] != "no WEEEK binding for this team" {
		t.Fatalf("no binding: %d %s", rp.Status, rp.Body)
	}
	if rp := r.bind(settingsBody); rp.Status != 201 {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	r.do("POST", r.base()+"/enable", "")
	r.pass(binding.OutcomeOK, func(res *binding.Result) { res.LastPass.Counters.Created = 4 })
	if r.binding().LastPass == nil {
		t.Fatal("setup: no result")
	}

	// Another board of the same project.
	mark := r.requests()
	rp := r.do("PUT", r.base(), `{"project_id":10,"board_id":22,"mapping":[{"state":"ready","column_id":120}]}`)
	if rp.Status != 200 {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	var seen []string
	for _, e := range r.world.Log()[mark:] {
		seen = append(seen, e.Path)
	}
	if strings.Join(seen, " ") != "/tm/boards /tm/board-columns" {
		t.Fatalf("a change of the board read %v", seen)
	}
	b := rp.json(t)["binding"].(map[string]any)
	if b["project_name"] != "Разработка" || b["board_name"] != "Second board" || b["enabled"] != true {
		t.Fatalf("names or flag: %s", rp.Body)
	}
	if _, has := b["last_pass"]; has || b["health"] != "waiting" {
		t.Fatalf("the history of the old board stayed: %s", rp.Body)
	}
	last := r.lines()[len(r.lines())-1]
	if last.Action != "weeek.binding.updated" || last.Meta["address_changed"] != true || last.Meta["mapping_rows"] != 1 {
		t.Fatalf("audit %+v", last)
	}
}

// ФТ-11.3: a suspended binding is read, its settings may be changed without
// lifting the suspension, and enabling resumes it.
func TestSuspended_R1ShowsItR7KeepsItAndR8Resumes(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	r.bind(settingsBody)
	r.do("POST", r.base()+"/enable", "")
	r.suspend(binding.SuspendedBoardUnavailable)

	rp := r.do("GET", r.base(), "")
	b := rp.json(t)["binding"].(map[string]any)
	if b["health"] != "suspended" || str(b, "suspended", "reason") != "board_unavailable" {
		t.Fatalf("R1: %s", rp.Body)
	}
	rp = r.do("PUT", r.base(), settingsBody)
	b = rp.json(t)["binding"].(map[string]any)
	if rp.Status != 200 || b["health"] != "suspended" {
		t.Fatalf("R7 must not lift the suspension: %d %s", rp.Status, rp.Body)
	}
	rp = r.do("POST", r.base()+"/enable", "")
	b = rp.json(t)["binding"].(map[string]any)
	if rp.Status != 200 || b["health"] != "waiting" {
		t.Fatalf("R8: %d %s", rp.Status, rp.Body)
	}
	if _, has := b["suspended"]; has {
		t.Fatalf("the suspension stayed: %s", rp.Body)
	}
	last := r.lines()[len(r.lines())-1]
	if last.Action != "weeek.binding.enabled" || last.Meta["was"] != "suspended" || last.Meta["reason"] != "board_unavailable" {
		t.Fatalf("audit %+v", last)
	}
}

// ФТ-1.2 and the idempotence of R8 and R9: repeating changes nothing and writes
// no second line; enabling an enabled binding keeps its streak; disabling keeps
// the history and the cards.
func TestR8R9_AreIdempotentAndDisableKeepsTheCards(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	for _, p := range []string{"/enable", "/disable"} {
		if rp := r.do("POST", r.base()+p, ""); rp.Status != 404 || rp.code(t) != "binding_not_found" {
			t.Fatalf("%s without a binding: %d %s", p, rp.Status, rp.Body)
		}
	}
	r.bind(settingsBody)
	card, err := r.board.Create(native.Issue{Title: "from WEEEK", State: "ready", BoardLink: &native.BoardLink{Kind: "weeek", BoardID: boardA, TaskID: 5001, State: "ready"}})
	if err != nil {
		t.Fatal(err)
	}

	r.do("POST", r.base()+"/enable", "")
	r.do("POST", r.base()+"/enable", "")
	if got := strings.Count(strings.Join(r.actions(), " "), "weeek.binding.enabled"); got != 1 {
		t.Fatalf("a repeated enable wrote %d lines", got)
	}
	// An error pass: the streak grows; a repeated enable does not reset it.
	r.pass(binding.OutcomeError, func(res *binding.Result) {
		res.Error = &binding.LastError{Class: "weeek_unavailable", Message: "WEEEK is unavailable", At: r.clock.Now()}
	})
	rp := r.do("POST", r.base()+"/enable", "")
	if rp.json(t)["binding"].(map[string]any)["failure_streak"] != float64(1) {
		t.Fatalf("R8 on an enabled binding reset the streak: %s", rp.Body)
	}

	rp = r.do("POST", r.base()+"/disable", "")
	b := rp.json(t)["binding"].(map[string]any)
	if rp.Status != 200 || b["health"] != "disabled" || b["failure_streak"] != float64(0) {
		t.Fatalf("R9: %d %s", rp.Status, rp.Body)
	}
	if str(b, "last_error", "class") != "weeek_unavailable" || b["last_pass"] == nil {
		t.Fatalf("the history must stay: %s", rp.Body)
	}
	r.do("POST", r.base()+"/disable", "")
	if got := strings.Count(strings.Join(r.actions(), " "), "weeek.binding.disabled"); got != 1 {
		t.Fatalf("a repeated disable wrote %d lines", got)
	}
	// The card and its link are where they were.
	got, err := r.board.Get(card.ID)
	if err != nil || got.BoardLink == nil || got.BoardLink.TaskID != 5001 {
		t.Fatalf("the card after the disable: %+v %v", got, err)
	}
	// Enabling again: the next tick takes it at once.
	rp = r.do("POST", r.base()+"/enable", "")
	if rp.json(t)["binding"].(map[string]any)["health"] != "waiting" {
		t.Fatalf("%s", rp.Body)
	}
}

// R10: the token first, then the binding; 204 whenever neither is left, and
// repeating it is harmless; the cards and the links stay.
func TestR10_DeletesTheTokenThenTheBindingAndIsHarmlessToRepeat(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	r.bind(settingsBody)
	card, _ := r.board.Create(native.Issue{Title: "linked", State: "ready", BoardLink: &native.BoardLink{Kind: "weeek", BoardID: boardA, TaskID: 1, State: "ready"}})

	rp := r.do("DELETE", r.base(), "")
	if rp.Status != 204 || rp.Body != "" {
		t.Fatalf("R10: %d %q", rp.Status, rp.Body)
	}
	doc := r.do("GET", r.base(), "").json(t)
	if doc["token_set"] != false || doc["binding"] != nil {
		t.Fatalf("after R10: %v", doc)
	}
	if c, err := r.board.Get(card.ID); err != nil || c.BoardLink == nil {
		t.Fatalf("R10 touched the card: %+v %v", c, err)
	}
	if got := strings.Join(r.actions()[2:], ","); got != "weeek.token.deleted,weeek.binding.deleted" {
		t.Fatalf("audit %s", got)
	}
	// Repeated: 204, no new line.
	n := len(r.lines())
	if rp := r.do("DELETE", r.base(), ""); rp.Status != 204 || len(r.lines()) != n {
		t.Fatalf("repeat: %d, %d new lines", rp.Status, len(r.lines())-n)
	}
	// A token with no binding (the setup was abandoned): only the token goes.
	r.saveToken()
	n = len(r.lines())
	if rp := r.do("DELETE", r.base(), ""); rp.Status != 204 {
		t.Fatalf("token only: %d", rp.Status)
	}
	if got := r.actions()[n:]; len(got) != 1 || got[0] != "weeek.token.deleted" {
		t.Fatalf("token only: audit %v", got)
	}
}

// The order of R10: a failure to delete the token leaves the binding, never a
// token with no owner.
func TestR10_ATokenThatCannotBeDeletedLeavesTheBinding(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	r.bind(settingsBody)
	r.secretsOverride = failSecrets{Store: r.secrets, deleteErr: errors.New("mongo down")}
	r.mount()
	rp := r.do("DELETE", r.base(), "")
	if rp.Status != 503 || rp.code(t) != "secrets_unavailable" {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	if _, err := r.bindings.Get(bg, r.key()); err != nil {
		t.Fatalf("the binding went with a token that stayed: %v", err)
	}
	r.noTokenIn(rp)
}

// R2: a refusal of the form, of WEEEK or of the secret store writes nothing and
// keeps the previous token; each failure is distinguishable and the token is in
// none of them (ФТ-3.1, ФТ-3.2, ФТ-14.1).
func TestR2_EachRefusalIsDistinctAndWritesNothing(t *testing.T) {
	type tc struct {
		name   string
		setup  func(*rig)
		body   string
		status int
		code   string
		retry  string
	}
	cases := []tc{
		{name: "a form refusal names the position, not the value", body: `{"token":"has space"}`, status: 400, code: "token_shape_invalid"},
		{name: "not accepted by WEEEK", body: `{"token":"wkt_not_a_token"}`, status: 422, code: "token_rejected"},
		{name: "no access", setup: func(r *rig) { r.world.AddRule(weeektest.Rule{Path: "/ws", Action: weeektest.Respond(403, "")}) },
			status: 422, code: "weeek_forbidden"},
		{name: "a rate limit with the hint", setup: func(r *rig) {
			r.world.AddRule(weeektest.Rule{Path: "/ws", Action: weeektest.Respond(429, "", "Retry-After", "7")})
		}, status: 429, code: "weeek_rate_limited", retry: "7"},
		{name: "WEEEK is down", setup: func(r *rig) { r.world.AddRule(weeektest.Rule{Path: "/ws", Action: weeektest.Respond(503, "")}) },
			status: 502, code: "weeek_unavailable"},
		{name: "an answer not by the contract", setup: func(r *rig) {
			r.world.AddRule(weeektest.Rule{Path: "/ws", Action: weeektest.Respond(200, `{"success":false}`)})
		}, status: 502, code: "weeek_bad_response"},
		{name: "a 404 of the check is not a missing project", setup: func(r *rig) {
			r.world.AddRule(weeektest.Rule{Path: "/ws", Action: weeektest.Respond(404, "")})
		}, status: 502, code: "weeek_bad_response"},
		{name: "no unknown field", body: `{"token":"x","extra":1}`, status: 400, code: "invalid_request"},
		{name: "a token that is not a string", body: `{"token":12345}`, status: 400, code: "invalid_request"},
		{name: "no body", body: `{}`, status: 400, code: "token_shape_invalid"},
	}
	for _, c := range cases {
		r := newRig(t, true)
		// A previous token is saved first; whatever the refusal, it stays.
		if rp := r.putToken(r.tok); rp.Status != 200 {
			t.Fatalf("%s: the previous token: %d %s", c.name, rp.Status, rp.Body)
		}
		if c.setup != nil {
			c.setup(r)
		}
		body := c.body
		if body == "" {
			body = `{"token":"` + r.tok + `"}`
		}
		rp := r.do("PUT", r.base()+"/token", body)
		if rp.Status != c.status || rp.code(t) != c.code {
			t.Errorf("%s: %d %s", c.name, rp.Status, rp.Body)
			continue
		}
		if c.retry != "" && rp.Header.Get("Retry-After") != c.retry {
			t.Errorf("%s: Retry-After %q", c.name, rp.Header.Get("Retry-After"))
		}
		for _, value := range []string{"has space", "12345"} {
			if strings.Contains(rp.Body, value) {
				t.Errorf("%s: the answer repeats the value %q: %s", c.name, value, rp.Body)
			}
		}
		r.noTokenIn(rp)
		// The previous token still opens: R3 reads with it.
		if got := r.do("GET", r.base()+"/projects", ""); got.Status != 200 {
			t.Errorf("%s: the previous token is gone: %d %s", c.name, got.Status, got.Body)
		}
		if doc := r.do("GET", r.base(), "").json(t); doc["token_set"] != true {
			t.Errorf("%s: token_set %v after a refusal with a token saved before", c.name, doc["token_set"])
		}
	}
}

// R2 on a server with no sealing mechanism writes nothing: plaintext is never
// stored.
func TestR2_WithoutASealingMechanismNothingIsWritten(t *testing.T) {
	r := newRig(t, true)
	r.noSealer = true
	r.mount()
	rp := r.putToken(r.tok)
	m := rp.json(t)
	if rp.Status != 503 || m["error_code"] != "secrets_unavailable" || m["retryable"] != false {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	if doc := r.do("GET", r.base(), "").json(t); doc["token_set"] != false {
		t.Fatalf("token_set %v", doc["token_set"])
	}
	r.noTokenIn(rp)
}

// R2 saves the token and lifts the suspension "token" only; the audit line says
// whether it replaced one and whether it resumed.
func TestR2_ResumesATokenSuspensionAndNothingElse(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	r.bind(settingsBody)
	r.do("POST", r.base()+"/enable", "")
	r.suspend(binding.SuspendedToken)

	rp := r.putToken(r.tok)
	b := rp.json(t)["binding"].(map[string]any)
	if rp.Status != 200 || b["health"] != "waiting" {
		t.Fatalf("after a new token: %d %s", rp.Status, rp.Body)
	}
	last := r.lines()[len(r.lines())-1]
	if last.Action != "weeek.token.saved" || last.Meta["replaced"] != true || last.Meta["resumed"] != true ||
		last.Target != "weeek_token" || last.TargetID != r.key() {
		t.Fatalf("audit %+v", last)
	}

	// Another reason stays: only enabling resumes it.
	r.suspend(binding.SuspendedWriteUnconfirmed)
	rp = r.putToken(r.tok)
	if rp.json(t)["binding"].(map[string]any)["health"] != "suspended" {
		t.Fatalf("a token must not lift another reason: %s", rp.Body)
	}
	if last := r.lines()[len(r.lines())-1]; last.Meta["resumed"] != false {
		t.Fatalf("audit %+v", last)
	}
}

// R3, R4, R5: the identifiers of the query are required and strict; WEEEK's
// answers and the refusals of the token are the catalog's.
func TestLists_QueryParametersAndRefusals(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	for _, q := range []string{"", "?project_id=", "?project_id=abc", "?project_id=0", "?project_id=-1", "?project_id=1.5",
		"?project_id=%205", "?project_id=9007199254740992", "?project_id=%2B5"} {
		rp := r.do("GET", r.base()+"/boards"+q, "")
		if rp.Status != 400 || rp.code(t) != "invalid_request" {
			t.Errorf("boards%s: %d %s", q, rp.Status, rp.Body)
		}
	}
	if rp := r.do("GET", r.base()+"/columns", ""); rp.Status != 400 || !strings.Contains(rp.Body, "board_id") {
		t.Errorf("columns without board_id: %d %s", rp.Status, rp.Body)
	}
	if rp := r.do("GET", r.base()+"/boards?project_id=9007199254740991", ""); rp.Status == 400 {
		t.Errorf("the largest identifier is valid: %s", rp.Body)
	}

	// WEEEK answering 404: the project or the board is not there.
	r.world.AddRule(weeektest.Rule{Path: "/tm/boards", Action: weeektest.Respond(404, "")})
	rp := r.do("GET", r.base()+"/boards?project_id=10", "")
	if rp.Status != 404 || rp.code(t) != "weeek_not_found" || rp.json(t)["error"] != "WEEEK has no such project or board" {
		t.Errorf("%d %s", rp.Status, rp.Body)
	}
}

// A 401 on a list does not suspend the binding — only a pass does — and the
// operator enters the token again.
func TestLists_ARejectedTokenDoesNotSuspendTheBinding(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	r.bind(settingsBody)
	r.do("POST", r.base()+"/enable", "")
	r.world.RevokeToken(r.tok)
	rp := r.do("GET", r.base()+"/projects", "")
	if rp.Status != 422 || rp.code(t) != "token_rejected" || rp.json(t)["error"] != "WEEEK did not accept the token" {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	if b := r.do("GET", r.base(), "").json(t)["binding"].(map[string]any); b["health"] != "waiting" {
		t.Fatalf("a list suspended the binding: %v", b)
	}
	r.noTokenIn(rp)
}

// The refusals around the token that are the saved record's: a blob that does
// not open, and an address that differs from the lock.
func TestLists_ARecordThatCannotBeUsed(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	// The sealing key changed.
	other := make([]byte, 32)
	other[0] = 1
	sealer, _ := secrets.NewAESGCMSealer(other)
	r.sealer = sealer
	r.mount()
	rp := r.do("GET", r.base()+"/projects", "")
	if rp.Status != 422 || rp.code(t) != "token_unreadable" || rp.json(t)["error"] != "the saved WEEEK token cannot be opened; save it again" {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	// R1 still says a token is set, and R2 sets a fresh one.
	if r.do("GET", r.base(), "").json(t)["token_set"] != true {
		t.Fatal("token_set must stay true")
	}
	if rp := r.putToken(r.tok); rp.Status != 200 {
		t.Fatalf("R2 after a changed key: %d %s", rp.Status, rp.Body)
	}
	if rp := r.do("GET", r.base()+"/projects", ""); rp.Status != 200 {
		t.Fatalf("after R2: %d %s", rp.Status, rp.Body)
	}

	// A record locked to another host.
	m, _ := token.New(r.secrets, r.sealer, r.key())
	if err := m.Save(bg, token.SaveInput{Value: r.tok, APIHost: "elsewhere.example"}); err != nil {
		t.Fatal(err)
	}
	rp = r.do("GET", r.base()+"/projects", "")
	if rp.Status != 422 || rp.code(t) != "api_address_mismatch" {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	r.noTokenIn(rp)
}

// НФТ-5.2: a native board or a secret store that fails does not fail the read of
// the state: the field it owns is null and the rest is true; WEEEK failing on a
// list is a 502 that leaves the state readable.
func TestR1_ASeamThatFailsIsANullNotAnError(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	r.bind(settingsBody)

	r.boardOverride = failBoard{BoardStore: r.board, listErr: errors.New("disk")}
	r.secretsOverride = failSecrets{Store: r.secrets, getErr: errors.New("mongo down")}
	r.mount()
	rp := r.do("GET", r.base(), "")
	doc := rp.json(t)
	b, _ := doc["binding"].(map[string]any)
	if rp.Status != 200 || doc["token_set"] != nil || b == nil || b["cards_with_conflict"] != nil || b["board_id"] != float64(20) {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	if !strings.Contains(rp.Body, `"token_set":null`) || !strings.Contains(rp.Body, `"cards_with_conflict":null`) {
		t.Fatalf("the nulls must be explicit: %s", rp.Body)
	}

	// WEEEK down on a list: 502, and the state is still readable.
	r2 := newRig(t, true)
	r2.saveToken()
	r2.bind(settingsBody)
	r2.world.AddRule(weeektest.Rule{Path: "/tm/projects", Action: weeektest.Respond(503, "")})
	rp = r2.do("GET", r2.base()+"/projects", "")
	if rp.Status != 502 || rp.code(t) != "weeek_unavailable" || rp.json(t)["retryable"] != true {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	if rp := r2.do("GET", r2.base(), ""); rp.Status != 200 {
		t.Fatalf("the state after a failed list: %d", rp.Status)
	}
}

// Cards with a refused move: those of the binding's board whose link carries a
// conflict, counted at the read.
func TestR1_CountsTheCardsOfTheBoardWithARefusedMove(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	r.bind(settingsBody)
	conflict := &native.BoardLinkConflict{From: "done", To: "ready", ColumnID: 100, Reason: "refused", At: t0}
	mk := func(board int64, c *native.BoardLinkConflict) {
		t.Helper()
		if _, err := r.board.Create(native.Issue{Title: "c", State: "ready", BoardLink: &native.BoardLink{Kind: "weeek", BoardID: board, TaskID: 1, State: "ready", Conflict: c}}); err != nil {
			t.Fatal(err)
		}
	}
	mk(boardA, conflict)
	mk(boardA, conflict)
	mk(boardA, nil)
	mk(boardB, conflict) // another board's link
	if _, err := r.board.Create(native.Issue{Title: "plain", State: "ready"}); err != nil {
		t.Fatal(err)
	}
	b := r.do("GET", r.base(), "").json(t)["binding"].(map[string]any)
	if b["cards_with_conflict"] != float64(2) {
		t.Fatalf("cards_with_conflict = %v, want 2", b["cards_with_conflict"])
	}
}

// R1 on a store that fails answers the catalog's 503 with the right flags.
func TestR1_ABindingStoreThatFails(t *testing.T) {
	for name, c := range map[string]struct {
		err       error
		code      string
		retryable bool
	}{
		"mongo":      {errors.New("connection refused"), "store_unavailable", true},
		"file busy":  {binding.ErrFileBusy, "binding_file_busy", true},
		"unreadable": {binding.ErrFileUnreadable, "binding_file_unreadable", false},
	} {
		r := newRig(t, true)
		r.storeOverride = failStore{Store: r.bindings, err: c.err}
		r.mount()
		rp := r.do("GET", r.base(), "")
		m := rp.json(t)
		if rp.Status != 503 || m["error_code"] != c.code || m["retryable"] != c.retryable || m["error"] != "internal server error" {
			t.Errorf("%s: %d %s", name, rp.Status, rp.Body)
		}
		if strings.Contains(rp.Body, "connection refused") {
			t.Errorf("%s: the answer carries the text of the failure", name)
		}
	}
}

// The token may be saved before any binding (ОВ-2.2), and R1 then says so.
func TestR1_ATokenWithNoBindingIsASetTokenAndNoBinding(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	rp := r.do("GET", r.base(), "")
	doc := rp.json(t)
	if rp.Status != 200 || doc["token_set"] != true || doc["binding"] != nil || !strings.Contains(rp.Body, `"binding":null`) {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	// What the API shows of the token is the flag and nothing else.
	if len(doc) != 2 {
		t.Fatalf("the document has more than token_set and binding: %s", rp.Body)
	}
}

// Rights in the cloud: a member reads the state, only a manager does the rest;
// a stranger gets `not a member` on every route; the refusals carry no code.
func TestRights_TheCloudLadder(t *testing.T) {
	r := newRig(t, false)
	routes := []struct {
		name, method, path, body string
	}{
		{"R1", "GET", "", ""},
		{"R2", "PUT", "/token", `{"token":"x"}`},
		{"R3", "GET", "/projects", ""},
		{"R4", "GET", "/boards?project_id=10", ""},
		{"R5", "GET", "/columns?board_id=20", ""},
		{"R6", "POST", "", settingsBody},
		{"R7", "PUT", "", settingsBody},
		{"R8", "POST", "/enable", ""},
		{"R9", "POST", "/disable", ""},
		{"R10", "DELETE", "", ""},
	}
	for _, rt := range routes {
		path := r.base() + rt.path
		stranger := r.do(rt.method, path, rt.body, "X-Test-Role", "none")
		m := stranger.json(t)
		if stranger.Status != 403 || m["error"] != "not a member" || m["error_code"] != nil {
			t.Errorf("%s as a stranger: %d %s", rt.name, stranger.Status, stranger.Body)
		}
		member := r.do(rt.method, path, rt.body, "X-Test-Role", "member")
		if rt.name == "R1" {
			if member.Status != 200 {
				t.Errorf("R1 as a member: %d %s", member.Status, member.Body)
			}
		} else if m := member.json(t); member.Status != 403 || m["error"] != "admin or owner required" || m["error_code"] != nil {
			t.Errorf("%s as a member: %d %s", rt.name, member.Status, member.Body)
		}
		manager := r.do(rt.method, path, rt.body)
		if manager.Status == 403 || manager.Status == 404 && manager.code(t) == "unknown_team" {
			t.Errorf("%s as a manager: %d %s", rt.name, manager.Status, manager.Body)
		}
	}
	if got := r.actions(); len(got) != 0 { // the manager's R2 carries a token WEEEK does not know
		t.Errorf("a refused request wrote audit lines: %v", got)
	}
}

// Locally there are no roles and one key: `local`; any other {id} is a coded
// 404 on every route.
func TestRights_LocalHasOneKeyAndNoRoles(t *testing.T) {
	r := newRig(t, true)
	for _, p := range []struct{ method, path, body string }{
		{"GET", "", ""}, {"PUT", "/token", `{"token":"x"}`}, {"GET", "/projects", ""}, {"GET", "/boards?project_id=1", ""},
		{"GET", "/columns?board_id=1", ""}, {"POST", "", settingsBody}, {"PUT", "", settingsBody},
		{"POST", "/enable", ""}, {"POST", "/disable", ""}, {"DELETE", "", ""},
	} {
		rp := r.do(p.method, "/api/teams/someone/weeek-binding"+p.path, p.body)
		if rp.Status != 404 || rp.code(t) != "unknown_team" || rp.json(t)["error"] != "unknown team" {
			t.Errorf("%s %s: %d %s", p.method, p.path, rp.Status, rp.Body)
		}
		if rp := r.do(p.method, "/api/teams/local/weeek-binding"+p.path, p.body); rp.Status == 404 && rp.code(t) == "unknown_team" {
			t.Errorf("%s %s on `local`: %d %s", p.method, p.path, rp.Status, rp.Body)
		}
	}
	// No request on another key reached the stores.
	if _, err := r.bindings.List(bg); err != nil {
		t.Fatal(err)
	}
}

// The audit lines carry the action, the target and a small meta without the
// token; the actor and the creator of the token come from the shared code.
func TestAudit_TheActionsAndTheirMeta(t *testing.T) {
	r := newRig(t, false)
	r.saveToken()
	r.bind(settingsBody)
	r.do("PUT", r.base(), `{"project_id":10,"board_id":20}`)
	r.do("POST", r.base()+"/enable", "")
	r.do("POST", r.base()+"/disable", "")
	r.do("DELETE", r.base(), "")

	want := []auditLine{
		{Team: teamKey, Action: "weeek.token.saved", Target: "weeek_token", TargetID: teamKey, Meta: map[string]any{"replaced": false, "resumed": false}},
		{Team: teamKey, Action: "weeek.binding.created", Target: "weeek_binding", TargetID: teamKey, Meta: map[string]any{"mapping_rows": 2, "entry_state": "inbox", "interval_seconds": 120}},
		{Team: teamKey, Action: "weeek.binding.updated", Target: "weeek_binding", TargetID: teamKey, Meta: map[string]any{"address_changed": false, "mapping_rows": 0, "entry_state": "inbox", "interval_seconds": 120}},
		{Team: teamKey, Action: "weeek.binding.enabled", Target: "weeek_binding", TargetID: teamKey, Meta: map[string]any{"was": "disabled"}},
		{Team: teamKey, Action: "weeek.binding.disabled", Target: "weeek_binding", TargetID: teamKey, Meta: map[string]any{"was": "enabled"}},
		{Team: teamKey, Action: "weeek.token.deleted", Target: "weeek_token", TargetID: teamKey},
		{Team: teamKey, Action: "weeek.binding.deleted", Target: "weeek_binding", TargetID: teamKey},
	}
	got := r.lines()
	if len(got) != len(want) {
		t.Fatalf("%d lines %v, want %d", len(got), r.actions(), len(want))
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Team != w.Team || g.Action != w.Action || g.Target != w.Target || g.TargetID != w.TargetID || len(g.Meta) != len(w.Meta) {
			t.Errorf("line %d: %+v, want %+v", i, g, w)
			continue
		}
		for k, v := range w.Meta {
			if g.Meta[k] != v {
				t.Errorf("line %d meta %s = %v, want %v", i, k, g.Meta[k], v)
			}
		}
	}
	r.noTokenIn()
}

// An answer that fails never writes an audit line (a refusal of the form, a
// token not accepted).
func TestAudit_AFailureWritesNothing(t *testing.T) {
	r := newRig(t, false)
	r.putToken("has space")
	r.putToken("wkt_wrong")
	r.bind(`{"project_id":10,"board_id":20,"interval_seconds":30}`)
	r.do("POST", r.base()+"/enable", "")
	if got := r.actions(); len(got) != 0 {
		t.Fatalf("lines %v", got)
	}
}

// The handlers mount exactly R1…R10, each with the description of its types for
// the reference.
func TestMount_TheTenRoutesWithTheirDescriptions(t *testing.T) {
	r := newRig(t, true)
	want := []string{
		"GET /api/teams/{id}/weeek-binding",
		"PUT /api/teams/{id}/weeek-binding/token",
		"GET /api/teams/{id}/weeek-binding/projects",
		"GET /api/teams/{id}/weeek-binding/boards",
		"GET /api/teams/{id}/weeek-binding/columns",
		"POST /api/teams/{id}/weeek-binding",
		"PUT /api/teams/{id}/weeek-binding",
		"POST /api/teams/{id}/weeek-binding/enable",
		"POST /api/teams/{id}/weeek-binding/disable",
		"DELETE /api/teams/{id}/weeek-binding",
	}
	if strings.Join(r.patterns, "\n") != strings.Join(want, "\n") {
		t.Fatalf("mounted:\n%s", strings.Join(r.patterns, "\n"))
	}
	for _, p := range want {
		d := r.docs[p]
		if d.Description == "" || len(d.Errors) == 0 || d.ErrorBody == nil {
			t.Errorf("%s: no description of the errors: %+v", p, d)
		}
	}
	if q := r.docs["GET /api/teams/{id}/weeek-binding/boards"].Query; len(q) != 1 || q[0].Name != "project_id" || q[0].Type != "integer" {
		t.Errorf("R4 query: %+v", q)
	}
	if q := r.docs["GET /api/teams/{id}/weeek-binding/columns"].Query; len(q) != 1 || q[0].Name != "board_id" {
		t.Errorf("R5 query: %+v", q)
	}
	if d := r.docs["DELETE /api/teams/{id}/weeek-binding"]; d.ResponseStatus != http.StatusNoContent || d.Response != nil {
		t.Errorf("R10 is a 204 with no body: %+v", d)
	}
	if d := r.docs["POST /api/teams/{id}/weeek-binding"]; d.ResponseStatus != http.StatusCreated {
		t.Errorf("R6 is a 201: %+v", d)
	}
}
