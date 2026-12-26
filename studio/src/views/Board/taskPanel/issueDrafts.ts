import { createContext, useContext } from "react";

// The unsaved text of the two Details blocks that outlives a tab switch: the
// description editor and the bot block (header-description-bot.md). The
// Details tab is unmounted while Activity is shown, so the state lives above
// the tabs (IssueDraftsProvider) and belongs to one issue.

export interface DescriptionDraftApi {
  /** The editor stands in place of the rendered text. */
  open: boolean;
  /** The unsaved text; null while the editor follows the server. */
  draft: string | null;
  /** The refusal of the last write, shown under the field. */
  error: string | null;
  edit: () => void;
  /** The focus is in the field (again). */
  focus: () => void;
  change: (text: string) => void;
  /** The field was left (`stillFocused`: only the browser window lost focus,
   *  the field keeps it): writes what differs from the server. */
  leave: (stillFocused: boolean) => void;
  /** Esc: drops the unsaved text and closes the editor. */
  discard: () => void;
}

export interface BotDraft {
  bot: string;
  args: Record<string, string>;
}

export interface BotDraftApi {
  /** What the block shows: the unsaved edit, else the server's values. */
  shown: BotDraft;
  dirty: boolean;
  /** The server's values moved away from the ones the edit started from:
   *  "Save" waits for "Keep mine" or "Take new". */
  conflict: boolean;
  error: string | null;
  busy: boolean;
  change: (next: BotDraft) => void;
  /** Esc: one part of the block goes back to the server's value. */
  revert: (part: keyof BotDraft) => void;
  keepMine: () => void;
  takeNew: () => void;
  save: () => Promise<void>;
  setError: (message: string | null) => void;
}

export interface IssueDrafts {
  description: DescriptionDraftApi;
  bot: BotDraftApi;
}

export const IssueDraftsContext = createContext<IssueDrafts | null>(null);

function useIssueDrafts(): IssueDrafts {
  const ctx = useContext(IssueDraftsContext);
  if (!ctx) throw new Error("useIssueDrafts must be used inside the task panel");
  return ctx;
}

export const useDescriptionDraft = (): DescriptionDraftApi => useIssueDrafts().description;
export const useBotDraft = (): BotDraftApi => useIssueDrafts().bot;
