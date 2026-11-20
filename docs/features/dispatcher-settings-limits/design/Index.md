---
title: Макеты — dispatcher-settings-limits
---

# Макеты — dispatcher-settings-limits

HTML-макеты формы Dispatcher → Settings (панель шириной max-w-3xl поверх страницы Dispatcher). Страницы самодостаточны, открываются без сети; состояние берётся из хэша адреса (#state=имя), переключатель состояний — в верхней полосе «Mockup». Цвета, шрифты, радиусы — только токены студии из `studio-tokens.css`.

- `settings-column-limits.html` — секция «Concurrency & retry»: поле `Max concurrent dispatches` с подсказкой-указателем, таблица `Per-column limits` сразу под ним, остальные поля секции в значениях по умолчанию; за затемнением — страница Dispatcher со сводкой «per-state caps». Состояния: `default` (общая картина: лимиты ready 4 и review 1, глобальный лимит 6), `empty` (пустая таблица с подсказкой, плейсхолдеры), `add-row` (новая пустая строка, ошибка лимита сразу), `add-pick` (выбор имени из списка колонок доски), `add-manual` (ручной ввод `testing`, метка «not on the board»), `warnings` (нет на доске и дубль), `warnings-github` (метка «not in state_mapping» для внешнего трекера), `zero` (значение 0 и строка с пустым лимитом), `loading` (форма не построена), `long` (33 строки, имена колонок длиннее 80 символов). Покрывает ФТ-1, ФТ-2, ФТ-3, ФТ-4, ФТ-5, ФТ-9.
- `settings-retry-and-states.html` — та же панель, прокрученная к полям `Max attempts` с флажком `No limit`, подгруппе `Card states` (`Running state`, `Completed state`, `Failed state` с вариантом `none (disabled)`) и секции «Stall detection» с расширенной подсказкой `Timeout (ms)`. Состояния: `default` (значения введены явно), `attempts-empty` (плейсхолдеры 10, in_progress, review, blocked), `attempts-nolimit` (сохранённое -1, поле неактивно), `states-none` (completed и failed — none), `completed-warning` (предупреждение об eligible-колонке `review`), `stall` (секция «Stall detection»), `error` (сервер отказал при Save, баннер ошибки). Покрывает ФТ-6, ФТ-7, ФТ-8, ФТ-9, ФТ-11.
- `studio-tokens.css` — токены студии (цвета тёмной и светлой тем, шрифты, шкала текста, радиусы, тени), сгенерированы из `studio/src/app.css` скриптом, вручную не правятся; подключены к обеим страницам. Покрывает оформление всех ФТ.
