package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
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

// The whole setup as the screen drives it, on the real handlers: R2 → R3 → R5 →
// R11 → R12 → R6 → R8, with no CLI and no hand-made request. The token is in no
// answer.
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
	for _, p := range []string{"/projects", "/columns?project_id=10", "/members", "/tags"} {
		if rp := note(r.do("GET", r.base()+p, "")); rp.Status != 409 || rp.code(t) != "token_not_set" {
			t.Fatalf("%s without a token: %d %s", p, rp.Status, rp.Body)
		}
	}

	// R2.
	rp = note(r.putToken(r.tok))
	if rp.Status != 200 || rp.json(t)["token_set"] != true || rp.json(t)["binding"] != nil {
		t.Fatalf("R2: %d %s", rp.Status, rp.Body)
	}

	// R3, R5, R11, R12.
	for p, want := range map[string]string{
		"/projects":              `{"id":10,"name":"Разработка"}`,
		"/columns?project_id=10": `{"name":"Todo","boards":[{"id":20,"name":"Спринт","count":1},{"id":22,"name":"Second board","count":1}],"duplicate":false}`,
		"/members":               `{"id":"` + memberA + `","name":"Иван Петров","owner":true}`,
		"/tags":                  `{"id":31,"title":"bug"}`,
	} {
		rp = note(r.do("GET", r.base()+p, ""))
		if rp.Status != 200 || !strings.Contains(rp.Body, want) {
			t.Fatalf("%s: %d %s", p, rp.Status, rp.Body)
		}
	}

	// R6: created disabled, the names recorded from the reads of the check.
	before := r.requests()
	rp = note(r.bind(`{"project_id":10,"import_rules":[{"column_name":"Todo","state":"inbox"}],"tag_map":[{"tag_id":31,"label":"defect"}]}`))
	if rp.Status != 201 {
		t.Fatalf("R6: %d %s", rp.Status, rp.Body)
	}
	if got := strings.Join(r.paths(before), " "); got != "/tm/projects /ws/members /user/me /ws/tags" {
		t.Fatalf("R6 read %q", got)
	}
	b := rp.json(t)["binding"].(map[string]any)
	if b["health"] != "disabled" || b["enabled"] != false || b["project_name"] != "Разработка" ||
		b["interval_seconds"] != float64(120) || b["cards_with_conflict"] != float64(0) {
		t.Fatalf("R6 document: %s", rp.Body)
	}
	if _, has := b["last_pass"]; has {
		t.Fatalf("a new binding has no last_pass: %s", rp.Body)
	}
	if !strings.Contains(rp.Body, `"name":"Иван Петров"`) || !strings.Contains(rp.Body, `"tag_title":"bug"`) {
		t.Fatalf("the names of the member and the tag are not recorded: %s", rp.Body)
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

	rp := r.bind(`{"project_id":10,"interval_seconds":30}`)
	if rp.Status != 400 || rp.code(t) != "validation_failed" {
		t.Fatalf("30 s: %d %s", rp.Status, rp.Body)
	}
	if v := rp.json(t)["violations"].([]any)[0].(map[string]any); v["code"] != "interval_too_short" ||
		v["field"] != "interval_seconds" || !strings.Contains(v["message"].(string), "30") || !strings.Contains(v["message"].(string), "60") {
		t.Fatalf("violation: %v", v)
	}
	rp = r.bind(`{"project_id":10,"interval_seconds":0}`)
	if rp.Status != 400 || !strings.Contains(rp.Body, `"interval_too_short"`) {
		t.Fatalf("an explicit 0 must be refused as too short: %d %s", rp.Status, rp.Body)
	}
	if _, err := r.bindings.Get(bg, r.key()); !errors.Is(err, binding.ErrNotFound) {
		t.Fatalf("a refused request wrote a binding: %v", err)
	}

	for name, body := range map[string]string{
		"absent": `{"project_id":10}`,
		"null":   `{"project_id":10,"interval_seconds":null}`,
	} {
		r2 := newRig(t, true)
		r2.saveToken()
		rp := r2.bind(body)
		if rp.Status != 201 || rp.json(t)["binding"].(map[string]any)["interval_seconds"] != float64(120) {
			t.Fatalf("%s interval: %d %s", name, rp.Status, rp.Body)
		}
	}
}

// The body is read strictly, nested objects included: an unknown field is
// refused and named.
func TestRequestBodies_AreStrict(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	before := r.requests()
	for name, c := range map[string]struct{ body, want string }{
		"an unknown field":          {`{"project_id":10,"colour":"red"}`, `"colour"`},
		"a name of the project":     {`{"project_id":10,"project_name":"x"}`, `"project_name"`},
		"enabled is not a field":    {`{"project_id":10,"enabled":true}`, `"enabled"`},
		"the cache of the names":    {`{"project_id":10,"member_names":[]}`, `"member_names"`},
		"a moment of a direction":   {`{"project_id":10,"comments_from_weeek_since":"2026-03-01T10:00:00.000Z"}`, `"comments_from_weeek_since"`},
		"a string id":               {`{"project_id":"10"}`, `"project_id"`},
		"a fractional id":           {`{"project_id":10.5}`, `"project_id"`},
		"a name in a member":        {`{"project_id":10,"assignee_members":[{"id":"x","name":"y"}]}`, `"name"`},
		"a title in a tag row":      {`{"project_id":10,"tag_map":[{"tag_id":31,"label":"x","tag_title":"y"}]}`, `"tag_title"`},
		"a number in a status row":  {`{"project_id":10,"status_map":[{"state":"done","column_number":1}]}`, `"column_number"`},
		"a member that is a string": {`{"project_id":10,"assignee_members":["x"]}`, "wrong type"},
		"a missing project":         {`{}`, "project_id is required"},
		"a null project":            {`{"project_id":null}`, "project_id is required"},
		"an empty body":             {``, "the body is empty"},
		"not JSON":                  {`{"project_id":`, "not valid JSON"},
		"a second value":            {`{"project_id":10}{}`, "after the JSON body"},
		"an array":                  {`[]`, "wrong type"},
		"an id past the integers":   {`{"project_id":99999999999999999999}`, "wrong type"},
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
	// An explicit null of an optional field is the field absent: the defaults,
	// and the owner of the token as with no list at all.
	rp := r.bind(`{"project_id":10,"import_rules":null,"assignee_filter":null,"assignee_members":null,"status_map":null,"tag_map":null,` +
		`"mark_completed_on_done":null,"close_on_completed":null,"comments_from_weeek":null,"comments_to_weeek":null,"comment_prefix":null,"interval_seconds":null}`)
	if rp.Status != 201 {
		t.Fatalf("nulls of optional fields: %d %s", rp.Status, rp.Body)
	}
	b := rp.json(t)["binding"].(map[string]any)
	if b["assignee_filter"] != true || b["close_on_completed"] != true || len(b["assignee_members"].([]any)) != 1 {
		t.Fatalf("defaults: %s", rp.Body)
	}
}

// violationsOf is the codes and fields of a refusal with violations.
func violationsOf(t *testing.T, rp reply) string {
	t.Helper()
	if rp.Status != 400 || rp.code(t) != "validation_failed" {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	var out []string
	for _, v := range rp.json(t)["violations"].([]any) {
		m := v.(map[string]any)
		out = append(out, m["code"].(string)+"@"+m["field"].(string))
	}
	return strings.Join(out, " ")
}

// The first layer lists every violation at once, in the order of the fields of
// the body, before any read: no token is needed and nothing is asked of WEEEK.
func TestR6_TheFirstLayerListsEveryViolationAndReadsNothing(t *testing.T) {
	r := newRig(t, true)
	rp := r.bind(`{"project_id":0,"interval_seconds":999999999,"import_rules":[{"column_name":"","state":""}],` +
		`"status_map":[{"state":"a","column_name":"x"},{"state":"a","column_name":"X"}]}`)
	want := "project_id_invalid@project_id import_rule_state_empty@import_rules[0].state " +
		"import_rule_column_empty@import_rules[0].column_name status_map_state_duplicated@status_map[1].state " +
		"status_map_column_duplicated@status_map[1].column_name interval_too_long@interval_seconds"
	if got := violationsOf(t, rp); got != want {
		t.Fatalf("violations %s", got)
	}
	if !strings.HasPrefix(rp.json(t)["error"].(string), "the settings are invalid: 6 violations") {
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

	for _, c := range []struct{ name, body, want string }{
		{"a project that is not there", `{"project_id":999}`, "project_not_found@project_id"},
		{"a member who is not there", `{"project_id":10,"assignee_members":[{"id":"nobody"}]}`, "member_not_found@assignee_members[0].id"},
		{"a tag that is not there", `{"project_id":10,"tag_map":[{"tag_id":99,"label":"x"}]}`, "tag_not_found@tag_map[0].tag_id"},
		{"all of them at once", `{"project_id":999,"import_rules":[{"column_name":"Todo","state":"nowhere"}],"assignee_members":[{"id":"GHOST"}],` +
			`"status_map":[{"state":"made_up","column_name":"Todo"}],"tag_map":[{"tag_id":99,"label":"x"}]}`,
			"project_not_found@project_id state_not_on_board@import_rules[0].state member_not_found@assignee_members[0].id " +
				"state_not_on_board@status_map[0].state tag_not_found@tag_map[0].tag_id"},
	} {
		if got := violationsOf(t, r.bind(c.body)); got != c.want {
			t.Errorf("%s: %s", c.name, got)
		}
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
	r.world.AcceptToken(r.tok, "operator token")

	// The names of the columns are not checked: a typing mistake shows in the
	// first pass as a degraded row.
	if rp := r.bind(`{"project_id":10,"status_map":[{"state":"done","column_name":"no such column"}]}`); rp.Status != 201 {
		t.Fatalf("a column name that is not there: %d %s", rp.Status, rp.Body)
	}
}

// ФТ-3.1: a new binding takes the owner of the token as the chosen participant,
// with the filter on; an explicit empty list stays empty; a replacement never
// substitutes.
func TestR6_TheOwnerOfTheTokenIsSubstitutedOnlyWhenTheBodyNamesNoList(t *testing.T) {
	owner := `"assignee_filter":true,"assignee_members":[{"id":"` + memberA + `","name":"Иван Петров"}]`
	for name, c := range map[string]struct{ body, want, reads string }{
		"no list":       {`{"project_id":10}`, owner, "/tm/projects /ws/members /user/me"},
		"a null list":   {`{"project_id":10,"assignee_members":null}`, owner, "/tm/projects /ws/members /user/me"},
		"an empty list": {`{"project_id":10,"assignee_members":[]}`, `"assignee_members":[]`, "/tm/projects /ws/members"},
		"the filter off": {`{"project_id":10,"assignee_filter":false}`,
			`"assignee_filter":false,"assignee_members":[{"id":"` + memberA + `","name":"Иван Петров"}]`, "/tm/projects /ws/members /user/me"},
		"a chosen member": {`{"project_id":10,"assignee_members":[{"id":"  ` + strings.ToUpper(memberB) + `  "}]}`,
			`"assignee_members":[{"id":"` + memberB + `","name":"Мария Сидорова"}]`, "/tm/projects /ws/members"},
	} {
		r := newRig(t, true)
		r.saveToken()
		before := r.requests()
		rp := r.bind(c.body)
		if rp.Status != 201 || !strings.Contains(rp.Body, c.want) {
			t.Errorf("%s: %d %s", name, rp.Status, rp.Body)
		}
		// One read of the members per save, the profile only to substitute.
		if got := strings.Join(r.paths(before), " "); got != c.reads {
			t.Errorf("%s read %q, want %q", name, got, c.reads)
		}
		// A replacement with no list is an empty list.
		rp = r.do("PUT", r.base(), `{"project_id":10}`)
		if rp.Status != 200 || !strings.Contains(rp.Body, `"assignee_members":[]`) {
			t.Errorf("%s, then R7 with no list: %d %s", name, rp.Status, rp.Body)
		}
	}

	// The owner of the token is not a participant of the workspace.
	r := newRig(t, true)
	r.saveToken()
	r.world.SetTokenOwner(r.tok, "ffffffff-0000-4000-8000-000000000000")
	rp := r.bind(`{"project_id":10}`)
	if got := violationsOf(t, rp); got != "member_not_found@assignee_members" || !strings.Contains(rp.Body, "send an empty list") {
		t.Fatalf("%s", rp.Body)
	}

	// The profile cannot be read: an error of the catalog, nothing is written.
	r = newRig(t, true)
	r.saveToken()
	r.world.AddRule(weeektest.Rule{Path: "/user/me", Action: weeektest.Respond(503, "")})
	if rp := r.bind(`{"project_id":10}`); rp.Status != 502 || rp.code(t) != "weeek_unavailable" {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	if _, err := r.bindings.Get(bg, r.key()); !errors.Is(err, binding.ErrNotFound) {
		t.Fatalf("a failed creation wrote a binding: %v", err)
	}
}

// ФТ-1.1, ФТ-6.4, ФТ-7.4 and ФТ-13.1: a binding is made from the token and the
// project alone; the mark on done and both directions of the comments are off,
// closing on completed is on; the record names no board.
func TestR6_AFreshBindingIsTheTokenTheProjectAndTheDefaults(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	rp := r.bind(`{"project_id":10}`)
	if rp.Status != 201 {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	b := rp.json(t)["binding"].(map[string]any)
	for key, want := range map[string]any{
		"mark_completed_on_done": false, "close_on_completed": true, "assignee_filter": true,
		"comments_from_weeek": false, "comments_to_weeek": false, "interval_seconds": float64(120), "enabled": false,
	} {
		if b[key] != want {
			t.Errorf("%s = %v, want %v", key, b[key], want)
		}
	}
	for _, key := range []string{"import_rules", "status_map", "tag_map"} {
		if l, ok := b[key].([]any); !ok || len(l) != 0 {
			t.Errorf("%s = %v, want an empty list", key, b[key])
		}
	}
	for _, key := range []string{"comments_from_weeek_since", "comments_to_weeek_since", "comment_prefix"} {
		if _, has := b[key]; has {
			t.Errorf("%s is there with the directions off", key)
		}
	}
	record, err := json.Marshal(r.binding())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"board_id"`, `"entry_state"`, `"column_id"`} {
		if strings.Contains(string(record), key) {
			t.Errorf("the record has %s: %s", key, record)
		}
	}
}

// The cache of the names of all participants is written by a save that has a
// token, from one read; a read that serves the cache alone fails nothing and
// keeps the old cache; the cache is in no answer.
func TestSave_TheCacheOfTheNamesOfTheParticipants(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	// The same identifier twice in the answer, and a participant with no name.
	r.world.AddMember(weeektest.MemberSpec{ID: strings.ToUpper(memberB), FirstName: "Другая"})
	r.world.AddMember(weeektest.MemberSpec{ID: "00000000-0000-4000-8000-000000000001"})
	rp := r.bind(settingsBody)
	if rp.Status != 201 {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	want := []binding.Member{{ID: memberA, Name: "Иван Петров"}, {ID: memberB, Name: "Мария Сидорова"}}
	if got := r.binding().MemberNames; !slices.Equal(got, want) {
		t.Fatalf("cache %+v", got)
	}
	if strings.Contains(rp.Body, "member_names") || strings.Contains(rp.Body, "Мария") {
		t.Fatalf("the cache is in the answer: %s", rp.Body)
	}

	// A change that checks nothing reads the participants once, for the cache.
	r.world.AddMember(weeektest.MemberSpec{ID: "00000000-0000-4000-8000-000000000002", FirstName: "Новый"})
	body := `{"project_id":10,"interval_seconds":300}`
	before := r.requests()
	if rp = r.do("PUT", r.base(), body); rp.Status != 200 {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	if got := strings.Join(r.paths(before), " "); got != "/ws/members" {
		t.Fatalf("read %q", got)
	}
	if got := r.binding().MemberNames; len(got) != 3 {
		t.Fatalf("the cache was not replaced: %+v", got)
	}

	// Its failure refuses nothing and keeps the cache.
	// A read that succeeded now would make the cache four names long.
	r.world.AddMember(weeektest.MemberSpec{ID: "00000000-0000-4000-8000-000000000003", FirstName: "Ещё"})
	for name, action := range map[string]weeektest.Action{
		"unavailable":  weeektest.Respond(503, ""),
		"no access":    weeektest.Respond(403, ""),
		"a rate limit": weeektest.Respond(429, ""),
	} {
		rule := r.world.AddRule(weeektest.Rule{Path: "/ws/members", Action: action})
		if rp := r.do("PUT", r.base(), body); rp.Status != 200 {
			t.Fatalf("%s: %d %s", name, rp.Status, rp.Body)
		}
		if got := r.binding().MemberNames; len(got) != 3 {
			t.Fatalf("%s changed the cache: %+v", name, got)
		}
		r.world.CancelRule(rule)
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
// what changed; the participants are read once for the cache of the names.
func TestR7_ReadsOnlyWhatChanged(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	if rp := r.bind(settingsBody); rp.Status != 201 {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	const members = `"assignee_members":[{"id":"` + memberA + `"}]`
	const rules = `"import_rules":[{"column_name":"Todo","state":"inbox"}]`
	const rows = `{"state":"done","column_name":"Finished"},{"state":"backlog","column_name":"Todo"}`
	put := func(body, reads string) reply {
		t.Helper()
		mark := r.requests()
		rp := r.do("PUT", r.base(), body)
		if rp.Status != 200 {
			t.Fatalf("R7 %s: %d %s", body, rp.Status, rp.Body)
		}
		if got := strings.Join(r.paths(mark), " "); got != reads {
			t.Fatalf("R7 %s read %q, want %q", body, got, reads)
		}
		return rp
	}

	// Only the order of the rows and the interval: nothing is checked.
	rp := put(`{"project_id":10,"interval_seconds":300,`+rules+`,`+members+`,"status_map":[`+rows+`]}`, "/ws/members")
	b := rp.json(t)["binding"].(map[string]any)
	if b["interval_seconds"] != float64(300) || b["status_map"].([]any)[0].(map[string]any)["state"] != "done" {
		t.Fatalf("not replaced: %s", rp.Body)
	}
	// The name of the member who stayed is there.
	if !strings.Contains(rp.Body, `"name":"Иван Петров"`) {
		t.Fatalf("a member who stayed lost the name: %s", rp.Body)
	}

	// A new row of the map is checked against the native board alone.
	full := `{"project_id":10,` + rules + `,` + members + `,"status_map":[` + rows + `,{"state":"review","column_name":"Review"}]`
	put(full+`}`, "/ws/members")
	// A new tag: the tags are read, and its title recorded.
	rp = put(full+`,"tag_map":[{"tag_id":31,"label":"defect"}]}`, "/ws/tags /ws/members")
	if !strings.Contains(rp.Body, `"tag_title":"bug"`) {
		t.Fatalf("the title of the new tag: %s", rp.Body)
	}
	// Another label of the same tag checks nothing, and the title stays.
	rp = put(full+`,"tag_map":[{"tag_id":31,"label":"other"}]}`, "/ws/members")
	if !strings.Contains(rp.Body, `"tag_title":"bug"`) {
		t.Fatalf("the title of a tag that stayed: %s", rp.Body)
	}
	// A new project: the list of projects is read.
	put(strings.Replace(full, `"project_id":10`, `"project_id":11`, 1)+`}`, "/tm/projects /ws/members")

	// A row that is new and wrong is refused as a list, and nothing changes.
	rp = r.do("PUT", r.base(), `{"project_id":11,"status_map":[{"state":"nowhere","column_name":"Todo"}]}`)
	if got := violationsOf(t, rp); got != "state_not_on_board@status_map[0].state" {
		t.Fatalf("%s", got)
	}
	if got := len(r.binding().StatusMap); got != 3 {
		t.Fatalf("a refused replacement changed the map: %d rows", got)
	}
}

// Replacing is not merging: a missing field takes its default.
func TestR7_ReplacesWholeAndAMissingFieldTakesItsDefault(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	if rp := r.bind(`{"project_id":10,"interval_seconds":600,"import_rules":[{"column_name":"Todo","state":"backlog"}],"assignee_filter":false,` +
		`"status_map":[{"state":"done","column_name":"Finished"}],"tag_map":[{"tag_id":31,"label":"defect"}],"mark_completed_on_done":true,` +
		`"close_on_completed":false,"comments_from_weeek":true,"comments_to_weeek":true,"comment_prefix":"[{{bot}}] "}`); rp.Status != 201 {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	rp := r.do("PUT", r.base(), `{"project_id":10}`)
	if rp.Status != 200 {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	b := rp.json(t)["binding"].(map[string]any)
	if b["interval_seconds"] != float64(120) || b["assignee_filter"] != true || b["close_on_completed"] != true ||
		b["mark_completed_on_done"] != false || b["comments_from_weeek"] != false || b["comments_to_weeek"] != false {
		t.Fatalf("a missing field kept the old value: %s", rp.Body)
	}
	for _, key := range []string{"import_rules", "assignee_members", "status_map", "tag_map"} {
		if len(b[key].([]any)) != 0 {
			t.Fatalf("%s stayed: %s", key, rp.Body)
		}
	}
	for _, key := range []string{"comment_prefix", "comments_from_weeek_since", "comments_to_weeek_since"} {
		if _, has := b[key]; has {
			t.Fatalf("%s stayed: %s", key, rp.Body)
		}
	}
}

// R7 without a binding is the coded 404, and a change of the project starts the
// history of the new one.
func TestR7_ANewProjectStartsItsHistory(t *testing.T) {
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

	mark := r.requests()
	rp := r.do("PUT", r.base(), `{"project_id":11,"status_map":[{"state":"ready","column_name":"Other column"}]}`)
	if rp.Status != 200 {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	var seen []string
	for _, e := range r.world.Log()[mark:] {
		seen = append(seen, e.Path)
	}
	// The new project is looked up; the members are read for the cache of
	// their names alone. No column name is checked against WEEEK.
	if strings.Join(seen, " ") != "/tm/projects /ws/members" {
		t.Fatalf("a change of the project read %v", seen)
	}
	b := rp.json(t)["binding"].(map[string]any)
	if b["project_name"] != "Other" || b["enabled"] != true {
		t.Fatalf("name or flag: %s", rp.Body)
	}
	if _, has := b["last_pass"]; has || b["health"] != "waiting" {
		t.Fatalf("the history of the old project stayed: %s", rp.Body)
	}
	last := r.lines()[len(r.lines())-1]
	if last.Action != "weeek.binding.updated" || last.Meta["address_changed"] != true || last.Meta["status_map_rows"] != 1 {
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
	r.suspend(binding.SuspendedProjectUnavailable)

	rp := r.do("GET", r.base(), "")
	b := rp.json(t)["binding"].(map[string]any)
	if b["health"] != "suspended" || str(b, "suspended", "reason") != "project_unavailable" {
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
	if last.Action != "weeek.binding.enabled" || last.Meta["was"] != "suspended" || last.Meta["reason"] != "project_unavailable" {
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

// R5: the project of the query is required and strict; WEEEK's answers and the
// refusals of the token are the catalog's; there is no list of boards.
func TestLists_QueryParametersAndRefusals(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	for _, q := range []string{"", "?project_id=", "?project_id=abc", "?project_id=0", "?project_id=-1", "?project_id=1.5",
		"?project_id=%205", "?project_id=9007199254740992", "?project_id=%2B5", "?board_id=20"} {
		rp := r.do("GET", r.base()+"/columns"+q, "")
		if rp.Status != 400 || rp.code(t) != "invalid_request" || !strings.Contains(rp.Body, "project_id") {
			t.Errorf("columns%s: %d %s", q, rp.Status, rp.Body)
		}
	}
	if rp := r.do("GET", r.base()+"/columns?project_id=9007199254740991", ""); rp.Status == 400 {
		t.Errorf("the largest identifier is valid: %s", rp.Body)
	}
	// The route of the boards is gone: a 404 with no error_code.
	if rp := r.do("GET", r.base()+"/boards?project_id=10", ""); rp.Status != 404 || strings.Contains(rp.Body, "error_code") {
		t.Errorf("boards: %d %s", rp.Status, rp.Body)
	}

	// WEEEK answering 404 to the list of boards: the project is not there.
	r.world.AddRule(weeektest.Rule{Path: "/tm/boards", Action: weeektest.Respond(404, "")})
	rp := r.do("GET", r.base()+"/columns?project_id=10", "")
	if rp.Status != 404 || rp.code(t) != "weeek_not_found" || rp.json(t)["error"] != "WEEEK has not found what was asked for" {
		t.Errorf("%d %s", rp.Status, rp.Body)
	}
}

// R5: the columns of one board that are not read do not fail the call; the
// board is named with the code of its error and the union says it is not
// complete. A failure of the token or the rate fails the whole call.
func TestR5_ABoardThatIsNotReadAndAFailureOfTheWholeCall(t *testing.T) {
	onBoard := func(board string, a weeektest.Action) weeektest.Rule {
		return weeektest.Rule{Path: "/tm/board-columns", Query: map[string]string{"boardId": board}, Action: a}
	}
	for code, action := range map[string]weeektest.Action{
		"weeek_unavailable":  weeektest.Respond(503, ""),
		"weeek_forbidden":    weeektest.Respond(403, ""),
		"weeek_not_found":    weeektest.Respond(404, ""),
		"weeek_bad_response": weeektest.Respond(200, `{"success":false}`),
	} {
		r := newRig(t, true)
		r.saveToken()
		r.world.AddRule(onBoard("22", action))
		rp := r.do("GET", r.base()+"/columns?project_id=10", "")
		unread := `"complete":false,"unread_boards":[{"id":22,"name":"Second board","error_code":"` + code + `"}]`
		if rp.Status != 200 || !strings.Contains(rp.Body, unread) || strings.Contains(rp.Body, `"name":"Second"`) {
			t.Errorf("%s: %d %s", code, rp.Status, rp.Body)
		}
	}
	for code, c := range map[string]struct {
		status int
		action weeektest.Action
	}{
		"token_rejected":     {422, weeektest.Respond(401, "")},
		"weeek_rate_limited": {429, weeektest.Respond(429, "")},
	} {
		r := newRig(t, true)
		r.saveToken()
		r.world.AddRule(onBoard("22", c.action))
		if rp := r.do("GET", r.base()+"/columns?project_id=10", ""); rp.Status != c.status || rp.code(t) != code {
			t.Errorf("%s: %d %s", code, rp.Status, rp.Body)
		}
	}

	// A project with no board: nothing, and complete.
	r := newRig(t, true)
	r.saveToken()
	r.world.AddProject(weeektest.ProjectSpec{ID: 12, Name: "Empty"})
	rp := r.do("GET", r.base()+"/columns?project_id=12", "")
	if rp.Status != 200 || compact(t, rp.Body) != `{"columns":[],"complete":true}` {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
}

// R11: the owner of the token is marked; the middle name is not part of the
// name; a participant with no name is listed. A failure of either read is an
// error, never a list without the mark.
func TestR11_MembersWithTheOwnerOfTheToken(t *testing.T) {
	r := newRig(t, true)
	r.saveToken()
	r.world.AddMember(weeektest.MemberSpec{ID: "00000000-0000-4000-8000-000000000001"})
	rp := r.do("GET", r.base()+"/members", "")
	want := `{"members":[{"id":"` + memberA + `","name":"Иван Петров","owner":true},{"id":"` + memberB + `","name":"Мария Сидорова","owner":false},` +
		`{"id":"00000000-0000-4000-8000-000000000001","name":"","owner":false}]}`
	if rp.Status != 200 || compact(t, rp.Body) != want {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	for _, personal := range []string{"example.invalid", "position", "Сергеевич"} {
		if strings.Contains(rp.Body, personal) {
			t.Errorf("the answer carries %q: %s", personal, rp.Body)
		}
	}
	// The owner is nobody of the list: the list, with no mark.
	r.world.SetTokenOwner(r.tok, "ffffffff-0000-4000-8000-000000000000")
	if rp = r.do("GET", r.base()+"/members", ""); rp.Status != 200 || strings.Contains(rp.Body, `"owner":true`) {
		t.Fatalf("%d %s", rp.Status, rp.Body)
	}
	for _, path := range []string{"/ws/members", "/user/me"} {
		r2 := newRig(t, true)
		r2.saveToken()
		r2.world.AddRule(weeektest.Rule{Path: path, Action: weeektest.Respond(503, "")})
		if rp := r2.do("GET", r2.base()+"/members", ""); rp.Status != 502 || rp.code(t) != "weeek_unavailable" {
			t.Errorf("%s down: %d %s", path, rp.Status, rp.Body)
		}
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
	if rp.Status != 200 || doc["token_set"] != nil || b == nil || b["cards_with_conflict"] != nil || b["project_id"] != float64(10) {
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

// Cards with a refused move: those whose link of the integration carries a
// conflict, on whatever board of the project the task is, counted at the read.
func TestR1_CountsTheCardsWithARefusedMove(t *testing.T) {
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
	mk(boardA2, conflict) // a task of another board of the project
	if _, err := r.board.Create(native.Issue{Title: "plain", State: "ready"}); err != nil {
		t.Fatal(err)
	}
	b := r.do("GET", r.base(), "").json(t)["binding"].(map[string]any)
	if b["cards_with_conflict"] != float64(3) {
		t.Fatalf("cards_with_conflict = %v, want 3", b["cards_with_conflict"])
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
		{"R5", "GET", "/columns?project_id=10", ""},
		{"R11", "GET", "/members", ""},
		{"R12", "GET", "/tags", ""},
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
		{"GET", "", ""}, {"PUT", "/token", `{"token":"x"}`}, {"GET", "/projects", ""}, {"GET", "/members", ""}, {"GET", "/tags", ""},
		{"GET", "/columns?project_id=1", ""}, {"POST", "", settingsBody}, {"PUT", "", settingsBody},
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
	r.do("PUT", r.base(), `{"project_id":10}`)
	r.do("POST", r.base()+"/enable", "")
	r.do("POST", r.base()+"/disable", "")
	r.do("DELETE", r.base(), "")

	want := []auditLine{
		{Team: teamKey, Action: "weeek.token.saved", Target: "weeek_token", TargetID: teamKey, Meta: map[string]any{"replaced": false, "resumed": false}},
		{Team: teamKey, Action: "weeek.binding.created", Target: "weeek_binding", TargetID: teamKey, Meta: map[string]any{
			"import_rules": 1, "status_map_rows": 2, "tag_map_rows": 0, "assignee_members": 1, "assignee_filter": true,
			"mark_completed_on_done": false, "close_on_completed": true, "comments_from_weeek": false, "comments_to_weeek": false, "interval_seconds": 120}},
		{Team: teamKey, Action: "weeek.binding.updated", Target: "weeek_binding", TargetID: teamKey, Meta: map[string]any{
			"address_changed": false, "import_rules": 0, "status_map_rows": 0, "tag_map_rows": 0, "assignee_members": 0, "assignee_filter": true,
			"mark_completed_on_done": false, "close_on_completed": true, "comments_from_weeek": false, "comments_to_weeek": false, "interval_seconds": 120}},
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
	r.bind(`{"project_id":10,"interval_seconds":30}`)
	r.do("POST", r.base()+"/enable", "")
	if got := r.actions(); len(got) != 0 {
		t.Fatalf("lines %v", got)
	}
}

// The handlers mount exactly the eleven routes, each with the description of
// its types for the reference.
func TestMount_TheElevenRoutesWithTheirDescriptions(t *testing.T) {
	r := newRig(t, true)
	want := []string{
		"GET /api/teams/{id}/weeek-binding",
		"PUT /api/teams/{id}/weeek-binding/token",
		"GET /api/teams/{id}/weeek-binding/projects",
		"GET /api/teams/{id}/weeek-binding/columns",
		"GET /api/teams/{id}/weeek-binding/members",
		"GET /api/teams/{id}/weeek-binding/tags",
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
	if q := r.docs["GET /api/teams/{id}/weeek-binding/columns"].Query; len(q) != 1 || q[0].Name != "project_id" || q[0].Type != "integer" {
		t.Errorf("R5 query: %+v", q)
	}
	for _, p := range []string{"projects", "members", "tags"} {
		if q := r.docs["GET /api/teams/{id}/weeek-binding/"+p].Query; len(q) != 0 {
			t.Errorf("%s takes no query: %+v", p, q)
		}
	}
	if d := r.docs["DELETE /api/teams/{id}/weeek-binding"]; d.ResponseStatus != http.StatusNoContent || d.Response != nil {
		t.Errorf("R10 is a 204 with no body: %+v", d)
	}
	if d := r.docs["POST /api/teams/{id}/weeek-binding"]; d.ResponseStatus != http.StatusCreated {
		t.Errorf("R6 is a 201: %+v", d)
	}
}

// schemaKeys are the JSON keys of a type of the family, nested ones included.
func schemaKeys(typ reflect.Type, into map[string]bool) {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return
	}
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		into[name] = true
		schemaKeys(f.Type, into)
	}
}

// ФТ-19.2: the keys of the v1 binding are in no body and no answer of the REST
// of the binding, and the cache of the names is in none.
func TestRest_NoKeyOfTheV1BindingAndNoCacheOfTheNames(t *testing.T) {
	gone := []string{"board_id", "entry_state", "column_id", "member_names"}
	r := newRig(t, true)
	keys := map[string]bool{}
	for _, d := range r.docs {
		for _, v := range []any{d.Request, d.Response, d.ErrorBody} {
			if v != nil {
				schemaKeys(reflect.TypeOf(v), keys)
			}
		}
	}
	if !keys["status_map"] || !keys["unread_boards"] || !keys["skips"] {
		t.Fatalf("the walk of the types does not reach the nested keys: %v", keys)
	}
	for _, key := range gone {
		if keys[key] {
			t.Errorf("a schema has %s", key)
		}
	}

	r.saveToken()
	answers := []reply{r.bind(settingsBody), r.do("PUT", r.base(), settingsBody), r.do("POST", r.base()+"/enable", ""), r.do("GET", r.base(), "")}
	for _, rp := range answers {
		for _, key := range gone {
			if strings.Contains(rp.Body, `"`+key+`"`) {
				t.Errorf("an answer has %s: %s", key, rp.Body)
			}
		}
	}
	for _, body := range []string{
		`{"project_id":10,"board_id":20}`, `{"project_id":10,"entry_state":"inbox"}`,
		`{"project_id":10,"status_map":[{"state":"done","column_id":101}]}`, `{"project_id":10,"mapping":[]}`,
	} {
		if rp := r.do("PUT", r.base(), body); rp.Status != 400 || rp.code(t) != "invalid_request" {
			t.Errorf("%s: %d %s", body, rp.Status, rp.Body)
		}
		if rp := r.bind(body); rp.Status != 400 || rp.code(t) != "invalid_request" {
			t.Errorf("the creation with %s: %d %s", body, rp.Status, rp.Body)
		}
	}
}

// ФТ-19.4: the link of a card keeps its board and its column in the REST of the
// card, and that REST only reads it.
func TestCardRest_TheLinkKeepsItsBoardAndColumnAndIsReadOnly(t *testing.T) {
	r := newRig(t, true)
	card, err := r.board.Create(native.Issue{Title: "linked", State: "ready", BoardLink: &native.BoardLink{
		Kind: "weeek", BoardID: boardA, TaskID: 4802, State: "ready", ColumnID: colTodo,
	}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	r.board.RegisterRoutes(mux, "/board")
	call := func(method, body string) reply {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, "/board/issues/"+card.ID, strings.NewReader(body)))
		return reply{Status: rec.Code, Header: rec.Header(), Body: rec.Body.String()}
	}
	link := func(rp reply) {
		t.Helper()
		if rp.Status != 200 || !strings.Contains(compact(t, rp.Body), `"board_id":20,"task_id":4802,"state":"ready","column_id":100`) {
			t.Fatalf("%d %s", rp.Status, rp.Body)
		}
	}
	link(call("GET", ""))
	call("PATCH", `{"title":"renamed","board_link":null}`)
	link(call("GET", ""))
	call("PATCH", `{"board_link":{"kind":"weeek","board_id":99,"task_id":1,"state":"done"}}`)
	link(call("GET", ""))
}

// The catalog of errors on every route that reads WEEEK: the same failure gets
// the same code on each, and nothing is written by a refused save.
func TestCatalog_EveryRouteThatReadsWEEEKAnswersTheSameFailureTheSameWay(t *testing.T) {
	routes := []struct{ name, method, path, body, weeek string }{
		{"R3", "GET", "/projects", "", "/tm/projects"},
		{"R5", "GET", "/columns?project_id=10", "", "/tm/boards"},
		{"R11", "GET", "/members", "", "/ws/members"},
		{"R12", "GET", "/tags", "", "/ws/tags"},
		{"R6", "POST", "", `{"project_id":10}`, "/tm/projects"},
		{"R7", "PUT", "", `{"project_id":11}`, "/tm/projects"},
	}
	failures := []struct {
		code   string
		status int
		action weeektest.Action
	}{
		{"token_rejected", 422, weeektest.Respond(401, "")},
		{"weeek_forbidden", 422, weeektest.Respond(403, "")},
		{"weeek_rate_limited", 429, weeektest.Respond(429, "")},
		{"weeek_unavailable", 502, weeektest.Respond(503, "")},
		{"weeek_bad_response", 502, weeektest.Respond(200, `{"success":false}`)},
	}
	for _, rt := range routes {
		for _, f := range failures {
			r := newRig(t, true)
			r.saveToken()
			if rt.name == "R7" {
				if rp := r.bind(settingsBody); rp.Status != 201 {
					t.Fatalf("setup: %d %s", rp.Status, rp.Body)
				}
			}
			r.world.AddRule(weeektest.Rule{Path: rt.weeek, Action: f.action})
			rp := r.do(rt.method, r.base()+rt.path, rt.body)
			if rp.Status != f.status || rp.code(t) != f.code {
				t.Errorf("%s with %s: %d %s", rt.name, f.code, rp.Status, rp.Body)
			}
			r.noTokenIn(rp)
			switch b, err := r.bindings.Get(bg, r.key()); rt.name {
			case "R6":
				if !errors.Is(err, binding.ErrNotFound) {
					t.Errorf("%s with %s wrote a binding: %v", rt.name, f.code, err)
				}
			case "R7":
				if err != nil || b.ProjectID != projA {
					t.Errorf("%s with %s changed the binding: %d %v", rt.name, f.code, b.ProjectID, err)
				}
			}
		}
		// Without a token every one of them says so.
		if rt.name != "R7" {
			r := newRig(t, true)
			if rp := r.do(rt.method, r.base()+rt.path, rt.body); rp.Status != 409 || rp.code(t) != "token_not_set" {
				t.Errorf("%s without a token: %d %s", rt.name, rp.Status, rp.Body)
			}
		}
	}
}
