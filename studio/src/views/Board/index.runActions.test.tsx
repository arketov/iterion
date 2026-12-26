// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/api/client";
import type { NativeBoard, NativeIssue } from "@/api/native";
import { resetTaskPanelMemory } from "./taskPanel/TaskPanel";

import BoardView from "./index";

// What the board does after a run action of its task panel
// (docs/features/board-panel-run-actions/screens/run-actions.md, "После исхода"
// and "Отказы").

const nav = vi.hoisted(() => {
  const state = { search: "" };
  const subs = new Set<() => void>();
  return {
    state,
    subscribe: (f: () => void) => {
      subs.add(f);
      return () => {
        subs.delete(f);
      };
    },
    navigate: (to: string) => {
      state.search = to.split("?")[1] ?? "";
      subs.forEach((f) => f());
    },
  };
});
vi.mock("wouter", async () => {
  const React = await import("react");
  return {
    useLocation: () => ["/board", nav.navigate],
    useSearch: () => React.useSyncExternalStore(nav.subscribe, () => nav.state.search),
    Link: ({
      href,
      children,
      ...rest
    }: React.AnchorHTMLAttributes<HTMLAnchorElement> & { href: string }) => (
      <a href={href} {...rest}>
        {children}
      </a>
    ),
  };
});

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

const pipeline = vi.hoisted(() => ({
  getPipelineTaskCard: vi.fn(),
  closePipelineTask: vi.fn(),
}));
vi.mock("@/api/pipelineBoards", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/pipelineBoards")>()),
  ...pipeline,
}));

vi.mock("@/api/runs", () => ({
  getRun: vi.fn().mockResolvedValue({ run: { id: "run-9", status: "finished" } }),
  resumeRun: vi.fn(),
  discardRunBranch: vi.fn(),
  getRunChildren: vi.fn().mockResolvedValue([]),
}));

vi.mock("./board/useDispatcherPoll", () => ({
  useDispatcherPoll: () => ({
    runningByIssue: new Map(),
    retryingByIssue: new Map(),
    skipByIssue: new Map(),
    trackerError: null,
    dispatcherPaused: false,
  }),
}));
vi.mock("@/components/Dispatcher/SettingsDrawer", () => ({ default: () => null }));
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
  states: [
    { name: "ready", display: "Ready", eligible: true },
    { name: "blocked", display: "Blocked", terminal: true },
  ],
  fields: [],
} as unknown as NativeBoard;

const issue = (id: string, title: string): NativeIssue => ({
  id,
  title,
  state: "ready",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
});
const alpha = issue("native:aaaa", "Alpha");
const gamma = issue("native:cccc", "Gamma");

const cardEl = (id: string) =>
  document.querySelector<HTMLElement>(`[data-issue-card][data-issue-id="${id}"]`)!;

// The header text of the column a card stands in.
function columnOf(id: string): string {
  let el: HTMLElement | null = cardEl(id);
  while (el && !el.querySelector(":scope > [data-column-header]")) el = el.parentElement;
  return el?.querySelector(":scope > [data-column-header]")?.textContent ?? "";
}

async function mountOn(shown: NativeIssue) {
  nav.state.search = `issue=${shown.id}`;
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <BoardView />
    </QueryClientProvider>,
  );
  await screen.findByRole("group", { name: "Run actions" });
}

async function close() {
  const row = screen.getByRole("group", { name: "Run actions" });
  fireEvent.click(within(row).getByRole("button", { name: "Close" }));
  fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Close" }));
}

beforeEach(() => {
  window.localStorage.clear();
  resetTaskPanelMemory();
  Object.values(api).forEach((m) => m.mockReset());
  Object.values(pipeline).forEach((m) => m.mockReset());
  api.getBoard.mockResolvedValue(board);
  api.listIssues.mockResolvedValue([alpha, gamma]);
  api.getIssue.mockImplementation(async (id: string) => (id === gamma.id ? gamma : alpha));
  api.getIssueEvents.mockResolvedValue([]);
  api.listIssuePulls.mockResolvedValue([]);
  pipeline.getPipelineTaskCard.mockImplementation(async (id: string) => ({
    card: { kind: "task", column_id: "opened", issue_id: id },
    current_run_id: "",
  }));
});
afterEach(cleanup);

describe("board — after a run action of the panel", () => {
  it("shows the closed task in its final column without 'Refresh'", async () => {
    pipeline.closePipelineTask.mockImplementation(async () => {
      api.listIssues.mockResolvedValue([alpha, { ...gamma, state: "blocked" }]);
    });
    await mountOn(gamma);
    expect(columnOf(gamma.id)).toContain("Ready");
    await close();
    await waitFor(() => expect(columnOf(gamma.id)).toContain("Blocked"));
  });

  it("keeps the refusal of a task the panel left on screen while re-reading the list", async () => {
    let fail!: (e: unknown) => void;
    pipeline.closePipelineTask.mockReturnValue(
      new Promise((_resolve, reject) => {
        fail = reject;
      }),
    );
    await mountOn(gamma);
    await close();
    fireEvent.click(await screen.findByRole("button", { name: "Alpha" }));
    await screen.findByRole("complementary", { name: "Alpha" });
    const listed = api.listIssues.mock.calls.length;
    await act(async () =>
      fail(new ApiError(409, "API error 409: held elsewhere", undefined, "held elsewhere")),
    );
    const said = "«Close» failed for “Gamma”: held elsewhere";
    expect(await screen.findByText(said)).toBeTruthy();
    await waitFor(() => expect(api.listIssues.mock.calls.length).toBeGreaterThan(listed));
    await act(() => new Promise<void>((resolve) => setTimeout(resolve, 30)));
    expect(screen.getByText(said)).toBeTruthy();
  });
});
