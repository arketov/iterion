# WEEEK project ↔ native board sync

Making one **project** of a **WEEEK** workspace (where people plan and close
work) and iterion's **native board** (the surface bots dispatch from) the same
tickets: tasks become cards, statuses, mapped tags and new comments follow in
both directions.

Decision records: [ADR-203](adr/203-weeek-board-sync.md) (the integration) and
[ADR-194](adr/194-weeek-sync-v2-narrows-the-adr-193-refusals.md) (what the
second version adds: labels, comments, a whole project). It is the same idea as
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
| **Status** — the column of a task, the state of a card | **both ways** | along a map "native state ↔ WEEEK column **name**" that the operator writes |
| An **open task** with no card | WEEEK → card | one card is created in the state of the **import rule** for the task's column, if the task passes the assignee filter |
| A **subtask** | WEEEK → card | an ordinary card; the **parent** card is blocked until the subtask cards are done |
| A task **completed in WEEEK** before its card was taken into work | WEEEK → card | the card is force-closed (`done`), reason `weeek_completed` — if the box "Close the card when the task is completed in WEEEK" is on (it is, by default) |
| **Tags ↔ labels** | **both ways** | only the pairs of the operator's tag map; adding and removing both go across |
| **Comments** | **both ways**, each direction off by default | new comments only, once; the text sent to WEEEK carries a prefix, a comment from WEEEK is signed with its author |
| Title, description | WEEEK → card, **at creation only** | after that the two texts live their own lives |
| Assignees, deadlines, anything else | — | nothing: a created card has no mark of its source and no trust stamp |

What it deliberately does **not** do, each of which will look like a bug until
you know it is a decision:

1. **It never deletes a card.** A task deleted in WEEEK, or one that vanished
   from the lists, is skipped: its card stays and nothing is written. A
   completed task that has no card gets none (it is not "open").
2. **It never reopens a card out of `done`.** Leaving a terminal column is an
   operator gesture in iterion ([native-tracker.md](native-tracker.md)); a task
   moved out of *Done* in WEEEK is put back in the card's column on a later pass
   and the refusal is recorded on the card
   ([Conflicts](#9-conflicts-forced-done-and-leaving-done-and-blocked)).
3. **Unmapped states, columns, tags and labels are inert.** A card moved to a
   state the status map has no row for moves no task, a task moved into a column
   it has no row for moves no card, and a tag or a label outside the tag map is
   never read or written. The sync never creates a tag or a column in WEEEK.
4. **Edits and deletions of comments do not cross**, and a comment is never sent
   back to the side it came from.
5. **No webhooks.** WEEEK is polled; a change reaches the other side at the next
   pass ([How fast](#8-how-fast-a-move-arrives)).
6. **One binding per team** (the local studio is the team `local`). A second one
   is refused (`409 binding_exists`), not queued.

The status map is injective by hand: a state appears in one row, a column name in
one row; nothing is pre-filled. Names are compared **ignoring case and the spaces
at the ends**.

---

## 2. Rights and the token

WEEEK is reached with a **token the operator saves once**. It has three
consequences you should know before you save it:

- **WEEEK writes run as the token's owner**, with that person's permissions.
  Projects and boards the owner cannot see are not visible to the sync; the
  comments the sync writes to WEEEK appear under the owner's name. The studio and
  the CLI say so beside the token field every time it is shown. Use a token of
  someone who may edit tasks and write comments in the project. With a token that
  can only read, every write WEEEK refuses (403) is listed on each pass, which
  ends **partial**; a write that is not confirmed otherwise ends, after three
  passes, in the suspension `write_unconfirmed`
  ([Suspension](#11-suspension-degradation-and-a-partial-pass)).
- **The token is stored sealed.** It is a team secret named `weeek:token` (id
  `weeek-token:<team>`; locally `weeek-token:local` in the project's secret file),
  sealed with the same key as every other secret and bound to its own record.
  Nothing returns it: the API says only *that* one is set — no tail, no
  fingerprint, no time, no workspace name. It is never written to a log, an event,
  an error text, a comment, the error tracker, `.iterion/` in clear or the
  browser's storage. It leaves the process only as the `Authorization` header of a
  request to the WEEEK API host it was saved for; a redirect to another host is
  not followed.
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
enters or removes the token, reads the lists of the settings screen, changes the
settings and turns the sync on or off. In a local studio there are no roles —
every request that reaches the loopback server holds every right — and changing
requests must pass the studio's `Origin` check (a request from another site is
refused).

**Removing the token** without a binding is allowed (`DELETE` applies to
whichever of the two exists). Removing the binding removes the token first.

---

## 3. Setup

The scenario is the same in the studio, in the CLI and over REST: **token →
project → import rules → statuses, tags, comments → enable**. No board is chosen:
the binding follows **every board of the project**, including a board added
later, and a card follows its task when the task moves to another board.

### In the studio

Open **Board → Manage → WEEEK sync…** (the page is `/board/weeek`; it has no
sidebar entry, and the WEEEK card of the **Sources** page links to it too). The
blocks are locked until a token is saved. The page has these
blocks, top to bottom: **Status** (once a binding exists), **Connection**,
**Import**, **Statuses**, **Tags ↔ labels**, **Comments**, **Actions**.

1. **Connection.** Type the token into the password field and save: it is
   checked against WEEEK, then saved sealed, and the field empties. A refused
   value says why without repeating it (not accepted, no access, WEEEK
   unavailable, rate limit). Then choose the **project** and the **interval**.
2. **Import** — the rules and the assignee filter
   ([section 4](#4-the-project-the-import-rules-the-filter-and-the-first-import)).
3. **Statuses** — the map and the two boxes
   ([section 5](#5-statuses-the-map-the-own-board-and-the-two-boxes)).
4. **Tags ↔ labels** ([section 6](#6-tags-and-labels)) and **Comments**
   ([section 7](#7-comments)).
5. **Create binding.** The binding is created **off**.
6. **Enable sync.** The first enable asks for confirmation: the first pass
   creates a card for **every open task** that lies in a column of the rules and
   passes the filter ([the first import](#the-first-import)).

All five blocks are one form and one save: **Edit settings** opens every block at
once, **Save settings** sends everything. The page reads the binding's state
every 15 s (never faster than every 10 s, paused while the tab is hidden, backing
off after failures); the lists of columns, members and tags are read from WEEEK
only when the page needs them for editing, never by the poll (a save reads the
members once more, for the names of comment authors). What you type is
kept over the saved settings, so a poll never erases it; if the settings change
elsewhere while you edit, a warning stands above the form and the last save wins.

### In the CLI

Against a server (a cloud team or a running studio):

```sh
printf '%s' "$WEEEK_TOKEN" | iterion remote weeek token set   # checked, then saved sealed
iterion remote weeek projects
iterion remote weeek columns --project 101                    # column names of every board
iterion remote weeek members                                  # marks the token owner
iterion remote weeek tags
iterion remote weeek bind --project 101 \
  --import-rule "backlog=All tasks" --import-rule "inbox=Bugs" \
  --status-map ready=Ready --status-map done=Done \
  --tag-map 31=bug --comments-from-weeek --comments-to-weeek
iterion remote weeek enable
iterion remote weeek show --check || echo "needs attention: $?"
```

`iterion weeek …` runs the same commands over the project's own stores with no
server (`--store-dir`, binding key `local`); they make no sync pass — the passes
are made by the worker of a running studio. The token is never an argument: it
comes from the hidden prompt, from the standard input, or from `--from-env VAR`.
`update` changes only the settings you name and sends the whole record back; a
list flag (`--import-rule`, `--status-map`, `--tag-map`, `--assignee`) replaces
the list, and its `--no-…` twin clears it. `show --check` exits `3` for a binding
that is suspended, in pass error, **partial** or degraded. Flags, output and exit
codes: [cloud-cli.md](cloud-cli.md#bind-the-team-to-a-weeek-board),
[cli-reference.md](cli-reference.md#iterion-weeek).

### Over REST

Eleven routes under `/api/teams/{id}/weeek-binding` (`{id}` is `local` in a local
studio), the same in both modes — **R1** state, **R2** token, **R3** projects,
**R5** column names of a project, **R6** create, **R7** replace the settings,
**R8** enable (and resume), **R9** disable, **R10** delete, **R11** workspace
members (marking the token owner), **R12** workspace tags. There is no route
**R4** and none that lists boards: the binding has none. Bodies, errors and the
state document: [cloud-rest-api.md](cloud-rest-api.md#weeek-board-binding). There
is no route that reads the token, and none that takes the WEEEK API address: that
is the process's configuration only
([environment-variables.md](environment-variables.md)).

---

## 4. The project, the import rules, the filter and the first import

**The project** is the one WEEEK project the binding follows. Every pass reads
the whole project: its boards, their columns and the tasks of each board. Changing
the project does not delete anything: the cards of the old project and their
links stay, **inert**, and come back to life if you return to that project —
without duplicates.

**The import rules** are an ordered list of rows, each a WEEEK **column name** and
a native **state**. A task becomes a card when it is open, not deleted, has no
card yet, lies in a column whose name a rule carries — on *any* board of the
project — and passes the filter. If the task stands in several columns of
different boards, the **first matching rule of the list** wins, so the order of
the rows matters. Two rules may not carry the same name. A column without a rule
imports nothing; an empty list imports nothing (linked cards keep syncing). The
rule's state must exist on the native board; if it does not, the row waits
("degraded state", [section 11](#11-suspension-degradation-and-a-partial-pass)).

**The assignee filter** is a box with a list of members. It is **on** for a new
binding, with the **token owner** chosen. When on, only a task assigned to at
least one chosen member becomes a card; a task with no assignee is not imported.
The filter acts **at creation only**: a card that exists keeps syncing after its
task is reassigned, and a task assigned to a chosen member later is imported at
the next pass. Turning the filter off imports tasks whatever their assignees.

**The interval** is how often the binding is passed: 1, 2 (default), 5, 15, 30 or
60 minutes in the studio; over REST and the CLI any whole number of seconds from
**60** to 315360000. A value below 60 is refused (`interval_too_short`), never
clamped, and `0` does not mean "off" — to stop the sync, disable it.

### The first import

Enabling a binding for the first time makes the first pass create **one card
for every open task** that the rules and the filter select, each in the state of
its rule, with a computed identifier (from the binding key and the task id — not
the board) so that a repeat can never duplicate a card. Subtasks become cards too
(parents first). The card gets the labels of the task's mapped tags, and — if the
box "From WEEEK to iterion" is on — the task's existing comments, in one write.
The studio asks before it does this, on first enable and when a save widens the
import (changes the project, turns the filter off, adds a member or a rule with a
new name); the CLI and REST do not ask — a script that enables a binding has
decided. The studio also asks before a save that turns "From iterion to WEEEK"
on. Re-enabling later asks nothing: a pass creates cards only for tasks that have
none and pass the settings in force.

---

## 5. Statuses: the map, the own board and the two boxes

**The status map** is a list of rows, each a native **state** and a WEEEK
**column name**. A card moved in iterion moves its task to the column of that name
**on the board the task is on**; a task moved by a person into a column named in
the map changes the card's state. A state or a name may appear in one row only;
an empty map is valid: no column moves in either direction, and both boxes below
still act. A row whose state is not on the native board is inert.

**The own board.** A card is linked to a *task*, not to a board. The *own board*
of a link is the board that decided the card's state: the board of the import
rule that created it, or — after the task leaves it — the board chosen by the
same rule among the boards the task stands on now (if none of its columns has a
rule, the board with the smallest id). Moving the task to a sprint board therefore
keeps its one card; the move is read as the task's side moving, and from then on
the card's moves go to the column of that name on the new board. A task that stands
on two boards moves on its own board only. If the own board could not be read in
a pass, nothing is decided from its absence.

**A move that is skipped.** If the task's board has **no** column of the map's
name, or **two** (and the task stands in neither), the move of that task is
skipped and listed in the block **Statuses** ("Moves skipped"); import by that
name still works. It is a degradation, not a failure: the pass is not *partial*,
and a task nothing was written for is counted in `skipped_column`. The card's
move stays undecided on the WEEEK side and is taken again at every pass, so adding
the column or renaming the extra one is enough. The completion mark does not wait
for the column: with its box on, it is written at once. One move is not retried:
when the sync refuses a task leaving `done` or `blocked`
([section 9](#9-conflicts-forced-done-and-leaving-done-and-blocked)) and the board
cannot take it back, the refusal is recorded once and the task stays where the
person put it.

**The two boxes**, both in the block *Statuses*:

| box | default | when on | when off |
|---|---|---|---|
| **Set the completion mark in WEEEK when a card goes to done** | off | a card moved to `done` in iterion sets the task's *completed* flag, and a reopening in iterion clears it; a card that followed its task into `done` sets nothing | the sync never touches the flag |
| **Close the card when the task is completed in WEEEK** | on | a card that is not in work is force-closed (`done`) when its task is completed in WEEEK; turning it on closes all such cards at the next pass | a task completed in WEEEK leaves its card alone |

Turning **Set the completion mark…** on marks nothing for the cards already in
`done`: the mark is written when a card moves. Moving the task by the map does
not depend on either box. The rules for leaving
`done` and `blocked` are the same as ever
([section 9](#9-conflicts-forced-done-and-leaving-done-and-blocked)).

---

## 6. Tags and labels

**The tag map** is a list of rows, each a WEEEK **tag** (chosen from the
workspace's tags) and an iterion **label**. A tag appears in one row and a label
in one row. Only mapped tags and labels sync; every other tag and label is never
read or changed, and the sync never creates a tag in WEEEK.

- **At creation**, the new card gets the labels of the task's mapped tags, in the
  order of the map, in the same write as the card. While a tag map is set, a task
  whose tags are not known (the tag list was not read, or the answer carried no
  tags for the task) is not imported, and a lost card link is not restored: a
  later pass does it once the tags are read. With an empty map the import does not
  look at tags.
- **Afterwards**, adding and removing go both ways. The pairs both sides agreed
  on at the last pass are kept on the card's link (the *label base*). Each pass
  compares the mapped tags of the task and the mapped labels of the card with it:
  **one side changed** — its set is copied to the other side, removals included;
  **both changed to different sets** — **WEEEK wins**, whole set, with no
  clocks (WEEEK gives no label times); both changed to the same set — nothing is
  written. The base moves only when the two sides are equal, so an interrupted
  write is read next time as "already agreed", never as a removal.
- **A map set over cards that already exist starts from an empty base.** If the
  task holds **at least one** mapped tag, the WEEEK set wins: the card's mapped
  labels become exactly that set, so **every mapped label whose tag the task lacks
  comes off the card** (task tag A, card labels A and B: B comes off). The card's
  mapped labels are written to the task only when the task holds **no** mapped
  tag. Align such cards before setting the map if the labels matter.
- **Rows added to an existing map** do not empty the base: it only lacks the pairs
  of the new rows. While the task's mapped set equals the base, nothing comes off
  the card: its set, labels of the new rows included, is written to the task. Card
  labels come off when the task's set differs from the base (for example, the task
  carries the tag of a new row) and also differs from the card's set: the card
  then gets the task's set. Align such cards before adding the rows if the labels
  matter.
- **Writes** go to the card by the relative operation only; a label that a bot
  subscription *consumes* is never re-armed by a rewrite.
- **A row whose tag vanished from WEEEK is inert**: the label stays on cards until
  you remove the row. A renamed tag keeps working (it is known by its id); the
  new name is shown at the next pass. A row whose label or tag cannot act (an
  edit of the record outside the API) is inert too; each inert row gets one
  warning in the server log per pass.
- **A row that changed its tag or its label** is a new row: it does not inherit
  what the old one agreed on. Removing a row removes no label and no tag.
- **Trigger labels.** A label that a bot subscribes to (`triage:auto`,
  `needs:approval` are the ones the screen warns about) starts that bot whenever
  WEEEK sets the mapped tag — and **anyone with access to the project can set a
  tag**. Put such a label into the map only if you accept that; a subscription
  that consumes the label is safer.

Writing the tags of a task is the one WEEEK call whose contract is not confirmed
by a live write (it replaces the whole set of the task's tags). Every such write
is read back; if WEEEK does not behave as expected twice in a row — or once, when the write
changed something else of the task (its title, description, parent, column or
completed flag) — the sync switches that call off for the rest of the pass and
lists it ([section 11](#11-suspension-degradation-and-a-partial-pass)). An
unconfirmed tag write never suspends the binding: statuses keep working. When the
status of a task was written and not confirmed in the same pass, its tags wait for
the next one.

---

## 7. Comments

Two boxes in the block *Comments*, **both off** for a new binding:

| box | what it does |
|---|---|
| **From WEEEK to iterion** | a new WEEEK comment appears on the linked card, signed `WEEEK · <author's name>` |
| **From iterion to WEEEK** | comments of the card, written by people and by bots, are written to the task, from the token's owner, with a prefix |

- **Only new comments.** Turning a box on records that moment; a comment written
  before it is not carried, except that **when a card is created** the task's
  existing comments are copied (box "From WEEEK to iterion"), all of them, each
  dated as in WEEEK (the moment of copying when WEEEK's time is unreadable or
  ahead). A card whose task's comments cannot be read is not created in that
  pass, so while WEEEK's comment list cannot be read, the box "From WEEEK to
  iterion" holds back the whole import; turn it off to import without comments.
  On the cloud store a card too large for its database document (16 MB)
  is not created either: its task is listed on every pass and the others go on.
  Turning the box off
  erases the moment, and turning it on again sets a new one: what was written in
  between is not carried. A WEEEK comment with no readable time is not counted as
  new.
- **The dispatcher's service comments never go to WEEEK**, nor does a comment
  the sync wrote on the card (author `WEEEK · …`). Every other comment of the
  card does.
- **A comment crosses once.** The link on the card keeps a pair for each carried
  comment (the card's comment ↔ the WEEEK comment ↔ a fingerprint of the text);
  the half that arrived is never sent back. Before a send the sync records it
  "in flight", so a lost answer finds the comment next pass instead of sending a
  second one. After two sends of uncertain outcome that left no comment to be
  found, the comment is listed as **not delivered** on every pass and not sent
  again; a send WEEEK refused outright is repeated on every pass. The first
  failed send holds the later comments of that task, so their order is kept.
- **The prefix.** Every comment sent to WEEEK starts with the *prefix template*.
  Empty means the default `[iterion · {{bot}}] `; the prefix cannot be turned off.
  Variables: `{{bot}}` (the bot's name when the comment is signed `bot` or with
  the card's assigned bot; `human` for every other author), `{{author}}` (the
  author of the comment), `{{state}}` (the card's state when sent); `{{{{` writes
  a literal pair of braces. The template is one line of at most 500 characters
  and not spaces only. A change of the template affects only comments sent
  later.
- **The author's name** on a comment from WEEEK comes from the names of all
  workspace members that the last **save** of the settings read and stored with
  the binding (a pass reads no members). An author who joined the workspace after
  that save is shown as `WEEEK · member <8 characters of the id>` until the next
  save; a member renamed in WEEEK keeps the old name until then. Saving the same
  settings again refreshes the names. A failed read of the names alone does not
  fail a save — the old names stay; a save that has to check what it changes (the
  project, the filter's members, the tags) against WEEEK still fails when WEEEK
  cannot be read. A change of project or of the
  token does not erase them, and they are shown nowhere else: not in the page, the
  REST, the CLI, the log or the audit.
- **Edits and deletions** on either side do not cross.
- **Order.** Tasks are walked by ascending number. The walk continues from where
  the last pass stopped (the *cursor*) when its deadline, a `429` or a switched
  off read cut it short, so no task is left behind for good.
- **Cost.** With "From WEEEK to iterion" on, every linked task's comments are
  read each pass; with only "From iterion to WEEEK", only a task with something
  to send. A card that carries something has its link written twice in that pass
  (before and after), which is a `card.updated` event without a change of state
  or labels.

The calls follow WEEEK's API reference: the text is sent and read as markdown,
and the list is read in pages of 100 (a task with more comments costs one more
request per hundred). The reference says a comment with attachments in its
markdown is refused; such a card comment stays listed and holds the later ones
of its task. No live write has confirmed these calls: two answers in a row that
do not read as expected switch the call off for the pass with one line in the
list of what failed.

---

## 8. How fast a move arrives

There is no fast path: a move reaches the other side at the **next pass of the
binding**, no later than *one interval + the period of the tick + the time of the
pass* (a server with several due bindings passes them one after another, so the
passes ahead of it add to that).

- **The tick** is 10 s with a ±20 % spread, in the server's one worker. A pass
  starts on the first tick after the binding is due.
- **One replica passes a binding at a time.** In the cloud the passes are elected
  per binding: a replica claims the binding by a conditional update that moves a
  watermark and takes a **lease** (5 minutes by default); the pass has its own
  deadline — the lease minus 60 s, four minutes by default — and hands the lease
  back at its end. A replica that dies mid-pass frees the binding when the lease
  expires. The length of the lease is one variable of the process,
  `ITERION_WEEEK_PASS_LEASE_SECONDS` (120 to 86400); raise it when reading your
  project does not fit four minutes
  ([environment-variables.md](environment-variables.md)). A pass cut by its
  deadline after the project was read is normal: it goes on at the next pass.
- **A pass that fails pauses the binding.** After an error that cost at least one
  request to WEEEK the binding is not taken again before a pause of
  `interval × 2^(n−1)` for the *n*-th failed pass in a row, capped at 30 minutes
  (`ITERION_WEEEK_RETRY_MAX_PAUSE_SECONDS`) — and never earlier than the wait hint
  WEEEK gave in `Retry-After`. A successful pass erases the pause; a **partial**
  pass sets none.
- **Disable, then enable** is "reconcile now". Disabling erases the suspension,
  the failure series and the pause (the last pass, the last error, the list of
  what failed and the degradation stay as history); enabling again — or resuming
  a suspended binding — makes it due at once, and that pass recomputes the truth
  from both sides under the ordinary rules. Enabling a binding that is already
  enabled changes nothing.
- **The price of a pass** is reads: the list of projects and of boards, the
  columns of every board, the pages of tasks (100 per page) of every board, the
  tag list once when a tag map is set, and, **only while a comment box is on**,
  the comments of linked tasks (with only "From iterion to WEEEK", just those
  with something to send). Writes go only where the sides differ. WEEEK's request limit is
  unknown: a `429` ends the pass without any decision on data it did not read and
  the next pass waits for the time WEEEK named.

Between two iterion boards (GitHub and WEEEK) a move takes both passes, at worst
the sum of the two delays — see
[the GitHub page](github-board-sync.md#moves-between-a-github-board-and-a-weeek-board).

---

## 9. Conflicts, forced done, and leaving `done` and `blocked`

Every pass compares, for each linked card, what the card and the task say now
with the values the sync **last agreed** (kept in the link on the card). A side
that moved since is the one that shifts; a pass over an unchanged pair writes
nothing, to either side. This is the rule for **status**; tags and comments have
their own, above.

| card | task | result |
|---|---|---|
| unchanged | moved to another mapped column | the card follows (`weeek_moved`) |
| moved by a person or a run's verdict | unchanged | the task is moved to the card's column on its own board (and, if the box is on, the *completed* flag is set or cleared); the write is **confirmed by a read** |
| both moved, to the same state | | nothing is written, except the completion mark when its box is on |
| both moved, to different states | | for a card not in `done` or `blocked` (those follow *Leaving* below) **the later move wins**; a tie, or a WEEEK time that cannot be read, goes to **WEEEK**; the card's time is the last change of its state, wherever it was made; WEEEK's is the task's "updated" time, read only in a conflict. Each resolution is logged at warning with both times |
| moved by **iterion itself** (a watchdog park, a rename of a column) | | accepted without writing to WEEEK: the roadmap follows people and run verdicts, never the machinery |

**Forced done** (box "Close the card when the task is completed in WEEEK", on by
default). A card that is **not in work** (`inbox`, `backlog`, `ready`,
`waiting_deps`) whose task is *completed* in WEEEK is closed: `done`, reason
`weeek_completed`, **nothing written to WEEEK**. Cards in `in_progress`,
`awaiting_input`, `review`, `blocked`, `done` and in any state you invented are
not touched by the rule. "Completed" means the task has its completion mark, or
it lies in the column named in the map's `done` row. The rule does not depend on
conflicts. A card an operator reopens stays open only once the task is no longer
completed: with **Set the completion mark…** on, the next pass clears the mark
itself (a task left in the `done` column still counts); with it off, a task that
keeps its mark closes the reopened card again in the same pass — clear the mark in
WEEEK, or turn the close box off, first. The rule goes through the board's ordinary closing path, so blockers are satisfied and
dependents promoted. The studio shows a counter **Force-closed**.

**Leaving `done`.** A task moved out of *Done* in WEEEK does **not** reopen the
card — the card stays `done` and the task is put back in the column of the map's
`done` row, the refusal recorded on the card (`board_link.conflict`, a badge on
the card, a **Refused moves** counter and a banner on the sync page). With the box
"Set the completion mark…" on, a flag cleared by hand on a done card is set
again. Reopen the card in iterion (`iterion remote issues transition <card-id>
<state>`, or the studio move); the next pass projects the reopening to WEEEK (the
column mapped to the new state, and the *completed* flag cleared if the box is
on). With the box off and the task still completed in WEEEK, see *Forced done*
above.

**Leaving `blocked`.** A parked card is one its operator parked, and nothing
consumed that state, so a task moved out of *Blocked* is accepted as the explicit
reopen — but only when the *card* did not also move, the task is *not completed*,
and the move was not a machine's. Otherwise the card stays `blocked` and the
refusal says why: "the card is Blocked and the task is completed in WEEEK",
"both the card and the task moved since the last pass", or "the board refused to
reopen the card".

---

## 10. Subtasks and dependencies

A subtask is an **ordinary card**: it has no `ParentID` and does not nest under
its parent in the pipeline view. What links them is the parent's **blockers**: the
parent card is blocked until every subtask card is `done` (the dispatcher will
not launch a `ready` parent with a bot until then).

- The link is placed **once**, when the subtask's card is created, and **never
  rewritten**: a later change of the subtask's parent in WEEEK does not rebuild
  it, and a blocker an operator added by hand coexists with it. Parent and
  subtask may stand on different boards.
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

## 11. Suspension, degradation and a partial pass

Failure is isolated as narrowly as the failure allows, and a decision is never
taken on data the pass could not read.

| level | what failed | what the pass does | what you see |
|---|---|---|---|
| **binding** | the token is refused (`401`), or `403` on a request that belongs to no board and no task (the lists of projects, boards, tags); the project is gone | the binding is **suspended** | a suspension reason |
| **pass** | `429`, the list of projects or of boards could not be read, the deadline before the project was read, the native board could not be read or written, the saved token or a client setting cannot be used | the pass ends, the series grows, a pause is set (none when no request went out) | *Last pass failed* with a class |
| **board** | the columns or the tasks of one board could not be read | the board is "not read": none of its tasks is decided in this pass, the other boards go on | the pass is **partial**; the board is named in the list |
| **task or comment** | a write for one task, a read or a write of one task's comments | counted, the next task goes on | **partial**; the task is named in the list |

**A suspension stops the passes** when retrying is pointless without an operator:
WEEEK gave an explicit answer. It keeps its reason until an operator acts; there
is no automatic resume.

| reason | what happened | what to do |
|---|---|---|
| `token` | WEEEK answered 401 to a request of a pass, or 403 to a request about no board and no task | save a new token — that resumes the binding — or enable it again |
| `project_unavailable` | a *successful* answer no longer lists the project, or WEEEK says it is not found | change the project **and then resume** (enable) — saving settings does not lift the suspension; or resume if access was restored; saving a token does not clear it |
| `write_unconfirmed` | the same write was not confirmed **three passes in a row**: WEEEK answered "success" but the read-back did not show it, or it rejected the write with a 4xx other than 401, 403 and 429 | check that the token's owner may edit tasks in this project, then enable again |

Resuming with the cause still there suspends again at the next pass; it shows in
the status. A 429, a 5xx, a network error or a timeout is **not** a suspension:
on the lists of projects and boards (and a 429 anywhere) it is an error of that
pass (history: `last_error`, `failure_streak`) with a retry pause, on one board or
task it makes the pass partial; the binding stays enabled and the neighbouring
bindings keep passing. One
or two unconfirmed writes in a row are failures of that task, not a suspension.
The sync counts one write at a time: when several writes of a pass are not
confirmed, the one of the task with the smallest id. The count ends when that
write is confirmed or the task has nothing left to write; the third suspends the
binding even if another error ended that pass.

**A partial pass.** A pass that reached its end with something unprocessed ends
**partial** ("Synced with gaps"): the page and `show` list **what was not
processed** — boards that were not read, tasks that could not be written,
comments that could not be read or written, a call switched off for the pass, the
tag list that could not be read — and the next pass **repeats exactly that**, at
the ordinary interval. A partial pass does not grow the failure series and sets
no pause; it keeps the last error. Examples: one board of thirty answered 500 —
the cards of the other twenty-nine are created and moved, the one board is named,
and it is read again at the next pass; the write of one comment failed — the
other comments went, and the failed one is not sent twice. If **no** board could
be read at all, the pass is still partial with every board listed.

**A call switched off.** WEEEK's contract for writing tags and for comments is
not confirmed by a live write. After two surprises in a row (a tag write that
changed something else of its task: after one) the sync closes that one call for
the rest of the pass and lists it; status, import and the other call keep working
— except that with "From WEEEK to iterion" on, no new card is created while
comments cannot be read. The next pass tries again.

**Degradation is a level, not an event:** part of the settings is broken and the
rest works. Every pass recomputes it from WEEEK's successful answers of a fully
read project (never while a board is unread), so it clears by itself when the
cause is gone.

| degradation | effect | fix |
|---|---|---|
| a rule's or map row's **column name** is on no board of the project (a column was renamed in WEEEK) | the row is inert in both directions and shown "no column"; tasks in the renamed column count as tasks in a column without a rule; **nothing is deleted** | edit the row, or give the column its name back; clears by itself |
| a mapped **state** is not on the native board | that row is inert; the tasks of an import rule wait | edit the settings |
| the task's board has **no** column of a map name, or **two** | the move of that task is skipped and listed under *Moves skipped* | add the column, or rename the extra one |

Disabling keeps all of it as history and keeps cards and links; the sync page
dims the last pass.

---

## 12. Rollout and what stays

**Updating** changes nothing in a running install: there is no data to migrate,
and nothing the update creates is filled in. The binding collection (cloud) and
its index are created, empty, at server start — a second start is harmless, a
failure to create them stops the start like any other collection. Locally the
binding file appears at the first save (`<store-dir>/dispatcher/weeek-binding.json`,
format version 2, with its `.lock`); a binding file written by another version is
refused untouched, with a message and no path — delete it and bind again, or
update iterion. The one change in an install with no binding is that the worker
reads the empty binding store once per tick: no request to WEEEK.

**The order we suggest:**

1. Save and check the token, choose the project, write the rules, the maps and
   the boxes you want, and create the binding (it is off).
2. Read the warning about the bulk creation of cards.
3. Enable. The first pass starts at the next tick.

**After disabling or unbinding.** *Disable* and *suspend* delete nothing: the
record, its settings, cards, links, label bases, comment pairs and the token stay,
there are no passes. *Unbind* deletes the token and then the binding record (with
its lease and health); cards and links **stay**, inert — a new binding of the same
key and project makes them active again without duplicates, but its comment boxes
start off, so the comments written meanwhile are not carried. What the integration
never cleans up by itself: the links on cards (removed with the card), an empty
collection and index, the record of a deleted team, and a token saved without a
binding (delete it separately).

**Removing the key that sealed the token** from the server's key ring (or
replacing a single key) makes the saved token unreadable ("the saved WEEEK token
cannot be opened"): enter it again. No tool re-seals the token under a new key.

---

## 13. Troubleshooting

Start with the state: the sync page, `iterion remote weeek show` (or
`iterion weeek show`), or `GET …/weeek-binding`. The **health** is one of *off*
(`disabled`), *waiting for a pass* (`waiting`), *synced* (`ok`), *synced with
gaps* (`partial`), *last pass failed* (`pass_error`), or *suspended: <reason>*
(`suspended`); the page also shows
the last pass with its counters, **what was not processed**, the last error with
its class, the retry time, the degradation, the skipped moves and the cards with
a refused move.

**By the banner or the reading**

| you see | meaning | do |
|---|---|---|
| *Suspended: WEEEK did not accept the token…* | 401 (or 403 about no board) from WEEEK | save a new token |
| *Suspended: the selected project is no longer…* | project gone for this token | change the project and then resume, or just resume if access came back |
| *Suspended: WEEEK confirmed writes but the changes were not visible…* | three unconfirmed writes | check the owner's edit rights; enable again |
| *Synced with gaps* with a list | a board, a task or a comment did not go | nothing: it repeats by itself; read the class in the list |
| *Rows without a column or a state: N* | a column was renamed, or a state is missing | fix the row, or rename the column back |
| *Moves skipped…: N* | a board has no column of that name, or two | add or rename the column |
| *Cards with a refused move: N* | a task left Done/Blocked in a way the sync does not apply | reopen the card in iterion; see [section 9](#9-conflicts-forced-done-and-leaving-done-and-blocked) |
| *Skipped «subtask blocks parent» links: N* | a dependency cycle | break the cycle in WEEEK; it clears by itself |
| *Last pass failed* with a retry time | 429, 5xx, network, timeout | it retries by itself; read the class below |
| *Waiting for a pass* | enabled, no pass yet | wait a tick; check that the server runs |
| *WEEEK did not confirm a write: attempt N of 3* | a write was not confirmed; the third pass in a row suspends | check the token owner's edit rights |
| *The binding has no token* | the token was deleted | save a token |
| the chip "WEEEK sync needs attention" on the board | suspended, last pass failed, degraded, partial, a refused move, or no token | open the page |

**By the class of the last error** (`last_error.class`, `error_code` of a refused
request)

| class / code | meaning |
|---|---|
| `token_rejected` | WEEEK answered 401 (a refused request answers `422`, never `401`, which the studio reads as the end of its session) |
| `weeek_forbidden`, class `forbidden` | 403: the token's owner lacks the right |
| `weeek_rate_limited`, class `rate_limited` | 429; the retry waits for `Retry-After` |
| `weeek_unavailable` (code and class) | network, timeout, 5xx of WEEEK, or the pass deadline before the project was read; `retryable` |
| `weeek_bad_response`; classes `contract_violation`, `request_rejected`, `weeek_refused`, `not_found` | an answer the sync cannot use, or a read WEEEK rejected or did not find |
| `write_unconfirmed` | a write was not confirmed: rejected, or not visible on read-back |
| `project_unavailable` | the project is gone (a suspension) |
| `token_not_set` | no token saved for the team — save one |
| `token_unreadable` | the saved token does not open (the key that sealed it is gone) — save it again |
| `api_address_mismatch` | the WEEEK API address differs from the one the token was saved for — save the token again |
| `client_misconfigured` | an environment variable of the server (`ITERION_WEEEK_API_URL`, `…_REQUEST_TIMEOUT_SECONDS`, `…_READ_CONCURRENCY`, `…_PASS_LEASE_SECONDS`, `…_RETRY_MAX_PAUSE_SECONDS`) is wrong; the message names it |
| `secrets_unavailable` | the secret store or the sealing mechanism is unavailable (a pass retries at the next ordinary time; no pause) |
| `native_board_failed` | the native board could not be read or written during the pass |
| `internal_error` | a bug in a pass, caught: it ended that pass only |
| `binding_file_unreadable`, `binding_file_busy` | the local binding file cannot be read (another format version) or is locked |
| `native_board_unavailable`, `store_unavailable` | a save could not read the native board's states, or the binding store |

An element of *what was not processed* has a kind — `board`, `task`, `comments`,
`capability` (a call switched off), `resource` (the tag list) — and an
operation; its class `contract_unconfirmed` means WEEEK answered the call in a way
the sync does not recognize.

**A card moved in WEEEK but not in iterion.** The column has no row in the map
(inert); the board of the task was not read in this pass; the card moved too and
won, or tied-and-lost, the conflict (`conflicts` in the pass line); the task left
*Done* (refused, above); or the binding is suspended or paused. **A card moved in
iterion but not in WEEEK.** The state is unmapped; the move was iterion's own (a
watchdog park); the task's board has no column of that name, or two (*Moves
skipped*); the write was not confirmed (`write_unconfirmed`); or the binding is
suspended or paused. **A task has no card.** It is completed, deleted or vanished;
its column has no import rule, or its name changed; it did not pass the assignee
filter; the rule's state is missing from the board; its board was not read; its
comments could not be read ("From WEEEK to iterion" on); it was
skipped for a defect (the log names the first one); a tag map is set and the tags
of the task are not known; or the first pass has not run
yet. **A tag or a label did not cross.** The row is not in the tag map, or its
tag is gone from WEEEK (inert); WEEEK also changed the set in the same interval
(WEEEK wins); or the tag list could not be read. **A comment did not cross.** The
box of that direction is off, or was turned on after the comment was written; it is
a service comment of the dispatcher; it is a comment that crossed the other way;
its time is unreadable; it is listed as not delivered; an earlier comment of the
same task is still failing; or the call is switched off (see above).

**Nothing is written by an idle binding.** A pass over unchanged sides makes no
write to WEEEK and none to the native board; the counters `moved`, `forced_done`,
`conflicts` and `refused` stay 0. If they climb on a quiet board, read the pass
line.

---

## 14. Rights, audit and the log

| action | cloud | local |
|---|---|---|
| read the state (R1) | team member | everyone |
| token, lists, create, replace, enable, disable, delete (R2–R3, R5–R12) | team admin or owner | everyone (changing requests pass the `Origin` check) |

**Audit (cloud).** Every successful change writes a team audit row —
`weeek.token.saved`, `weeek.token.deleted`, `weeek.binding.created`,
`weeek.binding.updated`, `weeek.binding.enabled`, `weeek.binding.disabled`,
`weeek.binding.deleted` — never carrying the token, a name or the text of a
template ([cloud-admin-guide.md](cloud-admin-guide.md)). A failure writes nothing.

**The pass line.** Every pass writes one line to the server log, keys in a fixed
order. Abridged example of a partial pass cut by its deadline:

```
weeek sync: team=t_123 project=101 outcome=partial cut=comments boards=29/30 tasks=2950 cards=1000 \
  created=0 processed=1000 unchanged=994 moved=3 forced_done=0 conflicts=0 refused=0 skipped_column=1 errors=2 \
  skips=1 (column_absent=1 column_ambiguous=0) \
  label_processed=1000 label_to_weeek=1 label_errors=1 comment_tasks=612 comment_to_card=7 comment_to_weeek=3 \
  failed=4 cursor=48213 requests=structure:93,task:3,comments:612,write:12 took=233.9s
```

`outcome` is `ok`, `partial`, `error` or `suspended`; `cut` appears when the pass
hit its deadline (not an error, the next pass goes on, `cursor` says where the
comments walk will resume); `failed` counts the elements of *what was not
processed*, and the log writes one warning for each of the first twenty.
`skips` counts the moves skipped for want of one column (`column_absent`,
`column_ambiguous`), each with a warning naming the card, the task, the state,
the board, the column and the reason. A failed
pass adds `class=`, a short `error=` built from the class, the HTTP status and a
fixed text, and, when there is one, `detail=` for the log only (WEEEK's message
cut to 200 characters with the token masked, or the underlying cause); a
suspending pass adds `suspended=`. A setup error that repeats without a request
(for instance `token_not_set` at every pass) is logged at warning the first time
and then at info with `repeat=N`. Every conflict resolution is a
warning with both times and the winner. The line carries no token, no title or
description of a task, no comment text and no member name; it is written through
the server's masking logger, which also replaces any known token value in every
form, as a safety net under the rule that no text carries it.

**Counters on the page:** Created, Moved, Force-closed, Conflicts, Refused moves,
Errors — those of the **last pass**, kept as history while the binding is off.

---

Related: [native-tracker.md](native-tracker.md) (the board, the card window, the
storage layout), [github-board-sync.md](github-board-sync.md) (the neighbour),
[secrets.md](secrets.md) (local secrets), [cloud-rest-api.md](cloud-rest-api.md),
[cloud-cli.md](cloud-cli.md), [environment-variables.md](environment-variables.md).
