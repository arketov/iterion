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

// Comment is a comment of a task as WEEEK returns it. The text is the Markdown
// of the answer as it came: no trimming and no change of markup.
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
	t, present := m["markdown"]
	if !present || isNull(t) {
		return Comment{}, badResponse("a comment has no markdown")
	}
	if json.Unmarshal(t, &c.Text) != nil {
		return Comment{}, badResponse("the markdown of a comment is not a string")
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

// CommentPageSize is the page size of the comment list: the largest the
// reference of the API allows.
const CommentPageSize = 100

// CommentPage is one page of the comment list of a task (call 13).
type CommentPage struct {
	Comments []Comment
	HasMore  bool
}

// CommentList gathers the pages of the comment list of one task; the client and
// the in-memory twin share it. The zero value is an empty list.
type CommentList struct {
	comments []Comment
	seen     map[string]bool
	offset   int
}

// Offset is the offset of the next page: the number of entries received.
func (l *CommentList) Offset() int { return l.offset }

// Comments is the list gathered so far, in the order of the answers, each
// comment once.
func (l *CommentList) Comments() []Comment {
	if l.comments == nil {
		return []Comment{}
	}
	return l.comments
}

// Add appends a page and tells whether the list is whole. A comment that comes
// again (the list moved between two pages) is kept once. A page that announces
// more and gives nothing new is not by the contract: asking again would never
// end.
func (l *CommentList) Add(p CommentPage) (done bool, err error) {
	if l.seen == nil {
		l.seen = map[string]bool{}
	}
	fresh := 0
	for _, c := range p.Comments {
		if l.seen[c.ID] {
			continue
		}
		l.seen[c.ID] = true
		l.comments = append(l.comments, c)
		fresh++
	}
	l.offset += len(p.Comments)
	switch {
	case !p.HasMore:
		return true, nil
	case fresh == 0:
		return false, badResponse("the comment list announces more items and gives nothing new")
	}
	return false, nil
}

func parseCommentPage(obj map[string]json.RawMessage) (CommentPage, error) {
	items, err := parseList(obj, "comments")
	if err != nil {
		return CommentPage{}, err
	}
	rawMore, ok := obj["hasMore"]
	if !ok {
		return CommentPage{}, badResponse("the comment list has no hasMore")
	}
	more, ok := parseBool(rawMore)
	if !ok || strings.TrimSpace(string(rawMore)) == "1" || strings.TrimSpace(string(rawMore)) == "0" {
		return CommentPage{}, badResponse("hasMore is not a boolean")
	}
	out := CommentPage{Comments: make([]Comment, 0, len(items)), HasMore: more}
	for _, it := range items {
		c, err := parseComment(it)
		if err != nil {
			return CommentPage{}, err
		}
		out.Comments = append(out.Comments, c)
	}
	return out, nil
}
