import { useEffect, useId, useMemo, useRef, useState } from "react";

import { Button } from "@/components/ui/Button";
import { IconButton } from "@/components/ui/IconButton";
import { Input } from "@/components/ui/Input";

import { APPLIES_ON_SAVE } from "./agentKeys";
import { ColumnNameInput } from "./ColumnNameInput";
import {
  DUPLICATE_COLUMN_TEXT,
  LIMIT_ERROR_TEXT,
  NAME_REQUIRED_TEXT,
  ZERO_LIMIT_TEXT,
  buildColumnLimits,
  columnName,
  readColumnLimits,
  rowNotes,
  type LimitRow,
} from "./columnLimits";
import { EMPTY_HINTS, isOffList, offListText, type HintSource } from "./hintSource";

const COLUMN_LIMITS_HINT =
  "The limit counts running cards by the column the card is taken from. " +
  "“Max concurrent dispatches” is checked first, so a column limit cannot exceed it. " +
  "A column with no row is not limited, except by “Max concurrent dispatches”. " +
  "A limit of 0 closes the column. " +
  APPLIES_ON_SAVE;

// Where focus goes once the rows have been re-rendered after an add or a remove.
type PendingFocus = { row: number } | "add" | null;

/**
 * ColumnLimitsField edits agent.max_concurrent_by_state: a table of
 * column → limit rows. Rows live in local state as two texts each (like
 * AssigneeWorkflowsField), so a half-typed name, a bad limit or a repeated
 * name keeps its place. The control is untouched until its first change event
 * and writes nothing before that; after it, every event hands the owner the
 * value assembled from the whole table (undefined = no key).
 */
export function ColumnLimitsField({
  value,
  onChange,
  hints = EMPTY_HINTS,
}: {
  /** The saved max_concurrent_by_state as read from the config. */
  value: Record<string, number> | undefined;
  /** The value of the key after a change; undefined means the key is removed. */
  onChange: (v: Record<string, number> | undefined) => void;
  /**
   * Where column names come from: offered as suggestions in the name fields and
   * compared with each row for the "not on the board" / "not in state_mapping" label.
   */
  hints?: HintSource;
}) {
  const [rows, setRows] = useState<LimitRow[]>(() => readColumnLimits(value));
  const uid = useId();
  const labelId = `${uid}-label`;
  const hintId = `${uid}-hint`;
  const nameRefs = useRef<(HTMLInputElement | null)[]>([]);
  const addRef = useRef<HTMLButtonElement>(null);
  const pending = useRef<PendingFocus>(null);

  const commit = (next: LimitRow[]) => {
    setRows(next);
    onChange(buildColumnLimits(next));
  };

  useEffect(() => {
    const target = pending.current;
    pending.current = null;
    if (target === "add") addRef.current?.focus();
    else if (target) nameRefs.current[target.row]?.focus();
  }, [rows]);

  const add = () => {
    pending.current = { row: rows.length };
    commit([...rows, { name: "", limit: "" }]);
  };
  const remove = (i: number) => {
    const left = rows.length - 1;
    // The row that took the place of the removed one, else the one before it,
    // else the add button: focus never falls back to the document.
    pending.current = left === 0 ? "add" : { row: Math.min(i, left - 1) };
    commit(rows.filter((_, j) => j !== i));
  };
  const edit = (i: number, patch: Partial<LimitRow>) =>
    commit(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));

  const notes = rowNotes(rows);
  const hintNames = useMemo(() => new Set(hints.names), [hints.names]);
  const offListLabel = offListText(hints);

  return (
    <div
      role="group"
      aria-labelledby={labelId}
      aria-describedby={hintId}
      className="space-y-2"
    >
      <span id={labelId} className="block text-xs font-medium text-fg-default">
        Per-column limits
      </span>
      <span id={hintId} className="block text-xs text-fg-muted">
        {COLUMN_LIMITS_HINT}
      </span>
      {rows.length > 0 && (
        <div className="flex gap-2 text-xs text-fg-muted" aria-hidden="true">
          <span className="min-w-0 flex-1">Column</span>
          <span className="w-28 flex-none">Limit</span>
          <span className="w-7 flex-none" />
        </div>
      )}
      {rows.map((r, i) => {
        const n = notes[i]!;
        const base = `${uid}-row${i}`;
        const nameNoteIds: string[] = [];
        if (n.status === "no-name") nameNoteIds.push(`${base}-name`);
        if (n.duplicate) nameNoteIds.push(`${base}-dup`);
        const offList = isOffList(r.name, hints, hintNames);
        if (offList) nameNoteIds.push(`${base}-off`);
        const limitNoteId = n.status === "limit-error" ? `${base}-err` : n.zero ? `${base}-zero` : undefined;
        const trimmed = columnName(r);
        return (
          <div key={i}>
            <div className="flex items-center gap-2">
              <div className="min-w-0 flex-1">
                <ColumnNameInput
                  ref={(el) => {
                    nameRefs.current[i] = el;
                  }}
                  size="sm"
                  names={hints.names}
                  value={r.name}
                  aria-label={`Column name for row ${i + 1}`}
                  aria-describedby={nameNoteIds.length > 0 ? nameNoteIds.join(" ") : undefined}
                  error={n.status === "no-name"}
                  placeholder="column"
                  onChange={(e) => edit(i, { name: e.target.value })}
                />
              </div>
              <Input
                size="sm"
                type="number"
                min={0}
                className="w-28 flex-none"
                value={r.limit}
                aria-label={`Limit for row ${i + 1}`}
                aria-describedby={limitNoteId}
                error={n.status === "limit-error"}
                placeholder="0 or more"
                onChange={(e) => edit(i, { limit: e.target.value })}
              />
              <IconButton
                size="sm"
                variant="danger"
                label={trimmed ? `Remove ${trimmed}` : `Remove row ${i + 1}`}
                onClick={() => remove(i)}
              >
                ×
              </IconButton>
            </div>
            <div className="mt-1 flex flex-col gap-0.5">
              {n.status === "limit-error" && (
                <p id={`${base}-err`} className="text-micro text-danger">
                  {LIMIT_ERROR_TEXT}
                </p>
              )}
              {n.status === "no-name" && (
                <p id={`${base}-name`} className="text-micro text-danger">
                  {NAME_REQUIRED_TEXT}
                </p>
              )}
              {n.duplicate && (
                <p id={`${base}-dup`} className="text-micro text-warning-fg">
                  {DUPLICATE_COLUMN_TEXT}
                </p>
              )}
              {offList && (
                <p id={`${base}-off`} className="text-micro text-warning-fg">
                  {offListLabel}
                </p>
              )}
              {n.status !== "limit-error" && n.zero && (
                <p id={`${base}-zero`} className="text-micro text-fg-muted">
                  {ZERO_LIMIT_TEXT}
                </p>
              )}
            </div>
          </div>
        );
      })}
      <div>
        <Button ref={addRef} variant="ghost" size="sm" onClick={add}>
          <span aria-hidden="true">+ </span>Add column limit
        </Button>
      </div>
    </div>
  );
}
