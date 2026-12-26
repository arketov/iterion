import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { X } from "lucide-react";

import { is404 } from "@/api/client";
import type { RetryView } from "@/api/dispatcher";
import {
  commentIssue,
  patchIssue,
  type NativeBoard,
  type NativeIssue,
  type NativeIssuePatch,
} from "@/api/native";
import { Button } from "@/components/ui/Button";
import { ClampText } from "@/components/ui/ClampText";
import { IconButton } from "@/components/ui/IconButton";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { ResizeSeparator } from "@/components/ui/ResizeSeparator";
import { Tabs } from "@/components/ui/Tabs";
import { useAllBots } from "@/store/bots";
import { useUIStore } from "@/store/ui";

import { ApproveTriageView, approveTriageLabels, needsApproval } from "../ApproveTriage";
import { isDispatchable } from "../board/boardSort";
import { useBoardRun } from "../issueModal/useBoardRun";

import { ActivityTab } from "./ActivityTab";
import { currentRunIdOf } from "./currentRunRules";
import { DetailsTab } from "./DetailsTab";
import type { LaunchControls } from "./DidNotStart";
import { useOpenLogs, useQueuedRetryNotice } from "./didNotStartState";
import { commentComposer } from "./commentDrafts";
import { HeaderFacts } from "./HeaderFacts";
import { IssueDraftsProvider } from "./IssueDraftsProvider";
import { PanelContext, type FeedMemory, type PanelContextValue } from "./panelContext";
import { useRelatedIssues } from "./Relations";
import { RunActions } from "./RunActions";
import {
  TASK_PANEL_WIDTH_DEFAULT,
  TASK_PANEL_WIDTH_STEP,
  TASK_PANEL_WIDTH_STEP_LARGE,
  clampTaskPanelWidth,
  readTaskPanelWidth,
  taskPanelWidthBounds,
  viewportWidth,
  writeTaskPanelWidth,
} from "./taskPanelWidth";
import { useRunActions } from "./useRunActions";
import { useTaskCard } from "./useTaskCard";
import { useTaskPanelIssue, type UnavailableReason } from "./useTaskPanelIssue";
import { describeWriteRefusal, refusalText } from "./writeRefusal";

type PanelTab = "details" | "activity";

// The selected tab lives in the page's memory only (task-panel.md, "Вкладки"):
// it survives switching issues and closing and reopening the panel, not a page
// reload, and is stored neither in the address nor in the browser's storage.
let rememberedTab: PanelTab = "details";

// resetTaskPanelMemory forgets the remembered tab — what a page reload does.
export function resetTaskPanelMemory(): void {
  rememberedTab = "details";
}

export interface TaskPanelProps {
  /** The issue as the address spells it (a full id, a bare uuid, a prefix). */
  issueId: string;
  /** The board list's copy of that issue, if the board holds it. */
  seed: NativeIssue | null;
  board: NativeBoard;
  /** The board's whole list, whatever the filters. */
  boardIssues: NativeIssue[];
  allAssignees: string[];
  /** Counts requests to put the focus on the panel itself. */
  focusRequest: number;
  /** Counts the board's "Refresh" presses: the issue is re-read at once and the
   *  blocks that do not poll (pull requests) re-read too. */
  refreshSignal: number;
  /** Counts the board's own writes on the issue shown (a transition by key,
   *  drag or undo): the issue is re-read once they are done. */
  reloadSignal: number;
  onClose: () => void;
  /** The first load named the issue by its full id: the address is rewritten. */
  onResolved: (fullId: string) => void;
  /** The address names no issue (404) or several (400). */
  onUnavailable: (reason: UnavailableReason, requested: string) => void;
  /** A related issue was chosen in the panel. */
  onOpenIssue: (id: string) => void;
  /** A write's answer — the issue, whole — reaches the board's card. */
  onIssueWritten: (issue: NativeIssue) => void;
  /** A write made when leaving a field was refused after the panel had
   *  already moved to another issue: said by the board, not by a field. */
  onStaleWriteFailed: (message: string) => void;
  /** A run action was answered, or not at all: the board re-reads its list. */
  onRunActionSettled?: () => void;
  /** The dispatcher's retry queue and pause, from the poll the board runs; the
   *  panel polls neither. Empty and false where there is no dispatcher. */
  retryingByIssue?: ReadonlyMap<string, RetryView>;
  dispatcherPaused?: boolean;
  /** The same transition as a drag: optimistic card, undo history. */
  transition: (
    id: string,
    to: string,
    reportError: (e: unknown) => void,
  ) => Promise<boolean>;
  /** "▶ Let's go": the transition into the dispatch lane, and its message. */
  dispatchIssue: (id: string, reportError: (e: unknown) => void) => Promise<boolean>;
  /** Asks, deletes. Resolves false when the operator declines; throws the
   *  request's error on a refusal. The board closes the panel on success. */
  deleteIssue: (id: string) => Promise<boolean>;
}

export default function TaskPanel(props: TaskPanelProps) {
  const {
    issueId,
    seed,
    board,
    boardIssues,
    allAssignees,
    focusRequest,
    refreshSignal,
    reloadSignal,
    onClose,
    onResolved,
    onUnavailable,
    onOpenIssue,
    onIssueWritten,
    onStaleWriteFailed,
    onRunActionSettled,
    retryingByIssue,
    dispatcherPaused = false,
    transition,
    dispatchIssue,
    deleteIssue,
  } = props;

  const state = useTaskPanelIssue({ id: issueId, seed });
  const { issue, phase, accept, markDeleted, refreshNow, rereadAfterAction } = state;
  const deleted = phase === "deleted";
  const addToast = useUIStore((s) => s.addToast);
  const { card, cardRunId, refreshCard } = useTaskCard(issue?.id ?? "", { stopped: deleted });
  const refreshAll = useCallback(() => {
    refreshNow();
    void refreshCard();
  }, [refreshNow, refreshCard]);

  // ----- identity ---------------------------------------------------------
  const asideRef = useRef<HTMLElement | null>(null);
  const currentIdRef = useRef<string | null>(null);
  currentIdRef.current = issue?.id ?? null;
  useEffect(
    () => () => {
      currentIdRef.current = null;
    },
    [],
  );

  useEffect(() => {
    if (issue && issue.id !== issueId) onResolved(issue.id);
  }, [issue, issueId, onResolved]);
  useEffect(() => {
    if (phase === "unavailable" && state.unavailable) {
      onUnavailable(state.unavailable, issueId);
    }
  }, [phase, state.unavailable, issueId, onUnavailable]);

  useEffect(() => {
    if (focusRequest > 0) asideRef.current?.focus();
  }, [focusRequest]);

  const seenRefresh = useRef(refreshSignal + reloadSignal);
  useEffect(() => {
    if (seenRefresh.current === refreshSignal + reloadSignal) return;
    seenRefresh.current = refreshSignal + reloadSignal;
    refreshAll();
  }, [refreshSignal, reloadSignal, refreshAll]);

  // ----- width ------------------------------------------------------------
  const [width, setWidth] = useState(() => readTaskPanelWidth());
  const bounds = taskPanelWidthBounds(viewportWidth());
  const commitWidth = useCallback((next: number) => {
    const clamped = clampTaskPanelWidth(next, viewportWidth());
    setWidth(clamped);
    writeTaskPanelWidth(clamped);
  }, []);
  // Dragging the inner (left) edge: the pointer is tracked on window so a fast
  // drag that outruns the 6 px handle keeps resizing; the panel is right-
  // anchored, so moving LEFT widens it, and the board narrows with every move.
  const startResize = useCallback(
    (e: React.PointerEvent) => {
      e.preventDefault();
      const startX = e.clientX;
      const startW = width;
      let latest = startW;
      const onMove = (ev: PointerEvent) => {
        latest = clampTaskPanelWidth(startW - (ev.clientX - startX), viewportWidth());
        setWidth(latest);
      };
      const onUp = () => {
        window.removeEventListener("pointermove", onMove);
        window.removeEventListener("pointerup", onUp);
        document.body.style.cursor = "";
        document.body.style.userSelect = "";
        writeTaskPanelWidth(latest);
      };
      document.body.style.cursor = "col-resize";
      document.body.style.userSelect = "none";
      window.addEventListener("pointermove", onMove);
      window.addEventListener("pointerup", onUp);
    },
    [width],
  );
  // A window that shrinks below the stored width re-fits the panel WITHOUT
  // writing the storage: the operator's own width is not the window's.
  useEffect(() => {
    const onResize = () => setWidth((w) => clampTaskPanelWidth(w, viewportWidth()));
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);

  // ----- tabs -------------------------------------------------------------
  const [tab, setTabState] = useState<PanelTab>(rememberedTab);
  const setTab = useCallback((next: PanelTab) => {
    rememberedTab = next;
    setTabState(next);
  }, []);
  const [focusAnswer, setFocusAnswer] = useState(false);
  const answerFocused = useCallback(() => setFocusAnswer(false), []);
  const [focusFeed, setFocusFeed] = useState(false);
  const feedFocused = useCallback(() => setFocusFeed(false), []);
  const showActivity = useCallback(() => {
    setTab("activity");
    setFocusFeed(true);
  }, [setTab]);

  // ----- the current run, read once for every reader -----------------------
  const currentRunId = issue ? currentRunIdOf(issue, cardRunId) : "";
  const runQuery = useBoardRun(currentRunId, { stopped: deleted });
  const currentRunMissing = is404(runQuery.error);
  const runRecord = runQuery.data?.run;
  const currentRun =
    !currentRunMissing && runRecord && runRecord.id === currentRunId ? runRecord : null;
  const currentRunReadAt = runQuery.dataUpdatedAt;
  const waiting = currentRun?.status === "paused_waiting_human";

  // ----- writes -----------------------------------------------------------
  // Records of one panel go out one at a time, in the order of the events: an
  // answer carries the whole issue, so a later one must never be overtaken by
  // an earlier one. The issue a write belongs to is captured when it is made —
  // leaving a field precedes a click on another card, so the write goes to the
  // issue the field showed, and a refusal that arrives after the panel moved
  // on is said by the board (the field is gone).
  const queue = useRef<Promise<unknown>>(Promise.resolve());
  const runQueued = useCallback(<T,>(job: () => Promise<T>): Promise<T> => {
    const queued = queue.current.then(job);
    queue.current = queued.then(
      () => undefined,
      () => undefined,
    );
    return queued;
  }, []);
  // The writes not yet answered, the comment aside: a run action pressed now
  // waits for those of its issue and is not sent if one of them fails.
  const unanswered = useRef(new Set<{ forId: string; saved: Promise<boolean> }>());
  const track = useCallback((forId: string, saved: Promise<boolean>) => {
    const entry = { forId, saved };
    unanswered.current.add(entry);
    void saved.then(() => unanswered.current.delete(entry));
  }, []);
  const pendingWrites = useCallback(
    (forId: string) =>
      [...unanswered.current].filter((w) => w.forId === forId).map((w) => w.saved),
    [],
  );
  const enqueue = useCallback(
    (forId: string, title: string, patch: NativeIssuePatch): Promise<NativeIssue | null> => {
      let saved = false;
      const job = runQueued(async () => {
        try {
          const written = await patchIssue(forId, patch);
          saved = true;
          onIssueWritten(written);
          if (currentIdRef.current === written.id) {
            accept(written);
            void refreshCard();
          }
          return written;
        } catch (e) {
          const refusal = describeWriteRefusal(e);
          if (currentIdRef.current !== forId) {
            onStaleWriteFailed(`Could not save “${title}”: ${refusal.message}`);
            return null;
          }
          if (refusal.kind === "deleted") markDeleted();
          throw e;
        }
      });
      track(
        forId,
        job.then(
          () => saved,
          () => false,
        ),
      );
      return job;
    },
    [accept, markDeleted, onIssueWritten, onStaleWriteFailed, refreshCard, runQueued, track],
  );

  // The comment (activity-tab.md, "Поле комментария"): one request with the
  // body alone, through the same queue. The issue and its title are captured
  // when it starts: a send runs to its end after the panel moved to another
  // issue or closed. Success — the answer (the issue, whole) replaces the
  // issue and the card and the draft is gone; a refusal keeps the draft, shows
  // the table's text under the field and re-reads the issue and its events at
  // once (the comment may have been written). Once the panel is elsewhere a
  // refusal is said by the board: nothing is re-read, the issue is read anew
  // when it is opened again.
  const sendComment = useCallback(
    async (body: string): Promise<void> => {
      const forId = currentIdRef.current;
      if (!forId || !commentComposer.beginSend(forId)) return;
      const title = issue?.title ?? "";
      commentComposer.setError(forId, null);
      try {
        await runQueued(async () => {
          try {
            const written = await commentIssue(forId, body);
            onIssueWritten(written);
            commentComposer.clearDraft(forId);
            if (currentIdRef.current === written.id) {
              accept(written);
              void refreshCard();
            }
          } catch (e) {
            const refusal = describeWriteRefusal(e, { comment: true });
            if (currentIdRef.current !== forId) {
              onStaleWriteFailed(`Could not send the comment to “${title}”: ${refusal.message}`);
              return;
            }
            if (refusal.kind === "deleted") markDeleted();
            else {
              commentComposer.setError(forId, refusal.message);
              refreshAll();
            }
          }
        });
      } finally {
        commentComposer.endSend(forId);
      }
    },
    [
      accept,
      issue?.title,
      markDeleted,
      onIssueWritten,
      onStaleWriteFailed,
      refreshAll,
      refreshCard,
      runQueued,
    ],
  );

  // The refusal under the comment field belongs to the opening of the issue:
  // leaving it (another issue, closing the panel) forgets it.
  const shownId = issue?.id ?? null;
  useEffect(
    () => () => {
      if (shownId) commentComposer.setError(shownId, null);
    },
    [shownId],
  );

  // A refusal belongs to the issue it was made on: moving the panel to another
  // issue must not leave the old one's red strip under the new header.
  const [actionErrorState, setActionErrorState] = useState<{ forId: string; msg: string } | null>(
    null,
  );
  const setActionError = useCallback((msg: string | null) => {
    setActionErrorState(msg && currentIdRef.current ? { forId: currentIdRef.current, msg } : null);
  }, []);
  const actionError =
    actionErrorState && actionErrorState.forId === issue?.id ? actionErrorState.msg : null;
  const [acting, setActing] = useState(false);
  const [approving, setApproving] = useState(false);
  const [approveErrorState, setApproveErrorState] = useState<{ forId: string; msg: string } | null>(
    null,
  );
  const approveError =
    approveErrorState && approveErrorState.forId === issue?.id ? approveErrorState.msg : null;

  // ----- run actions ------------------------------------------------------
  const queuedRetry = !!issue && !!retryingByIssue?.has(issue.id);
  const openLogs = useOpenLogs(issue?.id ?? null);
  const pauseNotice = useQueuedRetryNotice(issue?.id ?? null, queuedRetry, dispatcherPaused);
  const runActions = useRunActions({
    issue,
    card,
    deleted,
    busy: acting,
    setBusy: setActing,
    panelRef: asideRef,
    currentIdRef,
    currentRunId,
    runQueued,
    pendingWrites,
    setActionError,
    onStaleWriteFailed,
    onRunActionSettled,
    rereadIssue: rereadAfterAction,
    refreshCard,
    onRetryQueuedWhilePaused: pauseNotice.show,
  });
  // The "Did not start" block repeats "Retry from zero" of the set of actions.
  const fromZero = runActions.actions.find((a) => a.kind === "retry_fresh");
  const launch: LaunchControls = {
    queued: queuedRetry,
    disabled: acting || deleted,
    pauseNotice: pauseNotice.shown,
    onRetryLaunch: runActions.retryLaunch,
    onRetryFromZero: fromZero ? () => runActions.press(fromZero) : null,
    openLogs: openLogs.open,
    onToggleLog: openLogs.toggle,
  };

  const reportError = useCallback(
    (e: unknown) => {
      const refusal = describeWriteRefusal(e);
      if (refusal.kind === "deleted") markDeleted();
      else setActionError(refusal.message);
    },
    [markDeleted, setActionError],
  );

  // The assignee suggestions: people already on the board plus every enabled
  // catalog bot (the dispatcher routes an assignee named like a bot to it).
  const bots = useAllBots();
  const assigneeOptions = useMemo(() => {
    const names = new Set(allAssignees);
    for (const b of bots ?? []) {
      if (b.origin !== "file" && b.enabled !== false) names.add(b.name);
    }
    return [...names].sort((a, b) => a.localeCompare(b));
  }, [allAssignees, bots]);

  // ----- related issues, one resolver for the Details tab and the feed -----
  // The ids the feed names (blockers of old edits, the closed blocker of an
  // unblock record) join the Details tab's own; each id is asked for once per
  // opening of the issue, whoever named it.
  const [watched, setWatched] = useState<{ owner: string; refs: string[] }>({
    owner: "",
    refs: [],
  });
  const watchRelated = useCallback((refs: string[]) => {
    const owner = currentIdRef.current ?? "";
    setWatched((cur) => {
      const base = cur.owner === owner ? cur.refs : [];
      if (cur.owner === owner && refs.every((r) => base.includes(r))) return cur;
      return { owner, refs: [...new Set([...base, ...refs])] };
    });
  }, []);
  const resolveRelated = useRelatedIssues(
    issue?.id ?? "",
    [
      ...(issue?.blockers ?? []),
      ...(issue?.parent_id ? [issue.parent_id] : []),
      ...(issue && watched.owner === issue.id ? watched.refs : []),
    ],
    boardIssues,
  );
  const feedMemory = useRef<FeedMemory | null>(null);

  const ctx = useMemo<PanelContextValue | null>(() => {
    if (!issue) return null;
    return {
      issue,
      board,
      boardIssues,
      deleted,
      assigneeOptions,
      write: async (patch) => {
        await enqueue(issue.id, issue.title, patch);
      },
      setActionError,
      openIssue: onOpenIssue,
      card,
      cardRunId,
      currentRunId,
      currentRun,
      currentRunMissing,
      currentRunReadAt,
      showActivity,
      refreshSignal,
      changeColumn: async (to) => {
        setActionError(null);
        // The board re-reads the issue once the transition is done (reloadSignal).
        // While a run action is under way it waits its turn behind it.
        const go = () => transition(issue.id, to, reportError);
        const move = runActions.running.current ? runQueued(go) : go();
        track(
          issue.id,
          move.catch(() => false),
        );
        const ok = await move;
        if (ok) setActionError(null);
        return ok;
      },
      events: state.events,
      eventsLoaded: state.eventsLoaded,
      eventsFailed: state.eventsFailed,
      refreshNow: refreshAll,
      resolveRelated,
      watchRelated,
      feedMemory,
      pollingStopped: deleted,
      sendComment,
    };
  }, [
    issue,
    board,
    boardIssues,
    deleted,
    assigneeOptions,
    enqueue,
    setActionError,
    onOpenIssue,
    card,
    cardRunId,
    currentRunId,
    currentRun,
    currentRunMissing,
    currentRunReadAt,
    showActivity,
    refreshSignal,
    transition,
    reportError,
    state.events,
    state.eventsLoaded,
    state.eventsFailed,
    refreshAll,
    resolveRelated,
    watchRelated,
    sendComment,
    runActions.running,
    runQueued,
    track,
  ]);

  const letsGo = async () => {
    if (!issue || acting) return;
    setActing(true);
    setActionError(null);
    try {
      await dispatchIssue(issue.id, reportError);
    } finally {
      setActing(false);
    }
  };

  const doDelete = async () => {
    if (!issue || acting) return;
    setActing(true);
    setActionError(null);
    try {
      await deleteIssue(issue.id);
    } catch (e) {
      reportError(e);
    } finally {
      setActing(false);
    }
  };

  const approve = async () => {
    if (!issue || approving) return;
    setApproving(true);
    setApproveErrorState(null);
    try {
      await enqueue(issue.id, issue.title, { labels: approveTriageLabels(issue) });
      addToast(
        "Approved — the triage bot will stamp the handler bot on this card shortly.",
        "success",
      );
    } catch (e) {
      setApproveErrorState({ forId: issue.id, msg: refusalText(e) });
    } finally {
      setApproving(false);
    }
  };

  // ----- render -----------------------------------------------------------
  // Until the server answers, the header shows the board list's copy.
  const headerIssue = issue ?? seed;
  const title = headerIssue?.title ?? null;

  return (
    <aside
      ref={asideRef}
      data-task-panel
      aria-label={title ?? "Issue"}
      tabIndex={-1}
      className="relative flex h-full min-h-0 max-w-full shrink-0 flex-col border-l border-border-default bg-surface-1 outline-none"
      style={{ width }}
      onKeyDown={(e) => {
        // Esc closes the panel unless something inside already took it: a
        // popup (list, dialog) closed itself and marked the event handled, or
        // a field with an unsaved edit reverted it. The key of a portaled
        // dialog also bubbles through the React tree: only keys that reached
        // the panel's own DOM count.
        if (e.key !== "Escape" || e.defaultPrevented) return;
        if (!e.currentTarget.contains(e.target as Node)) return;
        e.preventDefault();
        onClose();
      }}
    >
      <ResizeSeparator
        label="Resize task panel"
        axes={{
          x: {
            value: width,
            min: bounds.min,
            max: bounds.max,
            grow: "start",
            onResize: commitWidth,
          },
        }}
        step={TASK_PANEL_WIDTH_STEP}
        bigStep={TASK_PANEL_WIDTH_STEP_LARGE}
        onPointerResizeStart={startResize}
        onReset={() => commitWidth(TASK_PANEL_WIDTH_DEFAULT)}
        title="Drag to resize — ←/→ to adjust, double-click to reset"
        className="absolute inset-y-0 left-0 z-10 w-1.5 cursor-col-resize transition-colors hover:bg-accent/60 focus-visible:bg-accent focus-visible:outline-none active:bg-accent"
      />

      <div className="flex shrink-0 items-start justify-between gap-2 border-b border-border-default px-4 py-3">
        <div className="min-w-0 flex-1">
          {title ? (
            <h2 className="text-sm font-semibold text-fg-default" title={title}>
              {/* "block": an inline box is never clipped. */}
              <ClampText text={title} focusable={false} className="block" />
            </h2>
          ) : (
            <h2 className="text-sm font-semibold text-fg-subtle" aria-busy="true">
              Loading issue…
            </h2>
          )}
          {headerIssue && <HeaderFacts issue={headerIssue} board={board} />}
        </div>
        <IconButton label="Close panel" size="sm" variant="ghost" onClick={onClose}>
          <X className="h-4 w-4" aria-hidden="true" />
        </IconButton>
      </div>

      {actionError && (
        <div className="shrink-0 px-4 pt-2">
          <InlineBanner
            tone="danger"
            layout="inline"
            role="alert"
            dismissable
            onDismiss={() => setActionError(null)}
          >
            {actionError}
          </InlineBanner>
        </div>
      )}

      {issue && needsApproval(issue) && (
        <div className="shrink-0 px-4 pt-2">
          <ApproveTriageView
            iss={issue}
            busy={approving}
            error={approveError}
            onApprove={() => void approve()}
          />
        </div>
      )}

      {issue && waiting && (
        <div className="shrink-0 px-4 pt-2">
          <div
            role="status"
            className="flex items-center justify-between gap-2 rounded bg-warning-soft px-2 py-1.5 text-xs text-warning-fg"
          >
            <span>This issue is waiting for your input.</span>
            <Button
              size="sm"
              variant="secondary"
              onClick={() => {
                setTab("activity");
                setFocusAnswer(true);
              }}
            >
              Answer
            </Button>
          </div>
        </div>
      )}

      {issue && (
        <div className="flex shrink-0 items-center gap-3 px-4 pt-2">
          {isDispatchable(issue.state) && (
            <Button
              type="button"
              variant="success"
              size="sm"
              disabled={acting || deleted}
              onClick={() => void letsGo()}
            >
              ▶ Let&apos;s go
            </Button>
          )}
          <Button
            type="button"
            variant="danger"
            size="sm"
            disabled={acting || deleted}
            onClick={() => void doDelete()}
          >
            Delete
          </Button>
        </div>
      )}

      {phase === "error" && (
        <div className="shrink-0 px-4 pt-2">
          <InlineBanner
            tone="danger"
            layout="inline"
            action={
              <Button size="sm" variant="secondary" onClick={state.retry}>
                Retry
              </Button>
            }
          >
            Could not load this issue: {state.loadError}
          </InlineBanner>
        </div>
      )}
      {deleted && (
        <div className="shrink-0 px-4 pt-2">
          <InlineBanner tone="warning" layout="inline" role="status">
            This issue was deleted
          </InlineBanner>
        </div>
      )}
      {state.refreshFailing && !deleted && (
        <div className="shrink-0 px-4 pt-2">
          <InlineBanner tone="warning" layout="inline" role="status">
            Could not refresh — retrying.
          </InlineBanner>
        </div>
      )}

      {phase === "loading" && (
        <div className="px-4 py-3 text-xs text-fg-subtle" aria-busy="true">
          <div className="h-24 animate-pulse rounded bg-surface-2" />
        </div>
      )}

      {ctx && (
        <PanelContext.Provider value={ctx}>
          <IssueDraftsProvider
            key={ctx.issue.id}
            issue={ctx.issue}
            deleted={deleted}
            save={(patch) => enqueue(ctx.issue.id, ctx.issue.title, patch)}
          >
            <Tabs<PanelTab>
              value={tab}
              onValueChange={setTab}
              className="mt-2 min-h-0 flex-1"
              items={[
                { value: "details", label: "Details" },
                { value: "activity", label: "Activity" },
              ]}
              panels={{
                details: (
                  <div className="h-full overflow-y-auto px-4 py-3">
                    <DetailsTab
                      launch={launch}
                      runActions={
                        <RunActions
                          actions={runActions.actions}
                          disabled={acting || deleted}
                          onPress={runActions.press}
                        />
                      }
                    />
                  </div>
                ),
                activity: (
                  <div className="h-full min-h-0">
                    <ActivityTab
                      focusAnswer={focusAnswer}
                      onAnswerFocused={answerFocused}
                      focusFeed={focusFeed}
                      onFeedFocused={feedFocused}
                    />
                  </div>
                ),
              }}
            />
          </IssueDraftsProvider>
        </PanelContext.Provider>
      )}
      {runActions.dialog}
    </aside>
  );
}
