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

The suite is `runSuite` in `suite_test.go`. It ends with `runSuiteV2`
(`suite_v2_test.go`): the checks `v2_01…v2_28`, numbered as in the
specification's list
([data-model.md](../../features/weeek-sync-v2/spec/data-model.md), "Требования к
контрактному набору"). The `check01…` ones before it are the v1 record's and stay
while the v1 fields do (below). Each check builds its own store through a
`newHarness` (a fresh temp directory, or a fresh database for Mongo, so the list
and the due scan never see another check's records). Add a behaviour once, as a
check; every implementation then has to pass it.

A harness also gives `raw(key)`: the serialized record read past the store's
decoding (the file's JSON, the Mongo document; the memory store has no
serialized form, so the JSON of the record). The "no v1 key" and "always stored"
checks read it: a key written and never read back would otherwise go unnoticed.

**Two record shapes, for now.** The sync, the operations, the REST and the CLI
still speak v1, so `Binding` keeps `board_id`, `board_name`, `mapping` and
`entry_state` (marked Deprecated, omitted when empty), the reason
`board_unavailable` and the degradation by column id. A record with none of the
four fields is a v2 record: it serializes none of the v1 keys and refuses the v1
reason and the v1 degradation. A record with any of them is a v1 record and
behaves as before.

What the v2 record adds to the suite:

- **Record shape.** The field list equals the specification's; no key `board_id`,
  `board_name`, `entry_state`, `mapping` or `column_id` exists at any depth of the
  serialized record (file JSON, raw Mongo document); the five logical settings are
  stored always, `false` included.
- **First layer.** Every violation code with its field and explanation; duplicates
  by the comparison key of a column name (case and edge spaces ignored, the name
  stored as typed); the tag map's injectivity on both sides, empty values and the
  label stored trimmed; participant ids stored lowercase, trimmed, unique.
- **Name cache.** `member_names` (the names of all workspace members, written only
  by the save operation): replaced whole, in the order written; its ids are unique
  and non-empty after the form of the specification (lowercase, trimmed): a record
  with a repeated id (`ABC…` and `abc…`) or an empty one is refused and unchanged;
  a change of project leaves it, and only a save replaces it.
- **Moment of enabling.** The store stamps it in the same atomic write as the
  settings when a comment flag goes false → true, keeps it on true → true, erases
  it (key absent) on true → false; the two directions are independent.
- **Result.** The `partial` outcome with its failure list and the comment cursor
  inside `last_pass`; the streak is zeroed by `ok` and `partial`, grows by `error`;
  a change of project erases the result, cursor and degradation but not the
  settings or the moments.
- **Claim.** The caller gives the length of the lease (0 is the default, five
  minutes).
- **File.** Version 2 reads; a version 1 file
  (`testdata/weeek-binding.v1.json`) is refused untouched, byte for byte, with
  its own message; a newer one likewise. There is no migration.

The card link's rows (base, comment pairs, the changeable `board_id`, the document
shape on the file and on Mongo) live in the shared board-link conformance suite
of `pkg/dispatcher/boardmongo`, next to the new row "create keeps the labels and
comments it was given".

- **Clock.** The operator operations stamp `created_at` and `updated_at` from the
  store's clock (`WithClock`); the harness gives a settable one that starts at an
  instant with a sub-millisecond part on purpose. The operations of a pass carry
  their own instants.
- **Concurrency is real.** The races (concurrent creates, claims with one
  watermark, an edit against a result write) run on goroutines started together by
  `parallel`; sequential calls prove nothing about atomicity. The two-instance run
  is the stand-in for two processes sharing a directory.
- **Extra checks of one implementation** are ordinary tests next to the suite:
  `v2_test.go` (the v1 file, records that break a v2 invariant, the name key,
  the prefix template, the BSON types of the v2 lists), `local_test.go` for the file (corrupt file, a file of a newer version, empty and
  absent file, a lock held longer than the wait, identifiers read without loss,
  unknown fields kept, no temporary files) and `mongo_test.go` for Mongo (int64
  identifiers in the raw document, a field written outside the store surviving
  every operation, an idempotent `EnsureSchema`, the due index).
- **Windows.** Nothing relies on POSIX modes: the lock and the atomic replace are
  proved by behaviour. `WithLockWait` shortens the one-second wait in the busy test.

Rules live once, in `rules.go` (transitions), `validate.go` (first-layer
validation) and `prefix.go` (the syntax of the comment prefix template, which
the sync will assemble the text from); the memory/file store and Mongo both
call them. Mongo wraps each
decision in a conditional update that pins the fields the decision read, so it is
the same code path, not a re-implementation.
