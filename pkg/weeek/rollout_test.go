package weeek

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"reflect"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/arketov/iterion/pkg/dispatcher/boardmongo"
	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/internal/mongotest"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Пв5 (migration spec, "Проверки выкатки и отката"): a mixed fleet — an "old
// replica" with no integration and a new one — over one Mongo and one board.
// The pass of the binding is made by the new replica only; a card the old build
// rewrites keeps its link, so the next pass restores nothing and writes
// nothing to WEEEK. That the family of routes answers on the old build with a
// 404 and no code is held where the routes are mounted
// (pkg/server: TestWeeekRoutes_AreNotMountedWithoutTheBindingStore — a server
// with no binding store is exactly what an old build is to these paths).
//
// It runs where Mongo does (the `mongo-conformance` job, under the race
// detector) and skips without ITERION_TEST_MONGO_URI.
func TestRollout_Pv5_AMixedFleetOverOneMongoAndOneBoard(t *testing.T) {
	uri := os.Getenv("ITERION_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("ITERION_TEST_MONGO_URI not set; skipping the mixed-fleet check over one Mongo")
	}
	c, cancel := mongotest.Ctx(t)
	t.Cleanup(cancel)
	cl, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatalf("mongo connect: %v", err)
	}
	nonce := make([]byte, 6)
	_, _ = rand.Read(nonce)
	db := cl.Database("iterion_weeek_rollout_" + hex.EncodeToString(nonce))
	t.Cleanup(func() {
		drop, stop := mongotest.TeardownCtx()
		defer stop()
		_ = db.Drop(drop)
		_ = cl.Disconnect(drop)
	})

	clock := &fakeClock{t: t0}
	const team = "team-1"
	bindings := binding.NewMongoStore(db, binding.WithClock(clock.Now))
	if err := bindings.EnsureSchema(c); err != nil {
		t.Fatalf("bindings schema: %v", err)
	}
	if err := boardmongo.EnsureSchema(c, db); err != nil {
		t.Fatalf("board schema: %v", err)
	}
	// One board of one team, seen by both builds through their own handle.
	newBoard := boardmongo.New(db, team)
	oldBoard := boardmongo.New(db, team)

	w := weeektest.NewWorld()
	tok := weeektest.RandomToken(t)
	w.AcceptToken(tok, "token")
	w.AddProject(weeektest.ProjectSpec{ID: pid, Name: "Project"})
	w.AddBoard(weeektest.BoardSpec{ID: bid, ProjectID: pid, Name: "Board"})
	w.AddColumn(weeektest.ColumnSpec{ID: colTodo, BoardID: bid, Name: "Todo"})
	w.AddColumn(weeektest.ColumnSpec{ID: colDone, BoardID: bid, Name: "Finished"})
	w.AddTask(weeektest.TaskSpec{ID: 5001, Title: "Task", Places: []weeektest.Place{{Board: bid, Column: colTodo}}})
	srv := weeektest.NewServer(t, w)
	// Guard О10 over the passes.
	weeektest.Watch(t, w, 1, tok)

	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sealer, err := secrets.NewAESGCMSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	secretStore := secrets.NewMemoryGenericSecretStore()
	tm, err := token.New(secretStore, sealer, team)
	if err != nil {
		t.Fatal(err)
	}
	if err := tm.Save(c, token.SaveInput{Value: tok, APIHost: srv.Host()}); err != nil {
		t.Fatalf("save token: %v", err)
	}
	filter := false
	if _, err := bindings.Create(c, team, binding.Settings{
		ProjectID:      pid,
		ImportRules:    []binding.ImportRule{{State: "inbox", ColumnName: "Todo"}},
		AssigneeFilter: &filter,
		StatusMap: []binding.StatusRow{
			{State: "backlog", ColumnName: "Todo"},
			{State: "done", ColumnName: "Finished"},
		},
		IntervalSeconds: 120,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := bindings.Enable(c, team); err != nil {
		t.Fatalf("enable: %v", err)
	}

	// The new replica: the worker and the passes. The old one has none of it.
	logs := &logSink{}
	svc, err := New(Deps{
		Bindings: bindings,
		Boards:   func(string) native.BoardStore { return newBoard },
		Secrets:  secretStore, Sealer: sealer,
		Log: log.NewWithFormat(log.LevelDebug, logs, log.FormatJSON), Now: clock.Now, ReplicaID: "new-replica",
		Client: client.Options{Env: func(k string) string { return map[string]string{client.EnvAPIURL: srv.URL()}[k] }},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if n := svc.Tick(context.Background()); n != 1 {
		t.Fatalf("the new replica ran %d passes, want 1", n)
	}
	cards, err := oldBoard.List(native.ListFilter{})
	if err != nil || len(cards) != 1 || cards[0].BoardLink == nil {
		t.Fatalf("after the first pass the old build sees %d cards (%v), want one with a link", len(cards), err)
	}
	linked := cards[0]
	link := *linked.BoardLink

	// The old build rewrites the card (title and labels, as an operator does on
	// a build that has never heard of the link).
	title, labels := "renamed on the old build", []string{"seen-by-old"}
	if _, err := oldBoard.Update(linked.ID, native.Patch{Title: &title, Labels: &labels}); err != nil {
		t.Fatalf("the old build's update: %v", err)
	}
	after, err := newBoard.Get(linked.ID)
	if err != nil || after.BoardLink == nil || !reflect.DeepEqual(*after.BoardLink, link) {
		t.Fatalf("the link did not survive the rewrite: %+v (%v)", after.BoardLink, err)
	}

	// The next pass (still only the new replica) restores nothing and writes
	// nothing: no new card, no write to WEEEK, the rewritten title is kept.
	clock.Advance(3 * time.Minute)
	if n := svc.Tick(context.Background()); n != 1 {
		t.Fatalf("the second pass: the new replica ran %d, want 1", n)
	}
	cards, err = newBoard.List(native.ListFilter{})
	if err != nil || len(cards) != 1 {
		t.Fatalf("a pass after the rewrite left %d cards (%v), want 1", len(cards), err)
	}
	if cards[0].Title != title || cards[0].BoardLink == nil || !reflect.DeepEqual(*cards[0].BoardLink, link) {
		t.Fatalf("the pass changed the card the old build rewrote: %+v", cards[0])
	}
	if got := w.Counts(); got.Write != 0 {
		t.Fatalf("the rollout made %d writes to WEEEK", got.Write)
	}
	rec, err := bindings.Get(c, team)
	if err != nil || rec.LastPass == nil || rec.LastPass.Outcome != binding.OutcomeOK || rec.SyncLeaseOwner != "" {
		t.Fatalf("the record: %+v (%v)", rec, err)
	}
}
