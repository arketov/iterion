# ADR-194 — WEEEK sync v2 narrows the refusals of ADR-203

- **Status**: Accepted — the design of the second version of the WEEEK integration, decided with its specification (the feature folder [`docs/features/weeek-sync-v2/`](../features/weeek-sync-v2/spec/Index.md) holds the full text; this record is the decision list).
- **Date**: 2026-12-08
- **Amends**: [ADR-203](203-weeek-board-sync.md)
- **Relates to**: [ADR-097](097-github-projects-v2-board-sync.md) (the GitHub board sync this family follows), [ADR-117](117-server-side-leader-lease-for-idempotent-nets.md) (the leader lease the sync still does not use)

## Context

[ADR-203](203-weeek-board-sync.md) joins one WEEEK board to the native board and syncs one field, the status. It records three refusals that the operators now ask to lift: *the card gets no labels* (decision 7), *two-way text and label sync — widens the conflict surface to free text* (Rejected), and *pre-filling the map by column names* (Rejected). It also fixes one board per binding, one entry state for every new card and a status map keyed by column id.

Real WEEEK projects are not one board: a sprint board appears every sprint, a task moves between boards, people tag tasks and discuss them in comments. The operators want the whole project synced, imports chosen by column name, tags and labels kept together, comments carried across, and one broken board not to stop the rest.

## Decision

1. **Labels cross, along an operator-written map only.** A row of the map is a pair "WEEEK tag ↔ iterion label". Tags and labels outside the map are never read or written, and the sync never creates a tag. Adding and removing go both ways: the pairs both sides agreed on last time are kept on the card's link (the *label base*); a side that changed since is copied to the other side, and when both changed to different sets the WEEEK set wins — WEEEK has no label times, so no clock is involved. The base moves only when the two sides are equal, so a crash between two writes is read as "converged", never as a removal. Labels are written to the card by the relative operation only, which never re-arms a one-shot trigger label.
2. **Comments cross, off by default, once, and only the new ones.** Two switches, one per direction. A comment older than the moment its switch was turned on is not carried, except the copy made when a card is created. A comment crosses once: the card's link keeps pairs "card comment ↔ WEEEK comment ↔ fingerprint of the text", the half that arrived is never sent back, and a record written *before* a send makes a lost reply find its comment instead of sending a second one. Text sent to WEEEK carries the operator's prefix template; a comment from WEEEK is signed with its author's name; the dispatcher's own service comments never leave. Edits and deletions never cross, so a comment has no "both sides changed" case: the free-text conflict surface the refusal feared does not exist. The title and the description are still copied at creation only.
3. **The binding is a project, and names replace ids.** All boards of the project are read; import follows operator rules "column name → state" and an optional assignee filter instead of one entry state; the status map is keyed by column name (compared without case and edge spaces) and a move goes to the column of that name on the board the task is on. Nothing is pre-filled — the operator writes the rows — which is the narrowed form of the second refusal. A name that is missing, or twin on one board, makes only that row or that move inert and shown, never an error.
4. **A card is linked to a task, not to a board.** The card id comes from the binding key and the task id; the board that decided the state (the *own board* of the link) changes when the task leaves it, and a task on two boards is one card.
5. **Failure is isolated by level.** A board that cannot be read, a task or a comment that cannot be written does not stop the pass: the outcome is *partial*, the list of what failed is shown and kept, and the next pass repeats it. A refused token, a project that is gone and an unconfirmed write still suspend the binding; a 429 still ends the pass without decisions on unread data.
6. **Two flags replace two rules.** Forcing a card to `done` when its task is completed and setting the completion flag on `done` (both ADR-203 decision 6) are each a switch of the binding.
7. **The record format is replaced, with no migration.** No v1 binding exists in any store, so there is nothing to convert; a local file of the old version is refused untouched. All new durable state — the record, the label base, the pairs, the cursor of the comment walk — lives in the two stores that already exist, file and Mongo, under their contract suites.

What stays as ADR-203 decided: the integration consumes existing seams and branches nowhere in the engine; one binding per team; the sealed token; every write confirmed by a read; polling only, no webhooks; election per binding with a lease; suspension on hard facts; cards are never deleted; subtasks block their parent; the status conflict rule and the rules for leaving `done` and `blocked`; text copied at creation only.

## Consequences

- The card's link grows with the comment pairs. The only bound is the card document (16 MiB in Mongo); a link that does not fit fails that task, not the pass.
- Every real change of a link is one `card.updated` event — one from each step of a pass that changes it (the comment step writes twice, before and after a send), none when the link is equal; a subscription on any `card.updated` fires on it.
- With the completion-flag switch off and the forced-`done` switch on (the defaults), a card reopened in iterion while its task is still completed is closed again in the same pass: the operator clears the mark in WEEEK or turns the forced `done` off first.
- A tag added in WEEEK by anyone can place a label that some bot subscribes to. The operator accepts this by writing that row into the map; the screen warns for the two known trigger labels.
- The write contract of tags and the whole contract of comments are proven only against a fake server and by read-back, because a trial write to a live WEEEK is forbidden. A wrong reading closes that capability after two answers in a row (after one, for a tag write that changed something else of its task) and the pass ends *partial* with one line for it; status, import and the other capability keep working — except that, with comments from WEEEK switched on, no card is created while comments cannot be read. A lost reply may cost one extra comment in WEEEK in the worst reading, bounded to two ambiguous sends.
- The cost of a pass in reads grows with the boards and the tasks to be read; it is bounded by a formula and a budget, and a 429 ends the pass.
- Rollout is additive: no data to migrate, the schema is created at start, the integration is off until an operator enables it. The staged plan is in the feature's rollout document.

## Rejected

- **Syncing every tag and label, creating missing tags** — widens the conflict surface to free text again and edits the operator's WEEEK vocabulary; the map keeps the surface closed and explicit.
- **Syncing comment edits and deletions** — the one case where both sides can change the same free text; the cost of staying out is that a corrected comment is not corrected on the other side.
- **Resolving a label conflict by time** — WEEEK exposes no change time for tags, so a clock would be invented.
- **Absolute label writes** — they re-arm one-shot trigger labels and would restart bots on every pass.
- **Pairs and the label base in the binding record** — they would outlive the card and grow one document for the whole team; on the card they die with it.
- **One pass or worker per kind of data** — two reads of the same tasks and two leases for one binding.
- **A v1 reader kept beside the v2 one, or a migration** — there is no v1 data; a reader of a dead format is code nobody can test against real data.
- **A binding per board, or reading one chosen board** — a new board each sprint would need a new binding each sprint.
