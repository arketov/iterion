package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/forge"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/weeek"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/reconcile"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// ФТ-2.3 (spec status-sync.md, "Сосуществование с привязкой GitHub"): the
// GitHub project binding and the WEEEK binding of one team on one server. The
// two share only the native board; each reads the other's write as an ordinary
// move of a card, and that is the whole link between them.
//
// The passes are the real ones: ImportProjectBoard over the fake GitHub board
// client of this package, and the WEEEK service (worker, election, pass) over
// the fake WEEEK server, the memory store of the bindings and the file store
// of the native board.
//
// The two integrations find a card by different computed identifiers (the
// GitHub pass by the identifier of its issue, the WEEEK pass by the identifier
// of its task), so no card the code creates is the card of both. The test
// therefore stands the shared card up by hand: the card of a WEEEK task that
// the GitHub pass reaches through one alias of the identifier (sharedBoard).
// What it proves is how the two passes behave on one card, which is what the
// spec states; that no production path makes such a card is a finding of the
// slice, not something this test can change.

const (
	coexRepo   = "SocialGouv/iterion"
	coexTeam   = "team-1"
	coexTask   = int64(5001)
	coexIssue  = 613 // the GitHub issue standing for the shared card
	coexLonely = 7   // a GitHub issue whose card WEEEK knows nothing of

	coexProject = int64(10)
	coexBoard   = int64(20)
	coexTodo    = int64(100)
	coexDoing   = int64(101)
	coexDone    = int64(102)
)

// sharedBoard is the native board as the GitHub pass sees it: the card of the
// GitHub issue is the card of the WEEEK task.
type sharedBoard struct {
	native.BoardStore
	githubID, weeekID string
}

func (b *sharedBoard) real(id string) string {
	if id == b.githubID {
		return b.weeekID
	}
	return id
}

func (b *sharedBoard) Get(id string) (*native.Issue, error) { return b.BoardStore.Get(b.real(id)) }
func (b *sharedBoard) Update(id string, p native.Patch) (*native.Issue, error) {
	return b.BoardStore.Update(b.real(id), p)
}
func (b *sharedBoard) SetStateFrom(id, from, to string) (*native.Issue, bool, error) {
	return b.BoardStore.SetStateFrom(b.real(id), from, to)
}
func (b *sharedBoard) Reopen(id, to string) (*native.Issue, error) {
	return b.BoardStore.Reopen(b.real(id), to)
}

type coexRig struct {
	t     *testing.T
	clock *coexClock
	world *weeektest.World
	svc   *weeek.Service
	board *native.Store
	gh    *sharedBoard
	// ghClient is the fake GitHub board.
	ghClient *fakeBoardClient
	opts     *ProjectImportOptions
	weeekID  string
}

type coexClock struct{ t time.Time }

func (c *coexClock) Now() time.Time          { return c.t }
func (c *coexClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

func newCoexRig(t *testing.T, withWeeek bool) *coexRig {
	t.Helper()
	r := &coexRig{t: t, clock: &coexClock{t: time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)}, board: newTestBoard(t)}

	// A GitHub issue's card, which WEEEK does not know, and the project item of
	// each issue the GitHub board shows.
	seedCard(t, r.board, coexLonely, native.StateReady)
	r.ghClient = &fakeBoardClient{project: testProject()}
	r.opts = &ProjectImportOptions{Binding: testBinding(), Now: r.clock.Now}
	r.weeekID = reconcile.CardID(coexTeam, coexTask)
	r.gh = &sharedBoard{
		BoardStore: r.board, weeekID: r.weeekID,
		githubID: forgeCardID(forge.ProviderGitHub, coexRepo, coexIssue),
	}
	if !withWeeek {
		return r
	}

	w := weeektest.NewWorld()
	w.SetClock(r.clock.Now)
	tok := weeektest.RandomToken(t)
	w.AcceptToken(tok, "token")
	w.AddProject(weeektest.ProjectSpec{ID: coexProject, Name: "Project"})
	w.AddBoard(weeektest.BoardSpec{ID: coexBoard, ProjectID: coexProject, Name: "Board"})
	w.AddColumn(weeektest.ColumnSpec{ID: coexTodo, BoardID: coexBoard, Name: "Todo"})
	w.AddColumn(weeektest.ColumnSpec{ID: coexDoing, BoardID: coexBoard, Name: "Doing"})
	w.AddColumn(weeektest.ColumnSpec{ID: coexDone, BoardID: coexBoard, Name: "Finished"})
	w.AddTask(weeektest.TaskSpec{ID: coexTask, Title: "Shared task", Places: []weeektest.Place{{Board: coexBoard, Column: coexTodo}}})
	srv := weeektest.NewServer(t, w)
	r.world = w

	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sealer, err := secrets.NewAESGCMSealer(key)
	if err != nil {
		t.Fatalf("sealer: %v", err)
	}
	secretStore := secrets.NewMemoryGenericSecretStore()
	tm, err := token.New(secretStore, sealer, coexTeam)
	if err != nil {
		t.Fatalf("token manager: %v", err)
	}
	ctx := context.Background()
	if err := tm.Save(ctx, token.SaveInput{Value: tok, APIHost: srv.Host()}); err != nil {
		t.Fatalf("save token: %v", err)
	}
	bindings := binding.NewMemoryStore(binding.WithClock(r.clock.Now))
	filter := false
	if _, err := bindings.Create(ctx, coexTeam, binding.Settings{
		ProjectID: coexProject, AssigneeFilter: &filter, MarkCompletedOnDone: true,
		ImportRules: []binding.ImportRule{{State: native.StateReady, ColumnName: "Todo"}},
		StatusMap: []binding.StatusRow{
			{State: native.StateReady, ColumnName: "Todo"},
			{State: native.StateInProgress, ColumnName: "Doing"},
			{State: native.StateDone, ColumnName: "Finished"},
		},
		IntervalSeconds: 120,
	}); err != nil {
		t.Fatalf("create binding: %v", err)
	}
	if _, err := bindings.Enable(ctx, coexTeam); err != nil {
		t.Fatalf("enable binding: %v", err)
	}
	svc, err := weeek.New(weeek.Deps{
		Bindings: bindings,
		Boards:   func(string) native.BoardStore { return r.board },
		Secrets:  secretStore, Sealer: sealer,
		Log: log.NewWithFormat(log.LevelDebug, &bytes.Buffer{}, log.FormatJSON), Now: r.clock.Now, ReplicaID: "replica-1",
		Client: client.Options{Env: func(k string) string { return map[string]string{client.EnvAPIURL: srv.URL()}[k] }},
	})
	if err != nil {
		t.Fatalf("weeek.New: %v", err)
	}
	r.svc = svc
	return r
}

// weeekPass runs one tick of the WEEEK worker after the interval has passed
// and says how many passes it made.
func (r *coexRig) weeekPass() int {
	r.t.Helper()
	r.clock.Advance(3 * time.Minute)
	return r.svc.Tick(context.Background())
}

// githubPass runs the GitHub project pass over what the fake board shows now.
func (r *coexRig) githubPass(items ...forge.ProjectItem) ProjectImportResult {
	r.t.Helper()
	r.ghClient.pages = [][]forge.ProjectItem{items}
	res, err := ImportProjectBoard(context.Background(), r.ghClient, testProjectRef, forge.ProviderGitHub, r.gh, r.opts)
	if err != nil {
		r.t.Fatalf("the GitHub pass: %v", err)
	}
	return res
}

func (r *coexRig) shared() *native.Issue {
	r.t.Helper()
	c, err := r.board.Get(r.weeekID)
	if err != nil {
		r.t.Fatalf("the shared card: %v", err)
	}
	return c
}

func (r *coexRig) fingerprint() string {
	r.t.Helper()
	cards, err := r.board.List(native.ListFilter{})
	if err != nil {
		r.t.Fatalf("list: %v", err)
	}
	raw, _ := json.Marshal(cards)
	return string(raw)
}

// lonelyView is what the GitHub pass leaves on the card WEEEK knows nothing
// of: the column, the labels, and what the pass recorded of the board.
type lonelyView struct {
	State, Reason string
	Labels        []string
	Status        string
	ItemID        string
}

func (r *coexRig) lonelyView() lonelyView {
	r.t.Helper()
	c := mustGet(r.t, r.board, forgeCardID(forge.ProviderGitHub, coexRepo, coexLonely))
	v := lonelyView{State: c.State, Reason: c.StateReason, Labels: c.Labels}
	if c.External != nil && c.External.Project != nil {
		v.Status, v.ItemID = c.External.Project.Status, c.External.Project.ItemID
	}
	return v
}

func TestCoexistence_FT23_AMoveInWEEEKReachesTheGitHubBoardAndAMoveOnGitHubReachesWEEEK(t *testing.T) {
	at := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	lonelyItem := func(status string) forge.ProjectItem {
		return item("PVTI_7", coexLonely, statusValue(status, at))
	}
	sharedItem := func(status string) forge.ProjectItem {
		return item("PVTI_1", coexIssue, statusValue(status, at.Add(time.Hour)))
	}

	// The control: the same GitHub board over a team with no WEEEK binding. What
	// it does to the card WEEEK knows nothing of is what the pass must keep
	// doing once a binding of WEEEK exists.
	control := newCoexRig(t, false)
	control.githubPass(lonelyItem("In progress"))
	want := control.lonelyView()
	if want.State != native.StateInProgress || want.Status != "In progress" {
		t.Fatalf("the control did not move the lonely card as the pass does: %+v", want)
	}

	r := newCoexRig(t, true)

	// 1. WEEEK imports the task, the GitHub pass meets the shared card: the
	// board says what the card says, so nothing moves; the lonely card is moved
	// by the pass exactly as in the control, and WEEEK touches nothing of it.
	if n := r.weeekPass(); n != 1 {
		t.Fatalf("the first WEEEK tick ran %d passes, want 1", n)
	}
	if c := r.shared(); c.State != native.StateReady || c.BoardLink == nil || c.BoardLink.TaskID != int64(coexTask) {
		t.Fatalf("the import did not make the card of the task in ready: %+v", c)
	}
	res := r.githubPass(lonelyItem("In progress"), sharedItem("Planned"))
	if res.Moved != 1 || res.Reflected != 0 || res.Conflicts != 0 {
		t.Fatalf("the first GitHub pass: %+v, want one move (the lonely card) and nothing else", res)
	}
	if got := r.lonelyView(); got.State != want.State || got.Reason != want.Reason || got.Status != want.Status || got.ItemID != want.ItemID ||
		len(got.Labels) != len(want.Labels) {
		t.Fatalf("the GitHub pass changed for a card of no WEEEK task: got %+v, the control %+v", got, want)
	}
	if got := r.weeekPass(); got != 1 {
		t.Fatalf("the second WEEEK tick ran %d passes, want 1", got)
	}
	if got := r.lonelyView(); got.State != want.State || got.Reason != want.Reason {
		t.Fatalf("a pass of WEEEK touched a card that is not its own: %+v", got)
	}

	// 2. The task is moved in WEEEK. The pass moves the card with the
	// descriptive reason weeek_moved; the GitHub pass reads that as a person's
	// move (not a machine's) and reflects it on the GitHub board.
	r.world.OperatorMove(coexTask, coexDoing)
	if n := r.weeekPass(); n != 1 {
		t.Fatalf("the WEEEK tick after the move ran %d passes, want 1", n)
	}
	moved := r.shared()
	if moved.State != native.StateInProgress || moved.StateReason != "weeek_moved" {
		t.Fatalf("the card after the move in WEEEK: state %q, reason %q, want in_progress and weeek_moved", moved.State, moved.StateReason)
	}
	writes := len(r.ghClient.writes)
	res = r.githubPass(lonelyItem("In progress"), sharedItem("Planned"))
	if res.Reflected != 1 || res.ReflectMachine != 0 || res.Moved != 0 || len(r.ghClient.writes) != writes+1 {
		t.Fatalf("the move of WEEEK did not reach the GitHub board: %+v, writes %+v", res, r.ghClient.writes)
	}
	w := r.ghClient.writes[len(r.ghClient.writes)-1]
	if w.ItemID != "PVTI_1" || w.OptionID != optionID(t, testProject(), "In progress") {
		t.Fatalf("the status written on GitHub: %+v, want In progress on PVTI_1", w)
	}
	if st := r.shared().State; st != native.StateInProgress {
		t.Fatalf("the reflect changed the card: %q", st)
	}

	// 3. The card is moved on the GitHub board: a move with no reason. The WEEEK
	// pass reads it as the move of a person and carries it to the task: the
	// column of done and the flag of completion.
	writesGH := len(r.ghClient.writes)
	res = r.githubPass(lonelyItem("In progress"), sharedItem("Done"))
	if res.Moved != 1 || res.Conflicts != 0 || res.RefusedTerminal != 0 {
		t.Fatalf("the GitHub pass over a card moved on its board: %+v", res)
	}
	if got := r.shared(); got.State != native.StateDone || got.StateReason != "" {
		t.Fatalf("the card after the move on GitHub: state %q, reason %q, want done and no reason", got.State, got.StateReason)
	}
	before := r.world.Counts()
	if n := r.weeekPass(); n != 1 {
		t.Fatalf("the WEEEK tick after the move on GitHub ran %d passes, want 1", n)
	}
	task, ok := r.world.Task(coexTask)
	if !ok || task.Places[0].Column != coexDone || !task.Completed {
		t.Fatalf("the move on the GitHub board did not reach the task: %+v", task)
	}
	if c := r.world.Counts(); c.Write-before.Write != 2 {
		t.Fatalf("WEEEK took %d writes for the move of one card, want 2 (the flag, then the column)", c.Write-before.Write)
	}

	// 4. The chain ends: passes of both bindings over the settled state write
	// nothing, on either board, however many there are.
	rest, restWEEEK, restGH := r.fingerprint(), r.world.Counts(), len(r.ghClient.writes)
	if restGH != writesGH {
		t.Fatalf("the GitHub board was written %d times after the move it came from", restGH-writesGH)
	}
	for i := 0; i < 3; i++ {
		if n := r.weeekPass(); n != 1 {
			t.Fatalf("settled WEEEK tick %d ran %d passes, want 1", i, n)
		}
		res = r.githubPass(lonelyItem("In progress"), sharedItem("Done"))
		if res.Moved != 0 || res.Reflected != 0 || res.Conflicts != 0 || res.Labelled != 0 || res.RefusedTerminal != 0 || res.ReopenedTerminal != 0 {
			t.Fatalf("settled GitHub pass %d wrote: %+v", i, res)
		}
	}
	if c := r.world.Counts(); c.Write != restWEEEK.Write {
		t.Fatalf("the settled passes wrote %d times to WEEEK", c.Write-restWEEEK.Write)
	}
	if len(r.ghClient.writes) != restGH {
		t.Fatalf("the settled passes wrote %d times to the GitHub board", len(r.ghClient.writes)-restGH)
	}
	if got := r.fingerprint(); got != rest {
		t.Fatal("the settled passes changed the native board")
	}
}

// A state one of the maps does not carry ends the chain: the card goes to
// review, which the GitHub map and the WEEEK map both leave out, and neither
// binding writes anything for it (spec: "Сосуществование с привязкой GitHub",
// п. 4).
func TestCoexistence_FT23_AStateNoMapCarriesEndsTheChain(t *testing.T) {
	r := newCoexRig(t, true)
	at := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	shared := func() forge.ProjectItem { return item("PVTI_1", coexIssue, statusValue("Planned", at)) }

	r.weeekPass()
	r.githubPass(shared())
	if _, err := r.board.SetState(r.weeekID, native.StateReview); err != nil {
		t.Fatalf("move the card to review: %v", err)
	}
	counts, writes := r.world.Counts(), len(r.ghClient.writes)
	for i := 0; i < 2; i++ {
		r.weeekPass()
		res := r.githubPass(shared())
		if res.Reflected != 0 || res.Moved != 0 {
			t.Fatalf("pass %d of GitHub wrote for a state its map does not carry: %+v", i, res)
		}
	}
	if c := r.world.Counts(); c.Write != counts.Write {
		t.Fatalf("WEEEK was written %d times for a state its map does not carry", c.Write-counts.Write)
	}
	if len(r.ghClient.writes) != writes {
		t.Fatalf("the GitHub board was written for a state its map does not carry: %+v", r.ghClient.writes)
	}
}
