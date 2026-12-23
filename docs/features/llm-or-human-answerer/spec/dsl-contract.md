---
title: Контракт DSL — поля ответчика и предупреждения компиляции
---

# Контракт DSL — поля ответчика и предупреждения компиляции

Часть 2 ТЗ. Закрывает ФТ-1, ФТ-12, НФТ-9, полевую часть ФТ-7 и ФТ-11 и компиляционную часть НФТ-1. Здесь описано то, что автор пишет в `.bot`, как это читается и что проверяет компилятор; поведение полей при исполнении (потолки, канал `ask_user`, уровни контекста) описывают части 5, 6 и 10. Утверждения о сегодняшнем DSL проверены по коду и документации (`sources.md`, раздел части 2). Фича в коде ещё не реализована, поэтому проверка работой кода не выполнялась.

Основано на: [концепция](concept.md) (разделы «Границы фичи» и «Контракты фичи»), [функциональные требования](../requirements/functional.md), [нефункциональные требования](../requirements/non-functional.md), [глоссарий](glossary.md).

## Что решено в этой части и что нет

Решено здесь:

- запись, значения, значения по умолчанию и перекрытие пяти полей: `interaction_context`, `interaction_max_depth`, `interaction_max_cost_usd`, `interaction_timeout`, `on_ask_channel_missing`;
- как поля проходят слои DSL: реестр свойств, парсер, AST, JSON-кодирование, YAML-двойник, IR, обратная печать, групповое разворачивание, студия;
- какие записи отвергаются ошибкой, какие получают предупреждение, два новых кода C362 и C363, правило обнаружения `ask_user` в тексте;
- строки реестра, из которых строятся справочники, и перечень затрагиваемых проверок;
- примеры и таблица приёмки.

Не решается здесь: что делает движок со значением поля (части 5, 6, 10), записи и события (части 3 и 4), каталожные боты и их переход (часть 11), план тестов (часть 12), пользовательская документация режима (часть 13).

## Поля

### Запись в `.bot`

Все пять полей принимают одни и те же виды узлов и workflow; их запись и значения:

| Поле | Значения | Запись | Узлы | Workflow |
|---|---|---|---|---|
| `interaction_context` | `none`, `digest`, `agent` | слово: `interaction_context: digest`, без кавычек или в кавычках, как у `interaction` | `agent`, `judge`, `human` | да |
| `interaction_max_depth` | целое число от 0 | число без кавычек: `interaction_max_depth: 8` | `agent`, `judge`, `human` | да |
| `interaction_max_cost_usd` | число от 0, USD | число без кавычек, целое или с точкой: `interaction_max_cost_usd: 0.25`; как `max_cost_usd` бюджета | `agent`, `judge`, `human` | да |
| `interaction_timeout` | длительность от 0 | строка в кавычках в формате длительности Go: `interaction_timeout: "90s"`; как `timeout` узла | `agent`, `judge`, `human` | да |
| `on_ask_channel_missing` | `fail`, `warn` | слово: `on_ask_channel_missing: warn` | `agent`, `judge`, `human` | да |

Остальные виды узлов (`router`, `tool`, `compute` и прочие) полей не принимают: запись даёт ту же ошибку «неизвестное свойство», что и сегодня для `interaction_model` на таких узлах. Повтор поля читается как у остальных свойств узла: действует последнее значение.

### Умолчания, перекрытие и ссылки

| Поле | По умолчанию | Значение `0` | `{{vars.x}}` и `${VAR:-значение}` | Требование |
|---|---|---|---|---|
| `interaction_context` | `none` | не применимо | не принимается | ФТ-1 |
| `interaction_max_depth` | `5` | потолка глубины нет | не принимается | ФТ-7 |
| `interaction_max_cost_usd` | `0.50` | потолка стоимости нет | не принимается | ФТ-7 |
| `interaction_timeout` | `"180s"` | потолка времени нет (`"0"` или `"0s"`) | не принимается | ФТ-7 |
| `on_ask_channel_missing` | `fail` | не применимо | не принимается | ФТ-11 |

Это единственный дом значений по умолчанию: остальные части и документы ссылаются на таблицу. Значение по умолчанию `5` для глубины — сегодняшняя константа; поле заменяет её один к одному, так что при значении по умолчанию глубина работает как сегодня (НФТ-1). Как считается глубина и что происходит при превышении потолка — часть 6.

Почему ссылки не принимаются. `{{vars.x}}` и `${VAR:-значение}` принимают поля маршрута (`model`, `backend`, `provider`, `interaction_model`): их значение может определяться запуском. Новые поля — не маршрут, а границы и режимы; их запись читается как написана. Перечисления и числа в DSL не принимают ссылок и сегодня (`interaction`, `max_tokens`, `max_cost_usd`). Для `interaction_timeout` это сознательное отличие от `timeout` узла, который принимает `${VAR:-значение}`: прогон не читает окружение (ADR-132), и новое поле не добавляет ещё одной настройки, читающей окружение. Подстановка параметров группы работает: она действует на любую строку члена группы (раздел «Слои»).

Профили синтаксиса: поля доступны в обоих профилях, ограничений по профилю у них нет.

### Эффективное значение

Одно правило для всех пяти полей и для всех читателей (исполнитель, проверки компиляции, студия):

1. Если значение записано на узле, действует оно.
2. Иначе, если значение записано на workflow, действует оно.
3. Иначе действует значение по умолчанию из таблицы.

Следствия:

- Решает наличие записи, а не содержимое. `0` — записанное значение: `interaction_max_depth: 0` на узле снимает потолок, записанный на workflow.
- `interaction_context: none` на узле перекрывает `interaction_context: agent` на workflow. Это отличается от поля `interaction`: его значение `none` на узле — «не задано» и уступает workflow, потому что у `interaction` отдельного состояния «не задано» нет, а у новых полей оно есть.
- Читатели берут значение только через это правило. Прямое чтение поля узла или workflow мимо правила запрещено: иначе перекрытие у двух читателей разойдётся.
- Эффективный `interaction` определяется как сегодня: значение узла, если оно не `none`, иначе значение workflow, иначе `none`. У `human`-узла без своего значения это `human`; значения workflow `none` и `async` human-узлу не передаются.
- Workflow один на файл (C007), значения workflow действуют на узлы этого workflow. Члены группы после разворачивания — узлы workflow: они наследуют его значения, а поля, записанные у члена группы, переходят в экземпляр.

```mermaid
flowchart TD
  SRC["Источник .bot,<br/>JSON студии или YAML-двойник"] --> PARSE["Чтение: значение и признак задано<br/>у узла и у workflow"]
  PARSE --> CHECK["Проверки значений:<br/>ошибка парсера, C122"]
  PARSE --> IR["IR: собственные значения узла<br/>и workflow, без свёртки"]
  IR --> EFF["Одно правило:<br/>узел, workflow, умолчание"]
  IR --> WARN["Предупреждения C362 и C363"]
  EFF --> RUN["Читатели: части 5, 6, 10"]
  EFF --> STUDIO["Студия: подсказка умолчания"]
```

### Когда режим читает поле

Поле читается узлом, когда выполнено условие таблицы. «Режим» — эффективный `interaction` узла; режимы `none`, `human`, `async`, `review`, `human_or_host` поля не читают.

| Поле | Читается узлом, когда |
|---|---|
| `interaction_context` | режим `llm` или `llm_or_human` (на `agent`, `judge`, `human`) |
| `interaction_max_depth` | режим `llm` или `llm_or_human` на `agent` или `judge`; у `human`-узла цепочки автоответов нет |
| `interaction_max_cost_usd` | режим `llm` или `llm_or_human` и эффективный `interaction_context` равен `agent` |
| `interaction_timeout` | то же условие, что у стоимости |
| `on_ask_channel_missing` | режим `llm` или `llm_or_human` на `agent` или `judge`; у `human`-узла канала `ask_user` нет |

Потолки стоимости и времени читаются только на уровне `agent` (ФТ-7, НФТ-2, НФТ-3): на уровнях `none` и `digest` ответ — один вызов без дополнительных ограничений. Это условие определяет предупреждение C363 (ОВ-2.2).

## Валидация

### Недопустимое значение: ошибка

Записи, которые невозможно прочитать, отвергаются ошибкой компиляции существующими кодами. Новый код для ошибки не вводится: так же отвергается недопустимое значение любого поля DSL.

| Что записано | Что видит автор | Код |
|---|---|---|
| `interaction_context: everything` | `expected interaction_context (none, digest, agent), got "everything"` | E020 |
| `on_ask_channel_missing: maybe` | `expected on_ask_channel_missing (fail, warn), got "maybe"` | E020 |
| `interaction_max_depth` или `interaction_max_cost_usd` не число нужного вида (`-1`, `1.5` для глубины, строка, слово) | ошибка чтения значения, как у `max_tokens` и `max_cost_usd` | ошибка парсера |
| `interaction_timeout` не строка в кавычках | ошибка чтения значения, как у `timeout` | ошибка парсера |
| `interaction_timeout: "soon"`, `"-5s"` или `"${T:-3m}"` | `invalid interaction_timeout "soon"`, причина разбора длительности, имя узла или workflow | C122 |

Для перечислений сообщение называет поле, пишет записанное слово и перечисляет допустимые значения (ФТ-1); у `interaction` сегодня то же. Документ студии (JSON) с недопустимым значением перечисления отвергается при декодировании сообщением, которое называет поле и перечисляет допустимые значения; число с минусом, дробная глубина и нечисловое значение отвергаются там же. YAML-двойник отвергает те же записи своей схемой и проверкой реестра.

C122 проверяет два поля: `timeout` узлов `agent` и `judge` (положительная длительность Go после подстановки `${VAR:-значение}`) и `interaction_timeout` на `agent`, `judge`, `human` и workflow (длительность Go не меньше нуля, подстановка `${…}` не применяется, ноль допустим). Серьёзность — ошибка, как у `timeout`; для `interaction_timeout` это существующий код, а не новый.

### Предупреждения

Все новые диагностики компиляции — предупреждения (НФТ-9). Компиляция `.bot`, получившего любое из них, завершается успехом.

| Код | Серьёзность | Когда | Положение |
|---|---|---|---|
| C362 | предупреждение | текст `agent` или `judge` упоминает `ask_user`, а его эффективный `interaction` равен `none` (ФТ-12) | свойство узла `system:` или `user:` с упоминанием |
| C363 | предупреждение | поле ответчика записано там, где его не читает ни один узел (таблица «Когда режим читает поле») | строка самого поля |

Коды выданы как свободные после последнего занятого в перечне кодов (C361): C362 и C363. Номер C359 не занимается — перечень кодов оставляет его за следующим кодом upstream (ОВ-2.1). В `docs/references/diagnostics.md` их строки стоят рядом со строкой C271, в каталоге диагностик у каждого есть заголовок и строка исправления.

#### C362 — текст называет `ask_user`, а interaction выключен

Условия, все вместе:

- узел `agent` или `judge`; `human`-узел никогда не имеет эффективного `none`, а у `router`, `tool`, `compute` interaction нет;
- эффективный `interaction` равен `none`: у узла нет `interaction` или он `none`, и workflow не задаёт режим или задаёт `none`. Унаследованный от workflow `none` считается `none`; унаследованный `llm`, `llm_or_human`, `human`, `async`, `review`, `human_or_host` предупреждения не даёт;
- в тексте узла есть упоминание `ask_user` (правило обнаружения упоминания — в таблице этого раздела).

Результат: ровно одно предупреждение на узел, даже если упоминание есть и в `system`, и в `user`. Сообщение:

```text
agent "planner" names ask_user in its user prompt, but its interaction is none — no ask_user tool is registered for it, so the instruction cannot be followed: set interaction (llm, llm_or_human or human) on the node or the workflow, or remove the mention
```

Вместо `agent` стоит вид узла, вместо `user` — свойство или оба (`system and user prompts`). Исправление в каталоге: «Set `interaction:` on the node or the workflow to `llm`, `llm_or_human` or `human` so the node gets `ask_user`, or remove the mention — with `interaction: none` the agent has no such tool».

C362 и C271 не пересекаются: C271 требует `interaction`, отличного от `none`, на четырёх backend’ах без `ask_user`; C362 требует `none`. C271 остаётся без изменений.

Правило обнаружения упоминания (определение — глоссарий, «Упоминание `ask_user`»):

| Вопрос | Правило |
|---|---|
| Какие тексты | `system` и `user` узла: объявленный `prompt`, текст в самом свойстве и текст из `{{include "файл"}}`; `interaction_prompt` не входит, это системный промпт ответчика |
| Что считается упоминанием | подстрока `ask_user`, с учётом регистра, в тексте после раскрытия `{{include}}` и подстановки параметров группы |
| Выражения `{{…}}` | исключаются из поиска: узел с именем `ask_user_helper` в ссылке `{{outputs.ask_user_helper.x}}` упоминанием не является |
| Нерешённая ссылка | `{{vars.*}}`, `{{input.*}}`, `{{outputs.*}}` и прочие значения времени исполнения не подставляются и не раскрываются; текст в них не виден, упоминания нет, диагностики нет |
| Файл `{{include}}` не читается | C055, как сегодня; C362 судит по тексту, который остался |
| Промпт не объявлен | C003, как сегодня; текста нет, упоминания нет |
| Что не видно вовсе | файлы инструкций репозитория (`ambient_context`), skills, память, текст протокола, который движок добавляет к промпту сам |

Проверка во время исполнения (ФТ-11, часть 10) видит отрендеренный текст и применяет то же определение упоминания (ОВ-2.3). Ссылка, не раскрытая при компиляции, но давшая при запуске текст с `ask_user`, попадает под проверку исполнения, а не под C362.

Что проверка не делает: не читает комментарии `.bot` вне текстов промптов, не разбирает смысл фразы («не вызывай `ask_user`» тоже упоминание), не учитывает список `tools:`. Ложное срабатывание снимается так же, как исправляется настоящее: правкой текста или режима.

#### C363 — поле ответчика, которое ничто не читает

Для каждого поля, записанного на узле, условия чтения проверяются по таблице «Когда режим читает поле» с эффективным режимом и эффективным уровнем контекста узла. Не читается — одно предупреждение на поле. Для поля, записанного на workflow, предупреждение выдаётся, если значение workflow не читает ни один узел: узел читает значение workflow, когда его режим и уровень читают поле и узел не перекрывает значение своим. Значения, унаследованные от workflow, предупреждения на узле не вызывают: автор их на узле не писал.

Сообщение называет вид и имя узла (для workflow — имя workflow), поле, значение и причину:

```text
human "escalate" declares interaction_max_depth: 8, but a human node answers once and has no chain of auto-answers — nothing reads it: remove it
agent "worker" declares interaction_max_cost_usd: 1, but its interaction is human — only llm and llm_or_human run an answerer: remove it, or set the interaction that reads it
agent "worker" declares interaction_timeout: "60s", but its interaction_context is digest — the answerer makes one call and the ceiling applies at agent only: remove it, or set interaction_context: agent
```

Причина называется первой из применимых: режим не читает поле; `human`-узел не имеет цепочки (глубина) или канала (`on_ask_channel_missing`); уровень не `agent` (стоимость, время). Исправление в каталоге: «Remove the field, or set what reads it: `interaction: llm` or `llm_or_human`; the cost and time ceilings also need `interaction_context: agent`; the depth ceiling and `on_ask_channel_missing` belong to `agent` and `judge` nodes».

Прецедент приёма — C313: значение принимается, а режим его отбрасывает, и вместо тихого пропуска стоит предупреждение (НФТ-9; философия «предупреждать, а не отвергать»). Отличие: C313 судит `system` и `model` `human`-узла, C363 — поля ответчика на любом узле и на workflow; одно поле под оба кода не попадает.

### Что компилятор не проверяет

| Случай | Почему не проверяется |
|---|---|
| `interaction_context: agent` на узле с backend’ом, отличным от `claw` | деградация к `digest` громкая во время исполнения (ФТ-6); backend часто определяется запуском |
| недоступность канала `ask_user` | решается исполнением по закрытому перечню ФТ-9 (часть 10) |
| `interaction_model` другого провайдера, чем у backend’а | решает часть 5 (ОВ-1.8) |
| пустое пересечение `tools:` узла со списком чтения | не ошибка: ответчик запускается без инструментов (ОВ-1.1) |
| `interaction_max_cost_usd` и `interaction_timeout` больше разумного | потолок без верхней границы: значение автора не заменяется |

### Связь с существующими проверками

| Проверка | Как соотносится |
|---|---|
| C018: `human` с `interaction: llm` или `llm_or_human` требует `model` или `interaction_model` и `output` | не меняется; `interaction_context: agent` на `human`-узле без `model` и `interaction_model` получает ту же ошибку C018, а не новую; при режиме, не читающем поле, `interaction_context` получает C363 |
| C245: `human` с `llm_or_human` или `review` в теле параллельной ветви — ошибка | не меняется, пять полей её не смягчают; в ветви ответчик работает только у `human` с `llm` ([архитектура](architecture.md), «Параллельные ветви») |
| C271: синхронный `interaction` на `codex`, `kimi`, `grok`, `opencode` | не меняется, с C362 не пересекается |
| C313: отбрасываемые поля `human`-узла | образец приёма; не меняется |
| C122: неверная длительность | расширен на `interaction_timeout` |
| C315: настройка прогона из окружения | не расширяется: `interaction_timeout` окружение не читает |
| C055, C003, C004: include, ссылка на промпт, шаблон | не меняются; C362 судит по тому, что раскрыто |

### Почему недопустимое значение — ошибка, а остальное — предупреждения

ФТ-1 требует ошибки компиляции для недопустимого значения `interaction_context`; НФТ-9 требует, чтобы новые диагностики были предупреждениями. Противоречия нет: НФТ-9 относится к новым кодам диагностик (C362, C363) и к семантическим правилам — записи, которая читается, но не действует, и упоминанию. Запись, которую нельзя прочитать как значение поля, отвергается существующим кодом чтения значений: философия проекта оставляет жёсткую ошибку для того, что действительно непоследовательно. Приёмка НФТ-9 проверяется на записях, которые читаются.

## Слои

| Слой | Что добавляется |
|---|---|
| Реестр свойств DSL | пять свойств в наборах `agent`/`judge` (общий разбор), `human` и `workflow`, строки — в разделе «Строки реестра»; из реестра строятся справочники, схема автора, подсказки редактора и списки студии |
| Парсер | свойства читаются как обычные идентификаторы свойств: в списке зарезервированных слов лексера новых слов нет, бот с узлом или полем схемы под таким именем продолжает компилироваться; перечисления читаются так же, как `interaction`, число — как `max_cost_usd`, строка — как `timeout` |
| AST | у узлов `agent`, `judge`, `human` и у workflow — значение и признак «задано» для каждого поля |
| JSON-кодирование AST | ключи называются как поля DSL; не задано — ключа нет, `0` записывается; перечисления кодируются словами реестра |
| YAML-двойник | ключи называются как поля DSL; читается через разбор `.bot`, пишется явными строками |
| IR | у узла собственные значения с признаком «задано», у workflow свои; IR не сворачивает workflow в узел и хранит одно правило эффективного значения |
| Проверки IR | расширение C122, C362, C363; C018 и C271 не меняются |
| Обратная печать `.bot` | поле печатается, когда задано, в порядке: `interaction_context`, `interaction_max_depth`, `interaction_max_cost_usd`, `interaction_timeout`, `on_ask_channel_missing`, после `interaction_model` у узла и после `interaction` у workflow; число — кратчайшей десятичной записью, `0` печатается |
| Групповое разворачивание | особого кода нет: члены группы клонируются целиком, строка `interaction_timeout` проходит ту же подстановку параметров, что любая строка |
| Студия: сгенерированный реестр | пять имён в списках свойств четырёх видов, перечисления `interaction_context` и `on_ask_channel_missing`; список зарезервированных слов не меняется |
| Студия: типы документа | пять необязательных ключей на `agent`, `judge`, `human` и workflow; типы перечислений выводятся из сгенерированного реестра |
| Студия: формы | поля в существующих формах узла и настроек workflow; нового экрана нет |
| Справочники | таблицы свойств генерируются из реестра; машинная грамматика и прозаический перечень свойств `human`-узла правятся вместе с реестром |

### Порядок печати

Порядок печати закреплён, чтобы разбор и обратная печать были взаимно обратными: `.bot`, прочитанный и напечатанный, читается в ту же программу, а второй проход печати ничего не меняет.

### Студия

- Форма узла показывает поля в блоке, который уже появляется при `interaction: llm` или `llm_or_human`. У `agent` и `judge` — все пять, у `human` — уровень контекста, стоимость и время: глубины и канала у него нет.
- Форма настроек workflow показывает все пять рядом с «Default Interaction».
- Пустое поле формы — «не задано»: ключ удаляется. Введённый `0` — значение, ключ остаётся; форма не подменяет `0` на «не задано».
- В подсказке поля стоит значение по умолчанию из таблицы; в списке уровней и политики — допустимые слова реестра.
- Поля, которых форма не показывает (глубина и канал у `human`-узла), сохраняются в документе без изменения.

## Строки реестра

Каждая строка — свойство реестра: имя, форма значения, допустимые слова, описание. Описания английские, как у соседних свойств: они попадают в справочники и подсказки.

Для узлов (`agent`, `judge`, `human`), рядом со свойством `interaction_model`:

| Свойство | Форма | Допустимые слова | Описание |
|---|---|---|---|
| `interaction_context` | перечисление | `none`, `digest`, `agent` | Context the llm / llm_or_human answerer gets: none (the questions and the system prompt, the default), digest (plus the node's task and the tail of its history) or agent (plus read-only tools and a fork of the node's session); the node's value overrides the workflow's |
| `interaction_max_depth` | целое | — | Ceiling on the chain of consecutive auto-answers of one node execution: N admits N+1 in a row (default 5, the former constant, so six; 0 lifts the ceiling); the node's value overrides the workflow's |
| `interaction_max_cost_usd` | число | — | Ceiling in USD on the spend of one answer at interaction_context: agent (default 0.50; 0 lifts the ceiling); the node's value overrides the workflow's |
| `interaction_timeout` | строка, одно слово | длительность Go | Ceiling on the duration of one answer at interaction_context: agent, a quoted Go duration such as "180s" (the default; "0" lifts the ceiling); the node's value overrides the workflow's |
| `on_ask_channel_missing` | перечисление | `fail`, `warn` | What an agent or judge on interaction llm / llm_or_human does when its native ask_user channel is unavailable and its own text names ask_user: fail (the default) ends the node with a typed error before the CLI starts, warn lets it run; the node's value overrides the workflow's |

Для workflow, после свойства `interaction`: те же имена, формы и допустимые слова; описания такие:

| Свойство | Описание |
|---|---|
| `interaction_context` | Default interaction_context for the run's nodes that do not set one |
| `interaction_max_depth` | Default ceiling on the chain of auto-answers for the run's nodes that do not set one: N admits N+1 in a row (0 lifts the ceiling) |
| `interaction_max_cost_usd` | Default ceiling in USD on one answer at interaction_context: agent for the run's nodes that do not set one (0 lifts the ceiling) |
| `interaction_timeout` | Default ceiling on the duration of one answer at interaction_context: agent, a quoted Go duration, for the run's nodes that do not set one ("0" lifts the ceiling) |
| `on_ask_channel_missing` | Default for the run's agent and judge nodes that do not set one: fail ends the node with a typed error when ask_user is unavailable and its text names it, warn lets it run |

В справочниках строки читаются так: перечисление — «one of `none`, `digest`, `agent`» и «one of `fail`, `warn`», целое — «int», число — «number», строка — «string».

## Справочники и проверки, которых это касается

Генерируются из реестра, руками не правятся; реализация регенерирует их и проверяет шлюзом справочников:

- таблицы свойств `agent`, `judge`, `human`, `workflow` в справочнике свойств и в справочнике грамматики;
- сгенерированный модуль студии: пять имён в списках свойств четырёх видов; перечисления `interaction_context` (`agent`, `digest`, `none`) и `on_ask_channel_missing` (`fail`, `warn`); слова `digest` и `warn` появляются в общем списке значений; список зарезервированных слов не меняется.

Правятся руками вместе с реестром, потому что держатся проверкой соответствия реестру:

- машинная грамматика: в продукциях свойств `agent`/`judge` и `human` после `interaction_model`, в членах workflow после `interaction`:

```text
"interaction_context" ":" interaction_context_mode NEWLINE
"interaction_max_depth" ":" INT_LIT NEWLINE
"interaction_max_cost_usd" ":" NUMBER_LIT NEWLINE
"interaction_timeout" ":" str_value NEWLINE
"on_ask_channel_missing" ":" ask_channel_mode NEWLINE
```

и две продукции значений: `interaction_context_mode = "none" | "digest" | "agent" ;` и `ask_channel_mode = "fail" | "warn" ;`;

- прозаический перечень свойств `human`-узла в справочнике грамматики.

Затрагиваемые проверки (файлы — в `sources.md`, раздел части 2):

| Проверка | Что должно выполняться |
|---|---|
| соответствие парсера и реестра в обе стороны, по формам и профилям | каждое новое свойство читается во всех видах, где оно перечислено, и отвергается в остальных |
| свежесть сгенерированных справочников и модуля студии | регенерация даёт файлы без расхождений |
| соответствие машинной грамматики реестру | продукции свойств и значений совпадают с реестром |
| справочник автора и схема автора | поля описаны и принимаются схемой в обоих профилях |
| каталог диагностик | у C362 и C363 есть заголовок и строка исправления |
| документация диагностик | у каждого кода ровно одна строка в справочнике диагностик |
| грамматика верхнего уровня | не затрагивается, но проходит |
| блоки `iter` в документации | компилируются все блоки `iter` дерева `docs/`, включая эту папку; примеры с новыми полями пишутся блоками `text`, пока полей нет в парсере |
| соответствие перечислений JSON реестру | слова `interaction_context` и `on_ask_channel_missing` в кодировании совпадают со словами реестра |
| обратная печать и фикстура YAML-двойника «каждый вид» | поля печатаются и читаются обратно; записанная форма фикстуры обновляется вместе с ней |

## Примеры

Блоки примеров — `text`, а не `iter`: в дереве `docs/` компилируются все блоки `iter`, а парсер новых полей до реализации не знает.

### Допустимые записи

Узел с полным набором полей:

```text
schema plan_output:
  summary: string

prompt plan_task:
  Draft the migration plan. If a fact is missing, ask with ask_user.

agent planner:
  model: "anthropic/claude-sonnet-4-6"
  backend: "claw"
  tools: [read_file, grep, glob]
  user: plan_task
  output: plan_output
  interaction: llm_or_human
  interaction_context: agent
  interaction_max_depth: 8
  interaction_max_cost_usd: 0.25
  interaction_timeout: "90s"
  on_ask_channel_missing: warn

workflow plan_run:
  entry: planner
  planner -> done
```

Предупреждений нет: режим `llm_or_human` и уровень `agent` читают все пять полей.

Уровень workflow, перекрытие узлом и явный ноль:

```text
schema verdict:
  approved: bool

prompt review_task:
  Review the change and decide.

prompt escalate_text:
  A release gate needs a decision.

agent reviewer:
  model: "anthropic/claude-sonnet-4-6"
  backend: "claw"
  tools: [read_file, grep, glob]
  user: review_task
  output: verdict
  interaction_context: agent
  interaction_max_cost_usd: 1
  interaction_timeout: "0"

human escalate:
  output: verdict
  instructions: escalate_text
  model: "anthropic/claude-sonnet-4-6"

workflow release:
  entry: reviewer
  interaction: llm_or_human
  interaction_context: digest
  interaction_max_depth: 7
  on_ask_channel_missing: warn
  reviewer -> escalate
  escalate -> done
```

Эффективные значения (читает ли узел поле — в скобках):

| Узел | `interaction` | `interaction_context` | `interaction_max_depth` | `interaction_max_cost_usd` | `interaction_timeout` | `on_ask_channel_missing` |
|---|---|---|---|---|---|---|
| `reviewer` | `llm_or_human` (workflow) | `agent` (узел перекрывает workflow) | `7` (читает) | `1` (читает) | `"0"`, потолка нет (читает) | `warn` (читает) |
| `escalate` | `llm_or_human` (workflow) | `digest` (workflow) | `7` (не читает: у `human` нет цепочки) | `0.50` (не читает: уровень `digest`) | `"180s"` (не читает: уровень `digest`) | `warn` (не читает: у `human` нет канала) |

Предупреждений нет: на `reviewer` записанные поля читаются, на `escalate` ничего не записано, а значения workflow читает хотя бы один узел.

### Недопустимые записи и предупреждения

| Запись | Результат |
|---|---|
| `interaction_context: everything` | ошибка E020: `expected interaction_context (none, digest, agent), got "everything"` |
| `on_ask_channel_missing: maybe` | ошибка E020 с перечислением `fail, warn` |
| `interaction_max_depth: 1.5` | ошибка чтения значения: ожидается целое |
| `interaction_timeout: "soon"` | ошибка C122: не длительность |
| `interaction_timeout: "${T:-3m}"` | ошибка C122: подстановка окружения не применяется |
| `agent` с `user: "…call ask_user…"` и без `interaction` у узла и workflow | предупреждение C362, компиляция успешна |
| `agent` с `interaction: human` и `interaction_max_cost_usd: 1` | предупреждение C363: режим не запускает ответчика |
| `agent` с `interaction: llm_or_human`, `interaction_context: digest` и `interaction_timeout: "60s"` | предупреждение C363: потолок времени действует на уровне `agent` |
| `human` с `interaction: llm_or_human`, `interaction_context: agent`, без `model` и `interaction_model` | ошибка C018, как сегодня |
| workflow с `interaction_max_depth: 8`, где ни один узел не запускает ответчика | предупреждение C363 на строке поля workflow |

## Таблица приёмки

Уровни проверки: парсер, реестр и справочники, IR (компиляция и эффективное значение), обратная печать с проходом туда и обратно, JSON и YAML-двойник, студия, каталог ботов. План тестов целиком — часть 12; здесь — что проверяется контрактом.

| Требование | Уровень | Вход | Ожидаемый результат |
|---|---|---|---|
| ФТ-1 | парсер | `interaction_context` с каждым из `none`, `digest`, `agent` на `agent`, `judge`, `human`, workflow; слово и слово в кавычках | читается без ошибок |
| ФТ-1 | парсер | `interaction_context: everything` | ошибка E020, сообщение перечисляет `none`, `digest`, `agent` |
| ФТ-1 | IR | узел без поля, workflow без поля | эффективный уровень `none` |
| ФТ-1 | IR | узел `digest`, workflow `agent`; узел `none`, workflow `agent`; узел без поля, workflow `agent` | `digest`; `none`; `agent` |
| ФТ-1, НФТ-1 | обратная печать | `.bot` с полем на узле и на workflow | печать и повторное чтение дают ту же программу; порядок печати закреплён |
| ФТ-1 | JSON, YAML-двойник | недопустимое слово | отвергается с перечислением допустимых; допустимое проходит туда и обратно |
| ФТ-7 (поля) | парсер | `interaction_max_depth: 0` и `8`; `interaction_max_cost_usd: 0`, `0.5`, `2`; `interaction_timeout: "0"`, `"90s"` | читаются; `0` сохраняется как записанное значение |
| ФТ-7 (поля) | парсер, JSON | глубина `-1` или `1.5`; стоимость `-1`; время без кавычек | ошибка чтения значения |
| ФТ-7 (поля) | IR | время `"soon"`, `"-5s"`, `"${T:-3m}"`, на узле и на workflow | ошибка C122 |
| ФТ-7 (поля) | IR | нет полей; поля на workflow; поля на узле; `0` на узле при значении на workflow | эффективные `5`, `0.50`, `"180s"`; значение workflow; значение узла; `0` узла перекрывает workflow |
| ФТ-7 (поля), НФТ-1 | JSON | `0` у глубины, стоимости, времени | ключ присутствует после кодирования и декодирования |
| ФТ-7 (поля) | студия | ввод `0`; пустое поле | ключ `0` сохраняется; пустое поле удаляет ключ |
| ФТ-11 (поле) | парсер | `on_ask_channel_missing: fail` и `warn` на узле и на workflow; другое слово | читаются; ошибка E020 с перечислением `fail`, `warn` |
| ФТ-11 (поле) | IR | нет поля; `warn` на workflow; `fail` на узле при `warn` на workflow | эффективные `fail`; `warn`; `fail` |
| ФТ-12 | IR | `agent` с `user`, где `ask_user` стоит в тексте, `interaction` нет нигде | ровно одно предупреждение C362, ошибок нет |
| ФТ-12 | IR | то же с `interaction: llm_or_human` на узле или на workflow | предупреждения нет |
| ФТ-12 | IR | упоминание в объявленном `prompt`, в файле `{{include}}`, в `system`, в `judge`; упоминание в `system` и в `user` одного узла | C362 на каждый такой узел, один на узел |
| ФТ-12 | IR | только ссылка `{{input.ask_user_note}}` или `{{outputs.ask_user_helper.x}}`; упоминание только в комментарии `.bot` вне промпта | предупреждения нет |
| ФТ-12 | IR | `interaction: llm` на `codex` | только C271, C362 нет |
| ФТ-12, НФТ-9 | каталог, документация | коды C362 и C363 | в каталоге есть заголовок и исправление; в справочнике диагностик — ровно одна строка каждого рядом со строкой C271 |
| НФТ-1 | IR, обратная печать | существующие `.bot` без новых полей | та же диагностика, та же программа, печать без изменений |
| НФТ-1 | IR, каталог ботов | боты каталога с `interaction: llm_or_human` | компиляция без новых ошибок; новые предупреждения — только C362 там, где он по смыслу применим (часть 11) |
| НФТ-9 | IR | `.bot` с записью, читающейся, но не действующей, и с упоминанием `ask_user` | оба предупреждения, серьёзность предупреждение, компиляция успешна |
| НФТ-9 | IR | каждое переопределение: `interaction_max_depth: 0`, `interaction_max_cost_usd: 0`, `interaction_timeout: "0"`, `on_ask_channel_missing: warn` | эффективное значение равно записанному, значение по умолчанию не подставляется |
| НФТ-9 | реестр | поиск имён в справочниках и в реестре | каждое переопределение находится поиском; описание называет `0` или `warn` |
| ФТ-1, ФТ-7, ФТ-11 | группа | член группы с каждым из пяти полей; `interaction_timeout: "{{params.t}}"` | поля переходят в экземпляр; параметр подставлен, затем проверен C122 |
| ФТ-1, ФТ-7, ФТ-11 | студия | `iterion dsl spec --write` и проверка шлюза | сгенерированный модуль и справочники без расхождений |
