package main

import (
	"errors"

	"github.com/arketov/iterion/pkg/cli"
	"github.com/spf13/cobra"
)

// `iterion weeek …` — the binding of the local project to a WEEEK project, over the
// stores of the project directory and no server — and, through the same tree,
// `iterion remote weeek …` (remote_weeek.go) over the routes of a server. One
// registration per branch in the root of the catalog (point of connection 6);
// the commands, their flags, their input rules and their output are the one
// tree below, and pkg/cli owns what they do.

// weeekTree is what differs between the two branches: the name and the texts of
// the root, the flags only that branch has and the way it opens its backend.
type weeekTree struct {
	use, short, long string
	// flags adds the flags of the branch to the root (persistent: every command
	// of the tree takes them).
	flags func(root *cobra.Command)
	// open returns the opener of the backend. It reads the flags when it is
	// called, after they are parsed.
	open func() cli.WeeekOpen
}

// errWeeekTokenInArgs is the refusal of a token on the command line. It names no
// value: whatever was typed there is never repeated, in any message.
var errWeeekTokenInArgs = errors.New("token set takes the token from the hidden prompt, from the standard input when it is not a terminal, or from the environment variable --from-env names; it is never accepted as an argument or a flag")

// weeekNoTokenArgs rejects every argument of the token commands without
// repeating it (the default message of the framework quotes the argument).
func weeekNoTokenArgs(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return errWeeekTokenInArgs
	}
	return nil
}

// flagIfSet is the address of a string flag when it was given, else nil.
func flagIfSet(cmd *cobra.Command, name string, v *string) *string {
	if cmd.Flags().Changed(name) {
		return v
	}
	return nil
}

// boolIfSet is the address of a switch when it was given, else nil.
func boolIfSet(cmd *cobra.Command, name string, v *bool) *bool {
	if cmd.Flags().Changed(name) {
		return v
	}
	return nil
}

// addWeeekSettingsFlags registers on cmd the flags of the settings, one per
// block, and returns what reads them once the command line is parsed. `bind` and
// `update` take the same ones. The repeatable flags are string arrays: the rows
// keep the order of the command line, and a comma in a name stays in the name.
func addWeeekSettingsFlags(cmd *cobra.Command, projectUsage string) func() cli.WeeekSettingsFlags {
	var v struct {
		project, prefix, interval                  string
		importRules, assignees, statusMap, tagMap  []string
		noImportRules, noAssignees, noStatusMap    bool
		noTagMap, assigneeFilter, markCompleted    bool
		closeOnCompleted, commentsFrom, commentsTo bool
	}
	fl := cmd.Flags()
	fl.StringVar(&v.project, "project", "", projectUsage)
	fl.StringArrayVar(&v.importRules, "import-rule", nil, "An import rule, STATE=NAME: tasks in a column of this name enter in this state (repeatable; the first rule wins)")
	fl.BoolVar(&v.noImportRules, "no-import-rules", false, "Clear the import rules")
	fl.BoolVar(&v.assigneeFilter, "assignee-filter", false, "Import only the tasks of the chosen participants (=false switches it off)")
	fl.StringArrayVar(&v.assignees, "assignee", nil, "A chosen participant, by the id the members command prints (repeatable)")
	fl.BoolVar(&v.noAssignees, "no-assignees", false, "Clear the list of participants")
	fl.StringArrayVar(&v.statusMap, "status-map", nil, "A row of the status map, STATE=NAME, NAME the name of a WEEEK column (repeatable)")
	fl.BoolVar(&v.noStatusMap, "no-status-map", false, "Clear the status map")
	fl.BoolVar(&v.markCompleted, "mark-completed-on-done", false, "Mark the task completed when its card is done (=false switches it off)")
	fl.BoolVar(&v.closeOnCompleted, "close-on-completed", false, "Close the card of a completed task (=false switches it off)")
	fl.StringArrayVar(&v.tagMap, "tag-map", nil, "A row of the tag map, TAG_ID=LABEL, the id as the tags command prints it (repeatable)")
	fl.BoolVar(&v.noTagMap, "no-tag-map", false, "Clear the tag map")
	fl.BoolVar(&v.commentsFrom, "comments-from-weeek", false, "Copy the comments of WEEEK into the cards (=false switches it off)")
	fl.BoolVar(&v.commentsTo, "comments-to-weeek", false, "Send the comments of the cards to WEEEK (=false switches it off)")
	fl.StringVar(&v.prefix, "comment-prefix", "", "The template of the prefix of a comment sent to WEEEK (empty: the default)")
	fl.StringVar(&v.interval, "interval", "", "The polling interval, a duration of whole seconds (default 2m, at least 1m)")

	return func() cli.WeeekSettingsFlags {
		return cli.WeeekSettingsFlags{
			Project:     flagIfSet(cmd, "project", &v.project),
			ImportRules: v.importRules, NoImportRules: v.noImportRules,
			AssigneeFilter: boolIfSet(cmd, "assignee-filter", &v.assigneeFilter),
			Assignees:      v.assignees, NoAssignees: v.noAssignees,
			StatusMap: v.statusMap, NoStatusMap: v.noStatusMap,
			MarkCompletedOnDone: boolIfSet(cmd, "mark-completed-on-done", &v.markCompleted),
			CloseOnCompleted:    boolIfSet(cmd, "close-on-completed", &v.closeOnCompleted),
			TagMap:              v.tagMap, NoTagMap: v.noTagMap,
			CommentsFromWeeek: boolIfSet(cmd, "comments-from-weeek", &v.commentsFrom),
			CommentsToWeeek:   boolIfSet(cmd, "comments-to-weeek", &v.commentsTo),
			CommentPrefix:     flagIfSet(cmd, "comment-prefix", &v.prefix),
			Interval:          flagIfSet(cmd, "interval", &v.interval),
		}
	}
}

// newWeeekTree builds the commands of one branch. Every call builds a fresh
// tree with its own flag values, so two runs in one process never share state.
func newWeeekTree(spec weeekTree) *cobra.Command {
	root := &cobra.Command{Use: spec.use, Short: spec.short, Long: spec.long}
	spec.flags(root)

	var check bool
	show := &cobra.Command{
		Use:   "show",
		Short: "Show the state of the binding (token, settings, health, last pass, degradation)",
		Long: `Read the state document: whether a token is saved, the settings, the health, the
last pass and the last error, and the degradation.

With --check the exit code is 3 when the binding needs attention (suspended, in
pass error, or degraded), after the output: 0 means nothing to do. A binding
that is off, or still waiting for a pass, does not need attention.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekShow(cmd.Context(), spec.open(), newPrinter(), check)
		},
	}
	show.Flags().BoolVar(&check, "check", false, "Exit with status 3 when the binding needs attention")

	var fromEnv string
	token := &cobra.Command{
		Use:   "token",
		Short: "The WEEEK API token of the binding",
		Args:  weeekNoTokenArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	tokenSet := &cobra.Command{
		Use:   "set",
		Short: "Enter or replace the token (hidden prompt, standard input, or --from-env)",
		Long: `Enter or replace the WEEEK API token. It is checked against WEEEK before it is
saved, and saved sealed; it is never shown again.

The token is read from the hidden prompt of a terminal, from the standard input
when that is not a terminal, or from the environment variable --from-env names.
It is never taken from an argument or a flag. The warning that writes to WEEEK
are made on behalf of the token's creator goes to the standard error, so --json
stays parseable.

Examples:
  printf '%s' "$WEEEK_TOKEN" | iterion remote weeek token set
  iterion weeek token set --from-env WEEEK_TOKEN`,
		Args: weeekNoTokenArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekTokenSet(cmd.Context(), spec.open(), newPrinter(), cli.DefaultWeeekTokenInput(fromEnv))
		},
	}
	tokenSet.Flags().StringVar(&fromEnv, "from-env", "", "Read the token from this environment variable")
	// A flag error is worded without the text that caused it: a token typed as a
	// flag must not come back in a message.
	tokenSet.SetFlagErrorFunc(func(*cobra.Command, error) error { return errWeeekTokenInArgs })
	token.AddCommand(tokenSet)

	projects := &cobra.Command{
		Use:   "projects",
		Short: "List the projects the token sees",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekProjects(cmd.Context(), spec.open(), newPrinter())
		},
	}

	var columnsProject string
	columns := &cobra.Command{
		Use:   "columns",
		Short: "List the column names over all boards of a project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekColumns(cmd.Context(), spec.open(), newPrinter(), columnsProject)
		},
	}
	columns.Flags().StringVar(&columnsProject, "project", "", "The WEEEK project id (required)")
	_ = columns.MarkFlagRequired("project")

	members := &cobra.Command{
		Use:   "members",
		Short: "List the participants of the workspace, the owner of the token marked",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekMembers(cmd.Context(), spec.open(), newPrinter())
		},
	}
	tags := &cobra.Command{
		Use:   "tags",
		Short: "List the tags of the workspace",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekTags(cmd.Context(), spec.open(), newPrinter())
		},
	}

	var bindFlags func() cli.WeeekSettingsFlags
	bind := &cobra.Command{
		Use:   "bind",
		Short: "Create the binding to a WEEEK project (it starts off)",
		Long: `Create the binding of this team (or of the local project) to a WEEEK project. It
is created off: nothing is synced until ` + "`enable`" + `.

Only what the flags name is sent; the rest takes its default. With neither
--assignee nor --no-assignees the owner of the token is chosen as the participant
whose tasks are imported.

Repeat --import-rule, --assignee, --status-map and --tag-map once per row; the
rows keep the order you wrote them in, and the first import rule wins for a task
on several boards. STATE=NAME and TAG_ID=LABEL split at the first "=". A switch
is turned off with =false. --interval is a duration with a whole number of
seconds, at least a minute (default 2m); switching the sync off is ` + "`disable`" + `,
not an interval.

Examples:
  iterion remote weeek bind --project 101 \
    --import-rule "backlog=Все задачи" --import-rule "inbox=Баги" \
    --status-map ready=Ready --status-map done=Done \
    --tag-map 31=bug --comments-from-weeek --comments-to-weeek
  iterion weeek bind --project 101 --import-rule "backlog=Все задачи" --interval 5m`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekBind(cmd.Context(), spec.open(), newPrinter(), bindFlags())
		},
	}
	bindFlags = addWeeekSettingsFlags(bind, "The WEEEK project id (required)")
	_ = bind.MarkFlagRequired("project")

	var updateFlags func() cli.WeeekSettingsFlags
	update := &cobra.Command{
		Use:   "update",
		Short: "Replace settings of the binding (only the flags you pass change)",
		Long: `Read the state, replace the settings the flags name and save all of them: what no
flag names stays as it is.

A list flag replaces its whole list (--import-rule: all the rules), and its --no-
flag clears it; both together are an input error. Repeat a list flag once per
row; the rows keep the order you wrote them in. A switch is turned off with
=false. An empty --comment-prefix restores the default template.

Examples:
  iterion weeek update --no-assignees --close-on-completed=false
  iterion remote weeek update --import-rule "inbox=Баги" --import-rule "backlog=Все задачи"`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekUpdate(cmd.Context(), spec.open(), newPrinter(), updateFlags())
		},
	}
	updateFlags = addWeeekSettingsFlags(update, "The WEEEK project id")

	enable := &cobra.Command{
		Use:   "enable",
		Short: "Turn the sync on, or resume it after a suspension",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekEnable(cmd.Context(), spec.open(), newPrinter())
		},
	}
	disable := &cobra.Command{
		Use:   "disable",
		Short: "Turn the sync off (cards and links stay)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekDisable(cmd.Context(), spec.open(), newPrinter())
		},
	}

	var yes bool
	unbind := &cobra.Command{
		Use:   "unbind",
		Short: "Delete the token and the binding (needs --yes)",
		Long: `Delete the WEEEK token and the binding. The token has to be entered again, so the
command refuses without --yes. Cards and their links stay.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekUnbind(cmd.Context(), spec.open(), newPrinter(), yes)
		},
	}
	unbind.Flags().BoolVar(&yes, "yes", false, "Confirm the deletion")

	root.AddCommand(show, token, projects, columns, members, tags, bind, update, enable, disable, unbind)
	return root
}

// newWeeekCmd is `iterion weeek`: the local branch.
func newWeeekCmd() *cobra.Command {
	var storeDir string
	return newWeeekTree(weeekTree{
		use:   "weeek",
		short: "Sync a WEEEK project with the native board of this project (local, no server)",
		long: `Bind the native board of this project to one WEEEK project, with no server: the
commands work on the project's own stores (the binding file, the sealed secrets,
the native board), like ` + "`iterion issue`" + ` and ` + "`iterion secret`" + `. The same operations
are behind the REST routes of a server and ` + "`iterion remote weeek`" + `.

The commands do no sync pass: the passes are made by the worker of a running
studio. The sync is off until ` + "`enable`" + `.

Exit codes: 0 done; 1 any failure (including a flag or an argument that does not
parse); 2 an input error (an interval, an identifier, a row of a list in the
wrong form, a list flag together with its --no- flag, an unbind without --yes,
an empty token variable); 3 only ` + "`show --check`" + `: the binding needs
attention.

Example:
  iterion weeek token set --from-env WEEEK_TOKEN
  iterion weeek columns --project 101
  iterion weeek bind --project 101 --import-rule "backlog=Все задачи"
  iterion weeek enable
  iterion weeek show --check`,
		flags: func(root *cobra.Command) {
			root.PersistentFlags().StringVar(&storeDir, "store-dir", "", "Run store directory override (default: managed store for the working directory)")
		},
		open: func() cli.WeeekOpen {
			return func() (cli.WeeekBackend, func(), error) { return cli.OpenLocalWeeek(storeDir) }
		},
	})
}

func init() {
	rootCmd.AddCommand(newWeeekCmd())
}
