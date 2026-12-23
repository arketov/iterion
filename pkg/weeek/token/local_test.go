package token

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/secrets"
)

// The token record on the memory twin and on the local sealed file: layer М of
// row НФТ-1.2 (steps 6, 7 and 13 of the НФТ-1 algorithm). The Mongo twin runs
// the same suite in mongo_test.go.
func TestTokenRecord_LocalStores(t *testing.T) {
	ctx := context.Background()
	for _, kind := range localStores() {
		kind := kind
		t.Run(kind.name, func(t *testing.T) {
			runSuite(t, func(t *testing.T) env {
				store, file := kind.make(t)
				lister := store.(secrets.GenericSecretStore)
				e := env{
					store: store, key: LocalKey, ctx: ctx,
					dump:   func(*testing.T) string { return "" },
					fields: func(*testing.T) []string { return nil },
					list: func(t *testing.T) []secrets.GenericSecret {
						rows, err := lister.ListByTeam(ctx, LocalKey, "")
						if err != nil {
							t.Fatalf("ListByTeam: %v", err)
						}
						return rows
					},
				}
				if file != "" {
					e.dump = func(t *testing.T) string {
						b, err := os.ReadFile(file)
						if err != nil {
							t.Fatalf("read secrets file: %v", err)
						}
						return string(b)
					}
					e.fields = func(t *testing.T) []string { return fileRecordFields(t, file, RecordID(LocalKey)) }
				}
				return e
			})
		})
	}
}

func fileRecordFields(t *testing.T, file, id string) []string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read secrets file: %v", err)
	}
	var doc struct {
		Secrets []map[string]json.RawMessage `json:"secrets"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("parse secrets file: %v", err)
	}
	for _, rec := range doc.Secrets {
		var rid string
		_ = json.Unmarshal(rec["id"], &rid)
		if rid != id {
			continue
		}
		var names []string
		for k := range rec {
			names = append(names, k)
		}
		return names
	}
	t.Fatalf("no record %q in the secrets file", id)
	return nil
}

// Step 6: the project secrets file holds the record `weeek-token:local` with
// a sealed value field and no plaintext field.
func TestTokenRecord_LocalFileHoldsTheSealedFieldOnly(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := NewLocalStore(dir)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	tok := testToken(t)
	if err := mustManager(t, st, testSealer(t), LocalKey).Save(ctx, SaveInput{Value: tok, APIHost: DefaultAPIHost}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	names := fileRecordFields(t, dirFile(dir), "weeek-token:local")
	has := func(n string) bool {
		for _, x := range names {
			if x == n {
				return true
			}
		}
		return false
	}
	if !has("sealed") || !has("allowed_hosts") {
		t.Fatalf("the file record lacks the sealed value or the lock: %v", names)
	}
	for _, bad := range []string{"plaintext", "value", "token", "last4", "fingerprint"} {
		if has(bad) {
			t.Fatalf("the file record has the field %q", bad)
		}
	}
	// No temporary or lock file of the store directory holds the value either.
	entries, _ := os.ReadDir(dir)
	for _, ent := range entries {
		b, err := os.ReadFile(filepath.Join(dir, ent.Name()))
		if err != nil {
			continue
		}
		assertNoTokenForms(t, "file "+ent.Name(), string(b), tok)
	}
}

// The local mode reads the project file only: a record with the same id in
// another store directory (the machine layer, another project) is never seen,
// and a reopened store finds the saved record on disk.
func TestNewLocalStore_ReadsOnlyItsOwnDirectory(t *testing.T) {
	ctx := context.Background()
	sealer := testSealer(t)
	dirA, dirB := t.TempDir(), t.TempDir()
	a, err := NewLocalStore(dirA)
	if err != nil {
		t.Fatalf("NewLocalStore A: %v", err)
	}
	tok := testToken(t)
	if err := mustManager(t, a, sealer, LocalKey).Save(ctx, SaveInput{Value: tok, APIHost: DefaultAPIHost}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	b, _ := NewLocalStore(dirB)
	if set, err := mustManager(t, b, sealer, LocalKey).IsSet(ctx); err != nil || set {
		t.Fatalf("another directory sees the token: %v %v", set, err)
	}
	again, _ := NewLocalStore(dirA)
	cred, err := mustManager(t, again, sealer, LocalKey).Open(ctx)
	if err != nil || cred.Value() != tok {
		t.Fatalf("a reopened store does not give the saved token back: %v", err)
	}
	if _, err := NewLocalStore(""); err == nil {
		t.Fatal("an empty directory was accepted")
	}
}

// Rule З7: the record name has a colon, so it cannot be created through the
// generic routes and CLI (their names are identifiers) nor declared in a
// workflow `secrets:` block.
func TestSecretName_CannotBeCreatedThroughTheGenericRoutes(t *testing.T) {
	if secrets.ValidGenericSecretName(SecretName) {
		t.Fatalf("%q is a valid generic secret name", SecretName)
	}
	if !strings.Contains(SecretName, ":") {
		t.Fatal("the record name has no colon")
	}
}
