---
title: Источники ТЗ — dispatcher-settings-limits
---

# Источники ТЗ — dispatcher-settings-limits

Утверждения ТЗ о том, что продукт делает сейчас, и где это проверено. Источники самих требований — в [источниках требований](../requirements/sources.md); здесь они не повторяются, кроме случаев, где проверка в коде изменила формулировку.

## Часть 1 — концепция

### Учёт слотов

- Для кандидата сначала проверяется общий лимит, потом лимит колонки с учётом нуля (`>= cap`) — pkg/dispatcher/loop.go:412-422.
- Кандидат без места не стартует и обход продолжается; пометку `queued` получает карточка с ботом, у остальных остаётся `no_assignee`, `no_bot` или прежний отказ (граница — «Часть 6», pkg/dispatcher/queued.go:9-30): ни общий лимит, ни лимит колонки обход не прерывает — pkg/dispatcher/commands.go:202-213; текст пометки — «queued — waiting for a slot (<колонка> n/m)», когда исчерпан лимит колонки, и «queued — waiting for a slot (running n/m)», когда исчерпан общий, — pkg/dispatcher/queued.go:34-39 («ready N/M» — пример из docs); то же в [dispatcher.md, Quick start](../../../dispatcher.md#quick-start-zero-config) (таблица причин, по которым карточка не стартует, строка `queued`) и в [диаграмме, Guards that refuse](../../../diagrams/flow-board-dispatcher.md#guards-that-refuse) (пункт про `agent.max_concurrent`).
- Колонка взятия записывается при взятии и считается весь запуск: pkg/dispatcher/loop.go:1137 (запись колонки), :1148 (приращение счётчика); освобождение по той же колонке при завершении — pkg/dispatcher/commands.go:461-467.
- Формулировка «общий лимит прерывает обход» из требований (ФТ-5 (б), источники требований, диаграмма) не соответствует коду; ТЗ опирается на код и текущую диаграмму. Следствие «лимит колонки не превышает общий» верно. Как с этим расхождением поступает подсказка формы — вопрос ОВ-1.9 в `open-questions.md`.

### Сохранение и применение

- `PUT /api/v1/dispatcher/config`: тело читается как конфиг; ошибка проверки или сохранения — 400 с текстом, успех — 200 и сохранённый конфиг без секретов — pkg/dispatcher/manager.go:1028-1040.
- Сохранение: проверка и подготовка копии, запись на диск, подмена конфига; работающий диспетчер получает перезагрузку, остановленный — нет (запись на диск и подмена в менеджере остаются); сохранения сериализованы, запуск или остановка посреди сохранения дают ошибку «save again» — pkg/dispatcher/manager.go:333-400.
- Перезагрузка подменяет конфиг атомарно и не отменяет запущенные карточки — pkg/dispatcher/commands.go:226-241.
- Диспетчер на паузе у менеджера остаётся запущенным (пауза только меняет его состояние), поэтому сохранение перезагружает и его — pkg/dispatcher/manager.go:630-642 (пауза), :392-396 (перезагрузка при любом запущенном диспетчере); пока пауза, новые карточки не берутся, а фоновые проверки, повторы и обнаружение зависаний продолжают работать — [диаграмма, Guards that refuse](../../../diagrams/flow-board-dispatcher.md#guards-that-refuse), пункт `paused`.
- Проверка после подстановки умолчаний (сначала умолчания, потом проверка — config.go:498-512): `max_concurrent >= 1`, `max_concurrent_by_state[state] >= 0`, пустой `tracker.kind` отвергается — pkg/dispatcher/config.go:661, 701-707.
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

## Часть 2 — модель состояния формы и сборка конфига

### Форма: рабочий конфиг и редакторы

- Рабочий конфиг — состояние панели; пишут в него загрузка (заменяет целиком и увеличивает ключ, по которому форма пересоздаётся) и обработчик поля (заменяет одно поле верхнего уровня копией); Save отправляет рабочий конфиг как есть, затем закрывает панель; ошибка идёт в баннер, форма не пересоздаётся — studio/src/components/Dispatcher/SettingsDrawer.tsx:29-84, 186, 219-223.
- Рабочий конфиг не очищается при закрытии панели, а ключ пересоздания растёт только после загрузки: при повторном открытии до ответа загрузки показана форма прошлого сеанса, и после ответа она пересоздаётся из загруженного, поэтому правки, сделанные за это время, теряются — вывод из чтения SettingsDrawer.tsx:58-67, 186; по запуску не проверялся.
- Существующие поля `agent` пишутся копией текущего `agent` с заменой одного ключа; пустое числовое поле превращается в `0` — SettingsDrawer.tsx:342-365 (для «Max concurrent dispatches» `0` проходит: сервер сначала подставляет умолчание 4, config.go:498-512, 521-523, и только потом проверяет `>= 1`, config.go:701-703; 400 даёт лишь отрицательное значение; поле не меняется).
- Заготовка по умолчанию: `agent` с `max_concurrent` и `max_retry_backoff_ms`, без новых ключей — SettingsDrawer.tsx:194-208.
- Образец списка: строки лежат в локальном состоянии, строятся из значения при построении, после каждого события объект пересобирается из полных строк; повтор имени — побеждает последняя строка; пустое имя не пишется; пустой объект остаётся пустым объектом, а не убирается (таблица лимитов, в отличие от образца, убирает ключ — ФТ-1) — SettingsDrawer.tsx:505-571 («Per-assignee bots», метка «duplicate name»), 573-622 (`bots.paths`).
- Существующий тест сохранения без правок: конфиг `agent` с `max_concurrent`, `max_attempts: -1`, `running_state: "none"`, сравнение без перезаписи — SettingsDrawer.test.tsx:43-54, 72-76. Сравнение `toEqual` игнорирует свойства со значением «не определено» и не отличает их от отсутствия ключа: https://vitest.dev/api/expect.html#toequal.
- Типы ключей `agent` на стороне студии — studio/src/api/dispatcher.ts:129-141; сохранение — `PUT /config` с телом из рабочего конфига, studio/src/api/dispatcher.ts:236-238; клиент превращает 404 при чтении в «конфига нет» — там же :224-234.

### Сервер: что форма получает и что отправляет

- Сохранённый файл читается в типизированную структуру «как написано» — без раскрытия переменных окружения, без значений по умолчанию, без проверки; ответ `GET /config` — эта структура, записанная в JSON заново, с замаской токенов: нулевые числа и пустые строки (теги `omitempty`) в ответ не попадают, неизвестные ключи при чтении отбрасываются, запись карты с нулём остаётся — pkg/dispatcher/manager.go:806-817 (чтение), :990-1000 (ответ), :1008-1026 (маска), pkg/dispatcher/config.go:219-283 (теги ключей `agent`).
- Запись на диск — та же структура через `json.MarshalIndent`, поэтому нулевые значения и неизвестные ключи в файле не остаются — pkg/dispatcher/manager.go:923-937.
- `PUT /config`: тело читается в структуру с ограничением 1 МиБ; ошибка разбора и ошибка проверки — 400 с текстом — pkg/dispatcher/manager.go:1028-1041.
- Проверка в этой части конфига (после подстановки умолчаний: `0` и отсутствие `max_concurrent` дают 4, поэтому 400 только при отрицательном): `max_concurrent >= 1`, `max_concurrent_by_state[имя] >= 0`; `max_attempts` и ключи состояний не проверяются — pkg/dispatcher/config.go:701-708. Пустое состояние берёт умолчание (`in_progress`, `review`, `done`, `blocked`), строка `none` превращается в пустое (выключено), `max_attempts` `0` — в 10, отрицательное — в «без предела» — pkg/dispatcher/config.go:350-396, 538-549, 573-584.
- Числа `agent` — целые структуры сервера (`int`); сборки сервера — amd64 и arm64, то есть 64-битные — pkg/dispatcher/config.go:219-235, Taskfile.yml:1226, 1238.
- Маска токена и перенос `***` в хранимый токен — pkg/dispatcher/manager.go:840-878; [dispatcher.md, The saved config](../../../dispatcher.md#the-saved-config).
- Сохранение перезагружает работающий диспетчер, остановленному только записывает; маршрутизация пересобирается, только если изменились `workflow`, `assignee_workflows` или `bots.paths` — pkg/dispatcher/manager.go:333-407; подмена конфига целиком — pkg/dispatcher/commands.go:226-241.
- Что и когда читает работающий диспетчер: лимиты — при каждом решении о слоте (pkg/dispatcher/loop.go:412-423); `running_state` — при отборе кандидатов и взятии (loop.go:391, 550, 610); остальное — одним снимком конфига на момент завершения запуска: целевое состояние, `completed_state`, `failed_state` и порог попыток (pkg/dispatcher/commands.go:556-564, 631, 694-741, 791-798). Попытки считаются по уже сделанным (`r.Attempt+1` против порога), поэтому новое значение действует на накопленный счёт карточки — commands.go:791-798.
- Таблица Hot-reload в документации называет `agent.max_concurrent[_by_state]` и `agent.running_state`, но строк для `max_attempts`, `completed_state` и `failed_state` в ней нет — [dispatcher.md, Hot-reload](../../../dispatcher.md#hot-reload); полный состав таблицы — «Часть 6», «Что говорят общие документы сейчас». Эти три ключа читаются из того же снимка по коду выше. Правку таблицы документации оформляет ОВ-1.2 / ОВ-1.8.
- Имена колонок доски: непустые и уникальные, других ограничений нет — pkg/dispatcher/native/board.go:246-258. Лимит ищется по точному имени состояния карточки (`slotsByState[state]`), поэтому имя с пробелами по краям колонку не находит — pkg/dispatcher/loop.go:412-423.

### Язык и браузер

- Запись целого числа меньше 10^21 в JSON даёт цифры без порядка; 9 007 199 254 740 991 (2^53 − 1) — наибольшее целое, которое хранится точно; …993 округляется до …992 — проверено запуском Node; спецификация: https://tc39.es/ecma262/#sec-numeric-types-number-tostring.
- Присваивание `obj["__proto__"] = число` у обычного объекта молча ничего не записывает (ключа в объекте нет, в JSON он не попадает), тогда как разбор JSON с ключом `__proto__` создаёт обычное собственное свойство — проверено запуском Node; описание: https://developer.mozilla.org/en-US/docs/Web/JavaScript/Reference/Global_Objects/Object/proto.
- Числовое поле ввода отдаёт пустую строку вместо записи, не являющейся «допустимым числом с плавающей точкой»; запись `1e2`, `1.5`, `007`, `-1` — допустимые, остаются как набраны; `+5`, `1.` и записи с пробелами — нет: https://html.spec.whatwg.org/multipage/input.html#number-state-(type=number) (алгоритм очистки значения) и https://html.spec.whatwg.org/multipage/common-microsyntaxes.html#floating-point-numbers (допустимое число с плавающей точкой). Поведение тестовой среды (jsdom) для этих записей проверяет часть 5.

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

## Часть 4 — секция: состав, компоненты, тексты, доступность

### Форма сегодня

- Секция «Concurrency & retry» содержит два поля: «Max concurrent dispatches» (число, `min=1`, подсказки нет) и «Max retry backoff (ms)» (`min=1000`, подсказка «Exponential cap. Default 300000 (5min)») — studio/src/components/Dispatcher/SettingsDrawer.tsx:342-365.
- Секция «Stall detection» — отдельная секция формы, последняя; поле подписано «Timeout (ms)» (`min=-1`), подсказка «If a run is silent for this long, the dispatcher cancels and retries it. 0 (or any negative value) disables stall detection; the default is 600 000 ms.» — SettingsDrawer.tsx:425-438. В требованиях это поле названо «Stall timeout»; так же, «Stall timeout», называется значение в сводке вида Dispatcher — studio/src/views/Dispatcher/index.tsx:469.
- Общее поле формы оборачивает подпись, контрол и подсказку в один элемент подписи; подсказка — только строка, идентификатора у неё нет — SettingsDrawer.tsx:699-715. Вывод из разметки: подсказка входит в доступное имя контрола, второй контрол внутри такой подписи невозможен; по запуску не проверялся. Подпись общего лимита и других полей в тестах формы по подписи не ищется (поля находятся по `aria-label`, значению и роли) — SettingsDrawer.test.tsx:41-158; в браузерных тестах студии подписей полей этой секции нет — studio/e2e/specs/dispatcher.spec.ts.
- Образец редактора строк: имя поля «Assignee name for row N», метка «duplicate name» (дубль считается среди всех строк), кнопка удаления «Remove <имя>» или «Remove row» при пустом имени, кнопка «+ Add assignee bot» — SettingsDrawer.tsx:510-571; «Bot folder N» — там же :603.
- Предупреждение таблицы переменных — элемент с ролью `alert`; существующий тест ждёт ровно один `alert` при имени-шаблоне и ни одного при допустимом имени — SettingsDrawer.tsx:985-989, SettingsDrawer.test.tsx:110-135. Новые сообщения строк этой роли не используют (ОВ-4.1), поэтому тесты не конфликтуют.
- Флажки формы — подписанный `Checkbox` (Routing, `hooks`); в наборе компонентов студии переключателя нет (в списке экспортов `Checkbox` есть, компонента-переключателя нет) — SettingsDrawer.tsx:250-267, 1020-1023, studio/src/components/ui/index.ts:16-17. `Checkbox` с подписью рендерит подпись и поле; `aria-label` у него переопределяет имя из подписи — studio/src/components/ui/Checkbox.tsx.
- Поле ввода: признак ошибки задаёт `aria-invalid` — studio/src/components/ui/Input.tsx. Кнопка-значок: `label` становится `aria-label` и подсказкой при наведении — studio/src/components/ui/IconButton.tsx.
- Список выбора студии (`Combobox`): кнопка-триггер, поле поиска во всплывающем окне; набранный текст фиксируется по Enter или выбором строки «Use …» — studio/src/components/ui/Combobox.tsx:130-135, 157, 190-208, 301.
- Нативный список подсказок (`datalist`) в студии уже есть в четырёх местах — studio/src/views/Board/Labels.tsx:410-420, studio/src/components/Runs/launchView/FallbackSection.tsx:81-91, studio/src/components/Runs/RewindDialog.tsx:131-135, studio/src/views/Bots/BotBuilder/ModelSkillsCard.tsx:103-107.
- Панель настроек построена на диалоге Radix: ловушка фокуса, закрытие по Esc — studio/src/components/ui/Drawer.tsx:6-8, 28-35.

### Что утверждают тексты

- Молчащая команда шлёт `tool_heartbeat` раз в минуту; `stall.timeout_ms` короче примерно двух минут всё равно останавливает тихую команду; нуль и отрицательное значение отключают детектор, умолчание 600 000 мс — [dispatcher.md, Polling tick](../../../dispatcher.md#polling-tick) (п. 1), [environment-variables.md, Run alerts](../../../environment-variables.md).
- Остановка по зависанию — внутренняя остановка запуска (прерывание, а не отмена оператором), после которой работает обычный путь повтора с учётом попыток: pkg/dispatcher/loop.go:251-257 (остановка), pkg/dispatcher/commands.go:739-745 (повтор и проверка исчерпания), :791-798 (счёт `r.Attempt+1` против порога). Поэтому перезапуск по зависанию расходует попытку (ФТ-11).
- Попытки считаются на карточку; при исчерпании карточка уходит в `failed_state`; при пустом (отключённом) `failed_state` проверка исчерпания ложна и повторы продолжаются; отрицательный `max_attempts` — «без предела» — pkg/dispatcher/commands.go:778-798, pkg/dispatcher/config.go:542-549, [ADR 015](../../../adr/015-dispatcher-retry-attempt-cap.md) («Decision»).
- Умолчания и `none`: пустое состояние берёт `in_progress`, `review`, `blocked`, `none` превращается в пустое («выключено»); `max_attempts` 0 — 10 (`DefaultMaxAttempts`) — pkg/dispatcher/config.go:389, 538-549.
- Слоты: общий лимит проверяется первым, затем лимит колонки; слот записывается по колонке взятия — pkg/dispatcher/loop.go:412-422, :1148; обход продолжается при нехватке места — [диаграмма, Guards that refuse](../../../diagrams/flow-board-dispatcher.md#guards-that-refuse) (пункт `agent.max_concurrent`), `sources.md`, «Часть 1», «Учёт слотов».
- Защита `completed_state` от повторного запуска и перемещение «в другую колонку и обратно» — [dispatcher.md, `completed_state` and eligible columns](../../../dispatcher.md#completed_state-and-eligible-columns); проверка по коду — «Часть 3», «Предупреждение о completed_state».

### Доступность

- Критерии WCAG 2.2: SC 1.4.1 (не только цвет), SC 3.3.1 (ошибка названа текстом), SC 3.3.2 (подписи и инструкции) — [источники требований](../requirements/sources.md); SC 2.5.3 (метка в имени): https://www.w3.org/WAI/WCAG22/Understanding/label-in-name.html; SC 4.1.3 (сообщения о состоянии): https://www.w3.org/WAI/WCAG22/Understanding/status-messages.html.
- Поле ввода со списком (`input` с атрибутом `list`) — стандартный элемент HTML: https://html.spec.whatwg.org/multipage/input.html#the-list-attribute; поведение окна подсказок задаёт браузер.

## Часть 6 — документация и её скоуп

### Что говорят общие документы сейчас

- Таблица Hot-reload называет `polling.interval_ms`, `agent.max_concurrent[_by_state]`, `agent.running_state`, `agent.max_retry_backoff_ms`, `hooks.*`, `dispatch.vars`, `workspace.persist`, `stall.timeout_ms`, `require_assignee`, `assignee_dispatch`, маршрутизацию, `tracker.kind`, `workspace.root` и учётные данные трекера; строк для `max_attempts`, `completed_state`, `failed_state` нет — [dispatcher.md, Hot-reload](../../../dispatcher.md#hot-reload); подтверждено точным поиском по каждому ключу в `docs` (три ключа встречаются в описании смысла, в таблице — нет).
- Абзац об учёте слотов говорит про общий лимит плюс лимит по колонке и про колонку, из которой карточка взята первой; записи без лимита, нуля и снижения лимита в нём нет, а `max_concurrent_by_state` в разделе встречается один раз — [dispatcher.md, State machine](../../../dispatcher.md#state-machine); точный поиск по `max_concurrent_by_state` в `docs`.
- Форму описывают только абзацы о маршрутизации и сбросе (раздел «Routing by issue assignee»), о пересборке маршрутизации при сохранении из формы (Hot-reload, абзац после таблицы), о маске токена (The saved config) и how-to (шаг 3, подписи переменных, «Workflow path»); полей секции «Concurrency & retry» и её подписей документы не называют — точные поиски `Settings drawer`, `settings form`, `Dispatcher settings`, `Concurrency & retry`, `Max concurrent dispatches`, `per-state caps`, `SettingsDrawer` по `docs`. Снимка формы настроек в документации нет: единственный снимок Dispatcher — панель, [dispatcher.md](../../../dispatcher.md), «TL;DR — explicit YAML» (подпись «dispatcher dashboard with config card and run/retry tables»).
- Секции формы настроек: General, Routing, Tracker, «Dispatch — workflow vars», Polling, «Concurrency & retry», Workspace, Hooks, «Stall detection» — studio/src/components/Dispatcher/SettingsDrawer.tsx:227-425.
- Строка Dispatcher в «The sidebar» говорит «its settings» без перечня — [studio-overview.md](../../../studio-overview.md). Строки how-to о `queued` и повторах называют `max_concurrent`, `max_concurrent_by_state` и `agent.max_attempts (10)` без места в студии — [howto-board-bot.md](../../../howto-board-bot.md), «Things that go wrong».
- ADR 015 — запись решения о попытках, о форме и студии в ней сказано только «Operator visibility improves without a frontend change» (раздел «Consequences») — [ADR 015](../../../adr/015-dispatcher-retry-attempt-cap.md).
- Ключ `max_attempts` вне диспетчера доски: политика повторов запуска по окну квоты провайдера (`docs/scheduling.md`, `docs/environment-variables.md`, `docs/usage-caps.md`) и повтор доставки вебхука (`docs/webhooks/retry.md`) — точный поиск `max_attempts` по `docs`.
- `CHANGELOG.md` руками не правится — AGENTS.md («Non-negotiables»); `docs/changelog/` — генерируемые страницы.

### Описание тика и код

- Пункт 4 «Polling tick» утверждает, что при полном `agent.max_concurrent` тик «возвращается, не обращаясь к трекеру»; пункт 7 — «dispatch as long as both global and per-state slots have room» — [dispatcher.md, Polling tick](../../../dispatcher.md#polling-tick).
- Код: тик возвращается при паузе, при исчерпании дневного лимита расходов, при закрытом окне квоты провайдера и при обнаружении, ещё идущем в фоне; полный общий лимит в этом списке не стоит, обнаружение запускается и при нём (комментарий «Discovery runs even at the global cap») — pkg/dispatcher/loop.go:42-86. Единственная проверка общего лимита — при решении о каждом кандидате: pkg/dispatcher/loop.go:412-422 (других обращений к `MaxConcurrent` в проверках слотов нет — поиск по `pkg/dispatcher`).
- Закрытое окно квоты провайдера возвращает тик до обнаружения (pkg/dispatcher/loop.go:58-62); описание — [dispatcher.md, Giving up](../../../dispatcher.md#giving-up-agentmax_attempts) («Until then the dispatcher takes **no new card**»); прежний пункт 4 «Polling tick» окно не называет.
- Обход продолжается: кандидат без места не стартует, цикл идёт к следующему — pkg/dispatcher/commands.go:202-213 (комментарий «Keep scanning»). Метку «queued» получает не каждый такой кандидат, а карточка с ботом: у карточки без исполнителя или бота остаётся `no_assignee` или `no_bot`; чужой отказ (смена источника бота, незавершённый перенос в `completed_state`, удержание по `last_run`, неверная настройка бота) сохраняет свой текст; карточку без бота и исполнителя при включённом маршрутизаторе тоже не метят — pkg/dispatcher/queued.go:9-30. Та же граница в таблице причин Quick start: «has a bot but every slot is busy» — [dispatcher.md, Quick start](../../../dispatcher.md#quick-start-zero-config).
- Те же утверждения в самой странице и диаграмме: Quick start («discovery runs at the global cap too») — [dispatcher.md, Quick start](../../../dispatcher.md#quick-start-zero-config); [диаграмма, Guards that refuse](../../../diagrams/flow-board-dispatcher.md#guards-that-refuse).
- Лимит 0 закрывает колонку (`>= cap` при нуле всегда истинно), колонка без записи ограничена только общим лимитом — pkg/dispatcher/loop.go:412-422. Подмена конфига не отменяет запущенные карточки — pkg/dispatcher/commands.go:226-241 (часть 1).

### Чтение ключей

- Моменты, когда работающий диспетчер читает `max_attempts`, `completed_state`, `failed_state`, — часть 2 («Что и когда читает работающий диспетчер»); строки Hot-reload в черновике М-1 повторяют эти моменты и ничего к ним не добавляют.

### Гейт для правок документов

- `task check` включает проверку сгенерированных карт (`gen:check`, `map:check`), тесты, бренд и остальное — Taskfile.yml:656-671. Относительные ссылки и якоря проверяет отдельная задача `docs:links` (`go run -mod=vendor ./scripts/docslinks`), её вариант `docs:links:new` показывает только ссылки, сломанные изменением, — Taskfile.yml:839-858; в `task check` она не входит. Запуск `go run -mod=vendor ./scripts/docslinks` на Windows-хосте этой ветки завершился ошибкой «stat <folder>/handoff.md … syntax is incorrect» (код выхода 2) — ссылка с шаблонным именем папки в docs/BARS_INSTRUCTION.md:185; проверка не дошла до остальных файлов.
- Правило «документ правится в том же изменении, что и поведение» ни в одном документе `docs/agents`, `docs/development.md`, `docs/philosophy.md` не найдено (смысловой поиск по этим местам) — ТЗ на него не ссылается.

## Часть 5 — план тестов и гейт

### Тесты формы сегодня

- В файле тестов формы восемь тестов; замоканы клиент конфигурации (объект вызовов создан заранее: загрузка, сохранение, сброс к настройкам по умолчанию), оболочка панели и хранилище ботов; клиент доски не замокан — studio/src/components/Dispatcher/SettingsDrawer.test.tsx:9-39.
- Перед каждым тестом сбрасываются загрузка и сохранение конфига; сохранение возвращает константу `saved`; сброс к настройкам по умолчанию не сбрасывается — SettingsDrawer.test.tsx:56-60. Константа `saved` — конфиг с gitlab, `max_attempts: -1`, `running_state: "none"`, токеном `***` — :43-54; на ней построены остальные тесты файла.
- Тест «keeps require_assignee, bots.paths, assignee_dispatch and the fields without a control» сравнивает отправленный конфиг с `saved` нестрогим сравнением — SettingsDrawer.test.tsx:72-76. Нестрогое сравнение не отличает ключ со значением «не определено» от отсутствующего ключа, строгое отличает: «Keys with `undefined` properties are checked» — https://vitest.dev/api/expect.html (`toStrictEqual`).
- Остальные тесты находят поля по `aria-label`, значению и роли; тест с именем-шаблоном ждёт ровно один элемент с ролью `alert` и ни одного при допустимом имени — SettingsDrawer.test.tsx:78-158, :110-135 (см. «Часть 4», «Форма сегодня»).
- Образец мока клиента доски: объект вызовов создан заранее, фабрика возвращает его — studio/src/views/Board/board/useBoardData.test.tsx:9-10.
- Фабрика мока должна вернуть каждый экспорт, который читает код; чтение не возвращённого экспорта — ошибка «[vitest] No "<имя>" export is defined on the "<модуль>" mock» — https://vitest.dev/guide/mocking, https://main.vitest.dev/guide/migration/jest. На этом держится правило «фабрика возвращает только вызов доски».
- Файл формы работает в jsdom по аннотации файла, остальные файлы студии — в Node; ожидание асинхронных запросов настроено в общем файле подготовки тестов (3 с) — studio/vite.config.ts (`test.environment`, `setupFiles`), studio/src/test/setup.ts.

### Окружение клавиатурного теста

- Отсутствие `@testing-library/user-event` в зависимостях студии — «Часть 1», «Окружение тестов». В коде студии пакет не используется (поиск по `studio/src` пуст), в корневом lock-файле его нет: у записи `studio` в разделе importers из пакетов Testing Library только `dom` и `react` — pnpm-lock.yaml:88, 181-186.
- Менеджер пакетов — pnpm; рабочая область содержит `studio`, lock-файл один, в корне — pnpm-workspace.yaml:1-5, pnpm-lock.yaml; установка студии — `corepack pnpm install --prefer-offline` — Taskfile.yml:996-1003 (`studio:deps`); `-C studio` для запуска из корня — Taskfile.yml:113.
- jsdom не двигает фокус по Tab: https://github.com/jsdom/jsdom/issues/2102. Событие нажатия, посланное программно, не вызывает действия клавиши по умолчанию (click по Enter или Space, перенос фокуса по Tab); поэтому пакет `user-event` реализует эти действия сам (следующий пункт). Это же видно в обсуждении тестов с jsdom: https://github.com/vuejs/vue-test-utils/issues/966.
- `userEvent.tab()` — то же, что `keyboard('{Tab}')`; фокус переносит поведение клавиши Tab — читает активный элемент, находит следующую остановку, фокусирует её; Enter на кнопке и Space на кнопке или флажке дают click: https://testing-library.com/docs/user-event/convenience, https://github.com/testing-library/user-event/blob/main/src/event/behavior/keydown.ts, …/keypress.ts, …/keyup.ts.
- Последняя версия пакета — 14.6.12; пакет-сосед `@testing-library/dom` версии 7.21.4 и выше; собственных зависимостей нет — https://registry.npmjs.org/@testing-library/user-event/latest. В студии `@testing-library/dom` — `^10.4.1`.

### Гейт

- `task check` включает `studio:check` — Taskfile.yml:656-669; `studio:check` = ESLint, `tsc -b`, Vitest — Taskfile.yml:1005-1031; `studio:test` — `corepack pnpm exec vitest run` в каталоге студии — Taskfile.yml:1019-1024; описание команд — [development](../../../development.md#build-and-checks).
- Локальная установка студии не запрещает менять lock-файл — `corepack pnpm install --prefer-offline` (Taskfile.yml:996-1003, `studio:deps`); проверка студии в CI ставит с запретом: `pnpm install --frozen-lockfile --prefer-offline` в каталоге студии, затем ESLint, `tsc -b`, Vitest — .github/workflows/tests.yml:515, 535-545 (задание `studio`). Расхождение названо в карте шлюзов CI: «a stale pnpm-lock.yaml is green here and red there» — .github/ci-gate-map.yaml:105-117 (ключ `studio`, поле `residual`). На этом держится условие «lock-файл пересоздаётся после правки манифеста» и проверка GT-5.
- Прогон студии вместе с набором доступности студии: сканеры исходников читают всё дерево. Реестры сканера имён закрепляют точные числа для файла формы настроек (8 неименованных вызовов примитивов, 1 статически названная кнопка строки) и красны при расхождении в любую сторону — studio/src/__tests__/a11y/naming.test.ts:141-143, 186-232, 284-286, 336-358; устройство общего поля формы (подпись, оборачивающая контрол) названо в сканере интерактивных элементов — studio/src/__tests__/a11y/interactive-scanner.test.ts:517-521.
- Браузерные проверки студии (Playwright) лежат вне `studio/src` — studio/e2e; идут в отдельном рабочем процессе по расписанию и «ADVISORY on purpose: drift fails THIS job, never a merge» — .github/workflows/studio-e2e-advisory.yml:1-10; проверка размера целей — не в `task check` и не в проверке каждого запроса — Taskfile.yml:125-126; существующий браузерный тест формы создаёт конфиг по ролям `textbox` с именами `^Name` и `^Workflow path` и `spinbutton` `^Interval (ms)` и читает баннер с ролью `alert` — studio/e2e/specs/dispatcher.spec.ts:28-36 и второй тест файла.
- Карты репозитория не охватывают `docs/features/` и исходники студии: карта документов не содержит путей `docs/features/`, карта пакетов описывает пакеты Go — docs/references/map-docs.md, docs/references/map-packages.md; проверка свежести карт — Taskfile.yml:793-796 (`map:check`).
- Ревью-цикл: [Before merge](../../../agents/workflow/review-and-merge.md) (три двери и цикл «локальный раунд → исправление → …»); бюджет раундов и трейлеры `Adversarial-Rounds`, `Adversarial-Model` — [adversarial-review-loop](../../../agents/workflow/adversarial-review-loop.md); набор из двух слоёв проверок и «чем платит сессия» — [proof discipline](../../../agents/testing/testing.md#the-proof-discipline); AGENTS.md, «Setup and the gate you owe».
- Умолчания, подстановки и серверные условия, на которых построены ожидания тестов, проверены в частях 2–4 этого файла и здесь не повторяются.
