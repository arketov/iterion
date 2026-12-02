// Pure logic of the "Max attempts" control (agent.max_attempts): how a saved
// value is read into the editor state and how the state is assembled back into
// the config key. No React here; the rules follow spec/form-state.md
// ("Как читаются сохранённые значения", "Сборка agent.*", "Max attempts").

/** What the operator sees and has typed: the number field's text and the "No limit" box. */
export interface AttemptsEditor {
  text: string;
  noLimit: boolean;
}

/** The largest whole number the form hands to the server without losing precision (2^53 - 1). */
export const MAX_ATTEMPTS = Number.MAX_SAFE_INTEGER;

/** What `max_attempts: -1` stands for: "No limit" on. Only the checkbox writes it. */
export const NO_LIMIT_VALUE = -1;

/**
 * The value of a typed text, or null when the text is not a valid number of
 * attempts: it must be non-empty, decimal digits only (no sign, point, exponent
 * or spaces — nothing is trimmed) and between 1 and 2^53 - 1. Leading zeros
 * carry no meaning. A negative number typed here is not "No limit".
 */
export function parseAttempts(text: string): number | null {
  if (!/^[0-9]+$/.test(text)) return null;
  const n = Number(text);
  return n >= 1 && n <= MAX_ATTEMPTS ? n : null;
}

/**
 * The editor state built from the saved value (`unknown`: a hand-written config
 * may hold anything). Missing key or 0 — empty field; a negative number — "No
 * limit" on, field empty; a whole number 1…2^53 - 1 — the number in the field;
 * anything else (fractional, not a number, above the limit) — empty field.
 */
export function readMaxAttempts(saved: unknown): AttemptsEditor {
  if (typeof saved === "number" && Number.isFinite(saved)) {
    if (saved < 0) return { text: "", noLimit: true };
    if (Number.isInteger(saved) && saved >= 1 && saved <= MAX_ATTEMPTS) {
      return { text: String(saved), noLimit: false };
    }
  }
  return { text: "", noLimit: false };
}

/**
 * The key of a touched control: -1 with "No limit" on (the typed number takes
 * no part), else the typed whole number from 1, else undefined — the key is
 * removed (an empty or invalid entry counts as empty).
 */
export function buildMaxAttempts(editor: AttemptsEditor): number | undefined {
  if (editor.noLimit) return NO_LIMIT_VALUE;
  return parseAttempts(editor.text) ?? undefined;
}
