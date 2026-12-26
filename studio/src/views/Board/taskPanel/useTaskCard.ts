import { useCallback } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";

import { getPipelineTaskCard, type PipelineTaskCard } from "@/api/pipelineBoards";

import { TASK_PANEL_POLL_MS } from "./useTaskPanelIssue";

export interface UseTaskCardResult {
  /** The card of the last accepted answer; null until the first one. */
  card: PipelineTaskCard | null;
  /** `current_run_id` of that answer: "" says the task has no current run,
   *  null that no answer has arrived. */
  cardRunId: string | null;
  /** Re-read now; an answer asked for before this call is dropped. Resolves
   *  once the card has answered or refused since, or nobody reads it any more. */
  refreshCard: () => Promise<void>;
}

// useTaskCard polls the open task's card (GET /api/v1/pipeline-board/tasks/{id}).
// The query is keyed by the task, so an answer about another task never
// applies. The poll stops while the browser tab is hidden (react-query pauses
// an interval in the background), with the panel (the query is unmounted) and
// once the task is deleted (`stopped`); the last accepted answer stays. A
// request that fails keeps that answer too: the card was not received, which
// says nothing about the task.
export function useTaskCard(
  issueId: string,
  { stopped }: { stopped: boolean },
): UseTaskCardResult {
  const queryClient = useQueryClient();
  const active = issueId !== "" && !stopped;
  const { data } = useQuery({
    queryKey: ["board-task-card", issueId],
    queryFn: ({ signal }) => getPipelineTaskCard(issueId, { signal }),
    enabled: active,
    // The next period asks again.
    retry: false,
    // Nothing is kept once the task is no longer open.
    gcTime: 0,
    refetchInterval: TASK_PANEL_POLL_MS,
    refetchOnMount: "always",
    refetchOnWindowFocus: "always",
  });

  const refreshCard = useCallback(async () => {
    if (!active) return;
    const filter = { queryKey: ["board-task-card", issueId], exact: true };
    await queryClient.cancelQueries(filter);
    const cache = queryClient.getQueryCache();
    const query = cache.find(filter);
    if (!query) return;
    // Counted rather than awaited on the request: a later refresh replaces this
    // one, and then it is that one's answer that counts.
    const reads = () => query.state.dataUpdateCount + query.state.errorUpdateCount;
    const before = reads();
    await new Promise<void>((resolve) => {
      const done = () => {
        unsubscribe();
        resolve();
      };
      const unsubscribe = cache.subscribe((event) => {
        if (event.query !== query) return;
        if (reads() > before || query.getObserversCount() === 0) done();
      });
      void queryClient.refetchQueries(filter).then(() => {
        // Nothing was asked: the poll has stopped, or the browser is offline.
        if (query.isDisabled() || query.state.fetchStatus === "paused") done();
      });
    });
  }, [active, issueId, queryClient]);

  return {
    card: data?.card ?? null,
    cardRunId: data ? data.current_run_id : null,
    refreshCard,
  };
}
