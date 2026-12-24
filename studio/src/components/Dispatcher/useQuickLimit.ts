// What the quick-limit controls share: the reads of the dispatcher they stand
// on, the write of one limit, and the refresh after a save of the Settings form.
//
// The saved config and the slots live under two react-query keys. The
// dispatcher bar alone polls them (useQuickLimitPolling); the controls read the
// same entries without an interval, so a board of many columns asks the server
// no more often than the bar by itself.

import { useEffect, useState } from "react";
import {
  useIsMutating,
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";

import * as dispatcher from "@/api/dispatcher";
import { SAVE_CONFIG_FIRST } from "@/lib/copy";
import { errorMessage } from "@/lib/errorHints";

import type { LimitControlProps } from "./LimitControl";
import { effectiveLimit, usedSlots, withLimit, type LimitTarget } from "./quickLimits";

const CONFIG_KEY = ["dispatcher-config"];
const SNAPSHOT_KEY = ["dispatcher-snapshot"];

/** What every subscriber of the two keys must agree on. */
const SHARED_READ = {
  // The data does not outlive the page: another project may be open next time.
  gcTime: 0,
  // Merging two answers would drop a `__proto__` key from a limit or slot map.
  structuralSharing: false,
  // The server is local: a browser that believes itself offline still reaches it.
  networkMode: "always",
} as const;

/** What a control asks of a query on its mount: nothing, not even the retry of
 *  a failed first read — the retry would take the failure off the screen while
 *  it runs, and the bar's next poll makes it anyway. */
const AS_READ = { refetchOnMount: false, retryOnMount: false } as const;

/** How one subscriber reads: the bar polls, a control takes what is there. */
function cadence(pollIntervalMs: number | undefined) {
  return pollIntervalMs === undefined
    ? AS_READ
    : { refetchInterval: pollIntervalMs, refetchIntervalInBackground: true };
}

function useConfigQuery(pollIntervalMs?: number) {
  return useQuery({
    queryKey: CONFIG_KEY,
    queryFn: () => dispatcher.getConfig(),
    ...SHARED_READ,
    ...cadence(pollIntervalMs),
  });
}

function useSnapshotQuery(live: boolean, pollIntervalMs?: number) {
  return useQuery({
    queryKey: SNAPSHOT_KEY,
    queryFn: () => dispatcher.getState(),
    enabled: live,
    ...SHARED_READ,
    ...cadence(pollIntervalMs),
  });
}

/** Whether there are slots to count: only a running or paused dispatcher has any. */
function isLive(status: dispatcher.ManagerStatus | undefined) {
  return status?.state === "running" || status?.state === "paused";
}

/** The saved config, for a control that does not poll; undefined until read. */
export function useSavedConfig() {
  return useConfigQuery().data;
}

/** The dispatcher bar's share: it polls what the controls on its page show. */
export function useQuickLimitPolling(
  status: dispatcher.ManagerStatus | undefined,
  pollIntervalMs: number,
) {
  const queryClient = useQueryClient();
  const live = isLive(status);
  useConfigQuery(pollIntervalMs);
  useSnapshotQuery(live, pollIntervalMs);
  // Slots counted before the dispatcher stopped say nothing about its next run.
  useEffect(() => {
    if (!live) queryClient.removeQueries({ queryKey: SNAPSHOT_KEY });
  }, [live, queryClient]);
}

/** The failure of a read that has never succeeded. A new attempt clears the
 *  query's own error, so the text is kept here until one of them succeeds. */
function useFirstReadFailure(query: { data: unknown; error: Error | null }): string | null {
  const [failure, setFailure] = useState<string | null>(null);
  const next =
    query.data !== undefined ? null : query.error ? errorMessage(query.error) : failure;
  if (next !== failure) setFailure(next);
  return next;
}

/** Everything a LimitControl is told about one limit, and its write. */
export function useQuickLimit(target: LimitTarget) {
  const queryClient = useQueryClient();
  const status = useQuery({
    queryKey: ["dispatcher-status"],
    queryFn: () => dispatcher.getStatus(),
    ...AS_READ,
  });
  const live = isLive(status.data);
  const config = useConfigQuery();
  const snapshot = useSnapshotQuery(live);

  const configFailure = useFirstReadFailure(config);
  const statusFailure = useFirstReadFailure(status);
  const failure = configFailure ?? statusFailure;
  const cfg = config.data;
  const unavailable: LimitControlProps["unavailable"] =
    cfg === null
      ? "no-config"
      : failure !== null
        ? "read-failed"
        : cfg === undefined || status.data === undefined
          ? "loading"
          : null;
  // Short of a first read, what there is to say is that a later poll of the
  // config failed, and the value shown is the last one read.
  const stale = cfg !== undefined && config.error ? errorMessage(config.error) : null;
  const showUsed = live && !!cfg;

  // All writes of limits in this tab run one after another, so that each reads
  // the config the one before it saved.
  const mutationKey = ["dispatcher-limit", target.kind === "column" ? target.name : null];
  const write = useMutation({
    mutationKey,
    scope: { id: "dispatcher-limits" },
    networkMode: "always",
    retry: false,
    mutationFn: async (next: number | null) => {
      // Read past the cache: an answer asked for before someone else's save
      // would write that save back.
      const read = await dispatcher.getConfig();
      if (read === null) throw new Error(SAVE_CONFIG_FIRST);
      if (effectiveLimit(read, target) === next) return read;
      return dispatcher.saveConfig(withLimit(read, target, next));
    },
    // Here, not at the call site: the control may be gone before the answer.
    onSuccess: async (saved) => {
      await queryClient.cancelQueries({ queryKey: CONFIG_KEY });
      // Once both pages with the bar are left there is no entry to bring up to
      // date, and none is made for the next page to find.
      if (queryClient.getQueryState(CONFIG_KEY)) queryClient.setQueryData(CONFIG_KEY, saved);
    },
  });
  // By target, not by this instance: a control that left the screen and came
  // back during its write must not confirm a second one.
  const saving = useIsMutating({ mutationKey, exact: true }) > 0;
  const [saveError, setSaveError] = useState<string | null>(null);

  const onApply = async (next: number | null) => {
    // `saving` reaches the popover a tick after the first confirmation.
    if (queryClient.isMutating({ mutationKey, exact: true })) {
      throw new Error("this limit is already being saved");
    }
    setSaveError(null);
    try {
      await write.mutateAsync(next);
    } catch (e) {
      setSaveError(errorMessage(e));
      throw e;
    }
  };

  return {
    value: cfg ? effectiveLimit(cfg, target) : undefined,
    showUsed,
    used: showUsed && snapshot.data ? usedSlots(snapshot.data, target) : null,
    unavailable,
    readError: unavailable === "read-failed" ? failure : stale,
    saving,
    saveError,
    onApply,
    onClose: () => setSaveError(null),
  };
}

/**
 * For the `onSaved` of the Settings form: the controls take the new config at
 * once rather than on the next poll. The read in flight is dropped first — it
 * may have been answered from before the save.
 */
export async function refreshDispatcherConfig(queryClient: QueryClient) {
  await queryClient.cancelQueries({ queryKey: CONFIG_KEY });
  await queryClient.invalidateQueries({ queryKey: CONFIG_KEY });
}
