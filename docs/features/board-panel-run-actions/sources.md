---
title: Источники ТЗ — прогон и повтор запуска в панели задачи
---

# Источники ТЗ — прогон и повтор запуска в панели задачи

С какими существующими контрактами связано ТЗ и на каких неочевидных фактах о сегодняшнем продукте стоят его решения. Источники требований — [источники требований](requirements/sources.md); факты проектирования — [проектирование](project.md), раздел «Исходные факты».

## Концепция (часть 1)

- Указатель `last_run_id` и история `runs` на задаче -> [панель задачи](../board-task-sidebar/Index.md), раздел «Сущности и как они называются».
- Итог `last_run_status`, `last_run_error`, `last_run_error_code` пишется, пока указатель называет тот же прогон -> [native tracker](../../native-tracker.md), раздел «Storage layout».
- Смена или сброс указателя очищает итог, и файловое хранилище, и Mongo -> код: пакеты `pkg/dispatcher/native`, `pkg/dispatcher/boardmongo`.
- `launch_failures` и очистка списка -> [native tracker](../../native-tracker.md), раздел «Storage layout».
- `launch_refusal`, повторы с отсрочкой и отметка `gave_up` с `launch: true` после лимита -> [dispatcher](../../dispatcher.md), раздел «Claim selection on the cloud board — what is never claimed».
- `gave_up` — прогон, колонка и число попыток -> [dispatcher](../../dispatcher.md), раздел «Giving up (`agent.max_attempts`)».
- `POST /api/v1/dispatcher/retries/{id}/run-now` и ответ 404 без запланированного повтора; `dispatcher_enabled` -> [dispatcher](../../dispatcher.md), раздел «HTTP / WS surface».
- `POST /api/v1/pipeline-board/tasks/{id}/ready`, `reset` (с `{"fresh": true}` и отказом 409 при незавершённом прогоне в дереве) и `close` -> [native tracker](../../native-tracker.md), раздел «Ticket contract (`bot_args`)».
- `POST /api/runs/{id}/pause` и `resume`; пауза только у прогона в процессе сервера (`pausable`) -> [cloud REST API](../../cloud-rest-api.md), раздел «The id-addressed routes outside the by-id class».
- Доска `/pipelines` при пустом указателе берёт прогон из истории `runs` — поэтому маршрут карточки отличается от неё в этом случае -> код: проекция доски pipelines в `pkg/server`.
- При непустом указателе `/pipelines` считает текущим не только более новый идущий прогон, но и более новое ответвление, которое уже выполнялось и завершилось -> код: проекция доски pipelines в `pkg/server`.

## Маршрут карточки и поиск прогонов (часть 2)

- Поля карточки доски — схема `PipelineBoardCard` маршрута `GET /api/v1/pipeline-board` -> [openapi.json](../../../openapi.json).
- Адресация задачи полным id, uuid или префиксом, `400` на неоднозначный префикс и текст `issue not found` -> [контракт событий задачи](../board-task-sidebar/contracts/issue-events-api.md), разделы «Маршрут и запрос» и «Ошибки».
- Маршруты задач по id обслуживаются от команды задачи, чтение доступно наблюдателю -> [cloud REST API](../../cloud-rest-api.md), раздел «Runs surface».
- Форма тела `5xx` -> [отказы HTTP](../../agents/engine/http-failures.md).
- Форма тела `{"error": …}` у `4xx` -> [контракт событий задачи](../board-task-sidebar/contracts/issue-events-api.md), раздел «Ошибки».
- Чтение хранилища задач не ждёт блокировку и не отказывает по занятости -> [контракт занятого хранилища](../board-task-sidebar/contracts/file-store-busy.md), раздел «Когда возникает».
- Поле записи прогона `source.issue_id` -> [persisted formats](../../persisted-formats.md), раздел `run.json`.
- Поля записи прогона `parent_run_id` и `forked_from` -> код: запись прогона в пакете `pkg/store`.
- Файловое хранилище в ответах «прогоны задачи» и «дочерние прогоны» пропускает любую нечитаемую запись -> код: пакет `pkg/store`.
- Облачные индексы `tenant_source_issue_created` и `tenant_parent_run_created` -> код: пакет `pkg/store/mongo`.
- Доска пропускает с предупреждением запись прогона, которую не может прочитать, а отказ запроса к Mongo отдаёт ошибкой -> код: пакеты `pkg/runview`, `pkg/store/mongo`.
- Неизвестный `GET` под `/api/` сервер с интерфейсом студии отвечает `404` в JSON, а не страницей студии -> код: пакет `pkg/server`.
- Замеры полного чтения списка прогонов и сверки файлов `run.json` -> [проектирование](project.md), раздел «Исходные факты».

## Шапка, описание и блок «Bot» (часть 3)

- `PATCH /api/v1/native/issues/{id}`: поля `body`, `bot`, `bot_args`, замена `bot_args` целиком -> [native tracker](../../native-tracker.md), раздел «Per-ticket `bot` / `bot_args`».
- Период опроса панели и порядок принятия ответов -> [панель задачи](../board-task-sidebar/screens/task-panel.md), раздел «Свежесть и правки в процессе».
- Правила отрисовки комментария, по которым отрисовывается и описание -> [вкладка «Activity»](../board-task-sidebar/screens/activity-tab.md), раздел «Комментарий в ленте».
- Клиентская запись не задаёт ключи `__iterion_*` и значения, выданные сервером на прогон; секрет прав на публикацию у старой карточки читается под маской -> [native tracker](../../native-tracker.md), раздел «REST surface».
- Замена `bot_args` не стирает сохранённые на задаче ключи `__iterion_*` и выданные сервером значения; выданное значение отзывается только присланным пустым -> код: пакет `pkg/dispatcher/native`.
- Панель сегодня скрывает только ключи `__iterion_*`: выданные сервером значения старой карточки видны среди аргументов -> код: пакет `studio/src/views/Board`.
- Неактивная вкладка панели сегодня не отрисовывается, поэтому несохранённое блока «Bot» теряется при переключении вкладок; ТЗ требует его сохранять -> код: пакеты `studio/src/components/ui`, `studio/src/views/Board`.
- Запись задачи принимается без проверки версии: побеждает последняя -> [открытые вопросы панели задачи](../board-task-sidebar/open-questions.md), ОВ-9.

## Блок «Current run» (часть 4)

- `GET /api/runs/{id}`: `status`, `bundle_display_name`, `bundle_name`, `workflow_name`, `created_at`, `active_duration_ms`, `current_run_start`, `checkpoint.budget_cost_usd`, `checkpoint.cost_usd_total`, `error`, `failure_code` -> [openapi.json](../../../openapi.json).
- Поля задачи `last_run_id`, `runs`, `last_run_status`, `last_run_error`, `last_run_error_code`, `gave_up` -> схема `Issue` в [openapi.json](../../../openapi.json).
- Значок запуска на карточке строится по полям задачи, есть при непустом `last_run_id` и в `in_progress` не называет статус; задаче из идущих локального диспетчера вместо него показан свой значок -> код: пакет `studio/src/views/Board`.
- Запись ленты по `last_run_id` у задачи без `runs` берёт рабочую папку из `last_workdir` задачи -> код: пакет `studio/src/views/Board`.
- У бота без бюджета события не несут активного времени, и `active_duration_ms` складывается только из закрытых окон -> [ADR-054](../../adr/054-monotonic-active-duration-semantic-loop-counting.md), раздел «Consequences».
- Нулевая стоимость в `checkpoint` не передаётся и неотличима от отсутствующей -> код: пакет `pkg/store`.
- Статус записи запуска опрашивается каждый период, кроме `finished`, а 404 не повторяется -> [каркас панели](../board-task-sidebar/screens/task-panel.md), раздел «Статусы запусков», и [вкладка «Activity»](../board-task-sidebar/screens/activity-tab.md), раздел «Статусы запусков в ленте».
- Тексты значков статуса и формат длительности и стоимости консоли запуска -> код: пакеты `studio/src/components/Runs`, `studio/src/lib`.

## Действия с прогоном (часть 5)

- `POST /api/runs/{id}/pause` и `resume` (поле `force`), роль участника команды прогона -> [cloud REST API](../../cloud-rest-api.md), раздел «The id-addressed routes outside the by-id class»; [openapi.json](../../../openapi.json).
- `POST /api/v1/pipeline-board/tasks/{id}/ready`, `reset`, `close` -> [native tracker](../../native-tracker.md), раздел «Ticket contract (`bot_args`)».
- `error_code` `workflow_source_changed` отказа продолжения -> [схема паузы и продолжения](../../diagrams/flow-pause-resume-rewind.md); `artifact_contract_incompatible` -> код: пакет `studio/src/api/runs`.
- `503` `native_store_busy` и частично выполненные шаги `reset` и `close` -> [контракт занятого хранилища](../board-task-sidebar/contracts/file-store-busy.md), разделы «REST» и «Многошаговые маршруты».
- Главная кнопка, меню карточки и тексты диалогов `/pipelines`; «Retry» идёт маршрутом `ready` -> код: пакет `studio/src/views/PipelineBoard`.
- `reset` и `close` отвечают `409`, когда прогон нельзя отменить из этого процесса, а `reset` — и задаче без `bot` -> код: пакет `pkg/server`.
- Успех `close` несёт `unreachable_runs`, который студия не читает -> код: пакеты `pkg/server`, `studio/src/api`.
- Смена колонки из панели сегодня идёт переходом доски мимо очереди записей; действие ждёт и её -> код: пакет `studio/src/views/Board`.
- Доска `/board` не перечитывает список задач периодически: только при смене набора идущих и повторяющихся запусков и по «Refresh» -> [источники панели задачи](../board-task-sidebar/sources.md), раздел «Код».
- Ширина панели от 320 px -> [требования панели задачи](../board-task-sidebar/requirements/functional.md), ФТ-6.
- Задача с прогоном `cancelled` или `failed_resumable` в колонке до запуска не получает «Retry from zero» и на `/pipelines` -> код: проекция доски pipelines в `pkg/server`.

## «Did not start» и «Retry launch» (часть 6)

- Поля записи `launch_failures`, предел 20, очистка при следующем запуске и переоткрытии -> [native tracker](../../native-tracker.md), раздел «Storage layout».
- `launch_refusal`: `attempts`, `last_at`, `not_before`, `last_reason` -> схема `LaunchRefusal` в [openapi.json](../../../openapi.json).
- `launch_refusal` пишет только облачный диспетчер доски, а сдавшись — `gave_up` с `launch: true` в `blocked` -> [dispatcher](../../dispatcher.md), раздел «Claim selection on the cloud board — what is never claimed».
- `GET /api/v1/dispatcher/state` (очередь повторов и пауза) и `POST /api/v1/dispatcher/retries/{id}/run-now` -> [dispatcher](../../dispatcher.md), раздел «HTTP / WS surface».
- Доска `/board` опрашивает состояние диспетчера раз в 2 секунды и только при `dispatcher_enabled`; после сбоя держит прежние значения -> код: пакет `studio/src/views/Board`.
- Отметка после отказа хука несёт `run_id` несостоявшейся попытки, тот же, что у записи отказа -> код: пакет `pkg/dispatcher`.
- `ready` переоткрывает задачу только из конечной колонки и тогда очищает `launch_failures` и `launch_refusal`; из неконечной это обычный переход, отметка `gave_up` снимается, записи остаются -> код: пакеты `pkg/server`, `pkg/dispatcher/native`, `pkg/dispatcher/boardmongo`.
- `agent.failed_state` принимает и неконечную колонку -> код: пакет `pkg/dispatcher`.
- Описание отказа по хуку и коду выхода, «Show full error», строка «Shell», строка про id попытки -> код: пакеты `studio/src/components/shared`, `studio/src/lib`.
