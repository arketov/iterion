import { useQuery, type QueryClient } from "@tanstack/react-query";

import { is404 } from "@/api/client";
import { getRun } from "@/api/runs";

// BOARD_RUN_POLL_MS is the run-status poll period: one request per run per
// period while a record is shown (the panel's period, FT-21).
export const BOARD_RUN_POLL_MS = 5000;

// A record that will not change by asking again: `finished`, or a run the
// store does not know (404 — no retries).
function settled(state: { data?: { run?: { status?: string } }; error: unknown }): boolean {
  return state.data?.run?.status === "finished" || is404(state.error);
}

const boardRunKey = (runID: string) => ["board-last-run", runID];

// rereadBoardRun reads one run's record again at once, dropping an answer asked
// for before this call.
export function rereadBoardRun(queryClient: QueryClient, runID: string): void {
  const filter = { queryKey: boardRunKey(runID), exact: true };
  void queryClient.cancelQueries(filter).then(() => queryClient.refetchQueries(filter));
}

// useBoardRun reads one run's record — the ONE status mechanism of the panel
// (task-panel.md, "Статусы запусков"): every reader of a run's status — the
// waiting-for-input strip, the "Current run" block, the run entry and its
// answer form — shares this query key, so one request per run feeds them all.
//
// The rule: `finished` is the only status polled once per opening (a finished
// run never comes back: resume takes pauses, failed_resumable, cancelled and
// queued; rewind takes the others; a fork leaves the record cancelled). EVERY
// other status — running, queued, paused_waiting_human, paused_operator,
// failed, failed_resumable, cancelled — and an unknown one (the first request
// has not answered, or failed) is polled each period, so a resume, rewind,
// fork or pause done outside the panel (run console, `iterion resume`,
// another operator) shows up within the period. A hidden browser tab stops
// the polling (react-query pauses an interval in the background) and coming
// back refreshes at once — except a finished run, which stays as read.
//
// `stopped` is the "deleted" state of the panel: nothing is polled any more
// (a record already read stays as it is).
export function useBoardRun(runID: string, opts: { stopped?: boolean } = {}) {
  const stopped = opts.stopped === true;
  return useQuery({
    queryKey: boardRunKey(runID),
    queryFn: ({ signal }) => getRun(runID, { signal }),
    // A run that does not exist will not appear by asking again.
    enabled: runID !== "",
    retry: (count, err) => !is404(err) && count < 2,
    refetchInterval: (q) => (stopped || settled(q.state) ? false : BOARD_RUN_POLL_MS),
    // Showing a record again (the Activity tab is mounted anew each time it is
    // selected) reads it at once — except a finished one, which is read once.
    refetchOnMount: (q) => !stopped && !settled(q.state),
    refetchOnWindowFocus: (q) => !stopped && !settled(q.state),
  });
}
