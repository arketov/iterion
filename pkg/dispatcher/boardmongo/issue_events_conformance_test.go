package boardmongo_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/arketov/iterion/pkg/dispatcher/boardmongo"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/internal/mongotest"
)

// ---------------------------------------------------------------------------
// shared rows: the same bar for the file store and the Mongo store
// ---------------------------------------------------------------------------

func issueEventTypes(events []native.Event) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = string(e.Type)
	}
	return out
}

// eventsOfIssueByScan is the oracle: the whole journal, filtered by issue_id,
// in the order ScanEvents yields it.
func eventsOfIssueByScan(t *testing.T, s native.BoardStore, id string) []native.Event {
	t.Helper()
	var out []native.Event
	if err := s.ScanEvents(func(e *native.Event) bool {
		if e.IssueID == id {
			out = append(out, *e)
		}
		return true
	}); err != nil {
		t.Fatalf("ScanEvents: %v", err)
	}
	return out
}

func serveEvents(s native.BoardStore, id string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/native/issues/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		native.ServeIssueEvents(w, r, s)
	})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/native/issues/"+id+"/events", nil))
	return w
}

// runIssueEventsSuite exercises BoardStore.ListIssueEvents and the route that
// serves it. plantUnreadable writes one record of issue id that does not
// decode, the way a torn line (file) or a foreign document (Mongo) would be.
func runIssueEventsSuite(t *testing.T, store native.BoardStore, admin native.BoardAdmin, plantUnreadable func(issueID string)) {
	t.Helper()

	a, err := store.Create(native.Issue{Title: "a", Labels: []string{"bug"}})
	if err != nil {
		t.Fatalf("Create a: %v", err)
	}
	b, err := store.Create(native.Issue{Title: "b", Labels: []string{"bug"}})
	if err != nil {
		t.Fatalf("Create b: %v", err)
	}
	prio := 3
	if _, err := store.Update(a.ID, native.Patch{Priority: &prio}); err != nil {
		t.Fatalf("Update a: %v", err)
	}
	if _, err := store.SetState(a.ID, native.StateReady); err != nil {
		t.Fatalf("SetState a: %v", err)
	}
	if _, _, err := store.AddComment(a.ID, "alice", "hello"); err != nil {
		t.Fatalf("AddComment a: %v", err)
	}
	if _, _, err := store.AddComment(b.ID, "bob", "elsewhere"); err != nil {
		t.Fatalf("AddComment b: %v", err)
	}
	// A label rename writes one event per touched card, carrying its issue_id;
	// a column edit writes an event that belongs to no card.
	if n, err := admin.RenameLabel("bug", "defect"); err != nil || n != 2 {
		t.Fatalf("RenameLabel: touched=%d err=%v", n, err)
	}
	if err := admin.AddState(native.State{Name: "events-col", Display: "Events"}); err != nil {
		t.Fatalf("AddState: %v", err)
	}

	got, err := store.ListIssueEvents(a.ID)
	if err != nil {
		t.Fatalf("ListIssueEvents: %v", err)
	}
	if got == nil {
		t.Fatal("ListIssueEvents returned nil, want a slice")
	}
	if len(got) < 4 {
		t.Fatalf("events of a = %v, want created, updated, state, comment and the label event", issueEventTypes(got))
	}
	for _, e := range got {
		if e.IssueID != a.ID {
			t.Errorf("event %s carries issue_id %q, want only %q", e.Type, e.IssueID, a.ID)
		}
	}
	// Selection and order are the journal's: the same events, in the same order,
	// as filtering the whole journal by issue_id.
	want := eventsOfIssueByScan(t, store, a.ID)
	if strings.Join(issueEventTypes(got), ",") != strings.Join(issueEventTypes(want), ",") {
		t.Errorf("events of a = %v, journal filtered by issue_id = %v", issueEventTypes(got), issueEventTypes(want))
	}
	for i := 1; i < len(got); i++ {
		if got[i].Seq <= got[i-1].Seq {
			t.Errorf("seq not ascending at %d: %d after %d", i, got[i].Seq, got[i-1].Seq)
		}
	}
	// The label event of this card is in the answer; the event without a card
	// (board_updated) exists in the journal and is not.
	hasLabel, hasBoardless := false, false
	for _, e := range got {
		if e.Type == native.EvtLabelRename {
			hasLabel = true
		}
	}
	if err := store.ScanEvents(func(e *native.Event) bool {
		if e.IssueID == "" {
			hasBoardless = true
		}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if !hasLabel {
		t.Errorf("the label_rename event with a's issue_id is missing: %v", issueEventTypes(got))
	}
	if !hasBoardless {
		t.Fatal("test premise: the journal holds no event without a card")
	}
	// b's events do not leak into a's answer.
	gotB, err := store.ListIssueEvents(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range gotB {
		if e.IssueID != b.ID {
			t.Errorf("b's answer holds an event of %q", e.IssueID)
		}
	}
	if len(gotB) == 0 {
		t.Error("b has events of its own")
	}

	// An id with no events is an empty list, never nil.
	none, err := store.ListIssueEvents("native:00000000-0000-0000-0000-00000000feed")
	if err != nil || none == nil || len(none) != 0 {
		t.Errorf("no events: got %#v err=%v, want an empty non-nil slice", none, err)
	}

	// An unreadable record is skipped without an error and without dropping
	// its neighbours.
	plantUnreadable(a.ID)
	after, err := store.ListIssueEvents(a.ID)
	if err != nil {
		t.Fatalf("ListIssueEvents after an unreadable record: %v", err)
	}
	if strings.Join(issueEventTypes(after), ",") != strings.Join(issueEventTypes(got), ",") {
		t.Errorf("after an unreadable record events = %v, want %v", issueEventTypes(after), issueEventTypes(got))
	}

	// The route: 200 with an array, then 404 once the card is deleted — its
	// events stay in the journal but are not served.
	w := serveEvents(store, a.ID)
	if w.Code != http.StatusOK {
		t.Fatalf("GET events: %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Events []native.Event `json:"events"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Events) != len(got) {
		t.Fatalf("route body: err=%v events=%d, want %d", err, len(body.Events), len(got))
	}
	if err := store.Delete(a.ID); err != nil {
		t.Fatalf("Delete a: %v", err)
	}
	w = serveEvents(store, a.ID)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "issue not found") {
		t.Errorf("GET events of a deleted card: %d %s, want 404 issue not found", w.Code, w.Body.String())
	}
	if kept := eventsOfIssueByScan(t, store, a.ID); len(kept) == 0 {
		t.Error("the deleted card's events must stay in the journal")
	}
}

// runUnblockPairSuite closes a blocker and reads the pair the dependent gets.
// Both stores write the same two events; the ORDER differs (file: issue_unblocked
// first, cloud: the column change first), which the caller states.
func runUnblockPairSuite(t *testing.T, store native.BoardStore, wantOrder []string) {
	t.Helper()
	blocker, err := store.Create(native.Issue{Title: "blocker", State: native.StateInProgress})
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Create(native.Issue{Title: "still blocked by another", State: native.StateInProgress})
	if err != nil {
		t.Fatal(err)
	}
	dep, err := store.Create(native.Issue{Title: "dependent", State: native.StateWaitingDeps, Blockers: []string{blocker.ID}})
	if err != nil {
		t.Fatal(err)
	}
	stuck, err := store.Create(native.Issue{Title: "stuck", State: native.StateWaitingDeps, Blockers: []string{blocker.ID, other.ID}})
	if err != nil {
		t.Fatal(err)
	}
	notWaiting, err := store.Create(native.Issue{Title: "not waiting", State: native.StateBacklog, Blockers: []string{blocker.ID}})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.SetState(blocker.ID, native.StateDone); err != nil {
		t.Fatalf("close the blocker: %v", err)
	}
	if got := mustGetIssue(t, store, dep.ID); got.State != native.StateBacklog {
		t.Fatalf("dependent state = %q, want backlog", got.State)
	}

	pair := func(id string) []native.Event {
		var out []native.Event
		evs, err := store.ListIssueEvents(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evs {
			if e.Type == native.EvtIssueUnblocked || (e.Type == native.EvtIssueState && e.Payload["reason"] == tracker.ReasonUnblocked) {
				out = append(out, e)
			}
		}
		return out
	}
	got := pair(dep.ID)
	if strings.Join(issueEventTypes(got), ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("dependent's pair = %v, want %v", issueEventTypes(got), wantOrder)
	}
	for _, e := range got {
		if e.Payload["from"] != native.StateWaitingDeps || e.Payload["to"] != native.StateBacklog {
			t.Errorf("%s payload = %v, want from waiting_deps to backlog", e.Type, e.Payload)
		}
		if e.Type == native.EvtIssueUnblocked && e.Payload["closed_blocker"] != blocker.ID {
			t.Errorf("issue_unblocked closed_blocker = %v, want %s", e.Payload["closed_blocker"], blocker.ID)
		}
	}
	// Only a dependent that really moved gets the pair.
	for name, id := range map[string]string{"still blocked": stuck.ID, "not in waiting_deps": notWaiting.ID} {
		for _, e := range pair(id) {
			t.Errorf("%s card got %s", name, e.Type)
		}
	}
}

func TestNativeStore_IssueEvents(t *testing.T) {
	root := t.TempDir()
	store, err := native.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	runIssueEventsSuite(t, store, store, func(issueID string) {
		f, err := os.OpenFile(filepath.Join(root, "events.jsonl"), os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatalf("open journal: %v", err)
		}
		defer f.Close()
		if _, err := f.WriteString(`{"seq":9999,"type":"issue_updated","issue_id":"` + issueID + `","pay` + "\n"); err != nil {
			t.Fatal(err)
		}
	})
}

func TestNativeStore_UnblockPairIsIssueUnblockedThenStateChange(t *testing.T) {
	store, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runUnblockPairSuite(t, store, []string{"issue_unblocked", "issue_state_changed"})
}

// ---------------------------------------------------------------------------
// Mongo
// ---------------------------------------------------------------------------

func openEventsMongo(t *testing.T) (context.Context, *mongo.Database) {
	t.Helper()
	uri := os.Getenv("ITERION_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("ITERION_TEST_MONGO_URI not set; skipping Mongo issue-events rows")
	}
	ctx, cancel := mongotest.Ctx(t)
	t.Cleanup(cancel)
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatalf("mongo connect: %v", err)
	}
	nonce := make([]byte, 4)
	_, _ = rand.Read(nonce)
	db := client.Database("iterion_events_" + hex.EncodeToString(nonce))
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

func TestMongoStore_IssueEvents(t *testing.T) {
	ctx, db := openEventsMongo(t)
	const tenant = "events-tenant"
	store := boardmongo.New(db, tenant)
	runIssueEventsSuite(t, store, store, func(issueID string) {
		// A document of this tenant and issue whose event cannot be decoded.
		if _, err := db.Collection(boardmongo.EventsCollection).InsertOne(ctx, bson.M{
			"tenant_id": tenant,
			"event":     bson.M{"seq": "not-a-number", "issueid": issueID, "type": 7},
		}); err != nil {
			t.Fatalf("plant the unreadable document: %v", err)
		}
	})
}

func TestMongoStore_UnblockPairIsStateChangeThenIssueUnblocked(t *testing.T) {
	_, db := openEventsMongo(t)
	runUnblockPairSuite(t, boardmongo.New(db, "unblock-tenant"), []string{"issue_state_changed", "issue_unblocked"})
}

// A failure to write issue_unblocked leaves the move in place, fails nothing and
// writes nothing else: the dependent stays visible as a column change with the
// reason "unblocked". The collection rejects exactly that event type, so the
// failure is the database's own.
func TestMongoStore_FailedIssueUnblockedWriteKeepsTheMove(t *testing.T) {
	ctx, db := openEventsMongo(t)
	if err := db.RunCommand(ctx, bson.D{
		{Key: "collMod", Value: boardmongo.EventsCollection},
		{Key: "validator", Value: bson.D{{Key: "event.type", Value: bson.D{{Key: "$ne", Value: "issue_unblocked"}}}}},
		{Key: "validationLevel", Value: "strict"},
		{Key: "validationAction", Value: "error"},
	}).Err(); err != nil {
		t.Fatalf("install the validator: %v", err)
	}
	store := boardmongo.New(db, "unblock-fail-tenant")
	blocker, err := store.Create(native.Issue{Title: "blocker", State: native.StateInProgress})
	if err != nil {
		t.Fatal(err)
	}
	dep, err := store.Create(native.Issue{Title: "dependent", State: native.StateWaitingDeps, Blockers: []string{blocker.ID}})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.SetState(blocker.ID, native.StateDone); err != nil {
		t.Fatalf("closing the blocker must not fail when issue_unblocked cannot be written: %v", err)
	}
	if got := mustGetIssue(t, store, blocker.ID); got.State != native.StateDone {
		t.Errorf("blocker state = %q, want done", got.State)
	}
	got := mustGetIssue(t, store, dep.ID)
	if got.State != native.StateBacklog {
		t.Fatalf("dependent state = %q, want backlog (the move must not be rolled back)", got.State)
	}
	if got.StateReason != tracker.ReasonUnblocked {
		t.Errorf("dependent state reason = %q, want %q", got.StateReason, tracker.ReasonUnblocked)
	}
	evs, err := store.ListIssueEvents(dep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if g := strings.Join(issueEventTypes(evs), ","); g != "issue_created,issue_state_changed" {
		t.Errorf("dependent's events = %s, want only its creation and the column change with reason unblocked", g)
	}
	if len(evs) == 2 && evs[1].Payload["reason"] != tracker.ReasonUnblocked {
		t.Errorf("column change payload = %v, want reason unblocked", evs[1].Payload)
	}
}

type indexInfo struct {
	Name               string `bson:"name"`
	Key                bson.D `bson:"key"`
	Unique             bool   `bson:"unique"`
	ExpireAfterSeconds *int64 `bson:"expireAfterSeconds"`
}

func eventIndexes(t *testing.T, ctx context.Context, db *mongo.Database) map[string]indexInfo {
	t.Helper()
	cur, err := db.Collection(boardmongo.EventsCollection).Indexes().List(ctx)
	if err != nil {
		t.Fatalf("list indexes: %v", err)
	}
	var all []indexInfo
	if err := cur.All(ctx, &all); err != nil {
		t.Fatalf("decode indexes: %v", err)
	}
	out := map[string]indexInfo{}
	for _, ix := range all {
		out[ix.Name] = ix
	}
	return out
}

func TestMongoStore_TenantIssueSeqIndexExistsBesideTenantSeq(t *testing.T) {
	ctx, db := openEventsMongo(t)
	ixs := eventIndexes(t, ctx, db)
	if _, ok := ixs["tenant_seq"]; !ok {
		t.Fatal("tenant_seq must stay")
	}
	ix, ok := ixs["tenant_issue_seq"]
	if !ok {
		t.Fatalf("tenant_issue_seq missing; indexes: %v", ixs)
	}
	wantKey := []string{"tenant_id", "event.issueid", "event.seq"}
	if len(ix.Key) != len(wantKey) {
		t.Fatalf("key = %v, want %v", ix.Key, wantKey)
	}
	for i, e := range ix.Key {
		if e.Key != wantKey[i] {
			t.Errorf("key[%d] = %q, want %q", i, e.Key, wantKey[i])
		}
		switch v := e.Value.(type) {
		case int32:
			if v != 1 {
				t.Errorf("key %q direction %v, want ascending", e.Key, v)
			}
		case int64:
			if v != 1 {
				t.Errorf("key %q direction %v, want ascending", e.Key, v)
			}
		case float64:
			if v != 1 {
				t.Errorf("key %q direction %v, want ascending", e.Key, v)
			}
		default:
			t.Errorf("key %q direction has type %T", e.Key, e.Value)
		}
	}
	if ix.Unique {
		t.Error("tenant_issue_seq must not be unique (an old log may repeat a seq)")
	}
	if ix.ExpireAfterSeconds != nil {
		t.Errorf("tenant_issue_seq has a TTL of %d s; the journal is never trimmed", *ix.ExpireAfterSeconds)
	}
}

// The events of one card are read through the index: an index scan on
// tenant_issue_seq, with the seq order taken off the index — no collection
// scan, no in-memory sort.
func TestMongoStore_IssueEventsQueryUsesTheTenantIssueSeqIndex(t *testing.T) {
	ctx, db := openEventsMongo(t)
	store := boardmongo.New(db, "explain-tenant")
	for i := 0; i < 5; i++ {
		iss, err := store.Create(native.Issue{Title: "c"})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.AddComment(iss.ID, "a", "x"); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := db.RunCommand(ctx, bson.D{
		{Key: "explain", Value: bson.D{
			{Key: "find", Value: boardmongo.EventsCollection},
			{Key: "filter", Value: bson.D{{Key: "tenant_id", Value: "explain-tenant"}, {Key: "event.issueid", Value: "native:x"}}},
			{Key: "sort", Value: bson.D{{Key: "event.seq", Value: 1}}},
		}},
		{Key: "verbosity", Value: "queryPlanner"},
	}).Raw()
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	plan := strings.ReplaceAll(raw.String(), " ", "")
	if !strings.Contains(plan, `"indexName":"tenant_issue_seq"`) {
		t.Errorf("the plan does not use tenant_issue_seq: %s", plan)
	}
	if !strings.Contains(plan, `"stage":"IXSCAN"`) {
		t.Errorf("the plan has no index scan: %s", plan)
	}
	for _, bad := range []string{`"stage":"COLLSCAN"`, `"stage":"SORT"`} {
		if strings.Contains(plan, bad) {
			t.Errorf("the plan contains %s: %s", bad, plan)
		}
	}
}

func TestMongoStore_EnsureSchemaRestartWithTheIndexInPlaceIsQuietAndKeepsIt(t *testing.T) {
	ctx, db := openEventsMongo(t)
	for i := 0; i < 2; i++ {
		if err := boardmongo.EnsureSchema(ctx, db); err != nil {
			t.Fatalf("EnsureSchema restart %d: %v", i+1, err)
		}
	}
	if _, ok := eventIndexes(t, ctx, db)["tenant_issue_seq"]; !ok {
		t.Fatal("tenant_issue_seq lost on restart")
	}
}

// An index of the same name with other options is a conflict, and a conflict is
// not an error: the server starts and the operator's index stays.
func TestMongoStore_EnsureSchemaWithAConflictingTenantIssueSeqStarts(t *testing.T) {
	ctx, db := openEventsMongo(t)
	events := db.Collection(boardmongo.EventsCollection)
	if err := events.Indexes().DropOne(ctx, "tenant_issue_seq"); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if _, err := events.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "tenant_id", Value: 1}, {Key: "event.issueid", Value: 1}, {Key: "event.seq", Value: 1}},
		Options: options.Index().SetName("tenant_issue_seq").SetUnique(true),
	}); err != nil {
		t.Fatalf("create the conflicting index: %v", err)
	}
	if err := boardmongo.EnsureSchema(ctx, db); err != nil {
		t.Fatalf("a conflict must not stop the start: %v", err)
	}
	if !eventIndexes(t, ctx, db)["tenant_issue_seq"].Unique {
		t.Error("EnsureSchema replaced the operator's index")
	}
}

// ---------------------------------------------------------------------------
// a Mongo that cannot answer — needs no server
// ---------------------------------------------------------------------------

func TestMongoStore_UnreachableMongoIsA500ForCommentsAndEvents(t *testing.T) {
	st := unreachableStore(t)

	if _, _, err := st.AddComment("native:x", "alice", "hi"); err == nil || !errors.Is(err, native.ErrBackendFailure) {
		t.Errorf("AddComment on an unreachable store = %v, want an error marked ErrBackendFailure", err)
	}
	if _, err := st.ListIssueEvents("native:x"); err == nil {
		t.Error("ListIssueEvents on an unreachable store returned no error — a failed read is not an empty feed")
	}

	mux := http.NewServeMux()
	(&native.BoardAPI{Resolve: func(*http.Request) (native.BoardStore, error) { return st, nil }}).
		RegisterRoutesWithMiddleware(mux, "/api/v1/native", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/native/issues/native:x/comments", strings.NewReader(`{"body":"hi"}`)))
	if w.Code != http.StatusInternalServerError {
		t.Errorf("POST comment with Mongo down: %d %s, want 500 (it was 400)", w.Code, w.Body.String())
	}
	if w := serveEvents(st, "native:x"); w.Code != http.StatusInternalServerError {
		t.Errorf("GET events with Mongo down: %d %s, want 500", w.Code, w.Body.String())
	}
}
