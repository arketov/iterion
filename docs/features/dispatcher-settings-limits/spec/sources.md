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
- «Reset to default settings»: форма просит подтверждение «Reset dispatcher settings?» с текстом «Your current settings, including hooks, will be overwritten and the dispatcher restarted», затем запрашивает `POST /api/v1/dispatcher/defaults/apply?replace=1`, после успеха закрывает панель — studio/src/components/Dispatcher/SettingsDrawer.tsx:93-110, studio/src/api/dispatcher.ts:64-68. Сервер при `replace=1` и работающем диспетчере останавливает его (запущенные запуски прерываются с причиной «interrupted» и сохраняются как возобновляемые), затем заменяет весь сохранённый конфиг настройками по умолчанию и запускает диспетчер в любом случае, в том числе остановленный (запуск вызывается безусловно, «уже запущен» не ошибка); без `replace=1` при существующем конфиге отвечает 409 — pkg/dispatcher/manager.go:1064-1100, :599-626 (остановка); [dispatcher.md, HTTP / WS surface](../../../dispatcher.md#http--ws-surface) (строка `/api/v1/dispatcher/defaults/apply`).
- Панель открывается из видов Board и Dispatcher — studio/src/views/Board/index.tsx:309, studio/src/views/Dispatcher/index.tsx:312.

### Источник подсказок

- Доска native: `GET /api/v1/native/board`, ответ — колонки, поля, виды и время обновления, без карточек — studio/src/api/native.ts:6, 130-135, 387-389; обработчик — pkg/dispatcher/native/http.go:105.
- Колонка с признаком `eligible` — карточки в ней диспетчер может брать; определение — [native tracker](../../../native-tracker.md) (таблица признаков состояния); колонки `ready` и `in_progress` eligible на доске по умолчанию — [диаграмма, The cloud twin](../../../diagrams/flow-board-dispatcher.md#the-cloud-twin) (строка «candidates»).

### Окружение тестов

- В зависимостях студии есть `@testing-library/dom` и `@testing-library/react`, `@testing-library/user-event` нет — studio/package.json:48-49.
