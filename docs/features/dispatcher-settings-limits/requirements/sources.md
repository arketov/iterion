---
title: Источники
---

# Источники

## Проект

- studio/src/components/Dispatcher/SettingsDrawer.tsx:339-356 — поля «Max concurrent dispatches» (`min={1}`) и «Max retry backoff (ms)» в секции «Concurrency & retry»; других полей `agent.*` нет
- studio/src/components/Dispatcher/SettingsDrawer.tsx:418-432 — секция «Stall detection», подсказка: «If a run is silent for this long, the dispatcher cancels and retries it. 0 (or any negative value) disables stall detection; the default is 600 000 ms.»; значение `Number(e.target.value)`
- studio/src/components/Dispatcher/SettingsDrawer.tsx:498-565 — `AssigneeWorkflowsField`: строки в локальном состоянии, в конфиг идут только полные строки, дубль имени помечается «duplicate name»
- studio/src/components/Dispatcher/SettingsDrawer.tsx:276-288 — селектор Tracker: native, github, forgejo (gitlab в списке нет)
- studio/src/components/Dispatcher/SettingsDrawer.test.tsx:41-52 — сохранённый конфиг с `agent: { max_concurrent: 2, max_attempts: -1, running_state: "none" }` и трекером gitlab; тест «keeps … the fields without a control» ждёт `sent` равным `saved`
- studio/src/api/dispatcher.ts:130-140 — `max_concurrent`, `max_concurrent_by_state?: Record<string, number>`, `max_retry_backoff_ms`, `max_attempts`, `running_state`, `completed_state`, `merged_state`, `failed_state`
- studio/src/api/native.ts:130-135, 387-389 — `NativeBoard { states: NativeState[] … }`, `getBoard()` → `request("/board")`; у состояния есть `eligible` и `terminal` (native.ts:399-401)
- studio/src/views/Dispatcher/index.tsx:455-470 — сводка «per-state caps: … {used}/{max}» из `snap.slots.per_state_max` и `per_state_used`
- pkg/dispatcher/config.go:218 — `MaxConcurrentByState map[string]int` с `json:"max_concurrent_by_state,omitempty"`
- pkg/dispatcher/config.go:535-546 — `defaultOrNone` для четырёх состояний; `MaxAttempts == 0` → `DefaultMaxAttempts` (10), `< 0` → 0 (без ограничения)
- pkg/dispatcher/config.go:566-581 — `defaultOrNone`: пусто → значение по умолчанию, `none` → пустая строка (отключено)
- pkg/dispatcher/config.go:696-705 — `max_concurrent` обязан быть `>= 1`; `max_concurrent_by_state[state]` обязан быть `>= 0`, иначе ошибка «must be >= 0»
- pkg/dispatcher/loop.go:419-427 — `hasSlot`: `len(running) >= MaxConcurrent` → нет места; для колонки с лимитом `slotsByState[state] >= cap` → нет места (при cap 0 всегда)
- pkg/dispatcher/loop.go:1135 — `c.state.slotsByState[iss.WorkflowState]++` — слот считается по состоянию карточки при взятии
- pkg/dispatcher/dispatcher.go:495-510 — предупреждение при старте и перезагрузке, если `completed_state` совпадает с eligible-колонкой
- pkg/dispatcher/commands.go:781-800 — `exhausted`: потолок `cfg.Agent.MaxAttempts` (0 — без ограничения) и наличие `FailedState`
- pkg/dispatcher/tracker/github.go:604, forgejo.go:318 — `WorkflowState` внешнего трекера берётся из `state_mapping` (метки), а не из колонок доски студии
- docs/dispatcher.md:1277-1308 (Hot-reload) — в таблице есть `agent.max_concurrent[_by_state]` и `stall.timeout_ms`; строк для `max_attempts`, `completed_state`, `failed_state` нет
- docs/dispatcher.md:627-698 (Terminal-state keys, `completed_state` and eligible columns) — `completed_state` по умолчанию `review`, `failed_state` — `blocked`, у каждого опция `none`; совпадение `completed_state` с eligible-колонкой даёт предупреждение, не ошибку; штамп `run_finished` есть только на native и Mongo
- docs/dispatcher.md:700-710 (Giving up) — «`agent.max_attempts` defaults to 10 … A negative value retries forever.»; без доступного `failed_state` повтор остаётся
- docs/dispatcher.md:347-360 (Polling tick, п. 1) — stall по умолчанию 600000 мс, 0 или отрицательное отключает; тихая команда шлёт `tool_heartbeat` раз в минуту до `ITERION_TOOL_NODE_HEARTBEAT_MAX` (1h); `stall.timeout_ms` короче примерно двух минут всё равно убивает тихую команду
- docs/dispatcher.md:1500-1520 (The saved config) — сохранённый конфиг хранится «как написано» (`max_attempts: -1`, `running_state: none` остаются как введены); сохранение при работающем диспетчере перезагружает его
- docs/adr/015-dispatcher-retry-attempt-cap.md:44-62 — `max_attempts` по умолчанию 10; отрицательное — «retry forever»; `failed_state: none` отключает терминальный переход
- docs/diagrams/flow-board-dispatcher.md:124 — «`agent.max_concurrent` — breaks the walk … `agent.max_concurrent_by_state` only skips that candidate»

## Внешние

- https://www.w3.org/WAI/WCAG22/Understanding/labels-or-instructions, обращение 11-11-2026 — «Labels or instructions are provided when content requires user input.» (WCAG 2.2, SC 3.3.2, уровень A; по результатам поиска, страница целиком не загружалась)

## Добавлено в раунде 2

- studio/src/components/Dispatcher/SettingsDrawer.tsx:28-100 — `cfg` в состоянии, `formKey` пересоздаёт форму при загрузке, `onSave` вызывает `dispatcher.saveConfig(cfg)`, ошибки идут в общий баннер; `getConfig()` вызывается при открытии
- studio/src/components/Dispatcher/SettingsDrawer.tsx:219-225 — `update(k, v)` заменяет ключ верхнего уровня; `agent` обновляется как `{ ...(cfg.agent ?? {}), поле }`
- studio/src/api/native.ts:151-157 — `NativeState { name; display?; color?; terminal?; eligible? }`
- studio/src/api/dispatcher.ts:86, 96, 106 — `state_mapping?: Record<string, LabelSelector>` у github, forgejo и общего уровня
- pkg/dispatcher/config.go:356-392 — значения по умолчанию: `DefaultRunningState = "in_progress"`, `DefaultCompletedState = "review"`, `DefaultMergedState = "done"`, `DefaultFailedState = "blocked"`
- pkg/dispatcher/commands.go:524, 589 — `runningTarget: cfg.Agent.RunningState` — снимок текущего конфига в момент завершения запуска
- docs/dispatcher.md:1285-1291 — Hot-reload: `agent.max_concurrent[_by_state]` «applied next dispatch decision», `agent.running_state` «applied next dispatch + revert», `stall.timeout_ms` «applied next tick»
- studio/src/components/Dispatcher/SettingsDrawer.test.tsx:15-35 — тесты подменяют `@/api/dispatcher`, `@/components/ui/Drawer`, `@/store/bots`

### Внешние (раунд 2)

- https://www.w3.org/WAI/WCAG22/Understanding/error-identification.html, обращение 11-11-2026 — «If an input error is automatically detected, the item that is in error is identified» (WCAG 2.2, SC 3.3.1, уровень A; критерий дальше требует описать ошибку текстом)
- https://www.w3.org/WAI/WCAG22/Understanding/use-of-color.html, обращение 11-11-2026 — «Color is not used as the only visual means of conveying information, indicating an action, prompting a response» (WCAG 2.2, SC 1.4.1, уровень A)

## Добавлено в раунде 3

- pkg/dispatcher/dispatcher.go:495-510 — `warnCompletedStateIsLaunchColumn`: `cfg.Agent.CompletedState == ""` (в том числе после `none`) или равенство `RunningState` — выход без предупреждения
- pkg/dispatcher/config.go:656-658 — пустой `tracker.kind` отвергается: «tracker.kind is required (native | github | forgejo | gitlab)»; 678-684 — gitlab требует блок `tracker.gitlab` с host и repo
- pkg/dispatcher/tracker/gitlab.go:28, 149, 240 — `StateMapping map[string]LabelSelector`; `WorkflowState` карточки выводится из меток через `state_mapping`
- studio/src/api/dispatcher.ts:102-109 — `GitLabTrackerConfig` с `state_mapping?: Record<string, LabelSelector>`
- studio/src/components/Dispatcher/SettingsDrawer.tsx:282-296 — форма показывает блоки трекера только для github и forgejo; gitlab в форме не редактируется
