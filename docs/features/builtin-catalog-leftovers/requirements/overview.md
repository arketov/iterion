---
title: Обзор — остатки встроенного каталога
---

# Обзор — остатки встроенного каталога

## Исходная формулировка

Источник — заголовок и тело родительской карточки native:984dc684-180c-48ae-8e84-85188f717b54, дословно:

> Остатки встроенного каталога: dispatch_bots_default.bot, feature_dev в buildSpec, ticket_router на feature-dev
>
> После d929e419 встроенный каталог удалён, но остались хвосты:
> 1) pkg/cli/templates/dispatch_bots_default.bot никем не встраивается и не запускается, но числится в корпус-тестах (bots/catalog_parse_compile_test.go, bots/testdata/untrusted_input_boundary_members.txt, pkg/platformcfg/platformcfg_infra_test.go);
> 2) loop.go, buildSpec: хардкод подстановки feature_prompt для бота feature_dev — такое должен нести dispatch_vars манифеста;
> 3) TicketRouterConfig.ImplementBotOrDefault по умолчанию шлёт на feature-dev, которого нет: неназначенные карточки получают skip «can't be resolved»;
> 4) iterion resume в CLI не возобновляет запуск, сделанный по имени встроенного рецепта (ResolveRecipePath удалён, у сервера есть чтение кэша, у CLI нет).
> Связано: 81cd33ec (ticket_router), 444c136d (бот-маршрутизатор).
> Источник: отчёт сессии dispatcher-config.

## Проблема

Класс: крупная — четыре независимые области (тесты корпуса, диспетчер, конфиг роутера, CLI resume); документ фиксирует требования, границы и приёмку, следующий этап — проектирование ТЗ.

Коммит `7e6e9a271` («remove the built-in recipes from launch by name», 06-11-2026) убрал из бинарника встроенные боты и `ResolveRecipePath`; в карточке он назван `d929e419`, такого хеша в истории нет (на требования не влияет). После него остались четыре хвоста:

1. **Мёртвый шаблон.** `pkg/cli/templates/dispatch_bots_default.bot` [есть] — единственный файл каталога `pkg/cli/templates/`; ни бинарник, ни диспетчер его не встраивают. Он остаётся в корпусе, пока его не удалят вместе с записями census (`docs/agents/bots/shipped-workflow-corpus.md:21-24`). Ссылки: `bots/catalog_parse_compile_test.go:123,131`, `bots/catalog_untrusted_input_boundary_test.go:110-118`, `bots/testdata/untrusted_input_boundary_members.txt:45`, `pkg/platformcfg/platformcfg_infra_test.go:416-417`; упоминания в документации: `docs/agents/bots/untrusted-input.md:119`, `docs/agents/bots/shipped-workflow-corpus.md:21-24`.
2. **Хардкод `feature_prompt`.** `pkg/dispatcher/loop.go:1360-1370` подставляет `feature_prompt = title + "\n\n" + body` для бота `feature_dev`/`feature-dev`; манифест `bots/feature-dev/manifest.yaml:121-125` несёт тот же `dispatch_vars`. Дубль не нулевой по поведению: `RoutingRunner.BotDispatchVars` возвращает `found=false`, когда имя маршрутизируется статической записью `assignee_workflows` (`pkg/dispatcher/routing_runner.go:135-150`), а запись `assignee_dispatch` заменяет переменные целиком (`pkg/dispatcher/dispatch_vars.go:17-33`). Значит, на этих двух путях хардкод сегодня — единственный источник `feature_prompt`.
3. **Умолчание роутера.** `TicketRouterConfig.ImplementBotOrDefault` (`pkg/dispatcher/config.go:95-100`) возвращает `feature-dev`. После удаления встроенного каталога имя `feature-dev` резолвится только если проект сам содержит такого бота под `bots.paths` (по умолчанию `bots/`, `examples/`, `.botz/` — `pkg/botregistry/registry.go:551-557`). Иначе `resolveExplicitBot` записывает skip `bot "feature-dev" can't be resolved (...)` (`pkg/dispatcher/loop.go:858-859`) и повторяет его каждый тик. В репозитории iterion это не воспроизводится (бот есть); вероятное условие воспроизведения — проект-потребитель без `bots/feature-dev` при `ticket_router.enabled: true` и пустом `implement_bot` (условие принято владельцем в раунде 2, В-1).
4. **`iterion resume` и рецепты по имени.** Слово «рецепт» в карточке — встроенный бот, запущенный по имени (`feature-dev/main.bot`); это не JSON-оверлей `--recipe` из `docs/recipes.md`. Сервер, не найдя файл, читает кэш `<store>/embedded-recipes/<имя>` (`pkg/server/runs_source.go:225-246`); CLI-путь `pkg/cli/resume.go:204-209` берёт `r.FilePath` как есть и такого чтения не имеет. Старый CLI писал кэш в `os.UserCacheDir()/iterion/embedded-recipes` (удалённый `pkg/cli/embedded_recipes.go`, коммит `7e6e9a271`).

## Границы

### В скоупе

- Пункты 1–4 исходной формулировки.

### Вне скоупа

- Возврат встроенных ботов в бинарник и восстановление `ResolveRecipePath` для `iterion run` (в формулировке каталог назван удалённым).
- Поведение JSON-оверлея `--recipe` (`docs/recipes.md`).
- Чтение прежнего пользовательского кэша `os.UserCacheDir()/iterion/embedded-recipes` и временного каталога в `iterion resume` (ФТ-15, решение по В-5, раунд 4).
- Содержимое и логика бота-маршрутизатора (карточка 444c136d) и приоритет роутера над `require_assignee` (ADR-169, решение владельца 12-11-2026).

## Решение

Класс: крупная. Четыре независимые области; документ фиксирует требования, границы и приёмку, механизм каждой области выбирает ТЗ-проектирование. Решения ниже опираются на ответ владельца в раунде 2 «всё по рекомендациям» и на его явное подтверждение восстановленного списка в раунде 4 («Всё по рекомендациям. Всё подтверждаю», В-6); подробности — в `rounds.md`.

Нарезка на независимые задачи (каждая landed отдельно, `task check` зелёный после каждой):

| задача | пункт | требования | зависимости |
|---|---|---|---|
| А. Уборка шаблона | 1 | ФТ-1…ФТ-4 | нет; файлов `pkg/dispatcher` не касается |
| Б. feature_prompt из манифеста | 2 | ФТ-5…ФТ-9 | нет логической; правит `pkg/dispatcher/loop.go` так же, как В — порядок слияния, не зависимость |
| В. Диагностика умолчания роутера | 3 | ФТ-10…ФТ-13 | нет логической; см. Б |
| Г. `iterion resume` по кэшу рецепта | 4 | ФТ-14…ФТ-18 | нет; сервер не меняется (НФТ-2) |

Пункт 1 (В-4): шаблон удаляется целиком вместе с корнем корпуса, ключом census и записью в `shippedBotRoots`. Пороги остальных корней не меняются, потому что каждый порог привязан к вкладу своего корня, а корень шаблона был точным путём с порогом 1 и уходит вместе с файлом.

Пункт 2 (В-2): хардкод `feature_prompt` в `buildSpec` удаляется, но только после того, как `feature_prompt` из `dispatch_vars` манифеста гарантированно доходит до бота на каждом пути, где хардкод сегодня единственный источник. Для `bots.paths` это уже так; для статической записи `assignee_workflows` манифест сегодня не читается (`BotDispatchVars` возвращает `found=false`) — после решения читается манифест бандла, чей `main.bot` запускает эта запись. Запись `assignee_dispatch` по документированному контракту заменяет переменные целиком и остаётся таковой: оператор, явно задавший переменные `feature-dev`, сам несёт `feature_prompt`.

Пункт 3 (В-1): умолчание `implement_bot` остаётся `feature-dev` (оно задокументировано, бот в репозитории есть); skip при нерезолвимом боте сохраняется (карточка не уходит на чужой бот — `pkg/dispatcher/loop.go:858-859`, принцип «never silently replace an operator's explicit choice», `AGENTS.md`), но становится диагностируемым: причина skip называет роутер, ключ конфига и способы исправления, а WARN пишется один раз на имя бота за процесс, а не каждый тик. Условие воспроизведения: проект без `feature-dev` под `bots.paths` при `ticket_router.enabled: true`, пустом `implement_bot` и без записи `assignee_workflows` для этого имени.

Пункт 4 (В-3): CLI `iterion resume` при относительном `FilePath` запуска (имя бота вида `feature-dev/main.bot`), которого нет на диске, ищет закэшированную копию в `<store>/embedded-recipes/<имя>` (как сервер). При промахе — ясная ошибка с идентификатором запуска, запрошенным именем, просмотренным каталогом и подсказкой `--file`. CLI ничего в кэш не пишет. Чтение прежнего пользовательского кэша `os.UserCacheDir()/iterion/embedded-recipes` и `os.TempDir()` в решение не входит (ФТ-15): прежний CLI писал в `FilePath` абсолютный путь копии, и пока копия цела, resume находит её «как есть»; для очищенного кэша остаётся `--file`.

### Для ТЗ

Вопросы механизма, которые документ не решает и оставляет проектированию ТЗ:

- Как прочитать манифест бандла для статической записи `assignee_workflows` (ФТ-7).
- Как в `resolveExplicitBot` отличить бота, выбранного роутером, от назначенного вручную (ФТ-11, ФТ-12), и где хранить признак «уже предупреждали» (по образцу `state.routerNoProbeWarned`, ADR-169).
- Форма кода чтения кэша в CLI: отдельная функция или общая с сервером (НФТ-2 требует только, чтобы сервер не менялся).
- Формулировка текста ошибки ФТ-17 в пределах перечисленных в ней элементов.

## Затронутое

| что | где | пометка |
|---|---|---|
| Файл шаблона | `pkg/cli/templates/dispatch_bots_default.bot` | [есть] |
| Корень корпуса и ключ census | `bots/catalog_parse_compile_test.go:123,131`, `bots/catalog_untrusted_input_boundary_test.go:110-118` | [есть] |
| Запись census | `bots/testdata/untrusted_input_boundary_members.txt:45` | [есть] |
| Корни шаблонов | `pkg/platformcfg/platformcfg_infra_test.go:416-417` | [есть] |
| Документация корпуса | `docs/agents/bots/shipped-workflow-corpus.md:21-24`, `docs/agents/bots/untrusted-input.md:119` | [есть] |
| Хардкод `feature_prompt` | `pkg/dispatcher/loop.go:1360-1370` | [есть] |
| Манифест `dispatch_vars` | `bots/feature-dev/manifest.yaml:121-125` | [есть] |
| Чтение манифеста диспетчером | `pkg/dispatcher/dispatch_vars.go`, `pkg/dispatcher/routing_runner.go:135-150` | [есть] |
| Умолчание роутера | `pkg/dispatcher/config.go:95-100` | [есть] |
| Роутер и skip | `pkg/dispatcher/loop.go:448-455,858-859,907-910` | [есть] |
| Чтение кэша на сервере | `pkg/server/runs_source.go:225-246` | [есть] |
| Resume в CLI | `pkg/cli/resume.go:204-209` | [есть] |
| Комментарий о каталоге `dispatch_bots/` | `internal/corpusreading/corpusreading.go:37` | [есть], проверить на устаревание |
| Чтение кэша рецепта | `pkg/server/runs_source.go:225-262` (сервер, не меняется), `pkg/cli/resume.go:204-209` (CLI), `pkg/cli/storeanchor.go:39-41` (`runStoreDir`) | [есть]; чтение в CLI — [новое] |
| Документы | `docs/dispatcher.md` (Per-assignee dispatch overrides, Deterministic ticket router), `docs/bundles.md` (`dispatch_vars:`), `docs/cli-reference.md`, `docs/resume.md`, `docs/recipes.md` | [есть] |

## Отклонённые альтернативы

- Оставить хардкод `feature_prompt` как есть («страховка») — отклонено владельцем (В-2, раунд 2): нарушает «Nth-variant test» (`AGENTS.md`, философия п. 2: имя бота зашито в движок диспетчера); цена отказа — дубль, который расходится с манифестом при его правке.
- Удалить хардкод, не трогая путь статического `assignee_workflows` — отклонено: на этом пути манифест не читается (`pkg/dispatcher/routing_runner.go:135-150`), карточка без `bot_args.feature_prompt` получила бы литерал `{{vars.feature_prompt}}`; цена — регресс запусков с доски.
- Поменять умолчание `implement_bot` на пустое/другой бот или молча падать на бот `default` — отклонено (В-1): `docs/dispatcher.md:1246-1304` документирует `feature-dev`, а `AGENTS.md` (философия п. 1) запрещает молча подменять явный выбор оператора; цена — возврат тихой подмены.
- Сделать skip роутера hard-error при старте диспетчера — отклонено по умолчанию: пригодность бота известна только в рантайме (реестр читается в момент карточки — `pkg/dispatcher/routing_runner.go:128-130`), старт-проверка ложно сработала бы на боте, созданном после запуска; риск: оператор узнаёт о проблеме на первой неназначенной карточке, а не на старте.
- Восстановить `ResolveRecipePath`/запись кэша из бинарника — вне скоупа и отклонено: встроенные рецепты удалены намеренно (`7e6e9a271`).
- Оставить в корпусе порог для шаблона или заменить корень пустым — отклонено (В-4): корень, которого нет, порогом не защитить.

## Улучшения сверх запроса

| идея | что даёт | цена | статус |
|---|---|---|---|
| Общий WARN диспетчера, когда в итоговых переменных нет объявленной ботом обязательной переменной (замена удаляемого хардкода для записей `assignee_dispatch`) | оператор с `assignee_dispatch` для `feature-dev` без `feature_prompt` узнаёт о причине мусорного запуска | `DeclaredVars` отдаёт только имена, без признака «обязательная» — нужно расширить контракт раннера | предложено |
