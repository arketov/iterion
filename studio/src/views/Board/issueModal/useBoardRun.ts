import { useQuery } from "@tanstack/react-query";

import { is404 } from "@/api/client";
import { getRun } from "@/api/runs";

// BOARD_RUN_POLL_MS is the run-status poll period: one request per run per
// period while a record is shown (the panel's period, FT-21).
export const BOARD_RUN_POLL_MS = 5000;

// useBoardRun reads one run's record — the ONE status mechanism of the panel
// (task-panel.md, "Статусы запусков"): every reader of a run's status — the
// waiting-for-input strip, the "Last run result" block, the run entry and its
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
export function useBoardRun(runID: string) {
  return useQuery({
    queryKey: ["board-last-run", runID],
    queryFn: ({ signal }) => getRun(runID, { signal }),
    // A run that does not exist will not appear by asking again.
    enabled: runID !== "",
    retry: (count, err) => !is404(err) && count < 2,
    refetchInterval: (q) =>
      q.state.data?.run?.status === "finished" ? false : BOARD_RUN_POLL_MS,
    refetchOnWindowFocus: (q) => q.state.data?.run?.status !== "finished",
  });
}
