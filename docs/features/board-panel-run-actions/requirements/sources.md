---
title: Источники
---

# Источники

Внешний источник один — о безопасности отрисовки Markdown (раздел «Внешние источники»).

## Код студии

- `studio/src/views/PipelineBoard/primaryAction.ts:54-102` — главная кнопка карточки по полосам `opened`, `in_progress`, `needs_attention`, `closed`.
- `studio/src/views/PipelineBoard/primaryAction.ts:103-187` — пункты меню ⋯; главное действие не повторяется; «Details» и «Open full page» добавляются всегда.
- `studio/src/views/PipelineBoard/cardCapabilities.ts:55-81` — Pause только при `running` и `pausable`; Stop только без `issue_id`.
- `studio/src/views/PipelineBoard/cardCapabilities.ts:108-127` — Retry from zero только для `failed` карточки в двух полосах с конечным статусом; Close — для задачи вне `closed`.
- `studio/src/views/PipelineBoard/PipelineColumns.tsx:250-381` — обработчики и подтверждения Pause, Resume, Stop, Reset, Retry from zero, Delete, Close.
- `studio/src/views/Board/taskPanel/TaskPanel.tsx:508-599` — шапка (название и колонка), полоса «Answer», строка действий из «Let's go» и «Delete».
- `studio/src/views/Board/taskPanel/RunState.tsx:20-60` — последний прогон берётся по указателю, иначе по последней записи `runs`.
- `studio/src/views/Board/taskPanel/RunState.tsx:101-116` — «Did not start»: по записи на каждый отказ, без кнопок.
- `studio/src/components/shared/LaunchFailureDetails.tsx:12-75` — текст ошибки и stderr свёрнуты под «Show full error»; путь к логу с копированием.
- `studio/src/views/Board/taskPanel/BotBlock.tsx:56-96` — несохранённое состояние блока держит бота и аргументы целиком, «Save» пишет оба.
- `studio/src/components/ui/MarkdownPreview.tsx:15-18` — предпросмотр показывает сырой текст.
- `studio/src/views/Board/IssueCard.tsx:342-352` — «cancel» у идущего прогона на карточке.
- `studio/src/views/Board/IssueCard.tsx:400-436` — «Continue with the new bot version (force)» и «Start over (reset last run)».
- `studio/src/views/Board/index.tsx:170-190` — «Start over» вызывает `resetPipelineTask` с `fresh: true`.
- `studio/src/api/runs/types.ts:453-464` — запись запуска несёт `created_at`, `finished_at`, `pausable`, `checkpoint`.
- `studio/src/api/runs/types.ts:514` — `active_duration_ms`, время без пауз.
- `studio/src/api/dispatcher.ts:360-366` — `retryNow`: повтор из очереди сразу, счётчик попыток сохраняется.

## Код сервера

- `pkg/store/run.go:2776-2781` — `cost_usd_total` в checkpoint: накопленные расходы запуска.
- `pkg/server/pipeline_boards_projection.go:171-178` — на `/pipelines` попадают только задачи с полем `bot`.
- `pkg/server/pipeline_boards_projection.go:387-411` — при пустом указателе проекция берёт прогон из истории.
- `pkg/server/pipeline_board_actions.go:255-258` — reset отказывает задаче без `bot` (409).
- `pkg/server/board_cloud_routes.go:83-99` — изменения доски в облаке требуют роль не ниже участника.
- `pkg/server/runs_control.go:252-254` — Pause невозможен для прогона, отсоединённого или принадлежащего другому процессу.
- `pkg/dispatcher/native/store_issues.go:591-595` — повторное открытие задачи очищает историю «не стартовал».
- `pkg/dispatcher/http.go:70` — маршрут `POST …/retries/{id}/run-now`.

## Документация

- `docs/dispatcher.md:581-653` — отказ хука: части отказа, задача уходит в очередь повторов, stderr обычно называет причину; отказ хранится на задаче до успешного запуска или повторного открытия, не больше 20 записей.
- `docs/dispatcher.md:734-744` — после `agent.max_attempts` диспетчер переводит задачу в `agent.failed_state`.
- `docs/native-tracker.md:652-713` — полосы и действия доски `/pipelines`.
- `docs/native-tracker.md:759-789` — Retry from zero и Close.
- `docs/features/board-task-sidebar/requirements/functional.md:20-31` — клик, `Enter` и `e` открывают панель (ФТ-2).
- `docs/features/board-task-sidebar/requirements/functional.md:97-102` — итог последнего запуска в обоих режимах (ФТ-9).
- `docs/features/board-task-sidebar/requirements/functional.md:111-116` — правка в панели с сохранением по полю (ФТ-11).
- `docs/features/board-task-sidebar/screens/details-tab.md:231-241` — состав «Last run result» и запасной путь по истории.
- `docs/features/board-task-sidebar/screens/task-panel.md:39-52` — полоса ожидания ввода и строка действий.
- `docs/features/board-task-sidebar/screens/task-panel.md:81-83` — панель права не предугадывает.

## Живая доска владельца, 24-12-2026

Только подсчёт по файлам `dispatcher/issues` и `dispatcher/events.jsonl` хранилища проекта, тексты задач не читались.

- Задач 399: с полем `bot` — 313, только с исполнителем — 3, без обоих — 83.
- С прогоном 304: с `bot` — 301, без `bot` — 3.
- Указатель пуст при непустой истории — 20, все в `done`; указатель сброшен записями событий от 06–07.11.2026.
- Указатель есть, `last_run_status` пуст — 285.
- Отказов хука в журнале — 15 на 11 задачах, не больше 3 на задачу, все `after_create`; `agent.max_attempts` = 3.

## Код, проверенный в раунде 2

- `pkg/server/pipeline_boards_progress.go:303-375` — полоса карточки по статусу прогона и колонке задачи.
- `pkg/server/pipeline_boards_projection.go:201-214` и `:595-611` — задача, возвращённая в колонку до запуска после неудачи или отмены, показывается карточкой задачи, а не прогона.
- `pkg/server/pipeline_boards_tasks.go:472-540` — «ready»: переоткрытие конечной колонки, уход в `waiting_deps` при открытых блокерах, бот не требуется.
- `pkg/dispatcher/native/state_guard.go:139-149` — `SetStateOrReopen`.
- `pkg/dispatcher/loop.go:1549-1556` — «Stamp last_run at dispatch (not just at finish)».
- `pkg/dispatcher/commands.go:702-705`, `:1175-1185` — отметка `gave_up` получает `RunID` попытки, без `Launch`.
- `pkg/dispatcher/native/issue.go:327-337` — `GiveUp.Current`: колонка и `launch` либо тот же `run_id`.
- `pkg/dispatcher/native/issue.go:255-281` — поля отказа запуска.
- `pkg/runtime/budget.go:1140-1145` — `costUSDTotal` растёт только при `dailyCap`.
- `studio/src/hooks/useRunCheckpointBudget.ts:28` — `c.budget_cost_usd ?? c.cost_usd_total ?? 0`.
- `pkg/server/server_routes.go:451`, `pkg/cli/studio.go:464`, `pkg/cli/workspace_studio.go:241` — маршруты диспетчера есть, только когда сервер его поднял.
- `studio/src/components/Runs/conversation/MarkdownText.tsx:18-28` — правила варианта `comment`; «Raw HTML is shown as text in every variant (no rehype-raw).»
- `studio/package.json:43` — `"react-markdown": "^10.1.0"`.
- `studio/src/views/Board/IssueCard.tsx:166-172` — приоритет больше нуля показывается как `P<n>`.
- `studio/src/views/Board/taskPanel/useTaskPanelIssue.ts:14-16` — опрос каждые 5 секунд.
- `studio/src/lib/launchFailure.ts:6-14` — `describeLaunchFailure`.
- `docs/dispatcher.md:513-579` — «Retry now … The attempt counter and the resume pointer are kept»; «a reopen also clears its did not start history».

- `pkg/server/pipeline_boards.go:72-80` — маршруты `ready`, `reset`, `close` смонтированы через `boardWriteAuth`.
- `pkg/server/board_cloud_routes.go:83-99` — в облаке изменение доски требует роль не ниже участника, иначе 403.

## Внешние источники

- https://github.com/remarkjs/react-markdown/blob/main/readme.md, обращение 24-12-2026 — «Use of react-markdown is secure by default.»; «react-markdown typically escapes HTML (or ignores it, with skipHtml)».

## Живая доска и прогоны владельца, раунд 2

- Подсчёт по `run.json` хранилища проекта, 24-12-2026: прогонов 2262, с `budget_cost_usd` — 421, с `cost_usd_total` — 0.

## Код, проверенный в раунде 3

- `pkg/server/boarddispatch.go:418-449` и `:490-513` — отказ службы запусков в облаке пишет `launch_refusal`, после предела попыток — отметку `gave_up` с `Launch`; `launch_failures` не пишет.
- `pkg/dispatcher/commands.go:1096-1115` — `launch_failures` записывает локальный диспетчер.
- `pkg/dispatcher/retry_actions.go:225-236` — снятие задачи из очереди повторов ставит `Launch: held.prevRunID == ""`.
- `pkg/dispatcher/launchrefusal.go:24-50` — предел по умолчанию 8 попыток, паузы от 1 до 30 минут, около полутора часов до сдачи.
- `pkg/dispatcher/boardmongo/store_lease.go:719-721` — повторное открытие в облаке очищает `launch_refusal` и `launch_failures`.
- `pkg/server/server_routes.go:92` — маршруты доски `/pipelines` регистрируются в обоих режимах.
- `studio/src/views/Board/board/boardSort.ts:5-10` и `studio/src/views/Board/taskPanel/TaskPanel.tsx:578` — «Let's go» только в `inbox` и `backlog`.
- `studio/src/api/schema.ts:9381` — `launch_refusal` есть в схеме ответа задачи; блок «Details» его не читает.
- `docs/features/board-task-sidebar/screens/activity-tab.md:113` и `:126` — запись «Did not start: the launch was refused.» с числом попыток, причиной и временем следующей.

## Код и документация, проверенные в раунде 4

- `pkg/dispatcher/native/issue.go:298-308` — `launch_refusal`: `attempts`, `last_at`, `not_before`, `last_reason`; хука и кода выхода нет.
- `pkg/server/boarddispatch.go:304-310` — облачный диспетчер: запуск только из `ready`, предельная колонка `blocked`.
- `docs/dispatcher.md:461-504` — пауза 1, 2, 4 минуты и далее, не больше 30; после 8 отказов подряд задача уходит в `blocked`; успешный запуск и «Reopen» очищают запись.
- `pkg/dispatcher/native/store_issues.go:591-595` — повторное открытие очищает `launch_refusal`.
- `studio/src/views/Board/taskPanel/FeedEntries.tsx:173-182` — запись ленты об отказе: попытки, причина, «Next attempt not before».
- `studio/src/api/native.ts:71-82` — в типе `NativeIssue` есть `launch_failures` и `gave_up`, поля `launch_refusal` нет.
