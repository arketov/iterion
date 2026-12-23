package dispatcher

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/botregistry"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	iterlog "github.com/arketov/iterion/pkg/log"
)

const (
	// routerWarnMarker tells the once-per-name router WARN from every other line.
	routerWarnMarker = "logged once per bot name"
	// cardBotWarnUnresolved / cardBotWarnUnrouted are the per-card, per-tick
	// WARNs of a bot the card itself names.
	cardBotWarnUnresolved = `names bot "feature-dev" which can't be resolved`
	cardBotWarnUnrouted   = `names bot "feature-dev" which resolves to a file but has no active dispatch route`
)

// routerSkipFixture is a dispatcher with ticket_router on, a tracker that
// answers "no linked PR", an empty bots.paths directory and a WARN buffer.
type routerSkipFixture struct {
	c       *Dispatcher
	ft      *prRouterTracker
	botsDir string
	log     *bytes.Buffer
	// launched receives every run a runner of this fixture was handed.
	launched chan routedLaunch
}

type routedLaunch struct {
	runner string
	spec   DispatchSpec
}

// newRouterSkipFixture runs on a single-workflow runner; routeBy swaps in a
// routing one.
func newRouterSkipFixture(t *testing.T) *routerSkipFixture {
	t.Helper()
	ft := newPRRouterTracker(false)
	f := &routerSkipFixture{
		c:        routerTestDispatcher(t, ft),
		ft:       ft,
		botsDir:  t.TempDir(),
		log:      &bytes.Buffer{},
		launched: make(chan routedLaunch, 16),
	}
	f.c.logger = iterlog.New(iterlog.LevelWarn, f.log)
	f.c.setRunner(f.runner("single"))
	cfg := *f.c.cfg.Load()
	cfg.Bots.Paths = []string{f.botsDir}
	f.c.cfg.Store(&cfg)
	return f
}

func (f *routerSkipFixture) runner(name string) *StubRunner {
	return &StubRunner{Handler: func(_ context.Context, spec DispatchSpec) error {
		f.launched <- routedLaunch{runner: name, spec: spec}
		return nil
	}}
}

// routeBy installs a routing runner over the fixture's bots.paths whose static
// entries are doubles named after their key.
func (f *routerSkipFixture) routeBy(staticKeys ...string) {
	static := map[string]Runner{}
	for _, k := range staticKeys {
		static[k] = f.runner(k)
	}
	f.c.setRunner(&RoutingRunner{
		ByAssignee: static,
		BotsPaths:  []string{f.botsDir},
		compile:    func(string) (Runner, error) { return f.runner("dynamic"), nil },
	})
}

func (f *routerSkipFixture) setImplementBot(name string) {
	cfg := *f.c.cfg.Load()
	cfg.TicketRouter.ImplementBot = name
	f.c.cfg.Store(&cfg)
}

// dispatch runs one pass of the card and waits for the workers it started.
func (f *routerSkipFixture) dispatch(t *testing.T, iss tracker.Issue) {
	t.Helper()
	f.ft.add(iss)
	f.c.dispatch(context.Background(), iss)
	done := make(chan struct{})
	go func() { f.c.workersWG.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("dispatch workers did not finish")
	}
}

func unassignedCard(id string) tracker.Issue {
	return tracker.Issue{ID: id, Identifier: "T-" + id, Title: "go", WorkflowState: "ready"}
}

// assertSkipped checks the card is idle with a kindless skip for bot, neither
// claimed nor handed to a runner, and returns the reason.
func (f *routerSkipFixture) assertSkipped(t *testing.T, id, bot string) string {
	t.Helper()
	skip, ok := f.c.state.dispatchSkips[id]
	if !ok {
		t.Fatalf("card %s: expected a dispatch skip", id)
	}
	if skip.Bot != bot || skip.Kind != "" {
		t.Fatalf("card %s: skip bot=%q kind=%q, want bot=%q and an empty kind", id, skip.Bot, skip.Kind, bot)
	}
	if n := f.ft.claimCallsFor(id); n != 0 {
		t.Fatalf("card %s: a skipped card was claimed %d times", id, n)
	}
	if n := len(f.launched); n != 0 {
		t.Fatalf("card %s: a skipped card launched %d runs", id, n)
	}
	return skip.Reason
}

// assertLaunched checks the card passed the guard and returns the run it was
// handed to.
func (f *routerSkipFixture) assertLaunched(t *testing.T, id string) routedLaunch {
	t.Helper()
	if skip, ok := f.c.state.dispatchSkips[id]; ok {
		t.Fatalf("card %s: unexpected dispatch skip: %+v", id, skip)
	}
	if n := f.ft.claimCallsFor(id); n != 1 {
		t.Fatalf("card %s: claimed %d times, want 1", id, n)
	}
	select {
	case got := <-f.launched:
		if got.spec.Issue == nil || got.spec.Issue.ID != id {
			t.Fatalf("card %s: the launched run belongs to another card: %+v", id, got.spec.Issue)
		}
		return got
	default:
		t.Fatalf("card %s: no run was launched", id)
		return routedLaunch{}
	}
}

func (f *routerSkipFixture) warnCount(substr string) int {
	return strings.Count(f.log.String(), substr)
}

func (f *routerSkipFixture) resolverError(t *testing.T, name string) string {
	t.Helper()
	_, err := botregistry.ResolveBotPath(name, []string{f.botsDir})
	if err == nil {
		t.Fatalf("bot %q resolves, the test needs it not to", name)
	}
	return err.Error()
}

// unresolvedDefaultReason is the whole reason of the default implement bot when
// bots.paths does not hold it.
func (f *routerSkipFixture) unresolvedDefaultReason(t *testing.T) string {
	t.Helper()
	return `bot "feature-dev" can't be resolved (` + f.resolverError(t, "feature-dev") + `)` +
		`; it was chosen by ticket_router, not by the card (ticket_router.implement_bot is empty, so it defaults to "feature-dev")` +
		`; fix: put the bot under bots.paths, route it in assignee_workflows, or set ticket_router.implement_bot to another bot`
}

func routerWarnLine(reason string) string {
	return "dispatcher: " + reason + " — skipping the cards ticket_router sends to this bot (refusing to silently run the default workflow); logged once per bot name, retried every tick"
}

func (f *routerSkipFixture) writeBot(t *testing.T, name string, enabled bool) {
	t.Helper()
	manifest := "name: " + name + "\n"
	if !enabled {
		manifest += "enabled: false\n"
	}
	writeStaticBundle(t, f.botsDir, name, manifest)
}

// Rows 1 and 4: an empty implement_bot with no feature-dev under bots.paths
// skips the card, and the reason names the router, the key and the three fixes.
func TestRouterSkip_UnresolvedDefaultBotSaysTheRouterChoseIt(t *testing.T) {
	f := newRouterSkipFixture(t)
	f.dispatch(t, unassignedCard("i1"))

	reason := f.assertSkipped(t, "i1", "feature-dev")
	for _, want := range []string{"ticket_router", "implement_bot", "bots.paths", "assignee_workflows", "feature-dev"} {
		if !strings.Contains(reason, want) {
			t.Errorf("reason lacks %q: %s", want, reason)
		}
	}
	if want := f.unresolvedDefaultReason(t); reason != want {
		t.Fatalf("reason:\n got %s\nwant %s", reason, want)
	}
	if line := routerWarnLine(reason); f.warnCount(line) != 1 {
		t.Fatalf("want the WARN %q once, log: %s", line, f.log.String())
	}
	if strings.Contains(f.log.String(), "T-i1") {
		t.Fatalf("the router WARN names a bot, not a card: %s", f.log.String())
	}
}

// Row 2: the same config with feature-dev under bots.paths launches the card.
func TestRouterSkip_DefaultBotUnderBotsPathsLaunches(t *testing.T) {
	f := newRouterSkipFixture(t)
	f.writeBot(t, "feature-dev", true)
	f.dispatch(t, unassignedCard("i1"))

	if got := f.assertLaunched(t, "i1"); got.spec.Assignee != "feature-dev" {
		t.Fatalf("launched with route key %q, want feature-dev", got.spec.Assignee)
	}
	if n := f.warnCount(routerWarnMarker); n != 0 {
		t.Fatalf("a launched card warned: %s", f.log.String())
	}
}

// Rows 3 and 5: a configured implement_bot is the one named, not the default.
func TestRouterSkip_UnresolvedConfiguredBotQuotesTheConfigValue(t *testing.T) {
	f := newRouterSkipFixture(t)
	f.setImplementBot("ghost-bot")
	f.dispatch(t, unassignedCard("i1"))

	reason := f.assertSkipped(t, "i1", "ghost-bot")
	if !strings.Contains(reason, `ticket_router.implement_bot is "ghost-bot"`) {
		t.Fatalf("reason does not quote the configured value: %s", reason)
	}
	if strings.Contains(reason, "defaults to") {
		t.Fatalf("reason claims a default for a configured value: %s", reason)
	}
}

// Row 6: the bot is found but switched off, so the reason offers to enable it
// and not to put it under bots.paths.
func TestRouterSkip_BotWithoutRouteOffersToEnableIt(t *testing.T) {
	f := newRouterSkipFixture(t)
	f.writeBot(t, "feature-dev", false)
	f.routeBy()
	f.dispatch(t, unassignedCard("i1"))

	reason := f.assertSkipped(t, "i1", "feature-dev")
	want := `bot "feature-dev" has no active dispatch route (disabled in catalog or unrouted)` +
		`; it was chosen by ticket_router, not by the card (ticket_router.implement_bot is empty, so it defaults to "feature-dev")` +
		`; fix: enable the bot in the catalog, route it in assignee_workflows, or set ticket_router.implement_bot to another bot`
	if reason != want {
		t.Fatalf("reason:\n got %s\nwant %s", reason, want)
	}
	for _, sub := range []string{"ticket_router", "implement_bot", "assignee_workflows", "enable the bot in the catalog", "feature-dev"} {
		if !strings.Contains(reason, sub) {
			t.Errorf("reason lacks %q: %s", sub, reason)
		}
	}
	if strings.Contains(reason, "bots.paths") {
		t.Errorf("a found bot cannot be fixed through bots.paths: %s", reason)
	}
	if line := routerWarnLine(reason); f.warnCount(line) != 1 {
		t.Fatalf("want the WARN %q once, log: %s", line, f.log.String())
	}
}

// Row 7: a bot the card names keeps its own reason and warns on every tick,
// also after the router already warned about the same name.
func TestRouterSkip_CardNamedBotKeepsItsReasonAndWarnsEveryTick(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, f *routerSkipFixture)
		base  func(t *testing.T, f *routerSkipFixture) string
		warn  string
	}{
		{
			name:  "unresolved",
			setup: func(*testing.T, *routerSkipFixture) {},
			base: func(t *testing.T, f *routerSkipFixture) string {
				return `bot "feature-dev" can't be resolved (` + f.resolverError(t, "feature-dev") + `)`
			},
			warn: cardBotWarnUnresolved,
		},
		{
			name: "no route",
			setup: func(t *testing.T, f *routerSkipFixture) {
				f.writeBot(t, "feature-dev", false)
				f.routeBy()
			},
			base: func(*testing.T, *routerSkipFixture) string {
				return `bot "feature-dev" has no active dispatch route (disabled in catalog or unrouted)`
			},
			warn: cardBotWarnUnrouted,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newRouterSkipFixture(t)
			tc.setup(t, f)
			f.dispatch(t, unassignedCard("i1"))
			card := unassignedCard("i2")
			card.Bot = "feature-dev"
			for range 3 {
				f.dispatch(t, card)
			}

			if reason, want := f.assertSkipped(t, "i2", "feature-dev"), tc.base(t, f); reason != want {
				t.Fatalf("reason:\n got %s\nwant %s", reason, want)
			}
			if n := f.warnCount(tc.warn); n != 3 {
				t.Fatalf("want one card WARN per tick (3), got %d: %s", n, f.log.String())
			}
			if n := f.warnCount(routerWarnMarker); n != 1 {
				t.Fatalf("want the one router WARN, got %d: %s", n, f.log.String())
			}
		})
	}
}

// Rows 8, 9 and 10: one router WARN per normalized bot name, whatever the number
// of cards and ticks; the skip is rewritten every time.
func TestRouterSkip_WarnsOncePerBotName(t *testing.T) {
	f := newRouterSkipFixture(t)
	pass := func(bot string) {
		t.Helper()
		for _, id := range []string{"i1", "i2"} {
			delete(f.c.state.dispatchSkips, id)
			f.dispatch(t, unassignedCard(id))
			f.assertSkipped(t, id, bot)
		}
	}

	for range 3 {
		pass("feature-dev")
	}
	if n := f.warnCount(routerWarnMarker); n != 1 || f.warnCount(`bot "feature-dev" can't be resolved`) != 1 {
		t.Fatalf("want one WARN naming feature-dev, got %d: %s", n, f.log.String())
	}

	f.setImplementBot("ghost-bot")
	pass("ghost-bot")
	if n := f.warnCount(routerWarnMarker); n != 2 || f.warnCount(`bot "ghost-bot" can't be resolved`) != 1 {
		t.Fatalf("a new name wants a second WARN, got %d: %s", n, f.log.String())
	}

	f.setImplementBot("")
	pass("feature-dev")
	f.setImplementBot("Feature_Dev")
	pass("Feature_Dev")
	if n := f.warnCount(routerWarnMarker); n != 2 {
		t.Fatalf("an already warned name warned again, got %d: %s", n, f.log.String())
	}
}

// Row 11: the bot resolving once does not re-arm the WARN.
func TestRouterSkip_ResolvingTheBotDoesNotRearmTheWarn(t *testing.T) {
	f := newRouterSkipFixture(t)
	f.dispatch(t, unassignedCard("i1"))
	f.assertSkipped(t, "i1", "feature-dev")

	f.writeBot(t, "feature-dev", true)
	f.dispatch(t, unassignedCard("i1"))
	f.assertLaunched(t, "i1")

	if err := os.RemoveAll(filepath.Join(f.botsDir, "feature-dev")); err != nil {
		t.Fatal(err)
	}
	f.dispatch(t, unassignedCard("i2"))
	f.assertSkipped(t, "i2", "feature-dev")
	if n := f.warnCount(routerWarnMarker); n != 1 {
		t.Fatalf("want one WARN over the whole life, got %d: %s", n, f.log.String())
	}
}

// Row 12: an assignee_workflows entry is enough for the router's bot.
func TestRouterSkip_StaticEntryRoutesTheRouterBot(t *testing.T) {
	f := newRouterSkipFixture(t)
	f.routeBy("Feature_Dev")
	f.dispatch(t, unassignedCard("i1"))

	got := f.assertLaunched(t, "i1")
	if got.runner != "Feature_Dev" || got.spec.Assignee != "feature-dev" {
		t.Fatalf("launched on %q with route key %q, want the Feature_Dev entry and feature-dev", got.runner, got.spec.Assignee)
	}
	if f.log.Len() != 0 {
		t.Fatalf("a routed card warned: %s", f.log.String())
	}
}

// Row 13: without the entry the routing runner skips the card like row 1.
func TestRouterSkip_WithoutStaticEntryTheRouterBotIsSkipped(t *testing.T) {
	f := newRouterSkipFixture(t)
	f.routeBy()
	f.dispatch(t, unassignedCard("i1"))

	if reason, want := f.assertSkipped(t, "i1", "feature-dev"), f.unresolvedDefaultReason(t); reason != want {
		t.Fatalf("reason:\n got %s\nwant %s", reason, want)
	}
}

// Row 14: the static entry routes whether or not the catalogue switches the bot
// of that name off.
func TestRouterSkip_StaticEntryRoutesABotDisabledInTheCatalog(t *testing.T) {
	f := newRouterSkipFixture(t)
	f.writeBot(t, "feature-dev", false)
	f.routeBy("feature-dev")
	f.dispatch(t, unassignedCard("i1"))

	if got := f.assertLaunched(t, "i1"); got.runner != "feature-dev" {
		t.Fatalf("launched on %q, want the static entry", got.runner)
	}
}

// Row 15: a static entry does not stand in for bots.paths on a bot the card
// names.
func TestRouterSkip_StaticEntryDoesNotCoverACardNamedBot(t *testing.T) {
	f := newRouterSkipFixture(t)
	f.routeBy("feature-dev")
	card := unassignedCard("i1")
	card.Bot = "feature-dev"
	f.dispatch(t, card)

	want := `bot "feature-dev" can't be resolved (` + f.resolverError(t, "feature-dev") + `)`
	if reason := f.assertSkipped(t, "i1", "feature-dev"); reason != want {
		t.Fatalf("reason:\n got %s\nwant %s", reason, want)
	}
	if n := f.warnCount(routerWarnMarker); n != 0 {
		t.Fatalf("a card-named bot got the router WARN: %s", f.log.String())
	}
}

// Row 16: of two entries folding to one name, the lexicographically smallest
// key takes the run.
func TestRouterSkip_StaticEntriesFoldingToOneNameUseTheSmallestKey(t *testing.T) {
	f := newRouterSkipFixture(t)
	f.routeBy("feature_dev", "Feature_Dev")
	f.dispatch(t, unassignedCard("i1"))

	if got := f.assertLaunched(t, "i1"); got.runner != "Feature_Dev" {
		t.Fatalf("launched on %q, want Feature_Dev", got.runner)
	}
}
