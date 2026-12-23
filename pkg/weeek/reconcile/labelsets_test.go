package reconcile

import (
	"fmt"
	"slices"
	"testing"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// Layer М of the labels (label-sync spec, "Наборы и база", "Таблица решений"):
// the rows of the tag map in force, the sets of the two sides against the base,
// the table of decisions and what each decision writes, as pure functions.

// Every state of two rows on the base and on the two sides: the table has no
// gap, and the set of one side is taken whole.
func TestDecideLabels_EveryStateOfTwoRowsFollowsTheTable(t *testing.T) {
	sets := []pairSet{{false, false}, {true, false}, {false, true}, {true, true}}
	for _, base := range sets {
		for _, weeek := range sets {
			for _, card := range sets {
				same := func(a, b pairSet) bool { return slices.Equal(a, b) }
				var want labelDecision
				switch {
				case same(weeek, base) && same(card, base):
					want = labelsUnchanged // Л-1
				case same(weeek, card):
					want = labelsAgreed // Л-2
				case same(card, base):
					want = labelsToCard // Л-3
				case same(weeek, base):
					want = labelsToWeeek // Л-4
				default:
					want = labelsConflict // Л-5
				}
				if got := decideLabels(base, weeek, card); got != want {
					t.Errorf("base %v weeek %v card %v: decision %d, want %d", base, weeek, card, got, want)
				}
			}
		}
	}
}

// ФТ-9, особые случаи: a row whose tag is gone, whose label the board would not
// take as it is, or that repeats a tag or a label of an earlier row in force is
// inert; the order of the others is the order of the map.
func TestPairsInForce_TheInertRowsAndTheOrderOfTheMap(t *testing.T) {
	rows := []binding.TagRow{
		{TagID: 31, Label: "bug"},
		{TagID: 99, Label: "gone"},
		{TagID: 32, Label: " padded "},
		{TagID: 32, Label: ""},
		{TagID: 31, Label: "again"},
		{TagID: 33, Label: "bug"},
		{TagID: 33, Label: "Bug"}, // another label: the comparison is exact
		{TagID: 34, Label: "gone"},
	}
	tags := []client.Tag{{ID: 31}, {ID: 32}, {ID: 33}, {ID: 34}}
	pairs, inert := pairsInForce(rows, tags)

	var in, out []string
	for _, r := range pairs {
		in = append(in, r.label+":"+r.key)
	}
	for _, r := range inert {
		out = append(out, fmt.Sprintf("%d:%s:%s", r.row.TagID, r.row.Label, r.reason))
	}
	// An inert row holds neither its tag nor its label: a later row takes them.
	if want := []string{"bug:31", "Bug:33", "gone:34"}; !slices.Equal(in, want) {
		t.Errorf("in force = %q, want %q", in, want)
	}
	want := []string{
		"99:gone:tag_missing", "32: padded :label_invalid", "32::label_invalid",
		"31:again:duplicate", "33:bug:duplicate",
	}
	if !slices.Equal(out, want) {
		t.Errorf("inert = %q, want %q", out, want)
	}
}

// ФТ-9: the sets take only what the rows in force name; a pair of the base of
// another row takes no part.
func TestLabelSets_OnlyTheRowsInForceTakePart(t *testing.T) {
	pairs, _ := pairsInForce([]binding.TagRow{{TagID: 31, Label: "bug"}, {TagID: 32, Label: "ui"}},
		[]client.Tag{{ID: 31}, {ID: 32}})

	weeek := taskSet(pairs, []int64{40, 32, 32})
	card := cardSet(pairs, []string{"Bug", "bug", "own"})
	base := baseSet(pairs, []native.BoardLinkLabel{
		{Label: "bug", ExternalKey: "32"}, // the pair of no row: the row changed its tag
		{Label: "ui", ExternalKey: "32"},
		{Label: "old", ExternalKey: "7"},
	})
	if !slices.Equal(weeek, pairSet{false, true}) || !slices.Equal(card, pairSet{true, false}) || !slices.Equal(base, pairSet{false, true}) {
		t.Fatalf("weeek %v card %v base %v", weeek, card, base)
	}
	if got := agreedBase(pairs, pairSet{true, true}); !slices.Equal(got, []native.BoardLinkLabel{{Label: "bug", ExternalKey: "31"}, {Label: "ui", ExternalKey: "32"}}) {
		t.Fatalf("base = %+v", got)
	}
	add, remove := labelDelta(pairs, weeek, card)
	if !slices.Equal(add, []string{"ui"}) || !slices.Equal(remove, []string{"bug"}) {
		t.Fatalf("add %q remove %q", add, remove)
	}
	// The tag of no row (40) stays, the tag of the row only the task holds goes,
	// the one of the row only the card holds comes.
	if got := wantedTags(pairs, weeek, card, []int64{40, 32, 32}); !slices.Equal(got, []int64{31, 40}) {
		t.Fatalf("tags = %v, want [31 40]", got)
	}
}
