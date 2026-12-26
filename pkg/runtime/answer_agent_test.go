package runtime_test

// The answerer at interaction_context agent on claw, through the engine: what
// it reads of the node's conversation, what stays of it, and what the ceilings
// do to its loop.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/internal/answererstand"
	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/claw/pkg/api"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/runtime"
	"github.com/arketov/iterion/pkg/store"
)

var readingAgent = append(slices.Clone(levelAgent), "tools: [read_file]")

// clawNodes runs the asking nodes on claw itself over the rig's provider, so
// that a question carries the conversation claw really held.
func (r *answerRig) clawNodes() {
	models := model.NewRegistry()
	models.Register(r.ProviderName, func(string) (api.APIClient, error) { return r.provider, nil })
	registry := delegate.NewRegistry()
	registry.Register(delegate.BackendClaw, model.NewClawBackend(models, model.EventHooks{}, model.RetryPolicy{MaxAttempts: 1}))
	r.ExecutorOptions = append(r.ExecutorOptions, model.WithBackendRegistry(registry))
}

func (r *answerRig) writeFile(name, content string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.Dir(), name), []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// conversationText is everything the messages of a request say.
func conversationText(req api.CreateMessageRequest) string {
	raw, err := json.Marshal(req.Messages)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func readCall(path string) answererstand.Step {
	return answererstand.Step{Calls: []answererstand.Call{{Name: "read_file", Input: map[string]any{"path": path}}}}
}

// answeredCall is the call whose result the request ends on; zero when it ends
// on a prompt.
func answeredCall(req api.CreateMessageRequest) api.ContentBlock {
	last := req.Messages[len(req.Messages)-1]
	for _, result := range last.Content {
		if result.Type != "tool_result" {
			continue
		}
		for _, m := range req.Messages {
			for _, block := range m.Content {
				if block.Type == "tool_use" && block.ID == result.ToolUseID {
					return block
				}
			}
		}
	}
	return api.ContentBlock{}
}

// clawTalk scripts both sides of claw nodes that ask. A node reads its file
// (<name>.txt, the node's system prompt says "You are <name>."), asks asks
// times, then finishes; an answerer reads answerer.txt, then stops.
type clawTalk struct {
	asks int
	// node and answerer are the requests of each side; first holds the first
	// request of every answer.
	node, answerer, first []api.CreateMessageRequest
}

func (c *clawTalk) loop(_ int, req api.CreateMessageRequest) (answererstand.Step, error) {
	call := answeredCall(req)
	if !slices.ContainsFunc(req.Tools, func(t api.Tool) bool { return t.Name == "ask_user" }) {
		c.answerer = append(c.answerer, req)
		if call.Input["path"] == "answerer.txt" {
			return answererstand.Step{Text: "ANSWERER-TEXT"}, nil
		}
		c.first = append(c.first, req)
		return readCall("answerer.txt"), nil
	}
	c.node = append(c.node, req)
	ask := answererstand.Step{Calls: []answererstand.Call{{Name: "ask_user", Input: map[string]any{"question": "which database?"}}}}
	switch {
	case call.Name == "ask_user":
		asked := strings.Count(conversationText(req), `"name":"ask_user"`)
		if asked < c.asks {
			return ask, nil
		}
		return answererstand.Step{Text: "NODE-DONE"}, nil
	case call.Name == "read_file":
		return ask, nil
	}
	name := "a"
	if strings.Contains(req.System, "You are b.") {
		name = "b"
	}
	return readCall(name + ".txt"), nil
}

const clawTalkBot = `prompt pa:
  You are a.

prompt pb:
  You are b.

prompt usr:
  Work.

agent a:
  backend: claw
  model: "test/test-model"
%s  system: pa
  user: usr

%sworkflow w:
  worktree: none
  sandbox: none
  entry: a
%s`

func talkNode(lines ...string) string {
	var out strings.Builder
	for _, l := range append([]string{"interaction: llm_or_human", `interaction_model: "test/test-model"`,
		"interaction_context: agent", "tools: [read_file]"}, lines...) {
		out.WriteString("  " + l + "\n")
	}
	return out.String()
}

func newTalkRig(t *testing.T, bot string, asks int) (*answerRig, *clawTalk) {
	t.Helper()
	r := newAnswerRig(t, bot)
	r.clawNodes()
	r.writeFile("a.txt", "NODE-RESULT-A")
	r.writeFile("b.txt", "NODE-RESULT-B")
	r.writeFile("answerer.txt", "ANSWERER-RESULT")
	talk := &clawTalk{asks: asks}
	r.provider.Loop = talk.loop
	return r, talk
}

// storedText is every file of the run's directory but the workspace's own.
func storedText(t *testing.T, dir string) string {
	t.Helper()
	var all strings.Builder
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, ".txt") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		all.Write(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return all.String()
}

func TestAnswererAgent_ReadsTheNodesRepliesAndLeavesItsSessionAlone(t *testing.T) {
	for name, lines := range map[string][]string{
		"session: persist":      {"session: persist"},
		"no session of its own": nil,
	} {
		t.Run(name, func(t *testing.T) {
			bot := fmt.Sprintf(clawTalkBot, talkNode(lines...), "", "  a -> done\n")
			r, talk := newTalkRig(t, bot, 1)
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			if len(talk.node) != 3 || len(talk.answerer) != 2 {
				t.Fatalf("node turns = %d, answerer turns = %d", len(talk.node), len(talk.answerer))
			}
			if !strings.Contains(conversationText(talk.first[0]), "NODE-RESULT-A") {
				t.Errorf("the answerer does not see the node's replies:\n%s", conversationText(talk.first[0]))
			}
			if got := len(r.events(store.EventInteractionContextDegraded)); got != 0 {
				t.Errorf("degraded events = %d, want the fork", got)
			}
			// The node continues its own conversation: the prompt, its two
			// calls and their results, one of them the answer.
			resumed := talk.node[2]
			if text := conversationText(resumed); len(resumed.Messages) != 5 || strings.Contains(text, "ANSWERER") ||
				!strings.Contains(text, "answer to ask_user_response") {
				t.Errorf("the node resumed with %d messages:\n%s", len(resumed.Messages), text)
			}
			// Nothing of the answerer's loop is kept: no checkpoint, no packed
			// session, no record.
			stored := storedText(t, r.Dir())
			for _, gone := range []string{"ANSWERER-RESULT", "ANSWERER-TEXT"} {
				if strings.Contains(stored, gone) {
					t.Errorf("the store carries %q", gone)
				}
			}
		})
	}
}

func TestAnswererAgent_EveryAnswerOfAChainStartsFresh(t *testing.T) {
	bot := fmt.Sprintf(clawTalkBot, talkNode("session: persist"), "", "  a -> done\n")
	r, talk := newTalkRig(t, bot, 2)
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	if len(talk.first) != 2 {
		t.Fatalf("answers = %d, want two", len(talk.first))
	}
	second := conversationText(talk.first[1])
	if strings.Contains(second, "ANSWERER") {
		t.Errorf("the second answerer carries the first one's steps:\n%s", second)
	}
	if !strings.Contains(second, "answer to ask_user_response") {
		t.Errorf("the previous exchange is not in the snapshot:\n%s", second)
	}
}

func TestAnswererAgent_SlotsKeepTheirHistoriesApart(t *testing.T) {
	const nodeB = `agent b:
  backend: claw
  model: "test/test-model"
%s  system: pb
  user: usr

`
	for name, tc := range map[string]struct {
		slotB   string
		seesOfA bool
	}{
		"two slots":  {"slot_b", false},
		"one shared": {"slot_a", true},
	} {
		t.Run(name, func(t *testing.T) {
			bot := fmt.Sprintf(clawTalkBot, talkNode("session: persist", "session_slot: slot_a"),
				fmt.Sprintf(nodeB, talkNode("session: persist", "session_slot: "+tc.slotB)), "  a -> b\n  b -> done\n")
			r, talk := newTalkRig(t, bot, 1)
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			if len(talk.first) != 2 {
				t.Fatalf("answers = %d, want one per node", len(talk.first))
			}
			a, b := conversationText(talk.first[0]), conversationText(talk.first[1])
			if !strings.Contains(a, "NODE-RESULT-A") || strings.Contains(a, "NODE-RESULT-B") {
				t.Errorf("answerer of a:\n%s", a)
			}
			if !strings.Contains(b, "NODE-RESULT-B") || strings.Contains(b, "NODE-RESULT-A") != tc.seesOfA {
				t.Errorf("answerer of b (sees a = %v):\n%s", tc.seesOfA, b)
			}
		})
	}
}

func TestAnswererAgent_AQuestionWithoutASnapshotIsAnsweredOnTheDigest(t *testing.T) {
	for name, conversation := range map[string]json.RawMessage{
		"the JSON reply protocol": nil,
		"an unreadable snapshot":  json.RawMessage(`{"messages":1}`),
	} {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t, agentBot(readingAgent))
			r.Backend.Script = askOnceWith(conversation)
			eventsBefore := -1
			var turns []api.CreateMessageRequest
			r.provider.Loop = func(_ int, req api.CreateMessageRequest) (answererstand.Step, error) {
				if eventsBefore < 0 {
					eventsBefore = len(r.events(store.EventInteractionContextDegraded))
				}
				turns = append(turns, req)
				return answererstand.Step{Text: "ready"}, nil
			}
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			if eventsBefore != 1 {
				t.Errorf("degraded events before the first call = %d", eventsBefore)
			}
			if ev := r.one(store.EventInteractionContextDegraded); ev.Data["degraded_reason"] != "no_transcript" || ev.Data["backend"] != "claw" {
				t.Errorf("event = %v", ev.Data)
			}
			if len(turns) != 1 || !slices.Equal(toolNames(turns[0]), []string{"read_file"}) {
				t.Fatalf("turns = %d, want one with the node's reading tool", len(turns))
			}
			message := turns[0].Messages[0].Content[0].Text
			for _, part := range []string{"<node_task>", "<system>\nBe careful.", "<user>\nWork.", unavailableHistory, "which database?"} {
				if !strings.Contains(message, part) {
					t.Errorf("message lacks %q:\n%s", part, message)
				}
			}
			record := r.interactions()[0]
			if record.ContextLevel != "agent" || record.DegradedReason != "no_transcript" || !record.HistoryUnavailable {
				t.Errorf("record = %+v", record)
			}
			r.one(store.EventInteractionAutoAnswered)
		})
	}
}

// A node without a reading tool is answered at its level, by one call on the
// digest of its own conversation: no rung, a warning that says why.
func TestAnswererAgent_ANodeWithoutReadingToolsIsAnsweredWithoutALoop(t *testing.T) {
	for name, lines := range map[string][]string{
		"no tools line":               nil,
		"an empty list":               {"tools: []"},
		"only tools outside the list": {"tools: [workspace_grep]"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t, agentBot(append(slices.Clone(levelAgent), lines...)))
			r.WithHistory()
			r.ExecutorOptions = append(r.ExecutorOptions,
				model.WithLogger(iterlog.NewWithFormat(iterlog.LevelInfo, &r.console, iterlog.FormatJSON)))
			r.Backend.Script = askOnceWith(nodeHistory)
			if err := r.run(); err != nil {
				t.Fatal(err)
			}
			assertNoTools(t, r.provider.Requests())
			if message := r.userMessage(); !strings.Contains(message, "I looked at the schema.") {
				t.Errorf("message:\n%s", message)
			}
			const want = `node "worker": the answerer at interaction_context: agent runs without tools on backend claw: the node has no reading tools`
			warned := r.consoleLines("runs without tools")
			if len(warned) != 1 || !strings.HasPrefix(warned[0], "warn ") || !strings.HasSuffix(warned[0], want) {
				t.Errorf("console = %q, want %q", warned, want)
			}
			if got := len(r.events(store.EventInteractionContextDegraded)); got != 0 {
				t.Errorf("degraded events = %d", got)
			}
			if record := r.interactions()[0]; record.ContextLevel != "agent" || record.DegradedReason != "" {
				t.Errorf("record = %+v", record)
			}
		})
	}
}

func TestAnswererAgent_ParallelBranchesKeepTheirQuestionsApart(t *testing.T) {
	bot := strings.ReplaceAll(answerBranchHumanBot, "  interaction: llm\n", "  interaction: llm\n  interaction_context: agent\n")
	r := newAnswerRig(t, bot)
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	requests := r.provider.Requests()
	if len(requests) != 8 {
		t.Fatalf("provider calls = %d, want a turn and a final pass per answer", len(requests))
	}
	// The system prompt names the branch a request answers for; its messages
	// carry that branch's questions and nothing of the other's.
	for _, req := range requests {
		system := req.System
		for _, block := range req.SystemBlocks {
			system += block.Text
		}
		left := strings.Contains(system, "Decide about left")
		if left == strings.Contains(system, "Decide about right") {
			t.Errorf("a request's system prompt mixes the branches or names none: %q", system)
			continue
		}
		own, other := "right", "left"
		if left {
			own, other = other, own
		}
		if text := conversationText(req); !strings.Contains(text, own) || strings.Contains(text, other) {
			t.Errorf("the messages of the %s branch:\n%s", own, text)
		}
	}
}

// priced is a claw agent whose answerer has a price; each call bills about
// 0.20 USD.
func pricedReader(t *testing.T, lines ...string) *answerRig {
	t.Helper()
	bot := agentBot(append([]string{"interaction: llm_or_human", `interaction_model: "` + pricedAnswerer + `"`,
		"interaction_context: agent", "tools: [read_file]"}, lines...))
	r := newAnswerRig(t, withBudget(bot))
	r.MoreProviders = []string{"anthropic"}
	r.provider.InputTokens = 40_000
	r.Backend.Script = askOnceWith(nodeHistory)
	return r
}

func TestAnswererCeilings_TheLoopStopsAtTheStepThatCrossesTheCost(t *testing.T) {
	r := pricedReader(t)
	r.provider.Loop = func(int, api.CreateMessageRequest) (answererstand.Step, error) { return readCall("a.txt"), nil }
	if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want a pause", err)
	}
	if got := len(r.provider.Requests()); got != 3 {
		t.Errorf("provider calls = %d, want three steps and no more", got)
	}
	ev := r.one(store.EventInteractionLimitExceeded)
	usd, _ := ev.Data["answer_cost_usd"].(float64)
	if ev.Data["limit"] != "interaction_max_cost_usd" || usd < 0.6 || usd > 0.61 {
		t.Errorf("limit event = %v", ev.Data)
	}
	if booked := r.checkpoint().BudgetCostUSD; math.Abs(booked-usd) > 1e-9 {
		t.Errorf("booked %v, the event says %v", booked, usd)
	}
	if got := len(r.events(store.EventInteractionAutoAnswered)); got != 0 {
		t.Errorf("auto-answers = %d", got)
	}
}

func TestAnswererCeilings_TheTimeCeilingStopsTheLoopMidCall(t *testing.T) {
	r := pricedReader(t)
	ts := r.timers()
	calls := 0
	r.provider.Loop = func(int, api.CreateMessageRequest) (answererstand.Step, error) {
		calls++
		if calls == 1 {
			return readCall("a.txt"), nil
		}
		ts.Advance(181 * time.Second)
		return answererstand.Step{}, context.Canceled
	}
	if err := r.run(); !errors.Is(err, runtime.ErrRunPaused) {
		t.Fatalf("run = %v, want a pause", err)
	}
	if got := len(r.provider.Requests()); got != 2 {
		t.Errorf("provider calls = %d, want no step after the aborted one", got)
	}
	ev := r.one(store.EventInteractionLimitExceeded)
	if usd, _ := ev.Data["answer_cost_usd"].(float64); ev.Data["limit"] != "interaction_timeout" || usd < 0.2 || usd > 0.21 {
		t.Errorf("limit event = %v, want the finished step's spend", ev.Data)
	}
}

func TestAnswererSpend_TheBillOfALoopIsTheSumOfItsCalls(t *testing.T) {
	r := pricedReader(t, "interaction_max_cost_usd: 10")
	turns := 0
	r.provider.Loop = func(int, api.CreateMessageRequest) (answererstand.Step, error) {
		turns++
		if turns == 1 {
			return readCall("a.txt"), nil
		}
		return answererstand.Step{Text: "ready"}, nil
	}
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	ev := r.one(store.EventInteractionAutoAnswered)
	if usd, _ := ev.Data["answer_cost_usd"].(float64); usd < 0.6 || usd > 0.61 {
		t.Errorf("answer_cost_usd = %v, want the three calls", ev.Data["answer_cost_usd"])
	}
}

func TestAnswererCeilings_AnUnpricedModelMeetsNoCostCeiling(t *testing.T) {
	r := newAnswerRig(t, agentBot(append(slices.Clone(readingAgent), "interaction_max_cost_usd: 0.01")))
	r.provider.InputTokens = 1_000_000
	r.Backend.Script = askOnceWith(nodeHistory)
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	ev := r.one(store.EventInteractionAutoAnswered)
	if usd, _ := ev.Data["answer_cost_usd"].(float64); usd != 0 {
		t.Errorf("answer_cost_usd = %v for a model without a price", usd)
	}
	if got := len(r.events(store.EventInteractionLimitExceeded)); got != 0 {
		t.Errorf("limit events = %d", got)
	}
}

func TestAnswererAgent_EveryAnswerHasAKeyOfItsOwn(t *testing.T) {
	r := newBackendRig(t, onBackend(agentBot(readingAgent), "custom_harness"), "custom_harness")
	stub := &shippedStub{Backend: r.Backend}
	registry := delegate.NewRegistry()
	registry.Register("custom_harness", stub)
	r.ExecutorOptions = append(r.ExecutorOptions, model.WithBackendRegistry(registry))
	r.EngineOptions = append(r.EngineOptions, runtime.WithAnswererOffered(func(string) bool { return true }))
	r.Backend.Script = func(n int, _ delegate.Task) (delegate.Result, error) {
		result := answererstand.Success()
		if n <= 2 {
			result = answererstand.Ask(question)
		}
		result.BackendName = "custom_harness"
		return result, nil
	}
	if err := r.run(); err != nil {
		t.Fatal(err)
	}
	if len(stub.forked) != 2 || stub.forked[0] == stub.forked[1] || slices.Contains(stub.forked, "worker") || stub.released != 2 {
		t.Errorf("keys = %v, released = %d", stub.forked, stub.released)
	}
}
