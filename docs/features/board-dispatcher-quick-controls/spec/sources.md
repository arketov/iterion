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

## Часть 3 — экран

### Существующие элементы контракта

- Строка панели: признак состояния, последняя ошибка с укорачиванием, правая группа кнопок жизненного цикла и Settings; текст `Save a config in Settings first` у кнопки Start -> `studio/src/components/shared`.
- Удерживаемый контрол остаётся в обходе Tab и называет причину в подсказке и описании -> `studio/src/components/shared`.
- Правило, когда строка живёт в общем модуле микротекстов -> `studio/src/lib/copy.ts`.
- Заголовок колонки ширины `w-72`: состав и порядок, кнопка меню `Column options` -> `studio/src/views/Board`.
- Темы тёмная и светлая, токены цветов -> [design-system.md, Themes](../../../../studio/docs/design-system.md#themes).

### Нынешнее поведение

- Кнопка `Column options` есть у каждой настоящей колонки плоского вида -> `studio/src/views/Board`.
- На паузе диспетчера eligible-колонки обесцвечиваются целиком -> `studio/src/views/Board`.
- Горячие клавиши доски молчат внутри диалога, а с фокусом на кнопке доски стрелки и Delete действуют на выбранную карточку -> `studio/src/hooks`.
- Немодальный поповер держит Tab по кругу внутри себя и возвращает фокус на кнопку открытия, кроме закрытия щелчком вне -> `@radix-ui/react-popover` 1.1.23.
- Удерживаемый контрол принимает одну строку: она и подсказка, и описание; без неё нет ни того ни другого, а свойства триггера поповера до кнопки не доходят -> `studio/src/components/shared`.
- У общего поповера нельзя задать имя окна и начальный фокус -> `studio/src/components/ui`.

## Часть 4 — тесты

### Существующие элементы контракта

- `expectNoViolationsStrict`, список исключений и `setupMatchMedia` -> `studio/src/__tests__/a11y`.
- Проверки исходников `source-discipline` и их списки исключений -> `studio/src/__tests__/a11y`.
- Задачи `studio:check` (ESLint, типы, Vitest) и `test:a11y:target-size` -> `Taskfile.yml`.
- `test:a11y:target-size` судит объявленный список поверхностей, страницы Board в нём нет; в `task check` не входит -> `studio/e2e/a11y`.
- Среда jsdom включается пометкой в файле теста, остальные тесты идут в Node -> `studio/vite.config.ts`.
- Пакет `@testing-library/user-event` уже есть среди зависимостей разработки -> `studio/package.json`.

### Нынешнее поведение

- Под поддельными таймерами Vitest асинхронные ожидания Testing Library не работают -> `studio/src/test`.

## Часть 5 — документация

### Нынешнее поведение

- Лимит колонки 0: диспетчер не берёт из неё карточки -> [концепция dispatcher-settings-limits, «Как диспетчер считает слоты»](../../dispatcher-settings-limits/spec/concept.md#как-диспетчер-считает-слоты).
- Конфиг сохраняется только целиком и без проверки версии, побеждает последнее сохранение; форма Settings правит оба лимита -> [обзор требований, «Что уже есть»](../requirements/overview.md#что-уже-есть).
