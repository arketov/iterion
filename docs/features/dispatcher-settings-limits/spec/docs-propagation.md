---
title: Документация: что реализация обязана обновить и скоуп этих правок — dispatcher-settings-limits
---

# Документация: что реализация обязана обновить и скоуп этих правок — dispatcher-settings-limits

Статья говорит, какие общие документы iterion (документы вне `docs/features/`) описывают поведение рядом с этой фичей, что в них придётся изменить, если правки войдут в реализацию, и что происходит с реализацией при каждом ответе владельца. Статус плана: предложено, требуется «да» владельца. Общие документы в рамках этого ТЗ не правятся: план и черновики лежат здесь.

## Статус и конфликт с НФТ-3

Два утверждения несовместимы, и ТЗ не выбирает между ними сам.

- Общие документы описывают диспетчер и сходятся с подсказками формы только если правятся вместе с формой: таблица Hot-reload не знает трёх ключей, которые форма теперь правит, а одно место в описании тика говорит неверно о том, что делает полный общий лимит (М-4).
- Требования выводят правку общих документов из скоупа до явного «да» владельца: «Вне скоупа» в [обзоре требований](../requirements/overview.md) и строка «предложено» в «Улучшения сверх запроса»; приёмка [НФТ-3](../requirements/non-functional.md) требует, чтобы `git diff --stat` по ветке не содержал файлов в `docs/` вне `docs/features/`.

Решение: пока «да» нет, ни один файл вне `docs/features/` не меняется, приёмка НФТ-3 выполнима как написана, форма не зависит от документации (тексты и подсказки задаёт [каталог текстов](screen.md), каждая подсказка самодостаточна). Предложение остаётся в статусе «предложено»; вопрос владельцу — ОВ-1.2 в [открытых вопросах](open-questions.md), закрытие ОВ-1.8 там же. Если ответ «да», НФТ-3 и «Вне скоупа» меняет отдельный раунд требований: ТЗ не переписывает требования.

## Что проверено поиском

Поиск шёл по документации iterion через bars, по каждой папке, которая могла описывать тему (`docs`, `docs/adr`, `docs/diagrams`, `docs/agents`), без привязки к старым формулировкам: старая версия часто написана умолчанием («править можно только X»).

| Запрос | Область | Итог |
| --- | --- | --- |
| Точные: `max_concurrent_by_state`, `max_concurrent`, `per-state caps`, `Max concurrent dispatches` | весь `docs` | Ключи названы в описании слотов, таблице причин `queued`, диаграмме и how-to; подписи формы и «per-state caps» в документации нет |
| Точные: `max_attempts`, `completed_state`, `failed_state`, `running_state` | весь `docs` | Смысл ключей описан в `dispatcher.md`, ADR 015 и 170, диаграмме; про форму ничего; в таблице Hot-reload нет трёх из четырёх ключей. `max_attempts` в планировании и вебхуках — другой ключ |
| Точные: `Settings drawer`, `Concurrency & retry`, `settings form`, `Dispatcher settings`, `Dispatcher → Settings`, `SettingsDrawer`, `dispatcher/config`, `stall.timeout_ms` | весь `docs` | Форму упоминают только абзацы о маршрутизации, сбросе, маске токена и подписи переменных; секции «Concurrency & retry» в документации нет |
| `Settings`, `studio`, `images/studio`, `walk` | `dispatcher.md`, `studio-overview.md`, `howto-board-bot.md`, `native-tracker.md`, `current-state.md`, `core-concepts.md`, `cli-reference.md`, диаграмма | Все места с «Settings» прочитаны; снимка формы настроек нет; найдено устаревшее утверждение в описании тика (М-4) |
| Смысловые: где менять число одновременных запусков и лимит колонки; учёт слотов, общий лимит, лимит колонки, «queued»; какие настройки правит студия; обязаны ли документы меняться в том же изменении, что и поведение | `docs`, `docs/adr`, `docs/agents`, `docs/diagrams` | Те же места; правила проекта «документ правится в том же изменении» в `docs/agents` не найдено, ссылаться не на что |
| Входящие ссылки: `dispatcher.md`, `studio-overview.md`, `howto-board-bot.md`, `flow-board-dispatcher.md` | весь `docs` | Ссылаются README, индексы, карта документов, соседние страницы; ни одна не пересказывает правимые места |
| Похожие разделы (`like`): Hot-reload, «Things that go wrong», строка Dispatcher в «The sidebar» | весь `docs` | Копий тех же описаний нет, кроме Quick start и диаграммы, которые верны (М-4) |

Итог: документа, который после фичи станет ложным из-за формы, нет. Есть места, где документация неполна рядом с формой (М-1…М-3, М-5…М-7), и одно, где она неточна о слотах независимо от формы (М-4).

## Места правки

Все места — предложение со статусом «предложено, требуется «да» владельца». Номер места — адрес для ответа: «да» может относиться ко всем или к названным номерам. Тексты правок — в «Черновики правок».

| Место | Документ и раздел | Что сказано сейчас | Что нужно |
| --- | --- | --- | --- |
| М-1 | [`docs/dispatcher.md`, Hot-reload](../../../dispatcher.md#hot-reload) | В таблице нет `max_attempts`, `completed_state`, `failed_state` | Три строки и предложение под таблицей |
| М-2 | [`docs/dispatcher.md`, The saved config](../../../dispatcher.md#the-saved-config) | Говорит, что форма не затирает токен; что она правит в секции лимитов, не говорит | Абзац: что правит секция «Concurrency & retry» и правило «нетронутое сохраняется как прочитано» |
| М-3 | [`docs/dispatcher.md`, State machine](../../../dispatcher.md#state-machine) | Слоты: общий плюс по колонке; колонка взятия названа; где задать, про колонку без записи, про 0 и про снижение лимита нет | Где задать и три уточнения |
| М-4 | [`docs/dispatcher.md`, Polling tick](../../../dispatcher.md#polling-tick), пункты 4 и 7 | Пункт 4: при полном общем лимите тик «возвращается, не обращаясь к трекеру», закрытое окно квоты провайдера не названо; пункт 7: брать, «пока в обоих лимитах есть место» | Полный лимит тик и обход не прерывает: карточка без места не стартует, карточка с ботом помечена `queued`; перечень условий выхода из тика полон |
| М-5 | [`docs/dispatcher.md`](../../../dispatcher.md): In-progress transition, Terminal-state keys, `completed_state` and eligible columns, Giving up | Ключи описаны, формы нет | По одному предложению: в каком поле формы ключ и что пишет «none (disabled)» или «No limit» |
| М-6 | [`docs/studio-overview.md`](../../../studio-overview.md), строка Dispatcher | «its settings» | Назвать, что в настройках: лимиты, попытки, состояния карточек |
| М-7 | [`docs/howto-board-bot.md`](../../../howto-board-bot.md), «Things that go wrong»: строки «queued» и «The card keeps retrying» | «raise `max_concurrent` / `max_concurrent_by_state`» без места в студии; «`agent.max_attempts` (10)» без места в студии | Назвать место в форме |

### Проверено, правка не нужна

| Документ | Почему не меняется |
| --- | --- |
| [Диаграмма, Guards that refuse](../../../diagrams/flow-board-dispatcher.md#guards-that-refuse) | Пункт о двух лимитах уже говорит, что полный лимит не останавливает ни тик, ни обход; о форме диаграмма не говорит. М-4 приводит `dispatcher.md` в согласие с ней |
| `docs/howto-board-bot.md`, шаг 3 | «Settings first if you want to change it» и «Settings → Routing → Per-bot input vars» остаются верными; перечня полей шаг не ведёт |
| [ADR 015](../../../adr/015-dispatcher-retry-attempt-cap.md), ADR 014, 028, 170 | Записи решений о семантике попыток и слотов; фича не меняет решений, форма в них не описана |
| `docs/native-tracker.md`, `docs/resume.md`, `docs/usage-caps.md`, `docs/quotas-and-limits.md` | Описывают смысл тех же ключей и не говорят, что форма их не правит |
| `docs/scheduling.md`, `docs/environment-variables.md`, `docs/webhooks.md`, `docs/webhooks/retry.md`, `docs/agents/engine/events-leases-and-schedules.md` | `max_attempts` здесь — другой ключ (повторы по окну квоты провайдера, повтор доставки вебхука); путать с ключом диспетчера нельзя |
| `docs/references/map-docs.md`, `docs/README.md`, `docs/index.md`, `docs/core-concepts.md`, `docs/visual-editor.md`, `docs/current-state.md` | Ссылки и однострочные описания страниц; полей формы не называют; карту документов проверяет гейт проекта |
| Снимки экрана `docs/images/studio/` | Снимка формы настроек нет: `dispatcher.png` показывает панель Dispatcher |
| `CHANGELOG.md`, `docs/changelog/` | Генерируются, руками не правятся |

## Правила правок

- Язык и стиль — английский, как в странице: пути в студии пишутся «Settings → Section → Field» (как в how-to), названия полей и вариантов выделяются полужирным или курсивом, как рядом.
- Подписи в правках — подписи из [каталога текстов](screen.md): `Concurrency & retry`, `Max concurrent dispatches`, `Per-column limits`, `Max attempts`, `No limit`, `Card states`, `Running state`, `Completed state`, `Failed state`, `none (disabled)`. При расхождении верен каталог.
- Подсказки формы документы не пересказывают: текст подсказки живёт в каталоге, документ называет поле и ведёт к смыслу ключа, который описан на своей странице.
- Каждая правка называет только то, что проверено по коду и по ТЗ; границы и значения — по [модели состояния](form-state.md) и [источнику колонок](column-source.md).

## Черновики правок

### М-1. Hot-reload

Три строки таблицы после строки `agent.running_state`:

```markdown
| `agent.max_attempts`                           | applied when a run fails; the attempts the card already used count against the new cap |
| `agent.completed_state`                        | applied when a run finishes cleanly  |
| `agent.failed_state`                           | applied when a card's attempts run out |
```

Предложение сразу под таблицей:

> `agent.max_attempts`, `agent.completed_state` and `agent.failed_state` are read when a run ends, from the config in force at that moment: a run that started before a save and ends after it follows the new values.

Проверка: когда работающий диспетчер читает каждый ключ — [модель состояния](form-state.md), «Горячая перезагрузка»; формулировки строк повторяют эту таблицу и новых моментов чтения не вводят.

### М-2. The saved config

Новый абзац после абзаца «Saving while the dispatcher runs reloads it …»:

> The studio's **Settings** form edits the concurrency and retry keys in its **Concurrency & retry** section: `agent.max_concurrent` (*Max concurrent dispatches*), one limit per column in `agent.max_concurrent_by_state` (the *Per-column limits* table), `agent.max_attempts` (*Max attempts*; **No limit** writes `-1`) and `agent.running_state`, `agent.completed_state` and `agent.failed_state` (under *Card states*; **none (disabled)** writes `none`). `agent.merged_state` has no field and stays as written. A field the operator did not touch is saved exactly as it was read, so a column that is not on the board or a hand-written `running_state: none` survives a save; a limit row that is empty, negative or not a whole number is not saved, and the form says so beside the row. The form warns about a duplicate column and about a name it cannot find on the board, and never refuses a save for it; the server does not check column names either.

Проверка: правила «нетронутое — как прочитано», «строка с недопустимым лимитом не сохраняется», «предупреждение, не запрет» — [модель состояния](form-state.md), «Сборка `agent.*`», «Правила проверки», «Совместимость сохранённых конфигов»; сервер не проверяет имена колонок — [источники](sources.md), «Часть 2».

### М-3. State machine, учёт слотов

Абзац «The slot accounting is **global** … has room.» становится таким (добавлены три последних предложения):

> The slot accounting is **global** (`agent.max_concurrent`) **plus per-state** (`agent.max_concurrent_by_state`). A workflow state in the per-state map cannot exceed its individual cap even when the global cap has room. A state with no entry is held only by the global cap; a cap of `0` closes the state — nothing is taken from it. Lowering a cap never interrupts a run: the state takes no new card until its running count is below the new cap. In the studio both are set under **Settings → Concurrency & retry** (*Max concurrent dispatches* and the *Per-column limits* table).

Абзац под ним о колонке, из которой взята карточка, остаётся как есть. Проверка: правило слотов — [концепция](concept.md), «Как диспетчер считает слоты».

### М-4. Polling tick, пункты 4 и 7

Пункт 4. Сейчас: «The gates that end the tick here. Paused, the daily spend cap reached (`limits.max_cost_per_day_usd`), or already at `agent.max_concurrent` — that last one returns without calling the tracker at all. A discovery still in flight also returns; the next tick re-evaluates.» Станет:

> 4. **The gates that end the tick here.** Paused, the daily spend cap reached (`limits.max_cost_per_day_usd`), or the provider's usage window shut (see *Giving up*). A full `agent.max_concurrent` is not one of them: discovery still runs (step 5) and a candidate that has a bot and no room is marked `queued` (step 7). A discovery still in flight also returns; the next tick re-evaluates.

Пункт 7. Сейчас: «Dispatch. Walk candidates, skip those already claimed locally or queued for retry, and dispatch as long as both global and per-state slots have room.» Станет:

> 7. **Dispatch.** Walk the candidates in order and skip those already claimed locally or queued for retry. A candidate starts only when both the global cap and the cap of the state it is taken from have room, the global one checked first; otherwise it does not start, a candidate that has a bot is marked `queued`, and the walk goes on, so a full state never holds back cards of the other states.

Проверка: Quick start того же документа («discovery runs at the global cap too») и [диаграмма](../../../diagrams/flow-board-dispatcher.md#guards-that-refuse) уже говорят это; код — [источники](sources.md), «Часть 6». Перечень условий в пункте 4 дополнен закрытым окном квоты провайдера (раздел «Giving up (`agent.max_attempts`)» того же документа описывает окно и то, что пока оно закрыто, новых карточек диспетчер не берёт): по коду тик возвращается и при нём, а прежний текст его не называл, так что исправленный пункт без него остался бы неточным. Перечень полон по коду: пауза, дневной лимит расходов, закрытое окно квоты, обнаружение в полёте. Метку `queued` получает только карточка с ботом (как и говорит строка таблицы причин в Quick start: «has a bot but every slot is busy»): карточка без исполнителя или бота сохраняет `no_assignee` или `no_bot`, чужой отказ сохраняет свой текст — [источники](sources.md), «Часть 6». Правка не про форму: она устраняет расхождение, из-за которого формулировка ФТ-5 (б) о прерывании обхода расходится с кодом (ОВ-1.9).

### М-5. Указатели на поля формы

В `docs/dispatcher.md`, четыре вставки по одному предложению:

- «In-progress transition (`agent.running_state`)», после таблицы поведения:

  > In the studio this is **Running state** under *Card states* in **Settings → Concurrency & retry**; **none (disabled)** writes `running_state: none`.

- «Terminal-state keys», после таблицы ключей:

  > In the studio the first and last of these are the **Completed state** and **Failed state** fields under *Card states* in **Settings → Concurrency & retry**; **none (disabled)** writes `none`. The form has no field for `merged_state`: it stays as written.

- «`completed_state` and eligible columns», последний пункт списка, после предложения «It is a warning, not a validation error.»:

  > The studio's settings form shows the same warning under **Completed state**, for the native board only.

- «Giving up (`agent.max_attempts`)», после первого абзаца:

  > In the studio this is **Max attempts** in **Settings → Concurrency & retry**: an empty field means the default, and **No limit** writes `-1`.

Проверка: условия предупреждения формы — [источник колонок](column-source.md), «Предупреждение о completed_state в eligible-колонке».

### М-6. studio-overview, строка Dispatcher

Сейчас: «The loop that turns ready cards into runs: its settings, running issues, retry queue …». Станет:

> The loop that turns ready cards into runs: its settings (the concurrency limits overall and per column, the retry attempts, the columns cards move to, routing, hooks), running issues, retry queue …

Остальной текст строки не меняется. Проверка: секции формы — [источники](sources.md), «Часть 6».

### М-7. howto-board-bot, «Things that go wrong»

Строка «Card badge **queued — waiting for a slot (ready N/M)**», столбец исправления. Сейчас: «It starts when a slot frees; raise `max_concurrent` / `max_concurrent_by_state` to run more at once». Станет:

> It starts when a slot frees; to run more at once raise *Max concurrent dispatches*, or the card's column in *Per-column limits*, under **Settings → Concurrency & retry** (it applies on save, no restart needed)

Строка «The card keeps retrying», конец столбца исправления. Сейчас: «Otherwise after `agent.max_attempts` (10) the card moves to `blocked`». Станет:

> Otherwise after `agent.max_attempts` (10 by default; *Max attempts* in **Settings → Concurrency & retry**) the card moves to `blocked`

## Вопрос владельцу и последствия ответа

Вопрос (формулировка ОВ-1.2): включать ли в реализацию правки мест М-1…М-7 общих документов, все или по номерам? Рекомендация: да. Правки малы, не трогают код, закрывают расхождение документа с кодом (М-4) и пробел, из-за которого оператор не находит, где править лимиты (М-2, М-3, М-5…М-7); цена — один раунд требований.

Ответ владельца действует на весь план, если он не назвал номера. Без ответа действует «нет».

```mermaid
flowchart TD
  Q["Вопрос ОВ-1.2: править ли общие документы вместе с формой"]
  Y["Да: все места или названные номера М-n"]
  N["Нет или нет ответа"]
  R["Отдельный раунд требований: НФТ-3, Вне скоупа, новое требование"]
  I1["Правки М-n входят в реализацию вместе с формой"]
  I2["Подсказки формы - единственное описание"]
  I3["Общие документы не тронуты, НФТ-3 как написана"]
  Q --> Y
  Q --> N
  Y --> R --> I1
  N --> I2 --> I3
```

### Если «да»

1. Требования. Отдельный раунд требований, не ТЗ, меняет: приёмку [НФТ-3](../requirements/non-functional.md) — в `git diff --stat` допустимы файлы `docs/` вне `docs/features/` только из утверждённых мест (три файла: `docs/dispatcher.md`, `docs/studio-overview.md`, `docs/howto-board-bot.md`), `pkg/` и `cmd/` по-прежнему не затронуты; «Вне скоупа» и «В скоупе» в [обзоре](../requirements/overview.md); строку «предложено» в «Улучшения сверх запроса» (статус «принято»); вопрос В-11 в [открытых вопросах требований](../requirements/open-questions.md). Утверждённые места получают новое требование со свободным номером и приёмкой; номер снятого ФТ-12 не переиспользуется ([журнал раундов](../requirements/rounds.md)). Если в том же раунде принято ОВ-1.7 (манифест зависимостей студии), приёмка НФТ-3 называет и эти файлы.
2. ТЗ. В этой статье статус «предложено» заменяется на «принято» с перечнем утверждённых номеров; ОВ-1.2 закрывается. Остальные статьи не меняются: форма и её тексты от документации не зависят.
3. Реализация. Правки утверждённых мест входят в те же изменения, что и форма; тексты берут из каталога подписей на момент реализации, черновики — основа. Проверки: `devbox run -- task check` (в нём проверка карт документов и общий гейт, НФТ-5), `devbox run -- task docs:links` (относительные ссылки и якоря); поиск по документации старых формулировок М-4 («returns without calling the tracker at all», «as long as both global and per-state slots have room») не находит их.

### Если «нет»

1. Подсказки формы — единственное описание того, что форма правит и как применяется; пять подсказок с фразой «Applies on save, no restart needed» самодостаточны.
2. Таблица Hot-reload остаётся без строк для `max_attempts`, `completed_state`, `failed_state`; пункты 4 и 7 описания тика остаются как есть. Подсказка формы о порядке лимитов остаётся верной по коду и расходится с этим описанием тика: расхождение существовало до фичи и остаётся.
3. Приёмка НФТ-3 не меняется; реализация не трогает `docs/` вне `docs/features/`; общие документы в diff ветки отсутствуют.
4. План остаётся готовым списком для отдельной задачи на документацию.

### Края

- «Да» после того, как форма уже реализована: правки идут отдельным изменением по тому же плану; тексты берутся из каталога подписей на этот момент.
- Подписи в каталоге изменились после того, как правки утверждены: верен каталог, черновик правится.
- Утверждена часть номеров: остальные остаются в статусе «предложено»; приёмка НФТ-3 называет только файлы утверждённых номеров.
- Проверка `docs:links` на Windows-хосте сегодня завершается ошибкой разбора ссылки в стороннем файле (`docs/BARS_INSTRUCTION.md`) до проверки остальных: в этом случае ссылки и якоря утверждённых правок проверяет хост или CI, где задача проходит, а реализация называет это в отчёте; правка стороннего файла в план не входит.
- Место М-4 зависит от кода, а не от формы: пока обход при нехватке места продолжается, М-4 верно; изменение этого правила пересматривает М-4 и подсказку формы одновременно ([концепция](concept.md), «Как диспетчер считает слоты»).
