package cli

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/flock"

	"github.com/arketov/iterion/pkg/dispatcher/native"
)

// The file store refuses a write that ran out of wait for the board write lock
// (contracts/file-store-busy.md). For `iterion issue` that is an ordinary failed
// command: the text on stderr and exit 1 — never exit 2, which is for input
// errors — and with --json {"error": …}. cmd/iterion/main.go maps any error that
// is neither ErrUserInput, ErrReported nor an AttentionError to exit 1 and prints
// it through the --json printer, so the refusal must reach it as itself.
func TestIssueWritingCommandsFailAsBusyWithoutBeingUserInputErrors(t *testing.T) {
	t.Setenv(native.LockWaitEnv, "40ms")
	storeDir, id := seedIssueCard(t, native.Issue{Title: "existing"})
	common := IssueCommonOptions{StoreDir: storeDir}
	root := filepath.Join(storeDir, "dispatcher")

	l := flock.New(native.LockPath(root))
	if ok, err := l.TryLock(); err != nil || !ok {
		t.Fatalf("hold the lock: %v %v", ok, err)
	}
	defer l.Unlock()

	title := "renamed"
	commands := map[string]func(p *Printer) error{
		"create": func(p *Printer) error {
			return RunIssueCreate(p, IssueCreateOptions{IssueCommonOptions: common, Title: "new"})
		},
		"move": func(p *Printer) error {
			return RunIssueMove(p, IssueMoveOptions{IssueCommonOptions: common, IDOrPrefix: id, To: native.StateReady})
		},
		"update": func(p *Printer) error {
			return RunIssueUpdate(p, IssueUpdateOptions{IssueCommonOptions: common, IDOrPrefix: id, Title: &title})
		},
		"close": func(p *Printer) error {
			return RunIssueClose(p, IssueRefOptions{IssueCommonOptions: common, IDOrPrefix: id})
		},
		"delete": func(p *Printer) error {
			return RunIssueDelete(p, IssueDeleteOptions{IssueCommonOptions: common, IDOrPrefix: id, Yes: true})
		},
		"board init": func(p *Printer) error {
			return RunIssueBoardInit(p, IssueBoardInitOptions{IssueCommonOptions: common, Force: true})
		},
	}
	for name, run := range commands {
		for _, format := range []OutputFormat{OutputHuman, OutputJSON} {
			var out bytes.Buffer
			err := run(&Printer{W: &out, Format: format})
			if err == nil {
				t.Errorf("%s: no error while the store is busy", name)
				continue
			}
			if !native.IsStoreBusy(err) || !strings.HasPrefix(err.Error(), "native store busy: the board write lock ") {
				t.Errorf("%s: error %q is not the busy refusal", name, err)
			}
			var attention *AttentionError
			if errors.Is(err, ErrUserInput) || errors.Is(err, ErrReported) || errors.As(err, &attention) {
				t.Errorf("%s: the refusal is classed as input, reported or attention — the exit code would not be 1", name)
			}
			if out.Len() != 0 {
				t.Errorf("%s: wrote %q to stdout before failing; the failure is main's to print", name, out.String())
			}
		}
	}

	card, err := reloadIssue(t, storeDir, id)
	if err != nil || card.Title != "existing" || card.State == native.StateReady {
		t.Fatalf("a refused command changed the card: %+v err=%v", card, err)
	}
}

func TestIssueReadingCommandsDoNotWaitForTheLock(t *testing.T) {
	t.Setenv(native.LockWaitEnv, "off") // a read that waited would hang here
	storeDir, id := seedIssueCard(t, native.Issue{Title: "existing"})
	common := IssueCommonOptions{StoreDir: storeDir}
	l := flock.New(native.LockPath(filepath.Join(storeDir, "dispatcher")))
	if ok, err := l.TryLock(); err != nil || !ok {
		t.Fatalf("hold the lock: %v %v", ok, err)
	}
	defer l.Unlock()

	var out bytes.Buffer
	p := &Printer{W: &out, Format: OutputJSON}
	if err := RunIssueList(p, IssueListOptions{IssueCommonOptions: common}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if err := RunIssueShow(p, IssueRefOptions{IssueCommonOptions: common, IDOrPrefix: id}); err != nil {
		t.Fatalf("show: %v", err)
	}
	if err := RunIssueBoardShow(p, common); err != nil {
		t.Fatalf("board show: %v", err)
	}
}
