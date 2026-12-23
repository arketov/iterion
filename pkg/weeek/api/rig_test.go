package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/httpx"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/errtrack"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/ops"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// The rig: the real handlers over the real operations, the real client over
// the fake WEEEK server, the memory store of the bindings, the native board of
// a temporary directory and a sealed secret store in memory. Only the shared
// code the point of connection owns is a stand-in: the sign-in, the rights and
// the audit line are small functions a test steers.

var (
	t0 = time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)

	bg = context.Background()
)

// The fixture of the fake WEEEK.
const (
	projA     = int64(10)
	boardA    = int64(20)
	colTodo   = int64(100)
	colDone   = int64(101)
	colReview = int64(102)
	boardA2   = int64(22)
	colSecond = int64(120)
	projB     = int64(11)
	boardB    = int64(21)
	colOther  = int64(110)
	teamKey   = "team-1"
	// The second board has two columns named "Second" and a "todo", so the
	// union of the names has a duplicate and a name on two boards.
	colSecondAgain = int64(121)
	colTodoAgain   = int64(122)
	// The participants of the workspace; memberA is the owner of the token.
	memberA = "3f0a9c1e-5b7d-4c2a-8e61-9d4b7a2c0f13"
	memberB = "7b21d4aa-0c3e-45f1-9a02-6e8d1f5c4b70"
	tagBug  = int64(31)
	tagFeat = int64(32)
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// auditLine is one line the handlers wrote.
type auditLine struct {
	Team, Action, Target, TargetID string
	Meta                           map[string]any
}

type rig struct {
	t        *testing.T
	local    bool
	world    *weeektest.World
	srv      *weeektest.Server
	tok      string
	clock    *clock
	bindings *binding.LocalStore
	secrets  *secrets.MemoryGenericSecretStore
	sealer   secrets.Sealer
	board    *native.Store
	mux      *http.ServeMux
	docs     map[string]RouteDoc
	patterns []string

	mu     sync.Mutex
	audits []auditLine
	// noBoard makes the native board resolver answer nil.
	noBoard bool
	// The seams a test replaces by a wrapper that fails; nil is the real one.
	storeOverride   binding.Store
	secretsOverride token.Store
	boardOverride   native.BoardStore
	// noSealer is the state "no sealing mechanism".
	noSealer bool
}

func newRig(t *testing.T, local bool) *rig {
	t.Helper()
	w := weeektest.NewWorld()
	tok := weeektest.RandomToken(t)
	w.AcceptToken(tok, "operator token")
	w.AddProject(weeektest.ProjectSpec{ID: projA, Name: "Разработка"})
	w.AddBoard(weeektest.BoardSpec{ID: boardA, ProjectID: projA, Name: "Спринт"})
	w.AddColumn(weeektest.ColumnSpec{ID: colTodo, BoardID: boardA, Name: "Todo"})
	w.AddColumn(weeektest.ColumnSpec{ID: colDone, BoardID: boardA, Name: "Finished"})
	w.AddColumn(weeektest.ColumnSpec{ID: colReview, BoardID: boardA, Name: "Review"})
	w.AddBoard(weeektest.BoardSpec{ID: boardA2, ProjectID: projA, Name: "Second board"})
	w.AddColumn(weeektest.ColumnSpec{ID: colSecond, BoardID: boardA2, Name: "Second"})
	w.AddColumn(weeektest.ColumnSpec{ID: colSecondAgain, BoardID: boardA2, Name: "SECOND"})
	w.AddColumn(weeektest.ColumnSpec{ID: colTodoAgain, BoardID: boardA2, Name: " todo "})
	w.AddProject(weeektest.ProjectSpec{ID: projB, Name: "Other"})
	w.AddBoard(weeektest.BoardSpec{ID: boardB, ProjectID: projB, Name: "Other board"})
	w.AddColumn(weeektest.ColumnSpec{ID: colOther, BoardID: boardB, Name: "Other column"})
	w.AddMember(weeektest.MemberSpec{ID: memberA, FirstName: "Иван", LastName: "Петров", MiddleName: "Сергеевич"})
	w.AddMember(weeektest.MemberSpec{ID: memberB, FirstName: "Мария", LastName: "Сидорова"})
	w.SetTokenOwner(tok, memberA)
	w.AddTag(weeektest.TagSpec{ID: tagBug, Title: "bug"})
	w.AddTag(weeektest.TagSpec{ID: tagFeat, Title: "feature"})
	srv := weeektest.NewServer(t, w)

	board, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("native store: %v", err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sealer, err := secrets.NewAESGCMSealer(key)
	if err != nil {
		t.Fatalf("sealer: %v", err)
	}
	r := &rig{
		t: t, local: local, world: w, srv: srv, tok: tok, clock: &clock{t: t0},
		secrets: secrets.NewMemoryGenericSecretStore(), sealer: sealer, board: board,
		mux: http.NewServeMux(), docs: map[string]RouteDoc{},
	}
	r.bindings = binding.NewMemoryStore(binding.WithClock(r.clock.Now))

	r.mount()
	return r
}

// mount (re)builds the operations and the handlers. The sealer state is read
// here.
func (r *rig) mount() {
	r.t.Helper()
	var sealer secrets.Sealer = r.sealer
	if r.noSealer {
		sealer = nil
	}
	var store binding.Store = r.bindings
	if r.storeOverride != nil {
		store = r.storeOverride
	}
	var secretStore token.Store = r.secrets
	if r.secretsOverride != nil {
		secretStore = r.secretsOverride
	}
	o, err := ops.New(ops.Deps{
		Bindings: store,
		Boards: func(string) native.BoardStore {
			switch {
			case r.noBoard:
				return nil
			case r.boardOverride != nil:
				return r.boardOverride
			}
			return r.board
		},
		Secrets: secretStore, Sealer: sealer, Now: r.clock.Now,
		Client: client.Options{Env: func(k string) string {
			if k == client.EnvAPIURL {
				return r.srv.URL()
			}
			return ""
		}},
	})
	if err != nil {
		r.t.Fatalf("ops: %v", err)
	}
	r.mux = http.NewServeMux()
	r.docs = map[string]RouteDoc{}
	r.patterns = nil
	New(Deps{
		Ops:   o,
		Local: r.local,
		Auth:  func(h http.Handler) http.Handler { return h },
		CanView: func(req *http.Request, _ string) bool {
			role := req.Header.Get("X-Test-Role")
			return role == "member" || role == "manager"
		},
		CanManage: func(req *http.Request, _ string) bool { return req.Header.Get("X-Test-Role") == "manager" },
		Actor:     func(*http.Request) string { return "operator-1" },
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
		Audit: func(_ *http.Request, team, action, target, targetID string, meta map[string]any) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.audits = append(r.audits, auditLine{Team: team, Action: action, Target: target, TargetID: targetID, Meta: meta})
		},
	}).Mount(registrar{r})
}

// registrar is the test registrar: it mounts on a ServeMux and keeps the
// description of each route.
type registrar struct{ r *rig }

func (g registrar) Handle(pattern string, h http.Handler, doc RouteDoc) {
	g.r.mux.Handle(pattern, h)
	g.r.docs[pattern] = doc
	g.r.patterns = append(g.r.patterns, pattern)
}

func (r *rig) key() string {
	if r.local {
		return LocalKey
	}
	return teamKey
}

func (r *rig) base() string { return "/api/teams/" + r.key() + "/weeek-binding" }

// reply is a recorded answer.
type reply struct {
	Status int
	Header http.Header
	Body   string
}

// do sends a request to the mux; headers are key, value pairs. In the cloud
// rig the caller is a manager unless the pairs say otherwise.
func (r *rig) do(method, path, body string, hdr ...string) reply {
	r.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if !r.local {
		req.Header.Set("X-Test-Role", "manager")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	return reply{Status: rec.Code, Header: rec.Header(), Body: rec.Body.String()}
}

// json decodes the body into a generic map.
func (rp reply) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(rp.Body), &m); err != nil {
		t.Fatalf("the body is not JSON: %v\n%s", err, rp.Body)
	}
	return m
}

func (rp reply) code(t *testing.T) string {
	t.Helper()
	s, _ := rp.json(t)["error_code"].(string)
	return s
}

func (r *rig) putToken(value string) reply {
	r.t.Helper()
	b, _ := json.Marshal(map[string]string{"token": value})
	return r.do("PUT", r.base()+"/token", string(b))
}

// saveToken saves the token of the rig through R2 and fails the test unless
// it was accepted.
func (r *rig) saveToken() {
	r.t.Helper()
	if rp := r.putToken(r.tok); rp.Status != 200 {
		r.t.Fatalf("R2: %d %s", rp.Status, rp.Body)
	}
}

const settingsBody = `{"project_id":10,"import_rules":[{"column_name":"Todo","state":"inbox"}],"status_map":[{"state":"backlog","column_name":"Todo"},{"state":"done","column_name":"Finished"}],"interval_seconds":120}`

// bind creates the binding of the rig through R6.
func (r *rig) bind(body string) reply {
	r.t.Helper()
	return r.do("POST", r.base(), body)
}

func (r *rig) lines() []auditLine {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]auditLine(nil), r.audits...)
}

func (r *rig) actions() []string {
	var out []string
	for _, l := range r.lines() {
		out = append(out, l.Action)
	}
	return out
}

// paths are the paths of the requests the fake WEEEK has seen since from.
func (r *rig) paths(from int) []string {
	var out []string
	for _, e := range r.world.Log()[from:] {
		out = append(out, e.Path)
	}
	return out
}

// requests is the number of requests the fake WEEEK has seen.
func (r *rig) requests() int { return len(r.world.Log()) }

func (r *rig) binding() binding.Binding {
	r.t.Helper()
	b, err := r.bindings.Get(bg, r.key())
	if err != nil {
		r.t.Fatalf("binding: %v", err)
	}
	return b
}

// suspend puts a suspension on the binding the way a pass does: claim, then
// suspend under the lease, then release.
func (r *rig) suspend(reason binding.SuspendedReason) {
	r.t.Helper()
	b := r.binding()
	claimed, ok, err := r.bindings.Claim(bg, r.key(), b.LastSyncedAt, r.clock.Now(), "replica-a", binding.LeaseTTL)
	if err != nil || !ok {
		r.t.Fatalf("claim: %v %v", ok, err)
	}
	pass := binding.PassRef{Owner: "replica-a", ProjectID: claimed.ProjectID}
	if applied, err := r.bindings.Suspend(bg, r.key(), pass, reason, r.clock.Now()); err != nil || !applied {
		r.t.Fatalf("suspend: %v %v", applied, err)
	}
	if err := r.bindings.Release(bg, r.key(), "replica-a"); err != nil {
		r.t.Fatalf("release: %v", err)
	}
}

// pass records the end of a pass with the given outcome.
func (r *rig) pass(outcome binding.Outcome, mutate func(*binding.Result)) {
	r.t.Helper()
	b := r.binding()
	claimed, ok, err := r.bindings.Claim(bg, r.key(), b.LastSyncedAt, r.clock.Now(), "replica-a", binding.LeaseTTL)
	if err != nil || !ok {
		r.t.Fatalf("claim: %v %v", ok, err)
	}
	res := binding.Result{LastPass: binding.LastPass{
		StartedAt: r.clock.Now(), FinishedAt: r.clock.Now().Add(1500 * time.Millisecond), Outcome: outcome,
	}}
	if mutate != nil {
		mutate(&res)
	}
	pass := binding.PassRef{Owner: "replica-a", ProjectID: claimed.ProjectID}
	if err := r.bindings.RecordResult(bg, r.key(), pass, res); err != nil {
		r.t.Fatalf("record result: %v", err)
	}
	if err := r.bindings.Release(bg, r.key(), "replica-a"); err != nil {
		r.t.Fatalf("release: %v", err)
	}
}
