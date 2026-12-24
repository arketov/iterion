package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/backend/permission"
)

// The verification examples of journal-record.md.
func TestQuestionKey_VerificationExamples(t *testing.T) {
	const first = "436b9717869c1a9d4b0147419537c5f05f188278a2a039a92d087fe6af3c369c"
	for name, tc := range map[string]struct {
		path, branch string
		depth        int
		questions    map[string]any
		want         string
	}{
		"trunk question":                   {"", "", 0, map[string]any{"q1": "Which branch?"}, first},
		"surrounding space and CRLF":       {"", "", 0, map[string]any{"q1": "  Which branch?\r\n"}, first},
		"loops, branch, depth, two orders": {"fix=2;plan=0", "branch_a", 3, map[string]any{"q2": "B", "q1": "A"}, "fa6533d2011f7450de57db4a1d346d94921f86a68c50af58184b559c596eb00b"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := questionKey("run_1", "ask", tc.path, tc.branch, tc.depth, tc.questions)
			if err != nil || got != tc.want {
				t.Errorf("key = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestQuestionKey_EveryComponentDistinguishesTheQuestion(t *testing.T) {
	q := map[string]any{"q1": "A"}
	keys := map[string]string{}
	for name, args := range map[string][]string{
		"base":   {"run", "node", "", ""},
		"run":    {"run2", "node", "", ""},
		"node":   {"run", "node2", "", ""},
		"path":   {"run", "node", "l=1", ""},
		"branch": {"run", "node", "", "b"},
		// Lengths are part of the hashed bytes: moving text between
		// neighbouring components is another question.
		"shifted": {"runn", "ode", "", ""},
	} {
		key, err := questionKey(args[0], args[1], args[2], args[3], 0, q)
		if err != nil {
			t.Fatal(err)
		}
		if other, seen := keys[key]; seen {
			t.Errorf("%s and %s share a key", name, other)
		}
		keys[key] = name
	}
	deeper, err := questionKey("run", "node", "", "", 1, q)
	if _, seen := keys[deeper]; err != nil || seen {
		t.Errorf("the depth does not distinguish the question: %v", err)
	}
}

func TestNormalizeQuestion(t *testing.T) {
	for name, tc := range map[string]struct {
		value any
		want  string
	}{
		"line ends and outer space": {"\u00a0a\r\nb\rc  \n", "a\nb\nc"},
		"inner space and case kept": {"A  b", "A  b"},
		"object keys ordered":       {map[string]any{"b": 1, "a": "<&>"}, `{"a":"<&>","b":1}`},
		"shortest numbers":          {[]any{json.Number("1.50"), json.Number("2e1"), 3.0, json.Number("12345678901234567890")}, `[1.5,20,3,12345678901234567890]`},
		"a fraction no float holds": {json.Number("0.1000000000000000000001"), "0.1000000000000000000001"},
		"nothing":                   {nil, "null"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := normalizeQuestion(tc.value)
			if err != nil || got != tc.want {
				t.Errorf("normalizeQuestion(%v) = %q, %v, want %q", tc.value, got, err, tc.want)
			}
		})
	}
	if _, err := questionKey("run", "node", "", "", 0, map[string]any{"q": func() {}}); err == nil {
		t.Error("a value with no JSON form got a key")
	}
}

func TestBranchQuestion_LeavesPermissionAndAwaitPausesAlone(t *testing.T) {
	asked := func(key string) error {
		return fmt.Errorf("wrapped: %w", &model.ErrNeedsInteraction{NodeID: "a", Questions: map[string]any{key: "secret text"}})
	}
	if refusal, ok := branchQuestion("a", "branch_a", asked(delegate.AskUserQuestionKey)); !ok {
		t.Error("a question of the node was not refused")
	} else {
		const want = `node "a" in branch branch_a: a question from the agent is not supported inside a parallel branch — move the node to the trunk, before the fan-out or after the join`
		var ni *model.ErrNeedsInteraction
		if refusal.Error() != want || !errors.As(refusal, &ni) {
			t.Errorf("refusal = %q, unwraps to the question: %v", refusal, ni != nil)
		}
	}
	for name, err := range map[string]error{
		"permission": asked(permission.InteractionMarkerKey),
		"await":      asked(delegate.AwaitPendingInteractionsKey),
		"other":      errors.New("boom"),
	} {
		if _, ok := branchQuestion("a", "branch_a", err); ok {
			t.Errorf("%s was refused as a question of the node", name)
		}
	}
}

func TestAutoAnsweredLine_LeavesOutWhatTheEventDoesNotSay(t *testing.T) {
	for name, tc := range map[string]struct {
		data map[string]any
		want string
	}{
		"complete": {
			map[string]any{"answerer_model": "p/m", "context_level": "none", "answer_cost_usd": 0.0123},
			"Auto-answered: b/n: answered by model p/m (context none, $0.0123)",
		},
		"empty":         {map[string]any{}, "Auto-answered: b/n: answered"},
		"wrong types":   {map[string]any{"answerer_model": 1, "context_level": "", "answer_cost_usd": "x"}, "Auto-answered: b/n: answered"},
		"no model only": {map[string]any{"context_level": "digest"}, "Auto-answered: b/n: answered (context digest)"},
	} {
		if got := autoAnsweredLine("b/n", tc.data); got != tc.want {
			t.Errorf("%s: line = %q, want %q", name, got, tc.want)
		}
	}
}
