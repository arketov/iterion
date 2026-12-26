package ir

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// answererWorkflow is one node of kind, the given property lines on it and
// on the workflow, and a `system` / `user` pair of declared prompts.
func answererWorkflow(kind, system, user string, nodeLines, workflowLines []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "prompt sys:\n  %s\n\nprompt usr:\n  %s\n\n%s a:\n  model: \"test-model\"\n  system: sys\n  user: usr\n", system, user, kind)
	for _, l := range nodeLines {
		b.WriteString("  " + l + "\n")
	}
	b.WriteString("\nworkflow w:\n")
	for _, l := range workflowLines {
		b.WriteString("  " + l + "\n")
	}
	b.WriteString("  entry: a\n  a -> done\n")
	return b.String()
}

func lines(l ...string) []string { return l }

func diagsWithCode(r *CompileResult, code DiagCode) []Diagnostic {
	var out []Diagnostic
	for _, d := range r.Diagnostics {
		if d.Code == code {
			out = append(out, d)
		}
	}
	return out
}

func TestAnswererSettingsDefaults(t *testing.T) {
	w := mustCompile(t, answererWorkflow("agent", "Help.", "Work.", lines("interaction: llm"), nil))
	want := AnswererSettings{
		Context:             InteractionContextNone,
		MaxDepth:            5,
		MaxCostUSD:          0.50,
		Timeout:             180 * time.Second,
		OnAskChannelMissing: AskChannelFail,
	}
	if got := w.AnswererSettings(w.Nodes["a"]); got != want {
		t.Errorf("settings = %+v, want %+v", got, want)
	}
}

// The node's value, else the workflow's, else the default — presence decides,
// so a written 0 or `none` overrides what the workflow set.
func TestAnswererSettingsNodeOverridesWorkflow(t *testing.T) {
	workflow := lines(
		"interaction_context: agent",
		"interaction_max_depth: 8",
		"interaction_max_cost_usd: 2",
		`interaction_timeout: "90s"`,
		"on_ask_channel_missing: warn",
	)
	fromWorkflow := AnswererSettings{Context: InteractionContextAgent, MaxDepth: 8, MaxCostUSD: 2, Timeout: 90 * time.Second, OnAskChannelMissing: AskChannelWarn}
	cases := []struct {
		name string
		node []string
		want func(AnswererSettings) AnswererSettings
	}{
		{"no node value", nil, func(s AnswererSettings) AnswererSettings { return s }},
		{"context digest", lines("interaction_context: digest"), func(s AnswererSettings) AnswererSettings { s.Context = InteractionContextDigest; return s }},
		{"context none", lines("interaction_context: none"), func(s AnswererSettings) AnswererSettings { s.Context = InteractionContextNone; return s }},
		{"depth 3", lines("interaction_max_depth: 3"), func(s AnswererSettings) AnswererSettings { s.MaxDepth = 3; return s }},
		{"depth 0", lines("interaction_max_depth: 0"), func(s AnswererSettings) AnswererSettings { s.MaxDepth = 0; return s }},
		{"cost 0", lines("interaction_max_cost_usd: 0"), func(s AnswererSettings) AnswererSettings { s.MaxCostUSD = 0; return s }},
		{"timeout 0", lines(`interaction_timeout: "0"`), func(s AnswererSettings) AnswererSettings { s.Timeout = 0; return s }},
		{"channel fail", lines("on_ask_channel_missing: fail"), func(s AnswererSettings) AnswererSettings { s.OnAskChannelMissing = AskChannelFail; return s }},
	}
	for _, c := range cases {
		node := append(lines("interaction: llm"), c.node...)
		w := mustCompile(t, answererWorkflow("agent", "Help.", "Work.", node, workflow))
		if got, want := w.AnswererSettings(w.Nodes["a"]), c.want(fromWorkflow); got != want {
			t.Errorf("%s: settings = %+v, want %+v", c.name, got, want)
		}
	}
}

func TestAnswererSettingsOfAJudgeAndAHumanNode(t *testing.T) {
	w := mustCompile(t, `schema out:
  ok: bool

prompt usr:
  Judge.

judge j:
  model: "test-model"
  user: usr
  interaction: llm
  interaction_context: digest

human h:
  interaction: llm
  model: "test-model"
  output: out
  interaction_context: agent
  interaction_timeout: "2m"

workflow w:
  entry: j
  j -> h
  h -> done
`)
	if got := w.AnswererSettings(w.Nodes["j"]).Context; got != InteractionContextDigest {
		t.Errorf("judge context = %s", got)
	}
	if got := w.AnswererSettings(w.Nodes["h"]); got.Context != InteractionContextAgent || got.Timeout != 2*time.Minute {
		t.Errorf("human settings = %+v", got)
	}
}

// interaction_timeout is a Go duration of zero or more, on the node and on the
// workflow; no ${…} is expanded.
func TestAnswererTimeoutThatIsNoDurationIsC122(t *testing.T) {
	for _, value := range []string{"soon", "-5s", "${T:-3m}"} {
		line := fmt.Sprintf("interaction_timeout: %q", value)
		for scope, src := range map[string]string{
			"node":     answererWorkflow("agent", "Help.", "Work.", lines("interaction: llm", "interaction_context: agent", line), nil),
			"workflow": answererWorkflow("agent", "Help.", "Work.", lines("interaction: llm", "interaction_context: agent"), lines(line)),
		} {
			diags := diagsWithCode(compileFile(t, src), DiagInvalidNodeTimeout)
			if len(diags) != 1 || diags[0].Severity != SeverityError {
				t.Errorf("%s %q: C122 = %v", scope, value, diags)
				continue
			}
			if !strings.Contains(diags[0].Message, "interaction_timeout") || !strings.Contains(diags[0].Message, value) {
				t.Errorf("%s %q: message %q", scope, value, diags[0].Message)
			}
		}
	}
}

func TestPromptNamingAskUserWithoutInteractionIsC365(t *testing.T) {
	cases := []struct {
		name     string
		kind     string
		system   string
		user     string
		node     []string
		workflow []string
		want     int
	}{
		{"user prompt", "agent", "Help.", "Call ask_user when unsure.", nil, nil, 1},
		{"system prompt", "agent", "Call ask_user when unsure.", "Work.", nil, nil, 1},
		{"judge", "judge", "Help.", "Use ask_user.", nil, nil, 1},
		{"both prompts, one warning", "agent", "Use ask_user.", "Use ask_user.", nil, nil, 1},
		{"written none", "agent", "Help.", "Use ask_user.", lines("interaction: none"), nil, 1},
		{"interaction on the node", "agent", "Help.", "Use ask_user.", lines("interaction: llm_or_human"), nil, 0},
		{"interaction on the workflow", "agent", "Help.", "Use ask_user.", nil, lines("interaction: llm_or_human"), 0},
		{"only a reference", "agent", "Help.", "Read {{input.ask_user_note}} and {{outputs.ask_user_helper.x}}.", nil, nil, 0},
	}
	for _, c := range cases {
		r := compileFile(t, answererWorkflow(c.kind, c.system, c.user, c.node, c.workflow))
		diags := diagsWithCode(r, DiagAskUserWithoutInteraction)
		if len(diags) != c.want {
			t.Errorf("%s: C365 = %v, want %d", c.name, diags, c.want)
			continue
		}
		for _, d := range diags {
			if d.Severity != SeverityWarning || d.NodeID != "a" || !strings.Contains(d.Message, "ask_user") {
				t.Errorf("%s: %+v", c.name, d)
			}
		}
		if c.want == 1 {
			for _, d := range r.Diagnostics {
				if d.Severity == SeverityError {
					t.Errorf("%s: compile error %s", c.name, d.Error())
				}
			}
		}
	}
}

// A mention that only a `##` comment of the .bot carries is no instruction to
// the model.
func TestAskUserInACommentDrawsNoC365(t *testing.T) {
	src := "## This bot never calls ask_user.\n" + answererWorkflow("agent", "Help.", "Work.", nil, nil)
	if diags := diagsWithCode(compileFile(t, src), DiagAskUserWithoutInteraction); len(diags) != 0 {
		t.Errorf("C365 = %v", diags)
	}
}

// The mention is read in the prompt as compiled: a file pulled in by
// {{include}} is part of the node's text.
func TestAskUserInAnIncludedFileIsC365(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rules.md"), []byte("Use ask_user before you delete."), 0o600); err != nil {
		t.Fatal(err)
	}
	r := compileAt(t, filepath.Join(dir, "w.bot"), answererWorkflow("agent", `{{include "rules.md"}}`, "Work.", nil, nil))
	if diags := diagsWithCode(r, DiagAskUserWithoutInteraction); len(diags) != 1 {
		t.Errorf("C365 = %v, want one", diags)
	}
}

// Where ask_user is named and interaction is llm on a backend no ask_user
// tool reaches, C271 says it; C365 is about an effective none only.
func TestAskUserOnACLIBackendWithInteractionIsNotC365(t *testing.T) {
	r := compileFile(t, answererWorkflow("agent", "Help.", "Use ask_user.", lines(`backend: "codex"`, "interaction: llm"), nil))
	if diags := diagsWithCode(r, DiagAskUserWithoutInteraction); len(diags) != 0 {
		t.Errorf("C365 = %v", diags)
	}
	if diags := diagsWithCode(r, DiagSyncInteractionInert); len(diags) == 0 {
		t.Errorf("no C271: %v", r.Diagnostics)
	}
}

// answererUnread lists the C366 diagnostics as "node:property" or
// "workflow:property", sorted.
func answererUnreadOf(t *testing.T, r *CompileResult) []string {
	t.Helper()
	var out []string
	for _, d := range diagsWithCode(r, DiagAnswererControlUnread) {
		if d.Severity != SeverityWarning {
			t.Errorf("C366 is not a warning: %s", d.Error())
		}
		scope := d.NodeID
		if scope == "" {
			scope = "workflow"
		}
		property, _, _ := strings.Cut(d.Message[strings.Index(d.Message, "declares ")+len("declares "):], ":")
		out = append(out, scope+":"+property)
	}
	slices.Sort(out)
	return out
}

func TestAnswererControlNothingReadsIsC366(t *testing.T) {
	cases := []struct {
		name     string
		node     []string
		workflow []string
		want     []string
	}{
		{"all read at agent", lines("interaction: llm", "interaction_context: agent", "interaction_max_depth: 1", "interaction_max_cost_usd: 1", `interaction_timeout: "1s"`, "on_ask_channel_missing: warn"), nil, nil},
		{"no interaction", lines("interaction_context: digest"), nil, []string{"a:interaction_context"}},
		{"mode human", lines("interaction: human", "interaction_max_depth: 1", "on_ask_channel_missing: warn"), nil, []string{"a:interaction_max_depth", "a:on_ask_channel_missing"}},
		{"ceilings at digest", lines("interaction: llm", "interaction_context: digest", "interaction_max_cost_usd: 1", `interaction_timeout: "1s"`), nil, []string{"a:interaction_max_cost_usd", "a:interaction_timeout"}},
		{"ceilings at agent from the workflow", lines("interaction: llm", "interaction_max_cost_usd: 1"), lines("interaction_context: agent"), nil},
		{"workflow value with no reader", nil, lines("interaction_max_depth: 2"), []string{"workflow:interaction_max_depth"}},
		{"workflow ceiling with no agent context", lines("interaction: llm"), lines(`interaction_timeout: "1s"`), []string{"workflow:interaction_timeout"}},
		{"workflow value every reader overrides", lines("interaction: llm", "interaction_max_depth: 1"), lines("interaction_max_depth: 2"), []string{"workflow:interaction_max_depth"}},
		{"inherited value on a node that does not read it", nil, lines("interaction_context: digest"), []string{"workflow:interaction_context"}},
	}
	for _, c := range cases {
		r := compileFile(t, answererWorkflow("agent", "Help.", "Work.", c.node, c.workflow))
		if got := answererUnreadOf(t, r); !slices.Equal(got, c.want) {
			t.Errorf("%s: C366 = %v, want %v", c.name, got, c.want)
		}
	}
}

// A human node answers once and has no ask_user channel; a workflow value an
// agent beside it reads draws nothing.
func TestAnswererControlsOnAHumanNode(t *testing.T) {
	src := func(workflow string) string {
		return `schema out:
  ok: bool

prompt usr:
  Work.

agent a:
  model: "test-model"
  user: usr
  interaction: llm

human h:
  interaction: llm
  model: "test-model"
  output: out
  interaction_max_depth: 2
  on_ask_channel_missing: warn

workflow w:
` + workflow + `  entry: a
  a -> h
  h -> done
`
	}
	want := []string{"h:interaction_max_depth", "h:on_ask_channel_missing"}
	if got := answererUnreadOf(t, compileFile(t, src(""))); !slices.Equal(got, want) {
		t.Errorf("C366 = %v, want %v", got, want)
	}
	if got := answererUnreadOf(t, compileFile(t, src("  interaction_max_depth: 3\n"))); !slices.Equal(got, want) {
		t.Errorf("C366 with a workflow value the agent reads = %v, want %v", got, want)
	}
}

// Both new warnings are warnings: the workflow compiles.
func TestAnswererWarningsDoNotFailTheCompile(t *testing.T) {
	w := mustCompile(t, answererWorkflow("agent", "Help.", "Use ask_user.", lines("interaction_max_depth: 0"), nil))
	if w.AnswererSettings(w.Nodes["a"]).MaxDepth != 0 {
		t.Error("the written 0 is not the effective value")
	}
	r := compileFile(t, answererWorkflow("agent", "Help.", "Use ask_user.", lines("interaction_max_depth: 0"), nil))
	if len(diagsWithCode(r, DiagAskUserWithoutInteraction)) != 1 || len(diagsWithCode(r, DiagAnswererControlUnread)) != 1 {
		t.Errorf("diagnostics = %v", r.Diagnostics)
	}
}

// A group member carries the five controls into each instance, a parameter
// substituted before C122 judges it.
func TestGroupExpansionCarriesAnswererControls(t *testing.T) {
	src := func(timeout string) string {
		return `group asker(t):
  agent say:
    model: "test-model"
    interaction: llm
    interaction_context: agent
    interaction_max_depth: 2
    interaction_max_cost_usd: 1
    interaction_timeout: "{{params.t}}"
    on_ask_channel_missing: warn

use asker as first with { t: "` + timeout + `" }

workflow w:
  entry: first.say
  first.say -> done
`
	}
	w := mustCompile(t, src("90s"))
	want := AnswererSettings{Context: InteractionContextAgent, MaxDepth: 2, MaxCostUSD: 1, Timeout: 90 * time.Second, OnAskChannelMissing: AskChannelWarn}
	if got := w.AnswererSettings(w.Nodes["first.say"]); got != want {
		t.Errorf("settings = %+v, want %+v", got, want)
	}
	if diags := diagsWithCode(compileFile(t, src("soon")), DiagInvalidNodeTimeout); len(diags) != 1 || !strings.Contains(diags[0].Message, "soon") {
		t.Errorf("C122 = %v", diags)
	}
}
