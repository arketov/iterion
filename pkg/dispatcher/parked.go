package dispatcher

import (
	"context"
	"errors"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/store"
)

// reconcileParked sweeps cards parked in the awaiting-input column whose
// runs have since reached a terminal status. Every resume surface — CLI
// `iterion resume`, the studio run console, answer-from-board — completes
// the run OUTSIDE the dispatcher (the pause arm's worker returned when the
// run parked), so without this sweep the card strands in awaiting_input
// with its claim retained forever.
//
// finished → CompletedState; hard-failed (non-resumable) → FailedState.
// A dispatcher-owned run orphaned by a restart (failed_resumable /
// PROCESS_ORPHANED) returns its card to RunningState so dispatch resumes it.
// Operator-owned statuses (paused_*, other failed_resumable, cancelled) and
// in-flight ones (running, queued) stay parked — the card genuinely still
// awaits the operator. Native-tracker only (optional-interface seam, same as
// stampLastRun/setAwaitingInput); every call is local disk I/O, safe on
// the actor per the ADR-028 Step 3 boundary.
func (c *Dispatcher) reconcileParked(ctx context.Context) {
	lister, ok := c.tracker.(interface {
		ListAwaitingInput(marker string) ([]tracker.Issue, error)
	})
	if !ok {
		return
	}
	look, ok := c.tracker.(interface {
		LastRunForIssue(id string) (string, error)
	})
	if !ok {
		return
	}
	parked, err := lister.ListAwaitingInput(c.hostMarker)
	if err != nil {
		c.logger.Warn("dispatcher: parked sweep list: %v", err)
		return
	}
	if len(parked) == 0 {
		return
	}
	cfg := c.cfg.Load()
	rs, err := c.openRunStore()
	if err != nil {
		c.logger.Debug("dispatcher: open store for parked sweep: %v", err)
		return
	}
	moved := false
	for _, iss := range parked {
		if _, running := c.state.running[iss.ID]; running {
			continue // a live worker owns it (e.g. mid re-dispatch)
		}
		runID, err := look.LastRunForIssue(iss.ID)
		if err != nil || runID == "" {
			continue
		}
		var target string
		run, loadErr := c.loadRunForDecision(rs, runID, "parked sweep")
		if loadErr != nil {
			continue
		}
		// Point 5: whatever episode the card's last run is in — any ending or
		// pause, not only the ones this pass moves the card for — is written to
		// the card. Runs before the pause check of tick(), so it works while
		// dispatch is suspended; an episode already written (point 4) costs one
		// read of the board's memory and no lock.
		c.recordEpisodeRun(run)
		switch run.Status {
		case store.RunStatusRunning, store.RunStatusQueued:
			// The operator answered and the run is working again: the card
			// no longer awaits anyone. Follow it out of the column.
			if c.adoptResumedParkedRun(ctx, iss, runID, cfg.Agent.RunningState) {
				moved = true
			}
			continue
		case store.RunStatusFailedResumable:
			// A restart killed the run after an out-of-band resume: nobody
			// is left to resume it and awaiting_input is no launch column,
			// so hand the card back to the running column for the
			// dispatcher to resume the same run.
			if !isDispatcherOrphanedRun(run) || cfg.Agent.RunningState == "" {
				continue
			}
			target = cfg.Agent.RunningState
			c.logger.Info("dispatcher: %s run %s was orphaned by a restart — returning the awaiting-input card to %q so it resumes", iss.Identifier, runID, target)
		case store.RunStatusFinished:
			target = cfg.Agent.CompletedState
			c.logger.Info("dispatcher: %s resumed out-of-band and finished (run=%s) — moving awaiting-input card to %q", iss.Identifier, runID, target)
		case store.RunStatusFailed:
			target = cfg.Agent.FailedState
			c.logger.Warn("dispatcher: %s resumed out-of-band and failed hard (run=%s) — moving awaiting-input card to %q", iss.Identifier, runID, target)
		default:
			continue // still paused / resumable / in flight — genuinely awaiting the operator
		}
		if target == "" || target == native.StateAwaitingInput {
			continue
		}
		c.setAwaitingInput(iss.ID, false, nil)
		if err := c.tracker.UpdateState(ctx, iss.ID, target); err != nil {
			c.logger.Warn("dispatcher: parked sweep move %s → %q: %v", iss.Identifier, target, err)
			continue
		}
		// Transition FIRST, Release LAST (same ordering as the finish
		// worker): the claim keeps ListCandidates away until the card is
		// in its final, mostly-non-eligible state.
		c.dropJournalAfterRelease(iss.ID, iss.Identifier,
			c.tracker.Release(ctx, iss.ID, c.hostMarker))
		moved = true
	}
	if moved {
		c.fireSnapshot()
	}
}

// adoptResumedParkedRun moves a parked card whose run was answered and resumed
// out-of-band (still running or queued) from awaiting_input to the running
// column, so the board stops saying "this needs me" while the bot works.
//
// The card then sits in an eligible column with a live run, so it is protected
// the way reconcileSourceHolds protects a force-resumed card: an adopted hold,
// journalled, stops a fresh dispatch and files the card when the run ends. The
// claim is released LAST, once the hold is durable. A run that pauses again is
// re-parked by reconcileStrandedPaused. Returns true when the card moved.
func (c *Dispatcher) adoptResumedParkedRun(ctx context.Context, iss tracker.Issue, runID, runningState string) bool {
	if runningState == "" || runningState == native.StateAwaitingInput {
		return false
	}
	if !c.moveHeldCard(ctx, iss.ID, iss.Identifier, native.StateAwaitingInput, runningState) {
		return false
	}
	c.setAwaitingInput(iss.ID, false, nil)
	if c.state.sourceHolds == nil {
		c.state.sourceHolds = map[string]*sourceHold{}
	}
	c.state.sourceHolds[iss.ID] = &sourceHold{
		identifier:  iss.Identifier,
		runID:       runID,
		sourceState: native.StateAwaitingInput,
		adopted:     true,
		fromParked:  true,
	}
	c.persistSourceHolds()
	c.dropJournalAfterRelease(iss.ID, iss.Identifier,
		c.tracker.Release(ctx, iss.ID, c.hostMarker))
	c.logger.Info("dispatcher: %s run %s was answered and resumed out-of-band — card moved from awaiting-input to %q and followed to its end", iss.Identifier, runID, runningState)
	return true
}

// reconcileSettledClaims releases the claim a paused run left behind when the
// card is no longer in awaiting_input. A pause retains the claim on purpose
// (ADR-014); reconcileParked frees it only for cards still parked. When the run
// resumes out-of-band and moves its OWN card elsewhere (blocked, done, or back
// to ready after an operator drag), the claim stays for good and
// ListCandidates never offers the card again.
//
// A claim is released only when this daemon holds it, its lease ran out (a
// live finish worker keeps renewing it until its last write, so the lease is
// what tells a dead hold from the window after finishRun dropped the running
// entry), no worker or retry owns the card, and the last run is settled:
// absent, finished or hard-failed. Paused, resumable, cancelled and in-flight
// runs keep it. The card's column is never touched. Native-tracker only.
func (c *Dispatcher) reconcileSettledClaims(ctx context.Context, now time.Time) {
	lister, ok := c.tracker.(interface {
		ListSettledClaimCandidates(marker string, cutoff time.Time) ([]tracker.Issue, error)
	})
	if !ok {
		return
	}
	look, ok := c.tracker.(interface {
		LastRunForIssue(id string) (string, error)
	})
	if !ok {
		return
	}
	cands, err := lister.ListSettledClaimCandidates(c.hostMarker, now)
	if err != nil {
		c.logger.Warn("dispatcher: settled-claim sweep list: %v", err)
		return
	}
	if len(cands) == 0 {
		return
	}
	var rs *store.FilesystemRunStore
	released := false
	for _, iss := range cands {
		if _, running := c.state.running[iss.ID]; running {
			continue
		}
		if _, retrying := c.state.retries[iss.ID]; retrying {
			continue
		}
		if _, draining := c.state.tombstones[iss.ID]; draining {
			continue
		}
		runID, err := look.LastRunForIssue(iss.ID)
		if err != nil {
			continue
		}
		if runID != "" {
			if rs == nil {
				if rs, err = c.openRunStore(); err != nil {
					c.logger.Debug("dispatcher: open store for settled-claim sweep: %v", err)
					return
				}
			}
			switch c.runStatusFrom(rs, runID) {
			case store.RunStatusFinished, store.RunStatusFailed:
			default:
				continue // paused / resumable / cancelled / in flight / unreadable — still held
			}
		}
		c.logger.Info("dispatcher: %s holds a settled claim (column=%s, run=%s) — released", iss.Identifier, iss.WorkflowState, runID)
		c.dropJournalAfterRelease(iss.ID, iss.Identifier,
			c.tracker.Release(ctx, iss.ID, c.hostMarker))
		released = true
	}
	if released {
		c.fireSnapshot()
	}
}

// lastRunID is the tracker's persisted last_run pointer, or "" when
// the adapter has no lookup (github/forgejo) or the card has never
// been dispatched. Native-only today, same seam as stampLastRun.
func (c *Dispatcher) lastRunID(issueID string) string {
	look, ok := c.tracker.(interface {
		LastRunForIssue(id string) (string, error)
	})
	if !ok {
		return ""
	}
	runID, err := look.LastRunForIssue(issueID)
	if err != nil || runID == "" {
		return ""
	}
	return runID
}

// reparkToAwaitingInput moves a card whose last_run is still paused
// back to the awaiting-input column, same run id. Caller owns the
// claim (so ListCandidates stays away even if the column is missing).
func (c *Dispatcher) reparkToAwaitingInput(iss tracker.Issue, runID string) bool {
	// A retry can coexist with the persisted pause when the run was
	// resumed out-of-band while its dispatcher retry timer was pending.
	// Re-parking supersedes that stale retry: leaving it behind would keep
	// a phantom row in the dashboard and reuse its attempt on a later run.
	if retry, ok := c.state.retries[iss.ID]; ok {
		if retry.Timer != nil {
			retry.Timer.Stop()
		}
		delete(c.state.retries, iss.ID)
	}
	// Unfenced on purpose: the re-park claim was just taken by THIS
	// marker via the tokenless tracker path and no session exists for
	// it — same semantics as before the fence; the parked card is then
	// protected by the reaper's paused-run exemption, not by a lease.
	c.setAwaitingInput(iss.ID, true, nil)
	moved := c.moveToAwaitingInput(iss.ID, iss.Identifier, nil)
	if !moved {
		return false
	}
	c.logger.Info(
		"dispatcher: %s last run %s is still paused — re-parked in awaiting-input, refusing a fresh run",
		iss.Identifier, runID,
	)
	return true
}

// reparkClaimedIfLastRunWaiting stops a fresh dispatch when last_run is
// already paused for a human or the operator. The ticket must already
// be claimed by this tick (so ListCandidates stays away). Returns true
// when the caller must abort — the card is parked again, same run.
// Only dispatcher-owned runs are re-parked (see isDispatcherPausedRun);
// other paused runs still block the mint via lastRunForbidsFresh in
// resolveRunID, just without touching the card.
func (c *Dispatcher) reparkClaimedIfLastRunWaiting(iss tracker.Issue) bool {
	runID := c.lastRunID(iss.ID)
	if runID == "" {
		return false
	}
	rs, err := c.openRunStore()
	if err != nil {
		c.logger.Debug("dispatcher: open store for re-park check: %v", err)
		return false
	}
	r, err := c.loadRunForDecision(rs, runID, "re-park check")
	if err != nil {
		return false
	}
	if !isDispatcherPausedRun(r) {
		return false
	}
	if !c.reparkToAwaitingInput(iss, runID) {
		// No awaiting-input column: the retained claim keeps the paused card
		// safe, while the skip explains why it is held in its current lane.
		c.recordDispatchSkip(iss, "last run "+runID+" is still paused — held in place because the awaiting-input move failed")
	}
	c.fireSnapshot()
	return true
}

// reconcileStrandedPaused re-parks eligible cards whose last_run is
// still paused for a human or the operator. The usual case is a
// studio reboot: SweepStaleClaims dropped the park-claim, in_progress
// is eligible, and without this sweep the next dispatch would mint a
// sibling from entry. Also catches an out-of-band `iterion resume`
// that re-paused on a later human node — the dispatcher worker had
// already returned, so finishRun never moved the card.
//
// Only dispatcher-owned runs are re-parked (see isDispatcherPausedRun):
// a pipelines-launched run belongs to the admission sweep's state
// machine, which only reconciles in_progress tickets — exiling its
// card to awaiting_input would strand it there after the answer.
//
// Runs on every tick, including while paused: reclaim is re-park,
// never a fresh run.
func (c *Dispatcher) reconcileStrandedPaused(ctx context.Context) {
	lister, ok := c.tracker.(interface {
		ListForRepark(marker string) ([]tracker.Issue, error)
	})
	if !ok {
		return
	}
	cards, err := lister.ListForRepark(c.hostMarker)
	if err != nil {
		c.logger.Warn("dispatcher: stranded-pause sweep list: %v", err)
		return
	}
	if len(cards) == 0 {
		return
	}
	rs, err := c.openRunStore()
	if err != nil {
		c.logger.Debug("dispatcher: open store for stranded-pause sweep: %v", err)
		return
	}
	moved := false
	for _, iss := range cards {
		if _, running := c.state.running[iss.ID]; running {
			continue
		}
		runID := c.lastRunID(iss.ID)
		if runID == "" {
			continue
		}
		r, err := rs.LoadRun(ctx, runID)
		if err != nil || !isDispatcherPausedRun(r) {
			continue
		}
		// Claim before the column move so a concurrent tick cannot
		// dispatch if awaiting_input is missing on a custom board.
		c.claims.Record(claimEntry{
			IssueID: iss.ID, Identifier: iss.Identifier,
			Marker: c.hostMarker, ClaimedAt: time.Now().UTC(),
		})
		if err := c.tracker.Claim(ctx, iss.ID, c.hostMarker); err != nil {
			c.claims.Remove(iss.ID)
			if !errors.Is(err, tracker.ErrClaimConflict) {
				c.logger.Warn("dispatcher: stranded-pause claim %s: %v", iss.Identifier, err)
			}
			continue
		}
		if c.reparkToAwaitingInput(iss, runID) {
			moved = true
			continue
		}
		// The claim is load-bearing when the board cannot represent the
		// awaiting-input column: releasing it would make the paused card a
		// dispatch candidate again. Keep it, but surface the in-place park
		// in the dashboard instead of leaving an invisible claimed card.
		c.recordDispatchSkip(iss, "last run "+runID+" is still paused — held in place because the awaiting-input move failed")
	}
	if moved {
		c.fireSnapshot()
	}
}

// isDispatcherOrphanedRun reports whether the run is a dispatcher-owned
// failed_resumable run whose process died (PROCESS_ORPHANED, written by the
// boot/periodic reaper or the dispatcher's own probe) — the one resumable
// failure the dispatcher resumes without an operator.
func isDispatcherOrphanedRun(r *store.Run) bool {
	return r != nil && r.Status == store.RunStatusFailedResumable &&
		r.FailureCode == store.FailureProcessOrphaned &&
		r.Source != nil && r.Source.Kind == store.RunSourceKindDispatcher
}

// isDispatcherPausedRun reports whether the run sits on a human/operator
// pause AND belongs to the dispatcher (RunSource stamps every dispatch).
// A run launched from the pipelines control center or the studio console
// (Source nil or another kind) is left to its owner's state machine —
// re-parking its card would only move the problem.
func isDispatcherPausedRun(r *store.Run) bool {
	if r == nil {
		return false
	}
	if r.Status != store.RunStatusPausedWaitingHuman && r.Status != store.RunStatusPausedOperator {
		return false
	}
	return r.Source != nil && r.Source.Kind == store.RunSourceKindDispatcher
}

// openRunStore builds the filesystem run store once for a sweep —
// store.New does MkdirAll + gitignore housekeeping, too expensive to
// repeat per card on the actor goroutine every tick.
func (c *Dispatcher) openRunStore() (*store.FilesystemRunStore, error) {
	if c.storeDir == "" {
		return nil, errors.New("no store dir")
	}
	s, err := store.New(c.storeDir, store.WithLogger(c.logger))
	// The choke point every resume/park/status decision reads through: an
	// unreachable store silently degrades all of them to "no information",
	// so the episode must be visible at production log levels.
	if err != nil {
		c.warnDegraded("run-store", "dispatcher: cannot open the run store at %s: %v — resume/park/status decisions degraded to 'no information' until it recovers", c.storeDir, err)
		return nil, err
	}
	c.clearDegraded("run-store")
	return s, nil
}

// loadRunForDecision reads a run whose status is about to change a
// dispatch decision. A MISSING record stays Debug — a pruned run is
// normal and self-describing; any other read error means the decision
// is being taken blind, which warns once per run until it reads again.
func (c *Dispatcher) loadRunForDecision(s *store.FilesystemRunStore, runID, what string) (*store.Run, error) {
	r, err := s.LoadRun(context.Background(), runID)
	// ONE key for the class: the episode is "run records are unreadable",
	// not "this run's record" — a per-run key would grow the dedup map by
	// one entry per broken run for the daemon's lifetime.
	const key = "run-read"
	switch {
	case err == nil:
		c.clearDegraded(key)
		return r, nil
	case store.RunAbsent(err):
		// Never existed, or deleted and tombstoned: gone either way, and a
		// tombstone must not open an "unreadable" episode.
		c.logger.Debug("dispatcher: run %s absent (%s): %v", runID, what, err)
		return nil, err
	default:
		c.warnDegraded(key, "dispatcher: cannot read run %s (%s): %v — deciding as if it held no information", runID, what, err)
		return nil, err
	}
}

// warnDegraded logs a decision-changing degradation at Warn once per
// episode (keyed); repeats stay Debug until clearDegraded closes the
// episode. Actor-goroutine-owned state, like every other c.state map.
func (c *Dispatcher) warnDegraded(key, format string, args ...any) {
	if c.state.degradedWarned[key] {
		c.logger.Debug(format, args...)
		return
	}
	c.state.degradedWarned[key] = true
	c.logger.Warn(format, args...)
}

// clearDegraded closes a degradation episode opened by warnDegraded,
// logging the recovery once so the two log lines bracket the episode.
func (c *Dispatcher) clearDegraded(key string) {
	if !c.state.degradedWarned[key] {
		return
	}
	delete(c.state.degradedWarned, key)
	c.logger.Info("dispatcher: %s degradation recovered", key)
}

// runStatusFrom reads a run's persisted status from an already-open
// store. Best-effort — any read error returns the empty status, which
// the sweeps treat as "leave the card alone". A missing record stays
// Debug (a pruned run is normal); any other read error is a real
// degradation and warns once per run.
func (c *Dispatcher) runStatusFrom(s *store.FilesystemRunStore, runID string) store.RunStatus {
	r, err := c.loadRunForDecision(s, runID, "status check")
	if err != nil {
		return ""
	}
	return r.Status
}

// runStatusOnDisk reads a run's persisted status straight from the store.
// One-shot callers only; sweeps open the store once and use runStatusFrom.
// known=false means the record EXISTS-OR-MAY-EXIST but could not be read
// (store unreachable, truncated run.json) — the caller must fail CLOSED on
// a mint decision: "no information" is not "no run". A provably absent
// record (store.RunAbsent — a pruned run, or one deleted and tombstoned)
// reads as ("", true): the documented legitimate fresh-start case.
func (c *Dispatcher) runStatusOnDisk(runID string) (status store.RunStatus, known bool) {
	if runID == "" || c.storeDir == "" {
		return "", true
	}
	s, err := c.openRunStore()
	if err != nil {
		return "", false
	}
	r, err := c.loadRunForDecision(s, runID, "status check")
	switch {
	case err == nil:
		return r.Status, true
	case store.RunAbsent(err):
		return "", true
	default:
		return "", false
	}
}
