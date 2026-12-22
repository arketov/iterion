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

## Часть 2 — устройство и запись

### Существующие элементы контракта

- Значение по умолчанию 4 и проверка лимитов сервером -> пакет `pkg/dispatcher`.
- Маска `***` токенов трекера в `GET` и `PUT` конфига -> [dispatcher.md, The saved config](../../../dispatcher.md#the-saved-config).
- Правило записи числа `parseLimit` и граница `MAX_LIMIT` -> [form-state.md, «Лимит колонки»](../../dispatcher-settings-limits/spec/form-state.md#лимит-колонки).
- `setAgentKey`: копия конфига с одним изменённым ключом `agent` -> `studio/src/components/Dispatcher`.
- Чтение конфига студией: 404 превращается в `null` -> `studio/src/api`.
- Ключ react-query `dispatcher-status` и проп панели `pollIntervalMs` -> `studio/src/components/shared`.
- `onSaved` формы Settings, вызываемый после Save и обеих кнопок настроек по умолчанию -> `studio/src/components/Dispatcher`.

### Нынешнее поведение

- Сохранённый конфиг, не прошедший разбор или проверку при запуске сервера, не загружается, и `GET` отвечает 404 -> пакет `pkg/dispatcher`.
- Сервер отдаёт конфиг из своей типизированной структуры и при чтении не подставляет умолчаний -> [form-state.md, «Что доходит до формы с настоящего сервера»](../../dispatcher-settings-limits/spec/form-state.md#что-доходит-до-формы-с-настоящего-сервера).
- Структурное слияние ответов react-query теряет собственный ключ `__proto__` -> `@tanstack/query-core` 5.102.3.
- `gcTime` ключа равен наибольшему из заданных подписчиками -> `@tanstack/query-core` 5.102.3.
- Повторное чтение без полученных данных сбрасывает прошлую ошибку и возвращает состояние загрузки -> `@tanstack/query-core` 5.102.3.
- У запросов студии к API нет своего срока ожидания -> `studio/src/api`.
