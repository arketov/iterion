import {
  closePipelineTask,
  deletePipelineTask,
  markPipelineTaskReady,
  resetPipelineTask,
  type PipelineBoardCard,
} from "@/api/pipelineBoards";
import { cancelRun, pauseRun } from "@/api/runs";
import { ClampText } from "@/components/ui/ClampText";
import type { Confirmer } from "@/hooks/useConfirm";

import type { ActionRulesCard } from "./cardPredicates";
import { resumePipelineRun, type ActionSender } from "./resumePipelineRun";

/** What the handlers read: the rules' fields, plus what "Close" asks about. */
export type ActionCard = ActionRulesCard &
  Pick<PipelineBoardCard, "reserves_slot" | "blocking">;

/**
 * Runs one card action. The board owns everything around it — busy state,
 * showing a refusal, re-reading — and hands the action the sender each of its
 * requests goes through.
 */
export type ActionExecutor = (
  action: (send: ActionSender) => Promise<unknown>,
) => Promise<unknown>;

export interface CardActions {
  onPause: (card: ActionCard) => void;
  onResume: (card: ActionCard) => void;
  /** Names the task alone, so it serves a task whose card has not loaded. */
  onRetry: (card: Pick<ActionCard, "issue_id">) => void;
  onStop: (card: ActionCard) => void;
  onReset: (card: ActionCard) => void;
  onRetryFromZero: (card: ActionCard) => void;
  onDelete: (card: ActionCard) => void;
  onClose: (card: ActionCard) => void;
}

/**
 * The handlers of every card action, with the texts of their confirmations.
 * One home for both boards: the caller supplies how to ask (`confirm`) and
 * how to run a request (`execute`), and nothing here knows which board it is.
 */
export function useCardActions({
  confirm,
  execute,
}: {
  confirm: Confirmer;
  execute: ActionExecutor;
}): CardActions {
  const request = (fn: () => Promise<unknown>) => execute((send) => send(fn));

  return {
    // Pause / Resume / Retry are reversible — no confirm friction.
    onPause: (card) => void request(() => pauseRun(card.run_id as string)),
    onResume: (card) =>
      void execute((send) =>
        resumePipelineRun(
          card.run_id as string,
          () =>
            confirm({
              title: "Workflow changed since this run started",
              message:
                "Resume from the saved checkpoint using the current workflow source?",
              confirmLabel: "Resume with updated workflow",
            }),
          send,
        ),
      ),
    onRetry: (card) =>
      void request(() => markPipelineTaskReady(card.issue_id as string, true)),
    onStop: async (card) => {
      if (
        !(await confirm({
          title: "Stop this pipeline?",
          message:
            "The run is cancelled at the next safe boundary and lands in Closed as failed, with its partial work preserved.",
          confirmLabel: "Stop",
          confirmVariant: "danger",
        }))
      )
        return;
      await request(() => cancelRun(card.run_id as string));
    },
    onReset: async (card) => {
      if (
        !(await confirm({
          title: "Reset this ticket?",
          message:
            "The current run (and its sub-runs) are cancelled, then the ticket is restaged to Ready and starts over from zero.",
          confirmLabel: "Reset",
          confirmVariant: "danger",
        }))
      )
        return;
      await request(() => resetPipelineTask(card.issue_id as string));
    },
    // Retry from zero DISCARDS a run: say so before doing it, and name the
    // run being dropped. Its checkpoint survives in the run store — only the
    // ticket's pointer to it goes — so the honest wording is "this ticket
    // stops resuming it", not "the run is deleted".
    onRetryFromZero: async (card) => {
      if (
        !(await confirm({
          title: "Retry from zero?",
          message: (
            <div className="space-y-2">
              <p>
                The ticket stops pointing at{" "}
                {card.run_id ? <code>{card.run_id}</code> : "its last run"}, so
                the next launch starts from the beginning instead of resuming
                that checkpoint — whichever process picks the ticket up.
              </p>
              <p>
                The run itself is kept: its history, artifacts and logs stay
                readable in the run console. Use{" "}
                <em>Resume from checkpoint</em> instead to continue it.
              </p>
            </div>
          ),
          confirmLabel: "Retry from zero",
          confirmVariant: "danger",
        }))
      )
        return;
      await request(() =>
        resetPipelineTask(card.issue_id as string, { fresh: true }),
      );
    },
    onDelete: async (card) => {
      if (
        !(await confirm({
          title: "Delete this ticket?",
          message: "This removes it from the board and cannot be undone.",
          confirmLabel: "Delete",
          confirmVariant: "danger",
        }))
      )
        return;
      await request(() => deletePipelineTask(card.issue_id as string));
    },
    onClose: async (card) => {
      // Naming the dependents is the whole point of this dialog. Closing
      // files the ticket as ABANDONED, which deliberately does NOT satisfy
      // anything waiting on it — so an operator who closes a card three
      // others depend on must see that they stay parked, here, before
      // confirming rather than a day later on a board that stopped moving.
      const blocking = card.blocking ?? [];
      if (
        !(await confirm({
          title: "Close this pipeline?",
          message: (
            <div className="space-y-2">
              <p>
                Any run still alive under it is cancelled, and the ticket is
                filed as abandoned.
                {card.reserves_slot
                  ? " The concurrency slot it holds is released."
                  : ""}
              </p>
              {blocking.length > 0 && (
                <div>
                  <p className="font-medium">
                    {blocking.length === 1
                      ? "1 card was waiting on this one. It will stay waiting:"
                      : `${blocking.length} cards were waiting on this one. They will stay waiting:`}
                  </p>
                  <ul className="mt-1 list-disc pl-5">
                    {blocking.slice(0, 5).map((b) => (
                      // The item clips its own outside marker: this list
                      // shows no bullets.
                      <li key={b.id} className="overflow-hidden">
                        <ClampText
                          as="div"
                          focusable={false}
                          text={b.title || b.id}
                        />
                      </li>
                    ))}
                    {blocking.length > 5 && (
                      <li>…and {blocking.length - 5} more</li>
                    )}
                  </ul>
                </div>
              )}
            </div>
          ),
          confirmLabel: "Close",
          confirmVariant: "danger",
        }))
      )
        return;
      await request(() => closePipelineTask(card.issue_id as string));
    },
  };
}
