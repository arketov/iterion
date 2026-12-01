package reconcile

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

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
// spec's table gives. It has no token, no header and no name or description
// of a task or a card; the text of the error is the fixed template of its
// class, and what only the log may know (the message of WEEEK, the cause)
// follows as `detail`.
func (n *run) logLine(rep Report, end ending, streak int) {
	s := rep.Stats
	outcome := "ok"
	switch {
	case end.kind == endCut:
		outcome = "cut"
	case rep.Status == StatusSuspended:
		outcome = "suspended"
	case end.kind == endError:
		outcome = "error"
	}
	tasks := 0
	if n.snapshotComplete {
		tasks = len(n.p.Snapshot.Tasks)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "weeek sync: team=%s board=%d outcome=%s tasks=%d cards=%d created=%d processed=%d unchanged=%d moved=%d (to_card=%d to_weeek=%d reopened=%d) forced_done=%d conflicts=%d refused=%d skipped_machine=%d raced=%d errors=%d unfit=%d requests=read:%d,task:%d,write:%d took=%.1fs",
		n.rec.TeamID, n.ref.BoardID, outcome, tasks, s.Cards, s.Created, s.Processed, s.Unchanged,
		s.Moved(), s.MovedToCard, s.MovedToWeeek, s.Reopened, s.ForcedDone, s.Conflicts, s.Refused,
		s.SkippedMachine, s.Raced, s.Errors, n.unfit,
		rep.Requests.Structure, rep.Requests.Task, rep.Requests.Write, time.Since(n.began).Seconds())
	if pe := end.err; pe != nil {
		fmt.Fprintf(&b, " class=%s error=%q", pe.class, pe.text)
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
	case end.kind == endCut:
		n.r.log.Warn("%s", b.String())
	case end.err == nil:
		n.r.log.Info("%s", b.String())
	case repeat:
		n.r.log.Info("%s", b.String())
	case ownFault(end.err.class):
		n.r.log.Error("%s", b.String())
	default:
		n.r.log.Warn("%s", b.String())
	}
}
