package native_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
)

func validLink() *native.BoardLink {
	return &native.BoardLink{
		Kind:     "ext-board_1",
		BoardID:  202,
		TaskID:   5001,
		State:    native.StateReady,
		ColumnID: 302,
	}
}

func TestBoardLinkValidate(t *testing.T) {
	const max = native.MaxBoardLinkID
	cases := []struct {
		name    string
		mutate  func(l *native.BoardLink)
		wantErr string // substring; "" = valid
	}{
		{"valid", func(l *native.BoardLink) {}, ""},
		{"largest ids", func(l *native.BoardLink) { l.BoardID, l.TaskID, l.ColumnID, l.ParentTaskID = max, max, max, max }, ""},
		{"no column and no parent", func(l *native.BoardLink) { l.ColumnID, l.ParentTaskID = 0, 0 }, ""},
		{"32-char kind", func(l *native.BoardLink) { l.Kind = strings.Repeat("a", 32) }, ""},
		{"empty kind", func(l *native.BoardLink) { l.Kind = "" }, "kind"},
		{"33-char kind", func(l *native.BoardLink) { l.Kind = strings.Repeat("a", 33) }, "kind"},
		{"upper-case kind", func(l *native.BoardLink) { l.Kind = "Weeek" }, "kind"},
		{"kind with a space", func(l *native.BoardLink) { l.Kind = "a b" }, "kind"},
		{"kind with a dot", func(l *native.BoardLink) { l.Kind = "a.b" }, "kind"},
		{"zero board id", func(l *native.BoardLink) { l.BoardID = 0 }, "board_id"},
		{"negative board id", func(l *native.BoardLink) { l.BoardID = -1 }, "board_id"},
		{"board id above 2^53-1", func(l *native.BoardLink) { l.BoardID = max + 1 }, "board_id"},
		{"zero task id", func(l *native.BoardLink) { l.TaskID = 0 }, "task_id"},
		{"task id above 2^53-1", func(l *native.BoardLink) { l.TaskID = max + 1 }, "task_id"},
		{"negative column id", func(l *native.BoardLink) { l.ColumnID = -5 }, "column_id"},
		{"column id above 2^53-1", func(l *native.BoardLink) { l.ColumnID = max + 1 }, "column_id"},
		{"negative parent id", func(l *native.BoardLink) { l.ParentTaskID = -1 }, "parent_task_id"},
		{"parent id above 2^53-1", func(l *native.BoardLink) { l.ParentTaskID = max + 1 }, "parent_task_id"},
		{"empty state", func(l *native.BoardLink) { l.State = "" }, "state"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := validLink()
			tc.mutate(l)
			err := l.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() = %v, want an error naming %q", err, tc.wantErr)
			}
		})
	}
	var nilLink *native.BoardLink
	if err := nilLink.Validate(); err != nil {
		t.Fatalf("a nil link is no link and always valid, got %v", err)
	}
}

func TestBoardLinkEqualIgnoresOnlyTheConflictStamp(t *testing.T) {
	at1 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	at2 := at1.Add(time.Hour)
	mk := func() *native.BoardLink {
		l := validLink()
		l.Completed = true
		l.ParentTaskID = 7
		l.BlockerPlaced = true
		l.Conflict = &native.BoardLinkConflict{From: "done", To: "ready", ColumnID: 303, Reason: "board refused the reopen", At: at1}
		return l
	}
	a, b := mk(), mk()
	b.Conflict.At = at2
	if !a.Equal(b) || !b.Equal(a) {
		t.Fatal("links differing only in conflict.at must be equal: the refusal keeps its first stamp")
	}

	fields := map[string]func(l *native.BoardLink){
		"kind":               func(l *native.BoardLink) { l.Kind = "other" },
		"board_id":           func(l *native.BoardLink) { l.BoardID++ },
		"task_id":            func(l *native.BoardLink) { l.TaskID++ },
		"state":              func(l *native.BoardLink) { l.State = "review" },
		"column_id":          func(l *native.BoardLink) { l.ColumnID++ },
		"completed":          func(l *native.BoardLink) { l.Completed = false },
		"parent_task_id":     func(l *native.BoardLink) { l.ParentTaskID++ },
		"blocker_placed":     func(l *native.BoardLink) { l.BlockerPlaced = false },
		"conflict dropped":   func(l *native.BoardLink) { l.Conflict = nil },
		"conflict.from":      func(l *native.BoardLink) { l.Conflict.From = "blocked" },
		"conflict.to":        func(l *native.BoardLink) { l.Conflict.To = "review" },
		"conflict.column_id": func(l *native.BoardLink) { l.Conflict.ColumnID++ },
		"conflict.reason":    func(l *native.BoardLink) { l.Conflict.Reason = "another reason" },
	}
	for name, mutate := range fields {
		c := mk()
		mutate(c)
		if a.Equal(c) {
			t.Errorf("a different %s must not compare equal", name)
		}
	}

	var nilLink *native.BoardLink
	if !nilLink.Equal(nil) || nilLink.Equal(a) || a.Equal(nil) {
		t.Fatal("nil equals only nil")
	}
}

func TestBoardLinkCloneIsDeep(t *testing.T) {
	orig := validLink()
	orig.Conflict = &native.BoardLinkConflict{From: "done", To: "ready", Reason: "r"}
	c := orig.Clone()
	if c == orig || c.Conflict == orig.Conflict {
		t.Fatal("Clone must copy the link and its nested conflict")
	}
	c.State = "review"
	c.Conflict.Reason = "changed"
	if orig.State != native.StateReady || orig.Conflict.Reason != "r" {
		t.Fatalf("mutating the copy changed the original: %+v / %+v", orig, orig.Conflict)
	}
	var nilLink *native.BoardLink
	if nilLink.Clone() != nil {
		t.Fatal("Clone of nil must be nil")
	}
}

func TestBoardLinkJSONShape(t *testing.T) {
	l := validLink()
	l.Completed = true
	l.Conflict = &native.BoardLinkConflict{From: "done", To: "ready", ColumnID: 303, Reason: "r", At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	l.ParentTaskID = 9
	l.BlockerPlaced = true
	iss := native.Issue{ID: "native:x", Title: "t", State: native.StateReady, BoardLink: l}
	raw, err := json.Marshal(iss)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	link, _ := m["board_link"].(map[string]any)
	if link == nil {
		t.Fatalf("card JSON has no board_link: %s", raw)
	}
	for _, k := range []string{"kind", "board_id", "task_id", "state", "column_id", "completed", "conflict", "parent_task_id", "blocker_placed"} {
		if _, ok := link[k]; !ok {
			t.Errorf("board_link has no %q: %v", k, link)
		}
	}
	conflict, _ := link["conflict"].(map[string]any)
	for _, k := range []string{"from", "to", "column_id", "reason", "at"} {
		if _, ok := conflict[k]; !ok {
			t.Errorf("board_link.conflict has no %q: %v", k, conflict)
		}
	}

	// A card with no link carries no key at all, so every existing card
	// reads as before.
	raw, _ = json.Marshal(native.Issue{ID: "native:y", Title: "t", State: native.StateReady})
	if strings.Contains(string(raw), "board_link") {
		t.Fatalf("a card without a link must not emit board_link: %s", raw)
	}
	// And a minimal link omits the optional fields.
	raw, _ = json.Marshal(native.Issue{ID: "native:z", Title: "t", State: native.StateReady,
		BoardLink: &native.BoardLink{Kind: "k", BoardID: 1, TaskID: 2, State: native.StateReady}})
	for _, k := range []string{"column_id", "completed", "conflict", "parent_task_id", "blocker_placed"} {
		if strings.Contains(string(raw), `"`+k+`"`) {
			t.Errorf("a minimal link must omit %q: %s", k, raw)
		}
	}
}

// The REST create and patch bodies do not declare board_link, so a client
// can neither set, change nor clear the link — the request is handled as if
// the field were absent (an unknown field of the body, not a refusal) — while
// reads return it.
func TestHTTPBoardLinkIsReadOnlyForClients(t *testing.T) {
	srv, s := newServerWithStore(t)
	defer srv.Close()

	do := func(method, path, body string) (int, native.Issue) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, bytes.NewBufferString(body))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		var iss native.Issue
		_ = json.NewDecoder(resp.Body).Decode(&iss)
		return resp.StatusCode, iss
	}
	const forged = `"board_link":{"kind":"forged","board_id":1,"task_id":2,"state":"ready"}`

	// Create: accepted as a request without the field.
	code, created := do(http.MethodPost, "/issues", `{"title":"c","state":"ready",`+forged+`}`)
	if code != http.StatusCreated {
		t.Fatalf("create with board_link = %d, want 201 (the field is unknown, not refused)", code)
	}
	if created.BoardLink != nil {
		t.Fatalf("a client set the link on create: %+v", created.BoardLink)
	}
	if got, _ := s.Get(created.ID); got.BoardLink != nil {
		t.Fatalf("the stored card carries a client's link: %+v", got.BoardLink)
	}

	// Patch: another field applies, the link is neither set …
	code, patched := do(http.MethodPatch, "/issues/"+created.ID, `{"title":"c2",`+forged+`}`)
	if code != http.StatusOK || patched.Title != "c2" {
		t.Fatalf("patch with board_link = %d title=%q, want 200 and the title applied", code, patched.Title)
	}
	if patched.BoardLink != nil {
		t.Fatalf("a client set the link on patch: %+v", patched.BoardLink)
	}

	// … nor changed, nor cleared once an integration wrote one.
	link := validLink()
	if _, err := s.Update(created.ID, native.Patch{BoardLink: link}); err != nil {
		t.Fatalf("integration write: %v", err)
	}
	code, patched = do(http.MethodPatch, "/issues/"+created.ID, `{"title":"c3","board_link":{"kind":"forged","board_id":9,"task_id":9,"state":"done"}}`)
	if code != http.StatusOK || !patched.BoardLink.Equal(link) {
		t.Fatalf("patch changed the link: code=%d link=%+v want %+v", code, patched.BoardLink, link)
	}
	code, patched = do(http.MethodPatch, "/issues/"+created.ID, `{"board_link":null}`)
	if code != http.StatusOK || !patched.BoardLink.Equal(link) {
		t.Fatalf("patch cleared the link: code=%d link=%+v want %+v", code, patched.BoardLink, link)
	}

	// Reads return it.
	code, got := do(http.MethodGet, "/issues/"+created.ID, "")
	if code != http.StatusOK || !got.BoardLink.Equal(link) {
		t.Fatalf("GET lost the link: code=%d link=%+v want %+v", code, got.BoardLink, link)
	}
	resp, err := http.Get(srv.URL + "/issues")
	if err != nil {
		t.Fatalf("GET /issues: %v", err)
	}
	defer resp.Body.Close()
	var list []native.Issue
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list) != 1 || !list[0].BoardLink.Equal(link) {
		t.Fatalf("the list lost the link: %+v", list)
	}
}

func linkWithLists() *native.BoardLink {
	l := validLink()
	l.LabelBase = []native.BoardLinkLabel{{Label: "bug", ExternalKey: "11"}, {Label: "ui", ExternalKey: "12"}}
	l.CommentPairs = []native.BoardLinkComment{
		{CardCommentID: "c-1", ExternalID: "901", Fingerprint: "f1"},
		{CardCommentID: "c-2", Fingerprint: "f2"},
		{ExternalID: "903", Fingerprint: "f3"},
	}
	return l
}

func TestBoardLinkValidateLabelBaseAndCommentPairs(t *testing.T) {
	type L = native.BoardLinkLabel
	type C = native.BoardLinkComment
	cases := []struct {
		name    string
		mutate  func(l *native.BoardLink)
		wantErr string // substring; "" = valid
	}{
		{"pairs and carries in flight", func(l *native.BoardLink) {}, ""},
		{"empty lists", func(l *native.BoardLink) { l.LabelBase, l.CommentPairs = []L{}, []C{} }, ""},
		{"one label under two keys", func(l *native.BoardLink) { l.LabelBase = []L{{"bug", "11"}, {"bug", "13"}} }, ""},
		{"two labels under one key", func(l *native.BoardLink) { l.LabelBase = []L{{"bug", "11"}, {"defect", "11"}} }, ""},
		{"inner space in a label", func(l *native.BoardLink) { l.LabelBase = []L{{"good first issue", "11"}} }, ""},
		{"card id equal to an external id", func(l *native.BoardLink) {
			l.CommentPairs = []C{{CardCommentID: "7", ExternalID: "7", Fingerprint: "f"}}
		}, ""},
		{"equal fingerprints", func(l *native.BoardLink) {
			l.CommentPairs = []C{{CardCommentID: "a", Fingerprint: "f"}, {CardCommentID: "b", Fingerprint: "f"}}
		}, ""},
		{"empty label", func(l *native.BoardLink) { l.LabelBase[1].Label = "" }, "label_base[1].label"},
		{"label with a leading space", func(l *native.BoardLink) { l.LabelBase[0].Label = " bug" }, "label_base[0].label"},
		{"label with a trailing newline", func(l *native.BoardLink) { l.LabelBase[0].Label = "bug\n" }, "label_base[0].label"},
		{"empty external key", func(l *native.BoardLink) { l.LabelBase[0].ExternalKey = "" }, "external_key"},
		{"repeated label pair", func(l *native.BoardLink) { l.LabelBase = append(l.LabelBase, l.LabelBase[0]) }, "repeats the pair"},
		{"entry with no id", func(l *native.BoardLink) { l.CommentPairs[0] = C{Fingerprint: "f"} }, "comment_pairs[0] needs"},
		{"empty fingerprint", func(l *native.BoardLink) { l.CommentPairs[2].Fingerprint = "" }, "fingerprint"},
		{"repeated card comment id", func(l *native.BoardLink) { l.CommentPairs[1].CardCommentID = "c-1" }, "repeats card_comment_id"},
		{"repeated external id", func(l *native.BoardLink) { l.CommentPairs[2].ExternalID = "901" }, "repeats external_id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := linkWithLists()
			tc.mutate(l)
			err := l.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() = %v, want an error naming %q", err, tc.wantErr)
			}
		})
	}
}

func TestBoardLinkEqualComparesListsAsSets(t *testing.T) {
	a := linkWithLists()

	reordered := linkWithLists()
	slices.Reverse(reordered.LabelBase)
	slices.Reverse(reordered.CommentPairs)
	if !a.Equal(reordered) || !reordered.Equal(a) {
		t.Fatal("the order of the base and of the comment entries must carry nothing")
	}

	absent, empty := validLink(), validLink()
	empty.LabelBase, empty.CommentPairs = []native.BoardLinkLabel{}, []native.BoardLinkComment{}
	if !absent.Equal(empty) || !empty.Equal(absent) {
		t.Fatal("an absent list and an empty one must compare equal")
	}

	changes := map[string]func(l *native.BoardLink){
		"added label pair": func(l *native.BoardLink) {
			l.LabelBase = append(l.LabelBase, native.BoardLinkLabel{Label: "x", ExternalKey: "1"})
		},
		"dropped label pair": func(l *native.BoardLink) { l.LabelBase = l.LabelBase[:1] },
		"other external key": func(l *native.BoardLink) { l.LabelBase[0].ExternalKey = "99" },
		"other label":        func(l *native.BoardLink) { l.LabelBase[0].Label = "defect" },
		"added entry": func(l *native.BoardLink) {
			l.CommentPairs = append(l.CommentPairs, native.BoardLinkComment{ExternalID: "904", Fingerprint: "f4"})
		},
		"dropped entry":       func(l *native.BoardLink) { l.CommentPairs = l.CommentPairs[:2] },
		"second half arrives": func(l *native.BoardLink) { l.CommentPairs[1].ExternalID = "902" },
		"other fingerprint":   func(l *native.BoardLink) { l.CommentPairs[0].Fingerprint = "f9" },
		"base dropped":        func(l *native.BoardLink) { l.LabelBase = nil },
		"entries dropped":     func(l *native.BoardLink) { l.CommentPairs = nil },
	}
	for name, mutate := range changes {
		c := linkWithLists()
		mutate(c)
		if a.Equal(c) || c.Equal(a) {
			t.Errorf("%s: links must not compare equal", name)
		}
	}
}

func TestBoardLinkCloneCopiesBothLists(t *testing.T) {
	orig := linkWithLists()
	c := orig.Clone()
	c.LabelBase[0].Label = "changed"
	c.CommentPairs[0].ExternalID = "changed"
	if orig.LabelBase[0].Label != "bug" || orig.CommentPairs[0].ExternalID != "901" {
		t.Fatalf("mutating the copy changed the original: %+v", orig)
	}
}

func TestBoardLinkListsJSONShape(t *testing.T) {
	raw, err := json.Marshal(linkWithLists())
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	want := map[string]any{
		"label_base": []any{
			map[string]any{"label": "bug", "external_key": "11"},
			map[string]any{"label": "ui", "external_key": "12"},
		},
		"comment_pairs": []any{
			map[string]any{"card_comment_id": "c-1", "external_id": "901", "fingerprint": "f1"},
			map[string]any{"card_comment_id": "c-2", "fingerprint": "f2"},
			map[string]any{"external_id": "903", "fingerprint": "f3"},
		},
	}
	for k, v := range want {
		if !reflect.DeepEqual(m[k], v) {
			t.Errorf("%s = %#v, want %#v", k, m[k], v)
		}
	}

	empty := validLink()
	empty.LabelBase, empty.CommentPairs = []native.BoardLinkLabel{}, []native.BoardLinkComment{}
	raw, _ = json.Marshal(empty)
	for _, k := range []string{"label_base", "comment_pairs"} {
		if strings.Contains(string(raw), k) {
			t.Errorf("an empty list must have no key %q: %s", k, raw)
		}
	}
}

// The lists are part of the read side of the card only: a GET returns them,
// and a patch carrying them changes nothing.
func TestHTTPBoardLinkReturnsListsAndIgnoresThemOnPatch(t *testing.T) {
	srv, s := newServerWithStore(t)
	defer srv.Close()

	link := linkWithLists()
	card, err := s.Create(native.Issue{Title: "linked", State: native.StateReady, BoardLink: link})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	body := `{"title":"t2","board_link":{"kind":"forged","board_id":1,"task_id":2,"state":"ready","label_base":[{"label":"x","external_key":"1"}]}}`
	req, err := http.NewRequest(http.MethodPatch, srv.URL+"/issues/"+card.ID, strings.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	patched, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PATCH: %v", err)
	}
	patched.Body.Close()
	if patched.StatusCode != http.StatusOK {
		t.Fatalf("PATCH = %d, want 200", patched.StatusCode)
	}

	resp, err := http.Get(srv.URL + "/issues/" + card.ID)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	var got native.Issue
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Title != "t2" || !got.BoardLink.Equal(link) {
		t.Fatalf("GET: title=%q link=%+v, want the new title and the stored link %+v", got.Title, got.BoardLink, link)
	}
}
