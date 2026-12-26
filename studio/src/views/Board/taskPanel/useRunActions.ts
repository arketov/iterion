import { useEffect, useRef, type MutableRefObject, type ReactNode, type RefObject } from "react";
import { useQueryClient } from "@tanstack/react-query";

import { retryNow } from "@/api/dispatcher";
import type { NativeIssue } from "@/api/native";
import type { PipelineTaskCard } from "@/api/pipelineBoards";
import { useConfirm, type Confirmer } from "@/hooks/useConfirm";

import {
  resolvePanelActions,
  type PanelAction,
  type PanelActionKind,
} from "../../PipelineBoard/primaryAction";
import type { ActionSender } from "../../PipelineBoard/resumePipelineRun";
import {
  useCardActions,
  type ActionExecutor,
  type CardActions,
} from "../../PipelineBoard/useCardActions";
import { rereadBoardRun } from "../issueModal/useBoardRun";

import type { RetryLaunchMode } from "./didNotStartRules";
import { describeWriteRefusal, type RunActionRoute } from "./writeRefusal";

// Which handler of the shared hook each button of the panel runs.
const HANDLERS: Record<PanelActionKind, keyof CardActions> = {
  pause: "onPause",
  resume: "onResume",
  retry: "onRetry",
  retry_fresh: "onRetryFromZero",
  reset: "onReset",
  close: "onClose",
};

// The actions whose route names a run; the others name the task, "Retry launch"
// of a queued retry aside.
const RUN_ROUTE: ReadonlySet<PanelActionKind> = new Set(["pause", "resume"]);

const NOT_SENT = Symbol("an earlier change could not be saved");

/** One press of an action button: what it was pressed on. */
interface Press {
  /** What a 404 of the request means. */
  route: RunActionRoute;
  label: string;
  taskId: string;
  title: string;
  runId: string;
  /** The task's writes not answered at the press: true once saved. */
  earlier: Promise<boolean>[];
  /** What the server refused the latest request with. */
  refusal?: unknown;
}

// useRunActions is the panel's side of the shared card actions
// (screens/run-actions.md): which buttons the card gets and what each does is
// the shared rules' and hook's; here are only the panel's queue, its one action
// at a time, the re-reads after an outcome and where a refusal is said. "Retry
// launch" of the "Did not start" block goes the same way. An action belongs to the issue its button was pressed on, wherever the panel is
// by the time it ends.
export function useRunActions({
  issue,
  card,
  deleted,
  busy,
  setBusy,
  panelRef,
  currentIdRef,
  currentRunId,
  runQueued,
  pendingWrites,
  setActionError,
  onStaleWriteFailed,
  onRunActionSettled,
  rereadIssue,
  refreshCard,
  onRetryQueuedWhilePaused,
}: {
  issue: NativeIssue | null;
  card: PipelineTaskCard | null;
  deleted: boolean;
  /** An action of the panel is under way ("Let's go" and "Delete" included). */
  busy: boolean;
  setBusy: (busy: boolean) => void;
  panelRef: RefObject<HTMLElement | null>;
  /** The issue the panel shows now; null while none, and once it closed. */
  currentIdRef: MutableRefObject<string | null>;
  currentRunId: string;
  runQueued: <T>(job: () => Promise<T>) => Promise<T>;
  pendingWrites: (taskId: string) => Promise<boolean>[];
  setActionError: (message: string | null) => void;
  onStaleWriteFailed: (message: string) => void;
  onRunActionSettled?: () => void;
  rereadIssue: () => void;
  refreshCard: () => Promise<void>;
  /** The dispatcher took a queued retry and says dispatch is paused. */
  onRetryQueuedWhilePaused: (taskId: string) => void;
}): {
  actions: PanelAction[];
  press: (action: PanelAction) => void;
  retryLaunch: (mode: RetryLaunchMode) => void;
  /** A run action is under way. */
  running: MutableRefObject<boolean>;
  dialog: ReactNode;
} {
  const queryClient = useQueryClient();
  const { confirm, dismiss, dialog } = useConfirm();
  const pressed = useRef<Press | null>(null);
  const running = useRef(false);
  /** The run action the focus was last on (see the effects at the end). */
  const focused = useRef<Element | null>(null);
  const runIdRef = useRef(currentRunId);
  runIdRef.current = currentRunId;
  const deletedRef = useRef(deleted);
  deletedRef.current = deleted;

  // An open question goes, as by "Cancel", with the task it was asked about.
  const shownId = issue?.id ?? null;
  useEffect(() => () => dismiss(), [shownId, dismiss]);
  useEffect(() => {
    if (deleted) dismiss();
  }, [deleted, dismiss]);

  const ask: Confirmer = (options) => {
    const press = pressed.current;
    // A question raised by a refusal ("the workflow changed") that arrives after
    // the panel left the task is not asked: the refusal is reported instead.
    if (
      press?.refusal !== undefined &&
      (currentIdRef.current !== press.taskId || deletedRef.current)
    ) {
      return Promise.reject(press.refusal);
    }
    return confirm(options);
  };

  // Everything an outcome may have changed is read again, on success and on a
  // refusal alike. Resolves once the card has answered for the task still shown.
  const reread = (press: Press): Promise<void> => {
    onRunActionSettled?.();
    if (currentIdRef.current !== press.taskId) return Promise.resolve();
    rereadIssue();
    for (const runId of new Set([runIdRef.current, press.runId])) {
      if (runId) rereadBoardRun(queryClient, runId);
    }
    return refreshCard();
  };

  const report = (press: Press, error: unknown) => {
    const reason =
      error === NOT_SENT
        ? null
        : describeWriteRefusal(error, { action: press.route }).message;
    if (currentIdRef.current === press.taskId) {
      setActionError(reason ?? `«${press.label}» was not sent: an earlier change could not be saved.`);
      return;
    }
    onStaleWriteFailed(
      reason === null
        ? `«${press.label}» was not sent for “${press.title}”: an earlier change could not be saved.`
        : `«${press.label}» failed for “${press.title}”: ${reason}`,
    );
  };

  const execute: ActionExecutor = async (action) => {
    const press = pressed.current;
    if (!press) return;
    running.current = true;
    setBusy(true);
    if (currentIdRef.current === press.taskId) setActionError(null);
    let cardRead: Promise<void> = Promise.resolve();
    // Only requests are queued: a question to the operator holds nothing up.
    const send: ActionSender = (request) =>
      runQueued(async () => {
        if ((await Promise.all(press.earlier)).includes(false)) throw NOT_SENT;
        let sent: unknown;
        try {
          sent = await request();
        } catch (e) {
          press.refusal = e;
          cardRead = reread(press);
          throw e;
        }
        cardRead = reread(press);
        return sent;
      });
    try {
      await action(send);
    } catch (e) {
      report(press, e);
    } finally {
      await cardRead;
      running.current = false;
      setBusy(false);
    }
  };

  const handlers = useCardActions({ confirm: ask, execute });

  const note = (task: NativeIssue, label: string, route: RunActionRoute) => {
    pressed.current = {
      route,
      label,
      taskId: task.id,
      title: task.title,
      runId: card?.run_id ?? "",
      earlier: pendingWrites(task.id),
    };
  };

  const press = (action: PanelAction) => {
    if (!issue || !card || busy) return;
    note(issue, action.label, RUN_ROUTE.has(action.kind) ? "run" : "task");
    handlers[HANDLERS[action.kind]](card);
  };

  // A queued retry is made due, its attempt count kept; a given-up task goes
  // back to "ready" by the same request as "Retry". Neither waits for the card.
  const retryLaunch = (mode: RetryLaunchMode) => {
    if (!issue || busy || deleted) return;
    const taskId = issue.id;
    note(issue, "Retry launch", mode === "queue" ? "queue" : "task");
    if (mode === "ready") {
      handlers.onRetry({ issue_id: taskId });
      return;
    }
    void execute((send) =>
      send(async () => {
        const reply = await retryNow(taskId);
        if (reply.paused) onRetryQueuedWhilePaused(taskId);
      }),
    );
  };

  // The focus stays in the panel. A dialog with no trigger of its own gives it
  // back to nothing: the pressed button takes it again, and when that button
  // vanished or turned unavailable (the action runs, the card changed) the panel
  // itself does.
  const asking = useRef(false);
  asking.current = dialog !== null;
  useEffect(() => {
    const track = (e: FocusEvent) => {
      const el = e.target instanceof Element ? e.target : null;
      if (!el || el.closest("[role='dialog'], [role='alertdialog']")) return;
      focused.current = el.closest("[data-run-actions]") ? el : null;
    };
    // A click outside the panel takes the focus away on purpose, also when it
    // lands on nothing focusable and no "focusin" follows. A click that only
    // dismisses the panel's own question does not.
    const leave = (e: PointerEvent) => {
      if (asking.current || panelRef.current?.contains(e.target as Node)) return;
      focused.current = null;
    };
    document.addEventListener("focusin", track);
    document.addEventListener("pointerdown", leave, true);
    return () => {
      document.removeEventListener("focusin", track);
      document.removeEventListener("pointerdown", leave, true);
    };
  }, [panelRef]);
  useEffect(() => {
    if (!focused.current || dialog) return;
    // After the closing dialog has had its own say.
    const timer = window.setTimeout(() => {
      const now = document.activeElement;
      if (now && now !== document.body && !now.matches(":disabled")) return;
      const button = focused.current;
      if (button instanceof HTMLElement && button.isConnected && !button.matches(":disabled")) {
        button.focus();
      } else {
        panelRef.current?.focus();
      }
    }, 0);
    return () => window.clearTimeout(timer);
  });

  return {
    actions: card ? resolvePanelActions(card, !!issue?.bot) : [],
    press,
    retryLaunch,
    running,
    dialog,
  };
}
