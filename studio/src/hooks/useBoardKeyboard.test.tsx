// @vitest-environment jsdom
import { cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { NativeBoard, NativeIssue } from "@/api/native";

import { isInsidePanelOrDialog, useBoardKeyboard } from "./useBoardKeyboard";

const issue = (id: string, state: string): NativeIssue => ({
  id,
  title: id,
  state,
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
});

const board = { states: [{ name: "inbox" }, { name: "ready" }] } as NativeBoard;
const byState = new Map<string, NativeIssue[]>([
  ["inbox", [issue("a", "inbox"), issue("b", "inbox")]],
  ["ready", []],
]);

function setup(over: { selectedId?: string | null; panelOpen?: boolean; modalOpen?: boolean } = {}) {
  const handlers = {
    onSelect: vi.fn(),
    onToggleSelect: vi.fn(),
    onSelectAllVisible: vi.fn(),
    onCreate: vi.fn(),
    onEdit: vi.fn(),
    onDelete: vi.fn(),
    onTransition: vi.fn(),
    onShowHelp: vi.fn(),
    onClosePanel: vi.fn(),
  };
  renderHook(() =>
    useBoardKeyboard({
      board,
      byState,
      selectedId: over.selectedId === undefined ? "a" : over.selectedId,
      modalOpen: over.modalOpen ?? false,
      panelOpen: over.panelOpen ?? false,
      ...handlers,
    }),
  );
  return handlers;
}

function press(key: string, target: Element = document.body, init: KeyboardEventInit = {}) {
  target.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init }));
}

// A panel with a button and a field in it, as the board sees the focus.
function mountPanel() {
  const panel = document.createElement("aside");
  panel.setAttribute("data-task-panel", "");
  panel.tabIndex = -1;
  const button = document.createElement("button");
  button.textContent = "Delete";
  const input = document.createElement("input");
  panel.append(button, input);
  document.body.append(panel);
  return { panel, button, input };
}

beforeEach(() => {
  document.body.innerHTML = "";
});
afterEach(cleanup);

describe("useBoardKeyboard — the keys of a board with a task panel", () => {
  it("Enter and e show the anchor issue in the panel", () => {
    const h = setup();
    press("Enter");
    press("e");
    expect(h.onEdit).toHaveBeenCalledTimes(2);
    expect(h.onEdit).toHaveBeenCalledWith("a");
  });

  it("↑/↓ select the neighbour in the column, ←/→ move the card to the next column", () => {
    const h = setup();
    press("ArrowDown");
    expect(h.onSelect).toHaveBeenCalledWith("b");
    press("ArrowRight");
    expect(h.onTransition).toHaveBeenCalledWith("a", "ready");
  });

  it("c and n open New issue, ? the help — also with the panel open and the focus on the board", () => {
    const h = setup({ panelOpen: true });
    press("c");
    press("n");
    press("?");
    expect(h.onCreate).toHaveBeenCalledTimes(2);
    expect(h.onShowHelp).toHaveBeenCalledTimes(1);
  });

  it("Esc closes the panel first and leaves the selection; without a panel it clears the selection", () => {
    const withPanel = setup({ panelOpen: true });
    press("Escape");
    expect(withPanel.onClosePanel).toHaveBeenCalledTimes(1);
    expect(withPanel.onSelect).not.toHaveBeenCalled();
    cleanup();

    const withoutPanel = setup({ panelOpen: false });
    press("Escape");
    expect(withoutPanel.onSelect).toHaveBeenCalledWith(null);
    expect(withoutPanel.onClosePanel).not.toHaveBeenCalled();
  });

  it("is silent while the focus is anywhere inside the panel: Delete on a button deletes nothing, Enter opens nothing", () => {
    const h = setup({ panelOpen: true });
    const { panel, button, input } = mountPanel();
    for (const target of [button, input, panel]) {
      press("Delete", target);
      press("Backspace", target);
      press("Enter", target);
      press("e", target);
      press("x", target);
      press("c", target);
      press("?", target);
      press("ArrowDown", target);
      press("ArrowRight", target);
      press("Escape", target);
      press("a", target, { ctrlKey: true });
    }
    expect(h.onDelete).not.toHaveBeenCalled();
    expect(h.onEdit).not.toHaveBeenCalled();
    expect(h.onToggleSelect).not.toHaveBeenCalled();
    expect(h.onCreate).not.toHaveBeenCalled();
    expect(h.onShowHelp).not.toHaveBeenCalled();
    expect(h.onSelect).not.toHaveBeenCalled();
    expect(h.onTransition).not.toHaveBeenCalled();
    expect(h.onClosePanel).not.toHaveBeenCalled();
    expect(h.onSelectAllVisible).not.toHaveBeenCalled();
  });

  it("is silent inside an open dialog (the delete confirmation, View diff)", () => {
    const h = setup();
    const dialog = document.createElement("div");
    dialog.setAttribute("role", "alertdialog");
    const ok = document.createElement("button");
    dialog.append(ok);
    document.body.append(dialog);
    press("Enter", ok);
    press("Delete", ok);
    expect(h.onEdit).not.toHaveBeenCalled();
    expect(h.onDelete).not.toHaveBeenCalled();
  });

  it("Delete and Backspace delete the anchor card when the focus is on the board", () => {
    const h = setup({ panelOpen: true });
    press("Delete");
    press("Backspace");
    expect(h.onDelete).toHaveBeenCalledTimes(2);
    expect(h.onDelete).toHaveBeenCalledWith("a");
  });

  it("does nothing that needs a card when no card is selected", () => {
    const h = setup({ selectedId: null });
    press("Enter");
    press("Delete");
    press("ArrowDown");
    expect(h.onEdit).not.toHaveBeenCalled();
    expect(h.onDelete).not.toHaveBeenCalled();
    expect(h.onSelect).not.toHaveBeenCalled();
  });

  it("x toggles the anchor card and Ctrl+A selects every visible card", () => {
    const h = setup();
    press("x");
    expect(h.onToggleSelect).toHaveBeenCalledWith("a");
    press("a", document.body, { ctrlKey: true });
    expect(h.onSelectAllVisible).toHaveBeenCalledTimes(1);
  });

  it("stays silent while a modal dialog of the board is open", () => {
    const h = setup({ modalOpen: true });
    press("Enter");
    press("c");
    press("Escape");
    expect(h.onEdit).not.toHaveBeenCalled();
    expect(h.onCreate).not.toHaveBeenCalled();
    expect(h.onSelect).not.toHaveBeenCalled();
  });
});

describe("isInsidePanelOrDialog", () => {
  it("recognises the panel, its descendants and dialogs, not the board", () => {
    const { panel, button } = mountPanel();
    expect(isInsidePanelOrDialog(panel)).toBe(true);
    expect(isInsidePanelOrDialog(button)).toBe(true);
    expect(isInsidePanelOrDialog(document.body)).toBe(false);
    expect(isInsidePanelOrDialog(null)).toBe(false);
  });
});
