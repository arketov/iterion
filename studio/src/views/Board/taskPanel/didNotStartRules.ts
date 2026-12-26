import type { LaunchFailure, LaunchRefusal, NativeIssue } from "@/api/native";

import { usableTime } from "./activityFeed";

// What the "Did not start" block shows and where "Retry launch" leads
// (docs/features/board-panel-run-actions/screens/did-not-start.md).

/** Identical hook refusals (same hook, exit code and error) as one row. */
export interface HookRow {
  kind: "hooks";
  /** Names the group across refreshes: an opened log stays opened. */
  key: string;
  attempts: number;
  /** The record that stands latest in the list: everything but the count. */
  last: LaunchFailure;
  time: string | null;
}

/** The refusal of the run service: at most one per task. */
export interface RefusalRow {
  kind: "refusal";
  key: string;
  attempts: number;
  refusal: LaunchRefusal;
  time: string | null;
}

export type LaunchRow = HookRow | RefusalRow;

// launchRows are the block's rows, newest first. A row without a time stands
// last; at equal times the service refusal leads, then the group whose last
// record stands later in the list.
export function launchRows(
  issue: Pick<NativeIssue, "launch_failures" | "launch_refusal">,
): LaunchRow[] {
  const groups = new Map<string, { attempts: number; last: LaunchFailure; at: number }>();
  (issue.launch_failures ?? []).forEach((failure, at) => {
    // An absent exit code equals only an absent one, never 0.
    const key = JSON.stringify([failure.hook ?? "", failure.exit_code ?? null, failure.error]);
    groups.set(key, { attempts: (groups.get(key)?.attempts ?? 0) + 1, last: failure, at });
  });

  const placed: { row: LaunchRow; at: number }[] = [...groups].map(([key, g]) => ({
    row: {
      kind: "hooks",
      key,
      attempts: g.attempts,
      last: g.last,
      time: usableTime(g.last.at),
    },
    at: g.at,
  }));
  const refusal = issue.launch_refusal;
  if (refusal) {
    placed.push({
      row: {
        kind: "refusal",
        key: "refusal",
        attempts: refusal.attempts,
        refusal,
        time: usableTime(refusal.last_at),
      },
      at: Number.MAX_SAFE_INTEGER,
    });
  }
  const when = (row: LaunchRow) => (row.time ? Date.parse(row.time) : Number.MIN_SAFE_INTEGER);
  return placed.sort((a, b) => when(b.row) - when(a.row) || b.at - a.at).map((p) => p.row);
}

export function attemptsText(n: number): string {
  return n === 1 ? "1 attempt" : `${n} attempts`;
}

const nonBlankLines = (text: string | undefined): string[] =>
  (text ?? "").split(/\r?\n/).filter((line) => line.trim() !== "");

// The lines of a hook row shown without opening the log: the end of stderr,
// else the start of the error.
export function hookRowLines(failure: Pick<LaunchFailure, "stderr" | "error">): string[] {
  const output = nonBlankLines(failure.stderr);
  return output.length > 0 ? output.slice(-3) : nonBlankLines(failure.error).slice(0, 3);
}

export function refusalRowLines(reason: string | undefined): string[] {
  return nonBlankLines(reason).slice(0, 3);
}

// nextAttemptAt is when the cloud board dispatcher launches again by itself,
// null when it will not: the card left "ready", names no bot, the time is past
// or unset, or the dispatcher gave up.
export function nextAttemptAt(
  issue: Pick<NativeIssue, "state" | "bot" | "launch_refusal">,
  gaveUp: boolean,
  now: number,
): string | null {
  if (gaveUp || issue.state !== "ready" || !issue.bot) return null;
  const at = usableTime(issue.launch_refusal?.not_before);
  return at && Date.parse(at) > now ? at : null;
}

/** "queue": retry the queued entry now; "ready": move the given-up task back. */
export type RetryLaunchMode = "queue" | "ready";

// Read top down, the first match wins; every other state has no "Retry launch".
export function retryLaunchMode(queued: boolean, gaveUp: boolean): RetryLaunchMode | null {
  if (queued) return "queue";
  return gaveUp ? "ready" : null;
}
