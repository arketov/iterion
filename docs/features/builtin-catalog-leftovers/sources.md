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

## Часть 3 — feature_prompt из манифеста

Утверждения о сегодняшнем поведении, проверены по коду; документ — [часть 3](feature-prompt-from-manifest.md).

- Порядок выбора переменных: запись `assignee_dispatch` по терпимому имени, затем у текущего исполнителя запрашивается набор по ключу маршрута (проверка наличия метода «набор и признак найден» делается по типу), принимается найденный непустой набор, иначе глобальные `dispatch.vars`; пустой ключ маршрута сразу даёт глобальные: `pkg/dispatcher/dispatch_vars.go`.
- Для ключа со статической записью маршрутизирующий исполнитель сегодня отвечает «не найден» до обращения к реестру; для динамического — манифест найденного включённого бота, читается на каждой карточке; статическая запись выбирается тем же терпимым сравнением, что и маршрут, и проверяется раньше реестра: `pkg/dispatcher/routing_runner.go`. Тест с тестовым двойником статической записи и одноимённым ботом в реестре: `pkg/dispatcher/dispatch_vars_test.go`.
- Флаг `enabled` проверяется только на динамическом маршруте; статическая запись маршрутизируется без него: `pkg/dispatcher/routing_runner.go`.
- Конфиг без статических записей и без `bots.paths` получает голый исполнитель workflow по умолчанию вместо маршрутизирующего; у него есть метод объявленных переменных, который игнорирует ключ и по форме совпадает с методом маршрутизирующего исполнителя, но метода набора переменных манифеста нет: `pkg/dispatcher/routing_runner.go`, `pkg/dispatcher/engine_runner.go`, `pkg/dispatcher/loop.go`.
- Исполнитель держит открытый бандл для архива, каталога и поднятого `main.bot`; для одиночного `.bot` бандла нет; у бандла манифест может отсутствовать (каталог, помеченный только `skills/`), чтение манифеста обязано это учитывать: `pkg/dispatcher/engine_runner.go`, `pkg/bundle/bundle.go`. Ошибка чтения манифеста при открытии каталога отвергает открытие: `pkg/bundle/loader.go`. Фикстура из трёх видов источника с тестовым корнем распаковки уже есть: `pkg/dispatcher/engine_runner_promotion_test.go`.
- Поле `dispatch_vars` манифеста — карта «имя переменной → шаблон»; запись реестра берёт то же поле: `pkg/bundle/manifest.go`, `pkg/botregistry/registry.go`. Манифест `feature-dev`: `feature_prompt` блоком `|-` (заголовок, пустая строка, тело), `open_mr: "true"`, `source_issue_ref` из идентификатора карточки: `bots/feature-dev/manifest.yaml`.
- Блок подстановки стоит в сборке переменных после слияния `bot_args`: срабатывает, если нормализованный ключ маршрута равен `feature_dev`, а итоговое значение пустое или из пробелов; значение — заголовок, пустая строка и тело, обрезанные по краям: `pkg/dispatcher/loop.go`. Строки `feature_prompt` вне тестов в пакете диспетчера — только этот блок: поиск по `pkg/dispatcher/*.go`. Тест, закрепляющий подстановку: `pkg/dispatcher/loop_bot_override_test.go`.
- Шаблон значения, не прошедший разбор или отрисовку, пропускается с предупреждением в журнале, остальные переменные набора сохраняются: `pkg/dispatcher/loop.go`.
- Маршрутизация пересобирается при сохранении настроек, меняющем `workflow:`, `assignee_workflows` или `bots.paths`; иначе исполнитель остаётся прежним; ошибка сборки отвергает сохранение: `pkg/dispatcher/manager.go`; `docs/dispatcher.md` (раздел Hot-reload).
- Пять мест общих документов о чтении `dispatch_vars` и их вердикты — раздел «Правки общей документации» части 3; руководства вебхуков (`docs/webhooks.md`, обработчик метки issues выводит `feature_prompt`), вызовов ботов (`docs/bot-invocations.md`, `args_var`) и нативного трекера (`docs/native-tracker.md`, явный `bot_args`) подстановку диспетчера не описывают. Проверено чтением.

## Часть 4 — диагностика умолчания роутера

Утверждения о сегодняшнем поведении, проверены по коду; документ — [часть 4](ticket-router-skip-diagnostics.md).

### Утверждения о сегодняшнем поведении

- Роутер включён, у карточки нет ни бота, ни исполнителя: цикл диспетчера вызывает роутер, он возвращает `ImplementBotOrDefault()`; имя записывается в бот локальной копии карточки, и дальше цикл бота роутера от бота карточки не отличает. Роутер возвращает имя и тогда, когда трекер не умеет проверять PR, и когда проверка вернула ошибку: `pkg/dispatcher/loop.go`.
- Умолчание `implement_bot` — `feature-dev`; комментарий поля: «must be resolvable (bots.paths / assignee_workflows) or dispatch honest-fails on it»: `pkg/dispatcher/config.go`.
- Порядок в цикле: защита «карточка без бота» не отказывает карточке с непустым ботом, затем проверка явного бота; она вызывается из единственного места пакета: `pkg/dispatcher/loop.go`, `pkg/dispatcher/require_bot.go`. Проверка берёт имя бота карточки и ищет его вызовом реестра по `Bots.Paths` конфига; при ошибке пишет WARN `names bot %q which can't be resolved: … skipping … will retry next tick` и skip `bot %q can't be resolved (<ошибка>)`; найдя, спрашивает необязательный интерфейс маршрутизирующего исполнителя (проверка типа) и при ответе «нет» пишет WARN `… has no active dispatch route …` и skip `bot %q has no active dispatch route (disabled in catalog or unrouted)`. WARN пишется на каждом вызове, то есть на каждой карточке каждого опроса: `pkg/dispatcher/loop.go`.
- Skip записывается по идентификатору карточки и перезаписывается на каждом вызове; вид пуст; в снимок попадают поля идентификатор, идентификатор-метка, бот, исполнитель, причина, вид; снимок сортирует записи по идентификатору. Запись снимается, когда карточка проходит защиты бота, и вычищается на опросе, когда карточка перестала быть кандидатом (кроме карточки с записью в журнале захватов): `pkg/dispatcher/loop.go`, `pkg/dispatcher/commands.go`, `pkg/dispatcher/dispatcher.go`.
- Диспетчер, у которого нет свободного слота, карточку роутера не оценивает: для неназначенной карточки при включённом роутере проход возвращается раньше защиты; прежний skip без вида (отказ по боту) он оставляет как есть: `pkg/dispatcher/queued.go`.
- На паузе опрос не обходит кандидатов: `pkg/dispatcher/commands.go`, `pkg/dispatcher/loop.go`; диаграмма диспетчера (`docs/diagrams/flow-board-dispatcher.md`, узел «paused?»).
- Сборка спецификации запуска берёт ключом маршрута бот карточки; исполнитель выбирает статическую запись первой, затем реестр, затем запасной workflow: `pkg/dispatcher/loop.go`, `pkg/dispatcher/routing_runner.go`.
- Поиск бота в реестре: сначала точное имя, затем нормализованное (нижний регистр, `_` и пробелы в `-`); находит и выключенные в каталоге боты; не нашёл — ошибка «not found» в списке путей; бандл, который не загрузился, называет причину загрузки: `pkg/botregistry/registry.go`.
- Поиск статической записи: точный ключ, иначе нормализованное сравнение, из нескольких ключей берётся лексикографически наименьший, запись без исполнителя не считается: `pkg/dispatcher/botname.go`, `pkg/dispatcher/routing_runner.go`. Ответ «есть активный маршрут» сегодня — статическая запись или найденный включённый бот; чтение каталога на запросе; запрос о маршруте «и выключен ли» — одним чтением: `pkg/dispatcher/routing_runner.go`. Включённость каталога на статическую запись не действует: `pkg/dispatcher/routing_runner.go`.
- Защита «карточка без бота» называет чтение каталога на каждой карточке каждого опроса затратным (хосты с синхронизируемой папкой проекта): `pkg/dispatcher/require_bot.go`.
- Состояние диспетчера создаётся при его сборке и не пересоздаётся при перезагрузке конфига: перезагрузка меняет только конфиг и исполнитель; запуск диспетчера в студии собирает новый экземпляр, а значит новое состояние. Прецедент однократного предупреждения — признак в состоянии (булев), владелец актор, блокировок нет: `pkg/dispatcher/state.go`, `pkg/dispatcher/commands.go`, `pkg/dispatcher/manager.go`; решение — `docs/adr/174-ticket-router-outranks-require-assignee-on-trackers-without-pr-probe.md` («A config reload does not repeat the WARN»).
- Тест однократного WARN роутера: журнал диспетчера подменяется буфером уровня WARN, три карточки, подсчёт подстроки; помощник тестов роутера собирает диспетчер с исполнителем-двойником, трекером-заглушкой и роутером включённым; трекер с проверкой PR есть: `pkg/dispatcher/ticket_router_test.go`.
- Роутер не встречается вне пакета диспетчера: поиск по `pkg/` — только `pkg/dispatcher/state.go`, `queued.go`, `loop.go`, `config.go`; облачный двойник диспетчера роутера и его проверки не содержит. Студия знает только тип настроек роутера: `studio/src/api/dispatcher.ts`.
- Студия показывает skip с пустым видом баннером «⚠ won't dispatch — <причина>» на карточке Board с общей всплывающей подсказкой («Fix the bot in the issue editor or add it to assignee_workflows»), в таблицах пропусков Dispatcher — причину целиком: `studio/src/views/Board/IssueCard.tsx`, `studio/src/views/Dispatcher/index.tsx`.
- Документы, цитирующие причины: `docs/dispatcher.md` (раздел Per-ticket bot + args fields — «skipped with a warning if the bot can't be resolved or has no active route»), `docs/diagrams/flow-board-dispatcher.md` (узел проверки явного бота, пункт «bot … can't be resolved / no active dispatch route»), `docs/howto-board-bot.md` (таблица «Things that go wrong»). Поиск точной строки `can't be resolved` по проекту `iterion` до правок части 4 находит ровно эти три документа; точная строка `implement_bot` — только раздел Deterministic ticket router руководства диспетчера.

### Роли части 4 и место в коде

| Роль в ТЗ | Место в коде |
|---|---|
| Роутер неназначенных карточек | `pkg/dispatcher/loop.go`, умолчание — `pkg/dispatcher/config.go` |
| Защита «карточка без бота» | `pkg/dispatcher/require_bot.go` |
| Проверка явного бота | `pkg/dispatcher/loop.go` |
| Реестр ботов (поиск под `bots.paths`) | `pkg/botregistry/registry.go` |
| Маршрутизирующий исполнитель, статическая запись, вопрос об активном маршруте | `pkg/dispatcher/routing_runner.go`, `pkg/dispatcher/botname.go` |
| Множество предупреждённых имён | состояние диспетчера: `pkg/dispatcher/state.go` |

### Что вводит ТЗ (не существует сегодня)

- Флаг происхождения имени, хвост роутера в причине и WARN, множество предупреждённых имён и метод `HasStaticRoute` маршрутизирующего исполнителя — вводятся этим ТЗ (часть 4) и обязательны; в коде их нет.
- Формулировка причины и WARN, включая маркер `logged once per bot name`, — решение части 4; сегодня существует только прежняя причина без хвоста.

## Часть 5 — шов чтения кэша рецепта

Утверждения о сегодняшнем поведении, проверены по коду; документ — [часть 5](recipe-cache-seam.md).

- Серверное чтение кэша по имени: для относительного пути отдаёт склейку каталога кэша и имени, без приведения к абсолютному; отказывает пустому и абсолютному имени, `.`, `..`, очищенному имени с префиксом `../` или `/`, каталогу и отсутствующему файлу; проверка «каталог кэша пуст» в нём недостижима, потому что обёртка каталога пустую строку не возвращает: `pkg/server/runs_source.go`. Тесты — попадание по строковому равенству пути и промахи для `../escape.bot`, каталога и отсутствующего файла: `pkg/server/runs_source_embedded_test.go`.
- Каталог кэша сервера: `<хранилище>/embedded-recipes`; когда не заданы ни каталог хранилища, ни рабочий каталог, хранилищем служит `<temp>/iterion-embedded-recipes` — кэш лежит в `<temp>/iterion-embedded-recipes/embedded-recipes`: `pkg/server/runs_source.go`.
- Порядок открытия источника на сервере: проверка пути, затем inline-кэш, затем кэш рецепта, иначе ошибка проверки пути; в облачном режиме при непустом источнике путь возвращается как метка до всякого чтения: `pkg/server/runs_source.go`.
- Проверка «путь принадлежит серверному кэшу»: только абсолютный путь, вхождение — сравнение строк очищенных абсолютных путей с учётом регистра, файл, не каталог; единственный потребитель — восстановление resume запусков, созданных до сохранения идентификатора бота каталога: `pkg/server/runs_source.go`, `pkg/server/resume_source.go`, `pkg/server/server_files.go`.
- Прежний писатель кэша: бинарник прежнего выпуска записывал каждый файл встроенного бота — главный и импортируемые им фрагменты — под `<каталог кэша>/<встроенный путь>` через временный файл и переименование; сервер писал в `<хранилище>/embedded-recipes`, CLI — в `iterion/embedded-recipes` пользовательского кэша ОС, а без него во временный каталог: `git show 7e6e9a271^:pkg/server/runs_source.go`, `7e6e9a271^:bots/embed.go`, `7e6e9a271^:pkg/cli/embedded_recipes.go`. Формат файла — байты исходника, индекса и версии нет.
- Других читателей и писателей кэша нет: строка `embedded-recipes` встречается в коде только в серверном файле и его тесте (поиск по отслеживаемым файлам). `iterion clean` работает с рабочими деревьями запусков и записями запусков и кэша не трогает: `pkg/cli/clean.go`.
- Перенос проекта студией копирует доску, настройки диспетчера и историю запусков; секреты, навыки, маркетплейс и рабочие деревья остаются: `pkg/server/projects/relocate.go`, `docs/where-iterion-keeps-data.md` (таблица Copied / Not copied).
- Правила отказа на Windows проверены запуском небольшой программы вне дерева: `\x` и `/x` не абсолютны по правилам Go, и без правила префикса `/` имя попало бы в каталог кэша; `C:foo` не абсолютно, файла с таким именем в кэше нет, проверка файла даёт промах.
- В слое хранилища каталог хранилища определяет `ResolveStoreDir`; констант и функций для `embedded-recipes` в `pkg/store` нет: `pkg/store/storedir.go`.
- Документ раскладки данных называет содержимое проектного хранилища и таблицу «не копируется при переносе», каталога `embedded-recipes` в них нет; перечисление подкаталогов в `docs/architecture.md` (раздел Local store) неполное — навыков и inline-источников в нём тоже нет; `docs/core-concepts.md` даёт сводную таблицу: `docs/where-iterion-keeps-data.md`, `docs/architecture.md`, `docs/core-concepts.md`. Другие документы `embedded-recipes` не называют: поиск точной строки по документации.
- Эталон чтения документов содержит строку `docs/where-iterion-keeps-data.md`: `internal/mdcode/testdata/committed-reading.txt`; её пересчёт — по правилу ОВ-2.2.

Вводится этим ТЗ и в коде пока не существует: константа `RecipeCacheDirName`, функции `RecipeCacheDir` и `CachedRecipePath` пакета `pkg/store` (имя, сигнатура и поведение — [часть 5](recipe-cache-seam.md), раздел «Контракт общего чтения»); правило отказа 0 (пустой каталог хранилища). Остальное — существующий контракт, перенесённый без изменений.

## Часть 6 — resume по кэшу рецепта

Утверждения о сегодняшнем поведении, проверены по коду; документ — [часть 6](resume-from-recipe-cache.md).

- Порядок в resume: каталог хранилища находится до загрузки запуска; при пропущенном `--file` берётся сохранённый `FilePath` как есть; после проверки статуса запуска и ответов оператора workflow открывается — для запуска с `BundlePath` переоткрывается бандл, и точка входа выбирается по бандлу, иначе путь компилируется (`<bundle>/main.bot` поднимается до бандла): `pkg/cli/resume.go`, `pkg/cli/resume_helpers.go`, `pkg/runtime/resume_bundle.go`. Единственный вызов — `cmd/iterion/resume.go`.
- Запасной поиск запуска в прежнем per-bot хранилище требует непустого `--file` и незаданного `--store-dir`, поэтому без `--file` не срабатывает; хранилище без `--store-dir` — хранилище рабочего каталога процесса: `pkg/cli/storeanchor.go`.
- Ошибка отсутствующего файла сегодня: `cannot read file: open <путь>: <причина ОС>`, где относительный путь показан разрешённым от рабочего каталога; обычная ошибка (не помечена ошибкой пользовательского ввода), отвечает «файл не существует»; для `.` текст `cannot read file: read <каталог>: …`. Проверено запуском временного теста на сегодняшнем коде (Windows; тест не сохранён): относительный и абсолютный отсутствующий путь дают этот текст и этот класс. Источники: `pkg/runview/compile.go` (чтение главного файла), `pkg/cli/errors.go`.
- Код выхода: пользовательский ввод — 2, всё остальное — 1 с отчётом в трекер ошибок: `cmd/iterion/main.go`. Поэтому сегодняшняя ошибка отсутствующего файла в resume даёт код 1.
- `iterion run` с отсутствующим файлом даёт ошибку пользовательского ввода (код 2): `pkg/cli/bundles.go`; resume этой проверки не использует.
- Справка флага `--file` команды resume сегодня: «Workflow file (.bot) or bundle (.botz); defaults to the path persisted at launch»; других мест с этой строкой в дереве нет: `cmd/iterion/resume.go`.
- Resume не переписывает `FilePath`: его записывает только запуск; хеш источника и записанный источник resume перезаписывает, только когда источник изменился либо при `--force`: `pkg/runtime/engine_run.go` (запись при запуске), `pkg/runtime/resume.go` (перезапись источника при resume).
- Resume, запущенный сервером, передаёт `--file` с путём, который сервер уже разрешил, поэтому цепочки не касается; пустой путь в этом вызове читается как пропущенный флаг: `pkg/runview/detached.go`.
- Прежний CLI писал в `FilePath` абсолютный путь материализованной копии в пользовательский кэш ОС или во временный каталог; встроенный рецепт — главный файл и фрагменты `lib/` без манифеста и промптов, поэтому хеш копии равен хешу запуска: `git show 7e6e9a271^:pkg/cli/embedded_recipes.go`, `git show 7e6e9a271^:bots/embed.go`; основание ФТ-15.
- Приёмы существующих тестов resume, на которых построена таблица тестов: запуск создаётся через хранилище и паркуется, `FilePath`, хеш и поля бандла задаются до resume, отказ по изменённому источнику распознаётся без разбора текста, рабочий каталог переключается на временный: `pkg/cli/cli_test.go`, `pkg/cli/resume_shared_dependency_test.go`, `pkg/cli/resume_scratch_consent_test.go`, `pkg/cli/inspect_checkpoint_test.go`.
- В пакете `pkg/cli` вызовов `os.UserCacheDir` и `os.TempDir` нет; единственный вызов `os.TempDir()` в `cmd/iterion` — каталог источников плагинов сервера: `cmd/iterion/server.go` (поиск по дереву).
- Тексты общих документов до правки: `docs/resume.md`, раздел «Source integrity and bundles» («`--file` defaults to the persisted `FilePath`. Bundle runs also persist their bundle path…»); `docs/cli-reference.md`, раздел `iterion resume` («`--file` defaults to the persisted source path.»); `docs/recipes.md` запуск по имени не упоминал. Эталон чтения документов содержит строки всех трёх: `internal/mdcode/testdata/committed-reading.txt`.

Вводится этим ТЗ и в коде пока не существует: цепочка из трёх шагов в resume; ошибка отсутствия копии (дословный текст — [часть 6](resume-from-recipe-cache.md), раздел «Ошибка отсутствия копии»); новый текст справки `--file`; порядок «ошибка отсутствия копии после проверок статуса и ответов, перед открытием workflow». Остальное — существующий контракт.
