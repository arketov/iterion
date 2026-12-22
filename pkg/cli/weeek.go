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
// the local project) to a WEEEK board (contracts.md, "CLI").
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

// WeeekSettingsFlags are the flags of `bind` and `update`. A nil pointer is a
// flag that was not given (`--interval ""` is a mistake, not "not given").
type WeeekSettingsFlags struct {
	Project  *string
	Interval *string
}

// RunWeeekBind creates the binding (R6): disabled, until `enable`. The body
// names only what the flags name; the server takes the defaults for the rest.
func RunWeeekBind(ctx context.Context, open WeeekOpen, p *Printer, f WeeekSettingsFlags) error {
	if f.Project == nil {
		return UserInputError(errors.New("bind needs --project"))
	}
	project, err := parseWeeekID("project", *f.Project)
	if err != nil {
		return err
	}
	s := api.WeeekSettings{ProjectID: &project}
	if f.Interval != nil {
		secs, err := parseWeeekInterval(*f.Interval)
		if err != nil {
			return err
		}
		s.IntervalSeconds = &secs
	}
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
// what the flags name and sends all the settings.
func RunWeeekUpdate(ctx context.Context, open WeeekOpen, p *Printer, f WeeekSettingsFlags) error {
	var project int64
	var interval int
	var err error
	if f.Project != nil {
		if project, err = parseWeeekID("project", *f.Project); err != nil {
			return err
		}
	}
	if f.Interval != nil {
		if interval, err = parseWeeekInterval(*f.Interval); err != nil {
			return err
		}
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
	if f.Project != nil {
		s.ProjectID = &project
	}
	if f.Interval != nil {
		s.IntervalSeconds = &interval
	}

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

func weeekRow(p *Printer, name, value string) { p.Line("%-14s%s", name, value) }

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
		return fmt.Sprintf("partial (enabled), interval %d s, the last pass did not process everything", b.IntervalSeconds)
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
		for _, f := range lp.Failures {
			weeekRow(p, "Not processed:", failureText(f))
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
		for _, r := range d.Rows {
			weeekRow(p, "Degraded:", degradedRowText(r))
		}
		for _, sk := range d.Skips {
			weeekRow(p, "Degraded:", fmt.Sprintf("task %d on board %q: column %q — %s", sk.TaskID, sk.BoardTitle, sk.ColumnName, degradedReason(sk.Reason)))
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
	return fmt.Sprintf("%s: %s (%s): %s", strings.Join(about, " on "), f.Class, f.Operation, f.Message)
}

func degradedReason(reason string) string {
	switch reason {
	case "column_missing":
		return "the column is missing in WEEEK"
	case "state_missing":
		return "the state is missing on the native board"
	case "column_absent":
		return "the board has no column of this name"
	case "column_ambiguous":
		return "the column is ambiguous on the board"
	}
	return reason
}

func degradedRowText(r ops.WeeekDegradedRow) string {
	list, arrow := "status map", "<->"
	if r.List == "import_rules" {
		list, arrow = "import rule", "<-"
	}
	cards := "cards"
	if r.Affected == 1 {
		cards = "card"
	}
	return fmt.Sprintf("%s %s %s %q: %s, %d %s affected", list, r.State, arrow, r.ColumnName, degradedReason(r.Reason), r.Affected, cards)
}
