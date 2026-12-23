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
- docs/philosophy.md, раздел «Backend doctrine», и docs/adr/178-claw-is-the-only-harness.md — `claw` единственный harness, `claude_code` заморожен: новых возможностей не получает
- docs/adr/089-session-persist.md:77-110, 243-256 (через bars) — сессия при паузе; при сбое загрузки состояния CLI-сессии «strip `_session_id` … warn + fresh»
- docs/async-interaction.md:130-145 (через bars) — HTTP MCP транспорт ask-user в песочнице; «If the listener fails to bind, the tools are disabled with a loud per-node warning (never silently)»
- docs/persisted-formats.md:511-534 (через bars) — формат interactions/<interaction_id>.json
- pkg/backend/model/executor_build_task.go:1460 — `InteractionEnabled:    f.interaction != ir.InteractionNone,`
- pkg/backend/delegate/mcp_board.go:28-35 — refuseBoardWithoutServer: возвращает `&ErrCapabilityUnsupported{Capability: "board.* capabilities (no iterion binary can serve the board MCP server ...)"`; коммит 85b4de826 «fix(desktop): serve __mcp-board from the desktop binary and refuse board nodes with no server»
- pkg/backend/delegate/async_capability.go:18 — `type ErrCapabilityUnsupported struct`
- pkg/backend/delegate/claude_code_hooks.go:189-199 — askUserSandboxHTTPServer: `if task.AskUserHTTPEndpoint == "" || task.AskUserRunToken == "" { return nil }`
- pkg/backend/delegate/claude_code.go:1425 — комментарий: writes the store.TurnCheckpoint that anchors a FORK (`claude --resume <id> --fork-session`)
- pkg/backend/model/claw_backend.go:251 — `result.SessionID = task.SessionID` (механизм форка сессии для claw в коде не обнаружен)
- pkg/runtime/engine_events.go:22-39 — emitBranch: «when the executor implements SecretScrubber, the event and its console line carry the redacted copy ... the data the engine reads back — checkpoint, interaction records — keeps the values»
- pkg/backend/model/executor.go:863 — `func (e *ClawExecutor) ScrubOutput(output map[string]any) map[string]any`
- pkg/dsl/ir/compile.go:1402-1410 — human с interaction llm/llm_or_human/review требует `model` или `interaction_model`
- pkg/store/event.go:70-78 — EventHumanInputRequested = "human_input_requested", EventInteractionAnswered = "interaction_answered"
- pkg/backend/backendcaps/registry.json — вердикты: `interaction-sync` — claude_code shipped, claw shipped, pi partial, codex/kimi/grok/opencode inert; `session-id-resume` — claude_code shipped, claw inert, pi shipped; evidence validate_async_backend.go:50, executor_retry.go:520
- pkg/backend/model/executor_persist.go:23-30 — `clawPersistEnvelope{Version, SessionID, Slot, Fingerprint, Messages []api.Message}`: сохранённый транскрипт сессии `claw`; executor_persist.go:61-64 — `SessionResumeCapability` для `session: persist`
- pkg/dsl/ir/validate_async_backend.go:32-50 — комментарий: ask_user проведён для claude_code (нативный MCP-сервер), claw (внутрипроцессный реестр) и pi (встроенное RPC-расширение); codex/kimi/grok/opencode получают только текст протокола в промпте
- pkg/backend/delegate/delegate.go:36-64 — interactionSystemInstruction (JSON-протокол) и asyncInteractionSystemInstruction (называет `ask_user_async`, `await_answers`, блокирующий `ask_user`; добавляется для `interaction: async`)
- bots/dep-update-guard/main.bot:859 — `interaction: llm_or_human`; bots/secured-renovacy/main.bot:4790 — `interaction: llm_or_human`

## Внешние

- https://code.claude.com/docs/en/cli-reference, обращение 11-11-2026 — «`--fork-session` | When resuming, create a new session ID instead of reusing the original (use with `--resume` or `--continue`)»
- https://code.claude.com/docs/en/cli-reference, обращение 11-11-2026 — «`--no-session-persistence` | Disable session persistence so sessions are not saved to disk and cannot be resumed. Print mode only.»
- https://code.claude.com/docs/en/cli-reference, обращение 11-11-2026 — «`--strict-mcp-config` | Only use MCP servers from `--mcp-config`, ignoring all other MCP configurations.»
