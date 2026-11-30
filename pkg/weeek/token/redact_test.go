package token

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"testing"

	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/secrets"
)

// Rule З4: the exact value and its re-encodings are masked.
func TestRedactor_MasksTheValueInEveryForm(t *testing.T) {
	tok := testToken(t)
	r := NewRedactor()
	r.Add(tok)
	forms := formsOf(tok)
	if len(forms) < 8 {
		t.Fatalf("only %d forms of the value", len(forms))
	}
	for _, f := range forms {
		got := r.Redact("before " + f + " after")
		if strings.Contains(got, f) {
			t.Errorf("a form of %d bytes survived: %q", len(f), got)
		}
		if got != "before "+Mask+" after" {
			t.Errorf("masked text = %q", got)
		}
	}
	if got := r.Redact("nothing to hide here"); got != "nothing to hide here" {
		t.Fatalf("an unrelated text changed: %q", got)
	}
}

// The forms the spec lists are all in the set, computed here with the
// standard encoders: raw, base64 (both alphabets, with and without padding),
// hex (both cases), URL-escaped, JSON-escaped.
func TestRedactor_FormSetCoversTheSpecifiedForms(t *testing.T) {
	const tok = `wk_ab"/+&<=`
	have := map[string]bool{}
	for _, f := range formsOf(tok) {
		have[f] = true
	}
	jsonBody, _ := json.Marshal(tok)
	want := map[string]string{
		"raw":            tok,
		"base64 std":     base64.StdEncoding.EncodeToString([]byte(tok)),
		"base64 raw std": base64.RawStdEncoding.EncodeToString([]byte(tok)),
		"base64 url":     base64.URLEncoding.EncodeToString([]byte(tok)),
		"base64 raw url": base64.RawURLEncoding.EncodeToString([]byte(tok)),
		"hex lower":      hex.EncodeToString([]byte(tok)),
		"hex upper":      strings.ToUpper(hex.EncodeToString([]byte(tok))),
		"url query":      url.QueryEscape(tok),
		"url path":       url.PathEscape(tok),
		"json":           string(jsonBody[1 : len(jsonBody)-1]),
	}
	for name, form := range want {
		if !have[form] {
			t.Errorf("form %q (%s) is not in the set", form, name)
		}
	}
}

// Several values (a replaced token keeps being masked) and concurrent use.
func TestRedactor_KeepsEveryAddedValueAndIsSafeConcurrently(t *testing.T) {
	a, b := testToken(t), testToken(t)
	r := NewRedactor()
	var wg sync.WaitGroup
	for _, v := range []string{a, b} {
		wg.Add(1)
		go func(v string) {
			defer wg.Done()
			r.Add(v)
			_ = r.Redact(v)
		}(v)
	}
	wg.Wait()
	got := r.Redact(a + " and " + b)
	if strings.Contains(got, a) || strings.Contains(got, b) {
		t.Fatalf("a value survived: %q", got)
	}
	var nilR *Redactor
	nilR.Add(a)
	if nilR.Redact(a) != a {
		t.Fatal("a nil Redactor changed the text")
	}
	r.Add("")
	if r.Redact("") != "" {
		t.Fatal("empty text")
	}
}

// Saving and opening register the value, so the masking pass of the logs
// knows the current token without the caller doing anything; the Redactor
// plugs into the logger and a line quoting the token is written masked.
func TestRedactor_ManagerFeedsTheLogRedactionPass(t *testing.T) {
	ctx := context.Background()
	r := NewRedactor()
	st := secrets.NewMemoryGenericSecretStore()
	sealer := testSealer(t)
	tok := testToken(t)
	if err := mustManager(t, st, sealer, LocalKey, WithRedactor(r)).Save(ctx, SaveInput{Value: tok, APIHost: DefaultAPIHost}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// A fresh Manager and a fresh Redactor: Open alone teaches it the value.
	r2 := NewRedactor()
	if _, err := mustManager(t, st, sealer, LocalKey, WithRedactor(r2)).Open(ctx); err != nil {
		t.Fatalf("Open: %v", err)
	}
	for name, red := range map[string]*Redactor{"after Save": r, "after Open": r2} {
		var buf bytes.Buffer
		lg := iterlog.New(iterlog.LevelInfo, &buf).WithRedactor(red.Func())
		lg.Info("weeek call failed: token=%s header=Bearer %s", tok, tok)
		out := buf.String()
		if out == "" {
			t.Fatalf("%s: nothing was logged", name)
		}
		assertNoTokenForms(t, name+": the log line", out, tok)
		if !strings.Contains(out, Mask) {
			t.Fatalf("%s: the line is not masked: %q", name, out)
		}
	}
}

// A candidate that failed the form check is registered too: a refusal text or
// a log line that quotes it is masked.
func TestRedactor_ManagerRegistersARefusedCandidate(t *testing.T) {
	r := NewRedactor()
	m := mustManager(t, secrets.NewMemoryGenericSecretStore(), testSealer(t), LocalKey, WithRedactor(r))
	cand := "bad token with spaces"
	if err := m.Save(context.Background(), SaveInput{Value: cand, APIHost: DefaultAPIHost}); !IsCode(err, CodeShapeInvalid) {
		t.Fatalf("Save = %v", err)
	}
	if got := r.Redact("candidate: " + cand); strings.Contains(got, cand) {
		t.Fatalf("a refused candidate is not masked: %q", got)
	}
}
