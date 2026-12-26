import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";

import { Button } from "@/components/ui/Button";

import { buildFeed, relatedRefsOf } from "./activityFeed";
import { CommentComposer } from "./CommentComposer";
import { FeedEntryView } from "./FeedEntries";
import { ensureFeedMemory, usePanel } from "./panelContext";

// The Activity tab (activity-tab.md): the issue's history as one feed — the
// event journal, the run history and the comments merged by time, the whole of
// it on one page (no paging), oldest at the top. The feed area is the tab's
// only scrollable area; the comment field stands under it.

// The feed counts as pinned to the end while the distance to the end of the
// scrollable area is at most this many pixels.
const PIN_DISTANCE_PX = 32;

function scrollToEnd(el: HTMLElement) {
  el.scrollTop = el.scrollHeight;
}

// `focusAnswer` is the panel's "Answer" button: once the answer form of the
// current run's entry is on screen, the entry is scrolled into view and the
// first field of the form takes the focus; `onAnswerFocused` tells the frame it
// was done. `focusFeed` is "Runs in history": the feed itself takes the focus,
// without moving its scroll.
export function ActivityTab({
  focusAnswer,
  onAnswerFocused,
  focusFeed = false,
  onFeedFocused,
}: {
  focusAnswer: boolean;
  onAnswerFocused: () => void;
  focusFeed?: boolean;
  onFeedFocused?: () => void;
}) {
  const { issue, currentRunId, events, eventsLoaded, eventsFailed, feedMemory, watchRelated } =
    usePanel();
  const feedRef = useRef<HTMLDivElement | null>(null);
  const [showNew, setShowNew] = useState(false);

  const entries = useMemo(
    () => buildFeed({ issue, events, currentRunId }),
    [issue, events, currentRunId],
  );

  // The issues the feed names join the shared resolver (asked for once per id).
  const refs = useMemo(() => relatedRefsOf(entries), [entries]);
  const refsKey = refs.join("\u0000");
  useEffect(() => {
    if (refs.length > 0) watchRelated(refs);
    // refs is carried by `refsKey`.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [refsKey, watchRelated]);

  // First display of the feed for this issue: the end, pinned. Coming back to
  // the tab: where it was left (the position is not reset by a poll or by a
  // tab switch).
  useLayoutEffect(() => {
    const el = feedRef.current;
    if (!el) return;
    const mem = ensureFeedMemory(feedMemory, issue.id);
    if (mem.keys === null || mem.pinned) {
      scrollToEnd(el);
      mem.pinned = true;
    } else {
      el.scrollTop = mem.scrollTop;
    }
    // On mount only: later changes go through the entries effect below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // After each accepted answer: entries whose identity was not in the previous
  // answer are "new". A pinned feed follows them to the end; a feed the
  // operator scrolled up stays where it is and says so. The first display of
  // an issue, and the entries that only appear because the journal arrived
  // after the issue did, are not new.
  const identity = entries.map((e) => e.key).join("\u0000");
  useLayoutEffect(() => {
    const el = feedRef.current;
    if (!el) return;
    const mem = ensureFeedMemory(feedMemory, issue.id);
    const prev = mem.keys;
    const prevEventsLoaded = mem.eventsLoaded;
    mem.keys = new Set(entries.map((e) => e.key));
    mem.eventsLoaded = eventsLoaded;
    if (prev === null) return;
    let added = 0;
    for (const k of mem.keys) if (!prev.has(k)) added++;
    if (added === 0) return;
    // A pinned feed follows ANY growth to the end, the late journal included.
    if (mem.pinned) scrollToEnd(el);
    // Entries that only appear because the journal arrived after the issue are
    // not "new": no button for them.
    else if (prevEventsLoaded || !eventsLoaded) setShowNew(true);
    // `identity` stands for the entries' keys.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [identity, eventsLoaded]);

  const onScroll = () => {
    const el = feedRef.current;
    if (!el) return;
    const mem = ensureFeedMemory(feedMemory, issue.id);
    mem.scrollTop = el.scrollTop;
    mem.pinned = el.scrollHeight - el.scrollTop - el.clientHeight <= PIN_DISTANCE_PX;
    if (mem.pinned) setShowNew(false);
  };

  const showNewActivity = useCallback(() => {
    const el = feedRef.current;
    if (el) scrollToEnd(el);
    ensureFeedMemory(feedMemory, issue.id).pinned = true;
    setShowNew(false);
  }, [feedMemory, issue.id]);

  useEffect(() => {
    if (!focusFeed) return;
    feedRef.current?.focus({ preventScroll: true });
    onFeedFocused?.();
  }, [focusFeed, onFeedFocused]);

  // "Answer": scroll to the current run's entry and focus the first field of its
  // answer form. The form's fields may arrive after the entry (its schema is
  // read first): watch the entry until they do.
  const rootRef = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    if (!focusAnswer) return;
    const root = rootRef.current;
    if (!root) return;
    const tryFocus = (): boolean => {
      const entry = Array.from(root.querySelectorAll<HTMLElement>("[data-run-entry]")).find(
        (n) => n.dataset.runEntry === currentRunId,
      );
      const form = entry?.querySelector<HTMLElement>("[data-run-answer]");
      const field = form?.querySelector<HTMLElement>("input, textarea, select");
      if (!form || !field) return false;
      form.scrollIntoView?.({ block: "nearest" });
      field.focus();
      onAnswerFocused();
      return true;
    };
    if (tryFocus()) return;
    const observer = new MutationObserver(() => {
      if (tryFocus()) observer.disconnect();
    });
    observer.observe(root, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, [focusAnswer, currentRunId, onAnswerFocused]);

  // Leaving the tab drops an "Answer" request that found no form: it must not
  // pull the focus into a form that appears later.
  useEffect(() => () => onAnswerFocused(), [onAnswerFocused]);

  return (
    <div ref={rootRef} className="flex h-full min-h-0 flex-col">
      <div
        ref={feedRef}
        role="region"
        aria-label="Activity"
        tabIndex={0}
        onScroll={onScroll}
        className="min-h-0 flex-1 overflow-y-auto px-4 py-3"
      >
        {!eventsLoaded && eventsFailed && (
          <p
            className="mb-3 rounded border border-warning/40 bg-warning-soft px-3 py-2 text-xs text-warning-fg"
            data-testid="events-warning"
          >
            The event history could not be loaded — showing comments and runs only.
          </p>
        )}
        <ol className="relative flex flex-col gap-3 before:absolute before:bottom-2 before:left-[7px] before:top-2 before:w-px before:bg-border-default before:content-['']">
          {entries.map((e) => (
            <FeedEntryView key={e.key} entry={e} />
          ))}
        </ol>
      </div>
      <div role="status" className="shrink-0 px-4">
        {showNew && (
          <div className="py-1">
            <Button type="button" size="sm" variant="secondary" onClick={showNewActivity}>
              New activity
            </Button>
          </div>
        )}
      </div>
      <CommentComposer />
    </div>
  );
}
