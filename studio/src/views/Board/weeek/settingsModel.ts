// The pure rules of the settings blocks of the WEEEK sync screen (spec/screens.md,
// "Блок «Проект и доска»", "Блок «Карта»", "Блок «Входное состояние и
// интервал»", "Слой правок", "Нарушения настроек"): what the form holds, which
// edits are on top of the saved settings, the client-side checks of the map,
// the unmapped lists, the interval set, and where a server violation lands.
// No React, no network: the components and their tests share these rules.

import type { WeeekBinding, WeeekColumn, WeeekSettings, WeeekViolation } from "@/api/weeek";
import type { NativeState } from "@/api/native";
import { violationText } from "./errorText";
import { t, type TextKey } from "./texts";

/** The anchor of the forced-done text in the map block: the counter hint of the status block links to it. */
export const FORCED_DONE_ANCHOR = "weeek-forced-done-hint";

/** The default entry state of a new binding and the default interval (contracts: R6 body rules). */
export const DEFAULT_ENTRY_STATE = "inbox";
export const DEFAULT_INTERVAL_SECONDS = 120;

/** The interval set of the studio (ФТ-12: the floor of 1 minute is the list itself). */
export const INTERVAL_SET: readonly { seconds: number; key: TextKey }[] = [
  { seconds: 60, key: "interval.1" },
  { seconds: 120, key: "interval.2" },
  { seconds: 300, key: "interval.5" },
  { seconds: 900, key: "interval.15" },
  { seconds: 1800, key: "interval.30" },
  { seconds: 3600, key: "interval.60" },
];

/** One row of the map as the form holds it; `key` only identifies the row for React. */
export interface DraftRow {
  key: number;
  /** The state name; "" while none is chosen. */
  state: string;
  /** The WEEEK column id; null while none is chosen (and after a board change). */
  columnId: number | null;
}

/** All the settings fields as the form shows them. */
export interface SettingsValues {
  projectId: number | null;
  boardId: number | null;
  rows: DraftRow[];
  /** "" while none is chosen. */
  entryState: string;
  intervalSeconds: number;
}

/**
 * The operator's edits over the saved settings. A field that is `undefined` is
 * not edited: the form shows the saved value ("Слой правок"). `null` is an
 * edit too (a cleared project or board).
 */
export interface SettingsEdits {
  projectId?: number | null;
  boardId?: number | null;
  rows?: DraftRow[];
  entryState?: string;
  intervalSeconds?: number;
}

export function savedValues(binding: WeeekBinding | null): SettingsValues {
  if (!binding) {
    return {
      projectId: null,
      boardId: null,
      rows: [],
      entryState: DEFAULT_ENTRY_STATE,
      intervalSeconds: DEFAULT_INTERVAL_SECONDS,
    };
  }
  return {
    projectId: binding.project_id,
    boardId: binding.board_id,
    // Saved rows carry negative keys so they never collide with the keys of rows added later.
    rows: (binding.mapping ?? []).map((r, i) => ({ key: -(i + 1), state: r.state, columnId: r.column_id })),
    entryState: binding.entry_state,
    intervalSeconds: binding.interval_seconds,
  };
}

/** The value of a field is the edit when there is one, else the saved value. */
export function applyEdits(saved: SettingsValues, edits: SettingsEdits): SettingsValues {
  return {
    projectId: edits.projectId !== undefined ? edits.projectId : saved.projectId,
    boardId: edits.boardId !== undefined ? edits.boardId : saved.boardId,
    rows: edits.rows ?? saved.rows,
    entryState: edits.entryState !== undefined ? edits.entryState : saved.entryState,
    intervalSeconds: edits.intervalSeconds !== undefined ? edits.intervalSeconds : saved.intervalSeconds,
  };
}

function sameRows(a: DraftRow[], b: DraftRow[]): boolean {
  return a.length === b.length && a.every((r, i) => r.state === b[i]!.state && r.columnId === b[i]!.columnId);
}

/** Equality of two sets of settings by VALUE (row keys and times do not count). */
export function sameSettings(a: SettingsValues, b: SettingsValues): boolean {
  return (
    a.projectId === b.projectId &&
    a.boardId === b.boardId &&
    a.entryState === b.entryState &&
    a.intervalSeconds === b.intervalSeconds &&
    sameRows(a.rows, b.rows)
  );
}

/** Whether the effective values differ from the saved ones (an edit put back is no edit). */
export function isDirty(saved: SettingsValues, effective: SettingsValues): boolean {
  return !sameSettings(saved, effective);
}

/** The address (project or board) changed against the saved settings. */
export function addressChanged(saved: SettingsValues, effective: SettingsValues): boolean {
  return saved.projectId !== effective.projectId || saved.boardId !== effective.boardId;
}

/** The body of R6 / R7: rows in the order shown, without gaps ("mapping[i]" is row i+1). */
export function buildSettings(values: SettingsValues): WeeekSettings {
  return {
    project_id: values.projectId as number,
    board_id: values.boardId as number,
    mapping: values.rows.map((r) => ({ state: r.state, column_id: r.columnId as number })),
    entry_state: values.entryState,
    interval_seconds: values.intervalSeconds,
  };
}

// --- labels ------------------------------------------------------------------------

/** "{display} ({name})" when the display name differs; terminal states are marked. */
export function stateLabel(state: NativeState): string {
  const base = state.display && state.display !== state.name ? `${state.display} (${state.name})` : state.name;
  return state.terminal ? `${base} · ${t("map.terminal")}` : base;
}

/** The label of a column by id: the loaded name, else the saved name, else "Column #id". */
export function columnLabel(id: number, columns: WeeekColumn[] | null, savedName?: string): string {
  const found = columns?.find((c) => c.id === id);
  return found?.name || savedName || `Column #${id}`;
}

// --- the map checks ------------------------------------------------------------------

export interface RowCheck {
  /** Only one of the two (or neither) is chosen: the row is not sent. */
  incomplete: boolean;
  /** The state is chosen in another row too; the text names that row's column. */
  stateDuplicate: { column: string } | null;
  /** The column is chosen in another row too; the text names that row's state. */
  columnDuplicate: { state: string } | null;
}

/**
 * The client-side check of the map, run on every change before anything is
 * sent (ФТ-4): a state in two rows and a column in two rows mark BOTH rows;
 * a row with one side chosen (or none) is incomplete. `columns` are the loaded
 * columns of the board, only for the names in the texts.
 */
export function checkRows(
  rows: DraftRow[],
  columns: WeeekColumn[] | null,
  savedColumnNames: Map<number, string>,
): RowCheck[] {
  return rows.map((row, i) => {
    const hasState = row.state !== "";
    const hasColumn = row.columnId !== null;
    const stateTwin = hasState ? rows.find((other, j) => j !== i && other.state === row.state) : undefined;
    const columnTwin = hasColumn ? rows.find((other, j) => j !== i && other.columnId === row.columnId) : undefined;
    return {
      incomplete: hasState !== hasColumn || (!hasState && !hasColumn),
      stateDuplicate: stateTwin
        ? {
            column:
              stateTwin.columnId === null
                ? "—"
                : columnLabel(stateTwin.columnId, columns, savedColumnNames.get(stateTwin.columnId)),
          }
        : null,
      columnDuplicate: columnTwin ? { state: columnTwin.state === "" ? "—" : columnTwin.state } : null,
    };
  });
}

/** Whether any row has a problem (blocks "Save settings" and "Create binding"). */
export function rowsInvalid(checks: RowCheck[]): boolean {
  return checks.some((c) => c.incomplete || c.stateDuplicate !== null || c.columnDuplicate !== null);
}

/** The labels of the states that no row maps. */
export function unmappedStates(states: NativeState[], rows: DraftRow[]): NativeState[] {
  const used = new Set(rows.filter((r) => r.columnId !== null).map((r) => r.state));
  return states.filter((s) => !used.has(s.name));
}

/** The columns that no row maps. */
export function unmappedColumns(columns: WeeekColumn[], rows: DraftRow[]): WeeekColumn[] {
  const used = new Set(rows.filter((r) => r.state !== "").map((r) => r.columnId));
  return columns.filter((c) => !used.has(c.id));
}

/** The completion column is the one of the row whose state is `done` (no separate setting). */
export function doneRowIndex(rows: { state: string }[]): number {
  return rows.findIndex((r) => r.state === "done");
}

// --- the interval -----------------------------------------------------------------------

export interface IntervalOption {
  seconds: number;
  label: string;
}

/**
 * The options of the interval list. A saved value outside the set (set through
 * the CLI or REST) is the first option and stays selected: it is never rounded
 * or lost.
 */
export function intervalOptions(current: number): IntervalOption[] {
  const options = INTERVAL_SET.map((o) => ({ seconds: o.seconds, label: t(o.key) }));
  if (INTERVAL_SET.some((o) => o.seconds === current)) return options;
  return [{ seconds: current, label: t("interval.current", { seconds: current }) }, ...options];
}

// --- server violations --------------------------------------------------------------------

/** The violations of a refused save, sorted by the place they are shown at. */
export interface ViolationPlaces {
  /** By field path of the scalar fields: project_id, board_id, interval_seconds, entry_state. */
  fields: Map<string, WeeekViolation[]>;
  /** By row index (0-based) of `mapping[i]`. */
  rows: Map<number, WeeekViolation[]>;
  /** Anything whose path the form does not know: shown with the others above the form. */
  other: WeeekViolation[];
}

const ROW_PATH = /^mapping\[(\d+)\](?:\.(state|column_id))?$/;
const SCALAR_FIELDS = new Set(["project_id", "board_id", "interval_seconds", "entry_state"]);

export function placeViolations(violations: WeeekViolation[]): ViolationPlaces {
  const places: ViolationPlaces = { fields: new Map(), rows: new Map(), other: [] };
  for (const v of violations) {
    const row = ROW_PATH.exec(v.field);
    if (row) {
      const i = Number(row[1]);
      places.rows.set(i, [...(places.rows.get(i) ?? []), v]);
    } else if (SCALAR_FIELDS.has(v.field)) {
      places.fields.set(v.field, [...(places.fields.get(v.field) ?? []), v]);
    } else {
      places.other.push(v);
    }
  }
  return places;
}

/**
 * The text of a violation: the catalog's own where it has one, else the
 * server's English message as is. `column` / `state` fill the placeholders of
 * the column and state texts.
 */
export function violationLine(v: WeeekViolation, params?: Record<string, string>): string {
  return violationText(v.code, v.message, params);
}
