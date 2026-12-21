# The WEEEK binding store and its contract suite (`pkg/weeek/binding`)

The binding record of the WEEEK board sync has one `Store` interface and three
runnings of ONE contract suite. A store is correct when the suite is green on it;
nothing is tested twice per implementation.

| Run | Test | Where it runs |
|---|---|---|
| Memory, no file | `TestBindingContract_Memory` | `task test` |
| Memory mirrored into a file in `t.TempDir()` | `TestBindingContract_File` | `task test` |
| Two file instances over one file, calls alternating | `TestBindingContract_FileTwoInstances` | `task test` |
| Mongo | `TestBindingContract_Mongo` | the `mongo-conformance` job; skipped with a reason without `ITERION_TEST_MONGO_URI` |

The suite is `runSuite` in `suite_test.go`: 28 numbered checks (`check01…check28`),
numbered as in the specification's list, each building its own store through a
`newHarness` (a fresh temp directory, or a fresh database for Mongo, so the list
and the due scan never see another check's records). Add a behaviour once, as a
check; every implementation then has to pass it.

- **Clock.** The operator operations stamp `created_at` and `updated_at` from the
  store's clock (`WithClock`); the harness gives a settable one that starts at an
  instant with a sub-millisecond part on purpose. The operations of a pass carry
  their own instants.
- **Concurrency is real.** The races (concurrent creates, claims with one
  watermark, an edit against a result write) run on goroutines started together by
  `parallel`; sequential calls prove nothing about atomicity. The two-instance run
  is the stand-in for two processes sharing a directory.
- **Extra checks of one implementation** are ordinary tests next to the suite:
  `local_test.go` for the file (corrupt file, a file of a newer version, empty and
  absent file, a lock held longer than the wait, identifiers read without loss,
  unknown fields kept, no temporary files) and `mongo_test.go` for Mongo (int64
  identifiers in the raw document, a field written outside the store surviving
  every operation, an idempotent `EnsureSchema`, the due index).
- **Windows.** Nothing relies on POSIX modes: the lock and the atomic replace are
  proved by behaviour. `WithLockWait` shortens the one-second wait in the busy test.

Rules live once, in `rules.go` (transitions) and `validate.go` (first-layer
validation); the memory/file store and Mongo both call them. Mongo wraps each
decision in a conditional update that pins the fields the decision read, so it is
the same code path, not a re-implementation.
