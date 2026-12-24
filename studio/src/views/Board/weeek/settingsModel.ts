// The pure rules of the five settings blocks of the WEEEK sync screen
// (spec/screens.md, "Блок «Подключение»" … "Блок «Комментарии»", "Диалоги
// подтверждения", "Ошибки и нарушения"): what the form holds, which edits are on
// top of the saved settings, the client-side checks of the three tables, where
// a column name is present, which saves widen the import, and where a server
// violation lands. No React, no network: the components and their tests share
// these rules.

import type {
  WeeekBinding,
  WeeekColumn,
  WeeekDegradedRow,
  WeeekMember,
  WeeekSettings,
  WeeekViolation,
} from "@/api/weeek";
import type { NativeState } from "@/api/native";
import { violationText } from "./errorText";
import { t, type TextKey } from "./texts";

/** The anchor of the forced-done text in the statuses block: the counter hint of the status block links to it. */
export const FORCED_DONE_ANCHOR = "weeek-forced-done-hint";

export const DEFAULT_INTERVAL_SECONDS = 120;

/** The interval set of the studio (the floor of 1 minute is the list itself). */
export const INTERVAL_SET: readonly { seconds: number; key: TextKey }[] = [
  { seconds: 60, key: "interval.1" },
  { seconds: 120, key: "interval.2" },
  { seconds: 300, key: "interval.5" },
  { seconds: 900, key: "interval.15" },
  { seconds: 1800, key: "interval.30" },
  { seconds: 3600, key: "interval.60" },
];

/** The trigger labels the product knows about: a tag mapped to one starts a bot. */
export const TRIGGER_LABELS: readonly string[] = ["triage:auto", "needs:approval"];

/** A row of the import rules or of the status map; `key` only identifies the row for the form. */
export interface NameRow {
  key: number;
  /** The state name; "" while none is chosen. */
  state: string;
  /** The WEEEK column name; "" while none is chosen. */
  column: string;
}

/** A row of the tag map. */
export interface TagDraft {
  key: number;
  /** The WEEEK tag id; null while none is chosen. */
  tagId: number | null;
  /** The title cached with the binding, shown until the tag list is read. */
  tagTitle?: string;
  label: string;
}

/** A chosen member of the assignee filter. */
export interface MemberDraft {
  id: string;
  /** "" when neither the list nor the binding knows a name. */
  name: string;
}

let rowSequence = 0;

/** The key of a row added in the form: positive, saved rows carry negative ones. */
export function newRowKey(): number {
  return ++rowSequence;
}

/** All the settings fields as the form shows them. */
export interface SettingsValues {
  projectId: number | null;
  rules: NameRow[];
  assigneeFilter: boolean;
  members: MemberDraft[];
  statusMap: NameRow[];
  tagMap: TagDraft[];
  markCompleted: boolean;
  closeCompleted: boolean;
  commentsFrom: boolean;
  commentsTo: boolean;
  /** "" means the default prefix. */
  prefix: string;
  intervalSeconds: number;
}

/**
 * The operator's edits over the saved settings. A field that is absent is not
 * edited: the form shows the saved value.
 */
export type SettingsEdits = Partial<SettingsValues>;

/** The values of a new binding: the defaults of the server. */
function newValues(): SettingsValues {
  return {
    projectId: null,
    rules: [],
    assigneeFilter: true,
    members: [],
    statusMap: [],
    tagMap: [],
    markCompleted: false,
    closeCompleted: true,
    commentsFrom: false,
    commentsTo: false,
    prefix: "",
    intervalSeconds: DEFAULT_INTERVAL_SECONDS,
  };
}

export function savedValues(binding: WeeekBinding | null): SettingsValues {
  if (!binding) return newValues();
  // Saved rows carry negative keys so they never collide with the keys of rows added later.
  return {
    projectId: binding.project_id,
    rules: (binding.import_rules ?? []).map((r, i) => ({ key: -(i + 1), state: r.state, column: r.column_name })),
    assigneeFilter: binding.assignee_filter,
    members: (binding.assignee_members ?? []).map((m) => ({ id: m.id, name: m.name ?? "" })),
    statusMap: (binding.status_map ?? []).map((r, i) => ({ key: -(i + 1), state: r.state, column: r.column_name })),
    tagMap: (binding.tag_map ?? []).map((r, i) => ({
      key: -(i + 1),
      tagId: r.tag_id,
      tagTitle: r.tag_title,
      label: r.label,
    })),
    markCompleted: binding.mark_completed_on_done,
    closeCompleted: binding.close_on_completed,
    commentsFrom: binding.comments_from_weeek,
    commentsTo: binding.comments_to_weeek,
    prefix: binding.comment_prefix ?? "",
    intervalSeconds: binding.interval_seconds,
  };
}

/** The value of a field is the edit when there is one, else the saved value. */
export function applyEdits(saved: SettingsValues, edits: SettingsEdits): SettingsValues {
  return { ...saved, ...edits };
}

function sameList<T>(a: T[], b: T[], same: (x: T, y: T) => boolean): boolean {
  return a.length === b.length && a.every((x, i) => same(x, b[i]!));
}

const sameNameRow = (a: NameRow, b: NameRow) => a.state === b.state && a.column === b.column;

/** Equality of two sets of settings by VALUE (row keys and cached names do not count). */
export function sameSettings(a: SettingsValues, b: SettingsValues): boolean {
  return (
    a.projectId === b.projectId &&
    a.assigneeFilter === b.assigneeFilter &&
    a.markCompleted === b.markCompleted &&
    a.closeCompleted === b.closeCompleted &&
    a.commentsFrom === b.commentsFrom &&
    a.commentsTo === b.commentsTo &&
    a.prefix === b.prefix &&
    a.intervalSeconds === b.intervalSeconds &&
    sameList(a.rules, b.rules, sameNameRow) &&
    sameList(a.members, b.members, (x, y) => x.id === y.id) &&
    sameList(a.statusMap, b.statusMap, sameNameRow) &&
    sameList(a.tagMap, b.tagMap, (x, y) => x.tagId === y.tagId && x.label === y.label)
  );
}

/** Whether the effective values differ from the saved ones (an edit put back is no edit). */
export function isDirty(saved: SettingsValues, effective: SettingsValues): boolean {
  return !sameSettings(saved, effective);
}

/**
 * The key two column names are compared by: surrounding spaces and case do not
 * count. It follows the server's key (TrimSpace, then simple case folding, one
 * code point for one code point).
 */
export function nameKey(name: string): string {
  let out = "";
  for (const ch of name.trim()) {
    // Dotless i has no simple folding: it is not the same letter as "i".
    if (ch === "ı") {
      out += ch;
      continue;
    }
    const upper = ch.toUpperCase();
    const lower = [...upper].length === 1 ? upper.toLowerCase() : ch.toLowerCase();
    out += [...lower].length === 1 ? lower : ch;
  }
  return out;
}

// --- the request body -----------------------------------------------------------------

/**
 * The body of R6 / R7: the keys of the binding record, rows in the order shown
 * without gaps ("import_rules[i]" is row i+1). `includeMembers: false` leaves
 * `assignee_members` out, so the server puts the token's owner in (a creation
 * before the member list was read).
 */
export function buildSettings(values: SettingsValues, includeMembers = true): WeeekSettings {
  const body: WeeekSettings = {
    project_id: values.projectId as number,
    import_rules: values.rules.map((r) => ({ column_name: r.column.trim(), state: r.state })),
    assignee_filter: values.assigneeFilter,
    status_map: values.statusMap.map((r) => ({ state: r.state, column_name: r.column.trim() })),
    tag_map: values.tagMap.map((r) => ({ tag_id: r.tagId as number, label: r.label.trim() })),
    mark_completed_on_done: values.markCompleted,
    close_on_completed: values.closeCompleted,
    comments_from_weeek: values.commentsFrom,
    comments_to_weeek: values.commentsTo,
    interval_seconds: values.intervalSeconds,
  };
  if (includeMembers) body.assignee_members = values.members.map((m) => ({ id: m.id }));
  // An empty template is the default: the replace of the whole record needs no key for it.
  if (values.prefix !== "") body.comment_prefix = values.prefix;
  return body;
}

// --- labels of the things a row names -------------------------------------------------

/** "{display} ({name})" when the display name differs; terminal states are marked. */
export function stateLabel(state: NativeState): string {
  const base = state.display && state.display !== state.name ? `${state.display} (${state.name})` : state.name;
  return state.terminal ? `${base} · ${t("map.terminal")}` : base;
}

/** The first eight characters of a member id: what tells namesakes apart. */
export function shortId(id: string): string {
  return id.slice(0, 8);
}

/** A member's name, or "Member {short id}" for one without a name. */
export function memberName(member: { id: string; name?: string }): string {
  return member.name || t("filter.unnamed", { id: shortId(member.id) });
}

/** The chosen members with the names of the fresh list where it knows them. */
export function namedMembers(members: MemberDraft[], list: WeeekMember[] | null): MemberDraft[] {
  if (!list) return members;
  return members.map((m) => {
    const found = list.find((x) => x.id === m.id);
    return found ? { id: m.id, name: found.name } : m;
  });
}

// --- the checks of the three tables ------------------------------------------------------

export interface RuleCheck {
  /** Only one of the two (or neither) is chosen. */
  incomplete: boolean;
  /** An earlier row names the same column: its number (from 1) and state. */
  duplicateOf: { n: number; state: string } | null;
}

/** Import rules: one column name cannot give two states; the LATER row is marked. */
export function checkRules(rows: NameRow[]): RuleCheck[] {
  const keys = rows.map((r) => nameKey(r.column));
  return rows.map((row, i) => {
    const key = keys[i]!;
    const first = key === "" ? -1 : keys.indexOf(key);
    return {
      incomplete: row.state === "" || key === "",
      duplicateOf: first >= 0 && first < i ? { n: first + 1, state: rows[first]!.state || "—" } : null,
    };
  });
}

export interface StatusCheck {
  incomplete: boolean;
  /** The state is in another row too; that row's column. */
  stateDuplicate: { column: string } | null;
  /** The column is in another row too; that row's state. */
  columnDuplicate: { state: string } | null;
}

/** Status map: injective by state and by column name; BOTH rows of a pair are marked. */
export function checkStatus(rows: NameRow[]): StatusCheck[] {
  const keys = rows.map((r) => nameKey(r.column));
  return rows.map((row, i) => {
    const key = keys[i]!;
    const stateTwin = row.state === "" ? undefined : rows.find((o, j) => j !== i && o.state === row.state);
    const columnTwin = key === "" ? undefined : rows.find((_, j) => j !== i && keys[j] === key);
    return {
      incomplete: row.state === "" || key === "",
      stateDuplicate: stateTwin ? { column: stateTwin.column.trim() || "—" } : null,
      columnDuplicate: columnTwin ? { state: columnTwin.state || "—" } : null,
    };
  });
}

export interface TagCheck {
  incomplete: boolean;
  /** The tag is in another row too; that row's label. */
  tagDuplicate: { label: string } | null;
  /** The label is in another row too (compared exactly); that row's tag id. */
  labelDuplicate: { tagId: number | null } | null;
}

export function checkTags(rows: TagDraft[]): TagCheck[] {
  return rows.map((row, i) => {
    const label = row.label.trim();
    const tagTwin = row.tagId === null ? undefined : rows.find((o, j) => j !== i && o.tagId === row.tagId);
    const labelTwin = label === "" ? undefined : rows.find((o, j) => j !== i && o.label.trim() === label);
    return {
      incomplete: row.tagId === null || label === "",
      tagDuplicate: tagTwin ? { label: tagTwin.label.trim() || "—" } : null,
      labelDuplicate: labelTwin ? { tagId: labelTwin.tagId } : null,
    };
  });
}

/** Whether a client-side check blocks "Save settings" and "Create binding". */
export function hasClientErrors(values: SettingsValues): boolean {
  return (
    checkRules(values.rules).some((c) => c.incomplete || c.duplicateOf !== null) ||
    checkStatus(values.statusMap).some(
      (c) => c.incomplete || c.stateDuplicate !== null || c.columnDuplicate !== null,
    ) ||
    checkTags(values.tagMap).some((c) => c.incomplete || c.tagDuplicate !== null || c.labelDuplicate !== null)
  );
}

// --- where a column name is -----------------------------------------------------------------

export interface Presence {
  /** The list has the name. */
  found: boolean;
  /** Titles of the read boards that have the name, and of those that have not. */
  on: string[];
  off: string[];
  /** The number of read boards. */
  total: number;
  /** Boards with two or more columns of the name. */
  duplicateOn: string[];
}

/** The column of a name (by the comparison key), if the list has it. */
export function findColumn(name: string, columns: WeeekColumn[]): WeeekColumn | undefined {
  const key = nameKey(name);
  if (key === "") return undefined;
  return columns.find((c) => nameKey(c.name) === key);
}

/** Every board the list speaks of, by id (a nameless column counts its board too). */
function boardsOf(columns: WeeekColumn[]): Map<number, string> {
  const boards = new Map<number, string>();
  for (const c of columns) for (const b of c.boards ?? []) boards.set(b.id, b.name);
  return boards;
}

export function presenceOf(name: string, columns: WeeekColumn[]): Presence {
  const all = boardsOf(columns);
  const column = findColumn(name, columns);
  const has = new Set((column?.boards ?? []).map((b) => b.id));
  const entries = [...all.entries()].sort(([a], [b]) => a - b);
  return {
    found: column !== undefined,
    on: entries.filter(([id]) => has.has(id)).map(([, title]) => title),
    off: entries.filter(([id]) => !has.has(id)).map(([, title]) => title),
    total: all.size,
    duplicateOn: (column?.boards ?? []).filter((b) => b.count > 1).map((b) => b.name),
  };
}

/** The state document's note on a saved row: the list, the state and the name key all match. */
export function degradedRowFor(
  rows: WeeekDegradedRow[] | undefined,
  list: "import_rules" | "status_map",
  row: NameRow,
): WeeekDegradedRow | undefined {
  const key = nameKey(row.column);
  return rows?.find((d) => d.list === list && d.state === row.state && nameKey(d.column_name) === key);
}

/** The states no complete row maps. */
export function unmappedStates(states: NativeState[], rows: NameRow[]): NativeState[] {
  const used = new Set(rows.filter((r) => r.column.trim() !== "").map((r) => r.state));
  return states.filter((s) => !used.has(s.name));
}

/** The column names no complete row maps (a nameless column cannot be chosen, so is not listed). */
export function unmappedColumns(columns: WeeekColumn[], rows: NameRow[]): WeeekColumn[] {
  const used = new Set(rows.filter((r) => r.state !== "").map((r) => nameKey(r.column)));
  return columns.filter((c) => nameKey(c.name) !== "" && !used.has(nameKey(c.name)));
}

/** The completion column is the one of the row whose state is `done` (no separate setting). */
export function doneRowIndex(rows: { state: string }[]): number {
  return rows.findIndex((r) => r.state === "done");
}

// --- what widens the import -------------------------------------------------------------------

export type Widening = "filterOff" | "members" | "rules";

/**
 * The ways a save of an existing binding makes more open tasks candidates for
 * import (dialog D3): the filter is turned off, a member is added to an active
 * filter, a rule names a column no saved rule named.
 */
export function wideningReasons(saved: SettingsValues, next: SettingsValues): Widening[] {
  const reasons: Widening[] = [];
  if (saved.assigneeFilter && !next.assigneeFilter) reasons.push("filterOff");
  const members = new Set(saved.members.map((m) => m.id));
  if (next.assigneeFilter && next.members.some((m) => !members.has(m.id))) reasons.push("members");
  const columns = new Set(saved.rules.map((r) => nameKey(r.column)));
  if (next.rules.some((r) => !columns.has(nameKey(r.column)))) reasons.push("rules");
  return reasons;
}

// --- the interval -----------------------------------------------------------------------------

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

// --- server violations ------------------------------------------------------------------------

/** The rows of a sent body, so a violation's index keeps pointing at ITS row. */
export interface SentRows {
  rules: number[];
  status: number[];
  tags: number[];
  members: string[];
}

export function sentRows(values: SettingsValues): SentRows {
  return {
    rules: values.rules.map((r) => r.key),
    status: values.statusMap.map((r) => r.key),
    tags: values.tagMap.map((r) => r.key),
    members: values.members.map((m) => m.id),
  };
}

export type ViolationField = "project_id" | "interval_seconds" | "comment_prefix" | "assignee_members";

export type ViolationPlace =
  | { at: "field"; field: ViolationField }
  | { at: "rule" | "status" | "tag"; key: number }
  | { at: "member"; id: string }
  | { at: "other" };

export interface PlacedViolation {
  v: WeeekViolation;
  place: ViolationPlace;
}

const ROW_PATH = /^(import_rules|status_map|tag_map|assignee_members)\[(\d+)\](?:\.\w+)?$/;
const FIELDS: readonly string[] = ["project_id", "interval_seconds", "comment_prefix", "assignee_members"];

export function placeViolations(violations: WeeekViolation[], sent: SentRows): PlacedViolation[] {
  return violations.map((v): PlacedViolation => {
    if (FIELDS.includes(v.field)) return { v, place: { at: "field", field: v.field as ViolationField } };
    const m = ROW_PATH.exec(v.field);
    if (m) {
      const i = Number(m[2]);
      if (m[1] === "assignee_members") {
        const id = sent.members[i];
        if (id !== undefined) return { v, place: { at: "member", id } };
      } else {
        const at = m[1] === "import_rules" ? "rule" : m[1] === "status_map" ? "status" : "tag";
        const key = (at === "rule" ? sent.rules : at === "status" ? sent.status : sent.tags)[i];
        if (key !== undefined) return { v, place: { at, key } };
      }
    }
    return { v, place: { at: "other" } };
  });
}

/** Whether the element a violation speaks of is no longer in the form. */
export function isGone(place: ViolationPlace, values: SettingsValues): boolean {
  switch (place.at) {
    case "rule":
      return !values.rules.some((r) => r.key === place.key);
    case "status":
      return !values.statusMap.some((r) => r.key === place.key);
    case "tag":
      return !values.tagMap.some((r) => r.key === place.key);
    case "member":
      return !values.members.some((m) => m.id === place.id);
    default:
      return false;
  }
}

/**
 * The text of a violation: the catalog's own where it has one, else the
 * server's English message as is.
 */
export function violationLine(p: PlacedViolation, values: SettingsValues): string {
  const { v, place } = p;
  let code = v.code;
  const params: Record<string, string> = {};
  if (place.at === "rule" || place.at === "status") {
    const rows = place.at === "rule" ? values.rules : values.statusMap;
    params.state = rows.find((r) => r.key === place.key)?.state ?? "";
  }
  if (place.at === "tag") {
    const row = values.tagMap.find((r) => r.key === place.key);
    params.tag = row?.tagTitle || (row?.tagId != null ? t("tags.idSuffix", { id: row.tagId }) : "");
  }
  if (code === "member_not_found") {
    if (place.at === "member") {
      const member = values.members.find((m) => m.id === place.id);
      params.member = memberName(member ?? { id: place.id });
    } else {
      // The member the server itself put in: the token's owner.
      code = "owner_not_found";
    }
  }
  if (code === "comment_prefix_invalid") params.detail = v.message;
  return violationText(code, v.message, params);
}
