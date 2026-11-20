package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/auth"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/identity"
)

// teamBoardsFixture is the production cloud mounts over one filesystem board
// PER TEAM, so a card of tenant-A is genuinely absent from tenant-B's board —
// what makes "invisible" and "missing" the same 404.
func teamBoardsFixture(t *testing.T) (*Server, *httptest.Server, map[string]*native.Store) {
	t.Helper()
	srv, _ := newRunScopeServer(t)
	boards := map[string]*native.Store{}
	for _, team := range []string{"tenant-A", "tenant-B"} {
		b, err := native.NewStore(t.TempDir())
		if err != nil {
			t.Fatalf("native board store: %v", err)
		}
		boards[team] = b
	}
	srv.cfg.CloudBoardFor = func(team string) native.BoardStore {
		if b, ok := boards[team]; ok {
			return b
		}
		return nil
	}
	srv.registerCloudBoardRoutes()
	return srv, fullStack(t, srv), boards
}

// doBoard runs one request through the auth chain with the bearer for id (none
// when withToken is false) and returns the status and the body.
func doBoard(t *testing.T, srv *Server, ts *httptest.Server, method, path, body string, id auth.Identity, withToken bool) (int, string) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, ts.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if withToken {
		token, _, err := srv.signer.IssueAccess(id)
		if err != nil {
			t.Fatalf("mint bearer: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func TestIssueEventsRoute_AViewerOfTheTeamReadsTheCardsJournal(t *testing.T) {
	srv, ts, boards := teamBoardsFixture(t)
	card, err := boards["tenant-A"].Create(native.Issue{Title: "journal"})
	if err != nil {
		t.Fatal(err)
	}
	viewer := roleGateCaller("u-viewer-a", "tenant-A", identity.RoleViewer)
	for _, id := range []string{card.ID, strings.TrimPrefix(card.ID, "native:")} {
		code, body := doBoard(t, srv, ts, http.MethodGet, "/api/v1/native/issues/"+id+"/events", "", viewer, true)
		if code != http.StatusOK {
			t.Fatalf("a viewer reading the events by %q = %d %s, want 200", id, code, body)
		}
		var out struct {
			Events []native.Event `json:"events"`
		}
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatalf("body: %v: %s", err, body)
		}
		if len(out.Events) == 0 || out.Events[0].Type != native.EvtIssueCreated || out.Events[0].IssueID != card.ID {
			t.Errorf("events = %+v, want the card's creation first", out.Events)
		}
	}
}

func TestIssueEventsRoute_ACardOfAnotherTeamAnswersLikeAMissingOne(t *testing.T) {
	srv, ts, boards := teamBoardsFixture(t)
	card, err := boards["tenant-A"].Create(native.Issue{Title: "team A only"})
	if err != nil {
		t.Fatal(err)
	}
	outsider := roleGateCaller("u-member-b", "tenant-B", identity.RoleMember)
	codeHidden, bodyHidden := doBoard(t, srv, ts, http.MethodGet, "/api/v1/native/issues/"+card.ID+"/events", "", outsider, true)
	codeMissing, bodyMissing := doBoard(t, srv, ts, http.MethodGet, "/api/v1/native/issues/native:00000000-0000-0000-0000-00000000dead/events", "", outsider, true)
	if codeHidden != http.StatusNotFound || codeMissing != http.StatusNotFound {
		t.Fatalf("invisible=%d missing=%d, want 404 for both (never 403)", codeHidden, codeMissing)
	}
	if !strings.Contains(bodyHidden, "issue not found") || !strings.Contains(bodyMissing, "issue not found") {
		t.Errorf("bodies %q / %q must both say 'issue not found'", bodyHidden, bodyMissing)
	}
	if strings.Contains(bodyHidden, card.ID) {
		t.Errorf("the 404 leaks the id of the other team's card: %s", bodyHidden)
	}
}

func TestIssueEventsRoute_WithoutASessionIs401(t *testing.T) {
	srv, ts, _ := teamBoardsFixture(t)
	code, body := doBoard(t, srv, ts, http.MethodGet, "/api/v1/native/issues/native:x/events", "", auth.Identity{}, false)
	if code != http.StatusUnauthorized {
		t.Fatalf("no session = %d %s, want 401", code, body)
	}
}

func TestCloudRESTComment_AuthorIsTheSignedInEmailAndTheBodyAuthorIsIgnored(t *testing.T) {
	srv, ts, boards := teamBoardsFixture(t)
	card, err := boards["tenant-A"].Create(native.Issue{Title: "talk"})
	if err != nil {
		t.Fatal(err)
	}
	alice := auth.Identity{UserID: "u-member-a", Email: "alice@example.com", TeamID: "tenant-A", OrgID: "org-1", Role: identity.RoleMember}
	code, body := doBoard(t, srv, ts, http.MethodPost, "/api/v1/native/issues/"+card.ID+"/comments", `{"body":"hello","author":"bob"}`, alice, true)
	if code != http.StatusOK {
		t.Fatalf("POST comment = %d %s", code, body)
	}
	var iss native.Issue
	if err := json.Unmarshal([]byte(body), &iss); err != nil {
		t.Fatal(err)
	}
	if len(iss.Comments) != 1 || iss.Comments[0].Author != "alice@example.com" {
		t.Fatalf("comments = %+v, want one comment by alice@example.com (the body's bob is not used)", iss.Comments)
	}
	// The event of the comment names the same author.
	evs, err := boards["tenant-A"].ListIssueEvents(card.ID)
	if err != nil {
		t.Fatal(err)
	}
	var seen bool
	for _, e := range evs {
		if e.Type == native.EvtIssueComment && e.Payload["author"] == "alice@example.com" {
			seen = true
		}
	}
	if !seen {
		t.Errorf("no issue_comment_added by alice@example.com in %+v", evs)
	}
}

// The formula is the run notes': email, then user id, then "operator".
func TestNoteAuthorFromContext_EmailThenUserIDThenOperator(t *testing.T) {
	for name, tc := range map[string]struct {
		ctx  context.Context
		want string
	}{
		"email":       {auth.WithIdentity(context.Background(), auth.Identity{UserID: "u1", Email: "alice@example.com"}), "alice@example.com"},
		"no email":    {auth.WithIdentity(context.Background(), auth.Identity{UserID: "u1"}), "u1"},
		"no identity": {context.Background(), "operator"},
	} {
		r := httptest.NewRequest(http.MethodPost, "/x", nil).WithContext(tc.ctx)
		if got := noteAuthorFromContext(r); got != tc.want {
			t.Errorf("%s: author = %q, want %q", name, got, tc.want)
		}
	}
}

// The route is published: a path of the spec with a get that answers 200 with
// the events envelope — the exception beside dependency-graph.
func TestOpenAPI_CarriesTheIssueEventsRoute(t *testing.T) {
	doc, err := BuildOpenAPISpec()
	if err != nil {
		t.Fatal(err)
	}
	paths := doc["paths"].(map[string]any)
	item, ok := paths["/api/v1/native/issues/{id}/events"].(map[string]any)
	if !ok {
		t.Fatal("/api/v1/native/issues/{id}/events is not in the spec")
	}
	get, ok := item["get"].(map[string]any)
	if !ok {
		t.Fatalf("no get on the events path: %v", item)
	}
	raw, _ := json.Marshal(get)
	if !strings.Contains(string(raw), "IssueEventsResponse") {
		t.Errorf("the 200 response does not reference IssueEventsResponse: %s", raw)
	}
	if _, ok := item["parameters"]; !ok {
		t.Error("the path parameter id is not declared")
	}
}
