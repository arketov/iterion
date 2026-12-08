# ADR-193 — WEEEK ↔ native board sync

- **Status**: Accepted — the design of the optional WEEEK integration, decided with its specification (the feature folder [`docs/features/weeek-board-sync/`](../features/weeek-board-sync/spec/Index.md) holds the full text; this record is the decision list).
- **Date**: 2026-11-26
- **Relates to**: [ADR-097](097-github-projects-v2-board-sync.md) (the model this follows and deliberately does not share code with), [ADR-039](039-per-tenant-sealed-oauth-app-store-replaces-global-env.md) (a sealed blob is bound to its record), [ADR-117](117-server-side-leader-lease-for-idempotent-nets.md) (the leader lease this decision does not use), [ADR-096](096-board-claim-lease-and-watchdog.md) (the claim lease on a card), [076-pipeline-hard-blockers-and-waiting-deps](076-pipeline-hard-blockers-and-waiting-deps.md) (hard blockers and `waiting_deps`)

## Context

People plan and close work on a WEEEK board while bots take their work from iterion's native board. Today those are two unrelated boards: cards are retyped by hand and "done" on one side never reaches the other. [ADR-097](097-github-projects-v2-board-sync.md) already joins the native board to a GitHub Projects v2 board; WEEEK is a second external board with a different API (numeric ids, polling only, no webhooks found in public sources, a read contract confirmed by live reads and a write contract that no one may confirm by a live write).

The integration must be optional and off by default, configurable from the studio, work in the local mode and in the cloud (Mongo) with one code, and leave the GitHub sync and the engine untouched.

## Decision

1. **A new package root, `pkg/weeek`, consumes four existing seams** — the native board store, the sealed team secrets, the team permissions, the log and the error tracker — and implements none of them. The engine, `pkg/forge` and `pkg/dispatcher` never name WEEEK except through a closed list of wiring points and two description-only move reasons. A shared "external board" seam is NOT extracted: the second variant is the first moment it could be, and extracting it would edit the GitHub code and its tests, which the requirement forbids; the cost is one repeated tick/lease/health shape in two packages.
2. **One binding per team; the key is the team** (`local` for the local mode). The record lives in a collection `weeek_board_bindings` (cloud) or a file `weeek-binding.json` beside the native board (local); both stores pass one contract suite. A new binding is created disabled, and creation and edit are separate operations so a second creation is an explicit refusal.
3. **The token is a separate sealed team secret** (`weeek:token`, id `weeek-token:<key>`), not a field of the binding: it must exist before a project and board are chosen. It is never returned by an API, never logged, bound to its record by the AAD rule of ADR-039, and locked to the WEEEK host. WEEEK writes run as the token's creator.
4. **The client reads by the confirmed contract and writes by the reference, and every write is confirmed by a read.** Lists are walked to the end (page size 100). A write counts only if the response carries success and the following read shows the expected column and completion flag; three passes in a row with an unconfirmed write suspend the binding. Rate limits are unknown: 429 is the signal, retries are the next tick with a growing pause stored in the binding, set only after a pass in which a request went to WEEEK.
5. **Status is the only two-way field**, over an injective operator-defined map, with the ADR-097 conflict rule (equal: nothing; one side moved: it wins; both: the newer wins, WEEEK wins ties; every resolution is logged). Leaving `done` is never undone by the sync; leaving `blocked` is accepted as an explicit reopen only when one side moved and the task is not completed. The WEEEK-side time of a move is the task's update time, read only in a conflict. Moves with a machine reason are not projected.
6. **A task completed in WEEEK forces a card that is not in work to `done`**, with the description-only reason `weeek_completed` (not a machine reason, so triggers still fire); a move applied from WEEEK carries `weeek_moved`. Closing and reopening on the iterion side is projected back as a column move plus the completion flag.
7. **Import creates cards in the operator's entry state** under a computed id (the same shape as ADR-097's card ids), so a repeat can never duplicate; the link to the task lives on the card as an optional shared field, `board_link`, that no common code reads. Subtasks become cards and are added to their parent's `Blockers`, once, never rewritten, and a link skipped because of a dependency cycle is shown in the pass result; no trust stamp is set; the title and the description are copied at creation only, and the card gets no labels.
8. **The pass owner is elected per binding, not per process:** a watermark and a five-minute lease in the binding record, taken by a conditional update. The ADR-117 leader lease is not used (it is "for load, not for exclusion"). A pass has its own deadline instead of a lease renewal; there is no fast path — a move reaches WEEEK at the next tick after the interval.
9. **Suspension is the system's answer to a hard fact** (a refused token, a board that is gone in a successful response, an unconfirmed write); it holds until the operator re-enables. A mapped column that vanished degrades only its row, and the binding keeps working.
10. **REST and CLI form one family** (ten routes, in both modes, handlers in the integration package; a `200` with no binding where GitHub answers `404`, an idempotent delete). The screen is a sub-page of the board, `/board/weeek`, because the integrations page is closed in the local mode.
11. **The rollout is additive.** There is no data to migrate; the collection is created at startup, the file at the first save, the card field is optional and old builds read it. Mongo keeps the field when an old replica rewrites a card; the local file does not, and the pass restores a lost link. The integration ships in ten reviewable stages ordered token, client, store, board contracts, pass skeleton, import, status, REST and CLI, screen, acceptance.

## Consequences

- Off by default costs one read of an empty store per tick per replica in the cloud and nothing locally; the client is never built without an enabled binding.
- The GitHub sync, the engine and their tests are unchanged; the shared code gains one optional card field, two reason constants and one board operation (a move that checks the source state and carries a reason).
- The write contract is proven only against a fake server that encodes the same reading of the reference: a wrong reading shows up at the first enabling as "write not confirmed" and a suspension, not as corrupted data.
- A token is a visible row in the team's secret list and is reachable by the general secret routes; hiding it is a change to those routes, outside this decision.
- A rollback leaves bindings, links and the token in place; there is no deployment-wide kill switch and no bulk removal of links.
- Two external boards now repeat the elect-and-heal shape in two packages; a later extraction will have to edit the GitHub code.

## Rejected

- **WEBHOOKS instead of polling** — none are documented; the price of polling is a delay of up to the interval.
- **Reopening a card out of `done` when the WEEEK task leaves done** — contradicts ADR-097; the column is realigned to the card on the next pass.
- **Two-way text and label sync** — widens the conflict surface to free text.
- **Several WEEEK bindings per team** — the GitHub model is one; the cost is one WEEEK board per team.
- **Pre-filling the map by column names, and a "dry run"** — not requested; the map is entered by hand and the first enabling has no preview, softened by confirming every write.
- **Import-only into one column; a bot or schedule script** — no write-back or forced `done` in the first; no studio setup and a token outside the secret store in the second.
- **Linking subtasks through `ParentID`, blocking a subtask by its parent, or both** — only "a parent waits for its subtasks" through `Blockers`; the cost is that subtask cards do not nest under the parent in the pipelines view.
- **Generalizing the GitHub worker to two binding kinds** — edits the GitHub code and tests the requirement keeps unchanged; the two records and passes differ.
- **The leader lease for pass ownership** — one replica would carry all bindings and a frozen leader overlaps its successor.
- **The token as a field of the binding record** — the binding does not exist before the token is checked.
- **A fast path through the effect queue** — needs shared-code changes and a second election; the tick delay is bounded.
