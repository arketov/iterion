package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// Paths of the calls 9–14 of the client spec ("Таблица вызовов").
const (
	pathMembers = "/ws/members"
	pathMe      = "/user/me"
	pathTags    = "/ws/tags"
)

// CommentCreation is the result of the creation of a comment: the comment as
// WEEEK returned it (identifier and text in the stored form), or "sent, not
// confirmed" when the request left and no comment was recognised in the
// answer — the comment may exist, and the caller keeps its record "in flight"
// until the next pass reads the comments of the task.
type CommentCreation struct {
	// Confirmed is true when Comment was taken from the answer.
	Confirmed bool
	Comment   Comment
}

// ProjectAPI is the set of operations of the v2 pass and of the settings
// screen (client spec, "Интерфейс клиента"): the working implementation is
// *Client, the in-memory twin lives in weeektest. Every operation but
// Counters may return an error of any class, with its level.
type ProjectAPI interface {
	// CheckToken checks a candidate token before it is saved.
	CheckToken(ctx context.Context, candidate string) (Workspace, error)
	Projects(ctx context.Context) ([]Project, error)
	Boards(ctx context.Context, projectID int64) ([]Board, error)
	Columns(ctx context.Context, boardID int64) ([]Column, error)
	// ProjectSnapshot reads the project of a binding for a pass.
	ProjectSnapshot(ctx context.Context, projectID int64, withTags bool) (ProjectSnapshot, error)
	// Members lists the members of the workspace (screen only).
	Members(ctx context.Context) ([]Member, error)
	// Me returns the identifier of the owner of the token (screen only).
	Me(ctx context.Context) (string, error)
	// Tags lists the tags of the workspace.
	Tags(ctx context.Context) ([]Tag, error)
	MoveToColumn(ctx context.Context, taskID, columnID int64) error
	Complete(ctx context.Context, taskID int64) error
	Uncomplete(ctx context.Context, taskID int64) error
	// SetTags replaces the whole tag set of a task. The write is part of the
	// group of writes of the task: Confirm confirms it.
	SetTags(ctx context.Context, taskID int64, tags []int64) error
	// Confirm is the one confirming read of a task after its group of writes.
	Confirm(ctx context.Context, taskID, boardID int64, expect Expect) (Confirmation, error)
	// Comments lists every comment of a task, in the order of the answers.
	Comments(ctx context.Context, taskID int64) ([]Comment, error)
	// CreateComment creates a comment from the owner of the token.
	CreateComment(ctx context.Context, taskID int64, text string) (CommentCreation, error)
	Counters() Counters
}

// ProjectSnapshot implements ProjectAPI.
func (c *Client) ProjectSnapshot(ctx context.Context, projectID int64, withTags bool) (ProjectSnapshot, error) {
	return ReadProject(ctx, c, projectID, withTags, c.concurrency)
}

// TaskPage implements Reader: one page of the task list of a board (call 5).
func (c *Client) TaskPage(ctx context.Context, boardID int64, offset, perPage int) (TaskPage, error) {
	var page TaskPage
	err := c.exec(ctx, call{method: "GET", path: pathTasks, kind: KindStructure, scope: ScopeBoardRead, query: url.Values{
		"boardId": {idText(boardID)},
		"perPage": {strconv.Itoa(perPage)},
		"offset":  {strconv.Itoa(offset)},
	}}, func(obj map[string]json.RawMessage) error {
		list, err := parseList(obj, "tasks")
		if err != nil {
			return err
		}
		rawMore, ok := obj["hasMore"]
		if !ok {
			return badResponse("the task page has no hasMore")
		}
		more, ok := parseBool(rawMore)
		if !ok || strings.TrimSpace(string(rawMore)) == "1" || strings.TrimSpace(string(rawMore)) == "0" {
			return badResponse("hasMore is not a boolean")
		}
		p := TaskPage{Items: len(list), HasMore: more}
		for _, it := range list {
			t, _, reason := parseTask(it, boardID)
			if reason != "" {
				p.Skipped = append(p.Skipped, SkippedTask{ID: t.ID, Reason: reason})
				continue
			}
			p.Tasks = append(p.Tasks, t)
		}
		page = p
		return nil
	})
	return page, err
}

// Members implements ProjectAPI (call 9, GET /ws/members).
func (c *Client) Members(ctx context.Context) ([]Member, error) {
	var out []Member
	err := c.exec(ctx, call{method: "GET", path: pathMembers, kind: KindScreen, scope: ScopeScreen},
		func(obj map[string]json.RawMessage) (err error) {
			out, err = parseMembers(obj)
			return err
		})
	return out, err
}

// Me implements ProjectAPI (call 10, GET /user/me).
func (c *Client) Me(ctx context.Context) (string, error) {
	var out string
	err := c.exec(ctx, call{method: "GET", path: pathMe, kind: KindScreen, scope: ScopeScreen},
		func(obj map[string]json.RawMessage) (err error) {
			out, err = parseMe(obj)
			return err
		})
	return out, err
}

// Tags implements ProjectAPI (call 11, GET /ws/tags).
func (c *Client) Tags(ctx context.Context) ([]Tag, error) {
	var out []Tag
	err := c.exec(ctx, call{method: "GET", path: pathTags, kind: KindStructure, scope: ScopeTags},
		func(obj map[string]json.RawMessage) (err error) {
			out, err = parseTags(obj)
			return err
		})
	return out, err
}

// SetTags implements ProjectAPI (call 12, PUT /tm/tasks/{id}). The body holds
// the key tags only: the set as a set, ascending, without repeats. A closed
// gate refuses the call without a request.
func (c *Client) SetTags(ctx context.Context, taskID int64, tags []int64) error {
	cl := call{method: "PUT", path: taskPath(taskID, ""), kind: KindWrite, scope: ScopeTask,
		write: true, ack: true, taskID: taskID}
	if e := c.gates.Blocked(CapTagsWrite, cl.name(), taskID); e != nil {
		return e
	}
	body, _ := json.Marshal(map[string][]int64{"tags": NormalizeTagSet(tags)})
	cl.body = body
	err := c.exec(ctx, cl, func(map[string]json.RawMessage) error { return nil })
	if err != nil {
		var ce *Error
		if errors.As(err, &ce) {
			c.gates.Observe(CapTagsWrite, ce)
		}
		return err
	}
	c.noteWrite(taskID, "tags")
	return nil
}

// Comments implements ProjectAPI (call 13, GET /tm/tasks/{id}/comments). The
// list is read page by page until WEEEK says there is no more: one request per
// CommentPageSize comments. The comments come in the order of the answers; the
// text is not changed. The answer carries no success flag.
func (c *Client) Comments(ctx context.Context, taskID int64) ([]Comment, error) {
	cl := call{method: "GET", path: taskPath(taskID, "/comments"), kind: KindComments, scope: ScopeTask,
		optionalSuccess: true, taskID: taskID}
	if e := c.gates.Blocked(CapCommentsRead, cl.name(), taskID); e != nil {
		return nil, e
	}
	var list CommentList
	for done := false; !done; {
		cl.query = url.Values{
			"limit":  {strconv.Itoa(CommentPageSize)},
			"offset": {strconv.Itoa(list.Offset())},
		}
		err := c.exec(ctx, cl, func(obj map[string]json.RawMessage) error {
			page, err := parseCommentPage(obj)
			if err != nil {
				return err
			}
			done, err = list.Add(page)
			return err
		})
		if err != nil {
			var ce *Error
			if errors.As(err, &ce) {
				c.gates.Observe(CapCommentsRead, ce)
			}
			return nil, err
		}
	}
	c.gates.Succeeded(CapCommentsRead)
	return list.Comments(), nil
}

// CreateComment implements ProjectAPI (call 14, POST /tm/tasks/{id}/comments).
// It is not repeated inside the call or the pass. A request that left and got
// no recognised comment back (a 2xx whose answer cannot be parsed or has no
// identifier, a cut connection) is the result "sent, not confirmed", not an
// error, and counts as one event of the gate of the comment write.
func (c *Client) CreateComment(ctx context.Context, taskID int64, text string) (CommentCreation, error) {
	cl := call{method: "POST", path: taskPath(taskID, "/comments"), kind: KindWrite, scope: ScopeTask,
		write: true, optionalSuccess: true, taskID: taskID}
	if e := c.gates.Blocked(CapCommentsWrite, cl.name(), taskID); e != nil {
		return CommentCreation{}, e
	}
	body, _ := json.Marshal(map[string]string{"markdown": text})
	cl.body = body
	var created Comment
	err := c.exec(ctx, cl, func(obj map[string]json.RawMessage) error {
		raw, ok := obj["comment"]
		if !ok || isNull(raw) {
			return badResponse("the answer has no comment")
		}
		cm, err := parseComment(raw)
		if err != nil {
			return err
		}
		created = cm
		return nil
	})
	return c.finishCreate(err, created)
}

// finishCreate turns the outcome of the creation into the result.
func (c *Client) finishCreate(err error, created Comment) (CommentCreation, error) {
	return FinishCommentCreation(c.gates, err, created)
}

// FinishCommentCreation applies the rules of "Создание комментария" to the
// outcome of the call; the client and the in-memory twin share it.
func FinishCommentCreation(g *Gates, err error, created Comment) (CommentCreation, error) {
	if err == nil {
		g.Succeeded(CapCommentsWrite)
		return CommentCreation{Confirmed: true, Comment: created}, nil
	}
	var ce *Error
	if !errors.As(err, &ce) {
		return CommentCreation{}, err
	}
	sent := false
	switch {
	case ce.Level != LevelTask:
		// An error that stopped the client earlier, not an outcome of this send.
	case ce.Class == ClassUnavailable && ce.Status == 0:
		sent = true // cut, timeout: the request may have been applied
	case ce.Class == ClassWriteUnconfirmed && ce.Status >= 200 && ce.Status < 300 && ce.Reason != "":
		sent = true // 2xx whose answer holds no comment
	}
	if sent {
		g.EventUnconfirmed(CapCommentsWrite)
		return CommentCreation{}, nil
	}
	g.Observe(CapCommentsWrite, ce)
	return CommentCreation{}, err
}
