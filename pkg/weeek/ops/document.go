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

// WeeekBinding is the binding of the state document.
type WeeekBinding struct {
	ProjectID       int64         `json:"project_id"`
	ProjectName     string        `json:"project_name,omitempty"`
	BoardID         int64         `json:"board_id"`
	BoardName       string        `json:"board_name,omitempty"`
	Mapping         []WeeekMapRow `json:"mapping"`
	EntryState      string        `json:"entry_state"`
	IntervalSeconds int           `json:"interval_seconds"`
	Enabled         bool          `json:"enabled"`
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

// WeeekMapRow is one row of the map "native state ↔ WEEEK column".
type WeeekMapRow struct {
	State      string `json:"state"`
	ColumnID   int64  `json:"column_id"`
	ColumnName string `json:"column_name,omitempty"`
}

// WeeekSuspension is the suspension of the binding.
type WeeekSuspension struct {
	// Reason is token, project_unavailable, write_unconfirmed or, on a v1
	// record, board_unavailable.
	Reason string `json:"reason"`
	Since  string `json:"since,omitempty"`
}

// WeeekPass is the result of the last pass.
type WeeekPass struct {
	StartedAt    string               `json:"started_at"`
	FinishedAt   string               `json:"finished_at"`
	Outcome      string               `json:"outcome"`
	Counters     WeeekCounters        `json:"counters"`
	BlockerSkips *WeeekBlockerSkipSet `json:"blocker_skips,omitempty"`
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

// WeeekDegraded is the degradation of the map rows and of the entry state.
type WeeekDegraded struct {
	Rows  []WeeekDegradedRow  `json:"rows,omitempty"`
	Entry *WeeekDegradedEntry `json:"entry,omitempty"`
}

// WeeekDegradedRow is one degraded row of the map.
type WeeekDegradedRow struct {
	State      string `json:"state"`
	ColumnID   int64  `json:"column_id"`
	Reason     string `json:"reason"`
	ColumnName string `json:"column_name,omitempty"`
	Affected   int    `json:"affected"`
	Since      string `json:"since,omitempty"`
}

// WeeekDegradedEntry says the entry state is not on the native board.
type WeeekDegradedEntry struct {
	Reason string `json:"reason"`
	Since  string `json:"since,omitempty"`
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
		BoardID: b.BoardID, BoardName: b.BoardName,
		Mapping:           make([]WeeekMapRow, 0, len(b.Mapping)),
		EntryState:        b.EntryState,
		IntervalSeconds:   b.IntervalSeconds,
		Enabled:           b.Enabled,
		Health:            HealthOf(b),
		FailureStreak:     b.FailureStreak,
		CardsWithConflict: conflicts,
		CreatedAt:         stamp(b.CreatedAt),
		UpdatedAt:         stamp(b.UpdatedAt),
	}
	for _, r := range b.Mapping {
		v.Mapping = append(v.Mapping, WeeekMapRow{State: r.State, ColumnID: r.ColumnID, ColumnName: r.ColumnName})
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
		v.LastPass = p
	}
	if le := b.LastError; le != nil {
		v.LastError = &WeeekError{Class: le.Class, Message: le.Message, At: stamp(le.At)}
	}
	if u := b.Unconfirmed; u != nil {
		v.Unconfirmed = &WeeekUnconfirmed{Streak: u.Streak}
	}
	if d := b.Degraded; !d.Empty() {
		out := &WeeekDegraded{}
		for _, r := range d.Rows {
			out.Rows = append(out.Rows, WeeekDegradedRow{
				State: r.State, ColumnID: r.ColumnID, Reason: string(r.Reason), ColumnName: r.ColumnName,
				Affected: r.Affected, Since: stamp(r.Since),
			})
		}
		if d.Entry != nil {
			out.Entry = &WeeekDegradedEntry{Reason: string(d.Entry.Reason), Since: stamp(d.Entry.Since)}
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
		doc.Binding = view(*b, o.d.Now(), o.cardsWithConflict(key, *b))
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

// cardsWithConflict counts the cards of the board whose link of this binding
// carries a refused move ("Подсчёт карточек с отказом"); nil when the board
// did not answer. It is computed at every read: the refusal is visible for as
// long as it stands on the card.
func (o *Ops) cardsWithConflict(key string, b binding.Binding) *int {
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
		if l := c.BoardLink; l != nil && l.Kind == linkKind && l.BoardID == b.BoardID && l.Conflict != nil {
			n++
		}
	}
	return &n
}
