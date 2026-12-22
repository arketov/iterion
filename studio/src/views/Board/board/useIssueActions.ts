// Issue glue for the board: the "New issue" dialog state plus the create and
// delete handlers. Editing an existing issue is the task panel's job (its own
// save-by-field writes); what is left here is creation and deletion. Delete
// also prunes the removed id from the selection so the toolbar count stays
// truthful, and tells the board (so it can close the panel that showed it).

import { useCallback, useState } from "react";

import { createIssue, deleteIssue } from "@/api/native";
import type { ConfirmOptions } from "@/hooks/useConfirm";

import type { IssueDraft } from "../IssueModal";

export interface UseIssueActionsResult {
  creating: boolean;
  /** Opens the dialog with no column (the first one is preselected), or
   *  closes it and forgets the column. */
  setCreating: (v: boolean) => void;
  /** The column the open dialog was asked for; null when none was named. */
  createState: string | null;
  openCreateIn: (stateName: string) => void;
  onCreate: (input: IssueDraft) => Promise<void>;
  /** Asks, deletes, prunes the selection, tells the board, refreshes. Resolves
   *  false when the operator declines; THROWS the request's error on a
   *  refusal, for a caller that shows it somewhere of its own (the panel). */
  deleteWithConfirm: (id: string) => Promise<boolean>;
  /** deleteWithConfirm with a refusal shown in the board's error banner (the
   *  keyboard and the selection bar). */
  onDelete: (id: string) => Promise<void>;
}

export function useIssueActions({
  refresh,
  setError,
  confirm,
  setSelectedIds,
  setAnchorId,
  onDeleted,
}: {
  refresh: () => Promise<void>;
  setError: React.Dispatch<React.SetStateAction<string | null>>;
  confirm: (options: ConfirmOptions) => Promise<boolean>;
  setSelectedIds: React.Dispatch<React.SetStateAction<Set<string>>>;
  setAnchorId: React.Dispatch<React.SetStateAction<string | null>>;
  /** The issue is gone: the board closes the panel that showed it. */
  onDeleted?: (id: string) => void;
}): UseIssueActionsResult {
  // One value for "the dialog is open" and "in which column", so a column can
  // never outlive the dialog it was picked for. null: closed.
  const [createTarget, setCreateTarget] = useState<{ state?: string } | null>(null);
  const setCreating = useCallback((v: boolean) => setCreateTarget(v ? {} : null), []);
  const openCreateIn = useCallback(
    (stateName: string) => setCreateTarget({ state: stateName }),
    [],
  );

  const onCreate = useCallback(
    async (input: IssueDraft) => {
      try {
        await createIssue({
          title: input.title ?? "",
          body: input.body,
          state: input.state,
          labels: input.labels,
          priority: input.priority,
          assignee: input.assignee,
          fields: input.fields,
          bot: input.bot,
          bot_args: input.bot_args,
          external: input.external,
        });
        setCreating(false);
        await refresh();
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      }
    },
    [refresh, setError, setCreating],
  );

  const deleteWithConfirm = useCallback(
    async (id: string): Promise<boolean> => {
      if (
        !(await confirm({
          title: "Delete this issue?",
          message: "This removes it from the board and cannot be undone.",
          confirmLabel: "Delete",
          confirmVariant: "danger",
        }))
      )
        return false;
      await deleteIssue(id);
      setSelectedIds((cur) => {
        if (!cur.has(id)) return cur;
        const next = new Set(cur);
        next.delete(id);
        return next;
      });
      setAnchorId((cur) => (cur === id ? null : cur));
      onDeleted?.(id);
      await refresh();
      return true;
    },
    [confirm, refresh, setSelectedIds, setAnchorId, onDeleted],
  );

  const onDelete = useCallback(
    async (id: string) => {
      try {
        await deleteWithConfirm(id);
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      }
    },
    [deleteWithConfirm, setError],
  );

  return {
    creating: createTarget !== null,
    setCreating,
    createState: createTarget?.state ?? null,
    openCreateIn,
    onCreate,
    deleteWithConfirm,
    onDelete,
  };
}
