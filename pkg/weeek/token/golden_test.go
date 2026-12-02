package token

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/secrets"
)

var updateGolden = flag.Bool("update-weeek-token-golden", false, "rewrite testdata/error_texts.golden after a deliberate change of a token error text")

const goldenPath = "testdata/error_texts.golden"

// Г5 (token part): the text of every token form rule and of every failure
// around the token, with its machine code. The golden file was written from
// the contract examples (the REST error catalog and the token spec) before
// the code, and the output must match it byte for byte; a changed text is a
// changed contract, so the owner document changes in the same commit. No
// token value appears in the file.
func TestErrorTexts_MatchGoldenG5(t *testing.T) {
	var lines []string
	add := func(name string, err error) {
		t.Helper()
		var te *Error
		if !errorsAs(err, &te) {
			t.Fatalf("%s: %v is not a token Error", name, err)
		}
		lines = append(lines, name+"\t"+te.Code()+"\t"+te.Error())
	}

	shape := []struct{ name, value string }{
		{"empty", ""},
		{"invalid_utf8", "ab\xffcd"},
		{"nul_byte", "ab\x00cd"},
		{"utf16_zero_bytes", "a\x00b\x00"},
		{"newline", "ab\ncd"},
		{"tab", "ab\tcd"},
		{"edge_space", " abcd"},
		{"inner_space", "ab cd"},
		{"control_char", "ab\x01cd"},
		{"del_byte", "ab\x7fcd"},
		{"no_break_space", "ab cd"},
		{"zero_width_space", "ab​cd"},
	}
	for _, c := range shape {
		err := ValidateShape(c.value)
		if err == nil {
			t.Fatalf("shape/%s: accepted", c.name)
		}
		add("shape/"+c.name, err)
	}

	// The failures around the token, produced by the real code paths.
	ctx := context.Background()
	sealer := testSealer(t)
	st := secrets.NewMemoryGenericSecretStore()
	m := mustManager(t, st, sealer, LocalKey)
	_, err := m.Open(ctx)
	add("open/not_set", err)

	if err := m.Save(ctx, SaveInput{Value: testToken(t), APIHost: DefaultAPIHost}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	_, err = mustManager(t, st, testSealer(t), LocalKey).Open(ctx)
	add("open/unreadable", err)
	_, err = mustManager(t, st, nil, LocalKey).Open(ctx)
	add("open/secrets_unavailable", err)

	cred, err := m.Open(ctx)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	add("lock/address_mismatch", cred.CheckURL(mustParse(t, "https://evil.example/x")))
	add("lock/client_misconfigured", cred.CheckURL(mustParse(t, "http://api.weeek.net/x")))

	got := strings.Join(lines, "\n") + "\n"
	if *updateGolden {
		if err := os.WriteFile(goldenPath, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}
	raw, err := os.ReadFile(filepath.FromSlash(goldenPath))
	if err != nil {
		t.Fatalf("read the golden (-update-weeek-token-golden writes it): %v", err)
	}
	want := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if got != want {
		t.Fatalf("the error texts differ from %s (-update-weeek-token-golden rewrites it after a deliberate change):\n--- got:\n%s--- want:\n%s", goldenPath, got, want)
	}
}

// The golden carries no token value and no tail: its lines are fixed
// templates. A token-shaped value pushed through the refusal paths does not
// appear in any text either.
func TestErrorTexts_NeverCarryTheValue(t *testing.T) {
	tok := testToken(t)
	for _, bad := range []string{" " + tok, tok + "\n", tok + " x", tok[:6] + "\x00" + tok[6:]} {
		err := ValidateShape(bad)
		if err == nil {
			t.Fatalf("accepted %q", bad)
		}
		assertNoTokenForms(t, "a form refusal", err.Error(), tok)
	}
	raw, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	assertNoTokenForms(t, "the golden file", string(raw), tok)
}
