// @vitest-environment jsdom

import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";

import { Column } from "./Column";

// Radix positioning (floating-ui) needs ResizeObserver, which jsdom lacks.
beforeAll(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});

afterEach(cleanup);

type Menu = Partial<
  Pick<
    React.ComponentProps<typeof Column>,
    "onCreateCard" | "onEditColumn" | "onDeleteColumn" | "onMoveColumn"
  >
>;

function mount(menu: Menu, name = "review", display = "Review") {
  return render(
    <Column
      name={name}
      display={display}
      terminal={false}
      eligible={false}
      color="#888888"
      issues={[]}
      selectedIds={new Set()}
      runningByIssue={new Map()}
      retryingByIssue={new Map()}
      skipByIssue={new Map()}
      onDrop={() => {}}
      onClickCard={() => {}}
      onDragStartCard={() => {}}
      onOpenCard={() => {}}
      onSelectColumn={() => {}}
      onLabelClick={() => {}}
      activeLabels={new Set()}
      onCancelRun={() => {}}
      onOpenRun={() => {}}
      {...menu}
    />,
  );
}

const menuTrigger = (display = "Review") =>
  screen.queryByRole("button", { name: `Manage ${display} column` });
const openMenu = () => {
  fireEvent.click(menuTrigger()!);
  return screen.getByRole("dialog");
};
const items = (menu: HTMLElement) =>
  within(menu)
    .getAllByRole("button")
    .map((b) => b.textContent);

describe("Column — New issue here…", () => {
  it("offers the item when it is the only menu callback, and names the column", () => {
    const onCreateCard = vi.fn();
    mount({ onCreateCard });

    expect(items(openMenu())).toEqual(["New issue here…"]);
    fireEvent.click(screen.getByRole("button", { name: "New issue here…" }));

    expect(onCreateCard).toHaveBeenCalledTimes(1);
    expect(onCreateCard).toHaveBeenCalledWith("review");
    // The click closes the menu.
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  // Radix returns the focus from a closing menu in a 0 ms timer.
  const menuClosed = () =>
    act(() => new Promise<void>((resolve) => setTimeout(resolve, 0)));

  it("leaves the focus to the dialog the create item opens", async () => {
    mount({ onCreateCard: vi.fn() });
    openMenu();

    fireEvent.click(screen.getByRole("button", { name: "New issue here…" }));
    await menuClosed();

    expect(document.activeElement).not.toBe(menuTrigger());
  });

  it("still returns the focus to the trigger after another item", async () => {
    mount({ onCreateCard: vi.fn(), onMoveColumn: vi.fn() });
    openMenu();

    fireEvent.click(screen.getByRole("button", { name: "Move left" }));
    await menuClosed();

    expect(document.activeElement).toBe(menuTrigger());
  });

  it("is the first row of the menu", () => {
    mount({
      onCreateCard: vi.fn(),
      onEditColumn: vi.fn(),
      onMoveColumn: vi.fn(),
      onDeleteColumn: vi.fn(),
    });

    expect(items(openMenu())).toEqual([
      "New issue here…",
      "Edit column…",
      "Move left",
      "Move right",
      "Delete column…",
    ]);
  });

  it("is absent from a menu that was given no create callback", () => {
    mount({
      onEditColumn: vi.fn(),
      onMoveColumn: vi.fn(),
      onDeleteColumn: vi.fn(),
    });

    openMenu();
    expect(screen.getByRole("button", { name: "Edit column…" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "New issue here…" })).toBeNull();
  });

  it("draws no menu without any callback", () => {
    mount({});
    expect(menuTrigger()).toBeNull();
  });

  it("draws no menu on the unmapped column", () => {
    mount({ onCreateCard: vi.fn() }, "__unmapped__", "Unmapped");
    expect(menuTrigger("Unmapped")).toBeNull();
  });
});
