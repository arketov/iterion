package main

import (
	"github.com/arketov/iterion/pkg/cli"
	"github.com/spf13/cobra"
)

// `iterion remote weeek …` — the binding of a team to a WEEEK project over the
// routes of a server, cloud or self-hosted. The commands are the tree of
// weeek.go; this file is the branch: the team (--team, else the common rule of
// the remote commands) and the client that reaches the server.

// newRemoteWeeekCmd is `iterion remote weeek`.
func newRemoteWeeekCmd() *cobra.Command {
	var team string
	return newWeeekTree(weeekTree{
		use:   "weeek",
		short: "Sync a team's WEEEK project with its native board (REST of the server)",
		long: `Bind the native board of a team to one WEEEK project, over the REST routes of the
server (cloud or self-hosted). The team is --team, else the usual choice of the
remote commands (ITERION_REMOTE_TEAM, the team switched to, the team of the
account). Changing anything needs the admin or owner role of the team; ` + "`show`" + `
needs membership.

Exit codes: 0 done; 1 any failure (a server error, a network failure, a flag or
an argument that does not parse); 2 an input error (an interval, an identifier,
a row of a list in the wrong form, a list flag together with its --no- flag, an
unbind without --yes, an empty token variable); 3 only ` + "`show --check`" + `: the
binding needs attention.

Example:
  printf '%s' "$WEEEK_TOKEN" | iterion remote weeek token set
  iterion remote weeek projects
  iterion remote weeek columns --project 101
  iterion remote weeek members
  iterion remote weeek tags
  iterion remote weeek bind --project 101 --import-rule "backlog=Все задачи" --tag-map 31=bug
  iterion remote weeek enable
  iterion remote weeek show --check || echo "needs attention: $?"`,
		flags: func(root *cobra.Command) {
			root.PersistentFlags().StringVar(&team, "team", "", "Team id (default: switched/active team)")
		},
		open: func() cli.WeeekOpen {
			return func() (cli.WeeekBackend, func(), error) {
				c, err := remoteClient()
				if err != nil {
					return nil, nil, err
				}
				return cli.NewRemoteWeeek(c, team), func() {}, nil
			}
		},
	})
}

func init() {
	remoteCmd.AddCommand(newRemoteWeeekCmd())
}
