package reconcile

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П of the labels (label-sync spec, "Приёмка", А-1…А-20): the pass with
// every step over the real local store of the native board, the real client and
// the fake WEEEK server. The harness is the one of the status passes. The tags,
// labels, tasks and cards are synthetic.

const (
	tagBug   = int64(31)
	tagUI    = int64(32)
	tagDocs  = int64(33)
	tagExtra = int64(40) // a tag of no row of the map
)

var (
	rowBug  = binding.TagRow{TagID: tagBug, Label: "bug"}
	rowUI   = binding.TagRow{TagID: tagUI, Label: "ui"}
	rowDocs = binding.TagRow{TagID: tagDocs, Label: "docs"}
)

// newLabelHarness is a status harness whose workspace lists the four tags and
// whose binding maps the given rows.
func newLabelHarness(t *testing.T, rows ...binding.TagRow) *harness {
	t.Helper()
	h := newStatusHarness(t, mapRows())
	for _, id := range []int64{tagBug, tagUI, tagDocs, tagExtra} {
		h.w.AddTag(weeektest.TagSpec{ID: id, Title: fmt.Sprintf("Tag %d", id)})
	}
	h.mapTags(rows...)
	return h
}

func (h *harness) mapTags(rows ...binding.TagRow) {
	h.t.Helper()
	h.settings(func(s *binding.Settings) { s.TagMap = rows })
}

// based is the label base of a link with the pairs of the rows.
func based(rows ...binding.TagRow) []native.BoardLinkLabel {
	var out []native.BoardLinkLabel
	for _, r := range rows {
		out = append(out, native.BoardLinkLabel{Label: r.Label, ExternalKey: fmt.Sprint(r.TagID)})
	}
	return out
}

// labelled is a task with the tags and its card with the labels and the base.
func (h *harness) labelled(task int64, tags []int64, labels []string, base []native.BoardLinkLabel) {
	h.t.Helper()
	h.pair(task, native.StateReady, colReady, false)
	for _, tag := range tags {
		h.w.OperatorAddTag(task, tag)
	}
	h.cardLabels(task, labels, nil)
	if base != nil {
		l := h.card(task).BoardLink.Clone()
		l.LabelBase = base
		if _, err := h.board.Update(h.card(task).ID, native.Patch{BoardLink: l}); err != nil {
			h.t.Fatalf("set the base of task %d: %v", task, err)
		}
	}
}

// cardLabels is a person or a bot adding and removing labels of a card.
func (h *harness) cardLabels(task int64, add, remove []string) {
	h.t.Helper()
	if _, _, err := h.board.AdjustLabels(CardID(teamKey, task), add, remove); err != nil {
		h.t.Fatalf("adjust the labels of task %d: %v", task, err)
	}
}

func (h *harness) tagsOf(task int64) []int64 {
	h.t.Helper()
	spec, ok := h.w.Task(task)
	if !ok {
		h.t.Fatalf("task %d is not on the fake server", task)
	}
	return client.NormalizeTagSet(spec.Tags)
}

func (h *harness) wantTags(task int64, want ...int64) {
	h.t.Helper()
	if got := h.tagsOf(task); !slices.Equal(got, client.NormalizeTagSet(want)) {
		h.t.Fatalf("tags of task %d = %v, want %v", task, got, want)
	}
}

// wantLabels requires the labels of the card of a task, in any order.
func (h *harness) wantLabels(task int64, want ...string) {
	h.t.Helper()
	got := slices.Sorted(slices.Values(h.card(task).Labels))
	want = slices.Sorted(slices.Values(want))
	if !slices.Equal(got, want) {
		h.t.Fatalf("labels of task %d = %q, want %q", task, got, want)
	}
}

func (h *harness) wantBase(task int64, rows ...binding.TagRow) {
	h.t.Helper()
	want := &native.BoardLink{LabelBase: based(rows...)}
	got := &native.BoardLink{LabelBase: h.card(task).BoardLink.LabelBase}
	if !got.Equal(want) {
		h.t.Fatalf("label base of task %d = %+v, want %+v", task, got.LabelBase, want.LabelBase)
	}
}

func wantLabelStats(t *testing.T, rep Report, want LabelStats) {
	t.Helper()
	if rep.Stats.Labels != want {
		t.Fatalf("label stats = %+v, want %+v", rep.Stats.Labels, want)
	}
	s := rep.Stats.Labels
	if sum := s.Unchanged + s.Agreed + s.ToCard + s.ToWeeek + s.Conflicts + s.Skipped + s.Errors; s.Processed != sum {
		t.Fatalf("label_processed = %d, the buckets add up to %d: %+v", s.Processed, sum, s)
	}
}

// labelBoard counts the writes of the pass to the native board and keeps the
// hooks of a test. A list of labels written whole is a defect: it would bring
// back a label a subscription took off.
type labelBoard struct {
	native.BoardStore
	t               *testing.T
	adjusts, writes int
	// beforeAdjust runs once, before the next relative write of labels.
	beforeAdjust func()
	// failLink refuses the writes of a link.
	failLink bool
}

func (b *labelBoard) AdjustLabels(id string, add, remove []string) (*native.Issue, bool, error) {
	b.adjusts++
	b.writes++
	if hook := b.beforeAdjust; hook != nil {
		b.beforeAdjust = nil
		hook()
	}
	return b.BoardStore.AdjustLabels(id, add, remove)
}

func (b *labelBoard) Update(id string, p native.Patch) (*native.Issue, error) {
	b.writes++
	if p.Labels != nil {
		b.t.Errorf("the pass wrote the labels of %s as a whole list", id)
	}
	if b.failLink && p.BoardLink != nil {
		return nil, errors.New("the disk is full")
	}
	return b.BoardStore.Update(id, p)
}

func (h *harness) spy() *labelBoard {
	b := &labelBoard{BoardStore: h.board, t: h.t}
	h.native = b
	return b
}

// noTagCreation requires that no request of the passes created a tag.
func (h *harness) noTagCreation() {
	h.t.Helper()
	for _, e := range h.w.Log() {
		if strings.HasPrefix(e.Path, "/ws/tags") && e.Method != "GET" {
			h.t.Fatalf("a tag was written: %s %s", e.Method, e.Path)
		}
	}
}

// settledLabels runs n passes and requires each of them to write nothing to
// either side and to find every card unchanged (НФТ-2, НФТ-3).
func (h *harness) settledLabels(r *Reconciler, cards, n int) {
	h.t.Helper()
	before, c0 := h.fingerprint(), h.w.Counts()
	for i := 0; i < n; i++ {
		rep := h.run(r)
		requireStatus(h.t, rep, StatusOK)
		wantLabelStats(h.t, rep, LabelStats{Processed: cards, Unchanged: cards})
		if got := h.fingerprint(); got != before {
			h.t.Fatalf("pass %d changed the native board:\nbefore %s\nafter  %s", i+1, before, got)
		}
	}
	if c := h.w.Counts(); c.Write != c0.Write || c.Task != c0.Task {
		h.t.Fatalf("the quiet passes made %d writes and %d task reads to WEEEK", c.Write-c0.Write, c.Task-c0.Task)
	}
}

// ---- the map ----------------------------------------------------------------

func TestLabels_TagsAndLabelsOfNoRowStayWhateverThePasses(t *testing.T) {
	// ФТ-9.1, А-1.
	h := newLabelHarness(t, rowBug, rowUI)
	h.labelled(5001, []int64{tagBug, tagExtra}, []string{"own"}, nil)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 1, ToCard: 1})
	h.wantLabels(5001, "own", "bug")
	h.wantBase(5001, rowBug)
	h.settledLabels(r, 1, 100)
	h.wantTags(5001, tagBug, tagExtra)
	h.wantLabels(5001, "own", "bug")
}

func TestLabels_AnEmptyMapReadsNoTagsAndWritesNothing(t *testing.T) {
	// ФТ-9.2, ФТ-20.3, А-2.
	h := newLabelHarness(t)
	h.labelled(5001, []int64{tagBug}, []string{"bug", "own"}, nil)
	h.labelled(5002, []int64{tagUI}, nil, based(rowBug))
	r := h.reconciler()
	before := h.fingerprint()

	for i := 0; i < 100; i++ {
		rep := h.run(r)
		requireStatus(t, rep, StatusOK)
		wantLabelStats(t, rep, LabelStats{})
	}
	if h.fingerprint() != before {
		t.Fatal("the passes changed the native board")
	}
	h.wantWrites(0)
	for _, e := range h.w.Log() {
		if e.Path == "/ws/tags" {
			t.Fatal("the list of tags was read with an empty map")
		}
	}
}

func TestLabels_APairAbsentOnBothSidesWritesNothingAndCreatesNoTag(t *testing.T) {
	// ФТ-12.1, ФТ-12.2, ФТ-20.4, А-9.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, []int64{tagExtra}, []string{"own"}, nil)
	r := h.reconciler()

	h.settledLabels(r, 1, 3)
	h.wantWrites(0)
	h.wantTags(5001, tagExtra)
	h.wantLabels(5001, "own")
	h.wantBase(5001)
	h.noTagCreation()
}

func TestLabels_ASecondAndAHundredthPassOverTwoBoardsWriteNothing(t *testing.T) {
	// НФТ-2, А-10.
	h := newLabelHarness(t, rowBug, rowUI)
	h.addBoardB()
	h.labelled(5001, []int64{tagBug}, []string{"bug"}, based(rowBug))
	h.w.AddTask(weeektest.TaskSpec{ID: 5002, Title: "Task", Tags: []int64{tagUI}, Places: []weeektest.Place{{Board: board2, Column: bReady}}})
	h.linkCard(5002, native.StateReady, bReady, false)
	h.settleBoard(5002, board2)
	r := h.reconciler()

	rep := h.run(r) // the card of 5002 takes its label
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 2, Unchanged: 1, ToCard: 1})
	h.settledLabels(r, 2, 99)
}

// ---- creation ---------------------------------------------------------------

func TestLabels_ACardStartsWithTheLabelsOfItsMappedTagsInTheOrderOfTheMap(t *testing.T) {
	// ФТ-10.1, А-3, А-4.
	h := newLabelHarness(t, rowBug, rowDocs)
	h.importColumn(colReady, native.StateReady)
	h.w.AddTask(weeektest.TaskSpec{ID: 5001, Title: "Task", Tags: []int64{tagDocs, tagExtra, tagBug},
		Places: []weeektest.Place{{Board: bid, Column: colReady}}})
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{}) // the step leaves a card created in the pass
	c := h.card(5001)
	if rep.Stats.Created != 1 || !slices.Equal(c.Labels, []string{"bug", "docs"}) {
		t.Fatalf("created %d, labels %q, want bug then docs", rep.Stats.Created, c.Labels)
	}
	h.wantBase(5001, rowBug, rowDocs)
	events, err := h.board.ListIssueEvents(c.ID)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	if len(events) != 1 || events[0].Type != native.EvtIssueCreated {
		t.Fatalf("events of the created card = %+v, want the creation alone", events)
	}
	h.wantWrites(0)
	h.settledLabels(r, 1, 3)
}

func TestLabels_ACandidateWaitsForItsTagsWhenTagsAreMapped(t *testing.T) {
	// ФТ-10, НФТ-4, ОВ-4.2.
	for _, c := range []struct {
		name string
		// hide takes the tags away and returns what gives them back.
		hide func(h *harness) func()
	}{
		{"the list of tags is not read", func(h *harness) func() {
			rule := h.w.AddRule(weeektest.Rule{Path: "/ws/tags", Action: weeektest.Respond(500, "")})
			return func() { h.w.CancelRule(rule) }
		}},
		{"the task has no data about tags", func(h *harness) func() {
			spec, _ := h.w.Task(5001)
			spec.TagsAbsent = true
			h.w.AddTask(spec)
			return func() { spec.TagsAbsent = false; h.w.AddTask(spec) }
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newLabelHarness(t, rowBug)
			h.importColumn(colReady, native.StateReady)
			h.w.AddTask(weeektest.TaskSpec{ID: 5001, Title: "Task", Tags: []int64{tagBug},
				Places: []weeektest.Place{{Board: bid, Column: colReady}}})
			show := c.hide(h)
			r := h.reconciler()

			rep := h.run(r)
			if rep.Stats.Created != 0 || rep.Stats.Import.DeferredTags != 1 {
				t.Fatalf("created %d, import %+v", rep.Stats.Created, rep.Stats.Import)
			}
			h.requireNoCard(5001)

			show()
			rep = h.run(r)
			requireStatus(t, rep, StatusOK)
			h.wantLabels(5001, "bug")
			h.wantBase(5001, rowBug)
		})
	}
}

func TestLabels_ATaskWithoutTagDataIsImportedWhenNoTagIsMapped(t *testing.T) {
	// ОВ-4.2: with an empty map the import does not depend on the tags.
	h := newLabelHarness(t)
	h.importColumn(colReady, native.StateReady)
	h.w.AddTask(weeektest.TaskSpec{ID: 5001, Title: "Task", TagsAbsent: true,
		Places: []weeektest.Place{{Board: bid, Column: colReady}}})

	rep := h.run(h.reconciler())
	requireStatus(t, rep, StatusOK)
	if c := h.card(5001); rep.Stats.Created != 1 || len(c.Labels) != 0 || len(c.BoardLink.LabelBase) != 0 {
		t.Fatalf("created %d, card %+v", rep.Stats.Created, c)
	}
}

func TestLabels_ARestoredLinkStartsFromWhatBothSidesHoldAndRemovesNothing(t *testing.T) {
	// ОВ-4.4, ОВ-7.4: the card of the computed identifier without a link.
	h := newLabelHarness(t, rowBug, rowDocs)
	h.addTask(5001, colReady, false)
	h.w.OperatorAddTag(5001, tagBug)
	if _, err := h.board.Create(native.Issue{ID: CardID(teamKey, 5001), Title: "Card", State: native.StateReady,
		Labels: []string{"bug", "docs"}}); err != nil {
		t.Fatalf("create the card: %v", err)
	}
	r := h.reconciler()

	// The link waits while the tags are not read.
	rule := h.w.AddRule(weeektest.Rule{Path: "/ws/tags", Action: weeektest.Respond(500, "")})
	h.run(r)
	if l := h.card(5001).BoardLink; l != nil {
		t.Fatalf("a link was restored without the tags: %+v", l)
	}
	h.w.CancelRule(rule)

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	// The label only the card holds reads as added there: its tag is written.
	wantLabelStats(t, rep, LabelStats{Processed: 1, ToWeeek: 1})
	h.wantTags(5001, tagBug, tagDocs)
	h.wantLabels(5001, "bug", "docs")
	h.wantBase(5001, rowBug, rowDocs)
}

// ---- one side moved, both moved ----------------------------------------------

func TestLabels_ATagAddedInWeeekBecomesALabelByOneWrite(t *testing.T) {
	// ФТ-11.1, ФТ-11.4, А-5.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, nil, nil, nil)
	spy := h.spy()
	r := h.reconciler()
	h.settledLabels(r, 1, 1)
	h.w.OperatorAddTag(5001, tagBug)

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 1, ToCard: 1})
	if spy.adjusts != 1 || spy.writes != 2 {
		t.Fatalf("%d label writes of %d native writes, want one of labels and one of the base", spy.adjusts, spy.writes)
	}
	h.wantLabels(5001, "bug")
	h.wantBase(5001, rowBug)
	h.wantWrites(0)
	h.settledLabels(r, 1, 3)
}

func TestLabels_ALabelTakenOffInIterionTakesTheTagOffTheTask(t *testing.T) {
	// ФТ-11.2, ФТ-11.4, А-6.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, []int64{tagBug, tagExtra}, []string{"bug"}, based(rowBug))
	r := h.reconciler()
	h.settledLabels(r, 1, 1)
	h.cardLabels(5001, nil, []string{"bug"})

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 1, ToWeeek: 1})
	h.wantWrites(0, "5001")
	for _, e := range h.w.Log() {
		if e.Kind == client.KindWrite && (e.Body != `{"tags":[40]}` || len(e.ExtraKeys) != 0) {
			t.Fatalf("the tag write sent %s", e.Body)
		}
	}
	if got := h.w.Counts().Task; got != 1 {
		t.Fatalf("%d task reads, want one confirming read", got)
	}
	h.wantTags(5001, tagExtra)
	h.wantBase(5001)
	h.settledLabels(r, 1, 3)
}

func TestLabels_WhenBothSidesMovedApartWeeekWinsWithTheWholeSet(t *testing.T) {
	// ФТ-11.3, А-7.
	h := newLabelHarness(t, rowBug, rowUI)
	h.labelled(5001, []int64{tagUI}, []string{"ui"}, based(rowUI))
	r := h.reconciler()
	h.settledLabels(r, 1, 1)
	h.w.OperatorAddTag(5001, tagBug)
	h.cardLabels(5001, nil, []string{"ui"})

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 1, Conflicts: 1})
	h.wantLabels(5001, "bug", "ui")
	h.wantTags(5001, tagBug, tagUI)
	h.wantBase(5001, rowBug, rowUI)
	h.wantWrites(0)
	if !strings.Contains(h.logs.all(), "label conflict resolved") {
		t.Fatalf("no line of the conflict: %s", h.logs.all())
	}
	h.settledLabels(r, 1, 3)
}

func TestLabels_AFirstMergeOfTwoDifferentSetsTakesTheSetOfWeeek(t *testing.T) {
	// The table over an empty base: both sides moved and differ (Л-5), so the
	// mapped label only the card holds comes off.
	h := newLabelHarness(t, rowBug, rowUI)
	h.labelled(5001, []int64{tagUI}, []string{"bug", "own"}, nil)

	rep := h.run(h.reconciler())
	wantLabelStats(t, rep, LabelStats{Processed: 1, Conflicts: 1})
	h.wantLabels(5001, "ui", "own")
	h.wantBase(5001, rowUI)
}

func TestLabels_SidesThatMovedToTheSameSetOnlyAdvanceTheBase(t *testing.T) {
	// А-8.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, []int64{tagBug}, []string{"bug"}, nil)
	spy := h.spy()
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 1, Agreed: 1})
	if spy.adjusts != 0 || spy.writes != 1 {
		t.Fatalf("%d label writes, %d native writes, want the base alone", spy.adjusts, spy.writes)
	}
	h.wantWrites(0)
	h.wantBase(5001, rowBug)
	h.settledLabels(r, 1, 3)
}

// ---- the status step before the labels ---------------------------------------

func TestLabels_TheTagWriteExpectsThePlaceTheStatusConfirmedAndKeepsItInTheLink(t *testing.T) {
	// The guard of the confirming read takes the values the status step wrote,
	// and the write of the base does not undo the link the status advanced.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, nil, nil, nil)
	h.operatorMove(5001, native.StateDone)
	h.cardLabels(5001, []string{"bug"}, nil)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantBuckets(t, rep, Stats{Processed: 1, MovedToWeeek: 1})
	wantLabelStats(t, rep, LabelStats{Processed: 1, ToWeeek: 1})
	h.wantWrites(0, "5001/board-column", "5001/complete", "5001")
	h.wantTask(5001, colDone, true)
	h.wantTags(5001, tagBug)
	h.wantLink(5001, native.StateDone, colDone, true)
	h.wantBase(5001, rowBug)
	h.settledLabels(r, 1, 3)
}

func TestLabels_TheBaseOfSidesThatAgreeKeepsTheLinkTheStatusAdvanced(t *testing.T) {
	// The working view of the cards (architecture spec): the link of the step of
	// the labels is built on the one the status step just wrote.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, []int64{tagBug}, []string{"bug"}, nil)
	h.operatorMove(5001, native.StateInProgress)
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 1, Agreed: 1})
	h.wantLink(5001, native.StateInProgress, colProg, false)
	h.wantBase(5001, rowBug)
	h.settledLabels(r, 1, 3)
}

func TestLabels_AnUnconfirmedStatusWriteLeavesTheTagsForTheNextPass(t *testing.T) {
	// The place of the task is unknown: a tag write now could not be guarded.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, nil, nil, nil)
	h.operatorMove(5001, native.StateInProgress)
	h.cardLabels(5001, []string{"bug"}, nil)
	rule := h.w.AddRule(weeektest.Rule{Method: "POST", Path: "/tm/tasks/{id}/board-column", Action: weeektest.NoChange()})
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusPartial)
	wantLabelStats(t, rep, LabelStats{Processed: 1, Skipped: 1})
	h.wantWrites(0, "5001/board-column")
	h.wantBase(5001)

	h.w.CancelRule(rule)
	rep = h.run(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 1, ToWeeek: 1})
	h.wantTags(5001, tagBug)
}

// ---- failures, restarts, repeats ---------------------------------------------

func TestLabels_ALostAnswerOfTheTagWriteDoesNotWriteTheTagAgain(t *testing.T) {
	// НФТ-3.3, А-11, Т-3д, Т-3ж.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, nil, []string{"bug"}, nil)
	h.w.AddRule(weeektest.Rule{Method: "PUT", Path: "/tm/tasks/{id}", Nth: 1, Action: weeektest.Abort(-1)})
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusPartial)
	wantLabelStats(t, rep, LabelStats{Processed: 1, Errors: 1})
	h.wantBase(5001)

	rep = h.run(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 1, Agreed: 1})
	h.wantWrites(0, "5001")
	h.wantTags(5001, tagBug)
	h.wantBase(5001, rowBug)
	h.settledLabels(r, 1, 10)
}

func TestLabels_AStopBetweenTheLabelsAndTheBaseIsFinishedWithoutASecondWrite(t *testing.T) {
	// НФТ-3.3, А-12, А-13, Т-3е, Т-3ж.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, []int64{tagBug}, nil, nil)
	spy := h.spy()
	spy.failLink = true
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassNativeBoardFailed)
	h.wantLabels(5001, "bug")
	h.wantBase(5001)

	spy.failLink, spy.adjusts = false, 0
	rep = h.later(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 1, Agreed: 1})
	if spy.adjusts != 0 {
		t.Fatalf("%d label writes after the restart, want none", spy.adjusts)
	}
	h.wantBase(5001, rowBug)
	h.settledLabels(r, 1, 10)
	h.wantLabels(5001, "bug")
}

func TestLabels_AFailedTagWriteOfOneTaskLeavesTheOthersToBeWritten(t *testing.T) {
	// НФТ-7, А-18.
	h := newLabelHarness(t, rowBug)
	for _, task := range []int64{5001, 5002, 5003} {
		h.labelled(task, nil, []string{"bug"}, nil)
	}
	h.w.AddRule(weeektest.Rule{Method: "PUT", Path: "/tm/tasks/{id}", Nth: 2, Action: weeektest.Respond(500, "")})
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusPartial)
	wantLabelStats(t, rep, LabelStats{Processed: 3, ToWeeek: 2, Errors: 1})
	h.wantTags(5001, tagBug)
	h.wantTags(5002)
	h.wantTags(5003, tagBug)
	h.wantBase(5002)
	b := h.get()
	if f := b.LastPass.Failures; len(f) != 1 || f[0].Kind != binding.FailureTask || f[0].Operation != OpWriteTags || f[0].TaskID != 5002 {
		t.Fatalf("failures = %+v", f)
	}
	if b.LastPass.Counters.Errors != 1 || !b.RetryNotBefore.IsZero() {
		t.Fatalf("errors %d, retry %v", b.LastPass.Counters.Errors, b.RetryNotBefore)
	}

	rep = h.run(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 3, Unchanged: 2, ToWeeek: 1})
	h.wantTags(5002, tagBug)
}

func TestLabels_AWrongContractOfTheTagWriteClosesTheGateAndStopsNothingElse(t *testing.T) {
	// А-19, ОВ-4.3.
	for _, c := range []struct {
		name    string
		variant weeektest.ContractVariant
		// puts is the number of tag writes one pass sends before the gate is
		// closed.
		puts int
	}{
		{"the write erases the title", weeektest.TagsWriteSideEffect, 1},
		{"the write is accepted and not applied", weeektest.TagsWriteNoChange, 2},
		{"there is no such endpoint", weeektest.TagsWriteNoEndpoint, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newLabelHarness(t, rowBug, rowUI)
			for _, task := range []int64{5001, 5002, 5003} {
				h.labelled(task, nil, []string{"bug"}, nil)
			}
			h.labelled(5004, []int64{tagUI}, nil, nil) // WEEEK to the card
			h.w.SetContract(client.CapTagsWrite, c.variant)
			r := h.reconciler()

			rep := h.run(r)
			requireStatus(t, rep, StatusPartial)
			wantLabelStats(t, rep, LabelStats{Processed: 4, ToCard: 1, Errors: 3})
			if got := len(h.writeLog()); got != c.puts {
				t.Fatalf("%d tag writes, want %d", got, c.puts)
			}
			for _, task := range []int64{5001, 5002, 5003} {
				h.wantBase(task)
				h.wantLabels(task, "bug")
			}
			h.wantLabels(5004, "ui")
			h.wantBase(5004, rowUI)
			capability := 0
			for _, f := range h.get().LastPass.Failures {
				if f.Kind == binding.FailureCapability {
					capability++
					if f.Operation != OpWriteTags {
						t.Fatalf("capability item = %+v", f)
					}
				}
			}
			if capability != 1 {
				t.Fatalf("%d capability items: %+v", capability, h.get().LastPass.Failures)
			}

			// The next passes try again, and neither pause nor suspend. (A write
			// that erases the title does apply the tags, so two more passes
			// still have a divergence to write.)
			for i := 0; i < 2; i++ {
				n := len(h.writeLog())
				requireStatus(t, h.run(r), StatusPartial)
				if got := len(h.writeLog()) - n; got > 2 {
					t.Fatalf("%d tag writes in one pass, want at most two", got)
				}
			}
			b := h.get()
			if b.SuspendedReason != "" || !b.Enabled || !b.RetryNotBefore.IsZero() || b.Unconfirmed != nil || b.FailureStreak != 0 {
				t.Fatalf("binding = %+v", b)
			}
			sideWrite := false
			for _, l := range h.logs.hooked() {
				sideWrite = sideWrite || l.level == log.LevelError && strings.Contains(l.msg, "side effect")
			}
			if want := c.variant == weeektest.TagsWriteSideEffect; sideWrite != want {
				t.Fatalf("error line of a side effect = %v, want %v", sideWrite, want)
			}
		})
	}
}

func TestLabels_A429OnTheTagsStopsThePassAndAdvancesNothing(t *testing.T) {
	// НФТ-4, А-17.
	for _, c := range []struct{ name, method, path string }{
		{"the list of tags", "GET", "/ws/tags"},
		{"the write of the tags", "PUT", "/tm/tasks/{id}"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newLabelHarness(t, rowBug)
			h.labelled(5001, []int64{tagUI}, []string{"bug"}, nil)
			h.labelled(5002, []int64{tagBug}, nil, nil)
			h.w.AddRule(weeektest.Rule{Method: c.method, Path: c.path, Action: weeektest.Respond(429, "", "Retry-After", "60")})

			rep := h.run(h.reconciler())
			requireStatus(t, rep, StatusError)
			requireClass(t, rep, ClassRateLimited)
			paths := h.loggedPaths()
			if !strings.HasPrefix(paths[len(paths)-1], strings.TrimSuffix(c.path, "{id}")) {
				t.Fatalf("a request went after the 429: %v", paths)
			}
			h.wantBase(5001)
			h.wantBase(5002)
			h.wantLabels(5001, "bug")
			h.wantLabels(5002)
			if b := h.get(); !b.Enabled || b.SuspendedReason != "" || b.LastError == nil {
				t.Fatalf("binding = %+v", b)
			}
		})
	}
}

func TestLabels_WithoutTheTagsNothingIsDecided(t *testing.T) {
	// Л-0г, Л-0д.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, nil, []string{"bug"}, based(rowBug))
	spec, _ := h.w.Task(5001)
	spec.TagsAbsent = true
	h.w.AddTask(spec)
	r := h.reconciler()
	before := h.fingerprint()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 1, Skipped: 1})

	h.w.AddRule(weeektest.Rule{Path: "/ws/tags", Action: weeektest.Respond(500, "")})
	rep = h.run(r)
	requireStatus(t, rep, StatusPartial)
	wantLabelStats(t, rep, LabelStats{Processed: 1, Skipped: 1})
	if h.fingerprint() != before {
		t.Fatal("the passes changed the native board")
	}
	h.wantWrites(0)
}

// ---- the special cases --------------------------------------------------------

func TestLabels_ADeletedTagLeavesTheLabelAndTheOtherRowsWork(t *testing.T) {
	// А-14.
	h := newLabelHarness(t, rowBug, rowUI)
	h.labelled(5001, []int64{tagBug, tagUI}, []string{"bug", "ui"}, based(rowBug, rowUI))
	h.w.OperatorDeleteTag(tagBug)
	h.cardLabels(5001, nil, []string{"ui"})

	rep := h.run(h.reconciler())
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 1, ToWeeek: 1, InertRows: 1})
	h.wantLabels(5001, "bug")
	h.wantTags(5001)
	h.wantBase(5001) // the pair of the inert row leaves the base with the write
	if got := strings.Count(h.logs.all(), "reason=tag_missing"); got != 1 {
		t.Fatalf("%d warnings of the inert row, want one: %s", got, h.logs.all())
	}
}

func TestLabels_ARenamedTagWritesNothingAndItsTitleReachesTheRecord(t *testing.T) {
	// ФТ-20, А-15.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, []int64{tagBug}, []string{"bug"}, based(rowBug))
	r := h.reconciler()
	h.run(r)
	h.w.OperatorRenameTag(tagBug, "Defect")

	h.settledLabels(r, 1, 1)
	h.wantWrites(0)
	if row := h.get().TagMap[0]; row.TagTitle != "Defect" {
		t.Fatalf("tag row = %+v, want the new title", row)
	}
}

func TestLabels_ARowThatChangedItsTagDoesNotInheritTheBase(t *testing.T) {
	// А-16, and a row taken off the map removes nothing.
	h := newLabelHarness(t, rowBug, rowUI)
	h.labelled(5001, []int64{tagBug, tagUI}, []string{"bug", "ui"}, based(rowBug, rowUI))
	r := h.reconciler()
	h.settledLabels(r, 1, 1)
	moved := binding.TagRow{TagID: tagDocs, Label: "bug"}
	h.mapTags(moved) // the row of "ui" is gone, the one of "bug" names another tag

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	wantLabelStats(t, rep, LabelStats{Processed: 1, ToWeeek: 1})
	h.wantTags(5001, tagBug, tagUI, tagDocs)
	h.wantLabels(5001, "bug", "ui")
	h.wantBase(5001, moved)
	h.settledLabels(r, 1, 3)
}

// ---- trigger labels -----------------------------------------------------------

func TestLabels_AConsumedTriggerLabelTakesTheTagOffAndDoesNotComeBack(t *testing.T) {
	// А-20: the consumption of a one-shot subscription is a removal of the label.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, nil, nil, nil)
	r := h.reconciler()
	h.w.OperatorAddTag(5001, tagBug)
	h.run(r)
	h.wantLabels(5001, "bug")
	if ok, err := h.board.ConsumeLabelsForEffect(CardID(teamKey, 5001), []string{"bug"}, "effect-1"); err != nil || !ok {
		t.Fatalf("consume: %v %v", ok, err)
	}

	rep := h.run(r)
	wantLabelStats(t, rep, LabelStats{Processed: 1, ToWeeek: 1})
	h.wantTags(5001)
	h.wantLabels(5001)
	h.wantWrites(0, "5001")
	h.settledLabels(r, 1, 1)
}

func TestLabels_ALabelConsumedBetweenTheReadAndTheWriteStaysConsumed(t *testing.T) {
	// The write is relative: it touches the labels of the difference only.
	h := newLabelHarness(t, rowBug)
	h.labelled(5001, []int64{tagBug}, []string{"triage:auto"}, nil)
	spy := h.spy()
	spy.beforeAdjust = func() { h.cardLabels(5001, nil, []string{"triage:auto"}) }

	rep := h.run(h.reconciler())
	wantLabelStats(t, rep, LabelStats{Processed: 1, ToCard: 1})
	h.wantLabels(5001, "bug")
	h.wantBase(5001, rowBug)
}

func TestLabels_AMappedLabelChangedDuringTheWriteLeavesTheBase(t *testing.T) {
	// The card does not hold the set of WEEEK after the write: nothing is agreed.
	h := newLabelHarness(t, rowBug, rowUI)
	h.labelled(5001, []int64{tagBug, tagUI}, []string{"ui"}, based(rowUI))
	spy := h.spy()
	spy.beforeAdjust = func() { h.cardLabels(5001, nil, []string{"ui"}) }

	rep := h.run(h.reconciler())
	wantLabelStats(t, rep, LabelStats{Processed: 1, Skipped: 1})
	h.wantBase(5001, rowUI)
}
