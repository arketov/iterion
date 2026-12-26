import { resumeRun } from "@/api/runs";
import { isForceResumeRequiredError } from "@/api/runs/lifecycle";

/** Sends one request of a card action — the unit a board may queue. */
export type ActionSender = (request: () => Promise<unknown>) => Promise<unknown>;

// Operator-paused runs normally resume against the source they started with.
// If that source has changed, make the potentially surprising force-resume an
// explicit second step instead of leaving the board at an opaque HTTP 400.
// Only the two requests go through `send`: the wait for the operator sits
// between them, so a queue of requests is never held by an open dialog.
export async function resumePipelineRun(
  runId: string,
  confirmUpdatedWorkflow: () => Promise<boolean>,
  send: ActionSender = (request) => request(),
): Promise<void> {
  try {
    await send(() => resumeRun(runId, {}));
  } catch (error) {
    if (!isForceResumeRequiredError(error)) throw error;
    if (!(await confirmUpdatedWorkflow())) return;
    await send(() => resumeRun(runId, { force: true }));
  }
}
