package client

import (
	"encoding/json"
	"strings"
	"time"
)

// Member is a member of the workspace as the client takes it: the identifier
// and the name parts. The mail, the position, the time zone and the logo are
// personal data no decision needs and are dropped.
type Member struct {
	// ID is the identifier, lower-cased ("Строковые идентификаторы").
	ID         string
	FirstName  string
	LastName   string
	MiddleName string
}

// Tag is a tag of the workspace: the identifier and the title. The colour is
// dropped.
type Tag struct {
	ID    int64
	Title string
}

// Comment is a comment of a task as WEEEK returns it. The text is as it came:
// no trimming and no change of markup.
type Comment struct {
	// ID is the identifier as JSON text (12 or "abc"): opaque, never compared
	// with a number.
	ID string
	// AuthorID is the identifier of the author, lower-cased; empty when WEEEK
	// gave none.
	AuthorID string
	Text     string
	// CreatedAt is zero when WEEEK gave no time or one that is not RFC 3339
	// ("time unknown").
	CreatedAt time.Time
	// ParentID is the identifier of the parent as JSON text; empty when none.
	ParentID string
}

// parseStringID applies the rules of "Строковые идентификаторы": a non-empty
// string with its edges trimmed, lower-cased.
func parseStringID(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	s = strings.ToLower(strings.TrimSpace(s))
	return s, s != ""
}

// parseOpaqueID reads an identifier that is a whole number or a non-empty
// string and keeps its JSON text.
func parseOpaqueID(raw json.RawMessage) (string, bool) {
	if _, ok := parseID(raw); ok {
		return string(raw), true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
		b, _ := json.Marshal(s)
		return string(b), true
	}
	return "", false
}

func parseMembers(obj map[string]json.RawMessage) ([]Member, error) {
	items, err := parseList(obj, "members")
	if err != nil {
		return nil, err
	}
	if err := noMore(obj); err != nil {
		return nil, err
	}
	out := make([]Member, 0, len(items))
	for _, it := range items {
		var m map[string]json.RawMessage
		if json.Unmarshal(it, &m) != nil || m == nil {
			return nil, badResponse("a member is not an object")
		}
		id, ok := parseStringID(m["id"])
		if !ok {
			return nil, badResponse("a member has an invalid id")
		}
		mem := Member{ID: id}
		for key, dst := range map[string]*string{"firstName": &mem.FirstName, "lastName": &mem.LastName, "middleName": &mem.MiddleName} {
			if *dst, ok = optString(m, key); !ok {
				return nil, badResponse("a member name part is not a string")
			}
		}
		out = append(out, mem)
	}
	return out, nil
}

func parseMe(obj map[string]json.RawMessage) (string, error) {
	raw, ok := obj["user"]
	if !ok || isNull(raw) {
		return "", badResponse("the response has no user")
	}
	var u map[string]json.RawMessage
	if json.Unmarshal(raw, &u) != nil || u == nil {
		return "", badResponse("user is not an object")
	}
	id, ok := parseStringID(u["id"])
	if !ok {
		return "", badResponse("the user has an invalid id")
	}
	return id, nil
}

func parseTags(obj map[string]json.RawMessage) ([]Tag, error) {
	items, err := parseList(obj, "tags")
	if err != nil {
		return nil, err
	}
	if err := noMore(obj); err != nil {
		return nil, err
	}
	out := make([]Tag, 0, len(items))
	for _, it := range items {
		var m map[string]json.RawMessage
		if json.Unmarshal(it, &m) != nil || m == nil {
			return nil, badResponse("a tag is not an object")
		}
		id, ok := parseID(m["id"])
		if !ok {
			return nil, badResponse("a tag has an invalid id")
		}
		title, ok := optString(m, "title")
		if !ok {
			return nil, badResponse("a tag title is not a string")
		}
		out = append(out, Tag{ID: id, Title: title})
	}
	return out, nil
}

func parseComment(raw json.RawMessage) (Comment, error) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return Comment{}, badResponse("a comment is not an object")
	}
	id, ok := parseOpaqueID(m["id"])
	if !ok {
		return Comment{}, badResponse("a comment has an invalid id")
	}
	c := Comment{ID: id}
	if r, present := m["authorId"]; present && !isNull(r) {
		if c.AuthorID, ok = parseStringID(r); !ok {
			return Comment{}, badResponse("a comment has an invalid authorId")
		}
	}
	t, present := m["text"]
	if !present || isNull(t) {
		return Comment{}, badResponse("a comment has no text")
	}
	if json.Unmarshal(t, &c.Text) != nil {
		return Comment{}, badResponse("the text of a comment is not a string")
	}
	if r, present := m["createdAt"]; present && !isNull(r) {
		var s string
		if json.Unmarshal(r, &s) != nil {
			return Comment{}, badResponse("createdAt of a comment is not a string")
		}
		if at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s)); err == nil {
			c.CreatedAt = at
		}
	}
	if r, present := m["parentId"]; present && !isNull(r) {
		if c.ParentID, ok = parseOpaqueID(r); !ok {
			return Comment{}, badResponse("a comment has an invalid parentId")
		}
	}
	return c, nil
}

func parseComments(obj map[string]json.RawMessage) ([]Comment, error) {
	items, err := parseList(obj, "comments")
	if err != nil {
		return nil, err
	}
	if err := noMore(obj); err != nil {
		return nil, err
	}
	out := make([]Comment, 0, len(items))
	for _, it := range items {
		c, err := parseComment(it)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}
