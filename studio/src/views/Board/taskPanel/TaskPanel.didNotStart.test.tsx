// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { setupMatchMedia } from "@/__tests__/a11y/axeHelpers";
import { ApiError } from "@/api/client";
import type { RetryView } from "@/api/dispatcher";
import type { LaunchFailure, NativeBoard, NativeIssue } from "@/api/native";
import type { PipelineTaskCard } from "@/api/pipelineBoards";

import TaskPanel, { resetTaskPanelMemory, type TaskPanelProps } from "./TaskPanel";

// "Did not start", "Retry launch", "Open log" and "Dispatcher gave up"
// (docs/features/board-panel-run-actions/screens/did-not-start.md, "Проверка").

setupMatchMedia();

const api = vi.hoisted(() => ({
  getIssue: vi.fn(),
  getIssueEvents: vi.fn(),
  patchIssue: vi.fn(),
  commentIssue: vi.fn(),
  listIssuePulls: vi.fn(),
}));
vi.mock("@/api/native", () => api);

const pipeline = vi.hoisted(() => ({
  getPipelineTaskCard: vi.fn(),
  markPipelineTaskReady: vi.fn(),
  resetPipelineTask: vi.fn(),
  closePipelineTask: vi.fn(),
}));
vi.mock("@/api/pipelineBoards", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/pipelineBoards")>()),
  ...pipeline,
}));

const dispatcher = vi.hoisted(() => ({ retryNow: vi.fn(), getState: vi.fn() }));
vi.mock("@/api/dispatcher", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/dispatcher")>()),
  ...dispatcher,
}));

const runs = vi.hoisted(() => ({ getRun: vi.fn() }));
vi.mock("@/api/runs", () => ({
  getRun: (id: string) => runs.getRun(id),
  pauseRun: vi.fn(),
  resumeRun: vi.fn(),
  discardRunBranch: vi.fn(),
  getRunChildren: vi.fn().mockResolvedValue([]),
}));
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
vi.mock("../BotPicker", () => ({ BotPicker: () => null }));

const TASK = "native:aaaa";
const LOG = "/home/dev/.iterion/dispatcher/dispatcher.log";

const board = {
  states: [
    { name: "inbox", display: "Inbox" },
    { name: "backlog", display: "Backlog" },
    { name: "ready", display: "Ready" },
    { name: "waiting_deps", display: "Waiting on dependencies" },
    { name: "review", display: "Review" },
    { name: "blocked", display: "Blocked", terminal: true },
  ],
  fields: [],
} as unknown as NativeBoard;

const issue = (partial: Partial<NativeIssue> = {}): NativeIssue => ({
  id: TASK,
  title: "Fix the login",
  state: "blocked",
  bot: "implement",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...partial,
});

const other = issue({ id: "native:bbbb", title: "Other issue", state: "review" });

const failure = (at: string, over: Partial<LaunchFailure> = {}): LaunchFailure => ({
  at,
  hook: "after_create",
  exit_code: 128,
  error: "hook after_create: exit status 128",
  stderr: "Cloning into '.'...\nfatal: repository not found",
  run_id: `attempt-${at}`,
  log_path: LOG,
  ...over,
});
const hookFailures = () => [
  failure("2026-12-26T14:00:00Z"),
  failure("2026-12-26T14:20:00Z"),
  failure("2026-12-26T14:41:00Z", { run_id: "attempt-last" }),
];
const launchGiveUp = { state: "blocked", launch: true, attempts: 5, reason: "spend cap" };
const refusalLedger = {
  attempts: 3,
  last_at: "2026-12-26T14:55:00Z",
  not_before: "2999-01-01T00:00:00Z",
  last_reason: "refused: spend cap\nspent $500\nraise the cap\nrequest id: req_1\nno run was created",
};

const retryEntry = { issue_id: TASK, identifier: "aaaa", attempt: 2, due_at: "2999-01-01T00:00:00Z" };
const queue = new Map<string, RetryView>([[TASK, retryEntry]]);

const noRunCard: PipelineTaskCard = { kind: "task", column_id: "opened", issue_id: TASK };
const failedRunCard: PipelineTaskCard = {
  kind: "run",
  column_id: "closed",
  issue_id: TASK,
  issue_state: "blocked",
  run_id: "run-1",
  status: "failed",
  failed: true,
};

const refused = (status: number, detail = "") =>
  new ApiError(status, `API error ${status}: ${detail}`, undefined, detail);

function deferred<T = unknown>() {
  let settleWith!: (v: T) => void;
  let refuseWith!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    settleWith = res;
    refuseWith = rej;
  });
  return { promise, resolve: settleWith, reject: refuseWith };
}

// The task as the server holds it now: a test changes it to play an outcome.
let server: NativeIssue;
const clearedInto = (state: string) => {
  server = issue({ state });
};

const cardAnswers = (card: PipelineTaskCard) =>
  pipeline.getPipelineTaskCard.mockImplementation(async (id: string) =>
    id === card.issue_id
      ? { card, current_run_id: card.run_id ?? "" }
      : { card: { ...noRunCard, issue_id: id }, current_run_id: "" },
  );

function mount(data: NativeIssue = issue(), over: Partial<TaskPanelProps> = {}) {
  server = data;
  api.getIssue.mockImplementation(async (id: string) => {
    if (id === TASK) return server;
    if (id === other.id) return other;
    throw refused(404, "not found");
  });
  let props: TaskPanelProps = {
    issueId: TASK,
    seed: null,
    board,
    boardIssues: [data, other],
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
    onRunActionSettled: vi.fn(),
    transition: vi.fn().mockResolvedValue(true),
    dispatchIssue: vi.fn().mockResolvedValue(true),
    deleteIssue: vi.fn().mockResolvedValue(true),
    ...over,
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
    props,
    update: (next: Partial<TaskPanelProps>) => {
      props = { ...props, ...next };
      utils.rerender(tree(props));
    },
    // What the next poll does: the issue is read again.
    poll: async () => {
      const reads = api.getIssue.mock.calls.length;
      props = { ...props, refreshSignal: props.refreshSignal + 1 };
      utils.rerender(tree(props));
      await waitFor(() => expect(api.getIssue.mock.calls.length).toBeGreaterThan(reads));
      await settle();
    },
  };
}

const settle = () => act(() => new Promise<void>((resolve) => setTimeout(resolve, 30)));
// The panel has the issue and the card route has answered.
const loaded = async () => {
  await screen.findByDisplayValue("Fix the login");
  await waitFor(() => expect(pipeline.getPipelineTaskCard).toHaveBeenCalled());
  await settle();
};
const block = () => screen.getByTestId("launch-failures-section");
const noBlock = () => screen.queryByTestId("launch-failures-section");
const gaveUpBlock = () => screen.queryByTestId("gave-up");
const rows = () => within(block()).getAllByTestId("launch-failure");
const retryLaunch = () => screen.queryByRole("button", { name: "Retry launch" });
const pressRetryLaunch = () =>
  fireEvent.click(screen.getByRole("button", { name: "Retry launch" }));
const fromZeroIn = (el: HTMLElement) =>
  within(el).queryByRole("button", { name: "Retry from zero" }) as HTMLButtonElement | null;
const letsGo = () => screen.queryByRole("button", { name: /Let's go/ });
const strip = async () => (await screen.findByRole("alert")).textContent ?? "";
const PAUSED_NOTICE = "The retry is queued — it runs after you resume the dispatcher.";
const times = (el: HTMLElement) =>
  [...el.querySelectorAll("time")].map((t) => t.getAttribute("datetime"));
// Radix switches a tab on the mouse going down, not on the click alone.
function openTab(name: "Details" | "Activity") {
  const tab = screen.getByRole("tab", { name });
  fireEvent.mouseDown(tab, { button: 0 });
  fireEvent.click(tab);
  expect(tab.getAttribute("aria-selected")).toBe("true");
}
const openLog = (row: HTMLElement) =>
  fireEvent.click(within(row).getByRole("button", { name: "Open log" }));

const writeText = vi.fn();
const fetchSpy = vi.fn();

beforeEach(() => {
  window.localStorage.clear();
  resetTaskPanelMemory();
  Object.values(api).forEach((m) => m.mockReset());
  api.getIssueEvents.mockResolvedValue([]);
  api.listIssuePulls.mockResolvedValue([]);
  Object.values(pipeline).forEach((m) => m.mockReset().mockResolvedValue(undefined));
  dispatcher.getState.mockReset();
  dispatcher.retryNow
    .mockReset()
    .mockResolvedValue({ issue_id: TASK, status: "due", paused: false });
  runs.getRun.mockReset().mockImplementation(async (id: string) => ({
    run: { id, status: "failed", workflow_name: "wf", created_at: "2026-12-26T11:00:00Z" },
    executions: [],
    last_seq: 0,
  }));
  cardAnswers(noRunCard);
  writeText.mockReset().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  // Never answers: a request made through it would only be counted.
  fetchSpy.mockReset().mockReturnValue(new Promise(() => {}));
  vi.stubGlobal("fetch", fetchSpy);
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("task panel — 'Did not start' rows", () => {
  it("shows one row of identical refusals: title, attempts, last time, shell, lines, log path", async () => {
    mount(
      issue({
        launch_failures: [
          ...hookFailures().slice(0, 2),
          failure("2026-12-26T14:41:00Z", {
            shell: "sh",
            shell_path: "/usr/bin/sh",
            shell_source: "default",
          }),
        ],
      }),
    );
    await loaded();
    expect(within(block()).getByRole("heading", { name: "Did not start" })).toBeTruthy();
    expect(rows()).toHaveLength(1);
    const text = rows()[0]!.textContent;
    expect(text).toContain("did not start: after_create hook, exit code 128");
    expect(text).toContain("3 attempts");
    expect(text).toContain("Shell: sh /usr/bin/sh, platform default");
    expect(text).toContain("fatal: repository not found");
    expect(text).toContain(`Log:${LOG}`);
    expect(times(rows()[0]!)).toEqual(["2026-12-26T14:41:00Z"]);
    expect(within(rows()[0]!).queryByRole("button", { name: /full error/ })).toBeNull();
  });

  it("names a refusal without a hook 'did not start', and one without an exit code", async () => {
    mount(
      issue({
        launch_failures: [
          failure("2026-12-26T10:00:00Z", { hook: undefined, exit_code: undefined }),
          failure("2026-12-26T11:00:00Z", { hook: "before_run", exit_code: undefined }),
        ],
      }),
    );
    await loaded();
    expect(rows()[0]!.textContent).toContain(
      "did not start: before_run hook (no exit code: could not start or timed out)",
    );
    expect(rows()[1]!.textContent).toMatch(/^did not start1 attempt/);
    expect(rows()[1]!.textContent).not.toContain("exit code");
  });

  it("shows the output as text, never as markup", async () => {
    mount(
      issue({
        launch_failures: [failure("2026-12-26T10:00:00Z", { stderr: "<img src=x> **bold**" })],
      }),
    );
    await loaded();
    expect(rows()[0]!.textContent).toContain("<img src=x> **bold**");
    expect(rows()[0]!.querySelector("img")).toBeNull();
  });

  it("shows neither block while the issue is loading or has nothing to say", async () => {
    mount(issue({ state: "review" }));
    expect(noBlock()).toBeNull();
    await loaded();
    expect(noBlock()).toBeNull();
    expect(gaveUpBlock()).toBeNull();
    expect(retryLaunch()).toBeNull();
  });
});

describe("task panel — 'Open log'", () => {
  it("opens the whole error and stderr of the last record in place, without a request", async () => {
    mount(
      issue({
        launch_failures: [
          failure("2026-12-26T10:00:00Z", { stderr: "old output" }),
          failure("2026-12-26T11:00:00Z", {
            run_id: "attempt-last",
            stderr: "line 1\nline 2\nline 3\nline 4",
          }),
        ],
      }),
    );
    await loaded();
    expect(rows()[0]!.textContent).not.toContain("line 1");
    const reads = [api.getIssue.mock.calls.length, fetchSpy.mock.calls.length];
    const path = window.location.pathname;

    openLog(rows()[0]!);
    const toggle = within(rows()[0]!).getByRole("button", { name: "Hide log" });
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    const log = document.getElementById(toggle.getAttribute("aria-controls")!)!;
    expect(log.textContent).toContain("hook after_create: exit status 128");
    expect(log.textContent).toContain("line 1\nline 2\nline 3\nline 4");
    expect(log.textContent).toContain("Attempt id attempt-last — no run was created under it.");
    expect(rows()[0]!.textContent).not.toContain("old output");
    await settle();
    expect([api.getIssue.mock.calls.length, fetchSpy.mock.calls.length]).toEqual(reads);
    expect(window.location.pathname).toBe(path);

    fireEvent.click(toggle);
    expect(log.textContent).toBe("");
  });

  it("copies the log path", async () => {
    mount(issue({ launch_failures: hookFailures() }));
    await loaded();
    fireEvent.click(within(block()).getByRole("button", { name: "Copy log path" }));
    expect(writeText).toHaveBeenCalledWith(LOG);
  });

  it("stays open across a poll and another tab, showing the newer output", async () => {
    const view = mount(issue({ launch_failures: hookFailures() }));
    await loaded();
    openLog(rows()[0]!);
    server = issue({
      launch_failures: [...hookFailures(), failure("2026-12-26T15:00:00Z", { stderr: "newer" })],
    });
    await view.poll();
    expect(rows()[0]!.textContent).toContain("4 attempts");
    expect(within(rows()[0]!).getByRole("button", { name: "Hide log" })).toBeTruthy();
    expect(rows()[0]!.textContent).toContain("newer");

    openTab("Activity");
    expect(noBlock()).toBeNull();
    openTab("Details");
    expect(within(rows()[0]!).getByRole("button", { name: "Hide log" })).toBeTruthy();
  });

  it("is closed again after the panel showed another task", async () => {
    const view = mount(issue({ launch_failures: hookFailures() }));
    await loaded();
    openLog(rows()[0]!);
    view.update({ issueId: other.id });
    await screen.findByDisplayValue("Other issue");
    view.update({ issueId: TASK });
    await screen.findByDisplayValue("Fix the login");
    expect(within(rows()[0]!).getByRole("button", { name: "Open log" })).toBeTruthy();
  });

  it("is not offered when there is nothing to open", async () => {
    mount(issue({ launch_failures: [failure("2026-12-26T10:00:00Z", { error: "", stderr: "" })] }));
    await loaded();
    expect(within(block()).queryByRole("button", { name: "Open log" })).toBeNull();
  });
});

describe("task panel — the refusal of the run service", () => {
  it("shows one row with the next attempt, three lines of the reason and no 'Retry launch'", async () => {
    mount(issue({ state: "ready", launch_refusal: refusalLedger }));
    await loaded();
    expect(rows()).toHaveLength(1);
    const row = rows()[0]!;
    expect(row.textContent).toContain("The launch was refused");
    expect(row.textContent).toContain("3 attempts");
    expect(row.textContent).toContain("Next attempt not before");
    expect(times(row)).toEqual(["2026-12-26T14:55:00Z", "2999-01-01T00:00:00Z"]);
    expect(row.textContent).toContain("raise the cap");
    expect(row.textContent).not.toContain("request id");
    expect(row.textContent).not.toContain("Shell:");
    expect(row.textContent).not.toContain("Log:");
    expect(retryLaunch()).toBeNull();

    openLog(row);
    expect(row.textContent).toContain(refusalLedger.last_reason);
  });

  it("once given up names no next attempt and 'Retry launch' clears both blocks", async () => {
    pipeline.markPipelineTaskReady.mockImplementation(async () => clearedInto("ready"));
    mount(issue({ launch_refusal: refusalLedger, gave_up: launchGiveUp }));
    await loaded();
    expect(block().textContent).not.toContain("Next attempt");
    expect(gaveUpBlock()!.textContent).toContain(
      "The dispatcher gave up on this issue after 5 attempts.",
    );
    expect(gaveUpBlock()!.textContent).toContain("Reason: spend cap");
    // One button for both blocks, in the row of "Did not start".
    expect(within(block()).getByRole("button", { name: "Retry launch" })).toBeTruthy();
    expect(within(gaveUpBlock()!).queryByRole("button")).toBeNull();

    pressRetryLaunch();
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(noBlock()).toBeNull());
    expect(gaveUpBlock()).toBeNull();
    expect(pipeline.markPipelineTaskReady).toHaveBeenCalledWith(TASK, true);
    expect(dispatcher.retryNow).not.toHaveBeenCalled();
  });

  it.each([undefined, "  \n "])(
    "has no reason line and no 'Open log' when the reason is %j",
    async (reason) => {
      mount(issue({ launch_refusal: { ...refusalLedger, last_reason: reason } }));
      await loaded();
      expect(rows()[0]!.querySelector("pre")).toBeNull();
      expect(within(block()).queryByRole("button", { name: "Open log" })).toBeNull();
    },
  );

  it("stands between older and newer hook refusals", async () => {
    mount(
      issue({
        launch_failures: [
          failure("2026-12-26T14:00:00Z", { hook: "older" }),
          failure("2026-12-26T15:00:00Z", { hook: "newer" }),
        ],
        launch_refusal: refusalLedger,
      }),
    );
    await loaded();
    expect(rows().map((r) => times(r)[0])).toEqual([
      "2026-12-26T15:00:00Z",
      "2026-12-26T14:55:00Z",
      "2026-12-26T14:00:00Z",
    ]);
    expect(rows()[1]!.textContent).toContain("The launch was refused");
  });
});

describe("task panel — 'Retry launch' of a queued retry", () => {
  const queued = () => issue({ state: "ready", launch_failures: hookFailures() });

  it("runs the queued retry now and never the request that restarts the count", async () => {
    const view = mount(queued(), { retryingByIssue: queue });
    await loaded();
    pressRetryLaunch();
    await waitFor(() => expect(dispatcher.retryNow).toHaveBeenCalledWith(TASK));
    await settle();
    expect(pipeline.markPipelineTaskReady).not.toHaveBeenCalled();
    expect(view.props.onRunActionSettled).toHaveBeenCalled();
    // The task stays where it is, and the block with it.
    expect(rows()).toHaveLength(1);
    expect(screen.queryByText(PAUSED_NOTICE)).toBeNull();
    expect(dispatcher.getState).not.toHaveBeenCalled();
  });

  it("says a paused dispatcher keeps it queued until it is resumed and launched", async () => {
    dispatcher.retryNow.mockResolvedValue({ issue_id: TASK, status: "due", paused: true });
    const view = mount(queued(), { retryingByIssue: queue, dispatcherPaused: true });
    await loaded();
    pressRetryLaunch();
    const notice = await screen.findByText(PAUSED_NOTICE);
    expect(notice.closest("[role='status']")).toBeTruthy();
    openTab("Activity");
    expect(noBlock()).toBeNull();
    openTab("Details");
    expect(screen.getByText(PAUSED_NOTICE)).toBeTruthy();

    view.update({ dispatcherPaused: false });
    await waitFor(() => expect(screen.queryByText(PAUSED_NOTICE)).toBeNull());
  });

  it("keeps the notice while the poll has not shown the pause yet", async () => {
    dispatcher.retryNow.mockResolvedValue({ issue_id: TASK, status: "due", paused: true });
    const view = mount(queued(), { retryingByIssue: queue });
    await loaded();
    pressRetryLaunch();
    await screen.findByText(PAUSED_NOTICE);
    view.update({ retryingByIssue: new Map(queue) });
    await settle();
    expect(screen.getByText(PAUSED_NOTICE)).toBeTruthy();
    view.update({ dispatcherPaused: true });
    view.update({ dispatcherPaused: false });
    await waitFor(() => expect(screen.queryByText(PAUSED_NOTICE)).toBeNull());
  });

  it("drops the notice when the task leaves the retry queue, for good", async () => {
    dispatcher.retryNow.mockResolvedValue({ issue_id: TASK, status: "due", paused: true });
    const view = mount(queued(), { retryingByIssue: queue, dispatcherPaused: true });
    await loaded();
    pressRetryLaunch();
    await screen.findByText(PAUSED_NOTICE);
    view.update({ retryingByIssue: new Map() });
    await waitFor(() => expect(screen.queryByText(PAUSED_NOTICE)).toBeNull());
    view.update({ retryingByIssue: queue });
    await settle();
    expect(screen.queryByText(PAUSED_NOTICE)).toBeNull();
  });

  it("drops the notice when the panel shows another task", async () => {
    dispatcher.retryNow.mockResolvedValue({ issue_id: TASK, status: "due", paused: true });
    const view = mount(queued(), { retryingByIssue: queue, dispatcherPaused: true });
    await loaded();
    pressRetryLaunch();
    await screen.findByText(PAUSED_NOTICE);
    view.update({ issueId: other.id });
    await screen.findByDisplayValue("Other issue");
    view.update({ issueId: TASK });
    await screen.findByDisplayValue("Fix the login");
    await settle();
    expect(screen.queryByText(PAUSED_NOTICE)).toBeNull();
  });

  it("says a 404 left the queue: not deleted, re-read, no 'ready' request", async () => {
    dispatcher.retryNow.mockRejectedValue(refused(404, "no pending retry for this issue"));
    mount(queued(), { retryingByIssue: queue });
    await loaded();
    const reads = api.getIssue.mock.calls.length;
    pressRetryLaunch();
    expect(await strip()).toBe(
      "This issue is no longer in the retry queue. Check its current state before retrying.",
    );
    await waitFor(() => expect(api.getIssue.mock.calls.length).toBeGreaterThan(reads));
    await settle();
    expect(screen.queryByText("This issue was deleted")).toBeNull();
    expect(pipeline.markPipelineTaskReady).not.toHaveBeenCalled();
  });

  it("keeps the buttons unavailable while it runs; the log still opens and copies", async () => {
    const reply = deferred();
    dispatcher.retryNow.mockReturnValue(reply.promise);
    cardAnswers(failedRunCard);
    mount(issue({ last_run_id: "run-1", launch_failures: hookFailures() }), {
      retryingByIssue: queue,
    });
    await loaded();
    pressRetryLaunch();
    await waitFor(() => expect(dispatcher.retryNow).toHaveBeenCalled());
    expect((retryLaunch() as HTMLButtonElement).disabled).toBe(true);
    expect(fromZeroIn(block())!.disabled).toBe(true);
    expect((screen.getByRole("button", { name: "Delete" }) as HTMLButtonElement).disabled).toBe(
      true,
    );
    openLog(rows()[0]!);
    expect(within(rows()[0]!).getByRole("button", { name: "Hide log" })).toBeTruthy();
    fireEvent.click(within(block()).getByRole("button", { name: "Copy log path" }));
    expect(writeText).toHaveBeenCalledWith(LOG);
    await act(async () => reply.resolve({ issue_id: TASK, status: "due", paused: false }));
    await waitFor(() => expect((retryLaunch() as HTMLButtonElement).disabled).toBe(false));
  });

  it("is not sent after a refused field write, and says so under its own name", async () => {
    api.patchIssue.mockRejectedValue(refused(500, "boom"));
    mount(queued(), { retryingByIssue: queue });
    await loaded();
    const title = screen.getByLabelText(/^Title/) as HTMLInputElement;
    act(() => title.focus());
    fireEvent.change(title, { target: { value: "Fix the signup" } });
    act(() => (retryLaunch() as HTMLButtonElement).focus());
    pressRetryLaunch();
    await waitFor(() =>
      expect(screen.getAllByRole("alert").map((a) => a.textContent)).toContain(
        "«Retry launch» was not sent: an earlier change could not be saved.",
      ),
    );
    expect(dispatcher.retryNow).not.toHaveBeenCalled();
  });

  it("has the board say a refusal that arrives after the panel moved on", async () => {
    const reply = deferred();
    dispatcher.retryNow.mockReturnValue(reply.promise);
    const view = mount(queued(), { retryingByIssue: queue });
    await loaded();
    pressRetryLaunch();
    await waitFor(() => expect(dispatcher.retryNow).toHaveBeenCalled());
    view.update({ issueId: other.id });
    await screen.findByDisplayValue("Other issue");
    await act(async () => reply.reject(refused(400, "manager: not running")));
    await waitFor(() =>
      expect(view.props.onStaleWriteFailed).toHaveBeenCalledWith(
        "«Retry launch» failed for “Fix the login”: manager: not running",
      ),
    );
  });
});

describe("task panel — 'Retry launch' of a task the dispatcher gave up on", () => {
  const givenUp = () => issue({ launch_failures: hookFailures(), gave_up: launchGiveUp });

  it.each(["ready", "waiting_deps"])(
    "moves it on to '%s' and both blocks disappear",
    async (to) => {
      pipeline.markPipelineTaskReady.mockImplementation(async () => clearedInto(to));
      mount(givenUp());
      await loaded();
      pressRetryLaunch();
      await waitFor(() => expect(noBlock()).toBeNull());
      expect(gaveUpBlock()).toBeNull();
      expect(retryLaunch()).toBeNull();
      expect(pipeline.markPipelineTaskReady).toHaveBeenCalledWith(TASK, true);
    },
  );

  it("does not wait for the card: the block and the button come from the task", async () => {
    pipeline.getPipelineTaskCard.mockRejectedValue(refused(404, "no such API endpoint"));
    mount(givenUp());
    await loaded();
    expect(fromZeroIn(block())).toBeNull();
    pressRetryLaunch();
    await waitFor(() => expect(pipeline.markPipelineTaskReady).toHaveBeenCalledWith(TASK, true));
  });

  it("shows a viewer the refusal and leaves the task in its column, with no dispatcher call", async () => {
    pipeline.markPipelineTaskReady.mockRejectedValue(
      refused(403, "your role cannot change this board"),
    );
    mount(givenUp());
    await loaded();
    pressRetryLaunch();
    expect(await strip()).toBe("your role cannot change this board");
    await settle();
    expect((screen.getByLabelText("Column") as HTMLSelectElement).value).toBe("blocked");
    expect(rows()).toHaveLength(1);
    expect(dispatcher.retryNow).not.toHaveBeenCalled();
    expect(dispatcher.getState).not.toHaveBeenCalled();
  });

  it("shows both blocks when the stamp names the newest refusal and there is no run", async () => {
    mount(
      issue({
        launch_failures: hookFailures(),
        gave_up: { state: "blocked", run_id: "attempt-last", attempts: 3 },
      }),
    );
    await loaded();
    expect(gaveUpBlock()).toBeTruthy();
    expect(within(block()).getByRole("button", { name: "Retry launch" })).toBeTruthy();
  });

  it("stands in 'Dispatcher gave up' when there is nothing under 'Did not start'", async () => {
    pipeline.markPipelineTaskReady.mockImplementation(async () => clearedInto("ready"));
    mount(issue({ gave_up: launchGiveUp }));
    await loaded();
    expect(noBlock()).toBeNull();
    fireEvent.click(within(gaveUpBlock()!).getByRole("button", { name: "Retry launch" }));
    await waitFor(() => expect(gaveUpBlock()).toBeNull());
    expect(pipeline.markPipelineTaskReady).toHaveBeenCalledWith(TASK, true);
  });

  it("offers only 'Retry' when it gave up on a run with no refusal recorded", async () => {
    cardAnswers(failedRunCard);
    mount(issue({ last_run_id: "run-1", gave_up: { state: "blocked", run_id: "run-1" } }));
    await loaded();
    expect(gaveUpBlock()).toBeTruthy();
    expect(retryLaunch()).toBeNull();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("shows no block for a stamp about another run and another refusal", async () => {
    mount(
      issue({
        launch_failures: hookFailures(),
        gave_up: { state: "blocked", run_id: "run-other", attempts: 3 },
      }),
    );
    await loaded();
    expect(gaveUpBlock()).toBeNull();
    expect(retryLaunch()).toBeNull();
  });
});

describe("task panel — no 'Retry launch'", () => {
  it.each(["inbox", "backlog"])("in '%s' outside the queue: 'Let's go' instead", async (state) => {
    mount(issue({ state, launch_failures: hookFailures() }));
    await loaded();
    expect(rows()).toHaveLength(1);
    expect(retryLaunch()).toBeNull();
    expect(letsGo()).toBeTruthy();
  });

  it.each(["ready", "waiting_deps"])("in '%s' outside the queue: neither", async (state) => {
    mount(issue({ state, launch_failures: hookFailures() }));
    await loaded();
    expect(retryLaunch()).toBeNull();
    expect(letsGo()).toBeNull();
  });

  it("in 'review' with hook refusals and no stamp", async () => {
    mount(issue({ state: "review", launch_failures: hookFailures() }));
    await loaded();
    expect(rows()).toHaveLength(1);
    expect(retryLaunch()).toBeNull();
  });
});

describe("task panel — 'Retry from zero' under 'Did not start'", () => {
  const failedBefore = (state = "blocked") =>
    issue({ state, last_run_id: "run-1", launch_failures: hookFailures() });

  it("is the same button, with the same dialog and request", async () => {
    cardAnswers(failedRunCard);
    mount(failedBefore());
    await loaded();
    const inRow = screen.getByRole("group", { name: "Run actions" });
    expect(fromZeroIn(inRow)).toBeTruthy();
    const here = fromZeroIn(block())!;
    expect(here.className).toBe(fromZeroIn(inRow)!.className);

    fireEvent.click(here);
    const dialog = await screen.findByRole("dialog");
    expect(dialog.textContent).toContain("Retry from zero?");
    fireEvent.click(within(dialog).getByRole("button", { name: "Retry from zero" }));
    await waitFor(() =>
      expect(pipeline.resetPipelineTask).toHaveBeenCalledWith(TASK, { fresh: true }),
    );
  });

  it("is absent for the same task in 'ready'", async () => {
    cardAnswers({
      ...failedRunCard,
      column_id: "opened",
      issue_state: "ready",
      status: "queued",
      failed: false,
    });
    mount(failedBefore("ready"));
    await loaded();
    expect(fromZeroIn(block())).toBeNull();
  });

  it("is absent for a task without a run", async () => {
    mount(issue({ launch_failures: hookFailures() }));
    await loaded();
    expect(fromZeroIn(block())).toBeNull();
  });
});
