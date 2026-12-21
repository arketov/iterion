# The WEEEK sync's end-to-end acceptance: token guard О2, coexistence ФТ-2.3, the matrix

The closing checks of the WEEEK board sync, over the real handlers, the real
passes on a controlled clock and the fake WEEEK server
([weeek-fake-server.md](weeek-fake-server.md)). None needs a network.

## Guard О2 — the token is found nowhere (`pkg/server/weeek_token_guard_test.go`)

`TestGuardO2_TheTokenIsFoundNowhereAfterTheWholeScenario` runs one scenario on a
real local server — enter the token, read the lists, create and enable the
binding, passes with changes on both sides, a 401 (suspension), the replacement
`T2` (resumes it), 403, 429, 5xx and a cut connection, a value of the wrong shape
and one WEEEK refuses, the record deleted, the sealing key swapped, a panic in the
handler of the token and in a pass, disable, delete — and then searches what the
acceptance algorithm of the token ("Проверка приёмки НФТ-1", steps 3–10) searches:

| step | searched |
|---|---|
| 3, 10 | every answer of R1–R10, status, headers and body, the errors included |
| 4 | the server log at `LevelTrace`, which carries the pass lines |
| 5 | every record the log hook receives — the one seam `pkg/errtrack` hangs on. The tracker itself is a once-per-process global, so a test of a shared package does not turn it on |
| 6 | every byte and name under the directories of the local studio |
| 8 | the recovered panic of the handler of the token (with its stack) and what the server answered |

Each value is searched in every form of the algorithm (raw, base64 four ways, hex
in both cases, URL- and JSON-escaped), plus the last four characters as the value
of a field and the 16-character hex fingerprint of the SHA-256. **Step 14, the
negative control, runs first:** the scanner must find the value in a planted file,
a planted answer and each form, or the test fails — a zero result proves nothing
unless the scanner can see. The mutation that reddens it: the value in an error
text, a log line or a file.

Steps that live elsewhere: the CLI output and the process list (3) —
`cmd/iterion/weeek_cli_test.go`, `pkg/cli/weeek_test.go`; Mongo (7) —
`pkg/weeek/token` under `mongo-conformance`; the browser (9) — the studio tests;
runs and secret routes (11), the address lock (12), the blob (13) —
`pkg/weeek/token`, `pkg/weeek/client`.

## Coexistence with the GitHub binding — ФТ-2.3 (`pkg/server/weeek_github_coexistence_test.go`)

The real GitHub project pass (`ImportProjectBoard` over this package's fake board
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

`TestMatrix_EveryRowNamesAnExistingTest` is the matrix of the spec in code: 57
rows of ФТ and 14 of НФТ, each naming the tests that prove it (Go tests by
package and name, studio tests by file and a text of the test). It fails when a
named test is renamed or deleted and when a row has none. It proves the tests
**exist**; that they pass is the job of their layer (`task test`, `task test:race`,
`mongo-conformance`, `studio:test`).
