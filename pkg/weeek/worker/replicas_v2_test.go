package worker

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/reconcile"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/weeektest"
)

// Layer Р of the sync of a project (testing spec, "Тест нескольких реплик",
// 1–4): what two replicas owe each other when the passes carry comments. The
// sets of data are small: what is held here does not depend on their size, and
// the budget set Д-4 is measured by the load test of pkg/weeek.

const (
	commentsRoute = "/tm/tasks/{id}/comments"
	linkedTasks   = 9
)

// commentsWorld is a world whose binding of teamOne has imported the open tasks
// of the project and has both comment directions switched on since: the next
// pass reads the comments of every one of the linked tasks.
func commentsWorld(t *testing.T, pair storePair) *world {
	t.Helper()
	wd := newWorld(t, pair)
	for id := int64(5002); id <= 5008; id++ {
		wd.weeek.AddTask(weeektest.TaskSpec{ID: id, Title: "Task", Places: []weeektest.Place{{Board: boardA, Column: 100}}})
	}
	wd.createBinding(teamOne)
	wd.steps = reconcile.PassSteps()
	if n := wd.replica("prepare", wd.a).worker.Tick(wd.ctx); n != 1 {
		t.Fatalf("the preparing tick started %d passes", n)
	}
	rec := wd.record(teamOne)
	if rec.LastPass == nil || rec.LastPass.Outcome != binding.OutcomeOK || rec.LastPass.Counters.Created != linkedTasks {
		t.Fatalf("the preparing pass: %+v", rec.LastPass)
	}
	s := binding.SettingsOf(rec)
	s.CommentsFromWeeek, s.CommentsToWeeek = true, true
	if _, err := wd.a.UpdateSettings(wd.ctx, teamOne, s); err != nil {
		t.Fatalf("switch the comments on: %v", err)
	}
	wd.clock.Advance(interval)
	return wd
}

// say is a comment a person writes on the card of a task.
func (wd *world) say(task int64, body string) {
	wd.t.Helper()
	if _, _, err := wd.board.AddComment(reconcile.CardID(teamOne, task), "operator", body); err != nil {
		wd.t.Fatalf("comment the card of task %d: %v", task, err)
	}
}

// since counts the requests of the journal after the mark whose method and path
// end are those.
func (wd *world) since(mark int, method, suffix string) int {
	n := 0
	for _, e := range wd.weeek.Log()[mark:] {
		if e.Method == method && strings.HasSuffix(e.Path, suffix) {
			n++
		}
	}
	return n
}

// commentReads are the tasks whose comments were read after the mark, in order.
func (wd *world) commentReads(mark int) []int64 {
	var out []int64
	for _, e := range wd.weeek.Log()[mark:] {
		if e.Method == "GET" && strings.HasSuffix(e.Path, "/comments") {
			out = append(out, e.TaskID)
		}
	}
	return out
}

func runReplicaV2Suite(t *testing.T, pair storePair) {
	t.Run("a pass held on a comments request: no second pass of the binding", func(t *testing.T) { scenarioHeldOnComments(t, pair) })
	t.Run("429 on each kind of request: no replica takes the binding earlier", func(t *testing.T) { scenarioRateLimitOnEachKind(t, pair) })
	t.Run("the other replica goes on from the comment cursor", func(t *testing.T) { scenarioCursorAcrossReplicas(t, pair) })
	t.Run("stopped after the write of a comment: one comment", func(t *testing.T) { scenarioStoppedAfterACommentWrite(t, pair) })
}

func TestReplicasV2_Memory(t *testing.T) { runReplicaV2Suite(t, memoryPair) }

func TestReplicasV2_File(t *testing.T) { runReplicaV2Suite(t, filePair) }

func TestReplicasV2_Mongo(t *testing.T) { runReplicaV2Suite(t, mongoPair) }

// Scenario 1 (НФТ-6.4): the pass of the first replica is held on a comments
// request while the clock runs past the interval; the second replica tries on
// every tick and is refused by the live lease; one request of the list of the
// projects went; after the release one replica takes the binding.
func scenarioHeldOnComments(t *testing.T, pair storePair) {
	wd := commentsWorld(t, pair)
	ra, rb := wd.replica("replica-a", wd.a), wd.replica("replica-b", wd.b)

	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	t.Cleanup(open) // a failed test must not leave the server waiting
	wd.weeek.AddRule(weeektest.Rule{Method: "GET", Path: commentsRoute, Nth: 1, Before: func(*weeektest.World) {
		close(started)
		<-release
	}})

	mark, claimAt := len(wd.weeek.Log()), wd.clock.Now()
	done := make(chan int, 1)
	go func() { done <- ra.worker.Tick(wd.ctx) }()
	waitFor(t, started, "the pass to reach the comments")

	for i := 1; i <= 5; i++ {
		wd.clock.Advance(interval / 2)
		if got := sum(tickAll(wd.ctx, rb)); got != 0 {
			t.Fatalf("tick %d: a second pass started while the first is held", i)
		}
	}
	if n := wd.since(mark, "GET", "/tm/projects"); n != 1 {
		t.Fatalf("%d requests of the list of the projects while the pass is held, want 1", n)
	}
	rec := wd.record(teamOne)
	if !strings.HasPrefix(rec.SyncLeaseOwner, "replica-a/") || !rec.LastSyncedAt.Equal(binding.Norm(claimAt)) {
		t.Fatalf("lease owner %q, watermark %v: want replica-a and the claim at %v", rec.SyncLeaseOwner, rec.LastSyncedAt, claimAt)
	}

	open()
	if n := <-done; n != 1 {
		t.Fatalf("the held tick started %d passes", n)
	}
	if got := sum(tickAll(wd.ctx, ra, rb)); got != 1 {
		t.Fatalf("after the release %d passes started, want 1", got)
	}
}

// The nine kinds of request of a pass (Т-4).
var passRequests = []struct {
	name, method, path string
	// read says the request is one of the reads of the snapshot: a pass that
	// ends on it has read nothing to make a card or change a label from.
	read bool
}{
	{"the list of the projects", "GET", "/tm/projects", true},
	{"the list of the boards", "GET", "/tm/boards", true},
	{"the columns", "GET", "/tm/board-columns", true},
	{"a page of tasks", "GET", "/tm/tasks", true},
	{"the list of the tags", "GET", "/ws/tags", true},
	{"a read of comments", "GET", commentsRoute, false},
	{"a creation of a comment", "POST", commentsRoute, false},
	{"a write of a column", "POST", "/tm/tasks/{id}/board-column", false},
	{"a write of a set of tags", "PUT", "/tm/tasks/{id}", false},
}

const (
	projNeighbour = int64(11)
	bugTag        = int64(31)
)

// twoBindings is a world with two bindings, each with its own token and
// project. The one of teamA has imported its two tasks and has since a pass to
// make that asks all nine kinds of request: comments in both directions, a card
// moved in iterion, a label put on a card, and one task that is new.
func twoBindings(t *testing.T, pair storePair) *world {
	t.Helper()
	wd := newWorld(t, pair)
	wd.weeek.AddTag(weeektest.TagSpec{ID: bugTag, Title: "bug"})
	wd.weeek.AddProject(weeektest.ProjectSpec{ID: projNeighbour, Name: "Neighbour"})
	wd.weeek.AddBoard(weeektest.BoardSpec{ID: 30, ProjectID: projNeighbour, Name: "Board"})
	wd.weeek.AddColumn(weeektest.ColumnSpec{ID: 300, BoardID: 30, Name: "Todo"})
	wd.weeek.AddColumn(weeektest.ColumnSpec{ID: 301, BoardID: 30, Name: "Finished"})
	wd.weeek.AddTask(weeektest.TaskSpec{ID: 7001, Title: "Task", Places: []weeektest.Place{{Board: 30, Column: 300}}})

	wd.createBinding(teamA)
	s := binding.SettingsOf(wd.record(teamA))
	s.TagMap = []binding.TagRow{{TagID: bugTag, Label: "bug"}}
	if _, err := wd.a.UpdateSettings(wd.ctx, teamA, s); err != nil {
		t.Fatalf("map the tag: %v", err)
	}
	wd.createBinding(teamB)
	n := binding.SettingsOf(wd.record(teamB))
	n.ProjectID = projNeighbour
	if _, err := wd.a.UpdateSettings(wd.ctx, teamB, n); err != nil {
		t.Fatalf("point the neighbour at its project: %v", err)
	}
	other := weeektest.RandomToken(t)
	wd.weeek.AcceptToken(other, "token-b")
	m, err := token.New(wd.secretStore, wd.sealer, teamB)
	if err != nil {
		t.Fatalf("token manager: %v", err)
	}
	if err := m.Save(wd.ctx, token.SaveInput{Value: other, APIHost: wd.srv.Host()}); err != nil {
		t.Fatalf("save the token of %s: %v", teamB, err)
	}

	wd.steps = reconcile.PassSteps()
	if got := wd.replica("prepare", wd.a).worker.Tick(wd.ctx); got != 2 {
		t.Fatalf("the preparing tick started %d passes, want 2", got)
	}
	s = binding.SettingsOf(wd.record(teamA))
	s.CommentsFromWeeek, s.CommentsToWeeek = true, true
	if _, err := wd.a.UpdateSettings(wd.ctx, teamA, s); err != nil {
		t.Fatalf("switch the comments on: %v", err)
	}
	wd.clock.Advance(interval)

	if _, _, err := wd.board.AddComment(reconcile.CardID(teamA, 5001), "operator", "from the card"); err != nil {
		t.Fatalf("comment the card: %v", err)
	}
	if _, err := wd.board.SetState(reconcile.CardID(teamA, 5001), native.StateDone); err != nil {
		t.Fatalf("move the card: %v", err)
	}
	labels := []string{"bug"}
	if _, err := wd.board.Update(reconcile.CardID(teamA, 6001), native.Patch{Labels: &labels}); err != nil {
		t.Fatalf("label the card: %v", err)
	}
	wd.weeek.AddTask(weeektest.TaskSpec{ID: 5002, Title: "New", Places: []weeektest.Place{{Board: boardA, Column: 100}}})
	return wd
}

// Scenario 2 (Т-4, НФТ-4.1…НФТ-4.3): 429 on each of the nine kinds of request
// of a pass. Nothing more is asked with that token in the pass, the neighbour
// passes in the same tick, the binding stays on and no replica takes it before
// the hint, and the native board goes on serving people. The hint is longer
// than the interval, so that the refusal to claim is the pause's.
func scenarioRateLimitOnEachKind(t *testing.T, pair storePair) {
	for _, kind := range passRequests {
		t.Run(kind.name, func(t *testing.T) {
			wd := twoBindings(t, pair)
			ra, rb := wd.replica("replica-a", wd.a), wd.replica("replica-b", wd.b)
			wd.weeek.AddRule(weeektest.Rule{Method: kind.method, Path: kind.path, Token: "token", Nth: 1,
				Action: weeektest.Respond(429, ``, "Retry-After", "600")})
			mark, cards := len(wd.weeek.Log()), wd.cards()

			answeredAt := wd.clock.Now()
			if got := sum(tickAll(wd.ctx, ra, rb)); got != 2 {
				t.Fatalf("%d passes on the tick, want one per binding", got)
			}
			limited := false
			for _, e := range wd.weeek.Log()[mark:] {
				switch {
				case e.Token != "token":
				case limited:
					t.Fatalf("a request went after the answer 429: %s %s", e.Method, e.Path)
				case e.Status == 429:
					limited = true
				}
			}
			if !limited {
				t.Fatalf("the pass asked no %s %s", kind.method, kind.path)
			}

			rec := wd.record(teamA)
			hintAt := binding.Norm(answeredAt.Add(600 * time.Second))
			if !rec.Enabled || rec.SuspendedReason != "" || rec.LastError == nil || rec.LastError.Class != "rate_limited" || rec.RetryNotBefore.Before(hintAt) {
				t.Fatalf("enabled %v suspended %q last_error %+v retry_not_before %v, want the hint %v",
					rec.Enabled, rec.SuspendedReason, rec.LastError, rec.RetryNotBefore, hintAt)
			}
			if b := wd.record(teamB); b.LastPass == nil || b.LastPass.Outcome != binding.OutcomeOK {
				t.Fatalf("the neighbour: %+v (%+v)", b.LastPass, b.LastError)
			}
			if kind.read && wd.cards() != cards {
				t.Fatal("cards were created or changed from data that was not read")
			}
			if _, err := wd.board.SetState(reconcile.CardID(teamA, 6001), native.StateInProgress); err != nil {
				t.Fatalf("move on the native board: %v", err)
			}

			passes := func() int {
				n := 0
				for _, e := range wd.weeek.Log() {
					if e.Token == "token" && e.Path == "/tm/projects" {
						n++
					}
				}
				return n
			}
			before := passes()
			for _, at := range []time.Time{wd.clock.Now().Add(interval), rec.RetryNotBefore.Add(-time.Second)} {
				wd.clock.Set(at)
				tickAll(wd.ctx, ra, rb)
				if passes() != before {
					t.Fatalf("at %v a replica took the binding before the hint", at)
				}
			}
			wd.clock.Set(rec.RetryNotBefore.Add(time.Second))
			tickAll(wd.ctx, ra, rb)
			if passes() != before+1 {
				t.Fatalf("%d passes after the hint, want one", passes()-before)
			}
		})
	}
}

// Scenario 3 (Т-7): passes cut by their deadline alternate between the
// replicas; each begins its comment reads with the task of the cursor the other
// one left, and the walk ends with the cursor erased and every task read.
func scenarioCursorAcrossReplicas(t *testing.T, pair storePair) {
	wd := commentsWorld(t, pair)
	reps := []*replica{wd.replica("replica-a", wd.a), wd.replica("replica-b", wd.b)}
	// Every comment read takes 90 s of the budget of 4 minutes.
	slow := wd.weeek.AddRule(weeektest.Rule{Method: "GET", Path: commentsRoute,
		After: func(*weeektest.World) { wd.clock.Advance(90 * time.Second) }})

	read := map[int64]bool{}
	var cursor int64
	for i := 0; i < 4; i++ {
		if i == 3 {
			wd.weeek.CancelRule(slow)
		}
		mark := len(wd.weeek.Log())
		if got := sum(tickAll(wd.ctx, reps[i%2])); got != 1 {
			t.Fatalf("pass %d: %d passes started, want 1", i+1, got)
		}
		reads := wd.commentReads(mark)
		if len(reads) == 0 || (i > 0 && reads[0] != cursor) {
			t.Fatalf("pass %d of %s read %v, want it to begin with the cursor %d", i+1, reps[i%2].name, reads, cursor)
		}
		for _, id := range reads {
			read[id] = true
		}
		rec := wd.record(teamOne)
		if rec.LastPass.Outcome != binding.OutcomeOK {
			t.Fatalf("pass %d: %+v", i+1, rec.LastPass)
		}
		cursor = rec.LastPass.CommentCursor
		if i < 3 && cursor == 0 {
			t.Fatalf("pass %d was not cut: %v", i+1, reads)
		}
		wd.clock.Advance(interval)
	}
	if cursor != 0 || len(read) != linkedTasks {
		t.Fatalf("cursor %d after the whole walk, %s", cursor, fmt.Sprint(read))
	}
}

// Scenario 4 (НФТ-3.2, Т-3в): a replica is stopped after WEEEK took a comment
// and before the pair was written, and releases nothing. Nobody takes the
// binding a second before its lease is over; then one replica does, and there
// is one comment, one creation request and one pair.
func scenarioStoppedAfterACommentWrite(t *testing.T, pair storePair) {
	wd := commentsWorld(t, pair)
	wd.say(5001, "from the card")
	crash := &crashStore{Store: wd.a}
	ra, rb := wd.replica("replica-a", crash), wd.replica("replica-b", wd.b)
	actx, stop := context.WithCancel(wd.ctx)
	defer stop()
	// The comment is made, the replica stops and the answer never comes.
	wd.weeek.AddRule(weeektest.Rule{Method: "POST", Path: commentsRoute, Nth: 1, Action: weeektest.Abort(-1),
		After: func(*weeektest.World) { stop() }})

	mark, claimAt := len(wd.weeek.Log()), wd.clock.Now()
	if n := ra.worker.Tick(actx); n != 1 {
		t.Fatalf("the stopped replica started %d passes", n)
	}
	if rec := wd.record(teamOne); crash.released.Load() != 1 || !strings.HasPrefix(rec.SyncLeaseOwner, "replica-a/") {
		t.Fatalf("release tried %d times, lease owner %q", crash.released.Load(), rec.SyncLeaseOwner)
	}
	if n := len(wd.weeek.Comments(5001)); n != 1 {
		t.Fatalf("%d comments in WEEEK after the stop, want the one that was made", n)
	}

	wd.clock.Set(claimAt.Add(binding.LeaseTTL - time.Second))
	if got := sum(tickAll(wd.ctx, rb)); got != 0 {
		t.Fatal("the binding was taken before its lease was over")
	}
	wd.clock.Set(claimAt.Add(binding.LeaseTTL + time.Second))
	if got := sum(tickAll(wd.ctx, rb)); got != 1 {
		t.Fatalf("after the lease %d passes started, want 1", got)
	}

	if n, posts := len(wd.weeek.Comments(5001)), wd.since(mark, "POST", "/comments"); n != 1 || posts != 1 {
		t.Fatalf("%d comments in WEEEK after %d creation requests, want one of each", n, posts)
	}
	card, err := wd.board.Get(reconcile.CardID(teamOne, 5001))
	if err != nil {
		t.Fatalf("the card: %v", err)
	}
	pairs := card.BoardLink.CommentPairs
	if len(pairs) != 1 || pairs[0].CardCommentID == "" || pairs[0].ExternalID == "" {
		t.Fatalf("records of the comments of the card: %+v", pairs)
	}
}
