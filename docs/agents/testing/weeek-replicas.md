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
made no request. The passes are real; `took` is stable because the pass measures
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
