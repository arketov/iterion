package weeektest

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// Memory is the in-memory twin of the client's operations over a World: the
// same ten operations, the same state, the same journal and the same rules,
// without a network. The tests of the pass use it where the rules of the pass
// are on trial and not the transport.
//
// It counts requests the way the client would (three structure lists and
// ⌈N/100⌉ task pages per snapshot, one read per confirmation), stops
// accepting calls after its first error like the client, and maps a status to
// an error class with client.StatusError. It does not reproduce what only a
// wire can: a rule that dictates a raw 2xx body, an Override of a field and
// foreign tasks in a list are refused with a panic naming the reason, because
// the twin must not give an answer the client would give differently.
type Memory struct {
	w        *World
	token    string
	pageSize int
	now      func() time.Time

	mu     sync.Mutex
	failed error
	writes map[int64][]string
	cnt    client.Counters
}

var _ client.API = (*Memory)(nil)

// NewMemory returns the twin of a client that sends the token value. The
// World decides whether it is accepted.
func NewMemory(w *World, tokenValue string) *Memory {
	return &Memory{w: w, token: tokenValue, pageSize: client.DefaultPageSize, now: time.Now, writes: map[int64][]string{}}
}

// WithPageSize sets the size of a page of the task list (100 by default).
func (m *Memory) WithPageSize(n int) *Memory { m.pageSize = n; return m }

// Counters returns the requests the twin made, by kind.
func (m *Memory) Counters() client.Counters {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cnt
}

func (m *Memory) do(ctx context.Context, kind client.Kind, method, path string, q url.Values, body []byte, taskID int64, tok string) (*Reply, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.doLocked(ctx, kind, method, path, q, body, taskID, tok)
}

func (m *Memory) doLocked(ctx context.Context, kind client.Kind, method, path string, q url.Values, body []byte, taskID int64, tok string) (*Reply, error) {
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
	}
	name := method + " " + path
	write := kind != client.KindStructure
	rp := m.w.Serve(Req{Method: method, Path: path, Query: q, Body: body, Token: tok, HasAuth: true})
	defer m.w.Done(rp)
	if rp.Unsupported || (rp.Raw && rp.Status >= 200 && rp.Status < 300) {
		panic("weeektest: the in-memory twin cannot reproduce this answer (an Override, foreign tasks in a list or a raw 2xx body); use the HTTP server")
	}
	if rp.Abort || rp.Hang {
		return nil, m.latch(&client.Error{Class: client.ClassUnavailable, Call: name, TaskID: taskID})
	}
	if e := client.StatusError(write, name, rp.Status, rp.Header.Get("Retry-After"), m.now()); e != nil {
		e.TaskID = taskID
		return nil, m.latch(e)
	}
	return rp, nil
}

// latch records the first error; the caller holds m.mu.
func (m *Memory) latch(err error) error {
	if m.failed == nil {
		m.failed = err
	}
	return err
}

func idq(key string, id int64) url.Values { return url.Values{key: {strconv.FormatInt(id, 10)}} }

// CheckToken implements client.API.
func (m *Memory) CheckToken(ctx context.Context, candidate string) (client.Workspace, error) {
	rp, err := m.do(ctx, client.KindStructure, "GET", "/ws", nil, nil, 0, candidate)
	if err != nil {
		return client.Workspace{}, err
	}
	return rp.Typed.(client.Workspace), nil
}

// Projects implements client.API.
func (m *Memory) Projects(ctx context.Context) ([]client.Project, error) {
	rp, err := m.do(ctx, client.KindStructure, "GET", "/tm/projects", nil, nil, 0, m.token)
	if err != nil {
		return nil, err
	}
	return rp.Typed.([]client.Project), nil
}

// Boards implements client.API.
func (m *Memory) Boards(ctx context.Context, projectID int64) ([]client.Board, error) {
	rp, err := m.do(ctx, client.KindStructure, "GET", "/tm/boards", idq("projectId", projectID), nil, 0, m.token)
	if err != nil {
		return nil, err
	}
	return rp.Typed.([]client.Board), nil
}

// Columns implements client.API.
func (m *Memory) Columns(ctx context.Context, boardID int64) ([]client.Column, error) {
	rp, err := m.do(ctx, client.KindStructure, "GET", "/tm/board-columns", idq("boardId", boardID), nil, 0, m.token)
	if err != nil {
		return nil, err
	}
	return rp.Typed.([]client.Column), nil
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
		return client.Snapshot{}, err
	}
	var tasks []client.Task
	index := map[int64]int{}
	offset := 0
	for {
		q := idq("boardId", boardID)
		q.Set("perPage", strconv.Itoa(m.pageSize))
		q.Set("offset", strconv.Itoa(offset))
		rp, err := m.do(ctx, client.KindStructure, "GET", "/tm/tasks", q, nil, 0, m.token)
		if err != nil {
			return client.Snapshot{}, err
		}
		page := rp.Typed.(TasksPage)
		fresh := false
		for _, t := range page.Tasks {
			if i, dup := index[t.ID]; dup {
				tasks[i] = t
				continue
			}
			index[t.ID], fresh = len(tasks), true
			tasks = append(tasks, t)
		}
		if !page.HasMore {
			break
		}
		if !fresh {
			m.mu.Lock()
			defer m.mu.Unlock()
			return client.Snapshot{}, m.latch(&client.Error{Class: client.ClassContractViolation, Call: "GET /tm/tasks",
				Reason: "a page announces more and brings no task not seen before"})
		}
		offset += len(page.Tasks)
	}
	return client.Snapshot{Outcome: client.SnapshotOK, ProjectName: projectName, BoardName: boardName, Columns: columns, Tasks: tasks}, nil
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
	_, err := m.do(ctx, client.KindWrite, "POST", "/tm/tasks/"+strconv.FormatInt(taskID, 10)+"/"+suffix, nil, body, taskID, m.token)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.writes[taskID] = append(m.writes[taskID], suffix)
	m.mu.Unlock()
	return nil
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

// Confirm implements client.API with the rule of the client
// (client.JudgeConfirmation).
func (m *Memory) Confirm(ctx context.Context, taskID, boardID int64, expect client.Expect) (client.Confirmation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	writes := append([]string(nil), m.writes[taskID]...)
	delete(m.writes, taskID)
	path := "/tm/tasks/" + strconv.FormatInt(taskID, 10)
	rp, err := m.doLocked(ctx, client.KindTask, "GET", path, nil, nil, taskID, m.token)
	if err != nil {
		return client.Confirmation{}, err
	}
	read := rp.Typed.(rawTask).read(boardID)
	conf, jerr := client.JudgeConfirmation("GET "+path, taskID, writes, read.Task, read.Placed, expect)
	if jerr != nil {
		return client.Confirmation{}, m.latch(jerr)
	}
	return conf, nil
}
