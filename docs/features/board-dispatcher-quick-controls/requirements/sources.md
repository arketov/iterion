---
title: Источники
---

# Источники

## Проект

- studio/src/components/shared/DispatcherControlBar.tsx:83-149 — состояния `idle`/`error` (Start), `running` (Pause, Stop), `paused` (Resume, Stop), Settings всегда; Start недоступен без конфига с подсказкой «Save a config in Settings first»
- studio/src/views/Board/Column.tsx:145-268; studio/src/views/Board/Column.tsx:107 — заголовок колонки: ручка, выбор всех, точка цвета, название, счётчик, значки eligible и terminal, меню колонки; ширина колонки `w-72`
- studio/src/views/Board/Column.tsx:95 — `const manageable = name !== "__unmapped__";`
- studio/src/views/Board/board/BoardColumnsArea.tsx:66-99 — меню и перестановка колонок только в плоском виде («swimlane columns stay clean»)
- studio/src/views/Board/index.tsx:104-116, 499-508 — панель и опрос диспетчера только при `dispatcher_enabled`; в облаке он выключен
- studio/src/views/Dispatcher/index.tsx:311, 472-477 — та же панель кнопок; занятость по колонкам `per_state_used/per_state_max`
- studio/src/api/dispatcher.ts:224-240 — `getConfig` (404 превращается в `null`) и `saveConfig` (`PUT /config` целым конфигом)
- studio/src/components/Dispatcher/columnLimits.ts:28-32 — `parseLimit`: только десятичные цифры, не больше 2^53 - 1
- studio/src/components/Dispatcher/SettingsDrawer.tsx:74-105 — форма читает конфиг при открытии и сохраняет его целиком
- studio/src/components/Dispatcher/SettingsDrawer.tsx:379 — `value={cfg.agent?.max_concurrent ?? 2}`
- pkg/dispatcher/config.go:362, 531-532 — `DefaultMaxConcurrent = 4`, подставляется при отсутствии ключа или нуле
- pkg/dispatcher/config.go:722-727 — проверка `max_concurrent >= 1` и лимита колонки `>= 0`
- pkg/dispatcher/manager.go:333-400 — сохранение: проверка, запись, перезагрузка запущенного диспетчера; версии конфига нет
- pkg/dispatcher/manager.go:1122-1132 — у остановленного диспетчера снимок пустой
- pkg/dispatcher/loop.go:415-425 — слот: общий лимит, затем лимит колонки
- pkg/dispatcher/retry.go:354-369 — запуск занимает слот колонки, из которой карточка взята впервые
- pkg/dispatcher/commands.go:209-211 — новая карточка без слота не берётся и помечается как ожидающая
- docs/dispatcher.md:182-194 — «The slot accounting is global … plus per-state»; «A run holds the slot of the column its card was first claimed from»
- docs/dispatcher.md:1365 — `agent.max_concurrent[_by_state]`: «applied next dispatch decision»
- docs/dispatcher.md:1606-1608 — «Saving while the dispatcher runs reloads it»
- docs/diagrams/flow-board-dispatcher.md:112 — локальный диспетчер берёт карточки из eligible-колонок

## Внешние

- https://www.w3.org/WAI/WCAG22/Understanding/target-size-minimum.html, обращение 22-12-2026 — «The size of the target for pointer inputs is at least 24 by 24 CSS pixels, except when:»
- https://www.w3.org/WAI/ARIA/apg/patterns/spinbutton/, обращение 22-12-2026 — «Up Arrow: Increases the value.»; «Down Arrow: Decreases the value.»; «The spinbutton element has the aria-valuenow property set to a decimal value»
