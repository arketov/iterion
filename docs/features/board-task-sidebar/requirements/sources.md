---
title: Источники — боковая панель задачи
---

# Источники — боковая панель задачи

## Документация проекта

Прочитано через bars, проект `iterion`.

- docs/native-tracker.md:38-45 — «Each mutation appends one record to `events.jsonl`. The event types are: `issue_created`, `issue_updated`, `issue_state_changed`, … `issue_comment_added`, …»
- docs/native-tracker.md:52-54 — «The studio's Board view surfaces these as a "Last run" panel on the issue modal with a link back to `/runs/<id>`»
- docs/native-tracker.md:313-321 — таблица REST: «`/api/v1/native/issues/{id}/comments` | POST | `{author?, body}` — appends a comment»
- docs/native-tracker.md:385-389 — «a different product surface — a control center … not a saved filter and not a replacement for `/board`»
- docs/adr/086-pipeline-card-drawer-hand-rolled-overlay.md:85-91 — «New modal surfaces should still reach for the Radix primitives … Any future hand-rolled `aria-modal` surface MUST use `trapTabKey`.»
- docs/adr/071-board-as-pipeline-projection.md:155-157 — «native cards keep an append-only run history (`RunRefs`, newest-last …), rendered as the per-card run history (#154).»
- docs/adr/071-board-as-pipeline-projection.md:39-40 — «The board's only human channel (comments / slash-commands) *launches a new run*.»
- docs/diagrams/data-model-automation.md:7-87 — коллекция `board_events` хранит `event.issueid`; «The inner documents are `native.Issue` and `native.Event` verbatim with no bson tags»
- docs/session-board.md:1-15 — вкладка Tasks — представление одного запуска в консоли, не задачи доски

## Код проекта

- studio/src/views/Board/BoardKeyboardHelp.tsx:36-48 — «`click` — Select issue», «`title / double-click` — Open issue», «`Enter / e` — Open selected issue», «`Esc` — Clear selection or close»
- studio/src/views/Board/IssueCard.tsx:105-142 — «The click selects (modified: multi-select), the double-click opens, and the title button below is the keyboard path to the modal.»
- studio/src/views/Board/IssueModal.tsx:235-243 — `<Dialog open … title={initial ? "Edit issue" : "New issue"} widthClass="max-w-[42rem]">`, форма `max-h-[80vh]`
- studio/src/views/Board/IssueModal.tsx:175-189 — при незаполненных обязательных аргументах бота сохранение отказывает: «Required bot arguments are missing.»
- studio/src/views/Board/index.tsx:221 — `const modalOpen = creating || editing !== null || helpOpen || settingsOpen;` передаётся в горячие клавиши доски (строка 270)
- studio/src/views/Board/board/useUndoTransitions.ts:63 — `if (modalOpen) return;`
- studio/src/views/Board/issueModal/TicketTab.tsx:63-222 — поля вкладки Ticket: Title, Body, State, Priority, Labels, Assignee, репозиторий, «Did not start», история запусков, PR, поля доски
- studio/src/views/Board/issueModal/LastRunSection.tsx:93-100 — опрос запуска: `? 5000 : false` для статусов running, queued, paused
- studio/src/views/Board/issueModal/LastRunSection.tsx:226-273 — «LastRunSection renders the issue's run history inside the Ticket tab … as a LIST (newest-last, one RunPanel per row)»
- studio/src/api/native.ts:16-77 — интерфейс `NativeIssue` без поля `comments`
- studio/src/api/native.ts:304-312 — `export function commentIssue(id, body)`; вызовов в студии нет (поиск по `studio/src`)
- studio/src/views/PipelineBoard/cardDrawerWidth.ts:7-24 — `DRAWER_WIDTH_DEFAULT = 448`, `DRAWER_WIDTH_MIN = 320`, `DRAWER_WIDTH_MAX = 1400`, ширина ограничена окном
- studio/src/views/Board/board/useDispatcherPoll.ts:125 — `setInterval(() => void tick(), 2000)` — опрос диспетчера доски
- studio/src/components/Runs/conversation/MarkdownText.tsx:2-4 — `react-markdown`, `remark-gfm`, `rehype-highlight`; `rehype-raw` не подключён
- pkg/dispatcher/native/issue.go:121-126 — «Runs is the append-only history of dispatcher-spawned runs that processed this issue, newest-last.»
- pkg/dispatcher/native/issue.go:171-175 — «Comments is the append-only discussion thread on the issue.»
- pkg/dispatcher/native/issue.go:199-219 — `AppendRunRef` общий для обоих хранилищ, «Growth is uncapped by design.»
- pkg/dispatcher/native/issue.go:485-490 — `type Comment struct { ID, Author, Body, CreatedAt }`
- pkg/dispatcher/native/event.go:8-52 — типы событий и запись `Event{Seq, Timestamp, Type, IssueID, Payload}`
- pkg/dispatcher/native/adapter.go:106-117 — `Comment` пишет с автором `"dispatcher"`; вызовов вне тестов нет (поиск по `pkg` и `cmd`)
- pkg/dispatcher/native/boardops/ops.go:163, 448-475 — инструмент `comment_issue`, автор по умолчанию `"bot"`
- pkg/dispatcher/native/boardstore.go:128 — в интерфейсе хранилища из операций с комментариями есть только `AddComment`
- pkg/dispatcher/native/http.go:94-116 — маршруты REST; маршрута чтения событий задачи нет
- pkg/dispatcher/native/http.go:416-419 — `if author == "" { author = "operator" }`
- pkg/dispatcher/native/http.go:429-440 — слэш-команда разбирается, только если хранилище реализует `commentDispatcherSource`; комментарий в коде: «boardmongo doesn't, so cloud just records the comment»
- pkg/server/board_comment.go:38-67 — `resolveBoardComment` возвращает бота, его аргументы и `native.StateReady`
- pkg/dispatcher/native/store_lifecycle.go:468-503 — `AddComment` дописывает комментарий и пишет событие `EvtIssueComment`
- pkg/dispatcher/boardmongo/store.go:1023-1067 — облачный `AddComment`, атомарное дописывание в `issue.comments`
- pkg/dispatcher/boardmongo/store.go:143-146 — индекс событий только `tenant_id` + `event.seq` (`tenant_seq`)
- pkg/dispatcher/native/event.go:16 — `EvtIssueComment EventType = "issue_comment_added"`; вне тестов событие только создаётся двумя хранилищами (`store_lifecycle.go:497`, `boardmongo/store.go:1067`), потребителей нет (поиск по `pkg`)
- карточка native:ebbb47f3-2bf7-4f12-8db7-aceae34fff04, история — комментарии `[lead]` после этапов («План одобрен и запущен.»); комментарий от 2026-11-06 содержит «�» вместо текста

## Внешние источники

- https://www.w3.org/WAI/ARIA/apg/patterns/dialog-modal/, обращение 09-11-2026 — «Windows under a modal dialog are inert.» «That is, users cannot interact with content outside an active dialog window.» «Escape: Closes the dialog.»
- https://github.blog/news-insights/the-library/project-board-side-panel-view/, обращение 09-11-2026 — «Clicking on the title of an issue or pull request card opens a side panel on the right hand side of the screen.»
- https://github.blog/changelog/2023-01-05-github-issues-january-5th-update/, обращение 09-11-2026 — «now you also have the ability to deep link to a specific issue in the project to open it in the item side-panel»
- https://raw.githubusercontent.com/remarkjs/react-markdown/main/readme.md, обращение 09-11-2026 — «Use of `react-markdown` is secure by default.» «`skipHtml` (`boolean`, default: `false`) — ignore HTML in markdown completely»

## Раунд 2

- pkg/server/outcome_spine.go:43-69 — `spineSweepInterval = 60 * time.Second`, `spineSweepLookback = 15 * time.Minute`; «A run already stamped is re-offered on every pass until it leaves the window»
- pkg/server/outcome_spine.go:178-198 — приёмник итога для карточки: `if boardFor := s.cfg.CloudBoardFor; boardFor != nil { … board.SetRunOutcome(…) }`
- pkg/server/outcome_spine.go:255-261 — подписка на `trigger.KindRunFinished`, `trigger.KindRunFailed`, `trigger.KindRunCancelled`
- cmd/iterion/server.go:719 — `CloudBoardFor: cloudBoardFor(st),` — конструктор `cloudBoardFor` строит `boardmongo.Store` (строки 264-270)
- pkg/dispatcher/native/store_lifecycle.go:278-305 — `setRunOutcomeLocked`: запись только при `iss.LastRunID == runID`
- pkg/dispatcher/native/store_issues.go:894-900 — `StateEventPayload(from, to, byMarker, reason)` → `{"from", "to", "reason"?}`
- pkg/dispatcher/native/store_issues.go:389-391 — `Type: EvtIssueUpdated, … Payload: map[string]any{"changed": changed}`
- pkg/dispatcher/tracker/tracker.go:229-275 — причины смены колонки: `watchdog`, `state_rename`, `state_delete`, `unblocked`, `run_finished`, `run_failed`, `unlaunchable`, `launch_refused`, `launch_given_up`
- pkg/server/runs_notes.go:90-103 — «noteAuthorFromContext derives a display author … preferring the email, then the user id, and finally "operator"»
- pkg/dispatcher/native/blockers.go:266-270 — «only cycles are rejected at write time» → `fmt.Errorf("blockers: cycle detected")`
- pkg/server/pipeline_boards.go:88 — `GET /api/v1/native/issues/{id}/dependency-graph`
- pkg/server/openapi_schema.go:463-464 — маршруты графа зависимостей в описании OpenAPI
- studio/src/views/Board/issueModal/TicketTab.tsx:84-101 — поле State `disabled={!!initial /* edits go through transition for the audit log */}`, «Drag the card to move between states.»
- studio/src/views/Board/board/useIssueActions.ts:68-99 — `onSave` шлёт `patchIssue` без `state`; пустые `assignee`/`bot`/`bot_args` уходят как очистка
- studio/src/hooks/useBoardKeyboard.ts:52-53 — `if (modalOpen) return; if (isTypingTarget(e.target)) return;`
- studio/src/views/Board/Column.tsx:104 — колонка доски `w-72` (18rem)
- studio/src/views/PipelineBoard/cardDrawerWidth.ts:12-14 — `DRAWER_WIDTH_STEP = 24`, `DRAWER_WIDTH_STEP_LARGE = 120`
- docs/adr/076-pipeline-hard-blockers-and-waiting-deps.md:63-65 — «`Create` / `Update` reject blocker lists that would create a cycle (including self-ref).»
- docs/adr/071-board-as-pipeline-projection.md:162-163 — «Per-card "awaiting input" badge — denormalized signal, no N+1 run fetch (#161).»
- <store>/dispatcher живой доски владельца (`C:/Users/Shket/.iterion/projects/-C--itterion-test/dispatcher`), 09-11-2026 — 209 задач; 265 комментариев, до 10 на задачу, самый длинный 16 437 символов; авторы: `bugfix/implement` 71, `bugfix/review` 68, `merger` 55, `bugfix/research` 42, `claude` 23, `lead` 2; 182 запуска, до 6 на задачу; 53 задачи с `last_run_id`, из них с `last_run_status` — 0; `events.jsonl` — 2430 строк, 504 КБ: `issue_state_changed` 977, `issue_updated` 350, `issue_last_run_updated` 322, `issue_comment_added` 270, `issue_created` 205

## Раунд 3

- pkg/trigger/event.go:53-68 — `KindRunFinished = "run.finished"`, `KindRunFailed = "run.failed"`, `KindRunCancelled = "run.cancelled"`; «KindRunPaused fires when a run suspends waiting for a human answer (paused_waiting_human) or an operator soft-pause (paused_operator)»
- pkg/trigger/runoutcome.go:28-55 — «RunOutcomeEventID derives the per-episode event ID: the pending interaction when the run is paused on one, else the status — plus the run's updated_at second … a failed_resumable run resumed and failing again … must notify again rather than dedup against the earlier episode»
- pkg/store/run.go:124-126 — `return s == RunStatusPausedWaitingHuman || s == RunStatusPausedOperator`
- pkg/server/outcome_spine.go:89-95 — «At is the run document's UpdatedAt … a late write on the run (the bank's branch push refreshes updated_at minutes after the status) moves it»
- pkg/server/outcome_spine.go:214-224 — `boardOutcomeRecordID` возвращает `run.Source.IssueID`
- pkg/dispatcher/engine_runner.go:455 — `IssueID: spec.Issue.ID,` в источнике запуска локального диспетчера
- studio/src/views/Board/board/useUndoTransitions.ts:56 — `if (!(e.ctrlKey || e.metaKey) || e.key !== "z" || e.shiftKey) return;`
- studio/src/views/Board/issueModal/LastRunSection.tsx:147 — `const runLabel = runID ? runID.slice(0, 12) : "";`
- studio/src/api/native.ts:297-302 — `transitionIssue(id, to)` → `POST /issues/{id}/transition`
- studio/src/views/PipelineBoard/cardDrawerWidth.ts:7 — `DRAWER_WIDTH_KEY = "pipeline-board.card-drawer-width"`

## Раунд 4

- pkg/dispatcher/subbot.go:35-37 — «The ADR-046 route that would have borrowed the studio's is inert — WithRunLauncher has no non-test caller, so `r.launcher` is always nil and ITERION_DISPATCH_VIA_SERVICE can't switch it on.»
- pkg/dispatcher/engine_runner.go:103 — `func WithRunLauncher(l RunLauncher) EngineRunnerOption`
- docs/adr/046-event-driven-runs-trigger-spine.md:165-231 — «Shipped behind a default-off flag; the direct-engine path is unchanged unless opted in.»; «the production cutover (flag-on by default, Service wired into the daemon Manager) is deliberately staged rather than shipped here»
- cmd/iterion/dispatch.go:38 — `"no-server", false, "Run headless — disable the HTTP surface even if server.port is set"`
- pkg/dispatcher/commands.go:454 — `func (c *Dispatcher) finishRun(ctx context.Context, issueID string, err error)`; ветка паузы `errors.Is(err, runtime.ErrRunPaused) || errors.Is(err, runtime.ErrRunPausedOperator)`
- pkg/dispatcher/parked.go:15-26 — «`iterion resume`, the studio run console, answer-from-board — completes the run OUTSIDE the dispatcher … without this sweep the card strands in awaiting_input»
- pkg/runview/trigger_emit.go:10-18 — «emitRunOutcome publishes a run-outcome trigger.Event when a run leaves the engine»
- pkg/runview/service_launch.go:1610 — `s.emitRunOutcome(runID, bodyErr)` внутри `spawnRun` (строка 1283); `Resume` (строка 717) вызывает `spawnRun`
- cmd/iterion/server.go:821 — `NotifiableRuns: notifiableRuns,` в конфигурации облачного сервера
- pkg/server/outcome_spine.go:238-246 — «The sweep additionally needs cfg.NotifiableRuns (the store's terminal-run window scan, wired in cloud mode): without it the spine degrades to the event-only behaviour»
- <store>/runs живого хранилища владельца (`C:/Users/Shket/.iterion/projects/-C--itterion-test/runs`), 09-11-2026 — 183 каталога запусков

## Раунд 5

- pkg/dispatcher/native/store_lifecycle.go:356-360 — `Type: EvtIssueUpdated, … Payload: map[string]any{"launch_failure": f.Hook}`
- pkg/dispatcher/boardmongo/store.go:940 — `s.emit(native.Event{Type: native.EvtIssueUpdated, IssueID: id, Payload: map[string]any{"launch_failure": f.Hook}})`
- pkg/dispatcher/native/issue.go:127-135 — «LaunchFailures records the dispatch attempts that never became a run … capped at MaxLaunchFailures … cleared when a run is finally stamped»
- pkg/dispatcher/native/store_lifecycle.go:160-183 — `Type: EvtIssueLaunchRefused`; `LaunchRefusalPayload`: `{"refused": false}` при снятии, иначе `refused`, `attempts`, `not_before`, `reason`
- pkg/dispatcher/boardmongo/store_lease.go:442 — `s.emit(native.Event{Type: native.EvtIssueLaunchRefused, IssueID: id, Payload: native.LaunchRefusalPayload(stamped)})`
- pkg/dispatcher/native/store_lifecycle.go:408-428 — полезная нагрузка `issue_gave_up`: `gave_up`, `run_id`, `state`, `attempts`, `reason`
- pkg/dispatcher/native/store_issues.go:544 — `Payload: map[string]any{"from": old, "to": toState, "reopened": true}`
- pkg/store/mongo/runs.go:852-874 — «every run currently paused on a human interaction (no time bound — it is still waiting, however old), plus runs that reached a terminal status since `since`»; фильтр: `status = paused_waiting_human` или `status ∈ {finished, failed, failed_resumable, cancelled}` и `updated_at >= since`
- pkg/server/outcome_spine.go:255-261 — подписка приёмника: `trigger.KindRunFinished`, `trigger.KindRunFailed`, `trigger.KindRunCancelled`
- pkg/cli/resume.go:367 — `eng := runtime.New(wf, s, executor, …)`; pkg/cli/resume.go:488 — `err = eng.Resume(ctx, opts.RunID, answers)`
- pkg/dispatcher/parked.go:39 — `parked, err := lister.ListAwaitingInput(c.hostMarker)`
- pkg/dispatcher/retry.go:261 — `func (c *Dispatcher) promoteIfOrphaned(…)`; запись `UpdateRunStatusCoded(… "process orphaned: dispatcher found run … with no live owner", store.FailureProcessOrphaned)`
- pkg/runview/service_lifecycle.go:166 — `func (s *Service) reconcileOrphans(parent context.Context)`; строка 290 — `s.store.UpdateRunStatusCoded(ctx, id, newStatus, ReasonProcessOrphaned, store.FailureProcessOrphaned)`
- pkg/dispatcher/native/store_issues.go:142-151 — «A miss may be a card another process wrote whose watch event was lost (Windows replaces a card by rename; see watcher.go) — ask the disk.»

## Раунд 6

- pkg/eventbus/inproc.go:13-18 — «A consumer that fills its buffer drops events (lossy fan-out) — the publisher must never block … The producer's reconciliation path … is the backstop for a dropped notification.» `const subscriberBufferSize = 256`
- pkg/eventbus/bus.go:9-12 — «events are at-least-once and lossy under back-pressure, runs are exactly-once and locked»
- pkg/runview/trigger_emit.go:14-15 — «never blocks the run goroutine on a slow consumer (the bus fan-out is itself lossy)»
- docs/adr/094-trigger-effect-outbox.md:1-33 — «the lossy-bus doctrine in docs/merge-gate.md ("every consumer needs a reconciliation net")»; «Every other consumer of the lossy bus carries a reconciliation net (gate sweep, usernotify sweep, dispatcher poll).»
- pkg/dispatcher/native/store.go:36 — `mu    sync.Mutex` — единственное упорядочивание записей файлового хранилища задач
- pkg/dispatcher/native/store_issues.go:849 — `store.WriteFileAtomic(p, data, filePerm)` — запись задачи атомарной заменой файла
- pkg/dispatcher/parked.go:63-69 — `case store.RunStatusFinished: … resumed out-of-band and finished … moving awaiting-input card`; `case store.RunStatusFailed: … failed hard`
- pkg/runview/service_launch.go:1283 — `func (s *Service) spawnRun(` — внутри него на выходе прогона вызывается `s.emitRunOutcome(runID, bodyErr)` (строка 1610)
