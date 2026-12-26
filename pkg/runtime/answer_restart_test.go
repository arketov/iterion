package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/permission"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/runview"
	"github.com/arketov/iterion/pkg/store"
)

// hookStore is the filesystem store with a hook around each access of the
// answer path. It embeds the concrete store, so the engine sees the same
// optional capabilities as without it.
type hookStore struct {
	*store.FilesystemRunStore

	// mu orders the writes, so that a copy of the store is taken between two.
	mu           sync.Mutex
	beforeSave   func(*store.Checkpoint) error
	afterSave    func(*store.Checkpoint)
	beforeRecord func(*store.Interaction) error
	beforeEvent  func(store.Event) error
	afterEvent   func(store.Event)
	beforeLoad   func(interactionID string) error
	beforeScan   func() error
	// last is the latest checkpoint written.
	last *store.Checkpoint
}

func hooked(r *answerRig) *hookStore {
	r.t.Helper()
	fsStore, ok := r.Store.(*store.FilesystemRunStore)
	if !ok {
		r.t.Fatalf("the rig's store is %T", r.Store)
	}
	s := &hookStore{FilesystemRunStore: fsStore}
	r.Store = s
	return s
}

func (s *hookStore) SaveCheckpoint(ctx context.Context, runID string, cp *store.Checkpoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.beforeSave != nil {
		if err := s.beforeSave(cp); err != nil {
			return err
		}
	}
	if err := s.FilesystemRunStore.SaveCheckpoint(ctx, runID, cp); err != nil {
		return err
	}
	written := *cp
	s.last = &written
	if s.afterSave != nil {
		s.afterSave(cp)
	}
	return nil
}

func (s *hookStore) WriteInteraction(ctx context.Context, i *store.Interaction) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.beforeRecord != nil {
		if err := s.beforeRecord(i); err != nil {
			return err
		}
	}
	return s.FilesystemRunStore.WriteInteraction(ctx, i)
}

func (s *hookStore) AppendEvent(ctx context.Context, runID string, evt store.Event) (*store.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.beforeEvent != nil {
		if err := s.beforeEvent(evt); err != nil {
			return nil, err
		}
	}
	out, err := s.FilesystemRunStore.AppendEvent(ctx, runID, evt)
	if err == nil && s.afterEvent != nil {
		s.afterEvent(evt)
	}
	return out, err
}

func (s *hookStore) LoadInteraction(ctx context.Context, runID, id string) (*store.Interaction, error) {
	if s.beforeLoad != nil {
		if err := s.beforeLoad(id); err != nil {
			return nil, err
		}
	}
	return s.FilesystemRunStore.LoadInteraction(ctx, runID, id)
}

func (s *hookStore) ScanEvents(ctx context.Context, runID string, visit func(*store.Event) bool) error {
	if s.beforeScan != nil {
		if err := s.beforeScan(); err != nil {
			return err
		}
	}
	return s.FilesystemRunStore.ScanEvents(ctx, runID, visit)
}

// copyStore copies the files a stopped process leaves behind, without the
// locks it held.
func copyStore(t *testing.T, from, to string) {
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(d.Name(), ".lock") || strings.HasSuffix(d.Name(), "-locks") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Errorf("copy the store: %v", err)
	}
}

// restartOver is another replica: a new process over dir, resuming the run its
// predecessor left there.
func restartOver(t *testing.T, bot, dir string) *answerRig {
	t.Helper()
	provider := &answererstand.Provider{}
	rig, err := answererstand.NewRig(bot, dir, provider)
	if err != nil {
		t.Fatal(err)
	}
	r := &answerRig{Rig: rig, t: t, provider: provider}
	logger := iterlog.NewWithFormat(iterlog.LevelInfo, &r.console, iterlog.FormatJSON)
	r.EngineOptions = []runtime.EngineOption{runtime.WithLogger(logger)}
	if err := r.Store.UpdateRunStatus(context.Background(), "run", store.RunStatusFailedResumable, "the process was stopped"); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *answerRig) resume(answers map[string]any) error {
	r.t.Helper()
	return r.Engine().Resume(context.Background(), "run", answers)
}

func (r *answerRig) autoRecords() []*store.Interaction {
	r.t.Helper()
	return slices.DeleteFunc(r.interactions(), func(i *store.Interaction) bool {
		return i.Kind != store.InteractionKindAutoAnswer
	})
}

// requestsWith counts the answerer requests that carry text.
func (r *answerRig) requestsWith(text string) int {
	r.t.Helper()
	n := 0
	for _, req := range r.provider.Requests() {
		raw, err := json.Marshal(req)
		if err != nil {
			r.t.Fatal(err)
		}
		if strings.Contains(string(raw), text) {
			n++
		}
	}
	return n
}

func (r *answerRig) nodeStarts(nodeID, branchID string) int {
	r.t.Helper()
	n := 0
	for _, ev := range r.events(store.EventNodeStarted) {
		if ev.NodeID == nodeID && ev.BranchID == branchID {
			n++
		}
	}
	return n
}

// carriedOf are the carried answers of nodeID, in the trunk and in any branch.
func carriedOf(cp *store.Checkpoint, nodeID string) []store.AutoAnswer {
	all := slices.Clone(cp.AutoAnswers)
	if cp.Parallel != nil {
		for _, b := range cp.Parallel.Branches {
			all = append(all, b.AutoAnswers...)
		}
	}
	return slices.DeleteFunc(all, func(a store.AutoAnswer) bool { return a.NodeID != nodeID })
}

// taggedReply answers as the stand does by default, every string marked with
// the process that paid for it.
func taggedReply(tag string, fields map[string]string) map[string]any {
	out := answererstand.DefaultReply(fields)
	for name, v := range out {
		if s, ok := v.(string); ok {
			out[name] = tag + " " + s
		}
	}
	return out
}

func tagged(tag string) func(int, map[string]string) (map[string]any, error) {
	return func(_ int, fields map[string]string) (map[string]any, error) {
		return taggedReply(tag, fields), nil
	}
}

// assertOneTracePerQuestion checks that each question of the run has one record
// and one event, and that the two give the same answer.
func assertOneTracePerQuestion(t *testing.T, r *answerRig, questions int) {
	t.Helper()
	records := r.autoRecords()
	events := r.events(store.EventInteractionAutoAnswered)
	if len(records) != questions || len(events) != questions {
		t.Fatalf("records = %d, events = %d, want %d of each", len(records), len(events), questions)
	}
	byID := map[string]*store.Interaction{}
	for _, rec := range records {
		byID[rec.ID] = rec
	}
	seen := map[string]bool{}
	for _, ev := range events {
		key := fmt.Sprint(ev.Data["question_key"], "|", ev.BranchID)
		if seen[key] {
			t.Errorf("two events of one question: %s", key)
		}
		seen[key] = true
		id, _ := ev.Data["interaction_id"].(string)
		rec := byID[id]
		if rec == nil {
			t.Errorf("event of a question without a record: %v", ev.Data)
			continue
		}
		if rec.RetiredAt != nil || !reflect.DeepEqual(rec.Answers, ev.Data["answers"]) {
			t.Errorf("record %s = %+v, event answers = %v", id, rec, ev.Data["answers"])
		}
	}
}

const restartAgentBot = `schema progress:
  done: bool

prompt sys:
  Be careful.

prompt usr:
  Work.

agent worker:
  backend: claw
  model: "test/test-model"
  interaction: llm_or_human
  interaction_model: "test/test-model"
%s  system: sys
  user: usr

agent finish:
  backend: claw
  model: "test/test-model"
  system: sys
  user: usr

workflow w:
  worktree: none
  sandbox: none
  budget:
    max_tokens: 100000
  entry: worker
%s  finish -> done
`

var (
	restartAgentTrunk = fmt.Sprintf(restartAgentBot, "", "  worker -> finish\n")
	restartAgentLoop  = fmt.Sprintf(restartAgentBot, "  output: progress\n",
		"  worker -> worker when not done as again(1)\n  worker -> finish\n")
)

const restartHumanBot = `schema verdict:
  decision: string
  ok: bool

prompt hsys:
  Decide about {{input.ctx}}.

prompt usr:
  Work.

prompt report:
  Decision was {{outputs.gate.decision}}.

agent start:
  backend: claw
  model: "test/test-model"
  system: usr
  user: usr

human gate:
  interaction: %s
  model: "test/test-model"
  system: hsys
  output: verdict

agent finish:
  backend: claw
  model: "test/test-model"
  system: usr
  user: report

workflow w:
  worktree: none
  sandbox: none
  budget:
    max_tokens: 100000
  entry: start
  start -> gate with {
    ctx: "{{outputs.start.result}}"
  }
%s  finish -> done
`

const (
	restartHumanTrunkEdges = "  gate -> finish\n"
	restartHumanLoopEdges  = "  gate -> gate when not ok as again(1) with {\n    ctx: \"second\"\n  }\n  gate -> finish\n"
)

// restartCase is one bot and the question whose process is stopped.
type restartCase struct {
	name string
	bot  string
	node string
	// target picks the question; asks is text only its answerer request holds.
	target func(questions map[string]any) bool
	asks   string
	// questions is how many an uninterrupted run answers, and earlier how
	// many of the target's visit come before it.
	questions, earlier int
	// next is the trunk node that follows the target's; "" inside a branch.
	next string
	// script is the asking backend of one process.
	script func(r *answerRig) func(int, delegate.Task) (delegate.Result, error)
}

// workerAsks makes each process ask, on every visit of worker it runs, the
// visit's questions in turn and then succeed.
func workerAsks(perVisit func(visit int) []string, outcome func(visit int) map[string]any) func(*answerRig) func(int, delegate.Task) (delegate.Result, error) {
	return func(r *answerRig) func(int, delegate.Task) (delegate.Result, error) {
		asked := map[int]int{}
		return func(_ int, task delegate.Task) (delegate.Result, error) {
			if task.NodeID != "worker" {
				return answererstand.Success(), nil
			}
			visit := 1
			for _, ev := range r.events(store.EventNodeFinished) {
				if ev.NodeID == "worker" {
					visit++
				}
			}
			if list := perVisit(visit); asked[visit] < len(list) {
				asked[visit]++
				return answererstand.Ask(map[string]any{delegate.AskUserQuestionKey: list[asked[visit]-1]}), nil
			}
			out := answererstand.Success()
			if outcome != nil {
				out.Output = outcome(visit)
			}
			return out, nil
		}
	}
}

func succeeds(*answerRig) func(int, delegate.Task) (delegate.Result, error) { return nil }

func restartCases() []restartCase {
	is := func(name, value string) func(map[string]any) bool {
		return func(q map[string]any) bool { return q[name] == value }
	}
	one := func(int) []string { return []string{"q1?"} }
	cases := []restartCase{
		{
			name: "agent in the trunk", bot: restartAgentTrunk, node: "worker",
			target: is(delegate.AskUserQuestionKey, "q1?"), asks: "q1?", questions: 1, next: "finish",
			script: workerAsks(one, nil),
		},
		{
			name: "second question of one visit", bot: restartAgentTrunk, node: "worker",
			target: is(delegate.AskUserQuestionKey, "q2?"), asks: "q2?", questions: 2, earlier: 1, next: "finish",
			script: workerAsks(func(int) []string { return []string{"q1?", "q2?"} }, nil),
		},
		{
			name: "agent in a loop", bot: restartAgentLoop, node: "worker",
			target: is(delegate.AskUserQuestionKey, "q2?"), asks: "q2?", questions: 2, next: "finish",
			script: workerAsks(
				func(visit int) []string { return []string{fmt.Sprintf("q%d?", visit)} },
				func(visit int) map[string]any { return map[string]any{"done": visit >= 2} }),
		},
		{
			name: "human node in a loop", bot: fmt.Sprintf(restartHumanBot, "llm", restartHumanLoopEdges), node: "gate",
			target: is("ctx", "second"), asks: "Decide about second.", questions: 2, next: "finish",
			script: succeeds,
		},
		{
			name: "human node in a branch", bot: answerBranchHumanBot, node: "a",
			target: is("ctx", "left again"), asks: "Decide about left again.", questions: 4,
			script: succeeds,
		},
	}
	for _, mode := range []string{"llm", "llm_or_human"} {
		cases = append(cases, restartCase{
			name: "human node in the trunk, " + mode, bot: fmt.Sprintf(restartHumanBot, mode, restartHumanTrunkEdges), node: "gate",
			target: is("ctx", "ok"), asks: "Decide about ok.", questions: 1, next: "finish",
			script: succeeds,
		})
	}
	return cases
}

// The six restart points of an auto-answer (limits-failures.md, К1–К6).
const (
	stopAfterAnswer = 1 + iota
	stopAfterCarry
	stopAfterRecord
	stopAfterEvent
	stopBeforeNodeFinished
	stopAfterNodeCompleted
)

// stopAt runs c and returns the store as a process stopped at point left it.
func stopAt(t *testing.T, c restartCase, point int) string {
	t.Helper()
	r := newAnswerRig(t, c.bot)
	s := hooked(r)
	copied := t.TempDir()
	var (
		taken, answered bool
		branch          string
	)
	// cut is called with s.mu held.
	cut := func(at int) {
		if at == point && !taken {
			taken = true
			copyStore(t, s.Root(), copied)
		}
	}
	isTarget := func(evt store.Event) bool {
		q, _ := evt.Data["questions"].(map[string]any)
		return evt.Type == store.EventInteractionAutoAnswered && c.target(q)
	}
	s.beforeRecord = func(i *store.Interaction) error {
		if i.Kind == store.InteractionKindAutoAnswer && c.target(i.Questions) {
			cut(stopAfterCarry)
		}
		return nil
	}
	s.beforeEvent = func(evt store.Event) error {
		if isTarget(evt) {
			cut(stopAfterRecord)
		}
		if answered && evt.Type == store.EventNodeFinished && evt.NodeID == c.node && evt.BranchID == branch {
			cut(stopBeforeNodeFinished)
		}
		return nil
	}
	s.afterEvent = func(evt store.Event) {
		if isTarget(evt) {
			answered, branch = true, evt.BranchID
			cut(stopAfterEvent)
		}
	}
	s.afterSave = func(cp *store.Checkpoint) {
		if !answered {
			return
		}
		carry := cp.AutoAnswers
		if branch != "" && cp.Parallel != nil {
			b := cp.Parallel.Branches[branch]
			if b == nil {
				return
			}
			carry = b.AutoAnswers
		}
		if !slices.ContainsFunc(carry, func(a store.AutoAnswer) bool { return a.NodeID == c.node }) {
			cut(stopAfterNodeCompleted)
		}
	}
	r.Backend.Script = c.script(r)
	r.provider.Reply = func(n int, fields map[string]string) (map[string]any, error) {
		raw, err := json.Marshal(r.provider.Requests()[n-1])
		if err != nil {
			return nil, err
		}
		if strings.Contains(string(raw), c.asks) {
			s.mu.Lock()
			cut(stopAfterAnswer)
			s.mu.Unlock()
		}
		return taggedReply("before", fields), nil
	}
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	if !taken {
		t.Fatalf("the run never reached K%d", point)
	}
	return copied
}

func TestAutoAnswerRestart_EveryStopGivesOneRecordAndOneEvent(t *testing.T) {
	for _, c := range restartCases() {
		for point := stopAfterAnswer; point <= stopAfterNodeCompleted; point++ {
			t.Run(fmt.Sprintf("%s/K%d", c.name, point), func(t *testing.T) {
				r := restartOver(t, c.bot, stopAt(t, c, point))
				s := hooked(r)
				r.Backend.Script = c.script(r)
				r.provider.Reply = tagged("after")

				run, err := r.Store.LoadRun(context.Background(), "run")
				if err != nil {
					t.Fatal(err)
				}
				left := run.Checkpoint
				if left == nil {
					// Nothing was saved yet: the resume starts at the entry.
					left = &store.Checkpoint{}
				}
				carried := len(carriedOf(left, c.node))
				want := c.earlier
				switch point {
				case stopAfterAnswer:
				case stopAfterNodeCompleted:
					want = 0
				default:
					want++
				}
				// A branch's loop crossing is written at the saver's next
				// window, so a stop before the carry may still hold the
				// previous visit's.
				if carried != want && !(c.next == "" && point == stopAfterAnswer) {
					t.Fatalf("the stopped process left %d carried answers, want %d", carried, want)
				}
				if point == stopAfterNodeCompleted && c.next != "" && left.NodeID != c.next {
					t.Fatalf("the checkpoint is at %q, want the successor %q", left.NodeID, c.next)
				}
				branch := ""
				for _, ev := range r.events(store.EventNodeStarted) {
					if ev.NodeID == c.node {
						branch = ev.BranchID
					}
				}
				startedBefore := r.nodeStarts(c.node, branch)

				if err := r.resume(nil); err != nil {
					t.Fatal(err)
				}
				if got := r.status(); got != store.RunStatusFinished {
					t.Fatalf("status = %s", got)
				}
				assertOneTracePerQuestion(t, r, c.questions)

				paid, tag := 0, "before"
				if point == stopAfterAnswer {
					paid, tag = 1, "after"
				}
				if got := r.requestsWith(c.asks); got != paid {
					t.Errorf("the answerer was asked the question %d times again, want %d", got, paid)
				}
				for _, rec := range r.autoRecords() {
					if !c.target(rec.Questions) {
						continue
					}
					for name, v := range rec.Answers {
						if s, ok := v.(string); ok && !strings.HasPrefix(s, tag+" ") {
							t.Errorf("answer %q = %q, want the one paid %s the stop", name, s, tag)
						}
					}
				}
				if point == stopAfterNodeCompleted {
					if got := r.nodeStarts(c.node, branch); got != startedBefore {
						t.Errorf("the completed node ran again: %d starts, %d before the resume", got, startedBefore)
					}
				}
				// The answer the node goes on with is the recorded one.
				consumer, text := "", ""
				switch {
				case c.node == "gate":
					consumer, text = "finish", "Decision was "+tag+" answer to decision."
				case c.node == "worker" && point != stopAfterNodeCompleted:
					consumer, text = "worker", tag+" answer to "+delegate.AskUserQuestionKey
				}
				if consumer != "" && !slices.ContainsFunc(r.Backend.Tasks(), func(task delegate.Task) bool {
					return task.NodeID == consumer && strings.Contains(fmt.Sprintf("%+v", task), text)
				}) {
					t.Errorf("no task of %q carries %q", consumer, text)
				}
				// Each question is booked once: a replay costs nothing, and a
				// payment lost to the stop was never booked.
				if c.next != "" {
					if s.last == nil || s.last.BudgetTokensUsed != 15*c.questions {
						t.Errorf("tokens used = %+v, want %d", s.last, 15*c.questions)
					}
				}
			})
		}
	}
}

func TestAutoAnswerRestart_AStoreFailureFailsTheNodeAndTheResumeAsksOnlyUnsavedQuestions(t *testing.T) {
	bots := []struct {
		name, bot, node string
		script          func(*answerRig) func(int, delegate.Task) (delegate.Result, error)
	}{
		{"agent", restartAgentTrunk, "worker", workerAsks(func(int) []string { return []string{"q1?"} }, nil)},
		{"human node", fmt.Sprintf(restartHumanBot, "llm_or_human", restartHumanTrunkEdges), "gate", succeeds},
	}
	full := errors.New("disk full")
	steps := []struct {
		name string
		fail func(*hookStore)
		// asked is the answerer's calls before the failure and on the resume.
		asked, again int
	}{
		{"reading the record", func(s *hookStore) {
			s.beforeLoad = func(id string) error {
				if strings.Contains(id, "_auto_") {
					return full
				}
				return nil
			}
		}, 0, 1},
		{"saving the carry", func(s *hookStore) {
			s.beforeSave = func(cp *store.Checkpoint) error {
				if len(cp.AutoAnswers) > 0 {
					return full
				}
				return nil
			}
		}, 1, 1},
		{"writing the record", func(s *hookStore) {
			s.beforeRecord = func(i *store.Interaction) error {
				if i.Kind == store.InteractionKindAutoAnswer {
					return full
				}
				return nil
			}
		}, 1, 0},
		{"writing the event", func(s *hookStore) {
			s.beforeEvent = func(evt store.Event) error {
				if evt.Type == store.EventInteractionAutoAnswered {
					return full
				}
				return nil
			}
		}, 1, 0},
	}
	for _, b := range bots {
		for _, step := range steps {
			t.Run(b.name+"/"+step.name, func(t *testing.T) {
				r := newAnswerRig(t, b.bot)
				s := hooked(r)
				step.fail(s)
				r.Backend.Script = b.script(r)

				err := r.run()
				want := fmt.Sprintf("node %q interaction answer was not saved: ", b.node)
				if err == nil || errors.Is(err, runtime.ErrRunPaused) || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "disk full") {
					t.Fatalf("run = %v, want the node error %q", err, want)
				}
				if got := r.status(); got != store.RunStatusFailedResumable {
					t.Fatalf("status = %s", got)
				}
				if got := len(r.events(store.EventHumanInputRequested, store.EventRunPaused)); got != 0 {
					t.Errorf("a store failure paused the run: %d pause events", got)
				}
				if got := len(r.provider.Requests()); got != step.asked {
					t.Fatalf("answerer calls = %d, want %d", got, step.asked)
				}

				s.beforeLoad, s.beforeSave, s.beforeRecord, s.beforeEvent = nil, nil, nil, nil
				r.Backend.Script = b.script(r)
				if err := r.resume(nil); err != nil {
					t.Fatal(err)
				}
				if got := len(r.provider.Requests()) - step.asked; got != step.again {
					t.Errorf("answerer calls on the resume = %d, want %d", got, step.again)
				}
				assertOneTracePerQuestion(t, r, 1)
			})
		}
	}
}

// The event is looked up before it is written again: a journal that cannot be
// read fails the node rather than risk a second event.
func TestAutoAnswerRestart_AnUnreadableJournalFailsTheReplay(t *testing.T) {
	r := newAnswerRig(t, restartAgentTrunk)
	s := hooked(r)
	script := workerAsks(func(int) []string { return []string{"q1?"} }, nil)
	s.beforeEvent = func(evt store.Event) error {
		if evt.Type == store.EventInteractionAutoAnswered {
			return errors.New("disk full")
		}
		return nil
	}
	r.Backend.Script = script(r)
	if err := r.run(); err == nil {
		t.Fatal("the run succeeded")
	}
	s.beforeEvent = nil
	// The resume reads the journal before it reaches the node: the fault
	// starts when the node asks.
	asks := script(r)
	r.Backend.Script = func(n int, task delegate.Task) (delegate.Result, error) {
		s.beforeScan = func() error { return errors.New("journal unreadable") }
		return asks(n, task)
	}
	if err := r.resume(nil); err == nil || !strings.Contains(err.Error(), `node "worker" interaction answer was not saved: journal unreadable`) {
		t.Fatalf("resume = %v", err)
	}
	s.beforeScan = nil
	r.Backend.Script = script(r)
	if err := r.resume(nil); err != nil {
		t.Fatal(err)
	}
	if got := len(r.provider.Requests()); got != 1 {
		t.Errorf("answerer calls = %d, want 1", got)
	}
	assertOneTracePerQuestion(t, r, 1)
}

// Once the answers are on the records, the write that drops the carry is as
// best-effort as any node boundary.
func TestAutoAnswerRestart_AFailedCompletionSaveDoesNotFailTheRun(t *testing.T) {
	r := newAnswerRig(t, restartAgentTrunk)
	s := hooked(r)
	refused := false
	s.beforeSave = func(cp *store.Checkpoint) error {
		if !refused && cp.NodeID == "finish" && len(cp.AutoAnswers) == 0 {
			refused = true
			return errors.New("disk full")
		}
		return nil
	}
	r.Backend.Script = workerAsks(func(int) []string { return []string{"q1?"} }, nil)(r)
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	if !refused {
		t.Fatal("no checkpoint moved to the successor without the carry")
	}
	assertOneTracePerQuestion(t, r, 1)
}

func TestAutoAnswerRestart_ARetriedNodeReplaysTheAnswer(t *testing.T) {
	r := newAnswerRig(t, agentBot(answeredAgent))
	down := errors.New("backend down")
	ask := func() (delegate.Result, error) { return answererstand.Ask(question), nil }
	r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
		switch n {
		case 1:
			return ask()
		case 2, 3: // the re-run with the answer, then the resumed node
			return delegate.Result{}, down
		case 4:
			return ask()
		default:
			return answererstand.Success(), nil
		}
	}
	if err := r.run(); err == nil {
		t.Fatal("the run succeeded")
	}
	// The resumed node fails once and is retried in place.
	r.EngineOptions = append(r.EngineOptions, runtime.WithRecoveryDispatch(
		func(_ context.Context, _ error, prior func(runtime.ErrorCode) int) (runtime.RecoveryAction, runtime.ErrorCode) {
			if prior(runtime.ErrCodeExecutionFailed) == 0 {
				return runtime.RecoveryAction{Kind: runtime.RecoveryRetrySameNode}, runtime.ErrCodeExecutionFailed
			}
			return runtime.RecoveryAction{Kind: runtime.RecoveryFailTerminal}, runtime.ErrCodeExecutionFailed
		}))
	if err := r.resume(nil); err != nil {
		t.Fatal(err)
	}
	if got := len(r.Backend.Tasks()); got != 5 {
		t.Fatalf("backend calls = %d, want 5", got)
	}
	if got := len(r.provider.Requests()); got != 1 {
		t.Errorf("answerer calls = %d, want 1", got)
	}
	assertOneTracePerQuestion(t, r, 1)
}

func TestAutoAnswerRestart_ARewoundNodeGetsANewEventUnderTheSameKey(t *testing.T) {
	bot := agentBot(answeredAgent)
	r := newAnswerRig(t, bot)
	s := hooked(r)
	r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
		if n == 1 {
			return answererstand.Ask(question), nil
		}
		return delegate.Result{}, errors.New("backend down")
	}
	r.provider.Reply = tagged("first")
	if err := r.run(); err == nil {
		t.Fatal("the run succeeded")
	}

	ctx := context.Background()
	botPath := filepath.Join(t.TempDir(), "main.bot")
	if err := os.WriteFile(botPath, []byte(bot), 0o600); err != nil {
		t.Fatal(err)
	}
	run, err := r.Store.LoadRun(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	run.FilePath = botPath
	if err := s.SaveRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	svc, err := runview.NewService(s.Root(), runview.WithLogger(iterlog.Nop()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Rewind(ctx, runview.RewindSpec{RunID: "run", NodeID: "worker", RestoreScope: runview.RestoreScopeNone}); err != nil {
		t.Fatal(err)
	}
	if got := r.checkpoint().AutoAnswers; len(got) != 0 {
		t.Fatalf("the rewind kept the carry: %+v", got)
	}

	// The replayed node asks the answerer again, and its event, lost to the
	// store once, is written by the next resume.
	r.provider.Reply = tagged("second")
	r.Backend.Script = func(int, delegate.Task) (delegate.Result, error) { return answererstand.Ask(question), nil }
	s.beforeEvent = func(evt store.Event) error {
		if evt.Type == store.EventInteractionAutoAnswered {
			return errors.New("disk full")
		}
		return nil
	}
	if err := r.resume(nil); err == nil {
		t.Fatal("the resume succeeded without its event")
	}
	s.beforeEvent = nil
	r.Backend.Script = workerAsks(func(int) []string { return []string{"which database?"} }, nil)(r)
	if err := r.resume(nil); err != nil {
		t.Fatal(err)
	}

	if got := len(r.provider.Requests()); got != 2 {
		t.Errorf("answerer calls = %d, want one before the rewind and one after", got)
	}
	var order []store.EventType
	var keys []any
	for _, ev := range r.events(store.EventInteractionAutoAnswered, store.EventRunRewound) {
		order = append(order, ev.Type)
		if ev.Type == store.EventInteractionAutoAnswered {
			keys = append(keys, ev.Data["question_key"])
		}
	}
	want := []store.EventType{store.EventInteractionAutoAnswered, store.EventRunRewound, store.EventInteractionAutoAnswered}
	if !slices.Equal(order, want) || len(keys) != 2 || keys[0] != keys[1] {
		t.Fatalf("events = %v, keys = %v", order, keys)
	}
	records := r.autoRecords()
	if len(records) != 1 || records[0].RetiredAt != nil || records[0].Answers[delegate.AskUserQuestionKey] != "second answer to "+delegate.AskUserQuestionKey {
		t.Errorf("records = %+v", records)
	}
}

// A node run again from its pause adds its auto-answers to the pause's
// checkpoint: until the successor is durable, that checkpoint is still where
// the node resumes from, the person's session and answer with it.
func TestAutoAnswerRestart_AnAnswerAfterAPersonKeepsThePauseCheckpoint(t *testing.T) {
	r := newAnswerRig(t, agentBot(answeredAgent))
	s := hooked(r)
	ask := func(q string) (delegate.Result, error) {
		return answererstand.Ask(map[string]any{delegate.AskUserQuestionKey: q}), nil
	}
	r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
		if n <= 3 {
			return ask(fmt.Sprintf("q%d?", n))
		}
		return answererstand.Success(), nil
	}
	r.provider.Reply = func(n int, fields map[string]string) (map[string]any, error) {
		out := taggedReply("llm", fields)
		if n == 2 {
			out["needs_human_input"] = true
		}
		return out, nil
	}
	if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want a pause", err)
	}
	paused := r.checkpoint()
	if len(paused.AutoAnswers) != 1 || paused.InteractionID == "" {
		t.Fatalf("pause checkpoint = %+v", paused)
	}

	var atThird *store.Checkpoint
	s.beforeRecord = func(i *store.Interaction) error {
		if i.Kind == store.InteractionKindAutoAnswer && i.Questions[delegate.AskUserQuestionKey] == "q3?" {
			atThird = r.checkpoint()
		}
		return nil
	}
	if err := r.resume(map[string]any{delegate.AskUserQuestionKey: "use postgres"}); err != nil {
		t.Fatal(err)
	}
	if atThird == nil {
		t.Fatal("the third question was never answered")
	}
	// The claim consumed the pause pointer; the rest of the pause stays.
	if atThird.NodeID != paused.NodeID || paused.BackendName == "" || atThird.BackendName != paused.BackendName {
		t.Errorf("the pause checkpoint was replaced:\n got: %+v\nwant: %+v", atThird, paused)
	}
	if atThird.InteractionID != "" {
		t.Errorf("the carry save brought the consumed pause pointer back: %q", atThird.InteractionID)
	}
	if len(atThird.AutoAnswers) != 2 {
		t.Errorf("carry = %+v, want the first and the third question", atThird.AutoAnswers)
	}
	if atThird.BudgetTokensUsed < 45 {
		t.Errorf("tokens used = %d, want the three answers booked", atThird.BudgetTokensUsed)
	}
	if got := len(r.autoRecords()); got != 2 {
		t.Errorf("auto-answer records = %d, want 2", got)
	}
}

func TestAutoAnswerRestart_ATrustedApprovalKeepsTheCarry(t *testing.T) {
	r := newAnswerRig(t, agentBot(answeredAgent))
	r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
		switch n {
		case 1, 3:
			return answererstand.Ask(question), nil
		case 2:
			return answererstand.Ask(map[string]any{
				delegate.AskUserQuestionKey:     "Allow Bash?",
				permission.InteractionMarkerKey: permission.Marker("Bash", map[string]any{"command": "ls"}, "Bash(ls)"),
			}), nil
		default:
			return answererstand.Success(), nil
		}
	}
	if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want the approval pause", err)
	}
	if got := len(r.checkpoint().AutoAnswers); got != 1 {
		t.Fatalf("the approval pause carries %d answers, want 1", got)
	}
	if err := r.resume(map[string]any{delegate.AskUserQuestionKey: "allow always"}); err != nil {
		t.Fatal(err)
	}
	if got := len(r.provider.Requests()); got != 1 {
		t.Errorf("answerer calls = %d, want the question replayed after the approval", got)
	}
	assertOneTracePerQuestion(t, r, 1)
}

// A replica older than the carry rewrites the checkpoint without it
// (migration.md, the update window): nothing fails to read, and the question is
// paid for again.
func TestAutoAnswerRestart_AnOlderReplicaLosesOnlyTheCarry(t *testing.T) {
	c := restartCases()[0]
	r := restartOver(t, c.bot, stopAt(t, c, stopAfterEvent))
	ctx := context.Background()

	raw, err := os.ReadFile(filepath.Join(r.Store.Root(), "runs", "run", "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		ID         string `json:"id"`
		Checkpoint struct {
			NodeID string `json:"node_id"`
		} `json:"checkpoint"`
	}
	if err := json.Unmarshal(raw, &old); err != nil || old.ID != "run" || old.Checkpoint.NodeID != c.node {
		t.Fatalf("an older reader of the run: %+v, %v", old, err)
	}
	for _, rec := range r.autoRecords() {
		data, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		var oldRecord struct {
			ID      string         `json:"id"`
			Answers map[string]any `json:"answers"`
		}
		if err := json.Unmarshal(data, &oldRecord); err != nil || oldRecord.ID != rec.ID {
			t.Fatalf("an older reader of the record: %+v, %v", oldRecord, err)
		}
	}
	rewritten := r.checkpoint()
	rewritten.AutoAnswers = nil
	if err := r.Store.SaveCheckpoint(ctx, "run", rewritten); err != nil {
		t.Fatal(err)
	}

	r.Backend.Script = c.script(r)
	r.provider.Reply = tagged("after")
	if err := r.resume(nil); err != nil {
		t.Fatal(err)
	}
	if got := len(r.provider.Requests()); got != 1 {
		t.Errorf("answerer calls = %d, want the paid repeat", got)
	}
	records := r.autoRecords()
	if len(records) != 1 || len(r.events(store.EventInteractionAutoAnswered)) != 1 {
		t.Fatalf("records = %d, events = %d", len(records), len(r.events(store.EventInteractionAutoAnswered)))
	}
	if got := records[0].Answers[delegate.AskUserQuestionKey]; got != "after answer to "+delegate.AskUserQuestionKey {
		t.Errorf("the record holds %v, want the new answer", got)
	}
}
