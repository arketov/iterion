package native

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// MaxBoardLinkID is the largest identifier a board link carries: the
// largest integer a JSON number holds without losing precision (2^53-1),
// the bound every integration-side identifier shares.
const MaxBoardLinkID int64 = 9007199254740991

// MaxBoardLinkKindLen is the longest board link kind.
const MaxBoardLinkKindLen = 32

// BoardLink is the optional "external board link" of a card: the one place
// an integration with an external task board records which task of which
// board the card mirrors, together with the values the two sides last
// agreed on (the state, the column, the labels and the comments carried
// across). It is generic — the shared code never reads or compares Kind —
// and it is not Issue.External, which belongs to the forges (one per card,
// replaced whole, read by the PR/CI panel and the forge sync).
//
// Only an integration writes it: the REST create and patch bodies do not
// declare it, so a client can neither set, change nor clear it; reads
// return it. It lives and dies with the card and rides in the card's
// document on both stores (BSON keys are the lowercased field names:
// issue.boardlink.{kind,boardid,taskid,columnid,parenttaskid,blockerplaced,
// labelbase,commentpairs,…}).
// Absence (nil, or a key that is missing or null) means "no link".
type BoardLink struct {
	// Kind names the integration that wrote the link: 1-32 characters from
	// a-z, 0-9, '_' and '-'. The integration chooses the value.
	Kind string `json:"kind"`
	// BoardID is the task's own board: the external board the agreed values
	// belong to. The integration changes it when the task leaves that board;
	// only Kind and TaskID name the link's task for good.
	BoardID int64 `json:"board_id"`
	// TaskID is the external task's numeric identifier.
	TaskID int64 `json:"task_id"`
	// State is the native state last agreed with the external side.
	State string `json:"state"`
	// ColumnID is the external column last agreed on; 0 means the task was
	// on the board without a column.
	ColumnID int64 `json:"column_id,omitempty" bson:",omitempty"`
	// Completed is the completion flag last agreed on; absent means false.
	Completed bool `json:"completed,omitempty" bson:",omitempty"`
	// Conflict is the last move the integration could not apply; nil means
	// no refusal.
	Conflict *BoardLinkConflict `json:"conflict,omitempty" bson:",omitempty"`
	// ParentTaskID is the external task's parent at the time the card was
	// created; 0 means none.
	ParentTaskID int64 `json:"parent_task_id,omitempty" bson:",omitempty"`
	// BlockerPlaced reports that the parent's blocker was placed; absent
	// means false.
	BlockerPlaced bool `json:"blocker_placed,omitempty" bson:",omitempty"`
	// LabelBase is the base of the label reconciliation: the pairs of a card
	// label and the external tag it stands for that both sides last agreed
	// were present. A set — order carries nothing; absent means empty.
	LabelBase []BoardLinkLabel `json:"label_base,omitempty" bson:",omitempty"`
	// CommentPairs ties the card's comments to the external task's comments,
	// the carries still in flight included. A set — order carries nothing;
	// absent means nothing was carried.
	CommentPairs []BoardLinkComment `json:"comment_pairs,omitempty" bson:",omitempty"`
}

// BoardLinkLabel is one pair of the label base. The pair, not the label
// alone, is the key: a label mapped to another tag has no base yet.
type BoardLinkLabel struct {
	// Label is the card label, without edge spaces.
	Label string `json:"label"`
	// ExternalKey is the integration's key of the tag, an opaque string.
	ExternalKey string `json:"external_key"`
}

// BoardLinkComment is one carried comment. With both ids it is a pair; with
// one it is a carry still in flight, and the present id names the side the
// comment comes from.
type BoardLinkComment struct {
	// CardCommentID is the Comment.ID on the card; empty while the external
	// comment is not written to the card yet.
	CardCommentID string `json:"card_comment_id,omitempty" bson:",omitempty"`
	// ExternalID is the external comment's id, an opaque string; empty while
	// the card's comment is not written to the external side yet.
	ExternalID string `json:"external_id,omitempty" bson:",omitempty"`
	// Fingerprint is the integration's fingerprint of the carried text.
	Fingerprint string `json:"fingerprint"`
}

// BoardLinkConflict is a move the integration refused to apply, kept on the
// card so the operator reads it where they made the gesture.
type BoardLinkConflict struct {
	// From is the card's state; To the state the external position would
	// have carried the card to.
	From string `json:"from"`
	To   string `json:"to"`
	// ColumnID is the external column the task sits in; 0 means none.
	ColumnID int64 `json:"column_id,omitempty" bson:",omitempty"`
	// Reason is the refusal's text.
	Reason string `json:"reason,omitempty"`
	// At is when the refusal was first noticed. A refusal equal in the
	// other fields keeps the first At (see BoardLink.Equal).
	At time.Time `json:"at,omitempty"`
}

// Clone returns a deep copy, or nil.
func (c *BoardLinkConflict) Clone() *BoardLinkConflict {
	if c == nil {
		return nil
	}
	out := *c
	return &out
}

// Equal reports whether two refusals describe the same fact. At is the
// first-observation stamp and is deliberately not compared.
func (c *BoardLinkConflict) Equal(o *BoardLinkConflict) bool {
	if c == nil || o == nil {
		return c == o
	}
	return c.From == o.From && c.To == o.To && c.ColumnID == o.ColumnID && c.Reason == o.Reason
}

// Clone returns a deep copy (the nested conflict and both lists included),
// or nil.
func (l *BoardLink) Clone() *BoardLink {
	if l == nil {
		return nil
	}
	out := *l
	out.Conflict = l.Conflict.Clone()
	out.LabelBase = slices.Clone(l.LabelBase)
	out.CommentPairs = slices.Clone(l.CommentPairs)
	return &out
}

// Equal reports whether two links carry the same information: every field
// except Conflict.At, with LabelBase and CommentPairs compared as sets (an
// absent list equals an empty one). It is what a writer-side no-op check uses: a card
// updated with a link equal to the stored one is not rewritten, its
// UpdatedAt does not move and no event is emitted — otherwise every
// periodic pass would rewrite the card and re-fire every label-matching
// subscription on `card.updated`.
func (l *BoardLink) Equal(o *BoardLink) bool {
	if l == nil || o == nil {
		return l == o
	}
	return l.Kind == o.Kind && l.BoardID == o.BoardID && l.TaskID == o.TaskID &&
		l.State == o.State && l.ColumnID == o.ColumnID && l.Completed == o.Completed &&
		l.ParentTaskID == o.ParentTaskID && l.BlockerPlaced == o.BlockerPlaced &&
		l.Conflict.Equal(o.Conflict) &&
		sameElements(l.LabelBase, o.LabelBase) && sameElements(l.CommentPairs, o.CommentPairs)
}

// sameElements reports whether a and b hold the same elements the same number
// of times, in any order.
func sameElements[T comparable](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	count := make(map[T]int, len(a))
	for _, x := range a {
		count[x]++
	}
	for _, x := range b {
		if count[x] == 0 {
			return false
		}
		count[x]--
	}
	return true
}

// Validate is the write-time check both stores apply, identically: kind
// matches its rule, the identifiers are in range, state is non-empty, and the
// two lists are well formed (see validateLabelBase, validateCommentPairs).
func (l *BoardLink) Validate() error {
	if l == nil {
		return nil
	}
	if n := len(l.Kind); n == 0 || n > MaxBoardLinkKindLen {
		return fmt.Errorf("issue: board_link.kind must be 1-%d characters from a-z, 0-9, '_' and '-' (got %d)", MaxBoardLinkKindLen, n)
	}
	for i := 0; i < len(l.Kind); i++ {
		c := l.Kind[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return fmt.Errorf("issue: board_link.kind %q must use only a-z, 0-9, '_' and '-'", l.Kind)
	}
	if !validBoardLinkID(l.BoardID) {
		return fmt.Errorf("issue: board_link.board_id %d must be an integer from 1 to %d", l.BoardID, MaxBoardLinkID)
	}
	if !validBoardLinkID(l.TaskID) {
		return fmt.Errorf("issue: board_link.task_id %d must be an integer from 1 to %d", l.TaskID, MaxBoardLinkID)
	}
	if l.ColumnID != 0 && !validBoardLinkID(l.ColumnID) {
		return fmt.Errorf("issue: board_link.column_id %d must be absent or an integer from 1 to %d", l.ColumnID, MaxBoardLinkID)
	}
	if l.ParentTaskID != 0 && !validBoardLinkID(l.ParentTaskID) {
		return fmt.Errorf("issue: board_link.parent_task_id %d must be absent or an integer from 1 to %d", l.ParentTaskID, MaxBoardLinkID)
	}
	if l.State == "" {
		return fmt.Errorf("issue: board_link.state required")
	}
	if err := validateLabelBase(l.LabelBase); err != nil {
		return err
	}
	return validateCommentPairs(l.CommentPairs)
}

// validateLabelBase: every pair has a label without edge spaces and an
// external key, and no pair repeats.
func validateLabelBase(base []BoardLinkLabel) error {
	seen := make(map[BoardLinkLabel]bool, len(base))
	for i, p := range base {
		if p.Label == "" || strings.TrimSpace(p.Label) != p.Label {
			return fmt.Errorf("issue: board_link.label_base[%d].label %q must be non-empty without leading or trailing spaces", i, p.Label)
		}
		if p.ExternalKey == "" {
			return fmt.Errorf("issue: board_link.label_base[%d].external_key required", i)
		}
		if seen[p] {
			return fmt.Errorf("issue: board_link.label_base[%d] repeats the pair %q / %q", i, p.Label, p.ExternalKey)
		}
		seen[p] = true
	}
	return nil
}

// validateCommentPairs: every entry has a fingerprint and at least one id,
// and no card comment or external comment appears twice.
func validateCommentPairs(entries []BoardLinkComment) error {
	card := make(map[string]bool, len(entries))
	external := make(map[string]bool, len(entries))
	for i, e := range entries {
		if e.CardCommentID == "" && e.ExternalID == "" {
			return fmt.Errorf("issue: board_link.comment_pairs[%d] needs card_comment_id or external_id", i)
		}
		if e.Fingerprint == "" {
			return fmt.Errorf("issue: board_link.comment_pairs[%d].fingerprint required", i)
		}
		if e.CardCommentID != "" {
			if card[e.CardCommentID] {
				return fmt.Errorf("issue: board_link.comment_pairs[%d] repeats card_comment_id %q", i, e.CardCommentID)
			}
			card[e.CardCommentID] = true
		}
		if e.ExternalID != "" {
			if external[e.ExternalID] {
				return fmt.Errorf("issue: board_link.comment_pairs[%d] repeats external_id %q", i, e.ExternalID)
			}
			external[e.ExternalID] = true
		}
	}
	return nil
}

func validBoardLinkID(id int64) bool { return id >= 1 && id <= MaxBoardLinkID }
