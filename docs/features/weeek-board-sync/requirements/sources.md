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
- Результат поиска по лимитам и вебхукам WEEEK, обращение 11-11-2026 — ничего, относящегося к WEEEK, не найдено (выдача про другие сервисы). Вторичный пересказ: параметры списка задач `projectId`, `boardId`, `boardColumnId`, `completed` и адрес токена `https://app.weeek.net/ws/_/settings/apps/api`; первоисточником не подтверждено, в требования не переносится.
