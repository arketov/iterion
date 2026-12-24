// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { NativeBoard } from "@/api/native";

import { IssueModalHost } from "./board/IssueModalHost";

// Outside cloud mode: no repository picker, and no auth context needed.
vi.mock("@/hooks/useActiveRepo", () => ({
  useActiveRepo: () => ({ activeRepo: null, overview: false, repos: [], enabled: false }),
}));
vi.mock("@/store/bots", () => {
  const bots: never[] = [];
  const store = { error: null, fetch: () => Promise.resolve() };
  return {
    useAllBots: () => bots,
    useBotsStore: (select: (s: typeof store) => unknown) => select(store),
  };
});

const board: NativeBoard = {
  states: [
    { name: "inbox", display: "Inbox" },
    { name: "ready", display: "Ready" },
    { name: "review", display: "Review" },
  ],
  updated_at: "2026-01-01T00:00:00Z",
};

function open(createState?: string | null) {
  const onCreate = vi.fn().mockResolvedValue(undefined);
  const host = (column?: string | null) => (
    <IssueModalHost
      board={board}
      creating
      createState={column}
      allAssignees={[]}
      onCreate={onCreate}
      onCloseCreate={() => {}}
    />
  );
  const view = render(host(createState));
  return {
    onCreate,
    reopenFor: (column: string) => view.rerender(host(column)),
  };
}

// The dialog's first Select is State; its options carry the column names.
const stateSelect = () =>
  screen.getByRole("option", { name: "Inbox" }).closest("select") as HTMLSelectElement;
const titleInput = () => screen.getAllByRole<HTMLInputElement>("textbox")[0]!;
const submit = () => fireEvent.click(screen.getByRole("button", { name: "Create" }));

afterEach(cleanup);

describe("IssueModal — the column a new card starts in", () => {
  it("preselects the requested column and creates the card there", async () => {
    const { onCreate } = open("review");
    expect(stateSelect().value).toBe("review");

    fireEvent.change(titleInput(), { target: { value: "New card" } });
    submit();

    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(1));
    expect(onCreate).toHaveBeenCalledWith(
      expect.objectContaining({ title: "New card", state: "review" }),
    );
  });

  it.each([undefined, null])("starts in the first column when none is named (%s)", (column) => {
    open(column);
    expect(stateSelect().value).toBe("inbox");
  });

  it("starts in the first column when the named one is not on the board", async () => {
    const { onCreate } = open("gone");
    expect(stateSelect().value).toBe("inbox");

    fireEvent.change(titleInput(), { target: { value: "New card" } });
    submit();

    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(1));
    expect(onCreate).toHaveBeenCalledWith(expect.objectContaining({ state: "inbox" }));
  });

  it("leaves the State picker editable", async () => {
    const { onCreate } = open("review");
    expect(stateSelect().disabled).toBe(false);

    fireEvent.change(stateSelect(), { target: { value: "ready" } });
    fireEvent.change(titleInput(), { target: { value: "New card" } });
    submit();

    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(1));
    expect(onCreate).toHaveBeenCalledWith(expect.objectContaining({ state: "ready" }));
  });

  it("keeps what was typed and picked when the requested column changes while open", () => {
    const { reopenFor } = open("review");
    fireEvent.change(titleInput(), { target: { value: "Half written" } });

    reopenFor("ready");

    expect(titleInput().value).toBe("Half written");
    expect(stateSelect().value).toBe("review");
  });
});
