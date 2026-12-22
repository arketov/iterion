import { useCallback, useState } from "react";

import { ensureFeedMemory, usePanel } from "./panelContext";

// A flag of the feed that outlives its component — an opened comment, an opened
// "Children" list (activity-tab.md, "Идентичность записи между обновлениями":
// the opened state is kept while the issue is open, keyed by the entry's
// identity). The Activity tab is mounted anew each time it is selected, so the
// flag lives in the panel's memory, not in the component.
export function useFeedFlag(key: string): [boolean, (open: boolean) => void] {
  const { feedMemory, issue } = usePanel();
  const [, bump] = useState(0);
  const open = ensureFeedMemory(feedMemory, issue.id).expanded.has(key);
  const set = useCallback(
    (next: boolean) => {
      const mem = ensureFeedMemory(feedMemory, issue.id);
      if (next) mem.expanded.add(key);
      else mem.expanded.delete(key);
      bump((n) => n + 1);
    },
    [feedMemory, issue.id, key],
  );
  return [open, set];
}
