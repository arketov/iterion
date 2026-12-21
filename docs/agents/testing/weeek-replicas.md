# The WEEEK sync under several replicas, and its guards (`pkg/weeek`)

Layer Р of the WEEEK board sync: what the scheduler (`pkg/weeek/worker`) does
when more than one process works over one binding store. The claim tested is
НФТ-3 — one pass per binding per interval — read from the **journal of the fake
WEEEK server** (the requests for the first page of a board's task list), not
from a counter inside the code under test.

## The replica suite (`pkg/weeek/worker/replicas_test.go`)

One suite, three runnings; a scenario is written once and every store passes it.

| Run | Test | Where it runs |
|---|---|---|
| Memory, the replicas share one instance | `TestReplicas_Memory` | `task test`, `task test:race` |
| File, each replica has its own instance over one file, so the cross-process lock elects | `TestReplicas_File` | `task test`, `task test:race` |
| Mongo, each replica has its own store over one database | `TestReplicas_Mongo` | the `mongo-conformance` job (`./pkg/weeek/...`); skipped with a reason without `ITERION_TEST_MONGO_URI` |

A replica is a `Worker` over its own handle on the store with a runner that
builds the real `reconcile.Reconciler` and the real client per pass; the clock
is one `fakeClock` the test moves, and `tickAll` runs one tick of every replica
on its own goroutine behind a single gate, so claims really race. The scenarios:

- ten intervals, two replicas: ten passes by the journal, none inside an interval;
- six workers on one tick: one claim wins, the watermark moves once;
- a pass longer than the interval: the second replica is refused by the live
  lease without moving the watermark, and goes after the release (the pass is held
  in a `Rule.Before` hook of the fake server);
- a replica stopped mid-pass whose release never reaches the store (`crashStore`):
  nobody takes the binding one second before the lease ends, one replica after;
  the native board is byte-identical;
- a 429 with `Retry-After`: `retry_not_before` is not earlier than the hint and
  no replica takes the binding before it;
- a 503 without a hint: the next term grows 1, 2, 4, 8, 16, 30, 30 intervals;
- one binding failing with 503, its neighbour passing in the same tick.

The scheduler's own contract (order of the store, claim right before each pass,
the owner string, release after a panic or a stop, the scan warning) is
`worker_test.go`, over a recording store and runner; it needs no server.

## The golden of the line (`TestPassLines_MatchGoldenG1`)

`pkg/weeek/worker/testdata/pass_lines.golden` holds the log line of a pass for
`ok`, `cut`, `error` with its class, `suspended` and the `repeat` of a class that
made no request, and for the passes of the status: `created` (the import made the
card), `moved` (a card moved in iterion projected into WEEEK: `to_weeek=1`, one
write and one confirming read in `requests`), `unconfirmed` (WEEEK accepted the
write and changed nothing: `class=write_unconfirmed`) and `suspended_unconfirmed`
(the third such pass in a row). The passes are real; `took` is stable because the pass measures
its duration on the replica's clock, which the test controls. Regenerate only
after a deliberate change, with `go test ./pkg/weeek/worker -run
TestPassLines_MatchGoldenG1 -update-weeek-worker-golden`, and change the spec's
"Строка прохода" and the operator document in the same commit.

## The guards (`pkg/weeek/guard_test.go`, `service_test.go`)

A guard proves an absence, so each has a check over a list of files and a
**negative control** that feeds the same check a list built to break it.

| Guard | What it keeps | Mutation that reddens it |
|---|---|---|
| О1 `TestService_*ForTenMinutes*` | ten minutes of controlled time with no binding, or a disabled one: no client built, the process counter of client calls unchanged, the fake journal empty (control: an enabled binding builds one client per pass) | a client built at start or on an empty tick |
| Пв2, Пв4 `TestService_StartOverAnExistingBoardWritesNothingAnywhere` | a directory with a board and no binding: no binding file, no secrets file, the board unchanged | a write at start |
| О4 `TestGuardO4_*` | only `pkg/server`, `pkg/cli` and `cmd/iterion` import `pkg/weeek/...`; the integration imports nothing upward and only the closed list of packages | `pkg/server` imported from the integration; the integration imported from `pkg/dispatcher` |
| О5 `TestGuardO5_*` (without the routes) | the word "weeek" in working Go code outside `pkg/weeek` is only in the closed list of the places of connection (`weeekPlaces`), and the list has no stale entry | a branch on the integration in the engine or `pkg/forge` |
| О6 `TestGuardO6_*` | the integration imports no error-tracking package and the tree has no tracker package but `pkg/errtrack` | an artificial import or package |

A new point of connection (REST routes, CLI commands, the openapi list) joins
`weeekPlaces` in the same change that adds it; the list is the single source of
what the guard allows, and the test names every file it finds outside it.

### The guard of the idle pass (О3) and the rollback check (Пв6)

| Test | What it keeps | Where |
|---|---|---|
| О3 `TestGuardO3_AHundredPassesOverAnUnchangedStateWriteNothingToEitherBoard` | one pair of every kind of divergence the status table resolves (rows С-1, С-2, С-5…С-13, with and without a column), then a hundred passes over the state it left: 0 writes and 0 task reads in the fake journal, 0 writes through the counting native store, the board byte-identical, every counter zero but `unchanged`, no refusal line logged again (negative controls: the first pass over the same state writes, and so does a pass after one new divergence); and `TestGuardO3_AHundredPassesAfterTheImport…` — after an import of 5 open tasks (2 subtasks) a hundred passes create no card, write nothing and leave the blockers as they were (control: the first pass creates the cards, a new task creates one more) | `pkg/weeek/reconcile/guard_noop_test.go` |
| Пв6 `TestService_RollbackAndReturnContinueFromTheAgreedValuesOfTheLinks` | a server without the integration while the binding stays enabled writes nothing; the return continues from the agreed values of the links: sides unchanged — 0 writes, one card moved in iterion meanwhile — exactly its two writes and one confirming read, then rest | `pkg/weeek/status_service_test.go` |

The status itself is layer П over the fake server, the real local board and the
real client: `status_pass_test.go` (stage A, the rows that write nothing to
WEEEK) and `stageb_pass_test.go` (stage B: the order of the two writes — the flag
is set last and cleared first —, the one confirming read, the partial failure, a
write WEEEK accepts and does not apply, the alignment after a refused exit, the
reopened card closed again on the values after the write).

## The load test of НФТ-7 (`pkg/weeek/load_test.go`)

The real worker and pass over the real local board store and the binding file,
against the fake server with a **real** 200 ms delay per request, 1000 open
tasks. Scenario A: a first pass over tasks without cards — 13 requests (3 lists,
10 pages), 1000 cards created. Scenario B: 1000 linked cards, 100 moved in
iterion — 213 requests (13 reads, 100 writes, 100 confirming reads). Both: at most
120 s on the real monotonic clock from the claim to the written result, at most one
request in flight, the journal equal to the calculation and to the `requests=` of
the pass line. They run in `task test` without `-short` (B takes about 45 s) and
are skipped under `-short`; under `-race` they keep the same limit. The 120 s
guard a regression of the order "requests became parallel-waiting or quadratic",
so a red result is re-priced by [the load-margin rules](load-margins.md), not
widened blindly. The package's row in `scripts/ci/test-shards-weights.tsv` carries
their weight.
