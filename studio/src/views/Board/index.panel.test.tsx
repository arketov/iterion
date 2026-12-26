// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/api/client";
import type { NativeBoard, NativeIssue } from "@/api/native";
import { resetTaskPanelMemory } from "./taskPanel/TaskPanel";

import BoardView from "./index";

// The address is the source of truth for the open issue, so the router is a
// tiny observable store the tests can read and that records every navigation.
const nav = vi.hoisted(() => {
  const state = { path: "/board", search: "" };
  const subs = new Set<() => void>();
  const calls: { to: string; replace: boolean }[] = [];
  return {
    state,
    calls,
    subscribe: (f: () => void) => {
      subs.add(f);
      return () => {
        subs.delete(f);
      };
    },
    navigate: (to: string, opts?: { replace?: boolean }) => {
      const [p = "", s = ""] = to.split("?");
      state.path = p;
      state.search = s;
      calls.push({ to, replace: !!opts?.replace });
      subs.forEach((f) => f());
    },
    reset: (url: string) => {
      const [p = "", s = ""] = url.split("?");
      state.path = p;
      state.search = s;
      calls.length = 0;
    },
  };
});
vi.mock("wouter", async () => {
  const React = await import("react");
  return {
    useLocation: () => [
      React.useSyncExternalStore(nav.subscribe, () => nav.state.path),
      nav.navigate,
    ],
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
  patchIssue: vi.fn(),
  transitionIssue: vi.fn(),
  deleteIssue: vi.fn(),
  listIssuePulls: vi.fn(),
}));
vi.mock("@/api/native", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/native")>()),
  ...api,
}));

const runs = vi.hoisted(() => ({ getRun: vi.fn() }));
vi.mock("@/api/runs", () => ({
  getRun: (...a: unknown[]) => runs.getRun(...a),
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
vi.mock("./SelectionToolbar", () => ({
  SelectionToolbar: ({ count }: { count: number }) => (
    <div data-testid="selection">{count} selected</div>
  ),
}));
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
// The WEEEK chip of the board header reads the active team: no cloud session here.
vi.mock("@/auth/AuthContext", () => ({ useAuth: () => ({ activeTeam: null, activeTeamID: "" }) }));

const board = {
  states: [
    { name: "inbox", display: "Inbox" },
    { name: "ready", display: "Ready", eligible: true },
    { name: "review", display: "Review" },
  ],
  fields: [],
} as unknown as NativeBoard;

const card = (id: string, title: string, state: string, extra: Partial<NativeIssue> = {}): NativeIssue => ({
  id,
  title,
  state,
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...extra,
});
const alpha = card("native:aaaa", "Alpha", "inbox");
const beta = card("native:bbbb", "Beta", "inbox");
const gamma = card("native:cccc", "Gamma", "ready", {
  last_run_id: "run-9",
  last_run_status: "failed",
});

const failure = (status: number, detail = "") =>
  new ApiError(status, `API error ${status}: ${detail}`, undefined, detail);

const params = () => new URLSearchParams(nav.state.search);
const cardEl = (id: string) =>
  document.querySelector<HTMLElement>(`[data-issue-card][data-issue-id="${id}"]`)!;
const titleBtn = (name: string) => screen.getByRole("button", { name });
const selection = () => screen.queryByTestId("selection")?.textContent ?? null;

async function mountBoard(url = "/board") {
  nav.reset(url);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const utils = render(
    <QueryClientProvider client={client}>
      <BoardView />
    </QueryClientProvider>,
  );
  await screen.findByRole("button", { name: "Alpha" });
  return utils;
}

beforeEach(() => {
  window.localStorage.clear();
  resetTaskPanelMemory();
  Object.values(api).forEach((m) => m.mockReset());
  api.getBoard.mockResolvedValue(board);
  api.getIssueEvents.mockResolvedValue([]);
  api.listIssues.mockResolvedValue([alpha, beta, gamma]);
  api.getIssue.mockImplementation(async (id: string) => {
    const found = [alpha, beta, gamma].find((i) => i.id === id);
    if (!found) throw failure(404, "not found");
    return found;
  });
  api.transitionIssue.mockImplementation(async (id: string, to: string) => ({
    ...[alpha, beta, gamma].find((i) => i.id === id)!,
    state: to,
  }));
  api.listIssuePulls.mockResolvedValue([]);
  runs.getRun.mockReset().mockResolvedValue({ run: { id: "run-9", status: "finished" } });
});
afterEach(cleanup);

describe("board — opening the panel (FT-2)", () => {
  it("opens from a click on the title, selecting the card", async () => {
    await mountBoard();
    fireEvent.click(titleBtn("Alpha"));
    expect(await screen.findByRole("complementary", { name: "Alpha" })).toBeTruthy();
    expect(params().get("issue")).toBe("native:aaaa");
    expect(selection()).toBe("1 selected");
  });

  it("opens from a click anywhere else on the card", async () => {
    await mountBoard();
    fireEvent.click(cardEl("native:bbbb"));
    expect(await screen.findByRole("complementary", { name: "Beta" })).toBeTruthy();
    expect(params().get("issue")).toBe("native:bbbb");
  });

  it("opens from a double click", async () => {
    await mountBoard();
    fireEvent.doubleClick(cardEl("native:aaaa"));
    expect(await screen.findByRole("complementary", { name: "Alpha" })).toBeTruthy();
  });

  it("opens from Enter or e on the selected card, and moves the focus to the panel", async () => {
    await mountBoard();
    fireEvent.click(cardEl("native:aaaa"), { ctrlKey: true }); // selection only
    expect(screen.queryByRole("complementary")).toBeNull();
    expect(selection()).toBe("1 selected");
    fireEvent.keyDown(document.body, { key: "e" });
    const panel = await screen.findByRole("complementary", { name: "Alpha" });
    await waitFor(() => expect(document.activeElement).toBe(panel));
  });

  it.each(["e", "Enter"])(
    "opens the panel from %s with the description rendered, not in its editor",
    async (key) => {
      await mountBoard();
      fireEvent.click(cardEl("native:aaaa"), { ctrlKey: true });
      fireEvent.keyDown(document.body, { key });
      const panel = await screen.findByRole("complementary", { name: "Alpha" });
      expect(await within(panel).findByRole("button", { name: "Edit description" })).toBeTruthy();
      expect(within(panel).queryByRole("textbox", { name: "Description" })).toBeNull();
      expect(document.activeElement).toBe(panel);
    },
  );

  it("opening by mouse leaves the focus on the board", async () => {
    await mountBoard();
    titleBtn("Alpha").focus();
    fireEvent.click(titleBtn("Alpha"));
    const panel = await screen.findByRole("complementary", { name: "Alpha" });
    expect(panel.contains(document.activeElement)).toBe(false);
  });

  it("a click-open after an Enter-open and an Esc does not take the focus", async () => {
    await mountBoard();
    fireEvent.click(cardEl("native:aaaa"), { ctrlKey: true });
    fireEvent.keyDown(document.body, { key: "e" });
    const panel = await screen.findByRole("complementary", { name: "Alpha" });
    await waitFor(() => expect(document.activeElement).toBe(panel));
    fireEvent.keyDown(document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
    fireEvent.click(titleBtn("Beta"));
    const next = await screen.findByRole("complementary", { name: "Beta" });
    expect(next.contains(document.activeElement)).toBe(false);
  });

  it("Ctrl/⌘ and Shift clicks only change the selection; the panel stays on its issue", async () => {
    await mountBoard();
    fireEvent.click(titleBtn("Alpha"));
    await screen.findByRole("complementary", { name: "Alpha" });
    fireEvent.click(cardEl("native:bbbb"), { ctrlKey: true });
    expect(selection()).toBe("2 selected");
    expect(params().get("issue")).toBe("native:aaaa");
    fireEvent.click(cardEl("native:cccc"), { metaKey: true });
    expect(params().get("issue")).toBe("native:aaaa");
    expect(screen.getByRole("complementary").getAttribute("aria-label")).toBe("Alpha");
  });

  it("a click on the run chip opens the run, not the panel", async () => {
    await mountBoard();
    fireEvent.click(screen.getByRole("button", { name: /last run/ }));
    expect(nav.calls[nav.calls.length - 1]?.to).toBe("/runs/run-9");
    expect(screen.queryByRole("complementary")).toBeNull();
    expect(params().get("issue")).toBeNull();
  });

  it("there is no Edit issue window: a card opens the panel, New issue stays a dialog", async () => {
    await mountBoard();
    fireEvent.click(titleBtn("Alpha"));
    await screen.findByRole("complementary", { name: "Alpha" });
    expect(screen.queryByText("Edit issue")).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.keyDown(document.body, { key: "c" });
    expect(await screen.findByRole("dialog", { name: "New issue" })).toBeTruthy();
    // The panel under the dialog stays as it was.
    expect(screen.getByRole("complementary", { hidden: true }).getAttribute("aria-label")).toBe("Alpha");
  });
});

describe("board — switching with the keys (FT-3)", () => {
  it("↓ and ↑ move the panel to the neighbour in the column and leave the focus on the board", async () => {
    await mountBoard();
    fireEvent.click(titleBtn("Alpha"));
    await screen.findByRole("complementary", { name: "Alpha" });
    fireEvent.keyDown(document.body, { key: "ArrowDown" });
    expect(await screen.findByRole("complementary", { name: "Beta" })).toBeTruthy();
    expect(params().get("issue")).toBe("native:bbbb");
    expect(selection()).toBe("1 selected");
    expect(screen.getByRole("complementary").contains(document.activeElement)).toBe(false);
    fireEvent.keyDown(document.body, { key: "ArrowUp" });
    expect(await screen.findByRole("complementary", { name: "Alpha" })).toBeTruthy();
  });

  it("→ and ← move the card to the next column and the panel stays on the same issue", async () => {
    await mountBoard();
    fireEvent.click(titleBtn("Alpha"));
    await screen.findByRole("complementary", { name: "Alpha" });
    fireEvent.keyDown(document.body, { key: "ArrowRight" });
    await waitFor(() => expect(api.transitionIssue).toHaveBeenCalledWith("native:aaaa", "ready"));
    expect(params().get("issue")).toBe("native:aaaa");
    expect(screen.getByRole("complementary").getAttribute("aria-label")).toBe("Alpha");
  });

  it("the board's keys are silent while the focus is inside the panel", async () => {
    await mountBoard();
    fireEvent.click(titleBtn("Alpha"));
    await screen.findByRole("complementary", { name: "Alpha" });
    const close = screen.getByRole("button", { name: "Close panel" });
    fireEvent.keyDown(close, { key: "Delete" });
    fireEvent.keyDown(close, { key: "Enter" });
    fireEvent.keyDown(close, { key: "ArrowDown" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByText("Delete this issue?")).toBeNull();
    expect(params().get("issue")).toBe("native:aaaa");
  });
});

describe("board — closing (FT-5)", () => {
  it("Esc from the board closes the panel and keeps the selection; the next Esc clears it", async () => {
    await mountBoard();
    fireEvent.click(titleBtn("Alpha"));
    await screen.findByRole("complementary", { name: "Alpha" });
    fireEvent.keyDown(document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
    expect(params().get("issue")).toBeNull();
    expect(selection()).toBe("1 selected");
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(selection()).toBeNull();
  });

  it("Esc inside the panel closes it and the focus returns to the card's title button", async () => {
    await mountBoard();
    fireEvent.click(titleBtn("Alpha"));
    const panel = await screen.findByRole("complementary", { name: "Alpha" });
    fireEvent.keyDown(within(panel).getByRole("button", { name: "Close panel" }), { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(titleBtn("Alpha")));
  });

  it("the Close panel button removes the parameter", async () => {
    await mountBoard();
    fireEvent.click(titleBtn("Alpha"));
    await screen.findByRole("complementary", { name: "Alpha" });
    fireEvent.click(screen.getByRole("button", { name: "Close panel" }));
    await waitFor(() => expect(params().get("issue")).toBeNull());
  });

  it("Delete in the panel asks, deletes and closes the panel", async () => {
    api.deleteIssue.mockResolvedValue(undefined);
    await mountBoard();
    fireEvent.click(titleBtn("Alpha"));
    const panel = await screen.findByRole("complementary", { name: "Alpha" });
    fireEvent.click(within(panel).getByRole("button", { name: "Delete" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Delete this issue?")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(api.deleteIssue).toHaveBeenCalledWith("native:aaaa"));
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
    expect(params().get("issue")).toBeNull();
  });

  it("the Delete key deletes the anchor card and closes the panel that showed it", async () => {
    api.deleteIssue.mockResolvedValue(undefined);
    await mountBoard();
    fireEvent.click(titleBtn("Alpha"));
    await screen.findByRole("complementary", { name: "Alpha" });
    fireEvent.keyDown(document.body, { key: "Delete" });
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
  });
});

describe("board — the address (FT-7)", () => {
  it("writes the full id, and every change replaces the history entry", async () => {
    await mountBoard();
    fireEvent.click(titleBtn("Alpha"));
    await screen.findByRole("complementary", { name: "Alpha" });
    fireEvent.keyDown(document.body, { key: "ArrowDown" });
    await screen.findByRole("complementary", { name: "Beta" });
    fireEvent.click(screen.getByRole("button", { name: "Close panel" }));
    await waitFor(() => expect(params().get("issue")).toBeNull());
    expect(nav.calls.length).toBeGreaterThanOrEqual(3);
    for (const call of nav.calls) {
      expect(call.replace).toBe(true);
      expect(call.to.startsWith("/board")).toBe(true);
    }
  });

  it("opens the issue an address names, after the board loaded", async () => {
    await mountBoard("/board?issue=native:bbbb");
    expect(await screen.findByRole("complementary", { name: "Beta" })).toBeTruthy();
    expect(selection()).toBe("1 selected");
    expect(cardEl("native:bbbb").className).toContain("ring-1");
  });

  it("rewrites an address spelled as a prefix into the full id", async () => {
    api.getIssue.mockImplementation(async () => beta);
    await mountBoard("/board?issue=native:bb");
    await waitFor(() => expect(params().get("issue")).toBe("native:bbbb"));
    expect(nav.calls[nav.calls.length - 1]?.replace).toBe(true);
  });

  it("404: the board without a panel, the parameter removed, 'Issue <value> does not exist'", async () => {
    await mountBoard("/board?issue=native:zzzz");
    expect(await screen.findByText("Issue native:zzzz does not exist")).toBeTruthy();
    expect(screen.queryByRole("complementary")).toBeNull();
    expect(params().get("issue")).toBeNull();
  });

  it("400: 'Issue id <value> matches more than one issue'", async () => {
    api.getIssue.mockRejectedValue(failure(400, "ambiguous"));
    await mountBoard("/board?issue=native:9c2f");
    expect(
      await screen.findByText("Issue id native:9c2f matches more than one issue"),
    ).toBeTruthy();
    expect(screen.queryByRole("complementary")).toBeNull();
    expect(params().get("issue")).toBeNull();
  });

  it("any other failure: the panel in its error state with Retry, the address kept", async () => {
    api.getIssue.mockRejectedValueOnce(failure(500, "disk full"));
    await mountBoard("/board?issue=native:aaaa");
    expect(await screen.findByText(/Could not load this issue: disk full/)).toBeTruthy();
    expect(params().get("issue")).toBe("native:aaaa");
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(screen.queryByText(/Could not load this issue/)).toBeNull());
    expect(screen.getByLabelText(/^Title/)).toBeTruthy();
  });

  it("focus + issue: the issue opens, the card of `focus` is selected, `focus` is removed and `issue` stays", async () => {
    await mountBoard("/board?focus=native:bbbb&issue=native:aaaa");
    expect(await screen.findByRole("complementary", { name: "Alpha" })).toBeTruthy();
    await waitFor(() => expect(params().get("focus")).toBeNull());
    expect(params().get("issue")).toBe("native:aaaa");
    expect(selection()).toBe("1 selected");
    expect(cardEl("native:bbbb").className).toContain("ring-1");
    expect(cardEl("native:aaaa").className).not.toContain("ring-1");
  });

  it("focus alone selects the card and removes only itself from the address", async () => {
    await mountBoard("/board?focus=native:bbbb");
    await waitFor(() => expect(params().get("focus")).toBeNull());
    expect(cardEl("native:bbbb").className).toContain("ring-1");
    expect(screen.queryByRole("complementary")).toBeNull();
  });

  it("leaves the parameter alone while the board loads or shows an error", async () => {
    api.getBoard.mockRejectedValue(failure(500, "no board"));
    nav.reset("/board?issue=native:aaaa");
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <BoardView />
      </QueryClientProvider>,
    );
    await waitFor(() => expect(api.getBoard).toHaveBeenCalled());
    await act(async () => {
      await Promise.resolve();
    });
    expect(params().get("issue")).toBe("native:aaaa");
    expect(screen.queryByRole("complementary")).toBeNull();
    expect(api.getIssue).not.toHaveBeenCalled();
    expect(api.getIssueEvents).not.toHaveBeenCalled();
  });
});

describe("board — no extra requests without the panel (NFT-3)", () => {
  it("opening the board asks for no issue, no events and no run of any card", async () => {
    await mountBoard();
    await act(async () => {
      await Promise.resolve();
    });
    expect(api.getIssue).not.toHaveBeenCalled();
    expect(api.getIssueEvents).not.toHaveBeenCalled();
    expect(runs.getRun).not.toHaveBeenCalled();
    expect(api.listIssues).toHaveBeenCalledTimes(1);
    expect(api.getBoard).toHaveBeenCalledTimes(1);
  });
});
