import { shortcutsEnabled } from "@/lib/shortcuts";
import { useEffect } from "react";

import type { NativeIssue, NativeBoard } from "@/api/native";
import { isTypingTarget } from "@/lib/keyboard";

interface Args {
  board: NativeBoard | null;
  byState: Map<string, NativeIssue[]>;
  selectedId: string | null;
  modalOpen: boolean;
  /** The task panel is open: Esc closes it before it clears the selection. */
  panelOpen?: boolean;
  onClosePanel?: () => void;
  onSelect: (id: string | null) => void;
  onToggleSelect: (id: string) => void;
  onSelectAllVisible: () => void;
  onCreate: () => void;
  onEdit: (id: string) => void;
  onDelete: (id: string) => void;
  onTransition: (id: string, toState: string) => void;
  onShowHelp: () => void;
}

// useBoardKeyboard wires keyboard navigation for the kanban board.
//   c / n        : open the New Issue modal
//   ? or shift+/ : toggle the keyboard-help overlay
//   Esc          : close the task panel, else clear the selection
//   Cmd/Ctrl+A   : select every visible (filtered) card
//   x            : toggle the anchor card in/out of the selection
//   ↑ / ↓        : navigate within the current column
//   ← / →        : move the selected card to the previous/next column
//   Enter / e    : show the selected card in the task panel (focus moves there)
//   Del / Bksp   : delete the selected card
//
// The handler is window-scoped but skips inputs/textareas/contenteditable
// targets, and bails out entirely while any modal is open so the modal
// keeps Escape / Enter for its own form actions. It is just as silent while
// the focus is anywhere INSIDE the task panel (a field, a button, a link, the
// width separator): Delete on a panel button would delete the selected card,
// Enter on one would open the issue again. The panel owns its own keys.
export function useBoardKeyboard({
  board,
  byState,
  selectedId,
  modalOpen,
  panelOpen = false,
  onClosePanel,
  onSelect,
  onToggleSelect,
  onSelectAllVisible,
  onCreate,
  onEdit,
  onDelete,
  onTransition,
  onShowHelp,
}: Args): void {
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (modalOpen) return;
      if (isTypingTarget(e.target)) return;
      if (isInsidePanelOrDialog(e.target)) return;

      // Cmd/Ctrl+A selects every visible card. Handled before the
      // modifier bail below so the combo isn't swallowed.
      if ((e.metaKey || e.ctrlKey) && (e.key === "a" || e.key === "A")) {
        e.preventDefault();
        onSelectAllVisible();
        return;
      }
      if (e.metaKey || e.ctrlKey || e.altKey) return;

      // "?" is shift+/ on most layouts. Accept both the produced glyph
      // and the raw key+shift combo so AZERTY/QWERTZ users don't lose
      // the affordance.
      if ((e.key === "?" || (e.key === "/" && e.shiftKey)) && shortcutsEnabled()) {
        e.preventDefault();
        onShowHelp();
        return;
      }

      if ((e.key === "c" || e.key === "n") && shortcutsEnabled()) {
        e.preventDefault();
        onCreate();
        return;
      }

      if (e.key === "Escape") {
        if (panelOpen && onClosePanel) {
          e.preventDefault();
          onClosePanel();
          return;
        }
        if (selectedId) {
          e.preventDefault();
          onSelect(null);
        }
        return;
      }

      // The remaining shortcuts act on the active selection. Without a
      // selection there's no target so let arrow keys scroll the page
      // normally.
      if (!selectedId || !board) return;

      if ((e.key === "e" || e.key === "Enter") && shortcutsEnabled()) {
        e.preventDefault();
        onEdit(selectedId);
        return;
      }

      if ((e.key === "x" || e.key === "X") && shortcutsEnabled()) {
        e.preventDefault();
        onToggleSelect(selectedId);
        return;
      }

      if (e.key === "Delete" || e.key === "Backspace") {
        e.preventDefault();
        onDelete(selectedId);
        return;
      }

      const { state, column, index } = locateSelection(board, byState, selectedId);
      if (!column) return;

      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        const next = e.key === "ArrowDown" ? index + 1 : index - 1;
        const target = column[next];
        if (target) onSelect(target.id);
        return;
      }

      if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
        e.preventDefault();
        const stateIdx = board.states.findIndex((s) => s.name === state);
        if (stateIdx < 0) return;
        const dir = e.key === "ArrowRight" ? 1 : -1;
        const nextState = board.states[stateIdx + dir];
        if (!nextState) return;
        onTransition(selectedId, nextState.name);
        return;
      }
    };

    window.addEventListener("keydown", handler);
    return () => window.removeEventListener("keydown", handler);
  }, [
    board,
    byState,
    selectedId,
    modalOpen,
    panelOpen,
    onClosePanel,
    onSelect,
    onToggleSelect,
    onSelectAllVisible,
    onCreate,
    onEdit,
    onDelete,
    onTransition,
    onShowHelp,
  ]);
}

// isInsidePanelOrDialog is true when the focus sits inside the task panel or
// inside an open dialog (the confirmation of a delete, "View diff", the branch
// dialog…): the board's keys are not theirs.
export function isInsidePanelOrDialog(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  return target.closest("[data-task-panel], [role='dialog'], [role='alertdialog']") !== null;
}

// locateSelection returns the column the selected issue lives in, plus
// its index, so the arrow-key handlers can navigate without recomputing
// the layout.
function locateSelection(
  board: NativeBoard,
  byState: Map<string, NativeIssue[]>,
  selectedId: string,
): { state: string; column: NativeIssue[] | null; index: number } {
  for (const s of board.states) {
    const col = byState.get(s.name);
    if (!col) continue;
    const idx = col.findIndex((i) => i.id === selectedId);
    if (idx >= 0) return { state: s.name, column: col, index: idx };
  }
  // unmapped bucket (rare — fallthrough to keep arrow keys working)
  const orphan = byState.get("__unmapped__");
  if (orphan) {
    const idx = orphan.findIndex((i) => i.id === selectedId);
    if (idx >= 0) return { state: "__unmapped__", column: orphan, index: idx };
  }
  return { state: "", column: null, index: -1 };
}

