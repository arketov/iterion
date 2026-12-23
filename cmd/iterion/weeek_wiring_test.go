package main

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Point 4 of the points of connection of the WEEEK sync ("Что подключается в
// общем коде"): the Mongo store of the bindings is built with the cloud stores,
// its schema is created before the port opens, and the server receives it in
// the one field of its configuration. Rollout check Пв1 is split by what each
// part can run: the creation of the collection and its index, the second start
// that is harmless and the absorbed conflict of an index with the same name run
// on a real Mongo in pkg/weeek/binding (the job mongo-conformance); the two
// pieces of this file are the wiring that Mongo does not need.

var (
	weeekSchemaEntry = regexp.MustCompile(`\{"weeek_board_bindings",\s*s\.weeekBindings\.EnsureSchema\}`)
	weeekConfigField = regexp.MustCompile(`WeeekBindings:\s+stores\.weeekBindings,`)
)

// The schema of the collection is in the table the cloud start walks, and the
// store reaches the server configuration. Mutation: either line removed → the
// matching expression below finds nothing and the test is red.
func TestCloudStores_WeeekBindingsAreInTheSchemaTableAndTheServerConfig(t *testing.T) {
	raw, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatalf("read server.go: %v", err)
	}
	src := string(raw)
	if !weeekSchemaEntry.MatchString(src) {
		t.Fatal("the schema of the WEEEK bindings is not in the table of schemas created before the port opens")
	}
	if !weeekConfigField.MatchString(src) {
		t.Fatal("the store of the WEEEK bindings does not reach the server configuration")
	}
	if !strings.Contains(src, "weekbinding.NewMongoStore(st.DB())") {
		t.Fatal("the Mongo store of the bindings is not built with the cloud stores")
	}

	// Negative control: the same expressions on the text with the lines gone
	// find nothing, so the test above can go red.
	cut := weeekSchemaEntry.ReplaceAllString(src, "")
	cut = weeekConfigField.ReplaceAllString(cut, "")
	if weeekSchemaEntry.MatchString(cut) || weeekConfigField.MatchString(cut) {
		t.Fatal("the expressions of the test do not depend on the lines they guard")
	}
}

// A schema that cannot be created stops the start, naming the schema, and the
// schemas after it are not touched ("ошибка создания схемы прерывает старт").
func TestRunSchemaEnsurers_AFailureOfTheWeeekSchemaStopsTheStartAndNamesIt(t *testing.T) {
	var ran []string
	step := func(name string, err error) schemaEnsurer {
		return schemaEnsurer{label: name, fn: func(context.Context) error { ran = append(ran, name); return err }}
	}
	boom := errors.New("boom")
	err := runSchemaEnsurers(context.Background(), []schemaEnsurer{
		step("forge_board_bindings", nil),
		step("weeek_board_bindings", boom),
		step("forge_provision_approvals", nil),
	})
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "server: ensure weeek_board_bindings schema") {
		t.Fatalf("error = %v, want the failure named by its schema", err)
	}
	if strings.Join(ran, ",") != "forge_board_bindings,weeek_board_bindings" {
		t.Fatalf("ran %v: the start must stop at the first failure", ran)
	}
}
