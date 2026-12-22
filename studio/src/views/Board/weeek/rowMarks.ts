// The marks under a row of the import rules, the status map and the tag map
// (spec/screens.md, "Отметки строки"). A mark never blocks a save. Two sources:
// the state document (what the last pass saw of a SAVED row) and the lists the
// form has read. No React: the blocks and their tests share these rules.

import type { WeeekDegradedRow, WeeekTag } from "@/api/weeek";
import { degradedRowFor, presenceOf, TRIGGER_LABELS, type NameRow, type SettingsValues, type TagDraft } from "./settingsModel";
import { t } from "./texts";
import type { ColumnsState, ListState } from "./useSettingsLists";
import { absoluteWhen, relativeWhen } from "./weeekTime";

export type MarkTone = "warning" | "info" | "neutral";

export interface Mark {
  id: string;
  tone: MarkTone;
  text: string;
  /** The full text behind "Show boards", when the mark names more boards than it shows. */
  boards?: string;
}

/** How many board titles a mark names before "Show boards". */
export const BOARDS_SHOWN = 3;

const list = (names: string[]) => names.join(", ");
const short = (names: string[]) => (names.length > BOARDS_SHOWN ? `${list(names.slice(0, BOARDS_SHOWN))}, …` : list(names));

function when(since: string | undefined): string {
  return since ? `${relativeWhen(since)} · ${absoluteWhen(since)}` : t("status.unknown");
}

/**
 * The state document's note belongs to a SAVED row of the SAVED project: an
 * edited row, or any row after the project was changed, loses it.
 */
export function savedRowNote(
  rows: WeeekDegradedRow[] | undefined,
  kind: "import_rules" | "status_map",
  row: NameRow,
  values: SettingsValues,
  saved: SettingsValues,
): WeeekDegradedRow | undefined {
  if (values.projectId !== saved.projectId) return undefined;
  const was = (kind === "import_rules" ? saved.rules : saved.statusMap).find((r) => r.key === row.key);
  if (!was || was.state !== row.state || was.column !== row.column) return undefined;
  return degradedRowFor(rows, kind, row);
}

export interface ColumnMarkInput {
  kind: "import_rules" | "status_map";
  row: NameRow;
  note: WeeekDegradedRow | undefined;
  /** The list the form reads; null in the summary, which reads nothing. */
  columns: ColumnsState | null;
  projectId: number | null;
}

/** The marks of a row's column name, top to bottom as the spec's table orders them. */
export function columnMarks({ kind, row, note, columns, projectId }: ColumnMarkInput): Mark[] {
  const marks: Mark[] = [];
  const rules = kind === "import_rules";
  const column = row.column.trim();
  if (note) {
    const params = { column: note.column_name, state: note.state, n: note.affected };
    if (note.reason === "column_missing") {
      marks.push({
        id: "noColumn",
        tone: "warning",
        text: t(rules ? "rule.noColumn" : "smap.noColumn", { ...params, when: when(note.since) }),
      });
    } else if (note.reason === "state_missing") {
      marks.push({ id: "stateGone", tone: "warning", text: t(rules ? "rule.stateGone" : "smap.stateGone", params) });
    } else {
      // An unknown reason is shown as it is, never an error.
      marks.push({ id: "note", tone: "warning", text: `${row.state} ↔ ${column}: ${note.reason}` });
    }
  }
  if (!columns || column === "" || projectId === null) return marks;
  // A list of another project says nothing about this one.
  if (columns.forId !== null && columns.forId !== projectId) return marks;
  if (columns.status === "loading") return marks;

  const missingNoted = note?.reason === "column_missing";
  const unverified: Mark = { id: "unverified", tone: "info", text: t("rule.unverified") };
  if (columns.status !== "ok") {
    if (!missingNoted) marks.push(unverified);
    return marks;
  }

  const presence = presenceOf(column, columns.items);
  if (!presence.found) {
    if (missingNoted) return marks;
    if (!columns.complete) marks.push(unverified);
    else {
      marks.push({
        id: "unknown",
        tone: "warning",
        text: t(rules ? "rule.unknownInProject" : "smap.unknownInProject"),
      });
    }
    return marks;
  }

  if (presence.off.length === 0) {
    marks.push({
      id: "allBoards",
      tone: "neutral",
      text: t("rule.allBoards", { n: presence.total }),
      boards: presence.on.length > BOARDS_SHOWN ? t("union.boards", { boards: list(presence.on) }) : undefined,
    });
  } else {
    const long = presence.on.length > BOARDS_SHOWN || presence.off.length > BOARDS_SHOWN;
    marks.push({
      id: "partialBoards",
      tone: "neutral",
      text: t("rule.partialBoards", { boards: short(presence.on), others: short(presence.off) }),
      boards: long ? t("rule.partialBoards", { boards: list(presence.on), others: list(presence.off) }) : undefined,
    });
  }
  if (presence.duplicateOn.length > 0) {
    marks.push({
      id: "duplicate",
      tone: rules ? "info" : "warning",
      text: t(rules ? "union.duplicate" : "smap.duplicateColumn", { board: list(presence.duplicateOn) }),
    });
  }
  return marks;
}

/** The marks of a tag row: a tag the workspace no longer has, a label that starts a bot. */
export function tagMarks(row: TagDraft, tags: ListState<WeeekTag> | null): Mark[] {
  const marks: Mark[] = [];
  if (row.tagId !== null && tags?.status === "ok" && !tags.items.some((x) => x.id === row.tagId)) {
    marks.push({ id: "gone", tone: "warning", text: t("tags.gone") });
  }
  const label = row.label.trim();
  if (TRIGGER_LABELS.includes(label)) {
    marks.push({ id: "trigger", tone: "warning", text: t("tags.trigger", { label }) });
  }
  return marks;
}
