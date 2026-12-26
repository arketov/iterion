package permission

import (
	"strings"
	"testing"
)

// A policy that refuses asks keeps deciding as before, never pauses a run, and
// says so to the other side of a boundary it crosses.
func TestPolicy_RefusingAsksKeepsDecisionsAndPausesNothing(t *testing.T) {
	p, err := NewPolicy(ModeAsk, []string{"Read"}, []string{"Grep"}, []string{"Bash"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.CanAsk() || !p.CanAskAbout("grep") || p.AsksRefused() {
		t.Fatalf("before: can ask = %v, about grep = %v", p.CanAsk(), p.CanAskAbout("grep"))
	}
	p.RefuseAsks()
	rebuilt, err := NewPolicyFromConfig(p.Config())
	if err != nil {
		t.Fatal(err)
	}
	for name, policy := range map[string]*Policy{"refusing": p, "rebuilt": rebuilt} {
		if !policy.AsksRefused() || policy.CanAsk() || policy.CanAskAbout("grep") {
			t.Errorf("%s: refused = %v, can ask = %v", name, policy.AsksRefused(), policy.CanAsk())
		}
		for tool, want := range map[string]Decision{"read_file": Allow, "grep": Ask, "bash": Deny} {
			if got, _ := policy.Evaluate(tool, map[string]any{}); got != want {
				t.Errorf("%s: %s = %v, want %v", name, tool, got, want)
			}
		}
	}
	var none *Policy
	none.RefuseAsks()
	if none.AsksRefused() {
		t.Error("no policy refuses nothing")
	}
}

func TestAnswererAskMessage_NamesTheRuleAndThatNobodyIsAsked(t *testing.T) {
	for rule, want := range map[string]string{"Grep": "ask rule: Grep", "": "cannot pause the run"} {
		got := AnswererAskMessage("grep", map[string]any{"pattern": "x"}, rule)
		if !strings.HasPrefix(got, "Permission denied") || !strings.Contains(got, want) {
			t.Errorf("rule %q: %q", rule, got)
		}
	}
}
