import { useCallback, useEffect, useState } from "react";

// What the panel remembers for the "Did not start" block, in the page's memory
// only. It lives above the tabs, so another tab and a refresh keep it.

const NONE: ReadonlySet<string> = new Set();

// useOpenLogs holds the opened rows of the task shown: another task, or a
// closed panel, forgets them.
export function useOpenLogs(shownId: string | null): {
  open: ReadonlySet<string>;
  toggle: (key: string) => void;
} {
  const [open, setOpen] = useState<ReadonlySet<string>>(NONE);
  useEffect(() => () => setOpen(NONE), [shownId]);
  const toggle = useCallback((key: string) => {
    setOpen((cur) => {
      const next = new Set(cur);
      if (!next.delete(key)) next.add(key);
      return next;
    });
  }, []);
  return { open, toggle };
}

// useQueuedRetryNotice holds "The retry is queued — it runs after you resume
// the dispatcher." It goes when the task left the retry queue, when a poll that
// had shown the pause shows it lifted, and when the panel shows another task.
export function useQueuedRetryNotice(
  shownId: string | null,
  queued: boolean,
  paused: boolean,
): { shown: boolean; show: (taskId: string) => void } {
  const [notice, setNotice] = useState<{ forId: string; sawPause: boolean } | null>(null);
  useEffect(() => {
    if (!notice) return;
    if (notice.forId !== shownId || !queued || (notice.sawPause && !paused)) setNotice(null);
    else if (paused && !notice.sawPause) setNotice({ ...notice, sawPause: true });
  }, [notice, shownId, queued, paused]);
  const show = useCallback((taskId: string) => setNotice({ forId: taskId, sawPause: false }), []);
  return { shown: notice !== null && notice.forId === shownId, show };
}
