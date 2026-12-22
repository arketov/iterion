package ops

import (
	"context"
	"errors"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
)

// linkKind is the kind of the link the integration writes on a card
// (reconcile.LinkKind; a test holds the two equal).
const linkKind = "weeek"

// The values of `health` (contracts.md, "Показание и приостановка").
const (
	HealthDisabled  = "disabled"
	HealthSuspended = "suspended"
	HealthWaiting   = "waiting"
	HealthPassError = "pass_error"
	// HealthPartial: the last pass is `partial`; its list says what failed.
	HealthPartial = "partial"
	HealthOK      = "ok"
)

// The wire types of the state document are named with the prefix of the
// integration because the OpenAPI components are one namespace for the whole
// server: a bare State or Settings would collide with another family's.

// WeeekState is the state document of the binding: the answer of R1, R2, R6,
// R7, R8 and R9. It is a projection of the binding record and of the token
// record, not an entity (contracts.md, "Документ состояния").
type WeeekState struct {
	// TokenSet is the existence of the token record; null: the secret store
	// did not answer. The API shows nothing else about the token.
	TokenSet *bool `json:"token_set" openapi:"required"`
	// Binding is null when the team has no binding.
	Binding *WeeekBinding `json:"binding" openapi:"required"`
}

// WeeekBinding is the binding of the state document: the settings under the
// keys of the record, without its caches and its owner fields, and the state of
// the sync. The lists of the settings are always there, empty included.
type WeeekBinding struct {
	ProjectID           int64             `json:"project_id"`
	ProjectName         string            `json:"project_name,omitempty"`
	ImportRules         []WeeekImportRule `json:"import_rules"`
	AssigneeFilter      bool              `json:"assignee_filter"`
	AssigneeMembers     []WeeekAssignee   `json:"assignee_members"`
	StatusMap           []WeeekStatusRow  `json:"status_map"`
	TagMap              []WeeekTagRow     `json:"tag_map"`
	MarkCompletedOnDone bool              `json:"mark_completed_on_done"`
	CloseOnCompleted    bool              `json:"close_on_completed"`
	CommentsFromWeeek   bool              `json:"comments_from_weeek"`
	CommentsToWeeek     bool              `json:"comments_to_weeek"`
	// CommentsFromWeeekSince and CommentsToWeeekSince are the moments the
	// directions were switched on; absent while a direction is off.
	CommentsFromWeeekSince string `json:"comments_from_weeek_since,omitempty"`
	CommentsToWeeekSince   string `json:"comments_to_weeek_since,omitempty"`
	CommentPrefix          string `json:"comment_prefix,omitempty"`
	IntervalSeconds        int    `json:"interval_seconds"`
	Enabled                bool   `json:"enabled"`
	// Health is one of disabled, suspended, waiting, pass_error, partial and ok.
	Health string `json:"health"`
	// Suspended is present when Health is suspended.
	Suspended *WeeekSuspension `json:"suspended,omitempty"`
	// RetryNotBefore is the end of the retry pause, while it lasts.
	RetryNotBefore string            `json:"retry_not_before,omitempty"`
	FailureStreak  int               `json:"failure_streak"`
	LastPass       *WeeekPass        `json:"last_pass,omitempty"`
	LastError      *WeeekError       `json:"last_error,omitempty"`
	Unconfirmed    *WeeekUnconfirmed `json:"unconfirmed,omitempty"`
	Degraded       *WeeekDegraded    `json:"degraded,omitempty"`
	// CardsWithConflict is the number of cards of the board whose link carries
	// a refused move; null: the board did not answer.
	CardsWithConflict *int   `json:"cards_with_conflict" openapi:"required"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
}

// WeeekImportRule is one import rule: tasks in a column of this name enter the
// native board in this state.
type WeeekImportRule struct {
	ColumnName string `json:"column_name"`
	State      string `json:"state"`
}

// WeeekAssignee is one chosen participant. Name is absent when the server
// knows none.
type WeeekAssignee struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// WeeekStatusRow is one row of the map "native state ↔ name of a WEEEK
// column".
type WeeekStatusRow struct {
	State      string `json:"state"`
	ColumnName string `json:"column_name"`
}

// WeeekTagRow is one row of the map "WEEEK tag ↔ native label".
type WeeekTagRow struct {
	TagID    int64  `json:"tag_id"`
	TagTitle string `json:"tag_title,omitempty"`
	Label    string `json:"label"`
}

// WeeekSuspension is the suspension of the binding.
type WeeekSuspension struct {
	// Reason is token, project_unavailable, write_unconfirmed or, on a v1
	// record, board_unavailable.
	Reason string `json:"reason"`
	Since  string `json:"since,omitempty"`
}

// WeeekPass is the result of the last pass. Outcome is ok, partial or error.
type WeeekPass struct {
	StartedAt    string               `json:"started_at"`
	FinishedAt   string               `json:"finished_at"`
	Outcome      string               `json:"outcome"`
	Counters     WeeekCounters        `json:"counters"`
	BlockerSkips *WeeekBlockerSkipSet `json:"blocker_skips,omitempty"`
	// Failures is what did not work in a partial or failed pass.
	Failures []WeeekFailure `json:"failures,omitempty"`
	// CommentCursor is how far the reading of the comments got, for a pass
	// that did not get through all of them.
	CommentCursor int64 `json:"comment_cursor,omitempty"`
}

// WeeekFailure is one line of the list of what did not work: a board, a task,
// an operation.
type WeeekFailure struct {
	Kind       string `json:"kind"`
	Operation  string `json:"operation"`
	Class      string `json:"class"`
	Message    string `json:"message"`
	TaskID     int64  `json:"task_id,omitempty"`
	BoardTitle string `json:"board_title,omitempty"`
}

// WeeekCounters are the six counters of one pass.
type WeeekCounters struct {
	Created    int `json:"created"`
	Moved      int `json:"moved"`
	ForcedDone int `json:"forced_done"`
	Conflicts  int `json:"conflicts"`
	Refused    int `json:"refused"`
	Errors     int `json:"errors"`
}

// WeeekBlockerSkipSet is the readout of the blocker links a pass did not place.
type WeeekBlockerSkipSet struct {
	Total int                   `json:"total"`
	Items []WeeekBlockerSkipRow `json:"items,omitempty"`
}

// WeeekBlockerSkipRow is one skipped link.
type WeeekBlockerSkipRow struct {
	TaskID       int64  `json:"task_id"`
	ParentTaskID int64  `json:"parent_task_id"`
	Reason       string `json:"reason"`
}

// WeeekError is the last error of a pass: the class of the closed list, an
// English message without the token, the instant.
type WeeekError struct {
	Class   string `json:"class"`
	Message string `json:"message"`
	At      string `json:"at"`
}

// WeeekUnconfirmed is the unconfirmed write: only the number of passes it stayed
// unconfirmed (the key of the write is opaque and stays out).
type WeeekUnconfirmed struct {
	Streak int `json:"streak"`
}

// WeeekDegraded is the degradation of the rows of the two lists and the moves
// a pass skipped.
type WeeekDegraded struct {
	Rows  []WeeekDegradedRow  `json:"rows,omitempty"`
	Skips []WeeekDegradedSkip `json:"skips,omitempty"`
}

// WeeekDegradedRow is one degraded row. List is import_rules or status_map.
type WeeekDegradedRow struct {
	List       string `json:"list"`
	State      string `json:"state"`
	ColumnName string `json:"column_name"`
	Reason     string `json:"reason"`
	Affected   int    `json:"affected"`
	Since      string `json:"since,omitempty"`
}

// WeeekDegradedSkip is one task whose status was not carried to WEEEK.
type WeeekDegradedSkip struct {
	TaskID     int64  `json:"task_id"`
	BoardTitle string `json:"board_title"`
	ColumnName string `json:"column_name"`
	Reason     string `json:"reason"`
}

// stamp renders an instant the way the contract says: RFC 3339 in UTC with the
// precision of a millisecond. The zero time is the empty string.
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// HealthOf is the readout of the health of a binding, from the fields of the
// record alone (architecture.md, "Показания"): the first condition that holds,
// top to bottom. The degradation is not a health, and a pass the deadline cut
// without a failure is `ok`.
func HealthOf(b binding.Binding) string {
	switch {
	case !b.Enabled:
		return HealthDisabled
	case b.Suspended():
		return HealthSuspended
	case b.LastSyncedAt.IsZero() || b.LastPass == nil:
		return HealthWaiting
	case b.FailureStreak > 0:
		return HealthPassError
	case b.LastPass.Outcome == binding.OutcomePartial:
		return HealthPartial
	}
	return HealthOK
}

// view projects the record into the document. now decides whether the retry
// pause is still running.
func view(b binding.Binding, now time.Time, conflicts *int) *WeeekBinding {
	v := &WeeekBinding{
		ProjectID: b.ProjectID, ProjectName: b.ProjectName,
		ImportRules:            make([]WeeekImportRule, 0, len(b.ImportRules)),
		AssigneeFilter:         b.AssigneeFilter,
		AssigneeMembers:        make([]WeeekAssignee, 0, len(b.AssigneeMembers)),
		StatusMap:              make([]WeeekStatusRow, 0, len(b.StatusMap)),
		TagMap:                 make([]WeeekTagRow, 0, len(b.TagMap)),
		MarkCompletedOnDone:    b.MarkCompletedOnDone,
		CloseOnCompleted:       b.CloseOnCompleted,
		CommentsFromWeeek:      b.CommentsFromWeeek,
		CommentsToWeeek:        b.CommentsToWeeek,
		CommentsFromWeeekSince: stamp(b.CommentsFromWeeekSince),
		CommentsToWeeekSince:   stamp(b.CommentsToWeeekSince),
		CommentPrefix:          b.CommentPrefix,
		IntervalSeconds:        b.IntervalSeconds,
		Enabled:                b.Enabled,
		Health:                 HealthOf(b),
		FailureStreak:          b.FailureStreak,
		CardsWithConflict:      conflicts,
		CreatedAt:              stamp(b.CreatedAt),
		UpdatedAt:              stamp(b.UpdatedAt),
	}
	for _, r := range b.ImportRules {
		v.ImportRules = append(v.ImportRules, WeeekImportRule{ColumnName: r.ColumnName, State: r.State})
	}
	for _, m := range b.AssigneeMembers {
		v.AssigneeMembers = append(v.AssigneeMembers, WeeekAssignee{ID: m.ID, Name: m.Name})
	}
	for _, r := range b.StatusMap {
		v.StatusMap = append(v.StatusMap, WeeekStatusRow{State: r.State, ColumnName: r.ColumnName})
	}
	for _, r := range b.TagMap {
		v.TagMap = append(v.TagMap, WeeekTagRow{TagID: r.TagID, TagTitle: r.TagTitle, Label: r.Label})
	}
	if b.Suspended() {
		v.Suspended = &WeeekSuspension{Reason: string(b.SuspendedReason), Since: stamp(b.SuspendedAt)}
	}
	if !b.RetryNotBefore.IsZero() && b.RetryNotBefore.After(now) {
		v.RetryNotBefore = stamp(b.RetryNotBefore)
	}
	if lp := b.LastPass; lp != nil {
		p := &WeeekPass{
			StartedAt: stamp(lp.StartedAt), FinishedAt: stamp(lp.FinishedAt), Outcome: string(lp.Outcome),
			Counters: WeeekCounters{
				Created: lp.Counters.Created, Moved: lp.Counters.Moved, ForcedDone: lp.Counters.ForcedDone,
				Conflicts: lp.Counters.Conflicts, Refused: lp.Counters.Refused, Errors: lp.Counters.Errors,
			},
		}
		if bs := lp.BlockerSkips; bs != nil {
			set := &WeeekBlockerSkipSet{Total: bs.Total}
			for _, it := range bs.Items {
				set.Items = append(set.Items, WeeekBlockerSkipRow{TaskID: it.TaskID, ParentTaskID: it.ParentTaskID, Reason: it.Reason})
			}
			p.BlockerSkips = set
		}
		for _, f := range lp.Failures {
			p.Failures = append(p.Failures, WeeekFailure{
				Kind: string(f.Kind), Operation: string(f.Operation), Class: f.Class, Message: f.Message,
				TaskID: f.TaskID, BoardTitle: f.BoardTitle,
			})
		}
		p.CommentCursor = lp.CommentCursor
		v.LastPass = p
	}
	if le := b.LastError; le != nil {
		v.LastError = &WeeekError{Class: le.Class, Message: le.Message, At: stamp(le.At)}
	}
	if u := b.Unconfirmed; u != nil {
		v.Unconfirmed = &WeeekUnconfirmed{Streak: u.Streak}
	}
	if d := b.CurrentDegraded(); !d.Empty() {
		out := &WeeekDegraded{}
		for _, r := range d.Rows {
			out.Rows = append(out.Rows, WeeekDegradedRow{
				List: string(r.List), State: r.State, ColumnName: r.ColumnName, Reason: string(r.Reason),
				Affected: r.Affected, Since: stamp(r.Since),
			})
		}
		for _, sk := range d.Skips {
			out.Skips = append(out.Skips, WeeekDegradedSkip{
				TaskID: sk.TaskID, BoardTitle: sk.BoardTitle, ColumnName: sk.ColumnName, Reason: string(sk.Reason),
			})
		}
		v.Degraded = out
	}
	return v
}

// State reads the state document of the key (R1). A missing binding is not an
// error: the document says binding null. The secret store and the native board
// never fail the read: their failure is a null in the field they own.
func (o *Ops) State(ctx context.Context, key string) (WeeekState, error) {
	ctx, cancel := o.scope(ctx, key, false)
	defer cancel()
	b, err := o.d.Bindings.Get(ctx, key)
	switch {
	case err == nil:
		return o.document(ctx, key, &b), nil
	case errors.Is(err, binding.ErrNotFound):
		return o.document(ctx, key, nil), nil
	}
	return WeeekState{}, err
}

// document builds the state document around a record (or the absence of one).
func (o *Ops) document(ctx context.Context, key string, b *binding.Binding) WeeekState {
	doc := WeeekState{TokenSet: o.tokenSet(ctx, key)}
	if b != nil {
		doc.Binding = view(*b, o.d.Now(), o.cardsWithConflict(key))
	}
	return doc
}

// tokenSet is the existence of the token record, nil when the secret store
// does not answer.
func (o *Ops) tokenSet(ctx context.Context, key string) *bool {
	tm, err := o.tokens(key)
	if err != nil {
		return nil
	}
	set, err := tm.IsSet(ctx)
	if err != nil {
		return nil
	}
	return &set
}

// cardsWithConflict counts the cards of the board whose link of the
// integration carries a refused move ("Подсчёт карточек с отказом"), whatever
// board of the project the task is on; nil when the native board did not
// answer. It is computed at every read: the refusal is visible for as long as
// it stands on the card.
func (o *Ops) cardsWithConflict(key string) *int {
	board := o.board(key)
	if board == nil {
		return nil
	}
	cards, err := board.List(native.ListFilter{})
	if err != nil {
		return nil
	}
	n := 0
	for _, c := range cards {
		if l := c.BoardLink; l != nil && l.Kind == linkKind && l.Conflict != nil {
			n++
		}
	}
	return &n
}
