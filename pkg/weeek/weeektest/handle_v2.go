package weeektest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// createdComment is the typed payload of the creation of a comment, for the
// in-memory twin: the comment the answer carries, or none.
type createdComment struct {
	comment client.Comment
	ok      bool
}

// serveV2 serves the calls 9–14 by the state. Defaults repeat the reference
// of the API, not a live observation; the contract variants break them on
// purpose.
func (w *World) serveV2(req Req, rt route, chosen *Rule) *Reply {
	switch rt.name {
	case "members":
		return w.serveMembers()
	case "me":
		body, _ := json.Marshal(map[string]any{"success": true, "user": map[string]any{
			"id": w.ownerLocked(req.Token), "email": "user@example.invalid", "firstName": "Owner"}})
		return okReply(body, w.ownerLocked(req.Token))
	case "tags":
		return w.serveTags()
	case "settags":
		return w.serveSetTags(rt, req.Body, chosen)
	case "comments":
		return w.serveComments(req, rt)
	}
	return w.serveCreateComment(req, rt)
}

func (w *World) serveMembers() *Reply {
	items := make([]json.RawMessage, 0, len(w.members))
	typed := make([]client.Member, 0, len(w.members))
	unsupported := false
	for _, m := range w.members {
		items = append(items, rawObject(map[string]json.RawMessage{
			"id": jstr(m.ID), "firstName": jstr(m.FirstName), "lastName": jstr(m.LastName), "middleName": jstr(m.MiddleName),
			// Fields the client drops: personal data it must never keep.
			"email": jstr("member@example.invalid"), "position": jstr("position"),
			"timezone": jint(3), "logo": jstr("https://example.invalid/logo.png"),
		}, m.Override))
		typed = append(typed, client.Member{ID: strings.ToLower(strings.TrimSpace(m.ID)),
			FirstName: m.FirstName, LastName: m.LastName, MiddleName: m.MiddleName})
		unsupported = unsupported || len(m.Override) > 0
	}
	rp := listReply("members", items, typed)
	rp.Unsupported = unsupported
	return rp
}

func (w *World) serveTags() *Reply {
	items := make([]json.RawMessage, 0, len(w.tags))
	typed := make([]client.Tag, 0, len(w.tags))
	unsupported := false
	for _, t := range w.tags {
		items = append(items, rawObject(map[string]json.RawMessage{
			"id": jint(t.ID), "title": jstr(t.Title), "color": jstr("#ff0000"),
		}, t.Override))
		typed = append(typed, client.Tag{ID: t.ID, Title: t.Title})
		unsupported = unsupported || len(t.Override) > 0
	}
	rp := listReply("tags", items, typed)
	rp.Unsupported = unsupported
	return rp
}

func (w *World) serveSetTags(rt route, body []byte, chosen *Rule) *Reply {
	t, ok := w.tasks[rt.taskID]
	if !ok {
		return failReply(http.StatusNotFound, "Task not found", nil)
	}
	variant := w.contracts[client.CapTagsWrite]
	if variant == TagsWriteNoEndpoint {
		return failReply(http.StatusMethodNotAllowed, "Method not allowed", nil)
	}
	invalid := func(msg string) *Reply {
		return failReply(http.StatusUnprocessableEntity, "Validation failed", map[string][]string{"tags": {msg}})
	}
	var in map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&in); err != nil || in == nil {
		return invalid("The body must be a JSON object.")
	}
	raw, present := in["tags"]
	if !present {
		return invalid("The tags field is required.")
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return invalid("The tags must be an array.")
	}
	var set []int64
	for _, it := range items {
		id, okID := digitsID(string(it))
		if !okID || id == 0 {
			return invalid("Each tag must be a positive integer.")
		}
		set = append(set, id)
	}
	noChange := variant == TagsWriteNoChange || (chosen != nil && chosen.Action.kind == actNoChange)
	rp := okReply(w.successBody("tags"), nil)
	if noChange {
		return rp
	}
	t.Tags, t.TagsAbsent = set, false
	t.UpdatedAt = w.clock()
	if variant == TagsWriteSideEffect {
		// The write erases the title: the failure the guard of the
		// confirming read exists for.
		t.Title = ""
	}
	rp.Applied = true
	return rp
}

func (w *World) serveComments(req Req, rt route) *Reply {
	if _, ok := w.tasks[rt.taskID]; !ok {
		return failReply(http.StatusNotFound, "Task not found", nil)
	}
	switch w.contracts[client.CapCommentsRead] {
	case CommentsReadNoEndpoint:
		return failReply(http.StatusNotFound, "Not found", nil)
	case CommentsReadBadBody:
		rp := okReply([]byte(`{"comments":"not a list","hasMore":false}`), nil)
		rp.BadBody = "comments is not a list"
		return rp
	}
	limit, offset := 50, 0
	if v := req.Query.Get("limit"); v != "" {
		n, ok := digitsID(v)
		if !ok || n < 1 || n > client.CommentPageSize {
			return failReply(http.StatusUnprocessableEntity, "Validation failed", map[string][]string{"limit": {"The limit must be from 1 to 100."}})
		}
		limit = int(n)
	}
	if v := req.Query.Get("offset"); v != "" {
		n, ok := digitsID(v)
		if !ok {
			return failReply(http.StatusUnprocessableEntity, "Validation failed", map[string][]string{"offset": {"The offset must be at least 0."}})
		}
		offset = int(n)
	}
	var shown []*CommentSpec
	for _, c := range w.comments[rt.taskID] {
		if !c.hidden {
			shown = append(shown, c)
		}
	}
	// The broken pagination ignores the offset and always announces more.
	hasMore := w.contracts[client.CapCommentsRead] == CommentsReadHasMore
	if !hasMore {
		shown = shown[min(offset, len(shown)):]
		hasMore = len(shown) > limit
		shown = shown[:min(limit, len(shown))]
	}
	items := []json.RawMessage{}
	typed := client.CommentPage{Comments: []client.Comment{}, HasMore: hasMore}
	unsupported := false
	for _, c := range shown {
		items = append(items, w.renderComment(c))
		typed.Comments = append(typed.Comments, typedComment(c))
		unsupported = unsupported || len(c.Override) > 0
	}
	body, _ := json.Marshal(map[string]any{"comments": items, "hasMore": hasMore})
	rp := okReply(body, typed)
	rp.Unsupported = unsupported
	return rp
}

func (w *World) serveCreateComment(req Req, rt route) *Reply {
	if _, ok := w.tasks[rt.taskID]; !ok {
		return failReply(http.StatusNotFound, "Task not found", nil)
	}
	variant := w.contracts[client.CapCommentsWrite]
	switch variant {
	case CommentsWriteNoEndpoint:
		return failReply(http.StatusMethodNotAllowed, "Method not allowed", nil)
	case CommentsWriteRejects:
		return failReply(http.StatusUnprocessableEntity, "Validation failed", map[string][]string{"markdown": {"The markdown is not accepted."}})
	}
	var in struct {
		Markdown json.RawMessage `json:"markdown"`
	}
	var text string
	if err := json.Unmarshal(req.Body, &in); err != nil || json.Unmarshal(in.Markdown, &text) != nil || text == "" {
		return failReply(http.StatusUnprocessableEntity, "Validation failed", map[string][]string{"markdown": {"The markdown field is required."}})
	}
	stored := text
	if variant == CommentsWriteWrapped {
		// Markup only: a form with letters of its own would be another text.
		stored = "**" + text + "**"
	}
	id := w.addCommentLocked(rt.taskID, CommentSpec{AuthorID: w.ownerLocked(req.Token), Text: stored})
	list := w.comments[rt.taskID]
	c := list[len(list)-1]
	c.hidden = variant == CommentsWriteNotShown
	_ = id
	var rp *Reply
	if variant == CommentsWriteNoComment {
		rp = okReply([]byte(`{"success":true}`), createdComment{})
	} else {
		body, _ := json.Marshal(map[string]any{"comment": w.renderComment(c)})
		rp = okReply(body, createdComment{comment: typedComment(c), ok: true})
		rp.Unsupported = len(c.Override) > 0
	}
	rp.Applied = true
	return rp
}
