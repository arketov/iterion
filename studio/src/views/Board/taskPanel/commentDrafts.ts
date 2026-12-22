import { useCallback, useSyncExternalStore } from "react";

// What the comment field remembers (task-panel.md, "Что панель помнит"): the
// draft of every issue, in the page's memory only. It survives closing the
// panel and switching issues, goes with a page reload, is cleared by a
// successful send and is left alone by a refusal. Sending and the refusal
// text live here too, keyed by issue: a send runs to its end after the panel
// moved on or closed, and the field of that issue shows it when it comes back.

const drafts = new Map<string, string>();
const sending = new Set<string>();
const errors = new Map<string, string>();

let version = 0;
const listeners = new Set<() => void>();

function changed() {
  version++;
  for (const l of listeners) l();
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
}

export const commentComposer = {
  draftOf(issueId: string): string {
    return drafts.get(issueId) ?? "";
  },
  setDraft(issueId: string, text: string) {
    if (text === "") drafts.delete(issueId);
    else drafts.set(issueId, text);
    changed();
  },
  clearDraft(issueId: string) {
    if (drafts.delete(issueId)) changed();
  },
  isSending(issueId: string): boolean {
    return sending.has(issueId);
  },
  /** Marks a send as started; false when one is already in flight (the route
   *  has no idempotency: a second request would be a second comment). */
  beginSend(issueId: string): boolean {
    if (sending.has(issueId)) return false;
    sending.add(issueId);
    changed();
    return true;
  },
  endSend(issueId: string) {
    if (sending.delete(issueId)) changed();
  },
  errorOf(issueId: string): string | null {
    return errors.get(issueId) ?? null;
  },
  setError(issueId: string, message: string | null) {
    if (message === null) {
      if (!errors.delete(issueId)) return;
    } else errors.set(issueId, message);
    changed();
  },
};

// resetCommentComposer forgets everything — what a page reload does.
export function resetCommentComposer(): void {
  drafts.clear();
  sending.clear();
  errors.clear();
  changed();
}

export interface CommentComposerView {
  draft: string;
  sending: boolean;
  error: string | null;
  setDraft: (text: string) => void;
}

export function useCommentComposer(issueId: string): CommentComposerView {
  // The snapshot is the version counter: every change re-renders the readers,
  // which then read the maps.
  useSyncExternalStore(subscribe, () => version);
  const setDraft = useCallback((text: string) => commentComposer.setDraft(issueId, text), [issueId]);
  return {
    draft: commentComposer.draftOf(issueId),
    sending: commentComposer.isSending(issueId),
    error: commentComposer.errorOf(issueId),
    setDraft,
  };
}
