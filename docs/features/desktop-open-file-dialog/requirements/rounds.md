---
title: Журнал раундов — нативный диалог открытия файла
---

# Журнал раундов — нативный диалог открытия файла

### Раунд 1 — 10-11-2026

Входные данные: карточка этапа native:c4c38d5b-4639-4048-ae93-1b3def6cb42f; исходная формулировка взята из родительской карточки native:9bd7619c-aca9-4840-ac3e-589362239463 (цитата в overview.md).

Исследование (один проход):
- Проект: `cmd/iterion-desktop/bindings.go` — есть SaveTextFile, SaveBinaryFile, PickProjectDirectory, нет OpenFileDialog. Wails v2.14.0 в `go.mod`, `OpenFileDialog` есть в vendor.
- Документация (через bars): Open versus Import copy (studio-overview), Saving a file from the studio (visual-editor), мультисоединения и правило «панель не вызывает window.go» (desktop-architecture), ADR-002.
- Код: сервер принимает и абсолютный путь в `safePathWithin` и сам проверяет вхождение в корень проекта с раскрытием символьных ссылок; `not_workflow_file` отдаётся до чтения файла; `.bot` — единственное расширение (`workflowfile.Extensions`); в облаке `work_dir` пуст.
- Ключевой факт: панель — iframe, `isDesktop()` в ней false, поэтому диалог можно вызвать только из оболочки по сообщению панели; такой канал postMessage уже используется для других сообщений.
- Внешнее: страница Wails по диалогам (URL в sources.md). Прямая загрузка страницы вернула 403, выдержки взяты из результата поиска.

Класс: крупная.

Заданные вопросы: В-1 … В-7 (см. open-questions.md). Ответов пока нет.

Решения, отклонённые альтернативы: пока нет.
