---
title: Контракт DSL — workspace_tracking и диагностика C901
---

# Контракт DSL — workspace_tracking и диагностика C901

Как [свойство `workspace_tracking`](glossary.md#свойство-workspace_tracking) пишется в `.bot`, чем компилятор отвечает на неверное значение, где значение хранится и какие файлы меняет реализация. Что движок делает с принятым значением — в [описании движка](engine.md).

## Синтаксис свойства

Свойство — необязательная строка блока `workflow`; место среди других свойств и рёбер любое.

```text
workflow <имя>:
  entry: <узел>
  workspace_tracking: off
  <рёбра>
```

| Запись | Результат |
|---|---|
| строки нет | значение не задано и наследуется |
| `on` или `off`, регистр не важен | значение блока workflow |
| другое слово, в том числе `true`, `false`, `disabled` | ошибка компиляции [`C901`](#диагностика-c901) |
| не одно слово: строка в кавычках, число, пустое значение, список, подстановка | ошибка разбора `.bot`, как у `workspace_checkpoint` |
| строка записана дважды | действует последняя, как у `workspace_checkpoint` |

- Свойство есть только у workflow. У узла, в том числе `subbot`, это неизвестное свойство (`E012`); дочерний бот объявляет своё значение в своём `.bot` ([суб-боты](engine.md#суб-боты)).
- Свойство доступно в обоих профилях `dsl:`.
- Слово `workspace_tracking` остаётся допустимым именем: узел, поле схемы, переменная или начало ребра с таким именем работают как прежде.

## Наследование и приоритет

Незаданное свойство наследует `ITERION_WORKSPACE_TRACK`, затем `on`; порядок и действие значений — в [таблице приоритета](engine.md#таблица-приоритета). Принятое значение действует без учёта регистра: `OFF` отключает слепки так же, как `off`. Где `on` ничего не включает — в [описании движка](engine.md#где-свойство-ничего-не-даёт). Пользователю свойство объясняет раздел [Workspace captures](../../dsl.md#workspace-captures--workspace_tracking) описания DSL.

## Диагностика C901

| Поле | Значение |
|---|---|
| Код | `C901` |
| Серьёзность | ошибка |
| Заголовок в каталоге | `Invalid workspace_tracking value` |
| Сообщение | `workflow "<имя>" has invalid workspace_tracking "<значение>"; valid values are on, off` |
| Имя свойства (`property`) | `workspace_tracking` |

Подсказка (строка `fix:`, поле `hint`):

```text
Use `on` or `off`, or drop the field to inherit `ITERION_WORKSPACE_TRACK` then the default `on`. A typo would otherwise leave the captures on for a bot that meant to switch them off.
```

Значение в сообщении стоит так, как оно написано в `.bot`.

### Позиция

Диагностика указывает на строку свойства: колонка — первый символ имени, конец — колонка после последнего символа значения. Для строки `  workspace_tracking: zz`, пятой в файле, это `line` 5, `column` 3, `end_line` 5, `end_column` 25. YAML-двойник даёт позицию без конца, а проверка из студии отвечает без позиции — по общим правилам [справочника диагностик](../../references/diagnostics.md).

### Почему ошибка

Опечатка в `off` иначе читалась бы как «не задано» и оставляла слепки включёнными. `.bot` с `C901` не проходит `iterion validate`, не запускается и не продолжается resume. Обоснование номера `C901` — в [Р-8](project.md#р-8--имя-диагностика-и-слияние-с-upstream).

## Где значение хранится

| Представление | Как хранится |
|---|---|
| `.bot` после перезаписи, в том числе из студии | строка пишется только у заданного значения, после `workspace_checkpoint` |
| JSON дерева разбора | строковое поле `workspace_tracking` объекта workflow; у незаданного свойства поля нет |
| YAML-двойник | ключ `workspace_tracking` workflow |
| Скомпилированный workflow | значение из `.bot`; его читает движок |

- Значение сохраняется так, как написано: `OFF` остаётся `OFF`.
- JSON дерева разбора передаёт свойство и студии, и облаку. Поле кодируется и декодируется в обе стороны; без этого оно молча пропадает при сохранении из студии и при отправке в облако.
- Версия сообщения очереди не меняется ([Р-7](project.md#р-7--облако-и-версия-очереди)).

## Совместимость

| Случай | Поведение |
|---|---|
| `.bot` без свойства | хеш источника, JSON дерева разбора, перезаписанный `.bot` и диагностики те же, что без фичи |
| свойство добавлено или изменено | источник меняется, resume требует `--force` ([resume со сменой режима](concept.md#resume-со-сменой-режима)) |
| Iterion старой версии читает `.bot` со свойством | ошибка разбора `E012` `unknown workflow property "workspace_tracking"`, бот не запускается |

## Генерируемые документы и схемы

Команда `task dsl:gen` переписывает их из реестра свойств; вручную они не правятся. Реализация запускает команду и коммитит результат, `task dsl:check` проходит.

Строка реестра в свойствах workflow стоит после `workspace_checkpoint`: имя `workspace_tracking`, значение — слово из списка `on`, `off`, описание:

```text
Workspace captures of a run that works in place: on (default) or off (C901)
```

### Таблицы dsl-grammar.md и dsl-properties.md

Новая строка между маркерами `dsl-spec:begin` и `dsl-spec:end`, после строки `workspace_checkpoint`:

```text
| `workspace_tracking` | ident — `on`, `off` | Workspace captures of a run that works in place: on (default) or off (C901) |
```

### SKILL.md и quickref бота whats-next

В строке свойств `workflow` появляется `workspace_tracking on|off`:

```text
… · workspace_checkpoint on|off · workspace_tracking on|off · permission off|ask|deny · …
```

### Схемы iterion-author

Во всех трёх файлах `iterion-author*.schema.json` у каждого объекта workflow, после `workspace_checkpoint`:

```json
"workspace_tracking": {
  "description": "Workspace captures of a run that works in place: on (default) or off (C901)",
  "pattern": "^[A-Za-z_][A-Za-z0-9_]*$",
  "type": "string"
}
```

Список значений схема не ограничивает, как у `workspace_checkpoint`: неверное слово отклоняет компилятор.

### Словарь студии

В генерируемом словаре редактора `workspace_tracking` появляется в списке ключевых слов и в списке свойств workflow, между `workspace_checkpoint` и `worktree`.

## Файлы цепочки

Новая логика лежит в новых файлах, в файлы, общие с upstream, добавляются отдельные строки без выравнивания соседних ([Р-8](project.md#р-8--имя-диагностика-и-слияние-с-upstream)).

| Файл | Что меняется |
|---|---|
| `pkg/dsl/parser/token.go` | ключевое слово `workspace_tracking` |
| `pkg/dsl/parser/parser_workflow.go` | чтение строки свойства |
| `pkg/dsl/ast/ast.go` | поле workflow |
| `pkg/dsl/ast/jsonenc.go` | поле с `omitempty`, обе стороны |
| `pkg/dsl/ir/ir.go` | поле скомпилированного workflow |
| `pkg/dsl/ir/compile.go` | перенос значения |
| `pkg/dsl/ir/validate.go` | вызов проверки значения |
| новый файл в `pkg/dsl/ir` | проверка значения; `validate_nodes.go` не меняется |
| `pkg/dsl/ir/diagnostics_codes.go` | код `C901` рядом с `C139` |
| `pkg/dsl/ir/diag_catalog.go` | заголовок и подсказка |
| `pkg/dsl/spec/spec.go` | строка реестра |
| `pkg/dsl/unparse/unparse.go` | запись строки в `.bot` |
| `pkg/dsl/author/write.go` | запись ключа в YAML-двойник |
| `docs/grammar/iterion_v1.ebnf` | вариант свойства workflow, правится вручную |

Строка EBNF стоит после варианта `workspace_checkpoint`. Она входит в то же изменение, что и строка реестра: тест сверяет грамматику с реестром.

```text
                | "workspace_tracking" ":" ( "on" | "off" ) NEWLINE
```

Строка `C901` в [справочнике диагностик](../../references/diagnostics.md) и описание в [docs/dsl.md](../../dsl.md) уже есть. Генерируемые файлы перечислены в разделе о [генерации](#генерируемые-документы-и-схемы).

## Тесты и тестовые данные

| Файл | Что проверяет или получает |
|---|---|
| новый тест в `pkg/dsl/ir`, по образцу `workspace_checkpoint_test.go` | [случаи компиляции](#случаи-компиляции) |
| `pkg/dsl/ir/value_diag_positions_test.go` | строка `C901`: позиция, `property`, конец позиции |
| `pkg/dsl/spec/compile_values_test.go` | проба свойства: компилятор принимает значения реестра и отвергает чужие |
| `pkg/dsl/unparse/names_class_test.go` | свойство в списке перечислимых значений |
| новый тест в `pkg/dsl/ast` | `off` и `OFF` переживают кодирование и декодирование JSON; у незаданного свойства поля нет |
| `pkg/dsl/spec/testdata/author/valid/every-kind-v2.yaml` | ключ свойства: образцы обязаны писать каждое свойство реестра |
| `pkg/dsl/author/testdata/every-kind-v2.written.yaml` | эталон перегенерируется |
| `pkg/dsl/unparse/testdata/dsl_names.json` | перегенерируется флагом `-update-name-fixture` этого теста |

Новые и изменённые тесты из таблицы и `task dsl:check` проходят на Windows. В остальных тестах `pkg/dsl` нет новых падений по сравнению с веткой без фичи.

### Случаи компиляции

- `on`, `off`, `OFF` компилируются без `C901`, значение доходит до скомпилированного workflow.
- Без строки свойства значение пусто и `C901` нет.
- `bogus` и `false` дают `C901`.
- `"off"` в кавычках даёт ошибку разбора.
- Узел с именем `workspace_tracking` и ребро из него компилируются.

## Приёмка

Сценарии выполняются на Windows командами `iterion validate` и `iterion validate --json`.

| № | `.bot` | Ожидание |
|---|---|---|
| Д1 | без строки, `on`, `off`, `OFF` | проверка проходит |
| Д2 | `disabled`, `false` | ошибка `C901` с сообщением и подсказкой из этого документа |
| Д3 | `zz`, `--json` | `property`, `line`, `column`, `end_line`, `end_column` указывают на строку свойства |
| Д4 | `"off"` | ошибка разбора, `C901` нет |
| Д5 | `off` открыт в редакторе студии и сохранён | строка свойства на месте |
