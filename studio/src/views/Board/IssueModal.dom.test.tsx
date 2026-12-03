// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setupMatchMedia } from "@/__tests__/a11y/axeHelpers";
import type { NativeBoard, NativeIssue } from "@/api/native";

import IssueModal from "./IssueModal";

setupMatchMedia();

vi.mock("@/hooks/useActiveRepo", () => ({
  useActiveRepo: () => ({ activeRepo: null, overview: false, repos: [], enabled: false }),
}));
vi.mock("@/store/bots", () => ({
  useAllBots: () => [],
  useBotsStore: (sel: (s: { error: null; fetch: () => void }) => unknown) =>
    sel({ error: null, fetch: vi.fn() }),
}));
vi.mock("./issueModal/BotTab", () => ({ BotTab: () => null }));
vi.mock("./issueModal/PullRequestsSection", () => ({ PullRequestsSection: () => null }));
vi.mock("./issueModal/LastRunSection", () => ({ LastRunSection: () => null }));
vi.mock("./weeek/boardEntry", () => ({ WeeekCardSection: () => null }));

afterEach(cleanup);

const board = { states: [{ name: "todo" }], fields: [] } as unknown as NativeBoard;

const initial: NativeIssue = {
  id: "i1",
  title: "card",
  state: "todo",
  priority: 0,
  labels: ["a"],
  bot_args: { x: "1" },
  created_at: "2026-12-03T10:00:00Z",
  updated_at: "2026-12-03T10:00:00Z",
};

function mount(live: NativeIssue | null) {
  const onSubmit = vi.fn().mockResolvedValue(undefined);
  const onClose = vi.fn();
  const ui = (l: NativeIssue | null) => (
    <IssueModal
      board={board}
      initial={initial}
      live={l}
      onSubmit={onSubmit}
      onClose={onClose}
      allAssignees={[]}
    />
  );
  const view = render(ui(live));
  return { onSubmit, onClose, rerender: (l: NativeIssue | null) => view.rerender(ui(l)) };
}

describe("IssueModal on a card that changed while open", () => {
  it("saves only the edited priority and keeps the bot-written labels and bot_args out of the patch", () => {
    const { onSubmit, rerender } = mount(initial);
    rerender({
      ...initial,
      labels: ["a", "b"],
      bot_args: { x: "1", continue_branch: "feat" },
    });
    // The untouched labels field followed the server copy.
    expect(screen.getByText("b")).toBeTruthy();

    fireEvent.change(screen.getByRole("spinbutton"), { target: { value: "5" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    expect(onSubmit).toHaveBeenCalledTimes(1);
    const [sent] = onSubmit.mock.calls[0] as [Record<string, unknown>];
    expect(sent.priority).toBe(5);
    expect(sent).not.toHaveProperty("labels");
    expect(sent).not.toHaveProperty("bot_args");
  });

  it("shows a launch failure that appeared after the modal was opened", () => {
    const { rerender } = mount(initial);
    expect(screen.queryByText("Did not start")).toBeNull();
    rerender({ ...initial, launch_failures: [{ at: "2026-12-03T10:00:00Z", error: "boom" }] });
    expect(screen.getByTestId("launch-failures-section")).toBeTruthy();
    expect(screen.getByText("Did not start")).toBeTruthy();
  });

  it("warns when an edited field changed on the server and lets the operator take the new value", () => {
    const { onSubmit, rerender } = mount(initial);
    const tags = screen.getByLabelText("Labels");
    fireEvent.change(tags, { target: { value: "mine" } });
    fireEvent.keyDown(tags, { key: "Enter" });
    rerender({ ...initial, labels: ["a", "bot"] });

    expect(screen.getByText("Card changed while this window was open")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Take new" }));
    expect(screen.queryByText("Card changed while this window was open")).toBeNull();
    expect(screen.getByText("bot")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("keeps the operator's labels in the patch after Keep mine", () => {
    const { onSubmit, rerender } = mount(initial);
    const tags = screen.getByLabelText("Labels");
    fireEvent.change(tags, { target: { value: "mine" } });
    fireEvent.keyDown(tags, { key: "Enter" });
    rerender({ ...initial, labels: ["a", "bot"] });

    fireEvent.click(screen.getByRole("button", { name: "Keep mine" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    expect(onSubmit).toHaveBeenCalledTimes(1);
    const [patch] = onSubmit.mock.calls[0] as [Record<string, unknown>];
    expect(patch).toEqual({ labels: ["a", "mine"] });
  });
});
