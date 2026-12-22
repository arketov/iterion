package weeektest

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// MemberSpec is a member of the workspace. The ID is kept as written: two
// members may share an identifier, also in another letter case.
type MemberSpec struct {
	ID         string
	FirstName  string
	LastName   string
	MiddleName string
	// Override replaces the raw JSON of a field of the answer (an empty value
	// deletes it).
	Override map[string]string
}

// TagSpec is a tag of the workspace; titles may repeat.
type TagSpec struct {
	ID       int64
	Title    string
	Override map[string]string
}

// CommentSpec is a comment of a task. The identifier is a number (ID) or a
// string (IDText, which wins when set); the author is a participant
// identifier; the time defaults to the server clock; Override makes a time
// that does not parse or leaves it out (`"createdAt": ""`).
type CommentSpec struct {
	ID       int64
	IDText   string
	AuthorID string
	Text     string
	// CreatedAt is the time of the comment (the server clock when zero at
	// creation).
	CreatedAt time.Time
	// ParentID is the parent comment, as JSON text (`12` or `"abc"`); empty
	// when none.
	ParentID string
	Override map[string]string
	// hidden: the comment exists but the read does not show it (the contract
	// variant "accepted, not shown").
	hidden bool
}

// ContractVariant is a mode of one of the three capabilities whose contract no
// live read has confirmed (testing spec, "Переключатель контракта"). The zero value is
// the correct contract.
type ContractVariant string

// The variants of the contract.
const (
	ContractOK ContractVariant = ""

	// Comments read.
	CommentsReadNoEndpoint ContractVariant = "comments-read-404"
	CommentsReadBadBody    ContractVariant = "comments-read-bad-body"
	CommentsReadHasMore    ContractVariant = "comments-read-has-more"

	// Comment creation.
	CommentsWriteNoEndpoint ContractVariant = "comments-write-405"
	CommentsWriteRejects    ContractVariant = "comments-write-422"
	CommentsWriteNoComment  ContractVariant = "comments-write-no-comment"
	CommentsWriteNotShown   ContractVariant = "comments-write-not-shown"
	CommentsWriteWrapped    ContractVariant = "comments-write-wrapped"

	// Tag set write.
	TagsWriteSideEffect ContractVariant = "tags-write-side-effect"
	TagsWriteNoChange   ContractVariant = "tags-write-no-change"
	TagsWriteNoEndpoint ContractVariant = "tags-write-405"
)

// VirtualClock is a controllable clock: a virtual delay moves it instead of
// waiting. It is shared by the server, the pass and the worker when a test
// needs an arithmetic of the deadline or the lease without waiting.
type VirtualClock struct {
	mu sync.Mutex
	t  time.Time
}

// NewVirtualClock returns a clock standing at start.
func NewVirtualClock(start time.Time) *VirtualClock { return &VirtualClock{t: start} }

// Now is the time on the clock.
func (v *VirtualClock) Now() time.Time {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.t
}

// Advance moves the clock forward by d.
func (v *VirtualClock) Advance(d time.Duration) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.t = v.t.Add(d)
}

// SetVirtualDelay switches the delay to virtual: instead of waiting, the
// server moves the clock by the delay of every request (the fixed delay and
// the delay of the firing rules); the clock also becomes the clock of the
// server. nil returns to the real delay.
func (w *World) SetVirtualDelay(v *VirtualClock) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.virtual = v
	if v != nil {
		w.clock = v.Now
	}
}

// SetContract sets the variant of the contract of a capability; it may be
// changed between the passes ("the contract is confirmed", "the contract
// broke").
func (w *World) SetContract(c client.Capability, v ContractVariant) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if v == ContractOK {
		delete(w.contracts, c)
		return
	}
	w.contracts[c] = v
}

// Mark puts a mark into the journal: the window of a pass is the entries
// between two marks. It returns the position (the number of entries so far).
func (w *World) Mark(label string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.marks[label] = len(w.log)
	return len(w.log)
}

// Window returns the entries between two marks (the entries made after the
// first mark and up to the second).
func (w *World) Window(from, to string) []Entry {
	w.mu.Lock()
	a, aok := w.marks[from]
	b, bok := w.marks[to]
	w.mu.Unlock()
	if !aok || !bok || a > b {
		return nil
	}
	return w.Log()[a:b]
}

// WindowCounts counts the entries of a window by kind, the way the client
// counts its requests.
func WindowCounts(entries []Entry) client.Counters { return countEntries(entries) }

// AddMember adds a member of the workspace.
func (w *World) AddMember(m MemberSpec) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.members = append(w.members, &m)
}

// AddTag adds a tag of the workspace.
func (w *World) AddTag(t TagSpec) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tags = append(w.tags, &t)
}

// SetTokenOwner sets the identifier the profile call returns for a token
// value; it may match no member.
func (w *World) SetTokenOwner(tokenValue, id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.owners[tokenValue] = id
}

// defaultOwner is the owner of a token with none set.
const defaultOwner = "00000000-0000-4000-8000-0000000000aa"

func (w *World) ownerLocked(tokenValue string) string {
	if id, ok := w.owners[tokenValue]; ok {
		return id
	}
	return defaultOwner
}

// AddComment adds a comment to a task and returns its identifier (the number
// the world gave, or the one in the spec).
func (w *World) AddComment(taskID int64, c CommentSpec) int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.addCommentLocked(taskID, c)
}

func (w *World) addCommentLocked(taskID int64, c CommentSpec) int64 {
	if c.ID == 0 && c.IDText == "" {
		w.nextComment++
		c.ID = w.nextComment
	} else if c.ID > w.nextComment {
		w.nextComment = c.ID
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = w.clock()
	}
	w.comments[taskID] = append(w.comments[taskID], &c)
	return c.ID
}

// Comments returns a copy of the comments the world holds for a task,
// including the ones a contract variant hides from the read.
func (w *World) Comments(taskID int64) []CommentSpec {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]CommentSpec, 0, len(w.comments[taskID]))
	for _, c := range w.comments[taskID] {
		out = append(out, *c)
	}
	return out
}

// The actions of an operator in WEEEK that v2 adds. Each one moves updatedAt
// of the task by the server clock.

// OperatorRenameColumn renames a column.
func (w *World) OperatorRenameColumn(id int64, name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range w.columns {
		if c.ID == id {
			c.Name = name
		}
	}
}

// OperatorAddPlace adds a place of a task on a board (the task is then on
// several boards).
func (w *World) OperatorAddPlace(id int64, p Place) {
	w.touch(id, func(t *TaskSpec) { t.Places = append(t.Places, p) })
}

// OperatorRemovePlace removes the place of a task on a board.
func (w *World) OperatorRemovePlace(id, board int64) {
	w.touch(id, func(t *TaskSpec) {
		var kept []Place
		for _, p := range t.Places {
			if p.Board != board {
				kept = append(kept, p)
			}
		}
		t.Places = kept
	})
}

// OperatorMoveToBoard moves a task to another board: its places become the
// one given (the task does not stay on the former board).
func (w *World) OperatorMoveToBoard(id int64, to Place) {
	w.touch(id, func(t *TaskSpec) { t.Places = []Place{to} })
}

// OperatorAssign makes a participant an assignee of a task.
func (w *World) OperatorAssign(id int64, member string) {
	w.touch(id, func(t *TaskSpec) {
		t.AssigneesAbsent, t.AssigneesNull = false, false
		t.Assignees = append(t.Assignees, member)
	})
}

// OperatorUnassign removes a participant from the assignees of a task.
func (w *World) OperatorUnassign(id int64, member string) {
	w.touch(id, func(t *TaskSpec) {
		var kept []string
		for _, a := range t.Assignees {
			if !strings.EqualFold(a, member) {
				kept = append(kept, a)
			}
		}
		t.Assignees = kept
	})
}

// OperatorAddTag puts a tag on a task.
func (w *World) OperatorAddTag(id, tag int64) {
	w.touch(id, func(t *TaskSpec) {
		t.TagsAbsent = false
		for _, x := range t.Tags {
			if x == tag {
				return
			}
		}
		t.Tags = append(t.Tags, tag)
	})
}

// OperatorRemoveTag takes a tag off a task.
func (w *World) OperatorRemoveTag(id, tag int64) {
	w.touch(id, func(t *TaskSpec) {
		var kept []int64
		for _, x := range t.Tags {
			if x != tag {
				kept = append(kept, x)
			}
		}
		t.Tags = kept
	})
}

// OperatorRenameTag renames a tag of the workspace.
func (w *World) OperatorRenameTag(id int64, title string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, t := range w.tags {
		if t.ID == id {
			t.Title = title
		}
	}
}

// OperatorDeleteTag deletes a tag of the workspace: it leaves the list of
// tags and every task.
func (w *World) OperatorDeleteTag(id int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, t := range w.tags {
		if t.ID == id {
			w.tags = append(w.tags[:i], w.tags[i+1:]...)
			break
		}
	}
	for _, t := range w.tasks {
		var kept []int64
		for _, x := range t.Tags {
			if x != id {
				kept = append(kept, x)
			}
		}
		t.Tags = kept
	}
}

// OperatorRemoveMember removes a member from the list of members.
func (w *World) OperatorRemoveMember(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, m := range w.members {
		if m.ID == id {
			w.members = append(w.members[:i], w.members[i+1:]...)
			return
		}
	}
}

// OperatorAddComment adds a comment of a participant with the given time.
func (w *World) OperatorAddComment(taskID int64, author, text string, at time.Time) int64 {
	return w.AddComment(taskID, CommentSpec{AuthorID: author, Text: text, CreatedAt: at})
}

// OperatorEditComment changes the text of a comment.
func (w *World) OperatorEditComment(taskID int64, id int64, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range w.comments[taskID] {
		if c.ID == id {
			c.Text = text
		}
	}
}

// OperatorDeleteComment deletes a comment.
func (w *World) OperatorDeleteComment(taskID int64, id int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	list := w.comments[taskID]
	for i, c := range list {
		if c.ID == id {
			w.comments[taskID] = append(list[:i], list[i+1:]...)
			return
		}
	}
}

// renderComment builds the JSON of a comment of the read.
func (w *World) renderComment(c *CommentSpec) json.RawMessage {
	f := map[string]json.RawMessage{
		"authorId":  jstr(c.AuthorID),
		"markdown":  jstr(c.Text),
		"parentId":  json.RawMessage("null"),
		"createdAt": jstr(w.stamp(c.CreatedAt)),
		// A field the client takes from nowhere: it must be ignored.
		"updatedAt": jstr(w.stamp(c.CreatedAt)),
	}
	if c.IDText != "" {
		f["id"] = jstr(c.IDText)
	} else {
		f["id"] = jint(c.ID)
	}
	if c.ParentID != "" {
		f["parentId"] = json.RawMessage(c.ParentID)
	}
	return rawObject(f, c.Override)
}

// typedComment is the client's parse of a comment, computed from the state.
func typedComment(c *CommentSpec) client.Comment {
	out := client.Comment{AuthorID: strings.ToLower(strings.TrimSpace(c.AuthorID)), Text: c.Text,
		CreatedAt: c.CreatedAt.UTC().Round(0), ParentID: c.ParentID}
	if c.IDText != "" {
		b, _ := json.Marshal(c.IDText)
		out.ID = string(b)
	} else {
		out.ID = strconv.FormatInt(c.ID, 10)
	}
	return out
}
