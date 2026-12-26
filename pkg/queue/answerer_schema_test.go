package queue

import "testing"

// The answerer's controls ride the compiled IR, which a runner decodes
// dropping what it does not know, so the emitted version rose past 35 while
// the minimum stayed: a new consumer reads a message queued before the bump
// and one emitted after it, and a consumer of the previous window [27, 35]
// refuses the new one instead of running it without the controls.
func TestAnswererControlsSchemaBumpWindow(t *testing.T) {
	const previous, previousMin = 35, 27
	if SchemaVersion <= previous {
		t.Fatalf("the producer emits v%d: a v%d runner accepts it and drops the answerer's controls", SchemaVersion, previous)
	}
	if MinSchemaVersion != previousMin {
		t.Errorf("MinSchemaVersion = %d, want %d: the bump is runner-first only while the minimum holds", MinSchemaVersion, previousMin)
	}
	for _, v := range []int{previous, SchemaVersion} {
		msg := &RunMessage{V: v, RunID: "r1", WorkflowName: "wf", IRCompiled: []byte("{}")}
		if err := msg.Validate(); err != nil {
			t.Errorf("a v%d message is refused: %v", v, err)
		}
	}
}
