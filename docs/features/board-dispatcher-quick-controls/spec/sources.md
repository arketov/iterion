---
title: Источники ТЗ быстрых лимитов
---

# Источники ТЗ быстрых лимитов

Существующие элементы контракта, на которые опирается ТЗ, и утверждения о нынешнем поведении, на которых стоят решения.

## Часть 1 — концепция

### Существующие элементы контракта

- `agent.max_concurrent` и `agent.max_concurrent_by_state` -> [dispatcher.md, State machine](../../../dispatcher.md#state-machine).
- `GET` и `PUT /api/v1/dispatcher/config`: конфиг целиком, перезагрузка запущенного диспетчера -> [dispatcher.md, The saved config](../../../dispatcher.md#the-saved-config).
- `GET /api/v1/dispatcher/status`, `GET /api/v1/dispatcher/state`, признак `dispatcher_enabled` -> [dispatcher.md, HTTP / WS surface](../../../dispatcher.md#http--ws-surface).
- Поля занятости `slots.global_used` и `slots.per_state_used` -> пакет `pkg/dispatcher`.
- `tracker.kind` -> [dispatcher.md, Tracker adapters](../../../dispatcher.md#tracker-adapters).
- Признаки колонки `eligible` и `terminal` -> [native-tracker.md, Board](../../../native-tracker.md#board).

### Нынешнее поведение

- У остановленного диспетчера снимок пуст -> пакет `pkg/dispatcher`.
- Сервер студии обслуживает одну папку проекта и на другую не переключается -> [studio-overview.md, One studio, one project](../../../studio-overview.md#one-studio-one-project).
- Удаление или смена имени колонки не меняет ключи сохранённого конфига диспетчера -> [концепция dispatcher-settings-limits, «Края»](../../dispatcher-settings-limits/spec/concept.md#края).
- Запуск или остановка диспетчера в момент сохранения может отклонить запись конфига -> [концепция dispatcher-settings-limits, «Края»](../../dispatcher-settings-limits/spec/concept.md#края).
