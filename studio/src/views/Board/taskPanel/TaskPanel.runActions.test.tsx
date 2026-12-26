// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { setupMatchMedia } from "@/__tests__/a11y/axeHelpers";
import { ApiError } from "@/api/client";
import type { NativeBoard, NativeIssue } from "@/api/native";
import type { PipelineTaskCard, PipelineTaskCardResponse } from "@/api/pipelineBoards";

import TaskPanel, { resetTaskPanelMemory, type TaskPanelProps } from "./TaskPanel";

// The run actions of the task panel
// (docs/features/board-panel-run-actions/screens/run-actions.md, "Проверка").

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

const runs = vi.hoisted(() => ({ getRun: vi.fn(), pauseRun: vi.fn(), resumeRun: vi.fn() }));
vi.mock("@/api/runs", () => ({
  getRun: (id: string) => runs.getRun(id),
  pauseRun: (id: string) => runs.pauseRun(id),
  resumeRun: (id: string, body: unknown) => runs.resumeRun(id, body),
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

const board = {
  states: [
    { name: "inbox", display: "Inbox" },
    { name: "ready", display: "Ready" },
    { name: "review", display: "Review" },
  ],
  fields: [],
} as unknown as NativeBoard;

const issue = (partial: Partial<NativeIssue> = {}): NativeIssue => ({
  id: TASK,
  title: "Fix the login",
  state: "review",
  bot: "implement",
  last_run_id: "run-1",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...partial,
});

const other = issue({ id: "native:bbbb", title: "Other issue", last_run_id: undefined });

// A resumable failure that needs attention: all five buttons of that lane.
const taskCard = (over: Partial<PipelineTaskCard> = {}): PipelineTaskCard => ({
  kind: "run",
  column_id: "needs_attention",
  issue_id: TASK,
  run_id: "run-1",
  status: "failed_resumable",
  failed: true,
  ...over,
});
const running = () =>
  taskCard({ column_id: "in_progress", status: "running", pausable: true, failed: false });
const paused = () =>
  taskCard({ column_id: "in_progress", status: "paused_operator", failed: false });

const FIVE = ["Retry", "Retry from zero", "Resume from checkpoint", "Reset", "Close"];

const refusal = (status: number, detail = "", code?: string) =>
  new ApiError(status, `API error ${status}: ${detail}`, code, detail);

function deferred<T = unknown>() {
  let settleWith!: (v: T) => void;
  let refuseWith!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    settleWith = res;
    refuseWith = rej;
  });
  return { promise, resolve: settleWith, reject: refuseWith };
}

// The card route answers for the task; any other task has no run actions.
const answers = (card: PipelineTaskCard, current = card.run_id ?? "") =>
  pipeline.getPipelineTaskCard.mockImplementation(async (id: string) =>
    id === card.issue_id
      ? { card, current_run_id: current }
      : { card: { kind: "task", column_id: "closed", issue_id: id }, current_run_id: "" },
  );

function mount(data: NativeIssue = issue(), over: Partial<TaskPanelProps> = {}) {
  api.getIssue.mockImplementation(async (id: string) => {
    const found = [data, other].find((i) => i.id === id);
    if (!found) throw refusal(404, "not found");
    return found;
  });
  const props: TaskPanelProps = {
    issueId: data.id,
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
    update: (next: Partial<TaskPanelProps>) => utils.rerender(tree({ ...props, ...next })),
  };
}

const row = () => screen.findByRole("group", { name: "Run actions" });
const noRow = () => screen.queryByRole("group", { name: "Run actions" });
const rowNow = () => screen.getByRole("group", { name: "Run actions" });
const labels = () =>
  within(rowNow())
    .getAllByRole("button")
    .map((b) => b.textContent);
const button = (name: string) =>
  within(rowNow()).getByRole("button", { name }) as HTMLButtonElement;
const press = async (name: string) => {
  await row();
  fireEvent.click(button(name));
};
const panelButton = (name: string) =>
  screen.getByRole("button", { name }) as HTMLButtonElement;
const dialog = () => screen.findByRole("dialog");
const noDialog = () => screen.queryByRole("dialog");
const answerDialog = async (name: string) =>
  fireEvent.click(within(await dialog()).getByRole("button", { name }));
const strip = async () => (await screen.findByRole("alert")).textContent ?? "";
const titleField = () => screen.getByLabelText(/^Title/) as HTMLInputElement;
const columnSelect = () => screen.getByLabelText("Column") as HTMLSelectElement;
// Lets the requests in flight and their renders happen before something is
// asserted absent.
const settle = () => act(() => new Promise<void>((resolve) => setTimeout(resolve, 30)));
const cardAnswered = async () => {
  await waitFor(() => expect(pipeline.getPipelineTaskCard).toHaveBeenCalled());
  await settle();
};

// Types into the title and leaves it the way a click on a button does: the
// focus moving to that button starts the write.
async function editTitleThenFocus(name: string) {
  await row();
  act(() => titleField().focus());
  fireEvent.change(titleField(), { target: { value: "Fix the signup" } });
  act(() => button(name).focus());
}

const requests = () => [
  pipeline.markPipelineTaskReady,
  pipeline.resetPipelineTask,
  pipeline.closePipelineTask,
  runs.pauseRun,
  runs.resumeRun,
];
const nothingSent = () => requests().forEach((r) => expect(r).not.toHaveBeenCalled());

beforeEach(() => {
  window.localStorage.clear();
  resetTaskPanelMemory();
  Object.values(api).forEach((m) => m.mockReset());
  api.getIssueEvents.mockResolvedValue([]);
  api.listIssuePulls.mockResolvedValue([]);
  Object.values(pipeline).forEach((m) => m.mockReset().mockResolvedValue(undefined));
  Object.values(runs).forEach((m) => m.mockReset().mockResolvedValue({}));
  runs.getRun.mockImplementation(async (id: string) => ({
    run: {
      id,
      status: "failed_resumable",
      workflow_name: "wf",
      created_at: "2026-12-26T14:32:00Z",
      active_duration_ms: 0,
    },
    executions: [],
    last_seq: 0,
  }));
  answers(taskCard());
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

interface ActionCase {
  id: string;
  has_bot: boolean;
  task: { state: string; last_run_id: string };
  card: PipelineTaskCard;
  current_run_id: string;
  buttons: string[];
}
const { cases }: { cases: ActionCase[] } = JSON.parse(
  // From studio/, where vitest runs: under jsdom import.meta.url is no file URL.
  readFileSync(resolve(process.cwd(), "../pkg/server/testdata/board_action_cases.json"), "utf8"),
);

describe("task panel — which run actions", () => {
  it.each(cases)("$id shows the buttons of the shared table", async (c) => {
    answers(c.card, c.current_run_id);
    mount(
      issue({
        id: c.card.issue_id,
        state: c.task.state,
        bot: c.has_bot ? "task-bot" : undefined,
        last_run_id: c.task.last_run_id || undefined,
      }),
    );
    if (c.buttons.length === 0) {
      await screen.findByDisplayValue("Fix the login");
      await cardAnswered();
      expect(noRow()).toBeNull();
    } else {
      await row();
      expect(labels()).toEqual(c.buttons);
    }
  });

  it("shows nothing, not even a message, while the card route has not answered", async () => {
    pipeline.getPipelineTaskCard.mockRejectedValue(refusal(404, "no such API endpoint"));
    mount();
    await screen.findByDisplayValue("Fix the login");
    await cardAnswered();
    expect(noRow()).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("keeps the last set when a later read of the card fails", async () => {
    const view = mount();
    await row();
    pipeline.getPipelineTaskCard.mockRejectedValue(refusal(500, "boom"));
    view.update({ refreshSignal: 1 });
    await settle();
    expect(labels()).toEqual(FIVE);
    expect(screen.queryByText("Could not refresh — retrying.")).toBeNull();
  });

  it("keeps the last set, unavailable, once the task is deleted", async () => {
    const view = mount();
    await row();
    api.getIssue.mockRejectedValue(refusal(404, "not found"));
    view.update({ refreshSignal: 1 });
    await screen.findByText("This issue was deleted");
    expect(labels()).toEqual(FIVE);
    for (const name of FIVE) expect(button(name).matches(":disabled")).toBe(true);
  });

  it("wraps the five buttons of a narrow panel instead of clipping them", async () => {
    window.localStorage.setItem("board.task-panel-width", "320");
    mount();
    await row();
    expect(labels()).toEqual(FIVE);
    expect(rowNow().className).toContain("flex-wrap");
  });

  it("marks Reset, Retry from zero and Close as dangerous and the rest as plain", async () => {
    mount();
    await row();
    for (const name of ["Retry from zero", "Reset", "Close"]) {
      expect(button(name).className).toContain("bg-danger-solid");
    }
    for (const name of ["Retry", "Resume from checkpoint"]) {
      expect(button(name).className).not.toContain("bg-danger-solid");
    }
  });
});

describe("task panel — what each button sends", () => {
  it.each([
    ["Pause", running(), () => expect(runs.pauseRun).toHaveBeenCalledWith("run-1")],
    ["Resume", paused(), () => expect(runs.resumeRun).toHaveBeenCalledWith("run-1", {})],
    [
      "Resume from checkpoint",
      taskCard(),
      () => expect(runs.resumeRun).toHaveBeenCalledWith("run-1", {}),
    ],
    [
      "Retry",
      taskCard(),
      () => expect(pipeline.markPipelineTaskReady).toHaveBeenCalledWith(TASK, true),
    ],
  ])("%s sends its request without asking", async (name, card, sent) => {
    answers(card);
    mount();
    await press(name);
    await waitFor(sent);
    expect(noDialog()).toBeNull();
  });

  it("names the run of the card, not the issue's pointer", async () => {
    answers(taskCard({ ...running(), run_id: "run-newer" }));
    mount();
    await press("Pause");
    await waitFor(() => expect(runs.pauseRun).toHaveBeenCalledWith("run-newer"));
  });
});

const CONFIRMATIONS = [
  [
    "Reset",
    "Reset this ticket?",
    "The current run (and its sub-runs) are cancelled, then the ticket is restaged to Ready and starts over from zero.",
    () => expect(pipeline.resetPipelineTask).toHaveBeenCalledWith(TASK),
  ],
  [
    "Retry from zero",
    "Retry from zero?",
    "The ticket stops pointing at run-1, so the next launch starts from the beginning instead of resuming that checkpoint — whichever process picks the ticket up.",
    () => expect(pipeline.resetPipelineTask).toHaveBeenCalledWith(TASK, { fresh: true }),
  ],
  [
    "Close",
    "Close this pipeline?",
    "Any run still alive under it is cancelled, and the ticket is filed as abandoned.",
    () => expect(pipeline.closePipelineTask).toHaveBeenCalledWith(TASK),
  ],
] as const;

describe("task panel — confirmations", () => {
  it.each(CONFIRMATIONS)(
    "%s asks first, with the focus on Cancel, and Cancel sends nothing",
    async (name, title, text) => {
      mount();
      await row();
      act(() => button(name).focus());
      fireEvent.click(button(name));
      const asked = await dialog();
      expect(within(asked).getByText(title)).toBeTruthy();
      expect(asked.textContent).toContain(text);
      const cancel = within(asked).getByRole("button", { name: "Cancel" });
      await waitFor(() => expect(document.activeElement).toBe(cancel));
      fireEvent.click(cancel);
      await waitFor(() => expect(noDialog()).toBeNull());
      await settle();
      nothingSent();
      expect(button(name).disabled).toBe(false);
      await waitFor(() => expect(document.activeElement).toBe(button(name)));
    },
  );

  it.each(CONFIRMATIONS)("%s sends once confirmed", async (name, _title, _text, sent) => {
    mount();
    await press(name);
    await answerDialog(name);
    await waitFor(sent);
  });

  it("sends nothing when Escape dismisses the question, and keeps the panel open", async () => {
    const view = mount();
    await press("Reset");
    fireEvent.keyDown(await dialog(), { key: "Escape" });
    await waitFor(() => expect(noDialog()).toBeNull());
    nothingSent();
    expect(view.props.onClose).not.toHaveBeenCalled();
  });

  it("Close names the freed slot, five of the waiting tasks by title and how many more", async () => {
    const blocking = [1, 2, 3, 4, 5, 6, 7].map((n) => ({ id: `native:w${n}`, title: `Waiting ${n}` }));
    answers(taskCard({ reserves_slot: true, blocking }));
    mount();
    await press("Close");
    const asked = await dialog();
    expect(asked.textContent).toContain("The concurrency slot it holds is released.");
    expect(asked.textContent).toContain(
      "7 cards were waiting on this one. They will stay waiting:",
    );
    for (const n of [1, 2, 3, 4, 5]) expect(asked.textContent).toContain(`Waiting ${n}`);
    expect(asked.textContent).not.toContain("Waiting 6");
    expect(asked.textContent).toContain("…and 2 more");
    expect(asked.textContent).not.toContain("native:w1");
  });

  it("opens the workflow question for a changed workflow and resumes with force", async () => {
    runs.resumeRun.mockRejectedValueOnce(
      refusal(400, "workflow source changed", "workflow_source_changed"),
    );
    answers(paused());
    mount();
    await press("Resume");
    const asked = await dialog();
    expect(within(asked).getByText("Workflow changed since this run started")).toBeTruthy();
    expect(asked.textContent).toContain(
      "Resume from the saved checkpoint using the current workflow source?",
    );
    await answerDialog("Resume with updated workflow");
    await waitFor(() => expect(runs.resumeRun).toHaveBeenLastCalledWith("run-1", { force: true }));
    expect(runs.resumeRun).toHaveBeenCalledTimes(2);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("ends the resume without an error when the workflow question is cancelled", async () => {
    runs.resumeRun.mockRejectedValueOnce(
      refusal(400, "artifact contract", "artifact_contract_incompatible"),
    );
    mount();
    await press("Resume from checkpoint");
    await answerDialog("Cancel");
    await waitFor(() => expect(button("Resume from checkpoint").disabled).toBe(false));
    expect(runs.resumeRun).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("closes the question without a request when the panel shows another task", async () => {
    const view = mount();
    await press("Reset");
    await dialog();
    view.update({ issueId: other.id });
    await waitFor(() => expect(noDialog()).toBeNull());
    await settle();
    nothingSent();
  });

  it("closes the question without a request when the panel closes", async () => {
    const view = mount();
    await press("Close");
    await dialog();
    view.unmount();
    await settle();
    expect(noDialog()).toBeNull();
    nothingSent();
  });

  it("closes the question without a request when the task is deleted", async () => {
    const view = mount();
    await press("Close");
    await dialog();
    api.getIssue.mockRejectedValue(refusal(404, "not found"));
    view.update({ refreshSignal: 1 });
    await waitFor(() => expect(noDialog()).toBeNull());
    nothingSent();
  });
});

describe("task panel — the queue and the lock", () => {
  it("sends a field saved by the press before the action", async () => {
    const write = deferred<NativeIssue>();
    api.patchIssue.mockReturnValue(write.promise);
    mount();
    await editTitleThenFocus("Retry");
    fireEvent.click(button("Retry"));
    await settle();
    expect(api.patchIssue).toHaveBeenCalledWith(TASK, { title: "Fix the signup" });
    expect(pipeline.markPipelineTaskReady).not.toHaveBeenCalled();
    await act(async () => write.resolve(issue({ title: "Fix the signup" })));
    await waitFor(() => expect(pipeline.markPipelineTaskReady).toHaveBeenCalledTimes(1));
  });

  it("does not send the action when an earlier write is refused", async () => {
    const write = deferred<NativeIssue>();
    api.patchIssue.mockReturnValue(write.promise);
    mount();
    await editTitleThenFocus("Retry");
    fireEvent.click(button("Retry"));
    await settle();
    await act(async () => write.reject(refusal(500, "boom")));
    expect(
      await screen.findByText("«Retry» was not sent: an earlier change could not be saved."),
    ).toBeTruthy();
    expect(pipeline.markPipelineTaskReady).not.toHaveBeenCalled();
    await waitFor(() => expect(button("Retry").disabled).toBe(false));
  });

  it("waits for a column change still unanswered, and is not sent when it fails", async () => {
    const move = deferred<boolean>();
    mount(issue(), { transition: vi.fn().mockReturnValue(move.promise) });
    await row();
    fireEvent.change(columnSelect(), { target: { value: "ready" } });
    fireEvent.click(button("Retry"));
    await settle();
    expect(pipeline.markPipelineTaskReady).not.toHaveBeenCalled();
    await act(async () => move.resolve(false));
    expect(
      await screen.findByText("«Retry» was not sent: an earlier change could not be saved."),
    ).toBeTruthy();
    expect(pipeline.markPipelineTaskReady).not.toHaveBeenCalled();
  });

  it("queues an edit made during the action behind it", async () => {
    const sent = deferred();
    pipeline.markPipelineTaskReady.mockReturnValue(sent.promise);
    api.patchIssue.mockResolvedValue(issue({ title: "Fix the signup" }));
    const view = mount();
    await press("Retry");
    await waitFor(() => expect(pipeline.markPipelineTaskReady).toHaveBeenCalled());
    fireEvent.change(titleField(), { target: { value: "Fix the signup" } });
    fireEvent.blur(titleField());
    fireEvent.change(columnSelect(), { target: { value: "ready" } });
    await settle();
    expect(api.patchIssue).not.toHaveBeenCalled();
    expect(view.props.transition).not.toHaveBeenCalled();
    await act(async () => sent.resolve(undefined));
    await waitFor(() => expect(api.patchIssue).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(view.props.transition).toHaveBeenCalledTimes(1));
  });

  it("does not hold an action back for a refused comment", async () => {
    const comment = deferred<NativeIssue>();
    api.commentIssue.mockReturnValue(comment.promise);
    mount();
    await row();
    const tab = (name: string) => {
      fireEvent.mouseDown(screen.getByRole("tab", { name }), { button: 0 });
      fireEvent.click(screen.getByRole("tab", { name }));
    };
    tab("Activity");
    const field = await screen.findByRole("textbox", { name: "Comment" });
    fireEvent.change(field, { target: { value: "note" } });
    fireEvent.keyDown(field, { key: "Enter", ctrlKey: true });
    await waitFor(() => expect(api.commentIssue).toHaveBeenCalled());
    tab("Details");
    await press("Retry");
    await act(async () => comment.reject(refusal(500, "boom")));
    await waitFor(() => expect(pipeline.markPipelineTaskReady).toHaveBeenCalledTimes(1));
  });

  it("keeps the actions, 'Let's go' and Delete unavailable until the card has been read again", async () => {
    const sent = deferred();
    pipeline.markPipelineTaskReady.mockReturnValue(sent.promise);
    const view = mount(issue({ state: "inbox" }));
    await press("Retry");
    const unavailable = () => {
      for (const name of FIVE) expect(button(name).disabled).toBe(true);
      expect(panelButton("▶ Let's go").disabled).toBe(true);
      expect(panelButton("Delete").disabled).toBe(true);
    };
    unavailable();

    const read = deferred<PipelineTaskCardResponse>();
    pipeline.getPipelineTaskCard.mockReturnValue(read.promise);
    await act(async () => sent.resolve(undefined));
    await settle();
    unavailable();

    await act(async () => read.resolve({ card: taskCard(), current_run_id: "run-1" }));
    await waitFor(() => expect(button("Retry").disabled).toBe(false));
    expect(panelButton("▶ Let's go").disabled).toBe(false);
    expect(panelButton("Delete").disabled).toBe(false);
    expect(view.props.deleteIssue).not.toHaveBeenCalled();
  });

  it("becomes available again when the next read of the card fails", async () => {
    mount();
    await row();
    pipeline.getPipelineTaskCard.mockRejectedValue(refusal(500, "boom"));
    fireEvent.click(button("Retry"));
    await waitFor(() => expect(pipeline.markPipelineTaskReady).toHaveBeenCalled());
    await waitFor(() => expect(button("Retry").disabled).toBe(false));
  });

  it("runs one action at a time, on the task the panel moved to as well", async () => {
    const sent = deferred();
    pipeline.markPipelineTaskReady.mockReturnValue(sent.promise);
    const view = mount();
    await press("Retry");
    view.update({ issueId: other.id });
    await screen.findByDisplayValue("Other issue");
    expect(panelButton("Delete").disabled).toBe(true);
    await act(async () => sent.resolve(undefined));
    await waitFor(() => expect(panelButton("Delete").disabled).toBe(false));
  });

  it.each([
    ["Delete", "deleteIssue"],
    ["▶ Let's go", "dispatchIssue"],
  ] as const)("keeps the run actions unavailable while '%s' runs", async (name, prop) => {
    const done = deferred<boolean>();
    const slow = { [prop]: vi.fn().mockReturnValue(done.promise) } as Partial<TaskPanelProps>;
    mount(issue({ state: "inbox" }), slow);
    await row();
    fireEvent.click(panelButton(name));
    for (const action of FIVE) expect(button(action).disabled).toBe(true);
    await act(async () => done.resolve(false));
    await waitFor(() => expect(button("Retry").disabled).toBe(false));
  });
});

describe("task panel — after the outcome", () => {
  it("reads the issue, its events, its card and the run at once, and tells the board", async () => {
    answers(running());
    const view = mount();
    await row();
    await waitFor(() => expect(runs.getRun).toHaveBeenCalled());
    await settle();
    const before = {
      issue: api.getIssue.mock.calls.length,
      events: api.getIssueEvents.mock.calls.length,
      card: pipeline.getPipelineTaskCard.mock.calls.length,
      run: runs.getRun.mock.calls.length,
    };
    fireEvent.click(button("Pause"));
    await waitFor(() => {
      expect(api.getIssue.mock.calls.length).toBeGreaterThan(before.issue);
      expect(api.getIssueEvents.mock.calls.length).toBeGreaterThan(before.events);
      expect(pipeline.getPipelineTaskCard.mock.calls.length).toBeGreaterThan(before.card);
      expect(runs.getRun.mock.calls.length).toBeGreaterThan(before.run);
    });
    expect(view.props.onRunActionSettled).toHaveBeenCalled();
    // The server accepted the pause before the status changed: the button stays.
    await waitFor(() => expect(button("Pause").disabled).toBe(false));
  });

  it("drops the issue and card answers asked for before the outcome", async () => {
    const view = mount();
    await row();
    const oldIssue = deferred<NativeIssue>();
    const oldCard = deferred<PipelineTaskCardResponse>();
    api.getIssue.mockReturnValueOnce(oldIssue.promise);
    pipeline.getPipelineTaskCard.mockReturnValueOnce(oldCard.promise);
    view.update({ refreshSignal: 1 });
    await settle();
    const newIssue = deferred<NativeIssue>();
    api.getIssue.mockReturnValue(newIssue.promise);
    answers(running());
    fireEvent.click(button("Retry"));
    await waitFor(() => expect(pipeline.markPipelineTaskReady).toHaveBeenCalled());
    await waitFor(() => expect(labels()).toEqual(["Pause", "Reset", "Close"]));
    await act(async () => {
      oldIssue.resolve(issue({ title: "Stale title" }));
      oldCard.resolve({ card: paused(), current_run_id: "run-1" });
    });
    await settle();
    expect(screen.queryByDisplayValue("Stale title")).toBeNull();
    expect(labels()).toEqual(["Pause", "Reset", "Close"]);
    await act(async () => newIssue.resolve(issue({ title: "Fresh title" })));
    expect(await screen.findByDisplayValue("Fresh title")).toBeTruthy();
  });

  it("shows a 409 on Reset as the server said it, the column unchanged until re-read", async () => {
    pipeline.resetPipelineTask.mockRejectedValue(
      refusal(409, "run run-1 could not be cancelled from this process"),
    );
    mount();
    await press("Reset");
    await answerDialog("Reset");
    expect(await strip()).toContain("run run-1 could not be cancelled from this process");
    expect(columnSelect().value).toBe("review");
    expect(pipeline.resetPipelineTask).toHaveBeenCalledTimes(1);
  });

  it("keeps the task open on a 404 of Resume and says the run could not be found", async () => {
    runs.resumeRun.mockRejectedValue(refusal(404, "run not found"));
    mount();
    await press("Resume from checkpoint");
    expect(await strip()).toContain("This run could not be found. It may have been deleted.");
    expect(screen.queryByText("This issue was deleted")).toBeNull();
    expect(titleField().value).toBe("Fix the login");
    await waitFor(() => expect(button("Reset").disabled).toBe(false));
  });

  it("does not turn 'deleted' on a 404 of a task route", async () => {
    pipeline.closePipelineTask.mockRejectedValue(refusal(404, "no such ticket"));
    mount();
    await press("Close");
    await answerDialog("Close");
    expect(await strip()).toContain("no such ticket");
    expect(screen.queryByText("This issue was deleted")).toBeNull();
  });

  it("does not claim nothing was saved when the storage is busy on Close", async () => {
    pipeline.closePipelineTask.mockRejectedValue(refusal(503, "x", "native_store_busy"));
    mount();
    await press("Close");
    await answerDialog("Close");
    const said = await strip();
    expect(said).toContain(
      "The board storage is busy. Part of the action may already be done — check the task and try again.",
    );
    expect(said).not.toContain("Nothing was saved");
  });

  it("shows a viewer the refusal of Close and leaves the task in its column", async () => {
    pipeline.closePipelineTask.mockRejectedValue(refusal(403, "viewers cannot write"));
    mount();
    await press("Close");
    await answerDialog("Close");
    expect(await strip()).toContain("viewers cannot write");
    expect(columnSelect().value).toBe("review");
    expect(labels()).toEqual(FIVE);
  });

  it("clears an earlier refusal with the next action", async () => {
    pipeline.markPipelineTaskReady.mockRejectedValueOnce(refusal(409, "not now"));
    mount();
    await press("Retry");
    expect(await strip()).toContain("not now");
    await waitFor(() => expect(button("Retry").disabled).toBe(false));
    fireEvent.click(button("Retry"));
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  });
});

describe("task panel — an action belongs to the task it was pressed on", () => {
  it("has the board say a refusal that arrives after the panel moved on", async () => {
    const sent = deferred();
    pipeline.markPipelineTaskReady.mockReturnValue(sent.promise);
    const view = mount();
    await press("Retry");
    await waitFor(() => expect(pipeline.markPipelineTaskReady).toHaveBeenCalled());
    view.update({ issueId: other.id });
    await screen.findByDisplayValue("Other issue");
    await act(async () => sent.reject(refusal(409, "already running")));
    await waitFor(() =>
      expect(view.props.onStaleWriteFailed).toHaveBeenCalledWith(
        "«Retry» failed for “Fix the login”: already running",
      ),
    );
    expect(screen.queryByRole("alert")).toBeNull();
    expect(view.props.onRunActionSettled).toHaveBeenCalled();
  });

  it("has the board say that an action was not sent", async () => {
    const write = deferred<NativeIssue>();
    api.patchIssue.mockReturnValue(write.promise);
    const view = mount();
    await editTitleThenFocus("Retry");
    fireEvent.click(button("Retry"));
    view.update({ issueId: other.id });
    await screen.findByDisplayValue("Other issue");
    await act(async () => write.reject(refusal(500, "boom")));
    await waitFor(() =>
      expect(view.props.onStaleWriteFailed).toHaveBeenCalledWith(
        "«Retry» was not sent for “Fix the login”: an earlier change could not be saved.",
      ),
    );
    expect(pipeline.markPipelineTaskReady).not.toHaveBeenCalled();
  });

  it("sends a confirmed action although the panel has closed since", async () => {
    const write = deferred<NativeIssue>();
    api.patchIssue.mockReturnValue(write.promise);
    const view = mount();
    await editTitleThenFocus("Close");
    fireEvent.click(button("Close"));
    await answerDialog("Close");
    view.unmount();
    await act(async () => write.resolve(issue({ title: "Fix the signup" })));
    await waitFor(() => expect(pipeline.closePipelineTask).toHaveBeenCalledWith(TASK));
    await waitFor(() => expect(view.props.onRunActionSettled).toHaveBeenCalled());
  });

  it("asks nothing when the workflow refusal arrives after the panel moved on", async () => {
    const sent = deferred();
    runs.resumeRun.mockReturnValue(sent.promise);
    answers(paused());
    const view = mount();
    await press("Resume");
    await waitFor(() => expect(runs.resumeRun).toHaveBeenCalled());
    view.update({ issueId: other.id });
    await screen.findByDisplayValue("Other issue");
    await act(async () =>
      sent.reject(refusal(400, "workflow source changed", "workflow_source_changed")),
    );
    await waitFor(() =>
      expect(view.props.onStaleWriteFailed).toHaveBeenCalledWith(
        "«Resume» failed for “Fix the login”: workflow source changed",
      ),
    );
    expect(noDialog()).toBeNull();
    expect(runs.resumeRun).toHaveBeenCalledTimes(1);
  });
});

describe("task panel — focus after an action", () => {
  const panel = () => screen.getByRole("complementary");

  it("gives the panel the focus when the pressed button turns unavailable", async () => {
    runs.pauseRun.mockReturnValue(deferred().promise);
    answers(running());
    mount();
    await row();
    act(() => button("Pause").focus());
    fireEvent.click(button("Pause"));
    await waitFor(() => expect(document.activeElement).toBe(panel()));
  });

  it("leaves the focus outside once a click outside the panel took it", async () => {
    const view = mount();
    await row();
    act(() => button("Reset").focus());
    // A click on the board's blank space: the focus falls to the body.
    fireEvent.pointerDown(document.body);
    act(() => button("Reset").blur());
    view.update({ refreshSignal: 1 });
    await settle();
    expect(document.activeElement).toBe(document.body);
  });

  it("gives the panel the focus after a confirmed dialog", async () => {
    pipeline.resetPipelineTask.mockReturnValue(deferred().promise);
    mount();
    await row();
    act(() => button("Reset").focus());
    fireEvent.click(button("Reset"));
    await answerDialog("Reset");
    await waitFor(() => expect(document.activeElement).toBe(panel()));
  });
});
