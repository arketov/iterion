package token

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/secrets"
)

// A value of a wrong form is refused before anything is written, and the
// previously saved token stays and keeps working.
func TestSave_FormRefusalWritesNothingAndKeepsThePreviousToken(t *testing.T) {
	ctx := context.Background()
	sealer := testSealer(t)
	st := secrets.NewMemoryGenericSecretStore()
	m := mustManager(t, st, sealer, LocalKey)
	good := testToken(t)
	if err := m.Save(ctx, SaveInput{Value: good, APIHost: DefaultAPIHost}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	before, _ := st.Get(ctx, RecordID(LocalKey))

	for _, bad := range []string{"", " " + good, good + "\n", "ab cd", "ab\tcd", "ab\x00cd", "a\x00b\x00", "ab​cd", "ab\xffcd"} {
		err := m.Save(ctx, SaveInput{Value: bad, APIHost: DefaultAPIHost})
		if !errors.Is(err, ErrShapeInvalid) {
			t.Fatalf("Save(%q) = %v, want ErrShapeInvalid", bad, err)
		}
		if bad != "" && strings.Contains(err.Error(), bad) {
			t.Fatalf("the refusal text carries the value: %q", err.Error())
		}
	}
	after, _ := st.Get(ctx, RecordID(LocalKey))
	if string(before.SealedSecret) != string(after.SealedSecret) {
		t.Fatal("a refused value changed the stored record")
	}
	cred, err := m.Open(ctx)
	if err != nil || cred.Value() != good {
		t.Fatalf("the previous token no longer opens: %v", err)
	}
}

// Without a sealing mechanism no plaintext is written under any failure.
func TestSave_WithoutSealerIsRefusedAndWritesNothing(t *testing.T) {
	ctx := context.Background()
	st := secrets.NewMemoryGenericSecretStore()
	m := mustManager(t, st, nil, LocalKey)
	err := m.Save(ctx, SaveInput{Value: testToken(t), APIHost: DefaultAPIHost})
	if !errors.Is(err, ErrSecretsUnavailable) {
		t.Fatalf("Save without a sealer = %v, want ErrSecretsUnavailable", err)
	}
	if rows, _ := st.ListByTeam(ctx, LocalKey, ""); len(rows) != 0 {
		t.Fatalf("%d records written without a sealer", len(rows))
	}
	if err := m.Save(ctx, SaveInput{Value: testToken(t), APIHost: ""}); !errors.Is(err, ErrClientMisconfigured) {
		t.Fatalf("Save without a lock host = %v, want ErrClientMisconfigured", err)
	}
}

// A saved token whose sealing mechanism later disappears reports the secret
// store as unavailable, not as "not set" or "unreadable".
func TestOpen_WithoutSealerIsSecretsUnavailable(t *testing.T) {
	ctx := context.Background()
	st := secrets.NewMemoryGenericSecretStore()
	if err := mustManager(t, st, testSealer(t), LocalKey).Save(ctx, SaveInput{Value: testToken(t), APIHost: DefaultAPIHost}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := mustManager(t, st, nil, LocalKey).Open(ctx); !errors.Is(err, ErrSecretsUnavailable) {
		t.Fatalf("Open without a sealer = %v, want ErrSecretsUnavailable", err)
	}
}

// A damaged blob does not open: the pass reports "token cannot be opened" and
// never reaches WEEEK.
func TestOpen_DamagedBlobIsUnreadable(t *testing.T) {
	ctx := context.Background()
	sealer := testSealer(t)
	st := secrets.NewMemoryGenericSecretStore()
	m := mustManager(t, st, sealer, LocalKey)
	if err := m.Save(ctx, SaveInput{Value: testToken(t), APIHost: DefaultAPIHost}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	rec, _ := st.Get(ctx, RecordID(LocalKey))
	rec.SealedSecret[len(rec.SealedSecret)-1] ^= 0xff
	if err := st.Update(ctx, rec); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if _, err := m.Open(ctx); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("Open of a damaged blob = %v, want ErrUnreadable", err)
	}
	rec.SealedSecret = []byte{0x02, 1, 2, 3}
	_ = st.Update(ctx, rec)
	if _, err := m.Open(ctx); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("Open of an unknown version = %v, want ErrUnreadable", err)
	}
}

// A failing store is reported as unavailable on every operation, with the
// store's own failure only behind Unwrap, and a failed write leaves the
// previous value intact.
func TestStoreFailures_AreSecretsUnavailableAndKeepThePreviousValue(t *testing.T) {
	ctx := context.Background()
	sealer := testSealer(t)
	inner := secrets.NewMemoryGenericSecretStore()
	good := testToken(t)
	if err := mustManager(t, inner, sealer, LocalKey).Save(ctx, SaveInput{Value: good, APIHost: DefaultAPIHost}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	f := &fault{Store: inner, getErr: errBoom}
	m := mustManager(t, f, sealer, LocalKey)
	if _, err := m.Open(ctx); !errors.Is(err, ErrSecretsUnavailable) || !errors.Is(err, errBoom) {
		t.Fatalf("Open on a failing store = %v", err)
	}
	if _, err := m.IsSet(ctx); !errors.Is(err, ErrSecretsUnavailable) {
		t.Fatalf("IsSet on a failing store = %v", err)
	}
	if err := m.Save(ctx, SaveInput{Value: testToken(t), APIHost: DefaultAPIHost}); !errors.Is(err, ErrSecretsUnavailable) {
		t.Fatalf("Save on a failing store = %v", err)
	}
	if _, err := m.Unchanged(ctx, Credential{}); !errors.Is(err, ErrSecretsUnavailable) {
		t.Fatalf("Unchanged on a failing store = %v", err)
	}
	if strings.Contains(ErrSecretsUnavailable.Error(), errBoom.Error()) {
		t.Fatal("the fixed text carries the store's failure")
	}

	f = &fault{Store: inner, updateErr: errBoom}
	if err := mustManager(t, f, sealer, LocalKey).Save(ctx, SaveInput{Value: testToken(t), APIHost: DefaultAPIHost}); !errors.Is(err, ErrSecretsUnavailable) {
		t.Fatalf("Save with a failing write = %v", err)
	}
	f = &fault{Store: inner, deleteErr: errBoom}
	if err := mustManager(t, f, sealer, LocalKey).Delete(ctx); !errors.Is(err, ErrSecretsUnavailable) {
		t.Fatalf("Delete on a failing store = %v", err)
	}
	cred, err := mustManager(t, inner, sealer, LocalKey).Open(ctx)
	if err != nil || cred.Value() != good {
		t.Fatalf("the previous token did not survive the failed writes: %v", err)
	}
}

// A first save that loses the create to a concurrent first save becomes a
// replacement of the winner's record: one record, the later value, the
// winner's creator.
func TestSave_LostCreateRaceBecomesAReplacement(t *testing.T) {
	ctx := context.Background()
	sealer := testSealer(t)
	inner := secrets.NewMemoryGenericSecretStore()
	if err := mustManager(t, inner, sealer, LocalKey).Save(ctx, SaveInput{Value: testToken(t), APIHost: DefaultAPIHost, CreatedBy: "winner"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	f := &fault{Store: inner, hideFirstGet: true, createErr: fmt.Errorf("duplicate key")}
	late := testToken(t)
	if err := mustManager(t, f, sealer, LocalKey).Save(ctx, SaveInput{Value: late, APIHost: DefaultAPIHost, CreatedBy: "late"}); err != nil {
		t.Fatalf("late Save: %v", err)
	}
	rec, _ := inner.Get(ctx, RecordID(LocalKey))
	if rec.CreatedBy != "winner" {
		t.Fatalf("creator = %q, want the winner's", rec.CreatedBy)
	}
	cred, err := mustManager(t, inner, sealer, LocalKey).Open(ctx)
	if err != nil || cred.Value() != late {
		t.Fatalf("the later value was not stored: %v", err)
	}
}

// An opened Credential refuses to print under any verb, in JSON and in text.
func TestCredential_NeverPrintsTheValue(t *testing.T) {
	ctx := context.Background()
	st := secrets.NewMemoryGenericSecretStore()
	m := mustManager(t, st, testSealer(t), LocalKey)
	tok := testToken(t)
	if err := m.Save(ctx, SaveInput{Value: tok, APIHost: DefaultAPIHost}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	cred, err := m.Open(ctx)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	type holder struct{ C Credential }
	js, _ := jsonMarshal(holder{cred})
	for _, out := range []string{
		fmt.Sprint(cred), fmt.Sprintf("%v %+v %#v %s %q %x %d", cred, cred, cred, cred, cred, cred, cred),
		fmt.Sprintf("%+v", holder{cred}), fmt.Sprintf("%#v", &holder{cred}), string(js), fmt.Sprint(m),
	} {
		assertNoTokenForms(t, "a printed Credential", out, tok)
	}
	if cred.Value() != tok {
		t.Fatal("Value() does not return the token")
	}
}

// The form refusal names the rule and the position of the character, and the
// rule that rejects a token with edge spaces does not trim it.
func TestValidateShape_AcceptsVisibleTokensAndNamesRuleAndPosition(t *testing.T) {
	for _, ok := range []string{"a", testToken(t), "ключ-токен"} {
		if err := ValidateShape(ok); err != nil {
			t.Fatalf("ValidateShape(%q) = %v", ok, err)
		}
	}
	err := ValidateShape("abc def")
	if !IsCode(err, CodeShapeInvalid) || !strings.Contains(err.Error(), "space at position 3") {
		t.Fatalf("ValidateShape with a space = %v", err)
	}
}
