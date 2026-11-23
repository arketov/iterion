package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arketov/iterion/internal/httpx"
	"github.com/arketov/iterion/internal/pathredact"
)

// The open-by-absolute-path contract (server-open-contract.md, ST-2.1…2.21):
// POST /api/files/open answers an absolute path inside the project with the
// file's path RELATIVE to the project, and refuses a `.bot` whose real path is
// outside it with the code outside_project.

const (
	openAbsOutsideMarker = "OUTSIDE_MARKER=do-not-serve-from-outside"
	openAbsInsideMarker  = "INSIDE_MARKER=do-not-serve-config"
	openAbsFlowSource    = "workflow ok:\n  entry: done\n"
)

// openAbsFixture is the project of the contract's test plan: a project folder
// with the files below, a folder Outside/ next to it, and a neighbour folder
// whose name starts with the project's name.
type openAbsFixture struct {
	base      string // parent of all three folders, symlink-free
	root      string // the project
	outside   string // base/Outside
	neighbour string // base/<project>-neighbour
	srv       *Server
}

func newOpenAbsFixture(t *testing.T) *openAbsFixture {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &openAbsFixture{
		base:      tmp,
		root:      filepath.Join(tmp, "proj"),
		outside:   filepath.Join(tmp, "Outside"),
		neighbour: filepath.Join(tmp, "proj-neighbour"),
	}
	writeUnitFixture(t, f.root, map[string]string{
		"flow.bot":                openAbsFlowSource,
		"bots/loose.bot":          openAbsFlowSource,
		"Sub/Flow.bot":            openAbsFlowSource,
		"Sub/Other.bot":           openAbsFlowSource,
		"workflows/x.bot":         openAbsFlowSource,
		"bots/pack/main.bot":      unitFixtureMain,
		"bots/pack/lib/nodes.bot": unitFixtureNodes,
		"bots/diag.bot":           "workflow w:\n  entry: done\n  %%%\n",
		".env":                    openAbsInsideMarker,
		"notes.txt":               openAbsInsideMarker,
	})
	// A file the reader refuses whole: not text it reads.
	if err := os.WriteFile(filepath.Join(f.root, "bots", "refused.bot"), []byte{0xff, 0xfe, 0x00, 'b', 'o', 't'}, 0o644); err != nil {
		t.Fatal(err)
	}
	writeUnitFixture(t, f.outside, map[string]string{
		"Out.bot": openAbsOutsideMarker + "\n" + openAbsFlowSource,
		".env":    openAbsOutsideMarker,
	})
	writeUnitFixture(t, f.neighbour, map[string]string{"Near.bot": openAbsFlowSource})
	f.srv = &Server{cfg: Config{WorkDir: f.root}}
	return f
}

// abs is the absolute path of a `/`-form project-relative name.
func (f *openAbsFixture) abs(rel string) string {
	return filepath.Join(f.root, filepath.FromSlash(rel))
}

// link creates a symbolic link at linkPath (absolute) to target, skipping the
// test where the host does not allow it.
func openAbsLink(t *testing.T, target, linkPath string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, linkPath); err != nil {
		t.Skipf("no symlink on this host: %v", err)
	}
}

// openAbsAnswer is the open answer, decoded loosely so a test reads exactly
// the fields the contract names.
type openAbsAnswer struct {
	Code              int
	Raw               string
	ErrorCode         string
	Error             string
	Path              string   `json:"path"`
	ConfirmedDiskPath string   `json:"confirmed_disk_path"`
	Diagnostics       []string `json:"diagnostics"`
	Bindable          *bool    `json:"bindable"`
	ReadRefusal       any      `json:"read_refusal"`
	Unit              *struct {
		Root string `json:"root"`
	} `json:"unit"`
}

func openAbs(t *testing.T, s *Server, path string) openAbsAnswer {
	t.Helper()
	rec := postOpen(t, s, path)
	a := openAbsAnswer{Code: rec.Code, Raw: rec.Body.String()}
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	var e struct {
		ErrorCode string `json:"error_code"`
		Error     string `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	a.ErrorCode, a.Error = e.ErrorCode, e.Error
	return a
}

// wantOutside asserts the outside_project refusal and that nothing of the file
// is in the body. (The project's location is judged separately, with the host
// path redaction installed: TestOpenOutsideProject_BodyCarriesNoProjectRoot.)
func (f *openAbsFixture) wantOutside(t *testing.T, label string, a openAbsAnswer) {
	t.Helper()
	if a.Code != http.StatusBadRequest || a.ErrorCode != "outside_project" {
		t.Errorf("%s: status %d error_code %q, want 400 outside_project; body %s", label, a.Code, a.ErrorCode, a.Raw)
	}
	if !strings.HasPrefix(a.Error, "path is outside the project: ") {
		t.Errorf("%s: error %q, want the outside-project text", label, a.Error)
	}
	for _, leak := range []string{openAbsOutsideMarker, `"source"`, `"document"`} {
		if strings.Contains(a.Raw, leak) {
			t.Errorf("%s: body leaks %q: %s", label, leak, a.Raw)
		}
	}
}

func (f *openAbsFixture) wantOpened(t *testing.T, label string, a openAbsAnswer, wantPath string) {
	t.Helper()
	if a.Code != http.StatusOK {
		t.Fatalf("%s: status %d, want 200; body %s", label, a.Code, a.Raw)
	}
	if a.Path != wantPath {
		t.Errorf("%s: path %q, want %q", label, a.Path, wantPath)
	}
}

// listedNamesOf is the names GET /api/files gives for the server's project.
func listedNamesOf(t *testing.T, s *Server) []string {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleListFiles(rec, httptest.NewRequest(http.MethodGet, "/api/files", nil))
	var out listFilesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode list: %v\n%s", err, rec.Body.String())
	}
	return listedNames(out.Files)
}

func containsName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

// ST-2.1: the path of an absolute request equals the `name` the list gives; the
// answer is the one the relative request with that path gets; a repeat is the
// same answer.
func TestOpenAbsolute_PathEqualsTheListedNameAndMatchesTheRelativeAnswer(t *testing.T) {
	f := newOpenAbsFixture(t)
	names := listedNamesOf(t, f.srv)
	for _, name := range []string{"flow.bot", "bots/loose.bot"} {
		if !containsName(names, name) {
			t.Fatalf("fixture: the list does not name %q: %v", name, names)
		}
		first := openAbs(t, f.srv, f.abs(name))
		f.wantOpened(t, name, first, name)
		rel := openAbs(t, f.srv, first.Path)
		if first.Raw != rel.Raw {
			t.Errorf("%s: the absolute answer differs from the relative one:\nabs: %s\nrel: %s", name, first.Raw, rel.Raw)
		}
		if again := openAbs(t, f.srv, f.abs(name)); again.Raw != first.Raw {
			t.Errorf("%s: a repeat answers otherwise:\nfirst: %s\nagain: %s", name, first.Raw, again.Raw)
		}
	}
}

// ST-2.2: a relative request is answered as sent, no normalisation.
func TestOpenRelative_PathIsAnsweredAsSent(t *testing.T) {
	f := newOpenAbsFixture(t)
	for _, p := range []string{"Sub/Flow.bot", "./Sub/Flow.bot"} {
		a := openAbs(t, f.srv, p)
		f.wantOpened(t, p, a, p)
		if a.ConfirmedDiskPath != f.abs("Sub/Flow.bot") {
			t.Errorf("%s: confirmed_disk_path %q, want the real path of the file", p, a.ConfirmedDiskPath)
		}
	}
}

// ST-2.3: a file the list does not name (outside the search directories) is
// named from the project root all the same.
func TestOpenAbsolute_FilesTheListDoesNotNameAreNamedFromTheProjectRoot(t *testing.T) {
	f := newOpenAbsFixture(t)
	names := listedNamesOf(t, f.srv)
	for _, name := range []string{"workflows/x.bot", "Sub/Flow.bot"} {
		if containsName(names, name) {
			t.Fatalf("fixture: the list names %q", name)
		}
		a := openAbs(t, f.srv, f.abs(name))
		f.wantOpened(t, name, a, name)
		if rel := openAbs(t, f.srv, name); rel.Raw != a.Raw {
			t.Errorf("%s: the relative request answers otherwise:\nabs: %s\nrel: %s", name, a.Raw, rel.Raw)
		}
	}
}

// ST-2.4: a bot in several files answers a relative path and unit root, and
// the diagnostics of a single file are named by the new path.
func TestOpenAbsolute_BotInSeveralFilesAndDiagnosticsAreNamedRelative(t *testing.T) {
	f := newOpenAbsFixture(t)
	a := openAbs(t, f.srv, f.abs("bots/pack/main.bot"))
	f.wantOpened(t, "pack", a, "bots/pack/main.bot")
	if a.Unit == nil || a.Unit.Root != "bots/pack" {
		t.Errorf("unit.root %+v, want bots/pack", a.Unit)
	}
	if rel := openAbs(t, f.srv, "bots/pack/main.bot"); rel.Raw != a.Raw {
		t.Errorf("the relative request answers otherwise:\nabs: %s\nrel: %s", a.Raw, rel.Raw)
	}

	d := openAbs(t, f.srv, f.abs("bots/diag.bot"))
	f.wantOpened(t, "diag", d, "bots/diag.bot")
	if len(d.Diagnostics) == 0 {
		t.Fatalf("fixture: no diagnostics for the broken file: %s", d.Raw)
	}
	for _, line := range d.Diagnostics {
		if !strings.HasPrefix(line, "bots/diag.bot") || strings.Contains(line, f.root) {
			t.Errorf("diagnostic %q is not named by the answer's path", line)
		}
	}
}

// ST-2.5: a file the reader did not take whole still answers 200, not bindable,
// with the relative path.
func TestOpenAbsolute_RefusedReadStaysBindableFalseWithRelativePath(t *testing.T) {
	f := newOpenAbsFixture(t)
	a := openAbs(t, f.srv, f.abs("bots/refused.bot"))
	f.wantOpened(t, "refused", a, "bots/refused.bot")
	if a.Bindable == nil || *a.Bindable {
		t.Errorf("bindable %v, want false: %s", a.Bindable, a.Raw)
	}
	if a.ReadRefusal == nil {
		t.Errorf("no read_refusal: %s", a.Raw)
	}
	if rel := openAbs(t, f.srv, "bots/refused.bot"); rel.Raw != a.Raw {
		t.Errorf("the relative request answers otherwise:\nabs: %s\nrel: %s", a.Raw, rel.Raw)
	}
}

// ST-2.6: a link to a file inside the project is named by the link's own name,
// as the list names it.
func TestOpenAbsolute_LinkToAFileIsNamedByTheLinksName(t *testing.T) {
	f := newOpenAbsFixture(t)
	openAbsLink(t, f.abs("Sub/Flow.bot"), f.abs("Alias.bot"))
	openAbsLink(t, f.abs("Sub/Other.bot"), f.abs("bots/Link.bot"))
	names := listedNamesOf(t, f.srv)
	for _, name := range []string{"Alias.bot", "bots/Link.bot"} {
		if !containsName(names, name) {
			t.Fatalf("fixture: the list does not name the link %q: %v", name, names)
		}
		a := openAbs(t, f.srv, f.abs(name))
		f.wantOpened(t, name, a, name)
		if rel := openAbs(t, f.srv, name); rel.Raw != a.Raw {
			t.Errorf("%s: the relative request answers otherwise:\nabs: %s\nrel: %s", name, a.Raw, rel.Raw)
		}
	}
}

// ST-2.7: a link to a file outside — the list names it — is refused with
// outside_project, absolute and relative, and the file is not read.
func TestOpenFile_LinkToAFileOutsideTheProjectIsOutsideProject(t *testing.T) {
	f := newOpenAbsFixture(t)
	openAbsLink(t, filepath.Join(f.outside, "Out.bot"), f.abs("Link.bot"))
	openAbsLink(t, f.outside, f.abs("OutDir"))
	if !containsName(listedNamesOf(t, f.srv), "Link.bot") {
		t.Fatal("fixture: the list does not name Link.bot")
	}
	for label, p := range map[string]string{
		"abs link":     f.abs("Link.bot"),
		"rel link":     "Link.bot",
		"abs via dir":  f.abs("OutDir/Out.bot"),
		"rel via dir":  "OutDir/Out.bot",
		"rel via dots": "Sub/../OutDir/Out.bot",
	} {
		f.wantOutside(t, label, openAbs(t, f.srv, p))
	}
}

// The refusal text quotes the requested path, which starts at the project root
// for an absolute request; the server's client-error redaction (installed by
// New, here by hand and removed after) takes the host's location out, so the
// body names no root of the project. The redactor is process-wide: this test
// does not run in parallel.
func TestOpenOutsideProject_BodyCarriesNoProjectRoot(t *testing.T) {
	httpx.SetErrorRedactor(pathredact.Host)
	t.Cleanup(func() { httpx.SetErrorRedactor(nil) })
	f := newOpenAbsFixture(t)
	for label, p := range map[string]string{
		"outside":   filepath.Join(f.outside, "Out.bot"),
		"neighbour": filepath.Join(f.neighbour, "Near.bot"),
	} {
		a := openAbs(t, f.srv, p)
		f.wantOutside(t, label, a)
		for _, root := range []string{f.root, f.base} {
			if strings.Contains(a.Raw, root) {
				t.Errorf("%s: body carries the location %q: %s", label, root, a.Raw)
			}
		}
	}
}

// ST-2.8: a `.bot` outside the project, existing.
func TestOpenAbsolute_ExistingBotOutsideTheProjectIsOutsideProject(t *testing.T) {
	f := newOpenAbsFixture(t)
	f.wantOutside(t, "Outside/Out.bot", openAbs(t, f.srv, filepath.Join(f.outside, "Out.bot")))
}

// ST-2.9: a missing `.bot` outside the project, and one in the neighbour whose
// name starts like the project's, are outside_project, not 404.
func TestOpenAbsolute_MissingBotOutsideTheProjectIsOutsideProjectNotNotFound(t *testing.T) {
	f := newOpenAbsFixture(t)
	f.wantOutside(t, "missing outside", openAbs(t, f.srv, filepath.Join(f.outside, "Missing.bot")))
	f.wantOutside(t, "missing in neighbour", openAbs(t, f.srv, filepath.Join(f.neighbour, "Missing.bot")))
	f.wantOutside(t, "existing in neighbour", openAbs(t, f.srv, filepath.Join(f.neighbour, "Near.bot")))
}

// ST-2.10: names that are not `.bot`, inside the project, existing or not.
func TestOpenAbsolute_NonWorkflowNamesInsideTheProjectAreNotWorkflowFile(t *testing.T) {
	f := newOpenAbsFixture(t)
	writeUnitFixture(t, f.root, map[string]string{"x.bot.yaml": openAbsInsideMarker, "pack.botz": openAbsInsideMarker})
	for _, name := range []string{".env", "notes.txt", "x.bot.yaml", "pack.botz", "missing.env", "missing.txt"} {
		a := openAbs(t, f.srv, f.abs(name))
		if a.Code != http.StatusBadRequest || a.ErrorCode != "not_workflow_file" {
			t.Errorf("%s: status %d error_code %q, want 400 not_workflow_file; body %s", name, a.Code, a.ErrorCode, a.Raw)
		}
		if strings.Contains(a.Raw, openAbsInsideMarker) {
			t.Errorf("%s: body carries the file's content: %s", name, a.Raw)
		}
	}
}

// ST-2.11: the same names outside the project are not_workflow_file too — the
// name is judged before the path.
func TestOpenAbsolute_NonWorkflowNamesOutsideTheProjectAreNotWorkflowFile(t *testing.T) {
	f := newOpenAbsFixture(t)
	for _, p := range []string{filepath.Join(f.outside, ".env"), filepath.Join(f.outside, "x.txt")} {
		a := openAbs(t, f.srv, p)
		if a.Code != http.StatusBadRequest || a.ErrorCode != "not_workflow_file" {
			t.Errorf("%s: status %d error_code %q, want 400 not_workflow_file; body %s", p, a.Code, a.ErrorCode, a.Raw)
		}
		if strings.Contains(a.Raw, openAbsOutsideMarker) {
			t.Errorf("%s: body carries the file's content: %s", p, a.Raw)
		}
	}
}

// ST-2.12: a `.bot` link to a config file is judged by what it resolves to: not
// a workflow inside the project, outside the project outside it.
func TestOpenFile_BotLinkToAConfigFileIsJudgedByWhereItResolves(t *testing.T) {
	f := newOpenAbsFixture(t)
	openAbsLink(t, f.abs(".env"), f.abs("a.bot"))
	openAbsLink(t, filepath.Join(f.outside, ".env"), f.abs("b.bot"))
	a := openAbs(t, f.srv, f.abs("a.bot"))
	if a.Code != http.StatusBadRequest || a.ErrorCode != "not_workflow_file" {
		t.Errorf("a.bot: status %d error_code %q, want 400 not_workflow_file; body %s", a.Code, a.ErrorCode, a.Raw)
	}
	if strings.Contains(a.Raw, openAbsInsideMarker) {
		t.Errorf("a.bot: body carries the file's content: %s", a.Raw)
	}
	f.wantOutside(t, "b.bot", openAbs(t, f.srv, f.abs("b.bot")))
}

// ST-2.13: a missing `.bot` inside the project is the usual 404, with no code.
func TestOpenAbsolute_MissingBotInsideTheProjectIsNotFound(t *testing.T) {
	f := newOpenAbsFixture(t)
	a := openAbs(t, f.srv, f.abs("Sub/Missing.bot"))
	if a.Code != http.StatusNotFound || a.ErrorCode != "" {
		t.Errorf("status %d error_code %q, want 404 with no code; body %s", a.Code, a.ErrorCode, a.Raw)
	}
}

// ST-2.14: a server with no project root answers invalid path, with no code —
// never outside_project — to an absolute and a relative request.
func TestOpenFile_NoProjectRootIsInvalidPathWithoutCode(t *testing.T) {
	f := newOpenAbsFixture(t)
	s := &Server{cfg: Config{WorkDir: ""}}
	for _, p := range []string{f.abs("flow.bot"), "flow.bot"} {
		a := openAbs(t, s, p)
		if a.Code != http.StatusBadRequest || a.ErrorCode != "" {
			t.Errorf("%s: status %d error_code %q, want 400 with no code; body %s", p, a.Code, a.ErrorCode, a.Raw)
		}
		if !strings.Contains(a.Error, "invalid path") {
			t.Errorf("%s: error %q, want invalid path", p, a.Error)
		}
	}
}

// ST-2.15: the server judges by its own root: another project's file is
// outside it, a project inside its folder is inside.
func TestOpenAbsolute_JudgesByTheServersOwnRoot(t *testing.T) {
	f := newOpenAbsFixture(t)
	other := filepath.Join(f.base, "projB")
	writeUnitFixture(t, other, map[string]string{"b.bot": openAbsFlowSource})
	nested := f.abs("nested")
	writeUnitFixture(t, nested, map[string]string{"n.bot": openAbsFlowSource})
	srvB := &Server{cfg: Config{WorkDir: other}}

	f.wantOutside(t, "B's file at A", openAbs(t, f.srv, filepath.Join(other, "b.bot")))
	f.wantOpened(t, "B's file at B", openAbs(t, srvB, filepath.Join(other, "b.bot")), "b.bot")
	f.wantOpened(t, "nested project's file at A", openAbs(t, f.srv, filepath.Join(nested, "n.bot")), "nested/n.bot")
}

// ST-2.19: a save judges the path as it always did — an absolute path outside
// the project is invalid path with no outside_project; the relative path an
// open answered writes to the same file.
func TestSaveFile_OutsideAbsolutePathIsStillInvalidPathAndOpenedRelativePathWritesTheSameFile(t *testing.T) {
	f := newOpenAbsFixture(t)
	opened := openAbs(t, f.srv, f.abs("flow.bot"))
	f.wantOpened(t, "open", opened, "flow.bot")
	var doc struct {
		Document json.RawMessage `json:"document"`
	}
	if err := json.Unmarshal([]byte(opened.Raw), &doc); err != nil {
		t.Fatal(err)
	}

	rec, _ := savePathDigest(t, f.srv, filepath.Join(f.outside, "Out.bot"), doc.Document, "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid path") || strings.Contains(rec.Body.String(), "outside_project") {
		t.Errorf("save outside: status %d body %s, want 400 invalid path with no outside_project", rec.Code, rec.Body.String())
	}

	rec, saved := savePath(t, f.srv, opened.Path, doc.Document, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("save by the opened path: status %d body %s", rec.Code, rec.Body.String())
	}
	if saved.ConfirmedDiskPath != f.abs("flow.bot") {
		t.Errorf("saved to %q, want %q", saved.ConfirmedDiskPath, f.abs("flow.bot"))
	}
}

// ST-2.20: a path through a link to a directory inside the project, and a link
// outside to a file inside, are named by the real path; one confirmed path.
func TestOpenAbsolute_PathThroughALinkedDirectoryIsNamedByTheRealPath(t *testing.T) {
	f := newOpenAbsFixture(t)
	openAbsLink(t, f.abs("Sub"), f.abs("Dir"))
	openAbsLink(t, f.abs("Sub/Flow.bot"), filepath.Join(f.outside, "Back.bot"))
	var confirmed string
	for label, p := range map[string]string{
		"via linked dir":    f.abs("Dir/Flow.bot"),
		"real":              f.abs("Sub/Flow.bot"),
		"link from outside": filepath.Join(f.outside, "Back.bot"),
	} {
		a := openAbs(t, f.srv, p)
		f.wantOpened(t, label, a, "Sub/Flow.bot")
		if confirmed == "" {
			confirmed = a.ConfirmedDiskPath
		}
		if a.ConfirmedDiskPath != confirmed || a.ConfirmedDiskPath != f.abs("Sub/Flow.bot") {
			t.Errorf("%s: confirmed_disk_path %q, want %q", label, a.ConfirmedDiskPath, f.abs("Sub/Flow.bot"))
		}
	}
}

// Only the open route tells "outside" from a path that could not be resolved:
// the shared check keeps its text and its sentinel, so every other route
// answers as it did.
func TestSafePathWithin_EscapeKeepsItsTextAndIsDistinguishable(t *testing.T) {
	f := newOpenAbsFixture(t)
	_, err := safePathWithin(f.root, filepath.Join(f.outside, "Out.bot"))
	if err == nil || err.Error() != "path escapes working directory" || !errors.Is(err, errPathEscapes) {
		t.Fatalf("escape error %v, want the sentinel with its old text", err)
	}
	_, err = safePathWithin("", "x.bot")
	if err == nil || errors.Is(err, errPathEscapes) {
		t.Fatalf("no-root error %v must not read as an escape", err)
	}
	_, err = safePathWithin(filepath.Join(f.base, "no-such-root"), "x.bot")
	if err == nil || errors.Is(err, errPathEscapes) {
		t.Fatalf("unresolvable-root error %v must not read as an escape", err)
	}
}

// The routes that share the check keep their old answers: the file-dependency
// route does not give outside_project either.
func TestOutsideProjectIsOnlyTheOpenRoutesCode(t *testing.T) {
	f := newOpenAbsFixture(t)
	body, _ := json.Marshal(map[string]string{"path": filepath.Join(f.outside, "Out.bot")})
	rec := httptest.NewRecorder()
	f.srv.handleFileDependency(rec, httptest.NewRequest(http.MethodPost, "/api/files/dependencies", bytes.NewReader(body)))
	if strings.Contains(rec.Body.String(), "outside_project") {
		t.Errorf("dependencies route answers outside_project: %s", rec.Body.String())
	}
}
