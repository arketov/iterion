---
title: Источники — остатки встроенного каталога
---

# Источники — остатки встроенного каталога

Внешних источников нет: фича не затрагивает внешних систем, API и стандартов.

- docs/agents/bots/shipped-workflow-corpus.md:21-35 — «the dispatcher's former zero-config fallback (`pkg/cli/templates/dispatch_bots_default.bot`): no longer embedded or run by anything ...; it stays in the corpus, parsed, until it is deleted together with its census entries»; «Each root carries its own floor».
- docs/agents/bots/untrusted-input.md:119 — «except the dispatcher fallback, which keeps the historical `cli/dispatch_bots_default:`».
- bots/catalog_parse_compile_test.go:104-118 — числа в комментарии: 70 файлов, 63 после сужения, sixteen/fourteen охранных тестов, 149/154 промптов, вклад корней «(42, 7, 18, 1, 2 ...)»; строки 119-131 —  таблица корней, корень `{dispatchFallbackPath, 1, ...}`, `const dispatchFallbackPath`.
- bots/catalog_parse_compile_test.go:229-230 — порог обнаружения «want at least 50» от этого файла не зависит.
- bots/catalog_untrusted_input_boundary_test.go:110-118 — `case path == dispatchFallbackPath: return "cli/dispatch_bots_default:"`.
- bots/catalog_untrusted_input_boundary_test.go:193-246 — устаревшая запись allowlist краснит тест («stale»).
- bots/testdata/untrusted_input_boundary_members.txt:45 — запись `cli/dispatch_bots_default:triage` про отсутствие списка `tools:`.
- pkg/platformcfg/platformcfg_infra_test.go:416-417 — `shippedBotRoots` содержит путь к шаблону.
- pkg/dispatcher/loop.go:1360-1370 — хардкод `feature_prompt` для `feature_dev`; условие срабатывания `strings.TrimSpace(s) == ""` — строка 1367 (проверено в раунде 3 по ветке).
- bots/feature-dev/manifest.yaml:121-125 — `dispatch_vars` с `feature_prompt`, `open_mr`, `source_issue_ref`.
- pkg/dispatcher/dispatch_vars.go:3-33 — порядок: запись `assignee_dispatch`, затем манифест `dispatch_vars`, затем `dispatch.vars`; переменные бота заменяют глобальные целиком.
- pkg/dispatcher/routing_runner.go:135-150 — `BotDispatchVars`: ok=false, когда ключ идёт через статическую запись `assignee_workflows`.
- pkg/dispatcher/loop.go:1342-1359 — цикл по `iss.BotArgs` (1352-1359) и комментарий к нему; `bot_args` накладываются поверх отрендеренных переменных по ключам.
- pkg/dispatcher/config.go:80-100 — `TicketRouterConfig`: «Empty = "feature-dev" (Featurly). It must be resolvable (bots.paths / assignee_workflows) or dispatch honest-fails on it.»
- pkg/dispatcher/loop.go:448-455 — роутер выставляет `iss.Bot = bot` до `resolveExplicitBot`.
- pkg/dispatcher/loop.go:858-859 — skip `bot %q can't be resolved (%v)` и WARN «will retry next tick».
- pkg/dispatcher/loop.go:907-927 — `routeUnassignedIssue`; один WARN на процесс при трекере без PR-пробы (ADR-169).
- pkg/dispatcher/queued.go:23 — роутер учтён и в `noteQueued`.
- pkg/botregistry/registry.go:551-557 — `DefaultPaths`: `bots`, `examples`, `.botz`.
- docs/dispatcher.md:1187-1245 — Per-assignee dispatch overrides; docs/dispatcher.md:1246-1304 — Deterministic ticket router (умолчание `implement_bot: feature-dev`).
- docs/bundles.md:351-371 — `dispatch_vars:`; «A matching `assignee_dispatch` entry wins over them. A card's per-ticket `bot_args` are merged on top».
- docs/adr/169-ticket-router-outranks-require-assignee-on-trackers-without-pr-probe.md:12-16 — решение владельца: поведение роутера остаётся, WARN один раз.
- pkg/server/runs_source.go:225-246 — `resolveCachedEmbeddedRecipe`: кэш `<store>/embedded-recipes/<имя>`; абсолютные пути и `..` не обслуживаются.
- pkg/server/runs_source.go:256-262 — `embeddedRecipeCacheDir`.
- pkg/cli/resume.go:204-209 — при пустом `--file` берётся `r.FilePath`; чтения кэша рецептов нет.
- docs/resume.md:557-560 — «`--file` defaults to the persisted `FilePath`».
- docs/recipes.md:1-33 — «рецепт» там — JSON-оверлей `--recipe`, не бот по имени.
- git 7e6e9a271 (06-11-2026) — удалены `pkg/cli/embedded_recipes.go` (`ResolveRecipePath`, кэш `os.UserCacheDir()/iterion/embedded-recipes`) и `pkg/server/embedded_recipe.go`; «a run launched by name under an earlier release still resumes from the recipe cached under the run store».
- git d929e419 — в истории репозитория не найден.
- pkg/server/runs_source.go:62-71 — порядок на сервере: `safePath` (путь как есть), затем `resolveCachedInlineSource`, затем `resolveCachedEmbeddedRecipe`.
- pkg/cli/storeanchor.go:39-41 — `runStoreDir(iterFile, override)` = `store.ResolveStoreDir(storeAnchorDir(iterFile), override)`.
- pkg/cli/resume.go:143-147,176 — `RunResumeWithFile`: каталог хранилища вычисляется до чтения `r.FilePath`.
- git 7e6e9a271^:pkg/cli/embedded_recipes.go:54-59 — «base, err := os.UserCacheDir() ... return filepath.Join(base, "iterion", "embedded-recipes")»; `ResolveRecipePath` отдавал путь материализованной копии.
- docs/cli-reference.md:231-248 — «`--file` defaults to the persisted source path».
- pkg/dispatcher/routing_runner.go:123-134 — «`BotDispatchVars` ... ok is false when key routes through a static assignee_workflows entry».
- pkg/dispatcher/loop.go:1435-1447 — `recordDispatchSkipKind` пишет `DispatchSkipView` в `c.state.dispatchSkips`.
- pkg/dispatcher/loop.go:1414-1422 — `declaredVarsFor` возвращает только набор имён объявленных переменных (без признака обязательности).
- git 7e6e9a271^:pkg/cli/run.go:268,379,974-1010 — `wf, wfHash, iterFile, ... := resolveWorkflow(opts)`; `FilePath: iterFile`; `resolveWorkflow` вызывает `ResolveRecipePath(opts.File)` и возвращает `resolved`: в `FilePath` лежал путь материализованной копии, а не имя рецепта (раунд 4).
- git 7e6e9a271^:pkg/cli/embedded_recipes.go:37-59 — «Resolution order: 1. If the path exists on disk, return it as-is. 2. ... materialise the bot ... into a stable per-user cache directory and return the main's path there»; кэш — `os.UserCacheDir()` или `os.TempDir()` + `iterion/embedded-recipes`.

