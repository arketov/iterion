package ir

import (
	"slices"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dsl/parser"
	"github.com/arketov/iterion/pkg/dsl/parser/parsertest"
)

// trackingBot is a minimal bot with `%s` standing for the lines of the
// workflow block that precede its edge.
const trackingBot = "agent a:\n  model: \"m\"\nworkflow w:\n  entry: a\n%s  a -> done\n"

func trackingSource(lines ...string) string {
	body := ""
	for _, l := range lines {
		body += "  " + l + "\n"
	}
	return strings.Replace(trackingBot, "%s", body, 1)
}

// The engine reads the compiled workflow only, so the value has to reach it,
// written as the author wrote it.
func TestWorkspaceTrackingReachesTheCompiledWorkflow(t *testing.T) {
	for _, v := range []string{"on", "off", "OFF"} {
		t.Run(v, func(t *testing.T) {
			r := compileFile(t, trackingSource("workspace_tracking: "+v))
			expectNoDiag(t, r, DiagInvalidWorkspaceTracking)
			if r.Workflow == nil || r.Workflow.WorkspaceTracking != v {
				t.Fatalf("compiled workflow = %+v, want WorkspaceTracking %q", r.Workflow, v)
			}
		})
	}
}

// A bot without the line carries no value (it inherits) and draws nothing.
func TestWorkspaceTrackingUnsetStaysEmpty(t *testing.T) {
	r := compileFile(t, trackingSource())
	expectNoDiag(t, r, DiagInvalidWorkspaceTracking)
	if r.Workflow == nil || r.Workflow.WorkspaceTracking != "" {
		t.Fatalf("compiled workflow = %+v, want an empty WorkspaceTracking", r.Workflow)
	}
}

func TestWorkspaceTrackingWrittenTwiceTakesTheLastLine(t *testing.T) {
	w := mustCompile(t, trackingSource("workspace_tracking: on", "workspace_tracking: off"))
	if w.WorkspaceTracking != "off" {
		t.Errorf("WorkspaceTracking = %q, want off", w.WorkspaceTracking)
	}
}

// A typo of `off` must not read as "unset", which would leave the captures on.
func TestWorkspaceTrackingRefusesAnotherWord(t *testing.T) {
	const hint = "Use `on` or `off`, or drop the field to inherit `ITERION_WORKSPACE_TRACK` then the default `on`. A typo would otherwise leave the captures on for a bot that meant to switch them off."
	for _, v := range []string{"bogus", "false", "true", "disabled", "Of"} {
		t.Run(v, func(t *testing.T) {
			var got []Diagnostic
			for _, d := range compileFile(t, trackingSource("workspace_tracking: "+v)).Diagnostics {
				if d.Code == DiagInvalidWorkspaceTracking {
					got = append(got, d)
				}
			}
			if len(got) != 1 {
				t.Fatalf("got %d C901, want 1: %v", len(got), got)
			}
			d := got[0]
			if d.Code != "C901" || d.Severity != SeverityError {
				t.Errorf("code %s, severity %v, want the error C901", d.Code, d.Severity)
			}
			want := `workflow "w" has invalid workspace_tracking "` + v + `"; valid values are on, off`
			if d.Message != want {
				t.Errorf("message = %q, want %q", d.Message, want)
			}
			if d.Hint != hint {
				t.Errorf("hint = %q, want %q", d.Hint, hint)
			}
			if d.Property != "workspace_tracking" || d.Line != 5 || d.Column != 3 || d.EndLine != 5 || d.EndColumn != len("  workspace_tracking: ")+len(v)+1 {
				t.Errorf("property %q at %d:%d-%d:%d, want workspace_tracking on line 5, column 3 to past the value", d.Property, d.Line, d.Column, d.EndLine, d.EndColumn)
			}
		})
	}
}

// Anything that is not one word is refused by the parser, read the same way as
// workspace_checkpoint: the same parser codes, and the value check fires for the
// one exactly when it fires for the other (a number or a list leaves a token in
// the recovered tree, which the compiler still judges).
func TestWorkspaceTrackingThatIsNotOneWordIsAParseError(t *testing.T) {
	read := func(t *testing.T, property, v string, valueCheck DiagCode) (codes []parser.DiagCode, judged bool) {
		t.Helper()
		pr := parsertest.Parse("p.bot", trackingSource(property+": "+v))
		refused := false
		for _, d := range pr.Diagnostics {
			codes = append(codes, d.Code)
			refused = refused || d.Severity == parser.SeverityError
		}
		if !refused {
			t.Fatalf("%s: %q parsed without an error: %v", property, v, pr.Diagnostics)
		}
		if pr.File == nil {
			return codes, false
		}
		for _, d := range Compile(pr.File).Diagnostics {
			judged = judged || d.Code == valueCheck
		}
		return codes, judged
	}
	for name, v := range map[string]string{
		"quoted":       `"off"`,
		"number":       "0",
		"empty":        "",
		"list":         "[off]",
		"substitution": "${TRACK}",
	} {
		t.Run(name, func(t *testing.T) {
			codes, judged := read(t, "workspace_tracking", v, DiagInvalidWorkspaceTracking)
			wantCodes, wantJudged := read(t, "workspace_checkpoint", v, DiagInvalidWorkspaceCheckpoint)
			if !slices.Equal(codes, wantCodes) || judged != wantJudged {
				t.Errorf("parser codes %v, C901 %v; workspace_checkpoint reads %q as %v, C139 %v", codes, judged, v, wantCodes, wantJudged)
			}
			// A quoted `"off"` is the right word wrongly written: no C901.
			if name == "quoted" && judged {
				t.Errorf("C901 on a quoted %s", v)
			}
		})
	}
}

// The property is the workflow's alone: a node does not have it.
func TestWorkspaceTrackingIsNotANodeProperty(t *testing.T) {
	for name, src := range map[string]string{
		"agent":  "agent a:\n  model: \"m\"\n  workspace_tracking: off\nworkflow w:\n  entry: a\n  a -> done\n",
		"subbot": "subbot a:\n  source: \"child.bot\"\n  workspace_tracking: off\nworkflow w:\n  entry: a\n  a -> done\n",
	} {
		t.Run(name, func(t *testing.T) {
			pr := parsertest.Parse("p.bot", src)
			for _, d := range pr.Diagnostics {
				if d.Code == parser.DiagUnknownProperty && strings.Contains(d.Message, "workspace_tracking") {
					return
				}
			}
			t.Fatalf("no unknown-property refusal of workspace_tracking: %v", pr.Diagnostics)
		})
	}
}

// The keyword stays a usable name: a node called like the property, and an
// edge that starts from it, inside the workflow block.
func TestWorkspaceTrackingStaysAUsableName(t *testing.T) {
	w := mustCompile(t, `schema io:
  workspace_tracking: string
agent workspace_tracking:
  model: "m"
  output: io
workflow w:
  entry: workspace_tracking
  workspace_tracking: off
  workspace_tracking -> done
`)
	if w.Nodes["workspace_tracking"] == nil {
		t.Fatalf("no node named workspace_tracking: %v", w.Nodes)
	}
	if w.WorkspaceTracking != "off" {
		t.Errorf("WorkspaceTracking = %q, want off", w.WorkspaceTracking)
	}
}
