package ops

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/arketov/iterion/pkg/weeek/binding"
)

// Settings are the settings the operator sends (R6, R7): what the binding
// record calls Settings, without the cache of the names — the names are
// written from the reads the operation itself made. IntervalSeconds is final:
// the caller applies the default of an absent interval, and 0 is refused.
type Settings struct {
	ProjectID       int64
	BoardID         int64
	Mapping         []MapRow
	EntryState      string
	IntervalSeconds int
}

// MapRow is one row of the map as the operator sends it.
type MapRow struct {
	State    string
	ColumnID int64
}

// SettingsSaved says what a replacement of the settings changed, for the audit
// line of the action.
type SettingsSaved struct {
	// AddressChanged: the project or the board is not the previous one (false
	// for a creation).
	AddressChanged bool
	MappingRows    int
	EntryState     string
	IntervalSecs   int
}

// Create creates the binding of the key, disabled (R6). A key that already has
// a binding is binding.ErrExists, and nothing is read from WEEEK for it.
func (o *Ops) Create(ctx context.Context, key string, s Settings) (WeeekState, SettingsSaved, error) {
	return o.save(ctx, key, s, false)
}

// Update replaces the settings of the existing binding whole (R7); the
// enabled flag, the suspension, the watermark, the lease and the results stay
// as they were except where a change of the address ends the history of the
// old board.
func (o *Ops) Update(ctx context.Context, key string, s Settings) (WeeekState, SettingsSaved, error) {
	return o.save(ctx, key, s, true)
}

// save is the one operation "save the settings" of R6 and R7: the first layer
// of the checks, what changed, the reads of the second layer for the changed
// part only, the violations as one list, then one write ("Сохранение
// настроек").
func (o *Ops) save(ctx context.Context, key string, in Settings, replace bool) (WeeekState, SettingsSaved, error) {
	var saved SettingsSaved
	ctx, cancel := o.scope(ctx, key, true)
	defer cancel()

	next := binding.Settings{
		ProjectID: in.ProjectID, BoardID: in.BoardID, EntryState: in.EntryState, IntervalSeconds: in.IntervalSeconds,
	}
	for _, r := range in.Mapping {
		next.Mapping = append(next.Mapping, binding.MapRow{State: r.State, ColumnID: r.ColumnID})
	}
	// These are v1 settings: the entry state has its default, which also makes
	// the record check them as v1 settings (a board is required even with an
	// empty map). The interval is final as the caller sent it: an explicit 0
	// is a violation (interval_too_short), not "not set" — the caller that
	// means "not set" sends the default.
	if next.EntryState == "" {
		next.EntryState = binding.DefaultEntryState
	}
	interval := next.IntervalSeconds
	next = next.WithDefaults()
	next.IntervalSeconds = interval
	saved.MappingRows, saved.EntryState, saved.IntervalSecs = len(next.Mapping), next.EntryState, next.IntervalSeconds

	// Layer 1: the record on its own. Its violations end the operation: the
	// reads of layer 2 need valid identifiers.
	if err := next.Validate(key); err != nil {
		return WeeekState{}, saved, err
	}

	prev, err := o.d.Bindings.Get(ctx, key)
	switch {
	case err == nil && !replace:
		return WeeekState{}, saved, binding.ErrExists
	case err == nil:
	case errors.Is(err, binding.ErrNotFound) && !replace:
	default:
		return WeeekState{}, saved, err
	}
	hasPrev := err == nil
	if hasPrev {
		saved.AddressChanged = prev.ProjectID != next.ProjectID || prev.BoardID != next.BoardID
	}

	if err := o.checkSecondLayer(ctx, key, prev, hasPrev, &next); err != nil {
		return WeeekState{}, saved, o.deadline(ctx, err)
	}

	rest, stop := o.scope(context.WithoutCancel(ctx), key, false)
	defer stop()
	var b binding.Binding
	if replace {
		b, err = o.d.Bindings.UpdateSettings(rest, key, next)
	} else {
		b, err = o.d.Bindings.Create(rest, key, next)
	}
	if err != nil {
		return WeeekState{}, saved, err
	}
	return o.document(rest, key, &b), saved, nil
}

// changedRows are the indices of the rows of the new map that are new or
// changed: the pair (state, column) is not in the previous map; after a change
// of the board all of them are.
func changedRows(prev binding.Binding, hasPrev, boardChanged bool, rows []binding.MapRow) []int {
	var out []int
	for i, r := range rows {
		if !hasPrev || boardChanged || !prevHasRow(prev.Mapping, r) {
			out = append(out, i)
		}
	}
	return out
}

func prevHasRow(rows []binding.MapRow, r binding.MapRow) bool {
	for _, p := range rows {
		if p.State == r.State && p.ColumnID == r.ColumnID {
			return true
		}
	}
	return false
}

// checkSecondLayer runs the checks that need data from outside, only for the
// part of the settings that changed, and fills the cache of the names from the
// reads it made. It returns a *binding.ValidationError listing every
// violation (not the first one only), or the error of a read.
func (o *Ops) checkSecondLayer(ctx context.Context, key string, prev binding.Binding, hasPrev bool, next *binding.Settings) error {
	projectChanged := !hasPrev || prev.ProjectID != next.ProjectID
	boardChanged := !hasPrev || prev.BoardID != next.BoardID
	rows := changedRows(prev, hasPrev, boardChanged, next.Mapping)
	entryChanged := !hasPrev || prev.EntryState != next.EntryState

	// The cache of the names: what was not read stays as it was, and the names
	// of the old project or board are not the new one's.
	next.ProjectName, next.BoardName = "", ""
	if hasPrev {
		if !projectChanged {
			next.ProjectName = prev.ProjectName
		}
		if !boardChanged {
			next.BoardName = prev.BoardName
			for i := range next.Mapping {
				next.Mapping[i].ColumnName = prevColumnName(prev.Mapping, next.Mapping[i].ColumnID)
			}
		}
	}

	needProjects := projectChanged
	needBoards := projectChanged || boardChanged
	needColumns := boardChanged || len(rows) > 0
	needStates := len(rows) > 0 || entryChanged
	if !needProjects && !needBoards && !needColumns && !needStates {
		return nil
	}

	var vs []binding.Violation
	add := func(code, field, format string, args ...any) {
		vs = append(vs, binding.Violation{Code: code, Field: field, Message: fmt.Sprintf(format, args...)})
	}

	if needProjects || needBoards || needColumns {
		tm, err := o.tokens(key)
		if err != nil {
			return err
		}
		cl := o.newClient(tm)
		defer closeClient(cl)
		projectFound, boardFound := true, true
		if needProjects {
			projects, err := cl.Projects(ctx)
			if err != nil {
				return err
			}
			projectFound = false
			for _, p := range projects {
				if p.ID == next.ProjectID {
					projectFound, next.ProjectName = true, p.Name
					break
				}
			}
			if !projectFound {
				add("project_not_found", "project_id", "project %d is not among the projects of the token", next.ProjectID)
			}
		}
		if needBoards && projectFound {
			boards, err := cl.Boards(ctx, next.ProjectID)
			if err != nil {
				return err
			}
			boardFound = false
			for _, b := range boards {
				if b.ID == next.BoardID {
					boardFound, next.BoardName = true, b.Name
					break
				}
			}
			if !boardFound {
				add("board_not_in_project", "board_id", "board %d is not among the boards of project %d", next.BoardID, next.ProjectID)
			}
		}
		if needColumns && projectFound && boardFound {
			columns, err := cl.Columns(ctx, next.BoardID)
			if err != nil {
				return err
			}
			byID := make(map[int64]string, len(columns))
			for _, c := range columns {
				byID[c.ID] = c.Name
			}
			for _, i := range rows {
				if _, ok := byID[next.Mapping[i].ColumnID]; !ok {
					add("column_not_on_board", "mapping["+strconv.Itoa(i)+"].column_id",
						"column %d is not a column of board %d", next.Mapping[i].ColumnID, next.BoardID)
				}
			}
			// The names of the columns found are cached.
			for i := range next.Mapping {
				if name, ok := byID[next.Mapping[i].ColumnID]; ok {
					next.Mapping[i].ColumnName = name
				}
			}
		}
	}

	if needStates {
		states, err := o.nativeStates(key)
		if err != nil {
			return err
		}
		for _, i := range rows {
			if !states[next.Mapping[i].State] {
				add("state_not_on_board", "mapping["+strconv.Itoa(i)+"].state",
					"state %q is not a state of the native board", next.Mapping[i].State)
			}
		}
		if entryChanged && !states[next.EntryState] {
			add("state_not_on_board", "entry_state", "state %q is not a state of the native board", next.EntryState)
		}
	}

	if len(vs) > 0 {
		return &binding.ValidationError{Violations: vs}
	}
	return nil
}

func prevColumnName(rows []binding.MapRow, column int64) string {
	for _, r := range rows {
		if r.ColumnID == column {
			return r.ColumnName
		}
	}
	return ""
}

// nativeStates reads the names of the states of the native board at this
// moment. A board that cannot be read is ErrNativeBoardUnavailable: a state
// that was not verified does not enter the map.
func (o *Ops) nativeStates(key string) (map[string]bool, error) {
	board := o.board(key)
	if board == nil {
		return nil, ErrNativeBoardUnavailable
	}
	b, err := board.Board()
	if err != nil || b == nil {
		return nil, fmt.Errorf("%w: %v", ErrNativeBoardUnavailable, err)
	}
	out := make(map[string]bool, len(b.States))
	for _, s := range b.States {
		out[s.Name] = true
	}
	return out, nil
}
