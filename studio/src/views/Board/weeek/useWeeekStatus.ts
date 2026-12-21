import { useEffect, useSyncExternalStore } from "react";

import { useAuth } from "@/auth/AuthContext";
import { useCanManageTeam } from "@/hooks/useCanManageTeam";
import { useServerInfoStore } from "@/store/serverInfo";
import { weeekStatus, type StatusSnapshot, type WeeekStatusStore } from "./statusStore";

/** The local binding key: a local server has no teams ("local" is the key). */
export const LOCAL_KEY = "local";

/**
 * Subscribes to the shared reading of the binding state and keeps it bound to
 * `key`. `poll: true` (the page) also keeps it fresh; the board's chip, the
 * card badges and the card section pass `poll: false` and only read once.
 */
export function useWeeekStatus(
  key: string | null,
  options: { poll: boolean; store?: WeeekStatusStore } = { poll: false },
): StatusSnapshot {
  const store = options.store ?? weeekStatus;
  const poll = options.poll;
  const snap = useSyncExternalStore(store.subscribe, store.getSnapshot, store.getSnapshot);

  useEffect(() => {
    store.attach(key);
  }, [store, key]);

  useEffect(() => {
    if (!poll) return;
    store.setPolling(true);
    const onVisibility = () => store.visibilityChanged();
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      store.setPolling(false);
    };
  }, [store, poll]);

  return snap;
}

export interface WeeekAccess {
  /** The server's mode is known (the page cannot decide before that). */
  known: boolean;
  cloud: boolean;
  /** The binding key: the active team, "local" locally, null without either. */
  key: string | null;
  teamName: string | null;
  /** May the operator change the binding (the server decides; this only shows or hides). */
  canManage: boolean;
}

/** The key and rights of the screen, from the same data other team pages use. */
export function useWeeekAccess(): WeeekAccess {
  const info = useServerInfoStore((s) => s.info);
  const { activeTeam, activeTeamID } = useAuth();
  const manages = useCanManageTeam(activeTeamID || "");
  if (!info) {
    return { known: false, cloud: false, key: null, teamName: null, canManage: false };
  }
  if (info.mode !== "cloud") {
    return { known: true, cloud: false, key: LOCAL_KEY, teamName: null, canManage: true };
  }
  return {
    known: true,
    cloud: true,
    key: activeTeamID || null,
    teamName: activeTeam?.team_name ?? null,
    canManage: manages,
  };
}
