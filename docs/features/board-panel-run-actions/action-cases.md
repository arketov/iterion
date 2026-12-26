---
title: Случаи общей таблицы действий с прогоном
---

# Случаи общей таблицы действий с прогоном

Единый список случаев для набора действий обеих досок (ФТ-1, ФТ-3, НФТ-1 — [функциональные](requirements/functional.md) и [нефункциональные требования](requirements/non-functional.md)). Правило набора — [экран действий](screens/run-actions.md), раздел «Какие действия есть».

## Как случаи проверяются

Случаи лежат в одном файле данных, его читают обе половины проверки. Новое состояние добавляется случаем в этот список и в файл.

| Половина | Что берёт из случая | Что сверяет |
|---|---|---|
| Сервер (Go) | Задачу и прогоны | Ответ [маршрута карточки](contracts/task-card.md): `kind`, `column_id`, `run_id`, `status`, `failed`, `pausable`, наличие `pending_reviews`, `current_run_id` |
| Студия | Ожидаемую карточку и наличие `bot` у задачи | Кнопки и их порядок по функции набора панели |

- Для случаев задачи с `bot` и непустым указателем сервер дополнительно сверяет поля `card` с карточкой той же задачи в полной проекции `/pipelines`.
- Для тех же случаев студия сверяет набор с главной кнопкой и меню карточки `/pipelines`, отфильтрованными до семи действий.

## Как читать таблицы

- Колонки задачи — колонки доски по умолчанию: `done` и `blocked` конечные, `ready`, `inbox`, `waiting_deps`, `backlog` — до запуска.
- По умолчанию у задачи есть `bot`, указатель `last_run_id` называет прогон из столбца «Прогоны», прогон есть в `runs`, вопросов и `gave_up` нет, `pausable` ложен.
- «Прогона нет» — у задачи нет прогонов, указатель и история пусты.
- `current_run_id` равен id названного прогона; когда текущего прогона нет — `""`.
- Карточка `run` несёт `run_id` и `status` этого прогона, `failed` — по статусу, `pending_reviews` непуст при вопросе. Карточка `task` этих полей не несёт.

## Строка 1: неудача или отмена, задача в колонке до запуска

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-01 | `ready` | `failed` | `task` · `opened` | «Close» |
| A-02 | `inbox` | `failed_resumable` | `task` · `opened` | «Close» |
| A-03 | `waiting_deps` | `cancelled` | `task` · `opened` | «Close» |
| A-04 | `backlog` | `failed` | `task` · `opened` | «Close» |
| A-05 | `ready` | `failed`; у дочернего неотвеченный вопрос | `task` · `opened` | «Close» |

## Строка 2: неотвеченный вопрос у прогона или дочернего

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-06 | `in_progress` | `running`, `pausable`; вопрос дочернего | `run` · `in_progress` | «Pause», «Reset», «Close» |
| A-07 | `in_progress` | `running`; вопрос дочернего | `run` · `in_progress` | «Reset», «Close» |
| A-08 | `in_progress` | `paused_operator`; вопрос дочернего | `run` · `in_progress` | «Resume», «Reset», «Close» |
| A-09 | `in_progress` | `paused_waiting_human`, свой вопрос | `run` · `in_progress` | «Reset», «Close» |
| A-10 | `in_progress` | `failed_resumable`; вопрос дочернего | `run` · `in_progress` | «Reset», «Close» |
| A-11 | `done` | `finished`; вопрос дочернего | `run` · `in_progress` | «Reset», «Close» |

## Строка 3: `queued`

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-12 | `ready` | `queued` | `run` · `opened` | «Close» |

## Строка 4: `running`

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-13 | `in_progress` | `running`, `pausable` | `run` · `in_progress` | «Pause», «Reset», «Close» |
| A-14 | `in_progress` | `running` | `run` · `in_progress` | «Reset», «Close» |
| A-15 | `done` | `running`, `pausable` | `run` · `in_progress` | «Pause», «Reset», «Close» |
| A-16 | `in_progress` | Указатель на `failed`; более новый `running`, `pausable` | `run` · `in_progress` по новому | «Pause», «Reset», «Close» |

## Строка 5: `paused_operator`

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-17 | `in_progress` | `paused_operator` | `run` · `in_progress` | «Resume», «Reset», «Close» |

## Строка 6: `paused_waiting_human`

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-18 | `in_progress` | `paused_waiting_human` без узла паузы в `checkpoint` | `run` · `in_progress` | «Reset», «Close» |

## Строка 7: `finished`

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-19 | `done` | `finished` | `run` · `closed` | Нет |
| A-20 | `review` | `finished` | `run` · `closed` | Нет |
| A-21 | `ready` | `finished` | `run` · `closed` | Нет |

## Строка 8: `cancelled`, задача не в колонке до запуска

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-22 | `blocked` | `cancelled` | `run` · `closed` | «Retry», «Retry from zero» |
| A-23 | `in_progress` | `cancelled` | `run` · `closed` | «Retry», «Retry from zero» |
| A-24 | `blocked`, `gave_up` об этом прогоне | `cancelled` | `run` · `closed` | «Retry», «Retry from zero» |

## Строка 9: неудача в конечной колонке без отметки «сдался»

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-25 | `blocked` | `failed` | `run` · `closed` | «Retry», «Retry from zero» |
| A-26 | `done` | `failed_resumable` | `run` · `closed` | «Retry», «Retry from zero» |
| A-27 | `blocked`, `gave_up` о другом прогоне | `failed` | `run` · `closed` | «Retry», «Retry from zero» |

## Строка 10: `failed` вне конечной колонки или диспетчер сдался

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-28 | `in_progress` | `failed` | `run` · `needs_attention` | «Retry», «Retry from zero», «Reset», «Close» |
| A-29 | `review` | `failed` | `run` · `needs_attention` | «Retry», «Retry from zero», «Reset», «Close» |
| A-30 | `blocked`, `gave_up` об этом прогоне | `failed` | `run` · `needs_attention` | «Retry», «Retry from zero», «Reset», «Close» |
| A-31 | `blocked`, `gave_up` с `launch: true` | `failed` | `run` · `needs_attention` | «Retry», «Retry from zero», «Reset», «Close» |

## Строка 11: `failed_resumable` вне конечной колонки или диспетчер сдался

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-32 | `in_progress` | `failed_resumable` | `run` · `needs_attention` | «Retry», «Retry from zero», «Resume from checkpoint», «Reset», «Close» |
| A-33 | `blocked`, `gave_up` об этом прогоне | `failed_resumable` | `run` · `needs_attention` | «Retry», «Retry from zero», «Resume from checkpoint», «Reset», «Close» |

## Строка 12: текущего прогона нет, колонка не конечная

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-34 | `ready` | Прогона нет | `task` · `opened` | «Close» |
| A-35 | `in_progress` | Прогона нет | `task` · `opened` | «Close» |
| A-36 | `ready` | Указатель пуст; в истории `failed` | `task` · `opened` | «Close» |
| A-37 | `in_progress` | Указатель пуст; в истории `failed_resumable` | `task` · `opened` | «Close» |

## Строка 13: текущего прогона нет, колонка конечная

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-38 | `done` | Прогона нет | `task` · `closed` | Нет |
| A-39 | `blocked` | Указатель пуст; в истории `cancelled` | `task` · `closed` | Нет |
| A-40 | `blocked`, `gave_up` с `launch: true` | Прогона нет | `task` · `needs_attention` | «Close» |
| A-41 | `blocked`, `gave_up` с `launch: true` | Указатель пуст; в истории `failed` | `task` · `needs_attention` | «Close» |

## Пустой указатель и незавершённый прогон задачи

Текущим считается незавершённый прогон, поэтому действует строка его статуса.

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-42 | `in_progress` | Указатель пуст; `running`, `pausable` | `run` · `in_progress` | «Pause», «Reset», «Close» |
| A-43 | `in_progress` | Указатель пуст; `paused_operator` | `run` · `in_progress` | «Resume», «Reset», «Close» |
| A-44 | `ready` | Указатель пуст; `queued` | `run` · `opened` | «Close» |

## Задача без `bot`

| Случай | Задача | Прогоны | Карточка | Кнопки |
|---|---|---|---|---|
| A-45 | `in_progress`, без `bot` | `running`, `pausable` | `run` · `in_progress` | «Pause», «Close» |
| A-46 | `in_progress`, без `bot` | `paused_operator` | `run` · `in_progress` | «Resume», «Close» |
| A-47 | `done`, без `bot` | `failed` | `run` · `closed` | «Retry» |
| A-48 | `in_progress`, без `bot` | `failed_resumable` | `run` · `needs_attention` | «Retry», «Resume from checkpoint», «Close» |
| A-49 | `done`, без `bot` | `cancelled` | `run` · `closed` | «Retry» |
| A-50 | `in_progress`, без `bot` | Прогона нет | `task` · `opened` | «Close» |
