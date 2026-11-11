---
title: Журнал раундов — llm-or-human-answerer
---

# Журнал раундов — llm-or-human-answerer

### Раунд 1 — 11-11-2026

Класс: крупная. Вход раунда: пусто (первый раунд). Цитата владельца взята из тела родительской карточки native:1c427e35-c9c8-4de1-89be-4ac3b86fdf92.

Исследование (один проход), подтверждённые факты:

- Ответчик — один вызов GenerateObjectDirect без инструментов; в Messages идёт только текст вопросов (executor_human.go:95–107, 138). Пути два: human-узел с `llm_or_human` (execAutoOrPauseHuman) и вопрос посреди шага agent/judge (handleInteractionLLM / handleInteractionLLMOrHuman).
- Два пути отличаются реакцией на падение ответчика: на human-узле — деградация к паузе для человека (resume.go:2718–2748), на agent/judge — failRunWithCheckpoint (resume.go:3265, 3287).
- Запись Interaction пишется в doPause (resume.go:3767), автоответ её не создаёт.
- Тихая деградация ask_user: claude_code_hooks.go:147–151 (песочница) и 156–158 (нет бинарника): Warn и return opts без ошибки. JSON-протокол `_needs_interaction` остаётся запасным каналом (delegate.go:39–45).
- C271 охватывает только codex/kimi/grok/opencode (validate_async_backend.go:51–77) и только warning.
- maxInteractionDepth — константа 5 без переопределения (resume.go:3185), что противоречит философии проекта («граница без переопределения — дефект»).
- Боевое использование: bots/secured-renovacy/main.bot задаёт `interaction: llm_or_human` на уровне workflow для агентов claude_code; обратная совместимость обязательна.
- Capability `board.comment` существует (pkg/boardcaps/boardcaps.go:25).
- Внешний факт: Claude Code CLI поддерживает `--resume` и `--fork-session`, `--no-session-persistence` делает сессию невозобновляемой (источник и дата — в sources.md).

Вопросы владельцу: В-1 … В-8 (см. open-questions.md). Ответов ещё нет.

Отклонённых альтернатив нет. Новые источники записаны в sources.md.
