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

## Часть 2 — уборка шаблона

Утверждения проверены в дереве поиском по отслеживаемым файлам (`git grep`) и чтением кода; прогоны — на Windows-хосте в рабочем дереве ТЗ.

- Ссылки на шаблон вне `CHANGELOG.md` и папки ТЗ: `bots/catalog_parse_compile_test.go` (корень, константа пути, комментарий над таблицей), `bots/catalog_untrusted_input_boundary_test.go` (ветка ключа и комментарий к ней), `bots/testdata/untrusted_input_boundary_members.txt` (одна строка), `pkg/platformcfg/platformcfg_infra_test.go` (корни шаблонов), `internal/corpusreading/corpusreading.go` (комментарий о каталоге `pkg/cli/templates/dispatch_bots/`), `docs/agents/bots/shipped-workflow-corpus.md`, `docs/agents/bots/untrusted-input.md`; глоб `pkg/cli/templates/*.bot` как аргумент прошедшего запуска — `docs/bot-runs/docs-refresh.md`.
- Шаблон не встраивается: в `pkg/cli` нет директив встраивания и обращений к каталогу шаблонов; корни обнаружения ботов — `bots`, `examples`, `.botz`: `pkg/botregistry/registry.go`. Шаблон — workflow из одного агента `triage` на claude_code без `tools:`, без `readonly:` и без `input:`: `pkg/cli/templates/dispatch_bots_default.bot`.
- Корень таблицы с точным путём и порогом 1, перечисление корпуса падает на корне, давшем меньше файлов, чем порог, сообщением «contributes N workflow file(s), want at least M»; пути перечисления на Windows — с обратной косой чертой, таблица фрагментов хранит пути с прямой: `bots/catalog_parse_compile_test.go`.
- Ключ узла: `main.bot` бандла — `<бандл>/`, ветка точного пути шаблона возвращает `cli/dispatch_bots_default:`, остальное — путь без расширения и `:`: `bots/catalog_untrusted_input_boundary_test.go`.
- Census: перечень различных ключей и строк причин, заголовок «Generated, never hand-edited»; тест замороженного класса краснит «left the class», «joined the class» и потерянную причину, число промптов сверяет с числом ключей списка: `bots/untrusted_input_members_test.go`, `bots/testdata/untrusted_input_boundary_members.txt`; генератор — `task bots:boundary:gen` (`Taskfile.yml`), он, как и тест, падает на Windows-хосте на фрагменте объявлений.
- Оба обхода корней шаблонов возвращают ошибку обхода для отсутствующего корня и вызывают `t.Fatalf`; порог 100 чтений `${ITERION_*}`: `pkg/platformcfg/platformcfg_infra_test.go`.
- Размеры в текущем дереве: файлов по корням — 43 (бандлы), 7 (отдельные примеры), 19 минус один фрагмент объявлений (примеры с каталогом), 2 (скрипты), 1 (шаблон); различных ключей census — 152, из них ключей с двумя и более строками — 26, ключей отдельных примеров — 5, ключ шаблона — 1, причин у него одна. Комментарии тестов называют 70, 63, 42, 154, 27: они отстают от дерева независимо от шаблона.
- Пороги: 35, 5, 15, 1 в таблице корней, 30 и 5 у входных корней, 50 у обнаружения, 60 в проверке `readonly`, 130 у размера класса: `bots/catalog_parse_compile_test.go`, `bots/readonly_claim_surface_test.go`, `bots/catalog_untrusted_input_boundary_test.go`.
- Цитаты размера корпуса и класса (70 файлов, 154 члена, «27 … carry two or more», «24 prompts may fall out»): `bots/readonly_claim_surface_test.go`, `bots/catalog_untrusted_input_boundary_test.go`, `bots/untrusted_input_members_test.go`.
- Эталон чтения документов содержит строки обоих документов корпуса; тест эталона краснит файл, чьё чтение изменилось или чьей строки нет в эталоне; «a change that edits a pinned file carries the golden update»; проверка без записи называет все сдвинувшиеся пути, `--write` переписывает эталон по всему корпусу: `internal/mdcode/testdata/committed-reading.txt`, `internal/mdcode/committedfiles_test.go`, `cmd/corpus-reading`, задача `corpus:reading` в `Taskfile.yml`, порядок — `docs/agents/workflow/push-to-main.md`.
- Состояние эталона в рабочем дереве ТЗ (запуск проверки без записи): сдвинувшимися названы 19 файлов — два документа корпуса, правленные частью 2; 14 отслеживаемых файлов папки ТЗ, которых в эталоне нет; три документа вне фичи (`docs/dispatcher.md`, `docs/cloud-deployment.md`, `docs/diagrams/flow-board-dispatcher.md`), которые совпадают с основной веткой и уже читаются иначе, чем закреплено. Эталон основной ветки, таким образом, отстаёт от неё независимо от фичи.
- Нет отслеживаемого файла под каталогом с именем `dispatch_bots` и нет шага сборки, который его создаёт: поиск по отслеживаемым файлам даёт только комментарий и запись карты в `internal/corpusreading/corpusreading.go` и `CHANGELOG.md`.
- Базовый прогон на Windows-хосте: корпусные проверки `bots` красны из-за пути фрагмента `examples/cursors/cursors.bot`; пакет `bots` не укладывается в лимит времени по умолчанию; два теста корней шаблонов зелены; в `pkg/platformcfg` красен тест классификации имён окружения; на Windows-хосте красный тест — дефект кода или привязка к POSIX, CI — только Linux: `docs/agents/testing/windows-host.md`.
- Документы корпуса: правило ключей и обязательство census — `docs/agents/bots/untrusted-input.md`; корни, пороги корней и числа 63 из 70, fourteen из sixteen, пять промптов — `docs/agents/bots/shipped-workflow-corpus.md`.
