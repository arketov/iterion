import { createContext, useContext } from "react";

import type { PipelineTaskCard } from "@/api/pipelineBoards";
import type { RunHeader } from "@/api/runs";
import type {
  NativeBoard,
  NativeIssue,
  NativeIssueEvent,
  NativeIssuePatch,
} from "@/api/native";

import type { Related } from "./Relations";

// What the Activity tab remembers while it is not on screen (it is mounted
// anew each time it is selected): where the feed was scrolled and whether it
// was pinned to the end, the identities of the entries of the last accepted
// answer ("new" is relative to them) and which comments / "Children" lists the
// operator opened. Lives as long as the panel stays open; belongs to one issue.
export interface FeedMemory {
  issueId: string;
  scrollTop: number;
  pinned: boolean;
  keys: Set<string> | null;
  /** The events had loaded when `keys` was taken: entries that only appear
   *  because the journal arrived later are not "new". */
  eventsLoaded: boolean;
  /** "comment:<id>" and "children:<run id>" of the opened ones. */
  expanded: Set<string>;
}

// ensureFeedMemory returns the memory of the issue shown, a clean one when the
// panel moved to another issue ("changing the issue — the end again").
export function ensureFeedMemory(
  ref: { current: FeedMemory | null },
  issueId: string,
): FeedMemory {
  if (ref.current?.issueId !== issueId) {
    ref.current = {
      issueId,
      scrollTop: 0,
      pinned: true,
      keys: null,
      eventsLoaded: false,
      expanded: new Set(),
    };
  }
  return ref.current;
}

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
  /** The card the card route last answered with; null until it answers. */
  card: PipelineTaskCard | null;
  /** That answer's `current_run_id`: "" for no current run, null before it. */
  cardRunId: string | null;
  /** The run every reader shows: the card's, else the pointer's; "" for none. */
  currentRunId: string;
  /** Its record, read once for every reader (the shared status mechanism);
   *  null until it loads, and when the store does not know the run. */
  currentRun: RunHeader | null;
  /** The record answered 404: there is no run console to link to. */
  currentRunMissing: boolean;
  /** When the record was last read (browser clock, ms). */
  currentRunReadAt: number;
  /** Switch to the Activity tab and put the focus on its feed. */
  showActivity: () => void;
  /** Counts the board's "Refresh" presses: blocks that do not poll (pull
   *  requests) re-read on a change. */
  refreshSignal: number;
  /** The column change: same transition as a drag (optimistic card, undo
   *  history). Resolves true on success. */
  changeColumn: (to: string) => Promise<boolean>;
  /** The event journal as the last accepted answer gave it, in the order of
   *  the response; null until the first answer. */
  events: NativeIssueEvent[] | null;
  /** The first answer of the events route has arrived. */
  eventsLoaded: boolean;
  /** The last events request failed: before the first answer the Activity tab
   *  warns that the history is missing. */
  eventsFailed: boolean;
  /** Read the issue, its events and its card at once (after an own action);
   *  the next poll is one period after it. */
  refreshNow: () => void;
  /** Name and column of a related issue by id: the board's list first, else one
   *  request per opening of the issue and id, shared by the Details tab and the
   *  feed. */
  resolveRelated: (ref: string) => Related;
  /** The ids the feed names (blockers of old edits, the closed blocker of an
   *  unblock record): they join the resolver's work list. */
  watchRelated: (refs: string[]) => void;
  /** Scroll position and entry identities of the Activity tab. */
  feedMemory: React.MutableRefObject<FeedMemory | null>;
  /** The issue is "deleted": run records stop being polled. */
  pollingStopped: boolean;
  /** Posts the comment (the body alone) through the frame's serial queue and
   *  its refusal table, and keeps the per-issue draft / sending / refusal state
   *  (commentDrafts.ts). Never throws: a refusal is shown by the field. */
  sendComment: (body: string) => Promise<void>;
}

export const PanelContext = createContext<PanelContextValue | null>(null);

export function usePanel(): PanelContextValue {
  const ctx = useContext(PanelContext);
  if (!ctx) throw new Error("usePanel must be used inside the task panel");
  return ctx;
}
