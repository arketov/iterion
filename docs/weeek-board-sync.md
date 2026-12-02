# WEEEK board ↔ native board sync

Making one board of a **WEEEK** workspace (where people plan and close work) and
iterion's **native board** (the surface bots dispatch from) the same tickets.

Decision record: [ADR-183](adr/183-weeek-board-sync.md). It is the same idea as
the [GitHub project board sync](github-board-sync.md) — a neighbour with its
own code, its own binding and its own record, joined to it only through the
native board. Where the two differ, this page says so.

The sync is **optional and off by default**. Nothing in an existing install
changes until an operator creates a binding and enables it; an iterion with no
binding never calls WEEEK.

---

## 1. What syncs, and which way

| | direction | what happens |
|---|---|---|
| **Status** — the column of a task, the state of a card | **both ways** | along a map "native state ↔ WEEEK column" that the operator writes |
| An **open task** with no card | WEEEK → card | one card is created, in the *entry state* the operator chose |
| A **subtask** | WEEEK → card | an ordinary card; the **parent** card is blocked until the subtask cards are done |
| A task **completed in WEEEK** before its card was taken into work | WEEEK → card | the card is force-closed (`done`), reason `weeek_completed` |
| Title, description | WEEEK → card, **at creation only** | after that the two texts live their own lives |
| Labels, assignees, comments, deadlines, anything else | — | nothing: a created card has no labels, no trust stamp and no mark of its source |

What it deliberately does **not** do, each of which will look like a bug until
you know it is a decision:

1. **It never deletes a card.** A task deleted in WEEEK, or one that vanished
   from the list, is skipped: its card stays and nothing is written. A completed
   task that has no card gets none (it is not "open").
2. **It never reopens a card out of `done`.** Leaving a terminal column is an
   operator gesture in iterion ([native-tracker.md](native-tracker.md)); a task
   moved out of *Done* in WEEEK is put back in the card's column on a later pass
   and the refusal is recorded on the card
   ([Conflicts](#6-conflicts-forced-done-and-leaving-done-and-blocked)).
3. **Unmapped states and columns are inert.** A card in a state the map has no
   row for, or a task in a column it has no row for, is left alone in both
   directions.
4. **No webhooks.** WEEEK is polled; a change reaches the other side at the next
   pass ([How fast](#5-how-fast-a-move-arrives)).
5. **One binding per team** (the local studio is the team `local`). A second one
   is refused (`409 binding_exists`), not queued.

The map is injective by hand: a state appears in one row, a column in one row;
nothing is pre-filled and nothing is matched by column name.

---

## 2. Rights and the token

WEEEK is reached with a **token the operator saves once**. It has three
consequences you should know before you save it:

- **WEEEK writes run as the token's creator**, with that person's permissions.
  Boards and projects the creator cannot see are not visible to the sync. The
  studio and the CLI say so beside the token field every time it is shown: *"Write
  operations in WEEEK are performed on behalf of the token's creator and with their
  permissions. …"*. Use a token of someone who may edit tasks on the board — a
  token that can only read ends in a suspension "WEEEK did not accept the write"
  ([Suspension](#8-suspension-and-degradation)).
- **The token is stored sealed.** It is a team secret named `weeek:token` (id
  `weeek-token:<team>`; locally `weeek-token:local` in the project's secret file),
  sealed with the same key as every other secret and bound to its own record.
  Nothing returns it: the API says only *that* one is set — no tail, no
  fingerprint, no time, no workspace name. It is never written to a log, an event,
  an error text, the error tracker, `.iterion/` in clear or the browser's storage.
  It leaves the process only as the `Authorization` header of a request to the
  WEEEK API host it was saved for; a redirect to another host is not followed.
- **The record shows in the team's secret list** as the row `weeek:token`, so a
  team admin can see that it exists and delete it there. It is not meant to be
  bound to a bot: nothing in the integration passes it to a run, and the general
  routes refuse to create a secret with a colon in its name.

**Replacing a token** is the same action as entering one: enter the new value
(studio, `iterion weeek token set`, `PUT …/token`). The old token stays until
the new one has been checked against WEEEK, so a typo changes nothing. If the
binding was suspended because WEEEK refused the old token, saving the new one
resumes it.

**Rights.** In the cloud a team *member* sees the state; a team *admin or owner*
enters or removes the token, changes the settings and turns the sync on or off.
In a local studio there are no roles — every request that reaches the loopback
server holds every right — and changing requests must pass the studio's
`Origin` check (a request from another site is refused).

**Removing the token** without a binding is allowed (`DELETE` applies to
whichever of the two exists). Removing the binding removes the token first.

---

## 3. Setup

The scenario is the same in the studio, in the CLI and over REST: **token →
project → board → map → enable**.

### In the studio

Open **Board → Manage → WEEEK sync…** (the page is `/board/weeek`; it has no
sidebar entry). The blocks are locked until a token is saved.

1. **Token.** Type it into the password field and save: it is checked against
   WEEEK, then saved sealed, and the field empties. A refused value says why
   without repeating it (not accepted, no access, WEEEK unavailable, rate limit).
2. **Project and board.** The lists load right after the token is accepted (or by
   "Load projects"). Choosing a project loads its boards; a board loads its
   columns.
3. **Column map**, **entry state** and **interval** — see
   [section 4](#4-the-map-the-entry-state-the-interval-and-the-first-import).
4. **Create binding.** The binding is created **off**.
5. **Enable sync.** The first enable asks for confirmation: the first pass
   creates a card for **every open task** of the board
   ([the first import](#the-first-import)).

The page reads the binding's state every 15 s (never faster than every 10 s,
paused while the tab is hidden, backing off after failures) and never reads WEEEK
by itself: the lists load only when you ask. What you type is kept over the saved
settings, so a poll never erases it; if the settings change elsewhere while you
edit, a warning stands above the form and the last save wins.

### In the CLI

Against a server (a cloud team or a running studio):

```sh
printf '%s' "$WEEEK_TOKEN" | iterion remote weeek token set   # checked, then saved sealed
iterion remote weeek projects
iterion remote weeek boards --project 101
iterion remote weeek columns --board 202                      # ids and names
iterion remote weeek bind --project 101 --board 202 \
  --map backlog=301 --map ready=302 --map in_progress=303 --map done=304
iterion remote weeek enable
iterion remote weeek show --check || echo "needs attention: $?"
```

`iterion weeek …` runs the same commands over the project's own stores with no
server (`--store-dir`, binding key `local`). The token is never an argument: it
comes from the hidden prompt, from the standard input, or from `--from-env VAR`.
`show --check` exits `3` for a binding that is suspended, in pass error or
degraded. Flags, output and exit codes:
[cloud-cli.md](cloud-cli.md#bind-the-team-to-a-weeek-board),
[cli-reference.md](cli-reference.md#iterion-weeek).

### Over REST

Ten routes under `/api/teams/{id}/weeek-binding` (`{id}` is `local` in a local
studio), the same in both modes — **R1** state, **R2** token, **R3–R5** the
lists of projects, boards and columns, **R6** create, **R7** replace the
settings, **R8** enable (and resume), **R9** disable, **R10** delete. Bodies,
errors and the state document: [cloud-rest-api.md](cloud-rest-api.md#weeek-board-binding).
There is no route that reads the token, and none that takes the WEEEK API
address: that is the process's configuration only
([environment-variables.md](environment-variables.md)).

---

## 4. The map, the entry state, the interval and the first import

**The map** is a list of rows, each a native **state** and a WEEEK **column id**.
Two rows may not share a state or a column; a row with one side missing is
incomplete; an empty map is valid (the sync then imports cards and force-closes
completed tasks but moves nothing). The row whose state is `done` is the
**completion column**: moving a card to `done` also sets the task's *completed*
flag, and a task completed in WEEEK closes the card even if `done` has no column.
Changing the board clears every row's column — the map of the previous board is
never carried over silently, and never matched by name.

**The entry state** is the state of a card created from a task (default
`inbox`). It must exist on the native board; if it does not, no card is created
until you choose another ("degraded entry state", [below](#8-suspension-and-degradation)).

**The interval** is how often the binding is passed: 1, 2 (default), 5, 15, 30 or
60 minutes in the studio; over REST and the CLI any whole number of seconds from
**60** to 315360000. A value below 60 is refused (`interval_too_short`), never
clamped, and `0` does not mean "off" — to stop the sync, disable it. A saved value
outside the studio's list stays as it is.

### The first import

Enabling a binding for the first time makes the first pass create **one card
for every open task of the board**, in the entry state, with a computed
identifier so that a repeat can never duplicate a card. Subtasks become cards too
(parents first). The studio asks before it does this, on first enable and when a
save changes the project or the board; the CLI and REST do not ask — a script
that enables a binding has decided. A board of 1000 tasks costs about 13
requests to WEEEK and the time to create the cards (design bound: well under two
minutes at 200 ms a request). Re-enabling later asks nothing: only tasks that are
new since then get cards.

Changing the project or the board does not delete anything: the cards of the old
board and their links stay, **inert**, and come back to life if you return to
that board — without duplicates.

---

## 5. How fast a move arrives

There is no fast path: a move reaches the other side at the **next pass of the
binding**, no later than *one interval + the period of the tick + the time of the
pass*.

- **The tick** is 10 s with a ±20 % spread, in the server's one worker. A pass
  starts on the first tick after the binding is due.
- **One replica passes a binding at a time.** In the cloud the passes are elected
  per binding: a replica claims the binding by a conditional update that moves a
  watermark and takes a **5-minute lease**; the pass has its own deadline of four
  minutes and hands the lease back at its end. A replica that dies mid-pass
  frees the binding when the lease expires.
- **A pass that fails pauses the binding.** After an error that cost at least one
  request to WEEEK the binding is not taken again before a pause of
  `interval × 2^(n−1)` for the *n*-th failed pass in a row, capped at 30 minutes
  (`ITERION_WEEEK_RETRY_MAX_PAUSE_SECONDS`) — and never earlier than the wait hint
  WEEEK gave in `Retry-After`. A successful pass erases the pause.
- **Disable, then enable** is "reconcile now". Disabling erases the suspension,
  the failure series and the pause (the last pass, the last error and the
  degradation stay as history); enabling again — or resuming a suspended binding —
  makes it due at once, and that pass recomputes the truth from both sides under
  the ordinary rules. Enabling a binding that is already enabled changes nothing.

Between two iterion boards (GitHub and WEEEK) a move takes both passes, at worst
the sum of the two delays — see
[the GitHub page](github-board-sync.md#moves-between-a-github-board-and-a-weeek-board).

---

## 6. Conflicts, forced done, and leaving `done` and `blocked`

Every pass compares, for each linked card, what the card and the task say now
with the values the sync **last agreed** (kept in the link on the card). A side
that moved since is the one that shifts; a pass over an unchanged pair writes
nothing, to either side.

| card | task | result |
|---|---|---|
| unchanged | moved to another mapped column | the card follows (`weeek_moved`) |
| moved by a person or a run's verdict | unchanged | the task is moved to the card's column (and the *completed* flag is set or cleared); the write is **confirmed by a read** |
| both moved, to the same state | | nothing is written |
| both moved, to different states | | **the later move wins**; a tie, or a WEEEK time that cannot be read, goes to **WEEEK**; the card's time is the last change of its state, wherever it was made; WEEEK's is the task's "updated" time, read only in a conflict. Each resolution is logged at warning with both times |
| moved by **iterion itself** (a watchdog park, a rename of a column) | | accepted without writing to WEEEK: the roadmap follows people and run verdicts, never the machinery |

**Forced done.** A card that is **not in work** (`inbox`, `backlog`, `ready`,
`waiting_deps`) whose task is *completed* in WEEEK is closed: `done`, reason
`weeek_completed`, **nothing written to WEEEK**. Cards in `in_progress`,
`awaiting_input`, `review`, `blocked`, `done` and in any state you invented are
not touched by the rule. It does not depend on the map or on conflicts, and a
card an operator just reopened is not closed again before the task moves. It goes
through the board's ordinary closing path, so blockers are satisfied and
dependents promoted. The studio shows a counter **Force-closed**.

**Leaving `done`.** A task moved out of *Done* in WEEEK does **not** reopen the
card — the card stays `done` and the task is put back in the *Done* column on the
next pass, the refusal recorded on the card (`board_link.conflict`, a badge on the
card, a **Refused moves** counter and a banner on the sync page). A completion
flag cleared by hand on a done card is set again. Reopen the card in iterion
(`iterion remote issues transition <card-id> <state>`, or the studio move); the
next pass projects the reopening to WEEEK (the column mapped to the new state,
and the *completed* flag cleared).

**Leaving `blocked`.** A parked card is one its operator parked, and nothing
consumed that state, so a task moved out of *Blocked* is accepted as the explicit
reopen — but only when the *card* did not also move, the task is *not completed*,
and the move was not a machine's. Otherwise the card stays `blocked` and the
refusal says why: "the card is Blocked and the task is completed in WEEEK",
"both the card and the task moved since the last pass", or "the board refused to
reopen the card".

---

## 7. Subtasks and dependencies

A subtask is an **ordinary card**: it has no `ParentID` and does not nest under
its parent in the pipeline view. What links them is the parent's **blockers**: the
parent card is blocked until every subtask card is `done` (the dispatcher will
not launch a `ready` parent with a bot until then).

- The link is placed **once**, when the subtask's card is created, and **never
  rewritten**: a later change of the subtask's parent in WEEEK does not rebuild
  it, and a blocker an operator added by hand coexists with it.
- A subtask already completed in WEEEK before the first pass gets no card, so no
  blocker.
- A subtask whose parent chain **closes a cycle** (or points at itself) gets its
  card without the link, and the skip is **shown**: the sync page lists
  "Skipped «subtask blocks parent» links: N" with the first twenty tasks and the
  reason, and the state document carries them as `blocker_skips`. The link is
  tried again on the next pass and appears by itself when the cycle is gone.
- A subtask whose parent has no card yet waits: the link is placed in the first
  pass that has both cards.

---

## 8. Suspension and degradation

**A suspension stops the passes** when retrying is pointless without an operator:
WEEEK gave an explicit answer. It keeps its reason until an operator acts; there
is no automatic resume.

| reason | what happened | what to do |
|---|---|---|
| `token` | WEEEK answered 401 to a request of a pass | save a new token — that resumes the binding — or enable it again |
| `board_unavailable` | a *successful* answer no longer lists the project or the board | change the project or board, or enable again if access was restored |
| `write_unconfirmed` | WEEEK answered "success" to a write but the read-back did not show it, **three passes in a row** for the same write | check that the token's creator may edit tasks on this board, then enable again |

Resuming with the cause still there suspends again at the next pass; it shows in
the status. A 429, a 5xx, a network error, a timeout or a 403 is **not** a
suspension: it is an error of that pass (history: `last_error`,
`failure_streak`), a retry pause, and the binding stays enabled; the neighbouring
bindings keep passing. One or two unconfirmed writes in a row are errors too.

**Degradation is a level, not an event:** part of the map is broken and the rest
works. Every pass recomputes it from WEEEK's successful answers, so it clears by
itself when the cause is gone.

| degradation | effect | fix |
|---|---|---|
| a mapped **column** is not in WEEEK's full list of columns | that row is inert in both directions; the *completed* flag and everything not tied to the column keep working | edit the map; clears by itself if a column with the **same id** returns. Recreating a column in WEEEK gives it a new id — map it again |
| a mapped **state** is not on the native board | that row is inert | edit the map |
| the **entry state** is not on the native board | new cards are not created; everything else works | choose another entry state |

Disabling keeps all of it as history and keeps cards and links; the sync page
dims the last pass.

---

## 9. Rollout, a mixed fleet and rollback

**Updating** changes nothing in a running install: there is no data to migrate,
no format version is raised, and the binding collection (cloud) is created empty
with its index at server start — a second start is harmless, a failure to create
it stops the start like any other collection. Locally the binding file appears
at the first save (`<store-dir>/dispatcher/weeek-binding.json`, with its `.lock`).
The one change in an install with no binding is that the worker of the new build
reads the empty binding store once per tick: no request to WEEEK.

**A mixed fleet** (the cloud, during a rolling update): only a **new** replica
runs passes — an old one has no worker — and the conditional claim makes old
replicas harmless. The routes answer `404` **without** `error_code` on an old
replica ("no such API endpoint"); a client reads that as "this server has no
WEEEK integration", never as "no binding" (no binding is `200` with
`binding: null`), and the screen shows "not supported" at the first read and a
stale reading after that. A card rewritten by an old replica keeps its link on
Mongo (unknown keys are kept); on a local file the link may be lost and the next
pass restores it by the computed identifier, writing nothing to WEEEK.

**The order we suggest** (a recommendation, not a prohibition — no step corrupts
data in a mixed fleet):

1. Let every replica run the new build.
2. Save and check the token, create the binding (it is off), choose project and
   board, write the map, the entry state and the interval.
3. Read the warning about the bulk creation of cards.
4. Enable. The first pass starts at the next tick.

**After disabling or unbinding.** *Disable* and *suspend* delete nothing: the
record, cards, links and the token stay, there are no passes. *Unbind* deletes the
token and then the binding record (with its lease and health); cards and links
**stay**, inert — a new binding of the same board makes them active again without
duplicates. What the integration never cleans up by itself: the links on cards
(removed with the card), an empty collection and index, the record of a deleted
team, and a token saved without a binding (delete it separately).

**Rollback** is putting an older build over the new one. Data stays where it is:
the routes, the screen and the worker disappear; the binding record, its `enabled`
and the token stay; WEEEK keeps what it had (no worker writes). Returning to the
new build continues from the agreed values of the links: the first pass
recomputes the truth by the rules above, so a divergence that built up during the
outage is resolved by the conflict rule, with no special mode. If you do not want
such moves after a long outage, **disable the binding before rolling back** —
disabling deletes nothing. Do not delete the collection, the index or the file on
rollback; an empty one is harmless to the old build.

**Changing the sealing key of the server** makes the saved token unreadable
("token cannot be opened"): enter it again. There is no key-rotation tool for the
token or any other secret.

---

## 10. Troubleshooting

Start with the state: the sync page, `iterion remote weeek show` (or
`iterion weeek show`), or `GET …/weeek-binding`. The **health** is one of `off`
(*disabled*), *waiting for a pass*, *synced*, *last pass failed*, or
*suspended: <reason>*; the page also shows the last pass with its counters, the
last error with its class, the retry time, the degradation and the cards with a
refused move.

**By the banner or the reading**

| you see | meaning | do |
|---|---|---|
| *Suspended: WEEEK did not accept the token…* | 401 from WEEEK | save a new token |
| *Suspended: the selected project or board is no longer in the list…* | board gone for this token | change the board, or enable again if access came back |
| *Suspended: WEEEK confirmed writes but the changes were not visible…* | three unconfirmed writes | check the creator's edit rights; enable again |
| *Row S ↔ C is inert: the column is no longer on the WEEEK board* | degraded column | fix the map |
| *Row S ↔ C is inert: the state is not on the native board* | degraded state | fix the map |
| *The entry state S is not on the native board…* | degraded entry state | choose another |
| *Cards with a refused move: N* | a task left Done/Blocked in a way the sync does not apply | reopen the card in iterion; see [section 6](#6-conflicts-forced-done-and-leaving-done-and-blocked) |
| *Skipped «subtask blocks parent» links: N* | a dependency cycle | break the cycle in WEEEK; it clears by itself |
| *Last pass failed* with a retry time | 429, 5xx, network, timeout, 403 | it retries by itself; read the class below |
| *Waiting for a pass* | enabled, no pass yet | wait a tick; check that the server runs |
| the chip "WEEEK sync needs attention" on the board | suspended, degraded, a refused move, or no token | open the page |

**By the class of the last error** (`last_error.class`, `error_code` of a refused
request)

| class / code | meaning |
|---|---|
| `token_rejected` | WEEEK answered 401 (a refused request answers `422`, never `401`, which the studio reads as the end of its session) |
| `weeek_forbidden`, class `forbidden` | 403: the creator of the token lacks the right |
| `weeek_rate_limited` | 429; the retry waits for `Retry-After` |
| `weeek_unavailable`, `unavailable` | network, timeout or 5xx of WEEEK; `retryable` |
| `weeek_bad_response` | an answer the sync cannot use (not by the contract) |
| `write_unconfirmed` | the write was not visible on read-back |
| `board_unavailable` | project or board gone (a suspension) |
| `token_not_set` | no token saved for the team — save one |
| `token_unreadable` | the saved token does not open (the sealing key changed) — save it again |
| `api_address_mismatch` | the WEEEK API address differs from the one the token was saved for — save the token again |
| `client_misconfigured` | an environment variable of the server (`ITERION_WEEEK_API_URL`, `…_REQUEST_TIMEOUT_SECONDS`, `…_RETRY_MAX_PAUSE_SECONDS`) is wrong; the message names it |
| `secrets_unavailable` | the secret store or the sealing mechanism is unavailable (a pass retries at the next ordinary time; no pause) |
| `native_board_failed` | the native board could not be read or written during the pass |
| `internal_error` | a bug in a pass, caught: it ended that pass only |

**A card moved in WEEEK but not in iterion.** The column has no row in the map
(inert); the card moved too and won, or tied-and-lost, the conflict (`conflicts`
in the pass line); the task left *Done* (refused, above); or the binding is
suspended or paused. **A card moved in iterion but not in WEEEK.** The state is
unmapped; the move was iterion's own (a watchdog park); the row is degraded; the
write was not confirmed (`write_unconfirmed`); or the binding is suspended or
paused. **A task has no card.** It is completed, deleted or vanished; the entry
state is missing from the board; it was skipped for a defect (the log names the
first one); or the first pass has not run yet.

**Nothing is written by an idle binding.** A pass over unchanged sides makes no
write to WEEEK and none to the native board; the counters `moved`, `forced_done`,
`conflicts` and `refused` stay 0. If they climb on a quiet board, read the pass
line.

---

## 11. Rights, audit and the log

| action | cloud | local |
|---|---|---|
| read the state (R1) | team member | everyone |
| token, lists, create, replace, enable, disable, delete (R2–R10) | team admin or owner | everyone (changing requests pass the `Origin` check) |

**Audit (cloud).** Every successful action writes a team audit row —
`weeek.token.saved`, `weeek.token.deleted`, `weeek.binding.created`,
`weeek.binding.updated`, `weeek.binding.enabled`, `weeek.binding.disabled`,
`weeek.binding.deleted` — never carrying the token
([cloud-admin-guide.md](cloud-admin-guide.md)). A failure writes nothing.

**The pass line.** Every pass writes one line to the server log. Example:

```
weeek sync: team=t_123 board=20 outcome=ok tasks=40 cards=40 created=0 processed=3 unchanged=37 \
  moved=2 (to_card=1 to_weeek=1 reopened=0) forced_done=0 conflicts=0 refused=0 skipped_machine=0 \
  raced=0 errors=0 unfit=0 requests=read:4,task:1,write:1 took=1.8s
```

`outcome` is `ok`, `cut` (the pass hit its deadline: not an error, the next pass
goes on), `error` or `suspended`; the buckets add up, so "nothing happened" is
always explainable. A failed pass adds `class=` and a short `error=` built from
the class, the HTTP status and a fixed text — never from the body of WEEEK's
answer or a transport error. An error that repeats (for instance `token_not_set`
every tick) is logged at warning the first time and then at info with
`repeat=N`. Every conflict resolution is a warning with both times and the
winner. The line is written through the server's masking logger, which also
replaces any known token value in every form, as a safety net under the rule that
no text carries it.

**Counters on the page:** Created, Moved, Force-closed, Conflicts, Refused moves,
Errors — those of the **last pass**, kept as history while the binding is off.

---

Related: [native-tracker.md](native-tracker.md) (the board, the card window, the
storage layout), [github-board-sync.md](github-board-sync.md) (the neighbour),
[secrets.md](secrets.md) (local secrets), [cloud-rest-api.md](cloud-rest-api.md),
[cloud-cli.md](cloud-cli.md), [environment-variables.md](environment-variables.md).
