// The "Statuses" block of the WEEEK sync screen (spec/screens.md, "Блок
// «Статусы»"): the map "state ↔ column name" (injective both ways), the two
// completion checkboxes, the moves the last pass skipped, and the one home of
// the "done in WEEEK first" text.

import { Trash2 } from "lucide-react";
import { useId } from "react";

import type { NativeState } from "@/api/native";
import type { WeeekDegradedSkip } from "@/api/weeek";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Checkbox } from "@/components/ui/Checkbox";
import { Select } from "@/components/ui/Select";
import {
  BlockCard,
  CollapsibleList,
  ColumnPicker,
  describedBy,
  ListNote,
  Problems,
  RowMarks,
  type BlockProps,
} from "./blockParts";
import { IncompleteColumns, StatesUnavailable } from "./ImportBlock";
import { columnMarks, savedRowNote, type Mark } from "./rowMarks";
import {
  checkStatus,
  doneRowIndex,
  FORCED_DONE_ANCHOR,
  newRowKey,
  stateLabel,
  unmappedColumns,
  unmappedStates,
  violationLine,
  type NameRow,
  type PlacedViolation,
  type StatusCheck,
} from "./settingsModel";
import { hasText, t, tDynamic } from "./texts";
import type { ColumnsState } from "./useSettingsLists";

const rowId = (part: string, key: number) => `weeek-status-${part}-${key}`;

export function StatusesBlock(props: BlockProps) {
  const ids = useId();
  const { mode, values, saved, binding, lists } = props;
  const title = t("smap.heading");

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
      kind: "status_map",
      row,
      note: savedRowNote(degraded, "status_map", row, values, saved),
      columns,
      projectId: values.projectId,
    });
  const done = doneRowIndex(values.statusMap);

  const summary = (
    <ul className="space-y-2" aria-label={title}>
      {values.statusMap.map((row, i) => (
        <li key={row.key}>
          <p className="flex flex-wrap items-center gap-2">
            <span className="font-mono">{row.state}</span>
            <span aria-hidden="true">↔</span>
            <span className="font-medium">{row.column}</span>
            {i === done && <Badge>{t("smap.doneMarker")}</Badge>}
          </p>
          <RowMarks marks={marksOf(row)} idPrefix={rowId("mark", row.key)} muted={muted} />
        </li>
      ))}
    </ul>
  );

  const intro = (
    <>
      <p className="text-micro text-fg-muted">{t("smap.lead")}</p>
      <p className="text-micro text-fg-muted">{t("smap.hint")}</p>
    </>
  );

  const skips = <Skips skips={binding?.degraded?.skips ?? []} muted={muted} />;

  // The one home of the forced-done rule: visible text, in the summary and in the form.
  const forcedDone = (
    <div
      id={FORCED_DONE_ANCHOR}
      tabIndex={-1}
      className="space-y-1 rounded border-l-2 border-accent bg-surface-2 px-3 py-2 outline-none"
      data-testid="weeek-forced-done"
    >
      <p className="text-micro font-medium text-fg-default">{t("hint.forcedDone.title")}</p>
      <p className="text-micro text-fg-muted">{t("hint.forcedDone")}</p>
    </div>
  );

  if (mode === "view") {
    return (
      <BlockCard title={title}>
        {intro}
        {values.statusMap.length === 0 ? <p className="text-micro text-fg-muted">{t("smap.empty")}</p> : summary}
        {done >= 0 && <p className="text-micro text-fg-muted">{t("smap.doneMarkerHint")}</p>}
        {done < 0 && values.statusMap.length > 0 && <p className="text-micro text-fg-muted">{t("smap.noDone")}</p>}
        <dl className="space-y-1">
          {(
            [
              ["smap.markCompleted", values.markCompleted],
              ["smap.closeCompleted", values.closeCompleted],
            ] as const
          ).map(([key, on]) => (
            <div key={key} className="flex flex-wrap items-center gap-2">
              <dt>{t(key)}</dt>
              <dd>
                <Badge variant={on ? "success" : "neutral"}>{on ? t("common.on") : t("common.off")}</Badge>
              </dd>
            </div>
          ))}
        </dl>
        {forcedDone}
        {skips}
      </BlockCard>
    );
  }

  // ---- edit ---------------------------------------------------------------------
  const statesOk = lists.states.status === "ok";
  const statesFailed = lists.states.status === "error";
  const needsProject = values.projectId === null;
  const checks = checkStatus(values.statusMap);
  const problems =
    checks.reduce(
      (n, c) => n + (c.incomplete ? 1 : 0) + (c.stateDuplicate ? 1 : 0) + (c.columnDuplicate ? 1 : 0),
      0,
    ) +
    props.violations.filter((p) => p.place.at === "status" && values.statusMap.some((r) => p.place.at === "status" && r.key === p.place.key)).length;

  const changeRow = (key: number, patch: Partial<NameRow>) =>
    props.change(
      { statusMap: values.statusMap.map((r) => (r.key === key ? { ...r, ...patch } : r)) },
      (p) => p.at === "status" && p.key === key,
    );
  const add = () => {
    const key = newRowKey();
    props.change({ statusMap: [...values.statusMap, { key, state: "", column: "" }] });
    props.focus(rowId("state", key));
  };

  const columnsRead = lists.columns.status === "ok" && lists.columns.forId === values.projectId;
  const freeStates = statesOk ? unmappedStates(lists.states.items, values.statusMap) : [];
  const freeColumns = columnsRead ? unmappedColumns(lists.columns.items, values.statusMap) : [];

  return (
    <BlockCard title={title} problems={problems}>
      {intro}
      {statesFailed && <StatesUnavailable lists={lists} disabled={props.disabled} live={false} />}
      {needsProject && (
        <p id={`${ids}-needs-project`} className="text-micro text-fg-muted">
          {t("block.needsProject")}
        </p>
      )}
      {/* The column list is announced by the Import block; here it is only shown. */}
      <ListNote
        list={lists.columns}
        loadingText={t("union.loading")}
        onRetry={() => values.projectId !== null && lists.loadColumns(values.projectId)}
        disabled={props.disabled}
        announce={false}
      />
      <IncompleteColumns columns={lists.columns} live={false} />

      {values.statusMap.length === 0 && <p className="text-micro text-fg-muted">{t("smap.empty")}</p>}

      {statesFailed ? (
        summary
      ) : (
        <ul className="space-y-3">
          {values.statusMap.map((row, i) => (
            <li key={row.key}>
              <StatusRow
                row={row}
                index={i}
                done={i === done}
                check={checks[i]!}
                violations={props.violations.filter((p) => p.place.at === "status" && p.place.key === row.key)}
                lineOf={(p) => violationLine(p, values)}
                marks={marksOf(row)}
                muted={muted}
                states={lists.states.items}
                statesOk={statesOk}
                columns={lists.columns}
                needsProjectId={needsProject ? `${ids}-needs-project` : undefined}
                disabled={props.disabled}
                onChange={(patch) => changeRow(row.key, patch)}
                onRemove={() => props.change({ statusMap: values.statusMap.filter((r) => r.key !== row.key) })}
              />
            </li>
          ))}
        </ul>
      )}
      {!statesFailed && (
        <Button size="md" variant="secondary" onClick={add} disabled={props.disabled || !statesOk}>
          {t("smap.add")}
        </Button>
      )}
      {done < 0 && values.statusMap.length > 0 && <p className="text-micro text-fg-muted">{t("smap.noDone")}</p>}

      {(freeStates.length > 0 || freeColumns.length > 0) && (
        <div className="space-y-2">
          <div className="grid gap-3 sm:grid-cols-2">
            {freeStates.length > 0 && (
              <Chips title={t("smap.unmappedStates")} items={freeStates.map((s) => s.name)} />
            )}
            {freeColumns.length > 0 && (
              <Chips title={t("smap.unmappedColumns")} items={freeColumns.map((c) => c.name)} />
            )}
          </div>
          <p className="text-micro text-fg-muted">{t("smap.inertHint")}</p>
        </div>
      )}

      <div className="space-y-2 border-t border-border-default pt-3">
        <Checkbox
          label={t("smap.markCompleted")}
          checked={values.markCompleted}
          disabled={props.disabled}
          aria-describedby={`${ids}-mark-hint`}
          onChange={(e) => props.change({ markCompleted: e.target.checked })}
        />
        <p id={`${ids}-mark-hint`} className="pl-5 text-micro text-fg-muted">
          {t("smap.markCompleted.hint")}
        </p>
        <Checkbox
          label={t("smap.closeCompleted")}
          checked={values.closeCompleted}
          disabled={props.disabled}
          aria-describedby={`${ids}-close-hint`}
          onChange={(e) => props.change({ closeCompleted: e.target.checked })}
        />
        <p id={`${ids}-close-hint`} className="pl-5 text-micro text-fg-muted">
          {t("smap.closeCompleted.hint")}
        </p>
      </div>
      {forcedDone}
      {skips}
    </BlockCard>
  );
}

function StatusRow(props: {
  row: NameRow;
  index: number;
  done: boolean;
  check: StatusCheck;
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
  onRemove: () => void;
}) {
  const ids = useId();
  const { row, check } = props;

  const state: { id: string; text: string }[] = [];
  const column: { id: string; text: string }[] = [];
  if (check.incomplete) {
    (row.state === "" ? state : column).push({ id: `${ids}-incomplete`, text: t("smap.incomplete") });
  }
  if (check.stateDuplicate) {
    state.push({
      id: `${ids}-state-duplicated`,
      text: t("smap.stateDuplicated", { state: row.state, column: check.stateDuplicate.column }),
    });
  }
  if (check.columnDuplicate) {
    column.push({
      id: `${ids}-column-duplicated`,
      text: t("smap.columnDuplicated", { column: row.column, state: check.columnDuplicate.state }),
    });
  }
  props.violations.forEach((p, i) => {
    (p.v.field.endsWith(".state") ? state : column).push({ id: `${ids}-server-${i}`, text: props.lineOf(p) });
  });
  const markIds = props.marks.map((m) => `${ids}-${m.id}`);
  const stateKnown = props.states.some((s) => s.name === row.state);

  return (
    <fieldset className="space-y-2 rounded border border-border-default p-3" disabled={props.disabled}>
      <legend id={`${ids}-legend`} className="px-1 text-micro font-medium uppercase text-fg-muted">
        {t("smap.row", { n: props.index + 1 })}
      </legend>
      <div className="grid gap-3 sm:grid-cols-[1fr_auto_1fr_auto] sm:items-end">
        <div className="space-y-1">
          <label id={`${ids}-state`} htmlFor={rowId("state", row.key)} className="block text-micro font-medium text-fg-default">
            {t("smap.state")}
          </label>
          <Select
            id={rowId("state", row.key)}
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
        <span aria-hidden="true" className="hidden pb-2 sm:block">
          ↔
        </span>
        <div className="space-y-1">
          <label id={`${ids}-column`} htmlFor={rowId("column", row.key)} className="block text-micro font-medium text-fg-default">
            {t("smap.column")}
          </label>
          <ColumnPicker
            id={rowId("column", row.key)}
            labelledBy={`${ids}-legend ${ids}-column`}
            describedBy={describedBy(props.needsProjectId, ...column.map((m) => m.id), ...markIds)}
            invalid={column.length > 0}
            disabled={props.disabled || props.needsProjectId !== undefined}
            value={row.column}
            columns={props.columns}
            onChange={(name) => props.onChange({ column: name })}
          />
        </div>
        <Button
          size="md"
          variant="ghost"
          aria-label={t("smap.remove", { state: row.state || "—", column: row.column || "—" })}
          onClick={props.onRemove}
        >
          <Trash2 className="h-4 w-4" aria-hidden />
        </Button>
      </div>
      {props.done && (
        <p className="text-micro">
          <Badge>{t("smap.doneMarker")}</Badge> <span className="text-fg-muted">{t("smap.doneMarkerHint")}</span>
        </p>
      )}
      <Problems messages={[...state, ...column]} />
      <RowMarks marks={props.marks} idPrefix={ids} muted={props.muted} />
    </fieldset>
  );
}

function Chips({ title, items }: { title: string; items: string[] }) {
  return (
    <div>
      <h3 className="text-micro font-medium text-fg-default">{title}</h3>
      <CollapsibleList
        label={title}
        className="mt-1 flex flex-wrap gap-1"
        items={items.map((name) => (
          <li key={name} className="rounded border border-border-default px-1.5 py-0.5 font-mono text-micro">
            {name}
          </li>
        ))}
      />
    </div>
  );
}

/** The moves the last pass skipped: a board has no column of the name, or two. */
function Skips({ skips, muted }: { skips: WeeekDegradedSkip[]; muted: boolean }) {
  if (skips.length === 0) return null;
  const reason = (r: string) => {
    const key = r === "column_absent" ? "skips.absent" : r === "column_ambiguous" ? "skips.ambiguous" : "";
    return hasText(key) ? tDynamic(key) : r;
  };
  return (
    <div className={`space-y-1 ${muted ? "text-fg-muted" : ""}`} data-testid="weeek-skips">
      <h3 className="text-micro font-medium text-fg-default">{t("skips.heading")}</h3>
      {muted && <p className="text-micro">{t("status.history")}</p>}
      <p className="text-micro text-fg-muted">{t("skips.lead")}</p>
      <CollapsibleList
        label={t("skips.heading")}
        items={skips.map((s) => (
          <li key={`${s.task_id}-${s.column_name}`} className="text-micro">
            {t("skips.item", {
              task: s.task_id,
              board: s.board_title,
              column: s.column_name,
              reason: reason(s.reason),
            })}
          </li>
        ))}
      />
    </div>
  );
}
