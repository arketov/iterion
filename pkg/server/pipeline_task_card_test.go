package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/identity"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/runview"
	"github.com/arketov/iterion/pkg/store"
)

func getTaskCard(t *testing.T, env *pipelineBoardTestEnv, id string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Get(env.http.URL + "/api/v1/pipeline-board/tasks/" + id)
	if err != nil {
		t.Fatalf("GET task card: %v", err)
	}
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode task card (status %d): %v", resp.StatusCode, err)
	}
	return resp.StatusCode, body
}

// mustTaskCard is getTaskCard for a card the route must answer.
func mustTaskCard(t *testing.T, env *pipelineBoardTestEnv, id string) PipelineTaskCardResponse {
	t.Helper()
	status, body := getTaskCard(t, env, id)
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %v", status, body)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var out PipelineTaskCardResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func cardTask(t *testing.T, env *pipelineBoardTestEnv, in native.Issue) *native.Issue {
	t.Helper()
	if in.Title == "" {
		in.Title = "task"
	}
	issue, err := env.board.Create(in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return issue
}

func cardRun(t *testing.T, env *pipelineBoardTestEnv, id, issueID string, status store.RunStatus, mutate func(*store.Run)) *store.Run {
	t.Helper()
	return env.seedRun(t, id, "review", status, func(r *store.Run) {
		if issueID != "" {
			r.Source = &store.RunSource{IssueID: issueID}
		}
		if mutate != nil {
			mutate(r)
		}
	})
}

func pointAt(t *testing.T, env *pipelineBoardTestEnv, issueID string, runIDs ...string) {
	t.Helper()
	for _, runID := range runIDs {
		if err := env.board.SetLastRun(issueID, runID, ""); err != nil {
			t.Fatalf("SetLastRun(%q): %v", runID, err)
		}
	}
}

func asQuestion(parent, node string) func(*store.Run) {
	return func(r *store.Run) {
		r.ParentRunID = parent
		r.Checkpoint = &store.Checkpoint{NodeID: node, InteractionID: "int-" + node}
	}
}

func reviewRunIDs(card PipelineTaskCard) []string {
	var ids []string
	for _, review := range card.PendingReviews {
		ids = append(ids, review.RunID)
	}
	return ids
}

func TestPipelineTaskCardMissingAndDeletedTaskIs404(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	deleted := cardTask(t, env, native.Issue{})
	if err := env.board.Delete(deleted.ID); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{
		"missing": "native:00000000-0000-4000-8000-0000000000ff",
		"deleted": deleted.ID,
	} {
		status, body := getTaskCard(t, env, id)
		if status != http.StatusNotFound || body["error"] != "issue not found" {
			t.Errorf("%s task: %d %v, want 404 issue not found", name, status, body)
		}
	}
}

// The id is the full id, the bare uuid or an unambiguous prefix; parameters,
// the board's ?since= among them, are ignored.
func TestPipelineTaskCardResolvesTheIDLikeTheIssueRoutes(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	first := cardTask(t, env, native.Issue{ID: "native:11111111-0000-4000-8000-000000000001", State: native.StateDone})
	cardTask(t, env, native.Issue{ID: "native:11111111-0000-4000-8000-000000000002", Title: "other"})

	for _, id := range []string{first.ID, strings.TrimPrefix(first.ID, "native:"), "11111111-0000-4000-8000-000000000001?since=notaduration"} {
		if got := mustTaskCard(t, env, id).Card.IssueID; got != first.ID {
			t.Errorf("%s answered %s, want %s", id, got, first.ID)
		}
	}
	status, body := getTaskCard(t, env, "11111111")
	if status != http.StatusBadRequest || body["error"] == nil {
		t.Errorf("ambiguous prefix: %d %v, want 400 with an error", status, body)
	}
}

func TestPipelineTaskCardWithoutABoardStoreIs404(t *testing.T) {
	// newTestServer wires no board store; dev mode lets the anonymous
	// request past the session gate to the handler.
	srv, hs := newTestServer(t)
	srv.cfg.DisableAuth = true
	resp, err := http.Get(hs.URL + "/api/v1/pipeline-board/tasks/native:00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(raw), "pipeline board: native tracker is not available") {
		t.Fatalf("%d %s, want 404 native tracker is not available", resp.StatusCode, raw)
	}
}

type unlistableBoard struct{ *native.Store }

func (unlistableBoard) List(native.ListFilter) ([]*native.Issue, error) {
	return nil, errors.New("board read failed")
}

// A failed read of the task store is an error of the build, which the route
// answers as a 5xx.
func TestPipelineTaskCardUnreadableTaskStoreFails(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	issue := cardTask(t, env, native.Issue{})
	got, err := env.server.buildPipelineTaskCard(t.Context(), unlistableBoard{env.board}, env.server.runs, issue)
	if err == nil || !strings.Contains(err.Error(), "list native tasks") {
		t.Fatalf("answer = %+v, err = %v; want the listing's failure", got, err)
	}
}

// The fields a card takes from the dependency graph are the board's: what the
// task blocks (the Close dialog names it) and its open blockers.
func TestPipelineTaskCardDependencyFieldsAreTheBoards(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	blocker := cardTask(t, env, native.Issue{Title: "Design the release", Bot: "task-bot"})
	issue := cardTask(t, env, native.Issue{Title: "Build the release", Bot: "task-bot", State: native.StateInProgress, Blockers: []string{blocker.ID}})
	dependent := cardTask(t, env, native.Issue{Title: "Ship the release", Bot: "task-bot", Blockers: []string{issue.ID}})
	cardRun(t, env, "run-a", issue.ID, store.RunStatusFailed, nil)
	pointAt(t, env, issue.ID, "run-a")

	got := mustTaskCard(t, env, issue.ID).Card
	if want := []native.BlockingInfo{{ID: dependent.ID, Title: "Ship the release"}}; !reflect.DeepEqual(got.Blocking, want) {
		t.Errorf("blocking = %+v, want %+v", got.Blocking, want)
	}
	if got.OpenBlockerCount != 1 || got.LaunchBlockedReason != "open_blockers" || !got.ReservesSlot {
		t.Errorf("card = %+v, want one open blocker, open_blockers and a held slot", got)
	}
	board := findPipelineCard(t, env.projection(t).Cards, "run:run-a")
	if want := pipelineTaskCardOf(board); !reflect.DeepEqual(got, want) {
		t.Errorf("card = %+v, the board's = %+v", got, want)
	}
}

// The board leaves out a task with no bot; the route answers its card.
func TestPipelineTaskCardAnswersATaskTheBoardDoesNotShow(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	issue := cardTask(t, env, native.Issue{State: native.StateInProgress})
	cardRun(t, env, "run-a", issue.ID, store.RunStatusRunning, func(r *store.Run) { r.BotID = "run-bot" })
	pointAt(t, env, issue.ID, "run-a")

	for _, card := range env.projection(t).Cards {
		if card.IssueID == issue.ID {
			t.Fatalf("the board shows a task with no bot: %+v", card)
		}
	}
	got := mustTaskCard(t, env, issue.ID)
	if got.Card.Kind != "run" || got.Card.RunID != "run-a" || got.Card.BotID != "run-bot" || got.CurrentRunID != "run-a" {
		t.Fatalf("answer = %+v, want the run's card with the run's bot", got)
	}
}

// With no pointer the history is not read: only an unfinished run of the task
// itself is current, the newest one, the greater id at equal times.
func TestPipelineTaskCardWithoutAPointerTakesOnlyAnUnfinishedRun(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	issue := cardTask(t, env, native.Issue{State: native.StateInProgress, Bot: "task-bot"})
	for i, status := range []store.RunStatus{store.RunStatusFinished, store.RunStatusFailed, store.RunStatusFailedResumable, store.RunStatusCancelled} {
		cardRun(t, env, fmt.Sprintf("ended-%d", i), issue.ID, status, nil)
		pointAt(t, env, issue.ID, fmt.Sprintf("ended-%d", i))
	}
	pointAt(t, env, issue.ID, "")
	// A child of one of the task's runs is not a run of the task.
	cardRun(t, env, "shard", issue.ID, store.RunStatusRunning, func(r *store.Run) { r.ParentRunID = "ended-0" })
	if got := mustTaskCard(t, env, issue.ID); got.CurrentRunID != "" || got.Card.RunID != "" || got.Card.Kind != "task" {
		t.Fatalf("only ended runs: %+v, want no current run", got)
	}

	at := time.Now().UTC().Add(time.Minute)
	created := func(at time.Time) func(*store.Run) {
		return func(r *store.Run) { r.CreatedAt = at }
	}
	cardRun(t, env, "live-old", issue.ID, store.RunStatusPausedOperator, created(at.Add(-time.Second)))
	cardRun(t, env, "live-a", issue.ID, store.RunStatusRunning, created(at))
	cardRun(t, env, "live-b", issue.ID, store.RunStatusQueued, created(at))
	if got := mustTaskCard(t, env, issue.ID); got.CurrentRunID != "live-b" || got.Card.RunID != "live-b" {
		t.Fatalf("unfinished runs: %+v, want live-b", got)
	}

	// A fork replaces its parent, so it stays a run of the task.
	cardRun(t, env, "fork", issue.ID, store.RunStatusRunning, func(r *store.Run) {
		r.ParentRunID, r.ForkedFrom, r.CreatedAt = "ended-1", "ended-1", at.Add(time.Second)
	})
	if got := mustTaskCard(t, env, issue.ID).CurrentRunID; got != "fork" {
		t.Fatalf("current_run_id = %q, want the unfinished fork", got)
	}
}

func TestPipelineTaskCardWithAPointerThatNamesNoRun(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	issue := cardTask(t, env, native.Issue{State: native.StateInProgress, Bot: "task-bot"})
	cardRun(t, env, "older", "", store.RunStatusFinished, nil)
	cardRun(t, env, "newer", "", store.RunStatusFailed, nil)
	pointAt(t, env, issue.ID, "older", "newer", "gone")
	if got := mustTaskCard(t, env, issue.ID).CurrentRunID; got != "newer" {
		t.Fatalf("current_run_id = %q, want the newest history entry that exists", got)
	}

	// Neither the pointer nor the history: the task's last created run in any
	// status, but a fork that never ran.
	other := cardTask(t, env, native.Issue{Title: "other", State: native.StateInProgress, Bot: "task-bot"})
	pointAt(t, env, other.ID, "gone")
	cardRun(t, env, "own", other.ID, store.RunStatusCancelled, nil)
	cardRun(t, env, "shell", other.ID, store.RunStatusCancelled, func(r *store.Run) {
		r.ParentRunID, r.ForkedFrom, r.CreatedAt = "own", "own", time.Now().UTC().Add(time.Minute)
	})
	if got := mustTaskCard(t, env, other.ID).CurrentRunID; got != "own" {
		t.Fatalf("current_run_id = %q, want own", got)
	}
}

func TestPipelineTaskCardFollowsAForkThatRanAndEnded(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	issue := cardTask(t, env, native.Issue{State: native.StateInProgress, Bot: "task-bot"})
	cardRun(t, env, "run-a", issue.ID, store.RunStatusFailed, nil)
	pointAt(t, env, issue.ID, "run-a")
	cardRun(t, env, "fork", issue.ID, store.RunStatusFinished, func(r *store.Run) {
		now := time.Now().UTC().Add(time.Minute)
		r.ParentRunID, r.ForkedFrom, r.CreatedAt, r.FinishedAt = "run-a", "run-a", now, &now
	})
	got := mustTaskCard(t, env, issue.ID)
	if got.CurrentRunID != "fork" || got.Card.ColumnID != pipelineColumnClosed {
		t.Fatalf("answer = %+v, want the finished fork, closed", got)
	}
}

// Every run of a wide level is read, with its own question.
func TestPipelineTaskCardCollectsTheReviewsOfAWideTree(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	issue := cardTask(t, env, native.Issue{State: native.StateInProgress, Bot: "task-bot"})
	cardRun(t, env, "root", issue.ID, store.RunStatusRunning, nil)
	pointAt(t, env, issue.ID, "root")
	var want []string
	for i := range pipelineChildLookups + 4 {
		branch, leaf := fmt.Sprintf("branch-%02d", i), fmt.Sprintf("leaf-%02d", i)
		cardRun(t, env, branch, "", store.RunStatusRunning, func(r *store.Run) { r.ParentRunID = "root" })
		cardRun(t, env, leaf, "", store.RunStatusPausedWaitingHuman, asQuestion(branch, "gate"))
		want = append(want, leaf)
	}
	got := reviewRunIDs(mustTaskCard(t, env, issue.ID).Card)
	slices.Sort(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reviews = %v, want %v", got, want)
	}
}

// The tree of the current run goes as deep as the board's.
func TestPipelineTaskCardReviewsStopAtTheBoardsTreeDepth(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	issue := cardTask(t, env, native.Issue{State: native.StateInProgress, Bot: "task-bot"})
	cardRun(t, env, "d0", issue.ID, store.RunStatusRunning, nil)
	pointAt(t, env, issue.ID, "d0")
	for depth := 1; depth <= pipelineTreeMaxDepth+1; depth++ {
		status, mutate := store.RunStatusRunning, func(r *store.Run) { r.ParentRunID = fmt.Sprintf("d%d", depth-1) }
		if depth >= pipelineTreeMaxDepth {
			status, mutate = store.RunStatusPausedWaitingHuman, asQuestion(fmt.Sprintf("d%d", depth-1), "gate")
		}
		cardRun(t, env, fmt.Sprintf("d%d", depth), "", status, mutate)
	}
	got := reviewRunIDs(mustTaskCard(t, env, issue.ID).Card)
	if want := []string{fmt.Sprintf("d%d", pipelineTreeMaxDepth)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("reviews = %v, want %v", got, want)
	}
}

func TestPipelineTaskCardSeesTheRunsOfAnotherProcess(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	issue := cardTask(t, env, native.Issue{State: native.StateInProgress, Bot: "task-bot"})
	if got := mustTaskCard(t, env, issue.ID).CurrentRunID; got != "" {
		t.Fatalf("current_run_id = %q before any run", got)
	}

	// env.seedRun writes through a store of its own, as another process does.
	cardRun(t, env, "elsewhere", issue.ID, store.RunStatusRunning, nil)
	if got := mustTaskCard(t, env, issue.ID).CurrentRunID; got != "elsewhere" {
		t.Fatalf("current_run_id = %q, want the run created after the first request", got)
	}

	cardRun(t, env, "done", "", store.RunStatusFinished, nil)
	pointAt(t, env, issue.ID, "done")
	cardRunDelete(t, env, "elsewhere")
	if got := mustTaskCard(t, env, issue.ID).CurrentRunID; got != "done" {
		t.Fatalf("current_run_id = %q, want done", got)
	}
	cardRunDelete(t, env, "done")
	got := mustTaskCard(t, env, issue.ID)
	if got.CurrentRunID != "" || got.Card.Kind != "task" {
		t.Fatalf("answer = %+v, want the deleted runs gone", got)
	}
}

// cardRunDelete ends a run and deletes it through another opened store.
func cardRunDelete(t *testing.T, env *pipelineBoardTestEnv, id string) {
	t.Helper()
	rs := env.runStore(t)
	run, err := rs.LoadRun(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	run.Status = store.RunStatusFinished
	if err := rs.SaveRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	if err := rs.DeleteRun(context.Background(), id); err != nil {
		t.Fatalf("DeleteRun(%s): %v", id, err)
	}
}

// One record that cannot be read is a run the card does without, with a
// warning; a runs directory that cannot be listed fails the request.
func TestPipelineTaskCardUnreadableRecords(t *testing.T) {
	spoil := map[string]func(t *testing.T, path string){
		"does not parse": func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"cannot be read": func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, spoilRecord := range spoil {
		t.Run(name, func(t *testing.T) {
			env := newPipelineBoardTestEnv(t)
			issue := cardTask(t, env, native.Issue{State: native.StateInProgress, Bot: "task-bot"})
			cardRun(t, env, "history", issue.ID, store.RunStatusFailed, nil)
			cardRun(t, env, "pointed", issue.ID, store.RunStatusRunning, nil)
			cardRun(t, env, "child", "", store.RunStatusPausedWaitingHuman, asQuestion("history", "gate"))
			pointAt(t, env, issue.ID, "history", "pointed")
			if got := mustTaskCard(t, env, issue.ID).CurrentRunID; got != "pointed" {
				t.Fatalf("current_run_id = %q, want pointed", got)
			}

			spoilRecord(t, filepath.Join(env.storeDir, "runs", "pointed", "run.json"))
			got := mustTaskCard(t, env, issue.ID)
			if got.CurrentRunID != "history" || !reflect.DeepEqual(reviewRunIDs(got.Card), []string{"child"}) {
				t.Fatalf("pointed run spoiled: %+v, want history with its child's question", got)
			}
			warnings := &syncBuffer{}
			logged := &Server{logger: iterlog.New(iterlog.LevelWarn, warnings)}
			fresh, err := env.board.Get(issue.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := logged.buildPipelineTaskCard(t.Context(), env.board, env.server.runs, fresh); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(warnings.String(), "leaves out run pointed") {
				t.Errorf("warnings = %q, want one naming the run", warnings)
			}

			spoilRecord(t, filepath.Join(env.storeDir, "runs", "child", "run.json"))
			if got := mustTaskCard(t, env, issue.ID); len(got.Card.PendingReviews) != 0 || got.CurrentRunID != "history" {
				t.Fatalf("child spoiled: %+v, want no question", got)
			}

			runs := filepath.Join(env.storeDir, "runs")
			moved := filepath.Join(env.storeDir, "runs-moved")
			if err := os.Rename(runs, moved); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.Rename(moved, runs); err != nil {
					t.Error(err)
				}
			}()
			if status, body := getTaskCard(t, env, issue.ID); status != http.StatusInternalServerError {
				t.Fatalf("unlistable runs directory: %d %v, want 500", status, body)
			}
		})
	}
}

// cardStore is a filesystem run store that watches what the task card asks of
// it: the full run list, the team its questions are asked under, and the event
// logs it reads.
type cardStore struct {
	*store.FilesystemRunStore
	mu          sync.Mutex
	fullListing int
	tenants     []string
	// scanned is the runs whose event log was read under a cardRequest context.
	scanned []string
	// failLoad, when set, answers the read of one run's record.
	failLoad func(id string) error
}

func (s *cardStore) ListRuns(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	s.fullListing++
	s.mu.Unlock()
	return s.FilesystemRunStore.ListRuns(ctx)
}

func (s *cardStore) asked(ctx context.Context) {
	tenant, _ := store.TenantFromContext(ctx)
	s.mu.Lock()
	s.tenants = append(s.tenants, tenant)
	s.mu.Unlock()
}

func (s *cardStore) ListRunsBySourceIssue(ctx context.Context, issueID string) ([]string, error) {
	s.asked(ctx)
	return s.FilesystemRunStore.ListRunsBySourceIssue(ctx, issueID)
}

func (s *cardStore) ListChildRuns(ctx context.Context, parentRunID string) ([]string, error) {
	s.asked(ctx)
	return s.FilesystemRunStore.ListChildRuns(ctx, parentRunID)
}

// cardRequest marks the context of the card build under test, so the run
// service's own background reads are not counted.
type cardRequest struct{}

func (s *cardStore) ScanEvents(ctx context.Context, runID string, visit func(*store.Event) bool) error {
	if ctx.Value(cardRequest{}) != nil {
		s.mu.Lock()
		s.scanned = append(s.scanned, runID)
		s.mu.Unlock()
	}
	return s.FilesystemRunStore.ScanEvents(ctx, runID, visit)
}

func (s *cardStore) LoadRunForListing(ctx context.Context, id string) (*store.Run, error) {
	if s.failLoad != nil {
		if err := s.failLoad(id); err != nil {
			return nil, err
		}
	}
	return s.FilesystemRunStore.LoadRunForListing(ctx, id)
}

func (s *cardStore) CheckBoundObservationStore(actual store.RunStore) error {
	return endorseForwardingStore(s, actual, s.FilesystemRunStore)
}

// storeFiles is every file under root with what a write would change.
func storeFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files[path] = fmt.Sprintf("%d %d", info.Size(), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return files
}

func TestPipelineTaskCardNeverListsAllRunsAndWritesNothing(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	issue := cardTask(t, env, native.Issue{State: native.StateInProgress, Bot: "task-bot"})
	cardRun(t, env, "run-a", issue.ID, store.RunStatusFinished, func(r *store.Run) {
		r.ArtifactIndex = map[string]int{"summary": 1}
	})
	env.seedArtifact(t, "run-a", "summary", map[string]any{"final_answer": "done"})
	cardRun(t, env, "child", "", store.RunStatusPausedWaitingHuman, asQuestion("run-a", "gate"))
	env.seedNodeStarted(t, "child", "gate")
	pointAt(t, env, issue.ID, "run-a")

	watched := &cardStore{FilesystemRunStore: env.runStore(t)}
	runs := newTestRunviewService(t, "", runview.WithStore(watched))
	issue, err := env.board.Get(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The service's own start may list every run; only the request counts.
	watched.mu.Lock()
	watched.fullListing = 0
	watched.mu.Unlock()
	before := storeFiles(t, env.storeDir)

	got, err := env.server.buildPipelineTaskCard(t.Context(), env.board, runs, issue)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reviewRunIDs(got.Card), []string{"child"}) {
		t.Fatalf("card = %+v, want the child's question", got.Card)
	}
	watched.mu.Lock()
	defer watched.mu.Unlock()
	if watched.fullListing != 0 {
		t.Errorf("the card asked for the full run list %d time(s)", watched.fullListing)
	}
	if after := storeFiles(t, env.storeDir); !reflect.DeepEqual(before, after) {
		t.Errorf("the request changed the store:\nbefore %v\nafter  %v", before, after)
	}
}

// The card carries no node counts, so building it reads no event log for them.
// The log that says a rewind released a child is still read.
func TestPipelineTaskCardCountsNoNodeProgress(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	issue := cardTask(t, env, native.Issue{State: native.StateInProgress, Bot: "task-bot"})
	cardRun(t, env, "run-a", issue.ID, store.RunStatusRunning, nil)
	cardRun(t, env, "worker", "", store.RunStatusRunning, func(r *store.Run) { r.ParentRunID = "run-a" })
	env.seedNodeStarted(t, "run-a", "plan")
	env.seedNodeStarted(t, "worker", "work")
	pointAt(t, env, issue.ID, "run-a")
	issue, err := env.board.Get(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	watched := &cardStore{FilesystemRunStore: env.runStore(t)}
	runs := newTestRunviewService(t, "", runview.WithStore(watched))
	build := func() (PipelineTaskCardResponse, []string) {
		t.Helper()
		watched.mu.Lock()
		watched.scanned = nil
		watched.mu.Unlock()
		ctx := context.WithValue(t.Context(), cardRequest{}, true)
		got, err := env.server.buildPipelineTaskCard(ctx, env.board, runs, issue)
		if err != nil {
			t.Fatal(err)
		}
		watched.mu.Lock()
		defer watched.mu.Unlock()
		return got, slices.Clone(watched.scanned)
	}

	if got, scanned := build(); got.CurrentRunID != "run-a" || len(scanned) != 0 {
		t.Fatalf("current run %q, logs read %v; want run-a and no log read", got.CurrentRunID, scanned)
	}

	for _, id := range []string{"kept", "released"} {
		cardRun(t, env, id, "", store.RunStatusPausedWaitingHuman, asQuestion("run-a", "gate"))
	}
	if _, err := env.runStore(t).AppendEvent(t.Context(), "run-a", store.Event{
		Type: store.EventRunRewound,
		Data: map[string]any{"orphaned_child_runs": []string{"released"}},
	}); err != nil {
		t.Fatal(err)
	}
	got, scanned := build()
	if !reflect.DeepEqual(reviewRunIDs(got.Card), []string{"kept"}) {
		t.Fatalf("card = %+v, want only the question the rewind did not release", got.Card)
	}
	if slices.Contains(scanned, "worker") {
		t.Errorf("logs read %v, want none of the running descendant's", scanned)
	}
}

// In cloud a query that did not complete is the run store's refusal (500);
// a verdict on one record leaves that run out. On the filesystem store both
// are one record's failure.
func TestPipelineTaskCardFailedRecordReadByMode(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	issue := cardTask(t, env, native.Issue{State: native.StateInProgress, Bot: "task-bot"})
	cardRun(t, env, "run-a", issue.ID, store.RunStatusRunning, nil)
	pointAt(t, env, issue.ID, "run-a")
	issue, err := env.board.Get(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	queryFailed := errors.New("server selection timeout")
	for _, tc := range []struct {
		name, mode string
		err        error
		wantErr    bool
	}{
		{"cloud query failure", "cloud", queryFailed, true},
		{"cloud undecodable record", "cloud", fmt.Errorf("run run-a: %w", store.ErrRunMetadataUndecodable), false},
		{"cloud deleted record", "cloud", fmt.Errorf("run run-a: %w", store.ErrRunDeleted), false},
		{"local read failure", "", queryFailed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			watched := &cardStore{FilesystemRunStore: env.runStore(t)}
			runs := newTestRunviewService(t, "", runview.WithStore(watched))
			watched.failLoad = func(string) error { return tc.err }
			srv := &Server{cfg: Config{Mode: tc.mode}}
			got, err := srv.buildPipelineTaskCard(t.Context(), env.board, runs, issue)
			if tc.wantErr {
				if !errors.Is(err, tc.err) {
					t.Fatalf("err = %v, want the query's failure", err)
				}
				return
			}
			if err != nil || got.CurrentRunID != "" || got.Card.Kind != "task" {
				t.Fatalf("answer = %+v, %v; want the task's card without the run", got, err)
			}
		})
	}
}

func TestPipelineTaskCardWithoutARunStoreIsTheTasks(t *testing.T) {
	env := newPipelineBoardTestEnv(t)
	issue := cardTask(t, env, native.Issue{State: native.StateReady, Bot: "task-bot"})
	got, err := env.server.buildPipelineTaskCard(t.Context(), env.board, nil, issue)
	if err != nil {
		t.Fatal(err)
	}
	if got.CurrentRunID != "" || got.Card.Kind != "task" || !got.Card.Ready {
		t.Fatalf("answer = %+v, want the ready task's card with no run", got)
	}
}

// In cloud the card is served from the task's team, to a viewer of it whatever
// team they act in; runs are asked under that team. Without a role there the
// task is as absent.
func TestPipelineTaskCardIsServedFromTheTasksTeam(t *testing.T) {
	srv, storeA, _ := newIssueScopeServer(t)
	rs, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	watched := &cardStore{FilesystemRunStore: rs}
	srv.runs.Stop(t.Context())
	srv.runs = newTestRunviewService(t, "", runview.WithStore(watched))

	issue, err := storeA.Create(native.Issue{Title: "team A's card", State: native.StateInProgress, Bot: "task-bot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.CreateRun(context.Background(), "run-a", "review", nil); err != nil {
		t.Fatal(err)
	}
	run, err := rs.LoadRun(context.Background(), "run-a")
	if err != nil {
		t.Fatal(err)
	}
	run.TenantID, run.Source = "tenant-A", &store.RunSource{IssueID: issue.ID}
	if err := rs.SaveRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	if err := storeA.SetLastRun(issue.ID, "run-a", ""); err != nil {
		t.Fatal(err)
	}
	if err := srv.authStore().UpsertMembership(context.Background(), identity.Membership{UserID: "u-viewer-a", TeamID: "tenant-B", Role: identity.RoleMember}); err != nil {
		t.Fatal(err)
	}
	ts := fullStack(t, srv)
	path := "/api/v1/pipeline-board/tasks/" + issue.ID

	get := func(userID string) (int, string) {
		token, _, err := issueLive(t, srv, caller(userID, "tenant-B"))
		if err != nil {
			t.Fatalf("mint bearer: %v", err)
		}
		req, err := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}

	status, raw := get("u-viewer-a")
	var got PipelineTaskCardResponse
	if status != http.StatusOK || json.Unmarshal([]byte(raw), &got) != nil || got.CurrentRunID != "run-a" || got.Card.Pausable {
		t.Fatalf("viewer of the task's team acting elsewhere: %d %s", status, raw)
	}
	watched.mu.Lock()
	tenants := append([]string(nil), watched.tenants...)
	watched.mu.Unlock()
	if len(tenants) == 0 {
		t.Fatal("the card asked the run store nothing")
	}
	for _, tenant := range tenants {
		if tenant != "tenant-A" {
			t.Fatalf("runs asked under %v, want tenant-A only", tenants)
		}
	}

	if status, raw := get("u-member-b"); status != http.StatusNotFound || !strings.Contains(raw, "issue not found") {
		t.Fatalf("no role in the task's team: %d %s, want 404 issue not found", status, raw)
	}
}
