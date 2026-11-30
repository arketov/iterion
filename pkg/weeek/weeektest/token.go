package weeektest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"testing"

	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/weeek/token"
)

// RandomToken returns a synthetic token: random, valid in form, never a real
// credential and never present in code or configuration.
func RandomToken(t testing.TB) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return "wkt_" + hex.EncodeToString(b)
}

// TokenManager is a token Manager over an in-memory sealed secret store, with
// the means to replace the token the way an operator does.
type TokenManager struct {
	*token.Manager
	host string
}

// NewTokenManager saves value as the token of the local binding key, locked
// to host (the host of the fake server, `Server.Host()`), and returns the
// Manager the client opens its token through.
func NewTokenManager(t testing.TB, value, host string) *TokenManager {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand: %v", err)
	}
	sealer, err := secrets.NewAESGCMSealer(key)
	if err != nil {
		t.Fatalf("sealer: %v", err)
	}
	m, err := token.New(secrets.NewMemoryGenericSecretStore(), sealer, token.LocalKey)
	if err != nil {
		t.Fatalf("token.New: %v", err)
	}
	tm := &TokenManager{Manager: m, host: host}
	tm.Replace(t, value)
	return tm
}

// Replace saves a new token value (the lock stays on the same host).
func (tm *TokenManager) Replace(t testing.TB, value string) {
	t.Helper()
	if err := tm.Save(context.Background(), token.SaveInput{Value: value, APIHost: tm.host}); err != nil {
		t.Fatalf("save token: %v", err)
	}
}

// ContainsToken reports whether s carries the token value in a form the
// masking knows: the scanner of the token-leak tests. A text that was already
// masked carries nothing (it holds the mask, not the value). It needs a
// negative control (a string that does carry it) to mean anything.
func ContainsToken(s, value string) bool {
	r := token.NewRedactor()
	r.Add(value)
	return r.Redact(s) != s
}
