// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { expectNoViolationsStrict, setupMatchMedia } from "@/__tests__/a11y/axeHelpers";
import { ApiError } from "@/api/client";
import type { NativeBoard, NativeIssue } from "@/api/native";
import { useServerInfoStore } from "@/store/serverInfo";

import TaskPanel, { resetTaskPanelMemory, type TaskPanelProps } from "./TaskPanel";
import { TASK_PANEL_WIDTH_KEY } from "./taskPanelWidth";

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

const runs = vi.hoisted(() => ({ getRun: vi.fn() }));
vi.mock("@/api/runs", () => ({
  getRun: (...a: unknown[]) => runs.getRun(...a),
  discardRunBranch: vi.fn(),
  getRunChildren: vi.fn().mockResolvedValue([]),
}));
vi.mock("@/components/Runs/BranchDiffModal", () => ({ default: () => null }));
vi.mock("@/components/Runs/conversation/HumanPromptForm", () => ({
  default: () => <input aria-label="Answer field" />,
}));
vi.mock("@/hooks/useActiveRepo", () => ({
  useActiveRepo: () => ({ activeRepo: null, overview: false, repos: [], enabled: false }),
}));
vi.mock("@/store/bots", () => ({
  useAllBots: () => [
    {
      name: "my-bot",
      origin: "project",
      enabled: true,
      vars: { fields: [{ name: "topic", type: "string" }] },
    },
  ],
  useBotsStore: (sel: (s: { error: null; fetch: () => void }) => unknown) =>
    sel({ error: null, fetch: () => {} }),
}));
vi.mock("../BotPicker", () => ({
  BotPicker: ({ onChange }: { onChange: (b: string) => void }) => (
    <div>
      <button type="button" onClick={() => onChange("my-bot")}>
        pick my-bot
      </button>
      <button type="button" onClick={() => onChange("")}>
        pick no bot
      </button>
    </div>
  ),
}));

const board = {
  states: [
    { name: "inbox", display: "Inbox" },
    { name: "ready", display: "Ready" },
    { name: "review" },
  ],
  fields: [],
} as unknown as NativeBoard;

const issue = (partial: Partial<NativeIssue> = {}): NativeIssue => ({
  id: "native:aaaa",
  title: "Fix the login",
  state: "review",
  body: "details",
  labels: ["bug"],
  priority: 2,
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...partial,
});

const other = issue({ id: "native:bbbb", title: "Other issue", state: "ready" });

const refusal = (status: number, detail = "", code?: string) =>
  new ApiError(status, `API error ${status}: ${detail}`, code, detail);

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

type Props = TaskPanelProps;

function mount(over: Partial<Props> = {}, data: NativeIssue = issue()) {
  api.getIssue.mockImplementation(async (id: string) => {
    if (id === data.id || id === over.issueId) return data;
    if (id === other.id) return other;
    throw refusal(404, "not found");
  });
  const props: Props = {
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
    transition: vi.fn().mockResolvedValue(true),
    dispatchIssue: vi.fn().mockResolvedValue(true),
    deleteIssue: vi.fn().mockResolvedValue(true),
    ...over,
  };
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const tree = (p: Props) => (
    <QueryClientProvider client={client}>
      <TaskPanel {...p} />
    </QueryClientProvider>
  );
  const utils = render(tree(props));
  return {
    ...utils,
    props,
    update: (next: Partial<Props>) => utils.rerender(tree({ ...props, ...next })),
  };
}

const titleField = () => screen.getByLabelText(/^Title/) as HTMLInputElement;
const priorityField = () => screen.getByLabelText(/^Priority/) as HTMLInputElement;
const loaded = () => screen.findByDisplayValue("Fix the login");

beforeEach(() => {
  window.localStorage.clear();
  resetTaskPanelMemory();
  api.getIssue.mockReset();
  api.getIssueEvents.mockReset().mockResolvedValue([]);
  api.patchIssue.mockReset();
  api.listIssuePulls.mockReset().mockResolvedValue([]);
  runs.getRun.mockReset().mockResolvedValue({ run: { id: "run-1", status: "finished" } });
  useServerInfoStore.setState({ info: null } as never);
  Object.defineProperty(window, "innerWidth", { value: 1920, configurable: true, writable: true });
});
afterEach(cleanup);

describe("task panel — frame, role and accessibility", () => {
  it("is a complementary region named after the issue, not a dialog", async () => {
    mount();
    const panel = await screen.findByRole("complementary", { name: "Fix the login" });
    expect(panel.hasAttribute("aria-modal")).toBe(false);
    expect(panel.getAttribute("role")).toBeNull(); // the <aside> element itself
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByRole("heading", { level: 2, name: "Fix the login" })).toBeTruthy();
  });

  it("changes its name when the title is saved", async () => {
    api.patchIssue.mockResolvedValue(issue({ title: "Fix the signup" }));
    mount();
    await loaded();
    fireEvent.change(titleField(), { target: { value: "Fix the signup" } });
    fireEvent.blur(titleField());
    expect(await screen.findByRole("complementary", { name: "Fix the signup" })).toBeTruthy();
  });

  it("has no axe violations with the panel open", async () => {
    mount();
    await loaded();
    await expectNoViolationsStrict(document.body, "board task panel", [
      {
        rule: "focus-order-semantics",
        node: "role=separator",
        reason:
          "the panel's width grip is a window splitter (role=separator with aria-valuenow is a widget, ARIA 1.2) — the same primitive and the same waiver as the /pipelines drawer; its keyboard contract is pinned by the width tests below",
      },
    ]);
  });

  it("orders Tab as the panel looks: separator, Close panel, Delete, then the tabs", async () => {
    mount();
    await loaded();
    const panel = screen.getByRole("complementary");
    const focusables = Array.from(
      panel.querySelectorAll<HTMLElement>("[role='separator'], button, [role='tab']"),
    );
    const names = focusables.slice(0, 4).map(
      (el) => el.getAttribute("aria-label") ?? el.textContent?.trim() ?? "",
    );
    expect(names[0]).toBe("Resize task panel");
    expect(names[1]).toBe("Close panel");
    expect(names[2]).toBe("Delete");
    expect(names[3]).toBe("Details");
  });

  it("puts the focus on the panel itself when asked (Enter/e on the board, a link)", async () => {
    const { update } = mount();
    await loaded();
    update({ focusRequest: 1 });
    expect(document.activeElement).toBe(screen.getByRole("complementary"));
  });
});

describe("task panel — width", () => {
  const separator = () => screen.getByRole("separator", { name: "Resize task panel" });
  const widthOf = () => parseInt(screen.getByRole("complementary").style.width, 10);

  it("opens at 448 px with a vertical separator exposing the bounds", async () => {
    mount();
    await loaded();
    expect(widthOf()).toBe(448);
    expect(separator().getAttribute("aria-orientation")).toBe("vertical");
    expect(separator().getAttribute("aria-valuenow")).toBe("448");
    expect(separator().getAttribute("aria-valuemin")).toBe("320");
    expect(separator().getAttribute("aria-valuemax")).toBe("1400");
  });

  it("widens on ArrowLeft by 24 px, narrows on ArrowRight, takes 120 px with Shift", async () => {
    mount();
    await loaded();
    fireEvent.keyDown(separator(), { key: "ArrowLeft" });
    expect(widthOf()).toBe(448 + 24);
    fireEvent.keyDown(separator(), { key: "ArrowRight" });
    expect(widthOf()).toBe(448);
    fireEvent.keyDown(separator(), { key: "ArrowLeft", shiftKey: true });
    expect(widthOf()).toBe(448 + 120);
  });

  it("jumps to the bounds with Home and End and remembers the width under its own key", async () => {
    mount();
    await loaded();
    fireEvent.keyDown(separator(), { key: "Home" });
    expect(widthOf()).toBe(320);
    expect(window.localStorage.getItem(TASK_PANEL_WIDTH_KEY)).toBe("320");
    fireEvent.keyDown(separator(), { key: "End" });
    expect(widthOf()).toBe(1400);
    expect(window.localStorage.getItem("pipeline-board.card-drawer-width")).toBeNull();
  });

  it("returns to the default on a double click and stores it", async () => {
    mount();
    await loaded();
    fireEvent.keyDown(separator(), { key: "ArrowLeft", shiftKey: true });
    fireEvent.doubleClick(separator());
    expect(widthOf()).toBe(448);
    expect(window.localStorage.getItem(TASK_PANEL_WIDTH_KEY)).toBe("448");
  });

  it("restores the stored width, fitted to the window, and refits on a resize without writing", async () => {
    window.localStorage.setItem(TASK_PANEL_WIDTH_KEY, "1300");
    mount();
    await loaded();
    expect(widthOf()).toBe(1300);
    Object.defineProperty(window, "innerWidth", { value: 900, configurable: true, writable: true });
    fireEvent(window, new Event("resize"));
    expect(widthOf()).toBe(900);
    expect(window.localStorage.getItem(TASK_PANEL_WIDTH_KEY)).toBe("1300");
  });

  it("resizes by dragging, and writes once when the drag ends", async () => {
    mount();
    await loaded();
    fireEvent.pointerDown(separator(), { clientX: 1500 });
    fireEvent.pointerMove(window, { clientX: 1300 });
    expect(widthOf()).toBe(448 + 200);
    expect(window.localStorage.getItem(TASK_PANEL_WIDTH_KEY)).toBeNull();
    fireEvent.pointerUp(window);
    expect(window.localStorage.getItem(TASK_PANEL_WIDTH_KEY)).toBe(String(448 + 200));
  });
});

describe("task panel — Esc and closing", () => {
  it("closes from the Close panel button", async () => {
    const { props } = mount();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Close panel" }));
    expect(props.onClose).toHaveBeenCalledTimes(1);
  });

  it("Esc on a button or the separator closes the panel", async () => {
    const { props } = mount();
    await loaded();
    fireEvent.keyDown(screen.getByRole("button", { name: "Delete" }), { key: "Escape" });
    fireEvent.keyDown(screen.getByRole("separator"), { key: "Escape" });
    expect(props.onClose).toHaveBeenCalledTimes(2);
  });

  it("Esc in a field with an unsaved edit reverts the field and keeps the panel; the next Esc closes it", async () => {
    const { props } = mount();
    await loaded();
    fireEvent.change(titleField(), { target: { value: "half typed" } });
    fireEvent.keyDown(titleField(), { key: "Escape" });
    expect(titleField().value).toBe("Fix the login");
    expect(props.onClose).not.toHaveBeenCalled();
    fireEvent.keyDown(titleField(), { key: "Escape" });
    expect(props.onClose).toHaveBeenCalledTimes(1);
    expect(api.patchIssue).not.toHaveBeenCalled();
  });

  it("leaves an Esc that a popup already took (defaultPrevented) alone", async () => {
    const { props } = mount();
    await loaded();
    const esc = new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true });
    esc.preventDefault();
    screen.getByRole("button", { name: "Delete" }).dispatchEvent(esc);
    expect(props.onClose).not.toHaveBeenCalled();
  });
});

describe("task panel — states", () => {
  it("shows the board's title and a busy placeholder while loading, 'Loading issue…' when the board lacks the issue", async () => {
    const pending = deferred<NativeIssue>();
    api.getIssue.mockReturnValue(pending.promise);
    const { unmount } = render(
      <QueryClientProvider client={new QueryClient()}>
        <TaskPanel
          {...({
            issueId: "native:aaaa",
            seed: issue(),
            board,
            boardIssues: [issue()],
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
            transition: vi.fn(),
            dispatchIssue: vi.fn(),
            deleteIssue: vi.fn(),
          } as Props)}
        />
      </QueryClientProvider>,
    );
    expect(screen.getByRole("heading", { level: 2, name: "Fix the login" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
    expect(screen.queryByRole("tab", { name: "Details" })).toBeNull();
    unmount();

    mount();
    expect(screen.getByText("Loading issue…").getAttribute("aria-busy")).toBe("true");
    await loaded();
  });

  it("shows 'Could not load this issue: <server text>' with Retry, and Retry reads again", async () => {
    api.getIssue.mockRejectedValueOnce(refusal(500, "disk full"));
    api.getIssue.mockResolvedValue(issue());
    render(
      <QueryClientProvider client={new QueryClient()}>
        <TaskPanel
          {...({
            issueId: "native:aaaa",
            seed: null,
            board,
            boardIssues: [],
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
            transition: vi.fn(),
            dispatchIssue: vi.fn(),
            deleteIssue: vi.fn(),
          } as Props)}
        />
      </QueryClientProvider>,
    );
    expect(await screen.findByText(/Could not load this issue: disk full/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await loaded()).toBeTruthy();
    expect(screen.queryByText(/Could not load this issue/)).toBeNull();
  });

  it("reports an address that names no issue to the board, which closes the panel and says so", async () => {
    api.getIssue.mockRejectedValue(refusal(404, "not found"));
    const onUnavailable = vi.fn();
    render(
      <QueryClientProvider client={new QueryClient()}>
        <TaskPanel
          {...({
            issueId: "native:zzzz",
            seed: null,
            board,
            boardIssues: [],
            allAssignees: [],
            focusRequest: 0,
            refreshSignal: 0,
            reloadSignal: 0,
            onClose: vi.fn(),
            onResolved: vi.fn(),
            onUnavailable,
            onOpenIssue: vi.fn(),
            onIssueWritten: vi.fn(),
            onStaleWriteFailed: vi.fn(),
            transition: vi.fn(),
            dispatchIssue: vi.fn(),
            deleteIssue: vi.fn(),
          } as Props)}
        />
      </QueryClientProvider>,
    );
    await waitFor(() => expect(onUnavailable).toHaveBeenCalledWith("not_found", "native:zzzz"));
  });

  it("rewrites an address that was a prefix into the full id once loaded", async () => {
    const { props } = mount({ issueId: "native:aa" }, issue());
    await waitFor(() => expect(props.onResolved).toHaveBeenCalledWith("native:aaaa"));
  });

  it("keeps the data and shows 'Could not refresh — retrying.' when a refresh fails, and drops the line on the next success", async () => {
    const { update } = mount();
    await loaded();
    api.getIssue.mockRejectedValue(refusal(500));
    update({ refreshSignal: 1 });
    expect(await screen.findByText("Could not refresh — retrying.")).toBeTruthy();
    expect(titleField().value).toBe("Fix the login");
    api.getIssue.mockResolvedValue(issue());
    update({ refreshSignal: 2 });
    await waitFor(() => expect(screen.queryByText("Could not refresh — retrying.")).toBeNull());
  });

  it("turns 'deleted' when a refresh answers 404: data stays, fields and actions are unavailable", async () => {
    const { update } = mount();
    await loaded();
    api.getIssue.mockRejectedValue(refusal(404, "not found"));
    update({ refreshSignal: 1 });
    expect(await screen.findByText("This issue was deleted")).toBeTruthy();
    expect(titleField().value).toBe("Fix the login");
    expect(titleField().matches(":disabled")).toBe(true);
    expect((screen.getByRole("button", { name: "Delete" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByRole("button", { name: "Close panel" })).toBeTruthy();
  });
});

describe("task panel — saving by field", () => {
  it("saves the title when the field is left, sending only that field, and hands the answer to the board", async () => {
    const saved = issue({ title: "Fix the signup" });
    api.patchIssue.mockResolvedValue(saved);
    const { props } = mount();
    await loaded();
    fireEvent.change(titleField(), { target: { value: "  Fix the signup  " } });
    fireEvent.blur(titleField());
    await waitFor(() => expect(props.onIssueWritten).toHaveBeenCalledWith(saved));
    expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { title: "Fix the signup" });
    expect(titleField().value).toBe("Fix the signup");
  });

  it("also saves a single-line field on Enter", async () => {
    api.patchIssue.mockResolvedValue(issue({ priority: 5 }));
    mount();
    await loaded();
    fireEvent.change(priorityField(), { target: { value: "5" } });
    fireEvent.keyDown(priorityField(), { key: "Enter" });
    await waitFor(() => expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { priority: 5 }));
  });

  it("sends nothing when the value equals the server's after normalisation", async () => {
    mount();
    await loaded();
    fireEvent.change(titleField(), { target: { value: "  Fix the login " } });
    fireEvent.blur(titleField());
    expect(api.patchIssue).not.toHaveBeenCalled();
  });

  it("refuses an empty title with 'Title is required.' and sends no request", async () => {
    mount();
    await loaded();
    fireEvent.change(titleField(), { target: { value: "   " } });
    fireEvent.blur(titleField());
    expect(await screen.findByText("Title is required.")).toBeTruthy();
    expect(titleField().getAttribute("aria-describedby")).toBeTruthy();
    expect(api.patchIssue).not.toHaveBeenCalled();
    // Esc brings the saved title back and clears the error.
    fireEvent.keyDown(titleField(), { key: "Escape" });
    expect(titleField().value).toBe("Fix the login");
    expect(screen.queryByText("Title is required.")).toBeNull();
  });

  it("refuses a priority that is not a whole number", async () => {
    mount();
    await loaded();
    fireEvent.change(priorityField(), { target: { value: "1.5" } });
    fireEvent.blur(priorityField());
    expect(await screen.findByText("Priority must be a whole number.")).toBeTruthy();
    expect(api.patchIssue).not.toHaveBeenCalled();
  });

  it("keeps what was typed and says so when the storage is busy, and the next Enter repeats the write", async () => {
    api.patchIssue.mockRejectedValueOnce(refusal(503, "internal server error", "native_store_busy"));
    api.patchIssue.mockResolvedValueOnce(issue({ title: "Fix the signup" }));
    mount();
    await loaded();
    fireEvent.change(titleField(), { target: { value: "Fix the signup" } });
    fireEvent.blur(titleField());
    expect(
      await screen.findByText("The board storage is busy. Nothing was saved — try again."),
    ).toBeTruthy();
    expect(titleField().value).toBe("Fix the signup");
    fireEvent.keyDown(titleField(), { key: "Enter" });
    await waitFor(() => expect(api.patchIssue).toHaveBeenCalledTimes(2));
    await waitFor(() =>
      expect(screen.queryByText(/The board storage is busy/)).toBeNull(),
    );
  });

  it("does not overwrite a field that is being edited when the poll brings a newer value", async () => {
    const { update } = mount();
    await loaded();
    fireEvent.change(titleField(), { target: { value: "my edit" } });
    api.getIssue.mockResolvedValue(issue({ title: "Renamed elsewhere", priority: 9 }));
    update({ refreshSignal: 1 });
    await waitFor(() => expect(priorityField().value).toBe("9"));
    expect(titleField().value).toBe("my edit");
  });

  it("sends writes one at a time, the next after the answer to the previous", async () => {
    const first = deferred<NativeIssue>();
    api.patchIssue.mockReturnValueOnce(first.promise);
    api.patchIssue.mockResolvedValueOnce(issue({ title: "A", priority: 4 }));
    mount();
    await loaded();
    fireEvent.change(titleField(), { target: { value: "A" } });
    fireEvent.blur(titleField());
    fireEvent.change(priorityField(), { target: { value: "4" } });
    fireEvent.blur(priorityField());
    await waitFor(() => expect(api.patchIssue).toHaveBeenCalledTimes(1));
    first.resolve(issue({ title: "A" }));
    await waitFor(() => expect(api.patchIssue).toHaveBeenCalledTimes(2));
    expect(api.patchIssue).toHaveBeenNthCalledWith(2, "native:aaaa", { priority: 4 });
  });

  it("writes to the issue the field showed when the panel moved to another issue, and the board says a refusal", async () => {
    api.patchIssue.mockRejectedValue(refusal(403));
    const { props, update } = mount();
    await loaded();
    fireEvent.change(titleField(), { target: { value: "Fix the signup" } });
    // Leaving the field precedes the click on another card: the write starts
    // for the issue shown, then the panel is pointed at the other one.
    fireEvent.blur(titleField());
    update({ issueId: "native:bbbb" });
    await waitFor(() =>
      expect(props.onStaleWriteFailed).toHaveBeenCalledWith(
        "Could not save “Fix the login”: You do not have permission to change this issue.",
      ),
    );
    expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { title: "Fix the signup" });
  });

  it("saves labels at each add and each removal, as the whole list", async () => {
    api.patchIssue.mockImplementation(async (_id: string, patch: { labels: string[] }) =>
      issue({ labels: patch.labels }),
    );
    mount();
    await loaded();
    const labels = screen.getByLabelText(/^Labels/) as HTMLInputElement;
    fireEvent.change(labels, { target: { value: "infra" } });
    fireEvent.keyDown(labels, { key: "Enter" });
    await waitFor(() =>
      expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { labels: ["bug", "infra"] }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Remove bug" }));
    await waitFor(() =>
      expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { labels: ["infra"] }),
    );
  });

  it("saves the assignee when the field is left, and clears it as a clear", async () => {
    api.patchIssue.mockResolvedValue(issue({ assignee: "" }));
    mount({}, issue({ assignee: "my-bot" }));
    await screen.findByDisplayValue("my-bot");
    const assignee = screen.getByLabelText(/^Assignee/) as HTMLInputElement;
    fireEvent.change(assignee, { target: { value: "" } });
    fireEvent.blur(assignee);
    await waitFor(() => expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { assignee: "" }));
  });

  it("saves the description when focus leaves the whole editor, not when it moves to the Edit/Preview switch", async () => {
    api.patchIssue.mockResolvedValue(issue({ body: "new text" }));
    mount();
    await loaded();
    const editor = screen.getByRole("textbox", { name: "Description" });
    fireEvent.change(editor, { target: { value: "  new text  " } });
    fireEvent.blur(editor, { relatedTarget: screen.getByRole("button", { name: "Preview" }) });
    expect(api.patchIssue).not.toHaveBeenCalled();
    fireEvent.blur(screen.getByRole("group", { name: "Description" }).querySelector("button")!, {
      relatedTarget: document.body,
    });
    await waitFor(() =>
      expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { body: "new text" }),
    );
  });
});

describe("task panel — board fields", () => {
  const fieldsBoard = {
    ...board,
    fields: [
      { name: "severity", display: "Severity", type: "enum", enum_values: ["low", "high"] },
      { name: "points", type: "number" },
      { name: "needed", type: "text", required: true },
      { name: "due", type: "date" },
      { name: "flag", type: "bool" },
    ],
  } as unknown as NativeBoard;

  it("shows one block per board field, labelled '<display or name> (<type>)'", async () => {
    mount({ board: fieldsBoard }, issue({ fields: { severity: "low", points: 3, needed: "x", flag: true } }));
    await loaded();
    for (const label of [/^Severity \(enum\)/, /^points \(number\)/, /^needed \(text\)/, /^due \(date\)/, /^flag \(bool\)/]) {
      expect(screen.getByLabelText(label)).toBeTruthy();
    }
  });

  it("saves a select field at the moment of choosing, an empty optional field as null", async () => {
    api.patchIssue.mockImplementation(async (_id: string, patch: { fields: Record<string, unknown> }) =>
      issue({ fields: patch.fields }),
    );
    mount({ board: fieldsBoard }, issue({ fields: { severity: "low", needed: "x" } }));
    await loaded();
    const severity = screen.getByLabelText(/^Severity/) as HTMLSelectElement;
    fireEvent.change(severity, { target: { value: "high" } });
    await waitFor(() =>
      expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { fields: { severity: "high" } }),
    );
    fireEvent.change(severity, { target: { value: "" } });
    await waitFor(() =>
      expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { fields: { severity: null } }),
    );
  });

  it("refuses an empty required field with 'This field is required.' without a request", async () => {
    mount({ board: fieldsBoard }, issue({ fields: { needed: "x" } }));
    await loaded();
    const needed = screen.getByLabelText(/^needed/) as HTMLInputElement;
    fireEvent.change(needed, { target: { value: "" } });
    fireEvent.blur(needed);
    expect(await screen.findByText("This field is required.")).toBeTruthy();
    expect(api.patchIssue).not.toHaveBeenCalled();
  });

  it("shows the server's text under the field the operator edited when the merged set fails the board's check", async () => {
    api.patchIssue.mockRejectedValue(refusal(400, 'required field "needed" missing'));
    mount({ board: fieldsBoard }, issue({ fields: {} }));
    await loaded();
    const points = screen.getByLabelText(/^points/) as HTMLInputElement;
    fireEvent.change(points, { target: { value: "4" } });
    fireEvent.blur(points);
    expect(await screen.findByText('required field "needed" missing')).toBeTruthy();
    expect(points.value).toBe("4");
  });

  it("sends a date typed in local time as the same moment in UTC", async () => {
    api.patchIssue.mockImplementation(async (_id: string, patch: { fields: Record<string, unknown> }) =>
      issue({ fields: patch.fields }),
    );
    mount({ board: fieldsBoard }, issue({ fields: { needed: "x" } }));
    await loaded();
    const due = screen.getByLabelText(/^due/) as HTMLInputElement;
    fireEvent.change(due, { target: { value: "2026-07-15T10:30" } });
    fireEvent.blur(due);
    const expected = new Date(2026, 6, 15, 10, 30).toISOString().replace(".000Z", "Z");
    await waitFor(() =>
      expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { fields: { due: expected } }),
    );
  });
});

describe("task panel — column, 'Let's go', Delete, Approve & triage", () => {
  it("changes the column with the same transition as a drag", async () => {
    const { props } = mount();
    await loaded();
    fireEvent.change(screen.getByLabelText(/^Column/), { target: { value: "ready" } });
    await waitFor(() =>
      expect(props.transition).toHaveBeenCalledWith("native:aaaa", "ready", expect.any(Function)),
    );
  });

  it("shows a refused transition in the strip under the header and keeps the old column", async () => {
    const transition = vi.fn(async (_id: string, _to: string, reportError: (e: unknown) => void) => {
      reportError(refusal(409, "card is claimed by a running dispatcher"));
      return false;
    });
    mount({ transition });
    await loaded();
    const select = screen.getByLabelText(/^Column/) as HTMLSelectElement;
    fireEvent.change(select, { target: { value: "ready" } });
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("card is claimed by a running dispatcher");
    await waitFor(() => expect(select.value).toBe("review"));
  });

  it("does not carry one issue's refusal strip over to the next issue", async () => {
    const transition = vi.fn(async (_id: string, _to: string, reportError: (e: unknown) => void) => {
      reportError(refusal(409, "claimed by a dispatcher"));
      return false;
    });
    const { update } = mount({ transition });
    await loaded();
    fireEvent.change(screen.getByLabelText(/^Column/), { target: { value: "ready" } });
    await screen.findByRole("alert");
    update({ issueId: "native:bbbb" });
    await screen.findByRole("heading", { level: 2, name: "Other issue" });
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("shows the board's column list in board order, the current column by name when the board lacks it", async () => {
    mount({}, issue({ state: "archived" }));
    await screen.findByDisplayValue("Fix the login");
    const select = screen.getByLabelText(/^Column/) as HTMLSelectElement;
    expect(Array.from(select.options).map((o) => o.textContent)).toEqual([
      "Inbox",
      "Ready",
      "review",
      "archived",
    ]);
    expect(select.value).toBe("archived");
  });

  it("offers '▶ Let's go' only in a column before the dispatch lane, and runs it", async () => {
    const { props, unmount } = mount({}, issue({ state: "inbox" }));
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "▶ Let's go" }));
    await waitFor(() =>
      expect(props.dispatchIssue).toHaveBeenCalledWith("native:aaaa", expect.any(Function)),
    );
    unmount();
    mount({}, issue({ state: "review" }));
    await loaded();
    expect(screen.queryByRole("button", { name: "▶ Let's go" })).toBeNull();
  });

  it("Delete asks the board to confirm and delete; a refusal is shown under the header", async () => {
    const deleteIssue = vi.fn().mockRejectedValue(refusal(500, "boom"));
    mount({ deleteIssue });
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    expect((await screen.findByRole("alert")).textContent).toContain("Could not save: server error.");
    expect(deleteIssue).toHaveBeenCalledWith("native:aaaa");
  });

  it("turns 'deleted' when Delete answers 404", async () => {
    mount({ deleteIssue: vi.fn().mockRejectedValue(refusal(404, "not found")) });
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    expect(await screen.findByText("This issue was deleted")).toBeTruthy();
  });

  it("swaps needs:approval for triage:auto from the banner, and shows a refusal in the banner itself", async () => {
    api.patchIssue.mockRejectedValueOnce(refusal(403));
    api.patchIssue.mockResolvedValueOnce(issue({ labels: ["bug", "triage:auto"] }));
    mount({}, issue({ labels: ["bug", "needs:approval"] }));
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Approve & triage" }));
    expect(await screen.findByText("You do not have permission to change this issue.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Approve & triage" }));
    await waitFor(() =>
      expect(api.patchIssue).toHaveBeenLastCalledWith("native:aaaa", {
        labels: ["bug", "triage:auto"],
      }),
    );
  });
});

describe("task panel — the bot block", () => {
  it("refuses to save while a required argument of the chosen bot is empty, then saves bot and arguments together", async () => {
    api.patchIssue.mockResolvedValue(issue({ bot: "my-bot", bot_args: { topic: "jazz" } }));
    mount({}, issue({ bot: "my-bot" }));
    await loaded();
    // topic has no default in the fixture, so it is required.
    expect(screen.getByText("Required arguments missing")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Required bot arguments are missing.")).toBeTruthy();
    expect(api.patchIssue).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText(/topic/), { target: { value: "jazz" } });
    expect(screen.getByText("Unsaved changes")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", {
        bot: "my-bot",
        bot_args: { topic: "jazz" },
      }),
    );
    await waitFor(() => expect(screen.queryByText("Unsaved changes")).toBeNull());
  });

  it("clears the bot and the arguments with an empty bot and {}", async () => {
    api.patchIssue.mockResolvedValue(issue());
    mount({}, issue({ bot: "my-bot", bot_args: { topic: "jazz" } }));
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "pick no bot" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove topic" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { bot: "", bot_args: {} }),
    );
  });

  it("does not overwrite an unsaved block when the poll brings the server's values; the Save button does the write", async () => {
    const { update } = mount({}, issue({ bot: "my-bot", bot_args: { topic: "a" } }));
    await loaded();
    fireEvent.change(screen.getByLabelText(/topic/), { target: { value: "mine" } });
    api.getIssue.mockResolvedValue(issue({ bot: "my-bot", bot_args: { topic: "theirs" } }));
    update({ refreshSignal: 1 });
    await waitFor(() => expect(api.getIssue).toHaveBeenCalledTimes(2));
    expect((screen.getByLabelText(/topic/) as HTMLInputElement).value).toBe("mine");
  });

  it("never shows or sends the server's reserved launch-context keys", async () => {
    api.patchIssue.mockResolvedValue(issue());
    mount({}, issue({ bot: "my-bot", bot_args: { topic: "a", __iterion_project_path: "acme/widgets" } }));
    await loaded();
    expect(screen.queryByText(/__iterion_project_path/)).toBeNull();
    fireEvent.change(screen.getByLabelText(/topic/), { target: { value: "b" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", {
        bot: "my-bot",
        bot_args: { topic: "b" },
      }),
    );
  });
});

describe("task panel — blockers and relations", () => {
  it("shows 'No blockers' and 'Add blocker' on an issue without blockers, and hides Blocks and Parent", async () => {
    mount();
    await loaded();
    expect(screen.getByText("No blockers")).toBeTruthy();
    expect(screen.getByRole("button", { name: /Add blocker/ })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Blocks" })).toBeNull();
    expect(screen.queryByRole("heading", { name: "Parent" })).toBeNull();
  });

  it("adds a blocker chosen from the board's issues (never the issue itself) with the whole list", async () => {
    api.patchIssue.mockResolvedValue(issue({ blockers: ["native:bbbb"] }));
    mount();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: /Add blocker/ }));
    const listbox = await screen.findByRole("listbox");
    expect(within(listbox).queryByText("Fix the login")).toBeNull();
    fireEvent.mouseDown(within(listbox).getByText("Other issue"));
    await waitFor(() =>
      expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { blockers: ["native:bbbb"] }),
    );
  });

  it("shows a cycle refusal in the strip under the header and keeps the list", async () => {
    api.patchIssue.mockRejectedValue(refusal(400, "blockers: cycle detected"));
    mount();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: /Add blocker/ }));
    fireEvent.mouseDown(within(await screen.findByRole("listbox")).getByText("Other issue"));
    expect((await screen.findByRole("alert")).textContent).toContain("blockers: cycle detected");
    expect(screen.getByText("No blockers")).toBeTruthy();
  });

  it("lists blockers with their column, removes one with the list minus it, and returns the focus to 'Add blocker'", async () => {
    api.patchIssue.mockResolvedValue(issue({ blockers: [] }));
    mount({}, issue({ blockers: ["native:bbbb"] }));
    await loaded();
    expect(screen.getByRole("link", { name: "Other issue" })).toBeTruthy();
    expect(screen.getByText(/Ready/, { selector: "span" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Remove blocker Other issue" }));
    await waitFor(() =>
      expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { blockers: [] }),
    );
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole("button", { name: /Add blocker/ })),
    );
  });

  it("opens a related issue in the panel from its link (a plain click), even one the filters hide", async () => {
    const { props } = mount({}, issue({ blockers: ["native:bbbb"] }));
    await loaded();
    fireEvent.click(screen.getByRole("link", { name: "Other issue" }));
    expect(props.onOpenIssue).toHaveBeenCalledWith("native:bbbb");
  });

  it("shows a blocker the board does not know once per opening: found, deleted (no link) or id-only on another failure", async () => {
    mount({ boardIssues: [issue()] }, issue({ blockers: ["native:bbbb", "native:gone"] }));
    await loaded();
    expect(await screen.findByRole("link", { name: "Other issue" })).toBeTruthy();
    expect(await screen.findByText("deleted")).toBeTruthy();
    expect(screen.queryByRole("link", { name: /native:gone/ })).toBeNull();
    const asked = api.getIssue.mock.calls.map((c) => c[0]);
    expect(asked.filter((id) => id === "native:gone")).toHaveLength(1);
  });

  it("lists the issues that block this one under 'Blocks', and the parent under 'Parent'", async () => {
    const blocked = issue({ id: "native:cccc", title: "Waits for the login", blockers: ["aaaa"] });
    mount(
      { boardIssues: [issue({ parent_id: "native:bbbb" }), other, blocked] },
      issue({ parent_id: "native:bbbb" }),
    );
    await screen.findByDisplayValue("Fix the login");
    expect(screen.getByRole("heading", { name: "Blocks" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Waits for the login" })).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Parent" })).toBeTruthy();
  });
});

describe("task panel — run state blocks", () => {
  it("shows 'Last run result' from the run record when the issue has no last_run_status (FT-9), in either mode", async () => {
    runs.getRun.mockResolvedValue({
      run: {
        id: "run-1",
        status: "failed",
        error: "tool exploded",
        failure_code: "tool_failed",
        finished_at: "2026-07-13T12:00:00Z",
      },
    });
    mount({}, issue({ last_run_id: "run-1" }));
    await loaded();
    expect(await screen.findByText(/Last run: failed/)).toBeTruthy();
    expect(screen.getByText("tool exploded")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Last run result" })).toBeTruthy();
  });

  it("shows 'Dispatcher gave up' only while the stamp is current", async () => {
    const stamp = { state: "review", run_id: "run-1", attempts: 3, reason: "budget" };
    const { unmount } = mount({}, issue({ last_run_id: "run-1", gave_up: stamp }));
    await loaded();
    expect(
      screen.getByText("The dispatcher gave up on this issue after 3 attempts."),
    ).toBeTruthy();
    expect(screen.getByText("Reason: budget")).toBeTruthy();
    unmount();
    mount({}, issue({ last_run_id: "run-1", state: "ready", gave_up: stamp }));
    await loaded();
    expect(screen.queryByText(/gave up/)).toBeNull();
  });

  it("shows 'Did not start' attempts newest first, 'Claimed by' and the dates", async () => {
    mount(
      {},
      issue({
        claim: "dispatcher-1",
        launch_failures: [
          { at: "2026-07-13T10:00:00Z", error: "first failure", hook: "hook_one", exit_code: 1 },
          { at: "2026-07-13T11:00:00Z", error: "second failure", hook: "hook_two", exit_code: 2 },
        ],
        state_at: "2026-07-13T09:00:00Z",
      }),
    );
    await loaded();
    const failures = screen.getAllByTestId("launch-failure");
    expect(failures).toHaveLength(2);
    expect(failures[0]?.textContent).toContain("hook_two");
    expect(failures[1]?.textContent).toContain("hook_one");
    expect(screen.getByText("Claimed by dispatcher-1")).toBeTruthy();
    expect(screen.getByText("Created")).toBeTruthy();
    expect(screen.getByText("Column changed")).toBeTruthy();
  });

  it("hides the blocks and dates that have no data, and a zero 'Column changed' time", async () => {
    mount({}, issue({ state_at: "0001-01-01T00:00:00Z" }));
    await loaded();
    expect(screen.queryByTestId("last-run-result")).toBeNull();
    expect(screen.queryByTestId("launch-failures-section")).toBeNull();
    expect(screen.queryByText(/Claimed by/)).toBeNull();
    expect(screen.queryByText("Column changed")).toBeNull();
  });
});

describe("task panel — waiting for input and tabs", () => {
  const paused = {
    run: {
      id: "run-1",
      status: "paused_waiting_human",
      checkpoint: {
        node_id: "approval",
        interaction_id: "run-1_approval",
        interaction_questions: { q: "ok?" },
      },
    },
    executions: [],
    last_seq: 0,
  };

  it("shows the waiting strip while the last run is paused for a human, and 'Answer' goes to Activity and focuses the first answer field", async () => {
    runs.getRun.mockResolvedValue(paused);
    mount({}, issue({ last_run_id: "run-1" }));
    await loaded();
    expect(await screen.findByText("This issue is waiting for your input.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Answer" }));
    expect(screen.getByRole("tab", { name: "Activity" }).getAttribute("aria-selected")).toBe("true");
    await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText("Answer field")));
  });

  it("has no waiting strip for a run in another status", async () => {
    runs.getRun.mockResolvedValue({ run: { id: "run-1", status: "running" } });
    mount({}, issue({ last_run_id: "run-1" }));
    await loaded();
    await waitFor(() => expect(runs.getRun).toHaveBeenCalled());
    expect(screen.queryByText("This issue is waiting for your input.")).toBeNull();
  });

  it("opens on Details, and the selected tab survives switching the issue", async () => {
    const { update } = mount();
    await loaded();
    expect(screen.getByRole("tab", { name: "Details" }).getAttribute("aria-selected")).toBe("true");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "Activity" }), { button: 0 });
    fireEvent.click(screen.getByRole("tab", { name: "Activity" }));
    await waitFor(() =>
      expect(screen.getByRole("tab", { name: "Activity" }).getAttribute("aria-selected")).toBe("true"),
    );
    update({ issueId: "native:bbbb" });
    await screen.findByRole("heading", { level: 2, name: "Other issue" });
    expect(screen.getByRole("tab", { name: "Activity" }).getAttribute("aria-selected")).toBe("true");
  });

  it("Activity keeps the run history of the old window: the run entry, its console link and View diff", async () => {
    runs.getRun.mockResolvedValue({ run: { id: "run-1", status: "finished" } });
    mount({}, issue({ last_run_id: "run-1", runs: [{ run_id: "run-1", at: "2026-07-13T10:00:00Z" }] }));
    await loaded();
    fireEvent.mouseDown(screen.getByRole("tab", { name: "Activity" }), { button: 0 });
    fireEvent.click(screen.getByRole("tab", { name: "Activity" }));
    expect(await screen.findByRole("button", { name: "View diff" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "run-1" })).toBeTruthy();
  });
});

describe("task panel — pull requests block", () => {
  const linked = issue({
    external: { provider: "github", connection_id: "c1", repo: "acme/widgets", number: 0 },
  });

  it("is absent in local mode and for an issue without a repository link", async () => {
    mount({}, linked);
    await loaded();
    expect(screen.queryByRole("heading", { name: "Pull requests" })).toBeNull();
    cleanup();
    useServerInfoStore.setState({ info: { mode: "cloud" } } as never);
    mount();
    await loaded();
    expect(screen.queryByRole("heading", { name: "Pull requests" })).toBeNull();
  });

  it("is visible for a linked issue in the cloud even with no pull requests, so the first can be opened", async () => {
    useServerInfoStore.setState({ info: { mode: "cloud" } } as never);
    mount({}, linked);
    await loaded();
    expect(await screen.findByRole("heading", { name: "Pull requests" })).toBeTruthy();
    expect(await screen.findByText("No pull requests linked to this card yet.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "+ Open PR" })).toBeTruthy();
    expect(api.listIssuePulls).toHaveBeenCalledWith("native:aaaa");
  });

  it("shows the server's own text for a refused list, not the transport's wrapper", async () => {
    useServerInfoStore.setState({ info: { mode: "cloud" } } as never);
    api.listIssuePulls.mockRejectedValue(refusal(502, "GitHub returned 401 for acme/widgets"));
    mount({}, linked);
    await loaded();
    expect(await screen.findByText("GitHub returned 401 for acme/widgets")).toBeTruthy();
    expect(screen.queryByText(/API error 502/)).toBeNull();
    expect(screen.queryByText("Could not save: server error.")).toBeNull();
  });

  it("opens a pull request: needs both branches, then reports 'Opened PR #<n>' and re-reads the list", async () => {
    useServerInfoStore.setState({ info: { mode: "cloud" } } as never);
    api.createIssuePull.mockResolvedValue({ number: 7, title: "t", state: "open" });
    mount({}, linked);
    await loaded();
    fireEvent.click(await screen.findByRole("button", { name: "+ Open PR" }));
    fireEvent.click(screen.getByRole("button", { name: "Open PR" }));
    expect(await screen.findByText("Source and target branch are required.")).toBeTruthy();
    expect(api.createIssuePull).not.toHaveBeenCalled();
    fireEvent.change(screen.getByPlaceholderText("feature/my-branch"), { target: { value: "fix" } });
    fireEvent.change(screen.getByPlaceholderText("main"), { target: { value: "main" } });
    fireEvent.click(screen.getByRole("button", { name: "Open PR" }));
    await waitFor(() =>
      expect(api.createIssuePull).toHaveBeenCalledWith("native:aaaa", {
        source_branch: "fix",
        target_branch: "main",
        draft: false,
      }),
    );
    await waitFor(() => expect(api.listIssuePulls).toHaveBeenCalledTimes(2));
  });

  it("re-reads the list on the board's Refresh and not on its own", async () => {
    useServerInfoStore.setState({ info: { mode: "cloud" } } as never);
    const { update } = mount({}, linked);
    await loaded();
    await screen.findByText("No pull requests linked to this card yet.");
    expect(api.listIssuePulls).toHaveBeenCalledTimes(1);
    update({ refreshSignal: 1 });
    await waitFor(() => expect(api.listIssuePulls).toHaveBeenCalledTimes(2));
  });
});

describe("task panel — the Activity feed in the frame", () => {
  const openActivity = async () => {
    fireEvent.mouseDown(screen.getByRole("tab", { name: "Activity" }), { button: 0 });
    fireEvent.click(screen.getByRole("tab", { name: "Activity" }));
    return screen.findByRole("region", { name: "Activity" });
  };
  const ev = (type: string, at: string, payload?: Record<string, unknown>) => ({
    seq: 1,
    timestamp: at,
    type,
    issue_id: "native:aaaa",
    ...(payload ? { payload } : {}),
  });

  it("builds the feed from the events route, the comments and the runs, in time order", async () => {
    api.getIssueEvents.mockResolvedValue([
      ev("issue_created", "2026-07-13T10:00:00Z", { state: "inbox" }),
      ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "inbox", to: "ready" }),
      ev("issue_updated", "2026-07-13T10:02:00Z", { fields: ["title"] }),
    ]);
    runs.getRun.mockResolvedValue({ run: { id: "run-1", status: "finished" } });
    mount(
      {},
      issue({
        runs: [{ run_id: "run-1", at: "2026-07-13T10:03:00Z" }],
        comments: [{ id: "c1", author: "operator", body: "ship it", created_at: "2026-07-13T10:04:00Z" }],
      }),
    );
    await loaded();
    const feed = await openActivity();
    await waitFor(() => expect(feed.querySelectorAll("li[data-feed-entry]")).toHaveLength(4));
    const entries = Array.from(feed.querySelectorAll("li[data-feed-entry]")).map((n) =>
      n.getAttribute("data-feed-entry"),
    );
    expect(entries).toEqual(["created", "event:1", "run:run-1", "comment:c1"]);
    expect(within(feed).getByText("Issue created in")).toBeTruthy();
    expect(feed.textContent).toContain("Moved from Inbox to Ready");
    expect(feed.textContent).toContain("ship it");
    // The title edit is not an entry.
    expect(feed.textContent).not.toMatch(/title/i);
  });

  it("asks for the events together with the issue, and not for a panel that is not open", async () => {
    mount();
    await loaded();
    await waitFor(() => expect(api.getIssueEvents).toHaveBeenCalledWith("native:aaaa"));
    expect(api.getIssueEvents).toHaveBeenCalledTimes(1);
  });

  it("resolves an issue the feed names with the Details tab's one request per id", async () => {
    api.getIssueEvents.mockResolvedValue([
      ev("issue_blockers_updated", "2026-07-13T10:01:00Z", { blockers: ["native:bbbb"] }),
    ]);
    mount({ boardIssues: [issue()] }, issue({ blockers: ["native:bbbb"] }));
    await loaded();
    await screen.findByRole("link", { name: "Other issue" });
    await openActivity();
    expect(await screen.findByText(/Blocked by/)).toBeTruthy();
    await waitFor(() => expect(screen.getAllByRole("link", { name: "Other issue" }).length).toBeGreaterThan(0));
    const asked = api.getIssue.mock.calls.map((c) => c[0]);
    expect(asked.filter((id) => id === "native:bbbb")).toHaveLength(1);
  });

  it("says the history is missing when the first events request fails, keeping comments and runs, and the frame stays quiet", async () => {
    api.getIssueEvents.mockRejectedValue(refusal(500, "journal unreadable"));
    mount({}, issue({ comments: [{ id: "c1", author: "operator", body: "still here", created_at: "2026-07-13T10:04:00Z" }] }));
    await loaded();
    const feed = await openActivity();
    expect(await screen.findByText("The event history could not be loaded — showing comments and runs only.")).toBeTruthy();
    expect(feed.textContent).toContain("still here");
    expect(screen.queryByText("Could not refresh — retrying.")).toBeNull();
  });

  it("is not 'deleted' when only the events route answers 404", async () => {
    api.getIssueEvents.mockRejectedValue(refusal(404, "issue not found"));
    mount();
    await loaded();
    await openActivity();
    await screen.findByText("The event history could not be loaded — showing comments and runs only.");
    expect(screen.queryByText("This issue was deleted")).toBeNull();
  });

  it("has no axe violations on the Activity tab", async () => {
    runs.getRun.mockResolvedValue({ run: { id: "run-1", status: "finished" } });
    mount({}, issue({ runs: [{ run_id: "run-1", at: "2026-07-13T10:03:00Z" }], last_run_id: "run-1" }));
    await loaded();
    await openActivity();
    await screen.findByText("finished");
    await expectNoViolationsStrict(document.body, "board task panel, Activity tab", [
      {
        rule: "focus-order-semantics",
        node: "role=separator",
        reason:
          "the panel's width grip is a window splitter (role=separator with aria-valuenow is a widget, ARIA 1.2) — the same primitive and the same waiver as the /pipelines drawer; its keyboard contract is pinned by the width tests",
      },
    ]);
  });
});
