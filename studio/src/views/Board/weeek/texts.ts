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
// `map.row` ("Row N", the group label of a map row), `map.terminal` (the mark
// of a terminal state in the state lists), `entry.heading` (the title of the
// entry-state block) and `action.heading` (the hidden title of the actions
// block) are the same kind: the spec's text and the mockups use them, the
// tables do not list them.

export type Lang = "en" | "ru";

const EN_TEXTS = {
  // Page and entry points
  "page.title": "WEEEK sync",
  "page.lead":
    "Keeps one WEEEK board and the native board in step: new tasks become cards, moves go both ways along the map, and a task completed in WEEEK closes a card that is not in work.",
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
    "To sync a WEEEK board with the native board instead, open Board → Manage → WEEEK sync.",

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
  "suspend.board_unavailable": "project or board unavailable",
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
  "banner.suspended.board":
    "Suspended: the selected project or board is no longer in the list WEEEK returns for this token. Change the project or board, or resume if access was restored.",
  "banner.suspended.write":
    "Suspended: WEEEK confirmed writes but the changes were not visible when read back, three passes in a row. Check that the token's creator may edit tasks on this board, then resume.",
  "resume.sameCause": "If the cause is still there, the sync suspends again at the next pass.",
  "banner.degradedColumn":
    "Row {state} ↔ {column} is inert: the column is no longer on the WEEEK board. Cards without a column: {n}. Fix the map.",
  "banner.degradedState":
    "Row {state} ↔ {column} is inert: the state is not on the native board. Tasks without a state: {n}. Fix the map.",
  "banner.degradedEntry":
    "The entry state {state} is not on the native board: new cards are not created until you choose another.",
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

  // Project, board, map, entry state, interval
  "address.heading": "Project and board",
  "address.project": "Project",
  "address.board": "Board",
  "address.choose": "Choose…",
  "address.change": "Change project or board",
  "address.needsToken": "Save a token to load projects.",
  "address.projectsEmpty": "The token's creator sees no projects in WEEEK.",
  "address.boardsEmpty": "This project has no boards visible to the token's creator.",
  "address.listError": "The list could not be loaded.",
  "address.private": "private",
  "address.notFound": "not found in WEEEK",
  "address.unnamedProject": "Project #{id}",
  "address.unnamedBoard": "Board #{id}",
  "map.heading": "Column map",
  "map.state": "iterion state",
  "map.column": "WEEEK column",
  "map.add": "Add row",
  "map.row": "Row {n}",
  "map.terminal": "terminal",
  "map.remove": "Remove row {state} ↔ {column}",
  "map.rowIncomplete": "Choose both a state and a column, or remove the row.",
  "map.stateDuplicated": "State {state} is already mapped to column {column}.",
  "map.columnDuplicated": "Column {column} is already mapped to state {state}.",
  "map.columnMissing": "column missing in WEEEK",
  "map.stateMissing": "state not on the native board",
  "map.unmappedStates": "States without a column",
  "map.unmappedColumns": "Columns without a state",
  "map.inertHint":
    "Unmapped states and columns are inert: a card in an unmapped state moves nothing in WEEEK, and a task in an unmapped column moves no card. Tasks are still imported, and a task completed in WEEEK still closes its card.",
  "map.empty":
    "The map is empty: tasks are imported and cards are closed when a task is completed in WEEEK, but nothing is moved between columns.",
  "map.doneMarker": "Completion column",
  "map.doneMarkerHint":
    "Tasks lying in this column count as done in WEEEK; a card that moves to done puts its task here and sets the completion flag.",
  "map.noDone":
    "No column is mapped to done: a task counts as done in WEEEK only by its completion flag.",
  "map.boardChanged":
    "The map belongs to the previous board. Choose a column on the new board for each row, or remove the row. Columns are not matched by name.",
  "map.statesUnavailable":
    "The states of the native board could not be read, so the map and the entry state cannot be edited now.",
  "entry.heading": "Entry state and interval",
  "entry.label": "Entry state for new cards",
  "entry.hint":
    "Cards created from new WEEEK tasks start here. Changing it affects only cards created later.",
  "entry.terminal": "{state} is a terminal state: new cards start there and leave it only by a reopen.",
  "entry.missing": "not on the native board",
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
    "No access. The token has no access to this in WEEEK: check the permissions of the token's creator.",
  "problem.unavailable": "WEEEK unavailable: network, timeout or a server error.",
  "problem.rate_limited": "Rate limit. WEEEK rate limit reached: wait a little before trying again.",
  "problem.not_found": "Not found. WEEEK has no such project or board.",
  "problem.request_rejected": "Request rejected. WEEEK rejected a read request.",
  "problem.weeek_refused": "WEEEK answered with a failure to a read request.",
  "problem.bad_response": "Unexpected response. WEEEK answered in a way the sync cannot use.",
  "problem.write_unconfirmed":
    "Write not confirmed. The change was not visible in WEEEK when read back.",
  "problem.board_unavailable": "The selected project or board is no longer available in WEEEK.",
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
  "violation.board_not_in_project": "The selected board is not in the selected project.",
  "violation.column_not_on_board": "Column {column} is not on the selected board.",
  "violation.state_not_on_board": "State {state} is not on the native board.",

  // Card and dialogs
  "card.link": "Linked to WEEEK task {task} on board {board}.",
  "card.inert": "The link is to a task of another board: it is not syncing.",
  "card.refused": "A move from WEEEK was refused.",
  "card.refused.at": "Noticed {when}",
  "reason.fromDone":
    "WEEEK moved the task out of Done. The card stays Done: reopen it in iterion to move it on.",
  "reason.completed":
    "The card is Blocked and the task is completed in WEEEK, so the card is not reopened.",
  "reason.alsoMoved": "Both the card and the task moved since the last pass: the card stays Blocked.",
  "reason.boardRefused": "The board refused to reopen the card.",
  "dialog.import.confirm": "Save and continue",
  "dialog.import.enable": "Enable",
  "dialog.unbind.title": "Remove the WEEEK binding?",
  "dialog.unbind.confirm": "Remove binding",
  "dialog.deleteToken.title": "Delete the saved WEEEK token?",
  "dialog.deleteToken.confirm": "Delete token",

  // Texts longer than two sentences
  "hint.forcedDone.title": "Done in WEEEK first.",
  "hint.forcedDone":
    "If a task is completed in WEEEK before it is in iterion — its completion flag is set, or it lies in the column mapped to done — and its card is not in work (inbox, backlog, ready or waiting_deps), the card is force-closed: it moves to done with the reason weeek_completed, whatever the map says. WEEEK is not written to. Cards in in_progress, awaiting_input, review, blocked and done are not touched. Leaving done is never rolled back by the sync: moving the task out of the done column, or clearing its completion flag in WEEEK, does not reopen the card, and the task is set back to the card's state. To put the card back to work, reopen it in iterion.",
  "dialog.import.title": "Create cards from every open task on this board?",
  "dialog.import.firstEnable":
    "The first pass creates a card in {entry} for every unfinished task of board «{board}», subtasks included; completed tasks are skipped. There is no preview: the number of cards equals the number of open tasks on the board. The sync writes to WEEEK on behalf of the token's creator.",
  "dialog.import.boardChange":
    "You are switching to board «{board}». Cards of the previous board stay on the native board as ordinary cards and stop syncing; nothing is deleted. The first pass on the new board creates a card in {entry} for every unfinished task on it, subtasks included, and a task that is on both boards gets a second card. If you return to the previous board, its old cards sync again. There is no preview. The sync writes to WEEEK on behalf of the token's creator.",
  "dialog.unbind":
    "The binding and the saved token are deleted and the sync stops. Cards and their links to WEEEK tasks stay on the board and stop syncing; the links become active again if you later bind the same board. To use the sync again, enter a token again.",
  "dialog.deleteToken":
    "The saved token is deleted. There is no binding yet, so nothing else changes. Enter a token again to continue the setup.",
} as const;

export type TextKey = keyof typeof EN_TEXTS;

const RU_TEXTS: Record<TextKey, string> = {
  "page.title": "Синхронизация с WEEEK",
  "page.lead":
    "Держит одну доску WEEEK и нативную доску в согласии: новые задачи становятся карточками, перемещения идут в обе стороны по карте, а задача, выполненная в WEEEK, закрывает карточку, которая не в работе.",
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
    "Чтобы синхронизировать с нативной доской доску WEEEK, откройте «Доска» → «Управление» → «Синхронизация с WEEEK».",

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
  "suspend.board_unavailable": "проект или доска недоступны",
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
  "banner.suspended.board":
    "Приостановлена: выбранного проекта или доски больше нет в списке, который WEEEK отдаёт для этого токена. Смените проект или доску либо возобновите, если доступ вернули.",
  "banner.suspended.write":
    "Приостановлена: WEEEK подтверждал записи, но изменения не были видны при чтении, три прохода подряд. Проверьте, что создатель токена может править задачи на этой доске, и возобновите.",
  "resume.sameCause":
    "Если причина осталась, синхронизация снова приостановится на ближайшем проходе.",
  "banner.degradedColumn":
    "Строка {state} ↔ {column} не действует: столбца больше нет на доске WEEEK. Карточек без столбца: {n}. Исправьте карту.",
  "banner.degradedState":
    "Строка {state} ↔ {column} не действует: состояния нет на нативной доске. Задач без состояния: {n}. Исправьте карту.",
  "banner.degradedEntry":
    "Входного состояния {state} нет на нативной доске: новые карточки не создаются, пока вы не выберете другое.",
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

  "address.heading": "Проект и доска",
  "address.project": "Проект",
  "address.board": "Доска",
  "address.choose": "Выберите…",
  "address.change": "Сменить проект или доску",
  "address.needsToken": "Сохраните токен, чтобы загрузить проекты.",
  "address.projectsEmpty": "Создатель токена не видит ни одного проекта в WEEEK.",
  "address.boardsEmpty": "В проекте нет досок, видимых создателю токена.",
  "address.listError": "Список не загрузился.",
  "address.private": "личная",
  "address.notFound": "не найдено в WEEEK",
  "address.unnamedProject": "Проект №{id}",
  "address.unnamedBoard": "Доска №{id}",
  "map.heading": "Карта «состояние ↔ столбец»",
  "map.state": "Состояние iterion",
  "map.column": "Столбец WEEEK",
  "map.add": "Добавить строку",
  "map.row": "Строка {n}",
  "map.terminal": "терминальное",
  "map.remove": "Удалить строку {state} ↔ {column}",
  "map.rowIncomplete": "Выберите и состояние, и столбец или удалите строку.",
  "map.stateDuplicated": "Состояние {state} уже сопоставлено со столбцом {column}.",
  "map.columnDuplicated": "Столбец {column} уже сопоставлен с состоянием {state}.",
  "map.columnMissing": "столбца нет в WEEEK",
  "map.stateMissing": "состояния нет на нативной доске",
  "map.unmappedStates": "Состояния без столбца",
  "map.unmappedColumns": "Столбцы без состояния",
  "map.inertHint":
    "Несопоставленное инертно: карточка в несопоставленном состоянии ничего не двигает в WEEEK, а задача в несопоставленном столбце не двигает карточку. Задачи всё равно импортируются, а выполненная в WEEEK задача всё равно закрывает карточку.",
  "map.empty":
    "Карта пуста: задачи импортируются и карточки закрываются, когда задача выполнена в WEEEK, но между столбцами ничего не переносится.",
  "map.doneMarker": "Столбец завершения",
  "map.doneMarkerHint":
    "Задачи в этом столбце считаются выполненными в WEEEK; карточка, перешедшая в done, переносит задачу сюда и ставит признак завершения.",
  "map.noDone":
    "Ни один столбец не сопоставлен с done: задача считается выполненной в WEEEK только по признаку завершения.",
  "map.boardChanged":
    "Карта относится к прежней доске. Выберите для каждой строки столбец новой доски или удалите строку. Столбцы по названию не подбираются.",
  "map.statesUnavailable":
    "Состояния нативной доски не прочитались, поэтому карту и входное состояние сейчас править нельзя.",
  "entry.heading": "Входное состояние и интервал",
  "entry.label": "Входное состояние новых карточек",
  "entry.hint":
    "Карточки из новых задач WEEEK создаются здесь. Смена касается только карточек, созданных позже.",
  "entry.terminal":
    "{state} — терминальное состояние: новые карточки создаются в нём и выходят из него только переоткрытием.",
  "entry.missing": "нет на нативной доске",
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
  "problem.forbidden":
    "Нет доступа. У токена нет доступа к этому в WEEEK: проверьте права создателя токена.",
  "problem.unavailable": "WEEEK недоступен: сеть, тайм-аут или ошибка сервера.",
  "problem.rate_limited": "Лимит запросов. Достигнут лимит запросов WEEEK: подождите немного и повторите.",
  "problem.not_found": "Не найдено. В WEEEK нет такого проекта или доски.",
  "problem.request_rejected": "Запрос отклонён. WEEEK отклонил запрос чтения.",
  "problem.weeek_refused": "WEEEK ответил отказом на запрос чтения.",
  "problem.bad_response":
    "Ответ не по контракту. WEEEK ответил так, что синхронизация не может использовать ответ.",
  "problem.write_unconfirmed":
    "Запись в WEEEK не подтверждена. Изменение не видно в WEEEK при чтении после записи.",
  "problem.board_unavailable": "Выбранного проекта или доски больше нет в WEEEK.",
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
  "violation.board_not_in_project": "Выбранной доски нет в выбранном проекте.",
  "violation.column_not_on_board": "Столбца {column} нет на выбранной доске.",
  "violation.state_not_on_board": "Состояния {state} нет на нативной доске.",

  "card.link": "Связана с задачей WEEEK {task} на доске {board}.",
  "card.inert": "Связь с задачей другой доски: она не синхронизируется.",
  "card.refused": "Перемещение из WEEEK отклонено.",
  "card.refused.at": "Замечено {when}",
  "reason.fromDone":
    "Задачу в WEEEK вывели из Done. Карточка остаётся в Done: чтобы двигать её дальше, переоткройте её в iterion.",
  "reason.completed":
    "Карточка в Blocked, а задача выполнена в WEEEK, поэтому карточка не переоткрывается.",
  "reason.alsoMoved":
    "С прошлого прохода сдвинулись и карточка, и задача: карточка остаётся в Blocked.",
  "reason.boardRefused": "Доска отказала в переоткрытии карточки.",
  "dialog.import.confirm": "Сохранить и продолжить",
  "dialog.import.enable": "Включить",
  "dialog.unbind.title": "Удалить привязку WEEEK?",
  "dialog.unbind.confirm": "Удалить привязку",
  "dialog.deleteToken.title": "Удалить сохранённый токен WEEEK?",
  "dialog.deleteToken.confirm": "Удалить токен",

  "hint.forcedDone.title": "Выполнено в WEEEK раньше.",
  "hint.forcedDone":
    "Если задача выполнена в WEEEK раньше, чем в iterion — у неё стоит признак завершения или она лежит в столбце, сопоставленном с done, — а карточка не в работе (inbox, backlog, ready или waiting_deps), карточка закрывается принудительно: переходит в done с причиной weeek_completed независимо от карты. В WEEEK при этом ничего не пишется. Карточки в in_progress, awaiting_input, review, blocked и done это правило не трогает. Выход из done синхронизация не откатывает: перенос задачи из столбца done или снятие признака завершения в WEEEK карточку не переоткрывает, а задача возвращается в состояние карточки. Чтобы вернуть карточку в работу, переоткройте её в iterion.",
  "dialog.import.title": "Создать карточки из всех открытых задач этой доски?",
  "dialog.import.firstEnable":
    "Первый проход создаёт карточку в состоянии {entry} для каждой незавершённой задачи доски «{board}», включая подзадачи; завершённые задачи пропускаются. Предпросмотра нет: число карточек равно числу открытых задач доски. Синхронизация пишет в WEEEK от имени создателя токена.",
  "dialog.import.boardChange":
    "Вы переходите на доску «{board}». Карточки прежней доски остаются на нативной доске обычными карточками и перестают синхронизироваться; ничего не удаляется. Первый проход на новой доске создаёт карточку в состоянии {entry} для каждой её незавершённой задачи, включая подзадачи, а задача, которая есть на обеих досках, получит вторую карточку. Если вернуться на прежнюю доску, её старые карточки снова синхронизируются. Предпросмотра нет. Синхронизация пишет в WEEEK от имени создателя токена.",
  "dialog.unbind":
    "Привязка и сохранённый токен удаляются, синхронизация прекращается. Карточки и их связи с задачами WEEEK остаются на доске и перестают синхронизироваться; связи снова станут активными, если позже привязать ту же доску. Чтобы вернуть синхронизацию, токен нужно ввести заново.",
  "dialog.deleteToken":
    "Сохранённый токен удаляется. Привязки ещё нет, поэтому больше ничего не меняется. Чтобы продолжить настройку, введите токен заново.",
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
