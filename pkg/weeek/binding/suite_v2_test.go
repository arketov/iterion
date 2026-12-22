package binding

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The contract suite of the v2 record (weeek-sync-v2, data-model.md,
// "Требования к контрактному набору", checks 1–28, numbered as there). runSuite
// runs it after the v1 checks, so every implementation runs both.
func runSuiteV2(t *testing.T, mk newHarness) {
	t.Helper()
	checks := []struct {
		name string
		fn   func(t *testing.T, h *harness)
	}{
		{"v2_01_operations_on_an_absent_binding_say_not_found", v2Check01Absent},
		{"v2_02_created_binding_reads_back_with_lists_defaults_and_big_ids", v2Check02CreateAndRead},
		{"v2_03_second_create_is_refused_and_concurrent_creates_give_one", v2Check03Duplicate},
		{"v2_04_keys_are_isolated_and_records_are_copies", v2Check04IsolationAndCopies},
		{"v2_05_field_list_and_no_v1_key_at_any_depth", v2Check05Fields},
		{"v2_06_logical_settings_are_always_stored", v2Check06Booleans},
		{"v2_07_each_first_layer_violation_is_rejected_and_writes_nothing", v2Check07Violations},
		{"v2_08_duplicates_name_both_rows", v2Check08Duplicates},
		{"v2_09_boundaries_and_stored_forms_are_accepted", v2Check09Boundaries},
		{"v2_10_several_violations_come_as_one_list", v2Check10ManyViolations},
		{"v2_11_edit_replaces_the_settings_whole_and_nothing_else", v2Check11Edit},
		{"v2_12_moment_of_enabling_a_comment_direction", v2Check12Moments},
		{"v2_13_edit_prunes_degradation_and_project_change_starts_history_over", v2Check13History},
		{"v2_14_enable_and_disable_are_idempotent", v2Check14EnableDisable},
		{"v2_15_clearing_suspension_needs_a_matching_reason", v2Check15ClearSuspension},
		{"v2_16_edit_and_enable_during_a_pass_keep_the_lease", v2Check16LeaseSurvives},
		{"v2_17_claim_is_a_compare_and_set_and_the_lease_has_the_asked_length", v2Check17Claim},
		{"v2_18_live_lease_disabled_suspended_and_paused_refuse_a_claim", v2Check18Refusals},
		{"v2_19_release_is_conditional_on_the_owner", v2Check19Release},
		{"v2_20_due_scan", v2Check20Due},
		{"v2_21_suspend_reasons", v2Check21Suspend},
		{"v2_22_record_result", v2Check22Result},
		{"v2_23_name_caches_refresh_without_touching_the_lists", v2Check23Names},
		{"v2_24_edit_and_result_from_different_goroutines_lose_nothing", v2Check24EditVsResult},
		{"v2_25_delete", v2Check25Delete},
		{"v2_26_list_order", v2Check26ListOrder},
		{"v2_27_times_are_utc_with_milliseconds", v2Check27Times},
		{"v2_28_project_change_during_a_pass_rejects_its_suspension_and_result", v2Check28ProjectChanged},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) { c.fn(t, mk(t)) })
	}
}

const (
	memberA = "3f0a9c1e-5b7d-4c2a-8e61-9d4b7a2c0f13"
	memberB = "7b21d4aa-0c3e-45f1-9a02-6e8d1f5c4b70"
)

// v1Keys are the keys no v2 record may carry at any depth of its serialized
// form (check 5, ФТ-19).
var v1Keys = []string{"board_id", "board_name", "entry_state", "mapping", "column_id"}

// boolKeys are the five logical settings: stored always.
var boolKeys = []string{"assignee_filter", "mark_completed_on_done", "close_on_completed", "comments_from_weeek", "comments_to_weeek"}

func v2Settings() Settings {
	return Settings{
		ProjectID: 101, ProjectName: "Development",
		ImportRules: []ImportRule{
			{ColumnName: "All tasks", State: "backlog"},
			{ColumnName: "Bugs", State: "inbox"},
		},
		AssigneeMembers: []Member{{ID: memberA, Name: "Member A"}},
		MemberNames:     []Member{{ID: memberA, Name: "Member A"}, {ID: memberB, Name: "Member B"}},
		StatusMap:       []StatusRow{{State: "ready", ColumnName: "Ready"}, {State: "done", ColumnName: "Done"}},
		TagMap:          []TagRow{{TagID: 31, TagTitle: "bug", Label: "bug"}, {TagID: 32, TagTitle: "ui", Label: "ui"}},
		CommentPrefix:   "[{{bot}}] ",
		IntervalSeconds: 120,
	}
}

// fullResult writes every optional block of a result.
func fullResult(at time.Time) Result {
	return Result{
		LastPass: LastPass{
			StartedAt: at, FinishedAt: at.Add(time.Second), Outcome: OutcomePartial,
			Counters:      Counters{Errors: 1},
			Failures:      []Failure{{Kind: FailureTask, Operation: "move", Class: "weeek_refused", Message: "refused", TaskID: 7}},
			CommentCursor: 1<<31 + 9,
		},
		Unconfirmed: Replace(Unconfirmed{Key: "k", Streak: 1}),
		Degraded: Replace(Degraded{
			Rows: []DegradedRow{
				{List: ListImportRules, State: "inbox", ColumnName: "Bugs", Reason: DegradedColumnMissing, Affected: 2, Since: at},
				{List: ListStatusMap, State: "done", ColumnName: "Done", Reason: DegradedStateMissing, Affected: 1, Since: at},
			},
			Skips: []DegradedSkip{{TaskID: MaxID, BoardTitle: "Sprint", ColumnName: "Ready", Reason: SkipColumnAbsent}},
		}),
	}
}

func (h *harness) createV2(t *testing.T, key string, s Settings) Binding {
	t.Helper()
	b, err := h.store.Create(h.ctx, key, s)
	if err != nil {
		t.Fatalf("Create(%q): %v", key, err)
	}
	return b
}

// startV2 creates and enables a v2 binding and claims a pass on it.
func (h *harness) startV2(t *testing.T, key, owner string, at time.Time) PassRef {
	t.Helper()
	h.createV2(t, key, v2Settings())
	h.enable(t, key)
	return h.mustClaim(t, key, owner, at)
}

func (h *harness) enable(t *testing.T, key string) Binding {
	t.Helper()
	b, err := h.store.Enable(h.ctx, key)
	if err != nil {
		t.Fatalf("Enable(%q): %v", key, err)
	}
	return b
}

func (h *harness) update(t *testing.T, key string, s Settings) Binding {
	t.Helper()
	b, err := h.store.UpdateSettings(h.ctx, key, s)
	if err != nil {
		t.Fatalf("UpdateSettings(%q): %v", key, err)
	}
	return b
}

// rawKeys lists every key of a serialized value at every depth.
func rawKeys(v any) []string {
	var out []string
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			out = append(out, k)
			out = append(out, rawKeys(child)...)
		}
	case []any:
		for _, child := range x {
			out = append(out, rawKeys(child)...)
		}
	}
	return out
}

func requireNoV1Keys(t *testing.T, h *harness, key, when string) {
	t.Helper()
	keys := rawKeys(h.raw(t, key))
	for _, bad := range v1Keys {
		if slices.Contains(keys, bad) {
			t.Fatalf("%s: the serialized record has the v1 key %q", when, bad)
		}
	}
}

// 1.
func v2Check01Absent(t *testing.T, h *harness) {
	ctx, s := h.ctx, h.store
	now := h.clock.Now()
	pass := PassRef{Owner: "o", ProjectID: 101}
	for name, err := range map[string]error{
		"Get":             func() error { _, err := s.Get(ctx, "nope"); return err }(),
		"UpdateSettings":  func() error { _, err := s.UpdateSettings(ctx, "nope", v2Settings()); return err }(),
		"Enable":          func() error { _, err := s.Enable(ctx, "nope"); return err }(),
		"Disable":         func() error { _, err := s.Disable(ctx, "nope"); return err }(),
		"ClearSuspension": func() error { _, _, err := s.ClearSuspension(ctx, "nope", SuspendedProjectUnavailable); return err }(),
		"Claim":           func() error { _, _, err := s.Claim(ctx, "nope", time.Time{}, now, "o", LeaseTTL); return err }(),
		"Suspend":         func() error { _, err := s.Suspend(ctx, "nope", pass, SuspendedToken, now); return err }(),
		"RecordResult":    s.RecordResult(ctx, "nope", pass, fullResult(now)),
		"Release":         s.Release(ctx, "nope", "o"),
		"Delete":          s.Delete(ctx, "nope"),
	} {
		wantErr(t, err, ErrNotFound, name+" on an absent binding")
	}
}

// 2.
func v2Check02CreateAndRead(t *testing.T, h *harness) {
	in := v2Settings()
	in.ProjectID = 1<<31 + 5
	in.TagMap = []TagRow{{TagID: 1<<31 + 6, Label: "big"}, {TagID: MaxID, TagTitle: "max", Label: "max"}}
	in.ImportRules = []ImportRule{{ColumnName: "Zeta", State: "inbox"}, {ColumnName: "Alpha", State: "backlog"}}
	in.MemberNames = []Member{{ID: memberB, Name: "Member B"}, {ID: memberA}}
	created := h.createV2(t, "team-a", in)
	got := h.get(t, "team-a")
	sameRecord(t, got, created, "the record read back")

	if got.ProjectID != 1<<31+5 || got.TagMap[0].TagID != 1<<31+6 || got.TagMap[1].TagID != MaxID {
		t.Fatalf("identifiers lost: project %d tags %+v", got.ProjectID, got.TagMap)
	}
	if !reflect.DeepEqual(got.ImportRules, in.ImportRules) || !reflect.DeepEqual(got.MemberNames, in.MemberNames) ||
		!reflect.DeepEqual(got.StatusMap, in.StatusMap) || !reflect.DeepEqual(got.TagMap, in.TagMap) ||
		!reflect.DeepEqual(got.AssigneeMembers, in.AssigneeMembers) || got.CommentPrefix != in.CommentPrefix {
		t.Fatalf("lists did not come back in the operator's order: %+v", got)
	}
	if got.Enabled || got.Suspended() || got.IntervalSeconds != DefaultIntervalSeconds {
		t.Fatalf("a new binding is disabled with the default interval: %+v", got)
	}
	if !got.AssigneeFilter || !got.CloseOnCompleted || got.MarkCompletedOnDone || got.CommentsFromWeeek || got.CommentsToWeeek {
		t.Fatalf("defaults of the logical settings: %+v", got)
	}
	if !got.CommentsFromWeeekSince.IsZero() || !got.CommentsToWeeekSince.IsZero() {
		t.Fatalf("a direction that is off has no moment: %+v", got)
	}

	// An interval of 0 and no prefix are defaults too.
	bare := h.createV2(t, "bare", Settings{ProjectID: 1})
	if bare.IntervalSeconds != DefaultIntervalSeconds || !bare.AssigneeFilter || !bare.CloseOnCompleted ||
		len(bare.AssigneeMembers) != 0 {
		t.Fatalf("the defaults of a bare create (the store adds no member): %+v", bare)
	}

	// The cache of the names is replaced whole; a repeated identifier after the
	// stored form, or an empty one, is refused and changes nothing.
	before := h.get(t, "team-a")
	for code, names := range map[string][]Member{
		ViolationMemberNameDuplicated: {{ID: strings.ToUpper(memberA)}, {ID: " " + memberA + " "}},
		ViolationMemberNameInvalid:    {{ID: memberA}, {ID: "   "}},
	} {
		s := in
		s.MemberNames = names
		_, err := h.store.UpdateSettings(h.ctx, "team-a", s)
		wantViolation(t, err, code, "member_names[1].id")
		sameRecord(t, h.get(t, "team-a"), before, "the record after a refused name cache")
	}
	s := in
	s.MemberNames = []Member{{ID: memberA, Name: "Member A"}}
	if got := h.update(t, "team-a", s); !reflect.DeepEqual(got.MemberNames, s.MemberNames) {
		t.Fatalf("the cache was not replaced whole: %+v", got.MemberNames)
	}
}

// 3.
func v2Check03Duplicate(t *testing.T, h *harness) {
	first := h.createV2(t, "a", v2Settings())
	other := v2Settings()
	other.ProjectID = 999
	_, err := h.store.Create(h.ctx, "a", other)
	wantErr(t, err, ErrExists, "second create")
	sameRecord(t, h.get(t, "a"), first, "the record after a refused create")

	const n = 16
	var created, exists atomic.Int32
	parallel(n, func(i int) {
		s := v2Settings()
		s.ProjectID = int64(1000 + i)
		switch _, err := h.store.Create(h.ctx, "race", s); {
		case err == nil:
			created.Add(1)
		case errors.Is(err, ErrExists):
			exists.Add(1)
		default:
			t.Errorf("concurrent create: %v", err)
		}
	})
	if created.Load() != 1 || exists.Load() != n-1 {
		t.Fatalf("%d created, %d refused; want 1 and %d", created.Load(), exists.Load(), n-1)
	}
}

// 4.
func v2Check04IsolationAndCopies(t *testing.T, h *harness) {
	now := h.clock.Now()
	pass := h.startV2(t, "a", "o", now)
	h.createV2(t, "b", v2Settings())
	h.record(t, "a", pass, fullResult(now))
	want := h.get(t, "a")

	got := h.get(t, "a")
	got.ImportRules[0].State = "changed"
	got.AssigneeMembers[0].Name = "changed"
	got.MemberNames[0].Name = "changed"
	got.StatusMap[0].State = "changed"
	got.TagMap[0].Label = "changed"
	got.LastPass.Failures[0].Message = "changed"
	got.Degraded.Rows[0].State = "changed"
	got.Degraded.Skips[0].ColumnName = "changed"
	sameRecord(t, h.get(t, "a"), want, "the stored record after the change of a returned one")

	b := h.get(t, "b")
	if b.Enabled || b.LastPass != nil || b.Degraded != nil {
		t.Fatalf("operations on a changed another key: %+v", b)
	}
}

// 5.
func v2Check05Fields(t *testing.T, h *harness) {
	// The fields of the specification; the v1 ones are still in the structure
	// until the consumers have moved over, and no v2 record serializes them.
	spec := []string{
		"team_id", "project_id", "project_name", "import_rules", "assignee_filter", "assignee_members",
		"member_names", "status_map", "tag_map", "mark_completed_on_done", "close_on_completed",
		"comments_from_weeek", "comments_to_weeek", "comment_prefix", "comments_from_weeek_since",
		"comments_to_weeek_since", "interval_seconds", "enabled", "suspended_reason", "suspended_at",
		"last_synced_at", "sync_lease_until", "sync_lease_owner", "retry_not_before", "failure_streak",
		"last_pass", "last_error", "unconfirmed", "degraded", "created_at", "updated_at",
	}
	got := slices.DeleteFunc(FieldNames(), func(f string) bool { return slices.Contains(v1Keys, f) })
	if !reflect.DeepEqual(got, spec) {
		t.Fatalf("record fields:\n got  %v\n want %v", got, spec)
	}

	// Every optional block written: the raw record still has no v1 key and
	// nothing of a token.
	now := h.clock.Now()
	s := v2Settings()
	s.CommentsFromWeeek, s.CommentsToWeeek = true, true
	h.createV2(t, "a", s)
	requireNoV1Keys(t, h, "a", "after the create")
	h.enable(t, "a")
	pass := h.mustClaim(t, "a", "o", now)
	h.record(t, "a", pass, fullResult(now))
	requireNoV1Keys(t, h, "a", "after a result")
	r := fullResult(now)
	r.Names = &Names{ProjectName: "P", BoardName: "a v1 name", Columns: map[int64]string{1: "a v1 column"}, Tags: map[int64]string{31: "t"}}
	h.record(t, "a", pass, r)
	requireNoV1Keys(t, h, "a", "after a result with v1 names")
	if ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedProjectUnavailable, now); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	other := v2Settings()
	other.ProjectID = 555
	h.update(t, "a", other)
	requireNoV1Keys(t, h, "a", "after a change of project")

	keys := rawKeys(h.raw(t, "a"))
	for _, k := range keys {
		for _, bad := range []string{"token", "secret", "workspace", "credential"} {
			if strings.Contains(k, bad) {
				t.Fatalf("key %q names the token, a secret or the workspace", k)
			}
		}
	}
	// The raw layer is really read: a key that is there is seen.
	if !slices.Contains(keys, "project_id") || !slices.Contains(keys, "column_name") {
		t.Fatalf("the raw layer is not the record: %v", keys)
	}
}

// 6.
func v2Check06Booleans(t *testing.T, h *harness) {
	off := false
	s := v2Settings()
	s.AssigneeFilter, s.CloseOnCompleted = &off, &off
	h.createV2(t, "a", s)
	raw := h.raw(t, "a")
	for _, k := range boolKeys {
		if v, ok := raw[k]; !ok || v != false {
			t.Fatalf("%s is not stored as false: %v (present %v)", k, v, ok)
		}
	}
	if b := h.get(t, "a"); b.AssigneeFilter || b.CloseOnCompleted {
		t.Fatalf("an explicit false was lost: %+v", b)
	}
	// Not given means the default, true.
	s.AssigneeFilter, s.CloseOnCompleted = nil, nil
	if b := h.update(t, "a", s); !b.AssigneeFilter || !b.CloseOnCompleted {
		t.Fatalf("an absent setting is its default: %+v", b)
	}
	s.AssigneeFilter = &off
	if b := h.update(t, "a", s); b.AssigneeFilter || !b.CloseOnCompleted {
		t.Fatalf("after turning the filter off: %+v", b)
	}
	// A save that does not change close_on_completed leaves it true.
	on := true
	s.AssigneeFilter = &on
	if b := h.update(t, "a", s); !b.AssigneeFilter || !b.CloseOnCompleted {
		t.Fatalf("after turning the filter on: %+v", b)
	}
	// A record saved back from itself keeps its false values.
	s.AssigneeFilter, s.CloseOnCompleted = &off, &off
	h.update(t, "a", s)
	if b := h.update(t, "a", SettingsOf(h.get(t, "a"))); b.AssigneeFilter || b.CloseOnCompleted {
		t.Fatalf("a round trip turned a false setting on: %+v", b)
	}
}

// 7.
func v2Check07Violations(t *testing.T, h *harness) {
	cases := []struct {
		name  string
		key   string
		edit  func(s *Settings)
		code  string
		field string
	}{
		{"empty key", "", func(*Settings) {}, ViolationTeamRequired, "team_id"},
		{"project id 0", "k", func(s *Settings) { s.ProjectID = 0 }, ViolationProjectIDInvalid, "project_id"},
		{"project id negative", "k", func(s *Settings) { s.ProjectID = -1 }, ViolationProjectIDInvalid, "project_id"},
		{"project id too big", "k", func(s *Settings) { s.ProjectID = MaxID + 1 }, ViolationProjectIDInvalid, "project_id"},
		{"tag id 0", "k", func(s *Settings) { s.TagMap[0].TagID = 0 }, ViolationTagMapTagInvalid, "tag_map[0].tag_id"},
		{"tag id negative", "k", func(s *Settings) { s.TagMap[0].TagID = -4 }, ViolationTagMapTagInvalid, "tag_map[0].tag_id"},
		{"tag id too big", "k", func(s *Settings) { s.TagMap[1].TagID = MaxID + 1 }, ViolationTagMapTagInvalid, "tag_map[1].tag_id"},
		{"interval 59", "k", func(s *Settings) { s.IntervalSeconds = 59 }, ViolationIntervalTooShort, "interval_seconds"},
		{"interval 315360001", "k", func(s *Settings) { s.IntervalSeconds = 315360001 }, ViolationIntervalTooLong, "interval_seconds"},
		{"empty rule column", "k", func(s *Settings) { s.ImportRules[0].ColumnName = " \t " }, ViolationImportRuleColumnEmpty, "import_rules[0].column_name"},
		{"empty rule state", "k", func(s *Settings) { s.ImportRules[1].State = "" }, ViolationImportRuleStateEmpty, "import_rules[1].state"},
		{"empty map state", "k", func(s *Settings) { s.StatusMap[0].State = "" }, ViolationStatusMapStateEmpty, "status_map[0].state"},
		{"empty map column", "k", func(s *Settings) { s.StatusMap[1].ColumnName = "" }, ViolationStatusMapColumnEmpty, "status_map[1].column_name"},
		{"empty label", "k", func(s *Settings) { s.TagMap[0].Label = "  " }, ViolationTagMapLabelEmpty, "tag_map[0].label"},
		{"empty participant", "k", func(s *Settings) { s.AssigneeMembers[0].ID = "  " }, ViolationAssigneeMemberInvalid, "assignee_members[0].id"},
		{"unknown variable", "k", func(s *Settings) { s.CommentPrefix = "{{who}}" }, ViolationCommentPrefixInvalid, "comment_prefix"},
		{"unclosed substitution", "k", func(s *Settings) { s.CommentPrefix = "{{bot" }, ViolationCommentPrefixInvalid, "comment_prefix"},
		{"line break in the prefix", "k", func(s *Settings) { s.CommentPrefix = "a\nb" }, ViolationCommentPrefixInvalid, "comment_prefix"},
		{"prefix of spaces", "k", func(s *Settings) { s.CommentPrefix = "   " }, ViolationCommentPrefixInvalid, "comment_prefix"},
		{"prefix too long", "k", func(s *Settings) { s.CommentPrefix = strings.Repeat("я", MaxCommentPrefixLen+1) }, ViolationCommentPrefixInvalid, "comment_prefix"},
	}
	for _, c := range cases {
		s := v2Settings()
		c.edit(&s)
		_, err := h.store.Create(h.ctx, c.key, s)
		ve := wantViolation(t, err, c.code, c.field)
		if len(ve.Violations) != 1 {
			t.Fatalf("%s: %d violations, want 1: %+v", c.name, len(ve.Violations), ve.Violations)
		}
		if c.key != "" {
			_, err := h.store.Get(h.ctx, c.key)
			wantErr(t, err, ErrNotFound, c.name+": nothing is written")
		}
	}
	// A refused edit leaves the record as it was.
	before := h.createV2(t, "edit", v2Settings())
	bad := v2Settings()
	bad.CommentPrefix, bad.CommentsToWeeek = "{{}}", true
	h.clock.Advance(time.Minute)
	_, err := h.store.UpdateSettings(h.ctx, "edit", bad)
	wantViolation(t, err, ViolationCommentPrefixInvalid, "comment_prefix")
	sameRecord(t, h.get(t, "edit"), before, "the record after a refused edit")
}

// 8.
func v2Check08Duplicates(t *testing.T, h *harness) {
	cases := []struct {
		name  string
		edit  func(s *Settings)
		code  string
		field string
		names []string
	}{
		{"two rules for one column key", func(s *Settings) {
			s.ImportRules = []ImportRule{{ColumnName: "Баги", State: "backlog"}, {ColumnName: " баги ", State: "inbox"}}
		}, ViolationImportRuleColumnDuplicated, "import_rules[1].column_name", []string{"Баги", " баги ", "backlog", "inbox"}},
		{"one state in two map rows", func(s *Settings) {
			s.StatusMap = []StatusRow{{State: "done", ColumnName: "Ready"}, {State: "done", ColumnName: "Closed"}}
		}, ViolationStatusMapStateDuplicated, "status_map[1].state", []string{"Ready", "Closed"}},
		{"one column key in two map rows", func(s *Settings) {
			s.StatusMap = []StatusRow{{State: "ready", ColumnName: "Done"}, {State: "done", ColumnName: "DONE "}}
		}, ViolationStatusMapColumnDuplicated, "status_map[1].column_name", []string{"ready", "done"}},
		{"one tag in two rows", func(s *Settings) {
			s.TagMap = []TagRow{{TagID: 31, Label: "bug"}, {TagID: 31, Label: "defect"}}
		}, ViolationTagMapTagDuplicated, "tag_map[1].tag_id", []string{"bug", "defect"}},
		{"one label in two rows", func(s *Settings) {
			s.TagMap = []TagRow{{TagID: 31, Label: "bug"}, {TagID: 32, Label: " bug "}}
		}, ViolationTagMapLabelDuplicated, "tag_map[1].label", []string{"31", "32"}},
		{"one participant in two cases", func(s *Settings) {
			s.AssigneeMembers = []Member{{ID: memberA}, {ID: strings.ToUpper(memberA)}}
		}, ViolationAssigneeMemberDuplicated, "assignee_members[1].id", []string{memberA}},
	}
	for _, c := range cases {
		s := v2Settings()
		c.edit(&s)
		_, err := h.store.Create(h.ctx, "k", s)
		ve := wantViolation(t, err, c.code, c.field)
		for _, want := range c.names {
			if !strings.Contains(ve.Violations[0].Message, want) {
				t.Errorf("%s: explanation %q does not name %q", c.name, ve.Violations[0].Message, want)
			}
		}
	}
}

// 9.
func v2Check09Boundaries(t *testing.T, h *harness) {
	for _, interval := range []int{60, 315360000} {
		s := v2Settings()
		s.IntervalSeconds = interval
		if got := h.createV2(t, "i", s).IntervalSeconds; got != interval {
			t.Fatalf("interval %d stored as %d", interval, got)
		}
		if err := h.store.Delete(h.ctx, "i"); err != nil {
			t.Fatal(err)
		}
	}
	h.createV2(t, "empty", Settings{ProjectID: MaxID})

	long := strings.Repeat("я", MaxNameLen+50)
	b := h.createV2(t, "forms", Settings{
		ProjectID: 1, ProjectName: long,
		ImportRules: []ImportRule{{ColumnName: " Баги ", State: "inbox"}, {ColumnName: "Ideas", State: "inbox"}},
		StatusMap:   []StatusRow{{State: "done", ColumnName: "  Done"}},
		TagMap: []TagRow{
			{TagID: 1, TagTitle: long, Label: "Bug"},
			{TagID: 2, TagTitle: long, Label: "bug"},
			{TagID: 3, Label: "  spaced  "},
		},
		AssigneeMembers: []Member{{ID: "  " + strings.ToUpper(memberA) + " ", Name: long}},
		CommentPrefix:   "a {{{{b}} {{ bot }}",
	})
	got := h.get(t, "forms")
	sameRecord(t, got, b, "the record read back")
	if got.ImportRules[0].ColumnName != " Баги " || got.StatusMap[0].ColumnName != "  Done" {
		t.Fatalf("column names are kept as typed: %+v %+v", got.ImportRules, got.StatusMap)
	}
	if got.TagMap[2].Label != "spaced" {
		t.Fatalf("a label is stored trimmed: %q", got.TagMap[2].Label)
	}
	if got.AssigneeMembers[0].ID != memberA {
		t.Fatalf("an identifier is stored lowercase and trimmed: %q", got.AssigneeMembers[0].ID)
	}
	if len([]rune(got.ProjectName)) != MaxNameLen || len([]rune(got.TagMap[0].TagTitle)) != MaxNameLen ||
		len([]rune(got.AssigneeMembers[0].Name)) != MaxNameLen {
		t.Fatal("a cache of a name is cut, never refused")
	}
	if got.CommentPrefix != "a {{{{b}} {{ bot }}" {
		t.Fatalf("the prefix is kept as typed: %q", got.CommentPrefix)
	}
}

// 10.
func v2Check10ManyViolations(t *testing.T, h *harness) {
	_, err := h.store.Create(h.ctx, "", Settings{
		ProjectID: 0, IntervalSeconds: 59,
		ImportRules:     []ImportRule{{ColumnName: "", State: ""}},
		StatusMap:       []StatusRow{{State: "", ColumnName: ""}},
		TagMap:          []TagRow{{TagID: 0, Label: ""}},
		AssigneeMembers: []Member{{ID: ""}},
		CommentPrefix:   "{{",
	})
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error = %v, want a *ValidationError", err)
	}
	want := []string{
		ViolationTeamRequired, ViolationProjectIDInvalid, ViolationIntervalTooShort,
		ViolationImportRuleStateEmpty, ViolationImportRuleColumnEmpty, ViolationAssigneeMemberInvalid,
		ViolationStatusMapStateEmpty, ViolationStatusMapColumnEmpty, ViolationTagMapTagInvalid,
		ViolationTagMapLabelEmpty, ViolationCommentPrefixInvalid,
	}
	var got []string
	for _, v := range ve.Violations {
		got = append(got, v.Code)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("violations:\n got  %v\n want %v", got, want)
	}
}

// 11.
func v2Check11Edit(t *testing.T, h *harness) {
	now := h.clock.Now()
	pass := h.startV2(t, "a", "o", now)
	h.record(t, "a", pass, errResult(now))
	before := h.get(t, "a")

	h.clock.Advance(time.Hour)
	off := false
	next := Settings{
		ProjectID: 101, ProjectName: "Renamed",
		ImportRules:    []ImportRule{{ColumnName: "Only", State: "ready"}},
		AssigneeFilter: &off,
		TagMap:         []TagRow{{TagID: 40, Label: "new"}},
		// The status map, the participants and the name cache are sent empty.
		MarkCompletedOnDone: true,
		CloseOnCompleted:    &off,
		CommentPrefix:       "{{author}}:",
		IntervalSeconds:     600,
	}
	got := h.update(t, "a", next)
	want := before
	want.ProjectName = "Renamed"
	want.ImportRules, want.TagMap = next.ImportRules, next.TagMap
	want.StatusMap, want.AssigneeMembers, want.MemberNames = nil, nil, nil
	want.AssigneeFilter, want.CloseOnCompleted, want.MarkCompletedOnDone = false, false, true
	want.CommentPrefix, want.IntervalSeconds = "{{author}}:", 600
	want.UpdatedAt = got.UpdatedAt
	sameRecord(t, got, want, "the record after the edit")
	sameRecord(t, h.get(t, "a"), got, "the record read after the edit")
	if !got.UpdatedAt.After(before.UpdatedAt) || !got.CreatedAt.Equal(before.CreatedAt) {
		t.Fatalf("updated_at grows, created_at stays: %+v", got)
	}
}

// 12.
func v2Check12Moments(t *testing.T, h *harness) {
	noKey := func(key, when string) {
		t.Helper()
		if _, ok := h.raw(t, "a")[key]; ok {
			t.Fatalf("%s: the key %s is still in the serialized record", when, key)
		}
	}
	s := v2Settings()
	s.CommentsFromWeeek = true
	born := Norm(h.clock.Now())
	b := h.createV2(t, "a", s)
	if !b.CommentsFromWeeekSince.Equal(born) || !b.CommentsToWeeekSince.IsZero() {
		t.Fatalf("a flag on at the create gets the moment of the create: %+v", b)
	}
	noKey("comments_to_weeek_since", "after the create")

	h.clock.Advance(time.Hour)
	if b = h.update(t, "a", s); !b.CommentsFromWeeekSince.Equal(born) {
		t.Fatalf("true → true moved the moment: %v", b.CommentsFromWeeekSince)
	}
	s.CommentsToWeeek = true
	second := Norm(h.clock.Now())
	if b = h.update(t, "a", s); !b.CommentsToWeeekSince.Equal(second) || !b.CommentsFromWeeekSince.Equal(born) {
		t.Fatalf("the two directions are independent: %+v", b)
	}

	// A disable, a suspension and a change of project do not touch them.
	h.enable(t, "a")
	pass := h.mustClaim(t, "a", "o", h.clock.Now())
	if ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedToken, h.clock.Now()); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	if _, err := h.store.Disable(h.ctx, "a"); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(time.Hour)
	s.ProjectID = 999
	b = h.update(t, "a", s)
	if !b.CommentsFromWeeekSince.Equal(born) || !b.CommentsToWeeekSince.Equal(second) {
		t.Fatalf("a disable, a suspension or a project change moved a moment: %+v", b)
	}

	s.CommentsFromWeeek = false
	b = h.update(t, "a", s)
	if !b.CommentsFromWeeekSince.IsZero() || !b.CommentsToWeeekSince.Equal(second) {
		t.Fatalf("true → false erases its own moment only: %+v", b)
	}
	noKey("comments_from_weeek_since", "after the flag went off")
	h.clock.Advance(time.Hour)
	if b = h.update(t, "a", s); !b.CommentsFromWeeekSince.IsZero() {
		t.Fatalf("false → false gave a moment: %v", b.CommentsFromWeeekSince)
	}
	s.CommentsFromWeeek = true
	again := Norm(h.clock.Now())
	if b = h.update(t, "a", s); !b.CommentsFromWeeekSince.Equal(again) || again.Equal(born) {
		t.Fatalf("turned on again it gets a new moment: %v, want %v", b.CommentsFromWeeekSince, again)
	}

	// Two operators turn one flag on at once: one moment, and it stays.
	h.createV2(t, "race", v2Settings())
	on := v2Settings()
	on.CommentsToWeeek = true
	var mu sync.Mutex
	seen := map[time.Time]bool{}
	var tick atomic.Int64
	parallel(8, func(int) {
		h.clock.Advance(time.Duration(tick.Add(1)) * time.Millisecond)
		b, err := h.store.UpdateSettings(h.ctx, "race", on)
		if err != nil {
			t.Errorf("concurrent enable of a direction: %v", err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		seen[b.CommentsToWeeekSince] = true
	})
	if len(seen) != 1 || seen[time.Time{}] {
		t.Fatalf("concurrent saves gave the moments %v, want one", seen)
	}
}

// 13.
func v2Check13History(t *testing.T, h *harness) {
	now := h.clock.Now()
	setup := func(key string) PassRef {
		s := v2Settings()
		s.CommentsFromWeeek = true
		h.createV2(t, key, s)
		h.enable(t, key)
		pass := h.mustClaim(t, key, "o", now)
		r := errResult(now)
		r.RetryNotBefore = now.Add(time.Minute)
		r.Unconfirmed = Replace(Unconfirmed{Key: "k", Streak: 2})
		r.Degraded = Replace(Degraded{
			Rows: []DegradedRow{
				{List: ListImportRules, State: "inbox", ColumnName: "Bugs", Reason: DegradedColumnMissing, Since: now},
				{List: ListImportRules, State: "backlog", ColumnName: "All tasks", Reason: DegradedColumnMissing, Since: now},
				{List: ListStatusMap, State: "done", ColumnName: "Done", Reason: DegradedStateMissing, Since: now},
			},
			Skips: []DegradedSkip{
				{TaskID: 1, BoardTitle: "B", ColumnName: "Ready", Reason: SkipColumnAbsent},
				{TaskID: 2, BoardTitle: "B", ColumnName: "Done", Reason: SkipColumnAmbiguous},
			},
		})
		h.record(t, key, pass, r)
		return pass
	}

	setup("same")
	before := h.get(t, "same")
	s := v2Settings()
	s.CommentsFromWeeek = true
	// "Bugs" keeps its state and key, "All tasks" goes to another state, the
	// done row leaves the map while "Ready" stays in it under another state.
	s.ImportRules = []ImportRule{{ColumnName: " BUGS ", State: "inbox"}, {ColumnName: "All tasks", State: "ready"}}
	s.StatusMap = []StatusRow{{State: "review", ColumnName: "ready"}}
	got := h.update(t, "same", s)
	if got.Degraded == nil || len(got.Degraded.Rows) != 1 || got.Degraded.Rows[0].ColumnName != "Bugs" ||
		len(got.Degraded.Skips) != 1 || got.Degraded.Skips[0].TaskID != 1 {
		t.Fatalf("degradation after an edit: %+v", got.Degraded)
	}
	if !reflect.DeepEqual(got.LastPass, before.LastPass) || got.FailureStreak != 1 || got.LastError == nil ||
		got.Unconfirmed == nil || got.RetryNotBefore.IsZero() || got.LastSyncedAt.IsZero() {
		t.Fatalf("an edit without a project change touched the history: %+v", got)
	}
	s.ImportRules, s.StatusMap = nil, nil
	if got = h.update(t, "same", s); got.Degraded != nil {
		t.Fatalf("nothing is left to be degraded: %+v", got.Degraded)
	}

	pass := setup("moved")
	before = h.get(t, "moved")
	s = v2Settings()
	s.CommentsFromWeeek = true
	s.ProjectID = 999
	got = h.update(t, "moved", s)
	if got.LastPass != nil || got.LastError != nil || got.FailureStreak != 0 || !got.RetryNotBefore.IsZero() ||
		got.Unconfirmed != nil || got.Degraded != nil || !got.LastSyncedAt.IsZero() {
		t.Fatalf("a project change kept the history of the previous one: %+v", got)
	}
	if !got.Enabled || got.SyncLeaseOwner != pass.Owner || got.SyncLeaseUntil.IsZero() ||
		!got.CommentsFromWeeekSince.Equal(before.CommentsFromWeeekSince) || len(got.MemberNames) != 2 {
		t.Fatalf("a project change lost enabled, the lease, a moment or the name cache: %+v", got)
	}
	sameRecord(t, h.get(t, "moved"), got, "the record read back")

	// The suspension stays through a change of project.
	pass = setup("susp")
	if ok, err := h.store.Suspend(h.ctx, "susp", pass, SuspendedProjectUnavailable, now); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	s.ProjectID = 4242
	if got = h.update(t, "susp", s); got.SuspendedReason != SuspendedProjectUnavailable || !got.Enabled {
		t.Fatalf("the suspension after a change of project: %+v", got)
	}
}

// 14.
func v2Check14EnableDisable(t *testing.T, h *harness) {
	now := h.clock.Now()
	s := v2Settings()
	s.CommentsToWeeek = true
	h.createV2(t, "a", s)
	on := h.enable(t, "a")
	sameRecord(t, h.enable(t, "a"), on, "enabling an enabled binding")

	pass := h.mustClaim(t, "a", "o", now)
	r := errResult(now)
	r.RetryNotBefore = now.Add(time.Hour)
	r.Unconfirmed = Replace(Unconfirmed{Key: "k", Streak: 2})
	r.Degraded = fullResult(now).Degraded
	h.record(t, "a", pass, r)
	if ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedWriteUnconfirmed, now); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	h.release(t, "a", "o")

	// Enabling a suspended binding lifts the suspension and makes it due.
	res := h.enable(t, "a")
	if res.Suspended() || res.FailureStreak != 0 || !res.RetryNotBefore.IsZero() || res.Unconfirmed != nil || !res.LastSyncedAt.IsZero() {
		t.Fatalf("enable of a suspended binding: %+v", res)
	}

	pass = h.mustClaim(t, "a", "o2", now)
	if ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedToken, now); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	h.release(t, "a", "o2")
	off, err := h.store.Disable(h.ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if off.Enabled || off.Suspended() {
		t.Fatalf("disable kept the suspension: %+v", off)
	}
	if off.LastPass == nil || off.LastError == nil || off.Degraded == nil || off.CommentsToWeeekSince.IsZero() {
		t.Fatalf("disable erased the history or a moment: %+v", off)
	}
	twice, err := h.store.Disable(h.ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	sameRecord(t, twice, off, "disabling a disabled binding")
	if res = h.enable(t, "a"); !res.Enabled || !res.LastSyncedAt.IsZero() {
		t.Fatalf("enable after disable is due at once: %+v", res)
	}
}

// 15.
func v2Check15ClearSuspension(t *testing.T, h *harness) {
	now := h.clock.Now()
	pass := h.startV2(t, "a", "o", now)
	if ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedProjectUnavailable, now); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	before := h.get(t, "a")
	got, applied, err := h.store.ClearSuspension(h.ctx, "a", SuspendedToken)
	if err != nil || applied {
		t.Fatalf("a non-matching reason: applied %v, %v", applied, err)
	}
	sameRecord(t, got, before, "after a non-matching clear")
	got, applied, err = h.store.ClearSuspension(h.ctx, "a", SuspendedProjectUnavailable)
	if err != nil || !applied || got.Suspended() || !got.Enabled {
		t.Fatalf("a matching reason: %+v applied %v, %v", got, applied, err)
	}
	h.createV2(t, "off", v2Settings())
	off, applied, err := h.store.ClearSuspension(h.ctx, "off", SuspendedProjectUnavailable)
	if err != nil || applied || off.Enabled {
		t.Fatalf("clear on a disabled binding: %+v applied %v, %v", off, applied, err)
	}
}

// 16.
func v2Check16LeaseSurvives(t *testing.T, h *harness) {
	now := h.clock.Now()
	pass := h.startV2(t, "a", "o", now)
	lease := h.get(t, "a").SyncLeaseUntil
	s := v2Settings()
	s.IntervalSeconds = 300
	h.update(t, "a", s)
	if _, err := h.store.Disable(h.ctx, "a"); err != nil {
		t.Fatal(err)
	}
	h.enable(t, "a")
	if b := h.get(t, "a"); b.SyncLeaseOwner != "o" || !b.SyncLeaseUntil.Equal(lease) {
		t.Fatalf("an operator action dropped the lease: %+v", b)
	}
	h.record(t, "a", pass, okResult(now))
	h.release(t, "a", "o")
}

// 17.
func v2Check17Claim(t *testing.T, h *harness) {
	h.createV2(t, "a", v2Settings())
	h.enable(t, "a")
	at := h.clock.Now().Add(time.Second)

	const n = 12
	var won atomic.Int32
	parallel(n, func(i int) {
		_, ok, err := h.store.Claim(h.ctx, "a", time.Time{}, at, "owner-"+string(rune('a'+i)), LeaseTTL)
		if err != nil {
			t.Errorf("claim: %v", err)
		}
		if ok {
			won.Add(1)
		}
	})
	if won.Load() != 1 {
		t.Fatalf("%d claims with one watermark won, want 1", won.Load())
	}
	b := h.get(t, "a")
	if !b.LastSyncedAt.Equal(Norm(at)) || !b.SyncLeaseUntil.Equal(Norm(at).Add(5*time.Minute)) {
		t.Fatalf("watermark %v and lease %v after a claim at %v", b.LastSyncedAt, b.SyncLeaseUntil, at)
	}

	// The length is the caller's; 0 is the default.
	for _, c := range []struct {
		lease, want time.Duration
	}{{2 * time.Hour, 2 * time.Hour}, {120 * time.Second, 120 * time.Second}, {0, LeaseTTL}} {
		h.release(t, "a", h.get(t, "a").SyncLeaseOwner)
		seen := h.get(t, "a").LastSyncedAt
		next := at.Add(24 * time.Hour)
		at = next
		got, ok, err := h.store.Claim(h.ctx, "a", seen, next, "o", c.lease)
		if err != nil || !ok || got.ProjectID != 101 {
			t.Fatalf("claim: %+v %v %v", got, ok, err)
		}
		if want := Norm(next).Add(c.want); !got.SyncLeaseUntil.Equal(want) || !h.get(t, "a").SyncLeaseUntil.Equal(want) {
			t.Fatalf("lease of %v ends at %v, want %v", c.lease, got.SyncLeaseUntil, want)
		}
	}
	// A sub-millisecond watermark is claimable with the caller's own value.
	h.release(t, "a", "o")
	if _, ok, err := h.store.Claim(h.ctx, "a", at, at.Add(time.Hour), "o", LeaseTTL); err != nil || !ok {
		t.Fatalf("claim on the caller's copy of the watermark: %v %v", ok, err)
	}
	h.release(t, "a", "o")
	if _, ok, err := h.store.Claim(h.ctx, "a", h.get(t, "a").LastSyncedAt, at.Add(2*time.Hour), "o", LeaseTTL); err != nil || !ok {
		t.Fatalf("claim on the watermark read back: %v %v", ok, err)
	}
}

// 18.
func v2Check18Refusals(t *testing.T, h *harness) {
	at := h.clock.Now()
	refused := func(key string, when time.Time, what string) {
		t.Helper()
		before := h.get(t, key)
		_, ok, err := h.store.Claim(h.ctx, key, before.LastSyncedAt, when, "o2", LeaseTTL)
		if err != nil || ok {
			t.Fatalf("claim %s: ok=%v err=%v", what, ok, err)
		}
		sameRecord(t, h.get(t, key), before, "the record after a refused claim "+what)
	}

	h.startV2(t, "a", "o", at)
	refused("a", at.Add(time.Minute), "under a live lease")
	s := v2Settings()
	s.IntervalSeconds = 61
	h.update(t, "a", s)
	refused("a", at.Add(time.Minute), "under a live lease after an edit")
	if _, ok, err := h.store.Claim(h.ctx, "a", h.get(t, "a").LastSyncedAt, at.Add(LeaseTTL+time.Second), "o2", LeaseTTL); err != nil || !ok {
		t.Fatalf("claim after the expiry: %v %v", ok, err)
	}

	h.createV2(t, "off", v2Settings())
	refused("off", at, "of a disabled binding")

	pass := h.startV2(t, "susp", "o", at)
	if ok, err := h.store.Suspend(h.ctx, "susp", pass, SuspendedToken, at); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	h.release(t, "susp", "o")
	refused("susp", at.Add(time.Hour), "of a suspended binding")

	pass = h.startV2(t, "pause", "o", at)
	r := errResult(at)
	r.RetryNotBefore = at.Add(30 * time.Second)
	h.record(t, "pause", pass, r)
	h.release(t, "pause", "o")
	refused("pause", at.Add(29*time.Second), "before the end of the pause")
}

// 19.
func v2Check19Release(t *testing.T, h *harness) {
	at := h.clock.Now()
	h.startV2(t, "a", "owner", at)
	wantErr(t, h.store.Release(h.ctx, "a", "other"), ErrLeaseLost, "foreign release")
	h.release(t, "a", "owner")
	wantErr(t, h.store.Release(h.ctx, "a", "owner"), ErrLeaseLost, "repeated release")
}

// 20.
func v2Check20Due(t *testing.T, h *harness) {
	t0 := h.clock.Now()
	for _, key := range []string{"a", "b", "susp"} {
		h.createV2(t, key, v2Settings())
		h.enable(t, key)
	}
	h.createV2(t, "off", v2Settings())
	h.mustClaim(t, "b", "o", t0)
	h.release(t, "b", "o")
	pass := h.mustClaim(t, "susp", "o", t0)
	if ok, err := h.store.Suspend(h.ctx, "susp", pass, SuspendedToken, t0); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	keys := func(now time.Time) []string {
		due, err := h.store.Due(h.ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, b := range due {
			out = append(out, b.TeamID)
		}
		return out
	}
	if got, want := keys(t0.Add(time.Second)), []string{"a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("due = %v, want %v (a binding that never passed; not a fresh, suspended or disabled one)", got, want)
	}
	if got, want := keys(t0.Add(120*time.Second)), []string{"a", "b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("due after the interval = %v, want %v", got, want)
	}
}

// 21.
func v2Check21Suspend(t *testing.T, h *harness) {
	at := h.clock.Now()
	for _, reason := range []SuspendedReason{SuspendedToken, SuspendedProjectUnavailable, SuspendedWriteUnconfirmed} {
		key := string(reason)
		pass := h.startV2(t, key, "o", at)
		if ok, err := h.store.Suspend(h.ctx, key, pass, reason, at); err != nil || !ok {
			t.Fatalf("suspend %s: %v %v", reason, ok, err)
		}
		if ok, err := h.store.Suspend(h.ctx, key, pass, SuspendedToken, at.Add(time.Minute)); err != nil || ok {
			t.Fatalf("a second suspension: %v %v", ok, err)
		}
		if b := h.get(t, key); b.SuspendedReason != reason || !b.SuspendedAt.Equal(Norm(at)) {
			t.Fatalf("the first reason stays: %+v", b)
		}
	}
	pass := h.startV2(t, "a", "o", at)
	for _, reason := range []SuspendedReason{SuspendedBoardUnavailable, "made_up", ""} {
		ok, err := h.store.Suspend(h.ctx, "a", pass, reason, at)
		wantViolation(t, err, ViolationReasonInvalid, "suspended_reason")
		if ok || h.get(t, "a").Suspended() {
			t.Fatalf("a refused reason %q was written", reason)
		}
	}
	_, err := h.store.Suspend(h.ctx, "a", PassRef{Owner: "stranger", ProjectID: 101}, SuspendedToken, at)
	wantErr(t, err, ErrLeaseLost, "suspension by a non-owner")
	if _, err := h.store.Disable(h.ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedToken, at); err != nil || ok {
		t.Fatalf("suspension of a disabled binding: %v %v", ok, err)
	}
}

// 22.
func v2Check22Result(t *testing.T, h *harness) {
	t0 := h.clock.Now()
	pass := h.startV2(t, "a", "o", t0)
	settings := h.get(t, "a")

	h.record(t, "a", pass, errResult(t0))
	h.record(t, "a", pass, errResult(t0))
	if b := h.get(t, "a"); b.FailureStreak != 2 || b.LastError == nil {
		t.Fatalf("the streak after two errors: %+v", b)
	}

	long := strings.Repeat("я", MaxErrorMessageLen+10)
	partial := fullResult(t0)
	partial.LastPass.Failures = []Failure{
		{Kind: FailureBoard, Operation: long, Class: long, Message: long, BoardTitle: long},
		{Kind: FailureTask, Operation: "move", Class: "c", Message: "m", TaskID: MaxID},
		{Kind: FailureComments, Operation: "comments", Class: "c", Message: "m", TaskID: 2},
		{Kind: FailureCapability, Operation: "add_tag", Class: "c", Message: "m"},
		{Kind: FailureResource, Operation: "tags", Class: "c", Message: "m"},
	}
	partial.RetryNotBefore = t0.Add(time.Hour)
	// A partial outcome carries no error of its own.
	partial.Error = &LastError{Class: "ignored", Message: "ignored", At: t0}
	h.record(t, "a", pass, partial)
	b := h.get(t, "a")
	if b.FailureStreak != 0 || b.LastError == nil || b.LastError.Class != "weeek_unavailable" || !b.RetryNotBefore.IsZero() {
		t.Fatalf("partial zeroes the streak, keeps the error, sets no pause: %+v", b)
	}
	lp := b.LastPass
	if lp.Outcome != OutcomePartial || len(lp.Failures) != 5 || lp.CommentCursor != 1<<31+9 {
		t.Fatalf("last_pass: %+v", lp)
	}
	f := lp.Failures[0]
	if len([]rune(f.Operation)) != MaxOperationLen || len([]rune(f.Class)) != MaxErrorClassLen ||
		len([]rune(f.Message)) != MaxErrorMessageLen || len([]rune(f.BoardTitle)) != MaxNameLen {
		t.Fatalf("the texts of a failure are cut to their limits: %+v", f)
	}
	if len([]rune(partial.LastPass.Failures[0].Message)) != MaxErrorMessageLen+10 {
		t.Fatal("the store cut the caller's own list")
	}
	if b.Degraded == nil || len(b.Degraded.Rows) != 2 || len(b.Degraded.Skips) != 1 || b.Unconfirmed == nil {
		t.Fatalf("degraded or unconfirmed: %+v", b)
	}
	if !b.UpdatedAt.Equal(settings.UpdatedAt) || !reflect.DeepEqual(SettingsOf(b), SettingsOf(settings)) {
		t.Fatalf("a result touched updated_at or the settings: %+v", b)
	}

	// The whole list is kept: no limit on its length.
	many := fullResult(t0)
	many.LastPass.Failures = nil
	for i := 1; i <= 3000; i++ {
		many.LastPass.Failures = append(many.LastPass.Failures, Failure{Kind: FailureTask, Operation: "o", Class: "c", Message: "m", TaskID: int64(i)})
	}
	h.record(t, "a", pass, many)
	if got := len(h.get(t, "a").LastPass.Failures); got != 3000 {
		t.Fatalf("%d failures kept of 3000", got)
	}

	// An ok result replaces last_pass whole; the blocks it does not name stay.
	h.record(t, "a", pass, okResult(t0))
	b = h.get(t, "a")
	if b.LastPass.Failures != nil || b.LastPass.CommentCursor != 0 || b.LastError == nil || b.Degraded == nil || b.Unconfirmed == nil {
		t.Fatalf("after an ok result: %+v", b)
	}
	cleared := okResult(t0)
	cleared.Degraded, cleared.Unconfirmed = Clear[Degraded](), Clear[Unconfirmed]()
	h.record(t, "a", pass, cleared)
	if b = h.get(t, "a"); b.Degraded != nil || b.Unconfirmed != nil {
		t.Fatalf("clear: %+v", b)
	}

	// An invalid result writes nothing.
	before := h.get(t, "a")
	item := Failure{Kind: FailureTask, Operation: "o", Class: "c", Message: "m", TaskID: 1}
	row := DegradedRow{List: ListStatusMap, State: "done", ColumnName: "Done", Reason: DegradedColumnMissing}
	invalid := map[string]struct {
		code, field string
		edit        func(r *Result)
	}{
		"partial without a list": {ViolationResultInvalid, "last_pass.failures", func(r *Result) { r.LastPass.Outcome = OutcomePartial }},
		"a list with ok":         {ViolationResultInvalid, "last_pass.failures", func(r *Result) { r.LastPass.Failures = []Failure{item} }},
		"a list with error": {ViolationResultInvalid, "last_pass.failures", func(r *Result) {
			r.LastPass.Outcome, r.LastPass.Failures = OutcomeError, []Failure{item}
		}},
		"an unknown kind": {ViolationResultInvalid, "last_pass.failures[0].kind", func(r *Result) {
			f := item
			f.Kind = "card"
			r.LastPass.Outcome, r.LastPass.Failures = OutcomePartial, []Failure{f}
		}},
		"a task failure without a task": {ViolationResultInvalid, "last_pass.failures[0].task_id", func(r *Result) {
			f := item
			f.TaskID = 0
			r.LastPass.Outcome, r.LastPass.Failures = OutcomePartial, []Failure{f}
		}},
		"a board failure without a board": {ViolationResultInvalid, "last_pass.failures[0].board_title", func(r *Result) {
			r.LastPass.Outcome, r.LastPass.Failures = OutcomePartial, []Failure{{Kind: FailureBoard, Operation: "o", Class: "c", Message: "m"}}
		}},
		"a negative cursor": {ViolationResultInvalid, "last_pass.comment_cursor", func(r *Result) { r.LastPass.CommentCursor = -1 }},
		"a degraded row by column id": {ViolationDegradedInvalid, "degraded.rows[0].list", func(r *Result) {
			r.Degraded = Replace(Degraded{Rows: []DegradedRow{{State: "done", ColumnID: 3, Reason: DegradedColumnMissing}}})
		}},
		"a column id beside a name": {ViolationDegradedInvalid, "degraded.rows[0].column_id", func(r *Result) {
			x := row
			x.ColumnID = 3
			r.Degraded = Replace(Degraded{Rows: []DegradedRow{x}})
		}},
		"an unknown row reason": {ViolationDegradedInvalid, "degraded.rows[0].reason", func(r *Result) {
			x := row
			x.Reason = "gone"
			r.Degraded = Replace(Degraded{Rows: []DegradedRow{x}})
		}},
		"an unknown skip reason": {ViolationDegradedInvalid, "degraded.skips[0].reason", func(r *Result) {
			r.Degraded = Replace(Degraded{Skips: []DegradedSkip{{TaskID: 1, ColumnName: "Done", Reason: SkipReason("gone")}}})
		}},
		"a degraded entry state": {ViolationDegradedInvalid, "degraded.entry", func(r *Result) {
			r.Degraded = Replace(Degraded{Entry: &DegradedEntry{Reason: DegradedStateMissing}})
		}},
	}
	for name, c := range invalid {
		r := okResult(t0)
		c.edit(&r)
		err := h.store.RecordResult(h.ctx, "a", pass, r)
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("%s: error = %v, want a violation", name, err)
		}
		wantViolation(t, err, c.code, c.field)
	}
	sameRecord(t, h.get(t, "a"), before, "the record after refused results")

	wantErr(t, h.store.RecordResult(h.ctx, "a", PassRef{Owner: "stranger", ProjectID: 101}, okResult(t0)), ErrLeaseLost, "result of a non-owner")
	h.release(t, "a", "o")
	wantErr(t, h.store.RecordResult(h.ctx, "a", pass, errResult(t0)), ErrLeaseLost, "result after the release")
}

// 23.
func v2Check23Names(t *testing.T, h *harness) {
	t0 := h.clock.Now()
	pass := h.startV2(t, "a", "o", t0)
	before := h.get(t, "a")
	r := okResult(t0)
	r.Names = &Names{ProjectName: "New project", Tags: map[int64]string{31: "defect", 99: "a tag outside the map"}}
	h.record(t, "a", pass, r)
	want := before
	want.ProjectName = "New project"
	want.TagMap = slices.Clone(before.TagMap)
	want.TagMap[0].TagTitle = "defect"
	got := h.get(t, "a")
	want.LastPass = got.LastPass
	sameRecord(t, got, want, "the record after the names refresh")

	h.record(t, "a", pass, okResult(t0))
	if b := h.get(t, "a"); b.ProjectName != "New project" || b.TagMap[0].TagTitle != "defect" {
		t.Fatalf("a result without names changed the cache: %+v", b)
	}
}

// 24.
func v2Check24EditVsResult(t *testing.T, h *harness) {
	t0 := h.clock.Now()
	pass := h.startV2(t, "a", "o", t0)
	const n = 20
	edit := func(i int) Settings {
		s := v2Settings()
		s.IntervalSeconds = 60 + i
		s.TagMap = []TagRow{{TagID: 31, Label: "bug-" + string(rune('a'+i%26))}}
		s.CommentsToWeeek = true
		return s
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 1; i <= n; i++ {
			if _, err := h.store.UpdateSettings(h.ctx, "a", edit(i)); err != nil {
				t.Errorf("edit %d: %v", i, err)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 1; i <= n; i++ {
			r := okResult(t0)
			r.LastPass.Counters.Created = i
			r.LastPass.CommentCursor = int64(i)
			r.Names = &Names{ProjectName: "p", Tags: map[int64]string{31: "title-" + string(rune('a'+i%26))}}
			if err := h.store.RecordResult(h.ctx, "a", pass, r); err != nil {
				t.Errorf("result %d: %v", i, err)
				return
			}
		}
	}()
	wg.Wait()
	b := h.get(t, "a")
	if b.IntervalSeconds != 60+n || len(b.TagMap) != 1 || b.TagMap[0].Label != edit(n).TagMap[0].Label {
		t.Fatalf("an edit was lost: %+v", b)
	}
	if b.LastPass == nil || b.LastPass.Counters.Created != n || b.LastPass.CommentCursor != n {
		t.Fatalf("a result was lost: %+v", b.LastPass)
	}
	if !b.Enabled || b.SyncLeaseOwner != "o" || b.CommentsToWeeekSince.IsZero() {
		t.Fatalf("flag, lease or moment lost: %+v", b)
	}
}

// 25.
func v2Check25Delete(t *testing.T, h *harness) {
	t0 := h.clock.Now()
	pass := h.startV2(t, "a", "o", t0)
	h.record(t, "a", pass, fullResult(t0))
	if err := h.store.Delete(h.ctx, "a"); err != nil {
		t.Fatal(err)
	}
	wantErr(t, h.store.Delete(h.ctx, "a"), ErrNotFound, "repeated delete")
	fresh := h.createV2(t, "a", v2Settings())
	if fresh.LastPass != nil || fresh.Degraded != nil || fresh.SyncLeaseOwner != "" || !fresh.LastSyncedAt.IsZero() {
		t.Fatalf("a recreated binding has the old health: %+v", fresh)
	}
}

// 26.
func v2Check26ListOrder(t *testing.T, h *harness) {
	h.createV2(t, "b", v2Settings())
	h.clock.Advance(time.Second)
	h.createV2(t, "z", v2Settings())
	h.createV2(t, "c", v2Settings())
	list, err := h.store.List(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, b := range list {
		got = append(got, b.TeamID)
	}
	if want := []string{"b", "c", "z"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("list = %v, want %v", got, want)
	}
}

// 27.
func v2Check27Times(t *testing.T, h *harness) {
	zone := time.FixedZone("UTC+3", 3*3600)
	h.clock.mu.Lock()
	h.clock.t = time.Date(2026, 5, 6, 7, 8, 9, 987654321, zone)
	h.clock.mu.Unlock()
	at := time.Date(2026, 5, 6, 11, 0, 0, 555555555, zone)

	s := v2Settings()
	s.CommentsFromWeeek, s.CommentsToWeeek = true, true
	h.createV2(t, "a", s)
	h.enable(t, "a")
	pass := h.mustClaim(t, "a", "o", at)
	h.record(t, "a", pass, fullResult(at))
	b := h.get(t, "a")
	for name, ts := range map[string]time.Time{
		"comments_from_weeek_since": b.CommentsFromWeeekSince,
		"comments_to_weeek_since":   b.CommentsToWeeekSince,
		"degraded since":            b.Degraded.Rows[0].Since,
		"last_pass.started_at":      b.LastPass.StartedAt,
		"sync_lease_until":          b.SyncLeaseUntil,
		"created_at":                b.CreatedAt,
	} {
		if ts.IsZero() || ts.Location() != time.UTC || ts.Nanosecond()%int(time.Millisecond) != 0 {
			t.Errorf("%s = %v, want a UTC instant with milliseconds", name, ts)
		}
	}
	// The stored text is the same form.
	raw, err := json.Marshal(h.raw(t, "a")["comments_from_weeek_since"])
	if err != nil || !strings.Contains(string(raw), "987") || strings.Contains(string(raw), "987654") {
		t.Errorf("the serialized moment %s is not cut to milliseconds (%v)", raw, err)
	}
}

// 28.
func v2Check28ProjectChanged(t *testing.T, h *harness) {
	t0 := h.clock.Now()
	pass := h.startV2(t, "a", "o", t0)
	s := v2Settings()
	s.ProjectID, s.ProjectName = 909, "Another project"
	h.update(t, "a", s)
	before := h.get(t, "a")

	r := fullResult(t0)
	r.Names = &Names{ProjectName: "Old project", Tags: map[int64]string{31: "old"}}
	wantErr(t, h.store.RecordResult(h.ctx, "a", pass, r), ErrAddressChanged, "result of the previous project")
	ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedProjectUnavailable, t0)
	wantErr(t, err, ErrAddressChanged, "suspension by the previous project's pass")
	if ok {
		t.Fatal("a suspension of the previous project was applied")
	}
	sameRecord(t, h.get(t, "a"), before, "the record after the refusals")
	h.release(t, "a", "o")

	pass = h.mustClaim(t, "a", "o2", t0.Add(time.Second))
	if pass.ProjectID != 909 {
		t.Fatalf("the claim hands out the new project: %+v", pass)
	}
	s.ImportRules, s.StatusMap, s.TagMap = nil, nil, nil
	s.CommentsFromWeeek, s.MarkCompletedOnDone, s.IntervalSeconds = true, true, 777
	h.update(t, "a", s)
	h.record(t, "a", pass, okResult(t0))
	if ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedProjectUnavailable, t0); err != nil || !ok {
		t.Fatalf("a change of lists, flags and interval rejected the pass: %v %v", ok, err)
	}
}
