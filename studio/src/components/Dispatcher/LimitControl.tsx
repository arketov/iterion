// One quick limit of the dispatcher, shown and changed: a chip with the saved
// value and a popover that edits a draft of it. Presentation only — the value,
// the slots in use and the state of the write all arrive as props, and the one
// way out is onApply. One component for both targets: the global limit of the
// dispatcher bar and, with a columnLabel, the limit of a board column.
//
// The board's handlers never see the control's own events: it sits in a column
// header, inside the area whose clicks clear the selection, and under the
// window keys that open the selected card.

import {
  useEffect,
  useId,
  useRef,
  useState,
  type ChangeEvent,
  type KeyboardEvent,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { Ban, CircleAlert, Gauge, Info, Lock, TriangleAlert } from "lucide-react";

import HeldControl from "@/components/shared/HeldControl";
import { Button, Checkbox, Input, Popover, Spinner } from "@/components/ui";
import { ClampText } from "@/components/ui/ClampText";
import { SAVE_CONFIG_FIRST } from "@/lib/copy";

import { MAX_LIMIT, parseLimit } from "./columnLimits";

export interface LimitControlProps {
  /** The column's title as shown; left out, this is the global limit. */
  columnLabel?: string;
  /** The limit in force; null is "no limit", undefined is not known. */
  value: number | null | undefined;
  /** The least number that may be typed: 1 globally, 0 for a column. */
  min: 0 | 1;
  /** Whether "no limit" can be chosen: a column only. */
  allowNoLimit: boolean;
  /** Whether the slots in use are shown in this dispatcher state. */
  showUsed: boolean;
  /** The slots in use; null before the first snapshot. */
  used: number | null;
  /** Why the limit cannot be changed, or null. */
  unavailable: "loading" | "read-failed" | "no-config" | null;
  /** The failure of the config read, or of the first state read. */
  readError: string | null;
  /** A write of this limit is running or waiting its turn. */
  saving: boolean;
  /** The failure of this element's last write. */
  saveError: string | null;
  /** Confirms a new limit; null removes a column's limit. Resolving closes the
   *  popover it was confirmed in, rejecting leaves it open — the text of the
   *  failure comes back in saveError. */
  onApply: (next: number | null) => Promise<void>;
  /** The popover closed, by whatever way. */
  onClose: () => void;
}

/** What the popover edits, from its opening to its closing. */
interface Draft {
  text: string;
  noLimit: boolean;
  /** The saved value when the popover opened. */
  opened: number | null | undefined;
}

const SLOTS_HINT =
  "Slots are counted against the column a card was taken from, even if the card has since moved.";

export default function LimitControl({
  columnLabel,
  value,
  min,
  allowNoLimit,
  showUsed,
  used,
  unavailable,
  readError,
  saving,
  saveError,
  onApply,
  onClose,
}: LimitControlProps) {
  const titleId = useId();
  const messageId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const checkboxRef = useRef<HTMLInputElement>(null);
  // The popover on screen, so that a write confirmed in one that has closed
  // since does not close the next.
  const shown = useRef<object | null>(null);
  const latestOnClose = useRef(onClose);
  useEffect(() => {
    latestOnClose.current = onClose;
  });
  const [draft, setDraft] = useState<Draft | null>(null);
  const open = draft !== null;

  const global = columnLabel === undefined;
  const title = global ? "Global dispatch limit" : `Dispatch limit for ${columnLabel}`;
  const subject = global ? "global dispatch limit" : `dispatch limit for ${columnLabel}`;
  const text = valueText(value, showUsed, used);
  const known = value !== undefined;
  const overLimit = showUsed && used !== null && typeof value === "number" && used > value;

  const reason =
    unavailable === "loading"
      ? "Loading dispatcher settings…"
      : unavailable === "read-failed"
        ? `Couldn't read dispatcher settings: ${readError ?? ""}`
        : unavailable === "no-config"
          ? SAVE_CONFIG_FIRST
          : null;
  const failure = saveError === null ? null : `Save failed: ${saveError}`;
  const stale =
    readError !== null && (unavailable === null || unavailable === "no-config")
      ? `Couldn't refresh dispatcher settings: ${readError}`
      : null;
  const said = [reason, failure, stale, global ? null : SLOTS_HINT].filter(
    (line): line is string => line !== null,
  );

  const name = [
    known
      ? `${title}${global ? "" : ":"} ${text}`
      : `${title}, value unknown`,
    known && showUsed ? (used === null ? "slots in use unknown" : `${used} in use`) : null,
    overLimit ? "over limit" : null,
    saving ? "saving" : null,
    saveError !== null ? "save failed" : null,
    unavailable === null && readError !== null ? "settings not refreshed" : null,
  ]
    .filter((part) => part !== null)
    .join(", ");

  const lead = saving ? (
    <Spinner size="xs" />
  ) : unavailable !== null ? (
    <Lock className="h-3 w-3 text-fg-muted" aria-hidden="true" />
  ) : !global && value === 0 ? (
    <Ban className="h-3 w-3 text-fg-muted" aria-hidden="true" />
  ) : (
    <Gauge className="h-3 w-3 text-fg-muted" aria-hidden="true" />
  );
  const attention =
    saveError !== null || readError !== null ? (
      <CircleAlert className="h-3 w-3 text-danger" aria-hidden="true" />
    ) : overLimit ? (
      <TriangleAlert className="h-3 w-3 text-warning" aria-hidden="true" />
    ) : null;

  const openPopover = () => {
    if (unavailable !== null) return;
    shown.current = {};
    setDraft({
      text: typeof value === "number" ? String(value) : "",
      noLimit: allowNoLimit && value === null,
      opened: value,
    });
  };

  const close = () => {
    if (shown.current === null) return;
    shown.current = null;
    setDraft(null);
    latestOnClose.current();
  };

  // The draft as a number that may be written, or null when it is not one.
  const parsed = draft ? parseLimit(draft.text) : null;
  const number = parsed !== null && parsed >= min ? parsed : null;
  const noLimit = draft?.noLimit ?? false;
  const valid = noLimit || number !== null;
  const blocked = saving || unavailable !== null;
  const canDecrease = !blocked && !noLimit && number !== null && number > min;
  const canIncrease = !blocked && !noLimit && (number === null || number < MAX_LIMIT);

  const apply = () => {
    if (!draft || blocked || !valid) return;
    const from = shown.current;
    onApply(noLimit ? null : number).then(
      () => {
        if (shown.current === from) close();
      },
      // The failure arrives in saveError; the popover keeps the draft.
      () => {},
    );
  };

  const write = (next: string) => setDraft((d) => d && { ...d, text: next });
  const increase = () => {
    if (canIncrease) write(number === null ? "1" : String(number + 1));
  };
  const decrease = () => {
    if (canDecrease && number !== null) write(String(number - 1));
  };

  const applyOnEnter = (e: KeyboardEvent) => {
    if (e.key !== "Enter") return;
    e.preventDefault();
    // A key held down must not confirm what it has only just opened.
    if (!e.repeat) apply();
  };
  const onFieldKeyDown = (e: KeyboardEvent) => {
    if (e.key === "ArrowUp" || e.key === "ArrowDown") {
      e.preventDefault();
      if (e.key === "ArrowUp") increase();
      else decrease();
      return;
    }
    applyOnEnter(e);
  };

  const fieldError =
    !draft || valid
      ? null
      : /^[0-9]+$/.test(draft.text) && parsed === null
        ? `The limit can be at most ${MAX_LIMIT}.`
        : `Enter a whole number, ${min} or more.`;
  const fieldNote =
    fieldError ?? (!global && !noLimit && number === 0 ? "0 closes the column." : null);

  // Worth saying only when the saved value is neither what the operator
  // started from nor what they are about to write.
  const changedTo =
    draft && value !== undefined && value !== draft.opened && value !== (noLimit ? null : (number ?? undefined))
      ? value === null
        ? "no limit"
        : value === 0
          ? "0 (closed)"
          : String(value)
      : null;

  return (
    <span
      className={global ? "inline-flex shrink-0" : "inline-flex min-w-0"}
      // Portals bubble through this span too: the popover's clicks and drags
      // end here, not at the board.
      onClick={stopPropagation}
      onDragStart={stopPropagation}
    >
      <Popover
        align="end"
        open={open}
        onOpenChange={(next) => (next ? openPopover() : close())}
        contentClassName="w-64"
        contentLabelledBy={titleId}
        onOpenAutoFocus={(e) => {
          e.preventDefault();
          if (noLimit) {
            checkboxRef.current?.focus();
          } else {
            inputRef.current?.focus();
            inputRef.current?.select();
          }
        }}
        trigger={
          <HeldControl
            reason={reason}
            hint={open ? null : <HintLines lines={[title, ...said]} />}
            description={said.join(" ")}
            // Radix names the open popover here. Beside aria-haspopup, axe
            // cannot decide that pair and reports it for review; haspopup
            // and expanded already say there is a window and whether it is
            // open.
            aria-controls={undefined}
          >
            <button
              type="button"
              aria-label={name}
              className="inline-flex h-6 min-w-10 max-w-full items-center justify-center gap-1 rounded-md border border-border-default bg-surface-2 px-2 text-xs font-normal normal-case tracking-normal tabular-nums whitespace-nowrap text-fg-default hover:bg-surface-3 aria-expanded:border-accent aria-expanded:ring-1 aria-expanded:ring-accent aria-disabled:hover:bg-surface-2"
              // Enter and Space belong to the chip, not to the selected card.
              onKeyDown={(e) => {
                if (e.key === "Enter" || e.key === " ") e.stopPropagation();
              }}
              // Draggable so that a drag begins here, and is refused, rather
              // than at the column header around the chip.
              draggable
              onDragStart={(e) => e.preventDefault()}
            >
              <Slot name="lead">{lead}</Slot>
              {global ? (
                <span className="shrink-0">{`Limit ${text}`}</span>
              ) : (
                <ClampText text={text} focusable={false} className="max-w-24" />
              )}
              {attention && <Slot name="attention">{attention}</Slot>}
            </button>
          </HeldControl>
        }
      >
        {draft && (
          <div
            className="flex flex-col gap-2 p-3 text-xs"
            // Nothing dropped in here is the column's to take.
            onDragOver={stopPropagation}
            onDrop={(e) => {
              e.preventDefault();
              e.stopPropagation();
            }}
          >
            <div className="flex flex-col">
              <h2 id={titleId} className="text-xs font-semibold wrap-anywhere">
                {title}
              </h2>
              {reason && (
                <Note tone="bg-warning-soft text-warning-fg border-warning/40" icon={Lock}>
                  {reason}
                </Note>
              )}
              {stale && (
                <Note tone="bg-danger-soft text-danger-fg border-danger/40" icon={CircleAlert}>
                  {stale}
                </Note>
              )}
              <div aria-live="polite">
                {changedTo !== null && (
                  <Note tone="bg-info-soft text-info-fg border-info/40" icon={Info}>
                    {`Saved limit changed to ${changedTo}.`}
                  </Note>
                )}
              </div>
            </div>
            <div className="flex items-center gap-2">
              <Button
                size="sm"
                className={STEP_CLASS}
                aria-label={`Decrease ${subject}`}
                aria-disabled={!canDecrease || undefined}
                onClick={decrease}
              >
                −
              </Button>
              <Input
                ref={inputRef}
                className="min-w-0 flex-1 tabular-nums read-only:cursor-not-allowed read-only:opacity-60"
                type="text"
                inputMode="numeric"
                role="spinbutton"
                aria-labelledby={titleId}
                aria-describedby={fieldNote ? messageId : undefined}
                aria-valuemin={min}
                aria-valuemax={MAX_LIMIT}
                aria-valuenow={number ?? undefined}
                error={fieldError !== null}
                value={draft.text}
                disabled={noLimit}
                readOnly={blocked}
                onChange={(e: ChangeEvent<HTMLInputElement>) => {
                  if (!blocked) write(e.target.value);
                }}
                onKeyDown={onFieldKeyDown}
              />
              <Button
                size="sm"
                className={STEP_CLASS}
                aria-label={`Increase ${subject}`}
                aria-disabled={!canIncrease || undefined}
                onClick={increase}
              >
                +
              </Button>
            </div>
            {allowNoLimit && (
              <Checkbox
                ref={checkboxRef}
                label="No limit"
                aria-label={`No limit for ${columnLabel}`}
                className="min-h-6 self-start has-[[aria-disabled=true]]:cursor-not-allowed has-[[aria-disabled=true]]:opacity-60"
                checked={draft.noLimit}
                aria-disabled={blocked || undefined}
                onChange={(e) => {
                  const checked = e.target.checked;
                  if (!blocked) setDraft((d) => d && { ...d, noLimit: checked });
                }}
                onKeyDown={applyOnEnter}
              />
            )}
            {fieldNote && (
              <p
                id={messageId}
                className={`text-micro ${fieldError ? "text-danger" : "text-fg-muted"}`}
              >
                {fieldNote}
              </p>
            )}
            {failure && (
              <Note tone="bg-danger-soft text-danger-fg border-danger/40" icon={CircleAlert} flush>
                {failure}
              </Note>
            )}
            <div className="flex justify-end">
              <Button
                variant="primary"
                size="sm"
                className="aria-disabled:cursor-not-allowed aria-disabled:opacity-50 aria-disabled:hover:bg-accent"
                leadingIcon={saving ? <Spinner size="xs" /> : undefined}
                aria-label={`${saving ? "Saving" : "Apply"} ${subject}`}
                aria-disabled={blocked || !valid || undefined}
                onClick={apply}
              >
                {saving ? "Saving…" : "Apply"}
              </Button>
            </div>
          </div>
        )}
      </Popover>
      {/* Always in the tree, so a failure is announced once, as it appears,
          with the popover open or closed. */}
      <span role="alert" className="sr-only">
        {failure}
      </span>
    </span>
  );
}

/** A step button that says it is unavailable and keeps its place in the tab
 *  order, and the focus it may hold. */
const STEP_CLASS =
  "min-w-7 shrink-0 aria-disabled:cursor-not-allowed aria-disabled:bg-surface-1 aria-disabled:text-fg-subtle aria-disabled:hover:bg-surface-1";

/** The chip's value: the slots in use before the limit, where they are shown.
 *  A dash stands for what is not known yet, so that it is never read as 0. */
function valueText(value: number | null | undefined, showUsed: boolean, used: number | null) {
  if (value === undefined) return "–";
  if (!showUsed) return value === null ? "no limit" : value === 0 ? "closed" : String(value);
  const taken = used === null ? "–" : String(used);
  if (value === null) return `${taken} · no limit`;
  return value === 0 ? `${taken}/0 closed` : `${taken}/${value}`;
}

function stopPropagation(e: SyntheticEvent) {
  e.stopPropagation();
}

/** One of the chip's two icon places. The icons say nothing to assistive
 *  technology: the chip's name and description carry their meaning. */
function Slot({ name, children }: { name: "lead" | "attention"; children: ReactNode }) {
  return (
    <span data-slot={name} aria-hidden="true" className="inline-flex shrink-0">
      {children}
    </span>
  );
}

function HintLines({ lines }: { lines: string[] }) {
  return lines.map((line, i) => (
    <span key={i} className="block wrap-anywhere">
      {line}
    </span>
  ));
}

function Note({
  tone,
  icon: Icon,
  flush = false,
  children,
}: {
  tone: string;
  icon: typeof Info;
  /** Set apart by the popover's own gap rather than by a margin. */
  flush?: boolean;
  children: ReactNode;
}) {
  return (
    <p className={`flex gap-2 rounded border p-2 wrap-anywhere ${flush ? "" : "mt-2"} ${tone}`}>
      <Icon className="mt-px h-3.5 w-3.5 shrink-0" aria-hidden="true" />
      <span className="min-w-0">{children}</span>
    </p>
  );
}
