package runtime_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
)

var digestAgent = append(slices.Clone(answeredAgent), "interaction_context: digest")

// digestRig is an answerRig whose claw backend reads the question's
// conversation, with the window the test sets and the instruction renderings
// counted.
type digestRig struct {
	*answerRig
	history *answererstand.HistoryBackend
	window  int
	renders atomic.Int32
}

func newDigestRig(t *testing.T, bot string) *digestRig {
	t.Helper()
	r := &digestRig{answerRig: newAnswerRig(t, bot), window: 200_000}
	r.history = r.WithHistory()
	r.ExecutorOptions = append(r.ExecutorOptions, model.WithAnswererModelWindow(func(string) int { return r.window }))
	r.EngineOptions = append(r.EngineOptions, runtime.WithHumanInstructionsObserver(func() { r.renders.Add(1) }))
	return r
}

// askOnceWith asks question from conversation on the first execution.
func askOnceWith(conversation json.RawMessage) func(int, delegate.Task) (delegate.Result, error) {
	return func(n int, _ delegate.Task) (delegate.Result, error) {
		if n == 1 {
			return answererstand.AskWith(question, conversation), nil
		}
		return answererstand.Success(), nil
	}
}

// answererMessages are the user messages the answerer's model was sent.
func (r *digestRig) answererMessages() []string {
	r.t.Helper()
	var out []string
	for _, req := range r.provider.Requests() {
		if len(req.Messages) != 1 || len(req.Messages[0].Content) != 1 {
			r.t.Fatalf("messages = %+v", req.Messages)
		}
		out = append(out, req.Messages[0].Content[0].Text)
	}
	return out
}

func (r *digestRig) oneMessage() string {
	r.t.Helper()
	messages := r.answererMessages()
	if len(messages) != 1 {
		r.t.Fatalf("provider calls = %d, want one", len(messages))
	}
	return messages[0]
}

var nodeHistory = answererstand.Conversation(
	answererstand.Said("user", "Work."),
	answererstand.Said("assistant", "I looked at the schema."),
)

func TestDigest_AgentAnswerReadsTheNodesTaskAndHistory(t *testing.T) {
	// The node declares no `session: persist`: the history is the question's
	// own snapshot.
	r := newDigestRig(t, agentBot(digestAgent))
	r.Backend.Script = askOnceWith(nodeHistory)
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	message := r.oneMessage()
	want := "<node_task>\n<system>\nBe careful.\n</system>\n<user>\nWork.\n</user>\n</node_task>\n" +
		"<node_history>\n[user]\nWork.\n\n[assistant]\nI looked at the schema.\n</node_history>\n" +
		"<questions>\n{\"_ask_user_question\":\"which database?\"}\n</questions>"
	if message != want {
		t.Errorf("message:\n%q\nwant:\n%q", message, want)
	}
	if task := r.Backend.Tasks()[0]; !strings.Contains(message, "<system>\n"+task.SystemPrompt) || !strings.Contains(message, "<user>\n"+task.UserPrompt) {
		t.Errorf("the task differs from what the node received: %q / %q", task.SystemPrompt, task.UserPrompt)
	}
	record := r.interactions()[0]
	if record.ContextLevel != "digest" || record.HistoryTruncated || record.HistoryUnavailable || record.DegradedReason != "" {
		t.Errorf("record = %+v", record)
	}
	ev := r.events(store.EventInteractionAutoAnswered)[0]
	if _, ok := ev.Data["history_truncated"]; ok {
		t.Errorf("event = %v", ev.Data)
	}
	// Neither the task nor the history is journalled.
	journal, err := json.Marshal([]any{record, ev.Data})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"Be careful.", "I looked at the schema."} {
		if strings.Contains(string(journal), text) {
			t.Errorf("the journal carries %q:\n%s", text, journal)
		}
	}
}

func TestDigest_TruncatedHistoryIsMarkedOnTheRecordAndTheEvent(t *testing.T) {
	r := newDigestRig(t, agentBot(digestAgent))
	r.window = 8192 + 1_000
	r.Backend.Script = askOnceWith(answererstand.Conversation(
		answererstand.Said("assistant", strings.Repeat("early ", 2_000)),
		answererstand.Said("assistant", "the latest turn"),
	))
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	if message := r.oneMessage(); !strings.Contains(message, `<node_history omitted_messages="1">`) ||
		!strings.Contains(message, "the latest turn") || strings.Contains(message, "early ") {
		t.Errorf("message:\n%.600s", message)
	}
	record := r.interactions()[0]
	if !record.HistoryTruncated || record.HistoryUnavailable {
		t.Errorf("record = %+v", record)
	}
	// The event alone says what was answered, by whom, at what cost and on
	// what context.
	ev := r.events(store.EventInteractionAutoAnswered)[0]
	if ev.Data["history_truncated"] != true || ev.Data["context_level"] != "digest" || ev.NodeID != "worker" {
		t.Errorf("event = %s %v", ev.NodeID, ev.Data)
	}
	if _, ok := ev.Data["history_unavailable"]; ok {
		t.Errorf("both marks on the event: %v", ev.Data)
	}
	for _, key := range []string{"questions", "answers", "answerer_model", "answer_cost_usd"} {
		if _, ok := ev.Data[key]; !ok {
			t.Errorf("the event lacks %q: %v", key, ev.Data)
		}
	}
}

func TestDigest_QuestionWithoutASnapshotIsMarkedUnavailable(t *testing.T) {
	// A question of the fallback protocol carries no conversation.
	r := newDigestRig(t, agentBot(digestAgent))
	r.Backend.Script = answererstand.AskOnce(question)
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	if message := r.oneMessage(); !strings.Contains(message, "<node_task>") || !strings.Contains(message, `<node_history unavailable="true"/>`) {
		t.Errorf("message:\n%s", message)
	}
	record := r.interactions()[0]
	ev := r.events(store.EventInteractionAutoAnswered)[0]
	if !record.HistoryUnavailable || record.HistoryTruncated || ev.Data["history_unavailable"] != true {
		t.Errorf("record = %+v, event = %v", record, ev.Data)
	}
}

func TestDigest_HandOverKeepsTheHistoryMarkOnThePause(t *testing.T) {
	r := newDigestRig(t, agentBot(digestAgent))
	r.Backend.Script = answererstand.AskOnce(question)
	r.provider.Reply = needsHuman
	if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want a pause", err)
	}
	records := r.interactions()
	if len(records) != 1 || !records[0].HistoryUnavailable || records[0].ContextLevel != "digest" {
		t.Fatalf("records = %+v", records)
	}
	ev := r.events(store.EventHumanInputRequested)[0]
	if ev.Data["history_unavailable"] != true || ev.Data["context_level"] != "digest" {
		t.Errorf("event = %v", ev.Data)
	}
}

func needsHuman(_ int, fields map[string]string) (map[string]any, error) {
	reply := answererstand.DefaultReply(fields)
	reply["needs_human_input"] = true
	return reply, nil
}

func TestDigest_SecondQuestionShowsTheRerunsTaskWithoutTheReminder(t *testing.T) {
	r := newDigestRig(t, agentBot(digestAgent))
	r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
		if n <= 2 {
			return answererstand.AskWith(question, nodeHistory), nil
		}
		return answererstand.Success(), nil
	}
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	messages := r.answererMessages()
	if len(messages) != 2 {
		t.Fatalf("provider calls = %d, want one per question", len(messages))
	}
	// The re-run's prompt starts with the engine's reminder, which is not the
	// node's task.
	if rerun := r.Backend.Tasks()[1].UserPrompt; !strings.Contains(rerun, "[PRIOR INTERACTION]") {
		t.Fatalf("the re-run's prompt has no reminder: %q", rerun)
	}
	if !strings.Contains(messages[1], "<user>\nWork.\n</user>") || strings.Contains(messages[1], "PRIOR INTERACTION") {
		t.Errorf("message:\n%s", messages[1])
	}
}

const digestNoUserBot = `prompt sys:
  Be careful.

agent start:
  backend: claw
  model: "test/test-model"
  system: sys
  user: sys

agent worker:
  backend: claw
  model: "test/test-model"
  interaction: llm
  interaction_model: "test/test-model"
  interaction_context: digest
  system: sys

workflow w:
  worktree: none
  sandbox: none
  entry: start
  start -> worker with { ticket: "T-1" }
  worker -> done
`

func TestDigest_NodeWithoutAUserPromptShowsItsSerializedInput(t *testing.T) {
	r := newDigestRig(t, digestNoUserBot)
	r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
		if n == 2 {
			return answererstand.Ask(question), nil
		}
		return answererstand.Success(), nil
	}
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	if message := r.oneMessage(); !strings.Contains(message, "<user>\n{\"ticket\":\"T-1\"}\n</user>") {
		t.Errorf("message:\n%s", message)
	}
}

const digestHumanBot = `schema verdict:
  decision: string
  ok: bool

prompt hsys:
  Decide.

prompt hins:
  Approve {{input.release}}. Missing: "{{input.absent}}".

prompt usr:
  Work.

agent start:
  backend: claw
  model: "test/test-model"
  system: usr
  user: usr

human gate:
  interaction: %s
  interaction_context: %s
  model: "test/test-model"
  system: hsys
  instructions: hins
  output: verdict

workflow w:
  worktree: none
  sandbox: none
  entry: start
  start -> gate with { release: "1.4.0" }
  gate -> done
`

const renderedInstructions = `Approve 1.4.0. Missing: "".`

func TestDigest_HumanNodeInstructionsAreRenderedOncePerVisit(t *testing.T) {
	for _, mode := range []string{"llm", "llm_or_human"} {
		t.Run(mode, func(t *testing.T) {
			r := newDigestRig(t, fmt.Sprintf(digestHumanBot, mode, "digest"))
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			want := "<node_task>\n<instructions>\n" + renderedInstructions + "\n</instructions>\n</node_task>\n" +
				"<questions>\n{\"release\":\"1.4.0\"}\n</questions>"
			if message := r.oneMessage(); message != want {
				t.Errorf("message:\n%q\nwant:\n%q", message, want)
			}
			if n := r.renders.Load(); n != 1 {
				t.Errorf("instructions rendered %d times, want once", n)
			}
			record := r.interactions()[0]
			if record.ContextLevel != "digest" || record.HistoryTruncated || record.HistoryUnavailable || r.history.Reads() != 0 {
				t.Errorf("record = %+v, history reads %d", record, r.history.Reads())
			}
		})
	}
}

func TestDigest_HandedOverHumanNodeShowsThePersonTheSameInstructions(t *testing.T) {
	for name, reply := range map[string]func(int, map[string]string) (map[string]any, error){
		"the answerer hands over": needsHuman,
		"the answerer fails": func(int, map[string]string) (map[string]any, error) {
			return nil, errors.New("refused")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newDigestRig(t, fmt.Sprintf(digestHumanBot, "llm_or_human", "digest"))
			r.provider.Reply = reply
			if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
				t.Fatalf("run = %v, want a pause", err)
			}
			ev := r.events(store.EventHumanInputRequested)[0]
			if ev.Data["instructions"] != renderedInstructions || !strings.Contains(r.answererMessages()[0], renderedInstructions) {
				t.Errorf("pause = %v, message = %q", ev.Data["instructions"], r.answererMessages()[0])
			}
			if n := r.renders.Load(); n != 1 {
				t.Errorf("instructions rendered %d times, want once", n)
			}
			record := r.interactions()[0]
			if record.ContextLevel != "digest" || record.HistoryTruncated || record.HistoryUnavailable {
				t.Errorf("record = %+v", record)
			}
		})
	}
}

func TestDigest_LevelNoneTouchesNothingOfTheDigest(t *testing.T) {
	bots := map[string]string{
		"agent": agentBot(append(slices.Clone(answeredAgent), "interaction_context: none")),
		"human": fmt.Sprintf(digestHumanBot, "llm", "none"),
	}
	for name, bot := range bots {
		t.Run(name, func(t *testing.T) {
			r := newDigestRig(t, bot)
			r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
				if name == "agent" && n == 1 {
					return answererstand.AskWith(question, nodeHistory), nil
				}
				return answererstand.Success(), nil
			}
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			if message := r.oneMessage(); strings.Contains(message, "<") {
				t.Errorf("message:\n%s", message)
			}
			if r.history.Reads() != 0 || r.renders.Load() != 0 {
				t.Errorf("history reads = %d, instruction renderings = %d", r.history.Reads(), r.renders.Load())
			}
			if got := len(r.events(store.EventInteractionContextDegraded)); got != 0 {
				t.Errorf("degradation events = %d", got)
			}
			ev := r.events(store.EventInteractionAutoAnswered)[0]
			record := r.interactions()[0]
			if ev.Data["history_truncated"] != nil || ev.Data["history_unavailable"] != nil || record.HistoryTruncated || record.HistoryUnavailable {
				t.Errorf("marks at none: event = %v, record = %+v", ev.Data, record)
			}
		})
	}
}

func TestDigest_HumanNodesInParallelBranchesReadTheirOwnInput(t *testing.T) {
	bot := strings.ReplaceAll(answerBranchHumanBot, "  interaction: llm\n", "  interaction: llm\n  interaction_context: digest\n  instructions: hsys\n")
	r := newDigestRig(t, bot)
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	// Each human node is visited twice: its reply is not ok the first time.
	seen := map[string]int{}
	for _, req := range r.provider.Requests() {
		message := requestText(t, req)
		for _, input := range []string{"left", "right", "left again", "right again"} {
			if strings.HasSuffix(message, "<questions>\n{\"ctx\":\""+input+"\"}\n</questions>") {
				seen[input]++
				if !strings.Contains(message, "<instructions>\nDecide about "+input+".\n</instructions>") {
					t.Errorf("the request of %q carries another node's instructions:\n%s", input, message)
				}
			}
		}
	}
	if len(seen) != 4 || len(r.provider.Requests()) != 4 {
		t.Errorf("requests per input = %v of %d", seen, len(r.provider.Requests()))
	}
	if n := r.renders.Load(); n != 4 {
		t.Errorf("instructions rendered %d times, want once per visit", n)
	}
}

func requestText(t *testing.T, req api.CreateMessageRequest) string {
	t.Helper()
	if len(req.Messages) != 1 || len(req.Messages[0].Content) != 1 {
		t.Fatalf("messages = %+v", req.Messages)
	}
	return req.Messages[0].Content[0].Text
}
