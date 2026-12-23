package reconcile

import (
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
)

// ФТ-16.1, ФТ-16.2: the table of the spec "Сборка текста".
func TestCommentText_ThePrefixOfTheTemplateGoesBeforeTheUnchangedBody(t *testing.T) {
	for _, c := range []struct {
		name, template, author, bot, state, want string
	}{
		{"the bot of the card", "[iterion · {{bot}}] ", "bugfix", "bugfix", "ready", "[iterion · bugfix] Исправлено"},
		{"the unnamed bot takes the name of the card's", "[iterion · {{bot}}] ", "bot", "bugfix", "ready", "[iterion · bugfix] Исправлено"},
		{"the unnamed bot of a card without one", "[iterion · {{bot}}] ", "bot", "", "ready", "[iterion · bot] Исправлено"},
		{"a person", "[iterion · {{bot}}] ", "operator", "bugfix", "ready", "[iterion · human] Исправлено"},
		{"the empty template is the default", "", "bugfix", "bugfix", "ready", "[iterion · bugfix] Исправлено"},
		{"a space is put in", "[{{author}}/{{state}}]", "operator", "", "review", "[operator/review] Исправлено"},
		{"the space of the template is enough", "[{{author}}] ", " ", "", "ready", "[anonymous] Исправлено"},
		{"escaped braces", "a {{{{b}} {{ bot }}", "bugfix", "bugfix", "ready", "a {{b}} bugfix Исправлено"},
		{"a value is one line", "[{{author}}]", "two\r\nlines", "", "ready", "[two lines] Исправлено"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := outboundText(c.template, &native.Issue{Bot: c.bot, State: c.state},
				native.Comment{Author: c.author, Body: "Исправлено"})
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

// ФТ-17.1, ФТ-17.2: the author of a comment that comes from WEEEK.
func TestCommentText_TheSignatureNamesTheAuthorFromTheCacheOfMembers(t *testing.T) {
	members := []binding.Member{
		{ID: "3f0a9c1e-0000-4000-8000-000000000001", Name: "Member\nA"},
		{ID: "77777777-0000-4000-8000-000000000002", Name: " "},
	}
	for _, c := range []struct{ id, want string }{
		{"3F0A9C1E-0000-4000-8000-000000000001", "WEEEK · Member A"},
		{"77777777-0000-4000-8000-000000000002", "WEEEK · member 77777777"},
		{"abcdef0123", "WEEEK · member abcdef01"},
		{"", "WEEEK · unknown author"},
	} {
		if got := commentSignature(members, c.id); got != c.want {
			t.Errorf("signature of %q = %q, want %q", c.id, got, c.want)
		}
		if !signed(native.Comment{Author: c.want}) {
			t.Errorf("%q is not taken for the integration's", c.want)
		}
	}
	if signed(native.Comment{Author: "operator"}) {
		t.Error("a person is taken for the integration")
	}
}

func TestCommentText_TheFingerprintIgnoresMarkupCaseAndSpacing(t *testing.T) {
	base := fingerprint("[iterion · human] Fixed the café door")
	if !strings.HasPrefix(base, "n1:") || len(base) != len("n1:")+64 {
		t.Fatalf("stored form %q", base)
	}
	for _, same := range []string{
		"**[iterion · human]**\nfixed the CAFÉ door!",
		"[iterion · human] Fixed the cafe\u0301 door", // decomposed
	} {
		if fingerprint(same) != base {
			t.Errorf("%q has another fingerprint", same)
		}
	}
	if fingerprint("[iterion · human] Fixed the café window") == base {
		t.Error("other words give the same fingerprint")
	}
	// Without a letter or a digit the text itself is compared.
	if fingerprint("👍") == fingerprint("👎") || fingerprint("👍  👍") != fingerprint("👍 👍") {
		t.Error("a text of symbols only is not compared by itself")
	}
}

func TestCommentText_TheCountOfUncertainSendsRidesOnTheFingerprint(t *testing.T) {
	hash := fingerprint("x")
	for count, stored := range []string{hash, hash + ":1", hash + ":2"} {
		if got := joinFingerprint(hash, count); got != stored {
			t.Errorf("join %d = %q, want %q", count, got, stored)
		}
		if gotHash, got := splitFingerprint(stored); gotHash != hash || got != count {
			t.Errorf("split %q = %q, %d", stored, gotHash, got)
		}
	}
}
