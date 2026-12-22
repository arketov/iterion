// "New issue" dialog host for the board. An existing issue is no longer edited
// in a dialog: it opens in the task panel (views/Board/taskPanel).

import type { NativeBoard } from "@/api/native";

import IssueModal, { type IssueDraft } from "../IssueModal";

export function IssueModalHost({
  board,
  creating,
  allAssignees,
  onCreate,
  onCloseCreate,
}: {
  board: NativeBoard;
  creating: boolean;
  allAssignees: string[];
  onCreate: (input: IssueDraft) => Promise<void>;
  onCloseCreate: () => void;
}) {
  if (!creating) return null;
  return (
    <IssueModal
      board={board}
      onSubmit={onCreate}
      onClose={onCloseCreate}
      allAssignees={allAssignees}
    />
  );
}
