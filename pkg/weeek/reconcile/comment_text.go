package reconcile

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// The texts of the comments (comment-sync spec): the prefix of a comment that
// goes to WEEEK, the signature of one that comes from it, the fingerprint that
// tells "the same text" on the two sides.

// signaturePrefix starts the author of every card comment the integration
// wrote: such a comment is one half of a pair by definition and never goes
// back to WEEEK, even when the record of its pair is lost.
const signaturePrefix = "WEEEK · "

// defaultCommentPrefix is what an empty template of the binding means. The
// prefix cannot be turned off.
const defaultCommentPrefix = "[iterion · {{bot}}] "

// The words that stand for a value a comment does not have.
const (
	authorAnonymous = "anonymous"
	authorHuman     = "human"
	// botAuthor is the author a comment of a bot carries when the writer did
	// not name the bot.
	botAuthor = "bot"
)

// cleanValue makes a value fit one line: every run of line breaks and control
// characters is one space, the edges are trimmed.
func cleanValue(s string) string {
	var b strings.Builder
	broken := false
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			broken = true
			continue
		}
		if broken {
			b.WriteByte(' ')
			broken = false
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// prefixValue is the value of a variable of the template for a comment of a
// card, never empty.
func prefixValue(v binding.PrefixVar, card *native.Issue, c native.Comment) string {
	author := strings.TrimSpace(c.Author)
	assigned := strings.TrimSpace(card.Bot)
	var out string
	switch v {
	case binding.PrefixVarAuthor:
		out = author
	case binding.PrefixVarState:
		out = card.State
	case binding.PrefixVarBot:
		unnamed := strings.EqualFold(author, botAuthor)
		switch {
		case unnamed && assigned != "":
			out = assigned
		case unnamed, assigned != "" && strings.EqualFold(author, assigned):
			out = author
		default:
			return authorHuman
		}
	}
	if out = cleanValue(out); out != "" {
		return out
	}
	return authorAnonymous
}

// outboundText is the text a comment of a card has in WEEEK: the prefix of the
// template of the binding, a space when the prefix does not end with one, and
// the body unchanged.
func outboundText(template string, card *native.Issue, c native.Comment) string {
	if template == "" {
		template = defaultCommentPrefix
	}
	parts, err := binding.ParsePrefixTemplate(template)
	if err != nil {
		// The store refuses such a template; a record that has one anyway gets
		// the default rather than an unreadable prefix.
		parts, _ = binding.ParsePrefixTemplate(defaultCommentPrefix)
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Var == "" {
			b.WriteString(p.Literal)
			continue
		}
		b.WriteString(prefixValue(p.Var, card, c))
	}
	prefix := b.String()
	if last, _ := utf8.DecodeLastRuneInString(prefix); !unicode.IsSpace(last) {
		prefix += " "
	}
	return prefix + c.Body
}

// commentSignature is the author of a card comment that comes from WEEEK: the
// name of the author from the cache of the member names of the binding (the
// pass reads no members), else the first characters of the identifier.
func commentSignature(members []binding.Member, authorID string) string {
	id := binding.NormalizeMemberID(authorID)
	if id == "" {
		return signaturePrefix + "unknown author"
	}
	for _, m := range members {
		if binding.NormalizeMemberID(m.ID) != id {
			continue
		}
		if name := cleanValue(m.Name); name != "" {
			return signaturePrefix + name
		}
		break
	}
	short := []rune(id)
	if len(short) > 8 {
		short = short[:8]
	}
	return signaturePrefix + "member " + string(short)
}

// signed says the card comment was written by the integration.
func signed(c native.Comment) bool {
	return strings.HasPrefix(strings.TrimSpace(c.Author), signaturePrefix)
}

// foldRune is the simple case folding of a rune: the smallest rune of its
// orbit, so that every case of a letter gives the same one.
func foldRune(r rune) rune {
	out := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		out = min(out, f)
	}
	return out
}

// The stored form of a fingerprint is `n1:<64 hex digits>`; a record "in
// flight" towards WEEEK may add `:1` or `:2`, the number of its sends with an
// unknown outcome.
const (
	fingerprintVersion = "n1"
	// maxUncertainSends is the number of sends with an unknown outcome after
	// which a comment is "not delivered" and is not sent again: without it a
	// wrong path or answer form would add a comment to WEEEK on every pass.
	maxUncertainSends = 2
)

// fingerprint is the fingerprint of exactly the text sent to the other side
// (version n1): NFC and simple case folding, the letters and digits alone, so
// that the markup, the spaces and the punctuation WEEEK may render otherwise do
// not count. A text with no letter and no digit is compared by itself, with
// its spaces collapsed.
func fingerprint(text string) string {
	folded := strings.Map(foldRune, norm.NFC.String(text))
	kept := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsNumber(r) {
			return r
		}
		return -1
	}, folded)
	if kept == "" {
		kept = strings.Join(strings.Fields(folded), " ")
	}
	sum := sha256.Sum256([]byte(kept))
	return fingerprintVersion + ":" + hex.EncodeToString(sum[:])
}

// splitFingerprint takes a stored fingerprint apart: the part that is compared
// and the number of uncertain sends.
func splitFingerprint(stored string) (hash string, uncertain int) {
	version, rest, ok := strings.Cut(stored, ":")
	if !ok {
		return stored, 0
	}
	digest, count, ok := strings.Cut(rest, ":")
	if ok {
		switch count {
		case "1":
			uncertain = 1
		case "2":
			uncertain = maxUncertainSends
		}
	}
	return version + ":" + digest, uncertain
}

// joinFingerprint is the stored form of a fingerprint with its count.
func joinFingerprint(hash string, uncertain int) string {
	switch {
	case uncertain <= 0:
		return hash
	case uncertain >= maxUncertainSends:
		return hash + ":2"
	}
	return hash + ":1"
}

// blankComment says a WEEEK comment has no text: the card store refuses such a
// comment, so it is passed over.
func blankComment(c client.Comment) bool { return strings.TrimSpace(c.Text) == "" }
