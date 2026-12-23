package binding

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The contract suite of the binding store (layer К, row НФТ-3.1): ONE set of
// checks run by the memory store, the file store in a temporary directory, two
// file instances over one file and Mongo. The concurrency checks use real
// goroutines. The checks below are the ones of the first format, carried over
// onto the record of the second (guard О11: the data is replaced, the
// expectations are not weakened; numbered as in the v1 data-model.md);
// runSuiteV2 holds the checks of the v2 list.
func runSuite(t *testing.T, mk newHarness) {
	t.Helper()
	checks := []struct {
		name string
		fn   func(t *testing.T, h *harness)
	}{
		{"01_operations_on_an_absent_binding_say_not_found", check01AbsentBinding},
		{"02_created_binding_reads_back_with_defaults_and_big_ids", check02CreateAndRead},
		{"03_second_create_is_refused_and_concurrent_creates_give_one", check03DuplicateCreate},
		{"04_keys_are_isolated", check04KeysIsolated},
		{"05_returned_record_is_a_copy", check05Copies},
		{"06_record_fields_equal_the_specified_list", check06FieldList},
		{"07_each_first_layer_violation_is_rejected_and_writes_nothing", check07Violations},
		{"08_boundaries_and_defaults_are_accepted", check08Boundaries},
		{"09_several_violations_come_as_one_list", check09ManyViolations},
		{"10_edit_without_address_change_replaces_settings_only", check10EditSettings},
		{"11_edit_prunes_degradation_and_address_change_starts_history_over", check11EditHistory},
		{"12_enable_and_disable_are_idempotent_and_reset_what_they_should", check12EnableDisable},
		{"13_clearing_suspension_by_reason_needs_a_matching_reason", check13ClearSuspension},
		{"14_edit_enable_and_disable_during_a_pass_keep_the_lease", check14LeaseSurvivesOperatorActions},
		{"15_claim_is_a_compare_and_set_of_the_watermark", check15ClaimCAS},
		{"16_watermark_with_sub_millisecond_precision_is_claimable", check16SubMillisecondWatermark},
		{"17_live_lease_refuses_a_claim_and_expiry_frees_it", check17Lease},
		{"18_claim_refuses_disabled_suspended_and_paused", check18ClaimRefusals},
		{"19_release_is_conditional_on_the_owner", check19Release},
		{"20_due_scan", check20Due},
		{"21_suspend", check21Suspend},
		{"22_record_result", check22RecordResult},
		{"23_names_refresh_without_touching_states_and_columns", check23Names},
		{"24_edit_and_result_from_different_goroutines_lose_nothing", check24EditVsResult},
		{"25_delete", check25Delete},
		{"26_list_order", check26ListOrder},
		{"27_times_are_utc_with_milliseconds", check27Times},
		{"28_address_change_during_a_pass_rejects_its_suspension_and_result", check28AddressChanged},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) { c.fn(t, mk(t)) })
	}
	runSuiteV2(t, mk)
}

// 1.
func check01AbsentBinding(t *testing.T, h *harness) {
	ctx, s := h.ctx, h.store
	now := h.clock.Now()
	pass := PassRef{Owner: "o", ProjectID: 101}
	ops := map[string]func() error{
		"Get":             func() error { _, err := s.Get(ctx, "nope"); return err },
		"UpdateSettings":  func() error { _, err := s.UpdateSettings(ctx, "nope", validSettings()); return err },
		"Enable":          func() error { _, err := s.Enable(ctx, "nope"); return err },
		"Disable":         func() error { _, err := s.Disable(ctx, "nope"); return err },
		"ClearSuspension": func() error { _, _, err := s.ClearSuspension(ctx, "nope", SuspendedToken); return err },
		"Claim":           func() error { _, _, err := s.Claim(ctx, "nope", time.Time{}, now, "o", LeaseTTL); return err },
		"Suspend":         func() error { _, err := s.Suspend(ctx, "nope", pass, SuspendedToken, now); return err },
		"RecordResult":    func() error { return s.RecordResult(ctx, "nope", pass, okResult(now)) },
		"Release":         func() error { return s.Release(ctx, "nope", "o") },
		"Delete":          func() error { return s.Delete(ctx, "nope") },
	}
	for name, op := range ops {
		wantErr(t, op(), ErrNotFound, name+" on an absent binding")
	}
}

// 2.
func check02CreateAndRead(t *testing.T, h *harness) {
	in := Settings{
		ProjectID: 1<<31 + 5, ProjectName: "P",
		TagMap: []TagRow{
			{TagID: 1 << 40, TagTitle: "bug", Label: "bug"},
			{TagID: MaxID, Label: "ui"},
		},
	}
	created, err := h.store.Create(h.ctx, "team-a", in)
	if err != nil {
		t.Fatal(err)
	}
	got := h.get(t, "team-a")
	sameRecord(t, got, created, "the record read back")
	if got.ProjectID != 1<<31+5 {
		t.Fatalf("ids lost: project %d", got.ProjectID)
	}
	if got.TagMap[0].TagID != 1<<40 || got.TagMap[1].TagID != MaxID {
		t.Fatalf("tag ids lost: %+v", got.TagMap)
	}
	if got.Enabled || got.Suspended() {
		t.Fatalf("a new binding must be disabled: %+v", got)
	}
	if got.IntervalSeconds != DefaultIntervalSeconds || !got.AssigneeFilter || !got.CloseOnCompleted {
		t.Fatalf("defaults: interval %d, filter %v, close %v", got.IntervalSeconds, got.AssigneeFilter, got.CloseOnCompleted)
	}
	want := Norm(h.clock.Now())
	if !got.CreatedAt.Equal(want) || !got.UpdatedAt.Equal(want) {
		t.Fatalf("created_at %v updated_at %v, want both %v", got.CreatedAt, got.UpdatedAt, want)
	}
	if got.FailureStreak != 0 || got.LastPass != nil || !got.LastSyncedAt.IsZero() || got.SyncLeaseOwner != "" {
		t.Fatalf("a new binding carries no history: %+v", got)
	}
}

// 3.
func check03DuplicateCreate(t *testing.T, h *harness) {
	first := h.create(t, "team-a")
	other := validSettings()
	other.ProjectID = 999
	_, err := h.store.Create(h.ctx, "team-a", other)
	wantErr(t, err, ErrExists, "second create of one key")
	sameRecord(t, h.get(t, "team-a"), first, "the record after a refused create")

	const n = 16
	var created, exists atomic.Int32
	parallel(n, func(i int) {
		s := validSettings()
		s.ProjectID = int64(1000 + i)
		_, err := h.store.Create(h.ctx, "race", s)
		switch {
		case err == nil:
			created.Add(1)
		case errors.Is(err, ErrExists):
			exists.Add(1)
		default:
			t.Errorf("concurrent create: %v", err)
		}
	})
	if created.Load() != 1 || exists.Load() != n-1 {
		t.Fatalf("concurrent creates: %d created, %d refused; want 1 and %d", created.Load(), exists.Load(), n-1)
	}
	list, err := h.store.List(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, b := range list {
		if b.TeamID == "race" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("%d records under the raced key, want 1", count)
	}
}

// 4.
func check04KeysIsolated(t *testing.T, h *harness) {
	h.createEnabled(t, "a")
	h.createEnabled(t, "b")
	pass := h.mustClaim(t, "a", "owner-a", h.clock.Now())
	h.record(t, "a", pass, errResult(h.clock.Now()))
	if _, err := h.store.Disable(h.ctx, "a"); err != nil {
		t.Fatal(err)
	}
	b := h.get(t, "b")
	if !b.Enabled || b.LastPass != nil || b.FailureStreak != 0 || b.SyncLeaseOwner != "" || !b.LastSyncedAt.IsZero() {
		t.Fatalf("operations on a changed another key: %+v", b)
	}
	if err := h.store.Delete(h.ctx, "a"); err != nil {
		t.Fatal(err)
	}
	h.get(t, "b")
}

// 5.
func check05Copies(t *testing.T, h *harness) {
	h.createEnabled(t, "a")
	pass := h.mustClaim(t, "a", "o", h.clock.Now())
	r := errResult(h.clock.Now())
	r.Degraded = Replace(Degraded{
		Rows:  []DegradedRow{{List: ListStatusMap, State: "done", ColumnName: "Done", Reason: DegradedColumnMissing, Affected: 1, Since: h.clock.Now()}},
		Skips: []DegradedSkip{{TaskID: 7, BoardTitle: "Sprint", ColumnName: "Done", Reason: SkipColumnAbsent}},
	})
	r.Unconfirmed = Replace(Unconfirmed{Key: "k", Streak: 1})
	h.record(t, "a", pass, r)
	want := h.get(t, "a")

	got := h.get(t, "a")
	got.StatusMap[0].State = "changed"
	got.LastPass.Counters.Created = 77
	got.LastError.Message = "changed"
	got.Unconfirmed.Streak = 77
	got.Degraded.Rows[0].State = "changed"
	got.Degraded.Skips[0].BoardTitle = "changed"
	got.ProjectName = "changed"
	sameRecord(t, h.get(t, "a"), want, "the stored record after the change of a returned one")

	list, err := h.store.List(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	list[0].StatusMap[0].State = "changed"
	list[0].Degraded.Rows[0].State = "changed"
	sameRecord(t, h.get(t, "a"), want, "the stored record after the change of a listed one")
}

// 6.
func check06FieldList(t *testing.T, h *harness) {
	want := []string{
		"team_id", "project_id", "project_name",
		"import_rules", "assignee_filter", "assignee_members", "member_names", "status_map", "tag_map",
		"mark_completed_on_done", "close_on_completed", "comments_from_weeek", "comments_to_weeek",
		"comment_prefix", "comments_from_weeek_since", "comments_to_weeek_since",
		"interval_seconds", "enabled", "suspended_reason", "suspended_at", "last_synced_at",
		"sync_lease_until", "sync_lease_owner", "retry_not_before", "failure_streak", "last_pass",
		"last_error", "unconfirmed", "degraded", "created_at", "updated_at",
	}
	if got := FieldNames(); !reflect.DeepEqual(got, want) {
		t.Fatalf("record fields:\n got  %v\n want %v", got, want)
	}
	for _, f := range FieldNames() {
		for _, bad := range []string{"token", "secret", "workspace", "credential"} {
			if strings.Contains(f, bad) {
				t.Fatalf("field %q names the token, a secret or the workspace", f)
			}
		}
	}
}

// 7.
func check07Violations(t *testing.T, h *harness) {
	dupState := validSettings()
	dupState.StatusMap = []StatusRow{{State: "ready", ColumnName: "Eleven"}, {State: "ready", ColumnName: "Twelve"}}
	dupColumn := validSettings()
	dupColumn.StatusMap = []StatusRow{{State: "ready", ColumnName: "Eleven"}, {State: "done", ColumnName: "eleven"}}
	tag := func(id int64) func(s *Settings) {
		return func(s *Settings) { s.TagMap = []TagRow{{TagID: id, Label: "l"}} }
	}
	cases := []struct {
		name  string
		key   string
		edit  func(s *Settings)
		set   *Settings
		code  string
		field string
		has   []string
	}{
		{name: "empty key", key: "", code: ViolationTeamRequired, field: "team_id"},
		{name: "project id 0", key: "k", edit: func(s *Settings) { s.ProjectID = 0 }, code: ViolationProjectIDInvalid, field: "project_id"},
		{name: "project id negative", key: "k", edit: func(s *Settings) { s.ProjectID = -3 }, code: ViolationProjectIDInvalid, field: "project_id"},
		{name: "project id above 2^53-1", key: "k", edit: func(s *Settings) { s.ProjectID = MaxID + 1 }, code: ViolationProjectIDInvalid, field: "project_id"},
		{name: "tag id 0", key: "k", edit: tag(0), code: ViolationTagMapTagInvalid, field: "tag_map[0].tag_id"},
		{name: "tag id negative", key: "k", edit: tag(-1), code: ViolationTagMapTagInvalid, field: "tag_map[0].tag_id"},
		{name: "tag id above 2^53-1", key: "k", edit: tag(MaxID + 1), code: ViolationTagMapTagInvalid, field: "tag_map[0].tag_id"},
		{name: "interval 59", key: "k", edit: func(s *Settings) { s.IntervalSeconds = 59 }, code: ViolationIntervalTooShort, field: "interval_seconds", has: []string{"59", "60"}},
		{name: "interval negative", key: "k", edit: func(s *Settings) { s.IntervalSeconds = -1 }, code: ViolationIntervalTooShort, field: "interval_seconds"},
		{name: "interval 315360001", key: "k", edit: func(s *Settings) { s.IntervalSeconds = 315360001 }, code: ViolationIntervalTooLong, field: "interval_seconds", has: []string{"315360001"}},
		{name: "empty row state", key: "k", edit: func(s *Settings) { s.StatusMap[0].State = "" }, code: ViolationStatusMapStateEmpty, field: "status_map[0].state"},
		{name: "empty column name", key: "k", edit: func(s *Settings) { s.StatusMap[1].ColumnName = "" }, code: ViolationStatusMapColumnEmpty, field: "status_map[1].column_name"},
		{name: "blank column name", key: "k", edit: func(s *Settings) { s.StatusMap[1].ColumnName = "  " }, code: ViolationStatusMapColumnEmpty, field: "status_map[1].column_name"},
		{name: "one state in two rows", key: "k", set: &dupState, code: ViolationStatusMapStateDuplicated, field: "status_map[1].state", has: []string{"ready", "Eleven", "Twelve"}},
		{name: "one column in two rows", key: "k", set: &dupColumn, code: ViolationStatusMapColumnDuplicated, field: "status_map[1].column_name", has: []string{"Eleven", "ready", "done"}},
	}
	for _, c := range cases {
		s := validSettings()
		if c.set != nil {
			s = *c.set
		}
		if c.edit != nil {
			c.edit(&s)
		}
		_, err := h.store.Create(h.ctx, c.key, s)
		ve := wantViolation(t, err, c.code, c.field)
		for _, v := range ve.Violations {
			if v.Code == c.code {
				for _, sub := range c.has {
					if !strings.Contains(v.Message, sub) {
						t.Errorf("%s: explanation %q does not name %q", c.name, v.Message, sub)
					}
				}
			}
		}
		if c.key != "" {
			wantErr(t, func() error { _, err := h.store.Get(h.ctx, c.key); return err }(), ErrNotFound, c.name+": nothing is written")
		}
	}

	// A rejected edit leaves the record as it was.
	before := h.create(t, "edit")
	bad := validSettings()
	bad.IntervalSeconds = 30
	h.clock.Advance(time.Minute)
	_, err := h.store.UpdateSettings(h.ctx, "edit", bad)
	wantViolation(t, err, ViolationIntervalTooShort, "interval_seconds")
	sameRecord(t, h.get(t, "edit"), before, "the record after a rejected edit")
}

// 8.
func check08Boundaries(t *testing.T, h *harness) {
	for _, interval := range []int{60, 315360000} {
		s := validSettings()
		s.IntervalSeconds = interval
		if _, err := h.store.Create(h.ctx, "i", s); err != nil {
			t.Fatalf("interval %d: %v", interval, err)
		}
		if got := h.get(t, "i").IntervalSeconds; got != interval {
			t.Fatalf("interval %d stored as %d", interval, got)
		}
		if err := h.store.Delete(h.ctx, "i"); err != nil {
			t.Fatal(err)
		}
	}
	empty := Settings{ProjectID: MaxID}
	b, err := h.store.Create(h.ctx, "empty", empty)
	if err != nil {
		t.Fatalf("empty map and the biggest id: %v", err)
	}
	if len(b.StatusMap) != 0 || b.ProjectID != MaxID {
		t.Fatalf("empty map: %+v", b)
	}
	if b.IntervalSeconds != DefaultIntervalSeconds {
		t.Fatalf("interval 0 became %d, want %d", b.IntervalSeconds, DefaultIntervalSeconds)
	}
	if !b.AssigneeFilter || !b.CloseOnCompleted {
		t.Fatalf("switches that are on by default: filter %v, close %v", b.AssigneeFilter, b.CloseOnCompleted)
	}
	// The defaults apply to an edit too.
	e, err := h.store.UpdateSettings(h.ctx, "empty", Settings{ProjectID: 5})
	if err != nil || e.IntervalSeconds != DefaultIntervalSeconds || !e.AssigneeFilter || !e.CloseOnCompleted {
		t.Fatalf("edit defaults: %+v, %v", e, err)
	}
	// Names are a display cache: too long a name is cut, never refused.
	long := strings.Repeat("я", MaxNameLen+50)
	s := validSettings()
	s.ProjectName = long
	s.TagMap = []TagRow{{TagID: 1, TagTitle: long, Label: "l"}}
	s.AssigneeMembers = []Member{{ID: "m", Name: long}}
	n, err := h.store.Create(h.ctx, "long", s)
	if err != nil {
		t.Fatalf("long names: %v", err)
	}
	if len([]rune(n.ProjectName)) != MaxNameLen || len([]rune(n.TagMap[0].TagTitle)) != MaxNameLen || len([]rune(n.AssigneeMembers[0].Name)) != MaxNameLen {
		t.Fatalf("names not cut to %d characters", MaxNameLen)
	}
}

// 9.
func check09ManyViolations(t *testing.T, h *harness) {
	s := Settings{
		ProjectID: 0, IntervalSeconds: 59,
		StatusMap: []StatusRow{{State: "", ColumnName: ""}, {State: "a", ColumnName: "Five"}, {State: "a", ColumnName: "Five"}},
		TagMap:    []TagRow{{TagID: 0, Label: "l"}},
	}
	_, err := h.store.Create(h.ctx, "", s)
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error = %v, want a *ValidationError", err)
	}
	for _, code := range []string{
		ViolationTeamRequired, ViolationProjectIDInvalid, ViolationTagMapTagInvalid, ViolationIntervalTooShort,
		ViolationStatusMapStateEmpty, ViolationStatusMapColumnEmpty, ViolationStatusMapStateDuplicated, ViolationStatusMapColumnDuplicated,
	} {
		if !ve.Has(code) {
			t.Errorf("the list lacks %s: %+v", code, ve.Violations)
		}
	}
	if len(ve.Violations) != 8 {
		t.Errorf("%d violations, want 8: %+v", len(ve.Violations), ve.Violations)
	}
}

// 10.
func check10EditSettings(t *testing.T, h *harness) {
	created := h.createEnabled(t, "a")
	pass := h.mustClaim(t, "a", "o", h.clock.Now())
	h.record(t, "a", pass, errResult(h.clock.Now()))
	before := h.get(t, "a")

	h.clock.Advance(time.Hour)
	next := Settings{
		ProjectID: 101, ProjectName: "Dev 2",
		StatusMap:       []StatusRow{{State: "review", ColumnName: "Review"}},
		CommentPrefix:   "[{{bot}}] ",
		IntervalSeconds: 600,
	}
	got, err := h.store.UpdateSettings(h.ctx, "a", next)
	if err != nil {
		t.Fatal(err)
	}
	if got.ProjectName != "Dev 2" || got.CommentPrefix != "[{{bot}}] " || got.IntervalSeconds != 600 ||
		len(got.StatusMap) != 1 || got.StatusMap[0].State != "review" || got.StatusMap[0].ColumnName != "Review" {
		t.Fatalf("settings were not replaced whole: %+v", got)
	}
	if !got.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("updated_at %v did not grow past %v", got.UpdatedAt, before.UpdatedAt)
	}
	if !got.CreatedAt.Equal(created.CreatedAt) || got.TeamID != "a" {
		t.Fatalf("created_at or the key changed: %+v", got)
	}
	// Everything that is not a setting stays.
	want := before
	want.ProjectName, want.CommentPrefix, want.IntervalSeconds = got.ProjectName, got.CommentPrefix, got.IntervalSeconds
	want.StatusMap, want.UpdatedAt = got.StatusMap, got.UpdatedAt
	sameRecord(t, got, want, "the record after the edit")
	sameRecord(t, h.get(t, "a"), got, "the record read after the edit")
	if !got.Enabled || got.LastPass == nil || got.FailureStreak != 1 || got.LastError == nil || got.SyncLeaseOwner != "o" || got.LastSyncedAt.IsZero() {
		t.Fatalf("enabled, result, error, streak, watermark or lease changed: %+v", got)
	}
}

// 11.
func check11EditHistory(t *testing.T, h *harness) {
	now := h.clock.Now()
	// The degradation of the seed: a row of the import rules, a row of the
	// status map and a skip of a column of the status map.
	base := func() Settings {
		s := validSettings()
		s.ImportRules = []ImportRule{{ColumnName: "All", State: "backlog"}}
		return s
	}
	setup := func(key string) PassRef {
		pass := h.start(t, key, "o", now)
		if _, err := h.store.UpdateSettings(h.ctx, key, base()); err != nil {
			t.Fatal(err)
		}
		r := errResult(now)
		r.RetryNotBefore = now.Add(time.Minute)
		r.Unconfirmed = Replace(Unconfirmed{Key: "k", Streak: 2})
		r.Degraded = Replace(Degraded{
			Rows: []DegradedRow{
				{List: ListImportRules, State: "backlog", ColumnName: "All", Reason: DegradedColumnMissing, Affected: 2, Since: now},
				{List: ListStatusMap, State: "done", ColumnName: "Done", Reason: DegradedStateMissing, Affected: 1, Since: now},
			},
			Skips: []DegradedSkip{{TaskID: 1, BoardTitle: "Sprint", ColumnName: "Backlog", Reason: SkipColumnAbsent}},
		})
		h.record(t, key, pass, r)
		return pass
	}

	// Same address: only the rows that stay (same state and column name) and
	// the skip of a column the map still names keep their degradation.
	setup("same")
	s := base()
	s.StatusMap = []StatusRow{{State: "backlog", ColumnName: "Backlog"}, {State: "done", ColumnName: "Elsewhere"}}
	got, err := h.store.UpdateSettings(h.ctx, "same", s)
	if err != nil {
		t.Fatal(err)
	}
	if got.Degraded == nil || len(got.Degraded.Rows) != 1 || got.Degraded.Rows[0].State != "backlog" || len(got.Degraded.Skips) != 1 {
		t.Fatalf("degradation after an edit that keeps one row and the column of the skip: %+v", got.Degraded)
	}
	if got.LastPass == nil || got.FailureStreak != 1 || got.RetryNotBefore.IsZero() || got.Unconfirmed == nil {
		t.Fatalf("an edit without an address change erased the history: %+v", got)
	}
	s.StatusMap = []StatusRow{{State: "backlog", ColumnName: "Ready"}}
	got, err = h.store.UpdateSettings(h.ctx, "same", s)
	if err != nil {
		t.Fatal(err)
	}
	if got.Degraded == nil || len(got.Degraded.Skips) != 0 || len(got.Degraded.Rows) != 1 {
		t.Fatalf("a column that left the map keeps its skip: %+v", got.Degraded)
	}
	s.StatusMap, s.ImportRules = nil, nil
	got, err = h.store.UpdateSettings(h.ctx, "same", s)
	if err != nil || got.Degraded != nil {
		t.Fatalf("no row left, so no degradation: %+v, %v", got.Degraded, err)
	}

	// A different project: the history starts over.
	pass := setup("addr")
	s = base()
	s.ProjectID = 999
	got, err = h.store.UpdateSettings(h.ctx, "addr", s)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastPass != nil || got.LastError != nil || got.FailureStreak != 0 || !got.RetryNotBefore.IsZero() ||
		got.Unconfirmed != nil || got.Degraded != nil || !got.LastSyncedAt.IsZero() {
		t.Fatalf("a change of the project kept the history of the previous one: %+v", got)
	}
	if !got.Enabled || got.SyncLeaseOwner != pass.Owner || got.SyncLeaseUntil.IsZero() {
		t.Fatalf("a change of the project lost `enabled` or the lease: %+v", got)
	}
	sameRecord(t, h.get(t, "addr"), got, "the change of the project read back")

	// The suspension stays through a change of the address.
	pass = setup("susp")
	if ok, err := h.store.Suspend(h.ctx, "susp", pass, SuspendedProjectUnavailable, now); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	s = validSettings()
	s.ProjectID = 4242
	got, err = h.store.UpdateSettings(h.ctx, "susp", s)
	if err != nil || got.SuspendedReason != SuspendedProjectUnavailable || !got.Enabled {
		t.Fatalf("suspension after a change of the project: %+v, %v", got, err)
	}
}

// 12.
func check12EnableDisable(t *testing.T, h *harness) {
	now := h.clock.Now()
	h.create(t, "a")

	h.clock.Advance(time.Minute)
	on, err := h.store.Enable(h.ctx, "a")
	if err != nil || !on.Enabled {
		t.Fatalf("enable: %+v, %v", on, err)
	}
	if due, _ := h.store.Due(h.ctx, h.clock.Now()); len(due) != 1 || due[0].TeamID != "a" {
		t.Fatalf("a just enabled binding must be due at once: %+v", due)
	}
	again, err := h.store.Enable(h.ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	sameRecord(t, again, on, "enabling an enabled binding")

	// A pass leaves a streak, a pause and an unconfirmed write; a repeated
	// enable does not reset them.
	pass := h.mustClaim(t, "a", "o", now)
	r := errResult(now)
	r.RetryNotBefore = now.Add(10 * time.Minute)
	r.Unconfirmed = Replace(Unconfirmed{Key: "k", Streak: 2})
	r.Degraded = Replace(Degraded{Skips: []DegradedSkip{{TaskID: 1, ColumnName: "Done", Reason: SkipColumnAbsent}}})
	h.record(t, "a", pass, r)
	h.release(t, "a", "o")
	kept, err := h.store.Enable(h.ctx, "a")
	if err != nil || kept.FailureStreak != 1 || kept.Unconfirmed == nil || kept.RetryNotBefore.IsZero() || kept.LastSyncedAt.IsZero() {
		t.Fatalf("a repeated enable reset the failure state: %+v, %v", kept, err)
	}

	// Disable: the suspension, streak, pause and unconfirmed writes go; the
	// result, the error and the degradation stay as history.
	pass = h.mustClaim(t, "a", "o2", now.Add(20*time.Minute))
	if ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedToken, now); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	h.release(t, "a", "o2")
	off, err := h.store.Disable(h.ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if off.Enabled || off.Suspended() || off.FailureStreak != 0 || !off.RetryNotBefore.IsZero() || off.Unconfirmed != nil {
		t.Fatalf("disable kept the failure state: %+v", off)
	}
	if off.LastPass == nil || off.LastError == nil || off.Degraded == nil {
		t.Fatalf("disable erased the history: %+v", off)
	}
	twice, err := h.store.Disable(h.ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	sameRecord(t, twice, off, "disabling a disabled binding")

	// Enabling a disabled binding resumes it: due at once.
	h.clock.Advance(time.Minute)
	res, err := h.store.Enable(h.ctx, "a")
	if err != nil || !res.Enabled || !res.LastSyncedAt.IsZero() {
		t.Fatalf("enable after disable: %+v, %v", res, err)
	}

	// Enabling a suspended binding lifts the suspension, whatever the reason.
	for _, reason := range []SuspendedReason{SuspendedToken, SuspendedProjectUnavailable, SuspendedWriteUnconfirmed} {
		key := "s-" + string(reason)
		pass := h.start(t, key, "o", now)
		h.record(t, key, pass, errResult(now))
		if ok, err := h.store.Suspend(h.ctx, key, pass, reason, now); err != nil || !ok {
			t.Fatalf("suspend %s: %v %v", reason, ok, err)
		}
		h.release(t, key, "o")
		got, err := h.store.Enable(h.ctx, key)
		if err != nil || got.Suspended() || !got.Enabled || got.FailureStreak != 0 || !got.LastSyncedAt.IsZero() {
			t.Fatalf("enable of a binding suspended for %s: %+v, %v", reason, got, err)
		}
	}
}

// 13.
func check13ClearSuspension(t *testing.T, h *harness) {
	now := h.clock.Now()
	pass := h.start(t, "a", "o", now)
	h.record(t, "a", pass, errResult(now))
	if ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedToken, now); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	h.release(t, "a", "o")

	before := h.get(t, "a")
	got, applied, err := h.store.ClearSuspension(h.ctx, "a", SuspendedProjectUnavailable)
	if err != nil || applied {
		t.Fatalf("a non-matching reason: applied %v, %v", applied, err)
	}
	sameRecord(t, got, before, "the record after a non-matching clear")
	sameRecord(t, h.get(t, "a"), before, "the stored record after a non-matching clear")

	got, applied, err = h.store.ClearSuspension(h.ctx, "a", SuspendedToken)
	if err != nil || !applied {
		t.Fatalf("a matching reason: applied %v, %v", applied, err)
	}
	if got.Suspended() || !got.Enabled || got.FailureStreak != 0 || !got.LastSyncedAt.IsZero() || !got.RetryNotBefore.IsZero() {
		t.Fatalf("after the matching clear: %+v", got)
	}
	sameRecord(t, h.get(t, "a"), got, "the stored record after the clear")

	// No suspension: nothing changes.
	again, applied, err := h.store.ClearSuspension(h.ctx, "a", SuspendedToken)
	if err != nil || applied {
		t.Fatalf("clear with no suspension: applied %v, %v", applied, err)
	}
	sameRecord(t, again, got, "the record after a clear with no suspension")

	// A disabled binding is not turned on.
	h.create(t, "off")
	off, applied, err := h.store.ClearSuspension(h.ctx, "off", SuspendedToken)
	if err != nil || applied || off.Enabled {
		t.Fatalf("clear on a disabled binding: %+v applied %v, %v", off, applied, err)
	}

	_, _, err = h.store.ClearSuspension(h.ctx, "a", "nonsense")
	wantViolation(t, err, ViolationReasonInvalid, "suspended_reason")
}

// 14.
func check14LeaseSurvivesOperatorActions(t *testing.T, h *harness) {
	now := h.clock.Now()
	pass := h.start(t, "a", "o", now)
	lease := h.get(t, "a").SyncLeaseUntil
	if lease.IsZero() {
		t.Fatal("no lease after a claim")
	}
	check := func(what string) {
		t.Helper()
		b := h.get(t, "a")
		if b.SyncLeaseOwner != "o" || !b.SyncLeaseUntil.Equal(lease) {
			t.Fatalf("%s dropped the lease: %+v", what, b)
		}
	}
	s := validSettings()
	s.IntervalSeconds = 300
	if _, err := h.store.UpdateSettings(h.ctx, "a", s); err != nil {
		t.Fatal(err)
	}
	check("an edit")
	if _, err := h.store.Disable(h.ctx, "a"); err != nil {
		t.Fatal(err)
	}
	check("a disable")
	if _, err := h.store.Enable(h.ctx, "a"); err != nil {
		t.Fatal(err)
	}
	check("an enable")
	// The pass runs to its end and can still write.
	h.record(t, "a", pass, okResult(now))
	h.release(t, "a", "o")
}

// 15.
func check15ClaimCAS(t *testing.T, h *harness) {
	h.createEnabled(t, "a")
	at := h.clock.Now().Add(time.Second)

	const n = 12
	var won atomic.Int32
	var winner atomic.Value
	parallel(n, func(i int) {
		owner := "owner-" + string(rune('a'+i))
		_, ok, err := h.store.Claim(h.ctx, "a", time.Time{}, at, owner, LeaseTTL)
		if err != nil {
			t.Errorf("claim: %v", err)
			return
		}
		if ok {
			won.Add(1)
			winner.Store(owner)
		}
	})
	if won.Load() != 1 {
		t.Fatalf("%d of %d claims with one watermark won, want exactly 1", won.Load(), n)
	}
	b := h.get(t, "a")
	if !b.LastSyncedAt.Equal(Norm(at)) {
		t.Fatalf("watermark %v, want the instant of the claim %v", b.LastSyncedAt, Norm(at))
	}
	if b.SyncLeaseOwner != winner.Load().(string) {
		t.Fatalf("lease owner %q, want the winner %q", b.SyncLeaseOwner, winner.Load())
	}
	if want := Norm(at).Add(LeaseTTL); !b.SyncLeaseUntil.Equal(want) {
		t.Fatalf("lease until %v, want %v (5 minutes)", b.SyncLeaseUntil, want)
	}
	if LeaseTTL != 5*time.Minute {
		t.Fatalf("LeaseTTL = %v", LeaseTTL)
	}

	// The returned record carries the address the pass holds.
	h.release(t, "a", b.SyncLeaseOwner)
	got, ok, err := h.store.Claim(h.ctx, "a", b.LastSyncedAt, at.Add(time.Hour), "next", LeaseTTL)
	if err != nil || !ok || got.ProjectID != 101 {
		t.Fatalf("claim returned %+v ok=%v err=%v, want the project 101", got, ok, err)
	}

	// An owner is required.
	_, _, err = h.store.Claim(h.ctx, "a", got.LastSyncedAt, at.Add(2*time.Hour), "", LeaseTTL)
	wantViolation(t, err, ViolationOwnerRequired, "")
}

// 16.
func check16SubMillisecondWatermark(t *testing.T, h *harness) {
	h.createEnabled(t, "a")
	// A nanosecond instant: the store keeps milliseconds only.
	at1 := time.Date(2026, 3, 1, 12, 0, 0, 123456789, time.UTC)
	if _, ok, err := h.store.Claim(h.ctx, "a", time.Time{}, at1, "o1", LeaseTTL); err != nil || !ok {
		t.Fatalf("first claim: %v %v", ok, err)
	}
	h.release(t, "a", "o1")

	// The caller still holds its own nanosecond value: the claim wins.
	at2 := at1.Add(10 * time.Minute)
	if _, ok, err := h.store.Claim(h.ctx, "a", at1, at2, "o2", LeaseTTL); err != nil || !ok {
		t.Fatalf("claim on the caller's nanosecond copy of the watermark: %v %v", ok, err)
	}
	h.release(t, "a", "o2")

	// The value read back from the store wins too.
	read := h.get(t, "a").LastSyncedAt
	at3 := at2.Add(10 * time.Minute)
	if _, ok, err := h.store.Claim(h.ctx, "a", read, at3, "o3", LeaseTTL); err != nil || !ok {
		t.Fatalf("claim on the watermark read back: %v %v", ok, err)
	}
	h.release(t, "a", "o3")

	// A stale watermark still loses.
	if _, ok, err := h.store.Claim(h.ctx, "a", at1, at3.Add(10*time.Minute), "o4", LeaseTTL); err != nil || ok {
		t.Fatalf("claim on a stale watermark: ok=%v err=%v", ok, err)
	}
}

// 17.
func check17Lease(t *testing.T, h *harness) {
	at := h.clock.Now()
	h.createEnabled(t, "a")
	first := h.mustClaim(t, "a", "o1", at)
	mark := h.get(t, "a").LastSyncedAt

	// The watermark matches, the lease is alive: refused, and the watermark
	// does not move.
	_, ok, err := h.store.Claim(h.ctx, "a", mark, at.Add(time.Minute), "o2", LeaseTTL)
	if err != nil || ok {
		t.Fatalf("claim under a live lease: ok=%v err=%v", ok, err)
	}
	if got := h.get(t, "a"); !got.LastSyncedAt.Equal(mark) || got.SyncLeaseOwner != "o1" {
		t.Fatalf("a refused claim moved the watermark or the lease: %+v", got)
	}

	// After the release a claim wins at once, the interval notwithstanding.
	h.release(t, "a", first.Owner)
	if _, ok, err := h.store.Claim(h.ctx, "a", mark, at.Add(2*time.Minute), "o2", LeaseTTL); err != nil || !ok {
		t.Fatalf("claim right after the release: ok=%v err=%v", ok, err)
	}

	// Without a release the lease expires after five minutes.
	mark = h.get(t, "a").LastSyncedAt
	expiry := Norm(at.Add(2 * time.Minute)).Add(LeaseTTL)
	if _, ok, _ := h.store.Claim(h.ctx, "a", mark, expiry.Add(-time.Millisecond), "o3", LeaseTTL); ok {
		t.Fatal("claimed one millisecond before the lease expired")
	}
	if _, ok, err := h.store.Claim(h.ctx, "a", mark, expiry, "o3", LeaseTTL); err != nil || !ok {
		t.Fatalf("claim at the expiry of the lease: ok=%v err=%v", ok, err)
	}
	// The pass that lost its lease can neither write nor release.
	err = h.store.RecordResult(h.ctx, "a", first, okResult(at))
	wantErr(t, err, ErrLeaseLost, "result of a pass that lost its lease")
	wantErr(t, h.store.Release(h.ctx, "a", "o2"), ErrLeaseLost, "release by the replaced owner")
}

// 18.
func check18ClaimRefusals(t *testing.T, h *harness) {
	at := h.clock.Now()
	h.create(t, "off")
	if _, ok, err := h.store.Claim(h.ctx, "off", time.Time{}, at, "o", LeaseTTL); err != nil || ok {
		t.Fatalf("claim of a disabled binding: ok=%v err=%v", ok, err)
	}

	pass := h.start(t, "susp", "o", at)
	if ok, err := h.store.Suspend(h.ctx, "susp", pass, SuspendedToken, at); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	h.release(t, "susp", "o")
	mark := h.get(t, "susp").LastSyncedAt
	if _, ok, err := h.store.Claim(h.ctx, "susp", mark, at.Add(time.Hour), "o2", LeaseTTL); err != nil || ok {
		t.Fatalf("claim of a suspended binding: ok=%v err=%v", ok, err)
	}

	pass = h.start(t, "pause", "o", at)
	r := errResult(at)
	r.RetryNotBefore = at.Add(30 * time.Second)
	h.record(t, "pause", pass, r)
	h.release(t, "pause", "o")
	mark = h.get(t, "pause").LastSyncedAt
	if _, ok, err := h.store.Claim(h.ctx, "pause", mark, at.Add(29*time.Second), "o2", LeaseTTL); err != nil || ok {
		t.Fatalf("claim before the end of the retry pause: ok=%v err=%v", ok, err)
	}
	if _, ok, err := h.store.Claim(h.ctx, "pause", mark, at.Add(30*time.Second), "o2", LeaseTTL); err != nil || !ok {
		t.Fatalf("claim at the end of the retry pause: ok=%v err=%v", ok, err)
	}
}

// 19.
func check19Release(t *testing.T, h *harness) {
	at := h.clock.Now()
	h.start(t, "a", "owner", at)
	wantErr(t, h.store.Release(h.ctx, "a", "someone-else"), ErrLeaseLost, "foreign release")
	if got := h.get(t, "a"); got.SyncLeaseOwner != "owner" || got.SyncLeaseUntil.IsZero() {
		t.Fatalf("a foreign release dropped the lease: %+v", got)
	}
	wantErr(t, h.store.Release(h.ctx, "a", ""), ErrLeaseLost, "release with an empty owner")
	h.release(t, "a", "owner")
	if got := h.get(t, "a"); got.SyncLeaseOwner != "" || !got.SyncLeaseUntil.IsZero() {
		t.Fatalf("lease after the release: %+v", got)
	}
	wantErr(t, h.store.Release(h.ctx, "a", "owner"), ErrLeaseLost, "repeated release")

	// A stale owner must not drop its successor's lease.
	mark := h.get(t, "a").LastSyncedAt
	if _, ok, err := h.store.Claim(h.ctx, "a", mark, at.Add(time.Hour), "successor", LeaseTTL); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	wantErr(t, h.store.Release(h.ctx, "a", "owner"), ErrLeaseLost, "release by a stale owner")
	if got := h.get(t, "a"); got.SyncLeaseOwner != "successor" {
		t.Fatalf("the stale release touched the successor's lease: %+v", got)
	}
}

// 20.
func check20Due(t *testing.T, h *harness) {
	t0 := h.clock.Now()
	claimAndRelease := func(key string, at time.Time, r *Result) {
		pass := h.mustClaim(t, key, "o", at)
		if r != nil {
			h.record(t, key, pass, *r)
		}
		h.release(t, key, "o")
	}
	// "a" and "a2": enabled, never passed — due, and first (by key).
	h.createEnabled(t, "a2")
	h.createEnabled(t, "a")
	// "b": passed at t0, due when its interval (120 s) is over.
	h.createEnabled(t, "b")
	claimAndRelease("b", t0, nil)
	// "e": passed ten minutes before: overdue since t0-8min.
	h.createEnabled(t, "e")
	claimAndRelease("e", t0.Add(-10*time.Minute), nil)
	// "c": disabled. "d": enabled and suspended.
	h.create(t, "c")
	pass := h.start(t, "d", "o", t0)
	if ok, err := h.store.Suspend(h.ctx, "d", pass, SuspendedToken, t0); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	h.release(t, "d", "o")
	// "f": a pause after an error, until t0+1h.
	h.createEnabled(t, "f")
	pass = h.mustClaim(t, "f", "o", t0.Add(-time.Hour))
	r := errResult(t0)
	r.RetryNotBefore = t0.Add(time.Hour)
	h.record(t, "f", pass, r)
	h.release(t, "f", "o")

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
	if got, want := keys(t0.Add(10*time.Second)), []string{"a", "a2", "e"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("due at t0+10s = %v, want %v (never passed first by key, then by overdue time; a fresh pass is not due)", got, want)
	}
	if got, want := keys(t0.Add(120*time.Second)), []string{"a", "a2", "e", "b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("due at t0+120s = %v, want %v", got, want)
	}
	if got, want := keys(t0.Add(time.Hour)), []string{"a", "a2", "e", "b", "f"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("due at t0+1h = %v, want %v (the paused one joins once its pause is over)", got, want)
	}
	// A live lease does not take a binding out of the scan.
	h.mustClaim(t, "b", "busy", t0.Add(3*time.Minute))
	found := false
	for _, k := range keys(t0.Add(10 * time.Minute)) {
		found = found || k == "b"
	}
	if !found {
		t.Fatal("a binding under a live lease dropped out of the due scan; the claim decides, not the scan")
	}
}

// 21.
func check21Suspend(t *testing.T, h *harness) {
	at := h.clock.Now()
	pass := h.start(t, "a", "o", at)

	ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedToken, at.Add(time.Second))
	if err != nil || !ok {
		t.Fatalf("suspend by the owner: %v %v", ok, err)
	}
	b := h.get(t, "a")
	if b.SuspendedReason != SuspendedToken || !b.SuspendedAt.Equal(Norm(at.Add(time.Second))) || !b.Enabled {
		t.Fatalf("after the suspension: %+v", b)
	}
	// The first reason stays.
	ok, err = h.store.Suspend(h.ctx, "a", pass, SuspendedProjectUnavailable, at.Add(time.Minute))
	if err != nil || ok {
		t.Fatalf("a second suspension: applied=%v err=%v", ok, err)
	}
	if got := h.get(t, "a"); got.SuspendedReason != SuspendedToken || !got.SuspendedAt.Equal(b.SuspendedAt) {
		t.Fatalf("the first reason did not stay: %+v", got)
	}
	// A reason outside the three is rejected.
	_, err = h.store.Suspend(h.ctx, "a", pass, "made_up", at)
	wantViolation(t, err, ViolationReasonInvalid, "suspended_reason")
	// A suspended binding is neither selected nor claimable.
	if due, _ := h.store.Due(h.ctx, at.Add(24*time.Hour)); len(due) != 0 {
		t.Fatalf("a suspended binding is due: %+v", due)
	}
	h.release(t, "a", "o")
	if _, claimed, _ := h.store.Claim(h.ctx, "a", h.get(t, "a").LastSyncedAt, at.Add(24*time.Hour), "o2", LeaseTTL); claimed {
		t.Fatal("a suspended binding was claimed")
	}

	// A caller that does not own the lease.
	pass2 := h.start(t, "b", "owner", at)
	_, err = h.store.Suspend(h.ctx, "b", PassRef{Owner: "stranger", ProjectID: pass2.ProjectID}, SuspendedToken, at)
	wantErr(t, err, ErrLeaseLost, "suspension by a non-owner")
	if h.get(t, "b").Suspended() {
		t.Fatal("a refused suspension was written")
	}
	// Only an enabled binding is suspended.
	if _, err := h.store.Disable(h.ctx, "b"); err != nil {
		t.Fatal(err)
	}
	ok, err = h.store.Suspend(h.ctx, "b", pass2, SuspendedToken, at)
	if err != nil || ok || h.get(t, "b").Suspended() {
		t.Fatalf("suspension of a disabled binding: applied=%v err=%v", ok, err)
	}
	// A pass that lost the lease, and one for a changed address.
	h.release(t, "b", "owner")
	_, err = h.store.Suspend(h.ctx, "b", pass2, SuspendedToken, at)
	wantErr(t, err, ErrLeaseLost, "suspension after the release")
}

// 22.
func check22RecordResult(t *testing.T, h *harness) {
	t0 := h.clock.Now()
	pass := h.start(t, "a", "o", t0)
	settings := h.get(t, "a")

	first := Result{
		LastPass: LastPass{
			StartedAt: t0, FinishedAt: t0.Add(3 * time.Second), Outcome: OutcomeError,
			Counters:     Counters{Created: 4, Moved: 3, ForcedDone: 2, Conflicts: 1, Refused: 5, Errors: 6},
			BlockerSkips: &BlockerSkips{Total: 2, Items: []BlockerSkip{{TaskID: 7, ParentTaskID: 9, Reason: "cycle"}}},
		},
		Error:          &LastError{Class: "weeek_rate_limited", Message: "WEEEK rate limit", At: t0.Add(2 * time.Second)},
		RetryNotBefore: t0.Add(time.Minute),
		Unconfirmed:    Replace(Unconfirmed{Key: "move:5", Streak: 1}),
		Degraded: Replace(Degraded{
			Rows:  []DegradedRow{{List: ListStatusMap, State: "done", ColumnName: "Done", Reason: DegradedColumnMissing, Affected: 3, Since: t0}},
			Skips: []DegradedSkip{{TaskID: 7, BoardTitle: "Sprint", ColumnName: "Done", Reason: SkipColumnAbsent}},
		}),
	}
	h.record(t, "a", pass, first)
	b := h.get(t, "a")
	if b.LastPass == nil || b.LastPass.Counters != first.LastPass.Counters || b.LastPass.Outcome != OutcomeError ||
		b.LastPass.BlockerSkips == nil || b.LastPass.BlockerSkips.Total != 2 || len(b.LastPass.BlockerSkips.Items) != 1 {
		t.Fatalf("last_pass: %+v", b.LastPass)
	}
	if b.FailureStreak != 1 || b.LastError == nil || b.LastError.Class != "weeek_rate_limited" || !b.RetryNotBefore.Equal(Norm(t0.Add(time.Minute))) {
		t.Fatalf("streak, error or pause: %+v", b)
	}
	if b.Unconfirmed == nil || b.Unconfirmed.Streak != 1 || b.Degraded == nil || len(b.Degraded.Rows) != 1 || len(b.Degraded.Skips) != 1 {
		t.Fatalf("unconfirmed or degraded: %+v", b)
	}
	if !b.UpdatedAt.Equal(settings.UpdatedAt) {
		t.Fatalf("a result moved updated_at: %v -> %v", settings.UpdatedAt, b.UpdatedAt)
	}
	if !reflect.DeepEqual(SettingsOf(b), SettingsOf(settings)) || !b.Enabled || b.SyncLeaseOwner != "o" {
		t.Fatalf("a result touched the settings, the flag or the lease: %+v", b)
	}

	// A second error grows the streak.
	second := errResult(t0.Add(time.Hour))
	second.RetryNotBefore = t0.Add(2 * time.Hour)
	h.record(t, "a", pass, second)
	if got := h.get(t, "a"); got.FailureStreak != 2 {
		t.Fatalf("streak after two errors = %d", got.FailureStreak)
	}

	// An ok result: streak zeroed, last_error kept, the pause erased,
	// last_pass replaced whole, blocks left alone ("keep" is the default).
	ok := okResult(t0.Add(3 * time.Hour))
	ok.LastPass.Counters = Counters{Created: 1}
	h.record(t, "a", pass, ok)
	b = h.get(t, "a")
	if b.FailureStreak != 0 || b.LastError == nil || b.LastError.Class != "weeek_unavailable" {
		t.Fatalf("after an ok result: streak %d error %+v (the error stays as a record)", b.FailureStreak, b.LastError)
	}
	if !b.RetryNotBefore.IsZero() {
		t.Fatalf("retry_not_before = %v, want it erased", b.RetryNotBefore)
	}
	if b.LastPass.Counters != (Counters{Created: 1}) || b.LastPass.BlockerSkips != nil || b.LastPass.Outcome != OutcomeOK {
		t.Fatalf("last_pass was not replaced whole: %+v", b.LastPass)
	}
	if b.Unconfirmed == nil || b.Degraded == nil {
		t.Fatalf("\"keep\" erased a block: unconfirmed %+v degraded %+v", b.Unconfirmed, b.Degraded)
	}

	// Clear erases; Replace with an empty degradation leaves nothing.
	cleared := okResult(t0.Add(4 * time.Hour))
	cleared.Unconfirmed = Clear[Unconfirmed]()
	cleared.Degraded = Replace(Degraded{})
	h.record(t, "a", pass, cleared)
	if b = h.get(t, "a"); b.Unconfirmed != nil || b.Degraded != nil {
		t.Fatalf("clear: unconfirmed %+v degraded %+v", b.Unconfirmed, b.Degraded)
	}

	// A write that is not the owner's, or has an invalid body, writes nothing.
	before := h.get(t, "a")
	err := h.store.RecordResult(h.ctx, "a", PassRef{Owner: "stranger", ProjectID: pass.ProjectID}, errResult(t0))
	wantErr(t, err, ErrLeaseLost, "result of a non-owner")
	bad := okResult(t0)
	bad.LastPass.Outcome = "maybe"
	wantViolation(t, h.store.RecordResult(h.ctx, "a", pass, bad), ViolationResultInvalid, "last_pass.outcome")
	bad = okResult(t0)
	bad.LastPass.Counters.Moved = -1
	wantViolation(t, h.store.RecordResult(h.ctx, "a", pass, bad), ViolationResultInvalid, "last_pass.counters.moved")
	bad = okResult(t0)
	bad.Unconfirmed = Replace(Unconfirmed{Key: "", Streak: 0})
	wantViolation(t, h.store.RecordResult(h.ctx, "a", pass, bad), ViolationResultInvalid, "unconfirmed.key")
	bad = okResult(t0)
	bad.Degraded = Replace(Degraded{Skips: []DegradedSkip{{TaskID: 1, ColumnName: "Done", Reason: "nonsense"}}})
	wantViolation(t, h.store.RecordResult(h.ctx, "a", pass, bad), ViolationDegradedInvalid, "degraded.skips[0].reason")
	sameRecord(t, h.get(t, "a"), before, "the record after refused results")

	// After the lease is lost nothing is written.
	h.release(t, "a", "o")
	wantErr(t, h.store.RecordResult(h.ctx, "a", pass, errResult(t0)), ErrLeaseLost, "result after the release")
	sameRecord(t, h.get(t, "a"), func() Binding { b := before; b.SyncLeaseOwner, b.SyncLeaseUntil = "", time.Time{}; return b }(), "the record after a result without a lease")
}

// 23.
func check23Names(t *testing.T, h *harness) {
	t0 := h.clock.Now()
	s := validSettings()
	s.TagMap = []TagRow{{TagID: 301, TagTitle: "Backlog", Label: "one"}, {TagID: 304, TagTitle: "Done", Label: "two"}}
	h.create(t, "a")
	if _, err := h.store.UpdateSettings(h.ctx, "a", s); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Enable(h.ctx, "a"); err != nil {
		t.Fatal(err)
	}
	pass := h.mustClaim(t, "a", "o", t0)
	statusMap := h.get(t, "a").StatusMap
	r := okResult(t0)
	r.Names = &Names{
		ProjectName: "New project",
		Tags:        map[int64]string{301: "Renamed backlog", 999: "A tag that is not in the map"},
	}
	h.record(t, "a", pass, r)
	b := h.get(t, "a")
	if b.ProjectName != "New project" {
		t.Fatalf("name: %q", b.ProjectName)
	}
	want := []TagRow{{TagID: 301, TagTitle: "Renamed backlog", Label: "one"}, {TagID: 304, TagTitle: "Done", Label: "two"}}
	if !reflect.DeepEqual(b.TagMap, want) {
		t.Fatalf("map after the names refresh:\n got  %+v\n want %+v", b.TagMap, want)
	}
	// The states and the column names of the status map are the operator's.
	if !reflect.DeepEqual(b.StatusMap, statusMap) {
		t.Fatalf("the names refresh touched the status map: %+v", b.StatusMap)
	}
	// Without Names the cache is left alone.
	h.record(t, "a", pass, okResult(t0.Add(time.Minute)))
	if got := h.get(t, "a"); got.ProjectName != "New project" || !reflect.DeepEqual(got.TagMap, want) {
		t.Fatalf("a result without names changed the cache: %+v", got)
	}
}

// 24.
func check24EditVsResult(t *testing.T, h *harness) {
	t0 := h.clock.Now()
	pass := h.start(t, "a", "o", t0)
	const n = 20
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { // the operator keeps editing the settings
		defer wg.Done()
		for i := 1; i <= n; i++ {
			s := validSettings()
			s.IntervalSeconds = 60 + i
			s.StatusMap[0].ColumnName = "name-" + string(rune('a'+i%26))
			s.TagMap = []TagRow{{TagID: 31, Label: "bug"}}
			if _, err := h.store.UpdateSettings(h.ctx, "a", s); err != nil {
				t.Errorf("edit %d: %v", i, err)
				return
			}
		}
	}()
	go func() { // the pass keeps writing results
		defer wg.Done()
		for i := 1; i <= n; i++ {
			r := okResult(t0)
			r.LastPass.Counters.Created = i
			r.Names = &Names{ProjectName: "project-" + string(rune('a'+i%26)), Tags: map[int64]string{31: "tag-" + string(rune('a'+i%26))}}
			if err := h.store.RecordResult(h.ctx, "a", pass, r); err != nil {
				t.Errorf("result %d: %v", i, err)
				return
			}
		}
	}()
	wg.Wait()
	b := h.get(t, "a")
	if b.IntervalSeconds != 60+n {
		t.Fatalf("interval %d, want the last edit's %d: an edit was lost", b.IntervalSeconds, 60+n)
	}
	if b.LastPass == nil || b.LastPass.Counters.Created != n {
		t.Fatalf("last_pass %+v, want the last result's: a result was lost", b.LastPass)
	}
	if len(b.StatusMap) != 2 || b.StatusMap[0].State != "backlog" || b.StatusMap[1].ColumnName != "Done" ||
		len(b.TagMap) != 1 || b.TagMap[0].TagID != 31 || b.TagMap[0].Label != "bug" {
		t.Fatalf("the maps were damaged: %+v %+v", b.StatusMap, b.TagMap)
	}
	if !b.Enabled || b.SyncLeaseOwner != "o" {
		t.Fatalf("flag or lease lost: %+v", b)
	}

	// A result that changes nothing of a block (no Names, "keep" for the
	// unconfirmed writes and the degradation) must not put the value it read
	// over a concurrent edit: the edit renames the project and prunes the
	// degradation, and neither may be rolled back by the results.
	passB := h.start(t, "b", "ob", t0)
	seed := okResult(t0)
	seed.Unconfirmed = Replace(Unconfirmed{Key: "k", Streak: 2})
	seed.Degraded = Replace(Degraded{
		Rows: []DegradedRow{
			{List: ListStatusMap, State: "backlog", ColumnName: "Backlog", Reason: DegradedColumnMissing, Affected: 1, Since: t0},
			{List: ListStatusMap, State: "done", ColumnName: "Done", Reason: DegradedColumnMissing, Affected: 2, Since: t0},
		},
		Skips: []DegradedSkip{{TaskID: 1, ColumnName: "Backlog", Reason: SkipColumnAbsent}},
	})
	h.record(t, "b", passB, seed)
	wg.Add(2)
	go func() { // the operator renames the project and drops the "done" row
		defer wg.Done()
		for i := 1; i <= n; i++ {
			s := validSettings()
			s.ProjectName = "edited-" + string(rune('a'+i%26))
			s.StatusMap = s.StatusMap[:1]
			if _, err := h.store.UpdateSettings(h.ctx, "b", s); err != nil {
				t.Errorf("edit %d of b: %v", i, err)
				return
			}
		}
	}()
	go func() { // the pass writes results that leave those blocks alone
		defer wg.Done()
		for i := 1; i <= n; i++ {
			r := okResult(t0)
			r.LastPass.Counters.Created = i
			if err := h.store.RecordResult(h.ctx, "b", passB, r); err != nil {
				t.Errorf("result %d of b: %v", i, err)
				return
			}
		}
	}()
	wg.Wait()
	bb := h.get(t, "b")
	if bb.ProjectName != "edited-"+string(rune('a'+n%26)) {
		t.Fatalf("project_name %q, want the last edit's: a result rolled the name back", bb.ProjectName)
	}
	if bb.Degraded == nil || len(bb.Degraded.Rows) != 1 || bb.Degraded.Rows[0].ColumnName != "Backlog" || len(bb.Degraded.Skips) != 1 {
		t.Fatalf("degradation %+v, want only the row that stayed in the map (and the skip of its column): a result put the pruned row back", bb.Degraded)
	}
	if bb.Unconfirmed == nil || bb.Unconfirmed.Streak != 2 {
		t.Fatalf("unconfirmed %+v: \"keep\" erased or changed it", bb.Unconfirmed)
	}
	if bb.LastPass == nil || bb.LastPass.Counters.Created != n || len(bb.StatusMap) != 1 {
		t.Fatalf("last_pass %+v or map %+v lost", bb.LastPass, bb.StatusMap)
	}
}

// 25.
func check25Delete(t *testing.T, h *harness) {
	t0 := h.clock.Now()
	pass := h.start(t, "a", "o", t0)
	h.record(t, "a", pass, errResult(t0))
	h.create(t, "keep")

	// The lease is not looked at.
	if err := h.store.Delete(h.ctx, "a"); err != nil {
		t.Fatal(err)
	}
	wantErr(t, func() error { _, err := h.store.Get(h.ctx, "a"); return err }(), ErrNotFound, "get after delete")
	wantErr(t, h.store.Delete(h.ctx, "a"), ErrNotFound, "repeated delete")
	// The pass that was running meets "no binding" and writes nothing.
	wantErr(t, h.store.RecordResult(h.ctx, "a", pass, okResult(t0)), ErrNotFound, "result of a pass after delete")
	wantErr(t, h.store.Release(h.ctx, "a", "o"), ErrNotFound, "release after delete")
	h.get(t, "keep")

	// A new binding under the same key carries none of the old health.
	h.clock.Advance(time.Hour)
	fresh := h.create(t, "a")
	if fresh.LastPass != nil || fresh.LastError != nil || fresh.FailureStreak != 0 || fresh.SyncLeaseOwner != "" || !fresh.LastSyncedAt.IsZero() {
		t.Fatalf("a recreated binding has the old health: %+v", fresh)
	}
	sameRecord(t, h.get(t, "a"), fresh, "the recreated binding")
}

// 26.
func check26ListOrder(t *testing.T, h *harness) {
	for _, key := range []string{"c", "b"} {
		h.create(t, key)
		h.clock.Advance(time.Second)
	}
	// Two with the same creation time: by key.
	h.create(t, "z")
	h.create(t, "y")
	h.clock.Advance(time.Second)
	h.create(t, "a")
	list, err := h.store.List(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, b := range list {
		got = append(got, b.TeamID)
	}
	if want := []string{"c", "b", "y", "z", "a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("list = %v, want %v (by creation time, then by key)", got, want)
	}
}

// 27.
func check27Times(t *testing.T, h *harness) {
	zone := time.FixedZone("UTC+3", 3*3600)
	h.clock.mu.Lock()
	h.clock.t = time.Date(2026, 5, 6, 7, 8, 9, 987654321, zone)
	h.clock.mu.Unlock()
	at := time.Date(2026, 5, 6, 11, 0, 0, 555555555, zone)

	pass := h.start(t, "a", "o", at)
	r := errResult(at)
	r.RetryNotBefore = at.Add(time.Minute + 111*time.Nanosecond)
	r.Degraded = Replace(Degraded{
		Rows: []DegradedRow{{List: ListStatusMap, State: "done", ColumnName: "Done", Reason: DegradedStateMissing, Since: at.Add(7 * time.Nanosecond)}},
	})
	h.record(t, "a", pass, r)
	if ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedToken, at.Add(13*time.Nanosecond)); err != nil || !ok {
		t.Fatalf("suspend: %v %v", ok, err)
	}
	b := h.get(t, "a")
	zero := 0
	for _, ts := range allTimes(b) {
		if ts.IsZero() {
			zero++
			continue
		}
		if ts.Location() != time.UTC {
			t.Errorf("instant %v is not in UTC", ts)
		}
		if ts.Nanosecond()%int(time.Millisecond) != 0 {
			t.Errorf("instant %v has a sub-millisecond part", ts)
		}
	}
	if zero > 0 {
		t.Logf("%d instants unset", zero)
	}
	if want := Norm(at); !b.LastSyncedAt.Equal(want) {
		t.Fatalf("watermark %v, want %v", b.LastSyncedAt, want)
	}
}

// 28.
func check28AddressChanged(t *testing.T, h *harness) {
	t0 := h.clock.Now()
	pass := h.start(t, "a", "o", t0)

	// The operator changes the project while the pass runs.
	s := validSettings()
	s.ProjectID, s.ProjectName = 909, "Another project"
	s.TagMap = []TagRow{{TagID: 31, TagTitle: "bug", Label: "bug"}}
	if _, err := h.store.UpdateSettings(h.ctx, "a", s); err != nil {
		t.Fatal(err)
	}
	before := h.get(t, "a")
	if !before.LastSyncedAt.IsZero() || before.LastPass != nil || before.FailureStreak != 0 {
		t.Fatalf("the change of the project did not start the history over: %+v", before)
	}

	r := errResult(t0)
	r.RetryNotBefore = t0.Add(time.Hour)
	r.Unconfirmed = Replace(Unconfirmed{Key: "k", Streak: 3})
	r.Degraded = Replace(Degraded{Skips: []DegradedSkip{{TaskID: 1, ColumnName: "Done", Reason: SkipColumnAbsent}}})
	r.Names = &Names{ProjectName: "Old project", Tags: map[int64]string{31: "Old name"}}
	err := h.store.RecordResult(h.ctx, "a", pass, r)
	wantErr(t, err, ErrAddressChanged, "result of the previous project")
	sameRecord(t, h.get(t, "a"), before, "the record after a rejected result (project_name, tag titles, streak, pause, unconfirmed, degraded among the fields)")

	ok, err := h.store.Suspend(h.ctx, "a", pass, SuspendedToken, t0)
	wantErr(t, err, ErrAddressChanged, "suspension by the previous project's pass")
	if ok || h.get(t, "a").Suspended() {
		t.Fatal("a suspension of the previous project was written")
	}

	// The release by the same owner works; the new project is claimable at once.
	h.release(t, "a", "o")
	got, claimed := h.claim(t, "a", "o2", t0.Add(time.Second))
	if !claimed || got.ProjectID != 909 {
		t.Fatalf("the new project was not claimable right after the release: %+v claimed=%v", got, claimed)
	}

	// A change of the map or the interval only (same address) does not reject
	// the pass.
	pass2 := PassRef{Owner: "o2", ProjectID: got.ProjectID}
	s2 := validSettings()
	s2.ProjectID = 909
	s2.IntervalSeconds = 777
	s2.StatusMap = []StatusRow{{State: "ready", ColumnName: "Ready"}}
	if _, err := h.store.UpdateSettings(h.ctx, "a", s2); err != nil {
		t.Fatal(err)
	}
	h.record(t, "a", pass2, okResult(t0))
	if ok, err := h.store.Suspend(h.ctx, "a", pass2, SuspendedProjectUnavailable, t0); err != nil || !ok {
		t.Fatalf("suspension after a change of the map and the interval: %v %v", ok, err)
	}
}
