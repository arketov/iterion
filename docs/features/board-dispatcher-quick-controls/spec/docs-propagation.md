---
title: Документация — общие документы о быстрых лимитах
---

# Документация — общие документы о быстрых лимитах

Статья говорит, какие документы iterion вне папки фичи описывают новое поведение, какие проверены и не требуют правки и какие снимки экрана устаревают. Правки общих документов входят в ветку фичи и попадают в основную ветку вместе с реализацией.

Дом описания чипов для пользователя и оператора — [dispatcher.md, The saved config](../../../dispatcher.md#the-saved-config). Остальные общие документы называют чип одним-двумя предложениями и ссылаются туда.

## Что проверено поиском

| Запрос | Область | Итог |
| --- | --- | --- |
| Точные `max_concurrent`, `max_concurrent_by_state` | `docs`, прочие Markdown репозитория | Ключи диспетчера — в описании слотов, причине `queued`, Hot-reload, how-to и диаграмме |
| Точные `Max concurrent`, `Column options`, `control bar`, `column header`, `drawer`, `Settings form`, `waiting for a slot` | `docs`, прочие Markdown репозитория | Места изменения лимитов в студии общие документы вне перечисленных ниже не называют |
| По смыслу: где оператор меняет лимиты, лимит колонки на доске, что видно в панели и заголовке колонки, сохранение поверх формы Settings | `docs` | Те же места |
| Входящие ссылки на `dispatcher.md`, `studio-overview.md`, `howto-board-bot.md` | `docs` | Правимое поведение ссылающиеся страницы не пересказывают |
| Разделы, похожие на «The saved config» и «The sidebar» | `docs` | Копий тех же описаний нет |

## Изменённые места

| Место | Что в нём сказано о фиче |
| --- | --- |
| [dispatcher.md, State machine](../../../dispatcher.md#state-machine) | Колонку без записи ограничивает только общий лимит, 0 закрывает колонку; ссылка на чипы |
| [dispatcher.md, Hot-reload](../../../dispatcher.md#hot-reload) | Когда действует лимит из чипа; запуски не отменяются, пауза не снимается, остановленный диспетчер не запускается |
| [dispatcher.md, The saved config](../../../dispatcher.md#the-saved-config), абзац о маске токена | Маска не затирает токен при любом сохранении из студии, а не только из формы |
| [dispatcher.md, The saved config](../../../dispatcher.md#the-saved-config), новые абзацы и таблица | Два чипа, запись одного лимита, «побеждает последнее сохранение», занятость, где чипа нет |
| [studio-overview.md, The sidebar](../../../studio-overview.md#the-sidebar), строка Board | Чипы общего лимита и лимита колонки |
| [studio-overview.md, The sidebar](../../../studio-overview.md#the-sidebar), строка Dispatcher | Чип общего лимита на странице Dispatcher |
| [howto-board-bot.md, Things that go wrong](../../../howto-board-bot.md#things-that-go-wrong), строка «queued — waiting for a slot» | Где поднять каждый из лимитов; колонка `closed` не берёт карточки |

## Не требуют правки

| Документ | Почему |
| --- | --- |
| [studio-overview.md, Scenario 2](../../../studio-overview.md#scenario-2--run-a-card-from-the-board) | Шаги сценария не касаются лимитов, меню `Column options` остаётся |
| [dispatcher.md, Polling tick](../../../dispatcher.md#polling-tick) | Говорит о тике при полном общем лимите, а не о месте изменения; расхождение пункта 4 с диаграммой разобрано в [ТЗ формы Settings](../../dispatcher-settings-limits/spec/docs-propagation.md), М-4 |
| [dispatcher.md, HTTP / WS surface](../../../dispatcher.md#http--ws-surface), таблица | Эндпойнты и их ответы не меняются |
| [howto-board-bot.md, шаг 3](../../../howto-board-bot.md#3-start-a-dispatcher) | Совет открыть Settings перед запуском остаётся верным |
| [native-tracker.md](../../../native-tracker.md) | Меню колонки не меняется, состав заголовка колонки не перечисляется |
| [Диаграмма доски и диспетчера](../../../diagrams/flow-board-dispatcher.md) | Описывает, как диспетчер применяет лимиты, а не где их меняют |
| [visual-editor.md](../../../visual-editor.md) | Однострочные описания страниц, лимиты не названы |
| [ADR 014](../../../adr/014-dispatcher-paused-run-parking.md), [ADR 202](../../../adr/202-the-studio-board-loop-yields-to-a-configured-dispatcher.md) | Решения о слотах и пайплайнах, способа изменить лимит не касаются |
| Навыки бота `whats-next` | Называют типичное значение лимита, а не способ его изменить |
| [byok.md](../../../byok.md), [quotas-and-limits.md](../../../quotas-and-limits.md), [scheduling.md](../../../scheduling.md) | `max_concurrent_runs` и `max_concurrent` расписаний — другие ключи |
| [design-system.md](../../../../studio/docs/design-system.md) | Строка о просмотре с телефона лимиты не описывает |
| [ТЗ формы Settings](../../dispatcher-settings-limits/spec/Index.md) | Описывает форму, которую фича не меняет; его черновики правок общих документов [пересекаются с этой веткой](#пересечение-с-планом-правок-тз-формы-settings) |
| [Карта документов](../../../references/map-docs.md) | Собирается командой проекта из дерева, руками не правится |
| `CHANGELOG.md`, `docs/changelog/` | Собираются из истории коммитов, руками не правятся |

## Пересечение с планом правок ТЗ формы Settings

[План правок формы Settings](../../dispatcher-settings-limits/spec/docs-propagation.md) имеет статус «предложено» и касается тех же мест общих документов. Сами черновики не правятся. При утверждении М-2, М-3, М-6 или М-7 черновик накладывается на нынешний текст, а не заменяет его: упоминания чипов и ссылки на них остаются.

| Место плана | Что пересекается | Цитата «Сейчас» в плане |
| --- | --- | --- |
| М-2, The saved config | Новый абзац о форме встаёт рядом с описанием чипов | Цитаты нет |
| М-3, State machine | В абзаце о слотах есть предложения о колонке без записи, о 0 и о чипах | Устарела |
| М-6, studio-overview, строка Dispatcher | Дальше в той же строке назван чип общего лимита | Заменяемое начало строки не изменилось |
| М-7, howto-board-bot, строка «queued» | Столбец исправления называет чипы и колонку `closed` | Устарела |

## Снимки экрана

Снимки в `docs/images/studio/` не переснимаются. Подписи к ним остаются верными, но на самих снимках нет чипов.

| Снимок | Где встроен | Чего на нём не будет |
| --- | --- | --- |
| `board.png` | [native-tracker.md](../../../native-tracker.md) | Чипа в панели и в заголовках колонок |
| `board-active.png` | [visual-editor.md](../../../visual-editor.md) | Чипа в панели и в заголовках колонок |
| `board-dispatched.png` | [dispatcher.md](../../../dispatcher.md) | Чипа в панели и в заголовках колонок |
| `dispatcher.png` | [dispatcher.md](../../../dispatcher.md), [visual-editor.md](../../../visual-editor.md) | Чипа в панели |
