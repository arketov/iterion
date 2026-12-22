package binding

import (
	"fmt"
	"slices"
	"time"
)

// ChangeOp says what a result write does with a block of the record that has
// an optional value.
type ChangeOp int

const (
	// ChangeKeep leaves the block as it is. It is the zero value, so a
	// Change that was not filled in changes nothing.
	ChangeKeep ChangeOp = iota
	// ChangeClear erases the block.
	ChangeClear
	// ChangeReplace replaces the block whole with Value.
	ChangeReplace
)

// Change is "do not change", "erase" or "replace" for one block of a result.
type Change[T any] struct {
	Op    ChangeOp
	Value T
}

// Replace returns a Change that replaces the block with v.
func Replace[T any](v T) Change[T] { return Change[T]{Op: ChangeReplace, Value: v} }

// Clear returns a Change that erases the block.
func Clear[T any]() Change[T] { return Change[T]{Op: ChangeClear} }

// PassRef names the pass an operation of the pass belongs to: the owner of the
// lease and the address (the project) the claim returned. A suspension and a
// result are accepted only while both still hold.
type PassRef struct {
	Owner     string
	ProjectID int64
	// Deprecated: the board of a v1 record; 0 for a v2 record.
	BoardID int64
}

// Names is the refreshed cache of the names a pass read: the project and the
// tags by id. Only the tags that are still in the map get a title; tag ids,
// labels and every other list never change.
type Names struct {
	ProjectName string
	Tags        map[int64]string
	// Deprecated: v1 only; ignored on a v2 record.
	BoardName string
	// Deprecated: v1 only; the names of the columns of the v1 map.
	Columns map[int64]string
}

// Result is what a pass writes at its end. LastPass is always replaced whole.
// The streak grows on an `error` outcome and is zeroed on `ok` and `partial`;
// the last error is replaced on `error` (when Error is set) and kept otherwise;
// the retry pause is replaced by RetryNotBefore (a zero value erases it) and a
// `partial` outcome never sets one.
type Result struct {
	LastPass       LastPass
	Error          *LastError
	RetryNotBefore time.Time
	Unconfirmed    Change[Unconfirmed]
	Degraded       Change[Degraded]
	Names          *Names
}

// Sets of the fields an operation may write; the Mongo store writes exactly
// these and nothing else.
var (
	touchedSettings = []string{
		fProjectID, fProjectName, fBoardID, fBoardName, fMapping, fEntryState,
		fImportRules, fAssigneeFilter, fAssigneeMembers, fMemberNames, fStatusMap, fTagMap,
		fMarkCompletedOnDone, fCloseOnCompleted, fCommentsFromWeeek, fCommentsToWeeek, fCommentPrefix,
		fCommentsFromWeeekSince, fCommentsToWeeekSince, fIntervalSeconds, fUpdatedAt,
	}
	touchedHistory = []string{fLastPass, fLastError, fFailureStreak, fRetryNotBefore, fUnconfirmed, fDegraded, fLastSyncedAt}
	touchedResume  = []string{fSuspendedReason, fSuspendedAt, fFailureStreak, fRetryNotBefore, fUnconfirmed, fLastSyncedAt, fUpdatedAt}
	touchedEnable  = append([]string{fEnabled}, touchedResume...)
	touchedClaim   = []string{fLastSyncedAt, fSyncLeaseUntil, fSyncLeaseOwner}
	touchedSuspend = []string{fSuspendedReason, fSuspendedAt}
	// What a result always writes; the blocks it may leave alone (last_error,
	// unconfirmed, degraded, the names and the maps) are added only when the
	// result changes them, so a write never puts a stale value over a
	// concurrent edit or a concurrent clear.
	touchedResult  = []string{fLastPass, fFailureStreak, fRetryNotBefore}
	touchedRelease = []string{fSyncLeaseUntil, fSyncLeaseOwner}
)

// newBinding builds the record of a create: validated, defaults applied,
// disabled, with the creation and change time set.
func newBinding(key string, s Settings, now time.Time) (Binding, error) {
	s = s.WithDefaults()
	if err := s.Validate(key); err != nil {
		return Binding{}, err
	}
	now = Norm(now)
	b := Binding{TeamID: key, CreatedAt: now, UpdatedAt: now}
	b.putSettings(s, now)
	b.normalize()
	return b, nil
}

// putSettings writes the settings, defaults applied, into the record and
// stamps or erases the moments of the two comment directions: a flag that goes
// from false to true gets the moment `now`, one that stays true keeps its
// moment, one that becomes (or stays) false has none. A record being created
// counts as "false" before.
func (b *Binding) putSettings(s Settings, now time.Time) {
	b.CommentsFromWeeekSince = moment(b.CommentsFromWeeek, s.CommentsFromWeeek, b.CommentsFromWeeekSince, now)
	b.CommentsToWeeekSince = moment(b.CommentsToWeeek, s.CommentsToWeeek, b.CommentsToWeeekSince, now)

	b.ProjectID, b.ProjectName = s.ProjectID, s.ProjectName
	b.BoardID, b.BoardName = s.BoardID, s.BoardName
	b.Mapping = s.Mapping
	b.EntryState = s.EntryState
	b.ImportRules = s.ImportRules
	b.AssigneeFilter = *s.AssigneeFilter
	b.AssigneeMembers = s.AssigneeMembers
	b.MemberNames = s.MemberNames
	b.StatusMap = s.StatusMap
	b.TagMap = s.TagMap
	b.MarkCompletedOnDone = s.MarkCompletedOnDone
	b.CloseOnCompleted = *s.CloseOnCompleted
	b.CommentsFromWeeek = s.CommentsFromWeeek
	b.CommentsToWeeek = s.CommentsToWeeek
	b.CommentPrefix = s.CommentPrefix
	b.IntervalSeconds = s.IntervalSeconds
}

func moment(was, is bool, since, now time.Time) time.Time {
	switch {
	case !is:
		return time.Time{}
	case !was || since.IsZero():
		return Norm(now)
	}
	return since
}

// applySettings replaces the operator's settings whole (data-model.md,
// "Создание и правка настроек") and stamps or erases the moments of the
// comment directions. It returns the names of the fields it wrote.
//
// A change of the project (of the board, on a v1 record) starts the history of
// the new one from scratch: the result with its failures and comment cursor,
// the error, the streak, the pause, the unconfirmed writes and the degradation
// are erased and the watermark becomes "never", so the first pass does not
// wait for an interval. The flag `enabled`, the suspension, the lease and the
// moments stay. Without a change of the address the degradation survives only
// for what is still in the lists (see pruned).
func (b *Binding) applySettings(s Settings, now time.Time) ([]string, error) {
	s = s.WithDefaults()
	if err := s.Validate(b.TeamID); err != nil {
		return nil, err
	}
	addressChanged := s.ProjectID != b.ProjectID || s.BoardID != b.BoardID
	entryChanged := s.EntryState != b.EntryState
	touched := append([]string(nil), touchedSettings...)

	b.putSettings(s, now)
	b.UpdatedAt = Norm(now)

	if addressChanged {
		b.LastPass, b.LastError, b.Unconfirmed, b.Degraded = nil, nil, nil, nil
		b.FailureStreak = 0
		b.RetryNotBefore = time.Time{}
		b.LastSyncedAt = time.Time{}
		touched = append(touched, touchedHistory...)
	} else if b.Degraded != nil {
		b.Degraded = b.pruned(*b.Degraded, entryChanged)
		touched = append(touched, fDegraded)
	}
	b.normalize()
	return touched, nil
}

// CurrentDegraded is the degradation a reader shows: what is stored, without
// the rows and the skips the current lists no longer say (data-model.md,
// invariant 11 — they wait for the next pass to be recomputed). nil when
// nothing is left.
func (b Binding) CurrentDegraded() *Degraded {
	if b.Degraded == nil {
		return nil
	}
	return b.pruned(*b.Degraded, false)
}

// pruned keeps of a degradation what the lists of the record still say: a row
// whose list still has a row with the same state and column name (by its key),
// a skip whose column name is still in the status map, and, on a v1 record, a
// row whose state and column id are still in the v1 map and the entry state if
// it did not change. The rest waits to be recomputed by the next pass. nil when
// nothing is left.
func (b *Binding) pruned(d Degraded, entryChanged bool) *Degraded {
	kept := &Degraded{}
	for _, row := range d.Rows {
		var stays bool
		key := NameKey(row.ColumnName)
		switch row.List {
		case ListImportRules:
			stays = slices.ContainsFunc(b.ImportRules, func(r ImportRule) bool {
				return r.State == row.State && NameKey(r.ColumnName) == key
			})
		case ListStatusMap:
			stays = slices.ContainsFunc(b.StatusMap, func(r StatusRow) bool {
				return r.State == row.State && NameKey(r.ColumnName) == key
			})
		default:
			stays = mapsRow(b.Mapping, row.State, row.ColumnID)
		}
		if stays {
			kept.Rows = append(kept.Rows, row)
		}
	}
	for _, skip := range d.Skips {
		key := NameKey(skip.ColumnName)
		if slices.ContainsFunc(b.StatusMap, func(r StatusRow) bool { return NameKey(r.ColumnName) == key }) {
			kept.Skips = append(kept.Skips, skip)
		}
	}
	if !entryChanged && d.Entry != nil {
		e := *d.Entry
		kept.Entry = &e
	}
	if kept.Empty() {
		return nil
	}
	return kept
}

func mapsRow(m []MapRow, state string, column int64) bool {
	for _, r := range m {
		if r.State == state && r.ColumnID == column {
			return true
		}
	}
	return false
}

// clearFailureState erases the suspension, the streak, the pause and the
// unconfirmed writes; the result, the last error and the degradation stay.
func (b *Binding) clearFailureState() {
	b.SuspendedReason, b.SuspendedAt = "", time.Time{}
	b.FailureStreak = 0
	b.RetryNotBefore = time.Time{}
	b.Unconfirmed = nil
}

// resume clears the failure state and makes the watermark "never", which
// makes the binding due at once.
func (b *Binding) resume() {
	b.clearFailureState()
	b.LastSyncedAt = time.Time{}
}

// enable turns the binding on. Enabling a disabled or a suspended binding
// resumes it; enabling an enabled one changes nothing. It does not touch the
// lease. Returns the fields written (none when nothing changed).
func (b *Binding) enable(now time.Time) []string {
	if b.Enabled && !b.Suspended() {
		return nil
	}
	b.Enabled = true
	b.resume()
	b.UpdatedAt = Norm(now)
	return touchedEnable
}

// disable turns the binding off. The suspension, the streak, the pause and the
// unconfirmed writes are erased; the result, the last error and the
// degradation stay as history. Disabling a disabled binding changes nothing.
func (b *Binding) disable(now time.Time) []string {
	if !b.Enabled {
		return nil
	}
	b.Enabled = false
	b.clearFailureState()
	b.UpdatedAt = Norm(now)
	return touchedEnable
}

// clearSuspension lifts a suspension when its reason equals the given one. It
// does what enabling a suspended binding does but never turns a disabled one
// on (only an enabled binding can be suspended).
func (b *Binding) clearSuspension(reason SuspendedReason, now time.Time) []string {
	if !b.Enabled || b.SuspendedReason == "" || b.SuspendedReason != reason {
		return nil
	}
	b.resume()
	b.UpdatedAt = Norm(now)
	return touchedResume
}

// claim is the compare-and-set of a pass: it succeeds only when the binding is
// enabled and not suspended, the retry pause is over, the watermark equals the
// one the caller read (a read "never" equals an absent watermark) and no lease
// is alive. On success the watermark becomes the instant of the claim, the
// lease runs for `lease` from it (0 or less is LeaseTTL) and the owner is
// recorded. A lost claim changes nothing — in particular a live lease does not
// move the watermark: the pass that runs stays its owner. `seen` and `at` are
// normalized by the caller.
func (b *Binding) claim(seen, at time.Time, owner string, lease time.Duration) ([]string, bool) {
	if !b.Enabled || b.Suspended() {
		return nil, false
	}
	if !b.RetryNotBefore.IsZero() && b.RetryNotBefore.After(at) {
		return nil, false
	}
	if !b.LastSyncedAt.Equal(seen) {
		return nil, false
	}
	if !b.SyncLeaseUntil.IsZero() && b.SyncLeaseUntil.After(at) {
		return nil, false
	}
	if lease <= 0 {
		lease = LeaseTTL
	}
	b.LastSyncedAt = at
	b.SyncLeaseUntil = Norm(at.Add(lease))
	b.SyncLeaseOwner = owner
	return touchedClaim, true
}

// checkPass is the one atomic condition of the operations of a pass: the lease
// owner equals the recorded one and the address the pass holds equals the
// record's. The owner is checked first (a pass that lost its lease has no
// standing to be told anything about the board).
func (b *Binding) checkPass(p PassRef) error {
	if p.Owner == "" || b.SyncLeaseOwner != p.Owner {
		return ErrLeaseLost
	}
	if b.ProjectID != p.ProjectID || b.BoardID != p.BoardID {
		return ErrAddressChanged
	}
	return nil
}

// takesReason reports whether the record may be suspended for the reason: the
// v1 reason belongs to a v1 record only.
func (b *Binding) takesReason(r SuspendedReason) bool {
	return r.Valid() && (r != SuspendedBoardUnavailable || b.legacy())
}

// suspend puts the suspension on an enabled binding that is not suspended yet;
// the first reason stays. applied reports whether it took effect. A reason the
// record does not take is a violation.
func (b *Binding) suspend(reason SuspendedReason, at time.Time) (touched []string, applied bool, err error) {
	if !b.takesReason(reason) {
		return nil, false, reasonError(reason)
	}
	if !b.Enabled || b.Suspended() {
		return nil, false, nil
	}
	b.SuspendedReason = reason
	b.SuspendedAt = Norm(at)
	return touchedSuspend, true, nil
}

// release drops the lease if the caller owns it.
func (b *Binding) release(owner string) ([]string, error) {
	if owner == "" || b.SyncLeaseOwner != owner {
		return nil, ErrLeaseLost
	}
	b.SyncLeaseUntil, b.SyncLeaseOwner = time.Time{}, ""
	return touchedRelease, nil
}

// applyResult writes the result of a pass. It does not move `updated_at` and
// does not touch the settings, the flag, the suspension or the lease.
func (b *Binding) applyResult(r Result) ([]string, error) {
	if err := r.validate(b.legacy()); err != nil {
		return nil, err
	}
	touched := append([]string(nil), touchedResult...)
	b.LastPass = storedPass(r.LastPass)
	if r.LastPass.Outcome == OutcomeError {
		b.FailureStreak++
		if r.Error != nil {
			le := *r.Error
			le.Class = cutRunes(le.Class, MaxErrorClassLen)
			le.Message = cutRunes(le.Message, MaxErrorMessageLen)
			b.LastError = &le
			touched = append(touched, fLastError)
		}
	} else {
		b.FailureStreak = 0
	}
	b.RetryNotBefore = r.RetryNotBefore
	if r.LastPass.Outcome == OutcomePartial {
		// What failed is retried by the next pass at its usual interval.
		b.RetryNotBefore = time.Time{}
	}
	switch r.Unconfirmed.Op {
	case ChangeClear:
		b.Unconfirmed = nil
		touched = append(touched, fUnconfirmed)
	case ChangeReplace:
		u := r.Unconfirmed.Value
		u.Key = cutRunes(u.Key, MaxUnconfirmedKeyLen)
		b.Unconfirmed = &u
		touched = append(touched, fUnconfirmed)
	}
	switch r.Degraded.Op {
	case ChangeClear:
		b.Degraded = nil
		touched = append(touched, fDegraded)
	case ChangeReplace:
		d := r.Degraded.Value.clone()
		for i := range d.Skips {
			d.Skips[i].BoardTitle = cutRunes(d.Skips[i].BoardTitle, MaxNameLen)
		}
		b.Degraded = d
		touched = append(touched, fDegraded)
	}
	if r.Names != nil {
		touched = append(touched, b.applyNames(*r.Names)...)
	}
	b.normalize()
	return touched, nil
}

// storedPass copies the result of a pass with the texts of its failures cut to
// their limits; the caller's slices are left as they are.
func storedPass(in LastPass) *LastPass {
	lp := in
	lp.Failures = slices.Clone(in.Failures)
	for i := range lp.Failures {
		f := &lp.Failures[i]
		f.Operation = cutRunes(f.Operation, MaxOperationLen)
		f.Class = cutRunes(f.Class, MaxErrorClassLen)
		f.Message = cutRunes(f.Message, MaxErrorMessageLen)
		f.BoardTitle = cutRunes(f.BoardTitle, MaxNameLen)
	}
	return &lp
}

// applyNames refreshes the caches of names and returns the fields it wrote. A
// v1 record also takes the board name and the column names of its map.
func (b *Binding) applyNames(n Names) []string {
	b.ProjectName = cutRunes(n.ProjectName, MaxNameLen)
	touched := []string{fProjectName}
	if len(n.Tags) > 0 && len(b.TagMap) > 0 {
		rows := slices.Clone(b.TagMap)
		for i := range rows {
			if title, ok := n.Tags[rows[i].TagID]; ok {
				rows[i].TagTitle = cutRunes(title, MaxNameLen)
			}
		}
		b.TagMap = rows
		touched = append(touched, fTagMap)
	}
	if !b.legacy() {
		return touched
	}
	b.BoardName = cutRunes(n.BoardName, MaxNameLen)
	touched = append(touched, fBoardName)
	if len(b.Mapping) > 0 {
		rows := slices.Clone(b.Mapping)
		for i := range rows {
			if name, ok := n.Columns[rows[i].ColumnID]; ok {
				rows[i].ColumnName = cutRunes(name, MaxNameLen)
			}
		}
		b.Mapping = rows
		touched = append(touched, fMapping)
	}
	return touched
}

// validate checks the structure of a result: the values the specification
// bounds. Text that is only a display cache is cut, never refused. legacy says
// the record is a v1 one: only it takes a degraded row by column id and a
// degraded entry state.
func (r Result) validate(legacy bool) error {
	var vs []Violation
	add := collect(&vs)
	lp := r.LastPass
	switch lp.Outcome {
	case OutcomeOK, OutcomeError, OutcomePartial:
	default:
		add(ViolationResultInvalid, "last_pass.outcome", "outcome %q is not one of %q, %q, %q", lp.Outcome, OutcomeOK, OutcomePartial, OutcomeError)
	}
	c := lp.Counters
	for _, cv := range []struct {
		name string
		v    int
	}{
		{"created", c.Created}, {"moved", c.Moved}, {"forced_done", c.ForcedDone},
		{"conflicts", c.Conflicts}, {"refused", c.Refused}, {"errors", c.Errors},
	} {
		if cv.v < 0 {
			add(ViolationResultInvalid, "last_pass.counters."+cv.name, "counter %s is %d, it cannot be negative", cv.name, cv.v)
		}
	}
	if bs := lp.BlockerSkips; bs != nil {
		if bs.Total < 1 {
			add(ViolationResultInvalid, "last_pass.blocker_skips.total", "total is %d, it is at least 1", bs.Total)
		}
		if len(bs.Items) > MaxBlockerSkipItems {
			add(ViolationResultInvalid, "last_pass.blocker_skips.items", "%d items, at most %d", len(bs.Items), MaxBlockerSkipItems)
		}
	}
	if (lp.Outcome == OutcomePartial) != (len(lp.Failures) > 0) {
		add(ViolationResultInvalid, "last_pass.failures", "outcome %q with %d failures: a failure list comes with %q and with it only", lp.Outcome, len(lp.Failures), OutcomePartial)
	}
	validateFailures(lp.Failures, add)
	if lp.CommentCursor != 0 && !idValid(lp.CommentCursor) {
		add(ViolationResultInvalid, "last_pass.comment_cursor", "cursor %d is not an integer from 1 to %d", lp.CommentCursor, MaxID)
	}
	if r.Unconfirmed.Op == ChangeReplace {
		u := r.Unconfirmed.Value
		if u.Key == "" {
			add(ViolationResultInvalid, "unconfirmed.key", "the key is empty")
		}
		if u.Streak < 1 {
			add(ViolationResultInvalid, "unconfirmed.streak", "streak is %d, it is at least 1", u.Streak)
		}
	}
	if r.Degraded.Op == ChangeReplace {
		validateDegraded(r.Degraded.Value, legacy, add)
	}
	return violationsError(vs)
}

func validateFailures(list []Failure, add addViolation) {
	const name = "last_pass.failures"
	for i, f := range list {
		if !f.Kind.Valid() {
			add(ViolationResultInvalid, indexed(name, i, "kind"), "unknown kind %q", f.Kind)
		}
		for _, text := range []struct{ field, value string }{
			{"operation", f.Operation}, {"class", f.Class}, {"message", f.Message},
		} {
			if text.value == "" {
				add(ViolationResultInvalid, indexed(name, i, text.field), "the %s is empty", text.field)
			}
		}
		switch wantsTask := f.Kind == FailureTask || f.Kind == FailureComments; {
		case wantsTask && !idValid(f.TaskID):
			add(ViolationResultInvalid, indexed(name, i, "task_id"), "task id %d is not an integer from 1 to %d", f.TaskID, MaxID)
		case !wantsTask && f.TaskID != 0:
			add(ViolationResultInvalid, indexed(name, i, "task_id"), "the kind %q has no task", f.Kind)
		}
		switch wantsBoard := f.Kind == FailureBoard; {
		case wantsBoard && f.BoardTitle == "":
			add(ViolationResultInvalid, indexed(name, i, "board_title"), "the board title is empty")
		case !wantsBoard && f.BoardTitle != "":
			add(ViolationResultInvalid, indexed(name, i, "board_title"), "the kind %q has no board", f.Kind)
		}
	}
}

func validateDegraded(d Degraded, legacy bool, add addViolation) {
	for i, row := range d.Rows {
		field := func(name string) string { return indexed("degraded.rows", i, name) }
		if row.State == "" {
			add(ViolationDegradedInvalid, field("state"), "the state is empty")
		}
		switch {
		case row.List == "" && legacy:
			if !idValid(row.ColumnID) {
				add(ViolationDegradedInvalid, field("column_id"), "column id %d is not an integer from 1 to %d", row.ColumnID, MaxID)
			}
		case row.List == ListImportRules || row.List == ListStatusMap:
			if row.ColumnID != 0 {
				add(ViolationDegradedInvalid, field("column_id"), "a row of %s is known by its column name, it has no column id", row.List)
			}
			if NameKey(row.ColumnName) == "" {
				add(ViolationDegradedInvalid, field("column_name"), "the column name is empty")
			}
		default:
			add(ViolationDegradedInvalid, field("list"), "list %q is neither %q nor %q", row.List, ListImportRules, ListStatusMap)
		}
		if row.Reason != DegradedColumnMissing && row.Reason != DegradedStateMissing {
			add(ViolationDegradedInvalid, field("reason"), "reason %q is neither %q nor %q", row.Reason, DegradedColumnMissing, DegradedStateMissing)
		}
		if row.Affected < 0 {
			add(ViolationDegradedInvalid, field("affected"), "affected is %d, it cannot be negative", row.Affected)
		}
	}
	for i, skip := range d.Skips {
		field := func(name string) string { return indexed("degraded.skips", i, name) }
		if !idValid(skip.TaskID) {
			add(ViolationDegradedInvalid, field("task_id"), "task id %d is not an integer from 1 to %d", skip.TaskID, MaxID)
		}
		if NameKey(skip.ColumnName) == "" {
			add(ViolationDegradedInvalid, field("column_name"), "the column name is empty")
		}
		if skip.Reason != SkipColumnAbsent && skip.Reason != SkipColumnAmbiguous {
			add(ViolationDegradedInvalid, field("reason"), "reason %q is neither %q nor %q", skip.Reason, SkipColumnAbsent, SkipColumnAmbiguous)
		}
	}
	if d.Entry != nil {
		if !legacy {
			add(ViolationDegradedInvalid, "degraded.entry", "a binding without an entry state has no degraded entry state")
		} else if d.Entry.Reason != DegradedStateMissing {
			add(ViolationDegradedInvalid, "degraded.entry.reason", "reason %q is not %q", d.Entry.Reason, DegradedStateMissing)
		}
	}
}

// reasonError is the violation of a suspension reason the record does not take.
func reasonError(r SuspendedReason) error {
	return violationsError([]Violation{{
		Code: ViolationReasonInvalid, Field: fSuspendedReason,
		Message: fmt.Sprintf("suspended reason %q is not one of %q, %q, %q", r, SuspendedToken, SuspendedProjectUnavailable, SuspendedWriteUnconfirmed),
	}})
}

// checkReason rejects a suspension reason no record takes.
func checkReason(r SuspendedReason) error {
	if r.Valid() {
		return nil
	}
	return reasonError(r)
}

// checkOwner rejects an empty lease owner (the replica invents a non-empty
// one per pass).
func checkOwner(owner string) error {
	if owner != "" {
		return nil
	}
	return violationsError([]Violation{{Code: ViolationOwnerRequired, Field: fSyncLeaseOwner, Message: "the lease owner is empty"}})
}
