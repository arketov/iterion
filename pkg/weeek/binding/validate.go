package binding

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Settings is the part of the record the operator owns and replaces whole.
// `enabled`, the suspension, the watermark, the lease, the moments the comment
// directions were turned on and every readout of a pass are not in it.
type Settings struct {
	ProjectID   int64
	ProjectName string
	// Deprecated: v1 only.
	BoardID int64
	// Deprecated: v1 only.
	BoardName string
	// Deprecated: v1 only; StatusMap replaces it.
	Mapping []MapRow
	// Deprecated: v1 only; ImportRules replace it.
	EntryState string

	ImportRules []ImportRule
	// AssigneeFilter: nil is the default, true.
	AssigneeFilter  *bool
	AssigneeMembers []Member
	// MemberNames is the cache of the names of all workspace members. Only
	// the operation that saves the settings fills it (fresh or as it was).
	MemberNames         []Member
	StatusMap           []StatusRow
	TagMap              []TagRow
	MarkCompletedOnDone bool
	// CloseOnCompleted: nil is the default, true.
	CloseOnCompleted  *bool
	CommentsFromWeeek bool
	CommentsToWeeek   bool
	CommentPrefix     string

	IntervalSeconds int
}

// legacy reports whether the settings are v1 settings: the ones the v1 checks
// and the v1 default of the entry state apply to.
func (s Settings) legacy() bool {
	return legacyShape(s.BoardID, s.BoardName, s.EntryState, s.Mapping)
}

// WithDefaults applies the defaults the validation runs after and brings the
// values to their stored form: an interval of 0 ("not set") becomes 120, the
// two settings whose default is true become true when not given, participant
// identifiers are lower-cased, labels trimmed, the caches of names cut to
// their limit (never a reason to refuse) and, for v1 settings only, an empty
// entry state becomes `inbox`. The column names stay as typed. The slices of
// the receiver are not changed.
func (s Settings) WithDefaults() Settings {
	if s.IntervalSeconds == 0 {
		s.IntervalSeconds = DefaultIntervalSeconds
	}
	if s.legacy() && s.EntryState == "" {
		s.EntryState = DefaultEntryState
	}
	s.AssigneeFilter = orTrue(s.AssigneeFilter)
	s.CloseOnCompleted = orTrue(s.CloseOnCompleted)
	s.ProjectName = cutRunes(s.ProjectName, MaxNameLen)
	s.BoardName = cutRunes(s.BoardName, MaxNameLen)

	s.Mapping = nilIfEmpty(slices.Clone(s.Mapping))
	for i := range s.Mapping {
		s.Mapping[i].ColumnName = cutRunes(s.Mapping[i].ColumnName, MaxNameLen)
	}
	s.ImportRules = nilIfEmpty(slices.Clone(s.ImportRules))
	s.AssigneeMembers = storedMembers(s.AssigneeMembers)
	s.MemberNames = storedMembers(s.MemberNames)
	s.StatusMap = nilIfEmpty(slices.Clone(s.StatusMap))
	s.TagMap = nilIfEmpty(slices.Clone(s.TagMap))
	for i := range s.TagMap {
		s.TagMap[i].TagTitle = cutRunes(s.TagMap[i].TagTitle, MaxNameLen)
		s.TagMap[i].Label = strings.TrimSpace(s.TagMap[i].Label)
	}
	return s
}

// orTrue returns a copy of v, or true when v is not given.
func orTrue(v *bool) *bool {
	out := v == nil || *v
	return &out
}

func storedMembers(in []Member) []Member {
	out := nilIfEmpty(slices.Clone(in))
	for i := range out {
		out[i].ID = NormalizeMemberID(out[i].ID)
		out[i].Name = cutRunes(out[i].Name, MaxNameLen)
	}
	return out
}

// SettingsOf returns the settings part of a record.
func SettingsOf(b Binding) Settings {
	filter, closeOnCompleted := b.AssigneeFilter, b.CloseOnCompleted
	return Settings{
		ProjectID: b.ProjectID, ProjectName: b.ProjectName,
		BoardID: b.BoardID, BoardName: b.BoardName,
		Mapping:             slices.Clone(b.Mapping),
		EntryState:          b.EntryState,
		ImportRules:         slices.Clone(b.ImportRules),
		AssigneeFilter:      &filter,
		AssigneeMembers:     slices.Clone(b.AssigneeMembers),
		MemberNames:         slices.Clone(b.MemberNames),
		StatusMap:           slices.Clone(b.StatusMap),
		TagMap:              slices.Clone(b.TagMap),
		MarkCompletedOnDone: b.MarkCompletedOnDone,
		CloseOnCompleted:    &closeOnCompleted,
		CommentsFromWeeek:   b.CommentsFromWeeek,
		CommentsToWeeek:     b.CommentsToWeeek,
		CommentPrefix:       b.CommentPrefix,
		IntervalSeconds:     b.IntervalSeconds,
	}
}

func idValid(id int64) bool { return id >= 1 && id <= MaxID }

// addViolation appends one broken rule to a list.
type addViolation func(code, field, format string, args ...any)

func collect(vs *[]Violation) addViolation {
	return func(code, field, format string, args ...any) {
		*vs = append(*vs, Violation{Code: code, Field: field, Message: fmt.Sprintf(format, args...)})
	}
}

func indexed(list string, i int, field string) string {
	return list + "[" + strconv.Itoa(i) + "]." + field
}

// Validate is the first layer of the validation: the record on its own, no
// data from outside (the second layer — the project, members and tags of
// WEEEK, states of the native board, the token — is done by the operation that
// saves the settings before it calls the store). It expects the defaults
// applied. The violations come back as one list in a fixed order (key, project,
// interval, then the lists and the prefix), each with a code, the field and an
// explanation with the values that caused it.
func (s Settings) Validate(key string) error {
	var vs []Violation
	add := collect(&vs)
	if key == "" {
		add(ViolationTeamRequired, fTeamID, "the binding key is empty")
	}
	if !idValid(s.ProjectID) {
		add(ViolationProjectIDInvalid, fProjectID, "project id %d is not an integer from 1 to %d", s.ProjectID, MaxID)
	}
	if s.legacy() && !idValid(s.BoardID) {
		add(ViolationBoardIDInvalid, fBoardID, "board id %d is not an integer from 1 to %d", s.BoardID, MaxID)
	}
	if s.IntervalSeconds < MinIntervalSeconds {
		add(ViolationIntervalTooShort, fIntervalSeconds, "interval %d s is below the minimum of %d s", s.IntervalSeconds, MinIntervalSeconds)
	}
	if s.IntervalSeconds > MaxIntervalSeconds {
		add(ViolationIntervalTooLong, fIntervalSeconds, "interval %d s is above the maximum of %d s", s.IntervalSeconds, MaxIntervalSeconds)
	}
	validateMapping(s.Mapping, add)
	validateImportRules(s.ImportRules, add)
	validateMembers(s.AssigneeMembers, fAssigneeMembers, ViolationAssigneeMemberInvalid, ViolationAssigneeMemberDuplicated, add)
	validateMembers(s.MemberNames, fMemberNames, ViolationMemberNameInvalid, ViolationMemberNameDuplicated, add)
	validateStatusMap(s.StatusMap, add)
	validateTagMap(s.TagMap, add)
	if _, err := ParsePrefixTemplate(s.CommentPrefix); err != nil {
		add(ViolationCommentPrefixInvalid, fCommentPrefix, "%v", err)
	}
	return violationsError(vs)
}

// validateMapping checks the v1 map by column id.
func validateMapping(rows []MapRow, add addViolation) {
	stateAt := make(map[string]int, len(rows))
	columnAt := make(map[int64]int, len(rows))
	for i, row := range rows {
		if row.State == "" {
			add(ViolationMappingStateEmpty, indexed(fMapping, i, "state"), "the state of row %d is empty", i)
		} else if j, seen := stateAt[row.State]; seen {
			add(ViolationStateDuplicated, indexed(fMapping, i, "state"),
				"state %q is mapped twice: to column %d (row %d) and to column %d (row %d)",
				row.State, rows[j].ColumnID, j, row.ColumnID, i)
		} else {
			stateAt[row.State] = i
		}
		if !idValid(row.ColumnID) {
			add(ViolationMappingColumnInvalid, indexed(fMapping, i, "column_id"), "column id %d of row %d is not an integer from 1 to %d", row.ColumnID, i, MaxID)
		} else if j, seen := columnAt[row.ColumnID]; seen {
			add(ViolationColumnDuplicated, indexed(fMapping, i, "column_id"),
				"column %d is mapped twice: to state %q (row %d) and to state %q (row %d)",
				row.ColumnID, rows[j].State, j, row.State, i)
		} else {
			columnAt[row.ColumnID] = i
		}
	}
}

// validateImportRules: one column name (by its key) stands in one rule; one
// state may be the target of several.
func validateImportRules(rules []ImportRule, add addViolation) {
	at := make(map[string]int, len(rules))
	for i, r := range rules {
		if r.State == "" {
			add(ViolationImportRuleStateEmpty, indexed(fImportRules, i, "state"), "the state of rule %d is empty", i)
		}
		k := NameKey(r.ColumnName)
		if k == "" {
			add(ViolationImportRuleColumnEmpty, indexed(fImportRules, i, "column_name"), "the column name of rule %d is empty", i)
			continue
		}
		if j, seen := at[k]; seen {
			add(ViolationImportRuleColumnDuplicated, indexed(fImportRules, i, "column_name"),
				"one column name stands in two rules: %q into state %q (rule %d) and %q into state %q (rule %d)",
				rules[j].ColumnName, rules[j].State, j, r.ColumnName, r.State, i)
			continue
		}
		at[k] = i
	}
}

// validateStatusMap: the map is injective, a state and a column name (by its
// key) each stand in at most one row.
func validateStatusMap(rows []StatusRow, add addViolation) {
	stateAt := make(map[string]int, len(rows))
	columnAt := make(map[string]int, len(rows))
	for i, row := range rows {
		if row.State == "" {
			add(ViolationStatusMapStateEmpty, indexed(fStatusMap, i, "state"), "the state of row %d is empty", i)
		} else if j, seen := stateAt[row.State]; seen {
			add(ViolationStatusMapStateDuplicated, indexed(fStatusMap, i, "state"),
				"state %q is mapped twice: to column %q (row %d) and to column %q (row %d)",
				row.State, rows[j].ColumnName, j, row.ColumnName, i)
		} else {
			stateAt[row.State] = i
		}
		k := NameKey(row.ColumnName)
		if k == "" {
			add(ViolationStatusMapColumnEmpty, indexed(fStatusMap, i, "column_name"), "the column name of row %d is empty", i)
		} else if j, seen := columnAt[k]; seen {
			add(ViolationStatusMapColumnDuplicated, indexed(fStatusMap, i, "column_name"),
				"column %q is mapped twice: to state %q (row %d) and to state %q (row %d)",
				row.ColumnName, rows[j].State, j, row.State, i)
		} else {
			columnAt[k] = i
		}
	}
}

// validateTagMap: the map is injective on both sides. Labels are compared
// exactly.
func validateTagMap(rows []TagRow, add addViolation) {
	tagAt := make(map[int64]int, len(rows))
	labelAt := make(map[string]int, len(rows))
	for i, row := range rows {
		if !idValid(row.TagID) {
			add(ViolationTagMapTagInvalid, indexed(fTagMap, i, "tag_id"), "tag id %d of row %d is not an integer from 1 to %d", row.TagID, i, MaxID)
		} else if j, seen := tagAt[row.TagID]; seen {
			add(ViolationTagMapTagDuplicated, indexed(fTagMap, i, "tag_id"),
				"tag %d is mapped twice: to label %q (row %d) and to label %q (row %d)",
				row.TagID, rows[j].Label, j, row.Label, i)
		} else {
			tagAt[row.TagID] = i
		}
		label := strings.TrimSpace(row.Label)
		if label == "" {
			add(ViolationTagMapLabelEmpty, indexed(fTagMap, i, "label"), "the label of row %d is empty", i)
		} else if j, seen := labelAt[label]; seen {
			add(ViolationTagMapLabelDuplicated, indexed(fTagMap, i, "label"),
				"label %q is mapped twice: to tag %d (row %d) and to tag %d (row %d)",
				label, rows[j].TagID, j, row.TagID, i)
		} else {
			labelAt[label] = i
		}
	}
}

// validateMembers: identifiers are non-empty and unique in their stored form.
func validateMembers(list []Member, field, invalidCode, duplicatedCode string, add addViolation) {
	at := make(map[string]int, len(list))
	for i, m := range list {
		id := NormalizeMemberID(m.ID)
		if id == "" {
			add(invalidCode, indexed(field, i, "id"), "the identifier of element %d is empty", i)
		} else if j, seen := at[id]; seen {
			add(duplicatedCode, indexed(field, i, "id"), "identifier %q stands twice (elements %d and %d)", id, j, i)
		} else {
			at[id] = i
		}
	}
}

// CheckInvariants verifies a record as it sits in storage: the invariants of
// data-model.md that a stored record can break. Unlike Validate it applies no
// defaults (a stored interval of 0 is a broken record). The file store uses it
// on every record it loads; a record that fails makes the whole file
// unreadable.
func (b Binding) CheckInvariants() error {
	s := SettingsOf(b)
	if err := s.Validate(b.TeamID); err != nil {
		return err
	}
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	if b.legacy() && b.EntryState == "" {
		add("the entry state is empty")
	}
	if b.SuspendedReason != "" && !b.takesReason(b.SuspendedReason) {
		add("suspended_reason %q is not a reason of this record", b.SuspendedReason)
	}
	if b.SuspendedReason != "" && !b.Enabled {
		add("a disabled binding is suspended")
	}
	if b.SuspendedReason != "" && b.SuspendedAt.IsZero() {
		add("suspended_reason without suspended_at")
	}
	if b.SuspendedReason == "" && !b.SuspendedAt.IsZero() {
		add("suspended_at without suspended_reason")
	}
	if b.SyncLeaseUntil.IsZero() != (b.SyncLeaseOwner == "") {
		add("sync_lease_until and sync_lease_owner are not both set or both absent")
	}
	if b.FailureStreak < 0 {
		add("failure_streak is negative")
	}
	if b.CommentsFromWeeek == b.CommentsFromWeeekSince.IsZero() {
		add("comments_from_weeek_since is present exactly while comments_from_weeek is true")
	}
	if b.CommentsToWeeek == b.CommentsToWeeekSince.IsZero() {
		add("comments_to_weeek_since is present exactly while comments_to_weeek is true")
	}
	if lp := b.LastPass; lp != nil {
		if (lp.Outcome == OutcomePartial) != (len(lp.Failures) > 0) {
			add("last_pass carries failures exactly when its outcome is %q", OutcomePartial)
		}
		if lp.CommentCursor != 0 && !idValid(lp.CommentCursor) {
			add("comment_cursor %d is not an integer from 1 to %d", lp.CommentCursor, MaxID)
		}
		for i, f := range lp.Failures {
			if f.TaskID != 0 && !idValid(f.TaskID) {
				add("the task id of failure %d is not an integer from 1 to %d", i, MaxID)
			}
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("binding %q breaks its invariants: %s", b.TeamID, strings.Join(problems, "; "))
}

// cutRunes cuts s to at most n characters (runes), never in the middle of a
// character.
func cutRunes(s string, n int) string {
	if len(s) <= n { // fewer bytes than the limit: fewer characters too
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
