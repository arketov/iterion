package delegate

import (
	"encoding/json"
	"testing"
)

// The answerer's strategy crosses the sandbox with its task: a runner that
// dropped it would run the node's strategy, with its re-requests.
func TestIOTask_CarriesTheSchemaFinalPass(t *testing.T) {
	raw, err := json.Marshal(ToIOTask(Task{NodeID: "n_interaction", SchemaFinalPass: true}))
	if err != nil {
		t.Fatal(err)
	}
	var io IOTask
	if err := json.Unmarshal(raw, &io); err != nil {
		t.Fatal(err)
	}
	if !FromIOTask(io).SchemaFinalPass {
		t.Errorf("lost in the crossing: %s", raw)
	}
}
