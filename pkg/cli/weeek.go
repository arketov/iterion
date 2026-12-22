package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/arketov/iterion/pkg/weeek/api"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/ops"
	"github.com/arketov/iterion/pkg/weeek/token"
)

// `iterion remote weeek …` and `iterion weeek …` — the binding of a team (or of
// the local project) to a WEEEK project (contracts.md, "CLI").
//
// The two branches run the same commands over one interface, WeeekBackend: the
// remote branch speaks the routes of a server, the local branch runs
// the same operations (pkg/weeek/ops) over the stores of the project with no
// server. What a command validates, prints and exits with is written once
// here; what differs is only where an operation goes and how its failure is
// worded (`HTTP <code> <method> <path>: …` against `<error_code>: <text>`).

// WeeekBackend is one branch of the commands. Every method answers the body of
// the answer as JSON (the state document, a list), so the output of --json is
// the answer itself in both branches.
type WeeekBackend interface {
	// Team is the key of the binding the commands work on: the team of the
	// remote branch, `local` for the local one.
	Team(ctx context.Context) (string, error)
	State(ctx context.Context) ([]byte, error)
	SetToken(ctx context.Context, value string) ([]byte, error)
	Projects(ctx context.Context) ([]byte, error)
	Columns(ctx context.Context, projectID int64) ([]byte, error)
	Members(ctx context.Context) ([]byte, error)
	Tags(ctx context.Context) ([]byte, error)
	Create(ctx context.Context, s api.WeeekSettings) ([]byte, error)
	Update(ctx context.Context, s api.WeeekSettings) ([]byte, error)
	Enable(ctx context.Context) ([]byte, error)
	Disable(ctx context.Context) ([]byte, error)
	Delete(ctx context.Context) error
}

// WeeekOpen opens the branch the command runs on and returns what closes it. A
// command validates its input first and opens afterwards, so a bad flag is an
// input error even where no server is configured.
type WeeekOpen func() (WeeekBackend, func(), error)

// ---------------------------------------------------------------------------
// Input
// ---------------------------------------------------------------------------

// parseWeeekID reads an identifier given in a flag: a positive integer of
// digits, not more than the largest a JSON number carries.
func parseWeeekID(flag, raw string) (int64, error) {
	bad := func() error {
		return UserInputError(fmt.Errorf("--%s must be an integer from 1 to %d", flag, binding.MaxID))
	}
	if raw == "" {
		return 0, bad()
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, bad()
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 || n > binding.MaxID {
		return 0, bad()
	}
	return n, nil
}

// parseWeeekInterval reads --interval: a duration with a whole number of
// seconds (2m, 90s); a bare integer is a number of seconds (60). 0 is not
// "off": it goes to the server, which refuses it (interval_too_short);
// switching the sync off is `disable`. Whether a number is long enough is the
// server's rule too.
func parseWeeekInterval(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if n, err := strconv.Atoi(raw); err == nil && n >= 0 && raw[0] != '+' {
		return n, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, UserInputError(fmt.Errorf("--interval %q is not a duration like 2m or 90s (to switch the sync off, use `disable`)", raw))
	}
	if d < 0 || d%time.Second != 0 {
		return 0, UserInputError(fmt.Errorf("--interval %q must be a whole number of seconds, not negative", raw))
	}
	return int(d / time.Second), nil
}

// WeeekTokenInput is where the token of `token set` comes from. The value is
// never taken from an argument: the terminal (hidden prompt), a standard input
// that is not a terminal, or the environment variable FromEnv names.
type WeeekTokenInput struct {
	FromEnv string
	// Stdin is read when it is not a terminal.
	Stdin io.Reader
	// Stderr receives the warning and the prompt: never the standard output,
	// which --json keeps parseable.
	Stderr io.Writer
	// Terminal says the standard input is a terminal.
	Terminal bool
	// LookupEnv reads the environment variable.
	LookupEnv func(string) (string, bool)
	// ReadPassword reads the hidden prompt of a terminal.
	ReadPassword func() ([]byte, error)
}

// DefaultWeeekTokenInput is the input of the process.
func DefaultWeeekTokenInput(fromEnv string) WeeekTokenInput {
	return WeeekTokenInput{
		FromEnv: fromEnv, Stdin: os.Stdin, Stderr: os.Stderr, Terminal: IsTTY(), LookupEnv: os.LookupEnv,
		ReadPassword: func() ([]byte, error) { return term.ReadPassword(int(os.Stdin.Fd())) },
	}
}

// trimOneNewline removes the one line break an input ends with: a value that
// legitimately ends in two is left with one.
func trimOneNewline(s string) string {
	if t, ok := strings.CutSuffix(s, "\r\n"); ok {
		return t
	}
	return strings.TrimSuffix(s, "\n")
}

// read prints the warning of the token and reads the value. The warning comes
// before the value is read, whichever way it is read (token spec, "Предупреждение
// «от имени создателя токена»"); it goes to the standard error.
func (in WeeekTokenInput) read() (string, error) {
	fmt.Fprintln(in.Stderr, token.WarningEN)
	var raw string
	switch {
	case in.FromEnv != "":
		v, ok := in.LookupEnv(in.FromEnv)
		raw = trimOneNewline(v)
		if !ok || raw == "" {
			return "", UserInputError(fmt.Errorf("--from-env %s: the environment variable is empty or not set", in.FromEnv))
		}
	case in.Terminal:
		fmt.Fprint(in.Stderr, "WEEEK token (input hidden): ")
		b, err := in.ReadPassword()
		fmt.Fprintln(in.Stderr)
		if err != nil {
			return "", fmt.Errorf("read the token: %w", err)
		}
		raw = string(b)
	default:
		b, err := io.ReadAll(in.Stdin)
		if err != nil {
			return "", fmt.Errorf("read the token from the standard input: %w", err)
		}
		raw = trimOneNewline(string(b))
	}
	if raw == "" {
		return "", UserInputError(errors.New("the token is empty"))
	}
	// The same rule as the server's, before any network: the refusal names the
	// rule and the position, never the value.
	if err := token.ValidateShape(raw); err != nil {
		return "", UserInputError(fmt.Errorf("token_shape_invalid: %s", err.Error()))
	}
	return raw, nil
}

// ---------------------------------------------------------------------------
// Failures
// ---------------------------------------------------------------------------

// weeekRejection is a refusal with violations in its human form: the line of the
// refusal, then one line per violation.
type weeekRejection struct {
	base       error
	violations []binding.Violation
}

func (e *weeekRejection) Error() string {
	var b strings.Builder
	b.WriteString(e.base.Error())
	for _, v := range e.violations {
		fmt.Fprintf(&b, "\n  %s: %s — %s", v.Field, v.Code, v.Message)
	}
	return b.String()
}

func (e *weeekRejection) Unwrap() error { return e.base }

// WeeekLocalError is the failure of an operation of the local branch: the row
// of the catalog it maps to. It prints `<error_code>: <text>`.
type WeeekLocalError struct {
	Failure api.Failure
	cause   error
}

func (e *WeeekLocalError) Error() string {
	if e.Failure.Text == "" {
		return e.Failure.Code
	}
	return e.Failure.Code + ": " + e.Failure.Text
}

func (e *WeeekLocalError) Unwrap() error { return e.cause }

// body is the answer a server gives to the same failure.
func (e *WeeekLocalError) body() []byte {
	b := api.WeeekErrorBody{Error: e.Failure.Text, ErrorCode: e.Failure.Code}
	if e.Failure.Status >= 500 {
		r := e.Failure.Retryable
		b.Retryable = &r
	}
	for _, v := range e.Failure.Violations {
		b.Violations = append(b.Violations, api.WeeekViolation{Code: v.Code, Field: v.Field, Message: v.Message})
	}
	out, _ := json.Marshal(b)
	return out
}

// weeekRemoteError words a 5xx the way the catalog says: the server hides the
// text of one (`internal server error`), so the text of its code stands in its
// place. Everything else of the answer stays.
func weeekRemoteError(err error) error {
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status < 500 {
		return err
	}
	var m map[string]any
	if json.Unmarshal([]byte(ae.Body), &m) != nil {
		return err
	}
	code, _ := m["error_code"].(string)
	text := api.ServerErrorText(code)
	if text == "" {
		return err
	}
	m["error"] = text
	b, merr := json.Marshal(m)
	if merr != nil {
		return err
	}
	cp := *ae
	cp.Body = string(b)
	return &cp
}

// validationBody is the body of a refusal with violations (validation_failed)
// and its violations, or nil when the error is another one.
func validationBody(err error) ([]byte, []binding.Violation) {
	var le *WeeekLocalError
	if errors.As(err, &le) {
		if le.Failure.Code == "validation_failed" {
			return le.body(), le.Failure.Violations
		}
		return nil, nil
	}
	var ae *APIError
	if !errors.As(err, &ae) {
		return nil, nil
	}
	var body struct {
		ErrorCode  string              `json:"error_code"`
		Violations []binding.Violation `json:"violations"`
	}
	if json.Unmarshal([]byte(ae.Body), &body) != nil || body.ErrorCode != "validation_failed" {
		return nil, nil
	}
	return []byte(ae.Body), body.Violations
}

// weeekFail turns the failure of an operation into what the command returns. A
// refusal with violations prints the body of the server as it is in --json
// mode (a script reads the violations) and fails with the exit code 1; in the
// human mode the violations follow the line of the refusal. Any other failure
// is returned as it is: the common document of the errors of the commands
// prints it.
func weeekFail(p *Printer, err error) error {
	if err == nil {
		return nil
	}
	body, vs := validationBody(err)
	if body == nil {
		return err
	}
	if p.Format == OutputJSON {
		PrintRemoteJSON(p, body)
		return fmt.Errorf("the settings are invalid: %w", ErrReported)
	}
	return &weeekRejection{base: err, violations: vs}
}

// ---------------------------------------------------------------------------
// Commands
// ---------------------------------------------------------------------------

// needsAttention is the `--check` rule: the binding is suspended, in pass
// error or partial, or it is degraded. A binding that is off or waiting for a pass is not
// a reason (its degradation is history while it is off).
func needsAttention(doc ops.WeeekState) bool {
	b := doc.Binding
	if b == nil {
		return false
	}
	switch b.Health {
	case ops.HealthSuspended, ops.HealthPassError, ops.HealthPartial:
		return true
	case ops.HealthDisabled:
		return false
	}
	return b.Degraded != nil
}

// RunWeeekShow reads the state document (R1). With check the exit code is 3
// when the binding needs attention; the code follows the output and does not
// replace it.
func RunWeeekShow(ctx context.Context, open WeeekOpen, p *Printer, check bool) error {
	b, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	raw, err := b.State(ctx)
	if err != nil {
		return weeekFail(p, err)
	}
	var doc ops.WeeekState
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("decode the state document: %w", err)
	}
	if p.Format == OutputJSON {
		PrintRemoteJSON(p, raw)
	} else {
		team, err := b.Team(ctx)
		if err != nil {
			return err
		}
		printWeeekState(p, team, doc)
	}
	if check && needsAttention(doc) {
		return NewQuietAttentionError("weeek_binding", "the WEEEK binding needs attention")
	}
	return nil
}

// RunWeeekTokenSet enters or replaces the token (R2).
func RunWeeekTokenSet(ctx context.Context, open WeeekOpen, p *Printer, in WeeekTokenInput) error {
	value, err := in.read()
	if err != nil {
		return err
	}
	b, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	raw, err := b.SetToken(ctx, value)
	if err != nil {
		return weeekFail(p, err)
	}
	if p.Format == OutputJSON {
		PrintRemoteJSON(p, raw)
		return nil
	}
	p.Line("WEEEK token saved.")
	return nil
}

// RunWeeekProjects lists the projects of the token (R3).
func RunWeeekProjects(ctx context.Context, open WeeekOpen, p *Printer) error {
	b, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	raw, err := b.Projects(ctx)
	if err != nil {
		return weeekFail(p, err)
	}
	if p.Format == OutputJSON {
		PrintRemoteJSON(p, raw)
		return nil
	}
	var out api.WeeekProjects
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("decode the projects: %w", err)
	}
	rows := make([][]string, 0, len(out.Projects))
	for _, pr := range out.Projects {
		rows = append(rows, []string{strconv.FormatInt(pr.ID, 10), pr.Name})
	}
	p.Table([]string{"ID", "NAME"}, rows)
	return nil
}

// RunWeeekColumns lists the names of the columns of a project (R5). Boards
// that were not read go to the standard error: the answer is not complete, and
// the command still succeeds.
func RunWeeekColumns(ctx context.Context, open WeeekOpen, p *Printer, project string) error {
	id, err := parseWeeekID("project", project)
	if err != nil {
		return err
	}
	b, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	raw, err := b.Columns(ctx, id)
	if err != nil {
		return weeekFail(p, err)
	}
	if p.Format == OutputJSON {
		PrintRemoteJSON(p, raw)
		return nil
	}
	var out api.WeeekColumns
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("decode the columns: %w", err)
	}
	rows := make([][]string, 0, len(out.Columns))
	for _, c := range out.Columns {
		boards := make([]string, 0, len(c.Boards))
		for _, bd := range c.Boards {
			boards = append(boards, fmt.Sprintf("%s (%d)", bd.Name, bd.Count))
		}
		mark := ""
		if c.Duplicate {
			mark = "duplicate on one board"
		}
		rows = append(rows, []string{c.Name, strings.Join(boards, ", "), mark})
	}
	p.Table([]string{"NAME", "BOARDS", ""}, rows)
	for _, bd := range out.UnreadBoards {
		fmt.Fprintf(os.Stderr, "incomplete: board %d %q not read (%s)\n", bd.ID, bd.Name, bd.ErrorCode)
	}
	return nil
}

// RunWeeekMembers lists the participants of the workspace with the owner of the
// token marked (R11).
func RunWeeekMembers(ctx context.Context, open WeeekOpen, p *Printer) error {
	b, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	raw, err := b.Members(ctx)
	if err != nil {
		return weeekFail(p, err)
	}
	if p.Format == OutputJSON {
		PrintRemoteJSON(p, raw)
		return nil
	}
	var out api.WeeekMembers
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("decode the members: %w", err)
	}
	rows := make([][]string, 0, len(out.Members))
	for _, m := range out.Members {
		mark := ""
		if m.Owner {
			mark = "token owner"
		}
		rows = append(rows, []string{m.ID, m.Name, mark})
	}
	p.Table([]string{"ID", "NAME", ""}, rows)
	return nil
}

// RunWeeekTags lists the tags of the workspace (R12).
func RunWeeekTags(ctx context.Context, open WeeekOpen, p *Printer) error {
	b, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	raw, err := b.Tags(ctx)
	if err != nil {
		return weeekFail(p, err)
	}
	if p.Format == OutputJSON {
		PrintRemoteJSON(p, raw)
		return nil
	}
	var out api.WeeekTags
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("decode the tags: %w", err)
	}
	rows := make([][]string, 0, len(out.Tags))
	for _, t := range out.Tags {
		rows = append(rows, []string{strconv.FormatInt(t.ID, 10), t.Title})
	}
	p.Table([]string{"ID", "TITLE"}, rows)
	return nil
}

// WeeekSettingsFlags are the flags of `bind` and `update`, one block of the
// settings each. A nil pointer, an empty list and a false No… are a flag that
// was not given (`--interval ""` is a mistake, not "not given"). The rows of a
// repeatable flag are in the order of the command line, which is the order they
// are sent in: the order of the import rules is their priority.
type WeeekSettingsFlags struct {
	Project *string
	// ImportRules are STATE=NAME; NoImportRules clears the list.
	ImportRules    []string
	NoImportRules  bool
	AssigneeFilter *bool
	// Assignees are member ids; NoAssignees clears the list.
	Assignees   []string
	NoAssignees bool
	// StatusMap are STATE=NAME; NoStatusMap clears the map.
	StatusMap           []string
	NoStatusMap         bool
	MarkCompletedOnDone *bool
	CloseOnCompleted    *bool
	// TagMap are TAG_ID=LABEL; NoTagMap clears the map.
	TagMap            []string
	NoTagMap          bool
	CommentsFromWeeek *bool
	CommentsToWeeek   *bool
	// CommentPrefix is the template; empty is the default of the server.
	CommentPrefix *string
	Interval      *string
}

// listFlag holds a repeatable flag against its --no- twin: naming the rows and
// clearing the list in one command says two things.
func listFlag(name, clearName string, rows []string, clearList bool) error {
	if clearList && len(rows) > 0 {
		return UserInputError(fmt.Errorf("--%s and --%s together: name the rows of the new list, or clear it, not both", name, clearName))
	}
	return nil
}

// splitRow reads one STATE=NAME row. The split is at the first "=": a column
// name may hold one, a state does not.
func splitRow(flag, raw string) (state, name string, err error) {
	state, name, ok := strings.Cut(raw, "=")
	if !ok || state == "" {
		return "", "", UserInputError(fmt.Errorf("--%s %q must be STATE=NAME: a native state, \"=\", the name of a WEEEK column", flag, raw))
	}
	return state, name, nil
}

// splitTagRow reads one TAG_ID=LABEL row, at the first "=".
func splitTagRow(raw string) (api.WeeekTagRowInput, error) {
	bad := func() (api.WeeekTagRowInput, error) {
		return api.WeeekTagRowInput{}, UserInputError(fmt.Errorf("--tag-map %q must be TAG_ID=LABEL: the id of a WEEEK tag (an integer from 1 to %d), \"=\", a native label", raw, binding.MaxID))
	}
	id, label, ok := strings.Cut(raw, "=")
	if !ok {
		return bad()
	}
	n, err := parseWeeekID("tag-map", id)
	if err != nil {
		return bad()
	}
	return api.WeeekTagRowInput{TagID: n, Label: label}, nil
}

// parse checks the form of every flag given and returns what writes them into
// a body: a flag that was not given leaves its field as it is. It reads and
// sends nothing, so an input error comes before any open. What the values mean
// (a repeated name, an unknown tag, a bad template) is the server's to check.
func (f WeeekSettingsFlags) parse() (func(*api.WeeekSettings), error) {
	var writes []func(*api.WeeekSettings)
	write := func(w func(*api.WeeekSettings)) { writes = append(writes, w) }

	if f.Project != nil {
		project, err := parseWeeekID("project", *f.Project)
		if err != nil {
			return nil, err
		}
		write(func(s *api.WeeekSettings) { s.ProjectID = &project })
	}

	if err := listFlag("import-rule", "no-import-rules", f.ImportRules, f.NoImportRules); err != nil {
		return nil, err
	}
	if len(f.ImportRules) > 0 || f.NoImportRules {
		rules := make([]ops.WeeekImportRule, 0, len(f.ImportRules))
		for _, raw := range f.ImportRules {
			state, name, err := splitRow("import-rule", raw)
			if err != nil {
				return nil, err
			}
			rules = append(rules, ops.WeeekImportRule{ColumnName: name, State: state})
		}
		write(func(s *api.WeeekSettings) { s.ImportRules = rules })
	}

	if v := f.AssigneeFilter; v != nil {
		filter := *v
		write(func(s *api.WeeekSettings) { s.AssigneeFilter = &filter })
	}
	if err := listFlag("assignee", "no-assignees", f.Assignees, f.NoAssignees); err != nil {
		return nil, err
	}
	if len(f.Assignees) > 0 || f.NoAssignees {
		members := make([]api.WeeekAssigneeInput, 0, len(f.Assignees))
		for _, id := range f.Assignees {
			if id == "" {
				return nil, UserInputError(errors.New("--assignee needs the id of a participant (`members` prints them)"))
			}
			members = append(members, api.WeeekAssigneeInput{ID: id})
		}
		write(func(s *api.WeeekSettings) { s.AssigneeMembers = &members })
	}

	if err := listFlag("status-map", "no-status-map", f.StatusMap, f.NoStatusMap); err != nil {
		return nil, err
	}
	if len(f.StatusMap) > 0 || f.NoStatusMap {
		rows := make([]ops.WeeekStatusRow, 0, len(f.StatusMap))
		for _, raw := range f.StatusMap {
			state, name, err := splitRow("status-map", raw)
			if err != nil {
				return nil, err
			}
			rows = append(rows, ops.WeeekStatusRow{State: state, ColumnName: name})
		}
		write(func(s *api.WeeekSettings) { s.StatusMap = rows })
	}

	if v := f.MarkCompletedOnDone; v != nil {
		mark := *v
		write(func(s *api.WeeekSettings) { s.MarkCompletedOnDone = mark })
	}
	if v := f.CloseOnCompleted; v != nil {
		closeCard := *v
		write(func(s *api.WeeekSettings) { s.CloseOnCompleted = &closeCard })
	}

	if err := listFlag("tag-map", "no-tag-map", f.TagMap, f.NoTagMap); err != nil {
		return nil, err
	}
	if len(f.TagMap) > 0 || f.NoTagMap {
		rows := make([]api.WeeekTagRowInput, 0, len(f.TagMap))
		for _, raw := range f.TagMap {
			row, err := splitTagRow(raw)
			if err != nil {
				return nil, err
			}
			rows = append(rows, row)
		}
		write(func(s *api.WeeekSettings) { s.TagMap = rows })
	}

	if v := f.CommentsFromWeeek; v != nil {
		from := *v
		write(func(s *api.WeeekSettings) { s.CommentsFromWeeek = from })
	}
	if v := f.CommentsToWeeek; v != nil {
		to := *v
		write(func(s *api.WeeekSettings) { s.CommentsToWeeek = to })
	}
	if v := f.CommentPrefix; v != nil {
		prefix := *v
		write(func(s *api.WeeekSettings) { s.CommentPrefix = prefix })
	}
	if f.Interval != nil {
		secs, err := parseWeeekInterval(*f.Interval)
		if err != nil {
			return nil, err
		}
		write(func(s *api.WeeekSettings) { s.IntervalSeconds = &secs })
	}

	return func(s *api.WeeekSettings) {
		for _, w := range writes {
			w(s)
		}
	}, nil
}

// RunWeeekBind creates the binding (R6): disabled, until `enable`. The body
// names only what the flags name; the server takes the defaults for the rest.
func RunWeeekBind(ctx context.Context, open WeeekOpen, p *Printer, f WeeekSettingsFlags) error {
	if f.Project == nil {
		return UserInputError(errors.New("bind needs --project"))
	}
	apply, err := f.parse()
	if err != nil {
		return err
	}
	var s api.WeeekSettings
	apply(&s)
	b, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	raw, err := b.Create(ctx, s)
	if err != nil {
		return weeekFail(p, err)
	}
	if p.Format == OutputJSON {
		PrintRemoteJSON(p, raw)
		return nil
	}
	p.Line("WEEEK binding created. It is off until you enable it.")
	return nil
}

// weeekSettingsOf is the body that saves the settings of a state document as
// they are. A replacement is whole, so it names every setting, the empty list
// of members included.
func weeekSettingsOf(b ops.WeeekBinding) api.WeeekSettings {
	project, interval := b.ProjectID, b.IntervalSeconds
	filter, closeOnCompleted := b.AssigneeFilter, b.CloseOnCompleted
	members := make([]api.WeeekAssigneeInput, 0, len(b.AssigneeMembers))
	for _, m := range b.AssigneeMembers {
		members = append(members, api.WeeekAssigneeInput{ID: m.ID})
	}
	s := api.WeeekSettings{
		ProjectID:           &project,
		ImportRules:         b.ImportRules,
		AssigneeFilter:      &filter,
		AssigneeMembers:     &members,
		StatusMap:           b.StatusMap,
		MarkCompletedOnDone: b.MarkCompletedOnDone,
		CloseOnCompleted:    &closeOnCompleted,
		CommentsFromWeeek:   b.CommentsFromWeeek,
		CommentsToWeeek:     b.CommentsToWeeek,
		CommentPrefix:       b.CommentPrefix,
		IntervalSeconds:     &interval,
	}
	for _, r := range b.TagMap {
		s.TagMap = append(s.TagMap, api.WeeekTagRowInput{TagID: r.TagID, Label: r.Label})
	}
	return s
}

// RunWeeekUpdate replaces the settings (R7): it reads the state (R1), replaces
// what the flags name and sends all the settings. Two concurrent replacements
// have no version to tell them apart: the last one wins.
func RunWeeekUpdate(ctx context.Context, open WeeekOpen, p *Printer, f WeeekSettingsFlags) error {
	apply, err := f.parse()
	if err != nil {
		return err
	}

	b, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	raw, err := b.State(ctx)
	if err != nil {
		return weeekFail(p, err)
	}
	var doc ops.WeeekState
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("decode the state document: %w", err)
	}
	if doc.Binding == nil {
		return errors.New("no WEEEK binding for this team (binding_not_found); create it with `bind`")
	}

	s := weeekSettingsOf(*doc.Binding)
	apply(&s)

	out, err := b.Update(ctx, s)
	if err != nil {
		return weeekFail(p, err)
	}
	if p.Format == OutputJSON {
		PrintRemoteJSON(p, out)
		return nil
	}
	p.Line("WEEEK binding settings saved.")
	return nil
}

// RunWeeekEnable turns the binding on and resumes it (R8).
func RunWeeekEnable(ctx context.Context, open WeeekOpen, p *Printer) error {
	return runWeeekSwitch(ctx, open, p, WeeekBackend.Enable, "WEEEK sync enabled.")
}

// RunWeeekDisable turns the binding off (R9).
func RunWeeekDisable(ctx context.Context, open WeeekOpen, p *Printer) error {
	return runWeeekSwitch(ctx, open, p, WeeekBackend.Disable, "WEEEK sync disabled.")
}

func runWeeekSwitch(ctx context.Context, open WeeekOpen, p *Printer, op func(WeeekBackend, context.Context) ([]byte, error), done string) error {
	b, closeFn, err := open()
	if err != nil {
		return err
	}
	defer closeFn()
	raw, err := op(b, ctx)
	if err != nil {
		return weeekFail(p, err)
	}
	if p.Format == OutputJSON {
		PrintRemoteJSON(p, raw)
		return nil
	}
	p.Line("%s", done)
	return nil
}

// RunWeeekUnbind deletes the token and the binding (R10). The deletion destroys
// a token that has to be entered again, so a script does not do it by default:
// without --yes it is an input error.
func RunWeeekUnbind(ctx context.Context, open WeeekOpen, p *Printer, yes bool) error {
	if !yes {
		return UserInputError(errors.New("unbind deletes the WEEEK token and the binding, and the token has to be entered again: pass --yes to confirm"))
	}
	b, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	if err := b.Delete(ctx); err != nil {
		return weeekFail(p, err)
	}
	if p.Format == OutputJSON {
		p.JSON(map[string]bool{"deleted": true})
		return nil
	}
	p.Line("WEEEK token and binding deleted.")
	return nil
}

// ---------------------------------------------------------------------------
// Human output of `show` (not a stable contract: scripts read --json)
// ---------------------------------------------------------------------------

func weeekRow(p *Printer, name, value string) { p.Line("%-15s%s", name, value) }

// suspensionName is the name of a reason of suspension; an unknown one is
// printed as it is.
func suspensionName(reason string) string {
	switch reason {
	case "token":
		return "token"
	case "board_unavailable":
		return "project or board unavailable"
	case "project_unavailable":
		return "project unavailable"
	case "write_unconfirmed":
		return "WEEEK did not accept the write"
	}
	return reason
}

func healthName(b *ops.WeeekBinding) string {
	switch b.Health {
	case ops.HealthDisabled:
		return fmt.Sprintf("disabled, interval %d s", b.IntervalSeconds)
	case ops.HealthWaiting:
		return fmt.Sprintf("waiting for a pass (enabled), interval %d s", b.IntervalSeconds)
	case ops.HealthOK:
		return fmt.Sprintf("ok (enabled), interval %d s", b.IntervalSeconds)
	case ops.HealthPartial:
		return fmt.Sprintf("partial (enabled), interval %d s", b.IntervalSeconds)
	case ops.HealthPassError:
		return fmt.Sprintf("pass error (enabled), interval %d s, failed %d times in a row", b.IntervalSeconds, b.FailureStreak)
	case ops.HealthSuspended:
		reason := ""
		if b.Suspended != nil {
			reason = suspensionName(b.Suspended.Reason)
		}
		return "suspended — " + reason
	}
	return b.Health
}

// printWeeekState is the human form of the state document.
func printWeeekState(p *Printer, team string, doc ops.WeeekState) {
	p.Line("WEEEK integration — team %s", team)
	switch {
	case doc.TokenSet == nil:
		weeekRow(p, "Token:", "unknown (the secret store did not answer)")
	case *doc.TokenSet:
		weeekRow(p, "Token:", "saved")
	default:
		weeekRow(p, "Token:", "not set")
	}
	b := doc.Binding
	if b == nil {
		weeekRow(p, "Binding:", "none")
		return
	}
	project := fmt.Sprintf("project %d", b.ProjectID)
	if b.ProjectName != "" {
		project = fmt.Sprintf("project %d %q", b.ProjectID, b.ProjectName)
	}
	weeekRow(p, "Binding:", project)
	weeekRow(p, "Health:", healthName(b))
	if b.RetryNotBefore != "" {
		weeekRow(p, "Retry after:", b.RetryNotBefore)
	}
	printWeeekSettings(p, b)
	if lp := b.LastPass; lp == nil {
		weeekRow(p, "Last pass:", "none yet")
	} else {
		took := ""
		start, e1 := time.Parse(time.RFC3339Nano, lp.StartedAt)
		end, e2 := time.Parse(time.RFC3339Nano, lp.FinishedAt)
		if e1 == nil && e2 == nil {
			took = fmt.Sprintf(", %.1f s", end.Sub(start).Seconds())
		}
		c := lp.Counters
		weeekRow(p, "Last pass:", fmt.Sprintf("%s%s — created %d, moved %d, forced_done %d, conflicts %d, refused %d, errors %d",
			lp.Outcome, took, c.Created, c.Moved, c.ForcedDone, c.Conflicts, c.Refused, c.Errors))
		if bs := lp.BlockerSkips; bs != nil && bs.Total > 0 {
			weeekRow(p, "Skipped links:", fmt.Sprintf("%d blocker links were not placed", bs.Total))
		}
		failed := make([]string, 0, len(lp.Failures))
		for _, f := range lp.Failures {
			failed = append(failed, failureText(f))
		}
		if len(failed) > 0 {
			printWeeekList(p, "Not processed:", failed)
		}
	}
	if le := b.LastError; le == nil {
		weeekRow(p, "Last error:", "none")
	} else {
		weeekRow(p, "Last error:", fmt.Sprintf("%s: %s (%s)", le.Class, le.Message, le.At))
	}
	if u := b.Unconfirmed; u != nil {
		weeekRow(p, "Unconfirmed:", fmt.Sprintf("a write was not confirmed in %d passes in a row", u.Streak))
	}
	if d := b.Degraded; d != nil {
		var lines []string
		for _, r := range d.Rows {
			lines = append(lines, degradedRowText(r))
		}
		for _, sk := range d.Skips {
			lines = append(lines, degradedSkipText(sk))
		}
		if len(lines) > 0 {
			printWeeekList(p, "Degraded:", lines)
		}
	}
	if b.CardsWithConflict == nil {
		p.Line("Cards with a standing conflict: unknown (the board did not answer)")
	} else {
		p.Line("Cards with a standing conflict: %d", *b.CardsWithConflict)
	}
}

// printWeeekList prints one row per item, the name of the block on the first;
// an empty list is one row that says so.
func printWeeekList(p *Printer, name string, items []string) {
	if len(items) == 0 {
		weeekRow(p, name, "none")
		return
	}
	for i, item := range items {
		if i > 0 {
			name = ""
		}
		weeekRow(p, name, item)
	}
}

// printWeeekSettings prints the settings of the binding, block by block.
func printWeeekSettings(p *Printer, b *ops.WeeekBinding) {
	rules := make([]string, 0, len(b.ImportRules))
	for _, r := range b.ImportRules {
		rules = append(rules, fmt.Sprintf("%s <- %q", r.State, r.ColumnName))
	}
	printWeeekList(p, "Import rules:", rules)

	members := make([]string, 0, len(b.AssigneeMembers))
	for _, m := range b.AssigneeMembers {
		if m.Name == "" {
			members = append(members, m.ID)
			continue
		}
		members = append(members, fmt.Sprintf("%s (%s)", m.Name, shortMemberID(m.ID)))
	}
	chosen := "nobody"
	if len(members) > 0 {
		chosen = strings.Join(members, ", ")
	}
	weeekRow(p, "Assignees:", "filter "+onOff(b.AssigneeFilter)+" — "+chosen)

	status := make([]string, 0, len(b.StatusMap))
	for _, r := range b.StatusMap {
		status = append(status, fmt.Sprintf("%s <-> %q", r.State, r.ColumnName))
	}
	printWeeekList(p, "Status map:", status)
	weeekRow(p, "Done mark:", "set on done: "+onOff(b.MarkCompletedOnDone)+"; close on completed: "+onOff(b.CloseOnCompleted))

	tags := make([]string, 0, len(b.TagMap))
	for _, r := range b.TagMap {
		tag := fmt.Sprintf("tag %d", r.TagID)
		if r.TagTitle != "" {
			tag = fmt.Sprintf("tag %d %q", r.TagID, r.TagTitle)
		}
		tags = append(tags, tag+" <-> label "+r.Label)
	}
	printWeeekList(p, "Tag map:", tags)

	comments := "from WEEEK: " + onOff(b.CommentsFromWeeek) + "; to WEEEK: " + onOff(b.CommentsToWeeek)
	if b.CommentPrefix != "" {
		comments += fmt.Sprintf("; prefix %q", b.CommentPrefix)
	}
	weeekRow(p, "Comments:", comments)
}

func onOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

// shortMemberID is enough of a member identifier to tell two equal names apart.
func shortMemberID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func failureText(f ops.WeeekFailure) string {
	var about []string
	if f.TaskID != 0 {
		about = append(about, fmt.Sprintf("task %d", f.TaskID))
	}
	if f.BoardTitle != "" {
		about = append(about, fmt.Sprintf("board %q", f.BoardTitle))
	}
	if len(about) == 0 {
		about = append(about, f.Kind)
	}
	text := fmt.Sprintf("%s: %s (%s)", strings.Join(about, " on "), f.Class, f.Operation)
	if f.Message != "" {
		text += ": " + f.Message
	}
	return text
}

// degradedReason words why a row is degraded; an unknown reason is printed as
// it is (the lists of the document are open).
func degradedReason(reason string) string {
	switch reason {
	case "column_missing":
		return "column is missing"
	case "state_missing":
		return "state is missing"
	}
	return reason
}

func degradedRowText(r ops.WeeekDegradedRow) string {
	list, arrow := "status map", "<->"
	if r.List == "import_rules" {
		list, arrow = "import rule", "<-"
	}
	return fmt.Sprintf("%s %s %s %q: %s, %d affected", list, r.State, arrow, r.ColumnName, degradedReason(r.Reason), r.Affected)
}

// degradedSkipText is a task whose status was not carried to WEEEK: its own
// board has no column of the name, or more than one.
func degradedSkipText(sk ops.WeeekDegradedSkip) string {
	why := "— " + sk.Reason
	switch sk.Reason {
	case "column_absent":
		why = "is missing"
	case "column_ambiguous":
		why = "is ambiguous"
	}
	return fmt.Sprintf("task %d on board %q: column %q %s", sk.TaskID, sk.BoardTitle, sk.ColumnName, why)
}
