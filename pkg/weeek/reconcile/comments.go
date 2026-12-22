package reconcile

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/dispatcher/tracker"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
)

// The step of the comments, P8.2 (comment-sync spec). For every linked task, in
// the order of the task identifiers starting at the cursor: the comments of the
// task are read once; the records "in flight" of the link are matched with what
// is there; what is new on either side is written into the link as "in flight"
// before it is carried, carried, and written into the link again as a pair. Two
// writes of the link for a card that carries something, none for the others.
// Neither side's edits or deletions are carried.

// The texts of the items the step makes itself.
const (
	textSendUnconfirmed = "the comment was sent and its creation was not confirmed"
	textUndelivered     = "the comment was not delivered: two sends had an unknown outcome"
	textLinkTooLarge    = "the comment links of the card do not fit in its document"
)

// stepComments is P8.2. It stops early, leaving the cursor on the first task it
// did not finish, when the deadline came, when an error ended the pass or when
// the reads of the comments are closed; a task with a failure of its own is not
// marked by the cursor and comes again in the usual turn.
func stepComments(ctx context.Context, p *Pass) error {
	if !p.Binding.CommentsFromWeeek && !p.Binding.CommentsToWeeek {
		p.CommentCursor = 0
		return nil
	}
	walk := &commentWalk{p: p}
	for _, card := range p.commentCards() {
		p.CommentCursor = card.BoardLink.TaskID
		if err := mayWrite(ctx, p); err != nil {
			return err
		}
		stop, err := walk.task(ctx, card)
		if err != nil {
			return err
		}
		if stop {
			return nil
		}
	}
	p.CommentCursor = 0
	return nil
}

// commentCards are the cards whose comments the step carries, as the pass knows
// them now: an active link and a task of a board that was read. A card created
// in this pass, or a task whose comments were already read, is left out. The
// order is that of the task identifiers, from the first one not below the cursor
// and round to it.
func (p *Pass) commentCards() []*native.Issue {
	sv := surveyProject(importBoards(p))
	var out []*native.Issue
	for _, c := range p.Cards {
		card := p.current(c)
		if card.BoardLink == nil {
			continue
		}
		task := card.BoardLink.TaskID
		if classOf(p.Binding.TeamID, sv, task, card) != classLinked ||
			p.vanished[task] || p.commentsRead[task] || (p.imp != nil && p.imp.created[task]) {
			continue
		}
		out = append(out, card)
	}
	slices.SortFunc(out, func(a, b *native.Issue) int { return cmp.Compare(a.BoardLink.TaskID, b.BoardLink.TaskID) })
	from, _ := slices.BinarySearchFunc(out, p.CommentCursor, func(c *native.Issue, cursor int64) int {
		return cmp.Compare(c.BoardLink.TaskID, cursor)
	})
	return append(slices.Clone(out[from:]), out[:from]...)
}

// commentWalk is one walk of the step.
type commentWalk struct {
	p *Pass
	// writeClosed says the gate of the comment write closed in this pass:
	// nothing more is sent, and nothing is recorded as about to be sent.
	writeClosed bool
}

// task carries the comments of one task. stop says the walk ends here with the
// cursor on this task; the error is one that ends the pass or cuts it.
func (w *commentWalk) task(ctx context.Context, card *native.Issue) (stop bool, err error) {
	p := w.p
	task := card.BoardLink.TaskID
	to, from := p.Binding.CommentsToWeeek, p.Binding.CommentsFromWeeek
	records := slices.Clone(card.BoardLink.CommentPairs)
	fresh := p.cardCandidates(card, records)

	// Only the direction into WEEEK is on: a task with nothing to send and
	// nothing to look for is not read.
	if !from && len(fresh) == 0 && !slices.ContainsFunc(records, toWeeekInFlight) {
		p.countInFlight(records)
		return false, nil
	}

	list, err := p.WEEEK.Comments(ctx, task)
	if err != nil {
		if e := p.Fail(binding.FailureComments, OpReadComments, task, err); e != nil {
			return false, e
		}
		p.countInFlight(records)
		// A closed gate refuses every read that would follow.
		return refusedByGate(err), nil
	}
	p.Stats.Comments.Tasks++

	sides := newCommentSides(card, list, records)
	records = sides.matchInFlight(records)
	records, fresh = sides.pairSent(p.Binding.CommentPrefix, records, fresh)
	incoming := p.weeekCandidates(sides)
	records, incoming = sides.pairCopied(records, incoming)

	for _, c := range incoming {
		records = append(records, native.BoardLinkComment{ExternalID: c.ID, Fingerprint: fingerprint(c.Text)})
	}
	// resent are the fingerprints the records had before they were computed
	// anew for a send with the current template.
	resent := map[string]string{}
	if to && !w.writeClosed {
		for i, r := range records {
			c, ok := sides.card[r.CardCommentID]
			if !toWeeekInFlight(r) || !ok {
				continue
			}
			_, uncertain := splitFingerprint(r.Fingerprint)
			if uncertain >= maxUncertainSends {
				continue
			}
			resent[r.CardCommentID] = r.Fingerprint
			records[i].Fingerprint = joinFingerprint(fingerprint(outboundText(p.Binding.CommentPrefix, card, c)), uncertain)
		}
		for _, c := range fresh {
			records = append(records, native.BoardLinkComment{
				CardCommentID: c.ID, Fingerprint: fingerprint(outboundText(p.Binding.CommentPrefix, card, c)),
			})
		}
	}
	if to {
		for _, r := range records {
			if !toWeeekInFlight(r) {
				continue
			}
			if _, uncertain := splitFingerprint(r.Fingerprint); uncertain >= maxUncertainSends {
				p.Stats.Comments.Undelivered++
				p.AddFailure(binding.Failure{
					Kind: binding.FailureComments, Operation: OpUndelivered, Class: string(client.ClassWriteUnconfirmed),
					Message: textUndelivered, TaskID: task,
				})
			}
		}
	}

	// The records are in the link before anything is carried: a failure between
	// a write of a comment and the write of its pair leaves no way to carry it
	// twice.
	if p.commentLink(card, records) != nil {
		if err := mayWrite(ctx, p); err != nil {
			return false, err
		}
	}
	if kept, err := p.writeCommentRecords(card, task, records); err != nil || !kept {
		return false, err
	}

	var ended error
	if from {
		gone, err := p.commentsIntoCard(ctx, card, task, sides, records)
		var failed *NativeError
		if errors.As(err, &failed) {
			return false, err
		}
		if gone {
			return false, nil
		}
		ended = err
	}
	// attempted are the card comments a send was made for.
	attempted := map[string]bool{}
	if to && ended == nil {
		ended = w.send(ctx, card, task, sides, records, attempted)
	}
	for i, r := range records {
		if old, ok := resent[r.CardCommentID]; ok && toWeeekInFlight(r) && !attempted[r.CardCommentID] {
			records[i].Fingerprint = old
		}
	}

	// The pairs that were obtained are written even when the deadline came.
	if kept, err := p.writeCommentRecords(card, task, records); err != nil || !kept {
		if err == nil {
			err = ended
		}
		return false, err
	}
	p.countInFlight(records)
	return false, ended
}

// send sends the card comments of the records "in flight" to the task, in the
// order of the records, and records each outcome in them. The first failure ends
// the sends of the task: the order of the comments in WEEEK is kept.
func (w *commentWalk) send(ctx context.Context, card *native.Issue, task int64, sides *commentSides,
	records []native.BoardLinkComment, attempted map[string]bool,
) error {
	p := w.p
	for i, r := range records {
		c, ok := sides.card[r.CardCommentID]
		hash, uncertain := splitFingerprint(r.Fingerprint)
		if !toWeeekInFlight(r) || !ok || uncertain >= maxUncertainSends || w.writeClosed {
			continue
		}
		if err := mayWrite(ctx, p); err != nil {
			return err
		}
		attempted[c.ID] = true
		res, err := p.WEEEK.CreateComment(ctx, task, outboundText(p.Binding.CommentPrefix, card, c))
		if err == nil && res.Confirmed && !sides.weeekTaken[res.Comment.ID] {
			records[i].ExternalID, records[i].Fingerprint = res.Comment.ID, hash
			sides.weeekTaken[res.Comment.ID] = true
			p.Stats.Comments.ToWeeek++
			continue
		}
		if uncertainSend(err) {
			records[i].Fingerprint = joinFingerprint(hash, uncertain+1)
		}
		if err == nil {
			p.AddFailure(binding.Failure{
				Kind: binding.FailureComments, Operation: OpCreateComment, Class: string(client.ClassWriteUnconfirmed),
				Message: textSendUnconfirmed, TaskID: task,
			})
			return nil
		}
		var ce *client.Error
		if errors.As(err, &ce) && ce.GateClosed {
			w.writeClosed = true
		}
		return p.Fail(binding.FailureComments, OpCreateComment, task, err)
	}
	return nil
}

// uncertainSend says the outcome of a send is unknown: the comment may be in
// WEEEK. A nil error is the answer "sent, not confirmed" (or an answer that
// names a comment already paired). A definite refusal (4xx, 429) is not.
func uncertainSend(err error) bool {
	if err == nil || isContextEnd(err) {
		return true
	}
	var ce *client.Error
	if !errors.As(err, &ce) || ce.Level != client.LevelTask {
		return false
	}
	return ce.Status >= http.StatusInternalServerError || ce.Status == http.StatusRequestTimeout ||
		ce.Class == client.ClassUnavailable && ce.Status == 0
}

// refusedByGate says the call was not sent: the gate of its capability is closed.
func refusedByGate(err error) bool {
	var ce *client.Error
	return errors.As(err, &ce) && ce.GateClosed && ce.Class == client.ClassContractUnconfirmed && ce.Status == 0
}

// commentsIntoCard writes onto the card the WEEEK comments of the records "in
// flight" towards it, in the order of their creation, and puts the identifier
// the store gave into each record. gone says the card takes no more: it was
// deleted or its document is full.
func (p *Pass) commentsIntoCard(ctx context.Context, card *native.Issue, task int64, sides *commentSides,
	records []native.BoardLinkComment,
) (gone bool, err error) {
	var due []int
	for i, r := range records {
		if _, ok := sides.weeek[r.ExternalID]; ok && toCardInFlight(r) {
			due = append(due, i)
		}
	}
	slices.SortStableFunc(due, func(a, b int) int {
		return sides.weeek[records[a].ExternalID].CreatedAt.Compare(sides.weeek[records[b].ExternalID].CreatedAt)
	})
	for _, i := range due {
		if err := mayWrite(ctx, p); err != nil {
			return false, err
		}
		c := sides.weeek[records[i].ExternalID]
		updated, added, err := p.Native.AddComment(card.ID, commentSignature(p.Binding.MemberNames, c.AuthorID), c.Text)
		if err != nil {
			return true, p.commentWriteError(task, "write a comment", err)
		}
		p.noteCard(updated)
		records[i].CardCommentID = added.ID
		p.Stats.Comments.ToCard++
	}
	return false, nil
}

// commentLink is the link of the card with the records in it, nil when the card
// holds exactly them already.
func (p *Pass) commentLink(card *native.Issue, records []native.BoardLinkComment) *native.BoardLink {
	current := p.current(card)
	link := current.BoardLink.Clone()
	link.CommentPairs = slices.Clone(records)
	if link.Equal(current.BoardLink) {
		return nil
	}
	return link
}

// writeCommentRecords writes the records into the link of the card, when they
// differ from what it holds. kept is false when the card cannot take them: it
// was deleted or its document is full.
func (p *Pass) writeCommentRecords(card *native.Issue, task int64, records []native.BoardLinkComment) (kept bool, err error) {
	link := p.commentLink(card, records)
	if link == nil {
		return true, nil
	}
	updated, err := p.Native.Update(card.ID, native.Patch{BoardLink: link})
	if err != nil {
		return false, p.commentWriteError(task, "write a link", err)
	}
	p.noteCard(updated)
	return true, nil
}

// commentWriteError tells what a failed write of a card means: nothing for a
// card deleted since the pass read it, a failure of the task for a document that
// is full, else the failure of the native board that ends the pass.
func (p *Pass) commentWriteError(task int64, operation string, err error) error {
	switch {
	case errors.Is(err, tracker.ErrNotFound):
		return nil
	case documentTooLarge(err):
		p.AddFailure(binding.Failure{
			Kind: binding.FailureTask, Operation: OpWriteCardLink, Class: string(ClassNativeBoardFailed),
			Message: textLinkTooLarge, TaskID: task,
		})
		return nil
	}
	return Native(operation, err)
}

// documentTooLarge says the card store refused a write because the document of
// the card would pass the size limit of the database.
func documentTooLarge(err error) bool {
	var se interface{ HasErrorCode(int) bool }
	if !errors.As(err, &se) {
		return false
	}
	return slices.ContainsFunc([]int{10334, 17280, 17419, 17420}, se.HasErrorCode)
}

// toWeeekInFlight is a record of a card comment whose WEEEK half is not known.
func toWeeekInFlight(r native.BoardLinkComment) bool {
	return r.CardCommentID != "" && r.ExternalID == ""
}

// toCardInFlight is a record of a WEEEK comment whose card half is not known.
func toCardInFlight(r native.BoardLinkComment) bool {
	return r.CardCommentID == "" && r.ExternalID != ""
}

func (p *Pass) countInFlight(records []native.BoardLinkComment) {
	for _, r := range records {
		if toWeeekInFlight(r) || toCardInFlight(r) {
			p.Stats.Comments.InFlight++
		}
	}
}

// cardCandidates are the comments of the card that have to go to WEEEK and have
// no record yet: written since the direction was switched on, by anyone but the
// dispatcher and the integration itself. The order is that of creation.
func (p *Pass) cardCandidates(card *native.Issue, records []native.BoardLinkComment) []native.Comment {
	since := p.Binding.CommentsToWeeekSince
	if !p.Binding.CommentsToWeeek || since.IsZero() {
		return nil
	}
	taken := make(map[string]bool, len(records))
	for _, r := range records {
		taken[r.CardCommentID] = true
	}
	var out []native.Comment
	for _, c := range card.Comments {
		if c.ID == "" || taken[c.ID] || c.CreatedAt.Before(since) || strings.TrimSpace(c.Body) == "" ||
			strings.TrimSpace(c.Author) == native.DispatcherCommentAuthor || signed(c) {
			continue
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b native.Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

// commentSides are the comments of one task on both sides, and which of them a
// record holds already: each comment goes to one record only.
type commentSides struct {
	issue     *native.Issue
	cardList  []native.Comment
	weeekList []client.Comment
	card      map[string]native.Comment
	weeek     map[string]client.Comment

	cardTaken, weeekTaken map[string]bool
}

func newCommentSides(card *native.Issue, list []client.Comment, records []native.BoardLinkComment) *commentSides {
	s := &commentSides{
		issue: card, cardList: card.Comments, weeekList: list,
		card: make(map[string]native.Comment, len(card.Comments)), weeek: make(map[string]client.Comment, len(list)),
		cardTaken: map[string]bool{}, weeekTaken: map[string]bool{},
	}
	for _, c := range card.Comments {
		if c.ID != "" {
			s.card[c.ID] = c
		}
	}
	for _, c := range list {
		s.weeek[c.ID] = c
	}
	for _, r := range records {
		if r.CardCommentID != "" {
			s.cardTaken[r.CardCommentID] = true
		}
		if r.ExternalID != "" {
			s.weeekTaken[r.ExternalID] = true
		}
	}
	return s
}

// freeWeeek is the first WEEEK comment with the fingerprint that no record
// holds; it takes it.
func (s *commentSides) freeWeeek(hash string) (string, bool) {
	for _, c := range s.weeekList {
		if !s.weeekTaken[c.ID] && fingerprint(c.Text) == hash {
			s.weeekTaken[c.ID] = true
			return c.ID, true
		}
	}
	return "", false
}

// freeSigned is the first card comment of the integration with the fingerprint
// that no record holds; it takes it.
func (s *commentSides) freeSigned(hash string) (string, bool) {
	for _, c := range s.cardList {
		if c.ID != "" && !s.cardTaken[c.ID] && signed(c) && fingerprint(c.Body) == hash {
			s.cardTaken[c.ID] = true
			return c.ID, true
		}
	}
	return "", false
}

// matchInFlight looks for the other half of every record "in flight", in the
// order of the records. A record towards the card whose WEEEK comment is gone
// and that has no card comment is dropped: there is nothing to carry.
func (s *commentSides) matchInFlight(records []native.BoardLinkComment) []native.BoardLinkComment {
	out := make([]native.BoardLinkComment, 0, len(records))
	for _, r := range records {
		hash, _ := splitFingerprint(r.Fingerprint)
		switch {
		case toWeeekInFlight(r):
			if id, ok := s.freeWeeek(hash); ok {
				r.ExternalID, r.Fingerprint = id, hash
			}
		case toCardInFlight(r):
			if id, ok := s.freeSigned(hash); ok {
				r.CardCommentID = id
				break
			}
			c, ok := s.weeek[r.ExternalID]
			if !ok || blankComment(c) {
				continue
			}
			// The card gets the text of now.
			r.Fingerprint = fingerprint(c.Text)
		}
		out = append(out, r)
	}
	return out
}

// pairSent pairs a new card comment with a WEEEK comment that already holds the
// text it would be sent with: the record of an earlier send was lost. It returns
// the records and the comments still to send.
func (s *commentSides) pairSent(template string, records []native.BoardLinkComment, fresh []native.Comment) ([]native.BoardLinkComment, []native.Comment) {
	var rest []native.Comment
	for _, c := range fresh {
		hash := fingerprint(outboundText(template, s.issue, c))
		if id, ok := s.freeWeeek(hash); ok {
			records = append(records, native.BoardLinkComment{CardCommentID: c.ID, ExternalID: id, Fingerprint: hash})
			s.cardTaken[c.ID] = true
			continue
		}
		rest = append(rest, c)
	}
	return records, rest
}

// weeekCandidates are the WEEEK comments that have to be written onto the card:
// created since the direction was switched on and held by no record. A comment
// without a time that could be read is not carried, only counted.
func (p *Pass) weeekCandidates(s *commentSides) []client.Comment {
	since := p.Binding.CommentsFromWeeekSince
	if !p.Binding.CommentsFromWeeek {
		return nil
	}
	var out []client.Comment
	for _, c := range s.weeekList {
		if s.weeekTaken[c.ID] || blankComment(c) {
			continue
		}
		if c.CreatedAt.IsZero() {
			p.Stats.Comments.NoTime++
			continue
		}
		if since.IsZero() || c.CreatedAt.Before(since) {
			continue
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b client.Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

// pairCopied pairs a new WEEEK comment with a card comment of the integration
// that already holds its text: the record of an earlier copy was lost. It returns
// the records and the comments still to write.
func (s *commentSides) pairCopied(records []native.BoardLinkComment, incoming []client.Comment) ([]native.BoardLinkComment, []client.Comment) {
	var rest []client.Comment
	for _, c := range incoming {
		hash := fingerprint(c.Text)
		if id, ok := s.freeSigned(hash); ok {
			records = append(records, native.BoardLinkComment{CardCommentID: id, ExternalID: c.ID, Fingerprint: hash})
			s.weeekTaken[c.ID] = true
			continue
		}
		rest = append(rest, c)
	}
	return records, rest
}
