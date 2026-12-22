package weeektest

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// Memory is the in-memory twin of the client's operations over a World: the
// same operations, the same state, the same journal, the same rules, the same
// classes of errors with their levels and the same contract gates, without a
// network. The tests of the pass use it where the rules of the pass are on
// trial and not the transport.
//
// It counts requests the way the client would (by the five kinds), stops
// accepting calls after its first error of the level "binding" or "pass" like
// the client, and maps a status to an error class with client.StatusError and
// to a level with client.ApplyLevel. The reads of a project snapshot go
// through client.ReadProject, the same code the client runs. It does not
// reproduce what only a wire can: a rule that dictates a raw 2xx body, an
// Override of a field and foreign tasks in a list are refused with a panic
// naming the reason, because the twin must not give an answer the client would
// give differently. It reads strictly one request at a time (the default
// concurrency of the client).
type Memory struct {
	w        *World
	token    string
	pageSize int
	now      func() time.Time
	gates    *client.Gates

	mu     sync.Mutex
	failed error
	writes map[int64][]string
	cnt    client.Counters
}

var (
	_ client.API        = (*Memory)(nil)
	_ client.ProjectAPI = (*Memory)(nil)
	_ client.Reader     = (*Memory)(nil)
)

// NewMemory returns the twin of a client that sends the token value. The
// World decides whether it is accepted.
func NewMemory(w *World, tokenValue string) *Memory {
	return &Memory{w: w, token: tokenValue, pageSize: client.DefaultPageSize, now: time.Now,
		writes: map[int64][]string{}, gates: client.NewGates()}
}

// WithPageSize sets the size of a page of the task list (100 by default).
func (m *Memory) WithPageSize(n int) *Memory { m.pageSize = n; return m }

// Counters returns the requests the twin made, by kind.
func (m *Memory) Counters() client.Counters {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cnt
}

// PageSize implements client.Reader.
func (m *Memory) PageSize() int { return m.pageSize }

// Latched implements client.Reader.
func (m *Memory) Latched() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failed
}

func (m *Memory) do(ctx context.Context, scope client.Scope, kind client.Kind, method, path string, q url.Values, body []byte, taskID int64, tok string) (*Reply, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.doLocked(ctx, scope, kind, method, path, q, body, taskID, tok)
}

func (m *Memory) doLocked(ctx context.Context, scope client.Scope, kind client.Kind, method, path string, q url.Values, body []byte, taskID int64, tok string) (*Reply, error) {
	if m.failed != nil {
		return nil, m.failed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch kind {
	case client.KindStructure:
		m.cnt.Structure++
	case client.KindTask:
		m.cnt.Task++
	case client.KindWrite:
		m.cnt.Write++
	case client.KindComments:
		m.cnt.Comments++
	case client.KindScreen:
		m.cnt.Screen++
	}
	name := method + " " + path
	write := kind == client.KindWrite || kind == client.KindTask
	rp := m.w.Serve(Req{Method: method, Path: path, Query: q, Body: body, Token: tok, HasAuth: true})
	defer m.w.Done(rp)
	if rp.Unsupported || (rp.Raw && rp.Status >= 200 && rp.Status < 300) {
		panic("weeektest: the in-memory twin cannot reproduce this answer (an Override, foreign tasks in a list or a raw 2xx body); use the HTTP server")
	}
	if rp.Abort || rp.Hang {
		return nil, m.fail(scope, &client.Error{Class: client.ClassUnavailable, Call: name, TaskID: taskID})
	}
	if e := client.StatusError(write, name, rp.Status, rp.Header.Get("Retry-After"), m.now()); e != nil {
		e.TaskID = taskID
		return nil, m.fail(scope, e)
	}
	if rp.BadBody != "" {
		class := client.ClassContractViolation
		if write {
			class = client.ClassWriteUnconfirmed
		}
		return nil, m.fail(scope, &client.Error{Class: class, Call: name, Status: rp.Status, TaskID: taskID, Reason: rp.BadBody})
	}
	return rp, nil
}

// fail gives an error its level and latches it when the level is "binding" or
// "pass"; the caller holds m.mu.
func (m *Memory) fail(scope client.Scope, e *client.Error) error {
	client.ApplyLevel(scope, e)
	if e.Level.Latches() {
		if m.failed == nil {
			m.failed = e
		}
	}
	return e
}

func idq(key string, id int64) url.Values { return url.Values{key: {strconv.FormatInt(id, 10)}} }

// CheckToken implements client.API.
func (m *Memory) CheckToken(ctx context.Context, candidate string) (client.Workspace, error) {
	rp, err := m.do(ctx, client.ScopeScreen, client.KindScreen, "GET", "/ws", nil, nil, 0, candidate)
	if err != nil {
		return client.Workspace{}, err
	}
	return rp.Typed.(client.Workspace), nil
}

// Projects implements client.API.
func (m *Memory) Projects(ctx context.Context) ([]client.Project, error) {
	rp, err := m.do(ctx, client.ScopeProjects, client.KindStructure, "GET", "/tm/projects", nil, nil, 0, m.token)
	if err != nil {
		return nil, err
	}
	return rp.Typed.([]client.Project), nil
}

// Boards implements client.API.
func (m *Memory) Boards(ctx context.Context, projectID int64) ([]client.Board, error) {
	rp, err := m.do(ctx, client.ScopeBoards, client.KindStructure, "GET", "/tm/boards", idq("projectId", projectID), nil, 0, m.token)
	if err != nil {
		return nil, err
	}
	return rp.Typed.([]client.Board), nil
}

// Columns implements client.API.
func (m *Memory) Columns(ctx context.Context, boardID int64) ([]client.Column, error) {
	rp, err := m.do(ctx, client.ScopeBoardRead, client.KindStructure, "GET", "/tm/board-columns", idq("boardId", boardID), nil, 0, m.token)
	if err != nil {
		return nil, err
	}
	return rp.Typed.([]client.Column), nil
}

// TaskPage implements client.Reader.
func (m *Memory) TaskPage(ctx context.Context, boardID int64, offset, perPage int) (client.TaskPage, error) {
	q := idq("boardId", boardID)
	q.Set("perPage", strconv.Itoa(perPage))
	q.Set("offset", strconv.Itoa(offset))
	rp, err := m.do(ctx, client.ScopeBoardRead, client.KindStructure, "GET", "/tm/tasks", q, nil, 0, m.token)
	if err != nil {
		return client.TaskPage{}, err
	}
	page := rp.Typed.(TasksPage)
	return client.TaskPage{Tasks: page.Tasks, Items: len(page.Tasks), HasMore: page.HasMore}, nil
}

// Tags implements client.ProjectAPI.
func (m *Memory) Tags(ctx context.Context) ([]client.Tag, error) {
	rp, err := m.do(ctx, client.ScopeTags, client.KindStructure, "GET", "/ws/tags", nil, nil, 0, m.token)
	if err != nil {
		return nil, err
	}
	return rp.Typed.([]client.Tag), nil
}

// Members implements client.ProjectAPI.
func (m *Memory) Members(ctx context.Context) ([]client.Member, error) {
	rp, err := m.do(ctx, client.ScopeScreen, client.KindScreen, "GET", "/ws/members", nil, nil, 0, m.token)
	if err != nil {
		return nil, err
	}
	return rp.Typed.([]client.Member), nil
}

// Me implements client.ProjectAPI.
func (m *Memory) Me(ctx context.Context) (string, error) {
	rp, err := m.do(ctx, client.ScopeScreen, client.KindScreen, "GET", "/user/me", nil, nil, 0, m.token)
	if err != nil {
		return "", err
	}
	return strings.ToLower(strings.TrimSpace(rp.Typed.(string))), nil
}

// ProjectSnapshot implements client.ProjectAPI: the code of the client
// (client.ReadProject) over the reads of the twin.
func (m *Memory) ProjectSnapshot(ctx context.Context, projectID int64, withTags bool) (client.ProjectSnapshot, error) {
	return client.ReadProject(ctx, m, projectID, withTags, 1)
}

// Snapshot implements client.API: the same four reads in the same order as
// the client.
func (m *Memory) Snapshot(ctx context.Context, projectID, boardID int64) (client.Snapshot, error) {
	projects, err := m.Projects(ctx)
	if err != nil {
		return client.Snapshot{}, err
	}
	projectName, ok := projectNameOf(projects, projectID)
	if !ok {
		return client.Snapshot{Outcome: client.SnapshotProjectMissing}, nil
	}
	boards, err := m.Boards(ctx, projectID)
	if err != nil {
		return client.Snapshot{}, err
	}
	boardName, ok := boardNameOf(boards, boardID)
	if !ok {
		return client.Snapshot{Outcome: client.SnapshotBoardMissing}, nil
	}
	columns, err := m.Columns(ctx, boardID)
	if err != nil {
		return client.Snapshot{}, m.latchV1(err)
	}
	tasks, skipped, err := client.WalkTasks(ctx, m, boardID)
	if err != nil {
		return client.Snapshot{}, m.latchV1(err)
	}
	return client.Snapshot{Outcome: client.SnapshotOK, ProjectName: projectName, BoardName: boardName, Columns: columns, Tasks: tasks, Skipped: skipped}, nil
}

// latchV1 is the rule of the board snapshot of v1 (see Client.latchV1).
func (m *Memory) latchV1(err error) error {
	var ce *client.Error
	if errors.As(err, &ce) {
		m.mu.Lock()
		if m.failed == nil {
			m.failed = ce
		}
		m.mu.Unlock()
	}
	return err
}

func projectNameOf(ps []client.Project, id int64) (string, bool) {
	for _, p := range ps {
		if p.ID == id {
			return p.Name, true
		}
	}
	return "", false
}

func boardNameOf(bs []client.Board, id int64) (string, bool) {
	for _, b := range bs {
		if b.ID == id {
			return b.Name, true
		}
	}
	return "", false
}

func (m *Memory) write(ctx context.Context, taskID int64, suffix string, body []byte) error {
	_, err := m.do(ctx, client.ScopeTask, client.KindWrite, "POST", "/tm/tasks/"+strconv.FormatInt(taskID, 10)+"/"+suffix, nil, body, taskID, m.token)
	if err != nil {
		return err
	}
	m.noteWrite(taskID, suffix)
	return nil
}

func (m *Memory) noteWrite(taskID int64, what string) {
	m.mu.Lock()
	m.writes[taskID] = append(m.writes[taskID], what)
	m.mu.Unlock()
}

// MoveToColumn implements client.API.
func (m *Memory) MoveToColumn(ctx context.Context, taskID, columnID int64) error {
	body, _ := json.Marshal(map[string]int64{"boardColumnId": columnID})
	return m.write(ctx, taskID, WriteBoardColumn, body)
}

// Complete implements client.API.
func (m *Memory) Complete(ctx context.Context, taskID int64) error {
	return m.write(ctx, taskID, WriteComplete, nil)
}

// Uncomplete implements client.API.
func (m *Memory) Uncomplete(ctx context.Context, taskID int64) error {
	return m.write(ctx, taskID, WriteUncomplete, nil)
}

// SetTags implements client.ProjectAPI.
func (m *Memory) SetTags(ctx context.Context, taskID int64, tags []int64) error {
	path := "/tm/tasks/" + strconv.FormatInt(taskID, 10)
	if e := m.gates.Blocked(client.CapTagsWrite, "PUT "+path, taskID); e != nil {
		return e
	}
	body, _ := json.Marshal(map[string][]int64{"tags": client.NormalizeTagSet(tags)})
	if _, err := m.do(ctx, client.ScopeTask, client.KindWrite, "PUT", path, nil, body, taskID, m.token); err != nil {
		var ce *client.Error
		if errors.As(err, &ce) {
			m.gates.Observe(client.CapTagsWrite, ce)
		}
		return err
	}
	m.noteWrite(taskID, "tags")
	return nil
}

// Confirm implements client.API and client.ProjectAPI with the rule of the
// client (client.JudgeConfirmation).
func (m *Memory) Confirm(ctx context.Context, taskID, boardID int64, expect client.Expect) (client.Confirmation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	writes := append([]string(nil), m.writes[taskID]...)
	delete(m.writes, taskID)
	path := "/tm/tasks/" + strconv.FormatInt(taskID, 10)
	rp, err := m.doLocked(ctx, client.ScopeTask, client.KindTask, "GET", path, nil, nil, taskID, m.token)
	if err != nil {
		return client.Confirmation{}, err
	}
	read := rp.Typed.(rawTask).read(boardID)
	conf, jerr := client.JudgeConfirmation("GET "+path, taskID, writes, read.Task, read.Placed, expect)
	if jerr != nil {
		var ce *client.Error
		if errors.As(jerr, &ce) {
			if expect.TagsSet && ce.Capability == client.CapTagsWrite {
				client.ObserveTagConfirmation(m.gates, ce)
			}
			return client.Confirmation{}, m.fail(client.ScopeTask, ce)
		}
		return client.Confirmation{}, jerr
	}
	if expect.TagsSet && !conf.Gone {
		m.gates.Succeeded(client.CapTagsWrite)
	}
	return conf, nil
}

// Comments implements client.ProjectAPI.
func (m *Memory) Comments(ctx context.Context, taskID int64) ([]client.Comment, error) {
	path := "/tm/tasks/" + strconv.FormatInt(taskID, 10) + "/comments"
	if e := m.gates.Blocked(client.CapCommentsRead, "GET "+path, taskID); e != nil {
		return nil, e
	}
	var list client.CommentList
	observe := func(err error) ([]client.Comment, error) {
		var ce *client.Error
		if errors.As(err, &ce) {
			m.gates.Observe(client.CapCommentsRead, ce)
		}
		return nil, err
	}
	for done := false; !done; {
		q := url.Values{
			"limit":  {strconv.Itoa(client.CommentPageSize)},
			"offset": {strconv.Itoa(list.Offset())},
		}
		rp, err := m.do(ctx, client.ScopeTask, client.KindComments, "GET", path, q, nil, taskID, m.token)
		if err != nil {
			return observe(err)
		}
		if done, err = list.Add(rp.Typed.(client.CommentPage)); err != nil {
			m.mu.Lock()
			err = m.fail(client.ScopeTask, &client.Error{Class: client.ClassContractViolation, Call: "GET " + path,
				Status: rp.Status, TaskID: taskID, Reason: err.Error()})
			m.mu.Unlock()
			return observe(err)
		}
	}
	m.gates.Succeeded(client.CapCommentsRead)
	return list.Comments(), nil
}

// CreateComment implements client.ProjectAPI.
func (m *Memory) CreateComment(ctx context.Context, taskID int64, text string) (client.CommentCreation, error) {
	path := "/tm/tasks/" + strconv.FormatInt(taskID, 10) + "/comments"
	if e := m.gates.Blocked(client.CapCommentsWrite, "POST "+path, taskID); e != nil {
		return client.CommentCreation{}, e
	}
	body, _ := json.Marshal(map[string]string{"markdown": text})
	rp, err := m.do(ctx, client.ScopeTask, client.KindWrite, "POST", path, nil, body, taskID, m.token)
	var created client.Comment
	if err == nil {
		if cc := rp.Typed.(createdComment); cc.ok {
			created = cc.comment
		} else {
			// A 2xx answer without a recognised comment: what the client makes
			// of a decode failure of a write.
			e := &client.Error{Class: client.ClassWriteUnconfirmed, Call: "POST " + path, Status: rp.Status,
				TaskID: taskID, Reason: "the answer has no comment"}
			err = client.ApplyLevel(client.ScopeTask, e)
		}
	}
	return client.FinishCommentCreation(m.gates, err, created)
}
