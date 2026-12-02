// The "Column map" block of the WEEEK sync screen (spec/screens.md, "Блок
// «Карта»", "Столбец завершения и инертность", "Подсказка «выполнено в WEEEK
// раньше → done»"). View mode lists "{state} ↔ {column}" with the marks the
// reading calls for; edit mode is a list of row groups with the client-side
// check of the map (injective by state and by column), no pre-fill and no
// matching by name. The text of the forced-done rule lives here, always visible.

import { useEffect, useId, useRef, type RefObject } from "react";

import type { WeeekBinding, WeeekColumn } from "@/api/weeek";
import type { NativeState } from "@/api/native";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";
import { failureText } from "./errorText";
import type { BlockMode } from "./AddressBlock";
import {
  columnLabel,
  doneRowIndex,
  FORCED_DONE_ANCHOR,
  stateLabel,
  unmappedColumns,
  unmappedStates,
  type DraftRow,
  type RowCheck,
} from "./settingsModel";
import { t } from "./texts";
import type { ListState } from "./useSettingsLists";

export interface MapBlockProps {
  mode: BlockMode;
  binding: WeeekBinding | null;
  /** The rows as the form shows them (the saved ones in view mode). */
  rows: DraftRow[];
  checks: RowCheck[];
  states: ListState<NativeState>;
  columns: ListState<WeeekColumn>;
  /** The names saved with the binding, for columns not (yet) in the loaded list. */
  savedColumnNames: Map<number, string>;
  /** The map belongs to the previous board (the board was changed in the form). */
  boardChanged: boolean;
  disabled: boolean;
  /** Violations of the server by row index. */
  rowProblems: Map<number, string[]>;
  /** The row whose state list takes focus (a row just added). */
  focusRowKey: number | null;
  onRow: (key: number, patch: Partial<Pick<DraftRow, "state" | "columnId">>) => void;
  onRemove: (key: number) => void;
  onAdd: () => void;
  onRetryStates: () => void;
  onRetryColumns: () => void;
  /** The map can be edited: the board is chosen. */
  boardChosen: boolean;
}

export function MapBlock(props: MapBlockProps) {
  const ids = useId();
  const { mode, rows, states, columns } = props;
  const heading = (
    <h2 id={`${ids}-heading`} className="text-sm font-semibold text-fg-default">
      {t("map.heading")}
    </h2>
  );

  if (mode === "locked") {
    return (
      <Card role="region" aria-labelledby={`${ids}-heading`} className="space-y-2 text-label">
        {heading}
        <p className="text-micro text-fg-muted">{t("address.needsToken")}</p>
      </Card>
    );
  }

  const statesOk = states.status === "ok";
  const columnsOk = columns.status === "ok";
  // The editable form needs both lists; without them the saved map is only shown.
  const editable = mode === "edit" && statesOk && columnsOk;
  const doneIndex = doneRowIndex(rows);

  const statesError = mode === "edit" && states.status === "error";
  const columnsError = mode === "edit" && columns.status === "error" && props.boardChosen;
  const statesDetail = states.failure ? failureText(states.failure)?.text : null;
  const columnsDetail = columns.failure ? failureText(columns.failure)?.text : null;

  const unmappedS = statesOk ? unmappedStates(states.items, rows) : [];
  const unmappedC = columnsOk ? unmappedColumns(columns.items, rows) : [];

  return (
    <Card role="region" aria-labelledby={`${ids}-heading`} className="space-y-3 text-label">
      {heading}

      {props.boardChanged && (
        <InlineBanner tone="warning" layout="inline">
          {t("map.boardChanged")}
        </InlineBanner>
      )}
      {statesError && (
        <InlineBanner
          tone="danger"
          layout="inline"
          action={
            <Button size="sm" variant="secondary" onClick={props.onRetryStates} disabled={props.disabled}>
              {t("action.retry")}
            </Button>
          }
        >
          <p>{t("map.statesUnavailable")}</p>
          {statesDetail && <p className="mt-1">{statesDetail}</p>}
        </InlineBanner>
      )}
      {columnsError && (
        <InlineBanner
          tone="danger"
          layout="inline"
          action={
            <Button size="sm" variant="secondary" onClick={props.onRetryColumns} disabled={props.disabled}>
              {t("action.retry")}
            </Button>
          }
        >
          <p>{t("address.listError")}</p>
          {columnsDetail && <p className="mt-1">{columnsDetail}</p>}
        </InlineBanner>
      )}
      {mode === "edit" && (states.status === "loading" || columns.status === "loading") && (
        <p className="flex items-center gap-2 text-micro text-fg-muted">
          <Spinner size="xs" />
        </p>
      )}

      {rows.length === 0 && <p className="text-micro text-fg-muted">{t("map.empty")}</p>}

      {editable ? (
        <ul className="space-y-3">
          {rows.map((row, i) => (
            <li key={row.key}>
              <EditRow
                row={row}
                index={i}
                check={props.checks[i]}
                problems={props.rowProblems.get(i) ?? []}
                states={states.items}
                columns={columns.items}
                savedColumnNames={props.savedColumnNames}
                done={i === doneIndex}
                disabled={props.disabled}
                autoFocus={props.focusRowKey === row.key}
                onRow={props.onRow}
                onRemove={props.onRemove}
              />
            </li>
          ))}
        </ul>
      ) : (
        <ul className="space-y-1" aria-label={t("map.heading")}>
          {rows.map((row, i) => (
            <ViewRow
              key={row.key}
              row={row}
              columnName={
                row.columnId === null ? "" : columnLabel(row.columnId, columns.items, props.savedColumnNames.get(row.columnId))
              }
              degraded={props.binding?.degraded?.rows?.find(
                (d) => d.state === row.state && d.column_id === row.columnId,
              )}
              done={i === doneIndex}
            />
          ))}
        </ul>
      )}

      {!editable && doneIndex >= 0 && <p className="text-micro text-fg-muted">{t("map.doneMarkerHint")}</p>}

      {editable && (
        <Button size="md" variant="secondary" onClick={props.onAdd} disabled={props.disabled}>
          {t("map.add")}
        </Button>
      )}

      {doneIndex < 0 && rows.length > 0 && <p className="text-micro text-fg-muted">{t("map.noDone")}</p>}

      {(unmappedS.length > 0 || unmappedC.length > 0) && (
        <div className="space-y-2">
          {unmappedS.length > 0 && (
            <Chips title={t("map.unmappedStates")} items={unmappedS.map((s) => s.name)} />
          )}
          {unmappedC.length > 0 && (
            <Chips title={t("map.unmappedColumns")} items={unmappedC.map((c) => c.name)} />
          )}
        </div>
      )}
      {(unmappedS.length > 0 || unmappedC.length > 0) && (
        <p className="text-micro text-fg-muted">{t("map.inertHint")}</p>
      )}

      {/* The one home of the forced-done rule: visible text, not a tooltip. */}
      <div id={FORCED_DONE_ANCHOR} tabIndex={-1} className="space-y-1 outline-none" data-testid="weeek-forced-done">
        <p className="text-micro font-medium text-fg-default">{t("hint.forcedDone.title")}</p>
        <p className="text-micro text-fg-muted">{t("hint.forcedDone")}</p>
      </div>
    </Card>
  );
}

function Chips({ title, items }: { title: string; items: string[] }) {
  return (
    <div>
      <h3 className="text-micro font-medium text-fg-default">{title}</h3>
      <ul className="mt-1 flex flex-wrap gap-1">
        {items.map((name) => (
          <li key={name} className="rounded border border-border-default px-1.5 py-0.5 font-mono text-micro">
            {name}
          </li>
        ))}
      </ul>
    </div>
  );
}

function ViewRow(props: {
  row: DraftRow;
  columnName: string;
  degraded?: { reason: string; affected: number };
  done: boolean;
}) {
  const { row, degraded } = props;
  return (
    <li className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
      <span className="font-mono">{row.state}</span>
      <span aria-hidden="true">↔</span>
      <span>{props.columnName}</span>
      {props.done && (
        <span className="rounded bg-surface-2 px-1.5 py-0.5 text-micro">{t("map.doneMarker")}</span>
      )}
      {degraded?.reason === "column_missing" && (
        <span className="text-micro text-warning-fg">
          {t("map.columnMissing")} · {degraded.affected}
        </span>
      )}
      {degraded?.reason === "state_missing" && (
        <span className="text-micro text-warning-fg">
          {t("map.stateMissing")} · {degraded.affected}
        </span>
      )}
    </li>
  );
}

function EditRow(props: {
  row: DraftRow;
  index: number;
  check: RowCheck | undefined;
  problems: string[];
  states: NativeState[];
  columns: WeeekColumn[];
  savedColumnNames: Map<number, string>;
  done: boolean;
  disabled: boolean;
  autoFocus: boolean;
  onRow: MapBlockProps["onRow"];
  onRemove: MapBlockProps["onRemove"];
}) {
  const ids = useId();
  const { row, check } = props;
  const stateRef: RefObject<HTMLSelectElement | null> = useRef<HTMLSelectElement | null>(null);
  useEffect(() => {
    if (props.autoFocus) stateRef.current?.focus();
    // Focus once, when the row appears.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const stateKnown = props.states.some((s) => s.name === row.state);
  const columnKnown = row.columnId !== null && props.columns.some((c) => c.id === row.columnId);
  const columnText =
    row.columnId === null ? "" : columnLabel(row.columnId, props.columns, props.savedColumnNames.get(row.columnId));

  const messages: { id: string; text: string; field: "state" | "column" | "row" }[] = [];
  if (check?.incomplete) {
    messages.push({ id: `${ids}-incomplete`, text: t("map.rowIncomplete"), field: row.state === "" ? "state" : "column" });
  }
  if (check?.stateDuplicate) {
    messages.push({
      id: `${ids}-state-dup`,
      text: t("map.stateDuplicated", { state: row.state, column: check.stateDuplicate.column }),
      field: "state",
    });
  }
  if (check?.columnDuplicate) {
    messages.push({
      id: `${ids}-column-dup`,
      text: t("map.columnDuplicated", { column: columnText, state: check.columnDuplicate.state }),
      field: "column",
    });
  }
  props.problems.forEach((text, i) => messages.push({ id: `${ids}-server-${i}`, text, field: "row" }));

  const stateMessages = messages.filter((m) => m.field === "state" || m.field === "row");
  const columnMessages = messages.filter((m) => m.field === "column" || m.field === "row");
  const label = t("map.row", { n: props.index + 1 });
  const removeName = t("map.remove", {
    state: row.state || (row.columnId === null ? label : "—"),
    column: columnText || "—",
  });

  return (
    <fieldset className="space-y-2 rounded border border-border-default p-3" disabled={props.disabled}>
      <legend id={`${ids}-legend`} className="px-1 text-micro font-medium text-fg-default">
        {label}
      </legend>
      <div className="grid gap-3 sm:grid-cols-[1fr_1fr_auto] sm:items-end">
        <div className="space-y-1">
          <label id={`${ids}-state-label`} htmlFor={`${ids}-state`} className="block text-micro font-medium text-fg-default">
            {t("map.state")}
          </label>
          <Select
            id={`${ids}-state`}
            ref={stateRef}
            size="md"
            aria-labelledby={`${ids}-legend ${ids}-state-label`}
            value={row.state}
            error={stateMessages.length > 0}
            aria-describedby={stateMessages.length > 0 ? stateMessages.map((m) => m.id).join(" ") : undefined}
            onChange={(e) => props.onRow(row.key, { state: e.target.value })}
          >
            <option value="">{t("address.choose")}</option>
            {row.state !== "" && !stateKnown && (
              <option value={row.state}>{`${row.state} (${t("map.stateMissing")})`}</option>
            )}
            {props.states.map((s) => (
              <option key={s.name} value={s.name}>
                {stateLabel(s)}
              </option>
            ))}
          </Select>
        </div>
        <div className="space-y-1">
          <label id={`${ids}-column-label`} htmlFor={`${ids}-column`} className="block text-micro font-medium text-fg-default">
            {t("map.column")}
          </label>
          <Select
            id={`${ids}-column`}
            size="md"
            aria-labelledby={`${ids}-legend ${ids}-column-label`}
            value={row.columnId === null ? "" : String(row.columnId)}
            error={columnMessages.length > 0}
            aria-describedby={columnMessages.length > 0 ? columnMessages.map((m) => m.id).join(" ") : undefined}
            onChange={(e) =>
              props.onRow(row.key, { columnId: e.target.value === "" ? null : Number(e.target.value) })
            }
          >
            <option value="">{t("address.choose")}</option>
            {row.columnId !== null && !columnKnown && (
              <option value={String(row.columnId)}>{`${columnText} (${t("address.notFound")})`}</option>
            )}
            {props.columns.map((c) => (
              <option key={c.id} value={String(c.id)}>
                {c.name}
              </option>
            ))}
          </Select>
        </div>
        <Button size="md" variant="ghost" aria-label={removeName} onClick={() => props.onRemove(row.key)}>
          ×
        </Button>
      </div>
      {props.done && (
        <p className="text-micro">
          <span className="rounded bg-surface-2 px-1.5 py-0.5 font-medium">{t("map.doneMarker")}</span>{" "}
          <span className="text-fg-muted">{t("map.doneMarkerHint")}</span>
        </p>
      )}
      {messages.map((m) => (
        <p key={m.id} id={m.id} className="text-micro text-danger-fg">
          {m.text}
        </p>
      ))}
    </fieldset>
  );
}
