package runtime

import (
	"errors"
	"slices"

	"github.com/arketov/iterion/pkg/store"
)

// The carry of auto-answers (Checkpoint.AutoAnswers, and
// BranchCheckpoint.AutoAnswers inside a fan-out branch) is what makes an
// auto-answer survive a restart: it is saved before the answer's record and
// event, a question found in it is not put to the answerer again, and it
// lives until its node completes.

// carrySave makes next the carry of the running scope and writes it durably.
// On a failure the scope keeps the carry it had.
type carrySave func(next []store.AutoAnswer) error

// carriedAnswer is the carried answer of the question with key, nil when none.
func (rs *runState) carriedAnswer(key string) *store.AutoAnswer {
	for i := range rs.autoAnswers {
		if rs.autoAnswers[i].QuestionKey == key {
			found := rs.autoAnswers[i]
			return &found
		}
	}
	return nil
}

// withCarried is list with a, in place of the element of the same question.
// It never writes into list.
func withCarried(list []store.AutoAnswer, a store.AutoAnswer) []store.AutoAnswer {
	out := slices.DeleteFunc(slices.Clone(list), func(have store.AutoAnswer) bool {
		return have.QuestionKey == a.QuestionKey
	})
	return append(out, a)
}

// dropCarried removes the carried answers of nodeID, which has completed, and
// reports whether there were any.
func (rs *runState) dropCarried(nodeID string) bool {
	kept := slices.DeleteFunc(slices.Clone(rs.autoAnswers), func(a store.AutoAnswer) bool {
		return a.NodeID == nodeID
	})
	dropped := len(kept) != len(rs.autoAnswers)
	if len(kept) == 0 {
		kept = nil
	}
	rs.autoAnswers = kept
	return dropped
}

// carriesAnswersOf reports whether an answer to a question of nodeID is
// carried.
func (rs *runState) carriesAnswersOf(nodeID string) bool {
	return slices.ContainsFunc(rs.autoAnswers, func(a store.AutoAnswer) bool {
		return a.NodeID == nodeID
	})
}

// autoAnswerID is the deterministic identifier of an auto-answer's record.
func autoAnswerID(runID, nodeID, key string) string {
	return runID + "_" + nodeID + "_auto_" + key[:16]
}

// findAnswer looks a question up before the answerer is asked: the carry, then
// the record the key names. A record that cannot be read — for any reason but
// its absence — fails the node, and the answerer is not asked.
func (e *Engine) findAnswer(rs *runState, a *answerAttempt) error {
	a.carried = rs.carriedAnswer(a.key)
	rec, err := e.store.LoadInteraction(rs.ctx, rs.runID, autoAnswerID(rs.runID, a.nodeID, a.key))
	switch {
	case errors.Is(err, store.ErrInteractionNotFound):
		return nil
	case err != nil:
		return e.answerNotSaved(a.nodeID, err)
	}
	// A retired record, or another question's under the same prefix, counts
	// as none: it is replaced.
	a.recorded = rec.Kind == store.InteractionKindAutoAnswer && rec.RetiredAt == nil && rec.QuestionKey == a.key
	return nil
}

// answerEventExists reports whether the run already holds the auto-answer
// event of a's question, in its branch, since the last rewind.
func (e *Engine) answerEventExists(rs *runState, a *answerAttempt) (bool, error) {
	found := false
	err := e.store.ScanEvents(rs.ctx, rs.runID, func(ev *store.Event) bool {
		switch ev.Type {
		case store.EventRunRewound:
			found = false
		case store.EventInteractionAutoAnswered:
			if key, _ := ev.Data["question_key"].(string); key == a.key && ev.BranchID == a.branchID {
				found = true
			}
		}
		return true
	})
	return found, err
}

// saveAnswerCarry is the carry save of a trunk node: the checkpoint anchored on
// nodeID. A node being run again from its pause keeps the pause's checkpoint —
// it stays the one the node resumes from until its successor is durable — and
// only the carry and the run's totals are added to it.
func (e *Engine) saveAnswerCarry(rs *runState, nodeID string) carrySave {
	return func(next []store.AutoAnswer) error {
		previous := rs.autoAnswers
		rs.autoAnswers = next
		err := e.writeAnswerCarry(rs, nodeID)
		if err != nil {
			rs.autoAnswers = previous
		}
		return err
	}
}

func (e *Engine) writeAnswerCarry(rs *runState, nodeID string) error {
	cp := buildCheckpoint(rs, nodeID)
	if rs.resumedPauseNode == nodeID {
		_, run, err := store.LoadRunWithValueFormat(rs.ctx, e.store, rs.runID)
		if err != nil {
			return err
		}
		if run.Checkpoint != nil {
			pause := *run.Checkpoint
			pause.AutoAnswers = cp.AutoAnswers
			copyCorrectionAccountingFields(&pause, cp)
			pause.CostUSDTotal = cp.CostUSDTotal
			cp = &pause
		}
	}
	return e.saveOwnedCheckpoint(rs.ctx, rs.runID, cp)
}

// saveBranchAnswerCarry is the carry save of a node inside a fan-out branch:
// the branch's cursor at nodeID, written at once rather than at the saver's
// next window.
func (e *Engine) saveBranchAnswerCarry(parent, branchRS *runState, result *branchResult, nodeID string, parallel *parallelExecutionState) carrySave {
	return func(next []store.AutoAnswer) error {
		if parallel == nil {
			return errors.New("no parallel checkpoint holds the branch")
		}
		parallel.saveMu.Lock()
		defer parallel.saveMu.Unlock()
		previous := branchRS.autoAnswers
		branchRS.autoAnswers = next
		err := e.writeBranchAnswerCarry(parent, branchRS, result, nodeID, parallel)
		if err != nil {
			branchRS.autoAnswers = previous
			parallel.updateBranch(branchCheckpointFromState(branchRS, result, nodeID, false))
		}
		return err
	}
}

func (e *Engine) writeBranchAnswerCarry(parent, branchRS *runState, result *branchResult, nodeID string, parallel *parallelExecutionState) error {
	if !parallel.updateBranch(branchCheckpointFromState(branchRS, result, nodeID, false)) {
		return errors.New("the parallel invocation ended before the branch's answer was saved")
	}
	ps := parallel.snapshot()
	cp := buildCheckpointWithoutParallel(parent, ps.RouterNodeID)
	cp.Parallel = ps
	applyPendingPause(cp, ps)
	if err := e.saveParallelCheckpoint(parent.ctx, parallel, parent.runID, cp); err != nil {
		return err
	}
	result.spendUncheckpointed = false
	parallel.markWritten()
	return nil
}

// commitSuccessor makes the move from the completed node nodeID to next
// durable. A node that was auto-answered drops its carry here, and the
// checkpoint moves to next, so that a restart does not run it again without
// the answers it completed on. The write is best-effort like the node
// boundary's: should it fail, the checkpoint still carries the answers on
// nodeID.
func (e *Engine) commitSuccessor(rs *runState, nodeID, next string) error {
	if !rs.dropCarried(nodeID) || rs.modelEffectPending() {
		return e.commitModelSuccessor(rs, next)
	}
	if err := e.saveOwnedCheckpoint(rs.ctx, rs.runID, buildCheckpoint(rs, next)); err != nil {
		if errors.Is(err, errCorrectionOwnershipLost) {
			return err
		}
		if e.logger != nil {
			e.logger.Error("failed to save checkpoint after node %q: %v", nodeID, err)
		}
	}
	return nil
}
