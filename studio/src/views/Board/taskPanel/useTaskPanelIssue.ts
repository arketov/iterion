import { useCallback, useEffect, useRef, useState } from "react";

import { ApiError } from "@/api/client";
import {
  getIssue,
  getIssueEvents,
  type NativeIssue,
  type NativeIssueEvent,
} from "@/api/native";

import { loadErrorText } from "./writeRefusal";

// The poll period of an open panel (FT-21): one request for the issue and one
// for its events every 5 s while the browser tab is visible. Counted from the end of any refresh — a
// poll, the panel's own write, a board "Refresh" — by the browser timer.
export const TASK_PANEL_POLL_MS = 5000;

export type TaskPanelPhase =
  /** First load in flight (or retrying after an error). */
  | "loading"
  | "ready"
  /** First load failed for a reason other than 404 / 400: "Retry" is offered. */
  | "error"
  /** The issue vanished while the panel was open (or a write answered 404). */
  | "deleted"
  /** First load of an address the board does not know: 404 or an ambiguous
   *  prefix (400). The board closes the panel and says so. */
  | "unavailable";

export type UnavailableReason = "not_found" | "ambiguous";

export interface UseTaskPanelIssueResult {
  /** Last loaded issue (kept in the "deleted" state and while a refresh fails). */
  issue: NativeIssue | null;
  phase: TaskPanelPhase;
  /** "Could not load this issue: <text>" source, in phase "error". */
  loadError: string | null;
  unavailable: UnavailableReason | null;
  /** A refresh failed while data is shown: "Could not refresh — retrying." An
   *  events failure counts once the events have loaded at least once; before
   *  that the Activity tab says it itself (`eventsLoaded` is false). */
  refreshFailing: boolean;
  /** The journal as the last accepted response gave it (response order);
   *  null until the first answer. */
  events: NativeIssueEvent[] | null;
  /** The first answer of the events route has arrived. */
  eventsLoaded: boolean;
  /** The last events request failed (a later success clears it). */
  eventsFailed: boolean;
  /** A write's response (the whole issue) is taken at once. */
  accept: (issue: NativeIssue) => void;
  /** Re-read now; the next poll is one period after it. */
  refreshNow: () => void;
  /** A run action was answered, or not at all: what was asked for before is
   *  dropped, and the issue and its events are read at once. */
  rereadAfterAction: () => void;
  /** The issue is gone (a write answered 404, or it was deleted from this tab). */
  markDeleted: () => void;
  retry: () => void;
}

interface State {
  forId: string;
  issue: NativeIssue | null;
  phase: TaskPanelPhase;
  loadError: string | null;
  unavailable: UnavailableReason | null;
  refreshFailing: boolean;
  events: NativeIssueEvent[] | null;
  eventsFailing: boolean;
}

const fresh = (forId: string): State => ({
  forId,
  issue: null,
  phase: "loading",
  loadError: null,
  unavailable: null,
  refreshFailing: false,
  events: null,
  eventsFailing: false,
});

function tabHidden(): boolean {
  return typeof document !== "undefined" && document.visibilityState === "hidden";
}

// useTaskPanelIssue owns the open panel's copy of ONE issue: the first load,
// the 5 s poll and the order-of-answers rule (task-panel.md, "Порядок ответов
// и гонки"): an answer is taken only when its request STARTED no earlier than
// the last own write's answer and later than the answer already taken; a
// stale one is dropped. Every request carries a sequence number taken when it
// starts, which stands in for "started before / after" without a clock.
//
// `id` is whatever the address spelled (a full id, a bare uuid, a prefix);
// `seed` is the board list's copy of the issue, which only decides what a
// 404 on the first load means: a card the board shows was deleted behind its
// back ("deleted"), an address the board never knew does not exist.
export function useTaskPanelIssue({
  id,
  seed,
}: {
  id: string;
  seed?: NativeIssue | null;
}): UseTaskPanelIssueResult {
  const [state, setState] = useState<State>(() => fresh(id));

  const clock = useRef(0);
  const lastWriteSeq = useRef(0);
  const acceptedSeq = useRef(0);
  const eventsAcceptedSeq = useRef(0);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const idRef = useRef(id);
  const stateRef = useRef(state);
  const seedRef = useRef(seed);
  const scheduleRef = useRef<() => void>(() => {});
  seedRef.current = seed;
  stateRef.current = state;

  const clearTimer = useCallback(() => {
    if (timer.current !== null) {
      clearTimeout(timer.current);
      timer.current = null;
    }
  }, []);

  // fetchEvents reads the whole journal. An answer is taken only when its
  // request started after the one already taken (a late older answer must not
  // roll the journal back); a failure keeps the events already held.
  const fetchEvents = useCallback((forId: string, seq: number) => {
    void getIssueEvents(forId).then(
      (events) => {
        if (idRef.current !== forId || seq <= eventsAcceptedSeq.current) return;
        eventsAcceptedSeq.current = seq;
        setState((s) =>
          s.forId !== forId && s.issue?.id !== forId
            ? s
            : { ...s, events, eventsFailing: false },
        );
      },
      () => {
        if (idRef.current !== forId || seq <= eventsAcceptedSeq.current) return;
        setState((s) =>
          s.forId !== forId && s.issue?.id !== forId ? s : { ...s, eventsFailing: true },
        );
      },
    );
  }, []);

  // run is the one request path: first load, poll and refreshNow all land here.
  // One request for the issue and one for its events — never more per period.
  const run = useCallback((forId: string) => {
    const seq = ++clock.current;
    fetchEvents(forId, seq);
    const stale = () => seq < lastWriteSeq.current || seq <= acceptedSeq.current;
    void getIssue(forId).then(
      (iss) => {
        if (idRef.current !== forId) return;
        if (stale()) {
          scheduleRef.current();
          return;
        }
        acceptedSeq.current = seq;
        setState((s) =>
          s.forId !== forId && s.issue?.id !== forId
            ? s
            : {
                ...s,
                issue: iss,
                phase: "ready",
                loadError: null,
                unavailable: null,
                refreshFailing: false,
              },
        );
        stateRef.current = { ...stateRef.current, issue: iss, phase: "ready" };
        scheduleRef.current();
      },
      (err: unknown) => {
        if (idRef.current !== forId) return;
        if (stale()) {
          scheduleRef.current();
          return;
        }
        acceptedSeq.current = seq;
        const status = err instanceof ApiError ? err.status : 0;
        const hasData = stateRef.current.issue !== null;
        if (status === 404) {
          const known = hasData || !!seedRef.current;
          setState((s) =>
            known
              ? { ...s, phase: "deleted", refreshFailing: false }
              : { ...s, phase: "unavailable", unavailable: "not_found" },
          );
          stateRef.current = {
            ...stateRef.current,
            phase: known ? "deleted" : "unavailable",
          };
          return; // no more polling
        }
        if (!hasData && status === 400) {
          setState((s) => ({ ...s, phase: "unavailable", unavailable: "ambiguous" }));
          stateRef.current = { ...stateRef.current, phase: "unavailable" };
          return;
        }
        if (!hasData) {
          setState((s) => ({ ...s, phase: "error", loadError: loadErrorText(err) }));
          stateRef.current = { ...stateRef.current, phase: "error" };
          return; // "Retry" restarts it
        }
        setState((s) => ({ ...s, refreshFailing: true }));
        scheduleRef.current();
      },
    );
  }, [fetchEvents]);

  // schedule arms the next poll one period from now (never while the tab is
  // hidden, never after the issue was found deleted or failed to load).
  const schedule = useCallback(() => {
    clearTimer();
    if (tabHidden()) return;
    const phase = stateRef.current.phase;
    if (phase === "deleted" || phase === "error" || phase === "unavailable") return;
    timer.current = setTimeout(() => {
      timer.current = null;
      if (tabHidden()) return;
      run(idRef.current);
    }, TASK_PANEL_POLL_MS);
  }, [clearTimer, run]);
  scheduleRef.current = schedule;

  // A new address: forget the old issue and load the new one. The id the
  // address was spelled in full after the first load names the SAME issue —
  // that is not a change.
  useEffect(() => {
    idRef.current = id;
    const cur = stateRef.current;
    if (cur.issue && cur.issue.id === id && cur.forId !== id) {
      setState((s) => ({ ...s, forId: id }));
      stateRef.current = { ...cur, forId: id };
      return;
    }
    if (cur.forId === id && cur.phase !== "loading") return;
    clearTimer();
    lastWriteSeq.current = 0;
    acceptedSeq.current = 0;
    eventsAcceptedSeq.current = 0;
    const next = fresh(id);
    setState(next);
    stateRef.current = next;
    run(id);
  }, [id, run, clearTimer]);

  // The browser tab: hidden stops the poll, visible again refreshes at once.
  useEffect(() => {
    const onVisibility = () => {
      if (tabHidden()) {
        clearTimer();
        return;
      }
      if (stateRef.current.phase === "ready") {
        clearTimer();
        run(idRef.current);
      }
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [run, clearTimer]);

  useEffect(
    () => () => {
      idRef.current = "";
      clearTimer();
    },
    [clearTimer],
  );

  const accept = useCallback(
    (iss: NativeIssue) => {
      const cur = stateRef.current.issue;
      if (!cur || cur.id !== iss.id) return;
      lastWriteSeq.current = ++clock.current;
      stateRef.current = { ...stateRef.current, issue: iss };
      setState((s) => ({ ...s, issue: iss, refreshFailing: false }));
      // The write may have appended events (its own record): read them now.
      fetchEvents(idRef.current, ++clock.current);
      schedule();
    },
    [schedule, fetchEvents],
  );

  const refreshNow = useCallback(() => {
    if (stateRef.current.phase !== "ready") return;
    clearTimer();
    run(idRef.current);
  }, [clearTimer, run]);

  // Unlike refreshNow it also runs while the first load is still in flight (the
  // panel left the issue and came back): that answer is older than the outcome.
  const rereadAfterAction = useCallback(() => {
    const phase = stateRef.current.phase;
    if (phase === "deleted" || phase === "unavailable") return;
    lastWriteSeq.current = ++clock.current;
    eventsAcceptedSeq.current = lastWriteSeq.current;
    clearTimer();
    run(idRef.current);
  }, [clearTimer, run]);

  const markDeleted = useCallback(() => {
    clearTimer();
    stateRef.current = { ...stateRef.current, phase: "deleted" };
    setState((s) => ({ ...s, phase: "deleted", refreshFailing: false }));
  }, [clearTimer]);

  const retry = useCallback(() => {
    stateRef.current = { ...stateRef.current, phase: "loading", loadError: null };
    setState((s) => ({ ...s, phase: "loading", loadError: null }));
    run(idRef.current);
  }, [run]);

  // The state of an older address never shows under a newer one.
  const view =
    state.forId === id || (state.issue !== null && state.issue.id === id)
      ? state
      : fresh(id);
  return {
    issue: view.issue,
    phase: view.phase,
    loadError: view.loadError,
    unavailable: view.unavailable,
    refreshFailing: view.refreshFailing || (view.eventsFailing && view.events !== null),
    events: view.events,
    eventsLoaded: view.events !== null,
    eventsFailed: view.eventsFailing,
    accept,
    refreshNow,
    rereadAfterAction,
    markDeleted,
    retry,
  };
}
