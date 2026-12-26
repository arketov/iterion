// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { setupMatchMedia } from "@/__tests__/a11y/axeHelpers";
import { ApiError } from "@/api/client";
import type { NativeBoard, NativeIssue } from "@/api/native";
import type { PipelineTaskCardResponse } from "@/api/pipelineBoards";
import type { RunHeader } from "@/api/runs";

import { CurrentRunBlock } from "./CurrentRun";
import { PanelContext, type PanelContextValue } from "./panelContext";
import TaskPanel, { resetTaskPanelMemory, type TaskPanelProps } from "./TaskPanel";

// The "Current run" / "No current run" blocks of the task panel and the card
// poll that names the current run
// (docs/features/board-panel-run-actions/screens/current-run.md, "Проверка").

setupMatchMedia();

const api = vi.hoisted(() => ({
  getIssue: vi.fn(),
  getIssueEvents: vi.fn(),
  patchIssue: vi.fn(),
}));
vi.mock("@/api/native", () => api);

const cards = vi.hoisted(() => ({ get: vi.fn() }));
vi.mock("@/api/pipelineBoards", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/pipelineBoards")>()),
  getPipelineTaskCard: (id: string) => cards.get(id),
}));

const runs = vi.hoisted(() => ({ getRun: vi.fn() }));
vi.mock("@/api/runs", () => ({
  getRun: (id: string) => runs.getRun(id),
  discardRunBranch: vi.fn(),
  getRunChildren: vi.fn().mockResolvedValue([]),
}));
vi.mock("@/components/Runs/BranchDiffModal", () => ({ default: () => null }));
vi.mock("@/components/Runs/conversation/HumanPromptForm", () => ({
  default: ({ runId }: { runId: string }) => <input aria-label={`Answer field of ${runId}`} />,
}));
vi.mock("@/hooks/useActiveRepo", () => ({
  useActiveRepo: () => ({ activeRepo: null, overview: false, repos: [], enabled: false }),
}));
vi.mock("@/store/bots", () => ({
  useAllBots: () => [],
  useBotsStore: (sel: (s: { error: null; fetch: () => void }) => unknown) =>
    sel({ error: null, fetch: () => {} }),
}));
vi.mock("../BotPicker", () => ({ BotPicker: () => null }));

const board = {
  states: [
    { name: "ready", display: "Ready" },
    { name: "review", display: "Review" },
  ],
  fields: [],
} as unknown as NativeBoard;

const issue = (partial: Partial<NativeIssue> = {}): NativeIssue => ({
  id: "native:aaaa",
  title: "Fix the login",
  state: "review",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...partial,
});

const history = (...ids: string[]) =>
  ids.map((id, i) => ({ run_id: id, at: `2026-07-13T1${i}:00:00Z` }));

// What GET /api/runs/{id} answers, as far as the panel reads it.
const snapshot = (id: string, over: Partial<RunHeader> = {}) => ({
  run: {
    id,
    status: "finished",
    workflow_name: "wf",
    created_at: "2026-12-26T14:32:00Z",
    active_duration_ms: 0,
    ...over,
  },
  executions: [],
  last_seq: 0,
});

// records answers each run id with its own record; an unknown id is a 404.
function records(byId: Record<string, Partial<RunHeader>>) {
  runs.getRun.mockImplementation(async (id: string) => {
    const over = byId[id];
    if (!over) throw new ApiError(404, "API error 404: run not found");
    return snapshot(id, over);
  });
}

const cardAnswer = (current_run_id: string): PipelineTaskCardResponse => ({
  card: { kind: "task", column_id: "opened", issue_id: "native:aaaa" },
  current_run_id,
});

const answers = (current_run_id: string) => cards.get.mockResolvedValue(cardAnswer(current_run_id));

const noCardRoute = () =>
  cards.get.mockRejectedValue(new ApiError(404, "API error 404: no such API endpoint"));

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

function mount(data: NativeIssue = issue(), others: NativeIssue[] = []) {
  api.getIssue.mockImplementation(async (id: string) => {
    const found = [data, ...others].find((i) => i.id === id);
    if (!found) throw new ApiError(404, "API error 404: issue not found");
    return found;
  });
  const props: TaskPanelProps = {
    issueId: data.id,
    seed: null,
    board,
    boardIssues: [data, ...others],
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
  const tree = (p: TaskPanelProps) => (
    <QueryClientProvider client={client}>
      <TaskPanel {...p} />
    </QueryClientProvider>
  );
  const utils = render(tree(props));
  return {
    ...utils,
    update: (next: Partial<TaskPanelProps>) => utils.rerender(tree({ ...props, ...next })),
  };
}

const loaded = () => screen.findByDisplayValue("Fix the login");
const block = () => screen.findByTestId("current-run");
// Before asserting that something is absent: the card was asked for and its
// answer has had the time to render.
const cardAnswered = async () => {
  await waitFor(() => expect(cards.get).toHaveBeenCalled());
  await act(() => new Promise<void>((resolve) => setTimeout(resolve, 30)));
};

// Under fake timers: let `ms` pass, with the requests and renders it brings.
const tick = (ms = 20) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
const settle = async () => {
  for (let i = 0; i < 4; i++) await tick(5);
};

function setTabVisibility(state: "hidden" | "visible") {
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => state });
  document.dispatchEvent(new Event("visibilitychange", { bubbles: true }));
}

beforeEach(() => {
  window.localStorage.clear();
  resetTaskPanelMemory();
  api.getIssue.mockReset();
  api.getIssueEvents.mockReset().mockResolvedValue([]);
  api.patchIssue.mockReset();
  cards.get.mockReset();
  runs.getRun.mockReset();
  records({});
  answers("");
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  Reflect.deleteProperty(document, "visibilityState");
});

describe("task panel — 'Current run'", () => {
  it.each([
    ["queued", "Queued"],
    ["running", "running"],
    ["paused_waiting_human", "Paused — input needed"],
    ["paused_operator", "Paused — operator"],
    ["finished", "finished"],
    ["failed", "failed"],
    ["failed_resumable", "Failed — resumable"],
    ["cancelled", "cancelled"],
  ] as const)("shows the badge of a %s run", async (status, label) => {
    records({ "run-1": { status } });
    answers("run-1");
    mount(issue({ last_run_id: "run-1" }));
    await loaded();
    expect(await within(await block()).findByText(label)).toBeTruthy();
  });

  it("lists the bot, the start, the duration, the cost and the link to the run console", async () => {
    records({
      "run-1": {
        bundle_name: "implement-feature",
        bundle_display_name: "Implement feature",
        active_duration_ms: 83_000,
        checkpoint: { budget_cost_usd: 0.25, cost_usd_total: 9 },
      },
    });
    answers("run-1");
    mount(issue({ last_run_id: "run-1" }));
    await loaded();
    const run = within(await block());
    expect(await run.findByText("Implement feature")).toBeTruthy();
    expect(run.getByText("1m23s")).toBeTruthy();
    expect(run.getByText("$0.250")).toBeTruthy();
    expect(run.getByRole("heading", { level: 3, name: "Current run" })).toBeTruthy();
    expect(screen.getByTestId("current-run").querySelector("time")?.getAttribute("datetime")).toBe(
      "2026-12-26T14:32:00Z",
    );
    expect(run.getByRole("link", { name: "View run" }).getAttribute("href")).toBe("/runs/run-1");
  });

  it("shows '—' for a bot, a start, a duration and a cost the record does not carry, and never '$0'", async () => {
    records({
      "run-1": {
        workflow_name: "",
        created_at: "0001-01-01T00:00:00Z",
        checkpoint: { budget_cost_usd: 0, cost_usd_total: 0 },
      },
    });
    answers("run-1");
    mount(issue({ last_run_id: "run-1" }));
    await loaded();
    const run = within(await block());
    await run.findByText("finished");
    expect(run.getAllByText("—")).toHaveLength(4);
    expect(screen.getByTestId("current-run").textContent).not.toContain("$0");
  });

  it("takes status, code and error of an ended pointer run from the task, then follows the record once it runs again", async () => {
    vi.useFakeTimers();
    records({ "run-1": { status: "failed", error: "from the record", failure_code: "TIMEOUT" } });
    answers("run-1");
    mount(
      issue({
        last_run_id: "run-1",
        last_run_status: "failed",
        last_run_error: "from the task",
        last_run_error_code: "RATE_LIMITED",
      }),
    );
    await settle();
    const run = within(screen.getByTestId("current-run"));
    expect(run.getByText("failed")).toBeTruthy();
    expect(run.getByText("from the task")).toBeTruthy();
    expect(run.getByText("RATE_LIMITED")).toBeTruthy();
    expect(run.getByText(/provider rate limit/)).toBeTruthy();
    expect(run.queryByText("from the record")).toBeNull();

    // Continued outside the panel: seen within one poll period.
    records({ "run-1": { status: "running" } });
    await tick(5000);
    await settle();
    expect(run.getByText("running")).toBeTruthy();
    expect(run.queryByText("from the task")).toBeNull();
    expect(run.queryByText("RATE_LIMITED")).toBeNull();
  });

  it("reads a pointer run without last_run_status from its record, the code taken from the error text", async () => {
    records({ "run-1": { status: "failed", error: "[BUDGET_EXCEEDED] cap reached" } });
    answers("");
    mount(issue({ last_run_id: "run-1" }));
    await loaded();
    const run = within(await block());
    expect(await run.findByText("failed")).toBeTruthy();
    expect(run.getByText("BUDGET_EXCEEDED")).toBeTruthy();
    expect(run.getByText("[BUDGET_EXCEEDED] cap reached")).toBeTruthy();
    expect(run.getByText(/Budget overrides/)).toBeTruthy();
  });

  it("shows a newer unfinished run, not the task's outcome fields of the pointer's run", async () => {
    records({
      "run-1": { status: "failed" },
      "run-2": {
        status: "running",
        bundle_display_name: "Fixer",
        checkpoint: { cost_usd_total: 1.5 },
      },
    });
    answers("run-2");
    mount(
      issue({
        last_run_id: "run-1",
        last_run_status: "failed",
        last_run_error: "old boom",
        runs: history("run-1"),
      }),
    );
    await loaded();
    // The block shows the pointer's run until the card names the newer one.
    expect(await screen.findByText("Fixer")).toBeTruthy();
    const run = within(screen.getByTestId("current-run"));
    expect(run.getByText("running")).toBeTruthy();
    expect(run.getByText("$1.50")).toBeTruthy();
    expect(run.queryByText("old boom")).toBeNull();
    expect(run.getByRole("link", { name: "View run" }).getAttribute("href")).toBe("/runs/run-2");
  });

  it("shows the unfinished run of a task whose pointer is empty", async () => {
    records({ "run-2": { status: "queued" } });
    answers("run-2");
    mount(issue({ runs: history("run-1") }));
    await loaded();
    expect(await within(await block()).findByText("Queued")).toBeTruthy();
    expect(screen.queryByTestId("no-current-run")).toBeNull();
  });

  it("shows neither block to a task that never ran", async () => {
    mount();
    await loaded();
    await cardAnswered();
    expect(screen.queryByTestId("current-run")).toBeNull();
    expect(screen.queryByTestId("no-current-run")).toBeNull();
    expect(runs.getRun).not.toHaveBeenCalled();
  });

  it("shows a growing duration for a running run in its first window, not '0s'", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-12-26T14:32:10Z"));
    records({
      "run-1": {
        status: "running",
        active_duration_ms: 0,
        current_run_start: "2026-12-26T14:32:00Z",
      },
    });
    answers("run-1");
    mount(issue({ last_run_id: "run-1" }));
    await settle();
    const run = within(screen.getByTestId("current-run"));
    expect(run.getByText("10s")).toBeTruthy();
    await tick(5000);
    await settle();
    expect(run.getByText("15s")).toBeTruthy();
  });

  it("drops 'View run' and stops asking when the record answers 404, keeping the task's status", async () => {
    vi.useFakeTimers();
    answers("run-gone");
    mount(issue({ last_run_id: "run-gone", last_run_status: "failed" }));
    await settle();
    const run = within(screen.getByTestId("current-run"));
    expect(run.getByText("failed")).toBeTruthy();
    expect(run.queryByRole("link", { name: "View run" })).toBeNull();
    const asked = runs.getRun.mock.calls.length;
    await tick(15_000);
    expect(runs.getRun.mock.calls.length).toBe(asked);
  });

  it("asks again every period after a failed record request, showing the task's fields meanwhile", async () => {
    vi.useFakeTimers();
    runs.getRun.mockRejectedValue(new ApiError(500, "API error 500: boom"));
    answers("run-1");
    mount(issue({ last_run_id: "run-1", last_run_status: "cancelled" }));
    await settle();
    const run = within(screen.getByTestId("current-run"));
    expect(run.getByText("cancelled")).toBeTruthy();
    expect(run.getByRole("link", { name: "View run" })).toBeTruthy();
    // Past the request's own retries: the period still asks.
    await tick(5000);
    records({ "run-1": { status: "cancelled", bundle_name: "back again" } });
    await tick(5000);
    await settle();
    expect(run.getByText("back again")).toBeTruthy();
  });
});

describe("task panel — 'No current run'", () => {
  it("names the runs in history, shows nothing of the dropped run and opens the focused feed", async () => {
    records({
      "run-1": { status: "failed", error: "dropped boom", checkpoint: { cost_usd_total: 2 } },
    });
    answers("");
    mount(issue({ state: "ready", runs: history("run-1") }));
    await loaded();
    const none = within(await screen.findByTestId("no-current-run"));
    expect(none.getByRole("heading", { level: 3, name: "No current run" })).toBeTruthy();
    expect(screen.queryByTestId("current-run")).toBeNull();
    expect(screen.queryByText("failed")).toBeNull();
    expect(screen.queryByText("dropped boom")).toBeNull();
    expect(screen.queryByText("$2.00")).toBeNull();

    fireEvent.click(none.getByRole("button", { name: "Runs in history: 1" }));
    expect(screen.getByRole("tab", { name: "Activity" }).getAttribute("aria-selected")).toBe("true");
    const feed = await screen.findByRole("region", { name: "Activity" });
    await waitFor(() => expect(document.activeElement).toBe(feed));
    expect(await within(feed).findByText("failed")).toBeTruthy();
  });

  it("gives way to 'Current run' when a poll names a new unfinished run", async () => {
    vi.useFakeTimers();
    records({ "run-2": { status: "running" } });
    answers("");
    mount(issue({ runs: history("run-1") }));
    await settle();
    expect(screen.getByTestId("no-current-run")).toBeTruthy();
    answers("run-2");
    await tick(5000);
    await settle();
    expect(screen.queryByTestId("no-current-run")).toBeNull();
    expect(within(screen.getByTestId("current-run")).getByText("running")).toBeTruthy();
  });
});

describe("task panel — a card that was not received", () => {
  it("still shows the run of the pointer, and does not call the task deleted", async () => {
    records({ "run-1": { status: "finished" } });
    noCardRoute();
    mount(issue({ last_run_id: "run-1" }));
    await loaded();
    expect(await within(await block()).findByText("finished")).toBeTruthy();
    expect(screen.queryByText("This issue was deleted")).toBeNull();
  });

  it("shows neither block for an empty pointer, whatever the history", async () => {
    records({ "run-1": { status: "failed" } });
    noCardRoute();
    mount(issue({ runs: history("run-1") }));
    await loaded();
    await cardAnswered();
    expect(screen.queryByTestId("current-run")).toBeNull();
    expect(screen.queryByTestId("no-current-run")).toBeNull();
    // The panel never picks a run from the history.
    expect(runs.getRun).not.toHaveBeenCalled();
  });

  it("keeps the run of the last accepted answer when a later poll fails", async () => {
    vi.useFakeTimers();
    records({ "run-2": { status: "running" } });
    answers("run-2");
    mount(issue());
    await settle();
    noCardRoute();
    await tick(5000);
    await settle();
    expect(within(screen.getByTestId("current-run")).getByText("running")).toBeTruthy();
  });
});

describe("task panel — the card poll", () => {
  it("asks once every period while the panel is open, and not after it closed", async () => {
    vi.useFakeTimers();
    const panel = mount();
    await settle();
    expect(cards.get).toHaveBeenCalledTimes(1);
    expect(cards.get).toHaveBeenLastCalledWith("native:aaaa");
    await tick(5000);
    await settle();
    expect(cards.get).toHaveBeenCalledTimes(2);
    panel.unmount();
    await tick(15_000);
    expect(cards.get).toHaveBeenCalledTimes(2);
  });

  it("stops while the browser tab is hidden and reads at once when it is back", async () => {
    vi.useFakeTimers();
    mount();
    await settle();
    act(() => setTabVisibility("hidden"));
    await tick(15_000);
    expect(cards.get).toHaveBeenCalledTimes(1);
    act(() => setTabVisibility("visible"));
    await settle();
    expect(cards.get).toHaveBeenCalledTimes(2);
  });

  it("stops once the task is deleted, keeping what was read", async () => {
    vi.useFakeTimers();
    records({ "run-2": { status: "running" } });
    answers("run-2");
    mount();
    await settle();
    api.getIssue.mockRejectedValue(new ApiError(404, "API error 404: issue not found"));
    await tick(5000);
    await settle();
    expect(screen.getByText("This issue was deleted")).toBeTruthy();
    const asked = cards.get.mock.calls.length;
    await tick(15_000);
    expect(cards.get.mock.calls.length).toBe(asked);
    expect(within(screen.getByTestId("current-run")).getByText("running")).toBeTruthy();
  });

  it("never applies an answer about the task the panel has left", async () => {
    const late = deferred<PipelineTaskCardResponse>();
    records({ "run-a": { status: "running" } });
    cards.get.mockImplementation((id: string) =>
      id === "native:aaaa" ? late.promise : Promise.resolve(cardAnswer("")),
    );
    const other = issue({ id: "native:bbbb", title: "Other issue" });
    const panel = mount(issue(), [other]);
    await loaded();
    await waitFor(() => expect(cards.get).toHaveBeenCalled());
    panel.update({ issueId: "native:bbbb" });
    await screen.findByDisplayValue("Other issue");
    await act(async () => late.resolve(cardAnswer("run-a")));
    expect(screen.queryByTestId("current-run")).toBeNull();
    expect(runs.getRun).not.toHaveBeenCalled();
  });

  it("reads the card at once on the board's Refresh and drops the answer asked for before it", async () => {
    vi.useFakeTimers();
    records({
      "run-1": { status: "running", bundle_name: "first" },
      "run-2": { status: "running", bundle_name: "stale" },
      "run-3": { status: "running", bundle_name: "fresh" },
    });
    answers("run-1");
    const panel = mount();
    await settle();
    const slow = deferred<PipelineTaskCardResponse>();
    cards.get.mockReturnValueOnce(slow.promise);
    await tick(5000);
    expect(cards.get).toHaveBeenCalledTimes(2);
    answers("run-3");
    panel.update({ refreshSignal: 1 });
    await settle();
    expect(cards.get).toHaveBeenCalledTimes(3);
    await act(async () => slow.resolve(cardAnswer("run-2")));
    await settle();
    const run = within(screen.getByTestId("current-run"));
    expect(run.getByText("fresh")).toBeTruthy();
    expect(run.queryByText("stale")).toBeNull();
  });

  it("reads the card at once after the panel's own save", async () => {
    mount();
    await loaded();
    await cardAnswered();
    api.patchIssue.mockResolvedValue(issue({ title: "Fix the signup" }));
    const title = screen.getByLabelText(/^Title/);
    fireEvent.change(title, { target: { value: "Fix the signup" } });
    fireEvent.blur(title);
    await waitFor(() => expect(cards.get).toHaveBeenCalledTimes(2));
  });
});

describe("task panel — the readers of the current run", () => {
  it("asks for input of the card's run, and 'Answer' focuses its form in an entry 'runs' does not have", async () => {
    records({
      "run-1": { status: "finished" },
      "run-2": {
        status: "paused_waiting_human",
        checkpoint: {
          node_id: "approval",
          interaction_id: "run-2_approval",
          interaction_questions: { q: "ok?" },
        },
      },
    });
    answers("run-2");
    mount(issue({ last_run_id: "run-1", runs: history("run-1") }));
    await loaded();
    expect(await screen.findByText("This issue is waiting for your input.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Answer" }));
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByLabelText("Answer field of run-2")),
    );
    const entries = Array.from(document.querySelectorAll("[data-run-entry]")).map((n) =>
      n.getAttribute("data-run-entry"),
    );
    expect(entries).toEqual(["run-1", "run-2"]);
  });

  it("shows 'Dispatcher gave up' for a stamp naming the card's run, and not for the pointer's old one", async () => {
    records({ "run-1": {}, "run-2": {} });
    answers("run-2");
    const stamp = (run_id: string) => ({ state: "review", run_id, attempts: 3 });
    mount(issue({ last_run_id: "run-1", gave_up: stamp("run-2") }));
    expect(
      await screen.findByText("The dispatcher gave up on this issue after 3 attempts."),
    ).toBeTruthy();
    cleanup();
    mount(issue({ last_run_id: "run-1", gave_up: stamp("run-1") }));
    await loaded();
    await waitFor(() => expect(screen.queryByTestId("gave-up")).toBeNull());
  });
});

describe("the place of the run actions", () => {
  const actions = <button type="button">Close</button>;

  function renderBlock(over: Partial<PanelContextValue>) {
    const value = {
      issue: issue(),
      cardRunId: null,
      currentRunId: "",
      currentRun: null,
      currentRunMissing: false,
      currentRunReadAt: 0,
      showActivity: vi.fn(),
      ...over,
    } as unknown as PanelContextValue;
    return render(
      <PanelContext.Provider value={value}>
        <CurrentRunBlock actions={actions} />
      </PanelContext.Provider>,
    );
  }

  it("is the last row of 'Current run'", () => {
    renderBlock({
      issue: issue({ last_run_id: "run-1", last_run_status: "failed" }),
      currentRunId: "run-1",
    });
    const run = screen.getByTestId("current-run");
    expect(run.lastElementChild).toBe(screen.getByRole("button", { name: "Close" }));
  });

  it("is under 'No current run'", () => {
    renderBlock({ issue: issue({ runs: history("run-1") }), cardRunId: "" });
    const none = screen.getByTestId("no-current-run");
    expect(none.lastElementChild).toBe(screen.getByRole("button", { name: "Close" }));
  });

  it("stands alone when there is neither block", () => {
    renderBlock({ cardRunId: "" });
    expect(screen.getByRole("button", { name: "Close" })).toBeTruthy();
    expect(screen.queryByRole("heading")).toBeNull();
  });
});
