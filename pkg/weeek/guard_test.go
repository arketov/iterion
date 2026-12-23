package weeek

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Guard tests of the integration (testing spec, "Охранные тесты"): they prove
// an absence — no branch on the kind of integration outside its packages, no
// second error tracker, no import that points the dependencies upward. Each
// has a pure check over a list of files, run on the real tree, and a negative
// control that feeds the same check a file built to break it: a guard that
// cannot fail guards nothing.
//
//	О4  the graph of imports (НФТ-4)
//	О5  the word "weeek" outside pkg/weeek (НФТ-4, ФТ-12): the list of the
//	    places of connection, closed, with the readers of the registrations
//	О7  the routes of the integration are exactly the eleven, no webhook (ФТ-12)
//	О6  no second error tracker (НФТ-6)

const modulePath = "github.com/arketov/iterion"

// goFile is a non-test Go file of the repository: where it is, what it
// imports, and whether its text names the integration.
type goFile struct {
	rel          string // slash path from the module root
	imports      []string
	mentionsWord bool // the text has "weeek" in any case
}

func (f goFile) dir() string { return path.Dir(f.rel) }

var (
	scanOnce  sync.Once
	scanFiles []goFile
	scanErr   error
)

// skippedDirs are not the working code of the module: vendored code, the
// worktrees of other work, the studio (TypeScript), fixtures, documents.
var skippedDirs = map[string]bool{
	"vendor": true, "node_modules": true, "studio": true, "testdata": true, "docs": true,
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// repoFiles reads the working (non-test) Go files of the module once.
func repoFiles(t *testing.T) []goFile {
	t.Helper()
	root := moduleRoot(t)
	scanOnce.Do(func() {
		fset := token.NewFileSet()
		scanErr = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if p != root && (skippedDirs[name] || strings.HasPrefix(name, ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			f := goFile{rel: filepath.ToSlash(rel), mentionsWord: strings.Contains(strings.ToLower(string(src)), "weeek")}
			// A file that does not parse (a template that happens to end in
			// .go) has no imports to check; the word is still looked for.
			if af, perr := parser.ParseFile(fset, p, src, parser.ImportsOnly); perr == nil {
				for _, im := range af.Imports {
					if v, uerr := strconv.Unquote(im.Path.Value); uerr == nil {
						f.imports = append(f.imports, v)
					}
				}
			}
			scanFiles = append(scanFiles, f)
			return nil
		})
	})
	if scanErr != nil {
		t.Fatalf("scan the module: %v", scanErr)
	}
	return scanFiles
}

func isStd(imp string) bool {
	first, _, _ := strings.Cut(imp, "/")
	return !strings.Contains(first, ".")
}

func inTree(rel, tree string) bool { return rel == tree || strings.HasPrefix(rel, tree+"/") }

// ---- О4: the graph of imports ----

// forbiddenForWeeek are the packages the integration must not import: the
// places of connection (they import it), the forge clients, the engine.
var forbiddenForWeeek = []string{
	"pkg/server", "pkg/cli", "cmd/iterion", "pkg/forge", "pkg/runtime", "pkg/runner",
}

// allowedFromWeeek are the packages of the repository the integration may
// import besides itself ("Направление зависимостей"): the native board and the
// vocabulary of move reasons, the sealed secrets, the guarded HTTP client, the
// log, the atomic write of files and the small helpers of the Mongo stores.
var allowedFromWeeek = []string{
	"pkg/dispatcher/native", "pkg/dispatcher/tracker", "pkg/secrets", "pkg/secure/httpdial",
	"pkg/log", "pkg/store", "pkg/internal/mongoutil", "pkg/internal/appinfo",
}

// mayImportWeeek are the three directories of shared code that connect the
// integration; only the files directly in them may import pkg/weeek/….
var mayImportWeeek = map[string]bool{"pkg/server": true, "pkg/cli": true, "cmd/iterion": true}

func importGraphViolations(files []goFile) []string {
	var out []string
	for _, f := range files {
		inWeeek := inTree(f.rel, "pkg/weeek")
		for _, imp := range f.imports {
			rel, ours := strings.CutPrefix(imp, modulePath+"/")
			switch {
			case ours && !inWeeek && inTree(rel, "pkg/weeek"):
				if !mayImportWeeek[f.dir()] {
					out = append(out, f.rel+" imports "+imp+": only pkg/server, pkg/cli and cmd/iterion may import the integration")
				}
			case ours && inWeeek && !inTree(rel, "pkg/weeek"):
				for _, bad := range forbiddenForWeeek {
					if inTree(rel, bad) {
						out = append(out, f.rel+" imports "+imp+": the integration must not import it")
					}
				}
				if !anyTree(rel, allowedFromWeeek) {
					out = append(out, f.rel+" imports "+imp+": not in the closed list of what the integration may import")
				}
			case !ours && inWeeek && !isStd(imp) && !strings.HasPrefix(imp, "go.mongodb.org/mongo-driver/v2"):
				out = append(out, f.rel+" imports "+imp+": an external package outside the closed list (the standard library and the Mongo driver)")
			}
		}
	}
	sort.Strings(out)
	return out
}

func anyTree(rel string, trees []string) bool {
	for _, t := range trees {
		if inTree(rel, t) {
			return true
		}
	}
	return false
}

func TestGuardO4_OnlyTheThreePlacesImportTheIntegrationAndItImportsNothingUpward(t *testing.T) {
	files := repoFiles(t)
	// The scan sees what it must: the integration's own files, a Mongo store
	// and a point of connection that imports the integration.
	var sawWorker, sawMongo, sawServerPoint bool
	for _, f := range files {
		sawWorker = sawWorker || f.rel == "pkg/weeek/worker/worker.go"
		sawMongo = sawMongo || (f.rel == "pkg/weeek/binding/mongo.go" && len(f.imports) > 0)
		if f.rel == "pkg/server/weeek_sync.go" {
			for _, imp := range f.imports {
				sawServerPoint = sawServerPoint || imp == modulePath+"/pkg/weeek"
			}
		}
	}
	if !sawWorker || !sawMongo || !sawServerPoint {
		t.Fatalf("the scan does not see the tree it guards: worker %v, mongo store %v, server point %v (%d files)", sawWorker, sawMongo, sawServerPoint, len(files))
	}
	if v := importGraphViolations(files); len(v) > 0 {
		t.Fatalf("the graph of imports of the integration is broken:\n  %s", strings.Join(v, "\n  "))
	}
}

// Negative control: the same check, fed an artificial list with each kind of
// violation (and one innocent file), names exactly the violations.
func TestGuardO4_TheCheckSeesEachKindOfViolation(t *testing.T) {
	m := modulePath + "/"
	files := []goFile{
		{rel: "pkg/weeek/reconcile/x.go", imports: []string{"context", m + "pkg/server"}},
		{rel: "pkg/weeek/worker/y.go", imports: []string{m + "pkg/runtime"}},
		{rel: "pkg/weeek/client/z.go", imports: []string{m + "pkg/dispatcher"}},
		{rel: "pkg/weeek/token/w.go", imports: []string{"github.com/getsentry/sentry-go"}},
		{rel: "pkg/dispatcher/x.go", imports: []string{m + "pkg/weeek/binding"}},
		{rel: "pkg/server/projects/x.go", imports: []string{m + "pkg/weeek"}},
		// Innocent: the three places, and the integration importing what it may.
		{rel: "pkg/server/weeek_sync.go", imports: []string{m + "pkg/weeek", m + "pkg/weeek/token"}},
		{rel: "pkg/cli/studio.go", imports: []string{m + "pkg/weeek/binding"}},
		{rel: "cmd/iterion/server.go", imports: []string{m + "pkg/weeek/binding"}},
		{rel: "pkg/weeek/binding/ok.go", imports: []string{"os", "go.mongodb.org/mongo-driver/v2/bson", m + "pkg/store", m + "pkg/weeek/client"}},
	}
	v := strings.Join(importGraphViolations(files), "\n")
	for _, want := range []string{
		"pkg/weeek/reconcile/x.go imports " + m + "pkg/server",
		"pkg/weeek/worker/y.go imports " + m + "pkg/runtime",
		"pkg/weeek/client/z.go imports " + m + "pkg/dispatcher: not in the closed list",
		"pkg/weeek/token/w.go imports github.com/getsentry/sentry-go",
		"pkg/dispatcher/x.go imports " + m + "pkg/weeek/binding",
		"pkg/server/projects/x.go imports " + m + "pkg/weeek",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("the check missed %q; it said:\n%s", want, v)
		}
	}
	for _, innocent := range []string{"pkg/server/weeek_sync.go", "pkg/cli/studio.go", "cmd/iterion/server.go", "pkg/weeek/binding/ok.go"} {
		if strings.Contains(v, innocent) {
			t.Errorf("the check flagged the innocent %s:\n%s", innocent, v)
		}
	}
}

// ---- О5 (without the routes): the word "weeek" outside pkg/weeek ----

// weeekPlaces is the closed list of the files outside pkg/weeek where the
// working Go code may name the integration: the points of connection 1, 2, 3,
// 4 and 5 ("Что подключается в общем коде"), the two constants of the move
// reasons, and the two readers of the registrations of the routes (the
// directories they read and the memory store that lets the reference see the
// routes without a network), and the files of the commands (point 6): the
// registration of each branch and what the commands do.
var weeekPlaces = map[string]string{
	"pkg/server/server_config.go":       "point 1: the field of the binding store",
	"pkg/server/server_lifecycle.go":    "point 2: the call that starts the worker, in both launch paths",
	"pkg/server/weeek_sync.go":          "point 2: the start of the worker",
	"pkg/server/server_routes.go":       "point 3: the one call that mounts the routes, in both modes",
	"pkg/server/weeek_routes.go":        "point 3: the mounting of the routes and the registrar of their types for the reference",
	"pkg/server/openapi_spec.go":        "the memory store of the bindings in the build of the reference without a network",
	"pkg/server/rest_inventory.go":      "reader of registrations: the directories the generator of the annex reads",
	"internal/routescan/routescan.go":   "reader of registrations: the directories of the tests of the reference and of the CLI paths",
	"pkg/cli/studio.go":                 "point 5: the file store beside the board of the local studio",
	"pkg/cli/workspace_studio.go":       "point 5: the same, per project of the workspace host",
	"cmd/iterion/server.go":             "points 1 and 4: the Mongo store, its schema and the field of the cloud",
	"cmd/iterion/weeek.go":              "point 6: the tree of the commands and the registration of `iterion weeek`",
	"cmd/iterion/remote_weeek.go":       "point 6: the registration of `iterion remote weeek`",
	"pkg/cli/weeek.go":                  "point 6: what the commands validate, print and exit with (both branches)",
	"pkg/cli/weeek_backend.go":          "point 6: the two backends of the commands: the routes of a server, the stores of the project",
	"pkg/dispatcher/tracker/tracker.go": "the two descriptive move reasons weeek_completed and weeek_moved",
}

func wordViolations(files []goFile) []string {
	var out []string
	for _, f := range files {
		if inTree(f.rel, "pkg/weeek") || !f.mentionsWord {
			continue
		}
		if _, ok := weeekPlaces[f.rel]; !ok {
			out = append(out, f.rel+" names the integration and is not a place of connection")
		}
	}
	sort.Strings(out)
	return out
}

func TestGuardO5_TheWordIsOnlyInTheClosedListOfPlaces(t *testing.T) {
	files := repoFiles(t)
	if v := wordViolations(files); len(v) > 0 {
		t.Fatalf("the integration is named outside the closed list of the places of connection:\n  %s", strings.Join(v, "\n  "))
	}
	// The list is not stale: every place still names the integration (a place
	// that stopped doing so leaves a hole the list would hide).
	byRel := map[string]goFile{}
	for _, f := range files {
		byRel[f.rel] = f
	}
	for place := range weeekPlaces {
		if f, ok := byRel[place]; !ok || !f.mentionsWord {
			t.Errorf("%s is on the list of places but does not name the integration (or is gone): remove it from the list", place)
		}
	}
	// And the webhook package never does (the sync polls; there is no
	// receiver of WEEEK webhooks).
	for _, f := range files {
		if inTree(f.rel, "pkg/webhooks") && f.mentionsWord {
			t.Errorf("%s names WEEEK: the integration has no webhook receiver", f.rel)
		}
	}
}

// Negative control: an artificial file with the word in the engine, in
// pkg/forge and in a server file that is not a place is found; a place is not.
func TestGuardO5_TheCheckSeesTheWordWhereItDoesNotBelong(t *testing.T) {
	files := []goFile{
		{rel: "pkg/runtime/engine.go", mentionsWord: true},
		{rel: "pkg/forge/board.go", mentionsWord: true},
		{rel: "pkg/server/server_routes.go", mentionsWord: true},
		{rel: "pkg/webhooks/deliver.go", mentionsWord: true},
		{rel: "pkg/server/weeek_sync.go", mentionsWord: true},
		{rel: "pkg/weeek/worker/worker.go", mentionsWord: true},
		{rel: "pkg/forge/quiet.go", mentionsWord: false},
	}
	v := strings.Join(wordViolations(files), "\n")
	for _, want := range []string{"pkg/runtime/engine.go", "pkg/forge/board.go", "pkg/server/server_routes.go", "pkg/webhooks/deliver.go"} {
		if !strings.Contains(v, want) {
			t.Errorf("the check missed %s; it said:\n%s", want, v)
		}
	}
	for _, innocent := range []string{"pkg/server/weeek_sync.go", "pkg/weeek/worker/worker.go", "pkg/forge/quiet.go"} {
		if strings.Contains(v, innocent) {
			t.Errorf("the check flagged the innocent %s", innocent)
		}
	}
}

// ---- О6: no second error tracker ----

var trackerImport = regexp.MustCompile(`(?i)sentry|bugsnag|rollbar|airbrake|honeybadger|raygun|/errtrack`)
var trackerDir = regexp.MustCompile(`(?i)sentry|bugsnag|rollbar|airbrake|honeybadger|raygun|errtrack`)

// trackerViolations: the integration imports no package that ships errors to
// an outside service — errors reach pkg/errtrack through the log only — and
// the tree has no tracker package but pkg/errtrack.
func trackerViolations(files []goFile) []string {
	var out []string
	dirs := map[string]bool{}
	for _, f := range files {
		if inTree(f.rel, "pkg/weeek") {
			for _, imp := range f.imports {
				if trackerImport.MatchString(imp) {
					out = append(out, f.rel+" imports "+imp+": errors reach the tracker through the log, not by a call")
				}
			}
		}
		if strings.HasPrefix(f.rel, "pkg/") {
			parts := strings.Split(f.dir(), "/")
			// pkg/<name> and pkg/<name>/<sub>: a tracker package is a package
			// of the tree, not a vendored one.
			for i := 1; i < len(parts) && i <= 2; i++ {
				if trackerDir.MatchString(parts[i]) {
					dirs[strings.Join(parts[:i+1], "/")] = true
				}
			}
		}
	}
	for d := range dirs {
		if d != "pkg/errtrack" {
			out = append(out, d+" is a second error-tracking package: extend pkg/errtrack instead")
		}
	}
	sort.Strings(out)
	return out
}

func TestGuardO6_TheIntegrationReachesTheTrackerOnlyThroughTheLog(t *testing.T) {
	files := repoFiles(t)
	sawTracker := false
	for _, f := range files {
		sawTracker = sawTracker || inTree(f.rel, "pkg/errtrack")
	}
	if !sawTracker {
		t.Fatal("the scan does not see pkg/errtrack: the check of the tree guards nothing")
	}
	if v := trackerViolations(files); len(v) > 0 {
		t.Fatalf("a second way to the error tracker:\n  %s", strings.Join(v, "\n  "))
	}
}

func TestGuardO6_TheCheckSeesAnArtificialTrackerImportAndPackage(t *testing.T) {
	files := []goFile{
		{rel: "pkg/errtrack/errtrack.go"},
		{rel: "pkg/weeek/reconcile/x.go", imports: []string{"github.com/getsentry/sentry-go"}},
		{rel: "pkg/weeek/worker/y.go", imports: []string{modulePath + "/pkg/errtrack"}},
		{rel: "pkg/weeek/client/ok.go", imports: []string{"net/http", modulePath + "/pkg/log"}},
		{rel: "pkg/errreport/send.go"},
		{rel: "pkg/weeek/bugsnagish/z.go"},
	}
	v := strings.Join(trackerViolations(files), "\n")
	for _, want := range []string{
		"pkg/weeek/reconcile/x.go imports github.com/getsentry/sentry-go",
		"pkg/weeek/worker/y.go imports " + modulePath + "/pkg/errtrack",
		"pkg/weeek/bugsnagish is a second error-tracking package",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("the check missed %q; it said:\n%s", want, v)
		}
	}
	if strings.Contains(v, "pkg/weeek/client/ok.go") || strings.Contains(v, "pkg/errtrack is a second") {
		t.Errorf("the check flagged an innocent file or pkg/errtrack itself:\n%s", v)
	}
}
