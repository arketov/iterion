package weeek

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/reconcile"
)

// Пв6 (migration spec, "Проверки выкатки и отката"): the rollback of the
// version. A server without the integration, while the binding stays enabled,
// writes nothing anywhere — it has no worker, so no pass runs, whatever the
// operator does on the native board meanwhile; the return continues from the
// agreed values of the links, and the first pass over sides that did not change
// writes nothing. Over the real stores of the local mode and the fake WEEEK
// server.

func TestService_RollbackAndReturnContinueFromTheAgreedValuesOfTheLinks(t *testing.T) {
	l := newLocal(t)
	l.saveToken()
	l.createBinding(true)
	// The status works by the names of the columns: the record in its v2 form,
	// with the rule that imports the column of the task and the flag of done on.
	filter := false
	if _, err := l.bindings.UpdateSettings(ctx, binding.LocalKey, binding.Settings{
		ProjectID: pid, IntervalSeconds: 120, AssigneeFilter: &filter, MarkCompletedOnDone: true,
		ImportRules: []binding.ImportRule{{State: native.StateBacklog, ColumnName: "Todo"}},
		StatusMap: []binding.StatusRow{
			{State: native.StateBacklog, ColumnName: "Todo"},
			{State: native.StateDone, ColumnName: "Finished"},
		},
	}); err != nil {
		t.Fatalf("set the map by names: %v", err)
	}

	// The integration at work: the import makes the card of the task.
	l.runWith(5 * time.Minute)
	id := reconcile.CardID(binding.LocalKey, 5001)
	card, err := l.board.Get(id)
	if err != nil || card.BoardLink == nil || card.BoardLink.TaskID != 5001 {
		t.Fatalf("the import did not link the card of the task: %+v (%v)", card, err)
	}
	if got := l.cards(); got == "" {
		t.Fatal("empty board")
	}

	// The rollback: a server without the integration. Nothing builds a worker,
	// so nothing reads the binding, the board or WEEEK: the binding file, the
	// board and the journal of the fake server stay as they were.
	bindingFile := func() []byte {
		raw, err := os.ReadFile(binding.FilePath(l.dir))
		if err != nil {
			t.Fatalf("read the binding file: %v", err)
		}
		return raw
	}
	atRest, fileBefore, journal := l.cards(), bindingFile(), len(l.world.Log())
	l.clock.Advance(time.Hour)
	if l.cards() != atRest || !bytes.Equal(bindingFile(), fileBefore) || len(l.world.Log()) != journal {
		t.Fatal("a server without the integration wrote to the board, the binding or WEEEK")
	}

	// The return over sides that did not change: the first pass writes
	// nothing to WEEEK (no write, no confirming read) and nothing to the board.
	c0 := l.world.Counts()
	l.runWith(5 * time.Minute)
	if c := l.world.Counts(); c.Write != c0.Write || c.Task != c0.Task {
		t.Fatalf("the first passes after the return made %d writes and %d task reads", c.Write-c0.Write, c.Task-c0.Task)
	}
	if l.cards() != atRest {
		t.Fatal("the first passes after the return changed the native board")
	}

	// The operator moves the card in iterion while the integration is away; on
	// the return the passes carry exactly that to WEEEK: the column and the
	// flag of done, one confirming read, nothing else.
	if _, err := l.board.SetState(id, native.StateDone); err != nil {
		t.Fatalf("move the card: %v", err)
	}
	l.clock.Advance(time.Hour)
	c0 = l.world.Counts()
	l.runWith(5 * time.Minute)
	c := l.world.Counts()
	if c.Write-c0.Write != 2 || c.Task-c0.Task != 1 {
		t.Fatalf("the return made %d writes and %d task reads, want 2 and 1", c.Write-c0.Write, c.Task-c0.Task)
	}
	task, ok := l.world.Task(5001)
	if !ok || task.Places[0].Column != colDone || !task.Completed {
		t.Fatalf("the task in WEEEK: %+v", task)
	}
	moved, err := l.board.Get(id)
	if err != nil || moved.State != native.StateDone || moved.BoardLink.State != native.StateDone ||
		moved.BoardLink.ColumnID != colDone || !moved.BoardLink.Completed {
		t.Fatalf("the card and its link after the return: %+v (%v)", moved, err)
	}

	// And at rest again: more passes, no writes (НФТ-2).
	rest, c1 := l.cards(), l.world.Counts()
	l.runWith(10 * time.Minute)
	if c2 := l.world.Counts(); c2.Write != c1.Write || c2.Task != c1.Task || l.cards() != rest {
		t.Fatalf("passes at rest wrote: %d writes, %d task reads", c2.Write-c1.Write, c2.Task-c1.Task)
	}
}
