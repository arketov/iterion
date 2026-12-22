package reconcile

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer П of the comments (comment-sync spec; Т-1, Т-3, Т-7): the pass with
// every step over the real local store of the native board, the real client and
// the fake WEEEK server. The directions are switched on at t0; the comments of
// the cards carry the real time, later than that.

const commentsPath = "/tm/tasks/{id}/comments"

// newCommentHarness is a status harness with the tasks and their cards at rest
// and the two directions of the comments as given.
func newCommentHarness(t *testing.T, from, to bool, tasks ...int64) *harness {
	t.Helper()
	h := newStatusHarness(t, mapRows())
	for _, id := range tasks {
		h.pair(id, native.StateReady, colReady, false)
	}
	h.settings(func(s *binding.Settings) {
		s.CommentsFromWeeek, s.CommentsToWeeek = from, to
		s.MemberNames = []binding.Member{{ID: memberA, Name: "Member A"}}
	})
	return h
}

// say is a comment written on the card of a task.
func (h *harness) say(task int64, author, body string) {
	h.t.Helper()
	if _, _, err := h.board.AddComment(CardID(teamKey, task), author, body); err != nil {
		h.t.Fatalf("comment the card of task %d: %v", task, err)
	}
}

// weeekSay is a comment written in WEEEK after the switch.
func (h *harness) weeekSay(task int64, text string) {
	h.w.OperatorAddComment(task, memberA, text, t0.Add(time.Minute))
}

// weeekTexts are the texts of the comments of a task in WEEEK.
func (h *harness) weeekTexts(task int64) []string {
	var out []string
	for _, c := range h.w.Comments(task) {
		out = append(out, c.Text)
	}
	return out
}

// notes are the comments of the card of a task as "author|body".
func (h *harness) notes(task int64) []string {
	h.t.Helper()
	var out []string
	for _, c := range h.card(task).Comments {
		out = append(out, c.Author+"|"+c.Body)
	}
	return out
}

// commentCalls are the comment requests since the mark, as "GET 5001".
func (h *harness) commentCalls(mark int) []string {
	var out []string
	for _, e := range h.w.Log()[mark:] {
		if rest, ok := strings.CutPrefix(e.Path, "/tm/tasks/"); ok {
			if id, ok := strings.CutSuffix(rest, "/comments"); ok {
				out = append(out, e.Method+" "+id)
			}
		}
	}
	return out
}

func (h *harness) mark() int { return len(h.w.Log()) }

func (h *harness) wantCalls(mark int, want ...string) {
	h.t.Helper()
	if got := h.commentCalls(mark); !slices.Equal(got, want) {
		h.t.Fatalf("comment requests = %q, want %q", got, want)
	}
}

func (h *harness) wantNotes(task int64, want ...string) {
	h.t.Helper()
	if got := h.notes(task); !slices.Equal(got, want) {
		h.t.Fatalf("comments of the card of task %d = %q, want %q", task, got, want)
	}
}

func (h *harness) wantWeeek(task int64, want ...string) {
	h.t.Helper()
	if got := h.weeekTexts(task); !slices.Equal(got, want) {
		h.t.Fatalf("comments of task %d in WEEEK = %q, want %q", task, got, want)
	}
}

// wantRecords requires the numbers of pairs and of records "in flight" of a card.
func (h *harness) wantRecords(task int64, pairs, inFlight int) []native.BoardLinkComment {
	h.t.Helper()
	records := h.card(task).BoardLink.CommentPairs
	var both, one int
	for _, r := range records {
		if r.CardCommentID != "" && r.ExternalID != "" {
			both++
		} else {
			one++
		}
	}
	if both != pairs || one != inFlight {
		h.t.Fatalf("records of task %d: %d pairs and %d in flight, want %d and %d: %+v", task, both, one, pairs, inFlight, records)
	}
	return records
}

// items are the failures of the last pass as "kind operation task".
func (h *harness) items() []string {
	var out []string
	if last := h.get().LastPass; last != nil {
		for _, f := range last.Failures {
			out = append(out, fmt.Sprintf("%s %s %d", f.Kind, f.Operation, f.TaskID))
		}
	}
	return out
}

func (h *harness) wantItems(want ...string) {
	h.t.Helper()
	got, want := slices.Sorted(slices.Values(h.items())), slices.Sorted(slices.Values(want))
	if !slices.Equal(got, want) {
		h.t.Fatalf("items = %q, want %q", got, want)
	}
}

// ФТ-14.6, ФТ-15.1, ФТ-15.2, ФТ-15.3, ФТ-16.2, ФТ-17.2, ФТ-20.5, НФТ-2: what
// is new on either side is carried once, and the next pass only reads, another
// template by then or not.
func TestComments_BothDirectionsCarryOnceAndThenNothing(t *testing.T) {
	h := newCommentHarness(t, true, true, 5001, 5002)
	h.say(5001, "operator", "Card says")
	h.weeekSay(5001, "Weeek says")
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	if c := rep.Stats.Comments; c.Tasks != 2 || c.ToCard != 1 || c.ToWeeek != 1 || c.InFlight != 0 {
		t.Fatalf("stats = %+v", c)
	}
	h.wantWeeek(5001, "Weeek says", "[iterion · human] Card says")
	h.wantNotes(5001, "operator|Card says", "WEEEK · Member A|Weeek says")
	h.wantRecords(5001, 2, 0)

	h.settings(func(s *binding.Settings) { s.CommentPrefix = "[{{author}}] " })
	before, mark := h.fingerprint(), h.mark()
	requireStatus(t, h.run(r), StatusOK)
	h.wantCalls(mark, "GET 5001", "GET 5002")
	h.wantWeeek(5001, "Weeek says", "[iterion · human] Card says")
	if h.fingerprint() != before {
		t.Fatal("a pass without anything new wrote to the native board")
	}
	if got := h.get().LastPass.CommentCursor; got != 0 {
		t.Fatalf("cursor after a whole walk = %d", got)
	}
}

// НФТ-2: the link of a card that carries something is written twice, before and
// after; a card without a transfer is not written at all.
func TestComments_OnlyACardWithATransferHasItsLinkWrittenAndTwice(t *testing.T) {
	h := newCommentHarness(t, true, true, 5001, 5002)
	h.say(5001, "operator", "one")
	h.say(5001, "operator", "two")
	h.weeekSay(5001, "three")
	nb := &commentBoard{BoardStore: h.board}
	h.native = nb

	requireStatus(t, h.run(h.reconciler()), StatusOK)
	if got := nb.linkWrites; !slices.Equal(got, []string{CardID(teamKey, 5001), CardID(teamKey, 5001)}) {
		t.Fatalf("link writes = %q", got)
	}
}

// ФТ-14.1, ФТ-14.2, ФТ-14.3, ФТ-16.1: people's and bots' comments written
// since the switch are carried; what was written before it, the notes of the
// dispatcher, the copies of the integration and a WEEEK comment without a time
// are not.
func TestComments_OldServiceAndCopiedCommentsStayWhereTheyAre(t *testing.T) {
	h := newCommentHarness(t, true, true)
	h.addTask(5001, colReady, false)
	note := func(id, author, body string, at time.Duration) native.Comment {
		return native.Comment{ID: id, Author: author, Body: body, CreatedAt: t0.Add(at)}
	}
	if _, err := h.board.Create(native.Issue{
		ID: CardID(teamKey, 5001), Title: "Card", State: native.StateReady, Bot: "bugfix",
		BoardLink: &native.BoardLink{Kind: LinkKind, BoardID: bid, TaskID: 5001, State: native.StateReady, ColumnID: colReady},
		Comments: []native.Comment{
			note("c1", "operator", "written before", -time.Hour),
			note("c2", native.DispatcherCommentAuthor, "retry 3 of 3", time.Hour),
			note("c3", " "+native.DispatcherCommentAuthor+" ", "gave up", time.Hour),
			note("c4", "WEEEK · Someone", "a copy", time.Hour),
			note("c5", "operator", "written after", time.Hour),
			note("c6", "bot", "from the bot", 2*time.Hour),
		},
	}); err != nil {
		t.Fatalf("create the card: %v", err)
	}
	h.w.OperatorAddComment(5001, memberA, "old in WEEEK", t0.Add(-time.Hour))
	h.w.AddComment(5001, weeektest.CommentSpec{AuthorID: memberA, Text: "no time", Override: map[string]string{"createdAt": "null"}})
	h.weeekSay(5001, "new in WEEEK")

	rep := h.run(h.reconciler())
	requireStatus(t, rep, StatusOK)
	h.wantWeeek(5001, "old in WEEEK", "no time", "new in WEEEK",
		"[iterion · human] written after", "[iterion · bugfix] from the bot")
	if got := h.notes(5001); len(got) != 7 || got[6] != "WEEEK · Member A|new in WEEEK" {
		t.Fatalf("comments of the card = %q", got)
	}
	if rep.Stats.Comments.NoTime != 1 {
		t.Fatalf("comments without a time = %d", rep.Stats.Comments.NoTime)
	}
}

// ФТ-13.4, Т-1: with the direction into WEEEK alone only a task with something
// to send is read, and no WEEEK comment reaches a card.
func TestComments_TheDirectionIntoWeeekAloneReadsOnlyTasksWithSomethingToSend(t *testing.T) {
	h := newCommentHarness(t, false, true, 5001, 5002, 5003)
	h.say(5002, "operator", "send me")
	h.weeekSay(5001, "stays in WEEEK")
	r := h.reconciler()

	mark := h.mark()
	requireStatus(t, h.run(r), StatusOK)
	h.wantCalls(mark, "GET 5002", "POST 5002")
	h.wantNotes(5001)

	mark = h.mark()
	requireStatus(t, h.run(r), StatusOK)
	h.wantCalls(mark)
}

// ФТ-13.3: with the direction from WEEEK alone no card comment reaches WEEEK.
func TestComments_TheDirectionFromWeeekAloneSendsNothing(t *testing.T) {
	h := newCommentHarness(t, true, false, 5001)
	h.say(5001, "operator", "stays on the card")
	h.weeekSay(5001, "comes over")

	mark := h.mark()
	requireStatus(t, h.run(h.reconciler()), StatusOK)
	h.wantCalls(mark, "GET 5001")
	h.wantWeeek(5001, "comes over")
	h.wantNotes(5001, "operator|stays on the card", "WEEEK · Member A|comes over")
}

// ФТ-14.5: an edit and a deletion in WEEEK of a carried comment change nothing.
func TestComments_EditsAndDeletionsInWeeekAreNotCarried(t *testing.T) {
	h := newCommentHarness(t, true, true, 5001)
	edited := h.w.OperatorAddComment(5001, memberA, "first words", t0.Add(time.Minute))
	deleted := h.w.OperatorAddComment(5001, memberA, "to be deleted", t0.Add(time.Minute))
	r := h.reconciler()
	requireStatus(t, h.run(r), StatusOK)

	h.w.OperatorEditComment(5001, edited, "other words")
	h.w.OperatorDeleteComment(5001, deleted)
	before, mark := h.fingerprint(), h.mark()
	requireStatus(t, h.run(r), StatusOK)
	h.wantCalls(mark, "GET 5001")
	if h.fingerprint() != before {
		t.Fatal("an edit or a deletion in WEEEK wrote to the native board")
	}
}

// ФТ-13.2, НФТ-1.3: with both directions off nothing is read or written and the
// cursor is cleared.
func TestComments_WithBothDirectionsOffNothingIsReadAndTheCursorIsCleared(t *testing.T) {
	h := newCommentHarness(t, false, false, 5001)
	h.say(5001, "operator", "stays on the card")
	h.weeekSay(5001, "stays in WEEEK")
	h.seed(binding.Result{LastPass: binding.LastPass{Outcome: binding.OutcomeOK, CommentCursor: 5001}})

	mark := h.mark()
	requireStatus(t, h.run(h.reconciler()), StatusOK)
	h.wantCalls(mark)
	h.wantNotes(5001, "operator|stays on the card")
	if got := h.get().LastPass.CommentCursor; got != 0 {
		t.Fatalf("cursor = %d", got)
	}
}

// Т-3а, НФТ-3.1: the answer of a creation is lost after the comment was made;
// the next pass finds it by its text, even with another template by then.
func TestComments_ALostAnswerIsRecognisedAndNothingIsSentAgain(t *testing.T) {
	for name, arrange := range map[string]func(*harness){
		"the connection is cut": func(h *harness) {
			h.w.AddRule(weeektest.Rule{Method: "POST", Path: commentsPath, Nth: 1, Action: weeektest.Abort(-1)})
		},
		"the answer holds no comment": func(h *harness) {
			h.w.SetContract(client.CapCommentsWrite, weeektest.CommentsWriteNoComment)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newCommentHarness(t, true, true, 5001)
			h.say(5001, "operator", "once only")
			arrange(h)
			r := h.reconciler()

			requireStatus(t, h.run(r), StatusPartial)
			h.wantItems("comments create_comment 5001")
			if got := h.wantRecords(5001, 0, 1)[0].Fingerprint; !strings.HasSuffix(got, ":1") {
				t.Fatalf("the send of unknown outcome is not counted: %q", got)
			}

			h.w.SetContract(client.CapCommentsWrite, weeektest.ContractOK)
			h.settings(func(s *binding.Settings) { s.CommentPrefix = "[{{author}}] " })
			mark := h.mark()
			requireStatus(t, h.run(r), StatusOK)
			h.wantCalls(mark, "GET 5001")
			h.wantRecords(5001, 1, 0)
			h.wantWeeek(5001, "[iterion · human] once only")
			h.wantNotes(5001, "operator|once only")
		})
	}
}

// Т-3б, НФТ-3.1: the answer is cut after the comment was made, WEEEK keeps the
// text wrapped in markdown and the template changes before the next pass: one
// comment, one pair and one creation request over all the passes.
func TestComments_ALostAnswerIsRecognisedInAChangedFormUnderAnotherTemplate(t *testing.T) {
	h := newCommentHarness(t, true, true, 5001)
	h.say(5001, "operator", "once only")
	h.w.SetContract(client.CapCommentsWrite, weeektest.CommentsWriteWrapped)
	h.w.AddRule(weeektest.Rule{Method: "POST", Path: commentsPath, Nth: 1, Action: weeektest.Abort(-1)})
	r := h.reconciler()

	start := h.mark()
	requireStatus(t, h.run(r), StatusPartial)
	h.settings(func(s *binding.Settings) { s.CommentPrefix = "[{{author}}/{{state}}] " })
	for range 10 {
		requireStatus(t, h.run(r), StatusOK)
	}
	var creations int
	for _, call := range h.commentCalls(start) {
		if strings.HasPrefix(call, "POST ") {
			creations++
		}
	}
	if creations != 1 {
		t.Fatalf("creation requests = %d", creations)
	}
	h.wantRecords(5001, 1, 0)
	h.wantWeeek(5001, "**[iterion · human] once only**")
	h.wantNotes(5001, "operator|once only")
}

// Two sends of unknown outcome that did not arrive are the limit (comment-sync
// spec, "Повторная отправка"): the comment is then listed as not delivered on
// every pass and not sent.
func TestComments_TwoSendsOfUnknownOutcomeLeaveTheCommentUndelivered(t *testing.T) {
	h := newCommentHarness(t, true, true, 5001)
	h.say(5001, "operator", "never arrives")
	rule := h.w.AddRule(weeektest.Rule{Method: "POST", Path: commentsPath, Action: weeektest.Respond(500, `{"success":false}`)})
	r := h.reconciler()

	for _, suffix := range []string{":1", ":2"} {
		requireStatus(t, h.run(r), StatusPartial)
		if got := h.wantRecords(5001, 0, 1)[0].Fingerprint; !strings.HasSuffix(got, suffix) {
			t.Fatalf("fingerprint = %q, want the suffix %s", got, suffix)
		}
	}
	h.w.CancelRule(rule)
	for range 2 {
		mark := h.mark()
		rep := h.run(r)
		requireStatus(t, rep, StatusPartial)
		h.wantCalls(mark, "GET 5001")
		if rep.Stats.Comments.Undelivered != 1 {
			t.Fatalf("undelivered = %d", rep.Stats.Comments.Undelivered)
		}
		if !slices.Contains(h.items(), "comments undelivered 5001") {
			t.Fatalf("items = %q", h.items())
		}
	}
}

// A definite refusal made no comment: it does not use up the limit.
func TestComments_ADefiniteRefusalIsSentAgainOnEveryPass(t *testing.T) {
	h := newCommentHarness(t, false, true, 5001)
	h.say(5001, "operator", "refused")
	h.w.AddRule(weeektest.Rule{Method: "POST", Path: commentsPath, Action: weeektest.Respond(400, `{"success":false}`)})
	r := h.reconciler()

	for range 3 {
		mark := h.mark()
		requireStatus(t, h.run(r), StatusPartial)
		h.wantCalls(mark, "GET 5001", "POST 5001")
		if got := h.wantRecords(5001, 0, 1)[0].Fingerprint; strings.Count(got, ":") != 1 {
			t.Fatalf("a refused send is counted as uncertain: %q", got)
		}
	}
}

// The first failed send holds the rest of the task, so WEEEK keeps the order.
func TestComments_AFailedSendHoldsTheLaterOnesOfTheTask(t *testing.T) {
	h := newCommentHarness(t, false, true, 5001)
	h.say(5001, "operator", "first")
	h.say(5001, "operator", "second")
	h.w.AddRule(weeektest.Rule{Method: "POST", Path: commentsPath, Nth: 1, Action: weeektest.Respond(500, `{"success":false}`)})
	r := h.reconciler()

	mark := h.mark()
	requireStatus(t, h.run(r), StatusPartial)
	h.wantCalls(mark, "GET 5001", "POST 5001")
	requireStatus(t, h.run(r), StatusOK)
	h.wantWeeek(5001, "[iterion · human] first", "[iterion · human] second")
	h.wantRecords(5001, 2, 0)
}

// Т-3в, Т-3г, НФТ-3.2: the pass dies on the write of the pairs; the next one finds both
// comments by their texts and carries nothing again.
func TestComments_PairsThatWereNotWrittenAreRestoredWithoutASecondCopy(t *testing.T) {
	h := newCommentHarness(t, true, true, 5001)
	h.say(5001, "operator", "out")
	h.weeekSay(5001, "in")
	h.native = &commentBoard{BoardStore: h.board, failLinkWrite: 2}

	rep := h.run(h.reconciler())
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassNativeBoardFailed)
	h.wantRecords(5001, 0, 2)

	h.native = nil
	mark := h.mark()
	requireStatus(t, h.later(h.reconciler()), StatusOK)
	h.wantCalls(mark, "GET 5001")
	h.wantRecords(5001, 2, 0)
	h.wantWeeek(5001, "in", "[iterion · human] out")
	h.wantNotes(5001, "operator|out", "WEEEK · Member A|in")
}

// ФТ-15.1: with the records lost altogether, a comment that is already on the
// other side is paired by its text and not carried.
func TestComments_ALostRecordIsRestoredByTheText(t *testing.T) {
	h := newCommentHarness(t, true, true, 5001)
	h.say(5001, "operator", "sent long ago")
	h.say(5001, "WEEEK · Member A", "copied long ago")
	h.weeekSay(5001, "copied long ago")
	h.weeekSay(5001, "[iterion · human] sent long ago")

	mark := h.mark()
	requireStatus(t, h.run(h.reconciler()), StatusOK)
	h.wantCalls(mark, "GET 5001")
	h.wantRecords(5001, 2, 0)
	h.wantNotes(5001, "operator|sent long ago", "WEEEK · Member A|copied long ago")
}

// Т-6в, НФТ-7.3: the creation of a comment of one task fails; the others are
// carried, and the next pass carries the failed one once.
func TestComments_AFailedCreationOfOneTaskLeavesTheOthersGoing(t *testing.T) {
	h := newCommentHarness(t, false, true, 5001, 5002, 5003)
	for _, id := range []int64{5001, 5002, 5003} {
		h.say(id, "operator", "out")
	}
	h.w.AddRule(weeektest.Rule{Method: "POST", Path: "/tm/tasks/5001/comments", Nth: 1,
		Action: weeektest.Respond(500, `{"success":false}`)})
	r := h.reconciler()

	requireStatus(t, h.run(r), StatusPartial)
	h.wantItems("comments create_comment 5001")
	h.wantWeeek(5001)
	h.wantWeeek(5002, "[iterion · human] out")
	h.wantWeeek(5003, "[iterion · human] out")

	requireStatus(t, h.run(r), StatusOK)
	for _, id := range []int64{5001, 5002, 5003} {
		h.wantWeeek(id, "[iterion · human] out")
	}
}

// НФТ-1.1, НФТ-1.2, Т-1: three boards of 250 tasks, ten linked and five to be
// created: one comment read for each of the fifteen, none for the other 735, no
// more than 30 reads in all.
func TestComments_TheReadsOfAPassOverAProjectOfManyTasks(t *testing.T) {
	linked := []int64{5001, 5002, 5003, 5004, 5005, 5006, 5007, 5008, 5009, 5010}
	h := newCommentHarness(t, true, true, linked...)
	h.importColumn(colReady, native.StateReady)
	for id := range int64(5) {
		h.addTask(7001+id, colReady, false)
	}
	for id := range int64(235) {
		h.addTask(10000+id, colNone, false)
	}
	for i, board := range []int64{bid2, bid3} {
		col := int64(110 + 10*i)
		h.w.AddBoard(weeektest.BoardSpec{ID: board, ProjectID: pid, Name: fmt.Sprintf("Board %d", board)})
		h.w.AddColumn(weeektest.ColumnSpec{ID: col, BoardID: board, Name: "Misc"})
		for n := range int64(250) {
			h.w.AddTask(weeektest.TaskSpec{ID: 20000 + int64(i)*1000 + n, Title: "Task",
				Places: []weeektest.Place{{Board: board, Column: col}}})
		}
	}

	mark := h.mark()
	rep := h.run(h.reconciler())
	requireStatus(t, rep, StatusOK)
	want := []string{"GET 7001", "GET 7002", "GET 7003", "GET 7004", "GET 7005"}
	for _, id := range linked {
		want = append(want, fmt.Sprintf("GET %d", id))
	}
	h.wantCalls(mark, want...)
	reads := 0
	for _, e := range h.w.Log()[mark:] {
		if e.Method == "GET" {
			reads++
		}
	}
	if reads > 30 || rep.Stats.Created != 5 {
		t.Fatalf("reads = %d, created = %d", reads, rep.Stats.Created)
	}
}

// Т-7: a task that cannot be read is listed and the others go on.
func TestComments_ATaskThatCannotBeReadDoesNotStopTheOthers(t *testing.T) {
	h := newCommentHarness(t, true, false, 5001, 5002, 5003)
	for _, id := range []int64{5001, 5002, 5003} {
		h.weeekSay(id, "hello")
	}
	h.w.AddRule(weeektest.Rule{Method: "GET", Path: "/tm/tasks/5002/comments", Action: weeektest.Respond(500, `{"success":false}`)})

	requireStatus(t, h.run(h.reconciler()), StatusPartial)
	h.wantItems("comments read_comments 5002")
	h.wantNotes(5001, "WEEEK · Member A|hello")
	h.wantNotes(5002)
	h.wantNotes(5003, "WEEEK · Member A|hello")
	if got := h.get().LastPass.CommentCursor; got != 0 {
		t.Fatalf("a failed task is marked by the cursor: %d", got)
	}
}

// The gate of the comment read: closed reads end the step with the cursor on the first task left and
// one item for the capability; the statuses still go.
func TestComments_ClosedReadsEndTheStepAndTheRestOfThePassGoesOn(t *testing.T) {
	h := newCommentHarness(t, true, true, 5001, 5002, 5003)
	h.say(5001, "operator", "waits")
	h.w.SetContract(client.CapCommentsRead, weeektest.CommentsReadNoEndpoint)

	mark := h.mark()
	rep := h.run(h.reconciler())
	requireStatus(t, rep, StatusPartial)
	h.wantCalls(mark, "GET 5001", "GET 5002")
	h.wantItems("comments read_comments 5001", "comments read_comments 5002", "capability read_comments 0")
	if got := h.get().LastPass.CommentCursor; got != 5003 {
		t.Fatalf("cursor = %d", got)
	}
	if rep.Stats.Processed != 3 {
		t.Fatalf("statuses processed = %d", rep.Stats.Processed)
	}
	h.wantRecords(5001, 0, 0)
}

// The gate of the comment creation: closed creations stop the sends for the rest of the pass; reads and
// copies to the cards go on.
func TestComments_ClosedCreationsStopTheSendsAndNotTheCopies(t *testing.T) {
	h := newCommentHarness(t, true, true, 5001, 5002, 5003)
	for _, id := range []int64{5001, 5002, 5003} {
		h.say(id, "operator", "out")
	}
	h.weeekSay(5003, "in")
	h.w.SetContract(client.CapCommentsWrite, weeektest.CommentsWriteRejects)

	mark := h.mark()
	requireStatus(t, h.run(h.reconciler()), StatusPartial)
	h.wantCalls(mark, "GET 5001", "POST 5001", "GET 5002", "POST 5002", "GET 5003")
	h.wantNotes(5003, "operator|out", "WEEEK · Member A|in")
	h.wantRecords(5003, 1, 0)
	if !slices.Contains(h.items(), "capability create_comment 0") {
		t.Fatalf("items = %q", h.items())
	}
}

// Т-7: the deadline cuts the walk, no request starts after it, and the
// next pass goes on from the cursor, round, with nothing lost or doubled.
func TestComments_TheDeadlineCutsTheWalkAndTheNextPassGoesOnFromTheCursor(t *testing.T) {
	h := newCommentHarness(t, true, false, 5001, 5002, 5003)
	for _, id := range []int64{5001, 5002, 5003} {
		h.weeekSay(id, "hello")
	}
	h.w.AddRule(weeektest.Rule{Method: "GET", Path: "/tm/tasks/5002/comments", Nth: 1,
		After: func(*weeektest.World) { h.clock.Advance(4*time.Minute + 30*time.Second) }})
	r := h.reconciler()

	mark := h.mark()
	requireStatus(t, h.run(r), StatusCut)
	h.wantCalls(mark, "GET 5001", "GET 5002")
	h.wantNotes(5001, "WEEEK · Member A|hello")
	h.wantNotes(5002)
	if got := h.get().LastPass.CommentCursor; got != 5002 {
		t.Fatalf("cursor = %d", got)
	}

	mark = h.mark()
	requireStatus(t, h.run(r), StatusOK)
	h.wantCalls(mark, "GET 5002", "GET 5003", "GET 5001")
	for _, id := range []int64{5001, 5002, 5003} {
		h.wantNotes(id, "WEEEK · Member A|hello")
	}
	if got := h.get().LastPass.CommentCursor; got != 0 {
		t.Fatalf("cursor after the walk = %d", got)
	}
}

// Т-7, НФТ-3.1: the pair obtained before the deadline is written on the way out.
func TestComments_ThePairsObtainedBeforeTheDeadlineAreWritten(t *testing.T) {
	h := newCommentHarness(t, false, true, 5001)
	h.say(5001, "operator", "first")
	h.say(5001, "operator", "second")
	h.w.AddRule(weeektest.Rule{Method: "POST", Path: commentsPath, Nth: 1,
		After: func(*weeektest.World) { h.clock.Advance(4*time.Minute + 30*time.Second) }})
	r := h.reconciler()

	requireStatus(t, h.run(r), StatusCut)
	h.wantRecords(5001, 1, 1)
	if got := h.get().LastPass.CommentCursor; got != 5001 {
		t.Fatalf("cursor = %d", got)
	}

	mark := h.mark()
	requireStatus(t, h.run(r), StatusOK)
	h.wantCalls(mark, "GET 5001", "POST 5001")
	h.wantWeeek(5001, "[iterion · human] first", "[iterion · human] second")
	h.wantRecords(5001, 2, 0)
}

// Т-7: a 429 ends the pass with the cursor on the task; the next pass starts
// there.
func TestComments_ATooManyRequestsAnswerKeepsTheCursorOnTheTask(t *testing.T) {
	h := newCommentHarness(t, true, false, 5001, 5002, 5003)
	h.w.AddRule(weeektest.Rule{Method: "GET", Path: "/tm/tasks/5002/comments", Nth: 1,
		Action: weeektest.Respond(429, `{"success":false}`)})
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusError)
	requireClass(t, rep, ClassRateLimited)
	if got := h.get().LastPass.CommentCursor; got != 5002 {
		t.Fatalf("cursor = %d", got)
	}
	mark := h.mark()
	requireStatus(t, h.later(r), StatusOK)
	h.wantCalls(mark, "GET 5002", "GET 5003", "GET 5001")
}

// Т-7: the task of the cursor is gone: the walk starts at the next one.
func TestComments_ACursorOfATaskThatIsGoneGoesOnWithTheNext(t *testing.T) {
	h := newCommentHarness(t, true, false, 5001, 5002, 5003)
	h.w.OperatorVanish(5002)
	h.seed(binding.Result{LastPass: binding.LastPass{Outcome: binding.OutcomeOK, CommentCursor: 5002}})

	mark := h.mark()
	requireStatus(t, h.run(h.reconciler()), StatusOK)
	h.wantCalls(mark, "GET 5003", "GET 5001")
}

// A list longer than one page is read whole before anything is decided.
func TestComments_ALongListIsReadByPages(t *testing.T) {
	h := newCommentHarness(t, true, false, 5001)
	for i := range client.CommentPageSize + 20 {
		h.weeekSay(5001, fmt.Sprintf("comment %d", i))
	}
	mark := h.mark()
	requireStatus(t, h.run(h.reconciler()), StatusOK)
	h.wantCalls(mark, "GET 5001", "GET 5001")
	if got := len(h.card(5001).Comments); got != client.CommentPageSize+20 {
		t.Fatalf("comments of the card = %d", got)
	}
}

// A card whose document is full fails its task only; a card deleted since the
// pass read it is passed over.
func TestComments_ACardThatCannotTakeTheCommentLeavesTheOthersGoing(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		status Status
		items  []string
	}{
		"the document is full": {fmt.Errorf("update: %w", mongo.CommandError{Code: 17280}), StatusPartial, []string{"task write_card_link 5001"}},
		"the card is gone":     {tracker.ErrNotFound, StatusOK, nil},
	} {
		t.Run(name, func(t *testing.T) {
			h := newCommentHarness(t, true, false, 5001, 5002)
			h.weeekSay(5001, "one")
			h.weeekSay(5002, "two")
			h.native = &commentBoard{BoardStore: h.board, commentErr: c.err, refused: CardID(teamKey, 5001)}

			requireStatus(t, h.run(h.reconciler()), c.status)
			h.wantItems(c.items...)
			h.wantNotes(5001)
			h.wantNotes(5002, "WEEEK · Member A|two")
		})
	}
}

// ФТ-14.4, ФТ-17.1: a new card is created in one write with the copies
// of every comment of its task, old ones included, and their pairs.
func TestComments_ANewCardIsCreatedWithTheCopiesAndTheirPairs(t *testing.T) {
	h := newCommentHarness(t, true, true)
	h.importColumn(colReady, native.StateReady)
	h.addTask(7001, colReady, false)
	early, late := t0.Add(-48*time.Hour), t0.Add(-24*time.Hour)
	h.w.OperatorAddComment(7001, memberA, "later", late)
	h.w.OperatorAddComment(7001, memberA, "latest", late.Add(time.Hour))
	h.w.OperatorAddComment(7001, memberB, "earlier", early)
	h.w.OperatorAddComment(7001, memberA, "  ", early)
	nb := &commentBoard{BoardStore: h.board}
	h.native = nb
	r := h.reconciler()

	mark := h.mark()
	rep := h.run(r)
	requireStatus(t, rep, StatusOK)
	h.wantCalls(mark, "GET 7001")
	h.wantNotes(7001, "WEEEK · member 0b0b0b0b|earlier", "WEEEK · Member A|later", "WEEEK · Member A|latest")
	if got := h.card(7001).Comments; !got[0].CreatedAt.Equal(early) || !got[1].CreatedAt.Equal(late) {
		t.Fatalf("times of the copies: %v, %v", got[0].CreatedAt, got[1].CreatedAt)
	}
	h.wantRecords(7001, 3, 0)
	if rep.Stats.Comments.Copied != 3 || len(nb.linkWrites) != 0 {
		t.Fatalf("copied = %d, link writes = %q", rep.Stats.Comments.Copied, nb.linkWrites)
	}

	before := h.fingerprint()
	requireStatus(t, h.run(r), StatusOK)
	if h.fingerprint() != before {
		t.Fatal("the pass after the copy wrote to the native board")
	}
}

// ФТ-14.2: when a time is missing the order of WEEEK is kept and that copy
// takes the moment of copying, as does one from the future.
func TestComments_ACopyWithoutAUsableTimeKeepsTheOrderOfWeeek(t *testing.T) {
	h := newCommentHarness(t, true, false)
	h.importColumn(colReady, native.StateReady)
	h.addTask(7001, colReady, false)
	h.w.OperatorAddComment(7001, memberA, "ahead", t0.Add(1000*time.Hour))
	h.w.AddComment(7001, weeektest.CommentSpec{AuthorID: memberA, Text: "undated", Override: map[string]string{"createdAt": "null"}})

	requireStatus(t, h.run(h.reconciler()), StatusOK)
	h.wantNotes(7001, "WEEEK · Member A|ahead", "WEEEK · Member A|undated")
	for _, c := range h.card(7001).Comments {
		if !c.CreatedAt.Equal(h.clock.Now()) {
			t.Fatalf("time of %q = %v, want the moment of copying %v", c.Body, c.CreatedAt, h.clock.Now())
		}
	}
}

// ФТ-13.4: without the direction from WEEEK nothing is copied into a new card.
func TestComments_WithoutTheDirectionFromWeeekANewCardHasNoCopies(t *testing.T) {
	h := newCommentHarness(t, false, true)
	h.importColumn(colReady, native.StateReady)
	h.addTask(7001, colReady, false)
	h.weeekSay(7001, "stays in WEEEK")

	mark := h.mark()
	requireStatus(t, h.run(h.reconciler()), StatusOK)
	h.wantCalls(mark)
	h.wantNotes(7001)
	h.wantRecords(7001, 0, 0)
}

// Т-6, НФТ-4: a card whose comments cannot be read waits; the others are
// created, and it follows once the read works.
func TestComments_ACardWaitsUntilItsCommentsCanBeRead(t *testing.T) {
	h := newCommentHarness(t, true, false)
	h.importColumn(colReady, native.StateReady)
	h.addTask(7001, colReady, false)
	h.addTask(7002, colReady, false)
	h.weeekSay(7001, "kept")
	rule := h.w.AddRule(weeektest.Rule{Method: "GET", Path: "/tm/tasks/7001/comments", Action: weeektest.Respond(500, `{"success":false}`)})
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusPartial)
	h.wantItems("comments read_comments 7001")
	h.requireNoCard(7001)
	h.wantNotes(7002)
	if rep.Stats.Import.DeferredComments != 1 || rep.Stats.Created != 1 {
		t.Fatalf("deferred = %d, created = %d", rep.Stats.Import.DeferredComments, rep.Stats.Created)
	}

	h.w.CancelRule(rule)
	requireStatus(t, h.run(r), StatusOK)
	h.wantNotes(7001, "WEEEK · Member A|kept")
}

// insertTooLarge is what the database answers to the insert of a document above
// its limit.
var insertTooLarge = mongo.WriteException{WriteErrors: mongo.WriteErrors{
	{Code: 2, Message: "object to insert too large. size in bytes: 16777300, max size: 16777216"},
}}

// A card that does not fit its document fails its task at creation: it is not
// created, and the other imports and the later steps go on, on every pass.
func TestComments_ANewCardThatDoesNotFitItsDocumentIsAFailureOfItsTaskOnly(t *testing.T) {
	h := newCommentHarness(t, true, false, 5001)
	h.importColumn(colReady, native.StateReady)
	h.addTask(7001, colReady, false)
	h.addTask(7002, colReady, false)
	h.weeekSay(5001, "goes on")
	h.weeekSay(7001, "too much")
	h.native = &commentBoard{
		BoardStore: h.board, refused: CardID(teamKey, 7001),
		createErr: fmt.Errorf("boardmongo: insert issue: %w", insertTooLarge),
	}
	r := h.reconciler()

	rep := h.run(r)
	requireStatus(t, rep, StatusPartial)
	h.wantItems("task write_card_link 7001")
	h.requireNoCard(7001)
	h.requireCard(7002, native.StateReady, bid, colReady)
	h.wantNotes(5001, "WEEEK · Member A|goes on")
	if rep.Stats.Created != 1 {
		t.Fatalf("created = %d", rep.Stats.Created)
	}
	requireStatus(t, h.run(r), StatusPartial)
	h.wantItems("task write_card_link 7001")
}

// The ways the database says a document does not fit, and what is another
// failure.
func TestDocumentTooLarge_KnowsTheRefusalsOfTheSizeLimit(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"an insert":               {insertTooLarge, true},
		"a command":               {mongo.CommandError{Code: 10334}, true},
		"an updated document":     {mongo.WriteException{WriteErrors: mongo.WriteErrors{{Code: 17419}}}, true},
		"the driver's refusal":    {driver.ErrDocumentTooLarge, true},
		"another bad value":       {mongo.CommandError{Code: 2, Message: "unknown operator"}, false},
		"a taken identifier":      {mongo.WriteException{WriteErrors: mongo.WriteErrors{{Code: 11000}}}, false},
		"an error of no database": {errors.New("disk full"), false},
	} {
		if got := documentTooLarge(fmt.Errorf("boardmongo: write: %w", c.err)); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// commentBoard is the native store with the writes of the comment step watched:
// the writes of a link are recorded, one of them may fail, and the creation of
// one card or the append of a comment to it may be refused.
type commentBoard struct {
	native.BoardStore
	linkWrites    []string
	failLinkWrite int
	refused       string
	commentErr    error
	createErr     error
}

func (b *commentBoard) Create(in native.Issue) (*native.Issue, error) {
	if b.createErr != nil && in.ID == b.refused {
		return nil, b.createErr
	}
	return b.BoardStore.Create(in)
}

func (b *commentBoard) Update(id string, p native.Patch) (*native.Issue, error) {
	if p.BoardLink != nil {
		b.linkWrites = append(b.linkWrites, id)
		if len(b.linkWrites) == b.failLinkWrite {
			return nil, errors.New("disk full")
		}
	}
	return b.BoardStore.Update(id, p)
}

func (b *commentBoard) AddComment(id, author, body string) (*native.Issue, *native.Comment, error) {
	if id == b.refused {
		return nil, nil, b.commentErr
	}
	return b.BoardStore.AddComment(id, author, body)
}
