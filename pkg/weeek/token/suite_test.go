package token

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/secrets"
)

// env is one fresh store plus the ways to look at what it holds. The same
// suite runs on the memory twin and the local file (layer М, task test) and
// on Mongo (layer К, mongo-conformance): rows НФТ-1.2, steps 6, 7 and 13 of
// the НФТ-1 acceptance algorithm.
type env struct {
	store Store
	key   string
	ctx   context.Context
	// dump returns every stored byte of the store as text ("" when the twin
	// has no wire form, as the memory one).
	dump func(t *testing.T) string
	// fields returns the names of the fields the token record is stored with
	// (nil when the twin has no wire form).
	fields func(t *testing.T) []string
	// list returns the team's secret list, the view the secrets screen shows.
	list func(t *testing.T) []secrets.GenericSecret
}

func assertNoTokenForms(t *testing.T, where, text string, values ...string) {
	t.Helper()
	for _, v := range values {
		for _, f := range formsOf(v) {
			if strings.Contains(text, f) {
				t.Fatalf("%s contains a form of the test token (form of %d bytes)", where, len(f))
			}
		}
	}
}

func runSuite(t *testing.T, newEnv func(t *testing.T) env) {
	sealer := testSealer(t)
	const host = "api.weeek.net"

	t.Run("saved record is a sealed blob without plaintext, tail or fingerprint", func(t *testing.T) {
		e := newEnv(t)
		tok := testToken(t)
		m := mustManager(t, e.store, sealer, e.key)
		if err := m.Save(e.ctx, SaveInput{Value: tok, APIHost: host, CreatedBy: "operator-1"}); err != nil {
			t.Fatalf("Save: %v", err)
		}
		rec, err := e.store.Get(e.ctx, RecordID(e.key))
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if rec.ID != "weeek-token:"+e.key || rec.Name != "weeek:token" || rec.ScopeTeamID != e.key {
			t.Fatalf("record identity = %q %q %q", rec.ID, rec.Name, rec.ScopeTeamID)
		}
		if len(rec.SealedSecret) == 0 || rec.SealedSecret[0] != 0x01 {
			t.Fatalf("sealed value does not start with the version byte 0x01: %x", rec.SealedSecret)
		}
		if bytes.Contains(rec.SealedSecret, []byte(tok)) {
			t.Fatal("sealed value contains the plaintext token")
		}
		if got := rec.AllowedHosts; len(got) != 1 || got[0] != host {
			t.Fatalf("allowed_hosts = %v, want [%s]", got, host)
		}
		if rec.Last4 != "" || rec.Fingerprint != "" || rec.LastUsedAt != nil || rec.ScopeUserID != "" || rec.ForgeTokenProof != nil {
			t.Fatalf("record carries a tail, fingerprint, last use, personal scope or proof: %+v", rec)
		}
		if rec.CreatedBy != "operator-1" || rec.CreatedAt.IsZero() {
			t.Fatalf("creator/time = %q %v", rec.CreatedBy, rec.CreatedAt)
		}
		if d := e.dump(t); d != "" {
			assertNoTokenForms(t, "the stored bytes", d, tok)
		}
		if names := e.fields(t); names != nil {
			for _, bad := range []string{"last4", "fingerprint", "last_used_at", "scope_user", "scope_user_id", "plaintext", "value", "token"} {
				for _, n := range names {
					if n == bad {
						t.Fatalf("the stored record has the field %q: %v", bad, names)
					}
				}
			}
		}
		js, _ := json.Marshal(rec)
		assertNoTokenForms(t, "the JSON of the record", string(js), tok)
		if bytes.Contains(js, []byte("sealed")) {
			t.Fatalf("the JSON of the record names the sealed value: %s", js)
		}
	})

	t.Run("open returns the value only under the record's own AAD and each sealing differs", func(t *testing.T) {
		e := newEnv(t)
		tok := testToken(t)
		m := mustManager(t, e.store, sealer, e.key)
		if err := m.Save(e.ctx, SaveInput{Value: tok, APIHost: host}); err != nil {
			t.Fatalf("Save: %v", err)
		}
		cred, err := m.Open(e.ctx)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if cred.Value() != tok {
			t.Fatal("Open returned a different value")
		}
		rec, _ := e.store.Get(e.ctx, RecordID(e.key))
		if pt, err := secrets.OpenGenericSecret(sealer, RecordID(e.key), rec.SealedSecret); err != nil || string(pt) != tok {
			t.Fatalf("the record id does not open the blob: %v", err)
		}
		if _, err := secrets.OpenGenericSecret(sealer, RecordID(e.key+"-other"), rec.SealedSecret); !errors.Is(err, secrets.ErrSealedAuthenticate) {
			t.Fatalf("the AAD of another record opened the blob: %v", err)
		}
		if err := m.Save(e.ctx, SaveInput{Value: tok, APIHost: host}); err != nil {
			t.Fatalf("second Save: %v", err)
		}
		rec2, _ := e.store.Get(e.ctx, RecordID(e.key))
		if bytes.Equal(rec.SealedSecret, rec2.SealedSecret) {
			t.Fatal("two sealings of one value gave the same blob")
		}
	})

	t.Run("a blob under another key does not open and reports the token as unreadable", func(t *testing.T) {
		e := newEnv(t)
		tok := testToken(t)
		if err := mustManager(t, e.store, sealer, e.key).Save(e.ctx, SaveInput{Value: tok, APIHost: host}); err != nil {
			t.Fatalf("Save: %v", err)
		}
		_, err := mustManager(t, e.store, testSealer(t), e.key).Open(e.ctx)
		if !errors.Is(err, ErrUnreadable) {
			t.Fatalf("Open under another key = %v, want ErrUnreadable", err)
		}
		if strings.Contains(err.Error(), tok) {
			t.Fatal("the error text carries the token")
		}
	})

	t.Run("replacement keeps creator and creation time and takes the new lock", func(t *testing.T) {
		e := newEnv(t)
		t1 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		now := t1
		m := mustManager(t, e.store, sealer, e.key, WithClock(func() time.Time { return now }))
		a, b := testToken(t), testToken(t)
		if err := m.Save(e.ctx, SaveInput{Value: a, APIHost: host, CreatedBy: "first"}); err != nil {
			t.Fatalf("Save: %v", err)
		}
		now = t1.Add(48 * time.Hour)
		if err := m.Save(e.ctx, SaveInput{Value: b, APIHost: "mock.example.test", CreatedBy: "second"}); err != nil {
			t.Fatalf("replace: %v", err)
		}
		rec, _ := e.store.Get(e.ctx, RecordID(e.key))
		if rec.CreatedBy != "first" || !rec.CreatedAt.Equal(t1) {
			t.Fatalf("creator/time changed by a replacement: %q %v", rec.CreatedBy, rec.CreatedAt)
		}
		if len(rec.AllowedHosts) != 1 || rec.AllowedHosts[0] != "mock.example.test" {
			t.Fatalf("allowed_hosts = %v", rec.AllowedHosts)
		}
		cred, err := m.Open(e.ctx)
		if err != nil || cred.Value() != b {
			t.Fatalf("Open after replace: %v", err)
		}
		if d := e.dump(t); d != "" {
			assertNoTokenForms(t, "the stored bytes after a replacement", d, a, b)
		}
	})

	t.Run("concurrent first saves for one key make one record", func(t *testing.T) {
		e := newEnv(t)
		m := mustManager(t, e.store, sealer, e.key)
		const n = 8
		vals := make([]string, n)
		for i := range vals {
			vals[i] = testToken(t)
		}
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errs[i] = m.Save(e.ctx, SaveInput{Value: vals[i], APIHost: host})
			}(i)
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("Save %d: %v", i, err)
			}
		}
		count := 0
		for _, s := range e.list(t) {
			if s.Name == SecretName {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("%d token records after %d concurrent saves, want 1", count, n)
		}
		cred, err := m.Open(e.ctx)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		found := false
		for _, v := range vals {
			found = found || cred.Value() == v
		}
		if !found {
			t.Fatal("the stored value is none of the saved ones")
		}
	})

	t.Run("delete is idempotent and the set flag follows the record", func(t *testing.T) {
		e := newEnv(t)
		m := mustManager(t, e.store, sealer, e.key)
		if set, err := m.IsSet(e.ctx); err != nil || set {
			t.Fatalf("IsSet before a save = %v, %v", set, err)
		}
		if _, err := m.Open(e.ctx); !errors.Is(err, ErrNotSet) {
			t.Fatalf("Open without a record = %v, want ErrNotSet", err)
		}
		if err := m.Save(e.ctx, SaveInput{Value: testToken(t), APIHost: host}); err != nil {
			t.Fatalf("Save: %v", err)
		}
		if set, err := m.IsSet(e.ctx); err != nil || !set {
			t.Fatalf("IsSet after a save = %v, %v", set, err)
		}
		for i := 0; i < 2; i++ {
			if err := m.Delete(e.ctx); err != nil {
				t.Fatalf("Delete #%d: %v", i, err)
			}
		}
		if set, _ := m.IsSet(e.ctx); set {
			t.Fatal("still set after delete")
		}
		if _, err := m.Open(e.ctx); !errors.Is(err, ErrNotSet) {
			t.Fatalf("Open after delete = %v, want ErrNotSet", err)
		}
	})

	t.Run("unchanged tells a replaced or deleted record from the one that was opened", func(t *testing.T) {
		e := newEnv(t)
		m := mustManager(t, e.store, sealer, e.key)
		tok := testToken(t)
		if err := m.Save(e.ctx, SaveInput{Value: tok, APIHost: host}); err != nil {
			t.Fatalf("Save: %v", err)
		}
		cred, _ := m.Open(e.ctx)
		if same, err := m.Unchanged(e.ctx, cred); err != nil || !same {
			t.Fatalf("Unchanged on an untouched record = %v, %v", same, err)
		}
		if err := m.Save(e.ctx, SaveInput{Value: tok, APIHost: host}); err != nil {
			t.Fatalf("re-save: %v", err)
		}
		if same, _ := m.Unchanged(e.ctx, cred); same {
			t.Fatal("Unchanged after a replacement (even by the same value)")
		}
		cred, _ = m.Open(e.ctx)
		_ = m.Delete(e.ctx)
		if same, err := m.Unchanged(e.ctx, cred); err != nil || same {
			t.Fatalf("Unchanged after a delete = %v, %v", same, err)
		}
	})

	t.Run("the record shows in the team list without tail and fingerprint", func(t *testing.T) {
		e := newEnv(t)
		tok := testToken(t)
		if err := mustManager(t, e.store, sealer, e.key).Save(e.ctx, SaveInput{Value: tok, APIHost: host}); err != nil {
			t.Fatalf("Save: %v", err)
		}
		var rows []secrets.GenericSecret
		for _, s := range e.list(t) {
			if s.Name == "weeek:token" {
				rows = append(rows, s)
			}
		}
		if len(rows) != 1 {
			t.Fatalf("%d rows named weeek:token in the secret list, want 1", len(rows))
		}
		r := rows[0]
		if r.Last4 != "" || r.Fingerprint != "" || r.CreatedAt.IsZero() {
			t.Fatalf("list row: last4=%q fingerprint=%q created=%v", r.Last4, r.Fingerprint, r.CreatedAt)
		}
		js, _ := json.Marshal(r)
		if strings.Contains(string(js), `"last4"`) || strings.Contains(string(js), `"fingerprint"`) {
			t.Fatalf("the list row serialises a tail or fingerprint: %s", js)
		}
		assertNoTokenForms(t, "the list row", string(js), tok)
	})
}
