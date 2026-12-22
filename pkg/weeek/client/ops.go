package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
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
	err := c.exec(ctx, call{method: "GET", path: pathWorkspace, kind: KindScreen, scope: ScopeScreen, candidate: candidateOrBlank(candidate)},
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
	err := c.exec(ctx, call{method: "GET", path: pathProjects, kind: KindStructure, scope: ScopeProjects},
		func(obj map[string]json.RawMessage) (err error) {
			out, err = parseProjects(obj)
			return err
		})
	return out, err
}

// Boards lists the boards of a project (call 3, GET /tm/boards).
func (c *Client) Boards(ctx context.Context, projectID int64) ([]Board, error) {
	var out []Board
	err := c.exec(ctx, call{method: "GET", path: pathBoards, kind: KindStructure, scope: ScopeBoards,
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
	err := c.exec(ctx, call{method: "GET", path: pathColumns, kind: KindStructure, scope: ScopeBoardRead,
		query: url.Values{"boardId": {idText(boardID)}}},
		func(obj map[string]json.RawMessage) (err error) {
			out, err = parseColumns(obj, boardID)
			return err
		})
	return out, err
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
		kind: KindWrite, scope: ScopeTask, write: true, ack: true, taskID: taskID},
		func(map[string]json.RawMessage) error { return nil })
	if err != nil {
		return err
	}
	c.noteWrite(taskID, suffix)
	return nil
}

// noteWrite remembers a write for the error of an unconfirmed group.
func (c *Client) noteWrite(taskID int64, what string) {
	c.smu.Lock()
	c.writes[taskID] = append(c.writes[taskID], what)
	c.smu.Unlock()
}

// Confirm is the one confirming read of a task after its group of writes
// (call 6, GET /tm/tasks/{id}). It compares only what expect sets. The read
// is not repeated and the write is not retried inside the pass.
func (c *Client) Confirm(ctx context.Context, taskID, boardID int64, expect Expect) (Confirmation, error) {
	c.smu.Lock()
	writes := append([]string(nil), c.writes[taskID]...)
	delete(c.writes, taskID)
	c.smu.Unlock()

	var out Confirmation
	cl := call{method: "GET", path: taskPath(taskID, ""), kind: KindTask, scope: ScopeTask, write: true, taskID: taskID}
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
		c.observeTagConfirmation(expect, err)
		return Confirmation{}, err
	}
	if expect.TagsSet && !out.Gone {
		c.gates.Succeeded(CapTagsWrite)
	}
	return out, nil
}

// observeTagConfirmation feeds the gate of the tag write with the outcome of
// a confirming read: a mismatch of the set is an event, a side write closes
// the gate at once.
func (c *Client) observeTagConfirmation(expect Expect, err error) {
	if !expect.TagsSet {
		return
	}
	var ce *Error
	if errors.As(err, &ce) && ce.Capability == CapTagsWrite {
		ObserveTagConfirmation(c.gates, ce)
	}
}

// ObserveTagConfirmation applies an error of the judge of a confirming read
// to the gate of the tag write; the client and the in-memory twin share it.
func ObserveTagConfirmation(g *Gates, ce *Error) {
	if ce.Class == ClassContractUnconfirmed {
		g.CloseNow(CapTagsWrite, ce)
		return
	}
	g.Observe(CapTagsWrite, ce)
}

// JudgeConfirmation compares the task a confirming read returned with the
// expected picture. It is the one rule of the confirmation, shared by Confirm
// and by the in-memory twin: another task, a missing or different column, a
// different flag or a different tag set are a mismatch ("write not
// confirmed"); the same task with isDeleted = true is the outcome "gone", not
// an error; a tag write that moved a field of the guard is a side write
// ("contract not confirmed", the gate of the tag write closes at once).
// placed tells whether the task has a place on the board of the read.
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
	if expect.TagsSet {
		if g := expect.Guard; g != nil {
			if what := guardViolation(g, t, expect); what != "" {
				return Confirmation{}, &Error{Class: ClassContractUnconfirmed, Call: call, TaskID: taskID, Status: 200,
					Capability: CapTagsWrite, GateClosed: true, Reason: "the tag write changed " + what,
					Write: &WriteDetail{Writes: writes, Expected: expectText(expect), Actual: what, Why: "a side write"}}
			}
		}
		if !t.TagsKnown {
			return Confirmation{}, tagMismatch(mismatch, "the answer has no tags", "no tags")
		}
		if !sameIDSet(t.Tags, expect.Tags) {
			return Confirmation{}, tagMismatch(mismatch, "the tag set differs from the written one", "tags "+idListText(t.Tags))
		}
	}
	return Confirmation{Task: t}, nil
}

// tagMismatch is a mismatch of the tag set: an event of the gate of the tag
// write.
func tagMismatch(mismatch func(why, actual string) error, why, actual string) error {
	err := mismatch(why, actual)
	err.(*Error).Capability = CapTagsWrite
	return err
}

// guardViolation names the first field of the guard that the tag write
// moved, or "" when none. The column and the flag are compared only when the
// group did not write them (the group's own expectation decides then).
func guardViolation(g *Guard, t Task, expect Expect) string {
	switch {
	case t.Title != g.Title:
		return "the title of the task"
	case t.Description != g.Description:
		return "the description of the task"
	case t.ParentID != g.ParentID:
		return "the parent of the task"
	case expect.Completed == nil && t.Completed != g.Completed:
		return "the completion flag of the task"
	case expect.Column == 0 && t.ColumnID != g.Column:
		return "the column of the task"
	}
	return ""
}

func sameIDSet(a, b []int64) bool {
	as, bs := map[int64]bool{}, map[int64]bool{}
	for _, v := range a {
		as[v] = true
	}
	for _, v := range b {
		bs[v] = true
	}
	if len(as) != len(bs) {
		return false
	}
	for v := range as {
		if !bs[v] {
			return false
		}
	}
	return true
}

func idListText(ids []int64) string {
	set := NormalizeTagSet(ids)
	parts := make([]string, len(set))
	for i, v := range set {
		parts[i] = idText(v)
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// NormalizeTagSet makes a tag set of a list of identifiers: repeats are
// collapsed and the order is ascending (the order of a set is not significant;
// a fixed one makes the body of the write stable).
func NormalizeTagSet(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(ids))
	for _, v := range ids {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func expectText(e Expect) string {
	var parts []string
	if e.Column != 0 {
		parts = append(parts, "column "+idText(e.Column))
	}
	if e.Completed != nil {
		parts = append(parts, "completed "+strconv.FormatBool(*e.Completed))
	}
	if e.TagsSet {
		parts = append(parts, "tags "+idListText(e.Tags))
	}
	return strings.Join(parts, ", ")
}
