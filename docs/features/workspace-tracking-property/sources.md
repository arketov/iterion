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

- Изолированный worktree — значение по умолчанию → пакет `pkg/dsl/ir`.
- Трекер не подключают облачный раннер и собственный движок диспетчера → пакеты `pkg/runner`, `pkg/dispatcher`.
- Отказ хоста от слепков есть у сервиса студии, в репозитории его никто не вызывает → пакет `pkg/runview`.
- Панель гейта создаёт трекер сама, когда у сервиса его нет → пакет `pkg/server`.
- Бот review объявляет `worktree: none`, `max_duration: "5m"` и `iterion: ">= 3.225.0"` → `C:/itterion-test/bots/review/`, вне репозитория iterion.

## Часть 2 — движок

### Существующие элементы контрактов

- События `run_started` и `run_resumed` и аддитивные ключи их `data` → [persisted-formats.md](../../persisted-formats.md), «events.jsonl».
- Метки `pre:`, `post:`, `fail:`, `pause:`, `resume:`, `gate:<n>` и бюджет захвата при остановке узла → [workspace-versioning.md](../../workspace-versioning.md), «Layout».
- Номер диапазона `review_gate_seq` в запросе гейта → пакет `pkg/runtime`.
- Слова включения и отключения, общие с `ITERION_WORKSPACE_CHECKPOINT` → пакет `pkg/runtime`.

### Утверждения о нынешнем поведении

- Нераспознанное значение `ITERION_WORKSPACE_TRACK` слепки не отключает → пакет `pkg/runview`.
- После узлов без собственной границы и после неудавшегося захвата метка `pre:` требует обхода папки → пакет `pkg/runtime`.
- После паузы на узле `human` папку обходит метка `resume:`: у обычной паузы на самом узле, у review-гейта на следующем → пакет `pkg/runtime`.
- На старте движок спрашивает у git состояние репозитория, в котором лежит `.bot` → пакет `pkg/runtime`.
- Бенчмарк и сухой прогон не подключают трекер → пакеты `pkg/benchmark`, `pkg/dryrun`.
- Бот review объявляет `sandbox: none`, его папка не в git → `C:/itterion-test/bots/review/`, вне репозитория iterion.

## Часть 3 — контракт DSL

### Существующие элементы контрактов

- Свойство `workspace_checkpoint` со значениями `on`, `off` и диагностика `C139` → [dsl.md](../../dsl.md), «The mid-run safety net».
- Позиция диагностики о значении свойства, поля `property`, `end_line`, `end_column`, строка `fix:` → [diagnostics.md](../../references/diagnostics.md), вступление.
- Коды разбора `E002` и `E012` → пакет `pkg/dsl/parser`.
- `task dsl:gen`, `task dsl:check` и реестр свойств → [dsl-backend-execution.md](../../agents/engine/dsl-backend-execution.md), запись `spec/`.

### Утверждения о нынешнем поведении

- Код `C901` свободен: старший объявленный код — `C361`, кодов `C9xx` нет → пакеты `pkg/dsl/ir`, `pkg/bundlelint`.
- Значение `workspace_checkpoint` проверяется без учёта регистра и хранится как написано → пакет `pkg/dsl/ir`.
- Повторная строка свойства workflow молча заменяет прежнюю; `true` и `false` читаются как слова → пакет `pkg/dsl/parser`.
- Ключевое слово остаётся допустимым именем, строка со стрелкой читается как ребро → пакет `pkg/dsl/parser`.
- Грамматика EBNF пишется вручную и сверяется тестом с реестром; образцы author-документа обязаны писать каждое свойство → пакет `pkg/dsl/spec`.

## Часть 4 — читатели

### Существующие элементы контрактов

- `iterion rewind` с `--restore-scope`, `--list-snapshots`, `--restore-snapshot` → [cli-reference.md](../../cli-reference.md), «`iterion rewind`».
- Поля ответа rewind `files.reverted`, `files.skip_reason`, `files.left_in_place`, `files.overwritten` → [resume.md](../../resume.md), «Files the dropped nodes produced».
- `POST /api/runs/{id}/rewind` → пакеты `pkg/server`, `pkg/runview`; [resume.md](../../resume.md), «How much comes back: `--restore-scope`».
- Ключ `files_skip_reason` события `run_rewound` → пакет `pkg/runview`; [resume.md](../../resume.md), «What gets invalidated».
- Ключ `resumed_from` события `run_resumed` со значениями `failed` и `recovery_pause` → пакет `pkg/runtime`.
- Поле `branch_id` у событий узла в ветке fan-out → пакеты `pkg/store`, `pkg/runtime`.
- `GET /api/runs/{id}/review/scope` и `…/review/diff`, `available` и `reason` → [review-scope.md](../../review-scope.md), «API».
- `GET /api/runs/{id}/nodes/{node}/changes` и `…/diff`, `?iteration` → пакет `pkg/server`.
- `GET /api/runs/{id}/workspace-files/{path}` → пакет `pkg/server`.
- Данные событий: `iteration` и `iteration_path` у `node_started`, `review_gate_seq` у `human_input_requested` → пакет `pkg/runtime`.
- Поле `async` у `human_input_requested`: асинхронный вопрос агента без паузы → пакеты `pkg/store`, `pkg/backend/model`.

### Утверждения о нынешнем поведении

- Метка `pre:` пишется при первом запуске пары «узел, итерация» со слепками, даже если раньше эта пара уже выполнялась без них → пакет `pkg/runtime`.
- Номер итерации во вложенных циклах повторяется; `iteration_path`, различающий проходы, пишут не все `node_started`: его нет у паузы человека, review-гейта и роутеров → пакет `pkg/runtime`.
- Resume, отвечающий на паузу, не восстанавливает у движка признак worktree: такой run до конца исполнения пишет слепки вместо git-ссылок → пакет `pkg/runtime`.
- Закрывающую границу не записывают `compute`, `subbot`, `emit`, `wait`, `await_answers`, `done`, `fail`, router, кроме условного, review-гейт при любом исходе, узел или агент после паузы или ответа на вопрос и узлы веток fan-out → пакеты `pkg/runtime`, `pkg/runview`.
- Rewind и изменения узла у run'а с worktree идут по слепкам, когда git-ссылки не дают ответа → пакет `pkg/runview`.
- Изменения промежутка, закрытого слепком `resume:`, не входят в область `produced` → [resume.md](../../resume.md), «How much comes back: `--restore-scope`».
- Review-гейт (`interaction: review`) записывает гейт при старте узла, а его пауза не несёт `review_gate_seq` → пакет `pkg/runtime`.
- Чтение журнала пропускает одиночную испорченную строку и отдаёт ошибку при массовой порче → пакет `pkg/store`.
- Студия показывает `reason` панели гейта и изменений узла и опрашивает панель каждые 5 секунд, пока диапазона нет → `studio/src`.

## Часть 5 — выкатка и приёмка

### Существующие элементы контрактов

- `requires.iterion` в манифесте, проверка минимальной версии и несравнимая сборка `dev` → [bundles.md](../../bundles.md), «`requires:` — the engine contract».
- Минимум `>= next` и его замена номером при выпуске релиза → [release.md](../../agents/workflow/release.md), «Release and changelog».
- `engine_version` и `engine_commit` в данных `run_started` → [persisted-formats.md](../../persisted-formats.md), «events.jsonl».
- `iterion validate` и `iterion rewind --list-snapshots` → [cli-reference.md](../../cli-reference.md).
- Предупреждения захвата в логе run'а: `workspace capture at …` о слишком больших путях и `workspace capture: node …` о неудавшемся захвате → пакет `pkg/runtime`.

### Утверждения о нынешнем поведении

- Грант на запуск workflow выдаёт только тик расписания облачного сервера → [forge-integrations.md](../../forge-integrations.md), «Configuration (cloud)», и пакет `pkg/server`.
- Грант `security_alerts`, без которого `security-posture` не работает, выдаётся только расписанию, привязанному к репозиторию → [forge-security-alerts.md](../../forge-security-alerts.md), «The grant».
- Запуск компилирует `.bot` и читает манифест с диска → пакет `pkg/runview`.
- `review.js` пишет в папку только журнал гейта проверки, доску меняет через HTTP API; записи `janitor` и `stats` → `C:/itterion-test/botlib/`, вне репозитория iterion.
- Состояние `vuln-watch`, `prod-watch`, `feed-watch` лежит в папке, у `security-posture` — в git-ветке → `bots/`.
- Триггер доски и keepalive стенда исполняет desktop-приложение, CLI `bin/iterion.exe` — отдельная сборка с версией `dev`; сборка desktop берёт номер из `package.json` и запущенную копию не заменяет → `C:/itterion-test/build-desktop.ps1` и процессы стенда.
- У run'ов review стенда без свойства задержка старта — десятки секунд и больше, в `run.log` есть предупреждение о слишком больших путях → store стенда.
