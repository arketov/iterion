import { useEffect, useRef } from "react";

import { LastRunSection } from "../issueModal/LastRunSection";

import { usePanel } from "./panelContext";

// The Activity tab of THIS slice is a stand-in: the run history of the old
// window (the existing LastRunSection — answer form, run console link, View
// diff, children, worktree), without the feed. The feed, the comment box and
// the run entries proper come with the next slice, which replaces this body.
//
// `focusAnswer` is the panel's "Answer" button: once the form is on screen, the
// first field of the answer form takes the focus and the form is scrolled into
// view; `onAnswerFocused` tells the frame it has been done.
export function ActivityTab({
  focusAnswer,
  onAnswerFocused,
}: {
  focusAnswer: boolean;
  onAnswerFocused: () => void;
}) {
  const { issue } = usePanel();
  const rootRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!focusAnswer) return;
    const form = rootRef.current?.querySelector<HTMLElement>("[data-run-answer]");
    if (!form) return;
    form.scrollIntoView?.({ block: "nearest" });
    form
      .querySelector<HTMLElement>("input, textarea, select")
      ?.focus();
    onAnswerFocused();
  });

  // Leaving the tab drops an "Answer" request that found no form: it must not
  // pull the focus into a form that appears later.
  useEffect(() => () => onAnswerFocused(), [onAnswerFocused]);

  const hasRuns = !!(issue.runs?.length || issue.last_run_id || issue.last_workdir);
  return (
    <div ref={rootRef} className="space-y-3">
      {hasRuns ? (
        <LastRunSection
          runID={issue.last_run_id}
          workdir={issue.last_workdir}
          runs={issue.runs}
          issueID={issue.id}
        />
      ) : (
        <p className="text-xs text-fg-subtle">No runs on this issue yet.</p>
      )}
    </div>
  );
}
