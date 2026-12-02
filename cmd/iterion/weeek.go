package main

import (
	"errors"

	"github.com/arketov/iterion/pkg/cli"
	"github.com/spf13/cobra"
)

// `iterion weeek …` — the binding of the local project to a WEEEK board, over the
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

	var boardsProject string
	boards := &cobra.Command{
		Use:   "boards",
		Short: "List the boards of a project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekBoards(cmd.Context(), spec.open(), newPrinter(), boardsProject)
		},
	}
	boards.Flags().StringVar(&boardsProject, "project", "", "The WEEEK project id (required)")
	_ = boards.MarkFlagRequired("project")

	var columnsBoard string
	columns := &cobra.Command{
		Use:   "columns",
		Short: "List the columns of a board",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cli.RunWeeekColumns(cmd.Context(), spec.open(), newPrinter(), columnsBoard)
		},
	}
	columns.Flags().StringVar(&columnsBoard, "board", "", "The WEEEK board id (required)")
	_ = columns.MarkFlagRequired("board")

	var bindF, updF cli.WeeekSettingsFlags
	var bindProject, bindBoard, bindEntry, bindInterval string
	bind := &cobra.Command{
		Use:   "bind",
		Short: "Create the binding to a WEEEK board (it starts off)",
		Long: `Create the binding of this team (or of the local project) to a WEEEK board. It is
created off: nothing is synced until ` + "`enable`" + `.

--map STATE=COLUMN_ID repeats, one row of the map each; the column is an
identifier (` + "`columns`" + ` prints the names with them). --interval is a duration with
a whole number of seconds, at least a minute (default 2m); switching the sync off
is ` + "`disable`" + `, not an interval.

Examples:
  iterion remote weeek bind --project 101 --board 202 --map backlog=301 --map done=304
  iterion weeek bind --project 101 --board 202 --map ready=301 --map done=304 --interval 5m`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			bindF.Project, bindF.Board = flagIfSet(cmd, "project", &bindProject), flagIfSet(cmd, "board", &bindBoard)
			bindF.EntryState, bindF.Interval = flagIfSet(cmd, "entry-state", &bindEntry), flagIfSet(cmd, "interval", &bindInterval)
			return cli.RunWeeekBind(cmd.Context(), spec.open(), newPrinter(), bindF)
		},
	}
	bind.Flags().StringVar(&bindProject, "project", "", "The WEEEK project id (required)")
	bind.Flags().StringVar(&bindBoard, "board", "", "The WEEEK board id (required)")
	bind.Flags().StringArrayVar(&bindF.Map, "map", nil, "A row of the map, STATE=COLUMN_ID (repeatable)")
	bind.Flags().StringVar(&bindEntry, "entry-state", "", "The native state of a card created from a task (default inbox)")
	bind.Flags().StringVar(&bindInterval, "interval", "", "The polling interval, a duration of whole seconds (default 2m, at least 1m)")
	_ = bind.MarkFlagRequired("project")
	_ = bind.MarkFlagRequired("board")

	var updProject, updBoard, updEntry, updInterval string
	update := &cobra.Command{
		Use:   "update",
		Short: "Replace settings of the binding (only the flags you pass change)",
		Long: `Read the state, replace the settings the flags name and save all of them.

--map replaces the whole map, --no-map clears it; both together are an error.
Changing the project or the board needs one of them: the map of the previous
board is not carried over, and it is never dropped silently.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			updF.Project, updF.Board = flagIfSet(cmd, "project", &updProject), flagIfSet(cmd, "board", &updBoard)
			updF.EntryState, updF.Interval = flagIfSet(cmd, "entry-state", &updEntry), flagIfSet(cmd, "interval", &updInterval)
			return cli.RunWeeekUpdate(cmd.Context(), spec.open(), newPrinter(), updF)
		},
	}
	update.Flags().StringVar(&updProject, "project", "", "The WEEEK project id")
	update.Flags().StringVar(&updBoard, "board", "", "The WEEEK board id")
	update.Flags().StringArrayVar(&updF.Map, "map", nil, "A row of the new map, STATE=COLUMN_ID (repeatable; replaces the map)")
	update.Flags().BoolVar(&updF.NoMap, "no-map", false, "Clear the map")
	update.Flags().StringVar(&updEntry, "entry-state", "", "The native state of a card created from a task")
	update.Flags().StringVar(&updInterval, "interval", "", "The polling interval, a duration of whole seconds (at least 1m)")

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

	root.AddCommand(show, token, projects, boards, columns, bind, update, enable, disable, unbind)
	return root
}

// newWeeekCmd is `iterion weeek`: the local branch.
func newWeeekCmd() *cobra.Command {
	var storeDir string
	return newWeeekTree(weeekTree{
		use:   "weeek",
		short: "Sync a WEEEK board with the native board of this project (local, no server)",
		long: `Bind the native board of this project to one WEEEK board, with no server: the
commands work on the project's own stores (the binding file, the sealed secrets,
the native board), like ` + "`iterion issue`" + ` and ` + "`iterion secret`" + `. The same operations
are behind the REST routes of a server and ` + "`iterion remote weeek`" + `.

The commands do no sync pass: the passes are made by the worker of a running
studio. The sync is off until ` + "`enable`" + `.

Exit codes: 0 done; 1 any failure (including a flag or an argument that does not
parse); 2 an input error (an interval, a map row, an identifier, an unbind
without --yes, an empty token variable); 3 only ` + "`show --check`" + `: the binding
needs attention.

Example:
  iterion weeek token set --from-env WEEEK_TOKEN
  iterion weeek bind --project 101 --board 202 --map ready=301 --map done=304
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
