package boardmongo_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

// findDocM reads one raw document with every nested document decoded as
// bson.M: the driver's default for a nested document is bson.D.
func findDocM(ctx context.Context, t *testing.T, coll *mongo.Collection, filter bson.M) bson.M {
	t.Helper()
	raw, err := coll.FindOne(ctx, filter).Raw()
	if err != nil {
		t.Fatalf("raw read: %v", err)
	}
	dec := bson.NewDecoder(bson.NewDocumentReader(bytes.NewReader(raw)))
	dec.DefaultDocumentM()
	var doc bson.M
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("decode raw document: %v", err)
	}
	return doc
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
		return findDocM(ctx, t, coll, bson.M{"_id": card.ID, "tenant_id": "tenant-doc"})["issue"].(bson.M)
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

// --- the label base and the comment pairs of a link ---

// listsLinkOf is linkOf with a label base, one comment pair and one carry of
// each direction still in flight.
func listsLinkOf(state string) *native.BoardLink {
	l := linkOf(state)
	l.LabelBase = []native.BoardLinkLabel{{Label: "bug", ExternalKey: "11"}, {Label: "ui", ExternalKey: "12"}}
	l.CommentPairs = []native.BoardLinkComment{
		{CardCommentID: "c-1", ExternalID: "901", Fingerprint: "f1"},
		{CardCommentID: "c-2", Fingerprint: "f2"},
		{ExternalID: "903", Fingerprint: "f3"},
	}
	return l
}

func assertLists(t *testing.T, s native.BoardStore, id, step string, want *native.BoardLink) {
	t.Helper()
	got := mustGetIssue(t, s, id).BoardLink
	if got == nil || !slices.Equal(got.LabelBase, want.LabelBase) || !slices.Equal(got.CommentPairs, want.CommentPairs) {
		t.Fatalf("%s: stored link = %+v, want the base %v and the entries %v", step, got, want.LabelBase, want.CommentPairs)
	}
}

func spoilLists(l *native.BoardLink) {
	l.LabelBase[0].Label = "mutated"
	l.CommentPairs[0].ExternalID = "mutated"
}

func runBoardLinkListsSuite(t *testing.T, store native.BoardStore) {
	t.Helper()
	want := listsLinkOf(native.StateReady)

	// A link written at creation reads back, and neither the caller's value
	// nor a returned card aliases the stored lists.
	in := want.Clone()
	created, err := store.Create(native.Issue{Title: "with lists", State: native.StateReady, BoardLink: in})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	spoilLists(in)
	spoilLists(created.BoardLink)
	assertLists(t, store, created.ID, "after mutating the created and the passed links", want)
	got := mustGetIssue(t, store, created.ID)
	spoilLists(got.BoardLink)
	assertLists(t, store, created.ID, "after mutating a returned card", want)
	listed := mustList(t, store)
	spoilLists(listed[0].BoardLink)
	assertLists(t, store, created.ID, "after mutating a listed card", want)

	// An update copies too.
	plain, err := store.Create(native.Issue{Title: "plain", State: native.StateReady})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	patch := want.Clone()
	updated, err := store.Update(plain.ID, native.Patch{BoardLink: patch})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	spoilLists(patch)
	spoilLists(updated.BoardLink)
	assertLists(t, store, plain.ID, "after mutating the patch and the updated card", want)

	// Refusals write nothing, on Create and on Update alike.
	before := len(mustList(t, store))
	events := countCardEvents(t, store, native.EvtIssueUpdated, plain.ID)
	for name, mutate := range map[string]func(l *native.BoardLink){
		"empty label":              func(l *native.BoardLink) { l.LabelBase[0].Label = "" },
		"label with edge spaces":   func(l *native.BoardLink) { l.LabelBase[0].Label = " bug " },
		"empty external key":       func(l *native.BoardLink) { l.LabelBase[0].ExternalKey = "" },
		"repeated pair":            func(l *native.BoardLink) { l.LabelBase = append(l.LabelBase, l.LabelBase[0]) },
		"entry with no id":         func(l *native.BoardLink) { l.CommentPairs[0] = native.BoardLinkComment{Fingerprint: "f"} },
		"empty fingerprint":        func(l *native.BoardLink) { l.CommentPairs[0].Fingerprint = "" },
		"repeated card comment id": func(l *native.BoardLink) { l.CommentPairs[1].CardCommentID = "c-1" },
		"repeated external id":     func(l *native.BoardLink) { l.CommentPairs[2].ExternalID = "901" },
	} {
		bad := listsLinkOf(native.StateReady)
		mutate(bad)
		if _, err := store.Create(native.Issue{Title: "bad " + name, BoardLink: bad}); err == nil || !strings.Contains(err.Error(), "board_link") {
			t.Errorf("Create with %s: err = %v, want a board_link refusal", name, err)
		}
		title := "must not land"
		if _, err := store.Update(plain.ID, native.Patch{Title: &title, BoardLink: bad}); err == nil || !strings.Contains(err.Error(), "board_link") {
			t.Errorf("Update with %s: err = %v, want a board_link refusal", name, err)
		}
	}
	if after := len(mustList(t, store)); after != before {
		t.Fatalf("a refused Create left %d card(s) behind", after-before)
	}
	if cur := mustGetIssue(t, store, plain.ID); cur.Title != "plain" {
		t.Fatalf("a refused Update wrote the rest of the patch: title %q", cur.Title)
	}
	assertLists(t, store, plain.ID, "after the refusals", want)
	if n := countCardEvents(t, store, native.EvtIssueUpdated, plain.ID); n != events {
		t.Fatalf("refused writes emitted %d update event(s)", n-events)
	}

	// An equal link, reordered or not, is no write.
	stamp := mustGetIssue(t, store, plain.ID).UpdatedAt
	reordered := want.Clone()
	slices.Reverse(reordered.LabelBase)
	slices.Reverse(reordered.CommentPairs)
	for _, l := range []*native.BoardLink{want.Clone(), reordered} {
		if _, err := store.Update(plain.ID, native.Patch{BoardLink: l}); err != nil {
			t.Fatalf("Update with an equal link: %v", err)
		}
	}
	if n := countCardEvents(t, store, native.EvtIssueUpdated, plain.ID); n != events {
		t.Fatalf("an equal link emitted %d event(s)", n-events)
	}
	if cur := mustGetIssue(t, store, plain.ID); !cur.UpdatedAt.Equal(stamp) {
		t.Fatalf("an equal link moved UpdatedAt: %v -> %v", stamp, cur.UpdatedAt)
	}
	assertLists(t, store, plain.ID, "after equal writes (the card is not rewritten)", want)

	// Every real change is exactly one event naming board_link. The changes
	// accumulate on one link, the own board included: a new board_id is a
	// change like any other, and the store does not forbid a new kind or task.
	next := want.Clone()
	for _, step := range []struct {
		name   string
		mutate func(l *native.BoardLink)
	}{
		{"a label pair added", func(l *native.BoardLink) {
			l.LabelBase = append(l.LabelBase, native.BoardLinkLabel{Label: "new", ExternalKey: "13"})
		}},
		{"a carry completed by its second half", func(l *native.BoardLink) { l.CommentPairs[1].ExternalID = "902" }},
		{"the base changed", func(l *native.BoardLink) { l.LabelBase = l.LabelBase[1:] }},
		{"a fingerprint changed", func(l *native.BoardLink) { l.CommentPairs[0].Fingerprint = "f9" }},
		{"the own board changed", func(l *native.BoardLink) { l.BoardID = 909 }},
		{"the previous board with another set of entries", func(l *native.BoardLink) {
			l.BoardID = want.BoardID
			l.CommentPairs = l.CommentPairs[:1]
		}},
		{"kind and task changed", func(l *native.BoardLink) { l.Kind, l.TaskID = "other-board", 5002 }},
		{"both lists dropped", func(l *native.BoardLink) { l.LabelBase, l.CommentPairs = nil, nil }},
	} {
		step.mutate(next)
		n := countCardEvents(t, store, native.EvtIssueUpdated, plain.ID)
		if _, err := store.Update(plain.ID, native.Patch{BoardLink: next.Clone()}); err != nil {
			t.Fatalf("%s: Update: %v", step.name, err)
		}
		if d := countCardEvents(t, store, native.EvtIssueUpdated, plain.ID) - n; d != 1 {
			t.Fatalf("%s: %d update events, want 1", step.name, d)
		}
		if ch := lastUpdatedChanged(t, store, plain.ID); len(ch) != 1 || ch[0] != "board_link" {
			t.Fatalf("%s: changed = %v, want [board_link]", step.name, ch)
		}
		if cur := mustGetIssue(t, store, plain.ID); !cur.BoardLink.Equal(next) {
			t.Fatalf("%s: stored %+v, want %+v", step.name, cur.BoardLink, next)
		}
	}

	runBoardLinkListsSurviveWrites(t, store, created.ID, want)

	// The lists die with the card.
	if err := store.Delete(created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Get(created.ID); !errors.Is(err, tracker.ErrNotFound) {
		t.Fatalf("a deleted card still reads: %v", err)
	}
	reborn, err := store.Create(native.Issue{ID: created.ID, Title: "same id again", State: native.StateReady})
	if err != nil {
		t.Fatalf("Create with the deleted id: %v", err)
	}
	if cur := mustGetIssue(t, store, reborn.ID); cur.BoardLink != nil {
		t.Fatalf("a deleted card's link came back: %+v", cur.BoardLink)
	}
}

// runBoardLinkListsSurviveWrites walks every write path that does not name
// the link over one card: the link must come out as it went in.
func runBoardLinkListsSurviveWrites(t *testing.T, store native.BoardStore, id string, want *native.BoardLink) {
	t.Helper()
	check := func(step string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		assertLists(t, store, id, step, want)
		if cur := mustGetIssue(t, store, id); !cur.BoardLink.Equal(want) {
			t.Fatalf("%s changed the link: %+v", step, cur.BoardLink)
		}
	}
	title, body, assignee, bot, priority := "renamed", "body", "someone", "feature-dev", 3
	labels := []string{"a", "b"}
	args := map[string]string{"k": "v"}
	_, err := store.Update(id, native.Patch{Title: &title, Body: &body, Assignee: &assignee, Priority: &priority, Bot: &bot, BotArgs: &args})
	check("Update(other fields)", err)
	_, err = store.Update(id, native.Patch{Labels: &labels, External: &native.ExternalRef{Provider: "github", Repo: "o/r", Number: 1}})
	check("Update(labels, external)", err)
	_, _, err = store.AdjustLabels(id, []string{"c"}, []string{"a"})
	check("AdjustLabels", err)
	_, _, err = store.AddComment(id, "op", "hello")
	check("AddComment", err)
	_, err = store.AddEpisodeComment(id, "iterion", "ended", "run:r1:end:1")
	check("AddEpisodeComment", err)

	admin, ok := store.(interface {
		RenameLabel(from, to string) (int, error)
		MergeLabels(from, to string) (int, error)
		DeleteLabel(label string) (int, error)
	})
	if !ok {
		t.Fatalf("%T has no label admin writes", store)
	}
	_, err = admin.RenameLabel("b", "b2")
	check("RenameLabel", err)
	_, err = admin.MergeLabels("b2", "c")
	check("MergeLabels", err)
	_, err = admin.DeleteLabel("c")
	check("DeleteLabel", err)

	_, err = store.SetState(id, native.StateInProgress)
	check("SetState", err)
	_, _, err = store.SetStateFrom(id, native.StateInProgress, native.StateReview)
	check("SetStateFrom", err)
	_, _, err = store.SetStateFromReason(id, native.StateReview, native.StateReady, tracker.ReasonRunFinished)
	check("SetStateFromReason", err)
	check("SetLastRun", store.SetLastRun(id, "run-1", ""))
	check("SetRunOutcome", store.SetRunOutcome(id, "run-1", "failed", "boom", "", time.Now().UTC()))
	check("SetAwaitingInput", store.SetAwaitingInput(id, true))
	check("SetGaveUp", store.SetGaveUp(id, &native.GiveUp{RunID: "run-1", State: native.StateReady, Attempts: 1}))
	failures, ok := store.(native.LaunchFailureRecorder)
	if !ok {
		t.Fatalf("%T records no launch failures", store)
	}
	check("RecordLaunchFailure", failures.RecordLaunchFailure(id, native.LaunchFailure{At: time.Now().UTC(), Error: "hook failed"}))

	tok, err := store.Claim(id, "worker")
	check("Claim", err)
	check("RenewClaim", store.RenewClaim(id, tok))
	_, err = store.SetStateOwned(id, native.StateInProgress, tok)
	check("SetStateOwned", err)
	_, _, err = store.SetStateOwnedFrom(id, native.StateInProgress, native.StateReview, tok)
	check("SetStateOwnedFrom", err)
	check("SetLastRunOwned", store.SetLastRunOwned(id, "run-2", "", tok))
	check("SetAwaitingInputOwned", store.SetAwaitingInputOwned(id, false, tok))
	check("SetGaveUpOwned", store.SetGaveUpOwned(id, nil, tok))
	check("SetLaunchRefusalOwned", store.SetLaunchRefusalOwned(id, &native.LaunchRefusal{Attempts: 1, LastAt: time.Now().UTC()}, tok))
	tok, _, err = store.ReclaimExpired(id, tok, "reaper", time.Now().Add(24*time.Hour))
	check("ReclaimExpired", err)
	check("ReleaseOwned", store.ReleaseOwned(id, tok))
	_, err = store.Claim(id, "worker-2")
	check("Claim again", err)
	check("Release", store.Release(id, "worker-2"))
	_, err = store.SetState(id, native.StateDone)
	check("SetState(done)", err)
	_, err = store.Reopen(id, native.StateReady)
	check("Reopen", err)
}

// A card created with labels and comments keeps them as passed, carries its
// link in the same record and emits the creation event only: the one write an
// integration's card creation relies on.
func runCreateKeepsSuite(t *testing.T, store native.BoardStore) {
	t.Helper()
	labels := []string{"zeta", "alpha", "mid"}
	at := time.Date(2026, 3, 4, 5, 6, 7, 123_000_000, time.UTC)
	comments := []native.Comment{
		{ID: "c-2", Author: "ext · Ann", Body: "first", CreatedAt: at.Add(time.Hour)},
		{ID: "c-1", Body: "$second\nline", CreatedAt: at},
	}
	link := linkOf(native.StateReady)
	created, err := store.Create(native.Issue{
		Title: "carried", State: native.StateReady,
		Labels: slices.Clone(labels), Comments: slices.Clone(comments), BoardLink: link,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	same := func(a, b native.Comment) bool {
		return a.ID == b.ID && a.Author == b.Author && a.Body == b.Body && a.CreatedAt.Equal(b.CreatedAt)
	}
	for name, iss := range map[string]*native.Issue{"returned": created, "stored": mustGetIssue(t, store, created.ID)} {
		if !slices.Equal(iss.Labels, labels) {
			t.Errorf("%s card: labels = %v, want %v in that order", name, iss.Labels, labels)
		}
		if !slices.EqualFunc(iss.Comments, comments, same) {
			t.Errorf("%s card: comments = %+v, want %+v", name, iss.Comments, comments)
		}
		if !iss.BoardLink.Equal(link) {
			t.Errorf("%s card: link = %+v, want %+v", name, iss.BoardLink, link)
		}
	}
	var types []native.EventType
	if err := store.ScanEvents(func(e *native.Event) bool {
		if e.IssueID == created.ID {
			types = append(types, e.Type)
		}
		return true
	}); err != nil {
		t.Fatalf("ScanEvents: %v", err)
	}
	if len(types) != 1 || types[0] != native.EvtIssueCreated {
		t.Fatalf("events of the creation = %v, want only %s", types, native.EvtIssueCreated)
	}
}

func TestNativeStore_BoardLinkListsConformance(t *testing.T) {
	runBoardLinkListsSuite(t, newNativeFSStore(t))
}

func TestMongoStore_BoardLinkListsConformance(t *testing.T) {
	_, db := newMongoBoardDB(t)
	runBoardLinkListsSuite(t, boardmongo.New(db, "tenant-link-lists"))
}

func TestNativeStore_CreateKeepsLabelsAndCommentsConformance(t *testing.T) {
	runCreateKeepsSuite(t, newNativeFSStore(t))
}

func TestMongoStore_CreateKeepsLabelsAndCommentsConformance(t *testing.T) {
	_, db := newMongoBoardDB(t)
	runCreateKeepsSuite(t, boardmongo.New(db, "tenant-create-keeps"))
}

// The file form of the lists: the key names, no key for an empty list, a link
// written before the lists existed reading with both empty, and a card
// without a link reading as one.
func TestNativeStore_BoardLinkListsFileShape(t *testing.T) {
	dir := t.TempDir()
	s, err := native.NewStore(dir)
	if err != nil {
		t.Fatalf("native.NewStore: %v", err)
	}
	card, err := s.Create(native.Issue{Title: "linked", State: native.StateReady, BoardLink: linkOf(native.StateReady)})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	unlinked, err := s.Create(native.Issue{Title: "unlinked", State: native.StateReady})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	path := filepath.Join(dir, "issues", strings.ReplaceAll(card.ID, ":", "__")+".json")
	readLink := func() map[string]any {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read card: %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("card is not JSON: %v", err)
		}
		return doc["board_link"].(map[string]any)
	}
	assertNoListKeys := func(step string) {
		t.Helper()
		bl := readLink()
		for _, k := range []string{"label_base", "comment_pairs"} {
			if _, ok := bl[k]; ok {
				t.Fatalf("%s: board_link has a key %q for an empty list: %v", step, k, bl)
			}
		}
	}

	// A link without the lists is what a card written before them holds.
	assertNoListKeys("created without the lists")
	reopened, err := native.NewStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got, err := reopened.Get(card.ID)
	if err != nil || len(got.BoardLink.LabelBase) != 0 || len(got.BoardLink.CommentPairs) != 0 {
		t.Fatalf("a link without the lists: %+v err=%v, want both empty", got.BoardLink, err)
	}
	if got, err := reopened.Get(unlinked.ID); err != nil || got.BoardLink != nil {
		t.Fatalf("a card without a link: %+v err=%v", got, err)
	}

	if _, err := reopened.Update(card.ID, native.Patch{BoardLink: listsLinkOf(native.StateReady)}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	bl := readLink()
	base, _ := bl["label_base"].([]any)
	entries, _ := bl["comment_pairs"].([]any)
	if len(base) != 2 || len(entries) != 3 {
		t.Fatalf("board_link = %v, want 2 base pairs and 3 entries", bl)
	}
	if p := base[0].(map[string]any); p["label"] != "bug" || p["external_key"] != "11" {
		t.Fatalf("label_base[0] = %v", p)
	}
	if e := entries[0].(map[string]any); e["card_comment_id"] != "c-1" || e["external_id"] != "901" || e["fingerprint"] != "f1" {
		t.Fatalf("comment_pairs[0] = %v", e)
	}

	// Another process reads the same lists, and an update of another field
	// by it keeps them.
	other, err := native.NewStore(dir)
	if err != nil {
		t.Fatalf("second store: %v", err)
	}
	title := "renamed"
	if _, err := other.Update(card.ID, native.Patch{Title: &title}); err != nil {
		t.Fatalf("Update title: %v", err)
	}
	assertLists(t, other, card.ID, "after a second store's update", listsLinkOf(native.StateReady))

	emptied := linkOf(native.StateReady)
	emptied.LabelBase, emptied.CommentPairs = []native.BoardLinkLabel{}, []native.BoardLinkComment{}
	if _, err := other.Update(card.ID, native.Patch{BoardLink: emptied}); err != nil {
		t.Fatalf("Update emptied: %v", err)
	}
	assertNoListKeys("emptied")
}

// The Mongo form of the lists: the lowercased keys, identifiers and keys as
// strings beside the int64 board and task, no key for an empty list, and a
// key written into the card by something else surviving the writes.
func TestMongoStore_BoardLinkListsDocumentShape(t *testing.T) {
	ctx, db := newMongoBoardDB(t)
	store := boardmongo.New(db, "tenant-lists-doc")
	card, err := store.Create(native.Issue{Title: "doc shape", State: native.StateReady, BoardLink: listsLinkOf(native.StateReady)})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	coll := db.Collection(boardmongo.IssuesCollection)
	filter := bson.M{"_id": card.ID, "tenant_id": "tenant-lists-doc"}
	readLink := func() (issue, link bson.M) {
		t.Helper()
		issue = findDocM(ctx, t, coll, filter)["issue"].(bson.M)
		return issue, issue["boardlink"].(bson.M)
	}
	_, bl := readLink()
	for _, k := range []string{"boardid", "taskid"} {
		if _, ok := bl[k].(int64); !ok {
			t.Errorf("issue.boardlink.%s = %#v, want int64", k, bl[k])
		}
	}
	base, _ := bl["labelbase"].(bson.A)
	entries, _ := bl["commentpairs"].(bson.A)
	if len(base) != 2 || len(entries) != 3 {
		t.Fatalf("issue.boardlink = %v, want 2 base pairs and 3 entries", bl)
	}
	if p := base[0].(bson.M); p["label"] != "bug" || p["externalkey"] != "11" {
		t.Fatalf("labelbase[0] = %v", p)
	}
	if e := entries[0].(bson.M); e["cardcommentid"] != "c-1" || e["externalid"] != "901" || e["fingerprint"] != "f1" {
		t.Fatalf("commentpairs[0] = %v", e)
	}
	if e := entries[1].(bson.M); e["externalid"] != nil {
		t.Fatalf("a carry in flight must have no externalid: %v", e)
	}

	if _, err := coll.UpdateOne(ctx, filter, bson.M{"$set": bson.M{"issue.fieldfromthefuture": "keep", "issue.boardlink.futurelinkfield": "keep"}}); err != nil {
		t.Fatalf("seed unknown keys: %v", err)
	}
	title := "renamed"
	if _, err := store.Update(card.ID, native.Patch{Title: &title}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	issue, bl := readLink()
	if issue["fieldfromthefuture"] != "keep" || bl["futurelinkfield"] != "keep" {
		t.Fatalf("a write of another field erased an unknown key: %v", issue)
	}
	assertLists(t, store, card.ID, "after an update of another field", listsLinkOf(native.StateReady))

	// The link is written whole: emptied lists leave no key behind.
	emptied := linkOf(native.StateReady)
	emptied.LabelBase, emptied.CommentPairs = []native.BoardLinkLabel{}, []native.BoardLinkComment{}
	if _, err := store.Update(card.ID, native.Patch{BoardLink: emptied}); err != nil {
		t.Fatalf("Update emptied: %v", err)
	}
	issue, bl = readLink()
	for _, k := range []string{"labelbase", "commentpairs"} {
		if _, ok := bl[k]; ok {
			t.Fatalf("issue.boardlink.%s present for an empty list: %v", k, bl)
		}
	}
	if issue["fieldfromthefuture"] != "keep" {
		t.Fatalf("a link write erased an unknown issue key")
	}
	got, err := store.Get(card.ID)
	if err != nil || len(got.BoardLink.LabelBase) != 0 || len(got.BoardLink.CommentPairs) != 0 {
		t.Fatalf("a link without the lists: %+v err=%v, want both empty", got.BoardLink, err)
	}
}
