---
title: Источники — ТЗ боковой панели задачи
---

# Источники — ТЗ боковой панели задачи

Факты, уже записанные в [источниках требований](requirements/sources.md), здесь не повторяются; ниже то, на что ТЗ опирается сверх них. Формат строки — «утверждение — место».

## Документация iterion

- `outcome_seq` растёт на каждом переходе в `finished`, `failed`, `failed_resumable`, `cancelled`; пара (id запуска, `outcome_seq`) — устойчивый ключ эпизода окончания — `docs/persisted-formats.md`, раздел о `run.json`.
- В режиме `ITERION_RUNS_DETACHED=1` запуск студии исполняется в процессе `iterion run --background` — `docs/persisted-formats.md`, «Detached-runner PID».
- Маршруты `/api/v1/native/issues/{id}…` в облаке обслуживаются из команды задачи: читать может наблюдатель, изменять — участник — `docs/cloud-rest-api.md`, раздел о классе by-id (ADR-141), «Runs surface».
- Маршруты `/api/v1/native` не входят в опубликованное описание OpenAPI, кроме зарегистрированных буквально (например, `dependency-graph`) — `docs/cloud-rest-api-generated.md`, вводный раздел «Scope».
- Новые модальные поверхности студии берут Radix, а оверлей карточки `/pipelines` модален и держит фокус — `docs/adr/086-pipeline-card-drawer-hand-rolled-overlay.md`, «Decision» и «Consequences».
- В облаке поля задачи и события хранятся под строчными именами полей Go (`event.issueid`) — `docs/diagrams/data-model-automation.md`.
- Настройки хранилища доски задаются переменными окружения в написании «длительность Go или число секунд, `0`/`off`» — `docs/dispatcher.md`, раздел «Claim lease + watchdog (native board, ADR-096)», абзац «The index net».

## Код

- Номер события файлового хранилища берётся из журнала только при открытии хранилища, дальше это счётчик процесса — `pkg/dispatcher/native/store.go:186-203`, `pkg/dispatcher/native/store_events.go:47-48`.
- Записи файлового хранилища упорядочивает мьютекс процесса, а изменение читает задачу из памяти процесса, не с диска — `pkg/dispatcher/native/store.go:36`, `pkg/dispatcher/native/store_issues.go:935-940`.
- Облачный номер события — атомарный счётчик команды — `pkg/dispatcher/boardmongo/store.go:1234-1249`.
- `outcome_seq` растёт только на переходе в окончание, его считает хранилище запусков, полные сохранения его не откатывают (оба хранилища) — `pkg/store/store_run.go:837-843`, `pkg/store/mongo/runs.go:415-444`.
- Облачное хранилище доски пишет поля задачи адресно и никогда не заменяет документ целиком — `pkg/dispatcher/boardmongo/store.go:381`, `pkg/dispatcher/boardmongo/store.go:415-480`.
- Ошибка создания индексов доски, кроме конфликта, останавливает старт облачного сервера — `cmd/iterion/server.go:1037`, `cmd/iterion/server.go:1056-1058`.
- Очередь эффектов триггеров и состояние планировщика лежат в папке доски, но это отдельные файлы других компонентов — `pkg/server/trigger_coordinator.go:70`, `pkg/server/trigger_coordinator.go:122`.
- Ширина панели `/pipelines` читается из хранилища браузера как число и ограничивается текущим окном — `studio/src/views/PipelineBoard/cardDrawerWidth.ts:37-46`.
- Попытка запуска записывается на каждом старте и каждом продолжении (`run_started`, `run_resumed`) в обоих хранилищах — `pkg/runtime/engine_events.go:42-47`, `pkg/store/attempt.go:73-99`, `pkg/store/mongo/attempt.go:16-29`.
- Id ожидаемого ответа детерминирован по запуску, узлу и итерации цикла, поэтому повторная пауза на том же узле в той же итерации цикла даёт тот же id — `pkg/runtime/resume.go:3813-3825`.
- Облачный приёмник итогов берёт только окончания: сверка пропускает неоконченные запуски, общая проверка отсекает неоконченный статус — `pkg/server/outcome_spine.go:339`, `pkg/server/outcome_spine.go:412`.
- Выход отдельного процесса запуска студия видит в двух местах: ожиданием своего процесса-потомка и опросом процесса после переподключения — `pkg/runview/detached.go:342-366`, `pkg/runview/service_lifecycle.go:476-500`.
- Дочерний запуск узла sub-bot создаётся без источника и потому задачи не называет — `pkg/store/iface.go:591-595`.
- Ответвление запуска (fork) наследует задачу источника — `pkg/runview/fork.go:220-222`.
- Слэш-команда распознаётся в первой непустой строке, не начинающейся с «>», после обрезки пробелов — `pkg/webhooks/command.go:20-36`.
- Ошибки REST доски отдаются в форме `{"error": …}`, ненайденная задача — 404 «issue not found» — `internal/httpx/httpx.go:38-44`, `pkg/dispatcher/native/http.go:262-278`.
- У блокера, которого нет в хранилище, граф зависимостей отдаёт только id — `pkg/dispatcher/native/blockers.go:79-91`.
- Облачный режим студия узнаёт по `server_info.mode == "cloud"` — `studio/src/App.tsx:468`.
- Параметр адреса `focus` выделяет карточку и сам удаляется — `studio/src/views/Board/index.tsx:54-56`, `studio/src/views/Board/index.tsx:193-200`.
- Шторка `ui/Drawer` модальна (Radix Dialog с затемнением) — `studio/src/components/ui/Drawer.tsx:30-36`.
- Разделитель ширины `/pipelines` — общий компонент: стрелки, Shift, Home/End, сброс двойным щелчком — `studio/src/views/PipelineBoard/PipelineCardDetails.tsx:867-887`.
- Отмена перехода `Ctrl`/`⌘`+`Z` не срабатывает, когда фокус в поле ввода, в многострочном поле или в редактируемом элементе, и пока открыто окно создания, правки, справки или настроек доски — `studio/src/views/Board/board/useUndoTransitions.ts:56-63`.
- `iterion remote issues comment` и инструмент оператора `remote_issue_comment` отправляют комментарий без `author` — `cmd/iterion/remote_board.go:136-153`, `pkg/operatormcp/tools_remote.go:793-817`.
- Межпроцессная блокировка файлом в проекте уже применяется, в том числе на Windows — `pkg/authoringlock/authoringlock.go`, `pkg/botregistry/overrides.go:230-244`.
