---
title: "Источники ТЗ: остатки встроенного каталога"
---

# Источники ТЗ: остатки встроенного каталога

Для каждого утверждения ТЗ о том, что продукт делает сегодня, здесь указан документ iterion или место в коде, которое его подтверждает. Источники стадии требований — в [реестре источников требований](requirements/sources.md). Каждая часть ТЗ ведёт свой раздел. Внешних систем и стандартов фича не затрагивает.

## Часть 1 — концепция

### Утверждения о сегодняшнем поведении

- Встроенный каталог и разрешение рецепта по имени удалены коммитом `7e6e9a271`; хеша `d929e419` из исходной карточки в истории репозитория нет — git не находит такого объекта.
- Шаблон `dispatch_bots_default.bot` — единственный файл каталога `pkg/cli/templates/`; ссылки на него: таблица корней и константа пути в `bots/catalog_parse_compile_test.go`, ветка ключа в `bots/catalog_untrusted_input_boundary_test.go`, строка в `bots/testdata/untrusted_input_boundary_members.txt`, список корней в `pkg/platformcfg/platformcfg_infra_test.go`; документация — `docs/agents/bots/shipped-workflow-corpus.md` и `docs/agents/bots/untrusted-input.md`. Проверено поиском по дереву.
- Корень корпуса и порог файлов, census как зафиксированный перечень членов класса с ключом `<бандл>/<узел>`: `docs/agents/bots/shipped-workflow-corpus.md` («Each root carries its own floor»), `docs/agents/bots/untrusted-input.md` («the class itself is a committed artifact»).
- Сервер при открытии источника запуска пробует по порядку: путь как есть, inline-кэш, кэш рецепта; кэш рецепта — `<store>/embedded-recipes/<имя>` для относительного пути, отказывает абсолютному пути, `.`, `..`, выходу наружу и каталогу; без настроенного хранилища каталог — подкаталог временного каталога ОС; бинарник в этот кэш ничего не пишет: `pkg/server/runs_source.go`.
- CLI `iterion resume`: каталог хранилища определяется до загрузки запуска, при пустом `--file` берётся сохранённый `FilePath` как есть, чтения кэша рецепта нет: `pkg/cli/resume.go`.
- Хеш источника, отказ при несовпадении без `--force`, `--file` по умолчанию равен сохранённому `FilePath`, запуск из бандла хранит и путь бандла, блокировка запуска не пускает два resume одновременно: `docs/resume.md` (разделы «Source integrity and bundles» и «CLI»).
- Порядок переменных запуска «первый найденный набор побеждает»: запись `assignee_dispatch`, затем `dispatch_vars` манифеста, затем глобальные `dispatch.vars`; набор заменяет остальные целиком: `pkg/dispatcher/dispatch_vars.go`, `docs/dispatcher.md` (раздел Per-assignee dispatch overrides), `docs/bundles.md` (раздел `dispatch_vars:`).
- Для ключа, который идёт через статическую запись `assignee_workflows`, диспетчер сегодня не получает `dispatch_vars` манифеста; при отсутствии и статических записей, и `bots.paths` конфиг получает единственный исполнитель по умолчанию без маршрутизации: `pkg/dispatcher/routing_runner.go`.
- Хардкод `feature_prompt` для ключа `feature_dev` стоит в сборке переменных запуска после слияния `bot_args`: `pkg/dispatcher/loop.go`.
- Порядок в цикле диспетчера: роутер неназначенной карточки, затем отказ без бота, затем проверка явного бота; проверка явного бота сегодня ищет только `bots.paths`, потом активный маршрут, пишет skip и WARN каждый тик и не отличает бота роутера от назначенного вручную: `pkg/dispatcher/loop.go`.
- Прецедент «WARN один раз за процесс» — признак в состоянии диспетчера для роутера на трекере без проверки PR: `pkg/dispatcher/state.go`; решение — `docs/adr/174-ticket-router-outranks-require-assignee-on-trackers-without-pr-probe.md`. В файлах требований и в проектировании то же решение названо ADR-169: номер устарел, актуальный — 174.
- Роутер обходит `require_assignee`, неназначенная карточка — без `Bot` и без `Assignee`, проверка PR — необязательная возможность трекера: `docs/dispatcher.md` (раздел Deterministic ticket router).
- Студия показывает skip с причиной в таблице пропусков экрана Dispatcher и на карточке Board; поле `dispatch_skips` с `reason` в снимке диспетчера; для skip без вида карточка добавляет общую подсказку «Fix the bot in the issue editor or add it to assignee_workflows»: `studio/src/views/Dispatcher/index.tsx`, `studio/src/views/Board/IssueCard.tsx`, `studio/src/views/Board/board/useDispatcherPoll.ts`, `studio/src/api/dispatcher.ts`.
- Пять мест общих документов описывают чтение `dispatch_vars` манифеста как чтение у бота из реестра при отправке карточки и не называют исключения для статической записи: `docs/dispatcher.md`, раздел Per-assignee dispatch overrides («read from the bot **at every dispatch**»); `docs/dispatcher.md`, раздел Per-ticket bot + args fields, абзац «Vars» («read at dispatch time»); `docs/dispatcher.md`, раздел Quick start (zero config) («read from the bot at every dispatch»); `docs/bundles.md`, раздел `dispatch_vars:` («The dispatcher reads it from the discovered bot's manifest»); `docs/howto-board-bot.md`, шаг 3 «Start a dispatcher» («`dispatch_vars` are read at every dispatch»). Нулевая конфигурация статических записей не пишет — в сборке пресета нет карты `assignee_workflows` (`pkg/cli/dispatch_defaults.go`), поэтому место Quick start верно для неё и без правки. Для статического ключа срок жизни манифеста — срок жизни скомпилированного workflow (проектирование, Р-3); места закреплены за частью 3 в `concept.md`.
- «Рецепт» в `docs/recipes.md` — JSON-оверлей `--recipe` с `workflow_ref`, `preset_vars` и `prompt_pack`, не бот по имени.
- Формат диаграмм: Mermaid в fenced-блоке `mermaid`, `flowchart LR` — как в `docs/dispatcher.md`; других фич в `docs/features/` нет.

### Роли ТЗ и место в коде

ТЗ называет компоненты ролями; эта таблица связывает роль с кодом для читателя, который идёт от ТЗ к исходникам.

| Роль в ТЗ | Место в коде |
|---|---|
| Диспетчер (цикл принятия решений) | `pkg/dispatcher/loop.go`, состояние — `pkg/dispatcher/state.go` |
| Маршрутизирующий исполнитель | `pkg/dispatcher/routing_runner.go` |
| Исполнитель статической записи | `pkg/dispatcher/engine_runner.go` |
| Слой хранилища запусков | `pkg/store` (определение каталога хранилища — `pkg/store/storedir.go`) |
| Сервер | `pkg/server/runs_source.go` |
| `iterion resume` (CLI) | `pkg/cli/resume.go`, `pkg/cli/resume_helpers.go`, `cmd/iterion/resume.go` |
| Тесты корпуса | `bots/`, `pkg/platformcfg/` |
