// Pure diff helpers for the edit-issue modal. The modal works against a
// baseline (the values the operator started editing from); Save sends only
// the keys that differ from it, and a card that changed on the server while
// the modal was open is reconciled key by key instead of being overwritten.

import type { ExternalLinkInput, NativeBoard, NativeIssue } from "@/api/native";

export interface FormValues {
  title: string;
  body: string;
  labels: string[];
  priority: number;
  assignee: string;
  bot: string;
  botArgs: Record<string, string>;
  fields: Record<string, string>;
  repoKey: string;
}

// A form key: a scalar key of FormValues, or `fields.<name>` for one board
// field (compared and reconciled individually).
export type FormKey = string;

// The slice of the wire patch the modal produces; structurally a subset of
// IssueDraft (declared here to keep this file free of the component).
export interface EditPatch {
  title?: string;
  body?: string;
  labels?: string[];
  priority?: number;
  assignee?: string;
  bot?: string;
  bot_args?: Record<string, string>;
  fields?: Record<string, unknown>;
  external?: ExternalLinkInput;
}

const FIELD_PREFIX = "fields.";

const SCALAR_KEYS = [
  "title",
  "body",
  "labels",
  "priority",
  "assignee",
  "bot",
  "botArgs",
  "repoKey",
] as const;

export function formFromIssue(
  iss: NativeIssue | null,
  board: NativeBoard,
  repoKey: string,
): FormValues {
  const fields: Record<string, string> = {};
  for (const f of board.fields ?? []) {
    const v = iss?.fields?.[f.name];
    fields[f.name] = v == null ? "" : String(v);
  }
  return {
    title: iss?.title ?? "",
    body: iss?.body ?? "",
    labels: iss?.labels ?? [],
    priority: iss?.priority ?? 0,
    assignee: iss?.assignee ?? "",
    bot: iss?.bot ?? "",
    botArgs: iss?.bot_args ?? {},
    fields,
    repoKey,
  };
}

function stable(v: unknown): string {
  if (Array.isArray(v)) return `[${v.map(stable).join(",")}]`;
  if (v && typeof v === "object") {
    const o = v as Record<string, unknown>;
    return `{${Object.keys(o)
      .sort()
      .map((k) => `${JSON.stringify(k)}:${stable(o[k])}`)
      .join(",")}}`;
  }
  return JSON.stringify(v) ?? "undefined";
}

// Arrays compare element by element in order, objects by sorted-key content,
// everything else by ===.
export function eqValue(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (typeof a === "object" && typeof b === "object" && a && b) {
    return stable(a) === stable(b);
  }
  return false;
}

function getKey(v: FormValues, key: FormKey): unknown {
  if (key.startsWith(FIELD_PREFIX)) return v.fields[key.slice(FIELD_PREFIX.length)] ?? "";
  return (v as unknown as Record<string, unknown>)[key];
}

function withKey(v: FormValues, key: FormKey, val: unknown): FormValues {
  if (key.startsWith(FIELD_PREFIX)) {
    return { ...v, fields: { ...v.fields, [key.slice(FIELD_PREFIX.length)]: val as string } };
  }
  return { ...v, [key]: val } as FormValues;
}

function allKeys(...forms: FormValues[]): FormKey[] {
  const names = new Set<string>();
  for (const f of forms) for (const n of Object.keys(f.fields)) names.add(n);
  return [...SCALAR_KEYS, ...[...names].sort().map((n) => FIELD_PREFIX + n)];
}

// Keys whose form value differs from the baseline. Compared untrimmed, so a
// body with a trailing newline is not "changed" just because Save trims it.
export function dirtyKeys(form: FormValues, baseline: FormValues): FormKey[] {
  return allKeys(form, baseline).filter((k) => !eqValue(getKey(form, k), getKey(baseline, k)));
}

// Keys the operator edited AND the server changed meanwhile to something
// other than what the operator typed.
export function conflictKeys(
  form: FormValues,
  baseline: FormValues,
  live: FormValues,
): FormKey[] {
  return dirtyKeys(form, baseline).filter(
    (k) =>
      !eqValue(getKey(live, k), getKey(baseline, k)) &&
      !eqValue(getKey(form, k), getKey(live, k)),
  );
}

// Folds a newer server copy into the modal: every key the operator did not
// touch takes the live value (form and baseline move together). Returns null
// when nothing changes.
export function mergeLive(
  form: FormValues,
  baseline: FormValues,
  live: FormValues,
): { form: FormValues; baseline: FormValues } | null {
  const dirty = new Set(dirtyKeys(form, baseline));
  let nf = form;
  let nb = baseline;
  let changed = false;
  for (const k of allKeys(form, baseline, live)) {
    if (dirty.has(k)) continue;
    const lv = getKey(live, k);
    if (eqValue(lv, getKey(baseline, k))) continue;
    nf = withKey(nf, k, lv);
    nb = withKey(nb, k, lv);
    changed = true;
  }
  return changed ? { form: nf, baseline: nb } : null;
}

// Resolves the given conflicting keys. keepMine: the baseline moves to the
// live value, the form keeps the operator's text and stays dirty (so it is
// sent). Otherwise the form and the baseline both take the live value.
export function resolveKeys(
  form: FormValues,
  baseline: FormValues,
  live: FormValues,
  keys: FormKey[],
  keepMine: boolean,
): { form: FormValues; baseline: FormValues } {
  let nf = form;
  let nb = baseline;
  for (const k of keys) {
    nb = withKey(nb, k, getKey(live, k));
    if (!keepMine) nf = withKey(nf, k, getKey(live, k));
  }
  return { form: nf, baseline: nb };
}

// coerceFields converts the modal's string-keyed state map into the
// typed shape the API expects (numbers, bools, etc.). Date fields are
// expected as RFC3339 strings — the datetime-local input emits
// "YYYY-MM-DDThh:mm" which is acceptable since the server stores it
// verbatim and only validates parseability.
export function coerceFields(
  board: NativeBoard,
  raw: Record<string, string>,
): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const f of board.fields ?? []) {
    const v = raw[f.name];
    if (v == null || v === "") continue;
    switch (f.type) {
      case "number": {
        const n = Number(v);
        if (Number.isFinite(n)) out[f.name] = n;
        break;
      }
      case "bool":
        out[f.name] = v === "true";
        break;
      case "date":
        out[f.name] = v.includes("Z") || v.includes("+") ? v : v + ":00Z";
        break;
      default:
        out[f.name] = v;
    }
  }
  return out;
}

// The PATCH body for an edit: ONLY the keys the operator changed relative
// to the baseline. A cleared assignee/bot is "" and cleared bot_args is {}
// so the server (nil pointer = unchanged) really clears the stored value.
// `external` is the caller-resolved link (it depends on the repo picker);
// it is sent only when the repo choice changed. Empty field values are not
// sent (clearing a board field is not supported through this path).
export function buildEditPatch(
  form: FormValues,
  baseline: FormValues,
  board: NativeBoard,
  opts: { external?: ExternalLinkInput } = {},
): EditPatch {
  const dirty = new Set(dirtyKeys(form, baseline));
  const out: EditPatch = {};
  if (dirty.has("title")) out.title = form.title.trim();
  if (dirty.has("body")) out.body = form.body.trim();
  if (dirty.has("labels")) out.labels = form.labels;
  if (dirty.has("priority")) out.priority = form.priority;
  if (dirty.has("assignee")) out.assignee = form.assignee.trim();
  if (dirty.has("bot")) out.bot = form.bot.trim();
  if (dirty.has("botArgs")) out.bot_args = form.botArgs;
  const changedFields: Record<string, string> = {};
  for (const k of dirty) {
    if (k.startsWith(FIELD_PREFIX)) {
      const name = k.slice(FIELD_PREFIX.length);
      changedFields[name] = form.fields[name] ?? "";
    }
  }
  if (Object.keys(changedFields).length > 0) {
    const typed = coerceFields(board, changedFields);
    if (Object.keys(typed).length > 0) out.fields = typed;
  }
  if (dirty.has("repoKey") && opts.external) out.external = opts.external;
  return out;
}

// Human names for the conflict banner.
export function keyLabel(key: FormKey): string {
  if (key.startsWith(FIELD_PREFIX)) return key.slice(FIELD_PREFIX.length);
  switch (key) {
    case "botArgs":
      return "bot arguments";
    case "repoKey":
      return "repository";
    default:
      return key;
  }
}
