package reconcile

import (
	"errors"
	"strconv"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// The list of what a pass could not do (architecture spec, "Отказы и исход
// прохода"). The levels "binding" and "pass" end the pass and have no item;
// a board, the tags, a closed contract gate and a task or its comments have
// one, and the pass that has items and no error is `partial`.

// The operations of an item: the names of the calls of the client and of the
// writes of the pass. The set is closed.
const (
	OpReadBoardColumns = "read_board_columns"
	OpReadBoardTasks   = "read_board_tasks"
	OpReadTags         = "read_tags"
	OpReadComments     = "read_comments"
	OpCreateComment    = "create_comment"
	OpUndelivered      = "undelivered"
	OpWriteTags        = "write_tags"
	OpMoveColumn       = "move_column"
	OpSetCompleted     = "set_completed"
	OpConfirmTask      = "confirm_task"
	OpWriteCardLabels  = "write_card_labels"
	OpWriteCardLink    = "write_card_link"
)

// maxFailureLines is the number of warning lines of items one pass writes; the
// rest is told by the number `failed` of the line of the pass.
const maxFailureLines = 20

// callColumns is the call of a board that was not read for its column list.
const callColumns = "GET /tm/board-columns"

// capabilityOps are the operations of the items of a closed contract gate.
var capabilityOps = map[client.Capability]string{
	client.CapCommentsRead:  OpReadComments,
	client.CapCommentsWrite: OpCreateComment,
	client.CapTagsWrite:     OpWriteTags,
}

type failureKey struct {
	step      string
	kind      binding.FailureKind
	operation string
	taskID    int64
}

// AddFailure appends an item. One task gives at most one item per step and
// operation, a closed gate and the tags one item per pass; "undelivered" is one
// item per record that was not delivered, so it is never folded.
func (p *Pass) AddFailure(f binding.Failure) {
	key := failureKey{kind: f.Kind, operation: f.Operation, taskID: f.TaskID}
	switch {
	case f.Operation == OpUndelivered, f.Kind == binding.FailureBoard:
		p.Failures = append(p.Failures, f)
		return
	case f.Kind == binding.FailureTask, f.Kind == binding.FailureComments:
		key.step = p.step
	}
	if p.added[key] {
		return
	}
	if p.added == nil {
		p.added = map[failureKey]bool{}
	}
	p.added[key] = true
	p.Failures = append(p.Failures, f)
}

// Fail records that an operation of one task failed with an error of the
// client: kind `task` or `comments`, the class and the fixed text of the error.
// A closed contract gate adds one item `capability`, and no item for the calls
// it refused without sending them. It returns nil when the step goes on; an
// error that ends the pass (the level "binding" or "pass", an error that is not
// the client's, the deadline or a cancellation) is returned as it is, for the
// step to return, and nothing is recorded.
func (p *Pass) Fail(kind binding.FailureKind, operation string, taskID int64, err error) error {
	if err == nil {
		return nil
	}
	var ce *client.Error
	if isContextEnd(err) || errors.Is(err, ErrDeadline) || client.LevelOf(err).Latches() || !errors.As(err, &ce) {
		return err
	}
	if op, ok := capabilityOps[ce.Capability]; ok && ce.GateClosed {
		p.AddFailure(binding.Failure{
			Kind: binding.FailureCapability, Operation: op, Class: string(client.ClassContractUnconfirmed),
			Message: (&client.Error{Class: client.ClassContractUnconfirmed}).Error(),
		})
		// A call the closed gate refused never left: it is not a failure of
		// the task.
		if ce.Class == client.ClassContractUnconfirmed && ce.Status == 0 && ce.Write == nil {
			return nil
		}
	}
	p.AddFailure(binding.Failure{
		Kind: kind, Operation: operation, Class: string(ce.Class), Message: ce.Error(), TaskID: taskID,
	})
	return nil
}

// snapshotFailures adds the items of what the snapshot of the project did not
// read: one per board that was not read, and one for the tags when they were
// asked for.
func (p *Pass) snapshotFailures(withTags bool) {
	for _, b := range p.Project.Boards {
		if b.Read || b.Err == nil {
			continue
		}
		op := OpReadBoardTasks
		if b.Err.Call == callColumns {
			op = OpReadBoardColumns
		}
		p.AddFailure(binding.Failure{
			Kind: binding.FailureBoard, Operation: op, Class: string(b.Err.Class), Message: b.Err.Error(),
			BoardTitle: boardTitle(b.Board),
		})
	}
	if e := p.Project.TagsErr; withTags && !p.Project.TagsRead && e != nil {
		p.AddFailure(binding.Failure{Kind: binding.FailureResource, Operation: OpReadTags, Class: string(e.Class), Message: e.Error()})
	}
}

// boardTitle is the name of a board, or its number when WEEEK gave none: an
// item of a board always says which one.
func boardTitle(b client.Board) string {
	if b.Name != "" {
		return b.Name
	}
	return "#" + strconv.FormatInt(b.ID, 10)
}

// itemCount is the number of items that are about a task: the counter `errors`
// counts these and no other kind.
func (p *Pass) itemCount() int {
	n := 0
	for _, f := range p.Failures {
		if f.Kind == binding.FailureTask || f.Kind == binding.FailureComments {
			n++
		}
	}
	return n
}
