---
title: "Проектирование: Создание карточки из меню колонки канбана"
---

# Проектирование: Создание карточки из меню колонки канбана

Фича добавляет в меню колонки доски студии (кнопка «три точки», подсказка Column options) пункт, который открывает окно создания карточки с уже выбранным состоянием этой колонки. Документ фиксирует ключевые инженерные развилки; путь лёгкий, ТЗ не пишется, срезы реализации нарезаются из этого документа и карточки задачи.

## Фокус

Фокус взят из карточки без изменений: код (точки встраивания по цепочке `Column` → `BoardColumnsArea` → `Board/index.tsx` → `IssueModalHost` → `IssueModal` и их вызывающие) и процесс (условие показа пункта меню, поведение после создания). Данные и контракты проверены и отброшены как зона риска: серверный контракт создания уже принимает состояние, хранимых форматов и миграций фича не касается. Этапа требований у фичи нет, источник требований — карточка задачи.

## Исходные факты

- `studio/src/views/Board/Column.tsx`, компонент `Column`: `manageable = name !== "__unmapped__"`; меню (`Popover` с `IconButton`, метка `Manage {display} column`, подсказка `Column options`) рисуется при `manageable && (onEditColumn || onDeleteColumn || onMoveColumn)`; каждый пункт — `<button>` внутри `PopoverClose`, пункты Edit column…, Move left, Move right, Delete column… появляются только при наличии своего колбэка.
- `studio/src/views/Board/board/BoardColumnsArea.tsx`, функция `renderStateColumn(s, map, manage)`: колбэки меню передаются в `Column` только при `manage === true` (плоский вид); в дорожках (swimlanes) `manage === false` и над ними выводится строка «Column editing is available with Group: none.»; `renderUnmapped` строит синтетическую колонку `__unmapped__` без колбэков меню.
- `studio/src/views/Board/board/useColumnManagement.ts`: владеет изменениями конфигурации доски (правка, удаление, сдвиг и перетаскивание колонок); к карточкам и окну карточки не относится.
- `studio/src/views/Board/board/useIssueActions.ts`: состояние `creating: boolean` и `setCreating`; `onCreate` вызывает `createIssue` с `state: input.state`, при успехе — `setCreating(false)` и `refresh()`, при ошибке — `setError(...)`, окно при этом не закрывается.
- `studio/src/views/Board/index.tsx`: `setCreating(true)` вызывают три места — кнопка «+ New issue» (`BoardHeaderActions`, проп `onNewIssue`), баннер пустой доски (`EmptyBoardBanner`, проп `onCreate`) и клавиатурная команда (`useBoardKeyboard`, проп `onCreate`); `modalOpen = creating || editing !== null || ...`; `IssueModalHost` получает `creating` и `onCloseCreate={() => setCreating(false)}`.
- `studio/src/views/Board/board/IssueModalHost.tsx`: окно создания — `{creating && <IssueModal initial={null} ... />}`.
- `studio/src/views/Board/IssueModal.tsx`: `initial === null` означает режим создания; начальное состояние — `useState(initial?.state ?? board.states[0]?.name ?? "")`; эффект пересева с зависимостями `[initial, initialRepoKey, applyForm]` срабатывает и сразу после монтирования, ставит `setState(initial?.state ?? boardRef.current.states[0]?.name ?? "")` и заново применяет всю форму через `applyForm(formFromIssue(...))`; при создании `state` уходит в `IssueDraft`.
- `studio/src/views/Board/issueModal/TicketTab.tsx`: селект State перечисляет все `board.states` и заблокирован только в режиме правки (`disabled={!!initial}`), то есть при создании любую колонку, включая терминальную, уже можно выбрать вручную.
- `studio/src/api/native.ts`: `createIssue(input: NativeIssueCreate)` — `POST /issues`; `NativeIssueCreate` уже содержит необязательное поле `state`.
- `pkg/dispatcher/native/store_issues.go`, функция `createLocked`: пустое состояние заменяется первой колонкой доски, неизвестное отклоняется ошибкой `issue: unknown state`, терминальные и eligible-колонки не ограничены.
- Тесты: `studio/src/views/Board/Column.test.tsx` — контракт исходного текста на значки ● и ✓ в заголовке колонки (меню не проверяет); `studio/src/views/Board/board/useIssueActions.test.tsx` — только `onSave`; `studio/src/views/Board/IssueModal.dom.test.tsx` — только режим правки.
- Документация: `docs/studio-overview.md`, раздел «Scenario 2 — run a card from the board», шаг 1 описывает создание только через «Board → + New issue»; `docs/native-tracker.md`, раздел «Feeding the first column (the canonical ingest contract)», называет первую колонку каноническим входом и описывает `POST` без `state` как создание в первой колонке.

## Ключевые решения

### Р-1 — Где хранится «создание в колонке X»

**Варианты.**

- А: заменить `creating: boolean` на `string | null` и переписать все вызовы `setCreating`.
- Б: в `useIssueActions` одно внутреннее значение цели создания (`null` — окно закрыто, иначе объект с необязательным именем колонки); наружу — прежние `creating: boolean` (производное) и `setCreating(v: boolean)` с той же сигнатурой, плюс новые `createState: string | null` и `openCreateIn(stateName: string)`.
- В: второе отдельное состояние `createState` в `Board/index.tsx` рядом с `setCreating(true)`.

**Выбор.** Вариант Б.

**Почему.** Три существующих вызова `setCreating(true)` (шапка, баннер, клавиатура) и закрытие `setCreating(false)` остаются без изменений и открывают окно с первой колонкой, как сейчас. Одно значение исключает «залипшую» колонку: при варианте В открытие из шапки после открытия из колонки требует синхронно сбрасывать два состояния. Владение остаётся у `useIssueActions`, который уже держит `creating`, `onCreate`, `refresh` и `setError`. Выражение `modalOpen` в `Board/index.tsx` продолжает получать булево значение.

**Цена ошибки.** Низкая: изменение внутреннее для студии, без контрактов и данных; переделка затрагивает `useIssueActions.ts` и `Board/index.tsx`.

### Р-2 — Как окно создания получает начальную колонку

**Варианты.**

- А: новый необязательный проп `initialState?: string` у `IssueModal`, действующий только при `initial === null`; `IssueModalHost` получает `createState` и передаёт его окну создания.
- Б: передать в `initial` заготовку карточки с одним полем `state`.
- В: выставлять состояние окна снаружи через перемонтирование по `key`.

**Выбор.** Вариант А.

**Почему.** `initial !== null` включает режим правки: селект State блокируется, «Save» строит частичный PATCH через `buildEditPatch` к несуществующей карточке, показываются Delete и Dispatch — вариант Б ломает создание. Вариант В не даёт окну способа узнать колонку без нового пропа. Правило выбора начального состояния одно и применяется в двух местах `IssueModal`: в инициализаторе `useState` и в эффекте пересева. Правило: в режиме создания берётся `initialState`, если такая колонка есть в `board.states`, иначе первая колонка; в режиме правки `initialState` игнорируется. Эффект пересева срабатывает после монтирования и сегодня перезаписал бы предвыбор первой колонкой, поэтому он обязан учитывать `initialState`; добавлять проп в зависимости эффекта так, чтобы его смена заново применяла `formFromIssue`, нельзя — это стирает введённые заголовок и текст. Селект State остаётся редактируемым: предвыбор — значение по умолчанию, а не ограничение, как и сейчас при создании.

**Цена ошибки.** Если эффект пересева не учтён, фича молча не работает: карточка создаётся в первой колонке. Ловится DOM-тестом окна; исправление локально в `IssueModal.tsx`.

### Р-3 — Откуда колонка получает колбэк и когда показывает пункт

**Варианты.**

- А: добавить колбэк в результат `useColumnManagement` (`columns.onCreateCard`) и пробросить вместе с остальными колбэками меню.
- Б: отдельный проп `onCreateCard?: (name: string) => void` у `Column`; `BoardColumnsArea` получает из `Board/index.tsx` новый проп `onCreateInColumn: (stateName: string) => void`, связанный с `useIssueActions.openCreateIn`, и передаёт его в `Column` по тому же правилу `manage`, что и колбэки меню.
- В: пункт в `Column` без колбэка, через общий контекст доски.

**Выбор.** Вариант Б.

**Почему.** Создание карточки — действие над задачами, им владеет `useIssueActions`; `useColumnManagement` изменяет конфигурацию доски, и вариант А связал бы его с состоянием окна карточки. Условие показа меню становится `manageable && (onEditColumn || onDeleteColumn || onMoveColumn || onCreateCard)`, а пункт рисуется только при переданном `onCreateCard` — пустое меню невозможно по построению. Правило показа:

- синтетическая колонка `__unmapped__` — пункта нет (`manageable` ложно, `renderUnmapped` колбэков не передаёт);
- дорожки (swimlanes) — пункта нет: меню там отключено целиком, а колонка внутри дорожки подразумевает значение группировки, которое окно не предзаполняет;
- терминальные и eligible-колонки — пункт есть: `createLocked` принимает любое состояние доски, а селект State окна создания уже позволяет выбрать любую колонку, так что скрытие было бы ограничением без основания.

Пункт — кнопка `New issue here…` первой строкой меню, в том же оформлении внутри `PopoverClose`, что и соседние пункты (многоточие — потому что открывает окно). Видимый текст служит доступным именем, отдельная `aria-label` не нужна; клавиатурный доступ обеспечивает тот же `Popover`, метка кнопки-триггера не меняется.

**Цена ошибки.** Низкая: политика для дорожек и терминальных колонок меняется одной строкой в `BoardColumnsArea.tsx` или `Column.tsx`; данных и контрактов не касается.

### Р-4 — Поведение после создания и при ошибке

**Варианты.**

- А: прежний путь `onCreate` без изменений: `createIssue` с выбранным `state`, затем закрытие окна и `refresh()`.
- Б: оптимистичная вставка карточки в список до ответа сервера, как при перетаскивании.
- В: после создания дополнительно выделять новую карточку и прокручивать к ней.

**Выбор.** Вариант А.

**Почему.** Серверный контракт уже принимает `state`, а `onCreate` уже закрывает окно и перечитывает доску; новая карточка появляется в выбранной колонке после `refresh()`. Ошибка сервера (например, колонку удалили, пока окно было открыто, и `createLocked` вернул `issue: unknown state`) показывается баннером доски через `setError`, окно остаётся открытым, выбранная колонка сохраняется до закрытия. Варианты Б и В в карточке не заказаны и добавляют поведение, которого нет у создания из шапки. Активные фильтры доски не сбрасываются: карточка, не проходящая фильтр, не видна — так же, как при создании из шапки.

**Цена ошибки.** Низкая: при необходимости выделение или оптимистичная вставка добавляются поверх, без смены контракта.

## Последовательность создания в колонке

```mermaid
sequenceDiagram
    actor Op as Оператор
    participant Col as Column
    participant Area as BoardColumnsArea
    participant Act as useIssueActions
    participant Host as IssueModalHost
    participant Modal as IssueModal
    participant API as POST /issues
    Op->>Col: меню колонки, New issue here…
    Col->>Area: onCreateCard(name)
    Area->>Act: onCreateInColumn(name) → openCreateIn(name)
    Act-->>Host: creating = true, createState = name
    Host->>Modal: initial = null, initialState = name
    Op->>Modal: заполняет и отправляет
    Modal->>Act: onCreate(draft со state = name)
    Act->>API: createIssue
    alt успех
        API-->>Act: карточка
        Act->>Act: цель создания сброшена, refresh()
    else ошибка
        API-->>Act: ошибка
        Act->>Act: setError, окно и колонка сохранены
    end
```

## Инварианты

- Кнопка «+ New issue» в шапке, баннер пустой доски и клавиатурная команда открывают создание с первой колонкой доски, как до фичи.
- Окно создания одно; выбранная колонка сбрасывается при закрытии окна и при успешном создании.
- Режим правки не меняется: `initialState` игнорируется при `initial !== null`, селект State в правке заблокирован.
- У колонки `__unmapped__` и у колонок в дорожках меню нет; меню без пунктов не рисуется.
- HTTP API, хранилище, CLI и формат карточки не меняются; создание без `state` по-прежнему попадает в первую колонку (`createLocked`).
- Контракт `studio/src/views/Board/Column.test.tsx` на значки заголовка продолжает выполняться.

## Оставлено ТЗ

- ТЗ на лёгком пути не пишется

## Оставлено исполнителю

- Форма внутреннего значения цели создания в `useIssueActions` при сохранении внешних имён `creating`, `setCreating`, `createState`, `openCreateIn`.
- Способ, которым эффект пересева в `IssueModal` читает `initialState` (ссылка по образцу `boardRef` или общий помощник выбора состояния), при соблюдении правила из Р-2.
- Нужен ли `key` у окна создания в `IssueModalHost`.
- DOM-тест `Column`: пункт виден при переданном только `onCreateCard`, клик вызывает его с именем колонки, у `__unmapped__` меню нет, без колбэков меню нет.
- DOM-тест `IssueModal` в режиме создания: предвыбор колонки из `initialState` сохраняется после монтирования, неизвестное имя даёт первую колонку, селект State редактируем.
- Тест `useIssueActions`: `setCreating(true)` открывает без колонки, `openCreateIn` — с колонкой, успех сбрасывает цель, ошибка оставляет окно и колонку.
- Обновление `docs/studio-overview.md` (раздел «Scenario 2 — run a card from the board», шаг 1): упомянуть пункт New issue here… в меню колонки.
- Обновление `docs/native-tracker.md` (вводный абзац о Board или раздел «Feeding the first column»): оператор может создать карточку в любой колонке из её меню, создание без `state` по-прежнему попадает в первую колонку.
- Прогон студийных проверок (vitest, типы, линт) через devbox перед сдачей.
