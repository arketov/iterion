package binding

import (
	"fmt"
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
// lease and the address (project and board) the claim returned. A suspension
// and a result are accepted only while both still hold.
type PassRef struct {
	Owner     string
	ProjectID int64
	BoardID   int64
}

// Names is the refreshed cache of the names a pass read: the project, the
// board and the columns by id. Only the columns that are still in the map get
// a name; states and column ids of the rows never change.
type Names struct {
	ProjectName string
	BoardName   string
	Columns     map[int64]string
}

// Result is what a pass writes at its end. LastPass is always replaced whole.
// The streak grows on an `error` outcome and is zeroed on `ok`; the last error
// is replaced on `error` (when Error is set) and kept on `ok`; the retry pause
// is replaced by RetryNotBefore, a zero value erases it.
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
	touchedSettings = []string{fProjectID, fProjectName, fBoardID, fBoardName, fMapping, fEntryState, fIntervalSeconds, fUpdatedAt}
	touchedHistory  = []string{fLastPass, fLastError, fFailureStreak, fRetryNotBefore, fUnconfirmed, fDegraded, fLastSyncedAt}
	touchedResume   = []string{fSuspendedReason, fSuspendedAt, fFailureStreak, fRetryNotBefore, fUnconfirmed, fLastSyncedAt, fUpdatedAt}
	touchedEnable   = append([]string{fEnabled}, touchedResume...)
	touchedClaim    = []string{fLastSyncedAt, fSyncLeaseUntil, fSyncLeaseOwner}
	touchedSuspend  = []string{fSuspendedReason, fSuspendedAt}
	// What a result always writes; the blocks it may leave alone (last_error,
	// unconfirmed, degraded, the names and the map) are added only when the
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
	b := Binding{
		TeamID:    key,
		ProjectID: s.ProjectID, ProjectName: s.ProjectName,
		BoardID: s.BoardID, BoardName: s.BoardName,
		Mapping:         s.Mapping,
		EntryState:      s.EntryState,
		IntervalSeconds: s.IntervalSeconds,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	b.normalize()
	return b, nil
}

// applySettings replaces the operator's settings whole (data-model.md,
// "Создание и правка настроек"). It returns the names of the fields it wrote.
//
// A change of the project or of the board starts the history of the new board
// from scratch: the result, the error, the streak, the pause, the unconfirmed
// writes and the degradation are erased and the watermark becomes "never", so
// the first pass on the new board does not wait for an interval. The flag
// `enabled`, the suspension and the lease stay. Without a change of the
// address the degradation survives only for the rows that stayed in the map
// with the same state and column, and for the entry state if it is unchanged.
func (b *Binding) applySettings(s Settings, now time.Time) ([]string, error) {
	s = s.WithDefaults()
	if err := s.Validate(b.TeamID); err != nil {
		return nil, err
	}
	addressChanged := s.ProjectID != b.ProjectID || s.BoardID != b.BoardID
	entryChanged := s.EntryState != b.EntryState
	touched := append([]string(nil), touchedSettings...)

	b.ProjectID, b.ProjectName = s.ProjectID, s.ProjectName
	b.BoardID, b.BoardName = s.BoardID, s.BoardName
	b.Mapping = s.Mapping
	b.EntryState = s.EntryState
	b.IntervalSeconds = s.IntervalSeconds
	b.UpdatedAt = Norm(now)

	if addressChanged {
		b.LastPass, b.LastError, b.Unconfirmed, b.Degraded = nil, nil, nil, nil
		b.FailureStreak = 0
		b.RetryNotBefore = time.Time{}
		b.LastSyncedAt = time.Time{}
		touched = append(touched, touchedHistory...)
	} else if b.Degraded != nil {
		kept := &Degraded{}
		for _, row := range b.Degraded.Rows {
			if mapsRow(b.Mapping, row.State, row.ColumnID) {
				kept.Rows = append(kept.Rows, row)
			}
		}
		if !entryChanged && b.Degraded.Entry != nil {
			e := *b.Degraded.Entry
			kept.Entry = &e
		}
		if kept.Empty() {
			kept = nil
		}
		b.Degraded = kept
		touched = append(touched, fDegraded)
	}
	b.normalize()
	return touched, nil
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
// lease runs for LeaseTTL from it and the owner is recorded. A lost claim
// changes nothing — in particular a live lease does not move the watermark:
// the pass that runs stays its owner. `seen` and `at` are normalized by the
// caller.
func (b *Binding) claim(seen, at time.Time, owner string) ([]string, bool) {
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
	b.LastSyncedAt = at
	b.SyncLeaseUntil = at.Add(LeaseTTL)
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

// suspend puts the suspension on an enabled binding that is not suspended yet;
// the first reason stays. applied reports whether it took effect.
func (b *Binding) suspend(reason SuspendedReason, at time.Time) (touched []string, applied bool) {
	if !b.Enabled || b.Suspended() {
		return nil, false
	}
	b.SuspendedReason = reason
	b.SuspendedAt = Norm(at)
	return touchedSuspend, true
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
	if err := r.validate(); err != nil {
		return nil, err
	}
	touched := append([]string(nil), touchedResult...)
	lp := r.LastPass
	b.LastPass = &lp
	if lp.Outcome == OutcomeError {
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
		b.Degraded = r.Degraded.Value.clone()
		touched = append(touched, fDegraded)
	}
	if n := r.Names; n != nil {
		b.ProjectName = cutRunes(n.ProjectName, MaxNameLen)
		b.BoardName = cutRunes(n.BoardName, MaxNameLen)
		touched = append(touched, fProjectName, fBoardName)
		if len(b.Mapping) > 0 {
			rows := append([]MapRow(nil), b.Mapping...)
			for i := range rows {
				if name, ok := n.Columns[rows[i].ColumnID]; ok {
					rows[i].ColumnName = cutRunes(name, MaxNameLen)
				}
			}
			b.Mapping = rows
			touched = append(touched, fMapping)
		}
	}
	b.normalize()
	return touched, nil
}

// validate checks the structure of a result: the values the specification
// bounds. Text that is only a display cache is cut, never refused.
func (r Result) validate() error {
	var vs []Violation
	add := func(code, field, format string, args ...any) {
		vs = append(vs, Violation{Code: code, Field: field, Message: fmt.Sprintf(format, args...)})
	}
	lp := r.LastPass
	if lp.Outcome != OutcomeOK && lp.Outcome != OutcomeError {
		add(ViolationResultInvalid, "last_pass.outcome", "outcome %q is neither %q nor %q", lp.Outcome, OutcomeOK, OutcomeError)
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
		d := r.Degraded.Value
		for i, row := range d.Rows {
			f := fmt.Sprintf("degraded.rows[%d]", i)
			if row.State == "" {
				add(ViolationDegradedInvalid, f+".state", "the state is empty")
			}
			if !idValid(row.ColumnID) {
				add(ViolationDegradedInvalid, f+".column_id", "column id %d is not an integer from 1 to %d", row.ColumnID, MaxID)
			}
			if row.Reason != DegradedColumnMissing && row.Reason != DegradedStateMissing {
				add(ViolationDegradedInvalid, f+".reason", "reason %q is neither %q nor %q", row.Reason, DegradedColumnMissing, DegradedStateMissing)
			}
			if row.Affected < 0 {
				add(ViolationDegradedInvalid, f+".affected", "affected is %d, it cannot be negative", row.Affected)
			}
		}
		if d.Entry != nil && d.Entry.Reason != DegradedStateMissing {
			add(ViolationDegradedInvalid, "degraded.entry.reason", "reason %q is not %q", d.Entry.Reason, DegradedStateMissing)
		}
	}
	return violationsError(vs)
}

// checkReason rejects a suspension reason outside the three.
func checkReason(r SuspendedReason) error {
	if r.Valid() {
		return nil
	}
	return violationsError([]Violation{{
		Code: ViolationReasonInvalid, Field: fSuspendedReason,
		Message: fmt.Sprintf("suspended reason %q is not one of %q, %q, %q", r, SuspendedToken, SuspendedBoardUnavailable, SuspendedWriteUnconfirmed),
	}})
}

// checkOwner rejects an empty lease owner (the replica invents a non-empty
// one per pass).
func checkOwner(owner string) error {
	if owner != "" {
		return nil
	}
	return violationsError([]Violation{{Code: ViolationOwnerRequired, Field: fSyncLeaseOwner, Message: "the lease owner is empty"}})
}
