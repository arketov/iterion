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
2. **Хардкод `feature_prompt`.** `pkg/dispatcher/loop.go:1353-1363` подставляет `feature_prompt = title + "\n\n" + body` для бота `feature_dev`/`feature-dev`; манифест `bots/feature-dev/manifest.yaml:121-125` несёт тот же `dispatch_vars`. Дубль не нулевой по поведению: `RoutingRunner.BotDispatchVars` возвращает `found=false`, когда имя маршрутизируется статической записью `assignee_workflows` (`pkg/dispatcher/routing_runner.go:135-150`), а запись `assignee_dispatch` заменяет переменные целиком (`pkg/dispatcher/dispatch_vars.go:17-33`). Значит, на этих двух путях хардкод сегодня — единственный источник `feature_prompt`.
3. **Умолчание роутера.** `TicketRouterConfig.ImplementBotOrDefault` (`pkg/dispatcher/config.go:95-100`) возвращает `feature-dev`. После удаления встроенного каталога имя `feature-dev` резолвится только если проект сам содержит такого бота под `bots.paths` (по умолчанию `bots/`, `examples/`, `.botz/` — `pkg/botregistry/registry.go:551-557`). Иначе `resolveExplicitBot` записывает skip `bot "feature-dev" can't be resolved (...)` (`pkg/dispatcher/loop.go:857-860`) и повторяет его каждый тик. В репозитории iterion это не воспроизводится (бот есть); вероятное условие воспроизведения — проект-потребитель без `bots/feature-dev` при `ticket_router.enabled: true` и пустом `implement_bot` (гипотеза, подтверждается владельцем в В-1).
4. **`iterion resume` и рецепты по имени.** Слово «рецепт» в карточке — встроенный бот, запущенный по имени (`feature-dev/main.bot`); это не JSON-оверлей `--recipe` из `docs/recipes.md`. Сервер, не найдя файл, читает кэш `<store>/embedded-recipes/<имя>` (`pkg/server/runs_source.go:225-246`); CLI-путь `pkg/cli/resume.go:204-209` берёт `r.FilePath` как есть и такого чтения не имеет. Старый CLI писал кэш в `os.UserCacheDir()/iterion/embedded-recipes` (удалённый `pkg/cli/embedded_recipes.go`, коммит `7e6e9a271`).

## Границы

### В скоупе

- Пункты 1–4 исходной формулировки.

### Вне скоупа

- Возврат встроенных ботов в бинарник и восстановление `ResolveRecipePath` для `iterion run` (в формулировке каталог назван удалённым).
- Поведение JSON-оверлея `--recipe` (`docs/recipes.md`).
- Содержимое и логика бота-маршрутизатора (карточка 444c136d) и приоритет роутера над `require_assignee` (ADR-169, решение владельца 12-11-2026).

## Решение

Заполняется после обсуждения с владельцем (раунд 1 — вопросы В-1…В-4).

## Затронутое

| что | где | пометка |
|---|---|---|
| Файл шаблона | `pkg/cli/templates/dispatch_bots_default.bot` | [есть] |
| Корень корпуса и ключ census | `bots/catalog_parse_compile_test.go:123,131`, `bots/catalog_untrusted_input_boundary_test.go:110-118` | [есть] |
| Запись census | `bots/testdata/untrusted_input_boundary_members.txt:45` | [есть] |
| Корни шаблонов | `pkg/platformcfg/platformcfg_infra_test.go:416-417` | [есть] |
| Документация корпуса | `docs/agents/bots/shipped-workflow-corpus.md:21-24`, `docs/agents/bots/untrusted-input.md:119` | [есть] |
| Хардкод `feature_prompt` | `pkg/dispatcher/loop.go:1353-1363` | [есть] |
| Манифест `dispatch_vars` | `bots/feature-dev/manifest.yaml:121-125` | [есть] |
| Чтение манифеста диспетчером | `pkg/dispatcher/dispatch_vars.go`, `pkg/dispatcher/routing_runner.go:135-150` | [есть] |
| Умолчание роутера | `pkg/dispatcher/config.go:95-100` | [есть] |
| Роутер и skip | `pkg/dispatcher/loop.go:448-455,857-860,907-910` | [есть] |
| Чтение кэша на сервере | `pkg/server/runs_source.go:225-246` | [есть] |
| Resume в CLI | `pkg/cli/resume.go:204-209` | [есть] |
| Документы | `docs/dispatcher.md` (Per-assignee dispatch overrides, Deterministic ticket router), `docs/bundles.md` (`dispatch_vars:`), `docs/cli-reference.md`, `docs/resume.md`, `docs/recipes.md` | [есть] |

## Отклонённые альтернативы

Пока нет.

## Улучшения сверх запроса

Пока нет.
