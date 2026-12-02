package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// Paths of the nine calls of the client spec ("Таблица вызовов").
const (
	pathWorkspace = "/ws"
	pathProjects  = "/tm/projects"
	pathBoards    = "/tm/boards"
	pathColumns   = "/tm/board-columns"
	pathTasks     = "/tm/tasks"
)

func taskPath(id int64, suffix string) string { return pathTasks + "/" + idText(id) + suffix }

// CheckToken checks a candidate token (call 1, GET /ws). The candidate lives
// in memory for this request only; it is sent to the effective base address,
// whose host the record will be locked to when the token is saved.
func (c *Client) CheckToken(ctx context.Context, candidate string) (Workspace, error) {
	var ws Workspace
	err := c.exec(ctx, call{method: "GET", path: pathWorkspace, kind: KindStructure, candidate: candidateOrBlank(candidate)},
		func(obj map[string]json.RawMessage) (err error) {
			ws, err = parseWorkspace(obj)
			return err
		})
	return ws, err
}

// candidateOrBlank keeps an empty candidate from being read as "use the
// opened token": an empty value is not a header-safe token and fails the form
// check.
func candidateOrBlank(candidate string) string {
	if candidate == "" {
		return "\x00"
	}
	return candidate
}

// Projects lists the projects of the token (call 2, GET /tm/projects).
func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	var out []Project
	err := c.exec(ctx, call{method: "GET", path: pathProjects, kind: KindStructure},
		func(obj map[string]json.RawMessage) (err error) {
			out, err = parseProjects(obj)
			return err
		})
	return out, err
}

// Boards lists the boards of a project (call 3, GET /tm/boards).
func (c *Client) Boards(ctx context.Context, projectID int64) ([]Board, error) {
	var out []Board
	err := c.exec(ctx, call{method: "GET", path: pathBoards, kind: KindStructure,
		query: url.Values{"projectId": {idText(projectID)}}},
		func(obj map[string]json.RawMessage) (err error) {
			out, err = parseBoards(obj, projectID)
			return err
		})
	return out, err
}

// Columns lists the columns of a board (call 4, GET /tm/board-columns).
func (c *Client) Columns(ctx context.Context, boardID int64) ([]Column, error) {
	var out []Column
	err := c.exec(ctx, call{method: "GET", path: pathColumns, kind: KindStructure,
		query: url.Values{"boardId": {idText(boardID)}}},
		func(obj map[string]json.RawMessage) (err error) {
			out, err = parseColumns(obj, boardID)
			return err
		})
	return out, err
}

// Snapshot reads the board of a binding for a pass: the project list, the
// board list of the project, the column list of the board and the full task
// list, one request after another. A project or a board that is not in a
// successfully read list is an outcome, not an error; an unreadable list
// (any error, 404 and 403 included) is an error and never an outcome.
func (c *Client) Snapshot(ctx context.Context, projectID, boardID int64) (Snapshot, error) {
	projects, err := c.Projects(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	found := false
	var projectName, boardName string
	for _, p := range projects {
		if p.ID == projectID {
			found, projectName = true, p.Name
			break
		}
	}
	if !found {
		return Snapshot{Outcome: SnapshotProjectMissing}, nil
	}
	boards, err := c.Boards(ctx, projectID)
	if err != nil {
		return Snapshot{}, err
	}
	found = false
	for _, b := range boards {
		if b.ID == boardID {
			found, boardName = true, b.Name
			break
		}
	}
	if !found {
		return Snapshot{Outcome: SnapshotBoardMissing}, nil
	}
	columns, err := c.Columns(ctx, boardID)
	if err != nil {
		return Snapshot{}, err
	}
	tasks, skipped, err := c.walkTasks(ctx, boardID)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Outcome: SnapshotOK, ProjectName: projectName, BoardName: boardName, Columns: columns, Tasks: tasks, Skipped: skipped}, nil
}

// walkTasks reads the tasks of a board page by page (call 5, GET /tm/tasks).
// The result is the full list or an error and no tasks. The next offset is
// the previous one plus the number of tasks the page really held; a page
// that announces more and brings no task not seen before ends the walk with
// a contract violation, which keeps every walk finite. The same id on two
// pages is one task, the later copy winning.
func (c *Client) walkTasks(ctx context.Context, boardID int64) ([]Task, []SkippedTask, error) {
	var (
		tasks   []Task
		skipped []SkippedTask
		index   = map[int64]int{}
		seen    = map[int64]bool{}
		offset  int
	)
	for {
		var (
			items   int
			hasMore bool
			fresh   bool
		)
		err := c.exec(ctx, call{method: "GET", path: pathTasks, kind: KindStructure, query: url.Values{
			"boardId": {idText(boardID)},
			"perPage": {strconv.Itoa(c.pageSize)},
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
			if hasMore, ok = parseBool(rawMore); !ok || strings.TrimSpace(string(rawMore)) == "1" || strings.TrimSpace(string(rawMore)) == "0" {
				return badResponse("hasMore is not a boolean")
			}
			items = len(list)
			for _, it := range list {
				t, _, reason := parseTask(it, boardID)
				if reason != "" {
					skipped = append(skipped, SkippedTask{ID: t.ID, Reason: reason})
					if t.ID != 0 && !seen[t.ID] {
						seen[t.ID], fresh = true, true
					}
					continue
				}
				if i, dup := index[t.ID]; dup {
					tasks[i] = t
					continue
				}
				index[t.ID], seen[t.ID], fresh = len(tasks), true, true
				tasks = append(tasks, t)
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
		if !hasMore {
			return tasks, skipped, nil
		}
		if !fresh {
			return nil, nil, c.contract(call{method: "GET", path: pathTasks}, "a page announces more and brings no task not seen before")
		}
		offset += items
	}
}

// contract latches a contract violation found outside decode.
func (c *Client) contract(cl call, reason string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.latch(&Error{Class: ClassContractViolation, Call: cl.name(), Reason: reason})
}

// MoveToColumn moves a task to a column of its board (call 7).
func (c *Client) MoveToColumn(ctx context.Context, taskID, columnID int64) error {
	body, _ := json.Marshal(map[string]int64{"boardColumnId": columnID})
	return c.write(ctx, taskID, "board-column", body)
}

// Complete sets the completion flag (call 8).
func (c *Client) Complete(ctx context.Context, taskID int64) error {
	return c.write(ctx, taskID, "complete", nil)
}

// Uncomplete clears the completion flag (call 9).
func (c *Client) Uncomplete(ctx context.Context, taskID int64) error {
	return c.write(ctx, taskID, "un-complete", nil)
}

// write makes one of the three writes. An accepted answer is not a confirmed
// write: only Confirm confirms. The write is remembered for the error of an
// unconfirmed group.
func (c *Client) write(ctx context.Context, taskID int64, suffix string, body []byte) error {
	err := c.exec(ctx, call{method: "POST", path: taskPath(taskID, "/"+suffix), body: body,
		kind: KindWrite, write: true, ack: true, taskID: taskID},
		func(map[string]json.RawMessage) error { return nil })
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.writes[taskID] = append(c.writes[taskID], suffix)
	c.mu.Unlock()
	return nil
}

// Confirm is the one confirming read of a task after its group of writes
// (call 6, GET /tm/tasks/{id}). It compares only what expect sets. The read
// is not repeated and the write is not retried inside the pass.
func (c *Client) Confirm(ctx context.Context, taskID, boardID int64, expect Expect) (Confirmation, error) {
	c.mu.Lock()
	writes := append([]string(nil), c.writes[taskID]...)
	delete(c.writes, taskID)
	c.mu.Unlock()

	var out Confirmation
	cl := call{method: "GET", path: taskPath(taskID, ""), kind: KindTask, write: true, taskID: taskID}
	err := c.exec(ctx, cl, func(obj map[string]json.RawMessage) error {
		raw, ok := obj["task"]
		if !ok || isNull(raw) {
			return badResponse("the response has no task")
		}
		t, placed, reason := parseTask(raw, boardID)
		if reason != "" && reason != SkipNotOnBoard {
			return badResponse("the task cannot be parsed: " + reason)
		}
		conf, jerr := JudgeConfirmation(cl.name(), taskID, writes, t, placed, expect)
		if jerr != nil {
			return jerr
		}
		out = conf
		return nil
	})
	if err != nil {
		var ce *Error
		if errors.As(err, &ce) && ce.Class == ClassWriteUnconfirmed && ce.Write == nil {
			ce.Write = &WriteDetail{Writes: writes, Expected: expectText(expect), Why: "the confirming read did not end in a task"}
		}
		return Confirmation{}, err
	}
	return out, nil
}

// JudgeConfirmation compares the task a confirming read returned with the
// expected picture. It is the one rule of the confirmation, shared by Confirm
// and by the in-memory twin: another task, a missing or different column, a
// different flag are a mismatch ("write not confirmed"); the same task with
// isDeleted = true is the outcome "gone", not an error. placed tells whether
// the task has a place on the binding board.
func JudgeConfirmation(call string, taskID int64, writes []string, t Task, placed bool, expect Expect) (Confirmation, error) {
	mismatch := func(why, actual string) error {
		return &Error{Class: ClassWriteUnconfirmed, Call: call, TaskID: taskID, Status: 200,
			Write: &WriteDetail{Writes: writes, Expected: expectText(expect), Actual: actual, Why: why}}
	}
	if t.ID != taskID {
		return Confirmation{}, mismatch("another task was returned", "task "+idText(t.ID))
	}
	if t.Deleted {
		return Confirmation{Gone: true, Task: t}, nil
	}
	if expect.Column != 0 {
		if !placed || t.ColumnID == 0 {
			return Confirmation{}, mismatch("the column of the task on the board is not defined", "no column")
		}
		if t.ColumnID != expect.Column {
			return Confirmation{}, mismatch("the column differs from the expected one", "column "+idText(t.ColumnID))
		}
	}
	if expect.Completed != nil && t.Completed != *expect.Completed {
		return Confirmation{}, mismatch("the completion flag differs from the expected one", "completed "+strconv.FormatBool(t.Completed))
	}
	return Confirmation{Task: t}, nil
}

func expectText(e Expect) string {
	var parts []string
	if e.Column != 0 {
		parts = append(parts, "column "+idText(e.Column))
	}
	if e.Completed != nil {
		parts = append(parts, "completed "+strconv.FormatBool(*e.Completed))
	}
	return strings.Join(parts, ", ")
}
