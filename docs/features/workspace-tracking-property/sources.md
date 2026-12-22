---
title: Источники — свойство workspace_tracking
---

# Источники — свойство workspace_tracking

Существующие элементы контрактов, к которым привязывается ТЗ, и неочевидные утверждения о нынешнем поведении, на которых держатся решения.

## Часть 1 — концепция

### Существующие элементы контрактов

- `ITERION_WORKSPACE_TRACK` со значениями, отключающими версионирование run'ов без изолированного worktree, → [environment-variables.md](../../environment-variables.md), «Runtime and runner».
- Панель файлов run'а в студии строится по git-запросам → [ADR-007](../../adr/007-runview-files-combined-default.md), «Context».
- Цепочка слепков и метки границ → [workspace-versioning.md](../../workspace-versioning.md), «Layout».
- Цена захвата: полное хеширование на первом слепке, обход папки на следующих → [workspace-versioning.md](../../workspace-versioning.md), «Cost».
- `iterion rewind`, `--list-snapshots`, `--restore-snapshot` и сохранение копии перед восстановлением → [workspace-versioning.md](../../workspace-versioning.md), «Recovering from a restore».
- Диапазон панели гейта по слепкам → [review-scope.md](../../review-scope.md), «How the range is anchored».
- `resume --force` при изменённом источнике → [resume.md](../../resume.md), «Source integrity and bundles».
- Новый ключ данных события не ломает читателей журнала → [persisted-formats.md](../../persisted-formats.md), «Compatibility rules».
- Дочерний run узла `subbot` со своей изоляцией → [groups-iteration-subbots.md](../../groups-iteration-subbots.md), «`subbot` — run another `.bot` as a node».

### Утверждения о нынешнем поведении

- Изолированный worktree — значение по умолчанию, вопреки словам «The default run has no worktree» в workspace-versioning.md → пакет `pkg/dsl/ir`.
- Трекер не подключают облачный раннер и собственный движок диспетчера → пакеты `pkg/runner`, `pkg/dispatcher`.
- Отказ хоста от слепков есть у сервиса студии, в репозитории его никто не вызывает → пакет `pkg/runview`.
- Панель гейта создаёт трекер сама, когда у сервиса его нет → пакет `pkg/server`.
- Бот review объявляет `worktree: none`, `max_duration: "5m"` и `iterion: ">= 3.225.0"` → `C:/itterion-test/bots/review/`, вне репозитория iterion.
