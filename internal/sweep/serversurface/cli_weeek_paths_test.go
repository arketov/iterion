package serversurface

import (
	"strings"
	"testing"

	"github.com/arketov/iterion/internal/routescan"
	"github.com/arketov/iterion/internal/sweepwalk"
)

// The paths of the WEEEK binding are new, and the two gates above judge a path
// only when the CLI spells it whole as a literal next to its method. This one
// holds the family itself, in both directions: every route of the contract is sent by
// `iterion remote weeek` in the spelling the gates read, and every route of the
// family the server registers has a command that sends it, so a route added
// without a command — or a command whose path drifted — turns this red rather
// than leaving the family looking alive from one side only (ОВ-8.1).
func TestEveryRouteOfTheWeeekBindingIsSentByTheCLIAndServed(t *testing.T) {
	t.Parallel()
	root := sweepwalk.ModuleRoot(t)
	table := routescan.ServedRouteTable(t, root)

	const base = "/api/teams/{id}/weeek-binding"
	want := []cliCall{
		{"GET", base},               // R1 show
		{"PUT", base + "/token"},    // R2 token set
		{"GET", base + "/projects"}, // R3 projects
		{"GET", base + "/columns"},  // R5 columns
		{"GET", base + "/members"},  // R11 members
		{"GET", base + "/tags"},     // R12 tags
		{"POST", base},              // R6 bind
		{"PUT", base},               // R7 update
		{"POST", base + "/enable"},  // R8 enable
		{"POST", base + "/disable"}, // R9 disable
		{"DELETE", base},            // R10 unbind
	}

	sent := map[cliCall]bool{}
	for _, c := range cliMethodPaths(t, root) {
		sent[cliCall{c.method, normalizeCLIPath(c.path)}] = true
	}
	served := map[cliCall]bool{}
	for _, route := range table {
		if strings.Contains(route.Pattern, "/weeek-binding") {
			served[cliCall{route.Method, route.Pattern}] = true
		}
	}

	for _, c := range want {
		if !sent[c] {
			t.Errorf("%s %s: no command of the CLI sends it (spelled whole, with {id}, beside its method)", c.method, c.path)
		}
		if !served[c] {
			t.Errorf("%s %s: no registration of the server serves it", c.method, c.path)
		}
	}
	for c := range served {
		if !sent[c] {
			t.Errorf("%s %s is served and no command of the CLI sends it", c.method, c.path)
		}
	}
	if len(served) != len(want) {
		t.Errorf("the server registers %d route(s) of the family, the contract has %d", len(served), len(want))
	}
}
