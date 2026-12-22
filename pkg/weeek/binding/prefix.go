package binding

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The syntax of the comment prefix template (comment-sync.md, "Шаблон
// префикса"). The record keeps the template as the operator typed it; this
// file only reads it: the store checks it, the sync assembles the text from
// the parts.

// MaxCommentPrefixLen is the longest accepted template, in characters. It
// counts the template, not the text made of it.
const MaxCommentPrefixLen = 500

// PrefixVar is the name of a variable of the template.
type PrefixVar string

const (
	PrefixVarBot    PrefixVar = "bot"
	PrefixVarAuthor PrefixVar = "author"
	PrefixVarState  PrefixVar = "state"
)

// prefixVars lists the variables in the order the explanation names them.
var prefixVars = []PrefixVar{PrefixVarBot, PrefixVarAuthor, PrefixVarState}

// PrefixPart is one part of a parsed template: a literal text, or a variable
// when Var is set.
type PrefixPart struct {
	Literal string
	Var     PrefixVar
}

// ParsePrefixTemplate reads a comment prefix template left to right:
// `{{name}}` (spaces around the name allowed) is a variable, `{{{{` is a
// literal `{{`, any other `{{` is a mistake, everything else — a lone `}}`
// included — is literal text kept as typed. An empty template has no parts.
// The error names the broken condition and the position of it, counted in
// characters from 1.
func ParsePrefixTemplate(tmpl string) ([]PrefixPart, error) {
	if n := utf8.RuneCountInString(tmpl); n > MaxCommentPrefixLen {
		return nil, fmt.Errorf("the template is %d characters long, at most %d (position %d)", n, MaxCommentPrefixLen, MaxCommentPrefixLen+1)
	}
	position := 0
	for _, r := range tmpl {
		position++
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return nil, fmt.Errorf("a control character %U at position %d: the prefix is one line", r, position)
		}
	}
	if tmpl != "" && strings.TrimSpace(tmpl) == "" {
		return nil, fmt.Errorf("the template is made of spaces only (position 1); leave it empty for the default prefix")
	}
	var parts []PrefixPart
	var literal strings.Builder
	flush := func() {
		if literal.Len() > 0 {
			parts = append(parts, PrefixPart{Literal: literal.String()})
			literal.Reset()
		}
	}
	for i := 0; i < len(tmpl); {
		rest := tmpl[i:]
		switch {
		case strings.HasPrefix(rest, "{{{{"):
			literal.WriteString("{{")
			i += 4
		case strings.HasPrefix(rest, "{{"):
			at := utf8.RuneCountInString(tmpl[:i]) + 1
			name, size, err := readPrefixVar(rest)
			if err != nil {
				return nil, fmt.Errorf("%w (position %d)", err, at)
			}
			flush()
			parts = append(parts, PrefixPart{Var: name})
			i += size
		default:
			_, size := utf8.DecodeRuneInString(rest)
			literal.WriteString(rest[:size])
			i += size
		}
	}
	flush()
	return parts, nil
}

// readPrefixVar reads the substitution s starts with and returns its variable
// and its length in bytes.
func readPrefixVar(s string) (PrefixVar, int, error) {
	i := 2 // past "{{"
	skipSpaces := func() {
		for i < len(s) && s[i] == ' ' {
			i++
		}
	}
	skipSpaces()
	start := i
	for i < len(s) && s[i] >= 'a' && s[i] <= 'z' {
		i++
	}
	name := PrefixVar(s[start:i])
	skipSpaces()
	if name == "" || !strings.HasPrefix(s[i:], "}}") {
		return "", 0, fmt.Errorf("a substitution is not closed, or its name is empty or has characters other than lowercase latin letters; write {{{{ for a literal {{")
	}
	for _, v := range prefixVars {
		if name == v {
			return name, i + 2, nil
		}
	}
	return "", 0, fmt.Errorf("unknown variable %q, the variables are %s, %s and %s", name, PrefixVarBot, PrefixVarAuthor, PrefixVarState)
}
