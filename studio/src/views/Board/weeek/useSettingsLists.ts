// The lists of the settings form (spec/screens.md, "Источники данных"):
// projects (R3), column names of a project (R5), workspace members (R11),
// workspace tags (R12), and the native board's states and labels (existing
// reads of the board).
//
// Rules this hook keeps:
//   - Every WEEEK read starts with an operator action: nothing here reads by
//     itself; the caller calls `load…`.
//   - The lists are never cached between entries into the form: `reset` drops
//     them and the next entry reads again.
//   - A failure stays with ITS list (the others keep working) and is never
//     retried automatically: "Retry" is the operator's call.
//   - An answer that arrives after the list was reset, reloaded for another
//     project, or after the team changed, is dropped.
//   - The labels only feed suggestions: a failed read leaves the field without
//     them and says nothing.
//   - The native board is only READ: nothing here writes to it.

import { useCallback, useEffect, useRef, useState } from "react";

import { getBoard, listLabels, type NativeState } from "@/api/native";
import {
  classifyWeeekFailure,
  listWeeekColumns,
  listWeeekMembers,
  listWeeekProjects,
  listWeeekTags,
  type WeeekColumn,
  type WeeekFailure,
  type WeeekMember,
  type WeeekProject,
  type WeeekTag,
  type WeeekUnreadBoard,
} from "@/api/weeek";

export type ListStatus = "idle" | "loading" | "ok" | "error";

export interface ListState<T> {
  status: ListStatus;
  items: T[];
  failure: WeeekFailure | null;
}

export interface ColumnsState extends ListState<WeeekColumn> {
  /** The project the names belong to. */
  forId: number | null;
  /** False when some board was not read; those boards are named. */
  complete: boolean;
  unread: WeeekUnreadBoard[];
}

function idle<T>(): ListState<T> {
  return { status: "idle", items: [], failure: null };
}

function idleColumns(): ColumnsState {
  return { ...idle<WeeekColumn>(), forId: null, complete: true, unread: [] };
}

export interface SettingsLists {
  projects: ListState<WeeekProject>;
  columns: ColumnsState;
  members: ListState<WeeekMember>;
  tags: ListState<WeeekTag>;
  states: ListState<NativeState>;
  labels: string[];
  loadProjects: () => void;
  loadColumns: (projectId: number) => void;
  loadMembers: () => void;
  loadTags: () => void;
  loadStates: () => void;
  loadLabels: () => void;
  /** Drops the column names of a project no longer chosen. */
  clearColumns: () => void;
  /** Drops every list (leaving the form, changing the team). */
  reset: () => void;
}

type ListName = "projects" | "columns" | "members" | "tags" | "states" | "labels";

export function useSettingsLists(teamKey: string | null): SettingsLists {
  const [projects, setProjects] = useState<ListState<WeeekProject>>(() => idle());
  const [columns, setColumns] = useState<ColumnsState>(idleColumns);
  const [members, setMembers] = useState<ListState<WeeekMember>>(() => idle());
  const [tags, setTags] = useState<ListState<WeeekTag>>(() => idle());
  const [states, setStates] = useState<ListState<NativeState>>(() => idle());
  const [labels, setLabels] = useState<string[]>([]);

  // One counter per list; an answer counts only if no later call started.
  const seq = useRef<Record<ListName, number>>({
    projects: 0,
    columns: 0,
    members: 0,
    tags: 0,
    states: 0,
    labels: 0,
  });
  const keyRef = useRef(teamKey);
  keyRef.current = teamKey;

  const reset = useCallback(() => {
    const s = seq.current;
    for (const name of Object.keys(s) as ListName[]) s[name]++;
    setProjects(idle<WeeekProject>());
    setColumns(idleColumns());
    setMembers(idle<WeeekMember>());
    setTags(idle<WeeekTag>());
    setStates(idle<NativeState>());
    setLabels([]);
  }, []);

  // The reading of another team is never shown for this one.
  useEffect(() => {
    reset();
  }, [teamKey, reset]);

  /** Runs one read; only the latest one of its list is applied. */
  const run = useCallback(
    <R,>(name: ListName, read: () => Promise<R>, ok: (value: R) => void, fail: (failure: WeeekFailure) => void) => {
      const mine = ++seq.current[name];
      // A read that throws at once is a failed read too.
      Promise.resolve()
        .then(read)
        .then(
          (value) => {
            if (seq.current[name] === mine) ok(value);
          },
          (e: unknown) => {
            if (seq.current[name] === mine) fail(classifyWeeekFailure(e));
          },
        );
    },
    [],
  );

  const runList = useCallback(
    <T,>(name: ListName, set: (s: ListState<T>) => void, read: (team: string) => Promise<T[]>) => {
      const team = keyRef.current;
      if (!team) return;
      set({ status: "loading", items: [], failure: null });
      run<T[]>(
        name,
        () => read(team),
        (items) => set({ status: "ok", items: items ?? [], failure: null }),
        (failure) => set({ status: "error", items: [], failure }),
      );
    },
    [run],
  );

  const loadProjects = useCallback(
    () => runList<WeeekProject>("projects", setProjects, (team) => listWeeekProjects(team)),
    [runList],
  );
  const loadMembers = useCallback(
    () => runList<WeeekMember>("members", setMembers, (team) => listWeeekMembers(team)),
    [runList],
  );
  const loadTags = useCallback(
    () => runList<WeeekTag>("tags", setTags, (team) => listWeeekTags(team)),
    [runList],
  );
  const loadStates = useCallback(
    () => runList<NativeState>("states", setStates, async () => (await getBoard()).states ?? []),
    [runList],
  );

  const loadColumns = useCallback(
    (projectId: number) => {
      const team = keyRef.current;
      if (!team) return;
      setColumns({ ...idleColumns(), status: "loading", forId: projectId });
      run(
        "columns",
        () => listWeeekColumns(team, projectId),
        (res) =>
          setColumns({
            status: "ok",
            items: res.columns,
            failure: null,
            forId: projectId,
            complete: res.complete,
            unread: res.unread_boards ?? [],
          }),
        (failure) => setColumns({ ...idleColumns(), status: "error", failure, forId: projectId }),
      );
    },
    [run],
  );

  const loadLabels = useCallback(() => {
    if (!keyRef.current) return;
    run(
      "labels",
      () => listLabels(),
      (usage) => setLabels((usage ?? []).map((u) => u.label)),
      () => setLabels([]),
    );
  }, [run]);

  const clearColumns = useCallback(() => {
    seq.current.columns++;
    setColumns(idleColumns());
  }, []);

  return {
    projects,
    columns,
    members,
    tags,
    states,
    labels,
    loadProjects,
    loadColumns,
    loadMembers,
    loadTags,
    loadStates,
    loadLabels,
    clearColumns,
    reset,
  };
}
