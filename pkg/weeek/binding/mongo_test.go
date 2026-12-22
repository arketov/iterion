package binding

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/arketov/iterion/pkg/internal/mongotest"
)

// mongoEnv connects to the test database server, or skips with the reason.
// CI's mongo-conformance job sets ITERION_TEST_MONGO_URI (the tree
// ./pkg/weeek/... is in its package list); a plain local run skips.
func mongoEnv(t *testing.T) (*mongo.Client, context.Context) {
	t.Helper()
	uri := os.Getenv("ITERION_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("ITERION_TEST_MONGO_URI not set; skipping the Mongo twin of the binding store suite")
	}
	ctx, cancel := mongotest.Ctx(t)
	t.Cleanup(cancel)
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatalf("mongo connect: %v", err)
	}
	t.Cleanup(func() {
		drop, dropCancel := mongotest.TeardownCtx()
		defer dropCancel()
		_ = client.Disconnect(drop)
	})
	return client, ctx
}

// freshDatabase returns an empty database of its own: every check of the
// suite gets one, so checks that list or scan the collection (the order of the
// list, the due scan) never see another check's records.
func freshDatabase(t *testing.T, client *mongo.Client) *mongo.Database {
	t.Helper()
	nonce := make([]byte, 6)
	_, _ = rand.Read(nonce)
	db := client.Database("iterion_weeek_binding_" + hex.EncodeToString(nonce))
	t.Cleanup(func() {
		drop, dropCancel := mongotest.TeardownCtx()
		defer dropCancel()
		_ = db.Drop(drop)
	})
	return db
}

func newMongoHarness(t *testing.T, client *mongo.Client, ctx context.Context) (*harness, *mongo.Database) {
	t.Helper()
	db := freshDatabase(t, client)
	clk := newClock()
	s := NewMongoStore(db, WithClock(clk.Now))
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}
	raw := func(t *testing.T, key string) map[string]any {
		t.Helper()
		doc, err := db.Collection(CollectionName).FindOne(ctx, bson.M{"_id": key}).Raw()
		if err != nil {
			t.Fatalf("read the document %q: %v", key, err)
		}
		text, err := bson.MarshalExtJSON(doc, false, false)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(text, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	return &harness{store: s, ctx: ctx, clock: clk, raw: raw}, db
}

// The contract suite on Mongo (layer К, row НФТ-3.1): the same checks as the
// memory and the file store.
func TestBindingContract_Mongo(t *testing.T) {
	client, ctx := mongoEnv(t)
	runSuite(t, func(t *testing.T) *harness {
		h, _ := newMongoHarness(t, client, ctx)
		return h
	})
}

func TestBindingMongo_IdentifiersAreInt64InTheDocument(t *testing.T) {
	client, ctx := mongoEnv(t)
	h, db := newMongoHarness(t, client, ctx)
	s := Settings{
		ProjectID: 5, BoardID: MaxID, // 5 would fit an int32: it must still be int64
		Mapping: []MapRow{{State: "backlog", ColumnID: 7}, {State: "done", ColumnID: MaxID}},
	}
	if _, err := h.store.Create(ctx, "a", s); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Enable(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	pass := h.mustClaim(t, "a", "o", h.clock.Now())
	r := errResult(h.clock.Now())
	r.Degraded = Replace(Degraded{Rows: []DegradedRow{{State: "done", ColumnID: 8, Reason: DegradedColumnMissing, Since: h.clock.Now()}}})
	r.Names = &Names{Columns: map[int64]string{7: "Seven"}}
	h.record(t, "a", pass, r)

	var raw bson.Raw
	if err := db.Collection(CollectionName).FindOne(ctx, bson.M{"_id": "a"}).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	wantInt64 := func(v bson.RawValue, what string) {
		t.Helper()
		if v.Type != bson.TypeInt64 {
			t.Errorf("%s is stored as BSON %s, want int64", what, v.Type)
		}
	}
	wantInt64(raw.Lookup("project_id"), "project_id")
	wantInt64(raw.Lookup("board_id"), "board_id")
	rows, err := raw.Lookup("mapping").Array().Values()
	if err != nil || len(rows) != 2 {
		t.Fatalf("mapping: %v %v", rows, err)
	}
	for _, row := range rows {
		wantInt64(row.Document().Lookup("column_id"), "mapping column_id")
	}
	deg, err := raw.Lookup("degraded", "rows").Array().Values()
	if err != nil || len(deg) != 1 {
		t.Fatalf("degraded rows: %v %v", deg, err)
	}
	wantInt64(deg[0].Document().Lookup("column_id"), "degraded column_id")
	for _, f := range []string{"created_at", "updated_at", "last_synced_at", "sync_lease_until"} {
		if v := raw.Lookup(f); v.Type != bson.TypeDateTime {
			t.Errorf("%s is stored as BSON %s, want a date", f, v.Type)
		}
	}
	// Only the specified fields (and `_id`) are in the document.
	elems, _ := raw.Elements()
	known := map[string]bool{"_id": true}
	for _, f := range FieldNames() {
		known[f] = true
	}
	delete(known, "team_id") // the key is the _id
	for _, e := range elems {
		if !known[e.Key()] {
			t.Errorf("the document has a field %q outside the specified list", e.Key())
		}
	}
	if _, err := raw.LookupErr("team_id"); err == nil {
		t.Error("the key is stored twice: `_id` is the key, there is no team_id field")
	}
}

func TestBindingMongo_FieldWrittenOutsideTheStoreSurvivesEveryOperation(t *testing.T) {
	client, ctx := mongoEnv(t)
	h, db := newMongoHarness(t, client, ctx)
	coll := db.Collection(CollectionName)
	now := h.clock.Now()
	h.create(t, "a")
	if _, err := coll.UpdateOne(ctx, bson.M{"_id": "a"}, bson.M{"$set": bson.M{"added_by_a_later_build": bson.M{"x": int32(7)}}}); err != nil {
		t.Fatal(err)
	}
	stillThere := func(after string) {
		t.Helper()
		var raw bson.Raw
		if err := coll.FindOne(ctx, bson.M{"_id": "a"}).Decode(&raw); err != nil {
			t.Fatal(err)
		}
		if v, err := raw.LookupErr("added_by_a_later_build", "x"); err != nil || v.Int32() != 7 {
			t.Fatalf("the field of a later build did not survive %s: %v", after, err)
		}
	}
	steps := []struct {
		name string
		run  func()
	}{
		{"Enable", func() { h.store.Enable(ctx, "a") }},
		{"UpdateSettings", func() { h.store.UpdateSettings(ctx, "a", validSettings()) }},
		{"UpdateSettings with a new board", func() {
			s := validSettings()
			s.BoardID = 9
			h.store.UpdateSettings(ctx, "a", s)
		}},
		{"Claim", func() { h.store.Claim(ctx, "a", time.Time{}, now, "o", LeaseTTL) }},
		{"RecordResult", func() {
			h.store.RecordResult(ctx, "a", PassRef{Owner: "o", ProjectID: 101, BoardID: 9}, errResult(now))
		}},
		{"Suspend", func() {
			h.store.Suspend(ctx, "a", PassRef{Owner: "o", ProjectID: 101, BoardID: 9}, SuspendedToken, now)
		}},
		{"Release", func() { h.store.Release(ctx, "a", "o") }},
		{"ClearSuspension", func() { h.store.ClearSuspension(ctx, "a", SuspendedToken) }},
		{"Disable", func() { h.store.Disable(ctx, "a") }},
	}
	for _, step := range steps {
		step.run()
		stillThere(step.name)
	}
	// And the typed record still reads.
	if _, err := h.store.Get(ctx, "a"); err != nil {
		t.Fatal(err)
	}
}

func TestBindingMongo_EnsureSchemaIsIdempotentAndCreatesTheDueIndex(t *testing.T) {
	client, ctx := mongoEnv(t)
	db := freshDatabase(t, client)
	s := NewMongoStore(db)
	for i := 0; i < 3; i++ {
		if err := s.EnsureSchema(ctx); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	cur, err := db.Collection(CollectionName).Indexes().List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var idx []struct {
		Name   string `bson:"name"`
		Key    bson.D `bson:"key"`
		Unique bool   `bson:"unique"`
	}
	if err := cur.All(ctx, &idx); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, i := range idx {
		if i.Name == "_id_" {
			continue
		}
		if i.Name != DueIndexName {
			t.Errorf("unexpected index %q: the only one besides _id is %q", i.Name, DueIndexName)
			continue
		}
		found = true
		if i.Unique {
			t.Error("the due index must not be unique")
		}
		if len(i.Key) != 2 || i.Key[0].Key != "enabled" || i.Key[1].Key != "last_synced_at" {
			t.Errorf("due index keys = %v, want (enabled, last_synced_at)", i.Key)
		}
	}
	if !found || DueIndexName != "weeek_binding_due" {
		t.Fatalf("the index %q does not exist: %+v", DueIndexName, idx)
	}
	if CollectionName != "weeek_board_bindings" {
		t.Fatalf("collection %q", CollectionName)
	}
	// An index of the same name over other keys conflicts; the call absorbs it.
	other := freshDatabase(t, client)
	if _, err := other.Collection(CollectionName).Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "enabled", Value: 1}},
		Options: options.Index().SetName(DueIndexName),
	}); err != nil {
		t.Fatal(err)
	}
	if err := NewMongoStore(other).EnsureSchema(ctx); err != nil {
		t.Fatalf("an index conflict under the same name must be absorbed: %v", err)
	}
}

// The create is an insert under `_id`: the database refuses the second one
// whatever the store does (the store's own answer is "already exists").
func TestBindingMongo_SecondCreateOfTheSameKeyIsRefusedByTheDatabase(t *testing.T) {
	client, ctx := mongoEnv(t)
	h, db := newMongoHarness(t, client, ctx)
	h.create(t, "a")
	_, err := db.Collection(CollectionName).InsertOne(ctx, bson.M{"_id": "a", "project_id": int64(1)})
	if !mongo.IsDuplicateKeyError(err) {
		t.Fatalf("a second document under the same _id: %v, want a duplicate key error", err)
	}
	_, err = h.store.Create(ctx, "a", validSettings())
	if !errors.Is(err, ErrExists) {
		t.Fatalf("store create of an existing key: %v", err)
	}
}
