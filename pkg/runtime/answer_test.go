package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/backend/secretguard"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
)

// answerAgentBot is one claw agent whose questions the answerer answers; the
// lines are the node's own properties and the workflow's.
const answerAgentBot = `prompt sys:
  Be careful.

prompt usr:
  Work.

agent worker:
  backend: claw
  model: "test/test-model"
%s  system: sys
  user: usr

workflow w:
  worktree: none
  sandbox: none
%s  entry: worker
  worker -> done
`

func agentBot(node []string, workflow ...string) string {
	indent := func(lines []string) string {
		var out strings.Builder
		for _, l := range lines {
			out.WriteString("  " + l + "\n")
		}
		return out.String()
	}
	return fmt.Sprintf(answerAgentBot, indent(node), indent(workflow))
}

var answeredAgent = []string{"interaction: llm_or_human", `interaction_model: "test/test-model"`}

const answerHumanBot = `schema verdict:
  decision: string
  ok: bool

prompt hsys:
  Decide about {{input.ctx}}.

prompt usr:
  Work.

agent start:
  backend: claw
  model: "test/test-model"
  system: usr
  user: usr

human gate:
  interaction: %s
%s  system: hsys
  output: verdict

workflow w:
  worktree: none
  sandbox: none
  entry: start
  start -> gate with {
    ctx: "{{outputs.start.result}}"
  }
  gate -> done
`

func humanNodeBot(mode string, lines ...string) string {
	if len(lines) == 0 {
		lines = []string{`model: "test/test-model"`}
	}
	return fmt.Sprintf(answerHumanBot, mode, "  "+strings.Join(lines, "\n  ")+"\n")
}

// answerRig is the offline stand with the run's console captured.
type answerRig struct {
	*answererstand.Rig
	t        *testing.T
	provider *answererstand.Provider
	console  bytes.Buffer
}

func newAnswerRig(t *testing.T, bot string) *answerRig {
	t.Helper()
	answererstand.NoNetwork(t)
	provider := &answererstand.Provider{}
	rig, err := answererstand.NewRig(bot, t.TempDir(), provider)
	if err != nil {
		t.Fatal(err)
	}
	r := &answerRig{Rig: rig, t: t, provider: provider}
	logger := iterlog.NewWithFormat(iterlog.LevelInfo, &r.console, iterlog.FormatJSON)
	r.EngineOptions = []runtime.EngineOption{runtime.WithLogger(logger)}
	return r
}

func (r *answerRig) run() error {
	r.t.Helper()
	return r.Engine().Run(context.Background(), "run", nil)
}

func (r *answerRig) events(types ...store.EventType) []*store.Event {
	r.t.Helper()
	all, err := r.Store.LoadEvents(context.Background(), "run")
	if err != nil {
		r.t.Fatal(err)
	}
	if len(types) == 0 {
		return all
	}
	var out []*store.Event
	for _, ev := range all {
		if slices.Contains(types, ev.Type) {
			out = append(out, ev)
		}
	}
	return out
}

func (r *answerRig) interactions() []*store.Interaction {
	r.t.Helper()
	ids, err := r.Store.ListInteractions(context.Background(), "run")
	if err != nil {
		r.t.Fatal(err)
	}
	sort.Strings(ids)
	var out []*store.Interaction
	for _, id := range ids {
		i, err := r.Store.LoadInteraction(context.Background(), "run", id)
		if err != nil {
			r.t.Fatal(err)
		}
		out = append(out, i)
	}
	return out
}

func (r *answerRig) status() store.RunStatus {
	r.t.Helper()
	run, err := r.Store.LoadRun(context.Background(), "run")
	if err != nil {
		r.t.Fatal(err)
	}
	return run.Status
}

func (r *answerRig) consoleLines(substr string) []string {
	r.t.Helper()
	var out []string
	for _, line := range strings.Split(r.console.String(), "\n") {
		var rec struct{ Level, Msg string }
		if json.Unmarshal([]byte(line), &rec) == nil && strings.Contains(rec.Msg, substr) {
			out = append(out, rec.Level+" "+rec.Msg)
		}
	}
	return out
}

func eventKeys(data map[string]any) []string {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

var question = map[string]any{delegate.AskUserQuestionKey: "which database?"}

func TestAnswererNone_RequestMatchesTheBaseline(t *testing.T) {
	for _, nodeLine := range []string{"", "interaction_context: none"} {
		for _, c := range answererstand.NoneCases(nodeLine) {
			t.Run(c.Name+" "+nodeLine, func(t *testing.T) {
				answererstand.NoNetwork(t)
				got, err := answererstand.RunNone(context.Background(), c, t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				raw, err := json.MarshalIndent(got, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				want, err := os.ReadFile(filepath.Join("testdata", "answerer_none", c.Name+".json"))
				if err != nil {
					t.Fatal(err)
				}
				if gotText, wantText := string(raw)+"\n", strings.ReplaceAll(string(want), "\r\n", "\n"); gotText != wantText {
					t.Errorf("the level-none request changed:\n got: %s\nwant: %s", gotText, wantText)
				}
			})
		}
	}
}

func TestAutoAnswer_AgentQuestionIsJournalledBeforeTheNodeRunsAgain(t *testing.T) {
	r := newAnswerRig(t, agentBot(answeredAgent))
	start := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	r.EngineOptions = append(r.EngineOptions, runtime.WithAnswererClock(answererstand.NewClock(start).Now))
	var tracedAtRerun int
	r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
		if n == 1 {
			return answererstand.Ask(question), nil
		}
		tracedAtRerun = len(r.events(store.EventInteractionAutoAnswered))
		return answererstand.Success(), nil
	}
	failing := &answererstand.FailingStore{RunStore: r.Store}
	recordAtEvent := false
	failing.Event = func(ev store.Event) error {
		if ev.Type == store.EventInteractionAutoAnswered {
			id, _ := ev.Data["interaction_id"].(string)
			_, err := failing.RunStore.LoadInteraction(context.Background(), "run", id)
			recordAtEvent = err == nil
		}
		return nil
	}
	r.Store = failing

	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	events := r.events(store.EventInteractionAutoAnswered)
	records := r.interactions()
	if len(events) != 1 || len(records) != 1 {
		t.Fatalf("events = %d, records = %d, want one of each", len(events), len(records))
	}
	if !recordAtEvent || tracedAtRerun != 1 {
		t.Errorf("record at event time = %v, events at the node's re-run = %d", recordAtEvent, tracedAtRerun)
	}
	ev, rec := events[0], records[0]
	wantKeys := []string{"answer_cost_usd", "answerer_model", "answers", "chain_depth", "context_level", "interaction_id", "iteration", "question_key", "questions"}
	if got := eventKeys(ev.Data); !slices.Equal(got, wantKeys) {
		t.Errorf("event data keys = %v, want %v", got, wantKeys)
	}
	if ev.NodeID != "worker" || ev.BranchID != "" {
		t.Errorf("event envelope = %q/%q", ev.NodeID, ev.BranchID)
	}
	if len(rec.QuestionKey) != 64 || ev.Data["question_key"] != rec.QuestionKey || ev.Data["interaction_id"] != rec.ID ||
		rec.ID != "run_worker_auto_"+rec.QuestionKey[:16] {
		t.Errorf("identifiers: event %v %v, record %q %q", ev.Data["interaction_id"], ev.Data["question_key"], rec.ID, rec.QuestionKey)
	}
	if rec.Kind != store.InteractionKindAutoAnswer || rec.AnsweredBy != store.AnsweredByLLM || rec.AnswererModel != answererstand.ModelSpec ||
		rec.ContextLevel != "none" || rec.ChainDepth != 0 || rec.DegradedReason != "" || rec.HistoryTruncated || rec.HistoryUnavailable {
		t.Errorf("record = %+v", rec)
	}
	if rec.AnsweredAt == nil || !rec.RequestedAt.Equal(start) || !rec.AnsweredAt.Equal(start.Add(time.Second)) {
		t.Errorf("requested_at = %v, answered_at = %v", rec.RequestedAt, rec.AnsweredAt)
	}
	wantAnswer := "answer to " + delegate.AskUserQuestionKey
	if rec.Questions[delegate.AskUserQuestionKey] != "which database?" || rec.Answers[delegate.AskUserQuestionKey] != wantAnswer {
		t.Errorf("record questions = %v, answers = %v", rec.Questions, rec.Answers)
	}
	if got := len(r.events(store.EventInteractionContextDegraded)); got != 0 {
		t.Errorf("context marks events at level none = %d", got)
	}
	lines := r.consoleLines("Auto-answered:")
	const want = "Auto-answered: worker: answered by model test/test-model (context none, $0.0000)"
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "info ") || !strings.Contains(lines[0], want) {
		t.Errorf("console lines = %q, want %q", lines, want)
	}
}

func TestAutoAnswer_ConfiguredLevelIsRecordedWhileNoneAnswers(t *testing.T) {
	r := newAnswerRig(t, agentBot(append(slices.Clone(answeredAgent), "interaction_context: digest")))
	r.Backend.Script = answererstand.AskOnce(question)
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	records := r.interactions()
	if len(records) != 1 || records[0].ContextLevel != "digest" || records[0].DegradedReason != "" {
		t.Fatalf("records = %+v", records)
	}
}

func TestAutoAnswer_ChainDepthCountsTheAnswersOfOneVisit(t *testing.T) {
	r := newAnswerRig(t, agentBot(answeredAgent))
	r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
		if n <= 2 {
			return answererstand.Ask(question), nil
		}
		return answererstand.Success(), nil
	}
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	var depths []float64
	keys := map[any]bool{}
	for _, ev := range r.events(store.EventInteractionAutoAnswered) {
		depth, _ := ev.Data["chain_depth"].(float64)
		depths = append(depths, depth)
		keys[ev.Data["question_key"]] = true
	}
	if !slices.Equal(depths, []float64{0, 1}) || len(keys) != 2 || len(r.interactions()) != 2 {
		t.Fatalf("depths = %v, distinct keys = %d, records = %d", depths, len(keys), len(r.interactions()))
	}
}

func TestAutoAnswer_HumanNodeIsJournalled(t *testing.T) {
	for _, mode := range []string{"llm", "llm_or_human"} {
		t.Run(mode, func(t *testing.T) {
			r := newAnswerRig(t, humanNodeBot(mode))
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			events := r.events(store.EventInteractionAutoAnswered)
			records := r.interactions()
			if len(events) != 1 || len(records) != 1 {
				t.Fatalf("events = %d, records = %d", len(events), len(records))
			}
			rec := records[0]
			if events[0].NodeID != "gate" || events[0].Data["chain_depth"] != float64(0) || rec.NodeID != "gate" || rec.ChainDepth != 0 {
				t.Errorf("event = %+v, record = %+v", events[0], rec)
			}
			wantAnswers := map[string]any{"decision": "answer to decision", "ok": false}
			if !reflect.DeepEqual(rec.Answers, wantAnswers) || rec.Questions["ctx"] != "ok" {
				t.Errorf("record questions = %v, answers = %v", rec.Questions, rec.Answers)
			}
			var order []store.EventType
			for _, ev := range r.events(store.EventInteractionAutoAnswered, store.EventNodeFinished) {
				if ev.NodeID == "gate" {
					order = append(order, ev.Type)
				}
			}
			if !slices.Equal(order, []store.EventType{store.EventInteractionAutoAnswered, store.EventNodeFinished}) {
				t.Errorf("gate's events = %v", order)
			}
		})
	}
}

func TestAutoAnswer_HumanNodeHandedToAPersonHasNoTrace(t *testing.T) {
	r := newAnswerRig(t, humanNodeBot("llm_or_human"))
	r.provider.Reply = func(int, map[string]string) (map[string]any, error) {
		return map[string]any{"decision": "", "ok": false, "needs_human_input": true}, nil
	}
	if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want a pause", err)
	}
	if got := len(r.events(store.EventInteractionAutoAnswered)); got != 0 {
		t.Errorf("auto-answer events = %d", got)
	}
	for _, rec := range r.interactions() {
		if rec.Kind == store.InteractionKindAutoAnswer {
			t.Errorf("an escalation left an auto-answer record: %+v", rec)
		}
	}
}

const answerBranchHumanBot = `schema verdict:
  decision: string
  ok: bool

prompt hsys:
  Decide about {{input.ctx}}.

prompt usr:
  Work.

router fan:
  mode: fan_out_all

human a:
  interaction: llm
  model: "test/test-model"
  system: hsys
  output: verdict

human b:
  interaction: llm
  model: "test/test-model"
  system: hsys
  output: verdict

agent collect:
  backend: claw
  model: "test/test-model"
  system: usr
  user: usr
  await: wait_all

workflow w:
  worktree: none
  sandbox: none
  entry: fan
  fan -> a with { ctx: "left" }
  fan -> b with { ctx: "right" }
  a -> a when not ok as again_a(1) with { ctx: "left again" }
  a -> collect
  b -> b when not ok as again_b(1) with { ctx: "right again" }
  b -> collect
  collect -> done
`

func TestAutoAnswer_HumanNodesInParallelBranchesKeepTheirOwnTraces(t *testing.T) {
	r := newAnswerRig(t, answerBranchHumanBot)
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	coords := func(ev *store.Event) string {
		path, _ := ev.Data["iteration_path"].(string)
		return fmt.Sprintf("%s|%s|%v|%s", ev.BranchID, ev.NodeID, ev.Data["iteration"], path)
	}
	var started, answered []string
	for _, ev := range r.events(store.EventNodeStarted) {
		if ev.NodeID == "a" || ev.NodeID == "b" {
			started = append(started, coords(ev))
		}
	}
	keys := map[any]bool{}
	for _, ev := range r.events(store.EventInteractionAutoAnswered) {
		if ev.BranchID == "" {
			t.Errorf("a branch auto-answer without branch_id: %+v", ev)
		}
		answered = append(answered, coords(ev))
		keys[ev.Data["question_key"]] = true
	}
	sort.Strings(started)
	sort.Strings(answered)
	if len(answered) != 4 || !slices.Equal(answered, started) {
		t.Fatalf("answered at %v, the nodes started at %v", answered, started)
	}
	if len(keys) != 4 || len(r.interactions()) != 4 {
		t.Errorf("distinct keys = %d, records = %d, want 4", len(keys), len(r.interactions()))
	}
	if got := len(r.consoleLines("Auto-answered: " + r.events(store.EventInteractionAutoAnswered)[0].BranchID + "/")); got == 0 {
		t.Errorf("no console line with the branch prefix:\n%s", r.console.String())
	}
}

func TestAutoAnswer_SecretsAreMasked(t *testing.T) {
	const secret = "s3cr3t-value-of-the-run-7f1c"
	const tokenLike = "ghp_1234567890abcdefghijklmnopqrstuvwxyz"
	r := newAnswerRig(t, agentBot(answeredAgent))
	guard := secretguard.New([]secretguard.Secret{{Name: "DB_PASSWORD", Value: secret}}, secretguard.DefaultConfig())
	r.ExecutorOptions = []model.ClawExecutorOption{model.WithSecretGuard(guard)}
	r.Backend.Script = answererstand.AskOnce(map[string]any{delegate.AskUserQuestionKey: "use " + secret + " or " + tokenLike + "?"})
	r.provider.Reply = func(int, map[string]string) (map[string]any, error) {
		return map[string]any{delegate.AskUserQuestionKey: "take " + secret + " and " + tokenLike}, nil
	}
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	events := r.events(store.EventInteractionAutoAnswered)
	records := r.interactions()
	if len(events) != 1 || len(records) != 1 {
		t.Fatalf("events = %d, records = %d", len(events), len(records))
	}
	for name, v := range map[string]any{"event": events[0].Data, "record": records[0], "console": r.consoleLines("Auto-answered")} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), secret) || strings.Contains(string(raw), tokenLike) {
			t.Errorf("%s carries a secret: %s", name, raw)
		}
	}
	if q, _ := records[0].Questions[delegate.AskUserQuestionKey].(string); !strings.Contains(q, "DB_PASSWORD") {
		t.Errorf("the known secret's stand-in is missing: %q", q)
	}
	// The identifiers pass the same scrubber, and neither looks like a secret.
	if events[0].Data["question_key"] != records[0].QuestionKey || events[0].Data["interaction_id"] != records[0].ID {
		t.Errorf("identifiers differ: event %v, record %q", events[0].Data, records[0].ID)
	}
}

// No field of the event is exempt from the scrubber, the engine's own strings
// included: a registered value that lands in one is masked there, and the
// console line is built from the masked copy.
func TestAutoAnswer_EventHasNoScrubberExemption(t *testing.T) {
	r := newAnswerRig(t, agentBot(answeredAgent))
	guard := secretguard.New([]secretguard.Secret{{Name: "DB_PASSWORD", Value: answererstand.ModelSpec}}, secretguard.DefaultConfig())
	r.ExecutorOptions = []model.ClawExecutorOption{model.WithSecretGuard(guard)}
	r.Backend.Script = answererstand.AskOnce(map[string]any{delegate.AskUserQuestionKey: "which branch?"})
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	events := r.events(store.EventInteractionAutoAnswered)
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	if got, _ := events[0].Data["answerer_model"].(string); !strings.Contains(got, "DB_PASSWORD") {
		t.Errorf("answerer_model = %q, want the secret's stand-in", got)
	}
	lines := r.consoleLines("Auto-answered")
	if len(lines) != 1 || strings.Contains(lines[0], answererstand.ModelSpec) {
		t.Errorf("console lines = %q", lines)
	}
}

const answerBranchAgentBot = `prompt usr:
  Work.

router fan:
  mode: fan_out_all

agent a:
  backend: claw
  model: "test/test-model"
  interaction: %s
  system: usr
  user: usr
  readonly: true

agent b:
  backend: claw
  model: "test/test-model"
  system: usr
  user: usr
  readonly: true

agent collect:
  backend: claw
  model: "test/test-model"
  system: usr
  user: usr
  await: wait_all

workflow w:
  worktree: none
  sandbox: none
  entry: fan
  fan -> a
  fan -> b
  a -> collect
  b -> collect
  collect -> done
`

const answerEachBranchBot = `schema list:
  items: json

prompt usr:
  Work.

agent start:
  backend: claw
  model: "test/test-model"
  system: usr
  user: usr
  output: list

router each:
  mode: fan_out_each
  over: "{{outputs.start.items}}"
  as: item

agent a:
  backend: claw
  model: "test/test-model"
  interaction: llm_or_human
  system: usr
  user: usr
  readonly: true

agent collect:
  backend: claw
  model: "test/test-model"
  system: usr
  user: usr
  await: wait_all

workflow w:
  worktree: none
  sandbox: none
  entry: start
  start -> each
  each -> a
  a -> collect
  collect -> done
`

func TestAgentQuestionInAParallelBranchIsRefused(t *testing.T) {
	const secretText = "which branch-only database?"
	cases := map[string]string{
		"fan_out_all llm":          fmt.Sprintf(answerBranchAgentBot, "llm"),
		"fan_out_all llm_or_human": fmt.Sprintf(answerBranchAgentBot, "llm_or_human"),
		"fan_out_all human":        fmt.Sprintf(answerBranchAgentBot, "human"),
		"fan_out_each":             answerEachBranchBot,
	}
	for name, bot := range cases {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t, bot)
			r.Backend.Script = func(_ int, task delegate.Task) (delegate.Result, error) {
				switch task.NodeID {
				case "a":
					return answererstand.Ask(map[string]any{delegate.AskUserQuestionKey: secretText}), nil
				case "start":
					return delegate.Result{BackendName: delegate.BackendClaw, Output: map[string]any{"items": []any{"one"}}}, nil
				}
				return answererstand.Success(), nil
			}
			err := r.run()
			const tail = `: a question from the agent is not supported inside a parallel branch — move the node to the trunk, before the fan-out or after the join`
			if err == nil || !strings.Contains(err.Error(), `node "a" in branch `) || !strings.Contains(err.Error(), tail) {
				t.Fatalf("run = %v", err)
			}
			if strings.Contains(err.Error(), secretText) {
				t.Errorf("the failure carries the question: %v", err)
			}
			if got := len(r.provider.Requests()); got != 0 {
				t.Errorf("the answerer was called %d times", got)
			}
			if got := r.interactions(); len(got) != 0 {
				t.Errorf("records = %+v", got)
			}
			if got := len(r.events(store.EventHumanInputRequested, store.EventRunPaused, store.EventInteractionAutoAnswered)); got != 0 {
				t.Errorf("pause or auto-answer events = %d", got)
			}
			var finished string
			for _, ev := range r.events(store.EventNodeFinished) {
				if ev.NodeID == "a" {
					finished, _ = ev.Data["error"].(string)
					if want := `node "a" in branch ` + ev.BranchID + tail; finished != want {
						t.Errorf("node_finished error = %q, want %q", finished, want)
					}
				}
			}
			if finished == "" {
				t.Error("no node_finished error for the asking node")
			}
		})
	}
}

func TestInteractionModel_FallsBackToTheAskingNodesModel(t *testing.T) {
	r := newAnswerRig(t, agentBot([]string{"interaction: llm"}))
	r.Backend.Script = answererstand.AskOnce(question)
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	requests := r.provider.Requests()
	records := r.interactions()
	if len(requests) != 1 || requests[0].Model != "test-model" {
		t.Fatalf("requests = %d %v", len(requests), requests)
	}
	if len(records) != 1 || records[0].AnswererModel != answererstand.ModelSpec {
		t.Errorf("records = %+v", records)
	}
}

func TestInteractionModel_OnAHumanNodeModelComesFirst(t *testing.T) {
	for name, tc := range map[string]struct {
		lines []string
		want  string
	}{
		"model wins":             {[]string{`model: "test/test-model"`, `interaction_model: "test/other"`}, "test-model"},
		"interaction_model only": {[]string{`interaction_model: "test/other"`}, "other"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t, humanNodeBot("llm", tc.lines...))
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			requests := r.provider.Requests()
			if len(requests) != 1 || requests[0].Model != tc.want {
				t.Fatalf("requests = %v, want model %q", requests, tc.want)
			}
			if records := r.interactions(); len(records) != 1 || records[0].AnswererModel != "test/"+tc.want {
				t.Errorf("records = %+v", records)
			}
		})
	}
}

func TestAutoAnswer_WriteFailureFailsTheNodeAfterItsSpendIsBooked(t *testing.T) {
	budget := []string{"budget:", "  max_tokens: 100000"}
	refused := errors.New("disk full")
	refuseRecord := func(s *answererstand.FailingStore) {
		s.Interaction = func(i *store.Interaction) error {
			if i.Kind == store.InteractionKindAutoAnswer {
				return refused
			}
			return nil
		}
	}
	refuseEvent := func(s *answererstand.FailingStore) {
		s.Event = func(ev store.Event) error {
			if ev.Type == store.EventInteractionAutoAnswered {
				return refused
			}
			return nil
		}
	}
	for name, tc := range map[string]struct {
		bot   string
		node  string
		fault func(*answererstand.FailingStore)
	}{
		"agent, record": {agentBot(answeredAgent, budget...), "worker", refuseRecord},
		"agent, event":  {agentBot(answeredAgent, budget...), "worker", refuseEvent},
		"human llm_or_human, record": {
			strings.Replace(humanNodeBot("llm_or_human"), "  entry: start\n", "  budget:\n    max_tokens: 100000\n  entry: start\n", 1), "gate", refuseRecord,
		},
		"human llm, event": {
			strings.Replace(humanNodeBot("llm"), "  entry: start\n", "  budget:\n    max_tokens: 100000\n  entry: start\n", 1), "gate", refuseEvent,
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t, tc.bot)
			if tc.node == "worker" {
				r.Backend.Script = answererstand.AskOnce(question)
			}
			failing := &answererstand.FailingStore{RunStore: r.Store}
			tc.fault(failing)
			r.Store = failing

			err := r.run()
			want := `node "` + tc.node + `" interaction answer was not saved: `
			if err == nil || errors.Is(err, runtime.ErrRunPaused) || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "disk full") {
				t.Fatalf("run = %v, want %q", err, want)
			}
			if got := r.status(); got != store.RunStatusFailedResumable {
				t.Errorf("status = %s", got)
			}
			if got := len(r.events(store.EventRunPaused, store.EventHumanInputRequested)); got != 0 {
				t.Errorf("pause events = %d", got)
			}
			// The node did not continue on an answer without a trace.
			if got := len(r.Backend.Tasks()); got != 1 {
				t.Errorf("backend calls = %d, want 1", got)
			}
			run, loadErr := r.Store.LoadRun(context.Background(), "run")
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			// The answerer's 15 tokens are in the totals a resume starts from.
			if run.Checkpoint == nil || run.Checkpoint.BudgetTokensUsed < 15 {
				t.Errorf("checkpoint = %+v", run.Checkpoint)
			}
		})
	}
}

// cancellingClient stops the run while the answerer's call is in flight.
type cancellingClient struct{ cancel context.CancelFunc }

func (c cancellingClient) StreamResponse(ctx context.Context, _ api.CreateMessageRequest) (<-chan api.StreamEvent, error) {
	c.cancel()
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestAnswerer_CancellationIsNotAnAnswererFailure(t *testing.T) {
	for name, bot := range map[string]string{
		"agent": agentBot(answeredAgent),
		"human": humanNodeBot("llm_or_human"),
	} {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t, bot)
			if name == "agent" {
				r.Backend.Script = answererstand.AskOnce(question)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r.Provider = cancellingClient{cancel}

			err := r.Engine().Run(ctx, "run", nil)
			if err == nil || errors.Is(err, runtime.ErrRunPaused) || strings.Contains(err.Error(), "interaction LLM for node") {
				t.Fatalf("run = %v, want the cancellation", err)
			}
			if got := r.status(); got != store.RunStatusCancelled {
				t.Errorf("status = %s, want cancelled", got)
			}
			if got := len(r.events(store.EventInteractionAutoAnswered)); got != 0 {
				t.Errorf("auto-answer events = %d", got)
			}
		})
	}
}

// muteExecutor hides every optional capability of the executor it wraps.
type muteExecutor struct{ runtime.NodeExecutor }

func TestAgentQuestion_PausesWhenTheExecutorCannotAnswer(t *testing.T) {
	r := newAnswerRig(t, agentBot(answeredAgent))
	r.Backend.Script = answererstand.AskOnce(question)
	err := r.EngineWith(muteExecutor{r.Executor()}).Run(context.Background(), "run", nil)
	if !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want a pause", err)
	}
	if got := len(r.provider.Requests()); got != 0 {
		t.Errorf("model calls = %d", got)
	}
}
