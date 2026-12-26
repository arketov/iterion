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
  /** Re-read now; an answer asked for before this call is dropped. */
  refreshCard: () => void;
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

  const refreshCard = useCallback(() => {
    if (!active) return;
    const filter = { queryKey: ["board-task-card", issueId], exact: true };
    void queryClient
      .cancelQueries(filter)
      .then(() => queryClient.refetchQueries(filter));
  }, [active, issueId, queryClient]);

  return {
    card: data?.card ?? null,
    cardRunId: data ? data.current_run_id : null,
    refreshCard,
  };
}
