// Pure logic of the three card-state controls (agent.running_state,
// completed_state, failed_state) and of the completed_state warning: how a
// saved value is read into the editor state, how the state is assembled back
// into the config key, and when the eligible-column warning shows. No React
// here; the rules follow spec/form-state.md ("Как читаются сохранённые
// значения", "Сборка agent.*", "Поля состояний") and spec/column-source.md
// ("Предупреждение о completed_state в eligible-колонке").

import type { AgentConfig } from "@/api/dispatcher";

import type { HintSource } from "./hintSource";

/** The three keys of `agent` the card-state fields own. */
export type StateKey = "running_state" | "completed_state" | "failed_state";

/** The value that turns the move off; the "none (disabled)" box writes it. */
export const NONE_STATE = "none";

/** The server defaults, shown as placeholders and used for an empty key. */
export const DEFAULT_RUNNING_STATE = "in_progress";
export const DEFAULT_COMPLETED_STATE = "review";
export const DEFAULT_FAILED_STATE = "blocked";

/** What the operator sees and has typed: the field's text and the "none (disabled)" box. */
export interface StateEditor {
  text: string;
  none: boolean;
}

/**
 * The editor state built from the saved value (`unknown`: a hand-written config
 * may hold anything). No key or "" — empty text, box off; "none" — box on, text
 * empty; any other string — the text as written (not trimmed), box off; not a
 * string — empty text, box off.
 */
export function readStateField(saved: unknown): StateEditor {
  if (typeof saved !== "string" || saved === "") return { text: "", none: false };
  if (saved === NONE_STATE) return { text: "", none: true };
  return { text: saved, none: false };
}

/**
 * The key of a touched control: "none" with the box on (the text takes no
 * part), else the text trimmed at the edges (case and inner spaces stay), else
 * undefined — the key is removed. A typed "none" is the same as the box and
 * "None" is an ordinary column name: the server compares exactly.
 */
export function buildStateField(editor: StateEditor): string | undefined {
  if (editor.none) return NONE_STATE;
  const trimmed = editor.text.trim();
  return trimmed === "" ? undefined : trimmed;
}

/**
 * The effective value of a state key in a config: what the server makes of the
 * saved value. A missing key, "" or a non-string — the default; "none" — the
 * empty string (the move is off); anything else — as written, compared exactly.
 */
export function effectiveState(saved: unknown, fallback: string): string {
  if (typeof saved !== "string" || saved === "") return fallback;
  return saved === NONE_STATE ? "" : saved;
}

/**
 * The column the completed_state warning names, or null when there is no
 * warning. All five conditions must hold: the tracker kind is native, the
 * board is loaded, the effective completed_state is not empty, it differs from
 * the effective running_state, and it is one of the columns the dispatcher
 * takes cards from. The values come from the WORKING config (`agent`), so an
 * untouched field counts as read and a cleared one as absent.
 */
export function completedStateWarning(
  kind: string | undefined,
  hints: HintSource,
  agent: AgentConfig | undefined,
): string | null {
  if (kind !== "native" || !hints.loaded) return null;
  const completed = effectiveState(agent?.completed_state, DEFAULT_COMPLETED_STATE);
  if (completed === "") return null;
  const running = effectiveState(agent?.running_state, DEFAULT_RUNNING_STATE);
  if (completed === running) return null;
  return hints.eligible.has(completed) ? completed : null;
}

/** The text of the warning, with the effective column in the quotes. */
export function completedStateWarningText(column: string): string {
  return (
    `“${column}” is a column the dispatcher takes cards from. ` +
    "A bot that does not move its card itself would be started again after every clean finish, " +
    "so the dispatcher holds such a card until you move it to another column and back; " +
    "a card that another bot picks up is not held. " +
    "Prefer a column the dispatcher does not take cards from, or none (disabled), " +
    "unless the bot moves the card itself."
  );
}
