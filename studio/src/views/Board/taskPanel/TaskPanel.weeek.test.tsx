// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { setupMatchMedia } from "@/__tests__/a11y/axeHelpers";
import type { BoardLink, NativeBoard, NativeIssue } from "@/api/native";
import { useServerInfoStore } from "@/store/serverInfo";

import {
  WeeekReadingContext,
  type WeeekReading,
} from "../weeek/boardEntry";

import TaskPanel, { resetTaskPanelMemory, type TaskPanelProps } from "./TaskPanel";

setupMatchMedia();

const api = vi.hoisted(() => ({
  getIssue: vi.fn(),
  getIssueEvents: vi.fn(),
  patchIssue: vi.fn(),
  listIssuePulls: vi.fn(),
  createIssuePull: vi.fn(),
  getIssuePullCI: vi.fn(),
  mergeIssuePull: vi.fn(),
}));
vi.mock("@/api/native", () => api);

vi.mock("@/api/runs", () => ({
  getRun: vi.fn().mockResolvedValue({ run: { id: "run-1", status: "finished" } }),
  discardRunBranch: vi.fn(),
  getRunChildren: vi.fn().mockResolvedValue([]),
}));
vi.mock("@/components/Runs/BranchDiffModal", () => ({ default: () => null }));
vi.mock("@/hooks/useActiveRepo", () => ({
  useActiveRepo: () => ({ activeRepo: null, overview: false, repos: [], enabled: false }),
}));
vi.mock("@/store/bots", () => ({
  useAllBots: () => [],
  useBotsStore: (sel: (s: { error: null; fetch: () => void }) => unknown) =>
    sel({ error: null, fetch: () => {} }),
}));
vi.mock("../BotPicker", () => ({ BotPicker: () => null }));

const board = { states: [{ name: "ready", display: "Ready" }], fields: [] } as unknown as NativeBoard;

const link = (over: Partial<BoardLink> = {}): BoardLink => ({
  kind: "weeek",
  board_id: 202,
  task_id: 77,
  state: "ready",
  ...over,
});

const issue = (board_link?: BoardLink): NativeIssue => ({
  id: "native:aaaa",
  title: "Linked card",
  state: "ready",
  labels: [],
  priority: 0,
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  board_link,
});

function mount(data: NativeIssue, reading?: WeeekReading) {
  api.getIssue.mockResolvedValue(data);
  const props: TaskPanelProps = {
    issueId: data.id,
    seed: null,
    board,
    boardIssues: [data],
    allAssignees: [],
    focusRequest: 0,
    refreshSignal: 0,
    reloadSignal: 0,
    onClose: vi.fn(),
    onResolved: vi.fn(),
    onUnavailable: vi.fn(),
    onOpenIssue: vi.fn(),
    onIssueWritten: vi.fn(),
    onStaleWriteFailed: vi.fn(),
    transition: vi.fn().mockResolvedValue(true),
    dispatchIssue: vi.fn().mockResolvedValue(true),
    deleteIssue: vi.fn().mockResolvedValue(true),
  };
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const panel = <TaskPanel {...props} />;
  render(
    <QueryClientProvider client={client}>
      {reading ? (
        <WeeekReadingContext.Provider value={reading}>{panel}</WeeekReadingContext.Provider>
      ) : (
        panel
      )}
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  window.localStorage.clear();
  resetTaskPanelMemory();
  api.getIssueEvents.mockReset().mockResolvedValue([]);
  api.listIssuePulls.mockReset().mockResolvedValue([]);
  useServerInfoStore.setState({ info: null } as never);
  Object.defineProperty(window, "innerWidth", { value: 1920, configurable: true, writable: true });
});
afterEach(cleanup);

const bound: WeeekReading = { known: true, boundBoardId: 202, boundBoardName: "Roadmap" };

describe("task panel — the WEEEK section of the Details tab", () => {
  it("shows the link of a card tied to a WEEEK task", async () => {
    mount(issue(link()), bound);
    expect(await screen.findByTestId("weeek-card-section")).toBeTruthy();
    expect(screen.getByText("Linked to WEEEK task 77 on board Roadmap.")).toBeTruthy();
  });

  it("names the refused move when the active link carries one", async () => {
    mount(
      issue(
        link({
          conflict: {
            from: "done",
            to: "ready",
            reason: "terminal exit from done: reopen the card in iterion",
          },
        }),
      ),
      bound,
    );
    expect(await screen.findByText("A move from WEEEK was refused.")).toBeTruthy();
  });

  it("has no section for a card without a WEEEK link", async () => {
    mount(issue(undefined), bound);
    await screen.findByDisplayValue("Linked card");
    expect(screen.queryByTestId("weeek-card-section")).toBeNull();
  });

  it("has no section for a link of another integration", async () => {
    mount(issue(link({ kind: "other" })), bound);
    await screen.findByDisplayValue("Linked card");
    expect(screen.queryByTestId("weeek-card-section")).toBeNull();
  });
});
