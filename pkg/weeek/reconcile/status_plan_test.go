package reconcile

import (
	"fmt"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// Layer М of the status plan (status-sync spec, "Таблица решений"): the pure
// function PlanStatus over synthetic cards, tasks and maps, with no server and
// no store. Every row С-0…С-13 has a test, the conflict is tested on both
// sides, and the identity of the buckets is checked on every combination the
// table can meet.

const (
	cBacklog = int64(201)
	cReady   = int64(202)
	cProg    = int64(203)
	cDone    = int64(204)
	cBlocked = int64(205)
	// cNone is a column of the board that no row of the map names; cGone is a
	// column that is not on the board at all.
	cNone = int64(299)
	cGone = int64(777)

	tid = int64(5001)
)

var (
	tOld = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	tMid = time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	tNew = time.Date(2026, 3, 1, 11, 0, 0, 0, time.UTC)
)

// scene is the settings of a plan: the board, the map, the columns of the
// WEEEK board and the two switches. The map is written here by the ids of the
// columns; input gives the plan the same map by their names (colName), which
// is how a binding keeps it.
type scene struct {
	board   *native.Board
	mapping []binding.MapRow
	columns []int64
	// names are the columns named otherwise than colName names them.
	names map[int64]string
	now   time.Time
	// markOff switches the flag of completion off, closeOff the closing of the
	// card of a completed task: the zero value is both on.
	markOff, closeOff bool
}

// colName is the name of a column of the scene by its id.
func colName(id int64) string { return fmt.Sprintf("column %d", id) }

func newScene() *scene {
	return &scene{
		board: native.DefaultBoard(),
		mapping: []binding.MapRow{
			{State: native.StateBacklog, ColumnID: cBacklog},
			{State: native.StateReady, ColumnID: cReady},
			{State: native.StateInProgress, ColumnID: cProg},
			{State: native.StateDone, ColumnID: cDone},
			{State: native.StateBlocked, ColumnID: cBlocked},
		},
		columns: []int64{cBacklog, cReady, cProg, cDone, cBlocked, cNone},
		now:     tNew.Add(time.Hour),
	}
}

// without drops the row of a state from the map.
func (sc *scene) without(states ...string) *scene {
	var out []binding.MapRow
	for _, r := range sc.mapping {
		keep := true
		for _, s := range states {
			if r.State == s {
				keep = false
			}
		}
		if keep {
			out = append(out, r)
		}
	}
	sc.mapping = out
	return sc
}

// cd is a card: its state, the reason of its last move and the time of it.
type cd struct {
	s      string
	reason string
	at     time.Time
}

// lk is the agreed values of the link.
type lk struct {
	s        string
	col      int64
	done     bool
	conflict *native.BoardLinkConflict
}

// tk is the task as the snapshot reads it.
type tk struct {
	col  int64
	done bool
	at   time.Time
}

// statusRows is the map of the scene by the names of the columns.
func (sc *scene) statusRows() []binding.StatusRow {
	var out []binding.StatusRow
	for _, r := range sc.mapping {
		name := r.ColumnName
		if name == "" {
			name = colName(r.ColumnID)
		}
		out = append(out, binding.StatusRow{State: r.State, ColumnName: name})
	}
	return out
}

// boardSnapshot is the one board of the scene with the tasks on it.
func (sc *scene) boardSnapshot(tasks []client.Task) client.BoardSnapshot {
	b := client.BoardSnapshot{Board: client.Board{ID: bid, Name: "Board"}, Read: true, Tasks: tasks}
	for _, id := range sc.columns {
		name := sc.names[id]
		if name == "" {
			name = colName(id)
		}
		b.Columns = append(b.Columns, client.Column{ID: id, BoardID: bid, Name: name})
	}
	return b
}

func (sc *scene) input(cards []*native.Issue, tasks []client.Task) PlanInput {
	return PlanInput{
		Key: teamKey, StatusMap: sc.statusRows(),
		MarkCompletedOnDone: !sc.markOff, CloseOnCompleted: !sc.closeOff,
		Board: sc.board, Boards: []client.BoardSnapshot{sc.boardSnapshot(tasks)}, Cards: cards, Now: sc.now,
	}
}

// classify are the facts the table reads for a card and its task.
func (sc *scene) classify(card *native.Issue, task client.Task) facts {
	board := sc.boardSnapshot([]client.Task{task})
	at, _ := surveyProject([]client.BoardSnapshot{board}).tasks[task.ID].on(bid)
	return classifyPair(newEffective(sc.input(nil, nil)), card, task, board, at)
}

// degraded are the degraded rows the pass computes for the map of the scene
// (degraded.go).
func (sc *scene) degraded(cards []*native.Issue, tasks []client.Task, prior *binding.Degraded, since time.Time) []binding.DegradedRow {
	boards := []client.BoardSnapshot{sc.boardSnapshot(tasks)}
	sv := surveyProject(boards)
	linked := map[int64]*native.Issue{}
	for _, c := range cards {
		if id := linkTask(c); classOf(teamKey, sv, id, c) == classLinked {
			linked[id] = c
		}
	}
	return degradedRows(degradedInput{
		statusMap: sc.statusRows(), union: UnionColumns(boards), board: sc.board, sv: sv,
		linked: linked, prior: prior, since: since,
	})
}

func cardOfPair(task int64, c cd, l lk) *native.Issue {
	link := &native.BoardLink{
		Kind: LinkKind, BoardID: bid, TaskID: task, State: l.s, ColumnID: l.col, Completed: l.done,
		Conflict: l.conflict,
	}
	return &native.Issue{
		ID: CardID(teamKey, task), Title: "card", State: c.s, StateReason: c.reason, StateAt: c.at, BoardLink: link,
	}
}

func taskOf(id int64, t tk) client.Task {
	return client.Task{ID: id, Title: "task", ColumnID: t.col, Completed: t.done, UpdatedAt: t.at}
}

// one plans a single pair and returns its item.
func (sc *scene) one(t *testing.T, c cd, l lk, k tk) *Item {
	t.Helper()
	p := PlanStatus(sc.input([]*native.Issue{cardOfPair(tid, c, l)}, []client.Task{taskOf(tid, k)}))
	if len(p.Items) != 1 {
		t.Fatalf("plan has %d items (skipped %v), want 1", len(p.Items), p.Skipped)
	}
	return p.Items[0]
}

// rows renders the rows that fired.
func rowsOf(it *Item) string { return fmt.Sprint(it.Rows) }

func wantRows(t *testing.T, it *Item, want ...Row) {
	t.Helper()
	if rowsOf(it) != fmt.Sprint(want) {
		t.Fatalf("rows = %v, want %v (card %s, task %s)", it.Rows, want, it.CardClass, it.TaskClass)
	}
}

func wantBucket(t *testing.T, it *Item, b Bucket, m MoveKind) {
	t.Helper()
	if it.Bucket != b || it.Move != m {
		t.Fatalf("bucket = %q/%q, want %q/%q", it.Bucket, it.Move, b, m)
	}
}

func wantNative(t *testing.T, it *Item, act NativeAct, from, to, reason string) {
	t.Helper()
	if it.Act != act || it.From != from || it.To != to || it.Reason != reason {
		t.Fatalf("native = act %d %q→%q reason %q, want act %d %q→%q reason %q", it.Act, it.From, it.To, it.Reason, act, from, to, reason)
	}
}

func wantNoNative(t *testing.T, it *Item) {
	t.Helper()
	if it.Act != ActNone {
		t.Fatalf("the plan moves the card: act %d %q→%q", it.Act, it.From, it.To)
	}
}

func wantWrite(t *testing.T, it *Item, col int64, flag Flag) {
	t.Helper()
	if it.Write.Column != col || it.Write.Flag != flag {
		t.Fatalf("write = %+v, want column %d flag %d", it.Write, col, flag)
	}
}

func wantLink(t *testing.T, it *Item, state string, col int64, done bool) {
	t.Helper()
	if it.Link.State != state || it.Link.ColumnID != col || it.Link.Completed != done {
		t.Fatalf("link = %s/%d/%v, want %s/%d/%v", it.Link.State, it.Link.ColumnID, it.Link.Completed, state, col, done)
	}
}

func wantStage(t *testing.T, it *Item, s Stage) {
	t.Helper()
	if it.Stage() != s {
		t.Fatalf("stage = %d, want %d (write %+v)", it.Stage(), s, it.Write)
	}
}

func wantRefusal(t *testing.T, it *Item, from, to string, col int64, reason string) {
	t.Helper()
	r := it.Refusal
	if r == nil {
		t.Fatalf("no refusal recorded; link block %+v", it.Link.Conflict)
	}
	if r.From != from || r.To != to || r.ColumnID != col || r.Reason != reason {
		t.Fatalf("refusal = %+v, want %s→%s column %d reason %q", *r, from, to, col, reason)
	}
	if it.Link.Conflict == nil || !it.Link.Conflict.Equal(r) {
		t.Fatalf("the block on the link = %+v, want the refusal %+v", it.Link.Conflict, *r)
	}
}

func wantNoRefusal(t *testing.T, it *Item) {
	t.Helper()
	if it.Refusal != nil || it.Link.Conflict != nil {
		t.Fatalf("a refusal is recorded: %+v / %+v", it.Refusal, it.Link.Conflict)
	}
}

// ---- С-0 -------------------------------------------------------------------

func TestPlan_S0_ATaskTheSnapshotLacksIsSkippedAndTheCardIsNotTouched(t *testing.T) {
	sc := newScene()
	card := cardOfPair(tid, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady})
	deleted := taskOf(tid+1, tk{col: cReady})
	deleted.Deleted = true
	card2 := cardOfPair(tid+1, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady})

	p := PlanStatus(sc.input([]*native.Issue{card, card2}, []client.Task{deleted}))
	if len(p.Items) != 0 {
		t.Fatalf("items = %d, want none: a card of a gone or deleted task is not in the table", len(p.Items))
	}
	if fmt.Sprint(p.Skipped) != fmt.Sprint([]int64{tid, tid + 1}) {
		t.Fatalf("skipped = %v, want both tasks", p.Skipped)
	}
	if c := p.Counts(); c.Processed != 0 || c.Sum() != 0 {
		t.Fatalf("counts = %+v: row С-0 is in no bucket", c)
	}
}

func TestPlan_S0_CardsWithoutAnActiveLinkOfTheBoardAreNotInThePlan(t *testing.T) {
	sc := newScene()
	own := cardOfPair(tid, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady})
	noLink := &native.Issue{ID: "native:plain", State: native.StateReady}
	// The board of a link takes no part in its being active: the card of a task
	// that left that board is planned on the board the task is on now.
	otherBoard := cardOfPair(tid+1, cd{s: native.StateReady}, lk{s: native.StateReady})
	otherBoard.BoardLink.BoardID = bid + 1
	otherKind := cardOfPair(tid+2, cd{s: native.StateReady}, lk{s: native.StateReady})
	otherKind.BoardLink.Kind = "other"
	foreignID := cardOfPair(tid+3, cd{s: native.StateReady}, lk{s: native.StateReady})
	foreignID.ID = "native:not-computed"

	tasks := []client.Task{taskOf(tid, tk{col: cReady}), taskOf(tid+1, tk{}), taskOf(tid+2, tk{}), taskOf(tid+3, tk{})}
	p := PlanStatus(sc.input([]*native.Issue{foreignID, otherKind, otherBoard, noLink, own}, tasks))
	if len(p.Items) != 2 || p.Items[0].TaskID != tid || p.Items[1].TaskID != tid+1 || len(p.Skipped) != 0 {
		t.Fatalf("plan = %d items, skipped %v: only the cards with an active link are planned", len(p.Items), p.Skipped)
	}
	if moved := p.Items[1]; moved.Board != bid || moved.Link.BoardID != bid {
		t.Fatalf("own board = %d, link board = %d, want %d", moved.Board, moved.Link.BoardID, bid)
	}
}

func TestPlan_ItemsGoByAscendingTask(t *testing.T) {
	sc := newScene()
	var cards []*native.Issue
	var tasks []client.Task
	for _, id := range []int64{5009, 5003, 5007} {
		cards = append(cards, cardOfPair(id, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady}))
		tasks = append(tasks, taskOf(id, tk{col: cReady}))
	}
	p := PlanStatus(sc.input(cards, tasks))
	var got []int64
	for _, it := range p.Items {
		got = append(got, it.TaskID)
	}
	if fmt.Sprint(got) != "[5003 5007 5009]" {
		t.Fatalf("order = %v", got)
	}
}

// ---- С-1 -------------------------------------------------------------------

func TestPlan_S1_ForcedDoneOfEachStateNotInWorkWhenTheTaskIsCompleted(t *testing.T) {
	// ФТ-9.1: each of the four states "not in work" goes to done with the reason
	// weeek_completed and nothing is written to WEEEK.
	for _, s := range []string{native.StateInbox, native.StateBacklog, native.StateReady, native.StateWaitingDeps} {
		t.Run(s, func(t *testing.T) {
			it := newScene().one(t, cd{s: s}, lk{s: s, col: cReady}, tk{col: cReady, done: true})
			wantRows(t, it, Row1)
			wantBucket(t, it, BucketForcedDone, "")
			wantNative(t, it, ActMove, s, native.StateDone, tracker.ReasonWeeekCompleted)
			wantWrite(t, it, 0, FlagKeep)
			wantStage(t, it, StageA)
			wantLink(t, it, native.StateDone, cReady, true)
		})
	}
}

func TestPlan_S1_ForcedDoneByTheColumnOfDoneLeavesTheFlagAsRead(t *testing.T) {
	it := newScene().one(t, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady}, tk{col: cDone, done: false})
	wantRows(t, it, Row1)
	wantNative(t, it, ActMove, native.StateReady, native.StateDone, tracker.ReasonWeeekCompleted)
	wantLink(t, it, native.StateDone, cDone, false) // the flag is not set in WEEEK: the link says what was read
	wantWrite(t, it, 0, FlagKeep)
}

func TestPlan_S1_TheStatesInWorkAreNotClosed(t *testing.T) {
	// ФТ-9.2: each of the other states stays as it is, and so does a state the
	// operator made up.
	sc := newScene()
	sc.board.States = append(sc.board.States, native.State{Name: "qa", Display: "QA"})
	for _, s := range []string{native.StateInProgress, native.StateAwaitingInput, native.StateReview, native.StateBlocked, native.StateDone, "qa"} {
		t.Run(s, func(t *testing.T) {
			it := sc.one(t, cd{s: s}, lk{s: s, col: cProg}, tk{col: cProg, done: true})
			if it.Fired(Row1) || it.Act != ActNone {
				t.Fatalf("the card in %q was closed: rows %v", s, it.Rows)
			}
			wantRows(t, it, Row3)
			wantBucket(t, it, BucketUnchanged, "")
		})
	}
}

func TestPlan_S1_TheTaskAlreadyInTheColumnOfDoneDoesNotMoveACardInWork(t *testing.T) {
	// The rule looks at the position of a card not in work only: a card in
	// progress whose task lies in done is left alone (С-3).
	it := newScene().one(t, cd{s: native.StateInProgress}, lk{s: native.StateInProgress, col: cDone}, tk{col: cDone})
	wantRows(t, it, Row3)
	wantNoNative(t, it)
}

func TestPlan_S1_WithoutDoneOnTheBoardTheRuleDoesNotApplyAndIsNotAnError(t *testing.T) {
	sc := newScene()
	var states []native.State
	for _, s := range sc.board.States {
		if s.Name != native.StateDone {
			states = append(states, s)
		}
	}
	sc.board.States = states
	sc.without(native.StateDone)
	it := sc.one(t, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady}, tk{col: cReady, done: true})
	wantRows(t, it, Row3)
	wantNoNative(t, it)
}

func TestPlan_S1_DoesNotDependOnTheMapOrOnAConflict(t *testing.T) {
	// A map without rows still closes by the flag; a card just moved to ready by
	// a decision, whose task was moved elsewhere and completed, is closed with no
	// time read.
	sc := newScene()
	sc.mapping = nil
	it := sc.one(t, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady}, tk{col: cReady, done: true})
	wantRows(t, it, Row1)

	it = newScene().one(t, cd{s: native.StateReady, at: tOld}, lk{s: native.StateBacklog, col: cBacklog}, tk{col: cProg, done: true, at: tNew})
	if it.CardClass != K1 || it.TaskClass != Z1 {
		t.Fatalf("classes = %s %s, want K1 Z1", it.CardClass, it.TaskClass)
	}
	wantRows(t, it, Row1)
	if it.Decision != nil {
		t.Fatalf("a conflict was resolved: the forced done reads no time")
	}
}

func TestPlan_S1_AMachineMoveToANotInWorkStateIsClosedAllTheSame(t *testing.T) {
	it := newScene().one(t, cd{s: native.StateReady, reason: tracker.ReasonUnlaunchable}, lk{s: native.StateInProgress, col: cProg}, tk{col: cProg, done: true})
	wantRows(t, it, Row1)
}

// ---- С-2 -------------------------------------------------------------------

func TestPlan_S2_AReopenedCardIsNotClosedAgainBeforeTheProjectionRuns(t *testing.T) {
	// ФТ-10: done reopened to ready by an operator, the task completed: the
	// projection clears the flag and moves the task to the column of ready; the
	// forced done is checked on the values after those writes, and does not fire.
	it := newScene().one(t, cd{s: native.StateReady, at: tMid}, lk{s: native.StateDone, col: cDone, done: true}, tk{col: cDone, done: true, at: tOld})
	if it.CardClass != K1 {
		t.Fatalf("class = %s", it.CardClass)
	}
	wantRows(t, it, Row2, Row10)
	wantBucket(t, it, BucketMoved, MoveToWeeek)
	wantWrite(t, it, cReady, FlagClear)
	wantStage(t, it, StageB)
	wantNoNative(t, it)
	wantLink(t, it, native.StateReady, cReady, false)
	if it.ForcedAfterWrite {
		t.Fatalf("the reopened card is to be forced done after the writes")
	}
}

func TestPlan_S2_ReopenedIntoAStateWithoutAColumnWhileTheTaskLiesInDone_ClosesAgainAfterTheWrite(t *testing.T) {
	// ОВ-5.6: inbox has no column, the task lies in the column of done: the
	// flag is cleared and the task, still in the column of done, is completed,
	// so the card goes to done once more, after the write.
	it := newScene().one(t, cd{s: native.StateInbox, at: tMid}, lk{s: native.StateDone, col: cDone, done: true}, tk{col: cDone, done: true, at: tOld})
	wantRows(t, it, Row2, Row10, Row1)
	wantBucket(t, it, BucketForcedDone, "")
	wantWrite(t, it, 0, FlagClear)
	wantNative(t, it, ActMove, native.StateInbox, native.StateDone, tracker.ReasonWeeekCompleted)
	if !it.ForcedAfterWrite {
		t.Fatalf("the move to done must follow the confirmed write")
	}
	wantStage(t, it, StageB)
	wantLink(t, it, native.StateDone, cDone, false)
}

func TestPlan_S2_TheRecheckWithNothingToWriteIsStageA(t *testing.T) {
	// The flag is already clear: no write, and the card closes at once.
	it := newScene().one(t, cd{s: native.StateInbox, at: tMid}, lk{s: native.StateDone, col: cDone}, tk{col: cDone})
	wantRows(t, it, Row2, Row10, Row1)
	wantStage(t, it, StageA)
	if it.ForcedAfterWrite {
		t.Fatalf("ForcedAfterWrite with no write")
	}
}

func TestPlan_S2_AReopenedParkedCardLeftOutOfWorkIsClosedOnlyWhenTheTaskIsCompleted(t *testing.T) {
	// blocked reopened to ready by an operator: the task is not completed, so
	// the card stays in ready (ФТ-10: not back to done until the task is done).
	it := newScene().one(t, cd{s: native.StateReady, at: tMid}, lk{s: native.StateBlocked, col: cBlocked}, tk{col: cBlocked})
	wantRows(t, it, Row10) // С-1 does not apply, so nothing is deferred
	wantNoNative(t, it)
}

// ---- С-3 -------------------------------------------------------------------

func TestPlan_S3_NothingMovedWritesNothing(t *testing.T) {
	// НФТ-2 at the plan: a pair at rest is С-3 and writes nothing, in either
	// stage.
	it := newScene().one(t, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady}, tk{col: cReady})
	wantRows(t, it, Row3)
	wantBucket(t, it, BucketUnchanged, "")
	wantNoNative(t, it)
	wantWrite(t, it, 0, FlagKeep)
	wantStage(t, it, StageA)
	if !it.Link.Equal(it.Card.BoardLink) {
		t.Fatalf("the link changes at rest: %+v → %+v", *it.Card.BoardLink, it.Link)
	}
}

func TestPlan_S3_ATaskMovedToAColumnWithoutAStateDoesNotMoveTheCard(t *testing.T) {
	// ФТ-4.2.
	for name, col := range map[string]int64{"a column no row names": cNone, "a task without a column": 0} {
		t.Run(name, func(t *testing.T) {
			it := newScene().one(t, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady}, tk{col: col})
			wantRows(t, it, Row3)
			if it.TaskClass != Z2 {
				t.Fatalf("task class = %s, want Z2", it.TaskClass)
			}
			wantBucket(t, it, BucketUnchanged, "")
			wantNoNative(t, it)
			wantLink(t, it, native.StateReady, col, false) // the column is accepted
		})
	}
}

func TestPlan_S3_TheShiftOfAColumnThatIsGoneIsNotAHumanDecision(t *testing.T) {
	// The agreed column was deleted from the WEEEK board and WEEEK laid the
	// tasks into another one: the cards do not follow (ОВ-5.5).
	it := newScene().one(t, cd{s: native.StateReady}, lk{s: native.StateReady, col: cGone}, tk{col: cProg})
	if it.TaskClass != Z2 {
		t.Fatalf("task class = %s, want Z2: c0 is not a column of the board", it.TaskClass)
	}
	wantRows(t, it, Row3)
	wantNoNative(t, it)
	wantLink(t, it, native.StateReady, cProg, false)
}

func TestPlan_S3_AMachineMoveOfTheCardIsAcceptedWithoutAWrite(t *testing.T) {
	it := newScene().one(t, cd{s: native.StateBacklog, reason: tracker.ReasonUnlaunchable}, lk{s: native.StateReady, col: cReady}, tk{col: cReady})
	if it.CardClass != K2 {
		t.Fatalf("card class = %s, want K2", it.CardClass)
	}
	wantRows(t, it, Row3)
	wantBucket(t, it, BucketSkippedMachine, "")
	wantNoNative(t, it)
	wantWrite(t, it, 0, FlagKeep)
	wantLink(t, it, native.StateBacklog, cReady, false)
}

func TestPlan_S3_AnEchoOfTheIntegrationIsAcceptedNotProjectedBack(t *testing.T) {
	for _, reason := range []string{tracker.ReasonWeeekMoved, tracker.ReasonWeeekCompleted} {
		it := newScene().one(t, cd{s: native.StateDone, reason: reason}, lk{s: native.StateReady, col: cReady}, tk{col: cReady})
		if it.CardClass != K3 {
			t.Fatalf("card class = %s, want K3 for %q", it.CardClass, reason)
		}
		wantRows(t, it, Row3)
		wantBucket(t, it, BucketUnchanged, "")
		wantWrite(t, it, 0, FlagKeep)
		wantLink(t, it, native.StateDone, cReady, false)
	}
}

func TestPlan_S3_OnlyTheFlagChangedIsAcceptedOnACardInWork(t *testing.T) {
	it := newScene().one(t, cd{s: native.StateInProgress}, lk{s: native.StateInProgress, col: cProg}, tk{col: cProg, done: true})
	if it.TaskClass != Z3 {
		t.Fatalf("task class = %s, want Z3", it.TaskClass)
	}
	wantRows(t, it, Row3)
	wantNoNative(t, it)
	wantLink(t, it, native.StateInProgress, cProg, true)
}

// ---- С-4 -------------------------------------------------------------------

func TestPlan_S4_BothSidesSayTheSameAndNothingIsWritten(t *testing.T) {
	// The card is echo of an earlier move, and the task was moved to that very
	// column: equal values.
	it := newScene().one(t, cd{s: native.StateReady, reason: tracker.ReasonWeeekMoved}, lk{s: native.StateBacklog, col: cBacklog}, tk{col: cReady})
	if it.TaskClass != Z1 {
		t.Fatalf("task class = %s", it.TaskClass)
	}
	wantRows(t, it, Row4)
	wantBucket(t, it, BucketUnchanged, "")
	wantNoNative(t, it)
	wantLink(t, it, native.StateReady, cReady, false)
}

// ---- С-5 -------------------------------------------------------------------

func TestPlan_S5_ATaskMovedIsCarriedToTheCardWithTheReasonWeeekMoved(t *testing.T) {
	// ФТ-7.1: backlog → ready in WEEEK.
	it := newScene().one(t, cd{s: native.StateBacklog}, lk{s: native.StateBacklog, col: cBacklog}, tk{col: cReady})
	wantRows(t, it, Row5)
	wantBucket(t, it, BucketMoved, MoveToCard)
	wantNative(t, it, ActMove, native.StateBacklog, native.StateReady, tracker.ReasonWeeekMoved)
	wantWrite(t, it, 0, FlagKeep)
	wantStage(t, it, StageA)
	wantLink(t, it, native.StateReady, cReady, false)
}

func TestPlan_S5_ATaskMovedToDoneClosesACardInWorkByTheCommonRule(t *testing.T) {
	// A card in progress, the task moved to the column of done with the flag
	// set: the card goes to done by the reason weeek_moved, no write.
	it := newScene().one(t, cd{s: native.StateInProgress}, lk{s: native.StateInProgress, col: cProg}, tk{col: cDone, done: true})
	wantRows(t, it, Row5)
	wantNative(t, it, ActMove, native.StateInProgress, native.StateDone, tracker.ReasonWeeekMoved)
	wantStage(t, it, StageA)
	wantLink(t, it, native.StateDone, cDone, true)
}

func TestPlan_S5_ParkingToParkingIsAnOrdinaryMove(t *testing.T) {
	// terminal → terminal resurrects no work: an ordinary move, not a reopen.
	it := newScene().one(t, cd{s: native.StateBlocked}, lk{s: native.StateBlocked, col: cBlocked}, tk{col: cDone, done: true})
	wantRows(t, it, Row5)
	wantNative(t, it, ActMove, native.StateBlocked, native.StateDone, tracker.ReasonWeeekMoved)
}

func TestPlan_S5_ACardMovedByTheMachineStillFollowsTheTaskThatMoved(t *testing.T) {
	it := newScene().one(t, cd{s: native.StateBacklog, reason: tracker.ReasonUnlaunchable}, lk{s: native.StateInProgress, col: cProg}, tk{col: cReady})
	if it.CardClass != K2 {
		t.Fatalf("card class = %s", it.CardClass)
	}
	wantRows(t, it, Row5)
	wantNative(t, it, ActMove, native.StateBacklog, native.StateReady, tracker.ReasonWeeekMoved)
}

// ---- С-6 -------------------------------------------------------------------

func TestPlan_S6_ATaskMovedOutOfDoneDoesNotReopenTheCardAndIsAlignedBack(t *testing.T) {
	// ФТ-10.1, ФТ-7.5: done and the task in ready: the card stays done, the task
	// goes back to the column of done, the flag is set again when a person
	// cleared it, and the refusal is recorded.
	it := newScene().one(t, cd{s: native.StateDone}, lk{s: native.StateDone, col: cDone, done: true}, tk{col: cReady, done: false})
	wantRows(t, it, Row6)
	wantBucket(t, it, BucketRefused, "")
	wantNoNative(t, it)
	wantWrite(t, it, cDone, FlagSet)
	wantStage(t, it, StageB)
	wantRefusal(t, it, native.StateDone, native.StateReady, cReady, ReasonExitFromDone)
	wantLink(t, it, native.StateDone, cDone, true)
}

func TestPlan_S6_TheFlagIsRestoredOnlyWhenAPersonClearedIt(t *testing.T) {
	// The card was done by a plain move, the flag was never set: only the column
	// is aligned.
	it := newScene().one(t, cd{s: native.StateDone}, lk{s: native.StateDone, col: cDone}, tk{col: cReady})
	wantRows(t, it, Row6)
	wantWrite(t, it, cDone, FlagKeep)
	wantLink(t, it, native.StateDone, cDone, false)
}

func TestPlan_S6_WithoutARowForDoneTheRefusalIsRecordedAndNothingIsWritten(t *testing.T) {
	it := newScene().without(native.StateDone).one(t, cd{s: native.StateDone}, lk{s: native.StateDone, col: cDone}, tk{col: cReady})
	wantRows(t, it, Row6)
	wantBucket(t, it, BucketRefused, "")
	wantWrite(t, it, 0, FlagKeep)
	wantStage(t, it, StageA)
	wantRefusal(t, it, native.StateDone, native.StateReady, cReady, ReasonExitFromDone)
	wantLink(t, it, native.StateDone, cReady, false) // the task stays where the person put it
}

func TestPlan_S6_ACardOfTheMachineIsNotProjectedAndNotAligned(t *testing.T) {
	it := newScene().one(t, cd{s: native.StateDone, reason: tracker.ReasonUnlaunchable}, lk{s: native.StateInProgress, col: cProg}, tk{col: cReady})
	if it.CardClass != K2 {
		t.Fatalf("card class = %s", it.CardClass)
	}
	wantRows(t, it, Row6)
	wantWrite(t, it, 0, FlagKeep)
	wantStage(t, it, StageA)
	wantRefusal(t, it, native.StateDone, native.StateReady, cReady, ReasonExitFromDone)
}

// ---- С-7 -------------------------------------------------------------------

func TestPlan_S7_AParkedCardWhoseTaskLeftTheParkingIsReopened(t *testing.T) {
	// ФТ-7.2: blocked, the task moved to ready, the card not touched.
	it := newScene().one(t, cd{s: native.StateBlocked}, lk{s: native.StateBlocked, col: cBlocked}, tk{col: cReady})
	if it.CardClass != K0 {
		t.Fatalf("card class = %s", it.CardClass)
	}
	wantRows(t, it, Row7)
	wantBucket(t, it, BucketMoved, MoveReopen)
	wantNative(t, it, ActReopen, native.StateBlocked, native.StateReady, "")
	wantWrite(t, it, 0, FlagKeep)
	wantStage(t, it, StageA)
	wantLink(t, it, native.StateReady, cReady, false)
	wantNoRefusal(t, it)
}

func TestPlan_S7_TheRefusalBlockIsErasedInTheWriteThatAdvancesTheLinkOffTheState(t *testing.T) {
	old := &native.BoardLinkConflict{From: native.StateBlocked, To: native.StateReady, ColumnID: cReady, Reason: ReasonCardAlsoMoved, At: tOld}
	it := newScene().one(t, cd{s: native.StateBlocked}, lk{s: native.StateBlocked, col: cReady, conflict: old}, tk{col: cReady})
	// Nothing moved: at rest the block stays.
	wantRows(t, it, Row3)
	if it.Link.Conflict == nil || !it.Link.Conflict.Equal(old) {
		t.Fatalf("the block did not survive a pass at rest: %+v", it.Link.Conflict)
	}
	// The card is reopened by the operator: the block goes in the write that
	// advances the state.
	it = newScene().one(t, cd{s: native.StateReady, at: tMid}, lk{s: native.StateBlocked, col: cReady, conflict: old}, tk{col: cReady})
	if it.Link.Conflict != nil {
		t.Fatalf("the block survived the card leaving %q: %+v", old.From, it.Link.Conflict)
	}
}

// ---- С-8 -------------------------------------------------------------------

func TestPlan_S8_AParkedCardWithACompletedTaskStaysParked(t *testing.T) {
	// ФТ-7.4: the task is completed, so the reopen would be closed again by the
	// forced done: refused. Without a row for blocked nothing is aligned.
	it := newScene().without(native.StateBlocked).one(t, cd{s: native.StateBlocked}, lk{s: native.StateBlocked, col: cBlocked}, tk{col: cReady, done: true})
	wantRows(t, it, Row8)
	wantBucket(t, it, BucketRefused, "")
	wantNoNative(t, it)
	wantWrite(t, it, 0, FlagKeep)
	wantStage(t, it, StageA)
	wantRefusal(t, it, native.StateBlocked, native.StateReady, cReady, ReasonTaskCompleted)
}

func TestPlan_S8_AParkedCardTheMachineMovedStaysParkedAndIsNotAligned(t *testing.T) {
	// ФТ-7.3: the card moved too (K2): refused; the machine's value is not
	// projected, so the task stays where the person put it.
	it := newScene().one(t, cd{s: native.StateBlocked, reason: tracker.ReasonLaunchRefused}, lk{s: native.StateInProgress, col: cProg}, tk{col: cReady})
	if it.CardClass != K2 {
		t.Fatalf("card class = %s", it.CardClass)
	}
	wantRows(t, it, Row8)
	wantWrite(t, it, 0, FlagKeep)
	wantRefusal(t, it, native.StateBlocked, native.StateReady, cReady, ReasonCardAlsoMoved)
}

func TestPlan_S8_AnEchoOfTheIntegrationAlsoMakesTheExitRefusedAndTheTaskIsAligned(t *testing.T) {
	it := newScene().one(t, cd{s: native.StateBlocked, reason: tracker.ReasonWeeekMoved}, lk{s: native.StateInProgress, col: cProg}, tk{col: cReady})
	if it.CardClass != K3 {
		t.Fatalf("card class = %s", it.CardClass)
	}
	wantRows(t, it, Row8)
	wantWrite(t, it, cBlocked, FlagKeep)
	wantStage(t, it, StageB)
	wantRefusal(t, it, native.StateBlocked, native.StateReady, cReady, ReasonCardAlsoMoved)
	wantLink(t, it, native.StateBlocked, cBlocked, false)
}

func TestPlan_S8_TheUpperReasonOfTheTableWinsWhenTwoApply(t *testing.T) {
	// The task is completed and the card also moved: the reason of the
	// completed task, which stands higher in the table.
	it := newScene().without(native.StateBlocked).one(t, cd{s: native.StateBlocked, reason: tracker.ReasonWeeekMoved}, lk{s: native.StateInProgress, col: cProg}, tk{col: cReady, done: true})
	wantRows(t, it, Row8)
	wantRefusal(t, it, native.StateBlocked, native.StateReady, cReady, ReasonTaskCompleted)
}

func TestPlan_S8_ASameRefusalKeepsTheStoredBlockAndItsFirstTime(t *testing.T) {
	// A block the pass would write again, equal in from, to and column: the
	// stored one stays, with its first At, so the card is not rewritten
	// (spec: "Запись отказа на карточке").
	old := &native.BoardLinkConflict{From: native.StateBlocked, To: native.StateReady, ColumnID: cReady, Reason: ReasonCardAlsoMoved, At: tOld}
	it := newScene().without(native.StateBlocked).one(t, cd{s: native.StateBlocked, reason: tracker.ReasonUnlaunchable}, lk{s: native.StateInProgress, col: cProg, conflict: old}, tk{col: cReady})
	wantRows(t, it, Row8)
	if !it.Link.Conflict.At.Equal(tOld) {
		t.Fatalf("At = %v, want the first one %v", it.Link.Conflict.At, tOld)
	}
}

// ---- С-9 -------------------------------------------------------------------

func TestPlan_S9_AFlagAPersonClearedOnADoneCardIsSetAgain(t *testing.T) {
	// ФТ-10: only the flag changed on a done card.
	it := newScene().one(t, cd{s: native.StateDone}, lk{s: native.StateDone, col: cDone, done: true}, tk{col: cDone, done: false})
	if it.TaskClass != Z3 {
		t.Fatalf("task class = %s", it.TaskClass)
	}
	wantRows(t, it, Row3, Row9)
	wantBucket(t, it, BucketRefused, "")
	wantWrite(t, it, 0, FlagSet)
	wantStage(t, it, StageB)
	wantNoRefusal(t, it) // not a refused move: no block on the card
	wantLink(t, it, native.StateDone, cDone, true)
}

func TestPlan_S9_AFlagNeverSetIsAcceptedNotRestored(t *testing.T) {
	it := newScene().one(t, cd{s: native.StateDone}, lk{s: native.StateDone, col: cDone}, tk{col: cDone, done: true})
	wantRows(t, it, Row3)
	wantBucket(t, it, BucketUnchanged, "")
	wantLink(t, it, native.StateDone, cDone, true)
}

func TestPlan_S9_AlsoAfterACardWasMovedToDoneByTheTask(t *testing.T) {
	// The task moved to the column of done and the flag was cleared in the same
	// breath: the card goes to done (С-5) and the flag is set again (С-9).
	it := newScene().one(t, cd{s: native.StateInProgress}, lk{s: native.StateInProgress, col: cProg, done: true}, tk{col: cDone, done: false})
	wantRows(t, it, Row5, Row9)
	wantNative(t, it, ActMove, native.StateInProgress, native.StateDone, tracker.ReasonWeeekMoved)
	wantWrite(t, it, 0, FlagSet)
	wantBucket(t, it, BucketRefused, "")
	wantLink(t, it, native.StateDone, cDone, true)
}

func TestPlan_S9_ACardOfTheMachineIsNotProjected(t *testing.T) {
	it := newScene().one(t, cd{s: native.StateDone, reason: tracker.ReasonUnlaunchable}, lk{s: native.StateDone, col: cDone, done: true}, tk{col: cDone})
	wantRows(t, it, Row3)
	wantWrite(t, it, 0, FlagKeep)
	wantLink(t, it, native.StateDone, cDone, false)
}

// ---- С-10 ------------------------------------------------------------------

func TestPlan_S10_ACardMovedByADecisionIsProjectedIntoItsColumn(t *testing.T) {
	// ФТ-6.1: ready → in_progress.
	it := newScene().one(t, cd{s: native.StateInProgress}, lk{s: native.StateReady, col: cReady}, tk{col: cReady})
	if it.CardClass != K1 || it.TaskClass != Z0 {
		t.Fatalf("classes = %s %s", it.CardClass, it.TaskClass)
	}
	wantRows(t, it, Row10)
	wantBucket(t, it, BucketMoved, MoveToWeeek)
	wantWrite(t, it, cProg, FlagKeep)
	wantNoNative(t, it)
	wantStage(t, it, StageB)
	wantLink(t, it, native.StateInProgress, cProg, false)
}

func TestPlan_S10_AStateWithoutAColumnWritesNothing(t *testing.T) {
	// ФТ-4.1: a card moved into a state no row maps: 0 writes, and the link
	// takes the state.
	it := newScene().one(t, cd{s: native.StateReview}, lk{s: native.StateReady, col: cReady}, tk{col: cReady})
	wantRows(t, it, Row10)
	wantBucket(t, it, BucketUnchanged, "")
	wantWrite(t, it, 0, FlagKeep)
	wantStage(t, it, StageA)
	wantLink(t, it, native.StateReview, cReady, false)
}

func TestPlan_S10_AColumnThatIsGoneIsNotWritten(t *testing.T) {
	// The row of ready names a column the board no longer has: nothing is
	// written, the move is recorded as skipped and waits: the agreed state does
	// not advance (ФТ-5).
	sc := newScene()
	sc.columns = []int64{cBacklog, cProg, cDone, cBlocked, cNone}
	it := sc.one(t, cd{s: native.StateReady}, lk{s: native.StateBacklog, col: cBacklog}, tk{col: cBacklog})
	wantRows(t, it, Row10)
	wantWrite(t, it, 0, FlagKeep)
	wantBucket(t, it, BucketSkippedColumn, "")
	wantLink(t, it, native.StateBacklog, cBacklog, false)
	want := binding.DegradedSkip{TaskID: tid, BoardTitle: "Board", ColumnName: colName(cReady), Reason: binding.SkipColumnAbsent}
	if it.Skip == nil || *it.Skip != want {
		t.Fatalf("skip = %+v, want %+v", it.Skip, want)
	}
}

func TestPlan_S10_AStateThatIsGoneFromTheBoardMapsNothing(t *testing.T) {
	sc := newScene()
	var states []native.State
	for _, s := range sc.board.States {
		if s.Name != native.StateReview {
			states = append(states, s)
		}
	}
	sc.board.States = states
	sc.mapping = append(sc.mapping, binding.MapRow{State: native.StateReview, ColumnID: cNone})
	// A task lying in the column of the deleted state expresses nothing.
	it := sc.one(t, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady}, tk{col: cNone})
	wantRows(t, it, Row3)
	if it.TaskClass != Z2 {
		t.Fatalf("task class = %s, want Z2", it.TaskClass)
	}
}

func TestPlan_S10_DoneSetsTheFlagWhetherOrNotDoneHasAColumn(t *testing.T) {
	// ФТ-15.1: in_progress → done writes the column of done and the flag.
	it := newScene().one(t, cd{s: native.StateDone}, lk{s: native.StateInProgress, col: cProg}, tk{col: cProg})
	wantRows(t, it, Row10)
	wantWrite(t, it, cDone, FlagSet)
	wantLink(t, it, native.StateDone, cDone, true)
	// Without a row for done the flag is still set.
	it = newScene().without(native.StateDone).one(t, cd{s: native.StateDone}, lk{s: native.StateInProgress, col: cProg}, tk{col: cProg})
	wantWrite(t, it, 0, FlagSet)
	wantLink(t, it, native.StateDone, cProg, true)
}

func TestPlan_S10_AReopenClearsTheFlagFirstThenMovesTheColumn(t *testing.T) {
	// ФТ-15.2: the reopen to ready gives the column of ready and a clear flag; the
	// plan holds both targets, the order is the executor's.
	it := newScene().one(t, cd{s: native.StateReady}, lk{s: native.StateDone, col: cDone, done: true}, tk{col: cDone, done: true})
	wantRows(t, it, Row2, Row10)
	wantWrite(t, it, cReady, FlagClear)
	wantLink(t, it, native.StateReady, cReady, false)
}

func TestPlan_S10_EqualValuesAreNotWritten(t *testing.T) {
	// ФТ-6.2: the card moved into the state whose column the task is in already.
	it := newScene().one(t, cd{s: native.StateReady}, lk{s: native.StateBacklog, col: cBacklog}, tk{col: cBacklog})
	wantRows(t, it, Row10)
	wantWrite(t, it, cReady, FlagKeep)
	// The task is in ready's column by the time the pass reads it, but the agreed
	// column is the old one: that is С-11, still nothing to write.
	it = newScene().one(t, cd{s: native.StateReady}, lk{s: native.StateBacklog, col: cBacklog}, tk{col: cReady})
	wantRows(t, it, Row11)
	wantBucket(t, it, BucketUnchanged, "")
	wantWrite(t, it, 0, FlagKeep)
	wantStage(t, it, StageA)
}

func TestPlan_S10_AColumnWithoutAStateTheTaskWasLeftInIsOverwrittenByTheProjection(t *testing.T) {
	// ФТ-4/ФТ-6: the task a person left in a column without a state is moved to
	// the column of the card's state when the card moves.
	it := newScene().one(t, cd{s: native.StateReady}, lk{s: native.StateBacklog, col: cBacklog}, tk{col: cNone})
	if it.TaskClass != Z2 {
		t.Fatalf("task class = %s", it.TaskClass)
	}
	wantRows(t, it, Row10)
	wantWrite(t, it, cReady, FlagKeep)
}

func TestPlan_S10_ATaskOnlyRenamedChangesNothing(t *testing.T) {
	// ФТ-13.1: the plan reads neither the title nor the time of the task when
	// one side moved; and a renamed task alone is not a shift.
	renamed := tk{col: cReady, at: tNew}
	it := newScene().one(t, cd{s: native.StateReady, at: tOld}, lk{s: native.StateReady, col: cReady}, renamed)
	wantRows(t, it, Row3)
	wantNoNative(t, it)
	wantWrite(t, it, 0, FlagKeep)

	// A card moved and the task edited afterwards: the edit does not cancel the
	// move (one-sided shift: times are not read).
	it = newScene().one(t, cd{s: native.StateInProgress, at: tOld}, lk{s: native.StateReady, col: cReady}, tk{col: cReady, at: tNew})
	wantRows(t, it, Row10)
	wantWrite(t, it, cProg, FlagKeep)
	if it.Decision != nil {
		t.Fatalf("a time was read for a one-sided shift")
	}
}

// ---- С-11 ------------------------------------------------------------------

func TestPlan_S11_TheStatesAreEqualOnlyTheFlagIsProjected(t *testing.T) {
	// The card went to done and the person moved the task to the column of done
	// without the flag: the column is equal, the flag is written.
	it := newScene().one(t, cd{s: native.StateDone}, lk{s: native.StateInProgress, col: cProg}, tk{col: cDone})
	wantRows(t, it, Row11)
	wantBucket(t, it, BucketMoved, MoveToWeeek)
	wantWrite(t, it, 0, FlagSet)
	wantLink(t, it, native.StateDone, cDone, true)
}

// ---- С-12 ------------------------------------------------------------------

func TestPlan_S12_ACardParkedByADecisionStaysParkedWhenTheTaskLeftTheParking(t *testing.T) {
	// ФТ-7.3 (K1): the operator parked the card and the task was moved to ready:
	// refused and aligned to the column of blocked.
	it := newScene().one(t, cd{s: native.StateBlocked}, lk{s: native.StateInProgress, col: cProg}, tk{col: cReady})
	if it.CardClass != K1 || it.TaskClass != Z1 {
		t.Fatalf("classes = %s %s", it.CardClass, it.TaskClass)
	}
	wantRows(t, it, Row12)
	wantBucket(t, it, BucketRefused, "")
	wantNoNative(t, it)
	wantWrite(t, it, cBlocked, FlagKeep)
	wantRefusal(t, it, native.StateBlocked, native.StateReady, cReady, ReasonCardAlsoMoved)
	wantLink(t, it, native.StateBlocked, cBlocked, false)
}

func TestPlan_S12_ACardClosedByADecisionStaysDoneAndTheFlagIsSet(t *testing.T) {
	it := newScene().one(t, cd{s: native.StateDone}, lk{s: native.StateInProgress, col: cProg}, tk{col: cReady})
	wantRows(t, it, Row12)
	wantWrite(t, it, cDone, FlagSet)
	wantRefusal(t, it, native.StateDone, native.StateReady, cReady, ReasonExitFromDone)
}

func TestPlan_S12_WithoutARowForTheStateTheTaskStaysWhereThePersonPutIt(t *testing.T) {
	it := newScene().without(native.StateBlocked).one(t, cd{s: native.StateBlocked}, lk{s: native.StateInProgress, col: cProg}, tk{col: cReady})
	wantRows(t, it, Row12)
	wantWrite(t, it, 0, FlagKeep)
	wantStage(t, it, StageA)
	wantLink(t, it, native.StateBlocked, cReady, false)
}

// ---- С-13 ------------------------------------------------------------------

// conflictPair is a card moved by a decision to in_progress and the task moved
// to the column of ready, from the agreed backlog.
func conflictPair(t *testing.T, sc *scene, cardT, taskT time.Time) *Item {
	t.Helper()
	return sc.one(t, cd{s: native.StateInProgress, at: cardT}, lk{s: native.StateBacklog, col: cBacklog}, tk{col: cReady, at: taskT})
}

func TestPlan_S13_TheNewerMoveWins_TheCardWhenItIsLater(t *testing.T) {
	// ФТ-8.1: both sides, different times, the later is the card: projection.
	it := conflictPair(t, newScene(), tNew, tMid)
	wantRows(t, it, Row13)
	wantBucket(t, it, BucketConflicts, "")
	if d := it.Decision; d == nil || d.Winner != WinnerCard || d.Basis != BasisNewer {
		t.Fatalf("decision = %+v, want card/newer", d)
	}
	wantNoNative(t, it)
	wantWrite(t, it, cProg, FlagKeep)
	wantStage(t, it, StageB)
	wantLink(t, it, native.StateInProgress, cProg, false)
}

func TestPlan_S13_TheNewerMoveWins_WEEEKWhenItIsLater(t *testing.T) {
	// ФТ-8.1: the later is the task: the card goes to its state with weeek_moved.
	it := conflictPair(t, newScene(), tMid, tNew)
	wantRows(t, it, Row13)
	wantBucket(t, it, BucketConflicts, "")
	if d := it.Decision; d == nil || d.Winner != WinnerWeeek || d.Basis != BasisNewer {
		t.Fatalf("decision = %+v, want weeek/newer", d)
	}
	wantNative(t, it, ActMove, native.StateInProgress, native.StateReady, tracker.ReasonWeeekMoved)
	wantWrite(t, it, 0, FlagKeep)
	wantStage(t, it, StageA)
	wantLink(t, it, native.StateReady, cReady, false)
}

func TestPlan_S13_ATieGoesToWEEEK(t *testing.T) {
	// ФТ-8.2.
	it := conflictPair(t, newScene(), tMid, tMid)
	if d := it.Decision; d == nil || d.Winner != WinnerWeeek || d.Basis != BasisTie {
		t.Fatalf("decision = %+v, want weeek/tie", d)
	}
	wantNative(t, it, ActMove, native.StateInProgress, native.StateReady, tracker.ReasonWeeekMoved)
}

func TestPlan_S13_AnUnknownTimeGoesToWEEEK(t *testing.T) {
	// ФТ-8.2: the time of the task is missing, or the card's is zero.
	for name, times := range map[string][2]time.Time{
		"task time unknown": {tNew, {}},
		"card time unknown": {{}, tOld},
		"both unknown":      {{}, {}},
	} {
		t.Run(name, func(t *testing.T) {
			it := conflictPair(t, newScene(), times[0], times[1])
			if d := it.Decision; d == nil || d.Winner != WinnerWeeek || d.Basis != BasisUnknownTime {
				t.Fatalf("decision = %+v, want weeek/unknown_time", d)
			}
			wantNative(t, it, ActMove, native.StateInProgress, native.StateReady, tracker.ReasonWeeekMoved)
		})
	}
}

func TestPlan_S13_ATimeInTheFutureIsComparedAsIs(t *testing.T) {
	it := conflictPair(t, newScene(), tNew, tNew.Add(100*365*24*time.Hour))
	if d := it.Decision; d.Winner != WinnerWeeek || d.Basis != BasisNewer {
		t.Fatalf("decision = %+v, want weeek/newer: a future task time wins", d)
	}
	it = conflictPair(t, newScene(), tNew, tOld.Add(-100*365*24*time.Hour))
	if d := it.Decision; d.Winner != WinnerCard || d.Basis != BasisNewer {
		t.Fatalf("decision = %+v, want card/newer: an earlier task time loses", d)
	}
}

func TestPlan_S13_ACardThatWinsWithAStateWithoutAColumnWritesNothing(t *testing.T) {
	// The card won and its state has no column: the conflict is resolved at once
	// (the winning value is "in place"), stage A.
	sc := newScene().without(native.StateInProgress)
	it := conflictPair(t, sc, tNew, tMid)
	wantRows(t, it, Row13)
	if it.Decision.Winner != WinnerCard {
		t.Fatalf("winner = %s", it.Decision.Winner)
	}
	wantWrite(t, it, 0, FlagKeep)
	wantStage(t, it, StageA)
	wantBucket(t, it, BucketConflicts, "")
	wantLink(t, it, native.StateInProgress, cReady, false)
}

func TestPlan_S13_TheLogOfAConflictHasBothTimesAsRead(t *testing.T) {
	it := conflictPair(t, newScene(), tMid, tNew)
	d := it.Decision
	if !d.CardTime.Equal(tMid) || !d.TaskTime.Equal(tNew) {
		t.Fatalf("times = %v / %v, want %v / %v", d.CardTime, d.TaskTime, tMid, tNew)
	}
}

func TestPlan_S13_AParkedCardIsS12AndAWEEEKWinIntoDoneIsAnOrdinaryMove(t *testing.T) {
	it := newScene().one(t, cd{s: native.StateBlocked, at: tMid}, lk{s: native.StateDone, col: cDone}, tk{col: cReady, at: tNew})
	// s terminal, m not: that is С-12, not a conflict.
	wantRows(t, it, Row12)
	it = newScene().one(t, cd{s: native.StateInProgress, at: tMid}, lk{s: native.StateReady, col: cReady}, tk{col: cDone, at: tNew})
	wantRows(t, it, Row13)
	wantNative(t, it, ActMove, native.StateInProgress, native.StateDone, tracker.ReasonWeeekMoved)
}

// ---- classes ---------------------------------------------------------------

func TestPlan_ClassesOfTheCardByTheReasonOfItsLastMove(t *testing.T) {
	for _, c := range []struct {
		name   string
		s      string
		reason string
		want   CardClass
	}{
		{"same state", native.StateReady, tracker.ReasonUnlaunchable, K0},
		{"a person (no reason)", native.StateBacklog, "", K1},
		{"a run's verdict is a decision", native.StateBacklog, tracker.ReasonRunFinished, K1},
		{"the cascade of closing is a decision", native.StateBacklog, tracker.ReasonUnblocked, K1},
		{"the machine", native.StateBacklog, tracker.ReasonWatchdog, K2},
		{"the machine (launch)", native.StateBacklog, tracker.ReasonLaunchRefused, K2},
		{"echo of a move", native.StateBacklog, tracker.ReasonWeeekMoved, K3},
		{"echo of a forced done", native.StateBacklog, tracker.ReasonWeeekCompleted, K3},
	} {
		t.Run(c.name, func(t *testing.T) {
			card := cardOfPair(tid, cd{s: c.s, reason: c.reason}, lk{s: native.StateReady, col: cReady})
			f := newScene().classify(card, taskOf(tid, tk{col: cReady}))
			if f.kc != c.want {
				t.Fatalf("class = %s, want %s", f.kc, c.want)
			}
		})
	}
}

func TestPlan_ClassesOfTheTask(t *testing.T) {
	sc := newScene()
	card := cardOfPair(tid, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady})
	for _, c := range []struct {
		name string
		task tk
		l    lk
		want TaskClass
	}{
		{"nothing moved", tk{col: cReady}, lk{s: native.StateReady, col: cReady}, Z0},
		{"a title edit moves nothing", tk{col: cReady, at: tNew}, lk{s: native.StateReady, col: cReady}, Z0},
		{"to a column with a state", tk{col: cProg}, lk{s: native.StateReady, col: cReady}, Z1},
		{"from no column to a column with a state", tk{col: cProg}, lk{s: native.StateReady, col: 0}, Z1},
		{"to a column without a state", tk{col: cNone}, lk{s: native.StateReady, col: cReady}, Z2},
		{"to no column", tk{col: 0}, lk{s: native.StateReady, col: cReady}, Z2},
		{"from a column that is gone", tk{col: cProg}, lk{s: native.StateReady, col: cGone}, Z2},
		{"only the flag", tk{col: cReady, done: true}, lk{s: native.StateReady, col: cReady}, Z3},
	} {
		t.Run(c.name, func(t *testing.T) {
			card.BoardLink.ColumnID, card.BoardLink.Completed = c.l.col, c.l.done
			f := sc.classify(card, taskOf(tid, c.task))
			if f.zc != c.want {
				t.Fatalf("class = %s, want %s", f.zc, c.want)
			}
		})
	}
}

// ---- the map in force, inertness and the deleted column --------------------

func TestPlan_ARowActsOnlyWhenItsStateIsOnTheBoardAndItsColumnInTheList(t *testing.T) {
	sc := newScene()
	sc.columns = []int64{cBacklog, cProg, cDone, cBlocked, cNone} // the column of ready is gone
	eff := newEffective(sc.input(nil, nil))
	board := sc.boardSnapshot(nil)
	// A row without its column stays in force and writes nothing: the move it
	// asks for is skipped. A row acts no more only with its state gone.
	if got := eff.target(native.StateReady, board, place{}); got.write != 0 || got.skip != binding.SkipColumnAbsent {
		t.Fatalf("the row of ready with its column gone = %+v", got)
	}
	if got := eff.target(native.StateBacklog, board, place{}); got.write != cBacklog || got.skip != "" ||
		eff.state(binding.NameKey(colName(cBlocked))) != native.StateBlocked {
		t.Fatalf("a row that is whole does not act: %+v", got)
	}
	sc.board.States = sc.board.States[:0]
	eff = newEffective(sc.input(nil, nil))
	if got := eff.target(native.StateBacklog, board, place{}); got != (columnTarget{}) || eff.state(binding.NameKey(colName(cBlocked))) != "" {
		t.Fatalf("a row whose state is not on the board acts: %+v", got)
	}
}

func TestPlan_ADeletedColumnDoesNotMoveCardsInBulk(t *testing.T) {
	// ОВ-5.5: the column of ready was deleted and WEEEK laid its tasks into
	// backlog: the cards of ready do not follow. The rest of the map works.
	sc := newScene()
	sc.columns = []int64{cBacklog, cProg, cDone, cBlocked, cNone}
	it := sc.one(t, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady}, tk{col: cBacklog})
	wantRows(t, it, Row3)
	wantNoNative(t, it)
	wantLink(t, it, native.StateReady, cBacklog, false)
	// A card moved into in_progress is still projected.
	it = sc.one(t, cd{s: native.StateInProgress}, lk{s: native.StateBacklog, col: cBacklog}, tk{col: cBacklog})
	wantRows(t, it, Row10)
	wantWrite(t, it, cProg, FlagKeep)
}

func TestPlan_ADeletedDoneColumnStillClosesByTheFlagAndStillSetsTheFlag(t *testing.T) {
	sc := newScene()
	sc.columns = []int64{cBacklog, cReady, cProg, cBlocked, cNone}
	// Forced done by the flag works; "completed by the column" is not read.
	it := sc.one(t, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady}, tk{col: cReady, done: true})
	wantRows(t, it, Row1)
	it = sc.one(t, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady}, tk{col: cDone})
	wantRows(t, it, Row3)
	// The projection into done sets the flag and leaves the column.
	it = sc.one(t, cd{s: native.StateDone}, lk{s: native.StateInProgress, col: cProg}, tk{col: cProg})
	wantRows(t, it, Row10)
	wantWrite(t, it, 0, FlagSet)
}

func TestPlan_AStateDeletedFromTheBoardIsAcceptedWithoutAWrite(t *testing.T) {
	// The board migrated the cards of a deleted state with a machine reason:
	// K2 is accepted, the row does not act (С-3).
	sc := newScene()
	var states []native.State
	for _, s := range sc.board.States {
		if s.Name != native.StateReady {
			states = append(states, s)
		}
	}
	sc.board.States = states
	it := sc.one(t, cd{s: native.StateBacklog, reason: tracker.ReasonStateDelete}, lk{s: native.StateReady, col: cReady}, tk{col: cReady})
	wantRows(t, it, Row3)
	wantBucket(t, it, BucketSkippedMachine, "")
	wantWrite(t, it, 0, FlagKeep)
}

func TestPlan_ANewMapRowDoesNotAlignWhatLiesAlready(t *testing.T) {
	// A row the operator adds acts on the moves after it: the cards at rest and
	// their tasks stay as they are, no write.
	sc := newScene()
	it := sc.one(t, cd{s: native.StateReview}, lk{s: native.StateReview, col: cNone}, tk{col: cNone})
	wantRows(t, it, Row3)
	wantWrite(t, it, 0, FlagKeep)
	sc.mapping = append(sc.mapping, binding.MapRow{State: native.StateReview, ColumnID: cNone})
	it = sc.one(t, cd{s: native.StateReview}, lk{s: native.StateReview, col: cNone}, tk{col: cNone})
	wantRows(t, it, Row3)
	wantWrite(t, it, 0, FlagKeep)
}

func TestPlan_DegradationOfARowWhoseColumnIsGoneCountsTheCardsOfItsState(t *testing.T) {
	sc := newScene()
	sc.columns = []int64{cBacklog, cProg, cDone, cBlocked, cNone}
	sc.mapping[1].ColumnName = "Ready, as it was"
	var cards []*native.Issue
	var tasks []client.Task
	for i, s := range []string{native.StateReady, native.StateReady, native.StateBacklog} {
		id := tid + int64(i)
		cards = append(cards, cardOfPair(id, cd{s: s}, lk{s: s, col: cBacklog}))
		tasks = append(tasks, taskOf(id, tk{col: cBacklog}))
	}
	// A card of the state whose task is deleted is not counted.
	gone := cardOfPair(tid+10, cd{s: native.StateReady}, lk{s: native.StateReady, col: cBacklog})
	cards = append(cards, gone)

	rows := sc.degraded(cards, tasks, nil, sc.now)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	r := rows[0]
	if r.State != native.StateReady || r.List != binding.ListStatusMap || r.Reason != binding.DegradedColumnMissing ||
		r.Affected != 2 || r.ColumnName != "Ready, as it was" || !r.Since.Equal(sc.now) {
		t.Fatalf("row = %+v", r)
	}

	// The first moment survives while the row degrades, and the level heals
	// itself when the column returns.
	prior := &binding.Degraded{Rows: []binding.DegradedRow{{
		List: binding.ListStatusMap, State: native.StateReady, ColumnName: "Ready, as it was",
		Reason: binding.DegradedColumnMissing, Since: tOld,
	}}}
	if got := sc.degraded(cards, tasks, prior, tNew); !got[0].Since.Equal(tOld) {
		t.Fatalf("since = %v, want the first %v", got[0].Since, tOld)
	}
	sc.columns = append(sc.columns, cReady)
	sc.names = map[int64]string{cReady: "Ready, as it was"}
	if got := sc.degraded(cards, tasks, prior, tNew); len(got) != 0 {
		t.Fatalf("the degradation did not heal: %+v", got)
	}
}

func TestPlan_DegradationOfARowWhoseStateIsGoneCountsTheTasksInItsColumn(t *testing.T) {
	sc := newScene()
	var states []native.State
	for _, s := range sc.board.States {
		if s.Name != native.StateBlocked {
			states = append(states, s)
		}
	}
	sc.board.States = states
	cards := []*native.Issue{
		cardOfPair(tid, cd{s: native.StateReady}, lk{s: native.StateReady, col: cBlocked}),
		cardOfPair(tid+1, cd{s: native.StateReady}, lk{s: native.StateReady, col: cReady}),
	}
	tasks := []client.Task{taskOf(tid, tk{col: cBlocked}), taskOf(tid+1, tk{col: cReady})}
	rows := sc.degraded(cards, tasks, nil, sc.now)
	if len(rows) != 1 || rows[0].Reason != binding.DegradedStateMissing || rows[0].Affected != 1 {
		t.Fatalf("degraded = %+v", rows)
	}
}

func TestPlan_DegradationOfTheEntryStateMissingFromTheBoard(t *testing.T) {
	// The entry state is a setting of a v1 record only (bridge.go).
	sc := newScene()
	e := entryDegradation(sc.board, "qa", nil, sc.now)
	if e == nil || e.Reason != binding.DegradedStateMissing || !e.Since.Equal(sc.now) {
		t.Fatalf("entry = %+v", e)
	}
	prior := &binding.Degraded{Entry: &binding.DegradedEntry{Reason: binding.DegradedStateMissing, Since: tOld}}
	if again := entryDegradation(sc.board, "qa", prior, sc.now); again == nil || !again.Since.Equal(tOld) {
		t.Fatalf("since = %+v, want the first %v", again, tOld)
	}
	if e := entryDegradation(sc.board, "", nil, sc.now); e != nil {
		t.Fatalf("the default entry state is on the board: %+v", e)
	}
}

// ---- the pending projection ------------------------------------------------

func TestPlan_S13_TheCardWinsAndItsColumnIsAbsentSoTheProjectionWaits(t *testing.T) {
	sc := newScene()
	sc.columns = []int64{cBacklog, cReady, cDone, cBlocked, cNone} // no column of in_progress
	it := sc.one(t, cd{s: native.StateInProgress, at: tNew}, lk{s: native.StateBacklog, col: cBacklog}, tk{col: cReady, at: tOld})
	wantRows(t, it, Row13)
	wantBucket(t, it, BucketSkippedColumn, "")
	wantWrite(t, it, 0, FlagKeep)
	wantNoNative(t, it)
	wantLink(t, it, native.StateBacklog, cReady, false)
	if it.Skip == nil || it.Skip.Reason != binding.SkipColumnAbsent || it.Skip.ColumnName != colName(cProg) {
		t.Fatalf("skip = %+v", it.Skip)
	}
}

func TestPlan_S2_AForcedDoneAfterAPendingProjectionLeavesNoSkip(t *testing.T) {
	// The card reopened into a state whose column is absent, the task still in
	// the column of done: the card closes again, and nothing waits.
	sc := newScene()
	sc.columns = []int64{cBacklog, cProg, cDone, cBlocked, cNone}
	it := sc.one(t, cd{s: native.StateReady, at: tMid}, lk{s: native.StateDone, col: cDone, done: true}, tk{col: cDone, done: true, at: tOld})
	wantRows(t, it, Row2, Row10, Row1)
	wantBucket(t, it, BucketForcedDone, "")
	wantLink(t, it, native.StateDone, cDone, false)
	if it.Skip != nil {
		t.Fatalf("skip = %+v", it.Skip)
	}
}

func TestPlan_EveryCombinationWithAColumnMissingKeepsTheBucketsAddingUp(t *testing.T) {
	// The identity with skipped moves in the space: the row of ready names a
	// column the board lacks. A pending projection writes no column and holds
	// the agreed state.
	sc := newScene()
	sc.columns = []int64{cBacklog, cProg, cDone, cBlocked, cNone}
	var all []*Item
	pending := 0
	everyPair(t, sc, func(it *Item, c cd, l lk, k tk) {
		if it.Bucket == BucketSkippedColumn {
			pending++
			if it.Write.Writes() || it.Skip == nil || it.Link.State != l.s {
				t.Fatalf("a pending projection = %+v for %+v %+v %+v", it, c, l, k)
			}
		}
		all = append(all, it)
	})
	cnt := (&Plan{Items: all}).Counts()
	if pending == 0 || cnt.SkippedColumn != pending || cnt.Sum() != cnt.Processed {
		t.Fatalf("pending %d, counts %+v", pending, cnt)
	}
}

// ---- the link block and the identity ---------------------------------------

func TestPlan_ANewRefusalReplacesTheBlockAndStampsItsTime(t *testing.T) {
	old := &native.BoardLinkConflict{From: native.StateDone, To: native.StateReady, ColumnID: cReady, Reason: ReasonExitFromDone, At: tOld}
	sc := newScene()
	// The person moved the task again, now to the column of in_progress.
	it := sc.one(t, cd{s: native.StateDone}, lk{s: native.StateDone, col: cDone, conflict: old}, tk{col: cProg})
	wantRows(t, it, Row6)
	c := it.Link.Conflict
	if c.To != native.StateInProgress || c.ColumnID != cProg || !c.At.Equal(sc.now) {
		t.Fatalf("block = %+v, want a new one to in_progress stamped %v", c, sc.now)
	}
}

// states of the board the exhaustive checks run over.
var allStates = []string{
	native.StateInbox, native.StateBacklog, native.StateReady, native.StateWaitingDeps, native.StateInProgress,
	native.StateAwaitingInput, native.StateReview, native.StateDone, native.StateBlocked,
}

var allColumns = []int64{0, cBacklog, cReady, cProg, cDone, cBlocked, cNone, cGone}

var allReasons = []string{"", tracker.ReasonUnlaunchable, tracker.ReasonWeeekMoved}

// everyPair calls fn for every combination of the values the table reads.
func everyPair(t *testing.T, sc *scene, fn func(it *Item, c cd, l lk, k tk)) {
	t.Helper()
	n := 0
	for _, s := range allStates {
		for _, s0 := range allStates {
			for _, reason := range allReasons {
				for _, c0 := range allColumns {
					for _, c := range allColumns {
						for _, k0 := range []bool{false, true} {
							for _, k := range []bool{false, true} {
								for _, times := range [][2]time.Time{{tNew, tMid}, {{}, tNew}} {
									cdv := cd{s: s, reason: reason, at: times[0]}
									lkv := lk{s: s0, col: c0, done: k0}
									tkv := tk{col: c, done: k, at: times[1]}
									p := PlanStatus(sc.input([]*native.Issue{cardOfPair(tid, cdv, lkv)}, []client.Task{taskOf(tid, tkv)}))
									if len(p.Items) != 1 {
										t.Fatalf("plan has %d items for %+v %+v %+v", len(p.Items), cdv, lkv, tkv)
									}
									fn(p.Items[0], cdv, lkv, tkv)
									n++
								}
							}
						}
					}
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no combinations")
	}
}

func TestPlan_EveryCombinationFallsIntoExactlyOneBucketAndTheBucketsAddUp(t *testing.T) {
	// The identity of the buckets at the level of the plan, for every row: the
	// number of processed cards is the sum of the buckets (spec, "Корзины").
	valid := map[Bucket]bool{
		BucketUnchanged: true, BucketMoved: true, BucketForcedDone: true, BucketConflicts: true,
		BucketRefused: true, BucketSkippedMachine: true, BucketRaced: false, BucketErrors: false,
	}
	fired := map[Row]int{}
	var all []*Item
	everyPair(t, newScene(), func(it *Item, c cd, l lk, k tk) {
		if !valid[it.Bucket] {
			t.Fatalf("bucket %q for %+v %+v %+v (rows %v)", it.Bucket, c, l, k, it.Rows)
		}
		if it.Bucket == BucketMoved && it.Move == "" {
			t.Fatalf("a move without a kind: %+v %+v %+v", c, l, k)
		}
		if len(it.Rows) == 0 {
			t.Fatalf("no row fired for %+v %+v %+v", c, l, k)
		}
		for _, r := range it.Rows {
			fired[r]++
		}
		all = append(all, it)
	})
	p := &Plan{Items: all}
	cnt := p.Counts()
	if cnt.Processed != len(all) || cnt.Sum() != cnt.Processed {
		t.Fatalf("processed = %d, buckets add up to %d (%+v)", cnt.Processed, cnt.Sum(), cnt)
	}
	// Every row of the table fires somewhere in the space.
	for r := Row1; r <= Row13; r++ {
		if fired[r] == 0 {
			t.Errorf("row %s never fires", r)
		}
	}
}

func TestPlan_AnItemOfStageAHasNothingToWriteToWEEEKAndTheLinkIsValid(t *testing.T) {
	everyPair(t, newScene(), func(it *Item, c cd, l lk, k tk) {
		if it.Stage() == StageA && it.Write.Writes() {
			t.Fatalf("stage A with a write: %+v", it.Write)
		}
		if err := it.Link.Validate(); err != nil {
			t.Fatalf("link %+v is not valid: %v", it.Link, err)
		}
		if it.Link.Kind != LinkKind || it.Link.TaskID != tid || it.Link.BoardID != bid {
			t.Fatalf("the identity of the link changed: %+v", it.Link)
		}
	})
}

func TestPlan_APairAtRestReachesOnlyS1OrS3AndS3WritesNothing(t *testing.T) {
	// НФТ-2 at the plan: a card whose state, and a task whose column and flag,
	// are the agreed ones reach only С-1 or С-3, and С-3 writes nothing.
	sc := newScene()
	for _, s := range allStates {
		for _, reason := range allReasons {
			for _, c := range allColumns {
				for _, k := range []bool{false, true} {
					it := sc.one(t, cd{s: s, reason: reason, at: tMid}, lk{s: s, col: c, done: k}, tk{col: c, done: k, at: tNew})
					switch {
					case it.Fired(Row1):
						// at most once: the card is done afterwards (below)
					case rowsOf(it) == fmt.Sprint([]Row{Row3}):
						if it.Act != ActNone || it.Write.Writes() || !it.Link.Equal(it.Card.BoardLink) {
							t.Fatalf("С-3 writes at rest: %+v", it)
						}
					default:
						t.Fatalf("a pair at rest reached %v (%s %s col %d done %v)", it.Rows, s, reason, c, k)
					}
				}
			}
		}
	}
}

// settle applies an item to its pair the way a pass that succeeds does: the
// card in the state the item moves it to (with the reason of that move), the
// task in the written column with the written flag, the link as stored.
func settle(it *Item) (cd, lk, tk) {
	c := cd{s: it.Card.State, reason: it.Card.StateReason, at: it.Card.StateAt}
	switch it.Act {
	case ActMove:
		c.s, c.reason, c.at = it.To, it.Reason, tNew.Add(2*time.Hour)
	case ActReopen:
		c.s, c.reason, c.at = it.To, "", tNew.Add(2*time.Hour)
	}
	k := tk{col: it.Task.ColumnID, done: it.Task.Completed, at: tNew.Add(3 * time.Hour)}
	if it.Write.Column != 0 {
		k.col = it.Write.Column
	}
	switch it.Write.Flag {
	case FlagSet:
		k.done = true
	case FlagClear:
		k.done = false
	}
	return c, lk{s: it.Link.State, col: it.Link.ColumnID, done: it.Link.Completed, conflict: it.Link.Conflict}, k
}

func TestPlan_AfterAnItemIsCarriedOutTheNextPlanOfTheSameCardWritesNothing(t *testing.T) {
	// The absence of ping-pong over every combination the table can meet: what a
	// pass wrote reads, on the next pass, as equal values (С-3). The one second
	// hop the spec allows is a card a task's move carried into a state not in
	// work while the task is completed: the forced done (level, not edge) closes
	// it on the next pass, and that is the last.
	sc := newScene()
	atRest := func(next *Item) bool { return !next.Fired(Row1) && next.Act == ActNone && !next.Write.Writes() }
	everyPair(t, sc, func(it *Item, c cd, l lk, k tk) {
		c2, l2, k2 := settle(it)
		next := sc.one(t, c2, l2, k2)
		if !atRest(next) {
			intoIdle := (it.Act == ActMove || it.Act == ActReopen) && notInWork(it.To) && !it.Fired(Row1)
			if !next.Fired(Row1) || !intoIdle || next.Write.Writes() {
				t.Fatalf("the next plan writes again: first %v (%+v %+v %+v) → next rows %v act %d write %+v",
					it.Rows, c, l, k, next.Rows, next.Act, next.Write)
			}
			c3, l3, k3 := settle(next)
			if third := sc.one(t, c3, l3, k3); !atRest(third) {
				t.Fatalf("the third plan writes again: rows %v then %v then %v", it.Rows, next.Rows, third.Rows)
			}
			return
		}
		if !next.Link.Equal(&it.Link) {
			t.Fatalf("the next plan changes the link again: %+v → %+v (first rows %v)", it.Link, next.Link, it.Rows)
		}
	})
}
