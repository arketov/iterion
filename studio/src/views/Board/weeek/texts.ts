// The text catalog of the WEEEK sync screen (spec/screens.md, "Тексты").
//
// One catalog, two sets — `en` and `ru` — under identical keys of the form
// `weeek.<group>.<name>`. The studio has no language switcher and no
// translation library today, so the screen shows the English set; the Russian
// one is an equivalent translation that switches on when the studio gains an
// interface language (the screen does not pick a language itself). The key set
// is the contract between the screen, its checks and that future translation:
// a key is never renamed and never changes meaning. `{name}` marks a value the
// screen substitutes. Russian texts use no plural forms: numbers follow a
// colon.
//
// The block title, the live-region sentence and the clock phrases are the only
// keys beyond the spec's tables (`status.heading`, `status.changed`,
// `status.refusedCards`, `status.suspendedSince`, `time.justNow`, `time.now`):
// the mockups and the clock rules name them, the tables do not list them.
// `map.terminal` (the mark of a terminal state in the state lists),
// `action.heading` (the hidden title of the actions block), `list.search` and
// `list.noMatches` (the search field of a list with search) are the same kind:
// the spec's text and the mockups use them, the tables do not list them.

export type Lang = "en" | "ru";

const EN_TEXTS = {
  // Page and entry points
  "page.title": "WEEEK sync",
  "page.lead":
    "Keeps one WEEEK project and the native board in step: tasks of the chosen columns become cards, statuses, tags and comments go along the settings below, and a task completed in WEEEK closes a card that is not in work.",
  "page.back": "Back to the board",
  "page.team": "Team: {team}",
  "page.localScope": "This project's board",
  "page.githubNote":
    "This does not replace or change the team's GitHub Projects binding: both can work at the same time.",
  "page.githubLink": "GitHub project board settings",
  "board.menu": "WEEEK sync…",
  "board.chip.on": "WEEEK sync on",
  "board.chip.off": "WEEEK sync off",
  "board.chip.attention": "WEEEK sync needs attention",
  "board.badge.refused": "WEEEK: move refused",
  "integrations.pointer":
    "To sync a WEEEK project with the native board instead, open Board → Manage → WEEEK sync.",

  // Page states
  "state.loading": "Loading the WEEEK sync status",
  "state.unsupported":
    "WEEEK sync is not available on this server. It may be an older version: ask the administrator to update it.",
  "state.noTeam": "Select a team to set up WEEEK sync.",
  "state.noBindingViewer": "WEEEK sync is not set up for this team. A team admin can set it up.",
  "state.stale": "Showing the status as of {when}: it could not be refreshed.",
  "state.removedElsewhere": "The WEEEK binding was removed by someone else.",
  "state.changedElsewhere":
    "The binding was changed elsewhere while you were editing. Saving replaces those changes.",
  "status.heading": "Status",
  "status.changed": "Status changed: {state}",
  "status.asOf": "Status as of {when}",
  "status.neverPassed": "No pass yet",
  "status.lastPass": "Last pass: {when}, {duration}",
  "status.durationUnknown": "duration unknown",
  "status.nextAttempt": "Next attempt not earlier than {when}",
  "status.streak": "Failed passes in a row: {n}",
  "status.unconfirmed": "WEEEK did not confirm a write: attempt {n} of 3",
  "status.retrying": "The sync retries on its own.",
  "status.unknown": "unknown",
  "status.history": "Recorded before the sync was turned off",
  "status.refusedCards": "Cards with a refused move",
  "status.suspendedSince": "Suspended since {when}",
  "time.justNow": "just now",
  "time.now": "now",

  // Readings, reasons and counters
  "health.disabled": "Off",
  "health.waiting": "Waiting for a pass",
  "health.ok": "Synced",
  "health.pass_error": "Last pass failed",
  "health.suspended": "Suspended: {reason}",
  "suspend.token": "token",
  "suspend.write_unconfirmed": "WEEEK did not accept the write",
  "counter.created": "Created",
  "counter.moved": "Moved",
  "counter.forced_done": "Force-closed",
  "counter.conflicts": "Conflicts",
  "counter.refused": "Refused moves",
  "counter.errors": "Errors",
  "counter.forced_done.hint": "Cards closed because the task was completed in WEEEK first.",
  "counter.conflicts.hint": "Both sides moved since the last pass; the newer change won.",
  "counter.refused.hint":
    "Moves from WEEEK that the sync did not apply: leaving Done, a disputed leave from Blocked, a completion flag cleared on a Done card.",

  // Banners
  "banner.suspended.token":
    "Suspended: WEEEK did not accept the token. Save a new token to resume the sync.",
  "banner.suspended.write":
    "Suspended: WEEEK confirmed writes but the changes were not visible when read back, three passes in a row. Check that the token's owner may edit tasks in this project, then resume.",
  "resume.sameCause": "If the cause is still there, the sync suspends again at the next pass.",
  "banner.refused":
    "Cards with a refused move: {n}. A task was moved out of Done or Blocked in WEEEK in a way the sync does not apply: the card keeps its state, and moving a task out of Done never reopens the card — reopen it in iterion.",
  "banner.blockerSkips": "Skipped «subtask blocks parent» links: {n}.",
  "banner.blockerSkips.item":
    "Task {task} → parent {parent}: dependency cycle, the parent already depends on this subtask.",
  "banner.blockerSkips.more": "and more: {n}",
  "token.missingWithBinding": "The binding has no token: passes fail until you save one.",

  // Token and actions
  "token.heading": "WEEEK token",
  "token.set": "A token is saved. It is not shown again.",
  "token.notSet": "No token is saved.",
  "token.unknown": "Whether a token is saved is unknown: the secret store did not answer.",
  "token.warning":
    "Write operations in WEEEK are performed on behalf of the token's creator and with their permissions. Boards and projects the creator cannot access are not visible. The token is not shown after it is saved: to change it, enter a new one.",
  "token.field": "Token",
  "token.check": "Check and save",
  "token.replace": "Replace token…",
  "token.checking": "Checking the token in WEEEK…",
  "token.saved": "The token was checked and saved.",
  "token.savedResumed":
    "The token was checked and saved. The suspension is lifted and the next pass runs soon.",
  "action.heading": "Actions",
  "action.create": "Create binding",
  "action.save": "Save settings",
  "action.edit": "Edit settings",
  "action.cancel": "Cancel",
  "action.enable": "Enable sync",
  "action.disable": "Disable sync",
  "action.resume": "Resume sync",
  "action.unbind": "Remove binding…",
  "action.deleteToken": "Delete the saved token…",
  "action.loadProjects": "Load projects",
  "action.retry": "Retry",
  "action.details": "Details",
  "action.enableNeedsToken": "Save a token first.",
  "action.enableNeedsSave": "Save or cancel the changes first.",
  "created.next": "The binding is created and off. Enable it to start the first pass.",
  "saved": "Settings saved. They apply from the next pass.",
  "saved.stillSuspended": "Settings saved. The sync is still suspended: resume it.",

  // Project and interval
  "address.project": "Project",
  "address.choose": "Choose…",
  "address.needsToken": "Save a token to load projects.",
  "address.projectsEmpty": "The token's owner sees no projects in WEEEK.",
  "address.listError": "The list could not be loaded.",
  "address.notFound": "not found in WEEEK",
  "address.unnamedProject": "Project #{id}",
  "map.terminal": "terminal",
  "interval.label": "Check WEEEK every",
  "interval.1": "1 minute (minimum)",
  "interval.2": "2 minutes (default)",
  "interval.5": "5 minutes",
  "interval.15": "15 minutes",
  "interval.30": "30 minutes",
  "interval.60": "60 minutes",
  "interval.current": "{seconds} s (current)",
  "interval.hint":
    "A change on one side reaches the other at the next pass: no later than one interval plus the time of the pass.",

  // Errors
  "problem.token_rejected": "Token not accepted. WEEEK did not accept the token: save a new one.",
  "problem.forbidden":
    "No access. The token has no access to this in WEEEK: check the permissions of the token's owner.",
  "problem.unavailable": "WEEEK unavailable: network, timeout or a server error.",
  "problem.rate_limited": "Rate limit. WEEEK rate limit reached: wait a little before trying again.",
  "problem.not_found": "Not found. WEEEK has no such project.",
  "problem.request_rejected": "Request rejected. WEEEK rejected a read request.",
  "problem.weeek_refused": "WEEEK answered with a failure to a read request.",
  "problem.bad_response": "Unexpected response. WEEEK answered in a way the sync cannot use.",
  "problem.write_unconfirmed":
    "Write not confirmed. The change was not visible in WEEEK when read back.",
  "problem.address_mismatch":
    "The WEEEK API address differs from the one the token was saved for: save the token again.",
  "problem.client_misconfigured":
    "Client misconfigured. The sync could not send the request: the WEEEK API address, the token's saved address or a sync environment variable of the server is wrong; the error message names which.",
  "problem.token_not_set": "No WEEEK token is saved for this team: save one first.",
  "problem.token_unreadable": "The saved token cannot be opened: save it again.",
  "problem.secrets_unavailable": "The secret store is unavailable: try again later.",
  "problem.native_board_failed": "The native board could not be read or written during the pass.",
  "problem.internal_error": "The pass failed with an internal error.",
  "problem.store_unavailable": "The binding store is unavailable: try again later.",
  "problem.file_busy": "The binding file is busy: try again in a moment.",
  "problem.file_unreadable": "The binding file cannot be read, or it was written by a newer version.",
  "problem.native_board_unavailable":
    "The states of the native board could not be read, so nothing was saved: try again.",
  "error.tokenShape": "The token has an invalid form: {detail}",
  "error.invalidRequest": "The request was not accepted: {detail}",
  "error.validation": "The settings were not saved. Problems: {n}",
  "error.forbidden":
    "You do not have access to this: only team admins can change WEEEK sync, and only team members can see it.",
  "error.unknownTeam": "This team does not exist.",
  "error.bindingNotFound": "The binding no longer exists. The screen was refreshed and your input is kept.",
  "error.bindingExists":
    "This team already has a WEEEK binding. The screen was refreshed: your input is kept, and saving applies it to the existing binding.",
  "error.network":
    "The server could not be reached. The action may have been applied: the status is being reloaded.",
  "error.unknownCode": "{message}",
  "violation.interval_too_long": "The interval is above the server limit of 315360000 seconds.",
  "violation.project_not_found": "The selected project is not in the list of projects for this token.",
  "violation.state_not_on_board": "State {state} is not on the native board.",

  // Card and dialogs
  "card.link": "Linked to WEEEK task {task}; statuses move on its board #{board}.",
  "card.refused": "A move from WEEEK was refused.",
  "card.refused.at": "Noticed {when}",
  "reason.fromDone":
    "WEEEK moved the task out of Done. The card stays Done: reopen it in iterion to move it on.",
  "reason.completed":
    "The card is Blocked and the task is completed in WEEEK, so the card is not reopened.",
  "reason.alsoMoved": "Both the card and the task moved since the last pass: the card stays Blocked.",
  "reason.boardRefused": "The board refused to reopen the card.",
  "dialog.unbind.title": "Remove the WEEEK binding?",
  "dialog.unbind.confirm": "Remove binding",
  "dialog.deleteToken.title": "Delete the saved WEEEK token?",
  "dialog.deleteToken.confirm": "Delete token",

  // Texts longer than two sentences
  "hint.forcedDone.title": "Done in WEEEK first.",
  "hint.forcedDone":
    "With the setting «Close the card when the task is completed in WEEEK» on, if a task is completed in WEEEK before it is in iterion — its completion mark is set, or it lies in the column named in the map row for done — and its card is not in work (inbox, backlog, ready or waiting_deps), the card is force-closed: it moves to done with the reason weeek_completed, whatever the rest of the map says. WEEEK is not written to. Cards in in_progress, awaiting_input, review, blocked and done are not touched. Leaving done is never rolled back by the sync: moving the task out of the done column, or clearing its completion mark in WEEEK, does not reopen the card, and the task is set back to the card's state. To put the card back to work, reopen it in iterion. With the setting off the rule does not run; moving a task into the done column still moves its card by the map.",
  "dialog.unbind":
    "The binding and the saved token are deleted and the sync stops. Cards and their links to WEEEK tasks stay on the board and stop syncing; the links become active again if you later bind the same project. To use the sync again, enter a token again.",
  "dialog.deleteToken":
    "The saved token is deleted. There is no binding yet, so nothing else changes. Enter a token again to continue the setup.",

  // Blocks, lists, values
  "block.needsToken": "Save a token first.",
  "block.needsProject": "Choose a project first.",
  "block.problems": "Problems in this block: {n}",
  "states.unavailable":
    "The states of the native board could not be read, so the import rules and the status map cannot be edited now.",
  "list.loading": "Loading the list…",
  "list.showAll": "Show all: {n}",
  "list.showLess": "Show fewer",
  "list.search": "Search…",
  "list.noMatches": "No matches",
  "common.on": "on",
  "common.off": "off",

  // Connection
  "conn.heading": "Connection",
  "conn.hint":
    "The sync works with every board of the project, including boards added later: no board is chosen.",
  "conn.change": "Change project",
  "conn.project": "Project",
  "banner.suspended.project":
    "Suspended: the selected project is no longer in the list WEEEK returns for this token. Change the project, or resume if access was restored.",
  "suspend.project_unavailable": "project unavailable",
  "problem.project_unavailable": "The selected project is no longer available in WEEEK.",

  // Import
  "import.heading": "Import",
  "import.lead": "Which tasks of the project become cards, and in which state.",
  "rule.heading": "Rules: column → state",
  "rule.hint":
    "A task in a column named in a rule becomes a card in the rule's state. A task in a column without a rule is not imported. A rule acts on a column of that name on any board of the project.",
  "rule.order":
    "If a task stands in several columns of different boards, the first matching rule of the list wins. Change the order with the arrows.",
  "rule.compare": "Names are compared ignoring case and surrounding spaces.",
  "rule.row": "Rule {n}",
  "rule.column": "WEEEK column name",
  "rule.state": "iterion state",
  "rule.add": "Add rule",
  "rule.remove": "Remove rule {n}: {column} → {state}",
  "rule.up": "Move rule {n} up",
  "rule.down": "Move rule {n} down",
  "rule.empty": "No rules: no task is imported. Cards already linked keep syncing.",
  "rule.incomplete": "Choose both a column name and a state, or remove the rule.",
  "rule.duplicated": "Column {column} repeats rule {n} (state {state}): one column cannot give two states.",
  "rule.noColumn":
    "No column named {column} on any board of the project: the rule does nothing, and tasks in a renamed column count as tasks in a column without a rule. Noticed {when}.",
  "rule.stateGone":
    "State {state} is not on the native board: tasks of this rule wait and are not imported. Waiting now: {n}.",
  "rule.unknownInProject": "The chosen project has no column with this name: the rule would do nothing.",
  "rule.unverified": "The name could not be checked: the list of columns is not loaded or not complete.",
  "rule.allBoards": "Acts on every board of the project: {n}.",
  "rule.partialBoards": "Acts on boards: {boards}. There is no column with this name on: {others}.",
  "union.loading": "Loading column names…",
  "union.empty": "The project has no named columns. You can still type a name.",
  "union.everyBoard": "on every board",
  "union.someBoards": "on {n} of {m} boards",
  "union.boards": "Boards: {boards}",
  "union.showBoards": "Show boards",
  "union.duplicate":
    "Two or more columns with this name on board {board}: import works, moving a task into it is skipped.",
  "union.typed": "Use the typed name {name} (not in the list)",
  "union.incomplete": "The list of column names is incomplete: these boards were not read: {boards}.",
  "union.addedLater":
    "A board added to the project later is covered as soon as it has a column with this name.",
  "filter.label": "Filter by assignee",
  "filter.hint":
    "Only a task assigned to at least one of the chosen members becomes a card; a task with no assignee is not imported. The filter is checked when a card is created: a linked card keeps syncing after the task is reassigned.",
  "filter.members": "Members",
  "filter.add": "Add a member",
  "filter.remove": "Remove member {name}",
  "filter.owner": "token owner",
  "filter.gone": "not in the WEEEK workspace",
  "filter.unnamed": "Member {id}",
  "filter.noMembers": "The filter is on and no member is chosen: no task is imported.",
  "filter.off": "The filter is off: assignees do not matter. The chosen members are kept.",
  "filter.ownerPending": "The token owner is chosen when the binding is created.",
  "filter.ownerMissing": "The token owner is not among the workspace members: choose members yourself.",
  "filter.listEmpty": "The workspace has no members to choose.",
  "filter.summary": "Filter on: {members}",
  "filter.summaryOff": "Filter off",

  // Statuses
  "smap.heading": "Statuses",
  "smap.lead": "Which WEEEK column a card state corresponds to, in both directions.",
  "smap.hint":
    "Moving a card changes the column of its task; moving a task changes the state of its card. The task moves to the column of that name on its own board; if its board has none, or two, the move is skipped and listed below. Names are compared ignoring case and surrounding spaces.",
  "smap.row": "Row {n}",
  "smap.state": "iterion state",
  "smap.column": "WEEEK column name",
  "smap.add": "Add row",
  "smap.remove": "Remove row {state} ↔ {column}",
  "smap.incomplete": "Choose both a state and a column name, or remove the row.",
  "smap.stateDuplicated": "State {state} is already mapped to column {column}.",
  "smap.columnDuplicated": "Column {column} is already mapped to state {state}.",
  "smap.noColumn":
    "No column named {column} on any board: the row is inert. Cards in state {state} without a column: {n}. Noticed {when}.",
  "smap.stateGone": "State {state} is not on the native board: the row is inert. Tasks without a state: {n}.",
  "smap.unknownInProject": "The chosen project has no column with this name: the row would be inert.",
  "smap.duplicateColumn":
    "Two or more columns with this name on board {board}: moving a task there is skipped.",
  "smap.empty":
    "The map is empty: nothing moves between columns in either direction; the other settings work.",
  "smap.unmappedStates": "States without a column",
  "smap.unmappedColumns": "Column names without a state",
  "smap.inertHint":
    "Unmapped states and names are inert: a card in an unmapped state moves nothing in WEEEK, and a task in an unmapped column moves no card.",
  "smap.doneMarker": "Completion column",
  "smap.doneMarkerHint": "A card that moves to done puts its task in the column of this row.",
  "smap.noDone": "No column is mapped to done: a task counts as done in WEEEK only by its completion mark.",
  "smap.markCompleted": "Set the completion mark in WEEEK when a card goes to done",
  "smap.markCompleted.hint":
    "Off by default. When on, a card going to done sets the task's completion mark and Reopen clears it. When off, the sync never touches the mark. Moving the task by the map does not depend on this.",
  "smap.closeCompleted": "Close the card when the task is completed in WEEEK",
  "smap.closeCompleted.hint":
    "On by default. A card that is not in work is moved to done when its task is completed in WEEEK; turning this on closes all such cards at the next pass.",
  "skips.heading": "Moves skipped",
  "skips.lead":
    "The card was moved, but its task was not: its board has no column of that name, or has two. Add the column or rename the extra one; the next pass moves the task.",
  "skips.item": "Task #{task}, board «{board}», column «{column}»: {reason}",
  "skips.absent": "the board has no such column",
  "skips.ambiguous": "the board has two or more such columns",

  // Tags ↔ labels
  "tags.heading": "Tags ↔ labels",
  "tags.lead": "Which WEEEK tags and iterion labels are kept in step, in both directions.",
  "tags.hint":
    "Only mapped tags and labels sync; any other tag or label is never read or changed. Adding and removing go both ways. If both sides changed between two passes, WEEEK wins. A new card gets the labels of the task's mapped tags.",
  "tags.row": "Row {n}",
  "tags.tag": "WEEEK tag",
  "tags.label": "iterion label",
  "tags.add": "Add row",
  "tags.remove": "Remove row {tag} ↔ {label}",
  "tags.idSuffix": "#{id}",
  "tags.empty": "The map is empty: tags and labels are not synced.",
  "tags.listEmpty": "The workspace has no tags.",
  "tags.incomplete": "Choose both a tag and a label, or remove the row.",
  "tags.tagDuplicated": "Tag {tag} is already mapped to label {label}.",
  "tags.labelDuplicated": "Label {label} is already mapped to tag {tag}.",
  "tags.gone":
    "The tag is not in the WEEEK workspace: the row is inert, and the label stays on cards until you remove the row.",
  "tags.trigger":
    "The label {label} starts a bot: any tag set in WEEEK by anyone with access to the project will start it on the card.",
  "tags.triggerNote":
    "A label watched by a bot subscription starts that bot whenever WEEEK sets the tag; the screen cannot know which labels are watched. A subscription that consumes the label is safer.",

  // Comments
  "comments.heading": "Comments",
  "comments.lead":
    "Which comments move between a card and its task. Both directions are off until you turn them on.",
  "comments.fromWeeek": "From WEEEK to iterion",
  "comments.fromWeeek.hint":
    "A new WEEEK comment appears on the linked card signed «WEEEK · name». The name comes from the list of workspace members read when the settings were last saved; an author who joined later is shown by a short id until the next save. When a card is created, the existing comments of its task are copied; later only comments written after you turn this on. Edits and deletions are not synced.",
  "comments.toWeeek": "From iterion to WEEEK",
  "comments.toWeeek.hint":
    "Comments of cards, from people and bots, are written to the task in WEEEK on behalf of the token's owner; the prefix tells who wrote them. Only comments written after you turn this on are sent. Service comments of the dispatcher are not sent.",
  "comments.since": "Comments written since {when} are carried.",
  "comments.prefix": "Prefix template",
  "comments.prefix.hint":
    "Put at the start of every comment sent to WEEEK. Empty means the default; the prefix cannot be turned off. A change affects only comments sent later.",
  "comments.prefix.default": "[iterion · {{bot}}] ",
  "comments.prefix.insert": "Insert {variable}",
  "comments.var.bot": "the bot's name; «human» for a person's comment",
  "comments.var.author": "the author of the comment",
  "comments.var.state": "the card's state when the comment is sent",
  "comments.prefix.escape": "Write four opening braces for a literal pair of braces.",
  "comments.prefix.example":
    "The template [iterion · {{bot}}] gives «[iterion · bugfix] text» for a comment of the bot bugfix.",
  "comments.prefix.onlyTo":
    "The prefix applies only to comments sent to WEEEK; it is kept while that direction is off.",
  "comments.summary": "From WEEEK: {a}. To WEEEK: {b}. Prefix: {prefix}.",
  "comments.summary.off": "Comments are not synced.",

  // State
  "health.partial": "Synced with gaps",
  "banner.partial":
    "The last pass did not process everything: {n}. What failed is repeated at the next pass.",
  "failures.heading": "Not processed in the last pass",
  "failures.board": "Board «{board}» was not read.",
  "failures.task": "A write to task #{task} failed.",
  "failures.comments": "Comments of task #{task} were not read or written.",
  "failures.capability":
    "The call {operation} is switched off for this pass: WEEEK did not answer the way the sync expects.",
  "failures.resource": "The list of WEEEK tags was not read: tags and labels are skipped in this pass.",
  "failures.unknown": "{kind}: {operation}",
  "failures.reason": "Reason: {reason}",
  "failures.detail": "Server message: {message}",
  "class.unknown": "Class {class}",
  "banner.degradedRows":
    "Rows without a column or a state: {n}. They are inert and marked in the blocks Import and Statuses.",
  "banner.skips":
    "Moves skipped because a board has no such column, or two: {n}. The list is in the block Statuses.",
  "status.cursor": "The comment step did not finish task #{task}; the next pass continues from it.",

  // Dialogs, card, violations
  "dialog.enable.title": "Start importing tasks from project «{project}»?",
  "dialog.enable.scopeAll":
    "The first pass reads every board of the project, including boards added later, and creates a card for every unfinished task that lies in a column of the rules and passes the assignee filter, subtasks included; completed tasks are skipped. Rules: {rules}. {filter}. There is no preview: the number of cards equals the number of such tasks.",
  "dialog.enable.scopeNoRules":
    "No import rules are set, so no card is created; cards already linked keep syncing.",
  "dialog.enable.scopeNoMembers":
    "The assignee filter is on and no member is chosen, so no card is created; cards already linked keep syncing.",
  "dialog.enable.copy": "The comments of each task are copied to its new card.",
  "dialog.enable.writes":
    "The sync writes to WEEEK on behalf of the token's owner: columns by the status map and, as set above, the completion mark, tags and comments.",
  "dialog.enable.confirm": "Enable",
  "dialog.project.title": "Switch to project «{project}»?",
  "dialog.project.body":
    "Cards of the previous project stay on the native board as ordinary cards and stop syncing; nothing is deleted. Rules, statuses and tags are kept by name: a name that the new project does not have makes its row inert. The first pass on the new project creates a card for every unfinished task in a column of the rules that passes the filter; a task moved to this project keeps its single card. If you return to the previous project, its cards sync again. There is no preview. The sync writes to WEEEK on behalf of the token's owner.",
  "dialog.project.confirm": "Save and switch",
  "dialog.widen.title": "Import more tasks?",
  "dialog.widen.body":
    "After this save more open tasks of the project qualify for import: {changes}. The next pass of an enabled sync creates a card for every one of them at once. There is no preview.",
  "widen.filterOff": "the assignee filter is turned off",
  "widen.members": "members are added to the filter",
  "widen.rules": "import rules are added",
  "dialog.widen.confirm": "Save",
  "dialog.commentsTo.title": "Write comments to WEEEK?",
  "dialog.commentsTo.body":
    "From the next pass, new comments of linked cards, from people and bots, are written to their tasks in WEEEK on behalf of the token's owner, with the prefix from the template. Comments that existed before you turn this on are not sent. Edits and deletions are not synced.",
  "dialog.commentsTo.confirm": "Save and turn on",
  "card.labels": "Labels kept in step with WEEEK tags: {labels}.",
  "card.comments": "Comments carried between the card and WEEEK: {n}.",
  "violation.member_not_found": "Member {member} is not in the WEEEK workspace.",
  "violation.owner_not_found":
    "The token owner is not among the workspace members: choose members or save an empty list.",
  "violation.tag_not_found": "Tag {tag} is not in the WEEEK workspace.",
  "violation.comment_prefix_invalid": "The prefix template is invalid: {detail}",
} as const;

export type TextKey = keyof typeof EN_TEXTS;

const RU_TEXTS: Record<TextKey, string> = {
  "page.title": "Синхронизация с WEEEK",
  "page.lead":
    "Держит один проект WEEEK и нативную доску в согласии: задачи из выбранных колонок становятся карточками, статусы, теги и комментарии идут по настройкам ниже, а задача, выполненная в WEEEK, закрывает карточку, которая не в работе.",
  "page.back": "К доске",
  "page.team": "Команда: {team}",
  "page.localScope": "Доска этого проекта",
  "page.githubNote":
    "Это не заменяет и не меняет привязку GitHub Projects этой команды: обе могут работать одновременно.",
  "page.githubLink": "Настройки привязки GitHub",
  "board.menu": "Синхронизация с WEEEK…",
  "board.chip.on": "WEEEK: включена",
  "board.chip.off": "WEEEK: выключена",
  "board.chip.attention": "WEEEK: нужно внимание",
  "board.badge.refused": "WEEEK: перемещение отклонено",
  "integrations.pointer":
    "Чтобы синхронизировать с нативной доской проект WEEEK, откройте «Доска» → «Управление» → «Синхронизация с WEEEK».",

  "state.loading": "Загружается состояние синхронизации с WEEEK",
  "state.unsupported":
    "Синхронизация с WEEEK недоступна на этом сервере. Возможно, версия старше: попросите администратора обновить сервер.",
  "state.noTeam": "Выберите команду, чтобы настроить синхронизацию с WEEEK.",
  "state.noBindingViewer":
    "Синхронизация с WEEEK для этой команды не настроена. Её может настроить администратор команды.",
  "state.stale": "Показано состояние на {when}: обновить его не удалось.",
  "state.removedElsewhere": "Привязка WEEEK удалена кем-то другим.",
  "state.changedElsewhere":
    "Привязку изменили в другом месте, пока вы правили настройки. Сохранение заменит эти изменения.",
  "status.heading": "Состояние",
  "status.changed": "Состояние изменилось: {state}",
  "status.asOf": "Состояние на {when}",
  "status.neverPassed": "Проходов ещё не было",
  "status.lastPass": "Последний проход: {when}, {duration}",
  "status.durationUnknown": "длительность неизвестна",
  "status.nextAttempt": "Следующая попытка не раньше {when}",
  "status.streak": "Подряд не удалось проходов: {n}",
  "status.unconfirmed": "WEEEK не подтвердил запись: попытка {n} из 3",
  "status.retrying": "Синхронизация повторит попытку сама.",
  "status.unknown": "неизвестно",
  "status.history": "Записано до выключения синхронизации",
  "status.refusedCards": "Карточки с отказанным перемещением",
  "status.suspendedSince": "Приостановлена с {when}",
  "time.justNow": "только что",
  "time.now": "сейчас",

  "health.disabled": "Выключена",
  "health.waiting": "Ждёт прохода",
  "health.ok": "Синхронизировано",
  "health.pass_error": "Последний проход не удался",
  "health.suspended": "Приостановлена: {reason}",
  "suspend.token": "токен",
  "suspend.write_unconfirmed": "WEEEK не принял запись",
  "counter.created": "Создано",
  "counter.moved": "Перенесено",
  "counter.forced_done": "Принудительно закрыто",
  "counter.conflicts": "Конфликтов",
  "counter.refused": "Отказанные перемещения",
  "counter.errors": "Ошибок",
  "counter.forced_done.hint": "Карточки, закрытые потому, что задача выполнена в WEEEK раньше.",
  "counter.conflicts.hint": "С прошлого прохода сдвинулись обе стороны; победило более новое изменение.",
  "counter.refused.hint":
    "Перемещения из WEEEK, которые синхронизация не применила: выход из Done, спорный выход из Blocked, снятый признак завершения у карточки в Done.",

  "banner.suspended.token":
    "Приостановлена: WEEEK не принял токен. Сохраните новый токен, чтобы возобновить синхронизацию.",
  "banner.suspended.write":
    "Приостановлена: WEEEK подтверждал записи, но изменения не были видны при чтении, три прохода подряд. Проверьте, что владелец токена может править задачи в этом проекте, и возобновите.",
  "resume.sameCause":
    "Если причина осталась, синхронизация снова приостановится на ближайшем проходе.",
  "banner.refused":
    "Карточек с отказанным перемещением: {n}. Задачу в WEEEK вывели из Done или Blocked так, что синхронизация перемещение не применяет: карточка остаётся в своём состоянии, а перенос из Done карточку не переоткрывает — переоткройте её в iterion.",
  "banner.blockerSkips": "Пропущено связей «подзадача блокирует родителя»: {n}.",
  "banner.blockerSkips.item":
    "Задача {task} → родитель {parent}: цикл зависимостей, родитель уже зависит от этой подзадачи.",
  "banner.blockerSkips.more": "и ещё: {n}",
  "token.missingWithBinding":
    "У привязки нет токена: проходы завершаются ошибкой, пока вы его не сохраните.",

  "token.heading": "Токен WEEEK",
  "token.set": "Токен сохранён. Он больше не показывается.",
  "token.notSet": "Токен не сохранён.",
  "token.unknown": "Неизвестно, сохранён ли токен: хранилище секретов не ответило.",
  "token.warning":
    "Операции записи в WEEEK выполняются от имени создателя токена и с его правами. Доски и проекты, недоступные ему, не видны. После сохранения токен не показывается: чтобы сменить его, введите новый.",
  "token.field": "Токен",
  "token.check": "Проверить и сохранить",
  "token.replace": "Заменить токен…",
  "token.checking": "Токен проверяется в WEEEK…",
  "token.saved": "Токен проверен и сохранён.",
  "token.savedResumed": "Токен проверен и сохранён. Приостановка снята, ближайший проход скоро.",
  "action.heading": "Действия",
  "action.create": "Создать привязку",
  "action.save": "Сохранить настройки",
  "action.edit": "Изменить настройки",
  "action.cancel": "Отмена",
  "action.enable": "Включить синхронизацию",
  "action.disable": "Выключить синхронизацию",
  "action.resume": "Возобновить синхронизацию",
  "action.unbind": "Удалить привязку…",
  "action.deleteToken": "Удалить сохранённый токен…",
  "action.loadProjects": "Загрузить проекты",
  "action.retry": "Повторить",
  "action.details": "Подробнее",
  "action.enableNeedsToken": "Сначала сохраните токен.",
  "action.enableNeedsSave": "Сначала сохраните или отмените изменения.",
  "created.next": "Привязка создана и выключена. Включите её, чтобы начать первый проход.",
  "saved": "Настройки сохранены. Они действуют со следующего прохода.",
  "saved.stillSuspended": "Настройки сохранены. Синхронизация по-прежнему приостановлена: возобновите её.",

  "address.project": "Проект",
  "address.choose": "Выберите…",
  "address.needsToken": "Сохраните токен, чтобы загрузить проекты.",
  "address.projectsEmpty": "Владелец токена не видит ни одного проекта в WEEEK.",
  "address.listError": "Список не загрузился.",
  "address.notFound": "не найдено в WEEEK",
  "address.unnamedProject": "Проект №{id}",
  "map.terminal": "терминальное",
  "interval.label": "Опрашивать WEEEK каждые",
  "interval.1": "1 минуту (минимум)",
  "interval.2": "2 минуты (по умолчанию)",
  "interval.5": "5 минут",
  "interval.15": "15 минут",
  "interval.30": "30 минут",
  "interval.60": "60 минут",
  "interval.current": "{seconds} с (текущее)",
  "interval.hint":
    "Изменение на одной стороне доходит до другой на ближайшем проходе: не позже одного интервала плюс время прохода.",

  "problem.token_rejected": "Токен не принят. WEEEK не принял токен: сохраните новый.",
  "problem.forbidden": "Нет доступа. У токена нет доступа к этому в WEEEK: проверьте права владельца токена.",
  "problem.unavailable": "WEEEK недоступен: сеть, тайм-аут или ошибка сервера.",
  "problem.rate_limited": "Лимит запросов. Достигнут лимит запросов WEEEK: подождите немного и повторите.",
  "problem.not_found": "Не найдено. В WEEEK нет такого проекта.",
  "problem.request_rejected": "Запрос отклонён. WEEEK отклонил запрос чтения.",
  "problem.weeek_refused": "WEEEK ответил отказом на запрос чтения.",
  "problem.bad_response":
    "Ответ не по контракту. WEEEK ответил так, что синхронизация не может использовать ответ.",
  "problem.write_unconfirmed":
    "Запись в WEEEK не подтверждена. Изменение не видно в WEEEK при чтении после записи.",
  "problem.address_mismatch":
    "Адрес API WEEEK не совпадает с тем, для которого сохранён токен: сохраните токен заново.",
  "problem.client_misconfigured":
    "Ошибка настройки клиента. Синхронизация не смогла отправить запрос: неверен адрес API WEEEK, сохранённый для токена адрес или переменная окружения сервера; какая именно — названо в сообщении ошибки.",
  "problem.token_not_set": "Для этой команды не сохранён токен WEEEK: сначала сохраните токен.",
  "problem.token_unreadable": "Сохранённый токен не открывается: сохраните его заново.",
  "problem.secrets_unavailable": "Хранилище секретов недоступно: повторите позже.",
  "problem.native_board_failed": "Нативная доска не прочиталась или не записалась во время прохода.",
  "problem.internal_error": "Проход завершился внутренней ошибкой.",
  "problem.store_unavailable": "Хранилище привязок недоступно: повторите позже.",
  "problem.file_busy": "Файл привязки занят: повторите через мгновение.",
  "problem.file_unreadable": "Файл привязки не читается или записан более новой версией.",
  "problem.native_board_unavailable":
    "Состояния нативной доски не прочитались, ничего не сохранено: повторите.",
  "error.tokenShape": "У токена недопустимая форма: {detail}",
  "error.invalidRequest": "Запрос не принят: {detail}",
  "error.validation": "Настройки не сохранены. Проблем: {n}",
  "error.forbidden":
    "У вас нет доступа: менять синхронизацию с WEEEK могут администраторы команды, а видеть — участники.",
  "error.unknownTeam": "Такой команды нет.",
  "error.bindingNotFound": "Привязки больше нет. Экран обновлён, введённое сохранено.",
  "error.bindingExists":
    "У этой команды уже есть привязка WEEEK. Экран обновлён: введённое сохранено, сохранение применит его к существующей привязке.",
  "error.network":
    "Сервер недоступен. Действие могло примениться: состояние перечитывается.",
  "error.unknownCode": "{message}",
  "violation.interval_too_long": "Интервал больше серверного предела в 315360000 секунд.",
  "violation.project_not_found": "Выбранного проекта нет в списке проектов этого токена.",
  "violation.state_not_on_board": "Состояния {state} нет на нативной доске.",

  "card.link": "Связана с задачей WEEEK {task}; статус переносится на её доске №{board}.",
  "card.refused": "Перемещение из WEEEK отклонено.",
  "card.refused.at": "Замечено {when}",
  "reason.fromDone":
    "Задачу в WEEEK вывели из Done. Карточка остаётся в Done: чтобы двигать её дальше, переоткройте её в iterion.",
  "reason.completed":
    "Карточка в Blocked, а задача выполнена в WEEEK, поэтому карточка не переоткрывается.",
  "reason.alsoMoved":
    "С прошлого прохода сдвинулись и карточка, и задача: карточка остаётся в Blocked.",
  "reason.boardRefused": "Доска отказала в переоткрытии карточки.",
  "dialog.unbind.title": "Удалить привязку WEEEK?",
  "dialog.unbind.confirm": "Удалить привязку",
  "dialog.deleteToken.title": "Удалить сохранённый токен WEEEK?",
  "dialog.deleteToken.confirm": "Удалить токен",

  "hint.forcedDone.title": "Выполнено в WEEEK раньше.",
  "hint.forcedDone":
    "При включённой настройке «Закрывать карточку, если задачу отметили выполненной в WEEEK»: если задача выполнена в WEEEK раньше, чем в iterion — у неё стоит отметка «выполнена» или она лежит в колонке, названной в строке карты для done, — а карточка не в работе (inbox, backlog, ready или waiting_deps), карточка закрывается принудительно: переходит в done с причиной weeek_completed независимо от остальной карты. В WEEEK при этом ничего не пишется. Карточки в in_progress, awaiting_input, review, blocked и done это правило не трогает. Выход из done синхронизация не откатывает: перенос задачи из колонки done или снятие отметки «выполнена» в WEEEK карточку не переоткрывает, а задача возвращается в состояние карточки. Чтобы вернуть карточку в работу, переоткройте её в iterion. При выключенной настройке правило не работает; перенос задачи в колонку done по-прежнему двигает её карточку по карте.",
  "dialog.unbind":
    "Привязка и сохранённый токен удаляются, синхронизация прекращается. Карточки и их связи с задачами WEEEK остаются на доске и перестают синхронизироваться; связи снова станут активными, если позже привязать тот же проект. Чтобы вернуть синхронизацию, токен нужно ввести заново.",
  "dialog.deleteToken":
    "Сохранённый токен удаляется. Привязки ещё нет, поэтому больше ничего не меняется. Чтобы продолжить настройку, введите токен заново.",

  // Blocks, lists, values
  "block.needsToken": "Сначала сохраните токен.",
  "block.needsProject": "Сначала выберите проект.",
  "block.problems": "Проблем в этом блоке: {n}",
  "states.unavailable":
    "Состояния нативной доски не прочитались, поэтому правила импорта и карту статусов сейчас править нельзя.",
  "list.loading": "Список загружается…",
  "list.showAll": "Показать все: {n}",
  "list.showLess": "Показать меньше",
  "list.search": "Поиск…",
  "list.noMatches": "Ничего не найдено",
  "common.on": "включено",
  "common.off": "выключено",

  // Connection
  "conn.heading": "Подключение",
  "conn.hint":
    "Синхронизация работает со всеми досками проекта, в том числе добавленными позже: доска не выбирается.",
  "conn.change": "Сменить проект",
  "conn.project": "Проект",
  "banner.suspended.project":
    "Приостановлена: выбранного проекта больше нет в списке, который WEEEK отдаёт для этого токена. Смените проект либо возобновите, если доступ вернули.",
  "suspend.project_unavailable": "проект недоступен",
  "problem.project_unavailable": "Выбранного проекта больше нет в WEEEK.",

  // Import
  "import.heading": "Импорт",
  "import.lead": "Какие задачи проекта становятся карточками и в каком состоянии.",
  "rule.heading": "Правила: колонка → состояние",
  "rule.hint":
    "Задача в колонке, названной в правиле, становится карточкой в состоянии правила. Задача в колонке без правила не импортируется. Правило действует на колонку с таким названием на любой доске проекта.",
  "rule.order":
    "Если задача стоит в нескольких колонках разных досок, побеждает первое подходящее правило списка. Порядок меняют стрелками.",
  "rule.compare": "Названия сравниваются без учёта регистра и крайних пробелов.",
  "rule.row": "Правило {n}",
  "rule.column": "Название колонки WEEEK",
  "rule.state": "Состояние iterion",
  "rule.add": "Добавить правило",
  "rule.remove": "Удалить правило {n}: {column} → {state}",
  "rule.up": "Поднять правило {n}",
  "rule.down": "Опустить правило {n}",
  "rule.empty":
    "Правил нет: ни одна задача не импортируется. Уже связанные карточки продолжают синхронизироваться.",
  "rule.incomplete": "Выберите и название колонки, и состояние или удалите правило.",
  "rule.duplicated":
    "Колонка {column} повторяет правило {n} (состояние {state}): одна колонка не может дать два состояния.",
  "rule.noColumn":
    "Колонки с названием {column} нет ни на одной доске проекта: правило ничего не делает, а задачи в переименованной колонке считаются задачами в колонке без правила. Замечено {when}.",
  "rule.stateGone":
    "Состояния {state} нет на нативной доске: задачи этого правила ждут и не импортируются. Ждут сейчас: {n}.",
  "rule.unknownInProject": "В выбранном проекте нет колонки с таким названием: правило ничего бы не делало.",
  "rule.unverified": "Название не удалось проверить: список колонок не загружен или неполон.",
  "rule.allBoards": "Действует на всех досках проекта: {n}.",
  "rule.partialBoards": "Действует на досках: {boards}. На досках {others} колонки с таким названием нет.",
  "union.loading": "Загружаются названия колонок…",
  "union.empty": "В проекте нет колонок с названиями. Название можно ввести вручную.",
  "union.everyBoard": "на всех досках",
  "union.someBoards": "на {n} из {m} досок",
  "union.boards": "Доски: {boards}",
  "union.showBoards": "Показать доски",
  "union.duplicate":
    "Две и больше колонок с таким названием на доске {board}: импорт работает, перенос задачи в такую колонку пропускается.",
  "union.typed": "Использовать введённое название {name} (нет в списке)",
  "union.incomplete": "Список названий колонок неполон: не прочитаны доски: {boards}.",
  "union.addedLater":
    "Доска, добавленная в проект позже, подхватывается, как только на ней появится колонка с таким названием.",
  "filter.label": "Фильтр по исполнителю",
  "filter.hint":
    "Карточку получает только задача, у которой среди исполнителей есть хотя бы один выбранный участник; задача без исполнителя не импортируется. Фильтр проверяется при создании карточки: связанная карточка продолжает синхронизироваться после переназначения задачи.",
  "filter.members": "Участники",
  "filter.add": "Добавить участника",
  "filter.remove": "Убрать участника {name}",
  "filter.owner": "владелец токена",
  "filter.gone": "нет в рабочем пространстве WEEEK",
  "filter.unnamed": "Участник {id}",
  "filter.noMembers": "Фильтр включён, а участники не выбраны: ни одна задача не импортируется.",
  "filter.off": "Фильтр выключен: исполнители не важны. Выбранные участники сохраняются.",
  "filter.ownerPending": "Владелец токена будет выбран при создании привязки.",
  "filter.ownerMissing":
    "Владельца токена нет среди участников рабочего пространства: выберите участников сами.",
  "filter.listEmpty": "В рабочем пространстве нет участников для выбора.",
  "filter.summary": "Фильтр включён: {members}",
  "filter.summaryOff": "Фильтр выключен",

  // Statuses
  "smap.heading": "Статусы",
  "smap.lead": "Какой колонке WEEEK соответствует состояние карточки, в обе стороны.",
  "smap.hint":
    "Перенос карточки меняет колонку задачи, перенос задачи меняет состояние карточки. Задача переносится в колонку с этим названием на своей доске; если на её доске такой колонки нет или их две, перенос пропускается и показан ниже. Названия сравниваются без учёта регистра и крайних пробелов.",
  "smap.row": "Строка {n}",
  "smap.state": "Состояние iterion",
  "smap.column": "Название колонки WEEEK",
  "smap.add": "Добавить строку",
  "smap.remove": "Удалить строку {state} ↔ {column}",
  "smap.incomplete": "Выберите и состояние, и название колонки или удалите строку.",
  "smap.stateDuplicated": "Состояние {state} уже сопоставлено с колонкой {column}.",
  "smap.columnDuplicated": "Колонка {column} уже сопоставлена с состоянием {state}.",
  "smap.noColumn":
    "Колонки с названием {column} нет ни на одной доске: строка не действует. Карточек в состоянии {state} без колонки: {n}. Замечено {when}.",
  "smap.stateGone": "Состояния {state} нет на нативной доске: строка не действует. Задач без состояния: {n}.",
  "smap.unknownInProject": "В выбранном проекте нет колонки с таким названием: строка не действовала бы.",
  "smap.duplicateColumn":
    "Две и больше колонок с таким названием на доске {board}: перенос задачи в такую колонку пропускается.",
  "smap.empty":
    "Карта пуста: между колонками ничего не переносится ни в одну сторону; остальные настройки работают.",
  "smap.unmappedStates": "Состояния без колонки",
  "smap.unmappedColumns": "Названия колонок без состояния",
  "smap.inertHint":
    "Несопоставленное инертно: карточка в несопоставленном состоянии ничего не двигает в WEEEK, а задача в несопоставленной колонке не двигает карточку.",
  "smap.doneMarker": "Колонка завершения",
  "smap.doneMarkerHint": "Карточка, перешедшая в done, переносит задачу в колонку этой строки.",
  "smap.noDone":
    "Ни одна колонка не сопоставлена с done: задача считается выполненной в WEEEK только по отметке «выполнена».",
  "smap.markCompleted": "Ставить в WEEEK отметку «выполнена», когда карточка уходит в done",
  "smap.markCompleted.hint":
    "По умолчанию выключено. Когда включено, уход карточки в done ставит отметку «выполнена», а переоткрытие её снимает. Когда выключено, синхронизация отметку не трогает. Перенос задачи по карте от этого не зависит.",
  "smap.closeCompleted": "Закрывать карточку, если задачу отметили выполненной в WEEEK",
  "smap.closeCompleted.hint":
    "По умолчанию включено. Карточка, которая не в работе, переходит в done, когда задачу выполнили в WEEEK; включение закрывает все такие карточки на ближайшем проходе.",
  "skips.heading": "Пропущенные переносы",
  "skips.lead":
    "Карточка перенесена, а её задача нет: на её доске нет колонки с таким названием или их две. Добавьте колонку или переименуйте лишнюю; ближайший проход перенесёт задачу.",
  "skips.item": "Задача №{task}, доска «{board}», колонка «{column}»: {reason}",
  "skips.absent": "на доске нет такой колонки",
  "skips.ambiguous": "на доске две и больше таких колонок",

  // Tags ↔ labels
  "tags.heading": "Теги ↔ метки",
  "tags.lead": "Какие теги WEEEK и метки iterion согласуются, в обе стороны.",
  "tags.hint":
    "Синхронизируются только сопоставленные теги и метки; остальные не читаются и не меняются. Добавление и снятие идут в обе стороны. Если за проход изменились обе стороны, побеждает WEEEK. Новая карточка получает метки по сопоставленным тегам задачи.",
  "tags.row": "Строка {n}",
  "tags.tag": "Тег WEEEK",
  "tags.label": "Метка iterion",
  "tags.add": "Добавить строку",
  "tags.remove": "Удалить строку {tag} ↔ {label}",
  "tags.idSuffix": "№{id}",
  "tags.empty": "Карта пуста: теги и метки не синхронизируются.",
  "tags.listEmpty": "В рабочем пространстве нет тегов.",
  "tags.incomplete": "Выберите и тег, и метку или удалите строку.",
  "tags.tagDuplicated": "Тег {tag} уже сопоставлен с меткой {label}.",
  "tags.labelDuplicated": "Метка {label} уже сопоставлена с тегом {tag}.",
  "tags.gone":
    "Тега нет в рабочем пространстве WEEEK: строка не действует, а метка остаётся на карточках, пока вы не удалите строку.",
  "tags.trigger":
    "Метка {label} запускает бота: тег, поставленный в WEEEK любым, у кого есть доступ к проекту, запустит его на карточке.",
  "tags.triggerNote":
    "Метка, за которой следит подписка бота, запускает бота каждый раз, когда WEEEK ставит тег; экран не знает, за какими метками следят. Безопаснее подписка с одноразовостью.",

  // Comments
  "comments.heading": "Комментарии",
  "comments.lead":
    "Какие комментарии переносятся между карточкой и задачей. Оба направления выключены, пока вы их не включите.",
  "comments.fromWeeek": "Из WEEEK в iterion",
  "comments.fromWeeek.hint":
    "Новый комментарий WEEEK появляется на связанной карточке с подписью «WEEEK · имя». Имя берётся из списка участников рабочего пространства, прочитанного при последнем сохранении настроек; автор, появившийся позже, подписан коротким идентификатором до следующего сохранения. При создании карточки копируются существующие комментарии задачи; дальше — только написанные после включения. Правки и удаления не синхронизируются.",
  "comments.toWeeek": "Из iterion в WEEEK",
  "comments.toWeeek.hint":
    "Комментарии карточек, людей и ботов, пишутся в задачу в WEEEK от имени владельца токена; префикс показывает, кто их написал. Уходят только комментарии, написанные после включения. Служебные комментарии диспетчера не уходят.",
  "comments.since": "Переносятся комментарии, написанные с {when}.",
  "comments.prefix": "Шаблон префикса",
  "comments.prefix.hint":
    "Ставится в начало каждого комментария, уходящего в WEEEK. Пусто — умолчание; отключить префикс нельзя. Смена влияет только на комментарии, которые уйдут позже.",
  "comments.prefix.default": "[iterion · {{bot}}] ",
  "comments.prefix.insert": "Вставить {variable}",
  "comments.var.bot": "имя бота; у комментария человека — «human»",
  "comments.var.author": "автор комментария",
  "comments.var.state": "состояние карточки на момент отправки",
  "comments.prefix.escape": "Чтобы получить буквальные две фигурные скобки, напишите четыре открывающих.",
  "comments.prefix.example":
    "Шаблон [iterion · {{bot}}] даёт «[iterion · bugfix] текст» для комментария бота bugfix.",
  "comments.prefix.onlyTo":
    "Префикс относится только к комментариям, уходящим в WEEEK; пока направление выключено, он сохраняется.",
  "comments.summary": "Из WEEEK: {a}. В WEEEK: {b}. Префикс: {prefix}.",
  "comments.summary.off": "Комментарии не синхронизируются.",

  // State
  "health.partial": "Синхронизировано с пропусками",
  "banner.partial": "Последний проход обработал не всё: {n}. Неудавшееся повторится на следующем проходе.",
  "failures.heading": "Не обработано в последнем проходе",
  "failures.board": "Доска «{board}» не прочитана.",
  "failures.task": "Запись по задаче №{task} не удалась.",
  "failures.comments": "Комментарии задачи №{task} не прочитаны или не записаны.",
  "failures.capability":
    "Вызов {operation} отключён на этот проход: WEEEK ответил не так, как ждёт синхронизация.",
  "failures.resource": "Список тегов WEEEK не прочитан: теги и метки в этом проходе пропущены.",
  "failures.unknown": "{kind}: {operation}",
  "failures.reason": "Причина: {reason}",
  "failures.detail": "Сообщение сервера: {message}",
  "class.unknown": "Класс {class}",
  "banner.degradedRows":
    "Строк без колонки или без состояния: {n}. Они не действуют и отмечены в блоках «Импорт» и «Статусы».",
  "banner.skips":
    "Пропущено переносов из-за того, что на доске нет такой колонки или их две: {n}. Список — в блоке «Статусы».",
  "status.cursor": "Шаг комментариев не обработал задачу №{task} целиком; следующий проход продолжит с неё.",

  // Dialogs, card, violations
  "dialog.enable.title": "Начать импорт задач проекта «{project}»?",
  "dialog.enable.scopeAll":
    "Первый проход читает все доски проекта, в том числе добавленные позже, и создаёт карточку для каждой незавершённой задачи, которая лежит в колонке из правил и проходит фильтр по исполнителю, включая подзадачи; завершённые задачи пропускаются. Правила: {rules}. {filter}. Предпросмотра нет: число карточек равно числу таких задач.",
  "dialog.enable.scopeNoRules":
    "Правил импорта нет, поэтому карточки не создаются; уже связанные карточки продолжают синхронизироваться.",
  "dialog.enable.scopeNoMembers":
    "Фильтр по исполнителю включён, а участники не выбраны, поэтому карточки не создаются; уже связанные карточки продолжают синхронизироваться.",
  "dialog.enable.copy": "Комментарии каждой задачи копируются на её новую карточку.",
  "dialog.enable.writes":
    "Синхронизация пишет в WEEEK от имени владельца токена: колонки по карте статусов и, как настроено выше, отметку «выполнена», теги и комментарии.",
  "dialog.enable.confirm": "Включить",
  "dialog.project.title": "Перейти на проект «{project}»?",
  "dialog.project.body":
    "Карточки прежнего проекта остаются на нативной доске обычными карточками и перестают синхронизироваться; ничего не удаляется. Правила, статусы и теги хранятся по названию: название, которого нет в новом проекте, делает строку недействующей. Первый проход на новом проекте создаёт карточку для каждой незавершённой задачи в колонке из правил, прошедшей фильтр; задача, перенесённая в этот проект, остаётся при своей единственной карточке. Если вернуться на прежний проект, его карточки снова синхронизируются. Предпросмотра нет. Синхронизация пишет в WEEEK от имени владельца токена.",
  "dialog.project.confirm": "Сохранить и перейти",
  "dialog.widen.title": "Импортировать больше задач?",
  "dialog.widen.body":
    "После этого сохранения под импорт подходит больше открытых задач проекта: {changes}. Ближайший проход включённой синхронизации создаст карточки сразу для всех. Предпросмотра нет.",
  "widen.filterOff": "фильтр по исполнителю выключен",
  "widen.members": "в фильтр добавлены участники",
  "widen.rules": "добавлены правила импорта",
  "dialog.widen.confirm": "Сохранить",
  "dialog.commentsTo.title": "Писать комментарии в WEEEK?",
  "dialog.commentsTo.body":
    "С ближайшего прохода новые комментарии связанных карточек, людей и ботов, пишутся в их задачи в WEEEK от имени владельца токена с префиксом по шаблону. Комментарии, существовавшие до включения, не уходят. Правки и удаления не синхронизируются.",
  "dialog.commentsTo.confirm": "Сохранить и включить",
  "card.labels": "Метки, согласованные с тегами WEEEK: {labels}.",
  "card.comments": "Комментариев перенесено между карточкой и WEEEK: {n}.",
  "violation.member_not_found": "Участника {member} нет в рабочем пространстве WEEEK.",
  "violation.owner_not_found":
    "Владельца токена нет среди участников рабочего пространства: выберите участников или сохраните пустой список.",
  "violation.tag_not_found": "Тега {tag} нет в рабочем пространстве WEEEK.",
  "violation.comment_prefix_invalid": "Шаблон префикса недопустим: {detail}",
};

type Prefixed<T> = { [K in keyof T as `weeek.${K & string}`]: T[K] };

function prefixed<T extends Record<string, string>>(set: T): Prefixed<T> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(set)) out[`weeek.${k}`] = v;
  return out as Prefixed<T>;
}

/** The catalog: both sets under the full `weeek.<group>.<name>` keys. */
export const WEEEK_CATALOG: Record<Lang, Record<string, string>> = {
  en: prefixed(EN_TEXTS),
  ru: prefixed(RU_TEXTS),
};

/** The unprefixed keys, as the spec's tables write them. */
export const TEXT_KEYS = Object.keys(EN_TEXTS) as TextKey[];

export type TextParams = Record<string, string | number>;

/**
 * Fills `{name}` placeholders. A placeholder with no value stays as written —
 * a visible gap beats an empty hole.
 */
export function fill(template: string, params?: TextParams): string {
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (whole, name: string) =>
    Object.prototype.hasOwnProperty.call(params, name) ? String(params[name]) : whole,
  );
}

/**
 * The text of a key (without the `weeek.` prefix) in a language. A key the
 * catalog does not know comes back as itself — never empty, so a missing text
 * is visible rather than a blank control.
 */
export function weeekText(lang: Lang, key: string, params?: TextParams): string {
  const full = `weeek.${key}`;
  const template = WEEEK_CATALOG[lang][full];
  return template === undefined ? full : fill(template, params);
}

/** The language of the screen: the studio's interface language, English today (ОВ-9.2). */
export const SCREEN_LANG: Lang = "en";

/** `t` for the screen: the English set while the studio has no interface language. */
export function t(key: TextKey, params?: TextParams): string {
  return weeekText(SCREEN_LANG, key, params);
}

/** Free-form variant for keys composed at run time (a class, a code); unknown keys are visible. */
export function tDynamic(key: string, params?: TextParams): string {
  return weeekText(SCREEN_LANG, key, params);
}

/** Whether the catalog has this unprefixed key. */
export function hasText(key: string): boolean {
  return Object.prototype.hasOwnProperty.call(WEEEK_CATALOG.en, `weeek.${key}`);
}
