package token

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/arketov/iterion/pkg/internal/mongotest"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/store"
)

// The token record on Mongo: layer К of row НФТ-1.2 and step 7 of the НФТ-1
// acceptance algorithm — the record in `generic_secrets` holds the sealed
// value with the version byte 0x01 and the lock, and no plaintext, tail or
// fingerprint; every collection of the database is scanned for the value in
// every form. The same suite as the memory and file twins runs here. Gated on
// ITERION_TEST_MONGO_URI the way every conformance suite is: CI's
// mongo-conformance job sets it (the tree ./pkg/weeek/... is in its package
// list), and a local run without it skips with the reason.
func TestTokenRecord_Mongo(t *testing.T) {
	uri := os.Getenv("ITERION_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("ITERION_TEST_MONGO_URI not set; skipping the Mongo twin of the token record suite")
	}
	ctx, cancel := mongotest.Ctx(t)
	t.Cleanup(cancel)
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatalf("mongo connect: %v", err)
	}
	nonce := make([]byte, 4)
	_, _ = rand.Read(nonce)
	db := client.Database("iterion_weeek_token_" + hex.EncodeToString(nonce))
	t.Cleanup(func() {
		drop, dropCancel := mongotest.TeardownCtx()
		defer dropCancel()
		_ = db.Drop(drop)
		_ = client.Disconnect(drop)
	})
	gs := secrets.NewMongoGenericSecretStore(db)
	if err := gs.EnsureSchema(ctx); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}

	runSuite(t, func(t *testing.T) env {
		// A fresh team per subtest: the record id is built from the key, so
		// subtests do not see each other's records.
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		team := "team-" + hex.EncodeToString(b)
		tctx := store.WithTenant(ctx, team)
		return env{
			store: gs, key: team, ctx: tctx,
			dump: func(t *testing.T) string { return dumpDatabase(t, ctx, db) },
			fields: func(t *testing.T) []string {
				var raw bson.Raw
				err := db.Collection(secrets.GenericSecretsCollectionName).FindOne(ctx, bson.M{"_id": RecordID(team)}).Decode(&raw)
				if err != nil {
					t.Fatalf("read the token document: %v", err)
				}
				elems, err := raw.Elements()
				if err != nil {
					t.Fatalf("elements: %v", err)
				}
				names := make([]string, 0, len(elems))
				for _, e := range elems {
					names = append(names, e.Key())
				}
				return names
			},
			list: func(t *testing.T) []secrets.GenericSecret {
				rows, err := gs.ListByTeam(tctx, team, "")
				if err != nil {
					t.Fatalf("ListByTeam: %v", err)
				}
				return rows
			},
		}
	})
}

// dumpDatabase returns every document of every collection as text: the bytes
// of each document (the sealed blob among them) plus its extended-JSON form.
func dumpDatabase(t *testing.T, ctx context.Context, db *mongo.Database) string {
	t.Helper()
	names, err := db.ListCollectionNames(ctx, bson.M{})
	if err != nil {
		t.Fatalf("list collections: %v", err)
	}
	var sb strings.Builder
	for _, name := range names {
		cur, err := db.Collection(name).Find(ctx, bson.M{})
		if err != nil {
			t.Fatalf("find in %s: %v", name, err)
		}
		for cur.Next(ctx) {
			sb.Write(cur.Current)
			sb.WriteString(cur.Current.String())
			sb.WriteByte('\n')
		}
		if err := cur.Err(); err != nil {
			t.Fatalf("cursor over %s: %v", name, err)
		}
		_ = cur.Close(ctx)
	}
	return sb.String()
}
