import { useEffect, useRef, type MutableRefObject, type ReactNode, type RefObject } from "react";
import { useQueryClient } from "@tanstack/react-query";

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

import { describeWriteRefusal } from "./writeRefusal";

// Which handler of the shared hook each button of the panel runs.
const HANDLERS: Record<PanelActionKind, keyof CardActions> = {
  pause: "onPause",
  resume: "onResume",
  retry: "onRetry",
  retry_fresh: "onRetryFromZero",
  reset: "onReset",
  close: "onClose",
};

// The actions whose route names a run; the others name the task.
const RUN_ROUTE: ReadonlySet<PanelActionKind> = new Set(["pause", "resume"]);

const NOT_SENT = Symbol("an earlier change could not be saved");

/** One press of an action button: what it was pressed on. */
interface Press {
  kind: PanelActionKind;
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
// at a time, the re-reads after an outcome and where a refusal is said. An
// action belongs to the issue its button was pressed on, wherever the panel is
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
}): {
  actions: PanelAction[];
  press: (action: PanelAction) => void;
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
        : describeWriteRefusal(error, { action: RUN_ROUTE.has(press.kind) ? "run" : "task" })
            .message;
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

  const press = (action: PanelAction) => {
    if (!issue || !card || busy) return;
    pressed.current = {
      kind: action.kind,
      label: action.label,
      taskId: issue.id,
      title: issue.title,
      runId: card.run_id ?? "",
      earlier: pendingWrites(issue.id),
    };
    handlers[HANDLERS[action.kind]](card);
  };

  // The focus stays in the panel. A dialog with no trigger of its own gives it
  // back to nothing: the pressed button takes it again, and when that button
  // vanished or turned unavailable (the action runs, the card changed) the panel
  // itself does.
  const asking = useRef(false);
  asking.current = dialog !== null;
  useEffect(() => {
    const note = (e: FocusEvent) => {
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
    document.addEventListener("focusin", note);
    document.addEventListener("pointerdown", leave, true);
    return () => {
      document.removeEventListener("focusin", note);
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
    running,
    dialog,
  };
}
