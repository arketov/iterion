# The WEEEK REST family and its tests (`pkg/weeek/api`, `pkg/weeek/ops`)

The eleven routes `R1…R12` (no `R4`) of `/api/teams/{id}/weeek-binding` are tested on the real
handlers over the real operations, the real client and the fake WEEEK
([weeek-fake-server.md](weeek-fake-server.md)). Only what the shared code owns is
a stand-in: the sign-in, the two rungs of the right and the audit line.

| What | Test | Where |
|---|---|---|
| The sequence R2 → R3 → R5 → R11 → R12 → R6 → R8, each refusal of the catalog, strict bodies (the keys `board_id`, `entry_state`, `column_id` are unknown fields), the two layers of the settings checks, idempotence of R8–R10, rights in the cloud and locally, audit lines | `routes_test.go` | `pkg/weeek/api`, `task test` |
| Golden Г2 — the state document (examples, six readouts, three suspension reasons, the failures, the degradation with its skips) | `TestStateDocuments_MatchGoldenG2` | `pkg/weeek/api/testdata/state_documents.golden` |
| Golden Г3 — the success bodies of R2…R12 and the error body of every catalog row | `TestAnswerBodies_MatchGoldenG3` | `pkg/weeek/api/testdata/answer_bodies.golden` |
| The same sequence over the real server, the `Origin` check of the changing routes, the cloud ladder, the registry of the reference, the readers of the registrations | `weeek_routes_test.go` | `pkg/server` |
| Guard О7 — the routes are exactly the eleven of the contract (R1…R12 without R4), no route of the boards, no webhook, no listener | `guard_routes_test.go` | `pkg/weeek` |
| Golden Г4 — the CLI of the same family, both branches: the JSON of every command, errors and exit statuses, the human form of `show`; and the help check (no `boards` command, no flag or key of the first format). Rewritten only with `-update-weeek-cli-golden` | `weeek_cli_test.go` | `cmd/iterion`, `testdata/weeek_cli_*.golden` |

Golden Г5, the error texts of the client and of the token, is beside its code:
`TestErrorTexts_MatchGoldenG5` in `pkg/weeek/client` and in `pkg/weeek/token`.

- **The rig** (`rig_test.go`) builds one `*rig` per scenario: a local or cloud mode,
  a memory binding store on a controlled clock, a native board in a temp dir, a
  sealed secret store in memory, the fake server. `storeOverride`,
  `secretsOverride` and `boardOverride` swap in a wrapper that fails one seam;
  `suspend` and `pass` drive the record through the same store operations a pass
  uses, so a state is reached the way production reaches it. The cloud rights are
  a header (`X-Test-Role`) read by the stand-ins of the two rungs; the real ladder
  is held in `pkg/server` (`TestWeeekRights_…`).
- **Goldens** compare byte for byte and change only with
  `-update-weeek-api-golden`; they are a contract, so the contract
  (`docs/features/weeek-sync-v2/spec/contracts.md`) and
  `docs/cloud-rest-api.md` change in the same commit. Their text was written from
  the contract before the run. A 5xx body carries random ids of correlation;
  `compact` removes them before the comparison.
- **The token** is random and synthetic (`weeektest.RandomToken`); `noTokenIn`
  scans every answer and every audit meta with a positive control.
- **The reference** is generated: `openapi.json` and `studio/src/api/schema.ts` by
  `task openapi:gen` (the schema needs the studio's `node_modules`),
  `docs/cloud-rest-api-generated.md` by `task restapi:gen`. The registrations of
  this package are read by the annex generator and by `internal/routescan` from
  `pkg/weeek/api` (ОВ-8.1 of the first version's specification): spell a route as one literal pattern on `mux.Handle`
  or those readers do not see it; guard О7 refuses a registration they cannot read.
