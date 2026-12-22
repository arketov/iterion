import { useEffect, useState } from "react";

import { getBoard } from "@/api/native";

import { boardColumns, type BoardColumns } from "./hintSource";

/**
 * Loads the native board for the column suggestions of the settings form. It
 * lives at the level of the panel, not of the inner form (which is rebuilt on
 * every config load), and has a state slot of its own: its failure goes to no
 * banner and no indicator, and nothing waits for it.
 *
 * `active` is the episode (spec/column-source.md, "Эпизод и запрос"): the panel
 * is open AND the config of this opening has arrived AND tracker.kind is native.
 * One episode is one request, never retried. When the episode ends the data is
 * dropped and a response that comes later is discarded whole. Returns the
 * accepted columns, or null while there are none (no episode, in flight,
 * refused, or a response without a column list).
 */
export function useBoardColumns(active: boolean): BoardColumns | null {
  const [columns, setColumns] = useState<BoardColumns | null>(null);

  useEffect(() => {
    if (!active) return;
    let live = true;
    getBoard().then(
      (board) => {
        if (live) setColumns(boardColumns(board));
      },
      () => {
        // A refusal: no suggestions, no banner, no retry.
      },
    );
    return () => {
      live = false;
      setColumns(null);
    };
  }, [active]);

  return columns;
}
