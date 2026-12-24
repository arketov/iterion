---
title: Источники — нативный диалог открытия файла
---

# Источники — нативный диалог открытия файла

## Проект

- cmd/iterion-desktop/bindings.go:120-175 — SaveTextFile и SaveBinaryFile: `wruntime.SaveFileDialog`, при отмене возвращается "" без ошибки
- cmd/iterion-desktop/bindings.go:537-547 — PickProjectDirectory: `wruntime.OpenDirectoryDialog`, отмена → ""
- cmd/iterion-desktop/connections.go:54-61 — `activeConn{id, kind "local"|"cloud", serverURL, ...}`: поля пути проекта нет
- go.mod:138 — `github.com/wailsapp/wails/v2 v2.14.0`
- vendor/github.com/wailsapp/wails/v2/pkg/runtime/dialog.go:44-52 — `OpenFileDialog(ctx, OpenDialogOptions) (string, error)`; DefaultDirectory должен существовать, иначе ошибка
- vendor/github.com/wailsapp/wails/v2/pkg/runtime/dialog.go:35-37,46-48 — `if !fs.DirExists(dialogOptions.DefaultDirectory) { return "", fmt.Errorf("default directory '%s' does not exist", ...) }` (чтение 11-11-2026)
- pkg/server/server_files.go:477-540 — safePath/safePathWithin: абсолютный путь принимается как есть, раскрытие символьных ссылок самого длинного существующего префикса, отказ «path escapes working directory»
- pkg/server/server_files.go:542-553 — pathContains сравнивает строки с учётом регистра (HasPrefix)
- pkg/server/server_files.go:598-638 — `not_workflow_file`: имя проверяется до диска, затем проверяется и разрешённый путь
- pkg/dsl/workflowfile/workflowfile.go:9-27 — `Extensions = []string{".bot"}`, `IsWorkflowFile` без учёта регистра
- pkg/server/server_info.go:33-36 — `work_dir` пуст в облаке
- studio/src/lib/desktopBridge.ts:155-166 — `isDesktop()` false в панели
- studio/src/workspace/WorkspaceShell.tsx:404-480 — оболочка принимает сообщения `iterion-pane` и проверяет `e.source` против iframe панели
- studio/src/components/Toolbar/useDocumentFileOps.ts:150-217 — открытие файла, тосты отказов; Import принимает только `.bot`
- studio/src/components/Toolbar/Toolbar.tsx:244-247 — пункты Open… и Import copy from disk…
- studio/src/components/Editor/ProjectFilesPanel.tsx:115-124 — кнопки Open… и Import copy… стартовой панели
- docs/studio-overview.md:75-90 — Open привязывает вкладку, Save перезаписывает; Import copy берёт текст файла с любого места диска, вкладка не привязана
- docs/visual-editor.md:84-118 — Saving a file from the studio: Open… и Import copy
- docs/desktop-architecture.md:39-206 — «A pane never calls window.go»; панели-iframe
- docs/adr/002-desktop-assetserver-proxy.md:1-49 — Wails внедряет runtime только в HTML AssetServer

## Внешние

- https://wails.io/docs/reference/runtime/dialog, обращение 10-11-2026 — «OpenFileDialog(ctx context.Context, dialogOptions OpenDialogOptions) (string, error)»; возвращает выбранный файл, пусто при отмене (выдержка из выдачи поиска; прямая загрузка страницы дала 403)
- https://wails.io/docs/reference/runtime/dialog, обращение 10-11-2026 — «Pattern is a semi-colon separated list of extensions, EG: "*.jpg;*.png"»; «Windows: each FileFilter will show up as a separate entry in the dialog»; «Mac: ... If multiple FileFilters are provided, Wails will use all the Patterns defined» (выдержка из выдачи поиска)
- pkg/server/server_files.go:622-625,657-720 — отказ `not_workflow_file` по имени до проверки пути; ответы открытия возвращают `Path: req.Path` как получено
- studio/src/lib/openInEditorTab.ts:55-57 — `notWorkflowRecentToast`: «Removed from recents, not a workflow file: ${path}»
- studio/src/lib/openInEditorTab.ts:85-130 — `focusExisting` ищет вкладку по `t.params.file === file`; вкладка берёт `result.path || path`, в недавние пишется `path`
- studio/src/components/Toolbar/useDocumentFileOps.ts:158 — `if (result.path) pushRecent(result.path);`
- pkg/server/files_list.go:58 — `fileEntry{Name: it.RelPath, ...}`: список файлов отдаёт путь относительно проекта
- C:/Program Files/Go/src/path/filepath/symlink_windows.go:61 — `toNorm returns the normalized path that is guaranteed to be unique` (Go на Windows нормализует путь в EvalSymlinks; локальный GOROOT, чтение 11-11-2026)

## Пометка о проверке внешних источников

Страница wails.io не открылась ни поиском, ни прямой загрузкой (WebFetch → HTTP 403, обращение 11-11-2026). Обе внешние выдержки выше взяты из выдачи поиска и прямой загрузкой не сверены; локальный код Wails (`vendor/github.com/wailsapp/wails/v2/pkg/runtime/dialog.go:44-52`) подтверждает только сигнатуру `OpenFileDialog`, а примечания про фильтры по платформам остаются непроверенными прямой загрузкой.
