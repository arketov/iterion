import { useCallback, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";

import type { NativeField, NativeIssue } from "@/api/native";
import MarkdownText from "@/components/Runs/conversation/MarkdownText";
import { Button } from "@/components/ui/Button";
import { Checkbox } from "@/components/ui/Checkbox";
import { FieldLabel } from "@/components/ui/FieldLabel";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { TagInput } from "@/components/ui/TagInput";
import { RequiredPill } from "@/lib/varValidation";

import { useDescriptionDraft } from "./issueDrafts";
import { usePanel } from "./panelContext";
import { refusalText } from "./writeRefusal";

// The Details tab's per-field editors (details-tab.md, "Сохранение по полю").
// Every field saves ITSELF — on leaving it, on Enter in a single-line one, at
// the moment of choosing for a select / checkbox / label — through the panel's
// one write path; there is no save button. A refused write keeps what was
// typed, shows the refusal under the field and leaves the field unsaved: the
// next leave or Enter repeats the write. A poll never overwrites a field that
// is being edited (its draft wins over the server value until saved, reverted
// by Esc or edited again).

// FieldShell is one block of the tab: an h3 carrying the label (so the control
// is named by it), the control, and the error tied to the control.
export function FieldShell({
  id,
  label,
  help,
  required,
  error,
  errorId,
  children,
}: {
  id: string;
  label: string;
  help?: string;
  required?: boolean;
  error?: string | null;
  errorId?: string;
  children: ReactNode;
}) {
  return (
    <div className="min-w-0">
      <h3 className="text-xs font-normal">
        <FieldLabel htmlFor={id} help={help}>
          {label}
          {required && (
            <>
              {" "}
              <RequiredPill />
            </>
          )}
        </FieldLabel>
      </h3>
      {children}
      {error && (
        <p id={errorId} className="mt-1 text-xs text-danger-fg">
          {error}
        </p>
      )}
    </div>
  );
}

// A heading for a block that is not one field (bot, blockers, run state…).
// `tone` follows the box the heading sits in: text-fg-subtle does not hold its
// contrast on a -soft tint, so a tinted block names its own colour.
export function BlockHeading({
  children,
  tone = "default",
}: {
  children: ReactNode;
  tone?: "default" | "danger" | "warning";
}) {
  const colour =
    tone === "danger" ? "text-danger-fg" : tone === "warning" ? "text-warning-fg" : "text-fg-subtle";
  return <h3 className={`text-micro uppercase tracking-wide ${colour}`}>{children}</h3>;
}

// ---------------------------------------------------------------------------
// Text-like fields: title, priority, text / number / date board fields,
// assignee. Saved on leaving the field and on Enter.
// ---------------------------------------------------------------------------

export interface EditableTextProps {
  label: string;
  help?: string;
  required?: boolean;
  /** The last known server value, as the field shows it. */
  value: string;
  type?: "text" | "number" | "datetime-local";
  /** A short prefix inside the field ("P" for the priority). */
  prefix?: string;
  placeholder?: string;
  /** id of a <datalist> that suggests values (assignee). */
  listId?: string;
  /** Normalises the typed text before comparing and sending (trim, …). */
  normalize?: (draft: string) => string;
  /** A message when the normalised text may not be sent; no request goes. */
  validate?: (normalized: string) => string | null;
  /** True when the normalised text equals the server value: nothing is sent. */
  same?: (normalized: string, server: string) => boolean;
  /** Sends the normalised text; throws the request's error on a refusal. */
  onCommit: (normalized: string) => Promise<void>;
  children?: ReactNode;
}

export function EditableText({
  label,
  help,
  required,
  value,
  type = "text",
  prefix,
  placeholder,
  listId,
  normalize = (s) => s.trim(),
  validate,
  same = (a, b) => a === b,
  onCommit,
  children,
}: EditableTextProps) {
  const id = useId();
  const errorId = `${id}-error`;
  const [draft, setDraft] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const sending = useRef(false);
  const shown = draft ?? value;

  const commit = useCallback(async () => {
    if (draft === null || sending.current) return;
    const text = normalize(draft);
    if (same(text, value)) {
      setDraft(null);
      setError(null);
      return;
    }
    const problem = validate?.(text) ?? null;
    if (problem) {
      setError(problem);
      return;
    }
    sending.current = true;
    try {
      await onCommit(text);
      setDraft((cur) => (cur === draft ? null : cur));
      setError(null);
    } catch (e) {
      setError(refusalText(e));
    } finally {
      sending.current = false;
    }
  }, [draft, normalize, same, value, validate, onCommit]);

  return (
    <FieldShell
      id={id}
      label={label}
      help={help}
      required={required}
      error={error}
      errorId={errorId}
    >
      <Input
        id={id}
        type={type}
        size="md"
        value={shown}
        placeholder={placeholder}
        list={listId}
        aria-label={label}
        error={!!error}
        aria-describedby={error ? errorId : undefined}
        leadingIcon={prefix ? <span className="text-xs font-medium">{prefix}</span> : undefined}
        onChange={(e) => {
          setDraft(e.target.value);
          setError(null);
        }}
        onBlur={() => void commit()}
        onKeyDown={(e) => {
          if (e.key === "Escape" && draft !== null) {
            // The field's own unsaved edit goes first: revert it, keep the panel.
            e.preventDefault();
            e.stopPropagation();
            setDraft(null);
            setError(null);
            return;
          }
          if (e.key === "Enter" && !e.nativeEvent.isComposing) {
            e.preventDefault();
            void commit();
          }
        }}
      />
      {children}
    </FieldShell>
  );
}

// ---------------------------------------------------------------------------
// Instant fields: select, checkbox, labels. Saved at the moment of choosing;
// shown optimistically until the write answers, back to the server value on a
// refusal.
// ---------------------------------------------------------------------------

export function useInstantWrite<T>(serverValue: T) {
  const [pending, setPending] = useState<{ v: T } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const inFlight = useRef(0);
  const commit = useCallback(async (next: T, send: () => Promise<void>) => {
    inFlight.current++;
    setPending({ v: next });
    setError(null);
    try {
      await send();
    } catch (e) {
      setError(refusalText(e));
    } finally {
      inFlight.current--;
      if (inFlight.current === 0) setPending(null);
    }
  }, []);
  return { shown: pending ? pending.v : serverValue, error, commit };
}

export function LabelsField({ issue }: { issue: NativeIssue }) {
  const { write } = usePanel();
  const id = useId();
  const errorId = `${id}-error`;
  const server = issue.labels ?? [];
  const { shown, error, commit } = useInstantWrite<string[]>(server);
  return (
    <FieldShell id={id} label="Labels" error={error} errorId={errorId}>
      <TagInput
        id={id}
        value={shown}
        placeholder="urgent, infra…"
        onChange={(next) => void commit(next, () => write({ labels: next }))}
      />
    </FieldShell>
  );
}

export function AssigneeField({
  issue,
  options,
}: {
  issue: NativeIssue;
  options: string[];
}) {
  const { write } = usePanel();
  const listId = useId();
  return (
    <EditableText
      label="Assignee"
      value={issue.assignee ?? ""}
      placeholder="Search or type a name…"
      listId={listId}
      onCommit={(text) => write({ assignee: text })}
    >
      <datalist id={listId}>
        {options.map((o) => (
          <option key={o} value={o} />
        ))}
      </datalist>
    </EditableText>
  );
}

// The description (header-description-bot.md, "Описание"): rendered Markdown
// under the comment's rules (it is untrusted text), with the source editor
// opened by "Edit". Leaving the editor saves, Esc discards; both put the
// rendered text back. The draft lives above the tabs (issueDrafts.ts).
export function DescriptionField({ issue }: { issue: NativeIssue }) {
  const { open, draft, error, edit, focus, change, leave, discard } = useDescriptionDraft();
  const errorId = `${useId()}-error`;
  const server = issue.body ?? "";
  const editor = useRef<HTMLTextAreaElement>(null);
  const editButton = useRef<HTMLButtonElement>(null);
  // Focus follows the operator's "Edit" and Esc only: an editor shown again by
  // a tab switch takes none.
  const focusNext = useRef<"editor" | "button" | null>(null);
  useLayoutEffect(() => {
    if (focusNext.current === "editor" && editor.current) {
      const end = editor.current.value.length;
      editor.current.focus();
      editor.current.setSelectionRange(end, end);
      focusNext.current = null;
    } else if (focusNext.current === "button" && editButton.current) {
      editButton.current.focus();
      focusNext.current = null;
    }
  });

  return (
    <div className="min-w-0">
      <div className="mb-1 flex items-center justify-between gap-2">
        <h3 className="text-xs font-normal text-fg-subtle">Description</h3>
        {!open && (
          <Button
            ref={editButton}
            size="sm"
            variant="ghost"
            aria-label="Edit description"
            onClick={() => {
              focusNext.current = "editor";
              edit();
            }}
          >
            Edit
          </Button>
        )}
      </div>
      {open ? (
        <textarea
          ref={editor}
          rows={8}
          value={draft ?? server}
          aria-label="Description"
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? errorId : undefined}
          placeholder="Add context, repro steps, or notes…"
          className="w-full max-h-[40vh] bg-surface-1 text-fg-default rounded-md border border-border-control outline-none focus:border-accent focus:ring-1 focus:ring-accent px-2 py-1.5 text-xs font-mono resize-y"
          onChange={(e) => change(e.target.value)}
          onFocus={focus}
          onBlur={(e) => leave(document.activeElement === e.currentTarget)}
          onKeyDown={(e) => {
            if (e.key !== "Escape" || e.nativeEvent.isComposing) return;
            e.preventDefault();
            e.stopPropagation();
            focusNext.current = "button";
            discard();
          }}
        />
      ) : server.trim() ? (
        // A wide table scrolls inside itself rather than growing tall cells.
        <div className="min-w-0 break-words [&_td]:whitespace-nowrap [&_th]:whitespace-nowrap">
          <MarkdownText value={server} variant="comment" />
        </div>
      ) : (
        <p className="text-xs italic text-fg-subtle">No description</p>
      )}
      {error && (
        <p id={errorId} className="mt-1 text-xs text-danger-fg">
          {error}
        </p>
      )}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Board fields, one block per field the board defines.
// ---------------------------------------------------------------------------

export function toLocalInput(v: unknown): string {
  if (typeof v !== "string") return "";
  const t = Date.parse(v);
  if (Number.isNaN(t)) return "";
  const d = new Date(t);
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

// fromLocalInput reads the browser-local "YYYY-MM-DDTHH:mm" the field shows
// and returns the same moment as RFC 3339 in UTC (…:00Z), or null when the
// text is not a date. (The old window appended "Z" to the local text, reading
// it as UTC; the panel reads it as local — ОВ-10.)
export function fromLocalInput(s: string): string | null {
  const t = new Date(s).getTime();
  if (Number.isNaN(t)) return null;
  return new Date(t).toISOString().replace(/\.\d{3}Z$/, "Z");
}

const REQUIRED = "This field is required.";

export function BoardFieldBlock({ field, issue }: { field: NativeField; issue: NativeIssue }) {
  const { write } = usePanel();
  const raw = issue.fields?.[field.name];
  const label = `${field.display ?? field.name} (${field.type})`;
  const save = (v: unknown) => write({ fields: { [field.name]: v } });

  if (field.type === "enum") {
    return <EnumFieldBlock field={field} label={label} raw={raw} save={save} />;
  }
  if (field.type === "bool") {
    return <BoolFieldBlock label={label} raw={raw} save={save} />;
  }
  if (field.type === "date") {
    return (
      <EditableText
        label={label}
        required={field.required}
        type="datetime-local"
        value={toLocalInput(raw)}
        normalize={(s) => s.trim()}
        validate={(t) =>
          t === "" ? (field.required ? REQUIRED : null) : fromLocalInput(t) === null ? "Enter a valid date and time." : null
        }
        onCommit={(t) => save(t === "" ? null : fromLocalInput(t))}
      />
    );
  }
  if (field.type === "number") {
    return (
      <EditableText
        label={label}
        required={field.required}
        type="number"
        value={raw == null ? "" : String(raw)}
        same={(a, b) => a === b || (a !== "" && b !== "" && Number(a) === Number(b))}
        validate={(t) =>
          t === ""
            ? field.required
              ? REQUIRED
              : null
            : Number.isFinite(Number(t))
              ? null
              : "Value must be a number."
        }
        onCommit={(t) => save(t === "" ? null : Number(t))}
      />
    );
  }
  return (
    <EditableText
      label={label}
      required={field.required}
      value={raw == null ? "" : String(raw)}
      normalize={(s) => s}
      validate={(t) => (t.trim() === "" && field.required ? REQUIRED : null)}
      onCommit={(t) => save(t.trim() === "" ? null : t)}
    />
  );
}

function EnumFieldBlock({
  field,
  label,
  raw,
  save,
}: {
  field: NativeField;
  label: string;
  raw: unknown;
  save: (v: unknown) => Promise<void>;
}) {
  const id = useId();
  const errorId = `${id}-error`;
  const server = raw == null ? "" : String(raw);
  const { shown, error, commit } = useInstantWrite<string>(server);
  return (
    <FieldShell id={id} label={label} required={field.required} error={error} errorId={errorId}>
      <Select
        id={id}
        size="md"
        value={shown}
        aria-label={label}
        error={!!error}
        aria-describedby={error ? errorId : undefined}
        onChange={(e) => {
          const v = e.target.value;
          void commit(v, () => save(v === "" ? null : v));
        }}
      >
        {!field.required && <option value="">(unset)</option>}
        {field.required && shown === "" && <option value="" />}
        {(field.enum_values ?? []).map((v) => (
          <option key={v} value={v}>
            {v}
          </option>
        ))}
      </Select>
    </FieldShell>
  );
}

function BoolFieldBlock({
  label,
  raw,
  save,
}: {
  label: string;
  raw: unknown;
  save: (v: unknown) => Promise<void>;
}) {
  const id = useId();
  const errorId = `${id}-error`;
  const { shown, error, commit } = useInstantWrite<boolean>(raw === true);
  return (
    <FieldShell id={id} label={label} error={error} errorId={errorId}>
      <label className="inline-flex items-center gap-2">
        <Checkbox
          id={id}
          checked={shown}
          aria-label={label}
          aria-describedby={error ? errorId : undefined}
          onChange={(e) => {
            const v = e.target.checked;
            void commit(v, () => save(v));
          }}
        />
        <span className="text-xs text-fg-muted">{shown ? "true" : "false"}</span>
      </label>
    </FieldShell>
  );
}
