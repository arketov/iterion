// Package binding is the persistent state of the WEEEK board sync: the
// binding record (one per team, locally one under the key "local"), the rules
// that validate and transition it, the Store interface the sync worker and the
// operator operations use, and the two implementations of that interface — an
// in-memory store that may mirror itself into a file (the local mode) and a
// Mongo store (the cloud).
//
// The record, its invariants and the store operations are specified in
// docs/features/weeek-sync-v2/spec/data-model.md. Both implementations run
// the SAME rules (rules.go) and the same first-layer validation
// (validate.go); the contract suite in the tests runs one set of checks on
// the memory store, the file store and Mongo.
//
// The record names one WEEEK project and addresses its columns by name: the
// import rules and the status map carry column names, never column ids.
//
// The package never touches the WEEEK token: the record holds no token, part
// of it, reference to it or token-check data, and no operation reads the
// token's record (invariant 7).
package binding

import (
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Limits and defaults of the record (data-model.md, "Поля" and "Инварианты").
const (
	// MaxID is the largest accepted identifier: 2^53−1, the largest integer a
	// JSON number carries without loss (the same bound as the API client's).
	MaxID int64 = 9007199254740991

	// DefaultIntervalSeconds replaces an interval of 0 ("not set") on write.
	DefaultIntervalSeconds = 120
	// MinIntervalSeconds is the lower bound of the polling interval (ФТ-12).
	MinIntervalSeconds = 60
	// MaxIntervalSeconds (ten years) only keeps the time arithmetic from
	// overflowing; it is not a policy.
	MaxIntervalSeconds = 315360000

	// LeaseTTL is the default lifetime of the pass lease; the caller of a claim
	// may ask for another one. There is no renewal: the release at the end of
	// a pass is the normal path and the expiry only serves a replica that died
	// mid-pass.
	LeaseTTL = 5 * time.Minute

	MaxNameLen           = 200 // project, board, tag and participant names (a display cache)
	MaxErrorClassLen     = 64
	MaxErrorMessageLen   = 500
	MaxUnconfirmedKeyLen = 256
	MaxBlockerSkipItems  = 20
	MaxOperationLen      = 64 // the operation of a failure of a partial pass
)

// LocalKey is the binding key of the local mode.
const LocalKey = "local"

// Suspended is the value of the `suspended_reason` field (data-model.md,
// "Перечни значений"): `token`, `project_unavailable` or `write_unconfirmed`.
type SuspendedReason string

const (
	SuspendedToken              SuspendedReason = "token"
	SuspendedProjectUnavailable SuspendedReason = "project_unavailable"
	SuspendedWriteUnconfirmed   SuspendedReason = "write_unconfirmed"
)

// Valid reports whether r is one of the reasons.
func (r SuspendedReason) Valid() bool {
	switch r {
	case SuspendedToken, SuspendedProjectUnavailable, SuspendedWriteUnconfirmed:
		return true
	}
	return false
}

// Outcome is the outcome of a pass.
type Outcome string

const (
	OutcomeOK    Outcome = "ok"
	OutcomeError Outcome = "error"
	// OutcomePartial: the pass ran to its end but some boards, tasks or
	// comments were not processed; the failure list says which.
	OutcomePartial Outcome = "partial"
)

// DegradedReason says what a degraded row lacks.
type DegradedReason string

const (
	DegradedColumnMissing DegradedReason = "column_missing"
	DegradedStateMissing  DegradedReason = "state_missing"
)

// DegradedList names the list of the settings a degraded row belongs to.
type DegradedList string

const (
	ListImportRules DegradedList = "import_rules"
	ListStatusMap   DegradedList = "status_map"
)

// SkipReason says why a move of a task was skipped.
type SkipReason string

const (
	// SkipColumnAbsent: the task's own board has no column of that name.
	SkipColumnAbsent SkipReason = "column_absent"
	// SkipColumnAmbiguous: it has two or more.
	SkipColumnAmbiguous SkipReason = "column_ambiguous"
)

// FailureKind says what a pass failed to do.
type FailureKind string

const (
	FailureBoard      FailureKind = "board"      // a board was not read
	FailureTask       FailureKind = "task"       // a write for a task failed
	FailureComments   FailureKind = "comments"   // the comments of a task failed
	FailureCapability FailureKind = "capability" // a capability gate is closed
	FailureResource   FailureKind = "resource"   // a resource of the snapshot (tags)
)

// Valid reports whether k is one of the kinds.
func (k FailureKind) Valid() bool {
	switch k {
	case FailureBoard, FailureTask, FailureComments, FailureCapability, FailureResource:
		return true
	}
	return false
}

// ImportRule is one row of the import rules: a WEEEK column name and the native
// state its tasks are imported into. The order of the rows is the operator's.
type ImportRule struct {
	ColumnName string `json:"column_name" bson:"column_name"`
	State      string `json:"state" bson:"state"`
}

// Member is a participant of the workspace: the identifier (trimmed,
// lower-cased) and a cache of the name.
type Member struct {
	ID   string `json:"id" bson:"id"`
	Name string `json:"name,omitempty" bson:"name,omitempty"`
}

// StatusRow is one row of the "native state ↔ WEEEK column name" map. The map
// is injective in both directions.
type StatusRow struct {
	State      string `json:"state" bson:"state"`
	ColumnName string `json:"column_name" bson:"column_name"`
}

// TagRow is one row of the "WEEEK tag ↔ native label" map. The tag is known by
// its identifier; the title is a cache for display.
type TagRow struct {
	TagID    int64  `json:"tag_id" bson:"tag_id"`
	TagTitle string `json:"tag_title,omitempty" bson:"tag_title,omitempty"`
	Label    string `json:"label" bson:"label"`
}

// Counters are the six counters of one pass: the result of the last pass, not
// an accumulation.
type Counters struct {
	Created    int `json:"created" bson:"created"`
	Moved      int `json:"moved" bson:"moved"`
	ForcedDone int `json:"forced_done" bson:"forced_done"`
	Conflicts  int `json:"conflicts" bson:"conflicts"`
	Refused    int `json:"refused" bson:"refused"`
	Errors     int `json:"errors" bson:"errors"`
}

// BlockerSkip is one "subtask blocks its parent" link the pass did not place
// (task-import.md, "Цикл и показ пропуска").
type BlockerSkip struct {
	TaskID       int64  `json:"task_id" bson:"task_id"`
	ParentTaskID int64  `json:"parent_task_id" bson:"parent_task_id"`
	Reason       string `json:"reason" bson:"reason"`
}

// BlockerSkips is the optional readout of skipped blocker links of one pass.
type BlockerSkips struct {
	Total int           `json:"total" bson:"total"`
	Items []BlockerSkip `json:"items,omitempty" bson:"items,omitempty"`
}

// Failure is one item of the failure list of a partial pass. The list is kept
// whole: no limit on its length.
type Failure struct {
	Kind      FailureKind `json:"kind" bson:"kind"`
	Operation string      `json:"operation" bson:"operation"`
	Class     string      `json:"class" bson:"class"`
	Message   string      `json:"message" bson:"message"`
	// TaskID is set for the kinds `task` and `comments`, and for no other.
	TaskID int64 `json:"task_id,omitempty" bson:"task_id,omitempty"`
	// BoardTitle is set for the kind `board`, and for no other.
	BoardTitle string `json:"board_title,omitempty" bson:"board_title,omitempty"`
}

// LastPass is the result of the last pass; every pass replaces it whole.
type LastPass struct {
	StartedAt    time.Time     `json:"started_at" bson:"started_at"`
	FinishedAt   time.Time     `json:"finished_at" bson:"finished_at"`
	Outcome      Outcome       `json:"outcome" bson:"outcome"`
	Counters     Counters      `json:"counters" bson:"counters"`
	BlockerSkips *BlockerSkips `json:"blocker_skips,omitempty" bson:"blocker_skips,omitempty"`
	// Failures is present exactly when the outcome is `partial`.
	Failures []Failure `json:"failures,omitempty" bson:"failures,omitempty"`
	// CommentCursor is the id of the first task of the comment walk that was
	// not processed whole when the step stopped; absent means "from the start".
	CommentCursor int64 `json:"comment_cursor,omitempty" bson:"comment_cursor,omitempty"`
}

// LastError is the last error of a pass. A successful pass does not clear it;
// the reader decides whether it is "current" by `failure_streak`.
type LastError struct {
	Class   string    `json:"class" bson:"class"`
	Message string    `json:"message" bson:"message"`
	At      time.Time `json:"at" bson:"at"`
}

// Unconfirmed is the unconfirmed-write counter: the key of "the same write"
// and the number of consecutive passes it stayed unconfirmed (ФТ-18).
type Unconfirmed struct {
	Key    string `json:"key" bson:"key"`
	Streak int    `json:"streak" bson:"streak"`
}

// DegradedRow is one degraded row of the import rules or of the status map,
// known by the list, the state and the column name.
type DegradedRow struct {
	List       DegradedList   `json:"list,omitempty" bson:"list,omitempty"`
	State      string         `json:"state" bson:"state"`
	Reason     DegradedReason `json:"reason" bson:"reason"`
	ColumnName string         `json:"column_name,omitempty" bson:"column_name,omitempty"`
	Affected   int            `json:"affected" bson:"affected"`
	Since      time.Time      `json:"since" bson:"since"`
}

// DegradedSkip is one move of a task that was skipped for want of a column.
type DegradedSkip struct {
	TaskID     int64      `json:"task_id" bson:"task_id"`
	BoardTitle string     `json:"board_title" bson:"board_title"`
	ColumnName string     `json:"column_name" bson:"column_name"`
	Reason     SkipReason `json:"reason" bson:"reason"`
}

// Degraded is the degradation level the pass recomputes from every fully read
// snapshot.
type Degraded struct {
	Rows  []DegradedRow  `json:"rows,omitempty" bson:"rows,omitempty"`
	Skips []DegradedSkip `json:"skips,omitempty" bson:"skips,omitempty"`
}

// Empty reports whether the readout says nothing.
func (d *Degraded) Empty() bool {
	return d == nil || (len(d.Rows) == 0 && len(d.Skips) == 0)
}

// Binding is the binding record. JSON and BSON names are the same; in Mongo
// the key lives in `_id`. Absence of an optional field and its empty value
// are one state, and the stores never write an empty optional value. The
// exception is the five logical settings: they are always stored, `false`
// included, so that a default of "true" is never lost by a save.
type Binding struct {
	TeamID      string `json:"team_id" bson:"_id"`
	ProjectID   int64  `json:"project_id" bson:"project_id"`
	ProjectName string `json:"project_name,omitempty" bson:"project_name,omitempty"`

	ImportRules         []ImportRule `json:"import_rules,omitempty" bson:"import_rules,omitempty"`
	AssigneeFilter      bool         `json:"assignee_filter" bson:"assignee_filter"`
	AssigneeMembers     []Member     `json:"assignee_members,omitempty" bson:"assignee_members,omitempty"`
	MemberNames         []Member     `json:"member_names,omitempty" bson:"member_names,omitempty"`
	StatusMap           []StatusRow  `json:"status_map,omitempty" bson:"status_map,omitempty"`
	TagMap              []TagRow     `json:"tag_map,omitempty" bson:"tag_map,omitempty"`
	MarkCompletedOnDone bool         `json:"mark_completed_on_done" bson:"mark_completed_on_done"`
	CloseOnCompleted    bool         `json:"close_on_completed" bson:"close_on_completed"`
	CommentsFromWeeek   bool         `json:"comments_from_weeek" bson:"comments_from_weeek"`
	CommentsToWeeek     bool         `json:"comments_to_weeek" bson:"comments_to_weeek"`
	CommentPrefix       string       `json:"comment_prefix,omitempty" bson:"comment_prefix,omitempty"`
	// The moments the two comment directions were turned on: the border of
	// "new". Set and erased by the store alone, present exactly while the flag
	// is true.
	CommentsFromWeeekSince time.Time `json:"comments_from_weeek_since,omitzero" bson:"comments_from_weeek_since,omitempty"`
	CommentsToWeeekSince   time.Time `json:"comments_to_weeek_since,omitzero" bson:"comments_to_weeek_since,omitempty"`

	IntervalSeconds int             `json:"interval_seconds" bson:"interval_seconds"`
	Enabled         bool            `json:"enabled" bson:"enabled"`
	SuspendedReason SuspendedReason `json:"suspended_reason,omitempty" bson:"suspended_reason,omitempty"`
	SuspendedAt     time.Time       `json:"suspended_at,omitzero" bson:"suspended_at,omitempty"`
	LastSyncedAt    time.Time       `json:"last_synced_at,omitzero" bson:"last_synced_at,omitempty"`
	SyncLeaseUntil  time.Time       `json:"sync_lease_until,omitzero" bson:"sync_lease_until,omitempty"`
	SyncLeaseOwner  string          `json:"sync_lease_owner,omitempty" bson:"sync_lease_owner,omitempty"`
	RetryNotBefore  time.Time       `json:"retry_not_before,omitzero" bson:"retry_not_before,omitempty"`
	FailureStreak   int             `json:"failure_streak" bson:"failure_streak"`
	LastPass        *LastPass       `json:"last_pass,omitempty" bson:"last_pass,omitempty"`
	LastError       *LastError      `json:"last_error,omitempty" bson:"last_error,omitempty"`
	Unconfirmed     *Unconfirmed    `json:"unconfirmed,omitempty" bson:"unconfirmed,omitempty"`
	Degraded        *Degraded       `json:"degraded,omitempty" bson:"degraded,omitempty"`
	CreatedAt       time.Time       `json:"created_at" bson:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at" bson:"updated_at"`
}

// NameKey is the comparison key of a WEEEK column name: the edge white space
// removed, then Unicode simple case folding (every letter is replaced by the
// smallest rune of its folding orbit). Inner spaces, punctuation and
// diacritics are significant. The record keeps the names as the operator typed
// them; only comparisons use the key.
func NameKey(name string) string {
	return strings.Map(func(r rune) rune {
		lowest := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < lowest {
				lowest = f
			}
		}
		return lowest
	}, strings.TrimSpace(name))
}

// NormalizeMemberID is the stored form of a participant identifier: the edges
// trimmed, lower-cased.
func NormalizeMemberID(id string) string { return strings.ToLower(strings.TrimSpace(id)) }

// Names of the record's fields (the JSON and BSON keys; the key is `_id` in
// Mongo).
const (
	fTeamID                 = "team_id"
	fProjectID              = "project_id"
	fProjectName            = "project_name"
	fImportRules            = "import_rules"
	fAssigneeFilter         = "assignee_filter"
	fAssigneeMembers        = "assignee_members"
	fMemberNames            = "member_names"
	fStatusMap              = "status_map"
	fTagMap                 = "tag_map"
	fMarkCompletedOnDone    = "mark_completed_on_done"
	fCloseOnCompleted       = "close_on_completed"
	fCommentsFromWeeek      = "comments_from_weeek"
	fCommentsToWeeek        = "comments_to_weeek"
	fCommentPrefix          = "comment_prefix"
	fCommentsFromWeeekSince = "comments_from_weeek_since"
	fCommentsToWeeekSince   = "comments_to_weeek_since"
	fIntervalSeconds        = "interval_seconds"
	fEnabled                = "enabled"
	fSuspendedReason        = "suspended_reason"
	fSuspendedAt            = "suspended_at"
	fLastSyncedAt           = "last_synced_at"
	fSyncLeaseUntil         = "sync_lease_until"
	fSyncLeaseOwner         = "sync_lease_owner"
	fRetryNotBefore         = "retry_not_before"
	fFailureStreak          = "failure_streak"
	fLastPass               = "last_pass"
	fLastError              = "last_error"
	fUnconfirmed            = "unconfirmed"
	fDegraded               = "degraded"
	fCreatedAt              = "created_at"
	fUpdatedAt              = "updated_at"
)

// FieldNames returns the names of the record's fields in the order of the
// struct, read from the JSON tags. The contract suite compares it with the
// list of the specification (no token, reference to it or workspace), and the
// file store uses it to tell a known field from one a future version added.
func FieldNames() []string {
	t := reflect.TypeOf(Binding{})
	out := make([]string, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		out = append(out, name)
	}
	return out
}

// Norm normalizes an instant the way every store keeps it: UTC with the
// precision of a millisecond (truncated down). A zero time stays zero. The
// truncation happens on write and on the comparison of the watermark, so a
// caller holding a nanosecond copy and one that read the value back get the
// same outcome of a claim — a BSON date has only milliseconds.
func Norm(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC().Truncate(time.Millisecond)
}

// Clone returns a deep copy: the stores return copies, so changing a returned
// record never changes the stored one.
func (b Binding) Clone() Binding {
	c := b
	c.ImportRules = slices.Clone(b.ImportRules)
	c.AssigneeMembers = slices.Clone(b.AssigneeMembers)
	c.MemberNames = slices.Clone(b.MemberNames)
	c.StatusMap = slices.Clone(b.StatusMap)
	c.TagMap = slices.Clone(b.TagMap)
	if b.LastPass != nil {
		lp := *b.LastPass
		lp.Failures = slices.Clone(b.LastPass.Failures)
		if b.LastPass.BlockerSkips != nil {
			bs := *b.LastPass.BlockerSkips
			bs.Items = append([]BlockerSkip(nil), b.LastPass.BlockerSkips.Items...)
			lp.BlockerSkips = &bs
		}
		c.LastPass = &lp
	}
	if b.LastError != nil {
		le := *b.LastError
		c.LastError = &le
	}
	if b.Unconfirmed != nil {
		u := *b.Unconfirmed
		c.Unconfirmed = &u
	}
	if b.Degraded != nil {
		c.Degraded = b.Degraded.clone()
	}
	return c
}

func (d *Degraded) clone() *Degraded {
	if d == nil {
		return nil
	}
	return &Degraded{Rows: slices.Clone(d.Rows), Skips: slices.Clone(d.Skips)}
}

// normalize puts every instant of the record into the stored form and drops
// empty optional groups, so the record a store returns is the record it holds.
func (b *Binding) normalize() {
	b.SuspendedAt = Norm(b.SuspendedAt)
	b.LastSyncedAt = Norm(b.LastSyncedAt)
	b.SyncLeaseUntil = Norm(b.SyncLeaseUntil)
	b.RetryNotBefore = Norm(b.RetryNotBefore)
	b.CreatedAt = Norm(b.CreatedAt)
	b.UpdatedAt = Norm(b.UpdatedAt)
	b.CommentsFromWeeekSince = Norm(b.CommentsFromWeeekSince)
	b.CommentsToWeeekSince = Norm(b.CommentsToWeeekSince)
	b.ImportRules = nilIfEmpty(b.ImportRules)
	b.AssigneeMembers = nilIfEmpty(b.AssigneeMembers)
	b.MemberNames = nilIfEmpty(b.MemberNames)
	b.StatusMap = nilIfEmpty(b.StatusMap)
	b.TagMap = nilIfEmpty(b.TagMap)
	if b.LastPass != nil {
		b.LastPass.Failures = nilIfEmpty(b.LastPass.Failures)
		b.LastPass.StartedAt = Norm(b.LastPass.StartedAt)
		b.LastPass.FinishedAt = Norm(b.LastPass.FinishedAt)
		if b.LastPass.BlockerSkips != nil && len(b.LastPass.BlockerSkips.Items) == 0 {
			b.LastPass.BlockerSkips.Items = nil
		}
	}
	if b.LastError != nil {
		b.LastError.At = Norm(b.LastError.At)
	}
	if b.Degraded != nil {
		if b.Degraded.Empty() {
			b.Degraded = nil
		} else {
			b.Degraded.Rows = nilIfEmpty(b.Degraded.Rows)
			b.Degraded.Skips = nilIfEmpty(b.Degraded.Skips)
			for i := range b.Degraded.Rows {
				b.Degraded.Rows[i].Since = Norm(b.Degraded.Rows[i].Since)
			}
		}
	}
}

// nilIfEmpty makes "no list" and "an empty list" one state.
func nilIfEmpty[T any](s []T) []T {
	if len(s) == 0 {
		return nil
	}
	return s
}

// Suspended reports whether the system has suspended the binding.
func (b Binding) Suspended() bool { return b.SuspendedReason != "" }

// Interval returns the polling interval.
func (b Binding) Interval() time.Duration {
	return time.Duration(b.IntervalSeconds) * time.Second
}

// Due reports whether the binding is due at now: enabled, not suspended, the
// retry pause (if any) over, and the interval since the watermark over (a
// binding that never passed is due). A live lease is NOT considered: the
// final decision is the claim's, and the interval is checked by the scan, not
// by the claim.
func (b Binding) Due(now time.Time) bool {
	if !b.Enabled || b.Suspended() {
		return false
	}
	return !b.dueSince().After(Norm(now))
}

// dueSince is the instant from which the binding is overdue: the later of the
// end of the interval and the end of the retry pause. A binding that never
// passed has the zero time as the end of its interval, so it sorts first.
func (b Binding) dueSince() time.Time {
	since := time.Time{}
	if !b.LastSyncedAt.IsZero() {
		since = b.LastSyncedAt.Add(b.Interval())
	}
	if b.RetryNotBefore.After(since) {
		since = b.RetryNotBefore
	}
	return since
}
