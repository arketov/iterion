# The WEEEK sync under several replicas, and its guards (`pkg/weeek`)

Layer Р of the WEEEK board sync: what the scheduler (`pkg/weeek/worker`) does
when more than one process works over one binding store. The claims tested are
one pass per binding per interval and no second simultaneous pass of one binding
(НФТ-6), and no replica taking a binding before the wait of a 429 is over (НФТ-4)
— read from the **journal of the fake WEEEK server** (the requests for the first
page of a board's task list, the request for the list of projects), not from a
counter inside the code under test.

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

The passes that carry comments have their own suite on the same three stores
(`replicas_v2_test.go`, `TestReplicasV2_Memory`, `_File`, `_Mongo`), over a set
of nine linked tasks — what it holds does not depend on the size:

- two simultaneous passes of one binding do not start (НФТ-6): the first pass is
  held in a hook of the fake on a comment read, the clock runs past the interval,
  the second replica tries the claim on every tick — one request for the list of
  projects in the journal while the pass holds, the claim refused by the live lease;
- a 429 on each of the nine kinds of request of a pass (НФТ-4): no later request
  with that token in that pass, `retry_not_before` not earlier than the answer
  plus the hint (600 s, longer than the interval, so that the refusal to claim is
  the pause's), no replica takes the binding before it, no card is made or
  changed by a pass that ended on a read of the snapshot, the native board still
  accepts a human's move, the neighbour binding (another token and project)
  passes in the same tick;
- the comment cursor across replicas: replicas alternate between passes cut by
  their deadline (each comment read takes 90 s of the controlled clock), each
  continues at the cursor of the record, and the pass without the delay reads
  every task and erases the cursor;
- a replica stopped after a comment was written to WEEEK and before the pair was
  saved: the lease runs out, one replica takes the binding, one comment in WEEEK.

The scenarios are specified in
[testing.md](../../features/weeek-sync-v2/spec/testing.md), "Тест нескольких
реплик" and the scenarios Т-3, Т-4, Т-7.

The scheduler's own contract (order of the store, claim right before each pass,
the owner string, release after a panic or a stop, the scan warning) is
`worker_test.go`, over a recording store and runner; it needs no server.

## The golden of the line (`TestPassLines_MatchGoldenG1`)

`pkg/weeek/worker/testdata/pass_lines.golden` holds the log line of a pass for
`ok`, `cut` (one line per step: `import`, `status`, `labels`, `comments`),
`partial` (a cut one too), `error` with its class, `suspended` and the `repeat` of
a class that made no request — with the keys of the pass line of the spec
(`boards`, `tags`, the import, label and comment counters, `failed`, `cursor`,
`requests` by kind) — and for the passes of the status: `created` (the import made the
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
what the guard allows, and the test names every file it finds outside it. The
closed list does not grow in v2: a diff of the guard test that touches it is the
violation ([testing.md](../../features/weeek-sync-v2/spec/testing.md), "Охранные
тесты", О4–О6). О4–О6 and the GitHub-sync tests pass unedited. The guards О9 (the
keys of the v1 record are gone) and О10 (the journal guard) are in
[weeek-acceptance.md](weeek-acceptance.md).

### The guard of the idle pass (О3)

| Test | What it keeps | Where |
|---|---|---|
| О3 `TestGuardO3_AHundredPassesOverAnUnchangedStateWriteNothingToEitherBoard` | one pair of every kind of divergence the status table resolves (rows С-1, С-2, С-5…С-13, with and without a column), then a hundred passes over the state it left: 0 writes and 0 task reads in the fake journal, 0 writes through the counting native store, the board byte-identical, every counter zero but `unchanged`, no refusal line logged again (negative controls: the first pass over the same state writes, and so does a pass after one new divergence); and `TestGuardO3_AHundredPassesAfterTheImport…` — after an import of 5 open tasks (2 subtasks) a hundred passes create no card, write nothing and leave the blockers as they were (control: the first pass creates the cards, a new task creates one more) | `pkg/weeek/reconcile/guard_noop_test.go` |
| О3 `TestGuardO3_AHundredPassesOverTagsAndCommentsAtRestWriteNothing` | the same for tags and comments (ФТ-6.3, ФТ-11.4, ФТ-15.3): after the pass that carries them, a hundred passes write nothing to WEEEK or to the board (control: that first pass writes a column, the flag of done and a comment) | `pkg/weeek/reconcile/guard_noop_test.go` |

The status itself is layer П over the fake server, the real local board and the
real client: `status_pass_test.go` (stage A, the rows that write nothing to
WEEEK) and `stageb_pass_test.go` (stage B: the order of the two writes — the flag
is set last and cleared first —, the one confirming read, the partial failure, a
write WEEEK accepts and does not apply, the alignment after a refused exit, the
reopened card closed again on the values after the write).

## The load test of НФТ-6 (`pkg/weeek/load_test.go`)

The real worker and pass over the real local board store and the binding file,
against the fake server with a **real** 50 ms delay per request: 30 boards of 100
tasks (N = 3000), 1000 linked cards, a one-row tag map, 25 new comments on cards
and 25 new in WEEEK. The cards come from a set-up pass with no delay and the
comment flags off; the flags are then switched on, the comments added, and the
timed pass runs. Expected: at most 120 s on the real monotonic clock from the claim
to the written result (the delay is inside the measure), 1063 read requests and
never more than 1093, 25 comment creations in WEEEK and 25 comments written onto
cards (50 in all by the pass line), at most one request in flight, the journal
equal to the `requests=` of the pass line. A second pass with the delay off
writes nothing to WEEEK or to the board. The calculation is about 55 s, a margin
of about 2.2, so a red result on a loaded runner is re-priced by [the load-margin
rules](load-margins.md), not widened blindly. The test runs in `task test`
without `-short` and is skipped under `-short`; under `-race` it keeps the same
limit. The package's row in `scripts/ci/test-shards-weights.tsv` carries its
weight.

Two more tests of the same set count requests and time nothing, and are skipped
under `-short` too. The page-rounding edge (29 boards of 101 tasks and one of 71,
59 pages) makes 1092 reads. The truncated passes (Т-7) run with a lease of 120 s
while rules of the fake move the controlled clock by 200 ms per request: each
pass starts its comment reads at the cursor of the record, and all 1000 tasks are
read in no more than six passes. The walk goes round from the cursor, so the
cursor is erased only by a pass that reaches the end of the circle — the one run
after the delay is taken away.
Spec: [testing.md](../../features/weeek-sync-v2/spec/testing.md), "Нагрузочный
тест НФТ-6" and Т-5, Т-7.

The same file still runs the two load tests of the first version's НФТ-7
(`TestLoadNFT7_…`), with a real 200 ms per request and the same 120 s limit: a
first pass that makes 1000 cards from one board in 13 requests, and a pass over
1000 linked cards with 100 moves in 213 requests. Both are skipped under
`-short`.
