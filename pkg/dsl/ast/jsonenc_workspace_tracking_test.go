package ast_test

import (
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dsl/ast"
	"github.com/arketov/iterion/pkg/dsl/parser/parsertest"
	"github.com/arketov/iterion/pkg/dsl/unparse"
)

// studioSave is the path a save from the studio takes: the parsed bot goes out
// as JSON, comes back, and is rewritten as `.bot` text.
func studioSave(t *testing.T, lines string) (wire, text string, back *ast.File) {
	t.Helper()
	src := "agent a:\n  model: \"m\"\n\nworkflow w:\n  entry: a\n" + lines + "  a -> done\n"
	pr := parsertest.Parse("p.bot", src)
	if len(pr.Diagnostics) != 0 {
		t.Fatalf("parse: %v", pr.Diagnostics)
	}
	blob, err := ast.MarshalFile(pr.File)
	if err != nil {
		t.Fatal(err)
	}
	back, err = ast.UnmarshalFile(blob)
	if err != nil {
		t.Fatal(err)
	}
	return string(blob), unparse.Unparse(back), back
}

// The wire carries the value in both directions, as written: a field dropped on
// either side would silently switch the captures back on at the next save.
func TestWorkspaceTrackingSurvivesTheStudioSave(t *testing.T) {
	for _, v := range []string{"off", "OFF"} {
		t.Run(v, func(t *testing.T) {
			wire, text, back := studioSave(t, "  workspace_checkpoint: on\n  workspace_tracking: "+v+"\n")
			if !strings.Contains(wire, `"workspace_tracking": "`+v+`"`) {
				t.Errorf("the JSON tree does not carry the value: %s", wire)
			}
			if got := back.Workflows[0].WorkspaceTracking; got != v {
				t.Errorf("decoded WorkspaceTracking = %q, want %q", got, v)
			}
			if want := "  workspace_checkpoint: on\n  workspace_tracking: " + v + "\n"; !strings.Contains(text, want) {
				t.Errorf("the rewritten bot lost the line or its place after workspace_checkpoint:\n%s", text)
			}
		})
	}
}

// A bot that does not set the property is untouched: no key on the wire, no
// line in the rewritten text.
func TestWorkspaceTrackingUnsetLeavesNoTrace(t *testing.T) {
	wire, text, _ := studioSave(t, "")
	if strings.Contains(wire, "workspace_tracking") {
		t.Errorf("the JSON tree of a bot without the property names it: %s", wire)
	}
	if strings.Contains(text, "workspace_tracking") {
		t.Errorf("the rewritten bot gained the property:\n%s", text)
	}
}
