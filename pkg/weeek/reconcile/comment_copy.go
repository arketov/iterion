package reconcile

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// The copies of the existing comments of a task into its new card (comment-sync
// spec, "Копирование"): every comment with a text, whenever it was written, goes
// into the one write that creates the card, together with its pair.

// commentCopies are the comments of a new card and the pairs of its link.
type commentCopies struct {
	comments []native.Comment
	pairs    []native.BoardLinkComment
}

// copyComments reads the comments of a task whose card is about to be created.
// deferred says the read failed and the card waits for a pass that reads them;
// the failure is recorded. The error is one that ends the pass or cuts it.
func (p *Pass) copyComments(ctx context.Context, task int64) (out commentCopies, deferred bool, err error) {
	if p.commentsRead == nil {
		p.commentsRead = map[int64]bool{}
	}
	p.commentsRead[task] = true
	list, err := p.WEEEK.Comments(ctx, task)
	if err != nil {
		if e := p.Fail(binding.FailureComments, OpReadComments, task, err); e != nil {
			return commentCopies{}, false, e
		}
		return commentCopies{}, true, nil
	}
	p.Stats.Comments.Tasks++
	return p.copiesOf(list), false, nil
}

// copiesOf makes the card comments and the pairs of a list of WEEEK comments,
// in the order of their creation; a list with a comment of unknown time keeps the
// order WEEEK gave. A comment whose time is unknown, or ahead of the clock of
// the replica, takes the time of the copy.
func (p *Pass) copiesOf(list []client.Comment) commentCopies {
	source := slices.DeleteFunc(slices.Clone(list), blankComment)
	if !slices.ContainsFunc(source, func(c client.Comment) bool { return c.CreatedAt.IsZero() }) {
		slices.SortStableFunc(source, func(a, b client.Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	}
	var out commentCopies
	now := p.Now().UTC()
	for _, c := range source {
		at := c.CreatedAt.UTC()
		if c.CreatedAt.IsZero() || at.After(now) {
			at = now
		}
		id := uuid.NewString()
		out.comments = append(out.comments, native.Comment{
			ID: id, Author: commentSignature(p.Binding.MemberNames, c.AuthorID), Body: c.Text, CreatedAt: at,
		})
		out.pairs = append(out.pairs, native.BoardLinkComment{CardCommentID: id, ExternalID: c.ID, Fingerprint: fingerprint(c.Text)})
	}
	return out
}
