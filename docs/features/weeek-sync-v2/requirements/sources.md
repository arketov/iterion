---
title: Источники — WEEEK sync v2
---

# Источники — WEEEK sync v2

## Проект

- pkg/weeek/binding/model.go:182,185 — `BoardID int64 json:"board_id"`, `EntryState string json:"entry_state"` в записи привязки v1 (`Binding`, строка 178); строки 96 и 152 — `ColumnID int64 json:"column_id"` в `MapRow` и `DegradedRow`
- pkg/dispatcher/native/board_link.go:29-53 — `BoardLink` (`BoardID` json `board_id` — строка 34, `ColumnID` json `column_id` — строка 41; остаются в v2): `Kind`, `BoardID`, `TaskID`, `State`, `ColumnID`, `Completed`, `Conflict`, `ParentTaskID`, `BlockerPlaced`; меток и комментариев нет
- pkg/dispatcher/native/issue.go:12-15 — «ConsumedEffects are durable one-shot receipts, written atomically with label removal»
- pkg/dispatcher/native/issue.go:20 — `Labels []string`; строки 172-179 — `Comments []Comment`; строки 489-494 — `Comment{ID, Author, Body, CreatedAt}`
- pkg/dispatcher/native/labels_adjust.go:59-63 — «a one-shot trigger label consumed between a bot's read and its write stays consumed»
- pkg/dispatcher/native/store_lifecycle.go:473 — `AddComment(id, author, body string)`
- pkg/dispatcher/native/adapter.go:115 — `a.store.AddComment(id, "dispatcher", body)`
- pkg/weeek/client/ops.go:47-133 — `Projects`, `Boards`, `Columns`, `Snapshot(projectID, boardID)`, `walkTasks(boardID)`
- docs/adr/183-weeek-board-sync.md — п. 7 «the card gets no labels»; «Rejected»: «Two-way text and label sync — widens the conflict surface to free text.»
- docs/features/weeek-board-sync/spec/weeek-api-client.md:129-152 — задача может числиться на нескольких досках; столбец определяется для доски привязки по `locations`
- docs/features/weeek-board-sync/spec/weeek-api-client.md:195-197 — «Запросов чтения на проход — три списка структуры плюс ⌈N/100⌉ страниц задач»
- docs/features/weeek-board-sync/requirements/sources.md:54 — живое чтение v1: «29 досок» у проекта; строка 56 — доска из 126 задач

## Внешние источники

Спецификация читалась как статический файл (OpenAPI 3.1.1, один сервер `https://api.weeek.net/public/v1`); в документ не попали ни токен, ни данные рабочего пространства.

- https://developers.weeek.net/assets/weeek.yaml-DI1QbKCi.js, обращение 03-12-2026 — участники: `"/ws/members":{get:{summary:"Get workspace members",deprecated:!1,description:"Get workspace members for current workspace"`; пример участника: `{id:"3e265f8a-5c6c-4169-a2b1-6182f10b712b",email:"info@weeek.net",...,lastName:"Hendricks",firstName:"Richard",middleName:"string",position:"Developer",timeZone:"Europe/Moscow"}`
- тот же файл, обращение 03-12-2026 — владелец токена: `"/user/me":{get:{summary:"Get profile",...,tags:["User"]` и ответ `{success:{type:"boolean"},user:CurrentUser}`; у `CurrentUser` `id:{type:"string",minLength:1}`
- тот же файл, обращение 03-12-2026 — теги: `"/ws/tags":{get:{summary:"Tag list"`, `post:{summary:"Create tag"` с телом `{title:{type:"string"}}`; схема `Tag:{... properties:{id:{type:"integer",format:"int64",minimum:1},title:{type:"string"},color:{type:"string"}}`
- тот же файл, обращение 03-12-2026 — исполнители: `"/tm/tasks/{taskId}/assignees":{post:{summary:"Add assignees"` и `delete:{summary:"Remove assignee"` с телом `{assignees:{type:"array",items:{type:"string"}}}`; в задаче `assignees:{type:"array",items:{type:"string",format:"uuid"}}`
- тот же файл, обращение 03-12-2026 — теги задачи: `TaskUpdateRequest:{... tags:{type:"array",items:{type:"integer"},description:"Array of tag ids"}`
- тот же файл (159465 символов), обращение 03-12-2026 — комментариев к задачам нет: вхождений подстроки «comments» — 0, подстроки «/comments» — 0; единственное вхождение слова «comment» — поле записи учёта времени `comment:{type:"string"}` в объекте с `required:["id","userId","type","isOvertime","date","duration","durationSeconds","comment"]`
- https://glama.ai/mcp/servers/iat3lghtwp, обращение 03-12-2026 — сторонняя обёртка, не первоисточник: «Public API has no comments.» и «Comments are not in Public API»; комментарии читаются «GET https://api.weeek.net/ws/{workspaceId}/tm/tasks/{taskId}?withSubtasks=1» (внутренний путь веб-приложения, сессия браузера)
- https://anythingmcp.com/guides/weeek-to-mcp, обращение 03-12-2026 — сторонний коннектор, не первоисточник, противоречит предыдущему: «weeek_list_task_comments: List the comments of a task with author id, Markdown text, reply parent and dates»; «weeek_add_task_comment: Post a comment on a task, or a reply to a comment, as the token's user»; путей и методов на странице нет
- https://developers.weeek.net/api, https://developers.weeek.net/project-448657/api-5330165, обращение 03-12-2026 — страницы справочника без исполнения скриптов отдают только вводную: «All requests must contain bearer auth header.»; эндпоинтов в полученном тексте нет

## Добавлено в раунде 5

- pkg/weeek/client/ops.go:133-148 — `walkTasks(ctx, boardID)` читает задачи одной доски постранично, запрос `GET /tm/tasks` с параметром `boardId`; список задач в v1 читается по доске, поэтому в v2 запросов задач по числу досок
- pkg/weeek/client/ops.go:57-79 — `Boards(projectID)` и `Columns(boardID)`: список досок проекта и колонки одной доски отдельными запросами
- docs/features/weeek-board-sync/requirements/functional.md:62-72 — v1 ФТ-9 (принудительный done) и ФТ-10 (выход из done)
- docs/features/weeek-board-sync/requirements/functional.md:98-102 — v1 ФТ-15 (отметка «выполнена» при done и снятие при `Reopen`)
- docs/features/weeek-board-sync/requirements/non-functional.md:31-35 — v1 НФТ-5 (429, паузы не короче времени ожидания)

## Добавлено в раунде 11

- pkg/weeek/reconcile/import.go:33-41 — «CardID is the identifier of the card of a task: `native:` plus the UUID version 5 over `weeek:<binding key>:<board>:<task>`»; `func CardID(key string, boardID, taskID int64) string` — в v1 id доски входит в идентификатор карточки
