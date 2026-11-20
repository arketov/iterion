---
title: Источники ТЗ — ответчик llm_or_human
---

# Источники ТЗ — ответчик llm_or_human

Каждое утверждение ТЗ о том, как iterion работает сегодня, проверено чтением кода или документации; строки кода указаны для чтения при реализации и сняты с ветки на момент части 1 (строки в требованиях могли сместиться). Контракты и элементы, которых сегодня нет, здесь не перечислены: их вводит ТЗ в своих частях и помечает как новые. Источники требований — в `requirements/sources.md`; здесь только то, на что опираются концепция и глоссарий.

## Часть 1 — концепция

### Ответчик сегодня

- Ответчик на уровне, который станет `none`, — один вызов модели без инструментов и истории: клиент выбирается по `model` узла, сообщение одно — текст входа, вызов — прямая генерация объекта; для `llm_or_human` схема дополняется флагом «нужен человек» — `pkg/backend/model/executor_human.go:54-161` (вызов на 138, флаг на 127-130).
- Ответчик вопроса посреди шага получает только вопросы: строится синтетический human-узел с моделью `interaction_model` и системным промптом `interaction_prompt`, решение «нужен человек» выделяется из ответа — `pkg/backend/model/executor_human.go:188-252`.
- Поле `interaction_model` описано как «модель для режимов llm и llm_or_human, запасной вариант — Model»; у human-узла есть `Model` и `SystemPrompt` и нет поля backend’а — `pkg/dsl/ir/ir.go:248-251`, `pkg/dsl/ir/ir.go:388-409`.
- LLM-половина human-узла читается как прямая генерация: префикс `model:` называет провайдера, backend и ячейка переопределения не применяются — `docs/cloud-llm-credentials.md:1071-1076`.

### Два пути вопроса и реакция на сбой

- Глубина цепочки автоответов ограничена константой 5; превышение (`depth > 5`) завершает прогон с чекпоинтом — `pkg/runtime/resume.go:3185`, `pkg/runtime/resume.go:3207-3212`.
- Выбор по режиму: `human`, `async`, `human_or_host` — пауза; `llm` и `llm_or_human` — ответчик — `pkg/runtime/resume.go:3226-3247`.
- Вопрос посреди шага: при сбое ответчика прогон завершается с чекпоинтом (для `llm` и для `llm_or_human`); при решении «нужен человек» — пауза; расход ответчика записывается на любом исходе — `pkg/runtime/resume.go:3252-3298`.
- Повторный запуск узла: ответы подмешиваются во вход, сессия узла продолжается, глубина растёт на единицу — `pkg/runtime/resume.go:3309-3450`.
- Human-узел с `llm_or_human`: при сбое LLM-половины — пауза для человека; отмена прогона не считается сбоем помощника и завершает прогон с чекпоинтом; расход записывается до обоих выходов — `pkg/runtime/resume.go:2695-2748`.
- Запись Interaction создаётся только при паузе: пауза пишет запись, затем события `human_input_requested` и `run_paused`, а статус и чекпоинт сохраняются одной атомарной записью — `pkg/runtime/resume.go:3740` (функция паузы), `docs/diagrams/flow-pause-resume-rewind.md:58`.

### Канал ask_user

- Нативный `ask_user` проведён для `claude_code` (MCP-сервер), `claw` (внутрипроцессный реестр) и `pi` (встроенное RPC-расширение); на `codex`, `kimi`, `grok`, `opencode` остаётся только текст протокола в промпте — `pkg/dsl/ir/validate_async_backend.go:32-50`.
- Вердикты `interaction-sync` в реестре возможностей: `claude_code` — shipped, `claw` — shipped, `pi` — partial («RPC transport only»), `codex`, `grok`, `kimi`, `opencode` — inert; `session-id-resume` у `claw` — inert, у `claude_code` и `pi` — shipped — `pkg/backend/backendcaps/registry.json` (блоки `claude_code` с 7, `claw` с 331, `codex` с 635, `pi` с 938, `grok` с 1243, `kimi` с 1545, `opencode` с 1847; записи `interaction-sync` и `session-id-resume` в каждом блоке).
- Предупреждение C271 выдаётся для `codex`, `kimi`, `grok`, `opencode` при синхронном `interaction:` — `pkg/dsl/ir/validate_async_backend.go:51-77`, `pkg/dsl/ir/diagnostics_codes.go:287`.
- Включение канала на уровне задачи: `InteractionEnabled` равно «interaction не `none`» — `pkg/backend/model/executor_build_task.go:1506`.
- Тихая недоступность сегодня: у `claude_code` вне песочницы без бинарника iterion — запись `Warn` и возврат без сервера; в песочнице без эндпоинта — запись `Warn`; эндпоинт считается незаданным, если пусты адрес или токен прогона — `pkg/backend/delegate/claude_code_hooks.go:144-159`, `pkg/backend/delegate/claude_code_hooks.go:195-206`.
- Запасной JSON-протокол и протокол `interaction: async` — константы текста, добавляемого к промпту, — `pkg/backend/delegate/delegate.go:40`, `pkg/backend/delegate/delegate.go:52`.
- Образец громкого отказа: узел доски без сервера завершается типизированной ошибкой до запуска CLI — `pkg/backend/delegate/mcp_board.go:28`, тип ошибки — `pkg/backend/delegate/async_capability.go:18`.

### Сессии и форк

- У узлов `agent` и `judge` есть слот сессии — `pkg/dsl/ir/ir.go:270`, `pkg/dsl/ir/ir.go:320`; сессии узлов — `docs/adr/089-session-persist.md`.
- Сохранённый транскрипт сессии `claw` — конверт с историей сообщений — `pkg/backend/model/executor_persist.go:29`.
- Форк `claude_code` использует `--resume <id> --fork-session` — `pkg/backend/delegate/claude_code.go:1435`, `pkg/backend/delegate/claudesdk/process.go:160`.

### Хранилище, события, секреты

- Запись Interaction: поля `ID`, `RunID`, `NodeID`, `Kind`, `RequestedAt`, `AnsweredAt`, `Questions`, `Answers`, `Turns`, `TenantID`, `RetiredAt`; виды — async, await, recovery и пустой (блокирующая пауза); у каждого поля есть тег bson — `pkg/store/run.go:2760-2809`.
- Запись создаётся в обоих хранилищах: файловом и Mongo — `pkg/store/store_interactions.go:19`, `pkg/store/mongo/interactions.go:31`.
- События `human_input_requested` и `interaction_answered` — `pkg/store/event.go:70`, `pkg/store/event.go:78`.
- Перемотка отзывает записи вида async и, по флагу, блокирующие паузы; записи других видов остаются нетронутыми — `pkg/store/interactions_async.go:130-177`; отметка последней перемотки — `pkg/store/run.go:1630-1640`.
- События и их консольные строки проходят маскирование секретов, а данные, которые движок читает обратно (чекпоинт, записи Interaction), хранят значения — `pkg/runtime/engine_events.go:22-38`, `pkg/backend/model/executor.go:917`.
- Формат записи `interactions/<interaction_id>.json` — `docs/persisted-formats.md:511-536`; перечень типов событий — `docs/persisted-formats.md:424`.

### Боты, комментарий на карточку, документация

- `board.comment` — возможность доски — `pkg/boardcaps/boardcaps.go:25`.
- Боевые боты с `interaction: llm_or_human`: `bots/secured-renovacy/main.bot:4790`, `bots/dep-update-guard/main.bot:969`.
- Режимы `interaction` и таблица «Interaction modes» — `docs/human-in-the-loop.md:134-173`; ответ человека и запись обмена — `docs/human-in-the-loop.md:184-203`.
- Принципы «предупреждать, а не отвергать», «граница без переопределения — дефект», паритет `claw` и `claude_code` — `docs/philosophy.md:68-90`, `docs/philosophy.md:314-340`.
- ADR-081: `interaction: async`, записи вида async — `docs/adr/081-async-human-interaction.md`; HTTP-транспорт `ask_user` в песочнице — `docs/async-interaction.md:130-145`.
