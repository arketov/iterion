package reconcile

import (
	"slices"
	"strconv"
	"strings"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// The sets of the labels (label-sync spec, "Наборы и база", "Таблица решений"):
// pure functions of the tag map, the tags of the workspace, the tags of a task,
// the labels of its card and the base of the link. Nothing here reads or writes
// anything.

// tagPair is a row of the map in force: the card label and the tag it stands
// for. key is the tag as the label base stores it.
type tagPair struct {
	label string
	tag   int64
	key   string
}

func (r tagPair) base() native.BoardLinkLabel {
	return native.BoardLinkLabel{Label: r.label, ExternalKey: r.key}
}

// The reasons a row of the map is inert.
const (
	inertTagMissing   = "tag_missing"
	inertLabelInvalid = "label_invalid"
	inertDuplicate    = "duplicate"
)

type inertRow struct {
	row    binding.TagRow
	reason string
}

// pairsInForce splits the tag map into the rows in force, in the order of the
// map, and the inert ones: a tag the workspace does not list, a label the
// relative write of the board would not take as it is, and a tag or a label an
// earlier row in force already has.
func pairsInForce(rows []binding.TagRow, tags []client.Tag) (pairs []tagPair, inert []inertRow) {
	listed := make(map[int64]bool, len(tags))
	for _, t := range tags {
		listed[t.ID] = true
	}
	usedTag, usedLabel := map[int64]bool{}, map[string]bool{}
	for _, r := range rows {
		var reason string
		switch {
		case !listed[r.TagID]:
			reason = inertTagMissing
		case r.Label == "" || strings.TrimSpace(r.Label) != r.Label:
			reason = inertLabelInvalid
		case usedTag[r.TagID] || usedLabel[r.Label]:
			reason = inertDuplicate
		default:
			usedTag[r.TagID], usedLabel[r.Label] = true, true
			pairs = append(pairs, tagPair{label: r.Label, tag: r.TagID, key: strconv.FormatInt(r.TagID, 10)})
			continue
		}
		inert = append(inert, inertRow{row: r, reason: reason})
	}
	return pairs, inert
}

// pairSet says, for each row in force, whether a side holds it. The rows in
// force are unique in their tag and in their label, so a row and a pair are one
// thing.
type pairSet []bool

// setWhere is the set of the rows the predicate holds for.
func setWhere(pairs []tagPair, holds func(tagPair) bool) pairSet {
	s := make(pairSet, len(pairs))
	for i, r := range pairs {
		s[i] = holds(r)
	}
	return s
}

// taskSet is the set of WEEEK: the rows whose tag the task carries.
func taskSet(pairs []tagPair, tags []int64) pairSet {
	return setWhere(pairs, func(r tagPair) bool { return slices.Contains(tags, r.tag) })
}

// cardSet is the set of the card: the rows whose label the card carries,
// compared exactly, as the labels of the native board are.
func cardSet(pairs []tagPair, labels []string) pairSet {
	return setWhere(pairs, func(r tagPair) bool { return slices.Contains(labels, r.label) })
}

// baseSet is the base in the comparison: the pairs of the link that are the pair
// of a row in force. A pair of a removed, changed or inert row takes no part.
func baseSet(pairs []tagPair, base []native.BoardLinkLabel) pairSet {
	return setWhere(pairs, func(r tagPair) bool { return slices.Contains(base, r.base()) })
}

// agreedBase is the label base of a link whose two sides hold the set.
func agreedBase(pairs []tagPair, held pairSet) []native.BoardLinkLabel {
	var out []native.BoardLinkLabel
	for i, r := range pairs {
		if held[i] {
			out = append(out, r.base())
		}
	}
	return out
}

// labelDecision is the row of the decision table a card fell into.
type labelDecision int

const (
	// labelsUnchanged (Л-1): neither side moved.
	labelsUnchanged labelDecision = iota
	// labelsAgreed (Л-2): both moved to the same set.
	labelsAgreed
	// labelsToCard (Л-3): only WEEEK moved.
	labelsToCard
	// labelsToWeeek (Л-4): only the card moved.
	labelsToWeeek
	// labelsConflict (Л-5): both moved apart; WEEEK wins.
	labelsConflict
)

// decideLabels is the decision table: a side moved when its set is not the base.
// There are no times; of two sides that moved apart WEEEK is right.
func decideLabels(base, weeek, card pairSet) labelDecision {
	weeekMoved, cardMoved := !slices.Equal(weeek, base), !slices.Equal(card, base)
	switch {
	case !weeekMoved && !cardMoved:
		return labelsUnchanged
	case !weeekMoved:
		return labelsToWeeek
	case !cardMoved:
		return labelsToCard
	case slices.Equal(weeek, card):
		return labelsAgreed
	}
	return labelsConflict
}

// labelDelta is the relative write that makes the labels of the card agree with
// the set of WEEEK, in the order of the rows of the map.
func labelDelta(pairs []tagPair, weeek, card pairSet) (add, remove []string) {
	for i, r := range pairs {
		switch {
		case weeek[i] && !card[i]:
			add = append(add, r.label)
		case card[i] && !weeek[i]:
			remove = append(remove, r.label)
		}
	}
	return add, remove
}

// wantedTags is the tag set to write into a task so that it agrees with the set
// of the card: the tags of the task, the ones of the rows only the card holds
// added and the ones of the rows only the task holds taken off. A tag of no row
// in force stays as it is, and no tag the workspace does not list is added.
func wantedTags(pairs []tagPair, weeek, card pairSet, tags []int64) []int64 {
	drop := map[int64]bool{}
	var add []int64
	for i, r := range pairs {
		switch {
		case card[i] && !weeek[i]:
			add = append(add, r.tag)
		case weeek[i] && !card[i]:
			drop[r.tag] = true
		}
	}
	out := make([]int64, 0, len(tags)+len(add))
	for _, t := range tags {
		if !drop[t] {
			out = append(out, t)
		}
	}
	return client.NormalizeTagSet(append(out, add...))
}
