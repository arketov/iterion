# Native kanban tracker

Iterion ships with a first-class issue tracker — no Linear, no GitHub
account required. It is the default backing store for
[`iterion dispatch`](dispatcher.md), but is fully usable on its own
through the `iterion issue` CLI or the studio's Board view.

The native tracker is a deliberate design choice: iterion's autonomous
loop should not require the operator to lock themselves into a
proprietary issue tracker. External adapters (`github`, `forgejo`) are
optional plug-ins, not the source of truth.

The studio's Board view (`/board`) is a drag-and-drop front end over
this store — cards carry labels, priorities, and per-card bot assignees:

![Studio kanban board with labelled issue cards](images/studio/board.png)

A label manager (`/board/labels`) keeps the vocabulary tight — bots read
this catalogue before emitting new issues, so renaming or merging a label
directly constrains future runs:

![Studio board label manager grouped by namespace](images/studio/board-labels.png)

The optional [WEEEK board sync](adr/203-weeek-board-sync.md) is set up on the
board sub-page `/board/weeek` ("WEEEK sync"; there is no sidebar entry, like
the other board sub-pages). It works in the cloud and locally: in the cloud it
shows the active team's binding, locally the single `local` one. The page
reads the binding's state document (`GET …/weeek-binding`) when it opens and
then every 15 s — never more often than every 10 s, paused while the browser
tab is hidden, backing off to 60 s after failures — and talks only to the
`/api/teams/{id}/weeek-binding` routes (and, for the settings blocks, the
board's read-only lists of states and labels). It never reads WEEEK on its own:
the lists of projects, column names, members and tags load only when the
operator asks (entering "Edit settings", choosing a project, saving a token on a
team with no binding, or "Load projects" on a page opened with a saved token and
no binding). A team member
sees the state read-only; a team admin (always, locally) can also save the
token. The token is typed into a password field, sent in the body of
`PUT …/weeek-binding/token` and cleared after every answer; it is not kept in
the browser's storage, the address or the request cache.

Below the status, a team admin (always, locally) sets up the binding in five
blocks plus the **Actions**: **Connection** (the token, the project — no board
is chosen, the sync covers every board of the project, including boards added
later — and the polling interval), **Import** (the rules "column name → state",
any number, ordered with arrows; the assignee filter and its members), **Statuses**
(the map "state ↔ column name" and two checkboxes), **Tags ↔ labels** and
**Comments** (two checkboxes and the prefix template). Without a binding the
blocks are a creation form (locked until a token is saved); with a binding they
are a summary, and "Edit settings" turns them into one form whose lists
(projects, the project's column names merged over all its boards, workspace
members, tags, the native board's states and labels) are read afresh on every
entry and never cached. A failed list shows its own error with "Retry" and never
retries by itself; names can still be typed by hand. What the operator types is
kept in memory over the saved settings, so a poll never erases it; if the saved
settings change elsewhere meanwhile, a warning stands above the form (the last
save wins, there are no versions).

Column names are picked from one merged list with where each name exists ("on
every board" or "on n of m boards"); a rule acts on the column of that name on
any board of the project, so a name missing from some boards is normal. A name
on no board is flagged, and so is a board with two columns of the name (moving a
task there is skipped). The rows are checked in the browser before
anything is sent — names are compared ignoring case and surrounding spaces; a
column name repeated in two rules, a state or a name used twice in the map, a
tag or a label used twice in the tag map, and a row with one side chosen block
"Create binding" and "Save settings"; empty rule, map and tag lists are valid.
Rows the pass could not resolve (a renamed column, a state removed from the
native board) stay in the list marked as inert, and the tasks whose move was
skipped because their board lacks the column are listed under the map. The
assignee filter is on by default with the token's owner chosen. The completion
mark checkbox is off and the close-on-completed checkbox is on by default; both
comment directions are off by default and writing to WEEEK carries a standing
warning that it happens on behalf of the token's owner. A binding is created
off; confirmation is asked before the first "Enable sync" (it creates cards for
every open task in the rules' columns that passes the filter), before a save
that changes the project, before a save that widens the import (filter turned
off, a member or a rule added) and before a save that turns on comments to
WEEEK. "Enable sync", "Resume sync" and "Disable sync" are unavailable while the
form holds unsaved edits. A pass that processed only part of the project shows
the reading "Synced with gaps" with the complete list of what failed. Each failed
operation shows text built from its `error_code` (over the form for create/save,
in the block for the rest, at the field or the row for `validation_failed`
violations); a 401 is left to the studio's session handling. The page's texts
live in one English/Russian catalog (`studio/src/views/Board/weeek/texts.ts`);
the studio shows the English set until it has an interface language. The
operator's guide to the whole integration is
[weeek-board-sync.md](weeek-board-sync.md).

### WEEEK on the board and the card

Three small places on the existing board screens read the same shared state
document the sync page polls; none of them polls on its own or writes anything:

- **The header chip** ("WEEEK sync on" / "WEEEK sync off" / "WEEEK sync needs
  attention") links to `/board/weeek`. It reads the state once when the board
  opens and again on the board's "Refresh". It is neutral for an enabled
  binding that is `ok` or `waiting` with no degraded row or skipped move, no card
  with a refused move and a saved token, warning for anything else (including
  `partial`), and "off" for a disabled one. With no binding, or when the read fails (an old server, no right, no
  network, a stale reading), it is hidden: it never shows an error and never
  hinders the board. The "Manage" menu has a "WEEEK sync…" item for the same
  page.
- **The refused-move badge** ("WEEEK: move refused") marks a card in a column
  when it has a link to a WEEEK task that carries a refusal
  (`board_link.conflict`) and a binding exists: a move made in WEEEK that the sync
  did not apply, for instance a task moved out of the completion column. The
  studio does not tell an active link from an inert one (the card's identifier
  is not recomputed), and the link's board is not compared with anything: a
  binding has no board.
- **The "WEEEK" section of the card's task panel** (Details tab) shows only for a
  card with a WEEEK link. It reads "Linked to WEEEK task N; statuses move on its
  board #M." (M is the task's own board, which the sync changes when the task
  moves to another board), lists the labels kept in step with WEEEK tags
  (`board_link.label_base`) and the number of comments carried between the card
  and WEEEK (`board_link.comment_pairs` with both halves), and for a refused move
  names the reason and when the sync noticed it. Labels and comments the sync
  wrote have no badge of their own: a label is an ordinary label, a comment from
  WEEEK is signed "WEEEK · name" in its author.
  The section is read-only: the link and the refusal are written by the sync
  only, and the refusal is erased when the card is moved or reopened in iterion.

The Integrations page, tab **Project board**, carries a one-line pointer to the
WEEEK page; the GitHub binding there is unchanged.

## Storage layout

```
<store-dir>/dispatcher/
  board.json                  # column + custom-field schema
  issues/<encoded-id>.json    # one file per issue
  events.jsonl                # append-only audit log
  issues.lock                 # cross-process write lock (an empty file)
  weeek-binding.json          # WEEEK board sync binding (only once one is created)
  weeek-binding.json.lock     # cross-process lock of that file
```

`<store-dir>` is the same directory the runtime store uses (resolved
via [`store.ResolveStoreDir`](../pkg/store/storedir.go)). Issue IDs
are `native:<uuid>` on the wire; the colon is illegal in NTFS
filenames, so the on-disk encoding swaps it for `__`.

`weeek-binding.json` is not part of the board: it is the local half of the
[WEEEK board sync](adr/203-weeek-board-sync.md)'s persistent state
(`pkg/weeek/binding`) and is absent until a binding is created. It holds
`{"version": 2, "bindings": [...]}` with one record, key `local`; a build
refuses a file of any other version and never rewrites it; the
token is never in it. The board never reads or writes it, and the board's
writes never touch it.

Every write — from any process (the studio, `iterion dispatch`,
`iterion issue`, `iterion resume`, the board MCP subprocess) and any store
instance — holds an exclusive OS lock on `issues.lock`: under it the
writer re-reads the cards it changes from disk, writes them, and appends
its record(s) to `events.jsonl`, each `seq` one past the log's last record
([board task panel — data model](features/board-task-sidebar/data-model.md)).
How long a writer waits for the lock is the `ITERION_NATIVE_LOCK_WAIT`
setting of the dispatcher reference. A writer that runs out of wait fails as
busy ([contract](features/board-task-sidebar/contracts/file-store-busy.md)).
The event types are:

`issue_created`, `issue_updated`, `issue_state_changed`,
`issue_deleted`, `issue_claimed`, `issue_released`,
`issue_last_run_updated`, `issue_comment_added`,
`issue_blockers_updated`, `issue_unblocked`, `issue_gave_up`,
`issue_launch_refused`, `board_updated`, `label_rename`, `label_merge`,
`label_delete`.

**External board link (`board_link`).** A card may carry one optional,
additive field that an integration writes to record which task of which
external board the card mirrors, and the values both sides last agreed on:
`kind` (the integration, 1–32 characters of `a-z`, `0-9`, `_`, `-`),
`board_id` (the board the task is on **now**: the integration changes it when
the task moves to another board of its project), `task_id`, `state`, and the
optional `column_id`, `completed`, `conflict` (the last move the integration
could not apply: `from`, `to`, `column_id`, `reason`, `at`), `parent_task_id`,
`blocker_placed`, `label_base` (the set of agreed pairs of a label and the
external key of its tag: `label`, `external_key`) and `comment_pairs` (the
comments carried across: `card_comment_id`, `external_id` and `fingerprint`
of the text; an entry with only one of the two ids is a carry still in
flight). The identifiers of boards and tasks are integers from 1 to
9007199254740991 (a missing optional one is 0 and is not written); the ids of
comments and the external keys are strings. It is generic — shared code never reads or compares
`kind` — and it is not `external`, which belongs to the forges (one per card,
replaced whole, read by the PR/CI panel and the forge sync). It lives in the
card's file (`board_link`) and in the card's Mongo document (`issue.boardlink`,
nested keys the lowercased names without underscores: `boardid`, `taskid`,
`columnid`, `parenttaskid`, `blockerplaced`, `labelbase` and `commentpairs`
with the items `label`, `externalkey` and `cardcommentid`, `externalid`,
`fingerprint`; board and task identifiers stored as int64, comment ids and
external keys as strings; an empty list is not written). A
card without it reads exactly as before; no migration or index is needed. A
build that does not know the field still reads the card: Mongo writes only the
keys the build knows, so the link survives its updates; the file store rewrites
the card file and drops the link. Both stores apply the same checks on write
(`kind` per its rule, identifiers in range, `state` non-empty, every base pair
with a non-empty label free of edge spaces and a non-empty key, no pair repeated,
every comment entry with at least one id, a fingerprint and no id repeated — a
refused link refuses the whole write) and deep-copy the link. Writing a link
equal to the stored one (every field but `conflict.at`; the base and the
entries compare as sets) changes nothing: the card is not
rewritten, `updated_at` does not move and no event is emitted; a real change
is one `issue_updated` event naming `board_link`. Only an integration writes
it: the REST create and patch bodies do not declare the field, so a client
cannot set, change or clear it (a request carrying it is handled as a request
without it, like any unknown body field), and reads return it (`Issue` in
[openapi.json](../openapi.json)). It dies with the card.

**Move reasons.** A state move may carry a descriptive `state_reason` — shown
on the card, in the `issue_state_changed` event and in a trigger's payload,
and erased by the card's next move. The descriptive reasons are `unblocked`,
`run_finished`, `run_failed`, `launch_given_up`, `weeek_completed` and
`weeek_moved` (declared in
[`pkg/dispatcher/tracker`](../pkg/dispatcher/tracker/tracker.go)); the last
two are the WEEEK board sync's. The *machine* reasons are an explicit
enumeration (`tracker.IsMachineReason`: `watchdog`, `state_rename`,
`state_delete`, `field_rename`, `field_delete`, `unlaunchable`,
`launch_refused`) and the descriptive ones are not in it, so a move carrying
one fires triggers like a person's move and the card does not read as moved by
a machine.

The dispatcher stamps every issue it processes with `last_run_id`
(the run that handled it) + `last_workdir` (the worktree path on
the host) when the run finishes — success, failure, or cancel. The
cloud board dispatcher stamps `last_run_id` right after the launch
instead, so the studio can link the run while it executes. At the end of each
attempt the run's episode is also recorded on the card — one comment authored
`iterion` and, for an ending, the last run result
([architecture](features/board-task-sidebar/architecture.md)).
The studio's Board view surfaces these as run records in the Activity tab
of the card's task panel, each with a link back to `/runs/<id>`; in the
local studio a record with a worktree also has a `vscode://file/<path>`
shortcut to open it.

**The pointer is the dispatch; the outcome is a second fact.** A card also
carries what the run in `last_run_id` turned out to be —
`last_run_status` (the terminal run status), `last_run_error`,
`last_run_error_code` (a stable `store.FailureCode`) and `last_run_at` —
written, in the cloud, by the run-outcome spine
([pkg/server/outcome_spine.go](../pkg/server/outcome_spine.go)) and, locally,
by the write points that end a run's episode (the studio's run service, the
dispatcher, `iterion resume`, the orphan watchdogs and the one-time reconcile
at start); only while `last_run_id` still names that run, so a late terminal
from a run the card was re-dispatched past is dropped, and never with an older
`last_run_at` than the one stamped ([architecture](features/board-task-sidebar/architecture.md),
[data model](features/board-task-sidebar/data-model.md)). Both error fields are cleared by a
successful run: this is a health signal, not an audit trail (`runs` is the
audit). Without it a card whose run died reads exactly like a card that was
dispatched and worked. Where it shows:

| surface | what it says |
|---|---|
| `iterion issue show` | `Last run` / `Last run result` (status · code · instant) / `Last run error` |
| `iterion remote issues list` | a `LAST RUN` column (status · code · instant) |
| studio board grid | the `↪ last run` chip names the status and turns to the warning tone; the cause rides its title |
| studio task panel, Details tab | the card's current run: status, bot, start, duration, cost, code, error text, link; status and error come from the card's fields only while they describe that run and it has ended or its record is not loaded ([current run](features/board-panel-run-actions/screens/current-run.md)) |
| `GET /api/v1/native/issues`, the pipeline-board routes | the fields themselves (the `Issue` schema in [openapi.json](../openapi.json)) |

The same tuple is on a cloud schedule ([scheduling](scheduling.md)) and on a
trigger subscription ([cloud REST API](cloud-rest-api.md#triggers-event-driven-runs)):
in the cloud one spine writes it on all three (on a card, locally, the write
points above), one studio component renders it.

**Run episode comments.** After every ending (`finished`, `failed`,
`failed_resumable`, `cancelled`) and every pause (`paused_waiting_human`,
`paused_operator`) of a run whose source names the card, iterion appends
exactly one comment authored `iterion`. A comment is
`{id, author, body, created_at, episode?}`; the episode key lives in the
comment's `episode` field, which no other comment carries. It works the same in
both modes: in the cloud the run-outcome spine writes it (for the card alone it
also listens to `run.paused`; its 60 s sweep re-offers endings of the last 15
minutes and every `paused_waiting_human` run, and a replica remembers the pauses
it has confirmed in memory only), locally the write points do. Both stores
append it as one atomic "append if the key is absent" operation (the file store
under its cross-process lock, Mongo as one conditional update), and a
`POST …/comments` body can never carry the key. The write is safe to repeat, and
the comment never launches a bot. A fork that has not been resumed yet records
nothing: the fork parks its run in `cancelled` so it can be resumed, but nothing
has run, so it is not an ending (the data model owns the rule). The texts are the functional requirement
ФТ-18 ([requirements](features/board-task-sidebar/requirements/functional.md));
the key and the append rule are in the
[data model](features/board-task-sidebar/data-model.md); who writes and when is
in the [architecture](features/board-task-sidebar/architecture.md).

**Why a dispatch did not start.** A dispatch attempt that fails before the
engine creates the run (a lifecycle hook such as `after_create` exits non-zero)
is recorded on the card as `launch_failures[]` — hook, `exit_code` (absent when
the hook produced none), `shell`, `shell_path` and `shell_source` (the shell the
hook ran under, or was asked for, and why it was chosen), `error` (full text),
`stderr` tail, `at`, `attempt`, the minted `run_id` (no run exists under it) and
`log_path` (the host log, from `ITERION_DAEMON_LOG`). At most 20 entries, newest
last; the list is cleared when a run is next stamped on the card, and when the
operator reopens the card. Both stores (files and Mongo) carry it (in Mongo a
record is one atomic append, so concurrent attempts are not lost),
`UpdatedAt` is not bumped (it orders dispatching), and the studio renders it on
the board card, in the Details tab of the card's task panel, and in the *Did not start* panel of
the Runs and Dispatcher pages. See [dispatcher](dispatcher.md#retry-queue). The
cloud board dispatcher records a launch the run service refused separately, as
`launch_refusal`
([dispatcher](dispatcher.md#claim-selection-on-the-cloud-board--what-is-never-claimed));
of these three views only the task panel shows it.

**A history entry is a run that exists.** The dispatcher stamps a run into
`runs` / `last_run_id` only once its lifecycle hooks (`after_create`,
`before_run`) have passed and the run is handed to the engine; a run whose
hook failed first never started and is never recorded (the failure shows in
the dispatcher's Retry queue instead). Cards written by older builds may carry
such phantoms; at boot the dispatcher manager removes the entries that have no
run directory under `<store>/runs` (skipping claimed cards and entries younger
than 10 minutes; the pointer is cleared, history kept). The disk check runs
without the store lock, once per run id, and each card is re-read under the
lock before it is written. The cloud server
(Mongo board) does the same once when it starts, one pass over the tenants that
have cards with run references: a run counts as absent only when the run store
answers *not found* or *deleted* (any other error means it is alive), claimed
cards and entries younger than 10 minutes are skipped, and the write is a
compare-and-swap on the card still being unclaimed and unchanged, so replicas
starting together are safe. Anything
still unresolvable shows in the card's run history as *did not start or was
deleted* with no console link or diff, and the run page says the same with a
*Back to card* link. The REST API answers a missing run or issue in the JSON
`{"error": …}` envelope and never quotes the store's filesystem path.

## Board

`board.json` defines what columns exist on the kanban and what custom
fields the operator can attach to issues. Defaults:

```jsonc
{
  "states": [
    { "name": "inbox",          "display": "Inbox" },
    { "name": "backlog",        "display": "Backlog" },
    { "name": "ready",          "display": "Ready",       "eligible": true },
    { "name": "waiting_deps",   "display": "Waiting on deps" },
    { "name": "in_progress",    "display": "In progress", "eligible": true },
    { "name": "awaiting_input", "display": "Awaiting input" },
    { "name": "review",         "display": "Review" },
    { "name": "done",           "display": "Done",        "terminal": true },
    { "name": "blocked",        "display": "Blocked",     "terminal": true }
  ],
  "fields": [
    { "name": "bot_args", "display": "Bot args", "type": "text" }
  ]
}
```

`inbox` is the leftmost state. Bots with `board.create` capability
post their out-of-scope observations there (labeled `findings`) so
operators can triage on /board without a separate inbox surface —
drag inbox → backlog to promote, delete the card to dismiss.

`waiting_deps` holds a ticket whose **hard blockers** are not yet
`done` (see [ADR-076](adr/076-pipeline-hard-blockers-and-waiting-deps.md)).
Non-eligible and non-terminal: neither the dispatcher nor the
`/pipelines` launch loop will start it. Distinct from `blocked`, which
is terminal “won't do” and must **not** be used as a temporary hold
for open deps (a ticket in `blocked` does **not** satisfy anyone
else's blockers).

`awaiting_input` holds a dispatched card whose run paused for input
(a `human` node, or an operator soft-pause): the dispatcher parks the
card there — non-eligible, claim retained — and a per-tick sweep moves
it on as soon as the run is answered and working again (back to
`in_progress`) and files it once the run reaches a terminal status (see the "Paused runs"
section in [docs/dispatcher.md](dispatcher.md)). Boards persisted by an
older iterion are **schema-upgraded automatically** on store open
(filesystem) or on read (Mongo): missing `inbox` is prepended, missing
`waiting_deps` is inserted after `ready` (else after `backlog`),
missing `awaiting_input` is inserted right after `in_progress`.
Fully-custom boards without those anchors are left untouched for the
optional inserts.

| Property            | Meaning                                                            |
|---------------------|--------------------------------------------------------------------|
| `eligible: true`    | Dispatcher will dispatch issues sitting in this state (subject to hard-blocker gate). |
| `terminal: true`    | Dispatcher treats this state as a stop signal for *lifecycle*. Hard blocker satisfaction is **only** `done` (not every terminal state). |

A state can be both `eligible` and `terminal` — for example a
`completed` column that triggers a final wrap-up workflow before
issues leave the board.

### Task panel

Clicking a card on `/board` opens a non-modal task panel on the right
instead of an *Edit issue* dialog; creating a card stays the *New issue*
dialog. The panel has two tabs: *Details* (the card's fields, each saved as
you leave it; the *Bot* block saves with its own **Save**; the column picker,
blockers and the card's links, the current run, the dispatcher's give-up and
*Did not start*, and the linked pull requests (cloud)) and *Activity* (the card's
history in one feed — creation, column moves, runs (with their status, the
console link, *View diff* and the answer form of a run waiting for input),
comments including the automatic ones iterion writes after each run outcome,
the dispatcher's give-ups and launch refusals, blocker changes — the whole
history on one page, oldest first, scrolled to the newest entry when opened, with
a *New activity* button when entries arrive while it is scrolled up; what you typed
into a run's answer form is kept in the page until you send it — and a comment
field under the feed, outside its scrolling: `Ctrl`/`⌘`+`Enter` or **Send** posts the text
as typed (a blank text is not sent) with one `POST …/comments` request that carries the `body`
alone; the answer replaces the card, the draft is kept per card in the page's memory only
(it survives closing the panel and switching cards, not a reload) and `Esc` in the field
closes the panel without erasing it; a refusal shows the panel's write-refusal text under the
field (a busy file store says the comment may have been saved), keeps the draft and re-reads
the card and its events before anything is sent again; a hint appears while the first
non-blank, non-quoted line starts with `/` — locally *may launch a bot and move this issue to
Ready*, in cloud mode *does not launch a bot*). The
open card is in the address as `/board?issue=<id>`, the panel width is
remembered in the browser (`board.task-panel-width`, apart from the
`/pipelines` drawer's own key), and `Esc` closes the panel (an unsaved field
edit or the open description editor goes first).

Above the tabs the header shows, read-only, the title, the column, the priority
(`P<n>`, only above zero), the bot, the assignee and the labels; empty values
are not shown. The description is rendered Markdown under the same rules as a
comment — raw HTML shows as text, only `http`, `https`, `mailto` and
single-slash studio links are live, images are not loaded. **Edit** opens the
editor; leaving it saves and `Esc` discards, and both return to the rendered
text (a refused write keeps the editor open with what was typed). Unsaved
description text and unsaved *Bot* edits survive a switch to *Activity* and
back; moving to another card drops the unsaved *Bot* edit (the description is
saved as you leave its editor). When `bot` or `bot_args` change on the server
while the *Bot* block holds unsaved edits, the block warns and **Save** stays
disabled until the operator picks **Keep mine** (the block's values replace the
server's on the next **Save**) or **Take new** (the edit is dropped). The check
covers what the panel has already read; the write itself carries no version
precondition.

The *Current run* block shows the status, bot, start, duration without
pauses, cost (`—` when the run record carries none), error and a *View run*
link of one run. Its id is `current_run_id` from
`GET /api/v1/pipeline-board/tasks/{id}`, or `last_run_id` when that answer is
empty or has not arrived; the panel never picks a run from the card's `runs`
history. A card whose pointer was reset and that has no unfinished run reads
*No current run* with *Runs in history: N*, which opens *Activity*. The
*Answer* strip and the dispatcher's give-up mark follow the same run, and a
current run missing from `runs` gets its own entry at the end of the feed.

Under that block stand the run actions: *Pause*, *Resume*, *Retry*, *Retry
from zero*, *Resume from checkpoint*, *Reset* and *Close*. Which of them a card
gets, and the confirmations of *Reset*, *Retry from zero* and *Close*, are the
[pipeline board's](#pipeline-board-the-second-board), from the same rules and
texts; a card with no `bot` gets no *Reset* and no *Retry from zero*. The panel
sends one action at a time, after the field and column saves not yet answered
(it is not sent when one of them fails), keeps *Let's go* and *Delete* disabled
meanwhile, and after any outcome re-reads the card, its events and its current
run while the board re-reads its list. A refusal shows in the panel, or on the
board once the panel has moved to another card: a `404` does not mark the card
deleted, and a busy file store does not claim that nothing was saved. An open
confirmation is dropped, and nothing sent, when the panel moves to another card,
closes or the card turns out deleted.

*Did not start* shows what the dispatcher recorded when no run was created.
Hook failures with the same hook, exit code and error are one row: the attempt
count over the stored records, the last time, the shell and the last three lines
of stderr (without stderr, the first three of the error). A launch refusal of
the run service (cloud) is one more row, *The launch was refused*, with its
attempt count, time, reason and, while the card waits in `ready` to be tried
again, *Next attempt not before*. **Open log** unfolds the full text in the
panel and `log_path` can be copied; the log file itself is never served.
**Retry launch** makes a queued retry due at once (attempt count kept; while the
dispatcher is paused the panel says it runs after *Resume*; a `404` says the
card has left the queue) or, for a card the dispatcher gave up on, moves it to
Ready, or to `waiting_deps` while blockers are open (out of a terminal column
that reopens it with a fresh attempt budget). The button stands in *Did not start*, or,
for a launch give-up without any recorded failure, in *Dispatcher gave up*.
*Did not start* also carries **Retry from zero** when the card has that run
action. *Dispatcher gave up* also recognizes a
give-up that names the newest failed launch.

While it is open the panel re-reads the card and its current run id every 5 s,
and each run it shows every period unless that run is `finished`, so a resume,
rewind or pause done outside the studio shows without reopening it; the board
without a panel asks for no events and no runs of single cards. The rules live in
[the board with the panel](features/board-task-sidebar/screens/board-with-panel.md),
[the panel frame](features/board-task-sidebar/screens/task-panel.md),
[the Details tab](features/board-task-sidebar/screens/details-tab.md),
[the Activity tab](features/board-task-sidebar/screens/activity-tab.md),
[the current run](features/board-panel-run-actions/screens/current-run.md),
[the run actions](features/board-panel-run-actions/screens/run-actions.md),
[Did not start](features/board-panel-run-actions/screens/did-not-start.md) and
[the header, the description and the Bot block](features/board-panel-run-actions/screens/header-description-bot.md).

### Custom fields

A board may carry typed custom fields. Schema is enforced on every
issue write — unknown fields and bad types are rejected.

```jsonc
{
  "states": [...],
  "fields": [
    { "name": "severity",  "type": "enum",   "enum_values": ["low", "medium", "high"], "required": true },
    { "name": "due_date",  "type": "date" },
    { "name": "story_pts", "type": "number" },
    { "name": "external",  "type": "bool" }
  ]
}
```

| `type`    | Value shape                                       |
|-----------|---------------------------------------------------|
| `text`    | string                                            |
| `number`  | int or float                                      |
| `bool`    | true / false                                      |
| `date`    | RFC3339 string                                    |
| `enum`    | string ∈ `enum_values`                            |

Field values are rendered into workflow inputs via
`{{issue.fields.<name>}}` in the dispatcher's `dispatch.vars` block.

A `PATCH` merges `fields` key by key: a key in the request replaces the stored
value and a `null` value deletes the key. Every write that carries `fields`
validates the **merged** set against the board schema, so a required field with
no value (`required field "<name>" missing`) rejects any write of fields that
does not supply the missing value, not only a write of that field. The same
holds for a stored key the board schema no longer defines
(`unknown field "<name>"`): it rejects every write of fields until a write
deletes that key with a `null` value; the task panel never sends that deletion.

## CLI — `iterion issue`

The full CLI works against `<store-dir>/dispatcher/` directly; it does
**not** need the dispatcher daemon to be running.

```
iterion issue create   --title T [--body B] [--state S] [--label L]+
                       [--priority N] [--assignee A] [--blocker ID]+
                       [--field key=value]+ [--bot NAME] [--bot-arg key=value]+

iterion issue list     [--state S]+ [--label L]+ [--assignee A]
                       [--claimed] [--unclaimed]

iterion issue show     <id-or-prefix>
iterion issue move     <id-or-prefix>  --to <state>
iterion issue update   <id-or-prefix>  [--title T] [--body B] [--labels L1,L2]
                                       [--priority N] [--assignee A] [--blockers B1,B2]
                                       [--field k=v]+ [--clear-field K]+
                                       [--bot NAME] [--bot-arg key=value]+
                                       [--clear-bot-arg KEY]+
                                       [--clear-last-run]
iterion issue close    <id-or-prefix>          # → first terminal state
iterion issue delete   <id-or-prefix> [--yes]  # permanently removes the card

iterion issue board show
iterion issue board init [--from <board.json>] [--force]
```

`<id-or-prefix>` accepts the full `native:<uuid>` form, the bare
UUID, or any uniquely-matching prefix (e.g. the first 8 characters
shown in `list`).

`--field key=value` infers the type from the value: `true`/`false` →
bool, integers / floats → number, everything else → string. Use
`--clear-field key` to unset a value.

`iterion issue delete` removes the card file for good (what the studio's
delete does). It refuses while the card's last run is still alive (running,
queued or paused) — cancel or finish it first. Unlike `close`,
which keeps the card in a terminal state, it cannot be undone, so it asks
`[y/N]` first; `--yes` / `-y` skips the question and is required when stdin is
not a terminal (a script or pipe without it is refused, nothing is deleted).

`--clear-last-run` drops the card's `last_run` pointer. While that pointer
names a resumable run the dispatcher **resumes** it on the next dispatch
instead of starting one; clearing it is how an operator gets back to a fresh
run after a failure resuming cannot fix. The run history (`runs`) is kept.

It clears the pointer, not the ticket: a card the dispatcher gave up on is
still in a terminal state, so the fresh run materialises once the ticket is
**restaged** too (Retry on the board, or `iterion issue move … --to ready`).
Clear first, then restage — the other order re-pins the pointer.

Two limits are deliberate. It **refuses** while the run is still alive
(`running` / `queued` / `paused_*`): that pointer is also the dispatcher's
sibling guard, and clearing it there would let the next dispatch start a
*second* run on the same ticket. And a live dispatcher with a retry already
scheduled for the ticket holds its own in-memory pointer, which wins over the
persisted one for that attempt — for a ticket the dispatcher has **given up**
on, the retry was dropped at give-up, so the flag takes effect immediately.

A writing subcommand that cannot take the board write lock in time fails with
`native store busy: …`, exit code 1, nothing written; `list` and `show` never
wait ([contract](features/board-task-sidebar/contracts/file-store-busy.md)).

`iterion issue list` accepts `--json` (the global flag) to emit
machine-readable output:

```bash
iterion issue list --state ready --json | jq '.[].id'
```

### Per-ticket `bot` / `bot_args`

The `native.Issue` record carries dedicated typed routing fields:
`Bot` (string) and `BotArgs` (`map[string]string`). At **create**
time the CLI exposes them directly:

```bash
iterion issue create --title "Ship X" --state ready \
  --bot feature-dev --bot-arg feature_prompt="Ship X exactly as specced"
```

(`--field key=value` is different: it lands in the freeform `Fields`
map, NOT in `BotArgs`.) To change routing on an EXISTING card, `iterion issue update`
takes the same two flags:

```bash
iterion issue update 1a2b3c4d --bot docs-refresh   --bot-arg doc_globs="README.md,docs/**/*.md" --clear-bot-arg old_var
```

`--bot ""` clears the override. `--bot-arg key=value` (repeatable, values kept
verbatim including commas) is **merged over** the card's existing bot args —
other keys stay — and `--clear-bot-arg key` removes one key (applied first).
That differs from the REST `PATCH`, which replaces `bot_args` wholesale. As
everywhere else, the publish grant and the dispatcher-owned launch context
(`__iterion_*`) are not writable from the command line. Other ways to change
routing on an existing card:

- the REST API (`PATCH /api/v1/native/issues/{id}` with
  `{ "bot": "feature_dev", "bot_args": { "feature_prompt": "…" } }`),
- the capability-gated board tools (`create_issue` and `set_bot` both accept
  `bot` / `bot_args`), exposed over MCP to Claude Code and pi RPC and
  in-process to claw,
- the studio: the *Bot* block of the card's task panel (the New issue
  dialog when creating a card),
- or rely on the dispatcher-side `assignee_workflows:` /
  `assignee_dispatch:` mappings keyed on `--assignee` (see
  [docs/dispatcher.md](dispatcher.md)).

The studio's task panel saves each field when the operator leaves it, with a
`PATCH` that carries only that field, so a bot that rewrote `bot_args`, labels
or the body meanwhile is not overwritten by a stale form. The open card is
re-read every 5 s; a field the operator is editing keeps its draft until it is
saved or reverted. `bot_args` is still replaced wholesale.

## REST surface

When iterion runs an HTTP server (`iterion studio` or `iterion
dispatch`'s embedded HTTP), the native tracker is exposed under
`/api/v1/native/`. Auth follows the surrounding server: the studio's
local mode is unauthenticated; cloud mode gates the routes through the
same JWT middleware as `/api/runs/*`.

| Endpoint                                     | Method | Body                                |
|----------------------------------------------|--------|-------------------------------------|
| `/api/v1/native/issues`                      | GET    | (query: `state`, `label`, `assignee`; `refresh=1` re-reads every card from disk first) |
| `/api/v1/native/issues`                      | POST   | `{title, body?, state?, labels?, priority?, assignee?, blockers?, fields?, bot?, bot_args?}` |
| `/api/v1/native/issues/{id}`                 | GET    | —                                   |
| `/api/v1/native/issues/{id}`                 | PATCH  | partial `{title?, body?, labels?, priority?, assignee?, blockers?, fields?, bot?, bot_args?}` |
| `/api/v1/native/issues/{id}`                 | DELETE | —                                   |
| `/api/v1/native/issues/{id}/transition`      | POST   | `{to: <state>}`                     |
| `/api/v1/native/issues/{id}/comments`        | POST   | `{author?, body, bot?, bot_args?, transition_to?}` — appends a comment; in cloud mode `author` is ignored and the signed-in user (email, else user id) is the author; a leading `/command` launches a bot only on the local board ([contract](features/board-task-sidebar/contracts/comments-api.md)) |
| `/api/v1/native/issues/{id}/events`          | GET    | — (answers the card's journal events as `{events:[…]}`, in journal order, unfiltered; studio and cloud server — [contract](features/board-task-sidebar/contracts/issue-events-api.md)) |
| `/api/v1/native/board`                       | GET    | —                                   |
| `/api/v1/native/board`                       | PUT    | full `Board`                        |

`{id}` accepts the same prefix resolution as the CLI.

A local write that cannot take the board write lock in time answers `503` with
`error_code: native_store_busy` (no message in the body) and writes nothing;
every mutating route of this surface answers it the same way, and a read never
waits for the lock ([contract](features/board-task-sidebar/contracts/file-store-busy.md)).

`bot` (string) and `bot_args` (`map[string,string]`) are
dedicated typed columns on the native `Issue` record; they are not
part of the freeform `fields` map. `bot_args` is merged on top of
the dispatcher's rendered `dispatch.vars` key-by-key at launch time,
with `bot_args` winning on shared keys. `bot` is the dispatch **routing
key**: the poll loop sets `routeAssignee = iss.Bot` whenever it is
non-empty, so a per-ticket `bot` wins over the ticket's `assignee` for
workflow selection, and the bot file is resolved and route-checked
before dispatch. `assignee_workflows:` in the dispatcher config is the
routing table consulted under whichever key won. See
[docs/dispatcher.md §Per-ticket bot + args fields](dispatcher.md).

A card never carries the launch vars a server mints for one run — the forge
publish grant's bearer and the three endpoints it is presented to
(`pkg/store.ServerMintedLaunchVars`). The store drops them from `bot_args` at
its write boundary, on BOTH twins (`native.BotArgsForWrite`, called by Create
and Update), so the drop answers for every writer at once: the REST routes
above, the board MCP tools, `iterion issue`, trigger promote. **A `bot_args`
holding one of those names does not round-trip** — the write answers with the
card it stored, which no longer has it. An EMPTY value is kept: it withdraws a
grant instead of granting one, and dropping it would hand the launch a fresh
grant instead.

A card written before that boundary existed can still hold a LIVE bearer, so
every surface that hands a card out shows the mask (`[redacted]`,
`native.IssueForRead`): the REST reads above, the board tool results an LLM
reads, `iterion issue --json`, and the pipeline-board task responses. The
record keeps its bearer — the launch lane reads it to refuse a card carrying a
live grant of another team (`withoutCardGrant`), which a mask under the store
would answer "no crossing" to.

The reserved `__iterion_*` launch-context keys (`native.ReservedLaunchArgs`: a
webhook-carried card's clone URL and ref, forge slug, BYOK credential
overrides, integration id) are the server's stamp about what the card's run
targets — the board dispatcher meters, bounds and debits the run by it — and
they never ride a client write either: the native REST create/PATCH/comments
routes, the pipeline-board create/upsert/patch routes, and the board tools'
`create_issue` drop the class at the door. The tools' funnel is
`boardops.create_issue`, one chokepoint all five tool transports cross (stdio
`__mcp-board`, HTTP `/api/v1/mcp/board`, claw in-process, delegate MCP, the
operator MCP), so the filter lands once for them all. The store does NOT drop
this class — the webhook lane's own stamp (`ensureBoardCard`) writes through
the same `Create`, so the funnel cannot tell a stamp from client input; the
doors filter, not the store, and a dropped key shows in the write's answer,
which is the card as stored. The operator stamps by hand through the CLI door,
which keeps the class:
`iterion issue create --bot-arg __iterion_project_path=acme/widgets` cards a
run the operator launches without a webhook.

The SPA's Board view (`/board` in the studio) is a thin React shell on
top of the REST surface. The table below covers the issue/board CRUD;
the label manager and the board-schema editor add
`GET /labels`, `POST /labels/rename`, `POST /labels/merge`,
`DELETE /labels/{label}`, and the `/board/states*`, `/board/fields*`
and `/board/views*` routes.

## Pipeline board (the second board)

The Studio also exposes a single global `/pipelines` board. This is a
different product surface — a **control center** for watching and unblocking
many pipelines at once — not a saved filter and not a replacement for `/board`:

- `/board` remains the editable, shared dispatcher backlog;
- `/pipelines` is one global projection of every **root** pipeline, across all
  bots;
- it has four fixed lanes — `Opened`, `In progress`, `Needs attention`,
  `Closed` (IDs `opened`, `in_progress`, `needs_attention`, `closed`; the IDs
  are the wire contract). `Needs attention` renders as its own card board to
  the RIGHT of `In progress`, and is hidden entirely when empty;
- each card is one root pipeline; its descendant runs are **folded into the
  root card** (aggregate node progress + a list of pending human reviews), not
  shown as separate cards;
- a tree blocked on `paused_waiting_human` shows a **Blocked — human review**
  tag on the card; the structured answer form lives in the card's details
  sidebar (click the card) and resumes the exact paused run — when several
  reviews are pending across the tree the sidebar steps through them one at a
  time.

Lane semantics — the board is **task-centric**:
- `Opened` = every not-yet-running ticket (pairs with `Closed`). A per-card
  **Ready** badge marks the ones cleared to leave Opened for In progress (a
  staged task, or a run already queued for a slot); tickets with open hard
  deps show **Blocked by N** / **Waiting on deps**; the rest show **Not
  ready**. The card's **Mark ready** / **Unmark ready** buttons flip that
  state; Mark ready with open blockers parks the ticket in `waiting_deps`
  (or 409 on boards without that state). A not-ready ticket also offers
  **Delete** (confirmed, and refused server-side while any run in the tree is
  active). The launch loop starts ready tickets **highest priority first**
  **and only when every hard blocker is `done`** — same `native.CanLaunch`
  rule as the dispatcher. A header control filters the lane by **All /
  Ready / Not ready**;
- `In progress` = running or awaiting a human review (progress bar + Blocked
  tag). A running card offers **Pause** (soft operator pause — the engine
  checkpoints at the next safe boundary; **Resume** appears while paused); a
  ticket-backed card offers **Reset** (cancels the run tree, then restages the
  ticket to Ready for a fresh start); a ticket-less card offers **Stop** (plain
  cancel → the run lands in Closed as failed);
- `Needs attention` = pipelines that **died mid-flight** (`failed` /
  `failed_resumable`) and want a human. Deliberately NOT Closed: closed means
  "this reached its end", and a crash did not. A card here shows the error,
  and — crucially — **holds one concurrency slot open** so the operator's fix
  restarts into it instead of queueing behind whatever grabbed it. Nothing
  runs against a held slot: no goroutine, no LLM budget. The card offers
  **Retry** (primary — restages to Ready), **Retry from zero** (menu),
  **Resume from checkpoint** (menu, only for `failed_resumable`), **Reset**,
  and **Close**. A run the operator
  **cancelled** is a decision rather than an anomaly and goes to Closed
  without reserving — otherwise Stop would punish the operator who pressed
  it, and Close would retain the very slot it exists to release. Failures
  iterion caused *itself* (a drain at shutdown, the boot orphan sweep) show
  here but do not reserve, or every restart would hold every slot. A
  **dispatcher give-up** also lands here even though its ticket reads
  terminal — see below;
- `Closed` = every pipeline that reached an end: finished, or stopped by the
  operator. A per-card **Success** / **Stopped** badge distinguishes the
  outcome; a successful card's output shows in the details sidebar, a stopped
  one shows the **reason** and (ticket-backed) offers **Retry** (restages to
  Ready), **Retry from zero** + Edit. A header control filters the lane by
  **All / Success / Stopped**.

**The same run actions on `/board`.** The `/board`
[task panel](#task-panel) offers *Pause*, *Resume*, *Retry*, *Retry from
zero*, *Resume from checkpoint*, *Reset* and *Close* from the very rules and
confirmation texts of these cards — one home for both boards, so a change to a
rule changes both. It does not compute a lane of its own: it reads one card
and the current run id from
[`GET /api/v1/pipeline-board/tasks/{id}`](features/board-panel-run-actions/contracts/task-card.md),
built by the same projection, also for a card with no `bot` (which gets no
*Reset* and no *Retry from zero*). Every other card action stays on
`/pipelines`. The set per lane and status:
[the run actions](features/board-panel-run-actions/screens/run-actions.md).

**A dispatcher give-up is not a filing.** When `iterion dispatch` exhausts
`agent.max_attempts` on a ticket it files it into `agent.failed_state`
(default `blocked`) by itself — the *same* terminal state the board's Close
writes. A terminal ticket otherwise means "a human already filed this", so
before the give-up stamp the projection could not tell the two apart and put
the card in **Closed**: the one class of failure the Needs-attention lane
exists for — a pipeline that died and wants a human — was the one it never
showed, because a deterministic failure (a fail-closed bot demanding a rewind)
burns the whole retry budget on every run.

The dispatcher therefore **stamps** the give-up on the ticket
(`Issue.gave_up`: the run, the state it wrote, the attempt count, an
`issue_gave_up` event), and the projection routes a terminal ticket carrying a
*current* stamp to `needs_attention`, badged **Gave up**.

The stamp expires by itself, and permanently: it names the run and the state,
the store **drops it on any write in a different state** (one hook on each
store's write path, so no future state writer has to remember), and a stamp
naming another run never describes the card. That permanence is load-bearing —
a dispatcher retry resumes the *same* run id, so a stamp that merely looked
stale would come back to life the moment a human filed the ticket back into
that state, and the board would re-file an operator's own decision as an
unattended give-up.

The one case no write hook can catch is filing a ticket into the state it is
**already** in — the give-up's target and every close target are the same
state. So the three closes clear the stamp explicitly: the pipeline board's
**Close** (the same route from `/pipelines` and the `/board` task panel),
`iterion issue close`, and the board tool `close_issue`. That is what makes
closing the acknowledgement the give-up never got.

A given-up card renders in the lane but **reserves no slot**: it is terminal,
nothing will relaunch it until the operator acts, and holding capacity for it
would leak a slot with no bound.

**Getting back to a fresh run.** A ticket's `last_run_id` pointer is what the
dispatcher resumes on the next dispatch (`resolveRunID` → `resumableRunID`),
so a run that died in a way resuming cannot fix keeps being resumed — and
plain **Retry** does not change that: it only restages the ticket, and
whoever claims it decides what "retry" meant (the studio's admission loop
mints a fresh run; a live `iterion dispatch` resumes the dead one).

Two surfaces drop the pointer, and both keep the run *history*
(`Issue.runs`) — those runs happened, and their consoles are the evidence:

- **Retry from zero** — ⋯ on the `/pipelines` card, or a button in the
  `/board` [task panel](#task-panel) (`POST
  /api/v1/pipeline-board/tasks/{id}/reset` with `{"fresh": true}`) — the
  board answer, offered wherever Retry is once the run has settled, to a card
  with a `bot`. It
  cancels the tree, drops the pointer, then restages, so both launch
  authorities can only mint a new run. It then releases a claim the card
  still holds (a run that paused on a human node leaves one), which a
  claimed card would otherwise hide from the dispatcher. Plain Retry leaves
  it: the dispatcher's settled-claim sweep frees it once the lease has run
  out, at most 15 minutes after the last heartbeat.
- `iterion issue update <id> --clear-last-run` — the CLI equivalent, for a
  ticket you are already driving from a terminal.

Both **refuse while a run is still going**, and for the same reason: the
pointer is also the sibling guard, so dropping it beside a live run lets a
second one start on the same ticket. `fresh` refuses *before* its cancel
sweep — nothing is cancelled, nothing is restaged, and the 409 names the run
— which keeps it out of the window Reset's pin exists to close (Reset pins a
still-dying run as the current attempt precisely so the relaunch waits for
it). `fresh` reads the whole run **tree**; `--clear-last-run` reads the
pointer run only.

**Closing a pipeline.** `Close` (⋯ menu, every non-terminal lane) cancels
everything still alive under the card and files the ticket as **abandoned**
(`blocked`), never `done`. That is a correctness choice, not wording:
`native.BlockerSatisfied` counts only `done`, so closing a broken pipeline as
done would release every ticket parked behind it into work whose input was
never produced. The confirm dialog names the dependents that will stay
waiting. Close is also the **release valve** for a held slot — without it a
failure the operator does not intend to fix would hold capacity forever.
Close is ticket-scoped only: a run-only card has no state to file, reserves
nothing, and is already projected into Closed — use **Stop** for those.

**Slot reservation.** The reserved count is *derived* from (ticket state ×
run status) on demand — no persisted field, nothing to rebuild after a
restart — and is enforced inside the run service's concurrency queue rather
than in the studio's admission loop. That placement matters: `slotFreed`
runs in the dying run's own goroutine and immediately wakes the FIFO drain,
so a gate sitting only upstream would hand the freed slot to a waiter
microseconds before any 2s admission tick could notice the reservation, and
it would miss the five other launch paths (Launch modal, triggers, two
webhook paths, board dispatch) that know nothing about a board. A relaunch
of the holding ticket **consumes** its own reservation instead of being
refused by it. The studio's concurrency chip reads
`N running · M needs attention · max K`, and the queue banner says so
explicitly when held slots are what stopped admission.

**Hard dependencies (blockers).** Ticket-to-ticket DAG (roots only — not
sub-bot runs). Satisfied only when the blocker issue is in state `done`
(not merely terminal). Optional extra gate: set
`bot_args.require_blocker_labels` (e.g. `accepted`) so a done blocker still
blocks until it carries those labels (artefact acceptance without a second
state machine). Projection fields on each card: `blockers` (enriched
`{id,title,state,bot,satisfied,missing_labels?}`), `open_blocker_count`,
`launch_blocked_reason`, `blocking` (reverse index, computed on read).
When the last blocker reaches `done` (and labels if required), dependents
in `waiting_deps` auto-promote to `backlog` (or `ready` if
`bot_args.auto_ready` is truthy) and emit `issue_unblocked`. Both the file
store and the cloud (Mongo) store emit `issue_unblocked`
(`{from, to, closed_blocker}`) together with an `issue_state_changed` carrying
`reason: unblocked`; the file store writes them in that order, the cloud store
writes the state change first. A reader of the log must accept either order.
Full contract: [ADR-076](adr/076-pipeline-hard-blockers-and-waiting-deps.md).

### Ticket contract (`bot_args`)

Iterion stays game-agnostic. Cross-bot multi-pipeline tickets share a small
**well-known key vocabulary** (constants in
`pkg/dispatcher/native/ticket_contract.go`). Bots own the immutable request
JSON on disk; the board only routes execution.

| Key | Role |
|-----|------|
| `input_path` | Path to the immutable request file (primary). Upsert key with `bot`. |
| `revision_id` / `request_hash` | Immutability / cache identity |
| `asset_id` / `feature_id` / `family_id` | Correlation / bulk filters |
| `pipeline_kind` | `mesh` \| `humanoid` \| `feature` \| custom — UI filter |
| `produces` / `consumes` | Serialized artefact / dependency lists (JSON strings) |
| `doc_refs` | Optional design refs |
| `auto_ready` | Truthy → auto Ready when unblocked (else backlog) |
| `require_blocker_labels` | Comma-separated labels required on every hard blocker |
| `spawned_from` | Planner ticket id that published this card (synced with `Issue.ParentID`) |
| `role` | Optional `planner` \| `producer` hint for UI grouping |

**Planner provenance.** Distinct from hard `blockers` (scheduling): a planner
ticket can spawn child tickets via `board.create` / `POST …/tasks`. When the
creating run is sourced from a ticket, `parent_id` / `spawned_from` is
auto-stamped. The `/pipelines` projection exposes `parent_issue_id`,
`children[]`, and `children_summary` so Inventory can group children under a
collapsible plan card.

The `/pipelines` drawer surfaces these under **Ticket contract** before the
generic inputs list.

**Upsert.** Planners re-run without flooding the board: `POST …/tasks` with
`upsert: true` and `bot_args.input_path` updates the existing card matching
`(bot, input_path)` (title / blockers / bot_args). A `parent_id` (or `spawned_from`) in the request
is applied to the matched card like on create (`Issue.ParentID` plus the
`spawned_from` stamp); a re-run that names no parent keeps the stored one.
Does **not** reset state when the ticket is already `in_progress` / `done` /
`awaiting_input`.

**Multi-engine access.** Board mutations do not require Claude-specific MCP
tools. The canonical fallbacks work across Claude Code, claw, pi, Kimi, Grok,
Codex, and scripts:

1. **REST** — `/api/v1/pipeline-board/*` and `/api/v1/native/issues/*` (this page);
2. **CLI** — `iterion issue create|list|show|update|move … --blocker … --bot … --bot-arg key=value`;
3. **HTTP MCP** — `/api/v1/mcp/board` (ephemeral run token) for sandboxed agents.

Ticket movement is **button-driven** — there is no drag & drop. The studio's
launch loop starts ready tickets when a concurrency slot frees (no
`iterion dispatch` needed). Run cards (In progress / Closed without a
ticket) are positioned by run state and cannot be moved. Per-lane filters are
client-side and compose on top of the global search / bot / label /
`pipeline_kind` / `family_id` / “Waiting on deps” bar.

The aggregate read API is intentionally server-side, so the browser does not
perform an N+1 traversal over issues, checkpoints and child runs:

| Endpoint | Method | Purpose |
|----------|--------|---------|
| `/api/v1/pipeline-board` | GET | Global projection: 4 fixed lanes (Opened, In progress, Needs attention, Closed) + one folded card per root pipeline (progress, pending reviews, deps, contract args, output, concurrency). Optional `?since=<duration\|RFC3339>` prunes CLOSED cards last changed before the cutoff (live pipelines are never pruned) so a long-lived store escapes the ≤500-card truncation banner; the prune is reported via `hidden_closed_count` / `hidden_closed_before` |
| `/api/v1/pipeline-board/tasks` | POST | Create a ticket; `bot` required; optional `blockers`, `upsert`; `{start:true}` → ready when deps OK else `waiting_deps` |
| `/api/v1/pipeline-board/tasks/{id}` | GET | One card for the `/board` task panel: `{card, current_run_id}`; read-only ([contract](features/board-panel-run-actions/contracts/task-card.md)) |
| `/api/v1/pipeline-board/tasks/{id}/ready` | POST | `{ready}` stages Ready when hard deps are done, else parks in `waiting_deps` (or 409); unstage → backlog |
| `/api/v1/pipeline-board/tasks/{id}` | PATCH | Edit a not-yet-run ticket (title, body, labels, priority, bot, bot_args, blockers) |
| `/api/v1/pipeline-board/tasks/{id}` | DELETE | Delete a ticket (issue only, never a run); 409 while any run in its tree is active |
| `/api/v1/pipeline-board/tasks/{id}/reset` | POST | Cancel every active run in the ticket's tree, then restage it to Ready. Optional body `{"fresh": true}` (*Retry from zero*: ⋯ on `/pipelines`, a button in the `/board` task panel) also drops `last_run_id` before restaging, so no launch authority can resume the discarded run, and releases a claim the card still holds so the dispatcher can take it; refused with 409 — before the sweep, nothing touched — while any run in the tree is non-terminal |
| `/api/v1/pipeline-board/tasks/{id}/close` | POST | Cancel the ticket's tree and file it terminal (`blocked`, never `done`); also clears a dispatcher give-up stamp — Close is the acknowledgement |
| `/api/v1/pipeline-board/tasks/{id}/dependency-graph` | GET | Limited-depth hard-dep graph (also `GET /api/v1/native/issues/{id}/dependency-graph`) |
| `/api/v1/pipeline-board/bulk/ready` | POST | `{ids?\|family_id?\|pipeline_kind?}` stage many tickets Ready (skip open blockers by default) |
| `/api/v1/pipeline-board/bulk/recompute-deps` | POST | Re-promote `waiting_deps` tickets whose blockers are now satisfied |

**Local concurrency cap.** `iterion studio` caps concurrent **root** pipelines
at `--max-concurrent-pipelines` (default 3 on `iterion studio`, the desktop app
and `iterion server`; also `ITERION_MAX_CONCURRENT_PIPELINES`). Ready tickets and direct launches beyond
the cap wait until a slot frees; a paused-for-review pipeline frees its slot so
reviews never starve the queue. `0` disables the cap. Local (in-process) only;
cloud admission stays on the NATS queue + org/team gates. The launch loop
stands down while the project has a saved dispatcher config (started, paused,
stopped or errored): a configured dispatcher owns the board, and Stop means
nothing is launched from it. Only a project with no dispatcher config uses the
loop (or the explicit "Launch now"). A board launch requires a git worktree:
in a non-git folder, or a repository with no commits, it fails at setup instead
of running in place in the project folder, and its run is labelled with the
source `pipeline_board`. See
[ADR-202](adr/202-the-studio-board-loop-yields-to-a-configured-dispatcher.md).

Task ingestion reuses native issues in this slice. A task appears before launch
only when its `Issue.Bot` names a bot; once a run exists, manual/API/scheduled
runs associated with that bot also appear even if no native issue references
them. See [ADR-074](adr/074-dedicated-pipeline-board-projection.md) for the
boundary, trade-offs and follow-ups.

## Use cases beyond the dispatcher

Even without `iterion dispatch` running, the native tracker is useful
as a local kanban for:

- **Pre-flight backlog grooming.** Curate issues before flipping the
  switch on the dispatcher.
- **Per-project task lists.** The store lives under the same
  `<store-dir>` as your runs, so issues travel with the project.
- **Lightweight personal queue.** Replace a sticky-note `TODO.md`
  with something that survives reflows, accepts custom fields, and
  speaks JSON.

## Feeding the first column (the canonical ingest contract)

The board's leftmost column is the single, canonical entry point for new
work — whatever puts a card there (CI, an API caller, another pipeline, or
an operator clicking "add") uses the **same** contract:

- **`POST /api/v1/native/issues` with no `state`.** `Store.Create` defaults
  an empty `state` to the board's first column
  ([store.go](../pkg/dispatcher/native/store.go) — `in.State = States[0].Name`),
  so an ingester never needs to know the column's name. The body may carry
  `bot` / `bot_args` to pin the pipeline that will run the card (parity across
  REST, the MCP `create_issue` boardop, and claw's
  `mcp.iterion_board.create_issue` exposure).
  Authenticate a machine caller with a `iap_` PAT (see *Programmatic access*).
- **CI / external API (6a).** A CI job POSTs a finding straight onto the
  first column — no dispatcher required.
- **A pipeline feeding the board (6b).** A run-completion `run.finished`
  trigger event chains a downstream launch (`serviceLauncher` /
  `NativeBoardEffect`) that can create the next card.
- **Forge import (6a, self-hosted).** `syncForgeIssuesToBoard`
  ([board_forge.go](../pkg/server/board_forge.go)) is the store-agnostic core
  that mirrors a repo's forge issues into a native board — one-way, forge is
  the source of truth, cards land in the first column on create and refresh in
  place on update (see ADR-071). The self-hosted entry point is
  **`iterion issue import`**, which builds the forge client for you and drives
  that same core against a local board:

  ```sh
  # github.com (base URL defaults to the github.com API):
  GH_TOKEN=ghp_… iterion issue import \
    --forge github --repo owner/name --token-env GH_TOKEN

  # a self-hosted forgejo/gitlab (base URL is required):
  FORGE_TOKEN=… iterion issue import \
    --forge forgejo --repo owner/name \
    --base-url https://forge.example.com --token-env FORGE_TOKEN \
    --since 2026-07-01T00:00:00Z   # optional; empty = full re-sync
  ```

  The token is read **only** from the named env var (`--token-env`), never a
  flag value. Pull requests are skipped; open issues land in the first column,
  closed ones in the terminal column. The import is **idempotent** — re-running
  upserts existing cards (keyed by a deterministic `native:<uuid>` derived from
  `provider:repo#number`) instead of duplicating them, so it doubles as an
  incremental `--since` sync. The command prints `synced` / `created` /
  `updated` counts (`--json` for machine output) — `synced` is the ISSUES of
  the window it mirrored, the pull requests that endpoint also serves being
  skipped, and the other two are the cards it had to write. The exported
  Go wrapper is `server.ImportForgeIssues`, which keeps the forge-client
  provider switch in one place.
- **WEEEK import (opt-in, off by default).** With a WEEEK binding enabled
  ([ADR-203](adr/203-weeek-board-sync.md)), each pass of the sync creates a
  card for every open WEEEK task of the bound project that has none, whose
  column name matches an **import rule** ("column name → state"; the first
  matching row of the list wins when a task sits on several boards, names are
  compared without case and edge spaces) and that passes the **assignee
  filter** (with the filter on, at least one assignee must be a chosen member;
  checked only at creation), in the state of that rule. A task in a column with
  no rule gets no card; an empty rule list creates none and the linked cards
  keep syncing. If the state of the winning rule is not on the board, nothing
  is created for it and the pass is not an error. Completed and deleted tasks
  are not imported. The card id
  is **computed**, not issued: `native:` plus the UUID v5 of
  `weeek:<binding key>:<task id>` in a fixed namespace
  (`reconcile.CardID`; a stored data format, never to change; the board is not
  part of it, so a task moved to another board of the project keeps its one
  card), so the primary key of both stores refuses a second card for a task
  and a repeated pass writes nothing. The card is created in one write
  together with its labels, its copied comments and its `board_link` (`kind`
  `weeek`, the task's own board, the task, the agreed `state`/`column_id`
  equal to what was observed, the label base and the comment pairs, so nothing
  moves afterwards).
  A card that carries a computed id but no link has its link restored from the
  values seen now — no duplicate, nothing written to WEEEK. The title and
  description are copied once; labels are set only for the tags of the
  binding's tag map, and the sync itself sets **no trust label**
  (`triage:auto` / `needs:approval`) — WEEEK has no author classification for
  the forge gate, and a card in `ready` without a bot stays plain board
  content until an operator labels it (a trust label reaches a card only if
  the operator wrote it into the tag map). Subtasks are ordinary separate cards,
  but each one is also added to the `blockers` of the card of its parent task
  (the last step of the import, after the cards exist): the parent is not
  admitted by `CanLaunch` until every subtask card is `done`. The sync only
  **appends** to the list — it re-reads it fresh, never removes or reorders an
  entry, and does not set `parent_id` — so the blockers of the integration and
  the ones an operator adds by hand **coexist** in one list. A link is placed
  once (the `blocker_placed` flag on the subtask's link): a blocker the
  operator removes does not come back. A link that would close a cycle
  (`ValidateBlockers`) is skipped and counted in the `blocker_skips` readout
  of the binding's last pass. The parent's state is never changed by the link;
  parking it in `waiting_deps` and moving it back stays the board's own rule.

An operator is not limited to that column: on the ungrouped studio board each
column's **Column options** menu has **New issue here…**, which opens the New
issue dialog with that column preselected and sends it as `state`. A create
without `state` still lands in the first column.

## Programmatic access

The Go package is exported:

```go
import "github.com/arketov/iterion/pkg/dispatcher/native"

s, err := native.NewStore(storeDir + "/dispatcher")
if err != nil { return err }

iss, err := s.Create(native.Issue{Title: "do a thing", State: "ready"})
list, err := s.List(native.ListFilter{States: []string{"ready"}})
_, err = s.SetState(iss.ID, "in_progress")
tok, err := s.Claim(iss.ID, "worker-1") // returns a fenced ClaimToken + lease
err = s.RenewClaim(iss.ID, tok)         // heartbeat the lease while working
err = s.ReleaseOwned(iss.ID, tok)       // fenced release
```

`Claim` stamps a **lease** (`claim_lease_until`) and a fencing
`claim_epoch`, returning the `tracker.ClaimToken` every owner-scoped
write (`SetStateOwned` / `SetLastRunOwned` / `SetAwaitingInputOwned` /
`SetGaveUpOwned` / `ReleaseOwned` / `RenewClaim`) must present — a
compare-and-set on `(claim, claim_epoch)`, so a worker whose claim was
stolen finds its late writes refused (`tracker.ErrClaimConflict`). The
tokenless `Release` and `SetState` remain for callers acting on
**unclaimed** cards. The claim watchdog (ADR-096) reclaims expired leases
by transfer; see the dispatcher doc's *Claim lease + watchdog* section.

Terminal board states are **sinks**: `SetState` refuses to leave one
(`tracker.ErrTerminalStateExit`, which wraps `ErrTransitionRejected`).
`Reopen(id, toState)` is the one sanctioned exit (operator surfaces);
`SetStateFrom(id, from, to)` is the CAS move for automated writers.

A terminal state therefore stays a sink for every automated writer, and
`Reopen` stays the only way out. An external board — GitHub Projects or
WEEEK — does not get a second door: when a person moves the external item out
of a *parking* state (a terminal state other than `done`, `blocked` by default)
into a working one, the sync relays that gesture as a `Reopen`, and only then.
The relay is deliberately narrow. It happens only when the card itself has not
moved since the last pass (and, for WEEEK, only while the task is not marked
completed, whatever the close-on-completed switch says); if the card moved
too, or the machine parked it, the card stays parked and the refusal is kept on
the card (`board_link.conflict` for WEEEK). The completion
column is never reopened from an external board: a move out of `done` is
refused, the external item is put back to the column the card's state maps to
(when the map has a row for it), and the operator reopens the card in
iterion.

An automated writer that mirrors an external board needs the move to check
the source state *and* say why, so the contract also has
`SetStateFromReason(id, from, to, reason)` (both stores; an empty reason is
exactly `SetStateFrom`). It is one write that: lands only if the card is
still in `from` (otherwise `changed=false` — nothing written, no event, the
card returned as it stands, so an operator's move wins over a stale fact);
refuses a terminal `from` toward a working state with
`tracker.ErrTerminalStateExit` whatever the card reads (the sink guard has no
exemption for automation; terminal-to-terminal stays an ordinary refiling);
stamps `reason` as the card's `state_reason` and on the event — a plain string
the store never interprets, one of the descriptive reasons above; and, for a
move into `done`, runs the same cascade as any close (the card's blockers are
satisfied and dependents parked in `waiting_deps` are promoted with the
`unblocked` reason). Leaving a terminal state stays the operator's `Reopen`,
which carries no reason and does not check the source state.

To plug it into the dispatcher's `Tracker` interface:

```go
adapter := native.NewAdapter(s) // satisfies tracker.Tracker
```

## Limitations (v1)

- **No bi-directional sync with GitHub / Forgejo.** A single
  dispatcher instance picks one tracker. Mirroring is on the v2
  roadmap.
- **No persistent retry queue.** Restart loses in-flight backoff
  timers; the next tick re-discovers candidates via the tracker.
- **Migration on board.json changes is manual.** Renaming a state
  leaves existing issues in the old name, surfaced as "Unmapped" in
  the SPA. v2 will support an explicit migration step.
- **Field validation is closed-world.** Add a new `Field` to the
  board before writing any issue that references it.
