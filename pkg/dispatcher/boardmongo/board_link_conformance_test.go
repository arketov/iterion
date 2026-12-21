package boardmongo_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/arketov/iterion/pkg/dispatcher/boardmongo"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/internal/mongotest"
)

// This file holds the board contract rows the WEEEK board sync slice adds:
// the optional external-board link on a card, and the move that checks the
// source state AND carries a descriptive reason. Both run on the filesystem
// store always and on Mongo when ITERION_TEST_MONGO_URI is set, so the twins
// are held to one bar. The suites are entered by their own Test functions
// below and leave the older suites untouched.

func linkOf(state string) *native.BoardLink {
	return &native.BoardLink{
		Kind:     "ext-board",
		BoardID:  202,
		TaskID:   5001,
		State:    state,
		ColumnID: 302,
	}
}

// countCardEvents counts events of one type for a card — the oracle for
// "this write emitted exactly N events".
func countCardEvents(t *testing.T, s native.BoardStore, typ native.EventType, id string) int {
	t.Helper()
	n := 0
	if err := s.ScanEvents(func(e *native.Event) bool {
		if e.Type == typ && e.IssueID == id {
			n++
		}
		return true
	}); err != nil {
		t.Fatalf("ScanEvents: %v", err)
	}
	return n
}

// lastUpdatedChanged returns the "changed" list of the newest card-updated
// event, as strings.
func lastUpdatedChanged(t *testing.T, s native.BoardStore, id string) []string {
	t.Helper()
	var last any
	if err := s.ScanEvents(func(e *native.Event) bool {
		if e.Type == native.EvtIssueUpdated && e.IssueID == id {
			last = e.Payload["changed"]
		}
		return true
	}); err != nil {
		t.Fatalf("ScanEvents: %v", err)
	}
	var out []string
	switch v := last.(type) {
	case []string:
		out = v
	case []any:
		for _, x := range v {
			out = append(out, x.(string))
		}
	case bson.A:
		for _, x := range v {
			out = append(out, x.(string))
		}
	default:
		raw, _ := json.Marshal(v)
		t.Fatalf("no card-updated event with a changed list for %s (got %s)", id, raw)
	}
	return out
}

func runBoardLinkSuite(t *testing.T, store native.BoardStore) {
	t.Helper()

	// A card without a link reads as a card without a link.
	plain, err := store.Create(native.Issue{Title: "plain card", State: native.StateReady})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := mustGetIssue(t, store, plain.ID); got.BoardLink != nil {
		t.Fatalf("a card created without a link carries one: %+v", got.BoardLink)
	}

	// Create writes the card and its link in one record, and keeps its own
	// copy: mutating the caller's value afterwards changes nothing stored.
	in := linkOf(native.StateReady)
	in.Conflict = &native.BoardLinkConflict{From: native.StateDone, To: native.StateReady, ColumnID: 303, Reason: "refused", At: time.Now().UTC().Truncate(time.Millisecond)}
	card, err := store.Create(native.Issue{Title: "linked card", State: native.StateReady, BoardLink: in})
	if err != nil {
		t.Fatalf("Create with link: %v", err)
	}
	want := in.Clone()
	in.State = "mutated"
	in.Conflict.Reason = "mutated"
	got := mustGetIssue(t, store, card.ID)
	if !got.BoardLink.Equal(want) {
		t.Fatalf("stored link = %+v, want %+v (the store must not alias the caller's link)", got.BoardLink, want)
	}
	if !got.BoardLink.Conflict.At.Equal(want.Conflict.At) {
		t.Fatalf("conflict.at = %v, want %v", got.BoardLink.Conflict.At, want.Conflict.At)
	}

	// The record handed back is a copy too.
	got.BoardLink.State = "mutated"
	got.BoardLink.Conflict.Reason = "mutated"
	if again := mustGetIssue(t, store, card.ID); !again.BoardLink.Equal(want) {
		t.Fatalf("mutating a returned card changed the stored link: %+v", again.BoardLink)
	}

	// Write checks, identical on both stores: an invalid link refuses the
	// write and writes nothing.
	before := len(mustList(t, store))
	for name, mutate := range map[string]func(l *native.BoardLink){
		"bad kind":      func(l *native.BoardLink) { l.Kind = "Not Valid" },
		"empty kind":    func(l *native.BoardLink) { l.Kind = "" },
		"zero board id": func(l *native.BoardLink) { l.BoardID = 0 },
		"huge task id":  func(l *native.BoardLink) { l.TaskID = native.MaxBoardLinkID + 1 },
		"neg column id": func(l *native.BoardLink) { l.ColumnID = -1 },
		"neg parent id": func(l *native.BoardLink) { l.ParentTaskID = -1 },
		"empty state":   func(l *native.BoardLink) { l.State = "" },
	} {
		bad := linkOf(native.StateReady)
		mutate(bad)
		if _, err := store.Create(native.Issue{Title: "bad link " + name, BoardLink: bad}); err == nil {
			t.Errorf("Create with %s must be refused", name)
		}
		title := "must not land"
		if _, err := store.Update(plain.ID, native.Patch{Title: &title, BoardLink: bad}); err == nil {
			t.Errorf("Update with %s must be refused", name)
		}
	}
	if after := len(mustList(t, store)); after != before {
		t.Fatalf("a refused Create left %d card(s) behind", after-before)
	}
	if cur := mustGetIssue(t, store, plain.ID); cur.Title != "plain card" || cur.BoardLink != nil {
		t.Fatalf("a refused Update wrote anyway: title=%q link=%+v (the whole patch is refused)", cur.Title, cur.BoardLink)
	}
	if n := countCardEvents(t, store, native.EvtIssueUpdated, plain.ID); n != 0 {
		t.Fatalf("refused writes emitted %d update event(s)", n)
	}

	// Writing a link onto a card is an ordinary one-field update: one event
	// naming the field.
	l1 := linkOf(native.StateReady)
	upd, err := store.Update(plain.ID, native.Patch{BoardLink: l1})
	if err != nil {
		t.Fatalf("Update link: %v", err)
	}
	if !upd.BoardLink.Equal(l1) {
		t.Fatalf("Update returned link %+v, want %+v", upd.BoardLink, l1)
	}
	if n := countCardEvents(t, store, native.EvtIssueUpdated, plain.ID); n != 1 {
		t.Fatalf("a link write emitted %d update event(s), want 1", n)
	}
	if ch := lastUpdatedChanged(t, store, plain.ID); len(ch) != 1 || ch[0] != "board_link" {
		t.Fatalf("changed = %v, want [board_link]", ch)
	}
	stamp := mustGetIssue(t, store, plain.ID).UpdatedAt

	// A link equal to the stored one changes nothing: no rewrite, no event,
	// the time of change does not move. A conflict's At is not part of the
	// comparison, so a repeated refusal keeps its first stamp.
	for i := 0; i < 2; i++ {
		if _, err := store.Update(plain.ID, native.Patch{BoardLink: l1.Clone()}); err != nil {
			t.Fatalf("Update equal link: %v", err)
		}
	}
	if n := countCardEvents(t, store, native.EvtIssueUpdated, plain.ID); n != 1 {
		t.Fatalf("an equal link wrote: %d update events, want still 1", n)
	}
	if cur := mustGetIssue(t, store, plain.ID); !cur.UpdatedAt.Equal(stamp) {
		t.Fatalf("an equal link moved UpdatedAt: %v -> %v", stamp, cur.UpdatedAt)
	}

	// A refusal enters with its first At …
	first := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	withConflict := l1.Clone()
	withConflict.Conflict = &native.BoardLinkConflict{From: native.StateDone, To: native.StateReady, ColumnID: 303, Reason: "refused", At: first}
	if _, err := store.Update(plain.ID, native.Patch{BoardLink: withConflict}); err != nil {
		t.Fatalf("Update conflict: %v", err)
	}
	if n := countCardEvents(t, store, native.EvtIssueUpdated, plain.ID); n != 2 {
		t.Fatalf("a new refusal emitted %d update events in total, want 2", n)
	}
	// … and the same refusal noticed later keeps it and writes nothing.
	later := withConflict.Clone()
	later.Conflict.At = first.Add(time.Hour)
	if _, err := store.Update(plain.ID, native.Patch{BoardLink: later}); err != nil {
		t.Fatalf("Update repeated conflict: %v", err)
	}
	cur := mustGetIssue(t, store, plain.ID)
	if n := countCardEvents(t, store, native.EvtIssueUpdated, plain.ID); n != 2 {
		t.Fatalf("a repeated refusal wrote: %d update events, want still 2", n)
	}
	if !cur.BoardLink.Conflict.At.Equal(first) {
		t.Fatalf("conflict.at = %v, want the first stamp %v", cur.BoardLink.Conflict.At, first)
	}

	// A real change of any field is one more event.
	moved := withConflict.Clone()
	moved.State = native.StateReview
	moved.Completed = true
	if _, err := store.Update(plain.ID, native.Patch{BoardLink: moved}); err != nil {
		t.Fatalf("Update moved link: %v", err)
	}
	if n := countCardEvents(t, store, native.EvtIssueUpdated, plain.ID); n != 3 {
		t.Fatalf("a changed link emitted %d update events in total, want 3", n)
	}

	// Updating ANOTHER field of a card with a link keeps the link, on every
	// write path (rollout check Pv3).
	keep := mustGetIssue(t, store, plain.ID).BoardLink.Clone()
	assertKept := func(step string) {
		t.Helper()
		if cur := mustGetIssue(t, store, plain.ID); !cur.BoardLink.Equal(keep) {
			t.Fatalf("%s lost or changed the link: %+v, want %+v", step, cur.BoardLink, keep)
		}
	}
	title := "renamed"
	if _, err := store.Update(plain.ID, native.Patch{Title: &title}); err != nil {
		t.Fatalf("Update title: %v", err)
	}
	assertKept("Update(title)")
	labels := []string{"a", "b"}
	if _, err := store.Update(plain.ID, native.Patch{Labels: &labels}); err != nil {
		t.Fatalf("Update labels: %v", err)
	}
	assertKept("Update(labels)")
	if _, _, err := store.AdjustLabels(plain.ID, []string{"c"}, []string{"a"}); err != nil {
		t.Fatalf("AdjustLabels: %v", err)
	}
	assertKept("AdjustLabels")
	if _, _, err := store.AddComment(plain.ID, "op", "hello"); err != nil {
		t.Fatalf("AddComment: %v", err)
	}
	assertKept("AddComment")
	if _, err := store.SetState(plain.ID, native.StateInProgress); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	assertKept("SetState")
	if _, _, err := store.SetStateFromReason(plain.ID, native.StateInProgress, native.StateReview, tracker.ReasonWeeekMoved); err != nil {
		t.Fatalf("SetStateFromReason: %v", err)
	}
	assertKept("SetStateFromReason")
	tok, err := store.Claim(plain.ID, "worker-link")
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if _, err := store.SetStateOwned(plain.ID, native.StateReady, tok); err != nil {
		t.Fatalf("SetStateOwned: %v", err)
	}
	assertKept("SetStateOwned")
	if err := store.SetLastRunOwned(plain.ID, "run-1", "", tok); err != nil {
		t.Fatalf("SetLastRunOwned: %v", err)
	}
	assertKept("SetLastRunOwned")
	if err := store.ReleaseOwned(plain.ID, tok); err != nil {
		t.Fatalf("ReleaseOwned: %v", err)
	}
	assertKept("ReleaseOwned")

	// The link lives and dies with the card.
	if err := store.Delete(plain.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Get(plain.ID); !errors.Is(err, tracker.ErrNotFound) {
		t.Fatalf("a deleted card still reads: %v", err)
	}
}

func mustList(t *testing.T, s native.BoardStore) []*native.Issue {
	t.Helper()
	got, err := s.List(native.ListFilter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return got
}

// runStateFromReasonSuite pins BoardStore.SetStateFromReason on both twins:
// the move that checks the source state AND carries a descriptive reason
// given as a plain string, keeps the terminal-state guard and runs the done
// cascade.
func runStateFromReasonSuite(t *testing.T, store native.BoardStore) {
	t.Helper()

	// Lands only where the card is, stamping the reason on the card AND on
	// the event; a reason that is not a machine reason leaves the card
	// reading as moved by a person.
	c, err := store.Create(native.Issue{Title: "reasoned move", State: native.StateReady})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, changed, err := store.SetStateFromReason(c.ID, native.StateReady, native.StateReview, tracker.ReasonWeeekMoved)
	if err != nil || !changed || got == nil || got.State != native.StateReview || got.StateReason != tracker.ReasonWeeekMoved {
		t.Fatalf("SetStateFromReason: got=%+v changed=%v err=%v, want the move stamped %q", got, changed, err, tracker.ReasonWeeekMoved)
	}
	cur := mustGetIssue(t, store, c.ID)
	if cur.State != native.StateReview || cur.StateReason != tracker.ReasonWeeekMoved {
		t.Fatalf("persisted card = state %q reason %q", cur.State, cur.StateReason)
	}
	if cur.StateByMachine() || tracker.IsMachineReason(cur.StateReason) {
		t.Fatalf("a descriptive reason must not read as a machine move")
	}
	if p := lastStatePayload(t, store, c.ID); p["from"] != native.StateReady || p["to"] != native.StateReview || p["reason"] != tracker.ReasonWeeekMoved {
		t.Fatalf("event payload = %v, want from=ready to=review reason=%s", p, tracker.ReasonWeeekMoved)
	}
	events := countStateEvents(t, store, c.ID)

	// Drifted: somebody moved the card under the writer's decision — nothing
	// is written, no event, no error, the card comes back as it stands, the
	// previous reason untouched.
	got, changed, err = store.SetStateFromReason(c.ID, native.StateReady, native.StateDone, tracker.ReasonWeeekCompleted)
	if err != nil || changed {
		t.Fatalf("drifted: changed=%v err=%v, want changed=false and no error", changed, err)
	}
	if got == nil || got.State != native.StateReview || got.StateReason != tracker.ReasonWeeekMoved {
		t.Fatalf("drifted must return the card as it stands, got %+v", got)
	}
	if cur := mustGetIssue(t, store, c.ID); cur.State != native.StateReview || cur.StateReason != tracker.ReasonWeeekMoved {
		t.Fatalf("a drifted move wrote anyway: %q/%q", cur.State, cur.StateReason)
	}
	if n := countStateEvents(t, store, c.ID); n != events {
		t.Fatalf("a drifted move emitted %d state event(s)", n-events)
	}

	// Same source and target: nothing to perform.
	if _, changed, err := store.SetStateFromReason(c.ID, native.StateReview, native.StateReview, tracker.ReasonWeeekMoved); err != nil || changed {
		t.Fatalf("no-op: changed=%v err=%v, want changed=false and no error", changed, err)
	}

	// The reason is erased by the next move of the card, as for every reason;
	// an empty reason is exactly SetStateFrom (no provenance).
	got, changed, err = store.SetStateFromReason(c.ID, native.StateReview, native.StateReady, "")
	if err != nil || !changed || got == nil || got.StateReason != "" {
		t.Fatalf("empty reason: got=%+v changed=%v err=%v, want the move with no provenance", got, changed, err)
	}
	if p := lastStatePayload(t, store, c.ID); p["reason"] != nil {
		t.Fatalf("an empty reason must not appear on the event: %v", p)
	}
	if _, _, err := store.SetStateFromReason(c.ID, native.StateReady, native.StateInProgress, tracker.ReasonWeeekMoved); err != nil {
		t.Fatalf("SetStateFromReason: %v", err)
	}
	if _, err := store.SetState(c.ID, native.StateReview); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if cur := mustGetIssue(t, store, c.ID); cur.StateReason != "" {
		t.Fatalf("the next plain move left reason %q on the card", cur.StateReason)
	}

	// Unknown target and missing card are errors, never silent drifts.
	if _, _, err := store.SetStateFromReason(c.ID, native.StateReview, "does-not-exist", tracker.ReasonWeeekMoved); !errors.Is(err, tracker.ErrTransitionRejected) {
		t.Fatalf("unknown target: err=%v, want ErrTransitionRejected", err)
	}
	if _, _, err := store.SetStateFromReason("native:00000000-0000-0000-0000-000000000000", native.StateReady, native.StateReview, tracker.ReasonWeeekMoved); !errors.Is(err, tracker.ErrNotFound) {
		t.Fatalf("missing card: err=%v, want ErrNotFound", err)
	}

	// The terminal guard binds the reasoned move without exception: a
	// declared terminal source toward a working state is refused whatever the
	// card reads, with the card untouched.
	d, err := store.Create(native.Issue{Title: "terminal card", State: native.StateInProgress})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, changed, err := store.SetStateFromReason(d.ID, native.StateInProgress, native.StateDone, tracker.ReasonWeeekCompleted); err != nil || !changed {
		t.Fatalf("closing into the sink: changed=%v err=%v, want the move", changed, err)
	}
	if p := lastStatePayload(t, store, d.ID); p["reason"] != tracker.ReasonWeeekCompleted {
		t.Fatalf("event payload = %v, want reason=%s", p, tracker.ReasonWeeekCompleted)
	}
	doneEvents := countStateEvents(t, store, d.ID)
	if _, _, err := store.SetStateFromReason(d.ID, native.StateDone, native.StateReady, tracker.ReasonWeeekMoved); !errors.Is(err, tracker.ErrTerminalStateExit) {
		t.Fatalf("leaving done: err=%v, want ErrTerminalStateExit", err)
	}
	if _, _, err := store.SetStateFromReason(d.ID, native.StateDone, native.StateReady, ""); !errors.Is(err, tracker.ErrTerminalStateExit) {
		t.Fatalf("leaving done (empty reason): err=%v, want ErrTerminalStateExit", err)
	}
	cur = mustGetIssue(t, store, d.ID)
	if cur.State != native.StateDone || cur.StateReason != tracker.ReasonWeeekCompleted {
		t.Fatalf("a refused exit wrote anyway: %q/%q", cur.State, cur.StateReason)
	}
	if n := countStateEvents(t, store, d.ID); n != doneEvents {
		t.Fatalf("a refused exit emitted %d state event(s)", n-doneEvents)
	}
	// A source the card is not in is a drift, not an exit.
	if _, changed, err := store.SetStateFromReason(d.ID, native.StateInProgress, native.StateReady, tracker.ReasonWeeekMoved); err != nil || changed {
		t.Fatalf("stale non-terminal source on a done card: changed=%v err=%v, want a drift", changed, err)
	}
	if cur := mustGetIssue(t, store, d.ID); cur.State != native.StateDone {
		t.Fatalf("a drifted move took a card out of done: %q", cur.State)
	}
	// Terminal to terminal is a refiling, not a resurrection.
	if got, changed, err := store.SetStateFromReason(d.ID, native.StateDone, native.StateBlocked, tracker.ReasonWeeekMoved); err != nil || !changed || got.State != native.StateBlocked {
		t.Fatalf("done→blocked: got=%+v changed=%v err=%v, want the refiling", got, changed, err)
	}

	// Closing goes the same path as any other close: the cascade runs. The
	// blocker is satisfied, the dependent parked on it is promoted with the
	// unblock provenance, and the closing move keeps its own reason.
	blocker, err := store.Create(native.Issue{Title: "blocker", State: native.StateInProgress})
	if err != nil {
		t.Fatalf("Create blocker: %v", err)
	}
	dep, err := store.Create(native.Issue{Title: "dependent", State: native.StateWaitingDeps, Blockers: []string{blocker.ID}})
	if err != nil {
		t.Fatalf("Create dependent: %v", err)
	}
	if _, changed, err := store.SetStateFromReason(blocker.ID, native.StateInProgress, native.StateDone, tracker.ReasonWeeekCompleted); err != nil || !changed {
		t.Fatalf("closing the blocker: changed=%v err=%v", changed, err)
	}
	if bc := mustGetIssue(t, store, blocker.ID); bc.State != native.StateDone || bc.StateReason != tracker.ReasonWeeekCompleted {
		t.Fatalf("blocker = %q/%q, want done/%s", bc.State, bc.StateReason, tracker.ReasonWeeekCompleted)
	}
	dc := mustGetIssue(t, store, dep.ID)
	if dc.State == native.StateWaitingDeps {
		t.Fatalf("the dependent stayed in waiting_deps after its blocker was closed: the done cascade did not run")
	}
	if dc.StateReason != tracker.ReasonUnblocked {
		t.Fatalf("dependent reason = %q, want %q", dc.StateReason, tracker.ReasonUnblocked)
	}

	// A drifted close does not cascade.
	blocker2, _ := store.Create(native.Issue{Title: "blocker 2", State: native.StateInProgress})
	dep2, _ := store.Create(native.Issue{Title: "dependent 2", State: native.StateWaitingDeps, Blockers: []string{blocker2.ID}})
	if _, changed, err := store.SetStateFromReason(blocker2.ID, native.StateReady, native.StateDone, tracker.ReasonWeeekCompleted); err != nil || changed {
		t.Fatalf("drifted close: changed=%v err=%v, want changed=false", changed, err)
	}
	if mustGetIssue(t, store, dep2.ID).State != native.StateWaitingDeps {
		t.Fatalf("a drifted close promoted a dependent")
	}
}

func newNativeFSStore(t *testing.T) *native.Store {
	t.Helper()
	s, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	return s
}

func TestNativeStore_BoardLinkConformance(t *testing.T) {
	runBoardLinkSuite(t, newNativeFSStore(t))
}

func TestNativeStore_StateFromReasonConformance(t *testing.T) {
	runStateFromReasonSuite(t, newNativeFSStore(t))
}

// A card file written by a newer build carries fields this build does not
// know: it reads without error, link included, and the link survives an
// update of another field (rollout check Pv3, filesystem half).
func TestNativeStore_CardWithUnknownFieldReadsAndKeepsItsLink(t *testing.T) {
	dir := t.TempDir()
	s, err := native.NewStore(dir)
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	link := linkOf(native.StateReady)
	card, err := s.Create(native.Issue{Title: "linked", State: native.StateReady, BoardLink: link})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "issues", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("card files = %v err=%v, want exactly one", files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatalf("read card: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("card is not JSON: %v", err)
	}
	doc["field_from_the_future"] = map[string]any{"x": 1}
	doc["board_link"].(map[string]any)["future_link_field"] = "v"
	raw, _ = json.Marshal(doc)
	if err := os.WriteFile(files[0], raw, 0o644); err != nil {
		t.Fatalf("write card: %v", err)
	}

	reopened, err := native.NewStore(dir)
	if err != nil {
		t.Fatalf("reopen over a card with unknown fields: %v", err)
	}
	got, err := reopened.Get(card.ID)
	if err != nil || !got.BoardLink.Equal(link) {
		t.Fatalf("Get after reopen: link=%+v err=%v, want %+v", got.BoardLink, err, link)
	}
	title := "renamed"
	if _, err := reopened.Update(card.ID, native.Patch{Title: &title}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got, _ := reopened.Get(card.ID); !got.BoardLink.Equal(link) || got.Title != title {
		t.Fatalf("Update of another field changed the link: %+v", got.BoardLink)
	}
}

func newMongoBoardDB(t *testing.T) (context.Context, *mongo.Database) {
	t.Helper()
	uri := os.Getenv("ITERION_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("ITERION_TEST_MONGO_URI not set; skipping Mongo board suite")
	}
	ctx, cancel := mongotest.Ctx(t)
	t.Cleanup(cancel)
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatalf("mongo connect: %v", err)
	}
	nonce := make([]byte, 4)
	_, _ = rand.Read(nonce)
	db := client.Database("iterion_board_" + hex.EncodeToString(nonce))
	t.Cleanup(func() {
		drop, dc := mongotest.TeardownCtx()
		defer dc()
		_ = db.Drop(drop)
		_ = client.Disconnect(drop)
	})
	if err := boardmongo.EnsureSchema(ctx, db); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	return ctx, db
}

func TestMongoStore_BoardLinkConformance(t *testing.T) {
	_, db := newMongoBoardDB(t)
	runBoardLinkSuite(t, boardmongo.New(db, "tenant-link"))
}

func TestMongoStore_StateFromReasonConformance(t *testing.T) {
	_, db := newMongoBoardDB(t)
	runStateFromReasonSuite(t, boardmongo.New(db, "tenant-reason"))
}

// The link rides in the card's document under the keys the spec names (the
// driver's default: lowercased field names), identifiers are stored as int64,
// and a key written into the card's subdocument by something else — a newer
// build — survives every write of this one (rollout check Pv3, Mongo half).
func TestMongoStore_BoardLinkDocumentShapeAndUnknownKeys(t *testing.T) {
	ctx, db := newMongoBoardDB(t)
	store := boardmongo.New(db, "tenant-doc")
	link := linkOf(native.StateReady)
	link.Completed = true
	link.ParentTaskID = 77
	link.BlockerPlaced = true
	link.Conflict = &native.BoardLinkConflict{From: native.StateDone, To: native.StateReady, ColumnID: 303, Reason: "r", At: time.Now().UTC()}
	card, err := store.Create(native.Issue{Title: "doc shape", State: native.StateReady, BoardLink: link})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	coll := db.Collection(boardmongo.IssuesCollection)
	readDoc := func() bson.M {
		t.Helper()
		var doc bson.M
		if err := coll.FindOne(ctx, bson.M{"_id": card.ID, "tenant_id": "tenant-doc"}).Decode(&doc); err != nil {
			t.Fatalf("raw read: %v", err)
		}
		return doc["issue"].(bson.M)
	}
	issue := readDoc()
	bl, ok := issue["boardlink"].(bson.M)
	if !ok {
		t.Fatalf("issue.boardlink missing or not a subdocument: %#v", issue["boardlink"])
	}
	for _, k := range []string{"boardid", "taskid", "columnid", "parenttaskid"} {
		if _, ok := bl[k].(int64); !ok {
			t.Errorf("issue.boardlink.%s = %#v, want int64", k, bl[k])
		}
	}
	for _, k := range []string{"kind", "state", "completed", "blockerplaced", "conflict"} {
		if _, ok := bl[k]; !ok {
			t.Errorf("issue.boardlink.%s missing: %v", k, bl)
		}
	}
	if c, _ := bl["conflict"].(bson.M); c == nil || c["columnid"] == nil {
		t.Errorf("issue.boardlink.conflict.columnid missing: %v", bl["conflict"])
	} else if _, ok := c["columnid"].(int64); !ok {
		t.Errorf("issue.boardlink.conflict.columnid = %#v, want int64", c["columnid"])
	}

	// A key this build does not know, at the issue level and inside the link.
	if _, err := coll.UpdateOne(ctx, bson.M{"_id": card.ID, "tenant_id": "tenant-doc"},
		bson.M{"$set": bson.M{"issue.fieldfromthefuture": "keep", "issue.boardlink.futurelinkfield": "keep"}}); err != nil {
		t.Fatalf("seed unknown keys: %v", err)
	}
	got, err := store.Get(card.ID)
	if err != nil || !got.BoardLink.Equal(link) {
		t.Fatalf("Get over a document with unknown keys: link=%+v err=%v", got.BoardLink, err)
	}
	title := "renamed"
	if _, err := store.Update(card.ID, native.Patch{Title: &title}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if _, err := store.SetState(card.ID, native.StateInProgress); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	issue = readDoc()
	if issue["fieldfromthefuture"] != "keep" {
		t.Fatalf("an unknown issue key was erased by a write: %#v", issue["fieldfromthefuture"])
	}
	if got, _ := store.Get(card.ID); !got.BoardLink.Equal(link) || got.Title != title {
		t.Fatalf("a write of another field changed the link: %+v", got.BoardLink)
	}

	// A write of the link replaces only the keys this build knows: the
	// unknown key inside the link subdocument is replaced with it (the link
	// is one field), but the issue-level unknown key stays.
	next := link.Clone()
	next.State = native.StateReview
	if _, err := store.Update(card.ID, native.Patch{BoardLink: next}); err != nil {
		t.Fatalf("Update link: %v", err)
	}
	issue = readDoc()
	if issue["fieldfromthefuture"] != "keep" {
		t.Fatalf("a link write erased an unknown issue key")
	}
	if s := strings.TrimSpace(issue["boardlink"].(bson.M)["state"].(string)); s != native.StateReview {
		t.Fatalf("link state = %q, want review", s)
	}
}
