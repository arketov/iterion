package reconcile

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/token"
)

// recordingOpener hands the token of the record to the client and remembers
// the credential it opened last: after a 401 the pass asks the record whether
// that very credential is still the saved one. The credential refuses to
// print and lives only as long as the pass.
type recordingOpener struct {
	inner Tokens
	mu    sync.Mutex
	cred  *token.Credential
}

// Open implements token.Opener.
func (o *recordingOpener) Open(ctx context.Context) (token.Credential, error) {
	c, err := o.inner.Open(ctx)
	if err == nil {
		o.mu.Lock()
		o.cred = &c
		o.mu.Unlock()
	}
	return c, err
}

func (o *recordingOpener) last() (token.Credential, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cred == nil {
		return token.Credential{}, false
	}
	return *o.cred, true
}

// logLine writes the one line of the pass (architecture spec, "Строка
// прохода"): key=value pairs in the order of the table, at the level the
// spec's table gives, after one warning line per item of the failure list (at
// most maxFailureLines). It has no token, no header and no name or description
// of a task or a card; the text of the error is the fixed template of its
// class, and what only the log may know (the message of WEEEK, the cause)
// follows as `detail`.
func (n *run) logLine(rep Report, end ending, streak int, cursor int64) {
	n.logFailures()
	s := rep.Stats
	outcome := string(binding.OutcomeOK)
	switch {
	case rep.Status == StatusSuspended:
		outcome = "suspended"
	case end.kind == endError:
		outcome = string(binding.OutcomeError)
	case len(n.p.Failures) > 0:
		outcome = string(binding.OutcomePartial)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "weeek sync: team=%s project=%d outcome=%s", n.rec.TeamID, n.ref.ProjectID, outcome)
	if end.kind == endCut {
		fmt.Fprintf(&b, " cut=%s", end.cut)
	}
	read, tasks, unfit := n.counted()
	tags := "unused"
	switch {
	case n.p.Project.TagsRead:
		tags = "read"
	case len(n.rec.TagMap) > 0:
		tags = "unread"
	}
	fmt.Fprintf(&b, " boards=%d/%d tasks=%d cards=%d tags=%s unfit=%d", read, len(n.p.Project.Boards), tasks, s.Cards, tags, unfit)
	im := s.Import
	fmt.Fprintf(&b, " created=%d import_candidates=%d import_rule_miss=%d import_filter_miss=%d import_deferred_state=%d import_deferred_tags=%d import_deferred_comments=%d",
		s.Created, im.Candidates, im.RuleMiss, im.FilterMiss, im.DeferredState, im.DeferredTags, im.DeferredComments)
	fmt.Fprintf(&b, " processed=%d unchanged=%d moved=%d (to_card=%d to_weeek=%d reopened=%d) forced_done=%d conflicts=%d refused=%d skipped_machine=%d skipped_column=%d raced=%d errors=%d skips=%d (column_absent=%d column_ambiguous=%d)",
		s.Processed, s.Unchanged, s.Moved(), s.MovedToCard, s.MovedToWeeek, s.Reopened, s.ForcedDone, s.Conflicts,
		s.Refused, s.SkippedMachine, s.SkippedColumn, s.Raced, s.Errors, s.Skips, s.SkipsAbsent, s.SkipsAmbiguous)
	l := s.Labels
	fmt.Fprintf(&b, " label_processed=%d label_unchanged=%d label_agreed=%d label_to_card=%d label_to_weeek=%d label_conflicts=%d label_skipped=%d label_errors=%d label_inert_rows=%d",
		l.Processed, l.Unchanged, l.Agreed, l.ToCard, l.ToWeeek, l.Conflicts, l.Skipped, l.Errors, l.InertRows)
	c := s.Comments
	fmt.Fprintf(&b, " comment_tasks=%d comment_to_card=%d comment_to_weeek=%d comment_copied=%d comment_in_flight=%d comment_undelivered=%d comment_no_time=%d",
		c.Tasks, c.ToCard, c.ToWeeek, c.Copied, c.InFlight, c.Undelivered, c.NoTime)
	at := "-"
	if cursor != 0 {
		at = strconv.FormatInt(cursor, 10)
	}
	q := rep.Requests
	fmt.Fprintf(&b, " failed=%d cursor=%s requests=structure:%d,task:%d,comments:%d,write:%d took=%.1fs",
		len(n.p.Failures), at, q.Structure, q.Task, q.Comments, q.Write, n.r.now().Sub(n.began).Seconds())
	if pe := end.err; pe != nil {
		fmt.Fprintf(&b, " class=%s", pe.class)
		if rep.Status == StatusSuspended {
			fmt.Fprintf(&b, " suspended=%s", rep.Suspension)
		}
		fmt.Fprintf(&b, " error=%q", pe.text)
		if pe.detail != "" {
			fmt.Fprintf(&b, " detail=%q", pe.detail)
		}
	}
	repeat := end.err != nil && repeating(end.err.class) && rep.Requests.Total() == 0 && streak > 1
	if repeat {
		fmt.Fprintf(&b, " repeat=%d", streak)
	}
	switch rep.Status {
	case StatusLeaseLost, StatusAddressChanged, StatusGone, StatusStoreFailed:
		fmt.Fprintf(&b, " result=not_recorded(%s)", rep.Status)
	}

	switch {
	case end.err == nil && (end.kind == endCut || len(n.p.Failures) > 0):
		n.r.log.Warn("%s", b.String())
	case end.err == nil, repeat:
		n.r.log.Info("%s", b.String())
	case ownFault(end.err.class):
		n.r.log.Error("%s", b.String())
	default:
		n.r.log.Warn("%s", b.String())
	}
}

// logFailures writes a warning line per item of the failure list, at most
// maxFailureLines; the line of the pass counts them all as `failed`.
func (n *run) logFailures() {
	for i, f := range n.p.Failures {
		if i == maxFailureLines {
			return
		}
		about := ""
		switch {
		case f.TaskID != 0:
			about = fmt.Sprintf(" task=%d", f.TaskID)
		case f.BoardTitle != "":
			about = fmt.Sprintf(" board=%q", f.BoardTitle)
		}
		n.r.log.Warn("weeek sync: failure team=%s project=%d kind=%s operation=%s%s class=%s error=%q",
			n.rec.TeamID, n.ref.ProjectID, f.Kind, f.Operation, about, f.Class, f.Message)
	}
}

// counted are the numbers of the snapshot for the line: the boards read, the
// distinct tasks of them and the distinct entries the client could not use.
func (n *run) counted() (boards, tasks, unfit int) {
	seen, skipped := map[int64]bool{}, map[int64]bool{}
	for _, b := range n.p.Project.Boards {
		if !b.Read {
			continue
		}
		boards++
		for _, t := range b.Tasks {
			seen[t.ID] = true
		}
		for _, s := range b.Skipped {
			if s.ID == 0 {
				unfit++
				continue
			}
			skipped[s.ID] = true
		}
	}
	if !n.snapshotComplete {
		return boards, 0, 0
	}
	return boards, len(seen), unfit + len(skipped)
}
