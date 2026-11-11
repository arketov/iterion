---
title: Источники — llm-or-human-answerer
---

# Источники — llm-or-human-answerer

## Проект

- pkg/backend/model/executor_human.go:54-161 — executeHumanLLMWithSpend: `genOpts.Messages = []api.Message{{Role: "user", ... Text: userText}}`, затем `GenerateObjectDirect[map[string]any]` — один вызов без инструментов
- pkg/backend/model/executor_human.go:174-252 — ExecuteHumanLLMForInteraction: синтетический HumanNode, входом служат только вопросы, `needs_human_input` выделяется из ответа
- pkg/runtime/resume.go:3185 — `const maxInteractionDepth = 5`
- pkg/runtime/resume.go:3252-3298 — handleInteractionLLM и handleInteractionLLMOrHuman; при ошибке `failRunWithCheckpoint(... "interaction LLM for node %q failed: %v")`
- pkg/runtime/resume.go:3309-3450 — reInvokeBackend: ответы подмешиваются во вход узла, сессия возобновляется через `ni.SessionID`
- pkg/runtime/resume.go:2718-2748 — execAutoOrPauseHuman: при сбое LLM-половины «falling back to a human pause»
- pkg/runtime/resume.go:3727-3767 — doPause записывает Interaction через WriteInteraction
- pkg/backend/delegate/claude_code_hooks.go:140-186 — wireAskUserHook; Warn «could not resolve iterion CLI binary path; native ask_user MCP server disabled (falling back to JSON _needs_interaction protocol)» и `return opts`
- pkg/backend/delegate/delegate.go:39-45 — interactionSystemInstruction: `"_needs_interaction": true, "_interaction_questions": {...}`
- pkg/dsl/ir/validate_async_backend.go:51-77 — validateSyncInteractionBackends: C271 как warning для Inert backend’ов
- pkg/dsl/ir/diagnostics_codes.go:287 — `DiagSyncInteractionInert DiagCode = "C271"`
- pkg/dsl/ir/ir.go:243-247 — InteractionFields: Interaction, InteractionPrompt, InteractionModel («model for llm/llm_or_human modes (fallback to Model)»)
- pkg/store/run.go:2700-2730 — type Interaction: поля ID, RunID, NodeID, Kind, RequestedAt, AnsweredAt, Questions, Answers, Turns; поля «кто ответил», «модель», «стоимость» отсутствуют
- pkg/boardcaps/boardcaps.go:25 — `BoardComment = "board.comment"`
- bots/secured-renovacy/main.bot:53-58 — «`interaction: llm_or_human` at workflow scope — every agent / judge can decide on its own to escalate via `ask_user`»
- docs/human-in-the-loop.md:134-173 (через bars) — раздел Interaction modes; строки 163-169: синхронные режимы требуют backend с проведённым `ask_user`; строки 201-203: «Every exchange is persisted to `interactions/<id>.json`»
- docs/philosophy.md:68-90 (через bars) — «Prefer to warn over to reject», «Never silently replace an operator's explicit choice», «A hardcoded constant that bounds user work, with no override, is a defect»
- docs/philosophy.md:314-340 (через bars) — Backend parity: claw ↔ claude_code взаимозаменяемы
- docs/adr/089-session-persist.md:77-110, 243-256 (через bars) — сессия при паузе; при сбое загрузки состояния CLI-сессии «strip `_session_id` … warn + fresh»
- docs/async-interaction.md:130-145 (через bars) — HTTP MCP транспорт ask-user в песочнице; «If the listener fails to bind, the tools are disabled with a loud per-node warning (never silently)»
- docs/persisted-formats.md:511-534 (через bars) — формат interactions/<interaction_id>.json

## Внешние

- https://code.claude.com/docs/en/cli-reference, обращение 11-11-2026 — «`--fork-session` | When resuming, create a new session ID instead of reusing the original (use with `--resume` or `--continue`)»
- https://code.claude.com/docs/en/cli-reference, обращение 11-11-2026 — «`--no-session-persistence` | Disable session persistence so sessions are not saved to disk and cannot be resumed. Print mode only.»
- https://code.claude.com/docs/en/cli-reference, обращение 11-11-2026 — «`--strict-mcp-config` | Only use MCP servers from `--mcp-config`, ignoring all other MCP configurations.»
