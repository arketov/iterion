# The WEEEK sync's end-to-end acceptance: token guard О2, coexistence with GitHub, the matrix

The closing checks of the WEEEK board sync, over the real handlers, the real
passes on a controlled clock and the fake WEEEK server
([weeek-fake-server.md](weeek-fake-server.md)). None needs a network.

## Guard О2 — the token is found nowhere (`pkg/server/weeek_token_guard_test.go`)

`TestGuardO2_TheTokenIsFoundNowhereAfterTheWholeScenario` runs one scenario on a
real local server — enter the token, read the lists, create and enable the
binding, passes with changes on both sides, a 401 (suspension), the replacement
`T2` (resumes it), 403, 429, 5xx and a cut connection, a value of the wrong shape
and one WEEEK refuses, comments sent to WEEEK with a prefix and copied onto cards,
the record deleted, the sealing key swapped, a panic in the
handler of the token and in a pass, disable, delete — and then searches what the
acceptance algorithm of the token ("Проверка приёмки НФТ-1", steps 3–10) searches,
plus the texts of the comments in the fake and on the cards and the prefix
([testing.md](../../features/weeek-sync-v2/spec/testing.md), "Охранные тесты", О2):

| step | searched |
|---|---|
| 3, 10 | every answer the scenario gets (R1–R3, R5, R6, R8–R12; it does not call R7), status, headers and body, the errors included |
| 4 | the server log at `LevelTrace`, which carries the pass lines |
| 5 | every record the log hook receives — the one seam `pkg/errtrack` hangs on. The tracker itself is a once-per-process global, so a test of a shared package does not turn it on |
| 6 | every byte and name under the directories of the local studio |
| 8 | the recovered panic of the handler of the token (with its stack) and what the server answered |

Each value is searched in every form of the algorithm (raw, base64 four ways, hex
in both cases, URL- and JSON-escaped), plus the last four characters as the value
of a field and the 16-character hex fingerprint of the SHA-256. **Step 14, the
negative control, runs before the verdict:** the scanner must find the value in a
planted file, a planted answer and each form, or the test fails — a zero result proves nothing
unless the scanner can see. The mutation that reddens it: the value in an error
text, a log line or a file.

Steps that live elsewhere: the CLI output and the process list (3) —
`cmd/iterion/weeek_cli_test.go`, `pkg/cli/weeek_test.go`; Mongo (7) —
`pkg/weeek/token` under `mongo-conformance`; the browser (9) — the studio tests;
runs and secret routes (11), the address lock (12), the blob (13) —
`pkg/weeek/token`, `pkg/weeek/client`.

## Coexistence with the GitHub binding (`pkg/server/weeek_github_coexistence_test.go`)

The row is ФТ-2.3 of the FIRST version's specification (in the second version's
numbering ФТ-2.3 is the order of the import rules). The real GitHub project pass (`ImportProjectBoard` over this package's fake board
client) and the real WEEEK service (worker, election, pass) over one native
board. The test proves: the GitHub pass is unchanged for a card WEEEK knows
nothing of (a control run without a WEEEK binding gives the same card); a task
moved in WEEEK reaches the GitHub board through the card with the reason
`weeek_moved`; a move on the GitHub board with no reason reaches WEEEK; the chain
ends, and repeated passes of both bindings write 0 to either board; a state one
map does not carry ends the chain.

The two integrations find their cards by different computed identifiers, so the
test stands the shared card up by hand: `sharedBoard` aliases the GitHub issue's
identifier to the WEEEK task's. No production path makes a card both hold; the test
proves how the two passes behave on one.

## The traceability matrix (`pkg/weeek/matrix_test.go`)

`TestMatrix_EveryRowNamesAnExistingTest` is the matrix of the spec in code: 77
rows of ФТ and 22 of НФТ (every statement of the acceptance line of ФТ-1…ФТ-21
and НФТ-1…НФТ-7), each naming the tests that prove it (Go tests by
package and name, studio tests by file and a text of the test). It fails when a
named test is renamed or deleted and when a row has none. It proves the tests
**exist**; that they pass is the job of their layer (`task test`, `task test:race`,
`mongo-conformance`, `studio:test`). The rows are those of
[testing.md](../../features/weeek-sync-v2/spec/testing.md), "Матрица
прослеживаемости"; the coexistence test above stays under the row ФТ-18.1 (the
v1 scenarios pass on v2). The rows ФТ-8.1, ФТ-18.1 and НФТ-5.3 are listed in
`matrixReviewed`: their proof also takes a review of the branch diff (О8, the
GitHub-sync tests are not edited; О11, the scenarios of the first version are not
weakened).

## The guards of v2 (`pkg/weeek`)

Two guards join О1–О7 (their rows are in [weeek-replicas.md](weeek-replicas.md)
and [weeek-rest.md](weeek-rest.md)); each has a negative control.

- **О9 — the v1 keys are gone (ФТ-19).** `board_id`, `entry_state`, `column_id`
  are found nowhere in the binding record (the parsed JSON of the file at any
  depth, the raw Mongo document read around the store), in the schemas and bodies
  of the REST family, in the help of `iterion weeek` and `iterion remote weeek`
  (the flags `--board`, `--entry-state`, `--map` as well); `GET …/boards` is a 404
  without `error_code`, a create body carrying one of the keys is `400
  invalid_request`, the REST of a card still carries `board_id` of its link, and a
  version 1 binding file is refused byte for byte untouched (no migration). The
  member-name cache `member_names` (ФТ-17) is found nowhere outside the record:
  not in the schemas and bodies of the REST family, not in the output of the CLI,
  not in the journal line of a pass, events or audit.
- **The member-name cache (ФТ-17).** A save with a token reads the members exactly
  once (without a token, never), a pass never; a refused read for the cache alone
  (401, 403, 429, 5xx, deadline) lets the save through with the old cache; a members
  answer that repeats an id, in another letter case too, leaves the first
  occurrence, lowercase, and the store does not refuse; a change of project or of
  the token leaves the cache, a repeated save replaces it.
- **О10 — the journal guard.** At the end of every test of the pass layer in
  `pkg/weeek` — those that run whole passes against the fake (`weeektest.Watch`)
  and those of the client (`w.Violations`) — the journal holds no unknown route
  (a tag creation among them, and any request outside the calls of the client),
  no tag write with another body key, no value of the token, and no more requests
  in flight than the parallelism the test set
  ([weeek-fake-server.md](weeek-fake-server.md)). The negative control plants each
  breach and expects the guard to find it.
