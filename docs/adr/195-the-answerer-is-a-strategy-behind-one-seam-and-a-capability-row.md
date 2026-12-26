# ADR-195 — The answerer is a strategy behind one seam, and a backend joins it by a capability row

- **Status**: Proposed — accepted when the llm-or-human-answerer feature merges; the specification is [architecture](../features/llm-or-human-answerer/spec/architecture.md).
- **Relates to**: [ADR-081](081-async-human-interaction.md) (the interaction modes), [ADR-089](089-session-persist.md) (the conversation a fork starts from), [ADR-161](161-one-resolver-decides-the-credential-a-call-spends.md) (the one credential resolver the answerer reuses), [ADR-178](178-claw-is-the-only-harness.md) (claw is the only harness; claude_code is frozen), [backend capability registry](../backend-capability-registry.md) (the row this decision adds)

## Context

`interaction: llm` and `llm_or_human` answer a node's questions with one direct model call that sees the question text and a system prompt, nothing else. Two callers reach it by different roads: a question raised mid-step by an `agent` or `judge`, and a `human` node. They differ in how a failure of the helper ends (a mid-step failure ends the run with a checkpoint, a `human` node degrades to a pause) and neither leaves a record when the model answered. The feature gives the answerer three context levels — `none`, `digest`, `agent` — where `agent` runs the asking node's own backend with read-only tools in a fork of its conversation. A level that depends on the backend must not cost the engine an `if` on a backend name for every backend that joins, and a backend that does not serve it must degrade, loudly, not fail the node.

## Decision

1. **One seam, three strategies.** The answerer is a strategy behind one contract — request in (run, node, entry, chain depth, questions, answer shape, mode, level, model, the node's task, a reference to its session, the working copy, ceilings), result out (outcome, answers, spend, model, context marks, reason). It lives in `pkg/backend/model` beside the existing answerer; the engine reaches it as an optional capability of its executor, as it reaches the other optional executor capabilities. `none` is the existing call, untouched; `digest` is the same call with the node's task and the tail of its history; `agent` is a dispatch on the asking node's backend.
2. **One path for both callers.** A mid-step question and a `human` node go through the same steps: question key, chain-depth ceiling, record lookup, level and rung, the answerer, spend booking, then either an `auto_answer` record with its event and console line, or an escalation pause carrying the attempt. The callers keep only what is theirs: re-invoking the asking node with the answers in its own session, or taking the answers as the `human` node's output.
3. **A capability row, not a backend name.** A cell `interaction-answerer-agent` (axis `interaction`) in the backend capability registry says whether the `agent` level runs on a backend: `shipped` on `claw`, `typed-refused` on `claude_code` (frozen, ADR-178), `inert` on `pi`, `codex`, `kimi`, `grok`, `opencode`. A backend that is not in the registry reads as not offering it. The dispatcher reads the cell and nothing else about the backend's identity; the adapter answers the one backend-specific question, "can the conversation that asked be forked", with a code.
4. **A degradation ladder with closed codes.** Per answer, at the `agent` level only: a `human` node (`human_node`), then a backend without the cell (`backend_unsupported`, no tools, one call), then the adapter's probe (`no_transcript`, tools kept, digest instead of the fork). The first hit decides, one code per answer, and the engine emits `interaction_context_degraded` before the answerer starts. Nothing below `digest`: a failure after that is the answerer failing.
5. **The model follows the node, the credential follows the route.** `interaction_model`, else the asking node's model; a `human` node keeps `model` first. At `none` and `digest` the call is the direct generation it is today. At `agent` on a backend with a `shipped` cell the answerer rides the route that served the question, resolved by the same resolver as the node's own call, in the same place (host or sandbox); every other rung is a direct call. No credential of its own, no fallback chain of its own.
6. **Read-only, forked, same place.** A closed set of four read capabilities (read a file, search content, search names, list a directory); no write, no command, no network, no board, no MCP, no `ask_user`; enforced by the composition of the answerer's task. The answerer starts from a fork of the conversation in which the node asked, writes nothing back, and leaves the working copy and sandbox as the node has them.

## Consequences

- A new backend gets the `agent` level by adding its row and an adapter; no engine change. The Nth-variant test is a stub backend that gains the level with a row alone.
- The registry's published cell count (`docs/backend-capability-registry.md`) changes by one cell per backend and is held by a test, so the page is updated in the same change as the row.
- The two callers' failure handling converges on the feature's rule: a failed `llm_or_human` answerer pauses for a human on both; `llm` fails the node on both.
- The credential-planning readers (launch pre-flight, provider allowlist) read the `agent`-level site of an `agent` or `judge` as the node's own route with the answerer's model, and stay direct for the other levels and for `human` nodes.
- `interaction_model` empty on an `agent` or `judge` now falls back to the node's model at every level; the credential walk already assumed it.

## Rejected

- **An `if backend == …` per level in the engine.** Fails the Nth-variant test on the first new backend.
- **Fail the node on a backend without the row.** Rejected for "warn rather than reject": a fielded bot on `claude_code` or `codex` that sets the level keeps answering, on `digest`, and the operator sees why.
- **Build the `agent` level on `claude_code`.** ADR-178 freezes the bridge; a gap there is answered by moving the node to `claw`.
- **The answerer inside the node's session.** Its turns would land in the history the node continues from, so the node would not continue as if the answerer had not been there.
- **A second credential path for the answerer.** It would be a second place a secret is read and a second thing to seal for a cloud run.
