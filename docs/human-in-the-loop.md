# Human in the loop

Most iterion nodes run unattended. But some decisions want a person —
an approval before a deploy, a missing requirement only a human knows, a
"does this look right?" gate before a merge. Iterion makes that a
first-class, **resumable** part of the graph: a run can pause, wait for a
human (for seconds or for days), and pick up exactly where it left off.

This page covers the `human` node, the seven accepted interaction values, the
form the studio renders, and every way to answer (studio, CLI, HTTP, MCP).

## The `human` node

A `human` node presents **instructions** (rendered markdown) and collects
answers shaped by its **output schema**. When the run reaches it, it
emits `human_input_requested`, writes the question to
`interactions/<id>.json`, and transitions the run to
`paused_waiting_human` — a durable, resumable checkpoint (see
[resume.md](resume.md)).

```iter fragment
human approval:
  instructions: approval_instructions   # a prompt: block, shown as markdown
  output: approval_decision             # the schema → drives the form widgets
  interaction: human                    # default for human nodes (see modes below)
```

The output schema is the form. Each field type maps to a widget:

| Schema field | Widget |
|---|---|
| `string` | text field / multi-line text area |
| `string [enum: "a", "b", …]` | single-select (radio / dropdown) |
| `bool` | Yes / No |
| `int`, `float` | number field |
| `string[]` | repeatable list |

The studio walks the fields one question at a time, with the
`instructions:` markdown pinned above:

![Iterion studio — a human node paused, rendering the interaction form](images/studio/hitl-form.png)

Different field types render their matching widget — a `bool` as Yes / No,
a `string` as a free-text area:

![Human form — a boolean field rendered as Yes / No](images/studio/hitl-form-bool.png)

![Human form — a string field rendered as a text area](images/studio/hitl-form-text.png)

## What the operator is validating — the gate's inbound payload

The output schema is the *answer*. What the gate **receives** is a
separate thing: the engine resolves the node's incoming edges at pause
time (`with { plan: "{{outputs.plan.body}}" }`) and persists the resolved
map on the interaction. The studio renders it read-only above the form,
under **"What you're reviewing"** — on the run console, the pipeline
board, and the kanban card alike.

```iter fragment
dsl: 2

agent draft_plan:
  output: plan_out

human approve_plan:
  instructions: approve_instructions
  output: approval_decision

workflow ship:
  entry: draft_plan
  draft_plan -> approve_plan with {
    plan: "{{outputs.draft_plan.body}}",       ## → shown as markdown
    findings: "{{outputs.draft_plan.report}}", ## → shown as folded JSON
  }
```

This needs **no authoring change**: any gate that already maps data in
gets it. Rendering follows the value's shape — prose as markdown,
objects/arrays as collapsible pretty JSON, an operator upload as a real
preview (image, audio, video) rather than a path.

Declaring an `input:` schema on the gate is optional and only sharpens
two things: the reading order (the author's field order wins over
alphabetical), and the type when the shape is ambiguous — `json` for a
payload that arrived as a JSON string, `file` for a bare path.

```iter fragment
schema review_context:
  plan: string
  findings: json
  mockup: file

human approve_plan:
  input: review_context        ## types the payload; never collected from the operator
  output: approval_decision
```

> **Adding `input:` to an existing gate is a compile-affecting change.**
> Once a node declares an input schema, every `{{input.X}}` reference in
> its prompts is checked against it — an `X` the schema does not declare
> is a hard error (`C034`, *field not found in the node's input schema*). So the
> schema must enumerate **every** key the node's prompts interpolate, not
> just the ones you want typed. Leaving `input:` off keeps the payload
> rendering (inferred from each value's shape) with no such constraint.

Two kinds of key are never repeated as review context:

- **engine-owned plumbing** — queued operator messages, the permission
  marker, ad-hoc attachments, the `ask_user` question, the recovery
  acknowledgement;
- **anything the gate's `instructions:` prompt already interpolates.**
  The engine substitutes `{{input.<key>}}` into the instructions markdown
  shown right above, so a gate written the old way (Nexie's
  `chat_instructions` is literally `{{input.reply}}`) shows that value
  once, not twice.

## Try it — a minimal example

[`examples/human-in-the-loop.bot`](../examples/human-in-the-loop.bot) is
a self-contained demo whose **entry** node is a `human` node, so it pauses
immediately — no LLM, no tools, free to run:

```bash
iterion run examples/human-in-the-loop.bot
# → Status: PAUSED (waiting for human input)

# answer it headless and let it route to done/fail:
iterion resume --run-id <id> \
  --answer environment=staging --answer approve=true \
  --answer reviewer="Ada" --answer notes="LGTM"
```

…or open the run in the studio (`iterion studio`) and fill the form in
the run console.

## Interaction modes

A node's `interaction:` field decides **who answers**. The default for a
`human` node is `human` (always pause); the others let an LLM stand in,
fully or conditionally.

```mermaid
flowchart TD
  Q["A node needs an answer<br/>(human node, or ask_user mid-step)"]
  Q --> MODE{"interaction:"}
  MODE -- "human<br/>(default)" --> H(["pause → paused_waiting_human<br/>a person answers"])
  MODE -- "llm" --> L(["an LLM answers automatically<br/>the run never waits for a person"])
  L -- "answerer fails or<br/>a ceiling is exceeded" --> F(["the node fails"])
  MODE -- "llm_or_human" --> D{"LLM confident?"}
  D -- "yes" --> A(["the LLM's answer is used"])
  D -- "no, or the answerer fails,<br/>or a ceiling is exceeded" --> H
  MODE -- "review" --> R(["companion-driven review &<br/>squash-merge gate"])
  MODE -- "none" --> N(["agent/judge: interaction requests fail<br/>human node: normal human pause"])
```

| Mode | Behaviour | Use it when |
|---|---|---|
| `human` | Pause for a person. | Approvals, gates, anything needing real judgment. |
| `llm` | An LLM answers automatically; the run never waits for a person. An answerer that fails or exceeds a ceiling fails the node. | Unattended pipelines, chat bots that must not stall (e.g. [`examples/clarify/main.bot`](../examples/clarify/main.bot)). |
| `llm_or_human` | The LLM answers when confident. A question it hands over, a failed answerer or an exceeded ceiling pauses for a person. | Cut routine pauses while keeping a human backstop — [what it is good for](#what-llm_or_human-is-good-for-and-what-it-is-not). |
| `review` | A companion LLM walks a reviewer through testing the change, ending in a squash-merge — see [review-merge-gate.md](review-merge-gate.md). | Ship gates. |
| `none` | On `agent`/`judge`, a mid-step interaction request is rejected instead of pausing. An explicit `none` on a `human` node currently follows the normal human-pause path. | Disable interaction capability on LLM nodes; prefer the default `human` value for human nodes. |
| `async` | On `agent`/`judge`, the node posts **non-blocking** questions via `ask_user_async` and keeps working; answers arrive in its node-scoped inbox and an `await_answers` node is the discretionary sync point (**ADR-081**). | Long-running agents that need a clarification without stalling — see [async-interaction.md](async-interaction.md). |
| `human_or_host` | A human gate that also accepts an answer attested by the host application, on a field the manifest's `host_event_field` names (`POST /api/runs/{id}/host-event`); the first source to answer wins. | Chat gates whose answer can come from an action the host completed — see [assistant-dock.md](assistant-dock.md). |

On an `agent` or `judge`, the synchronous modes (`human`, `llm`,
`llm_or_human`, `human_or_host`) depend on a backend whose `ask_user` is
wired — `claw`, `claude_code`, or `pi` on its RPC transport. `codex`, `kimi`,
`grok` and `opencode` have no such tool: the interaction protocol reaches the
model as prompt text only, so the node pauses, or its question reaches the
answerer, only when the model's answer itself carries `_needs_interaction`;
otherwise it completes without asking. **C271** warns when the source names
one of them, and a route the source does not decide (`auto`, a `{{vars.x}}`)
is not screened at compile time. At run time
an `agent` or `judge` under `llm` or `llm_or_human` is checked on the route
that actually serves it: a missing channel is recorded, and a node whose
prompt names `ask_user` is refused before it starts
([when `ask_user` is not there](#when-ask_user-is-not-there)).

Modes are also why the same workflow can run fully autonomously in cloud
mode (LLM answers) and interactively on a desk (human answers) with no
graph changes.

## What `llm_or_human` is good for, and what it is not

Under `llm` and `llm_or_human` a second model — the **answerer** — replies in
the operator's place, to the questions of a `human` node and to an
`agent` or `judge` node's mid-step `ask_user` — the latter not
[inside a parallel branch](#inside-a-parallel-branch). It is as good as what
it is shown, and it does not check the facts behind its own confidence. Five
properties set what it sees and what it may spend; their syntax and
precedence live in [answerer controls](dsl.md#answerer-controls).

The answerer runs on `interaction_model`, else on the asking node's own
model (a `human` node: its `model`, else `interaction_model`).

### What the answerer knows: `interaction_context`

| Level | The answerer sees | What it costs |
|---|---|---|
| `none` (default) | the questions and the system prompt | one model call |
| `digest` | the same, plus the node's rendered task and the latest part of its history that fits the answerer's window | one model call with a larger input |
| `agent` | the node's conversation and, with read-only tools, the run's working copy | a tool loop of several model calls, under the cost and time ceilings |

`digest` reads the history from the node's conversation on a `claw` node. On
every other backend, `claude_code` included, there is no history to read: the
answerer gets the node's task and the questions, and the answer is marked
`history_unavailable`. A `human` node's history is its input.

The additions go into the user message; the system prompt and the answer schema
are those of `none`:

```text
<node_task> … </node_task>
<node_history omitted_messages="37"> … </node_history>
<questions> … </questions>
```

- **Task.** An `agent` or `judge` node's `system:` and `user:` prompts as the
  asking step received them, without what the engine adds around them (the
  reminder of a prior answer, protocol text, an expanded workspace command); a
  node with no `user:` shows its serialized input there. A `human` node shows
  its `instructions:`, rendered once per visit: a question handed to a person
  shows that same text. A `human` node with no instructions sends exactly what
  `none` sends.
- **History.** The conversation the question carries, as the tool loop held
  it: text, tool calls and tool results, without reasoning blocks or the
  unanswered `ask_user` call; an image reads `[image omitted]`. No session file
  is read, and `session: persist` is not needed. A `claw` question with no
  readable conversation — one asked through the JSON fallback protocol — is
  `history_unavailable` too.
- **Window.** The answerer model's input window comes from the model catalogs
  (for a gateway id, `context_window` in `OPENAI_COMPATIBLE_MODELS`), 32 000
  tokens when none knows the model, with 8 192 left to the reply. Whole
  messages are dropped from the oldest end and the answer is marked
  `history_truncated`. The task and the questions are never cut: a request the
  provider then refuses is an answerer failure.
- **Secrets.** The history takes the pass of persisted text before it is
  measured — known secret values become their placeholders, token-shaped ones
  are masked — and the whole request then crosses the model boundary like any
  prompt. The task and the history are written neither to the interaction
  record nor to the auto-answer event; the answerer's `llm_prompt` event
  carries the message, masked as every event.

**`agent` runs on `claw` only.** The answerer starts from the asking node's
conversation and leaves that conversation unchanged. It holds `read_file`,
`grep` and `glob`. On an `agent` or `judge` node they are narrowed to what
the node's own `tools:` grants, so such a node with no `tools:` list gets an
answerer with no tools. A `human` node declares no list and has no
conversation: its answerer gets the digest and all three tools. An answerer
left with no tools answers from the digest request; no degradation is
recorded, and a warning line of the run log says why.
`claude_code` is a frozen bridge ([ADR-178](adr/178-claw-is-the-only-harness.md)) and, like
`pi`, `codex`, `kimi`, `grok` and `opencode`, has no `agent` answerer. A
node that names no backend may resolve to `claude_code`, so pin
`backend: "claw"` when the answerer must read code.

A level that cannot be served is lowered, never turned into a node error,
and the run records `interaction_context_degraded` with the reason:

| Reason | When | What the answerer gets instead |
|---|---|---|
| `human_node` | the question is a `human` node's | the digest and the read tools |
| `no_transcript` | a `claw` question that carries no readable conversation | the digest and the read tools |
| `backend_unsupported` | the backend that served the question has no `agent` answerer | `digest`: no tools |

The lowered `digest` call follows the rules of `digest`: it needs a model a
direct call can resolve and a credential for it. Lowered with
`backend_unsupported`, it carries no node history either: the answer to an
`agent` or `judge` question is marked `history_unavailable`.

### The answerer only reads

At `none` and `digest` it has no tools at all. At `agent` it cannot write or
change a file, run a command, reach the network, use the board or an MCP
server, or ask a question of its own. It takes no codemode, whether the node
declares it or the run turns it on with `--codemode on`. Messages an operator
queues for the run are not delivered to it; they stay queued for the run's
nodes. The node's [permission rules](permissions.md) apply to its reads: a
`deny` refuses the call, and so does a rule that would ask, because the
answerer cannot request an approval.

### Ceilings and their overrides

| Ceiling | Default | Applies to |
|---|---|---|
| `interaction_max_depth` | `5` | consecutive auto-answers within one execution of an `agent` or `judge` node, at any level |
| `interaction_max_cost_usd` | `0.50` | the spend of one answer at `interaction_context: agent` |
| `interaction_timeout` | `"180s"` | the duration of one answer at `interaction_context: agent` |

- `0` lifts a ceiling (`"0"` for the timeout). A value on the node wins over
  one on the workflow, which wins over the default.
- A depth of `N` admits `N+1` auto-answers in a row; a person's answer
  starts the chain again.
- Cost and time ceilings also hold when the `agent` level was lowered.
- An answer that exceeds a ceiling is discarded. `llm_or_human` pauses for a
  person; `llm` fails the node, which can be resumed. Either way the run
  records `interaction_limit_exceeded` naming the ceiling.
- What the answerer spends counts in the run's spend and budget, on top of
  the per-answer ceiling.
- A ceiling is passed only strictly above its value. The cost is counted as
  each model call returns, and the call that crosses it cancels the answer;
  an answerer that reports only when it ends is judged on its total.
- One answer names one ceiling, the first seen. A run being cancelled
  meanwhile is a cancellation: no ceiling, no failure, no pause.

A control written where nothing reads it — under a mode other than `llm` and
`llm_or_human`, a cost or time ceiling below the `agent` context, a depth or
`on_ask_channel_missing` on a `human` node — draws
[C366](references/diagnostics.md) at compile time.

A failed answerer — a provider error, a reply that does not match the
schema, a model the backend cannot run — follows the same split: a pause
under `llm_or_human`, a node error under `llm`. The cause is a warning line of
the run log. A question handed over this way pauses even when the answer's own
spend crossed the run's budget; the budget stops the run at its next check.

### When `ask_user` is not there

For an `agent` or `judge` under `llm` or `llm_or_human`, the native
`ask_user` channel is unavailable in three cases:

| Case | Code |
|---|---|
| `claude_code` outside a sandbox, and no `iterion` binary is found to serve the tool | `no_iterion_binary` |
| `claude_code` in a sandbox, without the ask-user endpoint or the run token | `sandbox_endpoint_missing` |
| `codex`, `kimi`, `grok`, `opencode` | `backend_without_sync_ask` |

The run records `ask_channel_unavailable` and a warning line before the node
starts, once per visit and backend. A node whose own rendered `system:` or
`user:` text names `ask_user` then fails with `CAPABILITY_UNSUPPORTED`
before the CLI starts; set `on_ask_channel_missing: warn` to let it run
instead.

A node whose text does not name the tool runs. Without the tool a question has
one way out, the JSON fallback protocol: the instruction is in the system
prompt, and when the model's answer carries `_needs_interaction` the node
pauses or the answerer takes the question, as its mode says. Nothing makes the
model follow the instruction; when it does not, the node completes without
asking, and the event is what shows that the tool was missing.

`human` nodes and the `async`, `review` and `human_or_host` modes are not
checked. At compile time,
[C365](references/diagnostics.md) warns about a prompt that names `ask_user`
under `interaction: none`, and C271 about the four backends above.

### In the studio

The five controls are fields of the inspector. An `agent` or `judge` node whose
own `interaction:` is `llm` or `llm_or_human` shows all five; a `human` node
under those modes shows the context, the cost and the timeout; the workflow
settings always show all five, next to the default interaction. An emptied
field removes the property, so the node inherits again, while a typed `0` is
written and lifts the ceiling. A property the form does not show stays in the
file.

### Inside a parallel branch

A branch of a `fan_out_all`, `fan_out_each` or `llm multi: true` router does
not take an `agent` or `judge` node's question. A mid-step `ask_user`, or the
fallback protocol, raised there fails the branch whatever the node's
`interaction` mode: no answerer is called and nothing pauses. The error names
the node and the branch, says that a question from the agent is not supported
inside a parallel branch, and tells you to move the node to the trunk, before
the fan-out or after the join. Put any node that may need to ask there.

A `human` node in a branch pauses under `interaction: human` and is answered
under `llm`; `llm_or_human` and `review` are refused there at compile time
([C245](references/diagnostics.md)).

### What gets recorded

The engine journals every question the answerer takes:

- an auto-answer writes an `interactions/<id>.json` record with the masked
  question and answer, the model, the cost and the context level, the
  `interaction_auto_answered` event and a run console line;
- a question handed to a person pauses as usual; the pause record and
  `human_input_requested` also say that the answerer handed it over and,
  after a failure or a ceiling, why, in `handoff_reason`;
- `interaction_context_degraded`, `interaction_limit_exceeded` and
  `ask_channel_unavailable` each have an event and a console line.

An auto-answer is kept before the node uses it: first in the checkpoint, then
in the record, then in the event. A resume, a retry or another replica that
re-runs the node and meets the same question takes the kept answer — no
answerer call, no spend — and writes a missing record or event, so one question
has one record and one event. If the store refuses one of these writes, or the
record cannot be looked up, the node fails with
`interaction answer was not saved`; it never pauses, and `iterion resume` runs
it again ([what the checkpoint preserves](resume.md#what-the-checkpoint-preserves)).

The fields are listed in [persisted formats](persisted-formats.md#interactions),
and `iterion inspect --run-id <id> --events` shows the events. The studio's
event log lists them by type and node, and a question handed to a person is
answered in the run console like any other pause. The engine
posts no comment on a board card; a bot does that
([below](#posting-the-question-and-answer-on-a-board-card)). An automatic
answer is not a human approval.

### Good fit

- Routine clarifications that the node's task or recent history already
  settles (`digest`).
- Questions that reading the repository answers: where something lives, which
  convention the code follows (`agent` on `claw`).
- Unattended pipelines where a wrong answer is cheap and a later test or
  review catches it.
- Fewer routine pauses with a person still behind the answerer, and a journal
  to audit what it answered.

### Poor fit

- Approvals and irreversible actions: use `human`. Nothing verifies the
  answerer's judgement that it is confident.
- Decisions that belong to a person — product choices, money, access,
  credentials.
- Questions that need a command, a test run, the network or a write to be
  answered: the answerer only reads.
- Facts that are neither in the task, the history nor the repository.
- An answer the graph must branch on, review or publish: give it a node of
  its own.
- A `claude_code` node whose questions need the code read: its answerer gets
  `digest` at most.

### The alternative: the answerer as a node of its own

Make the question part of the asking node's **output** and let the graph
route it. No answerer control is involved, the answering node runs on any
backend and model, it may hold whatever tools you grant, and it can share a
session slot with an earlier research node:

```iter fragment
dsl: 2

vars:
  task: string

schema brief:
  notes: string

schema exchange:
  question: string
  answer: string

schema work:
  needs_answer: bool
  question: string
  summary: string

schema open_question:
  question: string

schema ruling:
  answer: string
  needs_human: bool

schema clarification:
  answer: string

prompt research_task:
  Read the code this task touches and write down what matters: {{vars.task}}

prompt implement_task:
  Task: {{vars.task}}
  Research notes: {{outputs.research.notes}}
  Your earlier question: {{input.question}}
  The answer to it: {{input.answer}}

  When a decision is not yours to take, set needs_answer and put one precise
  question in question.

prompt architect_task:
  Answer this question from the code. Set needs_human when a person has to
  decide: {{input.question}}

prompt operator_task:
  Answer the question: {{input.question}}

agent research:
  backend: "claw"
  session: persist
  session_slot: codebase
  tools: [read_file, grep, glob]
  user: research_task
  output: brief

agent implement:
  backend: "claw"
  tools: [read_file, grep, glob, write_file]
  input: exchange
  user: implement_task
  output: work

agent architect:
  backend: "claw"
  session: persist
  session_slot: codebase
  tools: [read_file, grep, glob]
  input: open_question
  user: architect_task
  output: ruling

human operator:
  input: open_question
  instructions: operator_task
  output: clarification

workflow ask_the_architect:
  entry: research

  research -> implement with {
    question: "none",
    answer: "none"
  }
  implement -> architect when needs_answer with {
    question: "{{outputs.implement.question}}"
  }
  implement -> done when not needs_answer
  architect -> operator when needs_human with {
    question: "{{outputs.implement.question}}"
  }
  architect -> implement as clarify(3) when not needs_human with {
    question: "{{outputs.implement.question}}",
    answer: "{{outputs.architect.answer}}"
  }
  architect -> fail
  operator -> implement as clarify(3) with {
    question: "{{outputs.implement.question}}",
    answer: "{{outputs.operator.answer}}"
  }
  operator -> fail
```

Each edge carries what the next node reads: the question to `architect` or
`operator`, the question and its answer back to `implement`. `research` and
`architect` share one conversation through the slot `codebase`. Once the three
clarifications of `clarify(3)` are spent, the bare `fail` edges stop the run.

Prefer this recipe over `interaction_context: agent` when the question
drives the graph, when answering needs more than reading, when it needs
another node's session or another backend, or when a person must take part
by a rule of the graph rather than by the model's choice.

### Posting the question and answer on a board card

Two tool nodes placed after a node that asks under `llm_or_human` (here
named `implement`) turn its
auto-answers into one card comment, with the question, the answer, the model
and the cost. No model runs: the first node reads the
`interaction_auto_answered` events, the second calls `board.issue.comment`
under the `board.comment` capability.

```iter fragment
schema answers_report:
  has_answers: bool
  body: string

schema comment_input:
  body: string

tool collect_answers:
  language: py
  script: |
    import json
    import re
    import subprocess
    import sys

    run_id = {{run.id}}
    store_dir = {{vars.store_dir}}

    argv = ["iterion", "--json", "inspect", "--run-id", run_id, "--events"]
    if store_dir:
        argv += ["--store-dir", store_dir]
    done = subprocess.run(argv, capture_output=True, text=True, encoding="utf-8")
    if done.returncode != 0:
        sys.stderr.write(done.stderr[-2000:])
        raise SystemExit(1)

    blocks = []
    for event in json.loads(done.stdout)["events"]:
        if event.get("type") != "interaction_auto_answered" or event.get("node_id") != "implement":
            continue
        data = event.get("data", {})
        for key, question in data.get("questions", {}).items():
            # An answer comes back under the schema-safe spelling of its key.
            answer_key = re.sub(r"[^A-Za-z0-9_]", "_", key)
            blocks.append(
                "Question: %s\nAnswer: %s\nModel: %s\nCost (USD): %.4f"
                % (
                    question,
                    data.get("answers", {}).get(answer_key, ""),
                    data.get("answerer_model", ""),
                    data.get("answer_cost_usd", 0),
                )
            )

    print(json.dumps({"has_answers": bool(blocks), "body": "\n\n".join(blocks)}))
  output: answers_report

tool comment_card:
  action: board.issue.comment
  params:
    id: "{{vars.card_id}}"
    body: "{{input.body}}"
  input: comment_input
  capabilities: [board.comment]
  timeout: 30s
```

```iter fragment:edges
implement -> collect_answers
collect_answers -> comment_card when has_answers with {
  body: "{{outputs.collect_answers.body}}"
}
collect_answers -> done when not has_answers
comment_card -> done
```

Declare `card_id` (the `native:<id>` of the card) and `store_dir` (default
`""`) in `vars:`. The script reads the run's **local** store: run the
workflow with `worktree: none` and `sandbox: none`, with `python3` and
`iterion` on `PATH`, and pass `store_dir` when the run was launched with
`--store-dir`. A cloud run has no local store: whatever posts the comment
there reads the same events from the run events API.

## Conversational human gates (Nexie & co.)

Bots like **Nexie** ([`whats-next`](../bots/whats-next/)) use `human`
nodes as a back-and-forth: the studio surfaces the question inline in the
run's conversation, you reply in prose, and you can also **queue a message
to the running agent** to steer it mid-step.

![Iterion studio — Nexie's What's Next session: watch panel + conversational human gate](images/studio/whats-next.png)

## Answering a paused run

A `paused_waiting_human` run is resumable from anywhere:

- **Studio** — open the run; the form is in the run console's conversation
  panel. Answer and the run resumes live.
- **CLI** — `iterion resume --run-id <id> --answer key=value` (repeatable)
  or `--answers-file answers.json`. Values are coerced to the schema
  (`"true"` → `bool`, enum membership checked).
- **HTTP** — `POST /api/runs/{id}/resume` with the answers map (this is
  what cloud webhooks and the SDK use), or
  `POST /api/runs/{id}/answer-human` with the answers alone — the same
  resume on the run's recorded workflow, a 409 when the run is not
  `paused_waiting_human`.
- **MCP** — `local_resume` with an `answers` object, on the operator MCP
  server ([mcp-server.md](mcp-server.md)).

Every exchange is persisted to `interactions/<id>.json` — the answerer's own
answers included ([what gets recorded](#what-gets-recorded)) — so the
question, the answers, and who answered are all part of the run's auditable
record ([persisted-formats.md](persisted-formats.md)).

## Handing the workflow a file

A gate can collect **bytes**, not just text. The operator picks a file in
the run console and the workflow receives a path it can open — no hunting
for the right folder on disk, no "drop your track in
`assets/audio/` and then click resume".

Two shapes, matching the two things an operator actually does.

### A declared `file` field — the workflow knows it needs one

```iter fragment
schema music_gate:
  approved: bool
  music: file
  notes: string

human pick_soundtrack:
  output: music_gate
```

The studio renders a drop zone for `music`. Downstream nodes read a
descriptor:

```iter fragment
prompt mix:
  Master the track at {{outputs.pick_soundtrack.music.path}}
  ({{outputs.pick_soundtrack.music.mime}},
   {{outputs.pick_soundtrack.music.size}} bytes).
```

Fields on the descriptor: `path`, `filename`, `mime`, `size`, `sha256`,
and `attachment` (the run-attachment name). The upload also becomes an
ordinary [run attachment](attachments.md), so
`{{attachments.pick_soundtrack.music}}` works too.

A `file` field only makes sense on a node that actually **pauses for an
operator** — nothing else in the engine can produce bytes — so the
compiler rejects it (**C129**) on any non-human node, and on a `human`
node whose interaction never collects operator bytes: `interaction: llm`
(a model auto-answers, so it can only invent a path) and `interaction:
review` (the output is the engine-built verdict map). `llm_or_human`
stays allowed: it can escalate to a real pause, which is how the file
arrives.

`file` fields are optional: the DSL has no per-field required marker, and
forcing one would strand an operator re-answering a gate whose file
arrived on an earlier pass. Branch on the field if the workflow truly
cannot proceed without it.

### Showing the operator a file the workflow produced

The sections above collect bytes **from** the operator. The reverse —
putting a generated deliverable in front of them — goes through the same
attachment store: a tool node prints
`[iterion] attachment=<path> name=<n>` on stdout, the runtime persists
the file, and the gate's inbound payload previews it: images, audio and
video as media; JSON, markdown and other text inline (folded when long).
`.xml` / `.html` / `.svg` / `.js` stay a download (the attachment route
serves every type a browser executes as a download, `mimesniff.IsActive`;
the studio keeps the same carve-out). Anything else
stays a download. See
[attachments.md](attachments.md#a-tool-node-hands-over-a-file-it-produced).

A path alone is never enough: it points at the host or the sandbox
bind-mount, and no browser can fetch either.

### Ad-hoc attachments — no DSL at all

Every ordinary human gate carries a **📎 Attach a file** button, whether
or not its author anticipated one. This is the "here's a diagram
explaining what I mean" case: feedback is much cheaper to give as a
sketch than as three paragraphs describing the sketch.

**Not review gates.** `interaction: review` renders through a different
form (approve / request changes / merge) with no attach affordance, and
its resume builds the verdict itself rather than carrying the operator's
answers — so `_attachments` never reaches the workflow there, even from
the API. Use an ordinary gate when you need the operator to hand over
files.

Those land on the reserved `_attachments` answer key as a list of the
same descriptors:

```iter fragment
prompt apply_feedback:
  {{outputs.review._attachments}}
```

### From the CLI

Prefix the value with `@`:

```sh
iterion resume --run-id <id> \
  --answer music=@./theme.mp3 \
  --answer approved=true
```

The `@` convention applies **only** to answers the paused node declares
as `file`-typed — every other answer reaches the workflow verbatim, so a
chat mention (`@channel`), an npm scope (`@acme/pkg`) or a `@v1.2` ref
passes through untouched. Within a `file` field, a literal leading `@` is
escaped as `@@`. The attachment gets the same name it would from the
studio, so a bot's `{{attachments.<node>.<field>}}` reference does not
care which surface answered the gate.

### Limits

Uploads pass the same gate as launch-time attachments: server-sniffed
MIME against the allowlist (images, audio, video, pdf, plain text,
zip/gzip/tar archives, office documents — [the list](attachments.md#limits)), `--max-upload-size` per file (50 MB web, 1 GB desktop) and
`--max-total-upload-size` per submission. `--max-uploads-per-run` is
counted against the run's existing attachments plus the batch being
promoted, so a gate answered repeatedly (a loop) cannot grow the run's
attachments without bound. See [attachments.md](attachments.md#limits).

## See also

- [dsl.md](dsl.md) — `human` node + `interaction:` syntax reference and the [answerer controls](dsl.md#answerer-controls)
- [resume.md](resume.md) — pause/resume/failure matrix
- [review-merge-gate.md](review-merge-gate.md) — the `interaction: review` gate
- [visual-editor.md](visual-editor.md) — the run console that renders forms
