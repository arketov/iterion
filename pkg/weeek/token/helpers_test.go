package token

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/arketov/iterion/pkg/secrets"
)

// testToken returns a synthetic random token: never a real credential, not
// present in code or configuration, with a unique tail. The shape carries
// characters that need escaping in URLs and JSON so the masking tests mean
// something.
func testToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return "wk_" + hex.EncodeToString(b) + `"/+&<=`
}

func testSealer(t *testing.T) *secrets.AESGCMSealer {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand: %v", err)
	}
	s, err := secrets.NewAESGCMSealer(key)
	if err != nil {
		t.Fatalf("sealer: %v", err)
	}
	return s
}

// storeKind builds a fresh store of one kind. file is the path of the secrets
// file for the file kind, "" for memory.
type storeKind struct {
	name string
	make func(t *testing.T) (store Store, file string)
}

// localStores are the stores of the layer М: the memory twin and the local
// sealed file. The Mongo twin runs in mongo_test.go under the same checks.
func localStores() []storeKind {
	return []storeKind{
		{name: "memory", make: func(t *testing.T) (Store, string) {
			return secrets.NewMemoryGenericSecretStore(), ""
		}},
		{name: "file", make: func(t *testing.T) (Store, string) {
			dir := t.TempDir()
			s, err := NewLocalStore(dir)
			if err != nil {
				t.Fatalf("NewLocalStore: %v", err)
			}
			return s, dirFile(dir)
		}},
	}
}

func mustManager(t *testing.T, store Store, sealer secrets.Sealer, key string, opts ...Option) *Manager {
	t.Helper()
	m, err := New(store, sealer, key, opts...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return m
}

// fault wraps a Store and injects failures, by kind of call.
type fault struct {
	Store
	getErr, createErr, updateErr, deleteErr error
	// hideFirstGet makes the first Get answer "not found" although the record
	// exists: a reader that lost the race to a concurrent first save.
	hideFirstGet bool
	gets         int
}

func (f *fault) Get(ctx context.Context, id string) (secrets.GenericSecret, error) {
	f.gets++
	if f.getErr != nil {
		return secrets.GenericSecret{}, f.getErr
	}
	if f.hideFirstGet && f.gets == 1 {
		return secrets.GenericSecret{}, secrets.ErrGenericSecretNotFound
	}
	return f.Store.Get(ctx, id)
}

func (f *fault) Create(ctx context.Context, s secrets.GenericSecret) error {
	if f.createErr != nil {
		return f.createErr
	}
	return f.Store.Create(ctx, s)
}

func (f *fault) Update(ctx context.Context, s secrets.GenericSecret) error {
	if f.updateErr != nil {
		return f.updateErr
	}
	return f.Store.Update(ctx, s)
}

func (f *fault) Delete(ctx context.Context, id string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	return f.Store.Delete(ctx, id)
}

var errBoom = errors.New("boom: store down")

func dirFile(dir string) string { return filepath.Join(dir, secrets.LocalSecretsFileName) }

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

func errorsAs(err error, target **Error) bool { return errors.As(err, target) }
