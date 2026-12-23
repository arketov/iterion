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

## Часть 2 — контракт DSL

Строки кода сняты с ветки на момент части 2.

### Поля `interaction*` сегодня

- Свойства `interaction` (перечисление из семи слов), `interaction_prompt` (идентификатор), `interaction_model` (строка из одного слова; ссылка `{{vars.x}}`, затем `${VAR:-значение}`) — в реестре свойств; общий набор `agent` и `judge` и набор `human` содержат все три, у workflow есть только `interaction` — `pkg/dsl/spec/spec.go:318-320`, `pkg/dsl/spec/spec.go:354`, `pkg/dsl/spec/spec.go:487`, `pkg/dsl/spec/spec.go:608`.
- Формы значений реестра: целое без знака, число без знака, строка — кавычки или одно слово — `pkg/dsl/spec/spec.go:31-62`; `timeout` — строка из одного слова, `max_cost_usd` бюджета — число — `pkg/dsl/spec/spec.go:311`, `pkg/dsl/spec/spec.go:622`.
- Недопустимое слово `interaction` — ошибка E020 с перечислением допустимых слов; свойства узла `timeout` и `session_slot` читаются в ветви обычных идентификаторов, не как зарезервированные слова — `pkg/dsl/parser/parser_nodes.go:96-104`, `pkg/dsl/parser/parser_nodes.go:163-171`, `pkg/dsl/parser/parser_nodes.go:402-410`, `pkg/dsl/parser/parser_nodes.go:454-475`; коды E002, E012, E020 — `pkg/dsl/parser/diagnostic.go:11`, `pkg/dsl/parser/diagnostic.go:26`, `pkg/dsl/parser/diagnostic.go:31`.
- Причина не резервировать новые слова лексера — бот, называющий узел или поле схемы тем же словом, перестал бы компилироваться — `pkg/dsl/parser/parser_nodes.go:605-610` (комментарий к `env_expansion`).
- Строка читается как строка в кавычках или одно слово, число — как целое или число с точкой; `interaction` у workflow — `pkg/dsl/parser/parser_helpers.go:1134-1147`, `pkg/dsl/parser/parser_helpers.go:1162-1174`, `pkg/dsl/parser/parser_helpers.go:1197-1210`, `pkg/dsl/parser/parser_workflow.go:180-185`, `pkg/dsl/parser/parser_workflow.go:256-261`.
- Повтор свойства узла отдельной диагностики не имеет: значение присваивается в порядке чтения, действует последнее — `pkg/dsl/parser/parser_nodes.go:163-171`, `pkg/dsl/parser/parser.go:848-853`.
- Прочие виды узлов (`router`, `tool`, `compute`) полей `interaction*` не имеют и отвечают «неизвестное свойство» — `pkg/dsl/spec/spec.go:468-480`, `pkg/dsl/parser/parser_nodes.go:107-109`.

### Эффективный interaction и IR

- Поля interaction в IR — режим, промпт, модель; у workflow — указатель на режим по умолчанию — `pkg/dsl/ir/ir.go:265-270`, `pkg/dsl/ir/ir.go:52`.
- У `agent` и `judge` значение workflow подставляется в узел при компиляции, когда режим узла `none`; значение `none` на узле уступает workflow — `pkg/dsl/ir/compile.go:199-209`, `pkg/dsl/ir/compile.go:769-774`, `pkg/dsl/ir/compile.go:1148-1152`.
- У `human`-узла без своего режима действует `human`, а значения workflow `none` и `async` не передаются — `pkg/dsl/ir/compile.go:1377-1387`.
- `human` с `llm`, `llm_or_human`, `review` без `model` и `interaction_model` или без `output` — ошибка C018 — `pkg/dsl/ir/compile.go:1414-1426`.
- Сериализации IR целиком не найдено: у структур IR нет json-тегов, а JSON-кодирование есть у AST; движок прогона сериализует как JSON только контракт workflow — `pkg/dsl/ir/ir.go:40-60`, `pkg/runtime/engine_run.go:729`.
- Workflow один на файл (C007) — `docs/references/diagnostics.md`, строка C007.

### Диагностики

- C313 — образец предупреждения об отбрасываемом значении: компилятор выдаёт его после сборки `human`-узла, одно предупреждение на группу — `pkg/dsl/ir/compile.go:1495-1542`, `pkg/dsl/ir/diag_catalog.go:298`, `docs/references/diagnostics.md:233`.
- C271 — синхронный interaction на `codex`, `kimi`, `grok`, `opencode`: проверка требует `interaction`, отличного от `none` и `async` — `pkg/dsl/ir/validate_async_backend.go:51-77`, `docs/references/diagnostics.md:212`.
- C122 — `timeout` узлов `agent` и `judge`: положительная длительность Go после подстановки `${VAR:-значение}`; пустое значение после подстановки откладывается на исполнение — `pkg/dsl/ir/validate_nodes.go:1787-1818`, `pkg/dsl/ir/diagnostics_codes.go:186`, `pkg/dsl/ir/diag_catalog.go:194`, `docs/references/diagnostics.md:119`.
- Значения `${…}` в маршрутных полях и в `timeout` — настройки прогона, читающие окружение, предупреждение C315; новые поля в перечень не входят — `pkg/dsl/ir/validate_env_dials.go:195-224`, `docs/references/diagnostics.md:235`, `docs/adr/132-a-run-reads-no-environment.md`.
- Ссылки `{{vars.x}}` разрешаются в полях маршрута, включая `interaction_model` — `pkg/dsl/ir/validate_routing_refs.go:250-280`, `docs/merge-gate.md:190-192`.
- Последний занятый код в перечне — C361; C358 (codemode под гейтом разрешений), C360 и C361 заняты, C359 оставлен за следующим кодом upstream; коды этого репозитория перенумеровываются при слияниях с upstream — `pkg/dsl/ir`. Правило выдачи — следующий свободный код — `docs/adr/132-a-run-reads-no-environment.md`. C272–C274 заняты проверкой бандлов, C300–C305 — контрактами — `pkg/bundlelint`, `docs/references/diagnostics.md`.
- Каждый код перечня обязан иметь строку в справочнике диагностик и в каталоге с заголовком и исправлением; строка заголовка кода в справочнике — одна — `pkg/dsl/ir/diag_codes_test.go:100-160`, `pkg/dsl/ir/diag_catalog_test.go:20-55`.
- Справочник диагностик ведётся вручную, строки идут группами по теме, а не строго по номеру: за C271 следуют C272–C274 и затем C260 — `docs/references/diagnostics.md:205-225`.
- E-коды парсера в справочнике диагностик не описаны — `docs/references/diagnostics.md` (поиск по `E020` пуст).

### Тексты промптов на этапе компиляции

- `{{include "файл"}}` раскрывается при компиляции; нечитаемый файл — C055; раскрытый текст попадает в IR — `pkg/dsl/ir/prompt_include.go:42-63`, `pkg/dsl/ir/compile.go:118-125`, `pkg/dsl/ir/ir.go:1532-1536`.
- Групповое разворачивание клонирует AST целиком: строки подставляются (параметры группы), остальные значения копируются — `pkg/dsl/ir/group_expansion.go:78-142`.
- У `agent` и `judge` свойства `system` и `user`, у `human` — `system` и `instructions`; `interaction_prompt` — промпт ответчика — `pkg/dsl/spec/spec.go:309-310`, `pkg/dsl/spec/spec.go:485-486`, `pkg/dsl/spec/spec.go:319`.
- В каталоге ботов `ask_user` упоминают тексты `bots/app-dev/main.bot:229`, `bots/evolve/main.bot:125`, `bots/evolve/main.bot:153`; число узлов с эффективным `interaction: none` не измерялось (ОВ-2.4).

### Слои DSL

- JSON-кодирование AST: структуры узлов и workflow, перечисления кодируются словами реестра, неизвестный режим отвергается при декодировании — `pkg/dsl/ast/jsonenc.go:475`, `pkg/dsl/ast/jsonenc.go:527`, `pkg/dsl/ast/jsonenc.go:581`, `pkg/dsl/ast/jsonenc.go:1822-1823`, `pkg/dsl/ast/jsonenc.go:2500-2502`, `pkg/dsl/ast/jsonenc.go:2703-2708`.
- YAML-двойник: записывается явными строками, читается через разбор `.bot` — `pkg/dsl/author/write.go:1073-1077`, `pkg/dsl/author/write.go:1321-1325`, `pkg/dsl/author/write.go:1508-1509`, `pkg/dsl/author/author.go:47-70`.
- Обратная печать `.bot`: `interaction*` у `human`, у workflow и общий блок полей `agent` и `judge` — `pkg/dsl/unparse/unparse.go:899-906`, `pkg/dsl/unparse/unparse.go:1280-1281`, `pkg/dsl/unparse/unparse.go:1906-1913`.
- Студия: типы документа, формы и сгенерированный реестр — `studio/src/api/types.ts:558-560`, `studio/src/api/types.ts:628-630`, `studio/src/api/types.ts:678-680`, `studio/src/api/types.ts:782-784`, `studio/src/api/types.ts:894`, `studio/src/components/Panels/forms/AgentForm.tsx:324-352`, `studio/src/components/Panels/forms/HumanForm.tsx:39`, `studio/src/components/Panels/forms/HumanForm.tsx:96-119`, `studio/src/components/Panels/WorkflowSettingsForm.tsx:115-125`, `studio/src/components/Panels/forms/FormField.tsx:289-299`, `studio/src/lib/iterDsl.generated.ts:1-4`.
- Глубина цепочки сегодня — константа 5; отсчёт с нуля, отказ при глубине больше константы — `pkg/runtime/resume.go:3464-3497`.

### Справочники и проверки, которых касаются поля

- Справочники свойств и грамматики и модуль студии генерируются из реестра; проверка свежести — `pkg/dsl/spec/docs_fresh_test.go:19-69`, `docs/references/dsl-grammar.md:5`.
- Машинная грамматика правится вручную и держится проверкой против реестра — `docs/grammar/iterion_v1.ebnf:196-231`, `docs/grammar/iterion_v1.ebnf:296-300`, `docs/grammar/iterion_v1.ebnf:425-450`, `pkg/dsl/spec/ebnf_test.go:173-270`.
- Прозаический перечень свойств `human`-узла в справочнике грамматики вне сгенерированных областей — `docs/references/dsl-grammar.md:251`.
- Соответствие парсера и реестра, справочник и схема автора, перечисления JSON, грамматика верхнего уровня — `pkg/dsl/spec/conformance_test.go`, `pkg/dsl/spec/conformance_form_test.go`, `pkg/dsl/spec/conformance_profile_test.go:20`, `pkg/dsl/spec/author_reference_test.go`, `pkg/dsl/spec/jsonschema_test.go`, `pkg/dsl/ast/jsonenc_wire_enum_test.go:27`, `pkg/dsl/parser/grammar_docs_completeness_test.go:34-60`.
- Все блоки `iter` дерева `docs/`, включая `docs/features/`, компилируются настоящими парсером и компилятором — `pkg/dsl/ir/docs_snippets_test.go:233-300`, `pkg/dsl/docfences/docfences.go:45-76`.
- Цепочка приоритета `run override > node DSL > workflow DSL > env > default` описывает пять запускаемых настроек; новые поля идут по короткой цепочке «узел, workflow, умолчание» — `docs/settings-precedence.md:3-18`.
- Принципы «предупреждать, а не отвергать» и «граница без переопределения — дефект» — `docs/philosophy.md:68-90`.

## Часть 3 — журнал: запись, хранение, ключ

Строки кода сняты с ветки на момент части 3.

### Запись Interaction сегодня

- Поля записи, их теги json и bson, все с `omitempty`, кроме `id`, `run_id`, `node_id` и `requested_at`: `id` (`interaction_id` в BSON), `run_id`, `node_id`, `kind`, `requested_at`, `answered_at`, `questions`, `answers`, `turns`, `tenant_id`, `retired_at` — `pkg/store/run.go:2872-2902`; виды `async`, `await`, `recovery` и пустой — `pkg/store/run.go:2853-2869`.
- Набор свободных значений кодека точных записей для Interaction — `questions`, `answers`, `turns/…/verdict`; остальные поля идут обычными тегами; расшифровка JSON — обычный разбор без запрета неизвестных полей — `pkg/store/record_codec.go:40`, `pkg/recordcodec/json.go:40-58`; правило «новые поля аддитивны, неизвестные не отвергаются» — `docs/persisted-formats.md:564-570`.
- Идентификатор записи: пауза — `<прогон>_<узел>` для узла вне циклов и первого исполнения, `<прогон>_<узел>_<итерация>` в одном цикле, с кодированным путём итераций в нескольких; пауза ветви добавляет `_branch_<ветвь и путь>`; при паузе по разрешению инструмента добавляется `_approval_…` — `pkg/runtime/resume.go:4188-4243` (пауза), `pkg/runtime/resume.go:4309-4329` (идентификатор), `pkg/runtime/branch.go:620-631` (ветвь).
- Пауза пишет запись до событий и до атомарной записи статуса и чекпоинта; возобновление загружает запись паузы, дописывает `answers` и `answered_at`, пишет её целиком и затем событие `human_answers_recorded`; если файла записи нет, запись восстанавливается из вопросов чекпоинта без остальных полей — `pkg/runtime/resume.go:4241-4303`, `pkg/runtime/resume.go:1737-1783`.
- Прежние идентификаторы паузы повторяются в заходе: вторая пауза того же захода пишет запись с тем же идентификатором, то есть заменяет прежнюю; проверка «ответ уже записан» для human-узла ищет запись по тому же идентификатору — `pkg/runtime/resume.go:4205-4243`, `docs/resume.md:746-861`.
- Глубина цепочки автоответов: счётчик `depth` начинается с 0 у внешнего вызова и растёт на единицу при повторном запуске узла, потолок — константа 5, проверка `depth > 5` — `pkg/runtime/resume.go:3464-3471`, `pkg/runtime/resume.go:3493-3497`, `pkg/runtime/resume.go:3793-3805`.
- Вопросы посреди шага — карта «ключ вопроса → текст»; служебные ключи начинаются с `_` (`_session_id`, `_queued_operator_messages`, `_prior_ask_user_question`) — `pkg/backend/model/executor_retry_policy.go:193-195`, `pkg/backend/delegate/delegate.go:2049-2073`, `pkg/backend/delegate/delegate.go:2118`; запасной протокол называет карту `_interaction_questions` — `pkg/backend/delegate/delegate.go:44`.
- Путь итераций узла — `<цикл>=<счётчик>` через `;` в лексикографическом порядке имён циклов, содержащих узел (по телу цикла и по рёбрам цикла); в ветви счётчики охватывающих циклов объединяются со счётчиками ветви, пустой набор ветвь кодирует словом `root` — `pkg/runtime/resume.go:4371-4420`, `pkg/runtime/parallel_checkpoint.go:37-62`.

### Хранилища

- Файловое хранилище: запись — файл `interactions/<id>.json`, замена атомарная под блокировкой записи прогона; идентификатор проходит проверку на разделители пути, `..` и управляющие символы; список — по имени файла — `pkg/store/store_interactions.go:17-45`, `pkg/store/store_interactions.go:146-179`, `pkg/store/store_atomic.go:147-172`; раскладка каталога — `docs/persisted-formats.md:8-29`.
- Файловое хранилище: ответ с проверкой «ещё не отвечена» — загрузка, проверка `answered_at`, запись целиком под блокировкой прогона — `pkg/store/store_interactions.go:97-141`.
- Mongo: `_id` — пара «прогон, идентификатор»; запись — замена с upsert по `_id` с фильтром владельца; чтение — по `_id`; список — по `requested_at`; ответ с проверкой — условное обновление только `answers` и `answered_at`, условие `answered_at` пусто — `pkg/store/mongo/interactions.go:17-129`; индекс по `run_id` — единственный дополнительный индекс коллекции — `pkg/store/mongo/store.go:471-477`; коллекция входит в состав чистящихся при удалении прогона — `pkg/store/mongo/runs.go:225-250`.
- Хранилище и документы: запись Interaction в Mongo — «`interactionDoc`, оборачивающий `store.Interaction`», `_id` пара, без TTL, двойник — файл `interactions/<id>.json` — `docs/diagrams/data-model-runs.md:458`.
- Единого признака «запись не найдена» нет: файловое хранилище оборачивает ошибку файловой системы, Mongo — ошибку драйвера об отсутствии документа — `pkg/store/store_interactions.go:79-89`, `pkg/store/mongo/interactions.go:43-60`. Признак «прогон не найден» существует для чтения прогона — `pkg/store/run.go:19-29`, но чтение записи его не поднимает: при отсутствующем прогоне файловое хранилище берёт формат по умолчанию и продолжает чтение, Mongo берёт формат версии 1 и отдаёт ошибку драйвера об отсутствии документа; признак «прогон не найден» поднимается только под привязкой incarnation данных прогона — `pkg/store/value_records_fs.go:14-30`, `pkg/store/run_data_binding.go:221-224`, `pkg/store/mongo/value_records.go:22-35`.
- Отзыв: записи async отзываются всегда, пустого вида — только по флагу блокирующих, остальные виды пропускаются; перемотка вызывает отзыв с флагом блокирующих; отозванная запись не входит в списки ожидающих и отвеченных async — `pkg/store/interactions_async.go:49-56`, `pkg/store/interactions_async.go:130-177`, `pkg/runview/rewind.go:676`.
- Общий набор conformance не содержит случая, пишущего или читающего запись Interaction (поиск `WriteInteraction`, `LoadInteraction`, `ListInteractions`, `AnswerInteraction`, `RetireInteractions` по `pkg/store/storetest` пуст); список групп — `pkg/store/storetest/conformance.go:58-129`; записи Interaction проверяют тесты хранилищ отдельно — `pkg/store/run_payload_composed_test.go`, `pkg/store/mongo/value_records_test.go`.

### Маскирование

- События и их строки консоли проходят маскировщик исполнителя, если он есть; данные, которые движок читает обратно (чекпоинт, записи Interaction), хранят значения; пауза маскирует событие, а не запись — `pkg/runtime/engine_events.go:23-46`, `pkg/runtime/resume.go:4161-4184`; интерфейс маскировщика не возвращает ошибки — `pkg/runtime/node_output.go:503-505`, `pkg/backend/model/executor.go:919-921`.
- Маскирование заменяет значения зарегистрированных секретов их именами-заместителями, а похожие на секрет неизвестные места — общей меткой; пустая охрана ничего не меняет — `pkg/backend/secretguard/secretguard.go:826-850`, `pkg/backend/secretguard/secretguard.go:986-996`.

### Потребители записи

- `iterion runs questions` показывает только ожидающие async; `iterion runs answer` отказывает записи не вида async — `pkg/cli/interactions.go:25-50`, `pkg/cli/interactions.go:74-76`; HTTP: `GET /api/runs/{id}/interactions/pending` и `POST /api/runs/{id}/interactions/{iid}/answer`, отказ записи не вида async — `pkg/server/runs.go:67-68`, `pkg/server/runs_steer.go:161-176`, `pkg/runview/service_interactions.go:62-69`, `pkg/runview/service_interactions.go:127-133`. Других HTTP-маршрутов, отдающих записи Interaction, нет (поиск по `pkg/server` и `pkg/runview`).
- Запись паузы читают по указателю чекпоинта и берут из неё только вопросы и время запроса: интерактивный ответ CLI, JSON паузы команд `run` и `resume`, карточка конвейера, уведомление пользователю — `pkg/cli/run_outcome.go:42`, `pkg/cli/run.go:1310`, `pkg/server/pipeline_boards_projection.go:938`, `pkg/usernotify/dispatcher.go:345`.
- `iterion inspect`: сводка записи узла содержит `id`, `requested_at`, `answered_at`, `questions`, `answers`, `error`; список записей строится по событиям захода `human_input_requested` и `human_answers_recorded` с полем `interaction_id`; текстовый вывод печатает `ID`, `Requested`, `Answered` и ключи вопросов; режим `--full` отдаёт записи целиком в JSON — `pkg/cli/inspect_node.go:89-96`, `pkg/cli/inspect_node.go:536-580`, `pkg/cli/inspect_node.go:694-712`, `pkg/cli/inspect.go:105-120`, `pkg/cli/inspect.go:219-236`; команда и секции — `docs/cli-reference.md:216-229`.

## Часть 4 — журнал: события и строки run console

Строки кода сняты с ветки на момент части 4.

### Событие, его запись и строка консоли сегодня

- Типы событий — строковые константы; рядом лежат `human_input_requested`, `run_paused`, `human_answers_recorded`, `interaction_answered`; признак `async` пишется в данные только со значением `true` и читается одним помощником — `pkg/store/event.go:70-83`, `pkg/store/event.go:1159-1170`. Конверт события: `seq`, `timestamp`, `type`, `run_id`, `branch_id` и `node_id` с `omitempty`, `data` — свободная карта, `log_offset`, `active_ms` — `pkg/store/event.go:1121-1157`.
- Реестра «известных типов событий» нет: потребители выбирают действие по типу, неизвестный тип в списках не упоминается — `pkg/store/event.go` (константы), `pkg/alert/manager.go:505-515`, `pkg/runview/snapshot.go:648-649`.
- Единый путь записи события: проверка области завершения, затем маскирование данных исполнителем (кроме `human_answers_recorded`), штампы `node_finished` и попытки, запись в хранилище, обратный вызов наблюдателя, строка консоли из тех же (замаскированных) данных — `pkg/runtime/engine_events.go:22-74`. Строка консоли печатается после успешной записи и выбирается по типу; у `human_input_requested` она называет только узел (`Human input requested: <узел>`), у `node_finished` — стоимость в формате `$%.4f` — `pkg/runtime/engine_events.go:102-203`.
- Пауза: запись Interaction, затем `human_input_requested` (данные собирает сборщик паузы: вопросы и дополнения, прогон через маскирование, затем `interaction_id`), затем `run_paused`, затем атомарная запись статуса и чекпоинта — `pkg/runtime/resume.go:4161-4173`, `pkg/runtime/resume.go:4188-4303`. Дополнения паузы мидстеп-вопроса: `source` и `backend` (и `await` для await-паузы) — `pkg/runtime/resume.go:3985-3988`, `pkg/runtime/resume.go:4017-4020`; паузы human-узла несут `instructions` — `pkg/runtime/resume.go:3296-3322`; пауза восстановления несёт `recovery_code`, `recovery_reason` — `pkg/runtime/recovery_dispatch.go:174-209`; пауза ветви — `pkg/runtime/branch.go:620-636`.
- Событие `node_started` несёт `kind`, `iteration` и, если не пуст, `iteration_path`; в ветви — те же поля — `pkg/runtime/engine_exec.go:320-336`, `pkg/runtime/branch.go:680-690`.
- Конверт `human_input_requested` сегодня без `iteration`; студия берёт итерацию из `node_started` — `studio/src/lib/runChat/messagesFromEvents.ts:572-585`.

### Маскирование

- Исполнитель реализует маскирование данных события как глубокую копию со скрабом каждого строкового листа; ключи карт, числа и булевы не затрагиваются; нулевая охрана возвращает данные как есть — `pkg/backend/model/executor.go:915-921`, `pkg/backend/secretguard/secretguard.go:942-995`.
- Скраб заменяет значения зарегистрированных секретов их именами-заместителями, а токен-подобные неизвестные места — меткой по умолчанию `[redacted]`; порог эвристики 0,7; общий высокоэнтропийный запасной вариант (оценка 0,6) исключён по умолчанию, а чистый hex длиной 32, 40 и 64 символа дополнительно исключён из него — `pkg/backend/secretguard/secretguard.go:128-131`, `pkg/backend/secretguard/secretguard.go:144-155`, `pkg/backend/secretguard/secretguard.go:827-845`, `pkg/backend/tool/privacy/detector/secret_rules.go:238-269`.
- Единственное исключение из общего прохода — `human_answers_recorded`: его `interaction_id` ставится после узкого скраба ответов, потому что идентификатор должен пережить совпадение с зарегистрированным значением — `pkg/runtime/engine_events.go:39-45`, `pkg/runtime/resume.go:4153-4159`.
- Строка консоли проходит ещё и маскирование логгера прогона, который подключает охрану секретов запуска; формат строки — время, символ, текст; Warn печатается с символом `⚠️` — `pkg/log/log.go:261-312`, `pkg/log/log.go:335-366`.
- Уровень журнала по умолчанию — `info`, формат — человекочитаемый в CLI и JSON на сервере, раннере и диспетчере — `docs/observability.md:16-23`.

### Хранение события

- Файловое хранилище: добавление события под блокировкой записи прогона в файл событий; чтение строки ограничено 10 МиБ — `pkg/store/store_events.go:21-60`, `pkg/store/store_events.go:253-254`, `pkg/store/store.go:14`.
- Mongo: запись документа события тем же кодеком, `seq` и время ставит хранилище; сервер читает события потоком изменений — `pkg/store/mongo/events.go:23-63`, `docs/adr/053-unified-run-streaming.md:79-93`.
- Кодек точных записей считает `data` события свободным значением, поэтому новые ключи данных набор путей не меняют — `pkg/store/record_codec.go:41`. Формат версии 2 сегодня выключен в рабочем пути (`docs/agents/engine/run-value-formats.md:3-8`): события пишутся в прежнем формате; ТЗ от этого не зависит.
- Строки консоли идут отдельным потоком: файл журнала прогона локально, коллекция строк журнала в облаке; запись пачки повторяется ограниченное число раз, затем пачка отбрасывается с громкой ошибкой и не останавливает прогон — `docs/adr/053-unified-run-streaming.md:52-117`, `pkg/runner/runlog_writer.go:17-30`, `pkg/runner/runlog_writer.go:232-262`.

### Потребители событий

- Уведомление пользователю строится из события выхода `run.paused` с `interaction_id` и из записи паузы (узел и текст `instructions` из вопросов); события `human_input_requested` оно не читает — `pkg/usernotify/dispatcher.go:187-193`, `pkg/usernotify/dispatcher.go:336-350`, `docs/notifications.md:12-23`.
- Карточка конвейера досок читает `instructions` и `interaction_id` события `human_input_requested` и время запроса из записи — `pkg/server/pipeline_boards_progress.go:126-134`, `pkg/server/pipeline_boards_projection.go:937-982`.
- Менеджер тревог: `human_input_requested` без `async` и `run_paused` ставят признак ожидания; любое событие, кроме `run_health` и контрольной точки рабочей копии, продвигает отметку прогресса — `pkg/alert/manager.go:441-470`, `pkg/alert/manager.go:505-515`.
- Построитель снимка прогона: `human_input_requested` без `async` ставит выполнение узла в паузу — `pkg/runview/snapshot.go:1285-1296`.
- `iterion inspect`: записи узла выбираются по `interaction_id` у `human_input_requested` и `human_answers_recorded`; токены и стоимость суммируются только по `node_finished`; таблица событий печатает номер, тип, узел, время — `pkg/cli/inspect_node.go:329-335`, `pkg/cli/inspect_node.go:536-553`, `pkg/cli/inspect_node.go:715-728`, `pkg/cli/inspect_node.go:750-761`. Список событий по HTTP — `GET /api/runs/{id}/events` — `pkg/server/runs.go:31`; команда читает события флагом `--events` и секцией `events` — `pkg/cli/inspect.go:21`, `docs/cli-reference.md:216-229`. `iterion runs questions` и `iterion runs answer` события не читают — `pkg/cli/interactions.go`.
- Стоимость в событиях читается по именам `_cost_usd` (`node_finished`: `pkg/cli/report.go:666`, `pkg/server/runs_stats.go:306-312`, `pkg/runtime/engine_events.go:144`) и `cost_usd` (события шагов модели и извлечения: `pkg/backend/model/hooks.go:1379`, `pkg/backend/model/hooks.go:1449`, `pkg/backend/model/structured_extraction.go:118`, `pkg/runner/loop_metrics.go:845`, `pkg/runner/loop_extraction_metrics.go:24`).

### Студия

- Приём события проверяет только конверт (числовой `seq` и строковый `type`) и приводит данные к типу события; комментарий в файле: неизвестный или будущий тип деградирует до строки «сквозного» типа — `studio/src/api/runs/events.ts:513-531`. Закрытый список «сквозных» типов ведётся в лад с перечнем типов хранилища — `studio/src/api/runs/events.ts:392-401`. У `human_input_requested` открытая сигнатура данных — `studio/src/api/runs/events.ts:147-169`.
- Редуктор состояния прогона, редуктор снимка и лента сообщений чата выбирают действие по типу и имеют ветку по умолчанию без действий; `human_input_requested` без `async` ставит выполнение узла в паузу и создаёт ожидающий вопрос; ключ вопроса — `node_id` и итерация из `node_started`, а для агентских пауз — `interaction_id` — `studio/src/store/run/reducer.ts:557-576`, `studio/src/store/run/reducer.ts:846-848`, `studio/src/lib/snapshotReducer.ts:165-176`, `studio/src/lib/runChat/messagesFromEvents.ts:528-600`, `studio/src/lib/runChat/messagesFromEvents.ts:883-885`.
- Журнал событий: цвет бейджа по типу с запасным вариантом, предпросмотр — только ключи фиксированного списка (`model`, `reason`, `iteration`, `error`, …); раскрываемое тело есть у инструментальных событий и `run_started` — `studio/src/components/Runs/eventLog/eventModel.ts:5-49`, `studio/src/components/Runs/eventLog/eventModel.ts:94-143`, `studio/src/components/Runs/eventLog/EventRow.tsx:29-110`.
- Вкладка паузы берёт `questions` и сообщение из `message` или `reason` данных `human_input_requested`, пропуская async — `studio/src/components/Runs/detail/PauseTab.tsx:10-45`.
- Типы TypeScript SDK: перечень типов событий с запасным вариантом `string & {}` — `sdks/typescript/src/types.ts:93-117`.

### Прочие проверенные факты

- Консоль прогона показывает два потока — события и журнал; документация студии — `docs/visual-editor.md:141-169`, `docs/adr/053-unified-run-streaming.md:9-12`.
- Диаграммы в `docs/diagrams` — виды над кодом, в настоящем времени, с проверкой инвентаря коллекций (`internal/docsguard`), а не прозы — `docs/diagrams/README.md:1-5`, `docs/diagrams/README.md:85-93`.

## Часть 5 — архитектура ответчика

Строки кода сняты с ветки на момент части 5; номера строк `pkg/runtime/resume.go` в частях 1–3 могли сместиться (константа глубины там сейчас на строке 3471).

### Два вызывающих места и их развилка

- Вопрос посреди шага: до развилки по режиму разрешение инструмента и `await_answers` идут своими путями; `human`, `async`, `human_or_host` — пауза; `llm` и `llm_or_human` — ответчик — `pkg/runtime/resume.go:3493-3534`.
- Движок вызывает ответчика через конкретный исполнитель моделей; если исполнитель другого вида, вопрос уходит человеку паузой в обоих режимах — `pkg/runtime/resume.go:3538-3543`, `pkg/runtime/resume.go:3562-3566`.
- Сбой ответчика на вопросе посреди шага завершает прогон с чекпоинтом в обоих режимах; расход записывается на любом исходе до этого; решение «нужен человек» — пауза — `pkg/runtime/resume.go:3546-3553`, `pkg/runtime/resume.go:3569-3580`.
- Human-узел: `llm` идёт стандартным путём узла, `llm_or_human` — особым путём, который при сбое помощника и при решении «нужен человек» ставит паузу, а отмену прогона не считает сбоем помощника; исполнитель выполняет human-узел прямым вызовом модели — `pkg/runtime/engine_exec.go:188-229`, `pkg/runtime/resume.go:2981-3071`, `pkg/backend/model/executor.go:1993-1994`.
- Повторный запуск спрашивающего узла: ответы кладутся в вход по ключам вопросов, предыдущий обмен пересказывается промпту, идентификатор сессии и отпечаток берутся из вопроса, глубина растёт на единицу — `pkg/runtime/resume.go:3639-3655`, `pkg/runtime/resume.go:3743-3764`, `pkg/runtime/resume.go:3797-3806`.
- Вопрос, который возвращает шаг, называет backend, обслуживший шаг после обхода цепочки, и несёт идентификатор сессии, отпечаток провайдера, снимок беседы `claw` и, при `session: persist`, упакованное состояние сессии — `pkg/backend/model/executor_retry_policy.go:193-250`, `pkg/backend/model/executor_build_task.go:985-1030`.
- Необязательные возможности исполнителя, к которым движок обращается проверкой типа (исправление выхода, установка рабочего каталога и другие) — `pkg/runtime/engine.go:104-154`.
- Принцип «следующий вариант не стоит правки движка» — `docs/philosophy.md`, раздел «Modularity and extensibility are central», подраздел «The Nth-variant test».

### Ответчик и модель сегодня

- Ответчик вопроса посреди шага — синтетический human-узел; его модель — `interaction_model` без отката на модель спрашивающего узла; схема — строковое поле на вопрос; служебные ключи с `_` отбрасываются, кроме заданных вопросов — `pkg/backend/model/executor_human.go:188-281`.
- Человеческий узел отвечает на своей `model`: компилятор записывает и `model`, и `interaction_model`, а прямой вызов читает только `model` — `pkg/dsl/ir/compile.go:1414-1430`, `pkg/backend/model/executor_human.go:62`.
- Пустая спецификация модели отвергается разбором — `pkg/backend/model/registry.go:717-723`. Вывод «узел `agent` или `judge` без `interaction_model` получает сбой ответчика» сделан чтением кода; прогон не выполнялся. Боевые боты `bots/secured-renovacy/main.bot` и `bots/dep-update-guard/main.bot` не задают `interaction_model` (поиск по файлам пуст).
- Документированное поведение — «`interaction_model`, запасной вариант — `Model`»: `pkg/dsl/ir/ir.go:269`; проверка учётных данных запуска откат предполагает — `pkg/backend/model/override_fold.go:338-348`, `pkg/backend/model/override_fold.go:995-1006`; реестр точек вызова создаёт точку ответчика только при заданном `interaction_model` — `pkg/backend/model/call_sites.go:223-226`.

### Учётные данные, каскад, облако

- Точки вызова: ответчик вопроса посреди шага — прямой «спасательный» вызов на хосте; human-узел — прямой вызов, при `llm_or_human` деградирующий в паузу — `pkg/backend/model/call_sites.go:25-44`, `pkg/backend/model/call_sites.go:223-240`.
- Прямой вызов разрешает провайдера внутри процесса: учётные данные прогона из контекста, без них — окружение процесса — `pkg/backend/model/claw_resolution.go:151-164`, `pkg/backend/model/registry.go:1096-1103`, `pkg/backend/model/registry.go:1271-1290`.
- Human-узел читается как прямая генерация без backend’а и без ячеек каскада; список разрешённых провайдеров читает его как любой первичный маршрут — `docs/cloud-llm-credentials.md:1068-1076`.
- Каскад «поле узла < переопределения политики < переопределения запуска», ячейки правят `backend`, `model`, `provider`, `effort` узла или маршрута — `docs/cloud-llm-credentials.md:1043-1100`, `docs/agents/backends/gateway.md:11-24`.
- Запечатанный пакет учётных данных проходит через очередь, раскрывается на runner’е и кладётся в контекст движка — `docs/cloud-architecture.md:79-107`; один владелец прогона — `docs/philosophy.md`, раздел «Cloud-native by construction».

### Реестр возможностей и сессии

- Потребитель читает строку предикатом «предлагает» (`shipped` или `partial`); пользовательские backend’ы не получают ни возможности, ни компиляторного отказа; пример потребителя — предупреждение C271 по `interaction-sync` — `pkg/backend/backendcaps/backendcaps.go:286-294`, `docs/backend-capability-registry.md:1-7`, `pkg/dsl/ir/validate_async_backend.go:51-77`.
- Строки про ответчика в реестре нет (поиск `answerer` по реестру пуст); вердикты соседних строк: `interaction-sync` — `shipped` у `claude_code` и `claw`, `partial` у `pi`, `inert` у остальных; `session-persist` — `shipped` у `claude_code`, `claw`, `codex`, `pi`; `session-id-resume` у `claw` — `inert`; `tool-resolution` — `shipped` только у `claw` — `pkg/backend/backendcaps/registry.json`.
- Число ячеек реализации (175) публикуется в документе о реестре и сверяется тестом; тест соответствия потребителей реестру — `docs/backend-capability-registry.md:17`, `pkg/backend/backendcaps/backendcaps_test.go:296-335`, `pkg/backend/model/backendcaps_conformance_test.go:19-80`.
- Слот сессии `claw` назначается только при `session: persist`, а пустой слот означает прежний ключ узла — `pkg/backend/model/executor_build_task.go:1874-1880`, `pkg/backend/delegate/delegate.go:976-978`; транскрипт `claw` — конверт сообщений — `pkg/backend/model/executor_persist.go:23-30`.
- Форк `claude_code`: задача несёт `SessionID` и признак форка, который включает режим `session: fork`; отпечаток провайдера, не совпавший с отпечатком родителя, приводит к сбросу форка на чистую сессию с предупреждением — `pkg/backend/delegate/delegate.go:963-1015`, `pkg/backend/model/executor_build_task.go:2363-2380`.

### Документация и ADR

- Таблица шагов паузы и перечень событий коллекции `events` — `docs/diagrams/flow-pause-resume-rewind.md:49-102`; строка узла «Human» — `docs/agents/engine/dsl-and-runtime.md:38`.
- Последний ADR — 176; следующий свободный номер 177; номера ADR охраняет проверка коллизий — `docs/adr/README.md`, `internal/docsguard/adr_numbers_test.go:1-40`.

## Часть 6 — потолки, сбой ответчика, перезапуск

Строки кода сняты с ветки на момент части 6; номера строк в `requirements/` и в частях 1–3 могли сместиться.

### Глубина цепочки

- Константа потолка 5 и её описание («каждый цикл вопрос → обработчик → повторный запуск увеличивает глубину») — `pkg/runtime/resume.go:3464-3471`.
- Проверка `depth > 5` — первое действие общего входа обработки вопроса и выполняется для всех режимов; глубина внешнего вызова 0, рекурсивный вызов из повторного запуска передаёт глубину плюс единица — `pkg/runtime/resume.go:3493-3498`, `pkg/runtime/resume.go:3793-3806`. Из этого следует, что вопрос глубины 5 обрабатывается, а глубины 6 отклоняется: шесть автоответов подряд (вывод чтением кода; прогон не выполнялся).
- Возобновление после ответа человека на паузу вопроса посреди шага передаёт в повторный запуск глубину 0 — `pkg/runtime/resume.go:1426-1478`.
- Текст отказа по глубине начинается с `node %q exceeded interaction recursion depth (%d > %d)`; прогон становится `failed_resumable` — `pkg/runtime/resume.go:3494-3497`, `pkg/runtime/run_failure.go:304-325`; существующий тест проверяет подстроку `interaction recursion depth` и статус `failed_resumable` у вызова с глубиной 6 в режиме `human` — `pkg/runtime/engine_test.go:2639-2678`.

### Сбой ответчика сегодня

- Вопрос посреди шага: расход ответчика учитывается до проверки ошибки; ошибка — отказ узла с чекпоинтом и текстом `interaction LLM for node %q failed: %v` в обоих режимах; решение «нужен человек» — пауза — `pkg/runtime/resume.go:3538-3584`; отказ с чекпоинтом: статус `failed_resumable`, событие `run_failed`, запасной путь обычной неповторяемой ошибки при отказе записи чекпоинта — `pkg/runtime/run_failure.go:304-325`.
- Human-узел с `llm_or_human`: при сбое ответчика расход учитывается до обоих выходов; отмена прогона — отказ с чекпоинтом; иначе строка Warn, событие `node_recovery` со стратегией `llm_or_human_fallback` и причиной, пауза; при решении «нужен человек» — пауза после учёта расхода — `pkg/runtime/resume.go:2981-3055`.
- Ответчик не имеет своего предела времени или стоимости: прямая генерация вызывается без дедлайна и без счётчика, ошибка возвращается вместе с картой расхода — `pkg/backend/model/executor_human.go:138-160`, `pkg/backend/model/executor_human.go:188-252`.

### Учёт расхода

- Расход ответчика вопроса посреди шага учитывается отдельной записью на спросивший узел, «откладывающим» вариантом: превышение бюджета только отмечается и берётся на следующей границе успеха; запись идёт на контексте, отвязанном от отмены, с пределом 5 с; она засчитывается итерацией; пишет дневной учёт и предупреждения бюджета — `pkg/runtime/budget.go:926-1020`, `pkg/runtime/budget.go:1039-1044`, `pkg/runtime/budget.go:1079-1150`; отложенное превышение берут `pkg/runtime/engine_exec.go:802` и `pkg/runtime/resume.go:3938`.
- Расход читается из карты ответа как токены, стоимость и число вызовов без отчёта о расходе — `pkg/runtime/node_output.go:443-467`.
- Бюджет не читает события шагов модели: итоги раннера по прогону, месячная корзина организации и учёт донора питаются событиями, а не записью расхода — комментарий к учёту, `pkg/runtime/budget.go:936-953`.
- Расход в чекпоинте: поля токенов, стоимости, итераций, длительности и накопленного расхода прогона — `pkg/runtime/checkpoint.go:26-59`; восстановление при возобновлении — `pkg/runtime/checkpoint.go:335-368`.
- Дневной предел расхода пишет накопленную стоимость прогона в момент учёта — `pkg/runtime/budget.go:1104-1109`.
- Часы: пакет часов даёт только чтение текущего времени и подменяемые часы для теста дневного предела; таймеров в нём нет, остальной код вызывает системные часы напрямую — `pkg/clock/clock.go:1-21`.

### Чекпоинт и перезапуск

- Чекпоинт на границе узла пишется «по возможности» после успешного узла, ошибка записи только логируется — `pkg/runtime/engine_exec.go:760-763`; возобновление исполняет узел чекпоинта заново (`restartNodeID = cp.NodeID`) — `pkg/runtime/resume.go:2503-2508`; описание — `docs/resume.md:456-481`.
- Автоответ на вопрос посреди шага не пишет чекпоинт посреди узла: повторный запуск узла идёт внутри обработчика, чекпоинт сохраняется после выхода узла — `pkg/runtime/resume.go:3906-3910`, `pkg/runtime/resume.go:3956-3958`; обработчик ведёт остаток графа своим циклом — `pkg/runtime/resume.go:3473-3482`.
- Построение чекпоинта: если действует ожидающая передача паузы, в него возвращаются поля backend’а исходной паузы — `pkg/runtime/checkpoint.go:65-75`; возобновление после ответа человека держит исходный чекпоинт паузы, пока не долговечен преемник — `pkg/runtime/resume.go:3916-3944`.
- Чекпоинт ветви параллельного исполнения — отдельная часть чекпоинта; ответы возобновления лежат в чекпоинте до захвата возобновляющим исполнителем — `pkg/store/run.go:2650-2702`.
- Набор свободных значений кодека точных записей для чекпоинта, включая ответы возобновления ветви — `pkg/store/record_codec.go:24`.
- Перемотка правит существующий чекпоинт на месте и убирает состояние узлов — `pkg/runview/rewind.go:418`, `pkg/runview/rewind.go:795-815`; форк собирает чекпоинт нового прогона заново — `pkg/runview/fork.go:336`; отзыв записей при перемотке — `pkg/runview/rewind.go:676`, `pkg/store/interactions_async.go:130-177`.
- События `run_rewound`, `budget_warning`, `budget_exceeded` — `pkg/store/event.go:382`, `pkg/store/event.go:393-394`.
- Подбор прогона после падения процесса: статусы возобновления, подбор `running` и сборщик осиротевших прогонов — `docs/resume.md:8-20`, `docs/philosophy.md:174-186`.

### CLI `claude`: стоимость и предел суммы

- Стоимость вызова `claude_code` берётся из итогового сообщения результата — `pkg/backend/delegate/claude_code.go:1483-1498`.
- Обвязка CLI умеет передавать предел суммы флагом `--max-budget-usd`, и у результата есть подтип отказа по этому пределу — `pkg/backend/delegate/claudesdk/process.go:152-153`, `pkg/backend/delegate/claudesdk/message.go:23`, `pkg/backend/delegate/claudesdk/option.go:223-224`. Вызывающего места параметра в `pkg/backend/delegate` поиск не нашёл; использует ли его запуск узла в других пакетах, не проверялось, и ТЗ от этого не зависит.

## Часть 10 — канал ask_user

Строки кода сняты с ветки на момент части 10. Фича в коде не реализована: проверка канала и отказ описаны как новое поведение, ниже — то, на чём они стоят сегодня.

### Где собирается задача узла и сколько раз

- Задачу узла `agent`/`judge` на маршрут собирает один сборщик; ни один другой путь не заполняет поле «interaction включён»: оно равно «interaction не `none`» — `pkg/backend/model/executor_build_task.go:1437`, `pkg/backend/model/executor_build_task.go:1553`.
- Адрес и токен ask-user ставятся на задачу в том же сборщике, и только когда interaction включён, узел в песочнице, а адрес и токен заданы у исполнителя; ставятся оба сразу — `pkg/backend/model/executor_build_task.go:1689`, `pkg/backend/model/executor_build_task.go:2346-2352`.
- Основной маршрут собирается при каждом входе в исполнение узла до цепочки маршрутов; ошибка сборки завершает узел, цепочка не обходится — `pkg/backend/model/executor_build_task.go:821-836`.
- Резервный маршрут с другим backend собирается тем же сборщиком; задача на один backend собирается не больше одного раза за обход цепочки, элементы с тем же backend переиспользуют её — `pkg/backend/model/executor_build_task.go:870-899`, `pkg/backend/model/executor_retry.go:1048-1099`.
- Элемент цепочки, пропущенный отбором `on:`, не собирается; ошибка сборки — неудача этого элемента, обход идёт дальше по тем же правилам `on:` или заканчивается этой ошибкой; решение о пропуске по остыванию принимается после сборки задачи элемента — `pkg/backend/model/executor_retry.go:1353-1358`, `pkg/backend/model/executor_retry.go:1392-1432`, `pkg/backend/model/executor_retry.go:1433-1473`.
- Отказ `interaction: async` на любом маршруте — типизированная ошибка в начале сборщика, до сборки промптов и токенов — `pkg/backend/model/executor_build_task.go:1438-1449`.
- Состояние «один раз на исполнение узла» уже есть для события промпта и для объявлений об отозванных правах рабочей копии; оно живёт одно исполнение узла и сквозь повторные запуски не переходит — `pkg/backend/model/executor_build_task.go:574-640`.
- Повторный запуск узла после ответа собирает контекст исполнения заново (итерация, ресурсы прогона) и исполняет узел целиком — `pkg/runtime/resume.go:3772-3786`.

### Как событие из слоя исполнителя доходит до журнала

- Исполнитель сообщает о событиях внутри узла через набор обратных вызовов, подключаемый при создании исполнителя (отозванные права рабочей копии, смена маршрута) — `pkg/backend/model/executor_hooks.go:395-433`, `pkg/backend/model/executor_build_task.go:2540-2551`.
- Обратный вызов пишет событие в хранилище, зная только узел и данные: ни ветви, ни итерации, ни пути итераций в его записи нет — `pkg/backend/model/hooks.go:319-326`, `pkg/backend/model/hooks.go:1572-1581`.
- Событие рантайма получает ветвь, маскирование данных исполнителем и консольную строку на общем пути записи — `pkg/runtime/engine_events.go:18-61`.
- Контекст исполнения узла собирается рантаймом на каждом пути входа и несёт итерацию и ресурсы прогона — `pkg/runtime/resume.go:3772-3786`.

### Определение «канал недоступен»

- `claude_code` вне песочницы без бинарника — запись Warn и возврат без сервера; в песочнице без адреса или токена — запись Warn и возврат; пустыми считаются адрес или токен — `pkg/backend/delegate/claude_code_hooks.go:140-159`, `pkg/backend/delegate/claude_code_hooks.go:195-206`.
- Нативный сервер вне песочницы запускает бинарник iterion, в песочнице — HTTP-эндпоинт с токеном прогона — `pkg/backend/delegate/claude_code_hooks.go:125-136`.
- Поиск бинарника iterion: рядом с запущенным исполняемым файлом (временные пути сборки Go пропускаются), затем `ITERION_BIN`, затем стандартные пути; на Windows файл — обычный файл с расширением `.exe`, стандартный путь — `%ProgramFiles%\Iterion\iterion.exe`; относительный путь приводится к абсолютному; пустая строка — не найден — `pkg/internal/proc/iterion_binary.go:10-71`, `pkg/internal/proc/iterion_binary.go:87-100`, `pkg/internal/proc/iterion_binary.go:137-156`.
- Вердикт `interaction-sync`: `claude_code`, `claw` — shipped; `pi` — partial («RPC transport only»); `codex`, `grok`, `kimi`, `opencode` — inert; backend, которого нет в реестре, получает вердикт «неизвестно» — `pkg/backend/backendcaps/registry.json` (ячейка `interaction-sync` каждого блока), `pkg/backend/backendcaps/backendcaps.go:188-199`.
- C271 проверяет основной маршрут и явные резервные маршруты, вердикт `inert`, режимы кроме `none` и `async` — `pkg/dsl/ir/validate_async_backend.go:51-77`.
- `pi` на транспорте print не загружает расширение iterion и пишет Warn, что инструменты узла неактивны; транспорт print выбирается переменной окружения `ITERION_PI_MODE=print` — `pkg/backend/delegate/pi.go:527-540`, `pkg/backend/delegate/async_capability.go:46-48`.
- Строки Warn рантайма при подготовке песочницы: токен ask-user не выдан, слушатель не поднят, у дочернего прогона нет слушателя родителя — `pkg/runtime/sandbox.go:1136-1142`, `pkg/runtime/sandbox.go:1346-1352`, `pkg/runtime/sandbox.go:3733`.

### Текст автора и текст движка

- Системный промпт узла — отрендеренное тело объявленного промпта; пустое имя даёт пустой текст — `pkg/backend/model/executor_build_task.go:1968-1983`.
- Пользовательский текст — отрендеренное тело объявленного промпта `user`; если он не объявлен, пользовательским текстом служит сериализованный вход узла — `pkg/backend/model/executor_template.go:26-50`.
- После рендеринга и раскрытия команды рабочей копии движок подставляет перед пользовательским текстом напоминание о прежнем вопросе и ответе; в напоминании названо `ask_user` — `pkg/backend/model/executor_build_task.go:1992-2039`, `pkg/backend/model/executor_template.go:491-525`.
- Протокол взаимодействия добавляется к системному промпту и слово `ask_user` не называет; протокол `interaction: async` называет `ask_user_async` и `ask_user` — `pkg/backend/delegate/delegate.go:40-46`, `pkg/backend/delegate/delegate.go:52-65`.
- Запрос исправления формата дописывается к пользовательскому тексту копии уже собранной задачи; сборщик при этом не вызывается — `pkg/backend/model/executor_reask.go:139`, `pkg/backend/model/executor_build_task.go:1401-1415`.

### Тип ошибки и образец отказа

- Тип «возможность не поддерживается» несёт узел, backend, возможность и совет; сообщение — `node "<узел>": backend "<backend>" cannot serve <возможность> — <совет>`; повтор того же backend отказ не снимает — `pkg/backend/delegate/async_capability.go:16-41`.
- Код отказа узла `CAPABILITY_UNSUPPORTED` присваивается по типу ошибки; в документации — «не повторяется» — `pkg/runtime/error_classify.go:96-102`, `pkg/store/lifecycle.go:130`, `docs/backends.md:572-575`.
- Образец отказа до запуска CLI — узел с правами доски без исполняемого файла, который может обслужить сервер доски; для `ask_user` такого отказа нет — `pkg/backend/delegate/mcp_board.go:23-38`.

### Документы, которые описывают поведение

- «Disabled with a loud per-node warning (never silently)» для слушателя ask-user в песочнице — `docs/async-interaction.md:141-142`.
- Бинарник и слушатель в песочнице; «with no binary able to serve the board, the node is refused, not degraded» — `docs/sandbox.md:2588-2595`.
- Портативная сборка desktop на Windows без соседнего `iterion.exe`: узлы `claude_code` работают без серверов доски и `ask_user` — `docs/windows.md:19`, `docs/desktop.md:70`, `docs/desktop-distribution.md:17-20`.
- C271 в справочнике: «NO dispatch backstop at all … degrades to prompt text in silence» для маршрута, которого источник не решает — `docs/references/diagnostics.md:212`.
- Режимы interaction, синхронные режимы на backend’ах без `ask_user`, «not screened at all» — `docs/human-in-the-loop.md:163-169`.
- Матрица возможностей backend’ов: «warned (C271, sync)» в столбце `ask_user` — `docs/backends.md:192-196`.
- Страницы `docs/agents/backends/` о `claude_code` и хуках `ask_user` не описывают: поиск строки `ask_user` по каталогу находит только упоминание MCP-серверов в страницах о резервных маршрутах, выборе backend’а и codemode — `docs/agents/backends/fallbacks-and-parity.md:63`, `docs/agents/backends/backend-selection.md:13`, `docs/agents/backends/codemode.md:72-73`.
- Резервные маршруты: описание «A fall-through is deliberately loud», три пересечения C176 — `docs/agents/backends/fallbacks-and-parity.md:7-33`.

## Часть 11 — миграция и совместимость

Строки кода и документов сняты с ветки на момент части 11; в требованиях номера строк `.bot` устарели (бот `dep-update-guard` держит `interaction: llm_or_human` на строке 969 вместо 859), поэтому ТЗ называет узлы по имени.

### Каталог и аудит

- Корни каталога и охрана: `catalogRoots` — пакеты `*/*.bot` (пол 35), `../examples/*.bot`, `../examples/*/*.bot`, шаблон диспетчера `pkg/cli/templates/dispatch_bots_default.bot`, `../scripts/adhoc/*.bot`; охрана разбора и компиляции судит только ошибки («Warnings are out of scope») — `bots/catalog_parse_compile_test.go:40, 119, 546`.
- Метод аудита: каждый отслеживаемый `.bot` загружен вместе с фрагментами (загрузка единицы), скомпилирован, по IR выбраны узлы `agent`, `judge`, `human` с эффективным `llm` или `llm_or_human` и узлы `agent` и `judge` с `none`, чей объявленный `system` или `user` без выражений `{{…}}` содержит `ask_user`; отдельный поиск строк `interaction: llm|llm_or_human` по `.bot`, `.json`, `.yaml` совпал с результатом; `{{include}}` в `.bot` каталога нет (поиск пуст). Однократный анализ только чтением, в репозиторий ничего не добавлено.
- `secured-renovacy`: `interaction: llm_or_human` на workflow `secured_renovacy`, `default_backend: "claude_code"`, блок `sandbox:` с образом — `bots/secured-renovacy/main.bot:4788-4830`; тринадцать узлов `agent` (`detect_stack` … `family_align_code`), у каждого `backend: "claude_code"` и `model: "${ITERION_RENOVACY_MODEL_CLAUDE:-claude-opus-5-5}"` — `main.bot:2473-2760`; узлов `judge` и `human` нет; `interaction_model` не задан нигде в боте; `align_code_system` называет `ask_user` — `main.bot:1187, 1274`; промпт `escalation_guidance` объявлен на 150 и не используется ни одним узлом (имя встречается только в комментарии на 56 и в тексте `align_code_system` на 1275).
- `dep-update-guard`: единственный узел режима — `human escalate` с `interaction: llm_or_human` и `model: "${VETTY_MODEL_ESCALATE:-anthropic/claude-opus-5-5}"`; строки `ask_user` в файле нет — `bots/dep-update-guard/main.bot:966-976`; README бота описывает `escalate` как «auto-answers a routine question, pauses for a real architectural decision», утверждений об изменяемом поведении нет — `bots/dep-update-guard/README.md:47`.
- `examples/clarify`: `agent facilitator` с `backend: "claw"`, `model: "{{vars.model}}"` (умолчание `${CLARIFY_MODEL:-anthropic/claude-sonnet-4-6}`) и `interaction: llm`; `ask_user` в тексте нет — `examples/clarify/main.bot:41, 112-122`.
- `evolve`: `agent survey` (`claw`, `interaction` не задан) с `system: survey_system`, чей текст называет «These seed the ask_user pass» — `bots/evolve/main.bot:55-101, 697-707`; `investigate` — режим `human`. Режимы `human` у `app-dev` (`interviewer`) и `whats-next` (`nexie`), `async` у `feature-dev`, `instrument`, `whole-improve-loop` (`campaign`) и `examples/async-questions` (`draft`) — вне области ФТ-9…ФТ-12.
- Тестовые данные: `human gate` с `llm_or_human` — `bots/testdata/input_mapping/human_prompt.bot:23`, `bots/testdata/prose_input_refs/surfaces.bot:134`; `human_gate` с `llm` — `e2e/testdata/exhaustive_dsl_coverage.bot:205`, `pkg/dsl/testdata/exhaustive_dsl_coverage.bot:205`; `plan_gate` с `llm_or_human` — `e2e/testdata/rust_to_go_port.bot:801`, `pkg/dsl/testdata/rust_to_go_port.bot:801`; `aux_runner` с `none` и `ask_user` в пользовательском промпте — `e2e/testdata/claw_tool_coverage.bot:419, 460`; помощник компиляции фикстур e2e судит только `HasErrors` — `e2e/e2e_test.go:37-59`.
- Ни один бот каталога не запускает `secured-renovacy` как подчинённого: имя встречается только в списке маршрутизации шаблона диспетчера и в скрипте генерации навыков `whats-next` — `pkg/cli/templates/dispatch_bots_default.bot:36, 62`, `scripts/adhoc/whats-next-skills-gen.bot:84`.
- Имена пяти полей ответчика не встречаются ни в одном `.bot`, `.yaml`, `.json` репозитория (поиск пуст).
- Бота `bugfix` в репозитории нет (`git ls-files`: ни одного файла с таким именем; узлы `architect` в других ботах к нему не относятся); описание — `requirements/overview.md`, «Исходная формулировка».

### Поведение сегодня, на которое опирается вывод

- Сбой ответчика вопроса посреди шага для `llm` и для `llm_or_human` завершает прогон: `failRunWithCheckpoint` после `ExecuteHumanLLMForInteraction` — `pkg/runtime/resume.go:3538-3584` (`handleInteractionLLM`, `handleInteractionLLMOrHuman`); проверка глубины `depth > maxInteractionDepth` стоит первой в `handleNeedsInteraction` и завершает прогон с текстом «node %q exceeded interaction recursion depth (%d > %d) — backend kept escalating without converging» — `resume.go:3471, 3493-3498`.
- Human-узел с `llm_or_human` при сбое LLM-половины уходит в паузу, пишет `node_recovery` (стратегия `llm_or_human_fallback`), отмену прогона паузой не считает — `pkg/runtime/resume.go:2981-3040`.
- Модель ответчика вопроса посреди шага — `fields.InteractionModel` без отката; разбор спецификации отвергает пустое значение и значение без префикса провайдера (`ParseModelSpec` стоит первым в `resolveSpend`) — `pkg/backend/model/executor_human.go:188-228`, `pkg/backend/model/registry.go:717-723, 1066-1070`; сам вывод «узел без `interaction_model` получает сбой ответчика» — по чтению кода, прогон не выполнялся (часть 5, «Ответчик и модель сегодня»). У human-узла компилятор записывает `model` и `interaction_model`, прямой вызов читает `model` — `pkg/dsl/ir/compile.go:1414-1430`.
- Слушатель ask-user в песочнице поднимается, если в workflow есть хоть один узел `agent` или `judge` с режимом, отличным от `none` (режим workflow уже свёрнут в узел); при сбое токена или привязки пишется Warn и канал отключается; дочерний прогон в песочнице родителя без слушателя родителя слушателя не получает — `pkg/runtime/sandbox.go:1118, 1342-1360, 1373-1383, 3727-3736`.
- Тесты: `TestFailedInteractionLLMBooksItsSpend` запускает агентный узел в режимах `llm` и `llm_or_human` с упавшим ответчиком и требует ошибки прогона (`err == nil` — провал) и расхода в чекпоинте — `pkg/runtime/failed_node_spend_test.go:974-1020`; `TestInteractionDepthGuardFailsRunaway` вызывает проверку на узле режима `human` с глубиной больше константы и требует `failed_resumable` и подстроку «interaction recursion depth» — `pkg/runtime/engine_test.go:2645-2678`; `TestHumanAutoOrPause_LLMFailureFallsBackToHumanPause` — `engine_test.go:1882`; `TestInteractionLLMAutoRespond` и `TestInteractionLLMOrHumanEscalation` идут на подставном исполнителе, не умеющем отвечать, и ждут паузы — `engine_test.go:2204, 2240`. Строка матрицы покрытия `runtime.interaction-modes` называет последние два — `docs/e2e-coverage-matrix.md:269`.
- Поиск строки `ask_user` по тестам DSL, рантайма, CLI и каталога находит упоминания в списках инструментов и вызовах инструмента, но не фикстуру с `interaction: none`, `ask_user` в тексте промпта и утверждением об отсутствии предупреждений — `pkg/dsl/ir/validate_sync_interaction_test.go`, `pkg/dsl/ir/validate_tools_test.go`, `pkg/runtime/ask_secret_test.go` и соседние.
- Блоки `iter` в документации судятся только по ошибкам — `pkg/dsl/ir/docs_snippets_test.go:208-218`.
- `task test:goldens` — `TestGoldens` перекомпилирует бот и сверяет записанный ответ со схемой и инвариантами, ничего не запускает — `pkg/botreplay/goldens_test.go:10-40`, `Taskfile.yml:189-192`; состав `task check` — `Taskfile.yml:656-671`; `task dsl:check` — `Taskfile.yml:837-840`; `task gen:check` (карты, OpenAPI, навыки) — `Taskfile.yml:713-719`.
- Производные артефакты реестра DSL: `iterion dsl spec --write` пишет регионы в `docs/references/dsl-properties.md`, `docs/references/dsl-grammar.md`, `SKILL.md`, `bots/whats-next/skills/iterion-dsl-quickref.md`, `docs/references/author-schema.md` — `pkg/dsl/spec/render.go:20-41`. Golden реестра возможностей — `pkg/backend/backendcaps/testdata/registry.golden.json`.
- Список типов событий в тесте записи всех типов события — неполный подмножественный перечень, добавление типов его не ломает — `pkg/store/store_test.go:349-380`.

### Совместимость данных и очередь

- Правила совместимости: новые поля аддитивны, внешние читатели не отвергают неизвестные ключи, потребители событий игнорируют неизвестные типы и ключи, отсутствие `format_version` читается как V1 — `docs/persisted-formats.md:564-572`; `RunFormatVersion = 1` — `pkg/store/run.go:389`; строгого разбора с отказом на неизвестные ключи в пакетах хранилища, рантайма и просмотра прогонов нет (поиск пуст).
- Mongo: `SaveRun` (переименование и подобное) сохраняет аддитивные поля, отсутствующие в схеме писателя, в том числе внутри чекпоинтов; «takes effect only once every writer has this safeguard» — `docs/persisted-formats.md:574-593`; `SaveCheckpoint` записывает поддокумент `checkpoint` целиком (`$set`) из схемы писателя — `pkg/store/mongo/runs.go:2065-2085`, поэтому исполняющая старая реплика теряет `auto_answers`.
- Идентичность workflow — хэш байтов основного файла, ресурсов пакета, фрагментов и включаемых файлов; «a single-file bot without includes hashes exactly as it always has, so no recorded run compares differently»; снимок источника хранится в IR — `pkg/runview/compile.go:31-40, 686-700`; охрана возобновления — `docs/e2e-coverage-matrix.md:260`.
- Облако передаёт скомпилированный IR (`ir_compiled`) или ссылку на него, а не источник — `pkg/queue/types.go:326-345`, `pkg/runner/loop.go:3382-3395`; разбор IR простой, без отказа на неизвестные ключи, потому свойство узла, едущее в IR, старый раннер отбрасывает молча — `pkg/queue/types.go` (раздел `v=31`, комментарий о `codemode`); версия схемы 35, нижняя граница окна 27 — `pkg/queue/types.go:300, 321`.
- Правила runbook: «Additive field whose omission changes operator intent = breaking change» требует подъёма версии; прецеденты `v26` (`env_expansion`) и `v31` (`codemode`) — свойства узла в IR без нового поля сообщения; при неизменной нижней границе порядок «раннеры первыми» безопасен, версия ставится на каждое сообщение; откат сервера публикует прежнюю версию, которую новые раннеры принимают; формат объявленных, но не поднятых версий — раздел «Checklist: connector packages — NOT YET BUMPED» — `docs/cloud-queue-schema-rollout.md:27-77, 250-275, 304-320, 383-404, 657-689`. Правило порядка «раннеры до серверов или одновременно» для запечатывания учётных данных — `docs/secrets-reference.md`, раздел о модели запечатывания.
- Парковка прогонов диспетчером при паузе человека — `docs/adr/014-dispatcher-paused-run-parking.md`.

## Часть 7 — уровни none и digest

Строки кода сняты с ветки на момент части 7. Фича в коде не реализована: сборка `digest`, чтение истории и усечение описаны как новое поведение, ниже — то, на чём они стоят сегодня.

### Запрос ответчика на уровне none

- Системный текст прямого вызова — отрендеренное тело промпта `SystemPrompt` узла по входу узла; сообщение пользователя — вход, сериализованный в JSON с ключами по возрастанию (после прохода границы модели по листьям); пустой вход — пустой текст и ни одного сообщения; событие промпта вызывается до сборки сообщений — `pkg/backend/model/executor_human.go:84-107`, `pkg/backend/model/executor_template.go:26-50`.
- Для вопроса посреди шага собирается синтетический human-узел: модель `interaction_model`, системный промпт `interaction_prompt`, вход — карта вопросов с ключами, где недопустимые для имени поля символы заменены на `_`; схема — строковое поле на вопрос в порядке обхода карты (порядок не определён), для `llm_or_human` добавляется булев флаг; служебные ключи с `_` отбрасываются, кроме заданных вопросов — `pkg/backend/model/executor_human.go:188-252`, `pkg/backend/model/executor_human.go:127-130`, `pkg/backend/model/executor_human.go:283-316`.
- У настоящего human-узла системный промпт — `system` узла; `interaction_prompt` human-узла в прямом вызове не читается; `model` и `interaction_model` записываются обе — `pkg/backend/model/executor_human.go:86-93`, `pkg/dsl/ir/compile.go:1402-1430`.
- Прямой вызов без сообщений отвергается: нужно хотя бы одно сообщение — `pkg/backend/model/generation.go:38`, `pkg/backend/model/generation.go:612`.
- Движок вызывает ответчика вопроса посреди шага, передавая только вопросы, которые вернул шаг, и поля interaction узла: ни задачи узла, ни истории он не передаёт — `pkg/runtime/resume.go:3538-3593`.
- Граница модели для прямых вызовов: системный текст и каждый текстовый блок сообщений проходят проход известных значений секретов (имена-заместители) — `pkg/backend/model/model_boundary.go:77-115`, `pkg/backend/secretguard/secretguard.go:904-932`.
- Событие промпта: поля `system_prompt` и `user_message` усекаются до 1 МБ в событии, полный текст идёт в журнал прогона, который маскирует записываемое — `pkg/backend/model/hooks.go:87`, `pkg/backend/model/hooks.go:357-381`.

### Задача узла: где рендерится

- Задачу `agent`/`judge` собирает сборщик задачи узла: системный текст — отрендеренное тело объявленного промпта, пользовательский — отрендеренное тело `user` или, если его нет, сериализованный вход; после этого движок подставляет напоминание о прежнем обмене и раскрывает команду рабочей копии — `pkg/backend/model/executor_build_task.go:1437-1480`, `pkg/backend/model/executor_build_task.go:1968-2039`.
- Тексты задачи узла проходят границу модели на пути в backend: известные значения секретов становятся именами-заместителями; собственная копия исполнителя остаётся как есть — `pkg/backend/model/model_boundary.go:15-46`.
- Инструкции human-узла рендерит движок отрендерером для оператора: ссылка, которой нет, даёт пустую строку; рендер получает карту вопросов узла и состояние прогона — `pkg/runtime/resume.go:3304-3348`, `docs/agents/bots/input-reaches-the-model.md:82-90`.
- Прямой вызов human-узла выполняет исполнитель, у которого состояния прогона для рендера инструкций нет; движок вызывает его с входом узла — `pkg/runtime/resume.go:2981-3010`, `pkg/backend/model/executor_human.go:54-161`.

### Вопрос, который вернул шаг, и источник истории

- Вопрос несёт идентификатор сессии, отпечаток провайдера, обслужившего backend, снимок беседы (поле `Conversation`, у `claw` — сериализованные сообщения) и идентификатор незавершённого вызова инструмента — `pkg/backend/model/executor_retry_policy.go:193-250`; собирается без условия на режим `session:` — `pkg/backend/model/executor_build_task.go:985-1030`.
- Беседа `claw` попадает в результат паузы из цикла инструментов; перед этим применяется сжатие по порогу окна модели узла, незавершённый вызов остаётся в окне последних сообщений; `claude_code` и `codex` беседу не отдают — `pkg/backend/model/generation.go:353-385`, `pkg/backend/model/generation_toolexec.go:772-783`, `pkg/backend/model/claw_backend.go:1141-1181`, `pkg/backend/delegate/delegate.go:2201-2208`.
- Снимок беседы выставляет только пауза нативного `ask_user`; вопрос по запасному JSON-протоколу приходит из обычного результата узла и снимка не несёт — `pkg/backend/model/claw_backend.go:1155-1181`, `pkg/backend/model/executor_build_task.go:963-1030`; вывод о том, что у `claw` с запасным протоколом снимка нет, сделан чтением кода, прогон не выполнялся.
- Сохранённый конверт сессии `claw`: версия, идентификатор, слот, отпечаток, сообщения; пишется упаковкой после успеха узла, сжимается до 32 000 токенов и ограничен 128 КиБ при воспроизведении — `pkg/backend/model/executor_persist.go:17-30`, `pkg/backend/model/executor_persist.go:144-170`; слот `claw` назначается только при `session: persist` — `pkg/backend/model/executor_build_task.go:1874-1880`.
- Беседа `claw` в памяти процесса лежит под ключом слота или идентификатора узла независимо от `session:` и вытесняется при завершении узла — `pkg/backend/model/session.go:71`, `pkg/backend/model/session.go:316`, `pkg/backend/model/session.go:599-616`, `pkg/backend/model/executor_retry.go:288-293` (второй источник ТЗ не использует, ОВ-7.1).
- Транскрипт `claude_code`: `~/.claude/projects/<ключ>/<идентификатор сессии>.jsonl` — `pkg/supervise/observer_transcript.go:12-24`, `docs/upstream/claude-code-positional-args-2-1-220.md:46-66`; существующий читатель разбирает строку как JSON, пропускает оборванные, берёт `type` (`user`, `assistant`), `uuid`, `isMeta`, `isSidechain`, `isCompactSummary`, `message.content` (строка или массив блоков `text`, `tool_use`, `tool_result` с `is_error`), отбрасывает повторы по `uuid` («resumed sessions replay history») — `pkg/supervise/observer_transcript.go:128-138`, `pkg/supervise/observer_transcript.go:178-210`, `pkg/supervise/observer_transcript.go:255-277`. Блоки `thinking` и изображения этот читатель не разбирает: ТЗ их отбрасывает; формат файла — внешний (Claude Code) и как стабильный не документирован.
- Корень файлов сессий определяется на подпроцесс, а не окружением движка; файл сессии ищется по имени `<идентификатор>.jsonl` под корнем; пустой корень или пустой идентификатор — «нет файла» — `pkg/backend/delegate/session_root.go:9-38`, `pkg/backend/sessionpack/archive.go:222-252`, `pkg/backend/sessionpack/archive.go:277-290`.
- В песочнице `~/.claude/projects/` привязан на запись, потому что процесс iterion вне контейнера читает те же транскрипты — `docs/sandbox.md:616-623`.
- Читателя реплик сессий `codex`, `pi`, `kimi`, `grok`, `opencode` в iterion нет: для `codex` код знает только имя файла `rollout-*-<идентификатор>.jsonl` для упаковки — `pkg/backend/sessionpack/archive.go:240-252`, `pkg/backend/delegate/codex.go:532-560`; вывод «читателя нет» сделан поиском по коду и чтением, он не доказан прогоном.

### Окно, оценка токенов, резерв ответа

- Окно модели для CLI-backend’ов определяется по цепочке: запись, пришедшая с хоста, таблица оператора, таблица провайдера, сводный индекс; ноль — «не знаем», вызывающий его не угадывает; блокирующих сетевых обращений нет — `pkg/backend/model/capabilities.go:12-26`, `pkg/backend/model/capabilities.go:54-80`.
- Таблица оператора для идентификаторов шлюза — `OPENAI_COMPATIBLE_MODELS`, поле `context_window`; неизвестное окно шлюза сжимается по порогу claw для неизвестных моделей — `docs/adr/122-gateway-models-resolved-exactly.md:39-89`.
- Оценка запроса — сериализованные системный текст, сообщения и инструменты, три байта на токен, с запасом — `pkg/backend/model/generation_request.go:322-336`; предел выходных токенов по умолчанию 8192 — `pkg/backend/model/generation_stream.go:16-17`.
- Прецедент «окно заявлено шире реального»: реактивное сжатие при отказе провайдера со ступенями 256 000, 128 000, 64 000, 32 000 токенов — `pkg/backend/model/generation_toolexec.go:785-800`.

### Маскирование

- Проход для сохраняемого текста: известные значения — имена-заместители, затем эвристика, похожие на секрет значения — метка — `pkg/backend/secretguard/secretguard.go:826-845`; переключатели `ITERION_SECRETS_REDACT` (отключает проход для сохраняемого текста), `ITERION_SECRETS_REDACT_HEURISTIC` (отключает эвристику), `ITERION_SECRETS_PLACEHOLDERS` (границу модели) — `pkg/backend/model/secretguard.go:36-40`, `pkg/backend/model/secretguard.go:318-338`.
- Запись Interaction несёт только скаляры и закрытые коды, текста истории и задачи в ней нет — часть 3 ТЗ (`journal-record.md`, «Новые поля»); данные событий автоответа и эскалации задачи и истории не содержат — часть 4 ТЗ (`journal-events.md`).

## Часть 8 — ответчик уровня agent на claw

Строки кода сняты с ветки на момент части 8. Фича в коде не реализована: профиль запуска ответчика, пересечение инструментов, беседа ответчика и проба «оценить» описаны как новое поведение, ниже — то, на чём они стоят сегодня. Выводы, сделанные чтением, а не прогоном, помечены.

### Реестр инструментов claw и набор узла

- Встроенные инструменты, которые iterion регистрирует для `claw` по умолчанию: чтение файла, запись файла, `glob`, `grep`, редактирование файла, загрузка URL, оболочка; `workspace_grep` и `diagnostic_shell` — отдельная регистрация по явному выбору; остальные семейства (список задач, планы, MCP-ресурсы, воркеры, доска, запуски) — свои регистраторы — `pkg/backend/tool/claw_builtins.go:52-179`. Исчерпывающая таблица имён реестра и места исполнения каждого (контейнер, хост, отказ) — `pkg/backend/tool/sandbox_placement.go:130-230`.
- Отдельного инструмента листинга каталога в реестре `claw` нет: собственные инструменты `claw` объявлены в `pkg/claw/internal/tools/*.go` (поле имени), листинга среди них нет; имена `ls` и `list_dir` встречаются только в таблице спеллингов других backend’ов — `pkg/backend/toolcatalog/canonical.go:184`. Вывод сделан чтением и поиском, не прогоном.
- `glob` обходит дерево и выдаёт только файлы, каталоги пропускает; пути отдаются относительно области чтения; пределы — 1000 результатов и 10 000 обойденных записей — `pkg/backend/tool/claw_workspace_glob.go:18-22`, `pkg/backend/tool/claw_workspace_glob.go:95-160`.
- Область чтения — рабочая копия плюс корни, которые движок добавляет (каталог scratch прогона); файлы с учётными данными и внутренние хранилища исключены самими инструментами — `pkg/backend/tool/claw_read_scope.go:11-37`, `pkg/backend/tool/claw_workspace_glob.go:73-76`, `pkg/backend/tool/claw_workspace_glob.go:107-112`.
- На `claw` список `tools:` — вся поверхность узла: определения инструментов разрешаются из списка и только из него; без строки `tools:` инструментов нет; `interaction:` добавляет `ask_user` даже к пустому набору, остальные добавки движка (доска, запуски, ultracode, список задач, память) — только к непустому — `pkg/backend/model/executor_build_task.go:2172-2269`, `pkg/backend/model/executor_build_task.go:1708-1719`, `pkg/backend/model/executor_build_task.go:1819-1851`, `pkg/backend/model/claw_backend.go:759-774`, `docs/permissions.md:181-194`. У `claude_code` отсутствие строки означает «без ограничения» — `docs/permissions.md:181-194`.
- Авторские спеллинги инструментов приводятся к одному имени общим каталогом — `pkg/backend/toolcatalog/canonical.go:45-58`, `pkg/backend/tool/aliases.go`.
- Флаг узла `readonly: true` на `claw` не действует — `pkg/backend/toolcatalog/readonly.go:10-47`.

### Принуждение набора и права

- Задача `claw` несёт определения инструментов; цикл предлагает модели ровно их; вызов имени вне набора возвращает результат-ошибку `unknown tool: <имя>` и цикл продолжается — `pkg/backend/model/claw_backend.go:759-774`, `pkg/backend/model/generation_toolexec.go:338`, `pkg/backend/model/generation_toolexec.go:417-447`.
- Прецедент сужения объявленного набора пересечением: набор, который сужает команда рабочей копии, сужает объявленные инструменты, а контейнер обслуживает только объявленное — `pkg/backend/model/executor_build_task.go:1823-1845`. Сторона хоста отвергает вызов инструмента, которого не объявляли — `pkg/backend/model/claw_backend.go:4211-4217`.
- Прецедент дочерней беседы: инструмент `agent` запускает синхронную дочернюю беседу с набором узла за вычетом `agent`, инструментов MCP, канала вопросов; политика прав родителя действует, решение `ask` дочерней беседы превращается в отказ вызова; расход дочерней беседы относится на узел — `pkg/backend/model/subagent.go:20-59`, `pkg/backend/model/subagent.go:106-205`, `pkg/backend/model/subagent.go:407-451`, `pkg/backend/model/generation_toolexec.go:505-553`.
- Под песочницей решение `ask` может быть переслано хосту каналом одобрения, который объявляет хост до задачи — `pkg/backend/model/generation_toolexec.go:526-534`, `pkg/backend/model/sandbox_approval_forwarder.go:46`.
- Хуки рабочей копии и плагинов подключаются к циклу по задаче — `pkg/backend/model/claw_backend.go:787-825`.
- Сжатие беседы читает настройки задачи — `pkg/backend/model/claw_backend.go:569-570`.

### Беседа узла, сессия, снимок

- Ключ беседы в хранилище бесед — слот, иначе идентификатор узла; цикл читает беседу по ключу перед запросом и записывает итоговые сообщения после каждой генерации — `pkg/backend/model/session.go:71-76`, `pkg/backend/model/session.go:550-616`, `pkg/backend/model/claw_backend.go:1338-1362`, `pkg/backend/model/claw_backend.go:1389-1408`, `pkg/backend/model/claw_backend.go:1505-1508`. Хранилище живёт в памяти процесса; для не-persist узла беседа удаляется при завершении узла, для persist — упаковывается в конверт — `pkg/backend/model/output_correction_ownership.go:272-296`.
- Слот `claw` назначается только при `session: persist`; `session_slot` без `session: persist` — ошибка компиляции C268 — `pkg/backend/model/executor_build_task.go:1875-1880`, `pkg/dsl/ir/validate_edges.go:94`.
- Вопрос, который вернул шаг, несёт беседу цикла `claw` (сообщения вместе с незавершённым вызовом `ask_user`) и идентификатор этого вызова — `pkg/backend/model/executor_build_task.go:985-1011`, `pkg/backend/model/claw_backend.go:1155-1181`.
- Очистка беседы перед воспроизведением (вызовы и результаты без пары, блоки провайдера, пустые сообщения) и запись учёта шагов в беседе, которую воспроизведение не несёт — `pkg/backend/model/session_toolpairs.go:30-60`, `pkg/backend/model/session_toolpairs.go:185`, `pkg/backend/model/executor_persist.go:97-102`.
- Сохранённый конверт `session: persist` — версия, идентификатор, слот, отпечаток, сообщения; пишется упаковкой после успеха узла, сжат до 32 000 токенов — `pkg/backend/model/executor_persist.go:17-35`, `pkg/backend/model/executor_persist.go:144-170`, `pkg/backend/model/output_correction_ownership.go:272-296`.
- Завершённая беседа, которую задача несёт сама (повтор формата схемы узла без инструментов), исполняется только в процессе и отвергается при песочнице — `pkg/backend/delegate/delegate.go:1055-1065`, `pkg/backend/model/claw_backend.go:370-375`, `pkg/backend/model/executor_reask.go:60-100`. Под песочницей историю в исполнитель доносит заполнение его хранилища из хранилища хоста по ключу задачи с ограничением размера канала; сверх ограничения исполнитель запускается без истории, а его собственный возврат в хранилище хоста подавляется — `pkg/backend/model/claw_backend.go:2635-2700`, `docs/sandbox.md:2002-2568` (раздел «Claw backend in sandbox», описание заполнения и зеркала беседы).

### Результат, расход, время

- Выбор стратегии claw: схема без инструментов — структурированная генерация; схема с инструментами — цикл с инструментами, затем финальный проход по схеме без инструментов; повтор формата — отдельный путь узла — `pkg/backend/model/claw_backend.go:990-997`, `pkg/backend/model/claw_backend.go:1473-1497`, `pkg/backend/model/claw_backend.go:1505-1590`.
- Схема ответа вопроса и флаг `needs_human_input` у существующего ответчика — `pkg/backend/model/executor_human.go:127-130`, `pkg/backend/model/executor_human.go:242-246`, `pkg/backend/model/executor_human.go:304-316`.
- Первый ход задачи `claw` с инструментами принудительно вызывает инструмент — `pkg/backend/model/claw_backend.go:767-773`.
- Предел шагов цикла: поле узла, значение по умолчанию 5; бюджет шагов считает шаги по беседе, в которую входят шаги истории — `pkg/backend/model/claw_backend.go:274`, `pkg/backend/model/claw_backend.go:762-766`, `pkg/backend/model/claw_step_budget.go:252-274`.
- Стоимость `claw` — оценка по токенам и таблице цен движка, неизвестная цена даёт ноль и отмечается как неоценённый расход; усечённый сбоем вызов возвращает расход шагов, которые успели закончиться — `pkg/backend/model/claw_backend.go:1183-1231`, `pkg/backend/cost/cost.go:236-251`.
- Шаг цикла сообщает использование по окончании шага — `pkg/backend/model/generation_types.go:53-67`, `pkg/backend/model/generation.go:208-209`.
- Под песочницей шаги модели и вызовы инструментов исполнителя передаются хосту событиями, и метеринг питается ими — `docs/sandbox.md:2002-2568` (пункты «Per-step LLM observability — metering parity», «Tool, retry, compaction and turn observability»). Поведение расхода при завершении исполнителя по отмене проверено чтением документа, не прогоном (ОВ-8.6).
- События шагов и вызовов инструментов получают идентификатор узла из задачи — `pkg/backend/model/claw_backend.go:777`; идентификатор `<узел>_interaction` у события промпта ответчика — часть 7 ТЗ, `pkg/backend/model/executor_human.go:188-252`.

## Часть 9 — ответчик уровня agent на claude_code

Фича в коде не реализована: запуск ответчика, закрытый набор, проба сессии и учёт расхода описаны как новое поведение; ниже — то, на чём они стоят сегодня. CLI проверен установленной версией 2.1.330 (справка `claude --help` и запуск без обращения к провайдеру: учтена только раскладка аргументов и состав инструментов сессии), а не полным ответом модели.

### Внешний контракт: флаги CLI

- Флаги `--resume`, `--fork-session`, `--no-session-persistence`, `--strict-mcp-config`: https://code.claude.com/docs/en/cli-reference (формулировки — в `requirements/sources.md`, обращение 11-11-2026); те же флаги присутствуют в справке установленного CLI.
- Флаг `--tools` («встроенные инструменты, которые доступны: `""` — никаких, `default` — набор по умолчанию, либо имена»): справка установленного CLI, не вошёл в источники требований. Запуск с `--tools "Read,Grep,Glob"`, `--json-schema` и `--strict-mcp-config` начинает сессию с инструментами `Glob`, `Grep`, `Read`, служебным инструментом результата и без MCP-серверов; с `--tools ""` — только со служебным инструментом результата.
- Флаги `--allowedTools`, `--disallowedTools`, `--json-schema`, `--setting-sources`, `--append-system-prompt`: справка установленного CLI; флаги `--max-turns`, `--max-budget-usd`: справка, ответчиком не используются (ОВ-9.3).
- Флаг `--system-prompt-snapshot on|off`: справка установленного CLI — при `on` (по умолчанию) системный текст записывается при первом запросе беседы и при возобновлении посылается записанным, даже если новый запуск передал другой; `off` — текст рендерится заново на каждом запросе (ОВ-9.2).
- Запуск `--resume <несуществующий идентификатор> --fork-session --no-session-persistence` принимается разбором аргументов и отвечает «No conversation found with session ID»: комбинация флагов совместима, потеря сессии — ошибка без вызова модели (ОВ-9.6, ОВ-9.7).
- У CLI нет флага времени запуска: в справке нет ни одного — потолок времени ответчика только отменой.

### Что iterion делает сегодня

- Сборка аргументов CLI в iterion (`pkg/backend/delegate/claudesdk`) умеет `--resume`, `--fork-session`, `--no-session-persistence`, `--allowedTools`, `--disallowedTools`, `--strict-mcp-config`, `--max-turns`, `--max-budget-usd`, `--json-schema`, `--append-system-prompt`, `--setting-sources`, `--settings`; флагов `--tools` и `--system-prompt-snapshot` у неё нет — их выдача входит в реализацию; `--no-session-persistence` сегодня никем не используется.
- Узел `claude_code` запускается с `--permission-mode bypassPermissions`; проверка вызова перед исполнением инструмента (хук запуска) и отказ `deny` действуют и при нём — `pkg/backend/delegate/claude_code_hooks.go` (комментарий к проверке прав); таким же образом решение `ask` на проходе оформления результата узла отклоняется, а не ставит паузу — `pkg/backend/delegate/claude_code_hooks.go`.
- Список родных инструментов CLI, которыми iterion управляет, берётся из реестра возможностей (`native_tools` у `claude_code`: `Agent`, `AskUserQuestion`, `Bash`, `BashOutput`, `Edit`, `Glob`, `Grep`, `KillShell`, `MultiEdit`, `NotebookEdit`, `Read`, `ScheduleWakeup`, `Skill`, `SlashCommand`, `Task`, `TodoWrite`, `ToolSearch`, `WebFetch`, `WebSearch`, `Write`) — `pkg/backend/backendcaps/registry.json`; отдельного инструмента листинга каталога в нём нет (ОВ-9.1). Перечень инструментов, которые безголовый запуск не может использовать (планировщики, `AskUserQuestion`, фоновые оболочки), — `pkg/backend/delegate/claude_code_creds.go`.
- Список `tools:` узла на `claude_code` — граница видимости только при объявлении; без строки `tools:` узел сохраняет весь родной набор — `pkg/backend/delegate/claude_code.go` (комментарии к границе инструментов); спеллинги приводятся общим каталогом — `pkg/backend/toolcatalog/canonical.go`.
- Хук канала `ask_user` выходит ни с чем, когда у задачи не включено взаимодействие; в песочнице при пустом адресе эндпоинта или токене сервер не регистрируется — `pkg/backend/delegate/claude_code_hooks.go` (хук канала и сборка HTTP-сервера песочницы); системная инструкция протокола вопросов добавляется только при включённом взаимодействии — `pkg/backend/delegate/delegate.go`.
- Строгая MCP-конфигурация узла включается, если рабочая копия недоверенная, узел отказался от окружающего набора или задан режим окружения; иначе CLI наследует личные серверы хоста — `pkg/backend/delegate/claude_code.go` (комментарий к границам запуска). Для ответчика строгая конфигурация без `--mcp-config` обязательна без условий.
- Защита форка: запуск узла молча заменяет форк чистой сессией, когда отпечаток провайдера родительской сессии неизвестен или относится к другому провайдеру — `pkg/backend/delegate/claude_code_creds.go` (решение о форке и сравнение маршрутов). Отпечаток входит в вопрос посреди шага — результат вопроса несёт отпечаток маршрута.
- Корень файлов сессий и поиск `<идентификатор>.jsonl`, общие для упаковки `session: persist`, проверки присутствия сессии и читателя истории — `pkg/backend/delegate/session_root.go`, `pkg/backend/sessionpack/archive.go`.
- Итоговая стоимость `claude_code` (`total_cost_usd`) — по описанию в коде итог по всей сессии, поэтому результат помечается «итог по сессии», а расход возобновлённой сессии складывается через максимум — `pkg/backend/delegate/claude_code.go`, `pkg/backend/delegate/delegate.go` (поле результата), `pkg/backend/model/executor_retry.go`; токены, напротив, по возобновлённой сессии раздельны. На этом решение ОВ-9.5: форк не использует итог CLI.
- Использование токенов приходит по ходу потока: сообщения модели с повторами по блокам складываются заменой в пределах идентификатора сообщения и накоплением между сообщениями — `pkg/backend/delegate/claude_code.go` (накопление использования по сообщениям), `pkg/backend/delegate/delegate.go` (отчёт о ходе использования).
- Схема результата вместе с инструментами принимается CLI одним проходом; запасной второй проход узла возобновляет сессию узла — `pkg/backend/delegate/claude_code.go` (комментарий к структурированному выходу); ответчик второго прохода не имеет (форк не сохраняется).
- Опорная точка хода, на которую опирается форк узла, записывается хуком конца хода — `pkg/backend/delegate/claude_code.go` (комментарий к условию «ход завершён»); у ответчика хука нет.
- Завершение процесса CLI в контейнере по записанному идентификатору при остановке потока — `pkg/backend/delegate/claude_code_sandbox_kill.go`.
- Узел со слотом и `session: persist`: идентификатор сессии из вызова, который задал вопрос, определяет сессию форка; режим `session:` читателю не нужен — [дайджест](answerer-digest.md), «claude_code: как читать без запуска CLI».
- Отдельные документы iterion: сессия при паузе и восстановление из упаковки — `docs/adr/089-session-persist.md`; политика окружающего контекста — `docs/adr/119-ambient-context-policy.md`; песочница и привязанный каталог сессий — `docs/sandbox.md`; реестр возможностей — `docs/backend-capability-registry.md`.

## Часть 13 — пользовательская документация

- Действие `board.issue.comment` с параметрами `id` и `body` под возможностью `board.comment` — `docs/dsl.md`, `docs/adr/151-board-actions-behind-the-action-seam.md`.
- `iterion inspect --run-id <id> --events`, `--json`, `--store-dir` и выбор локального хранилища без флага — `docs/cli-reference.md`; список событий в JSON-выводе лежит под ключом `events` — `pkg/cli`.
- `{{run.id}}` в шаблонах — `docs/dsl.md`; `language: py` исполняется как `python3 -I`, а ссылка в скрипте подставляется JSON-литералом — `pkg/backend/model`.
- Фикстуры `e2e/testdata` компилируются по явному перечню — тесты в `e2e`; проверка форматирования обходит только `bots` и `examples` — `Taskfile.yml`.
- Каждый блок `iter` в документации компилируется тестами, поэтому пример с новыми полями приведён блоком `text` — `pkg/dsl/ir`.
- `claude_code` заморожен, новая ячейка реестра у него может быть только `typed-refused` — `docs/adr/178-claw-is-the-only-harness.md`, проверка в `pkg/backend/backendcaps`.
- Текст запасного протокола добавляется к системному промпту при любом `interaction`, отличном от `none`; ответ любого backend’а, разобранный как JSON с `_needs_interaction`, движок превращает в вопрос — `pkg/backend/delegate`, `pkg/backend/model`.
