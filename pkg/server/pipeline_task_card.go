package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"golang.org/x/sync/errgroup"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/runview"
	"github.com/arketov/iterion/pkg/store"
)

// GET /api/v1/pipeline-board/tasks/{id} answers the card of ONE task, for the
// /board task panel's run actions. The card is built by the board's own
// projection (pipelineProjectionBuilder); only the run set differs — the
// task's runs read by id and the two indexed questions (a task's runs, a run's
// children) instead of the whole run list, which takes longer than the panel's
// poll period. The route writes nothing.

// PipelineTaskCardResponse is the route's answer.
type PipelineTaskCardResponse struct {
	Card PipelineTaskCard `json:"card"`
	// CurrentRunID is the task's current run, "" when it has none. It stands
	// apart from Card.RunID: the card of a task moved back before launch after
	// a failed or cancelled run names no run.
	CurrentRunID string `json:"current_run_id"`
}

// PipelineTaskCard is the part of a PipelineBoardCard that the action rules
// and the action dialogs read. Names, types and meaning are the board card's.
type PipelineTaskCard struct {
	Kind                string                  `json:"kind"` // "run" | "task"
	ColumnID            string                  `json:"column_id"`
	IssueID             string                  `json:"issue_id"`
	IssueState          string                  `json:"issue_state,omitempty"`
	BotID               string                  `json:"bot_id,omitempty"`
	Ready               bool                    `json:"ready,omitempty"`
	RunID               string                  `json:"run_id,omitempty"`
	Status              store.RunStatus         `json:"status,omitempty"`
	Pausable            bool                    `json:"pausable,omitempty"`
	Failed              bool                    `json:"failed,omitempty"`
	PendingReviews      []PipelineTaskReviewRef `json:"pending_reviews,omitempty"`
	ReservesSlot        bool                    `json:"reserves_slot,omitempty"`
	OpenBlockerCount    int                     `json:"open_blocker_count,omitempty"`
	LaunchBlockedReason string                  `json:"launch_blocked_reason,omitempty"`
	Blocking            []native.BlockingInfo   `json:"blocking,omitempty"`
}

// PipelineTaskReviewRef names one unanswered question without its content: the
// question is answered on the run's record.
type PipelineTaskReviewRef struct {
	RunID         string `json:"run_id"`
	NodeID        string `json:"node_id"`
	InteractionID string `json:"interaction_id,omitempty"`
}

func pipelineTaskCardOf(card PipelineBoardCard) PipelineTaskCard {
	out := PipelineTaskCard{
		Kind:                card.Kind,
		ColumnID:            card.ColumnID,
		IssueID:             card.IssueID,
		IssueState:          card.IssueState,
		BotID:               card.BotID,
		Ready:               card.Ready,
		RunID:               card.RunID,
		Status:              card.Status,
		Pausable:            card.Pausable,
		Failed:              card.Failed,
		ReservesSlot:        card.ReservesSlot,
		OpenBlockerCount:    card.OpenBlockerCount,
		LaunchBlockedReason: card.LaunchBlockedReason,
		Blocking:            card.Blocking,
	}
	for _, review := range card.PendingReviews {
		out.PendingReviews = append(out.PendingReviews, PipelineTaskReviewRef{
			RunID:         review.RunID,
			NodeID:        review.NodeID,
			InteractionID: review.InteractionID,
		})
	}
	return out
}

func (s *Server) handlePipelineBoardTaskCard(w http.ResponseWriter, r *http.Request) {
	boardStore, err := s.resolvePipelineBoardStore(r)
	if err != nil {
		s.httpErrorFor(w, r, http.StatusInternalServerError, "pipeline board: resolve store: %v", err)
		return
	}
	if boardStore == nil {
		s.httpErrorFor(w, r, http.StatusNotFound, "pipeline board: native tracker is not available")
		return
	}
	var issue *native.Issue
	id, err := boardStore.Resolve(r.PathValue("id"))
	if err == nil {
		issue, err = boardStore.Get(id)
	}
	switch {
	case err == nil:
	case errors.Is(err, tracker.ErrNotFound):
		s.httpErrorFor(w, r, http.StatusNotFound, "issue not found")
		return
	case errors.Is(err, native.ErrAmbiguousPrefix):
		s.httpErrorFor(w, r, http.StatusBadRequest, "%v", err)
		return
	default:
		s.httpErrorFor(w, r, http.StatusInternalServerError, "pipeline board: read task: %v", err)
		return
	}
	s.stateMu.RLock()
	runs := s.runs
	s.stateMu.RUnlock()
	response, err := s.buildPipelineTaskCard(r.Context(), boardStore, runs, issue)
	if err != nil {
		s.httpErrorFor(w, r, http.StatusInternalServerError, "pipeline board: %v", err)
		return
	}
	s.writeJSONFor(w, r, response)
}

// buildPipelineTaskCard builds one task's card with the board's builder. A
// server with no run store answers the task's card, as the board does.
func (s *Server) buildPipelineTaskCard(ctx context.Context, boardStore native.BoardStore, runs *runview.Service, issue *native.Issue) (PipelineTaskCardResponse, error) {
	builder, err := s.newPipelineProjectionBuilder(ctx, boardStore, runs)
	if err != nil {
		return PipelineTaskCardResponse{}, err
	}
	builder.omitOutput = true
	builder.omitProgress = true
	var current *store.Run
	if builder.rs != nil {
		if current, err = s.loadPipelineTaskRuns(builder, issue); err != nil {
			return PipelineTaskCardResponse{}, err
		}
	}
	builder.addIssueCard(issue, current)
	// One task, a fresh builder and no ?since= cutoff: exactly one card.
	if len(builder.cards) != 1 {
		return PipelineTaskCardResponse{}, fmt.Errorf("task %s built %d cards", issue.ID, len(builder.cards))
	}
	response := PipelineTaskCardResponse{Card: pipelineTaskCardOf(builder.cards[0])}
	if current != nil {
		response.CurrentRunID = current.ID
	}
	return response, nil
}

// loadPipelineTaskRuns fills the builder's run set with the runs one task's
// card is built from and returns the task's current run: the run its pointer
// names (failing that, the newest history entry that exists), the runs sourced
// from the task, and the current run's descendants.
//
// With no pointer the history is not consulted: the pointer was dropped on
// purpose (a fresh reset), and a run it discarded is not the task's current
// one.
func (s *Server) loadPipelineTaskRuns(b *pipelineProjectionBuilder, issue *native.Issue) (*store.Run, error) {
	if issue.LastRunID != "" {
		pointed, err := s.loadPipelineRun(b, issue.LastRunID)
		if err != nil {
			return nil, err
		}
		for i := len(issue.Runs) - 1; pointed == nil && i >= 0; i-- {
			if issue.Runs[i].RunID == issue.LastRunID {
				continue // already read, and warned about, as the pointer
			}
			if pointed, err = s.loadPipelineRun(b, issue.Runs[i].RunID); err != nil {
				return nil, err
			}
		}
	}
	ids, err := b.rs.ListRunsBySourceIssue(b.ctx, issue.ID)
	if err != nil {
		return nil, fmt.Errorf("list the task's runs: %w", err)
	}
	for _, id := range ids {
		if _, err := s.loadPipelineRun(b, id); err != nil {
			return nil, err
		}
	}
	var current *store.Run
	if issue.LastRunID != "" {
		current = b.currentRunForIssue(issue)
	} else {
		current = b.unfinishedRunForIssue(issue)
	}
	if current == nil {
		return nil, nil
	}
	return current, s.loadPipelineRunTree(b, current)
}

// unfinishedRunForIssue is the current run of a task with no pointer: the
// newest run sourced from it that has not ended (at equal creation times, the
// greater id).
func (b *pipelineProjectionBuilder) unfinishedRunForIssue(issue *native.Issue) *store.Run {
	var current *store.Run
	for _, run := range b.runs {
		if run.Source == nil || run.Source.IssueID != issue.ID || run.Status.IsTerminal() || !pipelineCardEligible(run) {
			continue
		}
		if current == nil || run.CreatedAt.After(current.CreatedAt) ||
			(run.CreatedAt.Equal(current.CreatedAt) && run.ID > current.ID) {
			current = run
		}
	}
	return current
}

// loadPipelineRunTree loads root's descendants level by level, to the board's
// depth, and links each to the parent whose child list named it. A run is in
// the tree once.
func (s *Server) loadPipelineRunTree(b *pipelineProjectionBuilder, root *store.Run) error {
	seen := map[string]struct{}{root.ID: {}}
	level := []*store.Run{root}
	for depth := 1; depth <= pipelineTreeMaxDepth && len(level) > 0; depth++ {
		childIDs, err := pipelineChildRunIDs(b.ctx, b.rs, level)
		if err != nil {
			return err
		}
		var next []*store.Run
		for i, parent := range level {
			for _, id := range childIDs[i] {
				if _, ok := seen[id]; ok {
					continue
				}
				seen[id] = struct{}{}
				child, err := s.loadPipelineRun(b, id)
				if err != nil {
					return err
				}
				if child != nil {
					b.children[parent.ID] = append(b.children[parent.ID], child)
					next = append(next, child)
				}
			}
		}
		level = next
	}
	return nil
}

// pipelineChildLookups bounds the child lists asked for at once.
const pipelineChildLookups = 16

// pipelineChildRunIDs asks the store for the children of every run of one tree
// level, together: the filesystem store compares its run index with the disk
// once per question, and questions that wait at the same time share that pass.
func pipelineChildRunIDs(ctx context.Context, rs store.RunStore, parents []*store.Run) ([][]string, error) {
	ids := make([][]string, len(parents))
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(pipelineChildLookups)
	for i, parent := range parents {
		group.Go(func() error {
			children, err := rs.ListChildRuns(groupCtx, parent.ID)
			if err != nil {
				return fmt.Errorf("list the children of run %s: %w", parent.ID, err)
			}
			ids[i] = children
			return nil
		})
	}
	return ids, group.Wait()
}

// loadPipelineRun puts one run in the builder's run set, read as a listing
// reads it (store.ObserveListedRun), so the card judges a record as the board
// does. A nil run with a nil error is a run the card does without.
func (s *Server) loadPipelineRun(b *pipelineProjectionBuilder, id string) (*store.Run, error) {
	if run := b.runs[id]; run != nil || id == "" {
		return run, nil
	}
	listed, err := store.ObserveListedRun(b.ctx, b.rs, id, store.ListingProjection())
	if err == nil {
		b.runs[id] = listed.Run
		return listed.Run, nil
	}
	if ctxErr := b.ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if s.pipelineRunReadFails(err) {
		return nil, fmt.Errorf("read run %s: %w", id, err)
	}
	if !store.RunAbsent(err) && s.logger != nil {
		s.logger.Warn("pipeline board: task card leaves out run %s, its record cannot be read: %v", id, err)
	}
	return nil, nil
}

// pipelineRunReadFails reports whether a failed read of one run's record fails
// the card's request. On the filesystem store it never does: a record that is
// missing, deleted, unreadable or undecodable is a run the card does without.
// In cloud a read that reached no verdict on the record is a failed query, the
// run store's own refusal.
func (s *Server) pipelineRunReadFails(err error) bool {
	if !strings.EqualFold(s.cfg.Mode, "cloud") {
		return false
	}
	if store.RunAbsent(err) || store.IsValueFormatRefusal(err) {
		return false
	}
	for _, verdict := range []error{
		store.ErrRunMetadataUndecodable,
		store.ErrInvalidRunID,
		store.ErrInvalidRunDataIdentity,
		store.ErrRunDataIdentityChanged,
		store.ErrUnsupportedRunDataProtocol,
		store.ErrRunDataCapability,
	} {
		if errors.Is(err, verdict) {
			return false
		}
	}
	return true
}
