//go:build live

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/store"
)

// TestLive_Feat_AnswererAgent exercises interaction_context: agent with a real
// model, the one thing the fake provider cannot prove: a provider accepts the
// node's conversation handed to the answerer as history (its unanswered
// ask_user dropped), and the reading loop with the structured pass answers from
// a file of the working copy.
//
// Requires: ANTHROPIC_API_KEY (claw, a Haiku model). Expected: ~1-2 min; cost
// up to $0.10 (estimate, unverified). The answerer is bounded by its default
// $0.50 ceiling and the run by its $1.00 budget.
func TestLive_Feat_AnswererAgent(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping live test in short mode")
	}
	loadDotEnv(t)
	requireEnv(t, "ANTHROPIC_API_KEY")

	workspaceDir, err := os.MkdirTemp("", "iterion-feat-answerer-agent-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	seedGitRepo(t, workspaceDir)
	marker := fmt.Sprintf("marker-%d", time.Now().UnixNano())
	if err := os.WriteFile(filepath.Join(workspaceDir, "release-marker.txt"), []byte(marker+"\n"), 0o600); err != nil {
		t.Fatalf("write the marker file: %v", err)
	}

	res := runBotLive(t, liveSpec{
		runIDBase:    "live-feat-answerer-agent",
		botFile:      "feat_answerer_agent.bot",
		workspaceDir: workspaceDir,
		timeout:      8 * time.Minute,
		withWorkDir:  true,
		// The answerer is the subject: the harness's ask_user auto-answer
		// would reply from inside the tool and never reach it.
		executorOpts: []liveExecutorOption{withLiveAskUserPause()},
	})

	if res.run.Status != store.RunStatusFinished {
		t.Fatalf("status = %s (%v), want a run finished without a pause", res.run.Status, res.runErr)
	}
	var answered []*store.Event
	var reads []string
	for _, event := range res.events {
		switch event.Type {
		case store.EventInteractionAutoAnswered:
			answered = append(answered, event)
		case store.EventInteractionContextDegraded, store.EventInteractionLimitExceeded:
			t.Errorf("unexpected %s: %v", event.Type, event.Data)
		case store.EventToolCalled:
			// The answerer's calls are recorded under the node's answerer id.
			tool, _ := event.Data["tool"].(string)
			if event.NodeID == "worker_interaction" && slices.Contains([]string{"read_file", "grep", "glob"}, tool) {
				reads = append(reads, tool)
			}
		}
	}
	if len(answered) == 0 {
		t.Fatal("no question was asked: the node did not call ask_user (this is not an answerer failure)")
	}
	if len(answered) != 1 {
		t.Fatalf("auto-answers = %d, want one", len(answered))
	}
	data := answered[0].Data
	if data["context_level"] != "agent" {
		t.Errorf("context_level = %v, want agent", data["context_level"])
	}
	if text := fmt.Sprint(data["answers"]); !strings.Contains(text, marker) {
		t.Errorf("answers = %v, want the marker %s", data["answers"], marker)
	}
	if len(reads) == 0 {
		t.Error("the answerer made no reading call")
	}
	if cost, _ := data["answer_cost_usd"].(float64); cost <= 0 || cost > 0.5 {
		t.Errorf("answer_cost_usd = %v, want above 0 and within the $0.50 ceiling", data["answer_cost_usd"])
	}
	t.Logf("answered by %v for $%v, reading calls %v", data["answerer_model"], data["answer_cost_usd"], reads)
}
