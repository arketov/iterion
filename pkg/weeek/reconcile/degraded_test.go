package reconcile

import (
	"reflect"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// Layer М of the degradation by names (project-snapshot spec, "Строки правил и
// карты") and of the assignee filter.

func nativeBoard(states ...string) *native.Board {
	b := &native.Board{}
	for _, s := range states {
		b.States = append(b.States, native.State{Name: s})
	}
	return b
}

// A row is degraded when its column is on no board or its state is not on the
// native board; lacking both it is `column_missing`. What is counted depends on
// the list and the reason.
func TestDegradedRows_ReasonsAffectedAndOrder(t *testing.T) {
	sv := surveyProject([]client.BoardSnapshot{
		boardRead(mBoard1, "one", []client.Column{column(11, "Todo"), column(12, "Doing")},
			onColumn(1, 12), onColumn(2, 12), onColumn(3, 11)),
	})
	linked := map[int64]*native.Issue{}
	for _, task := range []int64{1, 2, 3} {
		c := linkedCard(task, mBoard1)
		c.State = "blocked"
		linked[task] = c
	}
	since := t0.Add(time.Hour)
	got := degradedRows(degradedInput{
		rules:     append(rules("Gone", "inbox", "Todo", "ghost"), rules("Doing", "inbox")...),
		statusMap: []binding.StatusRow{{State: "blocked", ColumnName: "Parked"}, {State: "ghost", ColumnName: "Doing"}, {State: "ghost2", ColumnName: "Nowhere"}},
		union:     UnionColumns(sv.snapshots()),
		board:     nativeBoard("inbox", "blocked"),
		sv:        sv,
		waiting:   map[int]int{1: 4},
		linked:    linked,
		since:     since,
	})
	want := []binding.DegradedRow{
		{List: binding.ListImportRules, State: "inbox", ColumnName: "Gone", Reason: binding.DegradedColumnMissing, Since: since},
		{List: binding.ListImportRules, State: "ghost", ColumnName: "Todo", Reason: binding.DegradedStateMissing, Affected: 4, Since: since},
		{List: binding.ListStatusMap, State: "blocked", ColumnName: "Parked", Reason: binding.DegradedColumnMissing, Affected: 3, Since: since},
		{List: binding.ListStatusMap, State: "ghost", ColumnName: "Doing", Reason: binding.DegradedStateMissing, Affected: 2, Since: since},
		{List: binding.ListStatusMap, State: "ghost2", ColumnName: "Nowhere", Reason: binding.DegradedColumnMissing, Since: since},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows:\n%+v\nwant:\n%+v", got, want)
	}
}

// The moment a row was first noticed is kept while it degrades for the same
// reason; a new reason, and a row that stopped and came back, start anew.
func TestDegradedRows_SinceIsKeptWhileTheReasonStays(t *testing.T) {
	sv := surveyProject([]client.BoardSnapshot{boardRead(mBoard1, "one", []client.Column{column(11, "Todo")})})
	earlier, now := t0, t0.Add(time.Hour)
	in := degradedInput{
		rules: rules("gone ", "inbox", "Todo", "ghost"),
		union: UnionColumns(sv.snapshots()), board: nativeBoard("inbox"), sv: sv, since: now,
		prior: &binding.Degraded{Rows: []binding.DegradedRow{
			{List: binding.ListImportRules, State: "inbox", ColumnName: "Gone", Reason: binding.DegradedColumnMissing, Since: earlier},
			{List: binding.ListImportRules, State: "ghost", ColumnName: "Todo", Reason: binding.DegradedColumnMissing, Since: earlier},
		}},
	}
	got := degradedRows(in)
	if len(got) != 2 || !got[0].Since.Equal(earlier) || !got[1].Since.Equal(now) {
		t.Fatalf("rows = %+v", got)
	}
}

// ФТ-3.2 to ФТ-3.4, ФТ-20.2: at least one chosen assignee; an empty choice
// keeps every task out; with the filter off the assignees take no part.
func TestPassesFilter_TheTableOfTheAssigneeFilter(t *testing.T) {
	a := []binding.Member{{ID: "a"}}
	known := func(ids ...string) client.Task { return client.Task{AssigneesKnown: true, Assignees: ids} }
	for _, c := range []struct {
		name    string
		on      bool
		members []binding.Member
		task    client.Task
		want    bool
	}{
		{"one of two", true, a, known("a", "b"), true},
		{"another one", true, a, known("b"), false},
		{"no assignee", true, a, known(), false},
		{"no data about assignees", true, a, client.Task{}, false},
		{"nobody chosen", true, nil, known("a"), false},
		{"filter off, another one", false, a, known("b"), true},
		{"filter off, no data", false, nil, client.Task{}, true},
		{"the stored form of an identifier", true, []binding.Member{{ID: " A "}}, known("a"), true},
	} {
		if got := passesFilter(c.on, c.members, c.task); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
