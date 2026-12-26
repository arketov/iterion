import type { NativeIssue } from "@/api/native";
import type { RunCheckpoint, RunHeader } from "@/api/runs";
import { formatCost, formatMs } from "@/lib/format";

// The rules of the panel's current run
// (docs/features/board-panel-run-actions/screens/current-run.md). Pure.

// The statuses of a run that is over, as far as the task's outcome fields go.
const TERMINAL = new Set(["finished", "failed", "failed_resumable", "cancelled"]);

// currentRunIdOf names the run every reader of the panel shows: the card
// route's `current_run_id`, else the pointer — while that route has not
// answered, and when it answers "" for a task that still has one. The run
// history is never a source. "" means there is no current run.
export function currentRunIdOf(
  issue: Pick<NativeIssue, "last_run_id">,
  cardRunId: string | null,
): string {
  return cardRunId || issue.last_run_id || "";
}

export interface CurrentRunOutcome {
  status: string;
  failureCode?: string;
  error?: string;
}

// currentRunOutcome takes status, code and error from ONE source. The task's
// `last_run_*` fields describe the pointer's run only, and give way to the
// record once it shows that run is not over. Null when there is nothing to
// show: no current run, or no loaded record and no field that describes it.
export function currentRunOutcome(
  issue: NativeIssue,
  runId: string,
  run: Pick<RunHeader, "status" | "failure_code" | "error"> | null,
): CurrentRunOutcome | null {
  if (!runId) return null;
  const own = runId === issue.last_run_id ? issue.last_run_status?.trim() : "";
  if (own && (!run || TERMINAL.has(run.status))) {
    return {
      status: own,
      failureCode: issue.last_run_error_code,
      error: issue.last_run_error,
    };
  }
  if (!run) return null;
  return { status: run.status, failureCode: run.failure_code, error: run.error };
}

// runDurationText is the run's time without pauses. The record's base may not
// hold the window that is open right now, so a running run also counts from
// `current_run_start` to `now` and the larger of the two wins.
export function runDurationText(
  run: Pick<RunHeader, "status" | "active_duration_ms" | "current_run_start">,
  now: number,
): string {
  let ms = run.active_duration_ms || 0;
  if (run.status === "running" && run.current_run_start) {
    const start = Date.parse(run.current_run_start);
    if (!Number.isNaN(start)) ms = Math.max(ms, now - start);
  }
  return ms > 0 ? formatMs(ms) : "—";
}

// runCostText is what this one run has spent. A zero in the record is not told
// apart from an absent value, so "$0" is never shown.
export function runCostText(checkpoint: RunCheckpoint | undefined): string {
  const usd = [checkpoint?.budget_cost_usd, checkpoint?.cost_usd_total].find(
    (v): v is number => typeof v === "number" && v > 0,
  );
  if (usd === undefined) return "—";
  return usd < 0.0001 ? "<$0.0001" : formatCost(usd);
}
