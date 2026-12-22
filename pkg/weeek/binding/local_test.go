package binding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/store"
)

// The contract suite on the memory store (no file).
func TestBindingContract_Memory(t *testing.T) {
	runSuite(t, func(t *testing.T) *harness {
		clk := newClock()
		s := NewMemoryStore(WithClock(clk.Now))
		return &harness{store: s, ctx: context.Background(), clock: clk, raw: rawFromStore(s)}
	})
}

// The same suite on the file store in a temporary directory (also on a
// Windows host: nothing here relies on POSIX modes). The lock wait is long so
// that the checks which hammer the file from many goroutines never meet
// ErrFileBusy; the busy case has its own test with a short wait.
func TestBindingContract_File(t *testing.T) {
	runSuite(t, func(t *testing.T) *harness {
		clk := newClock()
		path := FilePath(t.TempDir())
		return &harness{
			store: NewFileStore(path, WithClock(clk.Now), WithLockWait(30*time.Second)),
			ctx:   context.Background(),
			clock: clk,
			raw:   rawFromFile(path),
		}
	})
}

// The same suite on two store instances over one file, the way the studio and
// a console command share a directory: every operation goes to either
// instance, so the in-process mutex proves nothing and the file lock and the
// re-read under it carry the correctness (check 15, 24 and the others).
func TestBindingContract_FileTwoInstances(t *testing.T) {
	runSuite(t, func(t *testing.T) *harness {
		clk := newClock()
		path := FilePath(t.TempDir())
		a := NewFileStore(path, WithClock(clk.Now), WithLockWait(30*time.Second))
		b := NewFileStore(path, WithClock(clk.Now), WithLockWait(30*time.Second))
		return &harness{store: &alternating{stores: []Store{a, b}}, ctx: context.Background(), clock: clk, raw: rawFromFile(path)}
	})
}

// alternating sends each call to the next store of the list.
type alternating struct {
	stores []Store
	n      atomic.Uint64
}

func (a *alternating) next() Store { return a.stores[int(a.n.Add(1))%len(a.stores)] }

func (a *alternating) Create(ctx context.Context, key string, s Settings) (Binding, error) {
	return a.next().Create(ctx, key, s)
}
func (a *alternating) UpdateSettings(ctx context.Context, key string, s Settings) (Binding, error) {
	return a.next().UpdateSettings(ctx, key, s)
}
func (a *alternating) Enable(ctx context.Context, key string) (Binding, error) {
	return a.next().Enable(ctx, key)
}
func (a *alternating) Disable(ctx context.Context, key string) (Binding, error) {
	return a.next().Disable(ctx, key)
}
func (a *alternating) ClearSuspension(ctx context.Context, key string, r SuspendedReason) (Binding, bool, error) {
	return a.next().ClearSuspension(ctx, key, r)
}
func (a *alternating) Get(ctx context.Context, key string) (Binding, error) {
	return a.next().Get(ctx, key)
}
func (a *alternating) List(ctx context.Context) ([]Binding, error) { return a.next().List(ctx) }
func (a *alternating) Due(ctx context.Context, now time.Time) ([]Binding, error) {
	return a.next().Due(ctx, now)
}
func (a *alternating) Claim(ctx context.Context, key string, seen, at time.Time, owner string, lease time.Duration) (Binding, bool, error) {
	return a.next().Claim(ctx, key, seen, at, owner, lease)
}
func (a *alternating) Suspend(ctx context.Context, key string, p PassRef, r SuspendedReason, at time.Time) (bool, error) {
	return a.next().Suspend(ctx, key, p, r, at)
}
func (a *alternating) RecordResult(ctx context.Context, key string, p PassRef, r Result) error {
	return a.next().RecordResult(ctx, key, p, r)
}
func (a *alternating) Release(ctx context.Context, key, owner string) error {
	return a.next().Release(ctx, key, owner)
}
func (a *alternating) Delete(ctx context.Context, key string) error { return a.next().Delete(ctx, key) }

// --- extra checks required of the file store ---

func fileStore(t *testing.T, opts ...Option) (*LocalStore, string, *clock) {
	t.Helper()
	clk := newClock()
	path := FilePath(t.TempDir())
	return NewFileStore(path, append([]Option{WithClock(clk.Now)}, opts...)...), path, clk
}

func writeRaw(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readRaw(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFileStore_FilePathIsNextToTheBoardFile(t *testing.T) {
	got := FilePath(filepath.Join("store"))
	want := filepath.Join("store", "dispatcher", "weeek-binding.json")
	if got != want {
		t.Fatalf("FilePath = %q, want %q", got, want)
	}
}

func TestFileStore_DataSurvivesReopening(t *testing.T) {
	s, path, clk := fileStore(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, LocalKey, validSettings()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enable(ctx, LocalKey); err != nil {
		t.Fatal(err)
	}
	pass := PassRef{Owner: "o", ProjectID: 101, BoardID: 202}
	if _, ok, err := s.Claim(ctx, LocalKey, time.Time{}, clk.Now(), pass.Owner, LeaseTTL); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if err := s.RecordResult(ctx, LocalKey, pass, errResult(clk.Now())); err != nil {
		t.Fatal(err)
	}
	want, _ := s.Get(ctx, LocalKey)

	reopened := NewFileStore(path)
	got, err := reopened.Get(ctx, LocalKey)
	if err != nil {
		t.Fatal(err)
	}
	sameRecord(t, got, want, "the record after reopening the file")
}

func TestFileStore_ChangeByAnotherInstanceIsVisibleWithoutRestart(t *testing.T) {
	first, path, _ := fileStore(t)
	second := NewFileStore(path)
	ctx := context.Background()
	if _, err := first.Create(ctx, "a", validSettings()); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Get(ctx, "a"); err != nil {
		t.Fatalf("the second instance does not see the record created by the first: %v", err)
	}
	if _, err := second.Enable(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if b, _ := first.Get(ctx, "a"); !b.Enabled {
		t.Fatal("the first instance does not see the change made by the second")
	}
	if err := second.Delete(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Get(ctx, "a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the first instance still sees the deleted record: %v", err)
	}
}

func TestFileStore_ClaimIsACompareAndSetBetweenInstances(t *testing.T) {
	first, path, clk := fileStore(t, WithLockWait(30*time.Second))
	ctx := context.Background()
	if _, err := first.Create(ctx, "a", validSettings()); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Enable(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	const n = 8
	stores := make([]*LocalStore, n)
	for i := range stores {
		stores[i] = NewFileStore(path, WithLockWait(30*time.Second))
	}
	var won atomic.Int32
	parallel(n, func(i int) {
		_, ok, err := stores[i].Claim(ctx, "a", time.Time{}, clk.Now(), "owner-"+string(rune('a'+i)), LeaseTTL)
		if err != nil {
			t.Errorf("claim: %v", err)
		}
		if ok {
			won.Add(1)
		}
	})
	if won.Load() != 1 {
		t.Fatalf("%d claims over one file won, want exactly 1", won.Load())
	}
}

func TestFileStore_FileHoldsOnlyKnownFieldsAndNoToken(t *testing.T) {
	s, path, clk := fileStore(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, LocalKey, validSettings()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enable(ctx, LocalKey); err != nil {
		t.Fatal(err)
	}
	pass := PassRef{Owner: "o", ProjectID: 101, BoardID: 202}
	if _, _, err := s.Claim(ctx, LocalKey, time.Time{}, clk.Now(), "o", LeaseTTL); err != nil {
		t.Fatal(err)
	}
	r := errResult(clk.Now())
	r.Unconfirmed = Replace(Unconfirmed{Key: "k", Streak: 1})
	r.Degraded = Replace(Degraded{Entry: &DegradedEntry{Reason: DegradedStateMissing, Since: clk.Now()}})
	if err := s.RecordResult(ctx, LocalKey, pass, r); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Version  int                          `json:"version"`
		Bindings []map[string]json.RawMessage `json:"bindings"`
	}
	if err := json.Unmarshal(readRaw(t, path), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != FileVersion || FileVersion != 2 || len(doc.Bindings) != 1 {
		t.Fatalf("file: version %d, %d records", doc.Version, len(doc.Bindings))
	}
	known := map[string]bool{}
	for _, f := range FieldNames() {
		known[f] = true
	}
	for k := range doc.Bindings[0] {
		if !known[k] {
			t.Errorf("the file record has a field %q outside the specified list", k)
		}
	}
	for _, must := range []string{"team_id", "project_id", "board_id", "entry_state", "interval_seconds", "enabled", "failure_streak", "created_at", "updated_at"} {
		if _, ok := doc.Bindings[0][must]; !ok {
			t.Errorf("a required field %q is not written", must)
		}
	}
}

func TestFileStore_NoTemporaryFilesAfterOperations(t *testing.T) {
	s, path, clk := fileStore(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		key := "k" + string(rune('a'+i))
		if _, err := s.Create(ctx, key, validSettings()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Enable(ctx, key); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Claim(ctx, key, time.Time{}, clk.Now(), "o", LeaseTTL); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Delete(ctx, "ka"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	want := []string{FileName, FileName + ".lock"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("directory holds %v, want %v (a temporary file was left behind)", names, want)
	}
}

func TestFileStore_EmptyAndAbsentFileAreAnEmptyStore(t *testing.T) {
	ctx := context.Background()
	s, path, _ := fileStore(t)
	if list, err := s.List(ctx); err != nil || len(list) != 0 {
		t.Fatalf("absent file: %v %v", list, err)
	}
	if _, err := s.Get(ctx, "a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("absent file: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a read created the file")
	}
	writeRaw(t, path, "")
	if list, err := s.List(ctx); err != nil || len(list) != 0 {
		t.Fatalf("empty file: %v %v", list, err)
	}
	writeRaw(t, path, " \n\t\n")
	if _, err := s.Create(ctx, "a", validSettings()); err != nil {
		t.Fatalf("create over a blank file: %v", err)
	}
}

func TestFileStore_CorruptFileIsRefusedByDescriptionAndLeftAlone(t *testing.T) {
	ctx := context.Background()
	for name, content := range map[string]string{
		"not json":                  `{"version": 2, "bindings": [`,
		"not an object":             `[1,2,3]`,
		"no version":                `{"bindings": []}`,
		"version zero":              `{"version": 0, "bindings": []}`,
		"fractional id":             `{"version":2,"bindings":[{"team_id":"a","project_id":101.5,"board_id":2,"entry_state":"inbox","interval_seconds":120,"enabled":false,"failure_streak":0,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}]}`,
		"exponent in id":            `{"version":2,"bindings":[{"team_id":"a","project_id":1e2,"board_id":2,"entry_state":"inbox","interval_seconds":120,"enabled":false,"failure_streak":0,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}]}`,
		"interval below the bound":  `{"version":2,"bindings":[{"team_id":"a","project_id":1,"board_id":2,"entry_state":"inbox","interval_seconds":5,"enabled":false,"failure_streak":0,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}]}`,
		"suspended but disabled":    `{"version":2,"bindings":[{"team_id":"a","project_id":1,"board_id":2,"entry_state":"inbox","interval_seconds":120,"enabled":false,"suspended_reason":"token","suspended_at":"2026-01-01T00:00:00Z","failure_streak":0,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}]}`,
		"lease without an owner":    `{"version":2,"bindings":[{"team_id":"a","project_id":1,"board_id":2,"entry_state":"inbox","interval_seconds":120,"enabled":true,"sync_lease_until":"2026-01-01T00:00:00Z","failure_streak":0,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}]}`,
		"duplicate key":             `{"version":2,"bindings":[` + oneRecord("a") + `,` + oneRecord("a") + `]}`,
		"unknown suspension reason": `{"version":2,"bindings":[{"team_id":"a","project_id":1,"board_id":2,"entry_state":"inbox","interval_seconds":120,"enabled":true,"suspended_reason":"mystery","suspended_at":"2026-01-01T00:00:00Z","failure_streak":0,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, path, clk := fileStore(t)
			writeRaw(t, path, content)
			before := readRaw(t, path)
			pass := PassRef{Owner: "o", ProjectID: 1, BoardID: 2}
			ops := map[string]func() error{
				"Get":    func() error { _, err := s.Get(ctx, "a"); return err },
				"List":   func() error { _, err := s.List(ctx); return err },
				"Due":    func() error { _, err := s.Due(ctx, clk.Now()); return err },
				"Create": func() error { _, err := s.Create(ctx, "b", validSettings()); return err },
				"Enable": func() error { _, err := s.Enable(ctx, "a"); return err },
				"Claim":  func() error { _, _, err := s.Claim(ctx, "a", time.Time{}, clk.Now(), "o", LeaseTTL); return err },
				"Result": func() error { return s.RecordResult(ctx, "a", pass, okResult(clk.Now())) },
				"Delete": func() error { return s.Delete(ctx, "a") },
			}
			for op, run := range ops {
				err := run()
				if !errors.Is(err, ErrFileUnreadable) {
					t.Fatalf("%s: error = %v, want %q", op, err, CodeFileUnreadable)
				}
				if strings.Contains(err.Error(), path) || strings.Contains(err.Error(), filepath.Dir(path)) {
					t.Fatalf("%s: the message shows the path: %v", op, err)
				}
			}
			if after := readRaw(t, path); !bytes.Equal(before, after) {
				t.Fatalf("an operation changed the unreadable file:\n before %q\n after  %q", before, after)
			}
			entries, _ := os.ReadDir(filepath.Dir(path))
			for _, e := range entries {
				if strings.Contains(e.Name(), "atomic") || strings.HasSuffix(e.Name(), ".tmp") {
					t.Fatalf("a temporary file %q was left next to the unreadable file", e.Name())
				}
			}
			// The path is only behind Unwrap, for the server log.
			_, err := s.Get(ctx, "a")
			var be *Error
			if !errors.As(err, &be) || be.Unwrap() == nil {
				t.Fatalf("no cause behind the error: %v", err)
			}
		})
	}
}

func oneRecord(key string) string {
	return `{"team_id":"` + key + `","project_id":1,"board_id":2,"entry_state":"inbox","interval_seconds":120,"enabled":false,"failure_streak":0,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}`
}

func TestFileStore_FileFromANewerVersionIsRefusedByName(t *testing.T) {
	ctx := context.Background()
	s, path, clk := fileStore(t)
	// The body is not even valid for this version: a newer file is not
	// parsed beyond its version.
	content := `{"version": 3, "bindings": "shaped differently now"}`
	writeRaw(t, path, content)
	before := readRaw(t, path)
	for op, run := range map[string]func() error{
		"Get":    func() error { _, err := s.Get(ctx, LocalKey); return err },
		"Create": func() error { _, err := s.Create(ctx, LocalKey, validSettings()); return err },
		"Enable": func() error { _, err := s.Enable(ctx, LocalKey); return err },
		"Due":    func() error { _, err := s.Due(ctx, clk.Now()); return err },
	} {
		err := run()
		if !errors.Is(err, ErrFileUnreadable) {
			t.Fatalf("%s: error = %v, want %q", op, err, CodeFileUnreadable)
		}
		msg := err.Error()
		if !strings.Contains(msg, "newer iterion version") || !strings.Contains(msg, "3") || !strings.Contains(msg, "2") || !strings.Contains(msg, "update iterion") {
			t.Fatalf("%s: the message does not name the newer version, both numbers and the remedy: %q", op, msg)
		}
		if strings.Contains(msg, path) {
			t.Fatalf("%s: the message shows the path: %q", op, msg)
		}
	}
	if after := readRaw(t, path); !bytes.Equal(before, after) {
		t.Fatalf("the file of a newer version was changed: %q", after)
	}
}

func TestFileStore_RepairedFileWorksWithoutRestart(t *testing.T) {
	ctx := context.Background()
	s, path, _ := fileStore(t)
	writeRaw(t, path, "garbage")
	if _, err := s.Get(ctx, "a"); !errors.Is(err, ErrFileUnreadable) {
		t.Fatalf("garbage: %v", err)
	}
	writeRaw(t, path, `{"version":2,"bindings":[`+oneRecord("a")+`]}`)
	if b, err := s.Get(ctx, "a"); err != nil || b.TeamID != "a" {
		t.Fatalf("after the repair: %+v %v", b, err)
	}
	// The error is not remembered the other way round either.
	writeRaw(t, path, `{"version": 9}`)
	if _, err := s.Get(ctx, "a"); !errors.Is(err, ErrFileUnreadable) {
		t.Fatalf("newer version: %v", err)
	}
	writeRaw(t, path, "")
	if _, err := s.Get(ctx, "a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("emptied file: %v", err)
	}
}

func TestFileStore_BiggestIdentifiersAreReadWithoutLoss(t *testing.T) {
	ctx := context.Background()
	s, path, _ := fileStore(t)
	writeRaw(t, path, `{"version":2,"bindings":[{"team_id":"a","project_id":9007199254740991,"board_id":9007199254740990,
		"mapping":[{"state":"done","column_id":9007199254740989}],"entry_state":"inbox","interval_seconds":120,
		"enabled":false,"failure_streak":0,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}]}`)
	b, err := s.Get(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if b.ProjectID != 9007199254740991 || b.BoardID != 9007199254740990 || b.Mapping[0].ColumnID != 9007199254740989 {
		t.Fatalf("identifiers lost precision: %+v", b)
	}
	// And a write keeps them whole.
	if _, err := s.Enable(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(readRaw(t, path), []byte("9007199254740991")) {
		t.Fatal("the biggest identifier was not written as it is")
	}
}

func TestFileStore_FieldsOfALaterBuildSurviveARewrite(t *testing.T) {
	ctx := context.Background()
	s, path, _ := fileStore(t)
	writeRaw(t, path, `{"version":2,"bindings":[{"team_id":"a","project_id":1,"board_id":2,"entry_state":"inbox","interval_seconds":120,
		"enabled":false,"failure_streak":0,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z",
		"added_by_a_later_build":{"x":[1,2,3]}}]}`)
	if _, err := s.Enable(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateSettings(ctx, "a", Settings{ProjectID: 1, BoardID: 2}); err != nil {
		t.Fatal(err)
	}
	raw := string(readRaw(t, path))
	compact := strings.NewReplacer(" ", "", "\n", "", "\t", "").Replace(raw)
	if !strings.Contains(compact, `"added_by_a_later_build":{"x":[1,2,3]}`) {
		t.Fatalf("a field the build does not know was erased by a rewrite:\n%s", raw)
	}
}

func TestFileStore_LockHeldLongerThanTheWaitIsBusyAndChangesNothing(t *testing.T) {
	ctx := context.Background()
	s, path, clk := fileStore(t, WithLockWait(150*time.Millisecond))
	if _, err := s.Create(ctx, "a", validSettings()); err != nil {
		t.Fatal(err)
	}
	before := readRaw(t, path)

	// Another process holds the lock: the OS lock on the lock file, taken
	// through the same primitive the store uses.
	lock, err := store.AcquireFileLock(path+".lock", "test-holder")
	if err != nil {
		t.Fatalf("cannot take the lock the test needs to hold: %v", err)
	}
	started := time.Now()
	_, enableErr := s.Enable(ctx, "a")
	waited := time.Since(started)
	_, createErr := s.Create(ctx, "b", validSettings())
	_, _, claimErr := s.Claim(ctx, "a", time.Time{}, clk.Now(), "o", LeaseTTL)
	// Reads take no lock: they are served while it is held.
	_, getErr := s.Get(ctx, "a")
	list, listErr := s.List(ctx)
	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}

	for name, err := range map[string]error{"Enable": enableErr, "Create": createErr, "Claim": claimErr} {
		if !errors.Is(err, ErrFileBusy) {
			t.Fatalf("%s under a held lock: %v, want %q", name, err, CodeFileBusy)
		}
		if strings.Contains(err.Error(), path) {
			t.Fatalf("%s: the message shows the path: %v", name, err)
		}
	}
	if waited < 100*time.Millisecond {
		t.Fatalf("gave up after %v, it must wait for the lock", waited)
	}
	if getErr != nil || listErr != nil || len(list) != 1 {
		t.Fatalf("reads while the lock is held: %v %v %v", getErr, listErr, list)
	}
	if after := readRaw(t, path); !bytes.Equal(before, after) {
		t.Fatal("a busy operation changed the file")
	}
	// Once the lock is free the same operations go through.
	if b, err := s.Enable(ctx, "a"); err != nil || !b.Enabled {
		t.Fatalf("after the lock was released: %+v %v", b, err)
	}
	if DefaultLockWait != time.Second {
		t.Fatalf("DefaultLockWait = %v, want 1s", DefaultLockWait)
	}
}

// A store whose writer is slow does not keep a reader from a whole file: the
// replacement is atomic.
func TestFileStore_ReaderSeesAWholeFileWhileAnotherInstanceWrites(t *testing.T) {
	ctx := context.Background()
	writer, path, _ := fileStore(t, WithLockWait(30*time.Second))
	reader := NewFileStore(path)
	if _, err := writer.Create(ctx, "a", validSettings()); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 1; i <= 25; i++ {
			s := validSettings()
			s.IntervalSeconds = 60 + i
			if _, err := writer.UpdateSettings(ctx, "a", s); err != nil {
				t.Errorf("write %d: %v", i, err)
				return
			}
		}
	}()
	for {
		select {
		case <-done:
			if b, err := reader.Get(ctx, "a"); err != nil || b.IntervalSeconds != 85 {
				t.Fatalf("final read: %+v %v", b, err)
			}
			return
		default:
			if _, err := reader.Get(ctx, "a"); err != nil {
				t.Fatalf("a read met a torn file: %v", err)
			}
			time.Sleep(time.Millisecond) // let the writer run
		}
	}
}
