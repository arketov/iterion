// The "Import" block of the WEEEK sync screen (spec/screens.md, "Блок
// «Импорт»"): the rules "column name → state", ordered by the arrows, and the
// assignee filter with its members. A rule acts on a column of that name on any
// board of the project.

import { ArrowDown, ArrowUp, Trash2 } from "lucide-react";
import { useId } from "react";

import type { NativeState } from "@/api/native";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Checkbox } from "@/components/ui/Checkbox";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { Select } from "@/components/ui/Select";
import {
  BlockCard,
  ColumnPicker,
  describedBy,
  linesAt,
  ListNote,
  Problems,
  RowMarks,
  type BlockProps,
} from "./blockParts";
import { errorCodeText, failureText } from "./errorText";
import { columnMarks, savedRowNote, type Mark } from "./rowMarks";
import { SearchPicker } from "./SearchPicker";
import {
  checkRules,
  memberName,
  namedMembers,
  newRowKey,
  shortId,
  stateLabel,
  violationLine,
  type MemberDraft,
  type NameRow,
  type PlacedViolation,
  type RuleCheck,
} from "./settingsModel";
import { t } from "./texts";
import type { ColumnsState, SettingsLists } from "./useSettingsLists";

export interface ImportBlockProps extends BlockProps {
  /** A creation whose member list is not read yet: the server puts the token's owner in. */
  ownerPending: boolean;
  /** A creation whose member list has no token owner. */
  ownerMissing: boolean;
}

const ruleId = (part: string, key: number) => `weeek-rule-${part}-${key}`;

/** "The list of column names is incomplete", with each unread board and why. */
export function IncompleteColumns({ columns, live }: { columns: ColumnsState; live: boolean }) {
  if (columns.status !== "ok" || columns.complete) return null;
  const boards = columns.unread.map((b) => `${b.name} (${errorCodeText(b.error_code)})`).join("; ");
  const text = t("union.incomplete", { boards });
  if (!live) return <p className="text-micro text-warning-fg">{text}</p>;
  return (
    <InlineBanner tone="warning" layout="inline">
      {text}
    </InlineBanner>
  );
}

/** The banner of an unread board state list: without it the two tables cannot be edited. */
export function StatesUnavailable(props: { lists: SettingsLists; disabled: boolean; live: boolean }) {
  const { states } = props.lists;
  const detail = states.failure ? failureText(states.failure)?.text : null;
  const retry = (
    <Button size="sm" variant="secondary" onClick={props.lists.loadStates} disabled={props.disabled}>
      {t("action.retry")}
    </Button>
  );
  if (!props.live) {
    return (
      <div className="flex flex-wrap items-center gap-2 text-micro text-danger-fg">
        <p>{t("states.unavailable")}</p>
        {retry}
      </div>
    );
  }
  return (
    <InlineBanner tone="danger" layout="inline" action={retry}>
      <p>{t("states.unavailable")}</p>
      {detail && <p className="mt-1">{detail}</p>}
    </InlineBanner>
  );
}

export function ImportBlock(props: ImportBlockProps) {
  const ids = useId();
  const { mode, values, saved, binding, lists } = props;
  const title = t("import.heading");

  if (mode === "locked") {
    return (
      <BlockCard title={title}>
        <p className="text-micro text-fg-muted">{t("block.needsToken")}</p>
      </BlockCard>
    );
  }

  const degraded = binding?.degraded?.rows;
  const muted = binding?.health === "disabled";
  const columns = mode === "edit" ? lists.columns : null;
  const marksOf = (row: NameRow): Mark[] =>
    columnMarks({
      kind: "import_rules",
      row,
      note: savedRowNote(degraded, "import_rules", row, values, saved),
      columns,
      projectId: values.projectId,
    });

  const summary = (
    <ol className="space-y-2" aria-label={t("rule.heading")}>
      {values.rules.map((row, i) => (
        <li key={row.key}>
          <p>
            <span className="text-fg-muted">{i + 1}. </span>
            <span className="font-medium">{row.column}</span> <span aria-hidden="true">→</span>{" "}
            <span className="font-mono">{row.state}</span>
          </p>
          <RowMarks marks={marksOf(row)} idPrefix={ruleId("mark", row.key)} muted={muted} />
        </li>
      ))}
    </ol>
  );

  const members = namedMembers(values.members, lists.members.status === "ok" ? lists.members.items : null);
  const displayName = (m: MemberDraft): string => {
    const all = [...members, ...lists.members.items.filter((x) => !members.some((y) => y.id === x.id))];
    const namesake = m.name !== "" && all.some((x) => x.id !== m.id && x.name === m.name);
    return namesake ? `${memberName(m)} (${shortId(m.id)})` : memberName(m);
  };

  if (mode === "view") {
    return (
      <BlockCard title={title}>
        <p className="text-micro text-fg-muted">{t("import.lead")}</p>
        <h3 className="text-micro font-medium text-fg-default">{t("rule.heading")}</h3>
        {values.rules.length === 0 ? <p className="text-micro text-fg-muted">{t("rule.empty")}</p> : summary}
        <p>
          {!values.assigneeFilter
            ? t("filter.summaryOff")
            : members.length === 0
              ? t("filter.noMembers")
              : t("filter.summary", { members: members.map(displayName).join(", ") })}
        </p>
      </BlockCard>
    );
  }

  // ---- edit ---------------------------------------------------------------------
  const statesOk = lists.states.status === "ok";
  const statesFailed = lists.states.status === "error";
  const needsProject = values.projectId === null;
  const checks = checkRules(values.rules);
  const rowViolations = (key: number): PlacedViolation[] =>
    props.violations.filter((p) => p.place.at === "rule" && p.place.key === key);
  const memberLines = linesAt(props.violations, values, (p) => p.at === "field" && p.field === "assignee_members");

  const problems =
    checks.reduce((n, c) => n + (c.incomplete ? 1 : 0) + (c.duplicateOf ? 1 : 0), 0) +
    props.violations.filter(
      (p) =>
        (p.place.at === "rule" && values.rules.some((r) => p.place.at === "rule" && r.key === p.place.key)) ||
        (p.place.at === "member" && values.members.some((m) => p.place.at === "member" && m.id === p.place.id)) ||
        (p.place.at === "field" && p.place.field === "assignee_members"),
    ).length;

  const touchRule = (key: number) => (p: PlacedViolation["place"]) => p.at === "rule" && p.key === key;
  const changeRule = (key: number, patch: Partial<NameRow>) =>
    props.change({ rules: values.rules.map((r) => (r.key === key ? { ...r, ...patch } : r)) }, touchRule(key));
  const move = (index: number, by: -1 | 1) => {
    const to = index + by;
    if (to < 0 || to >= values.rules.length) return;
    const rules = [...values.rules];
    const [row] = rules.splice(index, 1);
    rules.splice(to, 0, row!);
    props.change({ rules });
    // The moved row's node may be re-inserted: give its button the focus back.
    props.focus(ruleId(by < 0 ? "up" : "down", row!.key));
  };
  const add = () => {
    const key = newRowKey();
    props.change({ rules: [...values.rules, { key, state: "", column: "" }] });
    props.focus(ruleId("column", key));
  };

  const touchFilter = (p: PlacedViolation["place"]) =>
    p.at === "member" || (p.at === "field" && p.field === "assignee_members");
  const chosen = new Set(members.map((m) => m.id));
  const addable = lists.members.items.filter((m) => !chosen.has(m.id));
  const ownerId = lists.members.items.find((m) => m.owner)?.id;

  return (
    <BlockCard title={title} problems={problems}>
      <p className="text-micro text-fg-muted">{t("import.lead")}</p>

      <div className="space-y-3">
        <h3 className="text-micro font-medium text-fg-default">{t("rule.heading")}</h3>
        <p className="text-micro text-fg-muted">
          {t("rule.hint")} {t("rule.order")}
        </p>
        <p className="text-micro text-fg-muted">{t("rule.compare")}</p>

        {statesFailed && <StatesUnavailable lists={lists} disabled={props.disabled} live />}
        {needsProject && (
          <p id={`${ids}-needs-project`} className="text-micro text-fg-muted">
            {t("block.needsProject")}
          </p>
        )}
        <ListNote
          list={lists.columns}
          loadingText={t("union.loading")}
          onRetry={() => values.projectId !== null && lists.loadColumns(values.projectId)}
          disabled={props.disabled}
        />
        <IncompleteColumns columns={lists.columns} live />
        {lists.columns.status === "ok" && !lists.columns.items.some((c) => c.name.trim() !== "") && (
          <p className="text-micro text-fg-muted">{t("union.empty")}</p>
        )}

        {values.rules.length === 0 && <p className="text-micro text-fg-muted">{t("rule.empty")}</p>}

        {statesFailed ? (
          summary
        ) : (
          <ul className="space-y-3">
            {values.rules.map((row, i) => (
              <li key={row.key}>
                <RuleRow
                  row={row}
                  index={i}
                  last={values.rules.length - 1}
                  check={checks[i]!}
                  violations={rowViolations(row.key)}
                  lineOf={(p) => violationLine(p, values)}
                  marks={marksOf(row)}
                  muted={muted}
                  states={lists.states.items}
                  statesOk={statesOk}
                  columns={lists.columns}
                  needsProjectId={needsProject ? `${ids}-needs-project` : undefined}
                  disabled={props.disabled}
                  onChange={(patch) => changeRule(row.key, patch)}
                  onMove={(by) => move(i, by)}
                  onRemove={() => props.change({ rules: values.rules.filter((r) => r.key !== row.key) })}
                />
              </li>
            ))}
          </ul>
        )}
        {!statesFailed && (
          <Button size="md" variant="secondary" onClick={add} disabled={props.disabled || !statesOk}>
            {t("rule.add")}
          </Button>
        )}
        <p className="text-micro text-fg-muted">{t("union.addedLater")}</p>
      </div>

      <div className="space-y-2 border-t border-border-default pt-3">
        <Checkbox
          label={t("filter.label")}
          checked={values.assigneeFilter}
          disabled={props.disabled}
          aria-describedby={`${ids}-filter-hint`}
          onChange={(e) => props.change({ assigneeFilter: e.target.checked }, touchFilter)}
        />
        <p id={`${ids}-filter-hint`} className="text-micro text-fg-muted">
          {t("filter.hint")}
        </p>

        <p id={`${ids}-members`} className="text-micro font-medium text-fg-default">
          {t("filter.members")}
        </p>
        {members.length > 0 && (
          <ul className="flex flex-wrap gap-2" aria-labelledby={`${ids}-members`}>
            {members.map((m) => {
              const gone = lists.members.status === "ok" && !lists.members.items.some((x) => x.id === m.id);
              const lines = linesAt(props.violations, values, (p) => p.at === "member" && p.id === m.id);
              return (
                <li
                  key={m.id}
                  className="flex flex-wrap items-center gap-1 rounded border border-border-default px-2 py-1"
                >
                  <span>{displayName(m)}</span>
                  {m.id === ownerId && <Badge>{t("filter.owner")}</Badge>}
                  {gone && <Badge variant="warning">{t("filter.gone")}</Badge>}
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={t("filter.remove", { name: displayName(m) })}
                    aria-describedby={lines.length > 0 ? `${ids}-member-${m.id}` : undefined}
                    disabled={props.disabled}
                    onClick={() => props.change({ members: values.members.filter((x) => x.id !== m.id) })}
                  >
                    ×
                  </Button>
                  {lines.length > 0 && (
                    <span id={`${ids}-member-${m.id}`} className="basis-full text-micro text-danger-fg">
                      {lines.join(" ")}
                    </span>
                  )}
                </li>
              );
            })}
          </ul>
        )}
        <SearchPicker
          asButton
          text={t("filter.add")}
          describedBy={describedBy(memberLines.length > 0 && `${ids}-members-problem`)}
          disabled={props.disabled}
          busy={lists.members.status === "loading"}
          options={addable.map((m) => ({
            id: m.id,
            label: memberName(m),
            detail: [
              lists.members.items.some((x) => x.id !== m.id && x.name === m.name) ? shortId(m.id) : null,
              m.owner ? t("filter.owner") : null,
            ]
              .filter(Boolean)
              .join(" · "),
          }))}
          status={lists.members.status === "loading" ? t("list.loading") : null}
          onPick={(id) => {
            const picked = lists.members.items.find((m) => m.id === id);
            if (picked) props.change({ members: [...values.members, { id, name: picked.name }] }, touchFilter);
          }}
        />
        <ListNote
          list={lists.members}
          emptyText={t("filter.listEmpty")}
          onRetry={lists.loadMembers}
          disabled={props.disabled}
        />
        {memberLines.length > 0 && (
          <Problems messages={[{ id: `${ids}-members-problem`, text: memberLines.join(" ") }]} />
        )}
        {!values.assigneeFilter && <p className="text-micro text-fg-muted">{t("filter.off")}</p>}
        {values.assigneeFilter && members.length === 0 && !props.ownerPending && (
          <p className="text-micro text-warning-fg">{t("filter.noMembers")}</p>
        )}
        {props.ownerPending && <p className="text-micro text-fg-muted">{t("filter.ownerPending")}</p>}
        {props.ownerMissing && <p className="text-micro text-warning-fg">{t("filter.ownerMissing")}</p>}
      </div>
    </BlockCard>
  );
}

function RuleRow(props: {
  row: NameRow;
  index: number;
  last: number;
  check: RuleCheck;
  violations: PlacedViolation[];
  lineOf: (p: PlacedViolation) => string;
  marks: Mark[];
  muted: boolean;
  states: NativeState[];
  statesOk: boolean;
  columns: ColumnsState;
  needsProjectId?: string;
  disabled: boolean;
  onChange: (patch: Partial<NameRow>) => void;
  onMove: (by: -1 | 1) => void;
  onRemove: () => void;
}) {
  const ids = useId();
  const { row, index, check } = props;
  const n = index + 1;

  const column: { id: string; text: string }[] = [];
  const state: { id: string; text: string }[] = [];
  if (check.incomplete) {
    (row.column.trim() === "" ? column : state).push({ id: `${ids}-incomplete`, text: t("rule.incomplete") });
  }
  if (check.duplicateOf) {
    column.push({
      id: `${ids}-duplicated`,
      text: t("rule.duplicated", { column: row.column, n: check.duplicateOf.n, state: check.duplicateOf.state }),
    });
  }
  props.violations.forEach((p, i) => {
    (p.v.field.endsWith(".state") ? state : column).push({ id: `${ids}-server-${i}`, text: props.lineOf(p) });
  });

  const markIds = props.marks.map((m) => `${ids}-${m.id}`);
  const stateKnown = props.states.some((s) => s.name === row.state);
  const atStart = index === 0;
  const atEnd = index === props.last;

  return (
    <fieldset className="space-y-2 rounded border border-border-default p-3" disabled={props.disabled}>
      <legend id={`${ids}-legend`} className="px-1 text-micro font-medium uppercase text-fg-muted">
        {t("rule.row", { n })}
      </legend>
      <div className="grid gap-3 sm:grid-cols-[1fr_auto_1fr_auto] sm:items-end">
        <div className="space-y-1">
          <label id={`${ids}-column`} htmlFor={ruleId("column", row.key)} className="block text-micro font-medium text-fg-default">
            {t("rule.column")}
          </label>
          <ColumnPicker
            id={ruleId("column", row.key)}
            labelledBy={`${ids}-legend ${ids}-column`}
            describedBy={describedBy(props.needsProjectId, ...column.map((m) => m.id), ...markIds)}
            invalid={column.length > 0}
            disabled={props.disabled || props.needsProjectId !== undefined}
            value={row.column}
            columns={props.columns}
            onChange={(name) => props.onChange({ column: name })}
          />
        </div>
        <span aria-hidden="true" className="hidden pb-2 sm:block">
          →
        </span>
        <div className="space-y-1">
          <label id={`${ids}-state`} htmlFor={ruleId("state", row.key)} className="block text-micro font-medium text-fg-default">
            {t("rule.state")}
          </label>
          <Select
            id={ruleId("state", row.key)}
            size="md"
            aria-labelledby={`${ids}-legend ${ids}-state`}
            value={row.state}
            disabled={props.disabled || !props.statesOk}
            error={state.length > 0}
            aria-describedby={describedBy(...state.map((m) => m.id))}
            onChange={(e) => props.onChange({ state: e.target.value })}
          >
            <option value="">{t("address.choose")}</option>
            {row.state !== "" && !stateKnown && <option value={row.state}>{row.state}</option>}
            {props.states.map((s) => (
              <option key={s.name} value={s.name}>
                {stateLabel(s)}
              </option>
            ))}
          </Select>
        </div>
        <div className="flex items-center gap-1">
          <Button
            id={ruleId("up", row.key)}
            size="md"
            variant="ghost"
            aria-label={t("rule.up", { n })}
            aria-disabled={atStart || undefined}
            className={atStart ? "opacity-40" : ""}
            onClick={() => props.onMove(-1)}
          >
            <ArrowUp className="h-4 w-4" aria-hidden />
          </Button>
          <Button
            id={ruleId("down", row.key)}
            size="md"
            variant="ghost"
            aria-label={t("rule.down", { n })}
            aria-disabled={atEnd || undefined}
            className={atEnd ? "opacity-40" : ""}
            onClick={() => props.onMove(1)}
          >
            <ArrowDown className="h-4 w-4" aria-hidden />
          </Button>
          <Button
            size="md"
            variant="ghost"
            aria-label={t("rule.remove", { n, column: row.column || "—", state: row.state || "—" })}
            onClick={props.onRemove}
          >
            <Trash2 className="h-4 w-4" aria-hidden />
          </Button>
        </div>
      </div>
      <Problems messages={[...column, ...state]} />
      <RowMarks marks={props.marks} idPrefix={ids} muted={props.muted} />
    </fieldset>
  );
}
