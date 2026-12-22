// @vitest-environment jsdom
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setupMatchMedia } from "@/__tests__/a11y/axeHelpers";

import { BoardKeyboardHelp } from "./BoardKeyboardHelp";

setupMatchMedia();
afterEach(cleanup);

const rows = () =>
  within(screen.getByRole("dialog")).getAllByRole("listitem").map((li) => {
    const text = li.textContent ?? "";
    return text;
  });

// board-with-panel.md, "Справка по клавишам": six lines say the panel's story,
// two old ones are gone, the others stay.
describe("BoardKeyboardHelp", () => {
  it("has the six lines of the panel", () => {
    render(<BoardKeyboardHelp onClose={vi.fn()} />);
    const text = rows().join("\n");
    for (const [keys, desc] of [
      ["click", "Open issue in the side panel"],
      ["Ctrl/⌘+click", "Toggle card in selection"],
      ["Shift+click", "Extend selection range"],
      ["Enter / e", "Open selected issue in the panel"],
      ["↑ ↓", "Navigate cards in column (the panel follows)"],
      ["Esc", "Close the panel, then clear selection"],
    ] as const) {
      expect(text).toContain(keys);
      expect(text).toContain(desc);
    }
  });

  it("no longer has 'click — Select issue' and 'title / double-click — Open issue'", () => {
    render(<BoardKeyboardHelp onClose={vi.fn()} />);
    const text = rows().join("\n");
    expect(text).not.toContain("Select issue");
    expect(text).not.toContain("title / double-click");
  });

  it("keeps the other lines, the 'Del / Bksp' one included", () => {
    render(<BoardKeyboardHelp onClose={vi.fn()} />);
    const text = rows().join("\n");
    for (const kept of [
      "New issue",
      "Select all visible cards",
      "Toggle selected card",
      "Move all selected cards",
      "Move card to previous/next column",
      "Del / Bksp",
      "Delete selected issue",
    ]) {
      expect(text).toContain(kept);
    }
  });
});
