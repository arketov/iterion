package reconcile

import "github.com/arketov/iterion/pkg/dispatcher/native"

// The classes of the tasks (project-snapshot spec, "Классы задач"): how the
// pass tells the tasks of one snapshot apart by the card of the computed
// identifier. This is the one home of the rule "skipped as a whole". A class is
// worked out anew on every pass, for every task before the first write, and
// kept nowhere.

type surveyClass int

const (
	// classNone: there is no task in the snapshot and no active link for it.
	classNone surveyClass = iota
	// classUnfit: some read board could not parse the task.
	classUnfit
	// classDeleted: the task carries the mark of deletion.
	classDeleted
	// classDoneNoCard: completed and without a card: not imported.
	classDoneNoCard
	// classCandidate: open and without a card: the import decides.
	classCandidate
	// classLostLink: the card of the computed identifier has no link.
	classLostLink
	// classForeignLink: the card has a link that is not active.
	classForeignLink
	// classLinked: an active link and a task whose own board is read or left
	// the list of the boards: every step works.
	classLinked
	// classOwnBoardUnread: an active link whose own board is listed and not
	// read: the task is left out of every step.
	classOwnBoardUnread
	// classMissing: an active link and no task in the snapshot.
	classMissing
)

// activeLink says the card has an active link: of the kind of the integration,
// on the identifier computed from the key and the task of the link. The board
// takes no part.
func activeLink(key string, card *native.Issue) bool {
	l := card.BoardLink
	return l != nil && l.Kind == LinkKind && card.ID == CardID(key, l.TaskID)
}

// classOf is the class of one task of the binding with the key; card is the
// card of the identifier computed for the task, nil when the board has none.
// The conditions are checked from the top, the first one that holds is the
// class. A card without a task in the snapshot is classed only by its active
// link.
func classOf(key string, sv *survey, taskID int64, card *native.Issue) surveyClass {
	if sv.unfit[taskID] {
		return classUnfit
	}
	t := sv.tasks[taskID]
	if t != nil {
		switch {
		case t.task.Deleted:
			return classDeleted
		case card == nil && t.task.Completed:
			return classDoneNoCard
		case card == nil:
			return classCandidate
		case card.BoardLink == nil:
			return classLostLink
		case !activeLink(key, card) || card.BoardLink.TaskID != taskID:
			return classForeignLink
		}
	}
	if card == nil || !activeLink(key, card) || card.BoardLink.TaskID != taskID {
		return classNone
	}
	switch {
	case sv.unread(card.BoardLink.BoardID):
		return classOwnBoardUnread
	case t == nil:
		return classMissing
	}
	return classLinked
}
