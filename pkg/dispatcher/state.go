package dispatcher

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/tracker"
)

// state is the in-memory bookkeeping the dispatcher's actor goroutine
// owns. Outside callers must reach it through typed commands posted on
// Dispatcher.cmds — never read these maps directly.
//
// "Claimed" is not a separate field — the union (running ∪ retries)
// is the live claim set. Dispatch checks both maps before picking up
// a candidate.
type state struct {
	running      map[string]*runningEntry
	retries      map[string]*retryEntry
	slotsByState map[string]int // running count per workflow state
	// tombstones holds issueIDs whose slot was reaped by
	// refreshRunningStates while the worker goroutine was still draining.
	// dispatch treats a tombstoned id as claimed so we don't land a
	// sibling dispatch on the same workspace; cmdRunFinished removes
	// the entry once the worker has actually exited.
	tombstones map[string]struct{}
	// lastTickAt is when the actor's tick loop last ran — the liveness
	// signal for "is the polling loop alive at all" (a dead loop shows
	// a frozen value instead of going silent). Actor-owned: written at
	// the top of every tick, read by buildSnapshot on the same
	// goroutine.
	lastTickAt time.Time
	// lastTrackerErr is the most recent failure from tracker.ListCandidates,
	// surfaced in the Snapshot so the dashboard can show "GitHub token
	// expired" / "Forgejo unreachable" rather than going silent. Cleared
	// after the next successful poll. The actor goroutine is the single
	// writer so no mutex is needed.
	lastTrackerErr   string
	lastTrackerErrAt time.Time
	// costCap is the latest daily spend-cap status, recomputed each tick
	// when a cap is configured (nil when disabled). Surfaced in the
	// Snapshot so the studio dispatcher view can render the cap banner.
	// Actor-goroutine-owned; no mutex needed.
	costCap *CostCapView
	// usageWallUntil is the instant the provider's quota window reopens,
	// set when a run is stopped by it (finishRun's usage-window arm). While
	// it is in the future no new card is picked up. Actor-owned, in-memory:
	// a restart loses it and the next refusal sets it again.
	usageWallUntil time.Time
	// discoveryInFlight is true while a candidate-discovery goroutine
	// (launchDiscovery → tracker.ListCandidates) is running off the actor
	// and has not yet posted its cmdCandidates result back. tick() sets it
	// before spawning the goroutine and cmdCandidates.apply clears it, so a
	// second poll tick while one is in flight skips starting another (no
	// overlapping discovery). Both writers run on the actor goroutine, so a
	// plain bool is race-free — no atomic needed. See ADR-028 Step 2.
	discoveryInFlight bool
	// dispatchSkips records eligible issues the actor refused to claim
	// because their explicit `bot` couldn't be resolved or has no
	// dispatch route. Keyed by issueID. Without this, an honest-fail
	// skip lived only in a dispatcher log line the studio operator never
	// sees, so a misconfigured ticket sat idle in the eligible lane with
	// no UI signal. Rebuilt each candidate scan (pruned to live
	// candidates in tick); an entry is cleared the moment its issue
	// successfully claims. Actor-goroutine-owned; no mutex needed.
	dispatchSkips map[string]DispatchSkipView
	// routerNoProbeWarned records that the "ticket_router is on but the tracker
	// cannot probe linked PRs" warning was already logged, so it fires once per
	// process rather than on every unassigned card. Actor-goroutine-owned; no
	// mutex needed.
	routerNoProbeWarned bool
	// routerBotWarned holds the botregistry.NormalizeName of every bot
	// ticket_router named that the dispatcher already warned it cannot run.
	// Never cleared — not by a config reload, not by the bot resolving again —
	// so each name is logged once per dispatcher instance. Actor-goroutine-owned;
	// no mutex needed.
	routerBotWarned map[string]bool
	// lastRunHoldWarned records the "refusing a fresh sibling" warn
	// already emitted for an issue (value = the reason). The dispatchSkips
	// entry can't carry this dedup: dispatch() deletes it before
	// resolveRunID runs, so a held card (live running/queued last_run)
	// would re-warn every poll. Cleared when the hold resolves and the
	// dispatch proceeds, or pruned when the issue leaves the candidate set.
	// Actor-goroutine-owned; no mutex needed.
	lastRunHoldWarned map[string]string
	// degradedWarned dedups the Warn for decision-changing degradations
	// (run store unreachable, unreadable run record): the FIRST failure of
	// an episode warns, repeats stay Debug, and recovery clears the key
	// with an Info. Without it these paths logged Debug only — invisible
	// at production log levels while they silently changed dispatch
	// decisions. Actor-goroutine-owned; no mutex needed.
	degradedWarned map[string]bool
	// sourceHolds are the cards whose last_run refused to resume because the
	// bot source changed (see source_hold.go). Keyed by issueID.
	// Actor-goroutine-owned. A not-yet-adopted hold is memory-only: a restart
	// costs one extra claim → refusal → hold cycle. An ADOPTED hold (the card
	// sits in an eligible column with no claim) is journalled to
	// dispatcher/source-holds.json and seeded in New, so a restart does not
	// turn the finished run into a fresh sibling.
	sourceHolds map[string]*sourceHold
}

func newState() *state {
	return &state{
		running:           map[string]*runningEntry{},
		retries:           map[string]*retryEntry{},
		slotsByState:      map[string]int{},
		tombstones:        map[string]struct{}{},
		dispatchSkips:     map[string]DispatchSkipView{},
		routerBotWarned:   map[string]bool{},
		lastRunHoldWarned: map[string]string{},
		degradedWarned:    map[string]bool{},
		sourceHolds:       map[string]*sourceHold{},
	}
}

// usageWallActive reports whether the provider's quota window is still shut,
// so new pickups must wait.
func (s *state) usageWallActive(now time.Time) bool {
	return s.usageWallUntil.After(now)
}

// isClaimed reports whether the actor is currently treating issueID
// as "ours" — either in flight or queued for retry (but not yet fired:
// once the retry timer fires we want the next tick to pick the issue
// up so the dispatch can carry the accumulated Attempt count), or
// tombstoned (slot reaped but worker still draining).
func (s *state) isClaimed(issueID string) bool {
	if _, ok := s.running[issueID]; ok {
		return true
	}
	if _, ok := s.tombstones[issueID]; ok {
		return true
	}
	r, ok := s.retries[issueID]
	if !ok {
		return false
	}
	return !r.Fired
}

// runningEntry tracks one in-flight dispatch. It outlives the actor's
// view of the goroutine. The actor owns the struct fields; the only
// off-actor liveness signal is the separate atomic heartbeat pointer
// below, which is intentionally shared with DispatchSpec.OnEvent.
type runningEntry struct {
	IssueID    string
	Identifier string
	RunID      string
	// WorkspaceGeneration is normally the run ID under cleanup policies. It
	// is empty under persist=keep, and for resumed runs that started on the
	// stable pre-generational path.
	WorkspaceGeneration string
	// CleanupWorkspaceOnSuccess snapshots the persist policy at dispatch
	// time. A config reload never retroactively deletes (or preserves) a
	// workspace already owned by an in-flight run.
	CleanupWorkspaceOnSuccess bool
	WorkflowState             string
	WorkspacePath             string
	StartedAt                 time.Time
	LastEventAt               time.Time
	LastEventName             string
	Attempt                   int
	// Cancel tears down the run's context WITH a cause. The cause is the
	// contract with the engine's interruption classifier
	// (runtime.handleContextDoneWithCheckpoint): runtime.ErrRunInterrupted
	// marks an INTERNAL stop (stall reap, external state change, dispatcher
	// shutdown) and persists failed_resumable so the ticket auto-resumes;
	// a nil cause is an OPERATOR cancel and persists terminal `cancelled`,
	// which the dispatcher never auto-resumes.
	Cancel context.CancelCauseFunc

	// CancelIssuedAt is non-zero once reconcileStalled has called
	// Cancel(); subsequent ticks suppress the cancel + warn re-spam
	// while the worker drains (F-CD-12). The actor goroutine is the
	// single writer so no mutex is needed.
	CancelIssuedAt time.Time

	// parkedNoticed brackets the log episode for a run the stall watchdog
	// is exempting because a subbot descendant awaits human input (see
	// exemptParkedFromStall). Without it a weekend-long review would emit
	// one line per tick; without any line at all, the exemption would be
	// indistinguishable from a hung watchdog. Actor-owned; no mutex.
	parkedNoticed bool

	// neverStarted is set by the worker when a lifecycle hook (after_create /
	// before_run) failed before the run was handed to the runner. A run id is
	// minted at claim time, but the engine creates the run (run.json) only
	// inside Dispatch, so such an id names nothing; recording it on the card
	// produced history rows that open to a 404. Atomic: the worker writes,
	// the actor reads.
	neverStarted atomic.Bool

	// setupPending is true between claim-time allocation (dispatch, on the
	// actor) and the off-actor setup worker reporting the in-progress
	// transition + workspace back via cmdDispatchSetupDone. It marks the
	// explicit claimed→running intermediate state (ADR-028 Step 4): the
	// transition's UpdateState runs off the actor, so for a brief window the
	// tracker may already read RunningState while the entry has not yet
	// recorded TransitionedFromState. The actor's reapers (refreshRunningStates,
	// reconcileStalled) skip setupPending entries so that in-flight transition
	// is not misread as an external move, and a run that has not started yet is
	// not stall-reaped on its claim-time watermark. Actor-owned; no mutex.
	setupPending bool

	// movedExternally is set by refreshRunningStates when the operator moved
	// the card out of the in-flight state and the run was interrupted for
	// that reason. finishRun reads it to tell that interruption apart from a
	// stall reap (same ErrRunInterrupted cause, still retried): the operator's
	// move is neither a failed attempt nor a reason to overwrite the state they
	// chose. Actor-owned (written and read on the actor); no mutex.
	movedExternally bool

	// TransitionedFromState is the issue's tracker state at Claim time
	// IFF the dispatcher then successfully moved it to
	// cfg.Agent.RunningState. Empty when no transition occurred
	// (running_state disabled, transition rejected, or the issue was
	// already in RunningState at Claim time). The cancel and shutdown
	// paths read this to revert the transition; the clean-finish path
	// intentionally leaves the issue in RunningState.
	TransitionedFromState string

	// lastEventAtomicNano is updated synchronously by the OnEvent
	// callback (which runs in the runtime engine's goroutine). It
	// exists so reconcileStalled doesn't depend on the actor having
	// drained queued cmdEvent messages — the 2026-05-21 dogfood showed
	// runs being false-positive-stalled at the exact 10min mark when
	// tool events were still firing every few seconds. The actor-owned
	// LastEventAt above is still maintained via cmdEvent.apply for
	// observability (LastEventName, snapshot rendering), but stall
	// detection now reads this atomic.
	lastEventAtomicNano atomic.Int64

	// claim is the lease heartbeat session for this dispatch (nil when
	// the tracker has no lease backend). Actor-owned pointer; the session
	// itself is goroutine-safe. It OUTLIVES the entry on the finish path
	// (rides finishPlan into the worker) and is stopped on the park/hold
	// paths by stopClaimSession.
	claim *claimSession

	// issueSnapshot is the tracker.Issue snapshot used to render
	// dispatch.vars. Kept so the dispatcher can render a fresh prompt
	// on retry without re-fetching from the tracker.
	issueSnapshot tracker.Issue

	// slotState is the column whose per-state slot (slotsByState) this run
	// holds: the column its card was first claimed from, which differs from
	// WorkflowState when a run is resumed from the running column after a
	// restart. Empty = WorkflowState. Never read by refreshRunningStates.
	slotState string
}

// slotColumn is the column whose slotsByState counter this run holds.
func (r *runningEntry) slotColumn() string {
	if r.slotState != "" {
		return r.slotState
	}
	return r.WorkflowState
}

// touchEvent records that an event was observed for this entry. Safe
// to call from any goroutine — backs the atomic heartbeat used by
// reconcileStalled.
func (r *runningEntry) touchEvent(t time.Time) {
	r.lastEventAtomicNano.Store(t.UnixNano())
}

// lastEventTime returns the freshest heartbeat seen by any goroutine
// (synchronously-updated atomic OR the actor's actor-applied
// LastEventAt). Returns the max of both to avoid a race where the
// atomic was set after the actor read but before reconcileStalled.
func (r *runningEntry) lastEventTime() time.Time {
	atomicNano := r.lastEventAtomicNano.Load()
	if atomicNano == 0 {
		return r.LastEventAt
	}
	atomicT := time.Unix(0, atomicNano)
	if atomicT.After(r.LastEventAt) {
		return atomicT
	}
	return r.LastEventAt
}

// retryEntry tracks one pending retry. Used both for the timer
// bookkeeping (Timer + DueAt) and to render the dashboard row.
type retryEntry struct {
	IssueID    string
	Identifier string
	Attempt    int
	DueAt      time.Time
	LastError  string
	// LastHook / LastHookExit name the lifecycle hook whose failure produced
	// LastError (empty when the failure was not a hook's) and its exit code
	// (-1: no exit status — could not start, or timed out).
	LastHook       string
	LastHookExit   int
	LastHookStderr string
	// LastHookShell / LastHookShellPath / LastHookShellSource name the shell
	// that failed hook ran under (or was asked for), the executable started and
	// why it was picked (hostshell.Source).
	LastHookShell       string
	LastHookShellPath   string
	LastHookShellSource string
	Timer               *time.Timer
	// Fired is true once the backoff timer has expired and the entry
	// is ready for re-dispatch. We keep the entry around (with the
	// running Attempt count) instead of deleting it on timer fire so
	// the next dispatch can pick up the correct attempt number — the
	// old code deleted on fire and re-derived attempt as 0 on the
	// next tick.
	Fired bool
	// Removing is true while the operator's "remove from the retry queue" is
	// writing the give-up: the entry stays unfired (the card stays held) and a
	// timer that fires meanwhile does not flip it (cmdRetryDue).
	Removing bool
	// PrevRunID is the runID of the previous attempt that produced
	// this retry. When the prior run terminated in a resumable state
	// (`failed_resumable`, `cancelled`, `paused_operator`), the
	// dispatcher resumes from that run's checkpoint instead of
	// minting a fresh runID — the engine's resume machinery picks
	// up at the failing node rather than re-executing every upstream
	// node. Empty when the retry is intentionally a clean restart
	// (e.g. the prior run was `failed` without a checkpoint, or the
	// retry policy explicitly disabled resume).
	PrevRunID string
}

// Snapshot is the read-only view the dashboard consumes. Built on
// demand from inside the actor so callers always see a consistent
// snapshot of running/retries/slots.
type Snapshot struct {
	Name    string `json:"name"`
	Tracker string `json:"tracker"`
	// GeneratedAt stamps snapshot construction; LastTickAt stamps the
	// last poll-loop pass — the pair distinguishes "snapshot is fresh"
	// from "the loop itself is alive" (a wedged loop keeps serving
	// fresh snapshots with a frozen LastTickAt).
	GeneratedAt      time.Time `json:"generated_at"`
	LastTickAt       time.Time `json:"last_tick_at,omitempty"`
	PollingIntervalS float64   `json:"polling_interval_seconds"`
	StallTimeoutS    float64   `json:"stall_timeout_seconds"`
	// Paused is true when new dispatches are currently suspended via
	// Pause(); runs in flight are not affected.
	Paused  bool          `json:"paused"`
	Running []RunningView `json:"running"`
	Retries []RetryView   `json:"retries"`
	Slots   SlotsView     `json:"slots"`
	// LastTrackerError reports the most recent failure from the
	// tracker's ListCandidates call. Empty when the last poll
	// succeeded. The dashboard surfaces this as a banner so auth
	// failures (expired tokens, rotated credentials) don't silently
	// stall the dispatcher.
	LastTrackerError   string    `json:"last_tracker_error,omitempty"`
	LastTrackerErrorAt time.Time `json:"last_tracker_error_at,omitempty"`
	// LogPath is the file the host process writes its log to, when it
	// told the dispatcher (ITERION_DAEMON_LOG): the only place with the
	// full chronology of hook output. Empty when unknown.
	LogPath string `json:"log_path,omitempty"`
	// CostCap reports the per-(store, UTC-day) spend-cap status when a
	// cap is configured; nil when disabled. The dashboard renders a
	// banner + spend/limit when Exceeded.
	CostCap *CostCapView `json:"cost_cap,omitempty"`
	// DispatchSkips lists eligible issues the dispatcher refused to claim
	// this scan because their explicit `bot` is unresolvable or has no
	// dispatch route. Empty in the common case. The board + dispatcher
	// dashboard surface these so a misconfigured `bot:` is visible and
	// actionable instead of silently never running.
	DispatchSkips []DispatchSkipView `json:"dispatch_skips,omitempty"`
}

// DispatchSkipNoAssignee is DispatchSkipView.Kind for a ready card with no
// assignee and no bot while Config.RequireAssignee is on.
const DispatchSkipNoAssignee = "no_assignee"

// DispatchSkipNoBot is DispatchSkipView.Kind for a ready card whose assignee is
// not a bot the dispatcher can route to (a person's name, a typo, a bot
// disabled in the catalogue) while Config.RequireAssignee is on. The card is
// not run: the dispatcher never falls back to a default bot for it.
const DispatchSkipNoBot = "no_bot"

// DispatchSkipCompletionPending is DispatchSkipView.Kind for a card whose run
// finished cleanly but whose move to completed_state failed: the dispatcher
// keeps the claim and retries the move, and will NOT run the card again.
const DispatchSkipCompletionPending = "completion_pending"

// DispatchSkipSourceChanged is DispatchSkipView.Kind for a card whose last_run
// cannot be resumed because the bot source changed since it started. The card
// stays in its source column; the operator force-resumes the run or resets
// last_run.
const DispatchSkipSourceChanged = "source_changed"

// DispatchSkipQueued is DispatchSkipView.Kind for a routable card that waits for
// a free slot (global or per-state cap). It is not a refusal.
const DispatchSkipQueued = "queued"

// DispatchSkipLastRunActive is DispatchSkipView.Kind for a card whose last run
// is running or queued: the dispatcher refuses a fresh sibling. It is not a
// refusal the operator has to fix.
const DispatchSkipLastRunActive = "last_run_active"

// DispatchSkipRunFinished is DispatchSkipView.Kind for a card whose run finished
// cleanly and which the dispatcher itself returned to completed_state: it is
// not dispatched again until the card is moved to another column and back. Not
// an error.
const DispatchSkipRunFinished = "run_finished"

// DispatchSkipLastRunHold is DispatchSkipView.Kind for every other hold caused
// by the card's last run (cancelled by the operator, paused by a foreign owner,
// run store or workspace ownership unreadable). A warning: it needs an operator.
const DispatchSkipLastRunHold = "last_run_hold"

// isLastRunSkipKind reports whether kind is one of the last-run hold kinds,
// which noteQueued re-evaluates instead of preserving.
func isLastRunSkipKind(kind string) bool {
	switch kind {
	case DispatchSkipLastRunActive, DispatchSkipRunFinished, DispatchSkipLastRunHold:
		return true
	}
	return false
}

// DispatchSkipView is one entry of the "won't dispatch" surface: an
// eligible issue the dispatcher refused to claim because its explicit
// bot can't be resolved to a workflow file, or resolves but has no
// dispatch route (not in assignee_workflows). The remedy is operator-
// side — fix the `bot:` value or add it to assignee_workflows — so
// surfacing the reason turns a silent stall into an actionable signal.
type DispatchSkipView struct {
	IssueID    string `json:"issue_id"`
	Identifier string `json:"identifier"`
	Bot        string `json:"bot,omitempty"`
	// Assignee is the card's assignee, set so the UI can say which name is not
	// a bot ("no bot (artem)").
	Assignee string `json:"assignee,omitempty"`
	Reason   string `json:"reason"`
	// Kind classifies the skip so the UI can give it its own state:
	// "no_assignee" (ready card with no assignee/bot while require_assignee
	// is on), "no_bot" (the assignee is not a routable bot, same policy),
	// "completion_pending" (the run finished but the move to completed_state
	// failed and is being retried), "source_changed" (the last run cannot
	// resume: the bot source changed), "queued" (a routable card waiting for a
	// concurrency slot — not a refusal), "last_run_active" (the last run is
	// running or queued — not a refusal), "run_finished" (the run finished
	// cleanly and the card is parked — not a refusal), "last_run_hold" (any
	// other last-run hold: cancelled, foreign pause, unreadable store), or
	// empty for the bot-misconfiguration family.
	Kind string `json:"kind,omitempty"`
}

// CostCapView is the dashboard projection of the daily spend cap.
type CostCapView struct {
	Date           string  `json:"date"`
	SpentUSD       float64 `json:"spent_usd"`
	LimitUSD       float64 `json:"limit_usd"`
	Exceeded       bool    `json:"exceeded"`
	OverrideActive bool    `json:"override_active"`
}

// RunningView is one row of the dashboard's "running" table.
type RunningView struct {
	IssueID       string    `json:"issue_id"`
	Identifier    string    `json:"identifier"`
	RunID         string    `json:"run_id"`
	WorkflowState string    `json:"workflow_state"`
	WorkspacePath string    `json:"workspace_path,omitempty"`
	StartedAt     time.Time `json:"started_at"`
	LastEventAt   time.Time `json:"last_event_at"`
	LastEventName string    `json:"last_event_name,omitempty"`
	Attempt       int       `json:"attempt,omitempty"`
}

// DaemonLogEnv names the env var through which the host process (the desktop
// app's daemon spawner) tells the dispatcher where its log file is.
const DaemonLogEnv = "ITERION_DAEMON_LOG"

// RetryView is one row of the dashboard's "retries" table.
type RetryView struct {
	IssueID    string    `json:"issue_id"`
	Identifier string    `json:"identifier"`
	Attempt    int       `json:"attempt"`
	DueAt      time.Time `json:"due_at"`
	// Error is the FULL last-failure text (never truncated here; the
	// studio decides how to fold it).
	Error string `json:"error,omitempty"`
	// Hook names the lifecycle hook (after_create, before_run, …) whose
	// failure this is; empty when the failure was not a hook's.
	Hook string `json:"hook,omitempty"`
	// HookExitCode is that hook's exit code; absent when Hook is empty,
	// -1 when the hook produced no exit status (could not start, timeout).
	HookExitCode *int `json:"hook_exit_code,omitempty"`
	// HookStderr is the tail of the failed hook's stderr.
	HookStderr string `json:"hook_stderr,omitempty"`
	// HookShell is the shell or interpreter the failed hook ran under (pwsh,
	// powershell, sh, bash, python …) — or the one it was asked for when none
	// could be started. HookShellPath is the executable started and
	// HookShellSource why it was picked: explicit (the hook's `shell:`), env
	// (ITERION_SHELL), default, posix-script, shebang or extension.
	HookShell       string `json:"hook_shell,omitempty"`
	HookShellPath   string `json:"hook_shell_path,omitempty"`
	HookShellSource string `json:"hook_shell_source,omitempty"`
}

// SlotsView reports concurrency usage at the moment of capture.
type SlotsView struct {
	GlobalMax    int            `json:"global_max"`
	GlobalUsed   int            `json:"global_used"`
	PerStateMax  map[string]int `json:"per_state_max,omitempty"`
	PerStateUsed map[string]int `json:"per_state_used,omitempty"`
}
