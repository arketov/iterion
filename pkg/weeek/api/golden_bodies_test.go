package api

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Г3: the successful bodies of R2…R12 (there is no R4) and the body of the error of every row of
// the catalog the handlers produce (status, error_code, text), with the
// violations of validation_failed for every code of both layers. The 404 with
// no code is the answer of the general code and not of a route, so no handler
// produces it. A 5xx carries `internal server error` and loses the ids of
// correlation, which are random. The expected text was written from the
// contract ("Каталог ошибок", "Сохранение настроек") before the run.
func TestAnswerBodies_MatchGoldenG3(t *testing.T) {
	type tc struct {
		name  string
		label string
		cloud bool
		setup func(r *rig)
		req   func(r *rig) reply
	}
	withToken := func(r *rig) { r.saveToken() }
	withBinding := func(r *rig) { r.saveToken(); r.bind(settingsBody) }
	// onWEEEK saves the token and then makes WEEEK answer a path as given.
	onWEEEK := func(path string, a weeektest.Action) func(r *rig) {
		return func(r *rig) { withToken(r); r.world.AddRule(weeektest.Rule{Path: path, Action: a}) }
	}
	get := func(p string) func(r *rig) reply { return func(r *rig) reply { return r.do("GET", r.base()+p, "") } }
	post := func(p, body string) func(r *rig) reply {
		return func(r *rig) reply { return r.do("POST", r.base()+p, body) }
	}
	put := func(p, body string) func(r *rig) reply {
		return func(r *rig) reply { return r.do("PUT", r.base()+p, body) }
	}
	// Every code of the first layer a body can break, in one request.
	const layer1 = `{"project_id":0,"interval_seconds":30,` +
		`"import_rules":[{"column_name":"Todo","state":""},{"column_name":"  ","state":"inbox"},{"column_name":"Баги","state":"inbox"},{"column_name":" баги ","state":"backlog"}],` +
		`"assignee_members":[{"id":" "},{"id":"M-1"},{"id":"m-1"}],` +
		`"status_map":[{"state":"","column_name":"A"},{"state":"ready","column_name":""},{"state":"done","column_name":"Done"},{"state":"done","column_name":"Closed"},{"state":"review","column_name":"done"}],` +
		`"tag_map":[{"tag_id":0,"label":"a"},{"tag_id":31,"label":" "},{"tag_id":32,"label":"bug"},{"tag_id":32,"label":"defect"},{"tag_id":33,"label":"bug"}],` +
		`"comment_prefix":"{{who}} "}`
	// Every code of the second layer, in one request.
	const layer2 = `{"project_id":999,"import_rules":[{"column_name":"Todo","state":"ready2"}],` +
		`"assignee_members":[{"id":"11111111-0000-4000-8000-000000000000"}],` +
		`"status_map":[{"state":"made_up","column_name":"Todo"}],"tag_map":[{"tag_id":99,"label":"x"}]}`
	const whole = `{"project_id":10,"import_rules":[{"column_name":"Todo","state":"inbox"}],"assignee_filter":false,` +
		`"assignee_members":[{"id":"` + memberB + `"}],` +
		`"status_map":[{"state":"backlog","column_name":"Todo"},{"state":"done","column_name":"Finished"}],` +
		`"tag_map":[{"tag_id":31,"label":"defect"}],"mark_completed_on_done":true,"close_on_completed":false,` +
		`"comments_from_weeek":true,"comments_to_weeek":true,"comment_prefix":"[{{bot}}] ","interval_seconds":300}`
	failStoreWith := func(err error) func(r *rig) {
		return func(r *rig) { r.storeOverride = failStore{Store: r.bindings, err: err}; r.mount() }
	}
	cases := []tc{
		{"a first token", "R2", false, nil, func(r *rig) reply { return r.putToken(r.tok) }},
		{"the projects", "R3", false, withToken, get("/projects")},
		{"the column names of a project", "R5", false, withToken, get("/columns?project_id=10")},
		{"the column names with a board that is not read", "R5", false, func(r *rig) {
			withToken(r)
			r.world.AddRule(weeektest.Rule{Path: "/tm/board-columns", Query: map[string]string{"boardId": "22"}, Action: weeektest.Respond(503, "")})
		}, get("/columns?project_id=10")},
		{"the participants", "R11", false, withToken, get("/members")},
		{"the tags", "R12", false, withToken, get("/tags")},
		{"a binding created from the whole record", "R6", false, withToken, post("", whole)},
		{"a binding created from the project alone", "R6", false, withToken, post("", `{"project_id":10}`)},
		{"the settings replaced", "R7", false, func(r *rig) { withBinding(r); r.step() },
			put("", `{"project_id":10,"interval_seconds":300,"status_map":[{"state":"backlog","column_name":"Todo"},{"state":"done","column_name":"Finished"}]}`)},
		{"enabled", "R8", false, func(r *rig) { withBinding(r); r.step() }, post("/enable", "")},
		{"disabled", "R9", false, func(r *rig) {
			withBinding(r)
			r.step()
			r.do("POST", r.base()+"/enable", "")
			r.step()
		}, post("/disable", "")},
		{"deleted", "R10", false, withBinding, func(r *rig) reply { return r.do("DELETE", r.base(), "") }},

		{"an unknown field", "R6", false, withToken, post("", `{"project_id":10,"board_id":20}`)},
		{"a missing project", "R6", false, withToken, post("", `{}`)},
		{"a missing query parameter", "R5", false, withToken, get("/columns")},
		{"a token of a wrong form", "R2", false, nil, put("/token", `{"token":"has space"}`)},
		{"violations of the first layer", "R6", false, nil, post("", layer1)},
		{"an interval above the ceiling", "R6", false, nil, post("", `{"project_id":10,"interval_seconds":400000000}`)},
		{"violations of the second layer", "R6", false, withToken, post("", layer2)},
		{"the owner of the token is not a participant", "R6", false, func(r *rig) {
			withToken(r)
			r.world.SetTokenOwner(r.tok, "ffffffff-0000-4000-8000-000000000000")
		}, post("", `{"project_id":10}`)},
		{"not a member", "R1", true, nil, func(r *rig) reply { return r.do("GET", r.base(), "", "X-Test-Role", "none") }},
		{"a member who does not manage", "R8", true, nil, func(r *rig) reply { return r.do("POST", r.base()+"/enable", "", "X-Test-Role", "member") }},
		{"another key locally", "R1", false, nil, func(r *rig) reply { return r.do("GET", "/api/teams/other/weeek-binding", "") }},
		{"no binding to replace", "R7", false, withToken, put("", settingsBody)},
		{"no binding to enable", "R8", false, withToken, post("/enable", "")},
		{"no binding to disable", "R9", false, withToken, post("/disable", "")},
		{"WEEEK has no such project", "R5", false, onWEEEK("/tm/boards", weeektest.Respond(404, "")), get("/columns?project_id=10")},
		{"a second binding", "R6", false, withBinding, post("", settingsBody)},
		{"no token is saved", "R3", false, nil, get("/projects")},
		{"a token WEEEK does not accept", "R2", false, nil, put("/token", `{"token":"wkt_not_a_token"}`)},
		{"a token with no access", "R3", false, onWEEEK("/tm/projects", weeektest.Respond(403, "")), get("/projects")},
		{"a record that does not open", "R3", false, func(r *rig) {
			withToken(r)
			other := make([]byte, 32)
			other[0] = 7
			sealer, err := secrets.NewAESGCMSealer(other)
			if err != nil {
				t.Fatal(err)
			}
			r.sealer = sealer
			r.mount()
		}, get("/projects")},
		{"an address that differs from the lock", "R3", false, func(r *rig) {
			m, err := token.New(r.secrets, r.sealer, r.key())
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Save(bg, token.SaveInput{Value: r.tok, APIHost: "elsewhere.example"}); err != nil {
				t.Fatal(err)
			}
		}, get("/projects")},
		{"a rate limit", "R3", false, onWEEEK("/tm/projects", weeektest.Respond(429, "", "Retry-After", "7")), get("/projects")},
		{"WEEEK is unavailable", "R3", false, onWEEEK("/tm/projects", weeektest.Respond(503, "")), get("/projects")},
		{"an answer not by the contract", "R3", false, onWEEEK("/tm/projects", weeektest.Respond(200, `{"success":false}`)), get("/projects")},
		{"no sealing mechanism", "R2", false, func(r *rig) { r.noSealer = true; r.mount() }, func(r *rig) reply { return r.putToken(r.tok) }},
		{"the store of the bindings is down", "R1", false, failStoreWith(errors.New("connection refused")), get("")},
		{"the native board cannot be read", "R6", false, func(r *rig) { withToken(r); r.noBoard = true; r.mount() }, post("", settingsBody)},
		{"the binding file is busy", "R1", false, failStoreWith(binding.ErrFileBusy), get("")},
		{"the binding file cannot be read", "R1", false, failStoreWith(binding.ErrFileUnreadable), get("")},
	}
	var out strings.Builder
	for _, c := range cases {
		r := newRig(t, !c.cloud)
		if c.setup != nil {
			c.setup(r)
		}
		rp := c.req(r)
		r.noTokenIn(rp)
		out.WriteString("## " + c.name + "\n" + c.label + " -> " + strconv.Itoa(rp.Status) + "\n")
		if ra := rp.Header.Get("Retry-After"); ra != "" {
			out.WriteString("Retry-After: " + ra + "\n")
		}
		if body := compact(t, rp.Body); body != "" {
			out.WriteString(body + "\n")
		} else {
			out.WriteString("(no body)\n")
		}
		out.WriteString("\n")
	}
	compareGolden(t, "answer_bodies.golden", out.String())
}
