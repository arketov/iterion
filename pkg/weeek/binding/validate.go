package binding

import (
	"fmt"
	"strconv"
	"strings"
)

// Settings is the part of the record the operator owns and replaces whole:
// the address, the cache of the names, the map, the entry state and the
// interval. `enabled`, the suspension, the watermark, the lease and every
// readout of a pass are not in it.
type Settings struct {
	ProjectID       int64
	ProjectName     string
	BoardID         int64
	BoardName       string
	Mapping         []MapRow
	EntryState      string
	IntervalSeconds int
}

// WithDefaults applies the defaults the validation runs after: an interval of
// 0 ("not set") becomes 120 and an empty entry state becomes `inbox`. The
// cache of the names is cut to its limit here and is never a reason to
// refuse (data-model.md, "Что значит каждое поле").
func (s Settings) WithDefaults() Settings {
	if s.IntervalSeconds == 0 {
		s.IntervalSeconds = DefaultIntervalSeconds
	}
	if s.EntryState == "" {
		s.EntryState = DefaultEntryState
	}
	s.ProjectName = cutRunes(s.ProjectName, MaxNameLen)
	s.BoardName = cutRunes(s.BoardName, MaxNameLen)
	if len(s.Mapping) > 0 {
		rows := make([]MapRow, len(s.Mapping))
		copy(rows, s.Mapping)
		for i := range rows {
			rows[i].ColumnName = cutRunes(rows[i].ColumnName, MaxNameLen)
		}
		s.Mapping = rows
	} else {
		s.Mapping = nil
	}
	return s
}

// SettingsOf returns the settings part of a record.
func SettingsOf(b Binding) Settings {
	return Settings{
		ProjectID: b.ProjectID, ProjectName: b.ProjectName,
		BoardID: b.BoardID, BoardName: b.BoardName,
		Mapping:         append([]MapRow(nil), b.Mapping...),
		EntryState:      b.EntryState,
		IntervalSeconds: b.IntervalSeconds,
	}
}

func idValid(id int64) bool { return id >= 1 && id <= MaxID }

// Validate is the first layer of the validation: the record on its own, no
// data from outside (the second layer — columns of the WEEEK board, states of
// the native board, the token — is done by the operation that saves the
// settings before it calls the store). It expects the defaults applied. The
// violations come back as one list in a fixed order (key, project, board,
// interval, then the rows of the map), each with a code, the field and an
// explanation with the values that caused it.
func (s Settings) Validate(key string) error {
	var vs []Violation
	add := func(code, field, format string, args ...any) {
		vs = append(vs, Violation{Code: code, Field: field, Message: fmt.Sprintf(format, args...)})
	}
	if key == "" {
		add(ViolationTeamRequired, fTeamID, "the binding key is empty")
	}
	if !idValid(s.ProjectID) {
		add(ViolationProjectIDInvalid, fProjectID, "project id %d is not an integer from 1 to %d", s.ProjectID, MaxID)
	}
	if !idValid(s.BoardID) {
		add(ViolationBoardIDInvalid, fBoardID, "board id %d is not an integer from 1 to %d", s.BoardID, MaxID)
	}
	if s.IntervalSeconds < MinIntervalSeconds {
		add(ViolationIntervalTooShort, fIntervalSeconds, "interval %d s is below the minimum of %d s", s.IntervalSeconds, MinIntervalSeconds)
	}
	if s.IntervalSeconds > MaxIntervalSeconds {
		add(ViolationIntervalTooLong, fIntervalSeconds, "interval %d s is above the maximum of %d s", s.IntervalSeconds, MaxIntervalSeconds)
	}
	stateAt := make(map[string]int, len(s.Mapping))
	columnAt := make(map[int64]int, len(s.Mapping))
	for i, row := range s.Mapping {
		field := "mapping[" + strconv.Itoa(i) + "]"
		if row.State == "" {
			add(ViolationMappingStateEmpty, field+".state", "the state of row %d is empty", i)
		} else if j, seen := stateAt[row.State]; seen {
			add(ViolationStateDuplicated, field+".state",
				"state %q is mapped twice: to column %d (row %d) and to column %d (row %d)",
				row.State, s.Mapping[j].ColumnID, j, row.ColumnID, i)
		} else {
			stateAt[row.State] = i
		}
		if !idValid(row.ColumnID) {
			add(ViolationMappingColumnInvalid, field+".column_id", "column id %d of row %d is not an integer from 1 to %d", row.ColumnID, i, MaxID)
		} else if j, seen := columnAt[row.ColumnID]; seen {
			add(ViolationColumnDuplicated, field+".column_id",
				"column %d is mapped twice: to state %q (row %d) and to state %q (row %d)",
				row.ColumnID, s.Mapping[j].State, j, row.State, i)
		} else {
			columnAt[row.ColumnID] = i
		}
	}
	return violationsError(vs)
}

// CheckInvariants verifies a record as it sits in storage: the nine
// invariants of data-model.md that a stored record can break. Unlike Validate
// it applies no defaults (a stored interval of 0 is a broken record). The
// file store uses it on every record it loads; a record that fails makes the
// whole file unreadable.
func (b Binding) CheckInvariants() error {
	if err := (Settings{
		ProjectID: b.ProjectID, BoardID: b.BoardID, Mapping: b.Mapping,
		IntervalSeconds: b.IntervalSeconds,
	}).Validate(b.TeamID); err != nil {
		return err
	}
	var problems []string
	if b.EntryState == "" {
		problems = append(problems, "the entry state is empty")
	}
	if b.SuspendedReason != "" && !b.SuspendedReason.Valid() {
		problems = append(problems, fmt.Sprintf("suspended_reason %q is not one of the three reasons", b.SuspendedReason))
	}
	if b.SuspendedReason != "" && !b.Enabled {
		problems = append(problems, "a disabled binding is suspended")
	}
	if b.SuspendedReason != "" && b.SuspendedAt.IsZero() {
		problems = append(problems, "suspended_reason without suspended_at")
	}
	if b.SuspendedReason == "" && !b.SuspendedAt.IsZero() {
		problems = append(problems, "suspended_at without suspended_reason")
	}
	if b.SyncLeaseUntil.IsZero() != (b.SyncLeaseOwner == "") {
		problems = append(problems, "sync_lease_until and sync_lease_owner are not both set or both absent")
	}
	if b.FailureStreak < 0 {
		problems = append(problems, "failure_streak is negative")
	}
	if b.CreatedAt.IsZero() || b.UpdatedAt.IsZero() {
		problems = append(problems, "created_at or updated_at is missing")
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
