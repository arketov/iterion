package ops

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// Settings are the settings the operator sends (R6, R7): the keys of the
// binding record without the caches of names and the moments of the comment
// directions — the server writes those. IntervalSeconds is final: the caller
// applies the default of an absent interval, and 0 is refused.
type Settings struct {
	ProjectID   int64
	ImportRules []binding.ImportRule
	// AssigneeFilter: nil is the default, true.
	AssigneeFilter *bool
	// AssigneeMembers are the identifiers of the chosen participants. nil is
	// "the body names no list": a creation then takes the owner of the token,
	// a replacement an empty list. A list that is there, empty included, is
	// taken as it is.
	AssigneeMembers     *[]string
	StatusMap           []binding.StatusRow
	TagMap              []TagSetting
	MarkCompletedOnDone bool
	// CloseOnCompleted: nil is the default, true.
	CloseOnCompleted  *bool
	CommentsFromWeeek bool
	CommentsToWeeek   bool
	CommentPrefix     string
	IntervalSeconds   int
}

// TagSetting is one row of the tag map as the operator sends it: the title of
// the tag is the server's.
type TagSetting struct {
	TagID int64
	Label string
}

// SettingsSaved says what a save of the settings wrote, for the audit line of
// the action: numbers and flags, no names and no template.
type SettingsSaved struct {
	// AddressChanged: the project is not the previous one (false for a
	// creation).
	AddressChanged      bool
	ImportRules         int
	StatusMapRows       int
	TagMapRows          int
	AssigneeMembers     int
	AssigneeFilter      bool
	MarkCompletedOnDone bool
	CloseOnCompleted    bool
	CommentsFromWeeek   bool
	CommentsToWeeek     bool
	IntervalSeconds     int
}

// Create creates the binding of the key, disabled (R6). A key that already has
// a binding is binding.ErrExists, and nothing is read from WEEEK for it.
func (o *Ops) Create(ctx context.Context, key string, s Settings) (WeeekState, SettingsSaved, error) {
	return o.save(ctx, key, s, false)
}

// Update replaces the settings of the existing binding whole (R7); the
// enabled flag, the suspension, the watermark, the lease and the results stay
// as they were except where a change of the project ends the history of the
// old one.
func (o *Ops) Update(ctx context.Context, key string, s Settings) (WeeekState, SettingsSaved, error) {
	return o.save(ctx, key, s, true)
}

// record is the settings in the form of the binding record, before the
// defaults.
func (s Settings) record() binding.Settings {
	out := binding.Settings{
		ProjectID:           s.ProjectID,
		ImportRules:         s.ImportRules,
		AssigneeFilter:      s.AssigneeFilter,
		StatusMap:           s.StatusMap,
		MarkCompletedOnDone: s.MarkCompletedOnDone,
		CloseOnCompleted:    s.CloseOnCompleted,
		CommentsFromWeeek:   s.CommentsFromWeeek,
		CommentsToWeeek:     s.CommentsToWeeek,
		CommentPrefix:       s.CommentPrefix,
		IntervalSeconds:     s.IntervalSeconds,
	}
	if s.AssigneeMembers != nil {
		for _, id := range *s.AssigneeMembers {
			out.AssigneeMembers = append(out.AssigneeMembers, binding.Member{ID: id})
		}
	}
	for _, r := range s.TagMap {
		out.TagMap = append(out.TagMap, binding.TagRow{TagID: r.TagID, Label: r.Label})
	}
	return out
}

// save is the one operation "save the settings" of R6 and R7: the defaults,
// the first layer of the checks, what changed, the reads of the second layer
// for the changed part, the violations as one list, the cache of the names,
// then one write ("Сохранение настроек").
func (o *Ops) save(ctx context.Context, key string, in Settings, replace bool) (WeeekState, SettingsSaved, error) {
	var saved SettingsSaved
	ctx, cancel := o.scope(ctx, key, true)
	defer cancel()

	// The interval is final as the caller sent it: an explicit 0 is a
	// violation (interval_too_short), not "not set" — the caller that means
	// "not set" sends the default.
	next := in.record().WithDefaults()
	next.IntervalSeconds = in.IntervalSeconds

	// Layer 1: the record on its own. Its violations end the operation: the
	// reads of layer 2 need valid identifiers.
	if err := next.Validate(key); err != nil {
		var ve *binding.ValidationError
		if errors.As(err, &ve) {
			return WeeekState{}, saved, &binding.ValidationError{Violations: inBodyOrder(ve.Violations)}
		}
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
	saved.AddressChanged = hasPrev && prev.ProjectID != next.ProjectID

	// The owner of the token is taken at a creation whose body names no list;
	// a replacement replaces whole.
	substitute := !replace && in.AssigneeMembers == nil
	if err := o.checkSecondLayer(ctx, key, prev, hasPrev, substitute, &next); err != nil {
		return WeeekState{}, saved, o.deadline(ctx, err)
	}

	saved.ImportRules, saved.StatusMapRows, saved.TagMapRows = len(next.ImportRules), len(next.StatusMap), len(next.TagMap)
	saved.AssigneeMembers = len(next.AssigneeMembers)
	saved.AssigneeFilter, saved.CloseOnCompleted = *next.AssigneeFilter, *next.CloseOnCompleted
	saved.MarkCompletedOnDone = next.MarkCompletedOnDone
	saved.CommentsFromWeeek, saved.CommentsToWeeek = next.CommentsFromWeeek, next.CommentsToWeeek
	saved.IntervalSeconds = next.IntervalSeconds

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

// bodyOrder is the order of the fields of the body the violations are listed
// in; the key, which REST takes from the path, comes first.
var bodyOrder = []string{"team_id", "project_id", "import_rules", "assignee_members", "member_names", "status_map", "tag_map", "comment_prefix", "interval_seconds"}

// inBodyOrder sorts violations by the field of the body; inside one list the
// order of the rows stays.
func inBodyOrder(vs []binding.Violation) []binding.Violation {
	rank := func(v binding.Violation) int {
		field, _, _ := strings.Cut(v.Field, "[")
		field, _, _ = strings.Cut(field, ".")
		return slices.Index(bodyOrder, field)
	}
	out := slices.Clone(vs)
	slices.SortStableFunc(out, func(a, b binding.Violation) int { return rank(a) - rank(b) })
	return out
}

// changed is what of the new settings is not in the previous record as it is:
// only that part is checked against WEEEK and the native board. An element is
// new or changed when the previous record does not have it unchanged.
type changed struct {
	project bool
	// Indices into the lists of the new settings.
	rules, status, members, tags []int
}

func changesOf(prev binding.Binding, hasPrev bool, next *binding.Settings) changed {
	c := changed{project: !hasPrev || prev.ProjectID != next.ProjectID}
	for i, r := range next.ImportRules {
		if !hasPrev || !slices.ContainsFunc(prev.ImportRules, func(p binding.ImportRule) bool {
			return p.State == r.State && binding.NameKey(p.ColumnName) == binding.NameKey(r.ColumnName)
		}) {
			c.rules = append(c.rules, i)
		}
	}
	for i, r := range next.StatusMap {
		if !hasPrev || !slices.ContainsFunc(prev.StatusMap, func(p binding.StatusRow) bool {
			return p.State == r.State && binding.NameKey(p.ColumnName) == binding.NameKey(r.ColumnName)
		}) {
			c.status = append(c.status, i)
		}
	}
	for i, m := range next.AssigneeMembers {
		if _, ok := memberIn(prev.AssigneeMembers, m.ID); !hasPrev || !ok {
			c.members = append(c.members, i)
		}
	}
	for i, r := range next.TagMap {
		if !hasPrev || !slices.ContainsFunc(prev.TagMap, func(p binding.TagRow) bool { return p.TagID == r.TagID }) {
			c.tags = append(c.tags, i)
		}
	}
	return c
}

func memberIn(list []binding.Member, id string) (binding.Member, bool) {
	id = binding.NormalizeMemberID(id)
	for _, m := range list {
		if binding.NormalizeMemberID(m.ID) == id {
			return m, true
		}
	}
	return binding.Member{}, false
}

// carryNames puts into the new settings the cached names of what the save does
// not read: they stay as they were. The names of another project are not the
// new one's; the names of the members are of the workspace and stay.
func carryNames(prev binding.Binding, hasPrev bool, next *binding.Settings) {
	next.ProjectName, next.MemberNames = "", nil
	if !hasPrev {
		return
	}
	if prev.ProjectID == next.ProjectID {
		next.ProjectName = prev.ProjectName
	}
	next.MemberNames = slices.Clone(prev.MemberNames)
	for i := range next.AssigneeMembers {
		if m, ok := memberIn(prev.AssigneeMembers, next.AssigneeMembers[i].ID); ok {
			next.AssigneeMembers[i].Name = m.Name
		}
	}
	for i := range next.TagMap {
		for _, p := range prev.TagMap {
			if p.TagID == next.TagMap[i].TagID {
				next.TagMap[i].TagTitle = p.TagTitle
			}
		}
	}
}

// checkSecondLayer runs the checks that need data from outside, only for the
// part of the settings that changed, substitutes the owner of the token when
// asked, and fills the caches of the names from the reads. It returns a
// *binding.ValidationError listing every violation (not the first one only),
// or the error of a read.
//
// The list of the members is read once per save that has a token. When only
// the cache of the names needs it, a failure changes nothing and refuses
// nothing; when a check or the substitution needs it, its failure is the
// failure of the save.
func (o *Ops) checkSecondLayer(ctx context.Context, key string, prev binding.Binding, hasPrev, substitute bool, next *binding.Settings) error {
	c := changesOf(prev, hasPrev, next)
	carryNames(prev, hasPrev, next)

	var vs []binding.Violation
	add := func(code, field, format string, args ...any) {
		vs = append(vs, binding.Violation{Code: code, Field: field, Message: fmt.Sprintf(format, args...)})
	}

	var cl client.ProjectAPI
	defer func() {
		if cl != nil {
			closeClient(cl)
		}
	}()
	needMembers := substitute || len(c.members) > 0
	membersRead := false
	if c.project || needMembers || len(c.tags) > 0 {
		tm, err := o.tokens(key)
		if err != nil {
			return err
		}
		cl = o.newClient(tm)

		if c.project {
			projects, err := cl.Projects(ctx)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(projects, func(p client.Project) bool { return p.ID == next.ProjectID })
			if i < 0 {
				add("project_not_found", "project_id", "project %d is not among the projects of the token", next.ProjectID)
			} else {
				next.ProjectName = projects[i].Name
			}
		}
		if needMembers {
			members, err := cl.Members(ctx)
			if err != nil {
				return err
			}
			membersRead = true
			next.MemberNames = memberNames(members)
			byID := make(map[string]client.Member, len(members))
			for _, m := range members {
				byID[binding.NormalizeMemberID(m.ID)] = m
			}
			if substitute {
				me, err := cl.Me(ctx)
				if err != nil {
					return err
				}
				me = binding.NormalizeMemberID(me)
				if m, ok := byID[me]; ok {
					next.AssigneeMembers = []binding.Member{{ID: me, Name: memberName(m)}}
				} else {
					add("member_not_found", "assignee_members",
						"member %q (the owner of the token) is not in the WEEEK workspace: choose the members or send an empty list", me)
				}
			}
			for _, i := range c.members {
				id := next.AssigneeMembers[i].ID
				if m, ok := byID[id]; ok {
					next.AssigneeMembers[i].Name = memberName(m)
				} else {
					add("member_not_found", "assignee_members["+strconv.Itoa(i)+"].id", "member %q is not in the WEEEK workspace", id)
				}
			}
		}
		if len(c.tags) > 0 {
			tags, err := cl.Tags(ctx)
			if err != nil {
				return err
			}
			for _, i := range c.tags {
				id := next.TagMap[i].TagID
				j := slices.IndexFunc(tags, func(t client.Tag) bool { return t.ID == id })
				if j < 0 {
					add("tag_not_found", "tag_map["+strconv.Itoa(i)+"].tag_id", "tag %d is not in the WEEEK workspace", id)
				} else {
					next.TagMap[i].TagTitle = tags[j].Title
				}
			}
		}
	}

	if len(c.rules)+len(c.status) > 0 {
		states, err := o.nativeStates(key)
		if err != nil {
			return err
		}
		for _, i := range c.rules {
			if s := next.ImportRules[i].State; !states[s] {
				add("state_not_on_board", "import_rules["+strconv.Itoa(i)+"].state", "state %q is not on the native board", s)
			}
		}
		for _, i := range c.status {
			if s := next.StatusMap[i].State; !states[s] {
				add("state_not_on_board", "status_map["+strconv.Itoa(i)+"].state", "state %q is not on the native board", s)
			}
		}
	}

	if len(vs) > 0 {
		return &binding.ValidationError{Violations: inBodyOrder(vs)}
	}
	if !membersRead {
		if cl == nil {
			cl = o.clientForNames(ctx, key)
		}
		if cl != nil {
			members, err := cl.Members(ctx)
			if err != nil {
				o.d.Log.Warn("weeek: binding %s: the names of the members were not refreshed: %v", key, err)
			} else {
				next.MemberNames = memberNames(members)
			}
		}
	}
	return nil
}

// clientForNames is the client of a save that reads WEEEK for the cache of the
// names alone, nil when the key has no token to read with (or no secret store
// says whether it has): such a save asks WEEEK nothing.
func (o *Ops) clientForNames(ctx context.Context, key string) client.ProjectAPI {
	tm, err := o.tokens(key)
	if err != nil {
		return nil
	}
	if set, err := tm.IsSet(ctx); err != nil || !set {
		return nil
	}
	return o.newClient(tm)
}

// memberName is the name of a member of the workspace: the first and the last
// name with one space, an empty part left out ("R11 — участники"). It is ""
// for a member who has neither.
func memberName(m client.Member) string {
	var parts []string
	for _, p := range []string{m.FirstName, m.LastName} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " ")
}

// memberNames is the cache of the names of all members of the workspace
// (data-model.md, "Кэш имён участников"): the identifiers in their stored form,
// the first of two equal ones, nobody without a name, in the order of the
// answer.
func memberNames(members []client.Member) []binding.Member {
	var out []binding.Member
	seen := make(map[string]bool, len(members))
	for _, m := range members {
		id := binding.NormalizeMemberID(m.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if name := memberName(m); name != "" {
			out = append(out, binding.Member{ID: id, Name: name})
		}
	}
	return out
}

// nativeStates reads the names of the states of the native board at this
// moment. A board that cannot be read is ErrNativeBoardUnavailable: a state
// that was not verified does not enter the settings.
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
