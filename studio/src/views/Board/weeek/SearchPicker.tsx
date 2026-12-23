// A searchable single choice for the lists of the WEEEK sync screen (projects,
// column names, members, tags). The studio's Combobox cannot carry the error
// state and description of its field, and its typed value is not reachable
// with the arrows once the list has a match; this picker does both on the same
// Radix popover.
//
// Keyboard: the control opens the popup and focus goes to the search field;
// Down/Up move over the rows (the typed-value row is the last one), Enter
// takes the active row, Escape closes and returns focus to the control.

import * as RP from "@radix-ui/react-popover";
import { useId, useState, type KeyboardEvent, type ReactNode } from "react";

import { t } from "./texts";

export interface PickerOption {
  id: string;
  label: string;
  /** The second line of the row. */
  detail?: string;
  /** A further note on the row. */
  note?: string;
}

export interface SearchPickerProps {
  id?: string;
  /** What the closed control shows. */
  text: string;
  /** The text is a placeholder, not a value. */
  empty?: boolean;
  options: PickerOption[];
  selectedId?: string | null;
  onPick: (id: string) => void;
  /** Lets the typed text be taken as it is; `offer` returns the row text, or null for no row. */
  typed?: { offer: (query: string) => string | null; onPick: (query: string) => void };
  /** Notes inside the popup, above the rows (loading, empty, error). */
  status?: ReactNode;
  labelledBy?: string;
  describedBy?: string;
  invalid?: boolean;
  disabled?: boolean;
  busy?: boolean;
  /** An "add" action rather than a field holding a value: a plain button. */
  asButton?: boolean;
}

const TYPED = "\u0000typed";

export function SearchPicker(props: SearchPickerProps) {
  const listId = useId();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);

  const close = () => {
    setOpen(false);
    setQuery("");
    setActive(0);
  };

  // The popup opens on the chosen row, so Enter at once changes nothing.
  const openList = () => {
    setActive(Math.max(0, props.options.findIndex((o) => o.id === props.selectedId)));
    setOpen(true);
  };

  const needle = query.trim().toLowerCase();
  const rows: PickerOption[] = needle
    ? props.options.filter((o) => o.label.toLowerCase().includes(needle))
    : [...props.options];
  const offer = props.typed && query.trim() !== "" ? props.typed.offer(query.trim()) : null;
  if (offer !== null) rows.push({ id: TYPED, label: offer });
  const current = Math.min(active, rows.length - 1);

  const take = (row: PickerOption | undefined) => {
    if (!row) return;
    if (row.id === TYPED) props.typed?.onPick(query.trim());
    else props.onPick(row.id);
    close();
  };

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive(Math.min(rows.length - 1, current + 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive(Math.max(0, current - 1));
    } else if (e.key === "Enter") {
      e.preventDefault();
      take(rows[current]);
    }
  };

  const control = props.asButton
    ? "inline-flex h-9 items-center gap-2 rounded-md border border-border-default bg-surface-2 px-3 text-sm font-medium hover:bg-surface-3"
    : "flex h-9 w-full items-center justify-between gap-2 rounded-md border bg-surface-1 px-2.5 text-left text-sm";
  const ring = props.asButton ? "" : props.invalid ? "border-danger" : "border-border-control";

  return (
    <RP.Root open={open} onOpenChange={(o) => (o ? openList() : close())}>
      <RP.Trigger asChild>
        <button
          type="button"
          id={props.id}
          role={props.asButton ? undefined : "combobox"}
          aria-haspopup="listbox"
          aria-expanded={open}
          aria-controls={open && rows.length > 0 ? listId : undefined}
          aria-labelledby={props.labelledBy}
          aria-describedby={props.describedBy}
          aria-invalid={props.invalid || undefined}
          aria-busy={props.busy || undefined}
          disabled={props.disabled}
          className={`${control} ${ring} text-fg-default disabled:cursor-not-allowed disabled:opacity-60`}
        >
          <span className={props.empty ? "text-fg-subtle" : "min-w-0 truncate"}>{props.text}</span>
          {!props.asButton && (
            <span aria-hidden="true" className="text-caption text-fg-subtle">
              ▾
            </span>
          )}
        </button>
      </RP.Trigger>
      <RP.Portal>
        <RP.Content
          align="start"
          sideOffset={4}
          aria-label={props.text}
          className="z-[var(--z-popover)] w-[max(16rem,var(--radix-popover-trigger-width))] max-h-[min(18rem,var(--radix-popover-content-available-height))] overflow-auto rounded-md border border-border-default bg-surface-0 shadow-[var(--shadow-popover)]"
        >
          <div className="sticky top-0 border-b border-border-default bg-surface-0 p-1">
            <input
              type="text"
              role="combobox"
              aria-label={t("list.search")}
              placeholder={t("list.search")}
              aria-expanded={rows.length > 0}
              aria-controls={rows.length > 0 ? listId : undefined}
              aria-activedescendant={rows.length > 0 ? `${listId}-${current}` : undefined}
              aria-autocomplete="list"
              autoFocus
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setActive(0);
              }}
              onKeyDown={onKeyDown}
              className="w-full rounded border border-border-control bg-surface-1 px-2 py-1 text-xs text-fg-default outline-none focus:border-accent"
            />
          </div>
          {props.status && <div className="px-2 py-1.5 text-micro text-fg-muted">{props.status}</div>}
          {rows.length === 0 ? (
            <p className="px-2 py-2 text-xs italic text-fg-subtle">{t("list.noMatches")}</p>
          ) : (
            <ul role="listbox" id={listId} aria-label={props.text} className="py-1">
              {rows.map((row, i) => (
                <li
                  key={row.id}
                  id={`${listId}-${i}`}
                  role="option"
                  aria-selected={row.id === props.selectedId}
                  onMouseEnter={() => setActive(i)}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => take(row)}
                  className={`cursor-pointer px-2 py-1.5 text-xs ${i === current ? "bg-surface-2" : ""} ${
                    row.id === props.selectedId ? "border-l-2 border-accent pl-1.5" : ""
                  }`}
                >
                  <span className={row.id === TYPED ? "text-fg-muted" : "text-fg-default"}>{row.label}</span>
                  {row.detail && <span className="block text-caption text-fg-muted">{row.detail}</span>}
                  {row.note && <span className="block text-caption text-info-fg">{row.note}</span>}
                </li>
              ))}
            </ul>
          )}
        </RP.Content>
      </RP.Portal>
    </RP.Root>
  );
}
