import { createContext, useContext } from "react";

import type { RunHeader } from "@/api/runs";
import type {
  NativeBoard,
  NativeIssue,
  NativeIssuePatch,
} from "@/api/native";

// What every block of the open panel needs from the frame: the loaded issue,
// the board it lives on, the one write path (serial queue, answer rule, refusal
// table) and the way to open a related issue. Passed by context so the Details
// tab's blocks do not drill a dozen props.
export interface PanelContextValue {
  /** The loaded issue (the panel renders blocks only once it is loaded). */
  issue: NativeIssue;
  board: NativeBoard;
  /** The board's whole list, whatever the filters — names and columns of
   *  related issues, blocker candidates, "Blocks". */
  boardIssues: NativeIssue[];
  /** The "deleted" state: nothing is editable; data stays. */
  deleted: boolean;
  /** Assignee suggestions: board assignees plus enabled catalog bots. */
  assigneeOptions: string[];
  /** The one write: a serial queue; resolves with nothing and THROWS the
   *  request's error on a refusal, so the caller can show it where it belongs
   *  (under the field, in the bot block, in the action strip). */
  write: (patch: NativeIssuePatch) => Promise<void>;
  /** The danger strip under the header: column, blockers and the actions. */
  setActionError: (message: string | null) => void;
  /** Open a related issue in the panel (a link in "Blocked by" and friends). */
  openIssue: (id: string) => void;
  /** The last run's record, read once for every reader (the shared status
   *  mechanism): the "Last run result" block's fallback source. */
  lastRun: RunHeader | null;
  /** Counts the board's "Refresh" presses: blocks that do not poll (pull
   *  requests) re-read on a change. */
  refreshSignal: number;
  /** The column change: same transition as a drag (optimistic card, undo
   *  history). Resolves true on success. */
  changeColumn: (to: string) => Promise<boolean>;
}

export const PanelContext = createContext<PanelContextValue | null>(null);

export function usePanel(): PanelContextValue {
  const ctx = useContext(PanelContext);
  if (!ctx) throw new Error("usePanel must be used inside the task panel");
  return ctx;
}
