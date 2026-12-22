// Pure logic of the "Per-column limits" table (agent.max_concurrent_by_state):
// how a saved value is read into rows, how a row is judged, and how the rows
// are assembled back into the config key. No React here; the rules follow
// spec/form-state.md ("Как читаются сохранённые значения", "Правила проверки").

/** One row as the operator typed it: two texts, not yet judged. */
export interface LimitRow {
  name: string;
  limit: string;
}

/** The largest whole number the form hands to the server without losing precision (2^53 - 1). */
export const MAX_LIMIT = Number.MAX_SAFE_INTEGER;

export const LIMIT_ERROR_TEXT = "row not saved: the limit must be a whole number, 0 or more";
export const NAME_REQUIRED_TEXT = "row not saved: enter a column name";
export const ZERO_LIMIT_TEXT = "0 — dispatcher never takes cards from this column";
export const DUPLICATE_COLUMN_TEXT = "duplicate column";

/**
 * The value of a limit text, or null when the text is not a valid limit: it
 * must be non-empty, decimal digits only (no sign, point, exponent or spaces —
 * nothing is trimmed) and at most 2^53 - 1. Leading zeros carry no meaning.
 */
export function parseLimit(text: string): number | null {
  if (!/^[0-9]+$/.test(text)) return null;
  const n = Number(text);
  return n <= MAX_LIMIT ? n : null;
}

/** The column name of a row: the field text trimmed at both ends, compared exactly. */
export function columnName(row: LimitRow): string {
  return row.name.trim();
}

/** What becomes of a row: decided by its name and limit alone, checked in this order. */
export type RowStatus = "limit-error" | "no-name" | "saved";

export function rowStatus(row: LimitRow): RowStatus {
  if (parseLimit(row.limit) === null) return "limit-error";
  if (columnName(row) === "") return "no-name";
  return "saved";
}

/**
 * What to say beside each row. A row with a limit error takes no part in the
 * duplicate count; a duplicate is a name shared by two or more rows that are
 * saved. The zero note shows for any valid zero limit, named or not.
 */
export interface RowNotes {
  status: RowStatus;
  duplicate: boolean;
  zero: boolean;
}

export function rowNotes(rows: readonly LimitRow[]): RowNotes[] {
  const seen = new Map<string, number>();
  for (const r of rows) {
    if (rowStatus(r) !== "saved") continue;
    const k = columnName(r);
    seen.set(k, (seen.get(k) ?? 0) + 1);
  }
  return rows.map((r) => {
    const status = rowStatus(r);
    return {
      status,
      duplicate: status === "saved" && (seen.get(columnName(r)) ?? 0) > 1,
      zero: status !== "limit-error" && parseLimit(r.limit) === 0,
    };
  });
}

/**
 * The value of max_concurrent_by_state for these rows: name -> number from the
 * rows that are saved, the last row winning on a repeated name; undefined (no
 * key at all) when no row is saved. The key is defined as an OWN property so a
 * column named `__proto__` is kept, not lost to the prototype setter.
 */
export function buildColumnLimits(rows: readonly LimitRow[]): Record<string, number> | undefined {
  const out: Record<string, number> = {};
  let any = false;
  for (const r of rows) {
    if (rowStatus(r) !== "saved") continue;
    Object.defineProperty(out, columnName(r), {
      value: parseLimit(r.limit),
      enumerable: true,
      writable: true,
      configurable: true,
    });
    any = true;
  }
  return any ? out : undefined;
}

/** The text a saved value shows in the limit field when no row can represent it. */
function describeValue(v: unknown): string {
  if (typeof v === "string") return v;
  if (typeof v === "number") return String(v);
  return JSON.stringify(v) ?? "";
}

/**
 * Rows for a saved max_concurrent_by_state, in the order of its entries. A
 * whole number 0…2^53-1 becomes the row's decimal text; anything the row cannot
 * represent (negative, fractional, not a number, too large) becomes the value's
 * own text, which the limit rule then marks as an error. A missing or empty
 * object gives no rows.
 */
export function readColumnLimits(saved: unknown): LimitRow[] {
  if (typeof saved !== "object" || saved === null || Array.isArray(saved)) return [];
  return Object.entries(saved).map(([name, v]) => ({
    name,
    limit:
      typeof v === "number" && Number.isInteger(v) && v >= 0 && v <= MAX_LIMIT
        ? String(v)
        : describeValue(v),
  }));
}
