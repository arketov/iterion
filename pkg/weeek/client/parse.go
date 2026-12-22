package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// MaxID is the largest identifier accepted: 2^53−1, the largest integer a
// TypeScript studio and any REST client read without loss.
const MaxID int64 = 9007199254740991

// Workspace is the answer of the token check.
type Workspace struct {
	// ID is kept as text: the workspace identifier is not one of the numeric
	// identifiers of FT-3 and is only displayed.
	ID    string
	Title string
}

// Project is a project of the token.
type Project struct {
	ID   int64
	Name string
}

// Board is a board of a project.
type Board struct {
	ID        int64
	Name      string
	ProjectID int64
	IsPrivate bool
}

// Column is a column of a board.
type Column struct {
	ID      int64
	Name    string
	BoardID int64
}

// Task is a task as the client takes it from WEEEK (client spec, "Что клиент
// берёт из задачи").
type Task struct {
	ID int64
	// ParentID is the parent task; 0 when there is none.
	ParentID    int64
	Title       string
	Description string
	Completed   bool
	Deleted     bool
	// UpdatedAt is the modification time; zero when WEEEK gave none or one
	// that is not RFC 3339 ("time unknown").
	UpdatedAt time.Time
	// ColumnID is the column of the task on the board of the read; 0 means the
	// task is on the board without a column.
	ColumnID int64
	// AssigneesKnown is false when the answer had no assignees key ("no data
	// about assignees": no decision by assignee is taken); a null is known and
	// empty. Assignees are participant identifiers, lower-cased.
	AssigneesKnown bool
	Assignees      []string
	// TagsKnown is false when the answer had no tags key; Tags are the
	// identifiers of the tags of the task.
	TagsKnown bool
	Tags      []int64
}

// SkippedTask is a task of a list that could not be parsed: it is skipped as
// a whole, and the reason goes to the pass log.
type SkippedTask struct {
	// ID is the task identifier when it was readable, else 0.
	ID     int64
	Reason string
}

// Fixed reasons of a skipped task.
const (
	SkipNotObject       = "the task is not a JSON object"
	SkipInvalidID       = "the task has no valid id"
	SkipCompleted       = "isCompleted is missing or is not a boolean (or 0 and 1)"
	SkipDeleted         = "isDeleted is missing or is not a boolean (or 0 and 1)"
	SkipParent          = "parentId is present but not a valid id"
	SkipFieldType       = "a field of the task has a wrong type"
	SkipNotOnBoard      = "the task has no place on the binding board"
	SkipLocationsFormat = "locations is not a list of places"
	SkipAssignees       = "assignees is present but is not a list of identifier strings"
	SkipTags            = "tags is present but is not a list of tag identifiers"
)

// badResponse is a response that breaks the parsing rules; the class is
// decided by the call (contract violation on a read, write not confirmed on
// the calls 6–9).
type badResponse string

func (b badResponse) Error() string { return string(b) }

// parseID reads an identifier without a pass through a floating-point
// number: only a positive whole number written with digits, up to 2^53−1.
func parseID(raw json.RawMessage) (int64, bool) {
	s := string(raw)
	if s == "" || len(s) > 16 || !isDigits(s) || s[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1 || n > MaxID {
		return 0, false
	}
	return n, true
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// parseBool reads a logical value as JSON true/false or as the numbers 0 and
// 1.
func parseBool(raw json.RawMessage) (val, ok bool) {
	switch string(bytes.TrimSpace(raw)) {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	}
	return false, false
}

func parseObject(body []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	var obj map[string]json.RawMessage
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, badResponse("the body is not a JSON object")
	}
	if dec.More() {
		return nil, badResponse("the body has data after the JSON object")
	}
	return obj, nil
}

// optString reads an optional string: absent or null is "no value" (""); any
// other type is a defect.
func optString(obj map[string]json.RawMessage, key string) (string, bool) {
	raw, present := obj[key]
	if !present || isNull(raw) {
		return "", true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

func parseList(obj map[string]json.RawMessage, key string) ([]json.RawMessage, error) {
	raw, ok := obj[key]
	if !ok || isNull(raw) {
		return nil, badResponse("the response has no " + key)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, badResponse(key + " is not a list")
	}
	return items, nil
}

// noMore checks that a list without pagination does not announce more.
func noMore(obj map[string]json.RawMessage) error {
	if raw, ok := obj["hasMore"]; ok {
		if v, isBool := parseBool(raw); !isBool || v {
			return badResponse("a list without pagination announces more items")
		}
	}
	return nil
}

func parseWorkspace(obj map[string]json.RawMessage) (Workspace, error) {
	raw, ok := obj["workspace"]
	if !ok || isNull(raw) {
		return Workspace{}, badResponse("the response has no workspace")
	}
	var ws map[string]json.RawMessage
	if err := json.Unmarshal(raw, &ws); err != nil || ws == nil {
		return Workspace{}, badResponse("workspace is not an object")
	}
	var out Workspace
	if rawID, ok := ws["id"]; ok && !isNull(rawID) {
		var s string
		if err := json.Unmarshal(rawID, &s); err == nil {
			out.ID = s
		} else if id, okID := parseID(rawID); okID {
			out.ID = strconv.FormatInt(id, 10)
		} else {
			return Workspace{}, badResponse("workspace.id is neither a string nor an identifier")
		}
	}
	title, ok := optString(ws, "title")
	if !ok {
		return Workspace{}, badResponse("workspace.title is not a string")
	}
	out.Title = title
	return out, nil
}

func parseProjects(obj map[string]json.RawMessage) ([]Project, error) {
	items, err := parseList(obj, "projects")
	if err != nil {
		return nil, err
	}
	if err := noMore(obj); err != nil {
		return nil, err
	}
	out := make([]Project, 0, len(items))
	for _, it := range items {
		var m map[string]json.RawMessage
		if json.Unmarshal(it, &m) != nil || m == nil {
			return nil, badResponse("a project is not an object")
		}
		id, ok := parseID(m["id"])
		if !ok {
			return nil, badResponse("a project has an invalid id")
		}
		name, ok := optString(m, "name")
		if !ok {
			return nil, badResponse("a project name is not a string")
		}
		if name == "" {
			name = "project " + strconv.FormatInt(id, 10)
		}
		out = append(out, Project{ID: id, Name: name})
	}
	return out, nil
}

func parseBoards(obj map[string]json.RawMessage, projectID int64) ([]Board, error) {
	items, err := parseList(obj, "boards")
	if err != nil {
		return nil, err
	}
	if err := noMore(obj); err != nil {
		return nil, err
	}
	out := make([]Board, 0, len(items))
	for _, it := range items {
		var m map[string]json.RawMessage
		if json.Unmarshal(it, &m) != nil || m == nil {
			return nil, badResponse("a board is not an object")
		}
		id, ok := parseID(m["id"])
		if !ok {
			return nil, badResponse("a board has an invalid id")
		}
		b := Board{ID: id, ProjectID: projectID}
		if raw, present := m["projectId"]; present && !isNull(raw) {
			if b.ProjectID, ok = parseID(raw); !ok {
				return nil, badResponse("a board has an invalid projectId")
			}
		}
		if b.Name, ok = optString(m, "name"); !ok {
			return nil, badResponse("a board name is not a string")
		}
		if raw, present := m["isPrivate"]; present && !isNull(raw) {
			if b.IsPrivate, ok = parseBool(raw); !ok {
				return nil, badResponse("isPrivate of a board is not a boolean")
			}
		}
		out = append(out, b)
	}
	return out, nil
}

func parseColumns(obj map[string]json.RawMessage, boardID int64) ([]Column, error) {
	items, err := parseList(obj, "boardColumns")
	if err != nil {
		return nil, err
	}
	if err := noMore(obj); err != nil {
		return nil, err
	}
	out := make([]Column, 0, len(items))
	for _, it := range items {
		var m map[string]json.RawMessage
		if json.Unmarshal(it, &m) != nil || m == nil {
			return nil, badResponse("a column is not an object")
		}
		id, ok := parseID(m["id"])
		if !ok {
			return nil, badResponse("a column has an invalid id")
		}
		c := Column{ID: id, BoardID: boardID}
		if raw, present := m["boardId"]; present && !isNull(raw) {
			if c.BoardID, ok = parseID(raw); !ok {
				return nil, badResponse("a column has an invalid boardId")
			}
		}
		if c.Name, ok = optString(m, "name"); !ok {
			return nil, badResponse("a column name is not a string")
		}
		out = append(out, c)
	}
	return out, nil
}

// parseTask reads one task of a list or of the confirming read. The column of
// the task is taken for boardID by the rule of the client spec, "Столбец
// задачи на доске привязки". It returns a non-empty skip reason when the task
// cannot be parsed; placed is false when the task has no place on boardID
// (then the reason is SkipNotOnBoard and the rest of the task is filled in,
// which the confirming read uses).
func parseTask(raw json.RawMessage, boardID int64) (t Task, placed bool, skip string) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return Task{}, false, SkipNotObject
	}
	id, ok := parseID(m["id"])
	if !ok {
		return Task{}, false, SkipInvalidID
	}
	t.ID = id
	if t.Completed, ok = parseBool(m["isCompleted"]); !ok {
		return t, false, SkipCompleted
	}
	if t.Deleted, ok = parseBool(m["isDeleted"]); !ok {
		return t, false, SkipDeleted
	}
	if raw, present := m["parentId"]; present && !isNull(raw) {
		if t.ParentID, ok = parseID(raw); !ok {
			return t, false, SkipParent
		}
	}
	if t.Title, ok = optString(m, "title"); !ok {
		return t, false, SkipFieldType
	}
	if t.Description, ok = optString(m, "description"); !ok {
		return t, false, SkipFieldType
	}
	if raw, present := m["updatedAt"]; present && !isNull(raw) {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return t, false, SkipFieldType
		}
		if at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s)); err == nil {
			t.UpdatedAt = at
		}
	}
	if raw, present := m["assignees"]; present {
		t.AssigneesKnown = true
		if !isNull(raw) {
			var items []json.RawMessage
			if json.Unmarshal(raw, &items) != nil {
				return t, false, SkipAssignees
			}
			for _, it := range items {
				id, ok := parseStringID(it)
				if !ok {
					return t, false, SkipAssignees
				}
				t.Assignees = append(t.Assignees, id)
			}
		}
	}
	if raw, present := m["tags"]; present {
		t.TagsKnown = true
		if !isNull(raw) {
			var items []json.RawMessage
			if json.Unmarshal(raw, &items) != nil {
				return t, false, SkipTags
			}
			for _, it := range items {
				id, ok := parseID(it)
				if !ok {
					return t, false, SkipTags
				}
				t.Tags = append(t.Tags, id)
			}
		}
	}
	col, placed, why := taskColumn(m, boardID)
	if why != "" {
		return t, false, why
	}
	t.ColumnID = col
	if !placed {
		return t, false, SkipNotOnBoard
	}
	return t, true, ""
}

// taskColumn applies the placement rule: the entry of locations for the
// board of the read wins; else the top-level boardId/boardColumnId when boardId
// is that board; else the task is not on the board.
func taskColumn(m map[string]json.RawMessage, boardID int64) (col int64, placed bool, why string) {
	if raw, present := m["locations"]; present && !isNull(raw) {
		var locs []json.RawMessage
		if json.Unmarshal(raw, &locs) != nil {
			return 0, false, SkipLocationsFormat
		}
		for _, l := range locs {
			var lm map[string]json.RawMessage
			if json.Unmarshal(l, &lm) != nil || lm == nil {
				return 0, false, SkipLocationsFormat
			}
			bid, ok := parseID(lm["boardId"])
			if !ok || bid != boardID {
				continue
			}
			rc, present := lm["boardColumnId"]
			if !present || isNull(rc) {
				return 0, true, ""
			}
			c, ok := parseID(rc)
			if !ok {
				return 0, false, SkipFieldType
			}
			return c, true, ""
		}
	}
	if bid, ok := parseID(m["boardId"]); ok && bid == boardID {
		rc, present := m["boardColumnId"]
		if present {
			if isNull(rc) {
				return 0, true, ""
			}
			c, ok := parseID(rc)
			if !ok {
				return 0, false, SkipFieldType
			}
			return c, true, ""
		}
	}
	return 0, false, ""
}

// parseAck evaluates the answer of a write: the key success or sucess (the
// spelling of the reference) must be present, and every present one true.
func parseAck(obj map[string]json.RawMessage) error {
	found := false
	for _, key := range []string{"success", "sucess"} {
		raw, ok := obj[key]
		if !ok {
			continue
		}
		v, isBool := parseBool(raw)
		if !isBool || strings.TrimSpace(string(raw)) == "1" || strings.TrimSpace(string(raw)) == "0" {
			return badResponse(key + " of a write is not a boolean")
		}
		if !v {
			return errAckFalse
		}
		found = true
	}
	if !found {
		return badResponse("the answer of a write has no success key")
	}
	return nil
}

var errAckFalse = errors.New("the write was refused")
