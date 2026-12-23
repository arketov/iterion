// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { t } from "../weeek/texts";
import { BoardHeaderActions } from "./BoardHeaderActions";

// C13 (part): the "WEEEK sync…" item of the Manage menu. The Radix menu is
// replaced by an always-open list: its popper needs a layout engine.
vi.mock("@/components/ui/DropdownMenu", () => ({
  DropdownMenu: ({ trigger, children }: { trigger: ReactNode; children: ReactNode }) => (
    <div>
      {trigger}
      <div role="menu">{children}</div>
    </div>
  ),
  DropdownMenuItem: ({ children, onSelect }: { children: ReactNode; onSelect?: () => void }) => (
    <button type="button" role="menuitem" onClick={onSelect}>
      {children}
    </button>
  ),
}));

afterEach(cleanup);

function handlers() {
  return {
    onManageLabels: vi.fn(),
    onManageFields: vi.fn(),
    onWeeekSync: vi.fn(),
    onAddColumn: vi.fn(),
    onRefresh: vi.fn(),
    onNewIssue: vi.fn(),
  };
}

describe("BoardHeaderActions WEEEK item", () => {
  it("lists the WEEEK sync item between Fields and Add column and opens the page on select", () => {
    const h = handlers();
    render(<BoardHeaderActions {...h} />);
    const items = screen.getAllByRole("menuitem").map((e) => e.textContent);
    expect(items).toEqual(["Labels…", "Fields…", t("board.menu"), "Add column…"]);

    fireEvent.click(screen.getByRole("menuitem", { name: t("board.menu") }));
    expect(h.onWeeekSync).toHaveBeenCalledTimes(1);
    expect(h.onManageLabels).not.toHaveBeenCalled();
    expect(h.onManageFields).not.toHaveBeenCalled();
  });
});
