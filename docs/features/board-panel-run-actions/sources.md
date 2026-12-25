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
