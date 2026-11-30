package token

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"sync"
)

// Mask replaces a known token value (or one of its forms) in a text.
const Mask = "[REDACTED]"

// Redactor masks KNOWN token values in free text (rule З4 of the token
// spec). It is the safety net under З1–З3 for the case a value still lands in
// somebody else's text: the format of a WEEEK token is unknown, so pattern
// masking cannot find it, but the exact value — and its common re-encodings —
// can be found literally.
//
// The forms masked for every added value: raw, base64 (standard and URL,
// padded and not), hex (both cases), URL-escaped (query, path and the strict
// %20 form) and JSON-escaped (with and without HTML escaping). This is the
// "layer 0" form set of docs/secrets.md, restated here because the token
// package is a leaf and does not import the engine's secret guard.
//
// A Redactor is safe for concurrent use. A nil *Redactor masks nothing.
// Redact has the shape of a log redaction pass, so Func plugs into
// pkg/log's Logger.WithRedactor.
type Redactor struct {
	mu       sync.RWMutex
	seen     map[string]struct{}
	forms    []string
	replacer *strings.Replacer
}

// NewRedactor returns an empty Redactor.
func NewRedactor() *Redactor {
	return &Redactor{seen: make(map[string]struct{})}
}

// Add registers a token value. An empty value is ignored. Values stay
// registered: a replaced token is still a secret.
func (r *Redactor) Add(value string) {
	if r == nil || value == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	changed := false
	for _, f := range formsOf(value) {
		if _, dup := r.seen[f]; dup {
			continue
		}
		r.seen[f] = struct{}{}
		r.forms = append(r.forms, f)
		changed = true
	}
	if !changed {
		return
	}
	// strings.Replacer compares old strings in argument order, so the longest
	// form goes first: a form that contains a shorter one is masked whole.
	sort.SliceStable(r.forms, func(i, j int) bool { return len(r.forms[i]) > len(r.forms[j]) })
	pairs := make([]string, 0, 2*len(r.forms))
	for _, f := range r.forms {
		pairs = append(pairs, f, Mask)
	}
	r.replacer = strings.NewReplacer(pairs...)
}

// Redact returns s with every registered form replaced by Mask.
func (r *Redactor) Redact(s string) string {
	if r == nil || s == "" {
		return s
	}
	r.mu.RLock()
	rep := r.replacer
	r.mu.RUnlock()
	if rep == nil {
		return s
	}
	return rep.Replace(s)
}

// Func returns Redact as a plain function, the shape of a log redaction pass.
func (r *Redactor) Func() func(string) string { return r.Redact }

// formsOf lists the distinct textual forms of v, the raw value first.
func formsOf(v string) []string {
	var out []string
	seen := make(map[string]struct{}, 16)
	add := func(s string) {
		if s == "" {
			return
		}
		if _, dup := seen[s]; dup {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	add(v)
	b := []byte(v)
	add(base64.StdEncoding.EncodeToString(b))
	add(base64.RawStdEncoding.EncodeToString(b))
	add(base64.URLEncoding.EncodeToString(b))
	add(base64.RawURLEncoding.EncodeToString(b))
	h := hex.EncodeToString(b)
	add(h)
	add(strings.ToUpper(h))
	add(url.QueryEscape(v))
	add(url.PathEscape(v))
	add(strings.ReplaceAll(url.QueryEscape(v), "+", "%20"))
	for _, body := range jsonBodies(v) {
		add(body)
	}
	return out
}

// jsonBodies returns the JSON string bodies of v: HTML-escaped (Go's default)
// and not.
func jsonBodies(v string) []string {
	var out []string
	if j, err := json.Marshal(v); err == nil && len(j) >= 2 {
		out = append(out, string(j[1:len(j)-1]))
	}
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err == nil {
		if j := strings.TrimSuffix(sb.String(), "\n"); len(j) >= 2 {
			out = append(out, j[1:len(j)-1])
		}
	}
	return out
}
