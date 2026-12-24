package weeek

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// О7 (testing spec, "Охранные тесты"): there is no receiver of WEEEK webhooks.
// The set of the routes the integration registers is exactly eleven, R1…R12
// without R4 (there is no list of boards); the word
// "webhook" is not in its working code; the package opens no listener of its
// own. The sync polls (ФТ-12). Like the other guards it is a pure check over a
// list of sources, run on the real tree, with a negative control.

// srcFile is a non-test Go file of pkg/weeek with its comments cut off (a
// comment may say "no webhook"; the code may not name one).
type srcFile struct {
	rel  string
	code string
}

var (
	lineComment = regexp.MustCompile(`(?m)//.*$`)
	// literalRoute reads one literal registration the way the generator of the
	// annex of the routes does.
	literalRoute = regexp.MustCompile(`(?i:mux)\.Handle(?:Func)?\("(?:([A-Z]+) )?(/[^"]*)"`)
	// anyRegistration is every call that registers a route, whatever its
	// pattern is made of.
	anyRegistration = regexp.MustCompile(`\.Handle(?:Func)?\(`)
	// listeners are the ways a package opens an HTTP listener of its own.
	listeners = regexp.MustCompile(`net\.Listen\(|ListenAndServe|http\.Server\{|httptest\.NewServer|\.Serve\(`)
)

// wantRoutes are the eleven routes of the contract (contracts.md, "Маршруты").
var wantRoutes = []string{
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

// fakeServerDir is the test support that plays WEEEK itself: it is a listener
// by nature and not a receiver of anything WEEEK sends.
const fakeServerDir = "pkg/weeek/weeektest"

func routeViolations(files []srcFile) []string {
	var out []string
	var registered []string
	for _, f := range files {
		if w := strings.Index(strings.ToLower(f.code), "webhook"); w >= 0 {
			out = append(out, f.rel+" names a webhook: the sync polls and has no receiver")
		}
		if !inTree(f.rel, fakeServerDir) {
			if loc := listeners.FindString(f.code); loc != "" {
				out = append(out, f.rel+" opens a listener of its own ("+loc+")")
			}
		}
		literal := literalRoute.FindAllStringSubmatch(f.code, -1)
		for _, m := range literal {
			registered = append(registered, strings.TrimSpace(m[1]+" "+m[2]))
		}
		// A registration the literal scan cannot read is a route this guard
		// cannot count.
		calls := len(anyRegistration.FindAllString(f.code, -1))
		if hidden := calls - len(literal); hidden > 0 {
			out = append(out, f.rel+": a registration with a pattern that is not one literal — spell the route as one string on mux.Handle")
		}
	}
	sort.Strings(registered)
	want := append([]string(nil), wantRoutes...)
	sort.Strings(want)
	if strings.Join(registered, "\n") != strings.Join(want, "\n") {
		out = append(out, "the routes registered by the integration are not the eleven of the contract:\n    got  "+strings.Join(registered, "\n         ")+"\n    want "+strings.Join(want, "\n         "))
	}
	sort.Strings(out)
	return out
}

// pkgFiles reads the non-test Go files of pkg/weeek.
func pkgFiles(t *testing.T) []srcFile {
	t.Helper()
	root := moduleRoot(t)
	var out []srcFile
	err := filepath.WalkDir(filepath.Join(root, "pkg", "weeek"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, srcFile{rel: filepath.ToSlash(rel), code: lineComment.ReplaceAllString(string(raw), "")})
		return nil
	})
	if err != nil {
		t.Fatalf("read pkg/weeek: %v", err)
	}
	return out
}

func TestGuardO7_TheRoutesAreExactlyTheElevenAndThereIsNoWebhook(t *testing.T) {
	files := pkgFiles(t)
	// The scan sees what it guards: the handlers and the fake server.
	var sawAPI, sawFake bool
	for _, f := range files {
		sawAPI = sawAPI || f.rel == "pkg/weeek/api/api.go"
		sawFake = sawFake || inTree(f.rel, fakeServerDir)
	}
	if !sawAPI || !sawFake {
		t.Fatalf("the scan does not see the tree it guards: handlers %v, fake server %v (%d files)", sawAPI, sawFake, len(files))
	}
	if v := routeViolations(files); len(v) > 0 {
		t.Fatalf("the routes of the integration are not the eleven or there is a receiver of webhooks:\n  %s", strings.Join(v, "\n  "))
	}
}

// Negative control: the same check, fed artificial sources — a twelfth route for
// a webhook, the list of boards coming back, a route spelled so the scan cannot
// read it, the word in code, a listener — names each; the eleven routes alone
// pass.
func TestGuardO7_TheCheckSeesAWebhookRouteAndAListener(t *testing.T) {
	var all strings.Builder
	for _, r := range wantRoutes {
		all.WriteString("mux.Handle(\"" + r + "\", h, doc)\n")
	}
	base := srcFile{rel: "pkg/weeek/api/api.go", code: all.String() + "type Registrar interface {\n\tHandle(pattern string, h http.Handler)\n}\n"}
	if v := routeViolations([]srcFile{base}); len(v) != 0 {
		t.Fatalf("the eleven routes alone were flagged: %v", v)
	}
	cases := map[string]srcFile{
		"a twelfth route":       {rel: "pkg/weeek/api/hook.go", code: `mux.Handle("POST /api/webhooks/weeek", h, doc)`},
		"the list of boards":    {rel: "pkg/weeek/api/boards.go", code: `mux.Handle("GET /api/teams/{id}/weeek-binding/boards", h, doc)`},
		"a route not literal":   {rel: "pkg/weeek/api/dyn.go", code: `mux.Handle("GET "+path, h, doc)`},
		"the word in code":      {rel: "pkg/weeek/reconcile/x.go", code: `var webhookSecret = ""`},
		"a listener of its own": {rel: "pkg/weeek/worker/srv.go", code: `http.ListenAndServe(":9000", nil)`},
	}
	for name, extra := range cases {
		v := strings.Join(routeViolations([]srcFile{base, extra}), "\n")
		if !strings.Contains(v, extra.rel) && !strings.Contains(v, "not the eleven") {
			t.Errorf("%s: the check missed it; it said:\n%s", name, v)
		}
	}
	// A route missing from the eleven is found too.
	short := srcFile{rel: "pkg/weeek/api/api.go", code: strings.Join(strings.Split(all.String(), "\n")[1:], "\n")}
	if v := routeViolations([]srcFile{short}); len(v) == 0 {
		t.Error("a missing route was not found")
	}
	// The fake server may open a listener: it plays WEEEK.
	fake := srcFile{rel: "pkg/weeek/weeektest/server.go", code: `ts := httptest.NewServer(h)`}
	if v := routeViolations([]srcFile{base, fake}); len(v) != 0 {
		t.Errorf("the fake server was flagged: %v", v)
	}
}
