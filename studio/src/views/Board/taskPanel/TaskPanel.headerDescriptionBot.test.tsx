// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { expectNoViolationsStrict, setupMatchMedia } from "@/__tests__/a11y/axeHelpers";
import { ApiError } from "@/api/client";
import type { NativeBoard, NativeIssue } from "@/api/native";
import { useServerInfoStore } from "@/store/serverInfo";

import TaskPanel, { resetTaskPanelMemory, type TaskPanelProps } from "./TaskPanel";
import { TASK_PANEL_POLL_MS } from "./useTaskPanelIssue";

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
vi.mock("@/components/Runs/conversation/HumanPromptForm", () => ({ default: () => null }));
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
  BotPicker: ({ value, onChange }: { value: string; onChange: (b: string) => void }) => (
    <div>
      <output data-testid="picked-bot">{value}</output>
      <button type="button" onClick={() => onChange("other-bot")}>
        pick other-bot
      </button>
    </div>
  ),
}));

const board = {
  states: [{ name: "ready", display: "Ready" }, { name: "review" }],
  fields: [],
} as unknown as NativeBoard;

const issue = (partial: Partial<NativeIssue> = {}): NativeIssue => ({
  id: "native:aaaa",
  title: "Fix the login",
  state: "ready",
  body: "details",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...partial,
});
const other = issue({ id: "native:bbbb", title: "Other issue", body: "other body" });

const withBot = (topic: string, partial: Partial<NativeIssue> = {}): NativeIssue =>
  issue({ bot: "my-bot", bot_args: { topic }, ...partial });

const refusal = (status: number, detail = "") =>
  new ApiError(status, `API error ${status}: ${detail}`, undefined, detail);

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

function mount(data: NativeIssue = issue(), over: Partial<TaskPanelProps> = {}) {
  api.getIssue.mockImplementation(async (id: string) => (id === other.id ? other : data));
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

const loaded = () => screen.findByRole("tab", { name: "Details" });

// The next poll of the open panel brings `next` (the fake clock is on).
async function poll(next: NativeIssue) {
  api.getIssue.mockResolvedValue(next);
  await act(() => vi.advanceTimersByTimeAsync(TASK_PANEL_POLL_MS));
}

// Focus moves as in a browser, raising blur on the field left; a Radix tab is
// selected by receiving the focus.
const focus = async (el: HTMLElement) => {
  await act(async () => el.focus());
};
const openTab = (name: "Details" | "Activity") => focus(screen.getByRole("tab", { name }));

const facts = () => document.querySelector<HTMLElement>("[data-header-facts]")!;
const description = () =>
  screen.getByRole("heading", { name: "Description" }).parentElement!.parentElement!;
const editButton = () => screen.getByRole("button", { name: "Edit description" });
const editor = () => screen.getByRole("textbox", { name: "Description" }) as HTMLTextAreaElement;
const editorOrNull = () => screen.queryByRole("textbox", { name: "Description" });
const openEditor = () => {
  fireEvent.click(editButton());
  return editor();
};
const typeDescription = (value: string) => fireEvent.change(editor(), { target: { value } });
const elsewhere = () => screen.getByLabelText(/^Title/) as HTMLInputElement;

const topic = () => screen.getByLabelText(/topic/) as HTMLInputElement;
const typeTopic = (value: string) => fireEvent.change(topic(), { target: { value } });
const saveButton = () => screen.getByText("Save").closest("button")!;
const CONFLICT = "The bot or its arguments changed on the server while you were editing.";
const conflict = () => screen.queryByText(CONFLICT);
const unsaved = () => screen.queryByText("Unsaved changes");

beforeEach(() => {
  window.localStorage.clear();
  resetTaskPanelMemory();
  api.getIssue.mockReset();
  api.getIssueEvents.mockReset().mockResolvedValue([]);
  api.patchIssue.mockReset();
  api.listIssuePulls.mockReset().mockResolvedValue([]);
  useServerInfoStore.setState({ info: null } as never);
  Object.defineProperty(window, "innerWidth", { value: 1920, configurable: true, writable: true });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("task panel — header facts", () => {
  const full = issue({
    bot: "my-bot",
    bot_args: { topic: "a" },
    priority: 2,
    assignee: "implementer",
    labels: ["feature", "infra"],
  });

  it("shows column, priority, bot, assignee and every label, on Details and on Activity", async () => {
    mount(full);
    await loaded();
    const check = () => {
      const line = within(facts());
      expect(line.getByText("Ready")).toBeTruthy();
      expect(line.getByText("P2")).toBeTruthy();
      expect(line.getByText("Priority 2")).toBeTruthy();
      expect(line.getByTitle("Priority 2 — higher numbers sort first")).toBeTruthy();
      expect(line.getByText("🤖 my-bot")).toBeTruthy();
      expect(line.getByText("Bot my-bot")).toBeTruthy();
      expect(line.getByTitle("Bot: my-bot")).toBeTruthy();
      expect(line.getByText("@implementer")).toBeTruthy();
      expect(line.getByText("Assignee implementer")).toBeTruthy();
      expect(line.getByTitle("Assignee: implementer")).toBeTruthy();
      const labels = within(line.getByRole("list", { name: "Labels" })).getAllByRole("listitem");
      expect(labels.map((l) => l.textContent)).toEqual(["feature", "infra"]);
    };
    check();
    await openTab("Activity");
    expect(screen.getByRole("tab", { name: "Activity" }).getAttribute("aria-selected")).toBe("true");
    check();
  });

  it.each([0, -1])("shows the column alone for an empty issue with priority %i", async (priority) => {
    mount(issue({ priority }));
    await loaded();
    expect(facts().textContent).toBe("Ready");
  });

  it("follows a label changed elsewhere on the next poll, without reopening", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    mount(issue({ labels: ["old"] }));
    await loaded();
    await poll(issue({ labels: ["new"] }));
    expect(within(facts()).getByText("new")).toBeTruthy();
    expect(within(facts()).queryByText("old")).toBeNull();
  });

  it("keeps long values whole in tooltips, clipped, unfocusable, with 'Close panel' in place", async () => {
    const bot = "implement-feature-with-exhaustive-cross-package-verification";
    const label = "billing-invoices-rendering-pipeline-migration-phase-two";
    mount(issue({ bot, labels: [label], assignee: "release-captain" }));
    await loaded();
    const line = within(facts());
    expect(line.getByTitle(`Bot: ${bot}`).querySelector("[data-clamp-text]")).toBeTruthy();
    expect(line.getByTitle(label).querySelector("[data-clamp-text]")).toBeTruthy();
    expect(facts().querySelector("[tabindex], button, a, input")).toBeNull();
    expect(screen.getByRole("button", { name: "Close panel" })).toBeTruthy();
  });

  it("shows the board list's copy while loading, and no facts line without one", async () => {
    const pending = deferred<NativeIssue>();
    const data = issue({ priority: 3 });
    const first = mount(data, { seed: data });
    api.getIssue.mockReturnValue(pending.promise);
    first.unmount();
    render(
      <QueryClientProvider client={new QueryClient()}>
        <TaskPanel {...first.props} />
      </QueryClientProvider>,
    );
    expect(within(facts()).getByText("P3")).toBeTruthy();
    cleanup();
    render(
      <QueryClientProvider client={new QueryClient()}>
        <TaskPanel {...first.props} seed={null} />
      </QueryClientProvider>,
    );
    expect(screen.getByText("Loading issue…")).toBeTruthy();
    expect(facts()).toBeNull();
  });

  it("never shows the unsaved draft of a field", async () => {
    mount(issue({ priority: 2 }));
    await loaded();
    fireEvent.change(screen.getByLabelText(/^Priority/), { target: { value: "9" } });
    expect(within(facts()).getByText("P2")).toBeTruthy();
    expect(within(facts()).queryByText("P9")).toBeNull();
  });
});

describe("task panel — rendered description", () => {
  it("renders headings as bold paragraphs and lists as lists, with no markup left", async () => {
    mount(issue({ body: "## Problem\n\n- first\n- second" }));
    await loaded();
    const heading = within(description()).getByText("Problem");
    expect(heading.tagName).toBe("P");
    expect(heading.className).toContain("font-semibold");
    expect(within(description()).getAllByRole("listitem").map((l) => l.textContent)).toEqual([
      "first",
      "second",
    ]);
    expect(description().textContent).not.toContain("#");
    expect(editorOrNull()).toBeNull();
  });

  it("does not open the editor on a click on the text", async () => {
    mount(issue({ body: "some words" }));
    await loaded();
    fireEvent.click(within(description()).getByText("some words"));
    expect(editorOrNull()).toBeNull();
  });

  it("'Edit' opens the source with the cursor at the end; leaving saves without a Save button", async () => {
    api.patchIssue.mockResolvedValue(issue({ body: "new text" }));
    mount(issue({ body: "old **text**" }));
    await loaded();
    const field = openEditor();
    expect(field.value).toBe("old **text**");
    expect(document.activeElement).toBe(field);
    expect(field.selectionStart).toBe(field.value.length);
    expect(screen.queryByRole("button", { name: "Edit description" })).toBeNull();
    expect(within(description()).queryByRole("button")).toBeNull();

    typeDescription("  new text  ");
    await focus(elsewhere());
    expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", { body: "new text" });
    expect(within(description()).getByText("new text")).toBeTruthy();
    expect(editorOrNull()).toBeNull();
  });

  it("sends nothing when the text equals the server's after trimming", async () => {
    mount();
    await loaded();
    openEditor();
    typeDescription("  details\n");
    await focus(elsewhere());
    expect(api.patchIssue).not.toHaveBeenCalled();
    expect(editorOrNull()).toBeNull();
  });

  it.each(["changed", null])(
    "Esc (after typing %s) discards, keeps the panel and puts the focus on 'Edit'",
    async (typed) => {
      const { props } = mount();
      await loaded();
      openEditor();
      if (typed) typeDescription(typed);
      fireEvent.keyDown(editor(), { key: "Escape" });
      expect(editorOrNull()).toBeNull();
      expect(within(description()).getByText("details")).toBeTruthy();
      expect(document.activeElement).toBe(editButton());
      expect(api.patchIssue).not.toHaveBeenCalled();
      expect(props.onClose).not.toHaveBeenCalled();
      fireEvent.keyDown(editButton(), { key: "Escape" });
      expect(props.onClose).toHaveBeenCalledTimes(1);
    },
  );

  it.each(["", "  \n "])("shows 'No description' and 'Edit' for the body %j", async (body) => {
    mount(issue({ body }));
    await loaded();
    expect(screen.getByText("No description")).toBeTruthy();
    expect(editButton()).toBeTruthy();
  });

  it("treats the body as untrusted: no script, no live javascript: link, no image request", async () => {
    mount(
      issue({
        body: [
          "<script>window.pwned = 1</script>",
          "[verify your token](javascript:alert(1))",
          "![delivery dashboard](https://example.com/screenshot.png)",
          '<img src="https://example.com/pixel.png" onerror="alert(1)">',
        ].join("\n\n"),
      }),
    );
    await loaded();
    const block = description();
    expect(block.querySelector("script, img, [src], [onerror]")).toBeNull();
    expect(block.textContent).toContain("<script>window.pwned = 1</script>");
    expect(within(block).getByText("verify your token").closest("a")).toBeNull();
    const links = Array.from(block.querySelectorAll("a"));
    expect(links.map((a) => [a.textContent, a.getAttribute("href")])).toEqual([
      ["delivery dashboard", "https://example.com/screenshot.png"],
    ]);
  });

  it("keeps the typed text and the refusal when the write fails, across a tab switch", async () => {
    api.patchIssue.mockRejectedValue(new Error("offline"));
    mount();
    await loaded();
    openEditor();
    typeDescription("kept words");
    // Leaving for the Activity tab is leaving the field: the write is made.
    await openTab("Activity");
    expect(api.patchIssue).toHaveBeenCalledTimes(1);
    expect(editorOrNull()).toBeNull();
    await openTab("Details");
    expect(editor().value).toBe("kept words");
    expect(screen.getByText("Could not reach the server.")).toBeTruthy();
    expect(editor().getAttribute("aria-invalid")).toBe("true");
    // Shown again by the tab, the editor does not take the focus.
    expect(document.activeElement).toBe(screen.getByRole("tab", { name: "Details" }));

    // The next leave repeats the write.
    await focus(editor());
    await focus(elsewhere());
    expect(api.patchIssue).toHaveBeenCalledTimes(2);
  });

  it("shows a viewer's refusal under the field and keeps the server text", async () => {
    api.patchIssue.mockRejectedValue(refusal(403, "viewers cannot write"));
    mount();
    await loaded();
    openEditor();
    typeDescription("nope");
    await focus(elsewhere());
    expect(screen.getByText("viewers cannot write")).toBeTruthy();
    expect(editor().value).toBe("nope");
  });

  it("keeps text typed after the request left as unsaved", async () => {
    const answer = deferred<NativeIssue>();
    api.patchIssue.mockReturnValue(answer.promise);
    mount();
    await loaded();
    openEditor();
    typeDescription("first");
    await focus(elsewhere());
    await focus(editor());
    typeDescription("first and more");
    await act(async () => answer.resolve(issue({ body: "first" })));
    expect(editor().value).toBe("first and more");
  });

  it("stays open and focused when the write is answered after the operator came back", async () => {
    const answer = deferred<NativeIssue>();
    api.patchIssue.mockReturnValue(answer.promise);
    mount();
    await loaded();
    openEditor();
    typeDescription("changed");
    await focus(elsewhere());
    await focus(editor());
    // Nothing is typed before the answer lands.
    await act(async () => answer.resolve(issue({ body: "changed" })));
    expect(document.activeElement).toBe(editor());
    expect(editor().value).toBe("changed");

    await focus(elsewhere());
    expect(editorOrNull()).toBeNull();
    expect(within(description()).getByText("changed")).toBeTruthy();
    expect(api.patchIssue).toHaveBeenCalledTimes(1);
  });

  it("stays open under the cursor when the server catches up with the typed text", async () => {
    api.patchIssue.mockRejectedValue(new Error("offline"));
    const { update } = mount();
    await loaded();
    openEditor();
    typeDescription("same words");
    await focus(elsewhere());
    await focus(editor());
    // The label tells when the refresh has been taken.
    api.getIssue.mockResolvedValue(issue({ body: "same words", labels: ["seen"] }));
    update({ refreshSignal: 1 });
    await within(facts()).findByText("seen");
    expect(document.activeElement).toBe(editor());

    await focus(elsewhere());
    expect(editorOrNull()).toBeNull();
    expect(within(description()).getByText("same words")).toBeTruthy();
    expect(api.patchIssue).toHaveBeenCalledTimes(1);
  });

  it("shows what the server wrote when Esc follows a request already sent", async () => {
    const answer = deferred<NativeIssue>();
    api.patchIssue.mockReturnValue(answer.promise);
    mount();
    await loaded();
    openEditor();
    typeDescription("sent");
    await focus(elsewhere());
    await focus(editor());
    fireEvent.keyDown(editor(), { key: "Escape" });
    await act(async () => answer.resolve(issue({ body: "sent" })));
    expect(editorOrNull()).toBeNull();
    expect(within(description()).getByText("sent")).toBeTruthy();
    expect(api.patchIssue).toHaveBeenCalledTimes(1);
  });

  it("stays open when only the browser window loses focus", async () => {
    mount();
    await loaded();
    const field = openEditor();
    fireEvent.blur(field);
    expect(editorOrNull()).toBeTruthy();
  });

  it("is unavailable once the issue is deleted", async () => {
    const { update } = mount();
    await loaded();
    api.getIssue.mockRejectedValue(refusal(404, "not found"));
    update({ refreshSignal: 1 });
    await screen.findByText("This issue was deleted");
    expect(editButton().matches(":disabled")).toBe(true);
    expect(within(description()).getByText("details")).toBeTruthy();
  });

  it("drops both drafts when the panel moves to another issue and back", async () => {
    const { update } = mount(withBot("a"));
    await loaded();
    openEditor();
    typeDescription("half typed");
    typeTopic("mine");
    update({ issueId: other.id });
    await screen.findByRole("heading", { level: 2, name: "Other issue" });
    update({ issueId: "native:aaaa" });
    await screen.findByRole("heading", { level: 2, name: "Fix the login" });
    await loaded();
    expect(editorOrNull()).toBeNull();
    expect(topic().value).toBe("a");
    expect(unsaved()).toBeNull();
  });

  it("has no axe violations with the editor closed and open", async () => {
    mount(issue({ body: "text", labels: ["bug"], assignee: "me", bot: "my-bot", priority: 1 }));
    await loaded();
    const waiver = [
      {
        rule: "focus-order-semantics",
        node: "role=separator",
        reason: "the width grip is a window splitter widget (see TaskPanel.test)",
      },
    ];
    await expectNoViolationsStrict(document.body, "task panel, rendered description", waiver);
    openEditor();
    await expectNoViolationsStrict(document.body, "task panel, description editor", waiver);
  });
});

describe("task panel — the bot block against a change made elsewhere", () => {
  beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true }));

  async function editing(data: NativeIssue = withBot("a")) {
    const utils = mount(data);
    await loaded();
    typeTopic("mine");
    return utils;
  }

  it("warns within one poll and disables 'Save' until a choice", async () => {
    await editing();
    expect(conflict()).toBeNull();
    await poll(withBot("theirs"));
    expect(conflict()!.closest("[role=alert]")).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
    expect(topic().value).toBe("mine");
    expect(topic().matches(":disabled")).toBe(false);
  });

  it("warns when the bot itself changed", async () => {
    await editing();
    await poll(withBot("a", { bot: "third-bot" }));
    expect(conflict()).toBeTruthy();
  });

  it("'Take new' shows the server's values, drops the edit and writes nothing", async () => {
    await editing();
    await poll(withBot("theirs"));
    fireEvent.click(screen.getByRole("button", { name: "Take new" }));
    expect(topic().value).toBe("theirs");
    expect(unsaved()).toBeNull();
    expect(conflict()).toBeNull();
    expect(document.activeElement).toBe(saveButton());
    expect(api.patchIssue).not.toHaveBeenCalled();
  });

  it("'Keep mine' and 'Save' write the block's values over the server's", async () => {
    api.patchIssue.mockResolvedValue(withBot("mine"));
    await editing();
    await poll(withBot("theirs"));
    fireEvent.click(screen.getByRole("button", { name: "Keep mine" }));
    expect(conflict()).toBeNull();
    expect(unsaved()).toBeTruthy();
    expect(document.activeElement).toBe(saveButton());
    await act(async () => fireEvent.click(saveButton()));
    expect(api.patchIssue).toHaveBeenCalledWith("native:aaaa", {
      bot: "my-bot",
      bot_args: { topic: "mine" },
    });
    expect(unsaved()).toBeNull();
    expect(topic().value).toBe("mine");
  });

  it("warns again when the server moves away from the values 'Keep mine' accepted", async () => {
    await editing();
    await poll(withBot("theirs"));
    fireEvent.click(screen.getByRole("button", { name: "Keep mine" }));
    await poll(withBot("theirs again"));
    expect(conflict()).toBeTruthy();
  });

  it("'Take new' shows the latest of several changes", async () => {
    await editing();
    await poll(withBot("second"));
    await poll(withBot("third"));
    fireEvent.click(screen.getByRole("button", { name: "Take new" }));
    expect(topic().value).toBe("third");
  });

  it("drops the edit without a warning when the server wrote exactly it", async () => {
    await editing();
    await poll(withBot("mine"));
    expect(conflict()).toBeNull();
    expect(unsaved()).toBeNull();
    // The block follows the server from here on.
    await poll(withBot("later"));
    expect(topic().value).toBe("later");
    expect(conflict()).toBeNull();
  });

  it("withdraws the warning when the server returns to the values the edit started from", async () => {
    await editing();
    await poll(withBot("theirs"));
    await poll(withBot("a"));
    expect(conflict()).toBeNull();
    expect(saveButton().disabled).toBe(false);
    expect(topic().value).toBe("mine");
  });

  it("keeps the warning when the operator types the old values back", async () => {
    await editing();
    await poll(withBot("theirs"));
    typeTopic("a");
    expect(conflict()).toBeTruthy();
    typeTopic("theirs");
    expect(conflict()).toBeNull();
    expect(unsaved()).toBeNull();
  });

  it.each([
    ["the title", withBot("a", { title: "Fix the login, again" })],
    [
      "a reserved launch-context key",
      withBot("a", { bot_args: { topic: "a", __iterion_project_path: "acme/x" } }),
    ],
  ])("does not warn when only %s changed", async (_what, next) => {
    await editing();
    await poll(next);
    expect(conflict()).toBeNull();
    expect(unsaved()).toBeTruthy();
  });

  it("treats an empty value and a missing key as different arguments", async () => {
    await editing();
    await poll(withBot("a", { bot_args: { topic: "a", extra: "" } }));
    expect(conflict()).toBeTruthy();
  });

  it("Esc in the arguments reverts them alone; the warning stays while the bot is unsaved", async () => {
    const { props } = await editing();
    fireEvent.click(screen.getByRole("button", { name: "pick other-bot" }));
    await poll(withBot("theirs"));
    // other-bot declares no vars: "topic" is a custom arg there.
    fireEvent.keyDown(screen.getByLabelText("Value for topic"), { key: "Escape" });
    expect((screen.getByLabelText("Value for topic") as HTMLInputElement).value).toBe("theirs");
    expect(screen.getByTestId("picked-bot").textContent).toBe("other-bot");
    expect(conflict()).toBeTruthy();
    expect(props.onClose).not.toHaveBeenCalled();
  });

  it("keeps the edit and its warning across a tab switch", async () => {
    await editing();
    await openTab("Activity");
    await poll(withBot("theirs"));
    await openTab("Details");
    expect(topic().value).toBe("mine");
    expect(conflict()).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
  });

  it("hides the warning while 'Save' is in flight and keeps a later change unsaved", async () => {
    const answer = deferred<NativeIssue>();
    api.patchIssue.mockReturnValue(answer.promise);
    await editing();
    await act(async () => fireEvent.click(saveButton()));
    await poll(withBot("mine"));
    expect(conflict()).toBeNull();
    typeTopic("mine and more");
    await act(async () => answer.resolve(withBot("mine")));
    expect(topic().value).toBe("mine and more");
    expect(unsaved()).toBeTruthy();
    expect(conflict()).toBeNull();
  });

  it("keeps the edit and shows the refusal in the block when 'Save' is refused", async () => {
    api.patchIssue.mockRejectedValue(refusal(403, "viewers cannot write"));
    await editing();
    await act(async () => fireEvent.click(saveButton()));
    expect(screen.getByText("viewers cannot write")).toBeTruthy();
    expect(topic().value).toBe("mine");
    await poll(withBot("theirs"));
    expect(conflict()).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Take new" }));
    expect(screen.queryByText("viewers cannot write")).toBeNull();
  });

  it("disables the block and the choice once the issue is deleted", async () => {
    await editing();
    await poll(withBot("theirs"));
    api.getIssue.mockRejectedValue(refusal(404, "not found"));
    await act(() => vi.advanceTimersByTimeAsync(TASK_PANEL_POLL_MS));
    expect(screen.getByRole("button", { name: "Keep mine" }).matches(":disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "Take new" }).matches(":disabled")).toBe(true);
    expect(saveButton().matches(":disabled")).toBe(true);
  });
});
