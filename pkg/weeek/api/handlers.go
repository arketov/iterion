package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/ops"
	"github.com/arketov/iterion/pkg/weeek/reconcile"
)

// maxBody is the general limit of the size of a request body of the server.
const maxBody = 10 << 20

// decode reads the body strictly: an unknown field is refused with its name
// (a field silently dropped changes nothing while the operator believes
// otherwise), a second value after the body is refused, and a type that does
// not fit names the field and never the value (the body of R2 holds the
// token). It writes the 400 itself.
func (a *API) decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		a.fail(w, r, invalid(readReason(err)))
		return false
	}
	if _, err := dec.Token(); err != io.EOF {
		a.fail(w, r, invalid("unexpected content after the JSON body"))
		return false
	}
	return true
}

// readReason words a decoding failure without the value that caused it.
func readReason(err error) string {
	var typ *json.UnmarshalTypeError
	var syn *json.SyntaxError
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, io.EOF):
		return "the body is empty"
	case errors.As(err, &typ):
		if typ.Field != "" {
			return "the field " + strconv.Quote(typ.Field) + " has the wrong type"
		}
		return "the body has the wrong type"
	case errors.As(err, &syn), errors.Is(err, io.ErrUnexpectedEOF):
		return "the body is not valid JSON"
	case errors.As(err, &tooBig):
		return "the body is too large"
	}
	// An unknown field: the text names the field and nothing of the values.
	return err.Error()
}

// show is R1.
func (a *API) show(w http.ResponseWriter, r *http.Request, key string) {
	doc, err := a.d.Ops.State(r.Context(), key)
	if err != nil {
		a.failErr(w, r, err, false)
		return
	}
	a.d.WriteJSON(w, r, http.StatusOK, doc)
}

// putToken is R2.
func (a *API) putToken(w http.ResponseWriter, r *http.Request, key string) {
	var req WeeekTokenRequest
	if !a.decode(w, r, &req) {
		return
	}
	actor := ""
	if a.d.Actor != nil {
		actor = a.d.Actor(r)
	}
	doc, saved, err := a.d.Ops.SetToken(r.Context(), key, req.Token, actor)
	if err != nil {
		a.failErr(w, r, err, true)
		return
	}
	a.audit(r, key, actionTokenSaved, targetToken, map[string]any{"replaced": saved.Replaced, "resumed": saved.Resumed})
	a.d.WriteJSON(w, r, http.StatusOK, doc)
}

// idParam reads a required identifier from the query: digits only, from 1 to
// the largest identifier a JSON number carries.
func idParam(r *http.Request, name string) (int64, problem, bool) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return 0, invalid("the query parameter " + name + " is required"), false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, invalid("the query parameter " + name + " must be an integer from 1 to " + strconv.FormatInt(binding.MaxID, 10)), false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 || n > binding.MaxID {
		return 0, invalid("the query parameter " + name + " must be an integer from 1 to " + strconv.FormatInt(binding.MaxID, 10)), false
	}
	return n, problem{}, true
}

// projects is R3.
func (a *API) projects(w http.ResponseWriter, r *http.Request, key string) {
	list, err := a.d.Ops.Projects(r.Context(), key)
	if err != nil {
		a.failErr(w, r, err, false)
		return
	}
	out := WeeekProjects{Projects: make([]WeeekProject, 0, len(list))}
	for _, p := range list {
		out.Projects = append(out.Projects, WeeekProject{ID: p.ID, Name: p.Name})
	}
	a.d.WriteJSON(w, r, http.StatusOK, out)
}

// columns is R5.
func (a *API) columns(w http.ResponseWriter, r *http.Request, key string) {
	id, p, ok := idParam(r, "project_id")
	if !ok {
		a.fail(w, r, p)
		return
	}
	union, unread, err := a.d.Ops.Columns(r.Context(), key, id)
	if err != nil {
		a.failErr(w, r, err, false)
		return
	}
	a.d.WriteJSON(w, r, http.StatusOK, ColumnsAnswer(union, unread))
}

// ColumnsAnswer is the body of R5: what a server writes, and the local branch
// of the CLI prints.
func ColumnsAnswer(union reconcile.ColumnUnion, unread []ops.UnreadBoard) WeeekColumns {
	out := WeeekColumns{Columns: make([]WeeekColumn, 0, len(union.Names)), Complete: union.Complete}
	for _, n := range union.Names {
		c := WeeekColumn{Name: n.Name, Boards: make([]WeeekColumnBoard, 0, len(n.Boards)), Duplicate: n.Duplicate}
		for _, b := range n.Boards {
			c.Boards = append(c.Boards, WeeekColumnBoard{ID: b.BoardID, Name: b.BoardName, Count: b.Columns})
		}
		out.Columns = append(out.Columns, c)
	}
	for _, b := range unread {
		out.UnreadBoards = append(out.UnreadBoards, WeeekUnreadBoard{ID: b.ID, Name: b.Name, ErrorCode: classify(b.Err, false).code})
	}
	return out
}

// members is R11.
func (a *API) members(w http.ResponseWriter, r *http.Request, key string) {
	list, err := a.d.Ops.Members(r.Context(), key)
	if err != nil {
		a.failErr(w, r, err, false)
		return
	}
	out := WeeekMembers{Members: make([]WeeekMember, 0, len(list))}
	for _, m := range list {
		out.Members = append(out.Members, WeeekMember{ID: m.ID, Name: m.Name, Owner: m.Owner})
	}
	a.d.WriteJSON(w, r, http.StatusOK, out)
}

// tags is R12.
func (a *API) tags(w http.ResponseWriter, r *http.Request, key string) {
	list, err := a.d.Ops.Tags(r.Context(), key)
	if err != nil {
		a.failErr(w, r, err, false)
		return
	}
	out := WeeekTags{Tags: make([]WeeekTag, 0, len(list))}
	for _, t := range list {
		out.Tags = append(out.Tags, WeeekTag{ID: t.ID, Title: t.Title})
	}
	a.d.WriteJSON(w, r, http.StatusOK, out)
}

// settings reads the body of R6 and R7. project_id is required; a missing or
// null interval is the default and an explicit 0 stays 0 (the first layer
// refuses it); a missing list of members stays missing, the operation decides
// what it means; the rest is as the binding record reads it.
func (a *API) settings(w http.ResponseWriter, r *http.Request) (ops.Settings, bool) {
	var req WeeekSettings
	if !a.decode(w, r, &req) {
		return ops.Settings{}, false
	}
	if req.ProjectID == nil {
		a.fail(w, r, invalid("project_id is required"))
		return ops.Settings{}, false
	}
	return OperationSettings(req), true
}

// OperationSettings turns a body of R6 or R7 that names its project into the
// settings of the operation: the handlers and the local branch of the CLI read
// a body the same way.
func OperationSettings(req WeeekSettings) ops.Settings {
	s := ops.Settings{
		ProjectID:           *req.ProjectID,
		AssigneeFilter:      req.AssigneeFilter,
		MarkCompletedOnDone: req.MarkCompletedOnDone,
		CloseOnCompleted:    req.CloseOnCompleted,
		CommentsFromWeeek:   req.CommentsFromWeeek,
		CommentsToWeeek:     req.CommentsToWeeek,
		CommentPrefix:       req.CommentPrefix,
		IntervalSeconds:     binding.DefaultIntervalSeconds,
	}
	if req.IntervalSeconds != nil {
		s.IntervalSeconds = *req.IntervalSeconds
	}
	for _, row := range req.ImportRules {
		s.ImportRules = append(s.ImportRules, binding.ImportRule{ColumnName: row.ColumnName, State: row.State})
	}
	if req.AssigneeMembers != nil {
		ids := make([]string, 0, len(*req.AssigneeMembers))
		for _, m := range *req.AssigneeMembers {
			ids = append(ids, m.ID)
		}
		s.AssigneeMembers = &ids
	}
	for _, row := range req.StatusMap {
		s.StatusMap = append(s.StatusMap, binding.StatusRow{State: row.State, ColumnName: row.ColumnName})
	}
	for _, row := range req.TagMap {
		s.TagMap = append(s.TagMap, ops.TagSetting{TagID: row.TagID, Label: row.Label})
	}
	return s
}

// savedMeta is what the audit line of a save of the settings says: numbers and
// flags, no names and no template.
func savedMeta(s ops.SettingsSaved) map[string]any {
	return map[string]any{
		"import_rules": s.ImportRules, "status_map_rows": s.StatusMapRows, "tag_map_rows": s.TagMapRows,
		"assignee_members": s.AssigneeMembers, "assignee_filter": s.AssigneeFilter,
		"mark_completed_on_done": s.MarkCompletedOnDone, "close_on_completed": s.CloseOnCompleted,
		"comments_from_weeek": s.CommentsFromWeeek, "comments_to_weeek": s.CommentsToWeeek,
		"interval_seconds": s.IntervalSeconds,
	}
}

// create is R6.
func (a *API) create(w http.ResponseWriter, r *http.Request, key string) {
	s, ok := a.settings(w, r)
	if !ok {
		return
	}
	doc, saved, err := a.d.Ops.Create(r.Context(), key, s)
	if err != nil {
		a.failErr(w, r, err, false)
		return
	}
	a.audit(r, key, actionBindingCreated, targetBinding, savedMeta(saved))
	a.d.WriteJSON(w, r, http.StatusCreated, doc)
}

// update is R7.
func (a *API) update(w http.ResponseWriter, r *http.Request, key string) {
	s, ok := a.settings(w, r)
	if !ok {
		return
	}
	doc, saved, err := a.d.Ops.Update(r.Context(), key, s)
	if err != nil {
		a.failErr(w, r, err, false)
		return
	}
	meta := savedMeta(saved)
	meta["address_changed"] = saved.AddressChanged
	a.audit(r, key, actionBindingUpdated, targetBinding, meta)
	a.d.WriteJSON(w, r, http.StatusOK, doc)
}

// enable is R8.
func (a *API) enable(w http.ResponseWriter, r *http.Request, key string) {
	doc, sw, err := a.d.Ops.Enable(r.Context(), key)
	if err != nil {
		a.failErr(w, r, err, false)
		return
	}
	if sw.Changed {
		meta := map[string]any{"was": sw.Was}
		if sw.Reason != "" {
			meta["reason"] = sw.Reason
		}
		a.audit(r, key, actionBindingEnabled, targetBinding, meta)
	}
	a.d.WriteJSON(w, r, http.StatusOK, doc)
}

// disable is R9.
func (a *API) disable(w http.ResponseWriter, r *http.Request, key string) {
	doc, sw, err := a.d.Ops.Disable(r.Context(), key)
	if err != nil {
		a.failErr(w, r, err, false)
		return
	}
	if sw.Changed {
		a.audit(r, key, actionBindingOff, targetBinding, map[string]any{"was": sw.Was})
	}
	a.d.WriteJSON(w, r, http.StatusOK, doc)
}

// remove is R10.
func (a *API) remove(w http.ResponseWriter, r *http.Request, key string) {
	del, err := a.d.Ops.Delete(r.Context(), key)
	if del.Token {
		a.audit(r, key, actionTokenDeleted, targetToken, nil)
	}
	if err != nil {
		a.failErr(w, r, err, false)
		return
	}
	if del.Binding {
		a.audit(r, key, actionBindingDeleted, targetBinding, nil)
	}
	a.d.WriteJSON(w, r, http.StatusNoContent, nil)
}
