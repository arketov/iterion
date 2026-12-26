package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/store"
)

// The server half of the shared action cases
// (docs/features/board-panel-run-actions/action-cases.md): the data file is
// also read by the studio, which checks `buttons` against `card`.
const boardActionCasesFile = "testdata/board_action_cases.json"

type boardActionCase struct {
	ID     string `json:"id"`
	HasBot bool   `json:"has_bot"`
	Task   struct {
		State     string   `json:"state"`
		LastRunID string   `json:"last_run_id"`
		History   []string `json:"history"`
		GaveUp    *struct {
			RunID  string `json:"run_id"`
			Launch bool   `json:"launch"`
		} `json:"gave_up"`
	} `json:"task"`
	Runs         []boardActionRun `json:"runs"`
	Card         map[string]any   `json:"card"`
	CurrentRunID string           `json:"current_run_id"`
	Buttons      []string         `json:"buttons"`
}

type boardActionRun struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	BotID         string `json:"bot_id"`
	Parent        string `json:"parent"`
	PauseNode     string `json:"pause_node"`
	InteractionID string `json:"interaction_id"`
	Pausable      bool   `json:"pausable"`
	AfterPointer  bool   `json:"after_pointer"`
}

func loadBoardActionCases(t *testing.T) []boardActionCase {
	t.Helper()
	raw, err := os.ReadFile(boardActionCasesFile)
	if err != nil {
		t.Fatalf("read the shared cases: %v", err)
	}
	var file struct {
		Description string            `json:"description"`
		Cases       []json.RawMessage `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("decode the shared cases: %v", err)
	}
	cases := make([]boardActionCase, len(file.Cases))
	for i, rawCase := range file.Cases {
		// A misspelled key would silently drop a case's precondition.
		decoder := json.NewDecoder(bytes.NewReader(rawCase))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&cases[i]); err != nil {
			t.Fatalf("decode case %s: %v", rawCase, err)
		}
	}
	return cases
}

// seedBoardActionCase builds a case's task and runs, and returns the task id.
func seedBoardActionCase(t *testing.T, env *pipelineBoardTestEnv, c boardActionCase) string {
	t.Helper()
	issueID, _ := c.Card["issue_id"].(string)
	bot := ""
	if c.HasBot {
		bot = "task-bot"
	}
	if _, err := env.board.Create(native.Issue{ID: issueID, Title: c.ID, State: c.Task.State, Bot: bot}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	seed := func(run boardActionRun) {
		env.seedRun(t, run.ID, "review", store.RunStatus(run.Status), func(r *store.Run) {
			r.FilePath = env.botPath
			r.BotID = run.BotID
			r.ParentRunID = run.Parent
			r.Source = &store.RunSource{IssueID: issueID}
			if run.PauseNode != "" {
				r.Checkpoint = &store.Checkpoint{NodeID: run.PauseNode, InteractionID: run.InteractionID}
			}
			if run.AfterPointer {
				r.CreatedAt = time.Now().UTC().Add(time.Minute)
			}
		})
		if run.Pausable {
			release, err := env.server.runs.RegisterHandleForTest(run.ID)
			if err != nil {
				t.Fatalf("RegisterHandleForTest(%s): %v", run.ID, err)
			}
			t.Cleanup(release)
		}
	}
	for _, run := range c.Runs {
		if !run.AfterPointer {
			seed(run)
		}
	}
	setPointer := func(runID string) {
		if err := env.board.SetLastRun(issueID, runID, ""); err != nil {
			t.Fatalf("SetLastRun(%q): %v", runID, err)
		}
	}
	for _, runID := range c.Task.History {
		setPointer(runID)
	}
	setPointer(c.Task.LastRunID)
	if g := c.Task.GaveUp; g != nil {
		stamp := &native.GiveUp{State: c.Task.State, RunID: g.RunID, Launch: g.Launch, Attempts: 8, Reason: "attempts exhausted", At: time.Now().UTC()}
		if err := env.board.SetGaveUp(issueID, stamp); err != nil {
			t.Fatalf("SetGaveUp: %v", err)
		}
	}
	for _, run := range c.Runs {
		if run.AfterPointer {
			seed(run)
		}
	}
	return issueID
}

// boardCardAsTaskCard cuts a /pipelines card down to the fields the task card
// route carries, as decoded JSON.
func boardCardAsTaskCard(t *testing.T, card PipelineBoardCard) map[string]any {
	t.Helper()
	raw, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	var full map[string]any
	if err := json.Unmarshal(raw, &full); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	fields := reflect.TypeOf(PipelineTaskCard{})
	for i := range fields.NumField() {
		key, _, _ := strings.Cut(fields.Field(i).Tag.Get("json"), ",")
		if value, ok := full[key]; ok {
			out[key] = value
		}
	}
	if reviews, ok := out["pending_reviews"].([]any); ok {
		for i, entry := range reviews {
			review := entry.(map[string]any)
			named := map[string]any{}
			for _, key := range []string{"run_id", "node_id", "interaction_id"} {
				if value, ok := review[key]; ok {
					named[key] = value
				}
			}
			reviews[i] = named
		}
	}
	return out
}

func TestPipelineTaskCardAnswersTheSharedActionCases(t *testing.T) {
	cases := loadBoardActionCases(t)
	if len(cases) != 50 {
		t.Fatalf("the shared file holds %d cases, action-cases.md lists 50", len(cases))
	}
	for i, c := range cases {
		if want := fmt.Sprintf("A-%02d", i+1); c.ID != want {
			t.Fatalf("case %d is %s, want %s", i, c.ID, want)
		}
		t.Run(c.ID, func(t *testing.T) {
			env := newPipelineBoardTestEnv(t)
			issueID := seedBoardActionCase(t, env, c)

			status, body := getTaskCard(t, env, issueID)
			if status != 200 {
				t.Fatalf("status = %d, body = %v", status, body)
			}
			if !reflect.DeepEqual(body["card"], c.Card) {
				t.Errorf("card =\n  %s\nwant\n  %s", compactJSON(body["card"]), compactJSON(c.Card))
			}
			if body["current_run_id"] != c.CurrentRunID {
				t.Errorf("current_run_id = %#v, want %q", body["current_run_id"], c.CurrentRunID)
			}

			// With a bot and a pointer the board shows the same card.
			if !c.HasBot || c.Task.LastRunID == "" {
				return
			}
			var shown []PipelineBoardCard
			for _, card := range env.projection(t).Cards {
				if card.IssueID == issueID {
					shown = append(shown, card)
				}
			}
			if len(shown) != 1 {
				t.Fatalf("the board shows %d cards for the task, want 1", len(shown))
			}
			if board := boardCardAsTaskCard(t, shown[0]); !reflect.DeepEqual(body["card"], board) {
				t.Errorf("card =\n  %s\nthe board's\n  %s", compactJSON(body["card"]), compactJSON(board))
			}
		})
	}
}

func compactJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return string(raw)
}
