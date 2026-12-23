---
title: Пользовательская документация — раздел «годится / не годится» и пример с board.comment
---

# Пользовательская документация — раздел «годится / не годится» и пример с board.comment

Часть 13 ТЗ. Закрывает ФТ-17 и ФТ-18. Задаёт раздел пользовательского документа о границах режима, пример бота, который пишет комментарий на карточку, тексты правок общей документации и правило о backend’е уровня `agent`. Фича в коде не реализована: пример проверен проверкой DSL только в части, не использующей новых полей.

Основано на: [концепция](concept.md), [функциональные требования](../requirements/functional.md), [контракт DSL](dsl-contract.md), [архитектура](architecture.md), [дайджест](answerer-digest.md), [ответчик на `claw`](answerer-agent-claw.md), [ответчик на `claude_code`](answerer-agent-claude-code.md), [канал ask_user](ask-channel.md), [потолки и сбои](limits-failures.md), [описание событий](journal-events.md), [миграция](migration.md), [глоссарий](glossary.md).

## Что решено в этой части и что нет

Решено здесь:

- на каком backend’е работает уровень `agent`;
- состав раздела «Для чего `llm_or_human` годится и для чего нет»;
- пример комментария на карточку: источник данных, файл, проверка, поведение;
- тексты правок общей документации и проверка новых имён.

Не решается здесь:

| Что | Где |
|---|---|
| сами факты о режиме | части ТЗ, вводящие их, по карте в [концепции](concept.md) |
| справочник полей, диагностик и форматов хранения | части, вводящие факт; перечень остатка — раздел «Что правится вместе с реализацией» |
| план тестов | часть 12 |

## Где работает уровень `agent`

Уровень `interaction_context: agent` даёт ответчика с инструментами чтения и форком беседы только на `claw`. `claude_code` — замороженный мост, новых возможностей он не получает ([ADR-178](../../../adr/178-claw-is-the-only-harness.md)).

| Случай | Поведение |
|---|---|
| вопрос задал узел на `claude_code` | ступень 3 лестницы: `digest` без инструментов, `interaction_context_degraded` с кодом `backend_unsupported`, ошибки узла нет |
| строка реестра `interaction-answerer-agent` для `claude_code` | вердикт `typed-refused` |
| история узла `claude_code` | читается из файла сессии CLI и на уровне `digest`, и на ступени 3 |
| потолки стоимости и времени | действуют при опущенном уровне так же, как на любой ступени |
| модель и учётные данные опущенного вызова | по правилам уровня `digest` ([дайджест](answerer-digest.md)) |
| коды пробы `no_session` и `session_missing_on_host` | остаются в закрытом перечне ФТ-6; встроенные backend’ы их не выдают |
| узел без заданного backend’а | может разрешиться в `claude_code`; чтобы ответчик читал код, автор задаёт `backend: "claw"` |
| проверки до запуска и запечатывание учётных данных | узел, который разрешается в `claw`, читается как исполнение на его маршруте; узел на другом backend’е — как прямой вызов на модели ответчика, как на уровне `digest` |

Это правило имеет силу над любым утверждением требований (ФТ-4, ФТ-5, ФТ-6, НФТ-7), других частей ТЗ, глоссария и [ADR-204](../../../adr/204-the-answerer-is-a-strategy-behind-one-seam-and-a-capability-row.md) о том, что `claude_code` несёт уровень `agent`, форкает свою сессию для ответчика, читается проверками до запуска как запуск узла для ответчика уровня `agent` или на ступени 3 не имеет читателя истории. Всё, что эти документы говорят о форке, инструментах и пробе ответчика на `claude_code`, не входит в первую поставку.

## Раздел в docs/human-in-the-loop.md

Раздел «What `llm_or_human` is good for, and what it is not» стоит в [документе о человеке в контуре](../../../human-in-the-loop.md) после раздела о режимах и перед разделом о разговорных human-узлах. Он написан по-английски и является домом пользовательского текста.

| Подраздел | Что сообщает читателю |
|---|---|
| вступление | кто такой ответчик, на какие вопросы отвечает, на какой модели; ссылка на справочник полей |
| три уровня контекста | что видит ответчик и чего это стоит; `agent` только на `claw`; причины понижения уровня |
| ответчик только читает | чего он не может; правила разрешений узла; `ask` — отказ вызова |
| потолки и переопределения | три потолка с умолчаниями, `0`, старшинство значений, `N+1`, реакция по режиму, сбой ответчика |
| когда `ask_user` недоступен | три случая с кодами, событие, отказ узла, `on_ask_channel_missing: warn`, как вопрос доходит без инструмента ([канал ask_user](ask-channel.md)) |
| что записывается | запись Interaction, события, строки консоли, `handoff_reason`; комментарий пишет бот |
| «годится» | 4 пункта |
| «не годится» | 6 пунктов |
| рецепт «ответчик — отдельный узел графа» | фрагмент `.bot`, где рёбра переносят вопрос и ответ, а у цикла есть выход; когда рецепт лучше уровня `agent` |
| комментарий на карточку | два tool-узла, рёбра и условия запуска |

Пункты «годится»: рутинные уточнения, уже решённые задачей или историей узла; вопросы, на которые отвечает чтение репозитория (на `claw`); автономные конвейеры, где неверный ответ дёшев и ловится тестом или ревью; меньше пауз при человеке за ответчиком и журнале.

Пункты «не годится»: одобрения и необратимые действия; решения человека (продукт, деньги, доступ, учётные данные); вопросы, требующие команды, теста, сети или записи; факты, которых нет ни в задаче, ни в истории, ни в репозитории; ответ, по которому граф ветвится или который ревьюят и публикуют; узел `claude_code`, которому для ответа нужно прочитать код.

Состав рецепта задан в [миграции](migration.md), раздел «Бот bugfix и рецепт «ответчик — отдельный узел графа»»; раздел пользовательского документа показывает его фрагментом `.bot`.

## Пример: комментарий на карточку

### Что делает пример

Узел `implement` спрашивает через `ask_user` под `llm_or_human`. После него tool-узел `collect_answers` читает события `interaction_auto_answered` этого узла и собирает текст: вопрос, ответ, модель, стоимость. Action-узел `comment_card` пишет этот текст на карточку действием `board.issue.comment` под возможностью `board.comment`. Модель в этих двух узлах не вызывается.

### Откуда берутся вопрос и ответ

Узел получает данные командой `iterion --json inspect --run-id <прогон> --events` из локального хранилища прогона: вопросы и ответы замаскированы так же, как в событии ([описание событий](journal-events.md), раздел «Данные для комментария на карточку (ФТ-17)»). Поэтому пример объявляет `worktree: none` и `sandbox: none`, требует `python3` и `iterion` в `PATH` и принимает `store_dir`, когда прогон запущен с `--store-dir`. У облачного прогона локального хранилища нет: там те же события читаются через API событий прогона.

### Файл и проверка DSL

Пример — отдельный файл `e2e/testdata/llm_or_human_comment.bot`. Он входит в явный перечень фикстур, которые компилирует e2e-тест; тест исполняется в `task test`, а значит и в `task check`. Проверка форматирования в `task check` этот каталог не обходит.

| Состояние грамматики | Результат `iterion validate` на тексте примера |
|---|---|
| полей ответчика нет | ошибки E012 на `interaction_context` и `interaction_max_cost_usd` |
| те же строки убраны | проходит, пробный прогон `--exec` чистый; предупреждение C128 |
| поля введены | ожидается только C128 (пример намеренно отключает песочницу) |

Файл добавляется вместе с грамматикой: до неё фикстура не компилируется.

### Текст файла

```text
## llm_or_human_comment — an agent asks a question, the engine answers it
## with `interaction: llm_or_human`, and the graph writes the question, the
## answer, the model and the cost on a board card. The engine posts no
## comment by itself: the data comes from the run's
## `interaction_auto_answered` events.
##
## Local run: python3 and iterion on PATH, the card id in `card_id`, and
## `store_dir` when the run was launched with --store-dir.

dsl: 2

vars:
  card_id: string
  task: string
  store_dir: string = ""

schema implement_result:
  summary: string

schema answers_report:
  has_answers: bool
  body: string

schema comment_input:
  body: string

prompt implement_system:
  You implement the task you are given. When a decision is not yours to take,
  call ask_user with one precise question and continue with the answer.

prompt implement_user:
  {{vars.task}}

agent implement:
  backend: "claw"
  model: "anthropic/claude-sonnet-4-6"
  interaction: llm_or_human
  interaction_context: agent
  interaction_max_cost_usd: 0.5
  tools: [read_file, grep, glob, write_file]
  system: implement_system
  user: implement_user
  output: implement_result

tool collect_answers:
  language: py
  script: |
    import json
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
            blocks.append(
                "Question: %s\nAnswer: %s\nModel: %s\nCost (USD): %.4f"
                % (
                    question,
                    data.get("answers", {}).get(key, ""),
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

workflow llm_or_human_comment:
  entry: implement
  worktree: none
  sandbox: none

  implement -> collect_answers
  collect_answers -> comment_card when has_answers with {
    body: "{{outputs.collect_answers.body}}"
  }
  collect_answers -> done when not has_answers
  comment_card -> done
```

### Поведение

| Случай | Что происходит |
|---|---|
| автоответов не было, в том числе вопрос ушёл человеку | комментария нет, прогон идёт в `done` |
| несколько автоответов за выполнение | один комментарий, по блоку на вопрос |
| один ответ на несколько вопросов | стоимость в каждом блоке — стоимость всего ответа |
| после перемотки | в комментарий входят и прежние события узла |
| повторное выполнение `comment_card` | комментарий может появиться второй раз |
| `inspect` завершился ошибкой или вернул ответ без списка событий | ошибка tool-узла `collect_answers` |
| карточка не найдена или доска недоступна | обычная ошибка action-узла; ответ ответчика уже принят и сохранён |

## Карта правок общей документации

| Документ | Место | Что сказано |
|---|---|---|
| `docs/human-in-the-loop.md` | диаграмма и таблица режимов, абзац о синхронных режимах, новый раздел, конец раздела о возобновлении, «See also» | режимы, проверка канала при исполнении, раздел по ФТ-18, запись автоответов |
| `docs/async-interaction.md` | инструменты, пункт `ask_user`; «Limits (v1)» | кто отвечает по режиму; реакция на недоступный канал |
| `docs/sandbox.md` | «Claw backend in sandbox»; «MCP tools in a sandbox» | ответчик в контейнере; канал `ask_user` |
| `docs/backends.md` | примечания о `codex`, `opencode`, `kimi` и `grok`; разделы `claude_code` и `claw` | когда узел без `ask_user` встаёт на паузу; проверка канала; отсутствие `agent` на `claude_code`; ответчик на `claw` |
| `docs/references/diagnostics.md` | строка C271 | когда узел на четырёх backend’ах встаёт на паузу |
| `docs/diagrams/flow-pause-resume-rewind.md` | примечание о C271 | то же |
| `docs/references/patterns.md` | «Human Gate», ключевые пункты | автоответ не одобрение |
| `docs/forge-conversations.md` | примечание о `interaction: human` | эскалация от ответчика |
| `docs/permissions.md` | раздел о `tools:` | права ответчика |
| `docs/resume.md` | «What the checkpoint preserves» | перенос автоответов |
| `docs/comparisons/feature-inventory.md` и CSV-копия | строка H05 | уровни, потолки, журнал |
| `docs/cloud-llm-credentials.md` | абзац об ответчике и абзац о прямых вызовах | как читаются учётные данные уровня `agent` |
| `docs/agents/backends/gateway.md` | ответчик в каскаде маршрутов | запуск на маршруте только на `claw` |
| `docs/agents/engine/dsl-and-runtime.md` | строка «Human» | уровень `agent` только на `claw` |

Тексты нового раздела и диаграммы режимов читаются в самом документе о человеке в контуре. Остальные тексты правок дословно приведены в подразделах.

### Документ о человеке в контуре

Таблица режимов:

```text
| `llm` | An LLM answers automatically; the run never waits for a person. An answerer that fails or exceeds a ceiling fails the node. | …
| `llm_or_human` | The LLM answers when confident. A question it hands over, a failed answerer or an exceeded ceiling pauses for a person. | Cut routine pauses while keeping a human backstop — [what it is good for](#what-llm_or_human-is-good-for-and-what-it-is-not).
```

Абзац о синхронных режимах:

```text
`codex`, `kimi`, `grok` and `opencode` have no such tool: the interaction protocol reaches the model as prompt text only, so the node pauses, or its question reaches the answerer, only when the model's answer itself carries `_needs_interaction`; otherwise it completes without asking. **C271** warns when the source names one of them, and a route the source does not decide (`auto`, a `{{vars.x}}`) is not screened at compile time. At run time an `agent` or `judge` under `llm` or `llm_or_human` is checked on the route that actually serves it: a missing channel is recorded, and a node whose prompt names `ask_user` is refused before it starts ([when `ask_user` is not there](#when-ask_user-is-not-there)).
```

Раздел о возобновлении и «See also»:

```text
Every exchange is persisted to `interactions/<id>.json` — the answerer's own answers included ([what gets recorded](#what-gets-recorded)) — so the question, the answers, and who answered are all part of the run's auditable record ([persisted-formats.md](persisted-formats.md)).

- [dsl.md](dsl.md) — `human` node + `interaction:` syntax reference and the [answerer controls](dsl.md#answerer-controls)
```

### Документ об асинхронном взаимодействии

```text
- **`ask_user`** — the blocking variant stays available for hard stops (destructive/irreversible decisions). Under `interaction: async` a person answers it; under `llm` and `llm_or_human` an answerer does first ([what it is good for](human-in-the-loop.md#what-llm_or_human-is-good-for-and-what-it-is-not)).

If the listener fails to bind, the tools are disabled with a loud per-node warning (never silently). For an `async` node that warning is the only signal; an `llm` or `llm_or_human` node in the same condition also records `ask_channel_unavailable` and, when its prompt names `ask_user`, fails ([when `ask_user` is not there](human-in-the-loop.md#when-ask_user-is-not-there)).
```

### Документ о песочнице

```text
- ✅ **The answerer at `interaction_context: agent`** ([human in the loop](human-in-the-loop.md#what-the-answerer-knows-interaction_context)) runs in the asking node's container and reads the same working copy. The node's conversation reaches it over the same channel as the slot history; a conversation that does not cross leaves the question without one (`no_transcript`). No approval channel is declared for it, so a permission rule that would ask refuses the call.

For `ask_user` the reaction to a missing channel depends on the node's `interaction:` mode. Under `llm` or `llm_or_human`, a `claude_code` node with no way to reach the tool — no ask-user endpoint or run token inside a sandbox, no `iterion` binary outside one — records `ask_channel_unavailable` and a warning. Unlike the board, it is refused only when its own prompt names `ask_user` and `on_ask_channel_missing:` is not `warn` ([when `ask_user` is not there](human-in-the-loop.md#when-ask_user-is-not-there)). `claude_code` has no `agent` answerer, so no answerer runs in the container: `digest` reads the node's history on the host, from the bind-mounted session directory.
```

### Документ о backend’ах

```text
… the sync form warned (C271): only the interaction protocol's prompt text reaches the model, so the node pauses only when the model's answer itself carries `_needs_interaction`.

… `warned (C271)` for the synchronous one (the tool list never reaches the CLI and the interaction protocol is prompt text only, so the node pauses only when the model's answer itself carries `_needs_interaction`).

… (C271): the node pauses only when the model's answer itself carries `_needs_interaction`. On these two, as on `codex` and `opencode`, a node under `llm` or `llm_or_human` is also checked at run time: it records `ask_channel_unavailable`, and fails before the CLI starts when its prompt names `ask_user`, unless `on_ask_channel_missing: warn` ([when `ask_user` is not there](human-in-the-loop.md#when-ask_user-is-not-there)).

#### The answerer on a `claude_code` node

For a node with `interaction: llm` or `llm_or_human` ([human in the loop](human-in-the-loop.md#what-llm_or_human-is-good-for-and-what-it-is-not)):

- **No `agent` answerer.** `interaction_context: agent` is lowered to `digest` without tools, with `interaction_context_degraded`, reason `backend_unsupported`. Route the node to `claw` for an answerer that reads the code.
- **`digest` has history.** It reads the asking session's CLI file on the host; no CLI is started. A file that is absent or unreadable marks the answer `history_unavailable`.
- **The `ask_user` channel can be missing**: outside a sandbox when no `iterion` binary is found (`no_iterion_binary`), inside one without the ask-user endpoint or run token (`sandbox_endpoint_missing`). The node then records `ask_channel_unavailable` and, when its prompt names `ask_user`, fails with `CAPABILITY_UNSUPPORTED` unless `on_ask_channel_missing: warn`.

#### The answerer at `interaction_context: agent`

`claw` is the one backend whose answerer reads the working copy ([human in the loop](human-in-the-loop.md#what-the-answerer-knows-interaction_context)):

- It holds `read_file`, `grep` and `glob`; there is no listing tool, `glob` does that. On an `agent` or `judge` node they are narrowed to the node's `tools:` list, so such a node with no `tools:` list gets an answerer with no tools. A `human` node declares no list and has no conversation: its answerer gets the digest and all three tools.
- Its history is the asking node's conversation as it stood at the question, read without being changed — not the `session: persist` envelope. A question that carries no readable conversation (the JSON fallback protocol, a snapshot that did not cross a sandbox) is lowered with `no_transcript`.
- It runs where the node runs, on the node's route and credential, under the node's permission rules.
```

### Справочник диагностик и диаграмма паузы

```text
What these four keep is the PROMPT text of the interaction protocol: nothing makes the model follow it, so the node pauses only when the model's answer itself carries `_needs_interaction`, and otherwise completes without asking (#1644).

C271 warns that a synchronous interaction mode on `codex`, `kimi`, `grok` or `opencode` has no `ask_user` tool: the protocol survives as prompt text only, so a pause depends on the model's answer carrying `_needs_interaction`.
```

### Паттерны и диалоги в кузнице

```text
- Use `interaction: llm_or_human` to let an LLM auto-answer when confident and hand the rest to a person. An auto-answer is not an approval: keep `interaction: human` for a gate that only a person may open ([what it is good for](../human-in-the-loop.md#what-llm_or_human-is-good-for-and-what-it-is-not))

> `interaction: llm_or_human` stays useful for a different thing — an automatic answerer takes the routine questions and **escalates** the rest to a real human, which pauses the run ([what it is good for](human-in-the-loop.md#what-llm_or_human-is-good-for-and-what-it-is-not)).
```

### Документ о разрешениях

```text
Both fields also bound the [automatic answerer](human-in-the-loop.md#the-answerer-only-reads) of a node at `interaction_context: agent`, on `claw`. Its read tools are narrowed to what the node's `tools:` grants, and its calls run under the node's policy, the run-level overrides included. A `deny` refuses the call. A decision that would ask refuses it too, without pausing the run: the answerer cannot request an approval. A `human` node declares neither field, so its answerer holds the whole read list under the workflow's policy.
```

### Документ о возобновлении

```text
- the automatic answers already received by a node still in flight (`auto_answers`);

**An automatic answer is saved before the node uses it.** Under `interaction: llm` and `llm_or_human`, a resume — or another replica — that re-runs the node and meets the same question gets the saved answer, without calling or paying the [answerer](human-in-the-loop.md#what-llm_or_human-is-good-for-and-what-it-is-not) again. A stop between the answer and that save calls it again. The saved answers are not masked, like node outputs, and leave the checkpoint when the node completes. A replica of an older version ignores the field and drops it when it rewrites the checkpoint, so the answerer is then called again.
```

### Учётные данные и маршруты

```text
… at `agent` on a node that resolves to `claw` it is read as the node's own dispatch, with the answerer's model — it rides the node's route and spends the credential that route resolves, never a credential of its own. No other backend has an `agent` answerer: on a node that resolves to one, the level is lowered at run time to `digest`, so its answerer is read as that direct generation. A `human` node's answerer at `agent` stays the direct claw route above.

… except an answerer at `interaction_context: agent` on a `claw` node, which is a dispatch on that node's route and spends what the route resolves.

At `agent` on an `agent` or `judge` node whose question `claw` served, it is a dispatch on that route: the cascade moves the node's `backend`, provider and model, the answerer follows, and the credential is the one the node's route resolves — the answerer has no setting, key or fallback chain of its own. No other backend has an `agent` answerer ([ADR-178](../../adr/178-claw-is-the-only-harness.md)): a question one of them served is answered by the direct generation of `digest`.

… or `agent` (read-only tools in a fork of the asking node's conversation, on `claw` only, degrading loudly to `digest` with an `interaction_context_degraded` event when the conversation cannot be forked or another backend served the question; …)
```

### Инвентарь функций

```text
`llm` and `llm_or_human` answer with a configured context level (`interaction_context`; `agent` on `claw` only) under depth, cost and time ceilings, and each auto-answer is recorded; an automated answer is not human approval.
```

## Проверка новых имён

| Имена | В документе о человеке в контуре | Справочник |
|---|---|---|
| пять полей ответчика | раздел по ФТ-18 | `docs/dsl.md`, «answerer controls»; `docs/references/dsl-properties.md` |
| четыре новых события | раздел по ФТ-18 | `docs/persisted-formats.md` |
| код C362 | раздел по ФТ-18 | `docs/references/diagnostics.md` |

`docs/references/dsl-properties.md` порождается из реестра свойств парсера и руками не правится: пять полей появляются в нём вместе с грамматикой. Приёмка ФТ-18 требует также, чтобы проверка ссылок документации не давала новых битых ссылок.

## Что правится вместе с реализацией

| Документ | Что в нём должно быть |
|---|---|
| `docs/references/dsl-properties.md` | пять полей, после перегенерации |
| `docs/dsl.md` | потолок `N` допускает `N+1` автоответов подряд; расход ответа в разделе бюджета ([потолки и сбои](limits-failures.md)) |
| `docs/persisted-formats.md` | поле `auto_answers` в разделе чекпоинта |
| `docs/diagrams/flow-pause-resume-rewind.md`, `docs/diagrams/data-model-runs.md` | порядок «чекпоинт с переносом, запись, событие» и поле чекпоинта |
| `docs/agents/engine/dsl-errors-resume.md` | отказ узла по потолку и способ снять потолок |
| `docs/backend-capability-registry.md` | строка `interaction-answerer-agent`: `claude_code` — `typed-refused` |
