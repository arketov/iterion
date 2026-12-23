package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/routescan"
	"github.com/arketov/iterion/internal/sweepwalk"
	"github.com/arketov/iterion/pkg/auth"
	"github.com/arketov/iterion/pkg/identity"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// The point of connection 3 of the WEEEK sync: one call that mounts the REST of
// the binding in both modes, only with a binding store, through a registrar
// that also hands the descriptions of the types to the reference.

var weeekRouteList = []string{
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

func weeekSealer(t *testing.T) secrets.Sealer {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	sealer, err := secrets.NewAESGCMSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	return sealer
}

// weeekDo sends a request through the whole handler of the server (the Origin
// gate and the sign-in included), the way a client does.
func weeekDo(srv *Server, method, path, body string, hdr ...string) *httptest.ResponseRecorder {
	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	var req *http.Request
	if rd != nil {
		req = httptest.NewRequest(method, path, rd)
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func registeredRoutes(srv *Server) map[string]bool {
	out := map[string]bool{}
	for _, r := range srv.mux.Routes() {
		out[r.Method+" "+r.Pattern] = true
	}
	return out
}

// Without the binding store the routes are not mounted: every path is the 404
// of the general code, with no error_code of a route.
func TestWeeekRoutes_AreNotMountedWithoutTheBindingStore(t *testing.T) {
	srv, _ := weeekServer(t, false, nil)
	for _, route := range weeekRouteList {
		if registeredRoutes(srv)[route] {
			t.Errorf("%s is mounted with no binding store", route)
		}
	}
	rec := weeekDo(srv, "GET", "/api/teams/local/weeek-binding", "")
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "error_code") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

// With the store the eleven routes are mounted, in the local mode and without any
// cloud stores, and nothing is asked of WEEEK by mounting them.
func TestWeeekRoutes_AreMountedWithTheBindingStoreInTheLocalMode(t *testing.T) {
	before := client.ProcessCounters()
	srv, _ := weeekServer(t, true, nil)
	got := registeredRoutes(srv)
	for _, route := range weeekRouteList {
		if !got[route] {
			t.Errorf("%s is not mounted", route)
		}
	}
	rec := weeekDo(srv, "GET", "/api/teams/local/weeek-binding", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"binding":null`) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	// Another key is the coded 404 of the route, not the 404 of the general code.
	rec = weeekDo(srv, "GET", "/api/teams/other/weeek-binding", "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"error_code":"unknown_team"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if after := client.ProcessCounters(); after != before {
		t.Fatalf("mounting and reading the state made calls to WEEEK: %+v -> %+v", before, after)
	}
}

// ФТ-2.2 on the real server: the sequence R2 → R3 → R5 → R11 → R12 → R6 → R8
// as the screen drives it, over the secret file and the native board of a local studio
// and a fake WEEEK. The token is never in an answer.
func TestWeeekRoutes_TheSequenceOnTheRealServer(t *testing.T) {
	world := weeektest.NewWorld()
	tok := weeektest.RandomToken(t)
	world.AcceptToken(tok, "operator")
	world.AddProject(weeektest.ProjectSpec{ID: 10, Name: "Project"})
	world.AddBoard(weeektest.BoardSpec{ID: 20, ProjectID: 10, Name: "Board"})
	world.AddColumn(weeektest.ColumnSpec{ID: 100, BoardID: 20, Name: "Todo"})
	world.AddColumn(weeektest.ColumnSpec{ID: 101, BoardID: 20, Name: "Finished"})
	// The owner of the token is a member of the workspace: a creation that
	// names no participant takes it.
	const owner = "3f0a9c1e-5b7d-4c2a-8e61-9d4b7a2c0f13"
	world.AddMember(weeektest.MemberSpec{ID: owner, FirstName: "Test", LastName: "Owner"})
	world.SetTokenOwner(tok, owner)
	world.AddTag(weeektest.TagSpec{ID: 31, Title: "bug"})
	fake := weeektest.NewServer(t, world)
	fake.Setenv(t)

	srv, _ := weeekServer(t, true, func(c *Config) { c.Sealer = weeekSealer(t) })
	var all []string
	step := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		rec := weeekDo(srv, method, "/api/teams/local/weeek-binding"+path, body)
		all = append(all, rec.Body.String())
		if rec.Code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, rec.Code, want, rec.Body.String())
		}
		return rec
	}
	step("PUT", "/token", `{"token":"`+tok+`"}`, 200)
	step("GET", "/projects", "", 200)
	step("GET", "/columns?project_id=10", "", 200)
	step("GET", "/members", "", 200)
	step("GET", "/tags", "", 200)
	created := step("POST", "", `{"project_id":10,"import_rules":[{"column_name":"Todo","state":"inbox"}],"status_map":[{"state":"backlog","column_name":"Todo"},{"state":"done","column_name":"Finished"}]}`, 201)
	if !strings.Contains(created.Body.String(), `"health":"disabled"`) {
		t.Fatalf("a new binding is disabled: %s", created.Body.String())
	}
	enabled := step("POST", "/enable", "", 200)
	var doc struct {
		TokenSet bool `json:"token_set"`
		Binding  struct {
			Enabled bool   `json:"enabled"`
			Health  string `json:"health"`
		} `json:"binding"`
	}
	if err := json.Unmarshal(enabled.Body.Bytes(), &doc); err != nil || !doc.TokenSet || !doc.Binding.Enabled || doc.Binding.Health != "waiting" {
		t.Fatalf("%v %s", err, enabled.Body.String())
	}
	stored, err := srv.cfg.WeeekBindings.Get(context.Background(), "local")
	if err != nil || !stored.Enabled || len(stored.StatusMap) != 2 || len(stored.ImportRules) != 1 || len(stored.AssigneeMembers) != 1 {
		t.Fatalf("the record: %+v %v", stored, err)
	}
	for _, body := range all {
		if weeektest.ContainsToken(body, tok) {
			t.Fatalf("the token is in an answer: %s", body)
		}
	}
}

// A change request with an Origin the deployment does not know is refused
// before the handler, on every changing route; a request with none (the CLI)
// reaches it; a read is not gated.
func TestWeeekRoutes_ChangingRequestsPassTheOriginCheck(t *testing.T) {
	world := weeektest.NewWorld()
	fake := weeektest.NewServer(t, world)
	fake.Setenv(t)
	srv, _ := weeekServer(t, true, func(c *Config) { c.Sealer = weeekSealer(t) })
	base := "/api/teams/local/weeek-binding"
	for _, c := range []struct{ method, path, body string }{
		{"PUT", "/token", `{"token":"wkt_abc"}`},
		{"POST", "", `{"project_id":1}`},
		{"PUT", "", `{"project_id":1}`},
		{"POST", "/enable", ""},
		{"POST", "/disable", ""},
		{"DELETE", "", ""},
	} {
		rec := weeekDo(srv, c.method, base+c.path, c.body, "Origin", "https://evil.example")
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s with a foreign Origin: %d %s", c.method, c.path, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "weeek") {
			t.Errorf("the refusal came from the handler: %s", rec.Body.String())
		}
	}
	if n := len(world.Log()); n != 0 {
		t.Fatalf("a refused request reached WEEEK %d times", n)
	}
	// No Origin: the handler answers (here, its own coded 404).
	rec := weeekDo(srv, "POST", base+"/enable", "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"binding_not_found"`) {
		t.Fatalf("no Origin: %d %s", rec.Code, rec.Body.String())
	}
	// A read with a foreign Origin is not gated by it.
	if rec := weeekDo(srv, "GET", base, "", "Origin", "https://evil.example"); rec.Code != http.StatusOK {
		t.Fatalf("a read: %d %s", rec.Code, rec.Body.String())
	}
}

// The cloud's two rungs are the ladder of every team route: a viewer reads, an
// admin of the team manages, the role config_editor and a stranger pass neither;
// a super-admin passes both.
func TestWeeekRights_AreTheLadderOfTheOtherTeamRoutes(t *testing.T) {
	s := newOrgTestServer(t)
	ctx := context.Background()
	if _, err := s.authStore().CreateTeam(ctx, identity.Team{ID: "t1", Name: "t1", Slug: "t1", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for user, role := range map[string]identity.Role{
		"u-viewer": identity.RoleViewer, "u-admin": identity.RoleAdmin, "u-config": identity.RoleConfigEditor, "u-stranger": "",
	} {
		if _, err := s.authStore().CreateUser(ctx, identity.User{ID: user, Email: user + "@fixture", Status: identity.UserStatusActive}); err != nil {
			t.Fatal(err)
		}
		if role == "" {
			continue
		}
		if err := s.authStore().UpsertMembership(ctx, identity.Membership{UserID: user, TeamID: "t1", Role: role, JoinedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	as := func(user string, super bool) *http.Request {
		r := httptest.NewRequest("GET", "/x", nil)
		id := auth.Identity{UserID: user, IsSuperAdmin: super, Credential: auth.CredentialAccessToken}
		return r.WithContext(auth.WithIdentity(ctx, id))
	}
	for _, c := range []struct {
		name         string
		req          *http.Request
		view, manage bool
	}{
		{"a viewer", as("u-viewer", false), true, false},
		{"an admin of the team", as("u-admin", false), true, true},
		{"a config editor", as("u-config", false), false, false},
		{"a stranger", as("u-stranger", false), false, false},
		{"a super-admin", as("admin", true), true, true},
	} {
		if got := s.weeekCanView(c.req, "t1"); got != c.view {
			t.Errorf("%s: member rung %v, want %v", c.name, got, c.view)
		}
		if got := s.weeekCanManage(c.req, "t1"); got != c.manage {
			t.Errorf("%s: manager rung %v, want %v", c.name, got, c.manage)
		}
	}
	if got := s.weeekActor(as("u-admin", false)); got != "u-admin" {
		t.Errorf("the actor is %q", got)
	}
}

// The registrar files the description of the types of each route in the
// registry of the reference, and every key of that registry is a recorded route
// (the check of the static registry, extended to the descriptions that arrive
// as data).
func TestWeeekRoutes_EveryDescriptionHandedOverIsARecordedRoute(t *testing.T) {
	srv, _ := weeekServer(t, true, nil)
	docs := srv.mux.documented()
	if len(docs) != len(weeekRouteList) {
		t.Fatalf("%d descriptions for %d routes", len(docs), len(weeekRouteList))
	}
	recorded := registeredRoutes(srv)
	for key, op := range docs {
		if !recorded[key] {
			t.Errorf("the description %q names no recorded route", key)
		}
		if op.description == "" || len(op.errors) == 0 || op.errorBody == nil {
			t.Errorf("%s: the description is incomplete: %+v", key, op)
		}
	}
	if q := docs["GET /api/teams/{id}/weeek-binding/columns"].query; len(q) != 1 || q[0].name != "project_id" || q[0].schemaType != "integer" {
		t.Errorf("R5 query: %+v", q)
	}
}

// The reference built with no network and no database carries the routes with
// their types: the memory store of the bindings is wired into its build.
func TestOpenAPISpec_CarriesTheRoutesOfTheBindingWithTheirTypes(t *testing.T) {
	doc, err := BuildOpenAPISpec()
	if err != nil {
		t.Fatal(err)
	}
	paths := doc["paths"].(map[string]any)
	for _, route := range weeekRouteList {
		method, pat, _ := strings.Cut(route, " ")
		item, ok := paths[toOpenAPIPath(pat)].(map[string]any)
		if !ok {
			t.Fatalf("%s is not in the spec", route)
		}
		op, ok := item[strings.ToLower(method)].(map[string]any)
		if !ok {
			t.Fatalf("%s is not in the spec", route)
		}
		if op["description"] == nil {
			t.Errorf("%s has no description", route)
		}
		responses, _ := op["responses"].(map[string]any)
		if _, ok := responses["403"]; !ok {
			t.Errorf("%s declares no 403: %v", route, responses)
		}
	}
	get := paths["/api/teams/{id}/weeek-binding"].(map[string]any)["get"].(map[string]any)
	ok200 := get["responses"].(map[string]any)["200"].(map[string]any)
	if ref := ok200["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)["$ref"]; ref != "#/components/schemas/WeeekState" {
		t.Errorf("R1 answers %v", ref)
	}
	if _, has := paths["/api/teams/{id}/weeek-binding"].(map[string]any)["delete"].(map[string]any)["responses"].(map[string]any)["204"]; !has {
		t.Error("R10 declares no 204")
	}
	comps := doc["components"].(map[string]any)["schemas"].(map[string]any)
	state := comps["WeeekState"].(map[string]any)
	required, _ := state["required"].([]string)
	if !containsAll(required, "token_set", "binding") {
		t.Errorf("WeeekState required = %v: token_set and binding are always in the answer (null when unknown)", required)
	}
	for _, name := range []string{"WeeekSettings", "WeeekImportRule", "WeeekStatusRow", "WeeekPass", "WeeekCounters", "WeeekError", "WeeekDegraded", "WeeekTokenRequest",
		"WeeekProjects", "WeeekColumns", "WeeekMembers", "WeeekTags", "WeeekViolation", "WeeekErrorBody"} {
		if _, ok := comps[name]; !ok {
			t.Errorf("component %s is missing", name)
		}
	}
	// The token appears in one request body and in no answer type.
	for name, c := range comps {
		if !strings.HasPrefix(name, "Weeek") || name == "WeeekTokenRequest" {
			continue
		}
		if props, _ := c.(map[string]any)["properties"].(map[string]any); props["token"] != nil {
			t.Errorf("%s carries a token field", name)
		}
	}
}

// The readers of the registrations see the routes the integration's package
// registers: the scanner of the tests of the reference and of the reachability
// of the CLI paths, and the generator of the annex of routes, each reading the
// directory of the handlers (ОВ-8.1).
func TestRegistrationReaders_SeeTheRoutesOfTheIntegrationPackage(t *testing.T) {
	root := sweepwalk.ModuleRoot(t)
	scanned := map[string]bool{}
	for _, r := range routescan.ServedRouteTable(t, root) {
		scanned[r.Method+" "+r.Pattern] = true
	}
	for _, route := range weeekRouteList {
		if !scanned[route] {
			t.Errorf("the source scan of the tests misses %s", route)
		}
	}

	inv, err := scanRouteInventory(filepath.Join(root, "pkg", "server"), filepath.Join(root, "pkg", "weeek", "api"))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, r := range inv {
		found[r.Method+" "+r.Pattern] = r.Rung
	}
	for _, route := range weeekRouteList {
		rung, ok := found[route]
		if !ok {
			t.Errorf("the generator of the annex misses %s", route)
		} else if rung != "session" {
			t.Errorf("%s reads rung %q", route, rung)
		}
	}
	// The generator reads the same directories by itself.
	annex, err := GenerateRESTInventoryAnnex(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range weeekRouteList {
		_, pat, _ := strings.Cut(route, " ")
		if !strings.Contains(string(annex), "`"+pat+"`") {
			t.Errorf("the annex does not list %s", pat)
		}
	}
}
