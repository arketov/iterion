// The lists of the settings form (spec/screens.md, "Источники данных и порядок
// обращений"): projects (R3), boards of a project (R4), columns of a board
// (R5) and the states of the native board (the existing read of the board).
//
// Rules this hook keeps:
//   - Every WEEEK read starts with an operator action: nothing here reads by
//     itself; the caller calls `loadProjects` / `loadBoards` / `loadColumns`.
//   - The lists are never cached between entries into the form: `reset` drops
//     them and the next entry reads again.
//   - A failure stays with ITS list (the others keep working) and is never
//     retried automatically: "Retry" is the operator's call.
//   - An answer that arrives after the list was reset, reloaded for another
//     project or board, or after the team changed, is dropped.
//   - The native board is only READ: nothing here writes to it.

import { useCallback, useEffect, useRef, useState } from "react";

import { getBoard, type NativeState } from "@/api/native";
import {
  classifyWeeekFailure,
  listWeeekBoards,
  listWeeekColumns,
  listWeeekProjects,
  type WeeekBoard,
  type WeeekColumn,
  type WeeekFailure,
  type WeeekProject,
} from "@/api/weeek";

export type ListStatus = "idle" | "loading" | "ok" | "error";

export interface ListState<T> {
  status: ListStatus;
  items: T[];
  failure: WeeekFailure | null;
  /** The project (boards) or board (columns) the items belong to. */
  forId: number | null;
}

function idle<T>(): ListState<T> {
  return { status: "idle", items: [], failure: null, forId: null };
}

export interface SettingsLists {
  projects: ListState<WeeekProject>;
  boards: ListState<WeeekBoard>;
  columns: ListState<WeeekColumn>;
  states: ListState<NativeState>;
  loadProjects: () => void;
  loadBoards: (projectId: number) => void;
  loadColumns: (boardId: number) => void;
  loadStates: () => void;
  /** Drops the boards and columns of a project/board no longer chosen. */
  clearBoards: () => void;
  clearColumns: () => void;
  /** Drops every list (leaving the form, changing the team). */
  reset: () => void;
}

export function useSettingsLists(teamKey: string | null): SettingsLists {
  const [projects, setProjects] = useState<ListState<WeeekProject>>(() => idle());
  const [boards, setBoards] = useState<ListState<WeeekBoard>>(() => idle());
  const [columns, setColumns] = useState<ListState<WeeekColumn>>(() => idle());
  const [states, setStates] = useState<ListState<NativeState>>(() => idle());

  // One counter per list; an answer counts only if no later call started.
  const seq = useRef({ projects: 0, boards: 0, columns: 0, states: 0 });
  const keyRef = useRef(teamKey);
  keyRef.current = teamKey;

  const reset = useCallback(() => {
    const s = seq.current;
    s.projects++;
    s.boards++;
    s.columns++;
    s.states++;
    setProjects(idle<WeeekProject>());
    setBoards(idle<WeeekBoard>());
    setColumns(idle<WeeekColumn>());
    setStates(idle<NativeState>());
  }, []);

  // The reading of another team is never shown for this one.
  useEffect(() => {
    reset();
  }, [teamKey, reset]);

  const run = useCallback(
    <T,>(
      name: keyof typeof seq.current,
      set: (s: ListState<T>) => void,
      forId: number | null,
      read: (team: string) => Promise<T[]>,
    ) => {
      const team = keyRef.current;
      if (!team) return;
      const mine = ++seq.current[name];
      set({ status: "loading", items: [], failure: null, forId });
      // A read that throws at once is a failed read too.
      Promise.resolve()
        .then(() => read(team))
        .then(
        (items) => {
          if (seq.current[name] === mine) set({ status: "ok", items: items ?? [], failure: null, forId });
        },
        (e: unknown) => {
          if (seq.current[name] === mine) {
            set({ status: "error", items: [], failure: classifyWeeekFailure(e), forId });
          }
        },
      );
    },
    [],
  );

  const loadProjects = useCallback(
    () => run<WeeekProject>("projects", setProjects, null, (team) => listWeeekProjects(team)),
    [run],
  );
  const loadBoards = useCallback(
    (projectId: number) =>
      run<WeeekBoard>("boards", setBoards, projectId, (team) => listWeeekBoards(team, projectId)),
    [run],
  );
  const loadColumns = useCallback(
    (boardId: number) =>
      run<WeeekColumn>("columns", setColumns, boardId, (team) => listWeeekColumns(team, boardId)),
    [run],
  );
  const loadStates = useCallback(() => {
    if (!keyRef.current) return;
    const mine = ++seq.current.states;
    setStates({ status: "loading", items: [], failure: null, forId: null });
    getBoard().then(
      (board) => {
        if (seq.current.states === mine) {
          setStates({ status: "ok", items: board.states ?? [], failure: null, forId: null });
        }
      },
      (e: unknown) => {
        if (seq.current.states === mine) {
          setStates({ status: "error", items: [], failure: classifyWeeekFailure(e), forId: null });
        }
      },
    );
  }, []);

  const clearBoards = useCallback(() => {
    seq.current.boards++;
    setBoards(idle<WeeekBoard>());
  }, []);
  const clearColumns = useCallback(() => {
    seq.current.columns++;
    setColumns(idle<WeeekColumn>());
  }, []);

  return {
    projects,
    boards,
    columns,
    states,
    loadProjects,
    loadBoards,
    loadColumns,
    loadStates,
    clearBoards,
    clearColumns,
    reset,
  };
}
