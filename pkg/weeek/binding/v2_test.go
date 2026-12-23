package binding

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// --- the file of version 1 (ФТ-19.5) ---

func TestFileStore_Version1FileIsRefusedUntouched(t *testing.T) {
	ctx := context.Background()
	v1, err := os.ReadFile(filepath.Join("testdata", "weeek-binding.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, path, clk := fileStore(t)
	writeRaw(t, path, string(v1))
	for op, run := range map[string]func() error{
		"Get":    func() error { _, err := s.Get(ctx, LocalKey); return err },
		"List":   func() error { _, err := s.List(ctx); return err },
		"Due":    func() error { _, err := s.Due(ctx, clk.Now()); return err },
		"Create": func() error { _, err := s.Create(ctx, "other", v2Settings()); return err },
		"Update": func() error { _, err := s.UpdateSettings(ctx, LocalKey, v2Settings()); return err },
		"Delete": func() error { return s.Delete(ctx, LocalKey) },
	} {
		err := run()
		if !errors.Is(err, ErrFileUnreadable) {
			t.Fatalf("%s: error = %v, want %q", op, err, CodeFileUnreadable)
		}
		msg := err.Error()
		if !strings.Contains(msg, "format version 1") || !strings.Contains(msg, "reads version 2") || !strings.Contains(msg, "delete the file") {
			t.Fatalf("%s: the message does not name both versions and the remedy: %q", op, msg)
		}
		if strings.Contains(msg, filepath.Dir(path)) {
			t.Fatalf("%s: the message shows the path: %q", op, msg)
		}
	}
	if after := readRaw(t, path); !bytes.Equal(after, v1) {
		t.Fatalf("the version 1 file was changed:\n%s", after)
	}
}

func TestFileStore_V2RecordSurvivesReopeningWithEveryList(t *testing.T) {
	s, path, clk := fileStore(t)
	ctx := context.Background()
	settings := v2Settings()
	settings.CommentsToWeeek = true
	if _, err := s.Create(ctx, LocalKey, settings); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enable(ctx, LocalKey); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Claim(ctx, LocalKey, time.Time{}, clk.Now(), "o", LeaseTTL); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if err := s.RecordResult(ctx, LocalKey, PassRef{Owner: "o", ProjectID: 101}, fullResult(clk.Now())); err != nil {
		t.Fatal(err)
	}
	want, err := s.Get(ctx, LocalKey)
	if err != nil {
		t.Fatal(err)
	}
	got, err := NewFileStore(path).Get(ctx, LocalKey)
	if err != nil {
		t.Fatal(err)
	}
	sameRecord(t, got, want, "the record after reopening the file")
	if !bytes.Contains(readRaw(t, path), []byte(`"version": 2`)) {
		t.Fatal("the file is not written as version 2")
	}
}

func TestFileStore_RecordThatBreaksAV2InvariantMakesTheFileUnreadable(t *testing.T) {
	record := func(fields string) string {
		return `{"version":2,"bindings":[{"team_id":"a","project_id":1,"assignee_filter":true,"close_on_completed":true,` +
			`"interval_seconds":120,"enabled":true,"failure_streak":0,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z",` +
			fields + `}]}`
	}
	ctx := context.Background()
	s, path, _ := fileStore(t)
	writeRaw(t, path, record(`"comments_from_weeek":true,"comments_from_weeek_since":"2026-01-01T00:00:00Z"`))
	if _, err := s.Get(ctx, "a"); err != nil {
		t.Fatalf("the control record is readable: %v", err)
	}
	for name, fields := range map[string]string{
		"a moment while the flag is off": `"comments_from_weeek":false,"comments_from_weeek_since":"2026-01-01T00:00:00Z"`,
		"a flag on with no moment":       `"comments_to_weeek":true`,
		"the v1 reason on a v2 record":   `"suspended_reason":"board_unavailable","suspended_at":"2026-01-01T00:00:00Z"`,
		"partial without failures":       `"last_pass":{"started_at":"2026-01-01T00:00:00Z","finished_at":"2026-01-01T00:00:00Z","outcome":"partial","counters":{}}`,
		"two rules for one column":       `"import_rules":[{"column_name":"Bugs","state":"inbox"},{"column_name":"bugs","state":"ready"}]`,
		"one label twice":                `"tag_map":[{"tag_id":1,"label":"x"},{"tag_id":2,"label":"x"}]`,
	} {
		writeRaw(t, path, record(fields))
		before := readRaw(t, path)
		if _, err := s.Get(ctx, "a"); !errors.Is(err, ErrFileUnreadable) {
			t.Errorf("%s: error = %v, want %q", name, err, CodeFileUnreadable)
		}
		if !bytes.Equal(before, readRaw(t, path)) {
			t.Errorf("%s: the file was changed", name)
		}
	}
}

// The negative control of check 5: a planted v1 key is found at any depth.
func TestRawKeys_FindAPlantedV1Key(t *testing.T) {
	planted := map[string]any{
		"degraded": map[string]any{"rows": []any{map[string]any{"column_id": float64(0)}}},
		"board_id": float64(0),
	}
	keys := rawKeys(planted)
	for _, want := range []string{"board_id", "column_id"} {
		if !slices.Contains(keys, want) {
			t.Fatalf("the walk missed %q: %v", want, keys)
		}
	}
}

// --- the comparison key of a column name ---

func TestNameKey_IgnoresCaseAndEdgeSpaceOnly(t *testing.T) {
	same := [][2]string{
		{"Баги", " баги "},
		{"Done", "DONE\t"},
		{"Straße", "STRAẞE"},
		{"Ready\u00a0", "ready"},
	}
	for _, p := range same {
		if NameKey(p[0]) != NameKey(p[1]) {
			t.Errorf("%q and %q are one name", p[0], p[1])
		}
	}
	different := [][2]string{
		{"In progress", "In  progress"},
		{"Done", "Done."},
		{"Все", "Всё"},
	}
	for _, p := range different {
		if NameKey(p[0]) == NameKey(p[1]) {
			t.Errorf("%q and %q are two names", p[0], p[1])
		}
	}
	if NameKey(" \n ") != "" {
		t.Error("a name of spaces has no key")
	}
}

// --- the syntax of the comment prefix (comment-sync.md) ---

func TestParsePrefixTemplate_ReadsVariablesAndLiterals(t *testing.T) {
	lit := func(s string) PrefixPart { return PrefixPart{Literal: s} }
	v := func(n PrefixVar) PrefixPart { return PrefixPart{Var: n} }
	for tmpl, want := range map[string][]PrefixPart{
		"":                       nil,
		"[iterion · {{bot}}] ":   {lit("[iterion · "), v(PrefixVarBot), lit("] ")},
		"[{{author}}/{{state}}]": {lit("["), v(PrefixVarAuthor), lit("/"), v(PrefixVarState), lit("]")},
		"a {{{{b}} {{ bot }}":    {lit("a {{b}} "), v(PrefixVarBot)},
		"}} { x }":               {lit("}} { x }")},
		"  {{bot}}":              {lit("  "), v(PrefixVarBot)},
		"{{{{":                   {lit("{{")},
	} {
		got, err := ParsePrefixTemplate(tmpl)
		if err != nil {
			t.Errorf("%q: %v", tmpl, err)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %+v, want %+v", tmpl, got, want)
		}
	}
}

func TestParsePrefixTemplate_NamesTheBrokenConditionAndThePosition(t *testing.T) {
	for _, c := range []struct {
		tmpl string
		has  []string
	}{
		{"{{who}}", []string{`unknown variable "who"`, "allowed: bot, author, state", "position 1"}},
		{"ab {{bot", []string{"not closed", "position 4"}},
		{"я {{}}", []string{"empty", "position 3"}},
		{"{{Bot}}", []string{"lowercase", "position 1"}},
		{"{{bot1}}", []string{"lowercase", "position 1"}},
		{"{{{bot}}", []string{"position 1"}},
		{"a\tb", []string{"control character", "position 2"}},
		{"a\u2028b", []string{"control character", "position 2"}},
		{"  ", []string{"spaces only", "position 1"}},
		{strings.Repeat("я", MaxCommentPrefixLen+1), []string{"501 characters", "position 501"}},
	} {
		_, err := ParsePrefixTemplate(c.tmpl)
		if err == nil {
			t.Errorf("%q was accepted", c.tmpl)
			continue
		}
		for _, want := range c.has {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%q: %q does not say %q", c.tmpl, err, want)
			}
		}
	}
	if _, err := ParsePrefixTemplate(strings.Repeat("я", MaxCommentPrefixLen)); err != nil {
		t.Errorf("500 characters are accepted: %v", err)
	}
}

// --- Mongo ---

func TestBindingMongo_V2TypesAndForeignFieldsInTheDocument(t *testing.T) {
	client, ctx := mongoEnv(t)
	h, db := newMongoHarness(t, client, ctx)
	coll := db.Collection(CollectionName)
	s := v2Settings()
	s.ProjectID = 5 // fits an int32: it must still be int64
	s.TagMap = []TagRow{{TagID: 6, Label: "a"}, {TagID: MaxID, Label: "b"}}
	s.CommentsFromWeeek = true
	h.createV2(t, "a", s)
	h.enable(t, "a")
	if _, err := coll.UpdateOne(ctx, bson.M{"_id": "a"}, bson.M{"$set": bson.M{"added_by_a_later_build": int32(7)}}); err != nil {
		t.Fatal(err)
	}
	pass := h.mustClaim(t, "a", "o", h.clock.Now())
	r := fullResult(h.clock.Now())
	r.LastPass.CommentCursor = 8
	r.Degraded = Replace(Degraded{Skips: []DegradedSkip{{TaskID: 9, BoardTitle: "B", ColumnName: "Ready", Reason: SkipColumnAbsent}}})
	h.record(t, "a", pass, r)

	raw, err := coll.FindOne(ctx, bson.M{"_id": "a"}).Raw()
	if err != nil {
		t.Fatal(err)
	}
	want := func(v bson.RawValue, typ bson.Type, what string) {
		t.Helper()
		if v.Type != typ {
			t.Errorf("%s is stored as BSON %s, want %s", what, v.Type, typ)
		}
	}
	first := func(path ...string) bson.Raw {
		t.Helper()
		values, err := raw.Lookup(path...).Array().Values()
		if err != nil || len(values) == 0 {
			t.Fatalf("%v: %v %v", path, values, err)
		}
		return values[0].Document()
	}
	want(raw.Lookup("project_id"), bson.TypeInt64, "project_id")
	want(first("tag_map").Lookup("tag_id"), bson.TypeInt64, "tag_id")
	want(first("degraded", "skips").Lookup("task_id"), bson.TypeInt64, "skip task_id")
	want(raw.Lookup("last_pass", "comment_cursor"), bson.TypeInt64, "comment_cursor")
	want(first("last_pass", "failures").Lookup("task_id"), bson.TypeInt64, "failure task_id")
	want(first("assignee_members").Lookup("id"), bson.TypeString, "participant id")
	want(first("member_names").Lookup("id"), bson.TypeString, "member name id")
	want(raw.Lookup("comments_from_weeek_since"), bson.TypeDateTime, "comments_from_weeek_since")

	// An erased moment leaves no key; the field of a later build stays.
	s.CommentsFromWeeek = false
	h.update(t, "a", s)
	raw, err = coll.FindOne(ctx, bson.M{"_id": "a"}).Raw()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.LookupErr("comments_from_weeek_since"); err == nil {
		t.Error("an erased moment is still in the document")
	}
	if v, err := raw.LookupErr("added_by_a_later_build"); err != nil || v.Int32() != 7 {
		t.Errorf("the field of a later build did not survive: %v", err)
	}
}
