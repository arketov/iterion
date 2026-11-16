---
title: Источники ТЗ — dispatcher-settings-limits
---

# Источники ТЗ — dispatcher-settings-limits

Утверждения ТЗ о том, что продукт делает сейчас, и где это проверено. Источники самих требований — в [источниках требований](../requirements/sources.md); здесь они не повторяются, кроме случаев, где проверка в коде изменила формулировку.

## Часть 1 — концепция

### Учёт слотов

- Для кандидата сначала проверяется общий лимит, потом лимит колонки с учётом нуля (`>= cap`) — pkg/dispatcher/loop.go:412-422.
- Кандидат без места получает пометку «queued» и обход продолжается: ни общий лимит, ни лимит колонки обход не прерывает — pkg/dispatcher/commands.go:202-213; текст пометки — «queued — waiting for a slot (<колонка> n/m)», когда исчерпан лимит колонки, и «queued — waiting for a slot (running n/m)», когда исчерпан общий, — pkg/dispatcher/queued.go:34-39 («ready N/M» — пример из docs); то же в [dispatcher.md, Quick start](../../../dispatcher.md#quick-start-zero-config) (таблица причин, по которым карточка не стартует, строка `queued`) и в [диаграмме, Guards that refuse](../../../diagrams/flow-board-dispatcher.md#guards-that-refuse) (пункт про `agent.max_concurrent`).
- Колонка взятия записывается при взятии и считается весь запуск: pkg/dispatcher/loop.go:1126 (запись колонки), :1137 (приращение счётчика); освобождение по той же колонке при завершении — pkg/dispatcher/commands.go:461-467.
- Формулировка «общий лимит прерывает обход» из требований (ФТ-5 (б), источники требований, диаграмма) не соответствует коду; ТЗ опирается на код и текущую диаграмму. Следствие «лимит колонки не превышает общий» верно. Как с этим расхождением поступает подсказка формы — вопрос ОВ-1.9 в `open-questions.md`.

### Сохранение и применение

- `PUT /api/v1/dispatcher/config`: тело читается как конфиг; ошибка проверки или сохранения — 400 с текстом, успех — 200 и сохранённый конфиг без секретов — pkg/dispatcher/manager.go:1028-1040.
- Сохранение: проверка и подготовка копии, запись на диск, подмена конфига; работающий диспетчер получает перезагрузку, остановленный — нет (запись на диск и подмена в менеджере остаются); сохранения сериализованы, запуск или остановка посреди сохранения дают ошибку «save again» — pkg/dispatcher/manager.go:333-400.
- Перезагрузка подменяет конфиг атомарно и не отменяет запущенные карточки — pkg/dispatcher/commands.go:226-241.
- Диспетчер на паузе у менеджера остаётся запущенным (пауза только меняет его состояние), поэтому сохранение перезагружает и его — pkg/dispatcher/manager.go:630-642 (пауза), :392-396 (перезагрузка при любом запущенном диспетчере); пока пауза, новые карточки не берутся, а фоновые проверки, повторы и обнаружение зависаний продолжают работать — [диаграмма, Guards that refuse](../../../diagrams/flow-board-dispatcher.md#guards-that-refuse), пункт `paused`.
- Проверка: `max_concurrent >= 1`, `max_concurrent_by_state[state] >= 0`, пустой `tracker.kind` отвергается — pkg/dispatcher/config.go:661, 701-707.
- `GET /api/v1/dispatcher/config`: «конфига ещё нет» — 404, иначе сохранённый вид с замаскированными секретами — pkg/dispatcher/manager.go:990-999; клиент превращает 404 в «конфига нет» — studio/src/api/dispatcher.ts:224-234.
- Хранение «как написано», перезагрузка при сохранении: [dispatcher.md, The saved config](../../../dispatcher.md#the-saved-config).
- Таблица Hot-reload, применение `agent.max_concurrent[_by_state]` и `agent.running_state`: [dispatcher.md, Hot-reload](../../../dispatcher.md#hot-reload).

### Форма

- Форма запрашивает конфиг при открытии; нет конфига — заготовка по умолчанию, форма пересобирается при каждой загрузке; Save вызывает сохранение, затем закрывает панель; ошибки идут в общий баннер; без загруженного конфига форма не отрисована — studio/src/components/Dispatcher/SettingsDrawer.tsx:28-84, 186.
- «Reset to default settings»: форма просит подтверждение «Reset dispatcher settings?» с текстом «Your current settings, including hooks, will be overwritten and the dispatcher restarted», затем запрашивает `POST /api/v1/dispatcher/defaults/apply?replace=1`, после успеха закрывает панель — studio/src/components/Dispatcher/SettingsDrawer.tsx:93-110, studio/src/api/dispatcher.ts:64-68. Сервер при `replace=1` и работающем диспетчере останавливает его (запущенные запуски прерываются с причиной «interrupted» и сохраняются как возобновляемые), затем заменяет весь сохранённый конфиг настройками по умолчанию и запускает диспетчер в любом случае, в том числе остановленный (запуск вызывается безусловно, «уже запущен» не ошибка); при ошибке построения настроек по умолчанию, сохранения или запуска отвечает 400 (501, если настройки по умолчанию не подключены в сборке), причём построение идёт до остановки диспетчера, остановка — до сохранения, запуск — после него: отказ на сохранении оставляет прежний конфиг и уже остановленный диспетчер, отказ на запуске — сохранённые настройки по умолчанию и остановленный диспетчер; форма при отказе показывает ошибку баннером и панель не закрывает и не перезагружает (закрытие стоит после успешного ответа, ошибка идёт в общий баннер); без `replace=1` при существующем конфиге отвечает 409 — pkg/dispatcher/manager.go:1064-1100, :599-626 (остановка); [dispatcher.md, HTTP / WS surface](../../../dispatcher.md#http--ws-surface) (строка `/api/v1/dispatcher/defaults/apply`).
- Панель открывается из видов Board и Dispatcher — studio/src/views/Board/index.tsx:309, studio/src/views/Dispatcher/index.tsx:312.

### Источник подсказок

- Доска native: `GET /api/v1/native/board`, ответ — колонки, поля, виды и время обновления, без карточек — studio/src/api/native.ts:6, 130-135, 387-389; обработчик — pkg/dispatcher/native/http.go:105.
- Колонка с признаком `eligible` — карточки в ней диспетчер может брать; определение — [native tracker](../../../native-tracker.md) (таблица признаков состояния); колонки `ready` и `in_progress` eligible на доске по умолчанию — [диаграмма, The cloud twin](../../../diagrams/flow-board-dispatcher.md#the-cloud-twin) (строка «candidates»).

### Окружение тестов

- В зависимостях студии есть `@testing-library/dom` и `@testing-library/react`, `@testing-library/user-event` нет — studio/package.json:48-49.

## Часть 3 — источник колонок и правила, зависящие от доски

### Загрузка и форма

- Клиент доски: запрос `GET /api/v1/native/board` без параметров, ответ — `states` (имя, подпись, цвет, terminal, eligible), поля, виды, время обновления — studio/src/api/native.ts:130-135, 151-157, 387-389. Клиент не принимает сигнал отмены, а общий запрос студии не ставит срока ожидания — studio/src/api/client.ts:626-656.
- Образец отбрасывания устаревшего ответа — флаг «жив» в загрузке конфига; загрузка запускается на смене `open`; конфиг прошлого открытия остаётся в состоянии панели до прихода нового; форма пересоздаётся счётчиком при каждой загрузке — studio/src/components/Dispatcher/SettingsDrawer.tsx:58-76, 186.
- Ошибки загрузки конфига, сохранения и сброса складываются в один баннер, а признак загрузки конфига прячет баннеры «No dispatcher configured yet» и «Something wrong with these settings?» и включает «loading…»; Save отключён только при отсутствии конфига — SettingsDrawer.tsx:54-56, 127, 137-186.
- Заготовка по умолчанию при 404 конфига имеет `tracker.kind: "native"` — SettingsDrawer.tsx:194-208.
- Селектор вида трекера предлагает `native`, `github`, `forgejo`, `gitlab`; смена вида сохраняет блоки других видов в состоянии формы — SettingsDrawer.tsx:278-302. Утверждение требований (В-8) о том, что селектор gitlab не предлагает, не соответствует коду: вариант есть, форма может сама выставить gitlab.
- Поле `state_mapping` каждого внешнего вида правится посимвольно: ключ переименовывается на каждое нажатие — SettingsDrawer.tsx:825-875 (использование: 737, 765, 793). Тип блока GitHub в клиенте не содержит `project` — studio/src/api/dispatcher.ts:84-93.

### Имена колонок на доске

- Имя колонки сравнивается точно: `StateByName` — `==`; проверка доски отвергает только пустое и точно повторяющееся имя; добавление колонки отвергает только пустое и повторяющееся имя, регистр и пробелы не меняет — pkg/dispatcher/native/board.go:139-145, 246-259, pkg/dispatcher/native/store_board.go:129-142.
- Доска по умолчанию: eligible только `ready` и `in_progress`; terminal — `done` и `blocked`; `review` не eligible — pkg/dispatcher/native/board.go:121-129. Колонка может быть eligible и terminal одновременно — [native tracker, Board](../../../native-tracker.md) (таблица признаков, «A state can be both»).
- Колонки запуска сервера — имена колонок доски с `Eligible`, terminal не исключает — pkg/dispatcher/native/adapter.go:33-49. Возможность назвать колонки запуска есть только у адаптера native — pkg/dispatcher/tracker/tracker.go:293-306 (описание), pkg/dispatcher/native/adapter.go:37 (единственная реализация).
- Слоты считаются по строке состояния карточки точно: `slotsByState[state]` и `MaxConcurrentByState[state]` — pkg/dispatcher/loop.go:412-422.

### Внешние трекеры

- Состояние карточки github, forgejo, gitlab — первый по алфавиту ключ `state_mapping`, чьи метки совпали; совпадения нет — пустое состояние; сравнение ключа точное — pkg/dispatcher/tracker/labels.go:29-44, github.go:597, forgejo.go:318, gitlab.go:240.
- Соответствия по умолчанию нет: пустой `state_mapping` даёт пустую карту — pkg/dispatcher/external.go:21-30.
- Режим доски GitHub Projects (`tracker.github.project`): состояние читается из поля Status, `state_mapping` не используется — pkg/dispatcher/config.go:150-155, [dispatcher.md](../../../dispatcher.md), раздел «Board mode — states from a Projects v2 board» («`state_mapping` is unused»).
- Неизвестный и пустой вид трекера: сервер принимает ровно `native`, `github`, `forgejo`, `gitlab`, пустой отвергает — pkg/dispatcher/config.go:659-695.

### Облачная сборка

- В облаке `/api/v1/native/*` монтируется, когда нет локального хранилища доски native и есть доска по команде; обработчики те же, хранилище — доска активной команды из JWT; без команды хранилища нет и ответ — 404 «board not available» — pkg/server/server_routes.go:405-410, pkg/server/board_cloud_routes.go:22-24, 123-133, pkg/dispatcher/native/http.go:121-134.
- Маршруты `/api/v1/dispatcher/*` монтируются только при подключённом менеджере диспетчера; менеджер подключают команды `studio` и рабочего пространства; в серверной (облачной) сборке, где задаётся доска по команде, его нет — pkg/server/server_routes.go:428-430, pkg/cli/studio.go:453, pkg/cli/workspace_studio.go:239, cmd/iterion/server.go:820 (в файле нет обращений к менеджеру диспетчера).
- Признак `dispatcher_enabled` равен «менеджер подключён» — pkg/server/server_info.go:183. Вид Board показывает панель управления диспетчером, из которой открывается форма, только при нём; вид Dispatcher без снимка диспетчера пишет «Dispatcher not available»; маршрут `/dispatcher` существует только при нём — studio/src/views/Board/index.tsx:75-83, 306-308, studio/src/views/Dispatcher/index.tsx:276-285, studio/src/App.tsx:903.

### Предупреждение о completed_state

- Серверная проверка: возвращается, если действующее `completed_state` пусто или равно действующему `running_state`; трекер должен уметь назвать колонки запуска; ошибка чтения колонок — только отладочная запись; совпадение с колонкой запуска — предупреждение в журнале, не отказ — pkg/dispatcher/dispatcher.go:488-512. Вызывается при старте и при перезагрузке конфига — pkg/dispatcher/dispatcher.go:258, 472.
- Конфиг, который видит проверка, уже с подстановкой умолчаний: пусто — `in_progress` и `review`, `none` — пустая строка, остальное как есть, без обрезки пробелов и смены регистра; подстановка идёт в копии, а сохраняется конфиг «как написано» — pkg/dispatcher/config.go:498-508, 530-541, 577-588, pkg/dispatcher/manager.go:420-432.
- Защита от повторного запуска и удержание карточки, которую вернул сам диспетчер, передача другому боту, непокрытие внешних трекеров — [dispatcher.md, `completed_state` and eligible columns](../../../dispatcher.md#completed_state-and-eligible-columns). Текст серверного предупреждения называет оба факта: повторный запуск без защиты и удержание карточки до перемещения оператором — pkg/dispatcher/dispatcher.go:509. Формулировка ФТ-8 «будет заново запущен» — упрощение этого смысла (ОВ-3.1 в `open-questions.md`).
