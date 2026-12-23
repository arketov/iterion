package weeektest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// KindUnknown is the kind of a request to a route the fake does not
// reproduce.
const KindUnknown client.Kind = -1

// Decision is what the server did with a request.
type Decision string

const (
	// DecisionServed: answered by the state (a 401 for a token the server
	// does not accept included).
	DecisionServed Decision = "served"
	// DecisionInjected: a rule decided the answer.
	DecisionInjected Decision = "injected"
	// DecisionUnknownRoute: a method and path the client has no business
	// with. A client that is right never produces one.
	DecisionUnknownRoute Decision = "unknown route"
)

// Token labels of the journal besides the labels the test gave.
const (
	LabelForeign = "foreign"
	LabelNone    = "none"
)

// Entry is a record of the journal. The value of the token and the headers are
// never in it.
type Entry struct {
	// Seq is the ordinal of the request from 1, without gaps, unique for the
	// life of the World.
	Seq    int
	Method string
	// Path is below the API root.
	Path  string
	Query url.Values
	Body  string
	// HasAuth reports whether an Authorization header came.
	HasAuth bool
	// Token is the label of the accepted token, or "foreign" / "none".
	Token string
	// Kind is the kind of the request, as the client counts them.
	Kind     client.Kind
	Decision Decision
	// Status is the status of the answer; 0 when the connection was cut or
	// the request hung.
	Status int
	// Concurrent is the number of requests being processed at the same time
	// as this one by the same token, itself included.
	Concurrent int
	// TaskID and BoardID are taken from the path and the parameters (0 when
	// the request names none).
	TaskID, BoardID int64
	// ExtraKeys are the keys of the body of a tag write besides `tags`,
	// sorted: a client that is right leaves none.
	ExtraKeys []string
	// Applied tells that a write was applied to the state: it tells "the write
	// was accepted, the answer was lost" from "the write did not arrive". Only
	// meaningful for a write.
	Applied bool
	// At is the moment of the request by the clock of the server.
	At time.Time
}

// Req is a request as the fake sees it.
type Req struct {
	Method string
	// Path is below the API root.
	Path  string
	Query url.Values
	Body  []byte
	// Token is the value of the bearer token; HasAuth tells whether the
	// header was there at all.
	Token   string
	HasAuth bool
}

// Reply is the answer of the fake to a request, before any delay.
type Reply struct {
	Status int
	Header http.Header
	Body   []byte

	// Abort: close the connection, before the headers when AbortAfter is
	// negative, else after that many bytes of Body.
	Abort      bool
	AbortAfter int
	// Hang: do not answer until the client cancels.
	Hang bool
	// Delay is the real time to wait before answering.
	Delay time.Duration

	// Applied: a write was applied to the state.
	Applied bool
	// BadBody: a 2xx answer whose body breaks a parsing rule; the value is the
	// reason the client gives. The in-memory twin turns it into the same
	// contract violation without a wire.
	BadBody string

	// Raw marks an answer a rule dictated, Unsupported an answer the
	// in-memory twin cannot reproduce (an Override, foreign tasks in a list, a
	// raw 2xx body): the twin refuses it loudly.
	Raw         bool
	Unsupported bool
	// Typed is the parsed payload of a served answer, for the in-memory twin:
	// client.Workspace, []client.Project, []client.Board, []client.Column,
	// TasksPage or TaskRead.
	Typed any

	label string
}

// TasksPage is the typed payload of a page of the task list.
type TasksPage struct {
	Tasks   []client.Task
	HasMore bool
}

// TaskRead is the typed payload of the read of one task; Placed tells whether
// the task has a place on the board the reader asked about.
type TaskRead struct {
	Task   client.Task
	Placed bool
}

type route struct {
	kind   client.Kind
	known  bool
	name   string
	taskID int64
}

func classify(method, path string) route {
	if rt, ok := classifyV2(method, path); ok {
		return rt
	}
	seg := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case method == "GET" && path == "/ws":
		return route{client.KindScreen, true, "ws", 0}
	case method == "GET" && path == "/tm/projects":
		return route{client.KindStructure, true, "projects", 0}
	case method == "GET" && path == "/tm/boards":
		return route{client.KindStructure, true, "boards", 0}
	case method == "GET" && path == "/tm/board-columns":
		return route{client.KindStructure, true, "columns", 0}
	case method == "GET" && path == "/tm/tasks":
		return route{client.KindStructure, true, "tasks", 0}
	case method == "GET" && len(seg) == 3 && seg[0] == "tm" && seg[1] == "tasks":
		if id, ok := digitsID(seg[2]); ok {
			return route{client.KindTask, true, "task", id}
		}
	case method == "POST" && len(seg) == 4 && seg[0] == "tm" && seg[1] == "tasks":
		if id, ok := digitsID(seg[2]); ok {
			switch seg[3] {
			case WriteBoardColumn, WriteComplete, WriteUncomplete:
				return route{client.KindWrite, true, seg[3], id}
			}
		}
	}
	return route{KindUnknown, false, "", 0}
}

// classifyV2 classifies the calls 9–14.
func classifyV2(method, path string) (route, bool) {
	seg := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case method == "GET" && path == "/ws/members":
		return route{client.KindScreen, true, "members", 0}, true
	case method == "GET" && path == "/user/me":
		return route{client.KindScreen, true, "me", 0}, true
	case method == "GET" && path == "/ws/tags":
		return route{client.KindStructure, true, "tags", 0}, true
	case method == "PUT" && len(seg) == 3 && seg[0] == "tm" && seg[1] == "tasks":
		if id, ok := digitsID(seg[2]); ok {
			return route{client.KindWrite, true, "settags", id}, true
		}
	case len(seg) == 4 && seg[0] == "tm" && seg[1] == "tasks" && seg[3] == "comments":
		if id, ok := digitsID(seg[2]); ok {
			switch method {
			case "GET":
				return route{client.KindComments, true, "comments", id}, true
			case "POST":
				return route{client.KindWrite, true, "createcomment", id}, true
			}
		}
	}
	return route{}, false
}

func digitsID(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

func (w *World) labelLocked(req Req) string {
	if !req.HasAuth {
		return LabelNone
	}
	if l, ok := w.tokens[req.Token]; ok {
		return l
	}
	return LabelForeign
}

// Serve processes one request: it logs it, runs the rules and their hooks,
// serves it by the state and returns the reply. The caller realizes the
// delay, the hang or the cut of the connection and then calls Done. Requests
// are processed one at a time in the order of their arrival.
func (w *World) Serve(req Req) *Reply {
	w.mu.Lock()
	label := w.labelLocked(req)
	w.inflight[label]++
	concurrent := w.inflight[label]
	w.mu.Unlock()

	w.seq.Lock()
	defer w.seq.Unlock()

	rt := classify(req.Method, req.Path)
	w.mu.Lock()
	boardID, _ := digitsID(req.Query.Get("boardId"))
	w.log = append(w.log, Entry{
		Seq: len(w.log) + 1, Method: req.Method, Path: req.Path, Query: cloneQuery(req.Query),
		Body: string(req.Body), HasAuth: req.HasAuth, Token: w.labelLocked(req),
		Kind: rt.kind, Decision: DecisionServed, Concurrent: concurrent,
		TaskID: rt.taskID, BoardID: boardID, At: w.clock(), ExtraKeys: extraTagKeys(rt, req.Body),
	})
	idx := len(w.log) - 1
	var chosen *Rule
	var firing []*Rule
	for _, r := range w.rules {
		if !r.patternMatches(req.Method, req.Path, req.Query, label) {
			continue
		}
		if !r.fires() {
			continue
		}
		firing = append(firing, r)
		if chosen == nil && r.Action.kind != actNone {
			chosen = r
		}
	}
	w.mu.Unlock()

	for _, r := range firing {
		if r.Before != nil {
			r.Before(w)
		}
	}

	w.mu.Lock()
	rp := w.decideLocked(req, rt, chosen)
	rp.label = label
	var delay time.Duration
	for _, r := range firing {
		delay += r.Delay
	}
	delay += w.delay
	if w.virtual != nil {
		// A virtual delay moves the shared clock instead of waiting.
		w.virtual.Advance(delay)
	} else {
		rp.Delay = delay
	}
	e := &w.log[idx]
	e.Applied = rp.Applied
	e.Status = rp.Status
	if rp.Hang || (rp.Abort && rp.AbortAfter < 0) {
		e.Status = 0
	}
	switch {
	case !rt.known:
		e.Decision = DecisionUnknownRoute
	case rp.Raw || rp.Abort || rp.Hang || (chosen != nil && chosen.Action.kind != actNone):
		e.Decision = DecisionInjected
	}
	w.mu.Unlock()

	for _, r := range firing {
		if r.After != nil {
			r.After(w)
		}
	}
	return rp
}

// Done ends a request; it must be called once per Serve, after the reply was
// delivered (or abandoned).
func (w *World) Done(rp *Reply) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.inflight[rp.label] > 0 {
		w.inflight[rp.label]--
	}
}

func cloneQuery(q url.Values) url.Values {
	out := url.Values{}
	for k, v := range q {
		out[k] = append([]string(nil), v...)
	}
	return out
}

func okReply(body []byte, typed any) *Reply {
	return &Reply{Status: http.StatusOK, Header: jsonHeader(), Body: body, Typed: typed}
}

func jsonReply(status int, v any) *Reply {
	b, _ := json.Marshal(v)
	return &Reply{Status: status, Header: jsonHeader(), Body: b}
}

func failReply(status int, message string, errs map[string][]string) *Reply {
	body := map[string]any{"success": false, "message": message}
	if errs != nil {
		body["errors"] = errs
	}
	return jsonReply(status, body)
}

func (w *World) decideLocked(req Req, rt route, chosen *Rule) *Reply {
	rp := w.answerLocked(req, rt, chosen)
	// An abort cuts the answer whatever it was (a 401 included): the state was
	// served as usual, the connection is closed instead of delivering it.
	if rt.known && chosen != nil && chosen.Action.kind == actAbort {
		rp.Abort, rp.AbortAfter = true, chosen.Action.abortAfter
	}
	return rp
}

func (w *World) answerLocked(req Req, rt route, chosen *Rule) *Reply {
	if !rt.known {
		return failReply(http.StatusNotFound, "Not found", nil)
	}
	if chosen != nil {
		switch a := chosen.Action; a.kind {
		case actRespond:
			h := a.header.Clone()
			if h == nil {
				h = http.Header{}
			}
			return &Reply{Status: a.status, Header: h, Body: []byte(a.body), Raw: true}
		case actHang:
			return &Reply{Hang: true}
		}
	}
	if _, ok := w.tokens[req.Token]; !req.HasAuth || !ok {
		return failReply(http.StatusUnauthorized, "Unauthenticated", nil)
	}
	var rp *Reply
	switch rt.name {
	case "ws":
		rp = w.serveWorkspace()
	case "projects":
		rp = w.serveProjects()
	case "boards":
		rp = w.serveBoards(req.Query)
	case "columns":
		rp = w.serveColumns(req.Query)
	case "tasks":
		rp = w.serveTasks(req.Query)
	case "task":
		rp = w.serveTask(rt.taskID, chosen)
	case "members", "me", "tags", "settags", "comments", "createcomment":
		rp = w.serveV2(req, rt, chosen)
	default:
		rp = w.serveWrite(rt, req.Body, chosen)
	}
	return rp
}

func (w *World) serveWorkspace() *Reply {
	body, _ := json.Marshal(map[string]any{"success": true, "workspace": map[string]any{
		"id": w.wsID, "title": w.wsTitle, "type": "team",
	}})
	return okReply(body, client.Workspace{ID: w.wsID, Title: w.wsTitle})
}

func (w *World) serveProjects() *Reply {
	items := make([]json.RawMessage, 0, len(w.projects))
	typed := make([]client.Project, 0, len(w.projects))
	unsupported := false
	for _, p := range w.projects {
		items = append(items, rawObject(map[string]json.RawMessage{
			"id": jint(p.ID), "name": jstr(p.Name), "title": jstr(p.Name), "status": jint(1),
		}, p.Override))
		typed = append(typed, client.Project{ID: p.ID, Name: nameOr(p.Name, "project", p.ID)})
		unsupported = unsupported || len(p.Override) > 0
	}
	rp := listReply("projects", items, typed)
	rp.Unsupported = unsupported
	return rp
}

func nameOr(name, word string, id int64) string {
	if name == "" {
		return word + " " + strconv.FormatInt(id, 10)
	}
	return name
}

func (w *World) serveBoards(q url.Values) *Reply {
	pid, ok := digitsID(q.Get("projectId"))
	if !ok {
		return failReply(http.StatusUnprocessableEntity, "Validation failed",
			map[string][]string{"projectId": {"The project id field is required."}})
	}
	items := []json.RawMessage{}
	typed := []client.Board{}
	unsupported := false
	for _, b := range w.boards {
		if b.ProjectID != pid {
			continue
		}
		items = append(items, rawObject(map[string]json.RawMessage{
			"id": jint(b.ID), "name": jstr(b.Name), "projectId": jint(b.ProjectID), "isPrivate": jbool(b.IsPrivate),
		}, b.Override))
		typed = append(typed, client.Board{ID: b.ID, Name: b.Name, ProjectID: b.ProjectID, IsPrivate: b.IsPrivate})
		unsupported = unsupported || len(b.Override) > 0
	}
	rp := listReply("boards", items, typed)
	rp.Unsupported = unsupported
	return rp
}

func (w *World) serveColumns(q url.Values) *Reply {
	bid, ok := digitsID(q.Get("boardId"))
	if !ok {
		return failReply(http.StatusUnprocessableEntity, "Validation failed",
			map[string][]string{"boardId": {"The board id field is required."}})
	}
	items := []json.RawMessage{}
	typed := []client.Column{}
	unsupported := false
	for _, c := range w.columns {
		if c.BoardID != bid {
			continue
		}
		items = append(items, rawObject(map[string]json.RawMessage{
			"id": jint(c.ID), "name": jstr(c.Name), "boardId": jint(c.BoardID),
		}, c.Override))
		typed = append(typed, client.Column{ID: c.ID, Name: c.Name, BoardID: c.BoardID})
		unsupported = unsupported || len(c.Override) > 0
	}
	rp := listReply("boardColumns", items, typed)
	rp.Unsupported = unsupported
	return rp
}

func listReply(key string, items []json.RawMessage, typed any) *Reply {
	body, _ := json.Marshal(map[string]any{"success": true, key: items})
	return okReply(body, typed)
}

// defaultPerPage is the size of a page without perPage: the live observation
// of FT-16.
const defaultPerPage = 20

func (w *World) serveTasks(q url.Values) *Reply {
	bid, ok := digitsID(q.Get("boardId"))
	if !ok {
		return failReply(http.StatusUnprocessableEntity, "Validation failed",
			map[string][]string{"boardId": {"The board id field is required."}})
	}
	perPage, offset := defaultPerPage, 0
	if v := q.Get("perPage"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return failReply(http.StatusUnprocessableEntity, "Validation failed",
				map[string][]string{"perPage": {"The per page must be a positive integer."}})
		}
		perPage = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return failReply(http.StatusUnprocessableEntity, "Validation failed",
				map[string][]string{"offset": {"The offset must not be negative."}})
		}
		offset = n
	}
	w.listCalls++
	ids := w.sortedTaskIDs(bid, w.leakForeign)
	if w.order != nil {
		ids = w.order(w.listCalls, ids)
	}
	total := len(ids)
	if offset > total {
		offset = total
	}
	end := offset + perPage
	if end > total {
		end = total
	}
	page := ids[offset:end]
	items := make([]json.RawMessage, 0, len(page))
	typed := make([]client.Task, 0, len(page))
	unsupported := w.leakForeign
	for _, id := range page {
		t, ok := w.tasks[id]
		if !ok {
			continue
		}
		items = append(items, w.renderTask(t))
		ct, placed := typedTask(t, bid)
		if placed {
			typed = append(typed, ct)
		}
		unsupported = unsupported || len(t.Override) > 0
	}
	body, _ := json.Marshal(map[string]any{"success": true, "tasks": items, "hasMore": end < total})
	rp := okReply(body, TasksPage{Tasks: typed, HasMore: end < total})
	rp.Unsupported = unsupported
	return rp
}

func (w *World) serveTask(id int64, chosen *Rule) *Reply {
	t, ok := w.tasks[id]
	if chosen != nil && chosen.Action.kind == actReplaceRead {
		cp := chosen.Action.replace
		t, ok = &cp, true
	}
	if !ok {
		return failReply(http.StatusNotFound, "Task not found", nil)
	}
	body, _ := json.Marshal(map[string]any{"success": true, "task": w.renderTask(t)})
	rp := okReply(body, nil)
	// The reader's board is not part of the request: the twin builds the
	// typed read for its own board from the task.
	rp.Typed = rawTask{spec: *t}
	rp.Unsupported = len(t.Override) > 0
	return rp
}

// rawTask is the typed payload of a read of one task: the twin turns it into
// a TaskRead for the board it asks about.
type rawTask struct{ spec TaskSpec }

func (r rawTask) read(board int64) TaskRead {
	t, placed := typedTask(&r.spec, board)
	return TaskRead{Task: t, Placed: placed}
}

func (w *World) serveWrite(rt route, body []byte, chosen *Rule) *Reply {
	t, ok := w.tasks[rt.taskID]
	if !ok {
		return failReply(http.StatusNotFound, "Task not found", nil)
	}
	noChange := chosen != nil && chosen.Action.kind == actNoChange
	applied := false
	switch rt.name {
	case WriteBoardColumn:
		var in struct {
			BoardColumnID json.Number `json:"boardColumnId"`
		}
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		if err := dec.Decode(&in); err != nil {
			return failReply(http.StatusUnprocessableEntity, "Validation failed",
				map[string][]string{"boardColumnId": {"The body must be a JSON object."}})
		}
		col, okID := digitsID(in.BoardColumnID.String())
		if !okID || col == 0 {
			return failReply(http.StatusUnprocessableEntity, "Validation failed",
				map[string][]string{"boardColumnId": {"The board column id field is required."}})
		}
		if !w.columnExistsLocked(col) || !w.columnOfTaskBoardLocked(t, col) {
			return failReply(http.StatusUnprocessableEntity, "Validation failed",
				map[string][]string{"boardColumnId": {"The selected board column id is invalid."}})
		}
		if !noChange {
			w.moveLocked(rt.taskID, col)
		}
		applied = !noChange
	case WriteComplete:
		if !noChange {
			t.Completed, t.UpdatedAt = true, w.clock()
		}
		applied = !noChange
	case WriteUncomplete:
		if !noChange {
			t.Completed, t.UpdatedAt = false, w.clock()
		}
		applied = !noChange
	}
	rp := okReply(w.successBody(rt.name), nil)
	rp.Applied = applied
	return rp
}

// columnOfTaskBoardLocked tells whether a column belongs to a board the task
// is on: the fake moves a task only inside its own board.
func (w *World) columnOfTaskBoardLocked(t *TaskSpec, col int64) bool {
	for _, c := range w.columns {
		if c.ID != col {
			continue
		}
		for _, p := range t.Places {
			if p.Board == c.BoardID {
				return true
			}
		}
	}
	return false
}

// renderTask builds the JSON of a task by its layout.
func (w *World) renderTask(t *TaskSpec) json.RawMessage {
	f := map[string]json.RawMessage{
		"id":          jint(t.ID),
		"title":       jstr(t.Title),
		"description": jstr(t.Description),
		"isCompleted": jbool(t.Completed),
		"isDeleted":   jbool(t.Deleted),
		"updatedAt":   jstr(w.stamp(t.UpdatedAt)),
		// Fields the client takes from nowhere: they must be ignored.
		"projectId": jint(1), "subTasks": json.RawMessage("[]"),
		"priority": jint(0), "type": jstr("action"),
	}
	switch {
	case t.AssigneesAbsent:
	case t.AssigneesNull:
		f["assignees"] = jnull
	default:
		items := make([]json.RawMessage, 0, len(t.Assignees))
		for _, a := range t.Assignees {
			items = append(items, jstr(a))
		}
		b, _ := json.Marshal(items)
		f["assignees"] = b
	}
	if !t.TagsAbsent {
		ids := t.Tags
		if ids == nil {
			ids = []int64{}
		}
		b, _ := json.Marshal(ids)
		f["tags"] = b
	}
	if t.ParentID != 0 {
		f["parentId"] = jint(t.ParentID)
	} else {
		f["parentId"] = jnull
	}
	locations := func() json.RawMessage {
		var parts []string
		for _, p := range t.Places {
			col := "null"
			if p.Column != 0 {
				col = strconv.FormatInt(p.Column, 10)
			}
			parts = append(parts, `{"boardId":`+strconv.FormatInt(p.Board, 10)+`,"boardColumnId":`+col+`}`)
		}
		return json.RawMessage("[" + strings.Join(parts, ",") + "]")
	}
	top := func(col int64) {
		if len(t.Places) == 0 {
			return
		}
		f["boardId"] = jint(t.Places[0].Board)
		if col == 0 {
			f["boardColumnId"] = jnull
		} else {
			f["boardColumnId"] = jint(col)
		}
	}
	first := int64(0)
	if len(t.Places) > 0 {
		first = t.Places[0].Column
	}
	switch t.Layout {
	case LayoutBoth:
		f["locations"] = locations()
		top(first)
	case LayoutTopOnly:
		top(first)
	case LayoutLocationsOnly:
		f["locations"] = locations()
	case LayoutDiverging:
		f["locations"] = locations()
		top(first + 1000000)
	}
	return rawObject(f, t.Override)
}

// typedTask is the client's parsing of a task, computed from the state: the
// column of the task on board by the placement rule.
func typedTask(t *TaskSpec, board int64) (client.Task, bool) {
	out := client.Task{
		ID: t.ID, ParentID: t.ParentID, Title: t.Title, Description: t.Description,
		Completed: t.Completed, Deleted: t.Deleted, UpdatedAt: t.UpdatedAt.UTC().Round(0),
	}
	if !t.AssigneesAbsent {
		out.AssigneesKnown = true
		if !t.AssigneesNull {
			for _, a := range t.Assignees {
				out.Assignees = append(out.Assignees, strings.ToLower(strings.TrimSpace(a)))
			}
		}
	}
	if !t.TagsAbsent {
		out.TagsKnown = true
		out.Tags = append(out.Tags, t.Tags...)
	}
	for _, p := range t.Places {
		if p.Board == board {
			out.ColumnID = p.Column
			return out, true
		}
	}
	return out, false
}

// extraTagKeys lists the keys of the body of a tag write besides `tags`.
func extraTagKeys(rt route, body []byte) []string {
	if !rt.known || rt.name != "settags" {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return nil
	}
	var out []string
	for k := range m {
		if k != "tags" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
