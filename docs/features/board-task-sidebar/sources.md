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
- Форма 5xx без текста ошибки; `error_code` и `request_id` сохраняются — `docs/agents/engine/http-failures.md`.
- Прецедент 503 с кодом и без текста ошибки — `bot_tree_busy`, `docs/authoring-lock.md`.
- Класс by-id: чтение — роль наблюдателя, изменение — роль участника, невидимая и несуществующая задача отвечают одинаковым 404 — `docs/adr/141-board-issues-join-the-by-id-class.md`.
- Отказ записи хранилища — запись с неизвестным исходом, узел не повторяется вслепую — `docs/adr/151-board-actions-behind-the-action-seam.md`.
- `iterion issue import` идемпотентен — `docs/cli-reference.md`, раздел `iterion issue`.
- Опубликованное описание не включает поддерево `/api/v1/native`, кроме литерально зарегистрированных маршрутов — `docs/cloud-rest-api.md` (вводная часть) и `docs/cloud-rest-api-generated.md`, раздел «Scope».
- Значение `0`, `0s` или `off` у `ITERION_NATIVE_LOCK_WAIT` — ожидание без предела — `docs/dispatcher.md`, абзац «The write lock (native board, `ITERION_NATIVE_LOCK_WAIT`)».
- Раздел «Task panel», таблица «Where it shows» итога запуска, раздел «Custom fields» и таблица REST описывают панель, итог запуска и запись полей доски — `docs/native-tracker.md`; слияние `fields` по ключу, удаление ключа значением `null` и проверка слитого набора описаны в разделе «Custom fields».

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
- Поля тела комментария `author`, `body`, `bot`, `bot_args`, `transition_to` — `pkg/dispatcher/native/http.go:394-400`.
- Автор по умолчанию `operator`; порядок «комментарий, отметка бота и аргументов, перевод в колонку»; ответ — задача целиком со статусом 200 — `pkg/dispatcher/native/http.go:416-503`.
- Слэш-команду разбирает только файловое хранилище, облачное хранилище комментарий только записывает — `pkg/dispatcher/native/http.go:52-58`, `pkg/dispatcher/native/http.go:429-444`, `pkg/server/board_comment.go:19-67`.
- Пустой текст комментария отвергается в обоих хранилищах — `pkg/dispatcher/native/store_lifecycle.go:477-479`, `pkg/dispatcher/boardmongo/store.go:1024-1026`.
- Форма комментария; пустой `author` опускается — `pkg/dispatcher/native/issue.go:485-490`.
- Форма события журнала; `issue_id` и `payload` необязательные — `pkg/dispatcher/native/event.go:44-51`; виды событий — `pkg/dispatcher/native/event.go:8-42`.
- Данные событий: `issue_last_run_updated` несёт `run_id` и `workdir`, `issue_updated` — `changed` с именами полей, признак ожидания ввода, имя упавшего хука, итог запуска, снятые метки — `pkg/dispatcher/native/store_lifecycle.go:258-260`, `pkg/dispatcher/native/store_lifecycle.go:300-302`, `pkg/dispatcher/native/store_lifecycle.go:334-336`, `pkg/dispatcher/native/store_lifecycle.go:357-359`, `pkg/dispatcher/native/store_issues.go:390-392`, `pkg/dispatcher/native/store_issues.go:1007`.
- Чтение журнала пропускает неразборные строки; отсутствующий файл журнала — не ошибка — `pkg/dispatcher/native/store_events.go:14-40`.
- Облачное чтение журнала сортирует по `event.seq` — `pkg/dispatcher/boardmongo/store.go:1152-1170`.
- Сегодня маршрута чтения событий задачи в REST доски нет — `pkg/dispatcher/native/http.go` (регистрация маршрутов), `pkg/server/server_routes.go:395-405`.
- Префикс id: не найден — 404 «issue not found», неоднозначный — 400 — `pkg/dispatcher/native/http.go:259-278`.
- Соответствие ошибок статусам: не найдено — 404, переход отвергнут и конфликт захвата — 409, прочее — 400 — `pkg/dispatcher/native/http.go:910-920`.
- Форма ответа об ошибке: 4xx — `{"error": …}`, 5xx — без текста с `error_code`, `request_id`, `trace_id`; `retryable` отдаётся только для структурированных ошибок — `internal/httpx/httpx.go:50-86`.
- Прецедент `bot_tree_busy`: 503 с кодом, текст ошибки только в журнале — `pkg/server/bot_tree_lock.go:394-406`.
- Автор заметок запуска по личности: email, затем id пользователя, затем `operator` — `pkg/server/runs_notes.go:90-103`.
- Ступень записи доски инертна на чтении; отказ по роли `member_role_required` — `pkg/server/board_cloud_routes.go:28-115`, `pkg/server/launch_gate.go:742-772`.
- Локальное монтирование маршрутов доски — только с проверкой входа; облачное — через ступень записи — `pkg/server/server_routes.go:401`, `pkg/server/board_cloud_routes.go:24`.
- Встроенный HTTP `iterion dispatch` монтирует маршруты доски и диспетчера без остального сервера студии — `pkg/cli/dispatch.go:204`.
- `dependency-graph` зарегистрирован литерально и описан в спецификации — `pkg/server/pipeline_boards.go:88`, `pkg/server/openapi_schema.go:481`.
- Спецификация не каталогизирует поддерево `/api/v1/native` — `pkg/server/openapi.go:156`.
- Обработчики pipeline-board отображают ошибки записи в статусы сами — `pkg/server/pipeline_boards_tasks.go:352-384`; массовые маршруты отвечают списками с `skipped_why` — `pkg/server/pipeline_board_deps.go:165-180`.
- Из маршрутов диспетчера карточку пишет `DELETE /api/v1/dispatcher/retries/{id}` и отображает ошибки в 404, 409, 502, 503; остальные обработчики карточку не пишут — `pkg/dispatcher/retry_actions.go:230-290`, `pkg/dispatcher/http.go:56-100`.
- Отказ записи инструмента помечается записью с неизвестным исходом — `pkg/dispatcher/native/boardops/write_outcome.go:1-90`.
- Код выхода CLI 1 для любого отказа команды, 2 — ошибка ввода; с `--json` — `{"error": …}` — `cmd/iterion/main.go:127-165`.
- У маршрута комментариев нет собственного предела размера тела; в пакете нет ограничителя тела — `pkg/dispatcher/native/http.go:402-415`.
- Карточные маршруты forge монтируются только при подключённой облачной доске и хранилищах forge; локальный файловый магазин они не пишут — `pkg/server/board_forge.go:104-121`, подключение облачной доски — `cmd/iterion/server.go:727` и `cmd/iterion/server.go:266-272` (хранилище Mongo).
- Неблокирующие шаги, сбой которых маршрут только пишет в журнал: отметка отказа диспетчера при снятии из очереди повторов, ответ остаётся 200 — `pkg/dispatcher/retry_actions.go:226-250`; снятие отметки отказа при закрытии карточки — `pkg/server/pipeline_board_actions.go:480-483`; закрепление умирающего запуска при сбросе — `pkg/server/pipeline_board_actions.go:324-329`.
- Блокирующие шаги сброса (снятие указателя последнего запуска, возврат в Ready) отдают ошибку клиенту, сбой шага задачи в массовых маршрутах сегодня идёт в `skipped_why` (по контракту занятость на нём — 503) — `pkg/server/pipeline_board_actions.go:337-358`, `pkg/server/pipeline_board_deps.go:186-330`.
- Карточка не имеет роли виджета: клик выделяет, двойной клик открывает, кнопка-название открывает, модифицированный клик передаётся выделению, собственные кнопки карточки (метки, значок запуска) останавливают всплытие — `studio/src/views/Board/IssueCard.tsx:107-142`, `:176-179`, `:246-248`.
- Клик по пустому месту доски снимает выделение; клик по карточке обрабатывает сама карточка — `studio/src/views/Board/board/BoardColumnsArea.tsx:146-153`.
- Горячие клавиши доски: обработчик на `window`, пропускает INPUT, TEXTAREA, SELECT и contentEditable (кнопки и ссылки не пропускает), при открытом модальном окне не действует; `Esc` снимает выделение, `Delete`/`Backspace` удаляет якорную карточку — `studio/src/hooks/useBoardKeyboard.ts:36-131`, `studio/src/lib/keyboard.ts:5-11`. `Esc` без выделения сегодня ничего не делает; закрытие панели без выделения вводит ТЗ (экран доски, раздел «Горячие клавиши»).
- Обработчик `?focus=` заменяет адрес на голый `/board` — `studio/src/views/Board/index.tsx:193-200`; признак модальности включает окно правки — `studio/src/views/Board/index.tsx:221`; `Enter` и `e` открывают окно — `studio/src/views/Board/index.tsx:275-278`; кнопка «Refresh» доски — `studio/src/views/Board/index.tsx:291`.
- Отмена перехода не действует при открытом модальном окне и в полях ввода — `studio/src/views/Board/board/useUndoTransitions.ts:56-70`.
- Строки справки по клавишам — `studio/src/views/Board/BoardKeyboardHelp.tsx:36-48`.
- Сообщение (toast) бывает видов `success`, `error`, `info`, `warning` — `studio/src/store/ui.ts:26`.
- Сохранение окна — `PATCH` с указателями (отсутствующее поле — «без изменений»), поля доски сливаются, значение `null` ключа удаляет его — `studio/src/views/Board/board/useIssueActions.ts:68-99`, `pkg/dispatcher/native/http.go:240-253`, `pkg/dispatcher/native/store_issues.go:272-273`, `pkg/dispatcher/native/store_issues.go:339-354`.
- Удаление с подтверждением «Delete this issue?» и закрытием окна — `studio/src/views/Board/board/useIssueActions.ts:101-128`.
- «Let's go» показывается для колонок до очереди диспетчера (`inbox`, `backlog`), окно закрывается перед вызовом, сообщения «Dispatched 1 issue» и «Staged 1 issue» — `studio/src/views/Board/board/boardSort.ts:8-10`, `studio/src/views/Board/board/IssueModalHost.tsx:53-61`, `studio/src/views/Board/index.tsx:395-401`; баннер «Approve & triage» стоит над вкладками окна — `studio/src/views/Board/IssueModal.tsx:245-250`.
- Получение задачи принимает полный id, голый uuid и однозначный префикс; не найдена — 404 «issue not found», неоднозначный префикс — 400 — `pkg/dispatcher/native/http.go:259-295`.
- Опрос запуска в окне: пока статус `running`, `queued` или пауза — раз в 5 с, конечный запрашивается один раз; `failed_resumable` не опрашивается; запись запуска без записи в хранилище — «did not start or was deleted»; рабочая папка — только локально; дочерние запуски запрашиваются по раскрытию — `studio/src/views/Board/issueModal/LastRunSection.tsx:28-65`, `:85-104`, `:146-166`, `:203`; конечные статусы запуска, включая `failed_resumable` — `pkg/store/run.go:106-118`.
- Образец панели `/pipelines`: фокус возвращается на открывший элемент; разделитель ширины со стрелками, `Shift`, `Home`/`End` и сбросом двойным кликом; презентация «страница» — область (`role="region"`), не диалог — `studio/src/views/PipelineBoard/PipelineCardDetails.tsx:744-754`, `:828-843`, `:874-895`.
- Выбор «No repository» у несвязанной задачи ничего не отправляет: снятия связи нет — `studio/src/views/Board/IssueModal.tsx:204-209`.
- Обработка 401 общая для всех вызовов студии — `studio/src/api/client.ts:27-35`, `:441`, `:613-636`.
- Тексты отказа записи «Could not save: the server rejected the request (HTTP <status>).» (4xx без текста и 409 без текста) и «The board storage is busy. The comment may have been saved — check the feed before sending again.» (503 при отправке комментария) вводит ТЗ; существующего контракта у них нет. Основание второго — комментарий пишется первым шагом и остаётся при отказе на следующем — [контракт комментариев](contracts/comments-api.md), раздел «Многошаговость, повторы, правило клиента».
- Запись задачи частичная: указатель `nil` — «не менять»; метки, блокеры и аргументы бота заменяются целиком; `fields` сливаются по ключу, `null` удаляет ключ; слитый набор целиком проверяется схемой доски; обязательное поле без значения даёт `required field "<name>" missing`, ключ, которого нет в схеме, — `unknown field "<name>"` (`null` удаляет ключ до проверки, поэтому такой ключ снимает только запись с `null`; запись, дающая недостающее значение обязательного поля, проходит) — `pkg/dispatcher/native/store_issues.go:339-355`, `pkg/dispatcher/native/board.go:292-313` (ValidateFieldValues); название сервером не проверяется (пустое название в окне до фичи отвергал только клиент — обязательное поле формы; название и описание обрезались по краям) — `pkg/dispatcher/native/store_issues.go:262-420`, `pkg/dispatcher/native/board.go:294-313`, `pkg/dispatcher/native/http.go:240-253`. То же в облаке — `pkg/dispatcher/boardmongo/store.go:1262-1345` (слияние `fields` и проверка слитого набора — `:1313-1329`), `:495-505`.
- Блокеры: отвергается только цикл (`blockers: cycle detected`), отсутствующий id допустим, дубликаты и пустые значения убираются — `pkg/dispatcher/native/blockers.go:51-69`, `:227-272`.
- Поля задачи `parent_id`, `claim`, `state_at`, `gave_up`, `runs`, `launch_failures` и их смысл — `pkg/dispatcher/native/issue.go:24-175`; отметка `gave_up` актуальна, пока колонка задачи равна её `state` и либо она сделана до запуска (`launch`), либо её `run_id` совпадает с последним запуском — `pkg/dispatcher/native/issue.go:323-333`.
- `state_at` — значение типа времени, при JSON-кодировании `omitempty` его не опускает, нулевое значение приходит как год 1 — `pkg/dispatcher/native/issue.go:152` (поведение `encoding/json` для структур; проверить тестом при реализации).
- Запись запуска несёт `status`, `error`, `failure_code`, `finished_at` — `pkg/store/run.go:1367-1383`.
- Итог запуска показывает общий компонент вместе с подсказкой по коду — `studio/src/components/shared/LastRunOutcome.tsx`.
- Окно до фичи: поля шли одним «Save», бот — второй вкладкой; «Required bot arguments are missing.»; очистка бота и исполнителя через `""` и `{}`; дата уходила с дописанным «Z»; поле репозитория только в облаке, для привязанной с номером или ссылкой — чтение, пункт «(disconnected)», «No repository» не отвязывает; подсказка исполнителей — исполнители доски плюс включённые боты каталога, кроме файловых — `studio/src/views/Board/IssueModal.tsx:47-232`, `studio/src/views/Board/board/useIssueActions.ts:68-99`, `studio/src/views/Board/issueModal/TicketTab.tsx`, `studio/src/views/Board/issueModal/BotTab.tsx`, `studio/src/views/Board/issueModal/RepositoryField.tsx`.
- Ввод меток фиксирует метку по `Enter`, запятой и уходу фокуса, удаляет по `Backspace` в пустом вводе — `studio/src/components/ui/TagInput.tsx:69-115`.
- Предпросмотр описания показывает сырой текст: отрисовщика Markdown в студии нет — `studio/src/components/ui/MarkdownPreview.tsx`.
- Блок запросов на слияние окна до фичи (тексты, слияние, форма открытия, CI по первому раскрытию) — `studio/src/views/Board/issueModal/PullRequestsSection.tsx`.
- Карточные маршруты форджа отдают отказы форджа как 502 с текстом — `pkg/server/board_forge.go`.
- Список задач доски периодически не перечитывается: опрос раз в 2 с — это состояние диспетчера; список перечитывается лишь при смене набора выполняющихся и повторяющихся запусков (локально) и по «Refresh» — `studio/src/views/Board/board/useDispatcherPoll.ts:125`, `:91-101`.
- Переход при перетаскивании: оптимистичное обновление карточки, откат при отказе, запись в историю отмены — `studio/src/views/Board/board/useBoardDragDrop.ts:31-76`, `studio/src/views/Board/board/useUndoTransitions.ts`.
- Значение поля доски типа `date` сервер принимает только как строку RFC 3339; тип `number` — только число — `pkg/dispatcher/native/board.go:315-361`.
