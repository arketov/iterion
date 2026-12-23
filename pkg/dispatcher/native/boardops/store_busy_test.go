package boardops

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/gofrs/flock"

	"github.com/arketov/iterion/pkg/dispatcher/native"
)

// A board tool whose write finds the store busy returns the busy text as the
// tool's error — the same error every transport relays — and, like any failed
// store write, an effect that is not known: the engine does not repeat the
// node blind (ADR-151, contracts/file-store-busy.md).
func TestBoardToolsReturnTheBusyTextAsATypedUndecidedWrite(t *testing.T) {
	t.Setenv(native.LockWaitEnv, "40ms")
	root := t.TempDir()
	s, err := native.NewStore(root)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	card, err := s.Create(native.Issue{Title: "existing"})
	if err != nil {
		t.Fatal(err)
	}
	l := flock.New(native.LockPath(root))
	if ok, err := l.TryLock(); err != nil || !ok {
		t.Fatalf("hold the lock: %v %v", ok, err)
	}
	defer l.Unlock()

	caps := NewCapabilities(strings.Join(AllCapabilities(), ","))
	calls := map[string]string{
		"create_issue":  `{"title":"new"}`,
		"comment_issue": `{"id":"` + card.ID + `","body":"hi"}`,
	}
	for tool, args := range calls {
		_, err := Call(s, caps, tool, json.RawMessage(args))
		if err == nil {
			t.Fatalf("%s: no error while the store is busy", tool)
		}
		if !strings.HasPrefix(err.Error(), "native store busy: the board write lock ") ||
			!strings.Contains(err.Error(), "nothing was written — retry") {
			t.Errorf("%s: the tool error %q does not carry the busy text", tool, err.Error())
		}
		if !native.IsStoreBusy(err) {
			t.Errorf("%s: errors.As no longer reaches the store's busy error", tool)
		}
		var amb interface{ AmbiguousEffect() bool }
		if !errors.As(err, &amb) || !amb.AmbiguousEffect() {
			t.Errorf("%s: a busy refusal must be an undecided write for node recovery", tool)
		}
	}
}
