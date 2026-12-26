// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { NativeBoard, NativeIssue } from "@/api/native";
import { useServerInfoStore } from "@/store/serverInfo";
import { resetTaskPanelMemory } from "./taskPanel/TaskPanel";

import BoardView from "./index";

// What the board hands its task panel for "Retry launch"
// (docs/features/board-panel-run-actions/screens/did-not-start.md, "Очередь
// повторов и пауза"): the retry queue and the pause of the ONE dispatcher poll.

vi.mock("wouter", () => ({
  useLocation: () => ["/board", () => {}],
  useSearch: () => "issue=native:aaaa",
  Link: ({
    href,
    children,
    ...rest
  }: React.AnchorHTMLAttributes<HTMLAnchorElement> & { href: string }) => (
    <a href={href} {...rest}>
      {children}
    </a>
  ),
}));

const api = vi.hoisted(() => ({
  getBoard: vi.fn(),
  listIssues: vi.fn(),
  getIssue: vi.fn(),
  getIssueEvents: vi.fn(),
  listIssuePulls: vi.fn(),
}));
vi.mock("@/api/native", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/native")>()),
  ...api,
}));

const dispatcher = vi.hoisted(() => ({ getState: vi.fn(), retryNow: vi.fn() }));
vi.mock("@/api/dispatcher", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/dispatcher")>()),
  ...dispatcher,
}));

vi.mock("@/api/pipelineBoards", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/pipelineBoards")>()),
  getPipelineTaskCard: vi.fn(async (id: string) => ({
    card: { kind: "task", column_id: "opened", issue_id: id },
    current_run_id: "",
  })),
}));

vi.mock("@/api/runs", () => ({
  getRun: vi.fn(),
  resumeRun: vi.fn(),
  discardRunBranch: vi.fn(),
  getRunChildren: vi.fn().mockResolvedValue([]),
}));
vi.mock("@/components/shared/DispatcherControlBar", () => ({ default: () => null }));
vi.mock("@/components/Dispatcher/SettingsDrawer", () => ({ default: () => null }));
vi.mock("@/components/Dispatcher/ColumnLimitControl", () => ({ default: () => null }));
vi.mock("./board/BoardFilterBar", () => ({ BoardFilterBar: () => null }));
vi.mock("./board/BoardHeaderActions", () => ({ BoardHeaderActions: () => null }));
vi.mock("./board/ColumnDialogHost", () => ({ ColumnDialogHost: () => null }));
vi.mock("./SelectionToolbar", () => ({ SelectionToolbar: () => null }));
vi.mock("./PushToForge", () => ({ PushToForgeButton: () => null }));
vi.mock("@/components/Runs/BranchDiffModal", () => ({ default: () => null }));
vi.mock("@/components/Runs/conversation/HumanPromptForm", () => ({ default: () => null }));
vi.mock("@/hooks/useActiveRepo", () => ({
  useActiveRepo: () => ({ activeRepo: null, overview: false, repos: [], enabled: false }),
}));
vi.mock("@/store/bots", () => ({
  useAllBots: () => [],
  useBotsStore: (sel: (s: { error: null; fetch: () => void }) => unknown) =>
    sel({ error: null, fetch: () => {} }),
}));
vi.mock("./BotPicker", () => ({ BotPicker: () => null }));
vi.mock("@/auth/AuthContext", () => ({ useAuth: () => ({ activeTeam: null, activeTeamID: "" }) }));

const board = {
  states: [{ name: "ready", display: "Ready", eligible: true }],
  fields: [],
} as unknown as NativeBoard;

const task: NativeIssue = {
  id: "native:aaaa",
  title: "Alpha",
  state: "ready",
  launch_failures: [{ at: "2026-12-26T14:00:00Z", error: "boom", hook: "after_create" }],
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
};

const snapshot = {
  tracker: "native",
  paused: true,
  running: [],
  retries: [{ issue_id: task.id, identifier: "aaaa", attempt: 2, due_at: "2999-01-01T00:00:00Z" }],
};

const withDispatcher = (enabled: boolean) =>
  useServerInfoStore.setState({
    info: { dispatcher_enabled: enabled } as ReturnType<typeof useServerInfoStore.getState>["info"],
  });

async function mountBoard() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <BoardView />
    </QueryClientProvider>,
  );
  await screen.findByTestId("launch-failures-section");
}

beforeEach(() => {
  window.localStorage.clear();
  resetTaskPanelMemory();
  Object.values(api).forEach((m) => m.mockReset());
  api.getBoard.mockResolvedValue(board);
  api.listIssues.mockResolvedValue([task]);
  api.getIssue.mockResolvedValue(task);
  api.getIssueEvents.mockResolvedValue([]);
  api.listIssuePulls.mockResolvedValue([]);
  dispatcher.getState.mockReset().mockResolvedValue(snapshot);
  dispatcher.retryNow.mockReset().mockResolvedValue({
    issue_id: task.id,
    status: "due",
    paused: true,
  });
});
afterEach(() => {
  cleanup();
  useServerInfoStore.setState({ info: null });
});

describe("board — 'Retry launch' in its task panel", () => {
  it("retries the entry of the board's own poll and says the pause, with no second poll", async () => {
    withDispatcher(true);
    const started = Date.now();
    await mountBoard();
    fireEvent.click(await screen.findByRole("button", { name: "Retry launch" }));
    await waitFor(() => expect(dispatcher.retryNow).toHaveBeenCalledWith(task.id));
    expect(
      await screen.findByText("The retry is queued — it runs after you resume the dispatcher."),
    ).toBeTruthy();
    // At most one request per 2 s period, however long the test took: a poll of
    // the panel's own would have doubled the first one.
    expect(dispatcher.getState.mock.calls.length).toBeLessThanOrEqual(
      1 + Math.floor((Date.now() - started) / 2000),
    );
  });

  it("asks the dispatcher nothing where there is none", async () => {
    withDispatcher(false);
    await mountBoard();
    await act(() => new Promise<void>((resolve) => setTimeout(resolve, 30)));
    expect(screen.queryByRole("button", { name: "Retry launch" })).toBeNull();
    expect(dispatcher.getState).not.toHaveBeenCalled();
    expect(dispatcher.retryNow).not.toHaveBeenCalled();
    expect(screen.queryByRole("alert")).toBeNull();
  });
});
