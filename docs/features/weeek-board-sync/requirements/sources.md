---
title: Источники — интеграция с WEEEK
---

# Источники — интеграция с WEEEK

## Проект

- docs/github-board-sync.md:11-79 — «`Status` | both ways»; «It never creates a card»; «It never reopens a card out of *Done*»; «Unmapped states are inert»
- docs/github-board-sync.md:210-236 — «Injective. Two columns mapping to one state is refused»
- docs/github-board-sync.md:376-408 — «Interval: `--sync-every` on the binding. Default 2m, floor 1m»
- docs/github-board-sync.md:412-430 — архивные элементы пропускаются целиком
- docs/github-board-sync.md:434-457 — правило конфликтов: равенство, один сдвинулся, побеждает более новый, ничья — внешней доске
- docs/github-board-sync.md:100-108 — локальный режим без постоянной привязки: `iterion issue import` по расписанию
- docs/adr/097-github-projects-v2-board-sync.md:271-330 — перемещение человеком из стока: выход из done отклоняется, из blocked принимается через Reopen
- docs/native-tracker.md:114-170 — состояния доски: inbox, backlog, ready, waiting_deps, in_progress, awaiting_input, review, done (terminal), blocked (terminal)
- docs/forge-permissions.md:49-65 — токен подключения хранится запечатанным, на уровне команды
- docs/adr/039-per-tenant-sealed-oauth-app-store-replaces-global-env.md:14-20 — секрет только в запечатанном виде с привязкой к записи (AAD)
- pkg/dispatcher/native/board.go:122-129 — состояния по умолчанию, `Done` и `Blocked` с `Terminal: true`
- pkg/dispatcher/native/state_guard.go:42-56 — «A terminal→terminal move … stays an ordinary move»; выход из терминального в рабочее — `ErrTerminalStateExit`
- pkg/dispatcher/native/state_guard.go:78 — `ReopenableByBoardMove(from) = from != StateDone`
- pkg/dispatcher/native/state_guard.go:143-149 — `SetStateOrReopen`
- pkg/dispatcher/native/issue.go:153-170 — `StateReason`, `External *ExternalRef`
- pkg/dispatcher/tracker/tracker.go:284 — `IsMachineReason`
- pkg/forge/board_binding_store.go:39-67 — `DefaultBoardSyncEvery = 2 * time.Minute`, `MinBoardSyncEvery = time.Minute`, `BoardSyncLeaseTTL = 5 * time.Minute`
- pkg/forge/board_binding_store.go:315,369,578 — интерфейс `BoardBindingStore`, `MemoryBoardBindingStore`, `MongoBoardBindingStore`
- pkg/server/board_binding_routes.go:30-32 — `GET|PUT|DELETE /api/teams/{id}/board-binding`
- pkg/secrets/generic.go:18-45 — `GenericSecret` с `SealedSecret` (`json:"-"`) и `AllowedHosts`
- studio/src/views/integrations/ProjectBoardTab.tsx — существующий экран «Project board»

## Внешние источники

- https://developers.weeek.net, обращение 10-11-2026 — «All requests must contain bearer auth header.» «You can get an Access token in the API section of the workspace settings.» «All requests made will be on behalf of the one who created the token.» Заголовок страницы: «Weeek Public API V1», «Last modified on September 11, 2026».
- https://developers.weeek.net/changelog и https://developers.weeek.net/api, обращение 10-11-2026 — получено только вводное содержимое; разделов эндпоинтов, лимитов запросов и вебхуков в полученном тексте нет.
- Вторичный источник (результат поиска, страница https://icedarold.github.io/gifty-backend/api/weeek_external вернула 404 при прямом запросе), обращение 10-11-2026 — по пересказу поиска: базовый адрес `https://api.weeek.net/public/v1`; `GET /tm/tasks`, `POST /tm/tasks/:id/complete`, `POST /tm/tasks/:id/un-complete`, `POST /tm/tasks/:id/board-column`, `GET /tm/boards`, `GET /tm/board-columns`; постраничность `perPage`/`offset`, ответ `hasMore`. Не подтверждено первоисточником, в требования не переносится.
- pkg/dispatcher/tracker/tracker.go:280-289 — «The set is ENUMERATED, never derived from "any reason is machine"»; `IsMachineReason` перечисляет `ReasonWatchdog`, `ReasonStateRename`, `ReasonStateDelete`, `ReasonFieldRename`, `ReasonFieldDelete`, `ReasonUnlaunchable`, `ReasonLaunchRefused`
- pkg/dispatcher/tracker/tracker.go:92,245 — `type Tracker interface`; `ReasonUnblocked = "unblocked"`
- pkg/dispatcher/native/issue.go:338-344 — `ExternalRef{Provider, ConnectionID, Repo, Number int, URL, State}`
- docs/github-board-sync.md:102-110 — локальный режим: `iterion issue import` с `--token-env`, два прохода в одной команде
- docs/github-board-sync.md:436-455 — «Value already equal ⇒ nothing happens»; «A tie goes to **GitHub**»; «The native write is a CAS»

## Внешние источники, раунд 2

- https://developers.weeek.net/api-5330165 и https://developers.weeek.net/apidoc/project-448657/api-5330164, обращение 11-11-2026 — получена только вводная: «All requests must contain bearer auth header.» «All requests made will be on behalf of the one who created the token.» «Last modified … September 11, 2026». Эндпоинтов, параметров, постраничности, лимитов и вебхуков в полученном тексте нет.
- https://weeek.net/roadmap, обращение 11-11-2026 — в работе: «Доработка публичного API», «Более стабильные и удобные интеграции». Вебхуки и лимиты не упомянуты.
- Результат поиска по лимитам и вебхукам WEEEK, обращение 11-11-2026 — ничего, относящегося к WEEEK, не обнаружено (выдача про другие сервисы). Вторичный пересказ: параметры списка задач `projectId`, `boardId`, `boardColumnId`, `completed` и адрес токена `https://app.weeek.net/ws/_/settings/apps/api`; первоисточником не подтверждено, в требования не переносится.

## Внешние источники, раунд 3

Живая проверка контракта чтения API WEEEK: токен передал владелец в ответе раунда 3 («У тебя есть доступ в интернет можешь смотреть сам»); сделаны только запросы чтения (GET), ничего не записано и не удалено; токен в документы не записывается. В выдержках — только имена полей и числа, без названий и данных рабочего пространства владельца.

- GET https://api.weeek.net/public/v1/ws, обращение 11-11-2026 — ответ 200: `{"success":true,"workspace":{"id":…,"title":…,"description":…,"isPersonal":…,"logo":…}}`
- GET https://api.weeek.net/public/v1/tm/projects, обращение 11-11-2026 — ответ 200: ключи `success`, `projects`; поля проекта `id`, `title`, `name`, `logoLink`, `description`, `color`, `status`, `isPrivate`, `portfolioId`, `team`, `customFields`; у всех 5 проектов `status` = 1 (значения других статусов не наблюдались); `hasMore` в ответе нет
- GET https://api.weeek.net/public/v1/tm/boards?projectId=1, обращение 11-11-2026 — ответ 200: ключи `success`, `boards`; поля доски `id`, `isPrivate`, `name`, `projectId`; 29 досок; `hasMore` в ответе нет
- GET https://api.weeek.net/public/v1/tm/board-columns?boardId=<id>, обращение 11-11-2026 — ответ 200: ключи `success`, `boardColumns`; поля столбца `id`, `name`, `boardId`; без параметра `boardId` — 422
- GET https://api.weeek.net/public/v1/tm/tasks?boardId=<id>, обращение 11-11-2026 — ответ 200: `{"success":true,"tasks":[…],"hasMore":true}`; без `perPage` — 20 задач и `hasMore` = true; `perPage=100&offset=0` — 100 задач и `hasMore` = true, `offset=100` — 26 задач и `hasMore` = false (всего 126, страницы не пересекаются); `perPage=1000` — 126 задач, ответ 200. Поля задачи: `id`, `parentId`, `title`, `description`, `boardId`, `boardColumnId`, `projectId`, `isCompleted`, `completedAt`, `isDeleted`, `isPrivate`, `createdAt`, `updatedAt`, `type`, `priority`, `tags`, `subTasks`, `assignees`, `customFields`, `locations` и другие. Признак `isCompleted` не зависит от столбца: у всех 126 задач доски `isCompleted` = true при единственном `boardColumnId`. Подзадачи идут в той же выдаче со своим `boardColumnId` и `parentId` (26 из 126)
- GET https://api.weeek.net/public/v1/tm/tasks?boardId=<id>&completed=true, обращение 11-11-2026 — ответ 422: `{"success":false,"errors":{"completed":["The completed field must be true or false."]}}`; параметр `completed=1` принят и вернул непустую страницу. Семантика фильтра не выяснена, в требования не переносится: завершённость задачи клиент определяет по полю `isCompleted` каждой задачи
- Заголовки ответов, обращение 11-11-2026 — `Server`, `Date`, `Content-Type`, `Transfer-Encoding`, `Connection`, `Keep-Alive`, `Vary`, `Cache-Control`, `Access-Control-Allow-Origin`, `X-Frame-Options`, `X-Content-Type-Options`; заголовков `X-RateLimit-*` и `Retry-After` нет; число запросов в проверке — около 25, ответов 429 не было
- https://weeek.net/ru/help/workspace/integracii/api, обращение 11-11-2026 — API позволяет «создавать проекты, доски, колонки, задачи, теги, а также просматривать их, редактировать или удалять»; архивировать и возвращать проекты и завершать задачи; токен создаётся в Настройки → API; «Сообщайте токен только проверенным разработчикам»; базового адреса, лимитов и вебхуков на странице нет
- https://developers.weeek.net/api-5330168, /api-5330166, /api-5523014, /openapi.json, /api и /changelog, обращение 11-11-2026 — отдают только вводную страницу (Zudoku): «All requests must contain bearer auth header.» Спецификации эндпоинтов, лимитов и вебхуков в полученном содержимом нет
- Вторичный источник, результат поиска, обращение 11-11-2026 (страница https://icedarold.github.io/gifty-backend/api/weeek_external, пересказ поиска) — `POST /tm/tasks/:id/complete`, `POST /tm/tasks/:id/un-complete`, `POST /tm/tasks/:id/board-column` (перенос в столбец), `POST /tm/tasks/:id/board` (перенос на другую доску). Тело запроса `board-column` не подтверждено. Первоисточником и живым запросом не подтверждено (запись не пробовалась), в требования не переносится: точный вызов записи определяет стадия ТЗ (В-11, В-15)

## Проект, раунд 4

- pkg/dispatcher/native/issue.go:23-31 — `Blockers []string` (жёсткие зависимости); `ParentID` — «planner … ticket that spawned this one. Distinct from Blockers (scheduling deps): ParentID is provenance / campaign ownership so the /pipelines UI can nest children under a plan»
- pkg/dispatcher/native/blockers.go:41-46 — `BlockerSatisfied`: «only StateDone counts. Terminal non-success states (e.g. blocked = "won't do") must NOT unblock dependents»
- pkg/dispatcher/native/blockers.go:175 — `CanLaunch(g IssueGetter, iss *Issue)`; pkg/dispatcher/native/adapter.go:71 — кандидаты с неудовлетворёнными блокерами пропускаются
- docs/native-tracker.md (раздел Board, `waiting_deps`) и docs/adr/076-pipeline-hard-blockers-and-waiting-deps.md (D3) — «`waiting_deps` holds a ticket whose hard blockers are not yet `done`»; «When an issue transitions to `done`, dependents in `waiting_deps` whose blockers are now all satisfied move to `backlog` by default»

## Внешние источники, раунд 4

- https://glama.ai/mcp/servers/maxwellviksna-stack/weeek-mcp/tools/weeek_change_board_column, обращение 11-11-2026 — «POST /tm/tasks/{id}/board-column», «Body: application/json»; поля тела на странице не перечислены (сторонняя обёртка, не первоисточник)
- https://clawhub.ai/alex-indi/weeek-tasks, обращение 11-11-2026 — команды обёртки «complete-task ID_задачи», «uncomplete-task ID_задачи», «move-board-column ID_задачи --board-column-id ID_колонки»; пути и тело запросов на странице не приведены; лимиты не упомянуты
- https://developers.weeek.net/api-5330168, обращение 11-11-2026 — получена только вводная: «All requests must contain bearer auth header.» «All requests made will be on behalf of the one who created the token.»; описания эндпоинтов нет

## Проект, раунд 6

- pkg/dispatcher/native/blockers.go:268-273 — `ValidateBlockers`: «returns an error when the proposed blockers list would create a cycle for issue id. Missing IDs are allowed (fail-closed at launch); only cycles are rejected at write time.»
- pkg/dispatcher/native/blockers.go:289-345 — `UnblockTarget` и `PromoteUnblockedDependents`: при `done` блокера зависимые из `waiting_deps`, чьи блокеры все удовлетворены, переходят в `backlog` (или в `ready` при `bot_args.auto_ready`); «Best-effort: a failed promote does not roll back the closed ticket.»
