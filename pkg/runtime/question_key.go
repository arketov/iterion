package runtime

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// questionKeyVersion changes only with the algorithm: a key of another
// version is the key of another question.
const questionKeyVersion = "iterion.question-key.v1"

// questionKey is the identity of one question of a run: the same question,
// asked on the same visit of the same node at the same depth of its
// auto-answer chain, has the same key. The questions arrive masked and
// without the reserved `_` keys, so that the key — shown in records and
// events — is no function of a secret.
func questionKey(runID, nodeID, iterationPath, branchID string, depth int, questions map[string]any) (string, error) {
	h := sha256.New()
	// Each component is its byte length and its bytes, so that no two lists
	// of components read the same.
	add := func(s string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	for _, component := range []string{questionKeyVersion, runID, nodeID, iterationPath, branchID, strconv.Itoa(depth)} {
		add(component)
	}
	keys := make([]string, 0, len(questions))
	for k := range questions {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		text, err := normalizeQuestion(questions[k])
		if err != nil {
			return "", fmt.Errorf("question %q: %w", k, err)
		}
		add(k)
		add(text)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// normalizeQuestion renders one question value for the key: a string with LF
// line ends and no surrounding white space; anything else as compact JSON
// with byte-ordered object keys, no HTML escaping and shortest numbers.
func normalizeQuestion(v any) (string, error) {
	if s, ok := v.(string); ok {
		s = strings.ReplaceAll(s, "\r\n", "\n")
		return strings.TrimSpace(strings.ReplaceAll(s, "\r", "\n")), nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	var tree any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&tree); err != nil {
		return "", err
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(shortestNumbers(tree)); err != nil {
		return "", err
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
}

// shortestNumbers rewrites the fractions and exponents of a decoded JSON tree
// in their shortest form, where that form is the same number. An integer
// literal is already shortest.
func shortestNumbers(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			t[k] = shortestNumbers(child)
		}
	case []any:
		for i, child := range t {
			t[i] = shortestNumbers(child)
		}
	case json.Number:
		if !strings.ContainsAny(string(t), ".eE") {
			return t
		}
		f, err := t.Float64()
		if err != nil {
			return t
		}
		short, err := json.Marshal(f)
		if err != nil {
			return t
		}
		was, okWas := new(big.Rat).SetString(string(t))
		is, okIs := new(big.Rat).SetString(string(short))
		if okWas && okIs && was.Cmp(is) == 0 {
			return json.Number(short)
		}
	}
	return v
}
