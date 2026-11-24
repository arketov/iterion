// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { expectNoViolationsStrict, setupMatchMedia } from "@/__tests__/a11y/axeHelpers";
import { ApiError } from "@/api/client";
import type { IssueComment, NativeBoard, NativeIssue } from "@/api/native";
import { useServerInfoStore } from "@/store/serverInfo";

import { commentComposer, resetCommentComposer } from "./commentComposer";
import TaskPanel, { resetTaskPanelMemory, type TaskPanelProps } from "./TaskPanel";

// The comment field of the Activity tab with the REAL panel frame
// (activity-tab.md, "Поле комментария"; task-panel.md, "Показ отказов записи"
// and "Что панель помнит"): what is sent, what a success and a refusal do, the
// draft per issue, Esc, the slash hint, a switch or a close during a send.

setupMatchMedia();

const api = vi.hoisted(() => ({
  getIssue: vi.fn(),
  getIssueEvents: vi.fn(),
  patchIssue: vi.fn(),
  commentIssue: vi.fn(),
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
  useAllBots: () => [],
  useBotsStore: (sel: (s: { error: null; fetch: () => void }) => unknown) =>
    sel({ error: null, fetch: () => {} }),
}));
vi.mock("../BotPicker", () => ({ BotPicker: () => null }));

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
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...partial,
});
const other = issue({ id: "native:bbbb", title: "Other issue", state: "ready" });

const stored = (id: string, body: string): IssueComment => ({
  id,
  author: "operator",
  body,
  created_at: "2026-07-13T10:30:00Z",
});

const refusal = (status: number, detail = "", code?: string) =>
  new ApiError(status, `API error ${status}: ${detail}`, code, detail);

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function mount(over: Partial<TaskPanelProps> = {}, data: NativeIssue = issue()) {
  api.getIssue.mockImplementation(async (id: string) => {
    if (id === data.id) return data;
    if (id === other.id) return other;
    throw refusal(404, "not found");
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

// The panel opens on Details; the comment field is on Activity.
async function mountOnActivity(over: Partial<TaskPanelProps> = {}, data: NativeIssue = issue()) {
  const m = mount(over, data);
  await screen.findByRole("heading", { level: 2, name: data.title });
  fireEvent.mouseDown(await screen.findByRole("tab", { name: "Activity" }), { button: 0 });
  fireEvent.click(screen.getByRole("tab", { name: "Activity" }));
  await field();
  return m;
}

const field = () =>
  screen.findByRole("textbox", { name: "Comment" }) as Promise<HTMLTextAreaElement>;
const fieldNow = () => screen.getByRole("textbox", { name: "Comment" }) as HTMLTextAreaElement;
const sendButton = () => screen.getByRole("button", { name: /^Send/ }) as HTMLButtonElement;
const type = (text: string) => fireEvent.change(fieldNow(), { target: { value: text } });
const ctrlEnter = (meta = false) =>
  fireEvent.keyDown(fieldNow(), {
    key: "Enter",
    ...(meta ? { metaKey: true } : { ctrlKey: true }),
  });

beforeEach(() => {
  window.localStorage.clear();
  resetTaskPanelMemory();
  resetCommentComposer();
  api.getIssue.mockReset();
  api.getIssueEvents.mockReset().mockResolvedValue([]);
  api.patchIssue.mockReset();
  api.commentIssue.mockReset();
  api.listIssuePulls.mockReset().mockResolvedValue([]);
  runs.getRun.mockReset().mockResolvedValue({ run: { id: "run-1", status: "finished" } });
  useServerInfoStore.setState({ info: null } as never);
  Object.defineProperty(window, "innerWidth", { value: 1920, configurable: true, writable: true });
});
afterEach(cleanup);

describe("comment field — sending", () => {
  it("has a visible 'Comment' label, the shortcut text, and starts with 'Send' unavailable", async () => {
    await mountOnActivity();
    expect(screen.getByText("Comment", { selector: "label" })).toBeTruthy();
    expect(screen.getByText("Ctrl/⌘+Enter to send")).toBeTruthy();
    expect(fieldNow().rows).toBe(3);
    expect(sendButton().disabled).toBe(true);
  });

  it("sends the text with the button as one request carrying the text alone", async () => {
    api.commentIssue.mockResolvedValue(issue({ comments: [stored("c1", "проверка")] }));
    await mountOnActivity();
    type("проверка");
    expect(sendButton().disabled).toBe(false);
    fireEvent.click(sendButton());
    await waitFor(() => expect(api.commentIssue).toHaveBeenCalledTimes(1));
    expect(api.commentIssue).toHaveBeenCalledWith("native:aaaa", "проверка");
  });

  it("sends with Ctrl+Enter and with ⌘+Enter, the text as typed (no trimming)", async () => {
    api.commentIssue.mockResolvedValue(issue({ comments: [stored("c1", "x")] }));
    await mountOnActivity();
    type("  first\n");
    ctrlEnter();
    await waitFor(() => expect(api.commentIssue).toHaveBeenCalledTimes(1));
    expect(api.commentIssue).toHaveBeenLastCalledWith("native:aaaa", "  first\n");
    await waitFor(() => expect(fieldNow().readOnly).toBe(false));
    type("second");
    ctrlEnter(true);
    await waitFor(() => expect(api.commentIssue).toHaveBeenCalledTimes(2));
    expect(api.commentIssue).toHaveBeenLastCalledWith("native:aaaa", "second");
  });

  it("does not send an empty text or a text of spaces and line breaks, by button or keys", async () => {
    await mountOnActivity();
    expect(sendButton().disabled).toBe(true);
    ctrlEnter();
    type("   \n\t \n");
    expect(sendButton().disabled).toBe(true);
    ctrlEnter();
    ctrlEnter(true);
    fireEvent.click(sendButton());
    expect(api.commentIssue).not.toHaveBeenCalled();
  });

  it("does not let a plain Enter send: it only types a line break", async () => {
    await mountOnActivity();
    type("one");
    fireEvent.keyDown(fieldNow(), { key: "Enter" });
    expect(api.commentIssue).not.toHaveBeenCalled();
  });

  it("locks the field and the button while the request runs ('Sending…') and ignores a second Ctrl+Enter", async () => {
    const pending = deferred<NativeIssue>();
    api.commentIssue.mockReturnValue(pending.promise);
    await mountOnActivity();
    type("slow");
    ctrlEnter();
    await waitFor(() => expect(sendButton().textContent).toBe("Sending…"));
    expect(sendButton().disabled).toBe(true);
    expect(fieldNow().readOnly).toBe(true);
    ctrlEnter();
    fireEvent.click(sendButton());
    expect(api.commentIssue).toHaveBeenCalledTimes(1);
    pending.resolve(issue({ comments: [stored("c1", "slow")] }));
    await waitFor(() => expect(sendButton().textContent).toBe("Send"));
    expect(api.commentIssue).toHaveBeenCalledTimes(1);
  });

  it("on success: the answer replaces the issue and the card, the comment is in the feed at once, the field is empty and keeps the focus, events are re-read", async () => {
    const written = issue({
      comments: [stored("c1", "проверка")],
      updated_at: "2026-07-13T10:31:00Z",
    });
    api.commentIssue.mockResolvedValue(written);
    const { props } = await mountOnActivity();
    const eventReads = api.getIssueEvents.mock.calls.length;
    fieldNow().focus();
    type("проверка");
    ctrlEnter();
    const feed = screen.getByRole("region", { name: "Activity" });
    expect(await within(feed).findByText("проверка")).toBeTruthy();
    expect(props.onIssueWritten).toHaveBeenCalledWith(written);
    await waitFor(() => expect(fieldNow().value).toBe(""));
    expect(commentComposer.draftOf("native:aaaa")).toBe("");
    expect(document.activeElement).toBe(fieldNow());
    expect(screen.queryByRole("alert")).toBeNull();
    await waitFor(() => expect(api.getIssueEvents.mock.calls.length).toBeGreaterThan(eventReads));
  });
});

describe("comment field — refusals", () => {
  it("503 native_store_busy: says the comment may have been saved, keeps the text, re-reads the issue and its events", async () => {
    api.commentIssue.mockRejectedValue(refusal(503, "", "native_store_busy"));
    await mountOnActivity();
    type("keep me");
    const reads = api.getIssue.mock.calls.length;
    const eventReads = api.getIssueEvents.mock.calls.length;
    ctrlEnter();
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toBe(
      "The board storage is busy. The comment may have been saved — check the feed before sending again.",
    );
    expect(fieldNow().value).toBe("keep me");
    expect(fieldNow().readOnly).toBe(false);
    expect(sendButton().disabled).toBe(false);
    expect(commentComposer.draftOf("native:aaaa")).toBe("keep me");
    await waitFor(() => expect(api.getIssue.mock.calls.length).toBeGreaterThan(reads));
    expect(api.getIssueEvents.mock.calls.length).toBeGreaterThan(eventReads);
  });

  it("ties the refusal to the field with aria-describedby, together with the slash hint's container", async () => {
    api.commentIssue.mockRejectedValue(refusal(503, "", "native_store_busy"));
    await mountOnActivity();
    type("x");
    ctrlEnter();
    const alert = await screen.findByRole("alert");
    const ids = (fieldNow().getAttribute("aria-describedby") ?? "").split(" ");
    expect(ids).toContain(alert.id);
    const hint = ids.filter((i) => i !== alert.id).map((i) => document.getElementById(i));
    expect(hint).toHaveLength(1);
    expect(hint[0]?.getAttribute("role")).toBe("status");
  });

  it.each([
    ["403 with the server's text", refusal(403, "member role required"), "member role required"],
    ["403 without text", refusal(403), "You do not have permission to change this issue."],
    ["409 with text", refusal(409, "claimed by another run"), "claimed by another run"],
    [
      "409 without text",
      refusal(409),
      "Could not save: the server rejected the request (HTTP 409).",
    ],
    ["400 with text", refusal(400, "comment: body required"), "comment: body required"],
    ["500", refusal(500), "Could not save: server error."],
    ["503 without the busy code", refusal(503), "Could not save: server error."],
    ["no network", new Error("Failed to fetch"), "Could not reach the server."],
  ])(
    "%s → the table's text under the field, the text kept, the issue re-read",
    async (_name, err, text) => {
      api.commentIssue.mockRejectedValue(err);
      await mountOnActivity();
      type("my draft");
      const reads = api.getIssue.mock.calls.length;
      fireEvent.click(sendButton());
      expect((await screen.findByRole("alert")).textContent).toBe(text);
      expect(fieldNow().value).toBe("my draft");
      expect(sendButton().disabled).toBe(false);
      await waitFor(() => expect(api.getIssue.mock.calls.length).toBeGreaterThan(reads));
    },
  );

  it("a new send clears the old refusal; success leaves none", async () => {
    api.commentIssue.mockRejectedValueOnce(refusal(500));
    api.commentIssue.mockResolvedValueOnce(issue({ comments: [stored("c1", "again")] }));
    await mountOnActivity();
    type("again");
    ctrlEnter();
    await screen.findByRole("alert");
    ctrlEnter();
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
    await waitFor(() => expect(fieldNow().value).toBe(""));
  });

  it("404 on the comment is the 'deleted' state: banner, field and Send unavailable, the draft stays", async () => {
    api.commentIssue.mockRejectedValue(refusal(404, "issue not found"));
    await mountOnActivity();
    type("nowhere to go");
    ctrlEnter();
    await screen.findByText("This issue was deleted");
    expect(fieldNow().disabled).toBe(true);
    expect(fieldNow().value).toBe("nowhere to go");
    expect(sendButton().disabled).toBe(true);
    expect(commentComposer.draftOf("native:aaaa")).toBe("nowhere to go");
  });

  it("the field and Send are unavailable when a re-read finds the issue deleted, the draft stays", async () => {
    commentComposer.setDraft("native:aaaa", "kept draft");
    const { update } = await mountOnActivity();
    expect(fieldNow().value).toBe("kept draft");
    expect(fieldNow().disabled).toBe(false);
    api.getIssue.mockRejectedValue(refusal(404, "issue not found"));
    update({ refreshSignal: 1 });
    await screen.findByText("This issue was deleted");
    expect(fieldNow().disabled).toBe(true);
    expect(fieldNow().value).toBe("kept draft");
    expect(sendButton().disabled).toBe(true);
    ctrlEnter();
    expect(api.commentIssue).not.toHaveBeenCalled();
  });
});

describe("comment field — the draft", () => {
  it("is kept apart for every issue and survives switching issues", async () => {
    const { update } = await mountOnActivity();
    type("draft A");
    update({ issueId: "native:bbbb" });
    await screen.findByRole("heading", { level: 2, name: "Other issue" });
    await waitFor(() => expect(fieldNow().value).toBe(""));
    type("draft B");
    update({ issueId: "native:aaaa" });
    await waitFor(() => expect(fieldNow().value).toBe("draft A"));
    update({ issueId: "native:bbbb" });
    await waitFor(() => expect(fieldNow().value).toBe("draft B"));
  });

  it("survives closing the panel and opening it again", async () => {
    const first = await mountOnActivity();
    type("unsent thought");
    first.unmount();
    expect(screen.queryByRole("complementary")).toBeNull();
    await mountOnActivity();
    expect(fieldNow().value).toBe("unsent thought");
  });

  it("survives a switch to the Details tab and back", async () => {
    await mountOnActivity();
    type("tab hop");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "Details" }), { button: 0 });
    fireEvent.click(screen.getByRole("tab", { name: "Details" }));
    fireEvent.mouseDown(await screen.findByRole("tab", { name: "Activity" }), { button: 0 });
    fireEvent.click(screen.getByRole("tab", { name: "Activity" }));
    expect((await field()).value).toBe("tab hop");
  });

  it("is cleared only by that issue's successful send", async () => {
    api.commentIssue.mockResolvedValue(issue({ comments: [stored("c1", "done")] }));
    const { update } = await mountOnActivity();
    type("done");
    update({ issueId: "native:bbbb" });
    await screen.findByRole("heading", { level: 2, name: "Other issue" });
    type("other draft");
    update({ issueId: "native:aaaa" });
    await waitFor(() => expect(fieldNow().value).toBe("done"));
    ctrlEnter();
    await waitFor(() => expect(fieldNow().value).toBe(""));
    expect(commentComposer.draftOf("native:bbbb")).toBe("other draft");
  });

  it("Esc in the field closes the panel and does not erase the text", async () => {
    const { props } = await mountOnActivity();
    type("do not lose me");
    fireEvent.keyDown(fieldNow(), { key: "Escape" });
    expect(props.onClose).toHaveBeenCalledTimes(1);
    expect(fieldNow().value).toBe("do not lose me");
    expect(commentComposer.draftOf("native:aaaa")).toBe("do not lose me");
  });
});

describe("comment field — a switch or a close during the send", () => {
  it("success after the panel moved to another issue: that issue's draft is gone, nothing is shown", async () => {
    const pending = deferred<NativeIssue>();
    api.commentIssue.mockReturnValue(pending.promise);
    const { update, props } = await mountOnActivity();
    type("in flight");
    ctrlEnter();
    await waitFor(() => expect(api.commentIssue).toHaveBeenCalledTimes(1));
    update({ issueId: "native:bbbb" });
    await screen.findByRole("heading", { level: 2, name: "Other issue" });
    // The other issue's field is its own: free and empty.
    await waitFor(() => expect(fieldNow().value).toBe(""));
    expect(fieldNow().readOnly).toBe(false);
    const written = issue({ comments: [stored("c1", "in flight")] });
    pending.resolve(written);
    await waitFor(() => expect(commentComposer.draftOf("native:aaaa")).toBe(""));
    expect(props.onIssueWritten).toHaveBeenCalledWith(written);
    expect(props.onStaleWriteFailed).not.toHaveBeenCalled();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByRole("heading", { level: 2, name: "Other issue" })).toBeTruthy();
  });

  it("refusal after the panel moved: the board says 'Could not send the comment to “<title>”: …', the draft stays, no re-read, no refusal under the new issue's field", async () => {
    const pending = deferred<NativeIssue>();
    api.commentIssue.mockReturnValue(pending.promise);
    const { update, props } = await mountOnActivity();
    type("will fail");
    ctrlEnter();
    await waitFor(() => expect(api.commentIssue).toHaveBeenCalledTimes(1));
    update({ issueId: "native:bbbb" });
    await screen.findByRole("heading", { level: 2, name: "Other issue" });
    await waitFor(() => expect(fieldNow().value).toBe(""));
    pending.reject(refusal(503, "", "native_store_busy"));
    await waitFor(() =>
      expect(props.onStaleWriteFailed).toHaveBeenCalledWith(
        "Could not send the comment to “Fix the login”: The board storage is busy. The comment may have been saved — check the feed before sending again.",
      ),
    );
    expect(commentComposer.draftOf("native:aaaa")).toBe("will fail");
    expect(commentComposer.errorOf("native:aaaa")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("the draft of the issue with a failed send is there when the issue is opened again", async () => {
    const pending = deferred<NativeIssue>();
    api.commentIssue.mockReturnValue(pending.promise);
    const { update } = await mountOnActivity();
    type("come back");
    ctrlEnter();
    await waitFor(() => expect(api.commentIssue).toHaveBeenCalledTimes(1));
    update({ issueId: "native:bbbb" });
    await screen.findByRole("heading", { level: 2, name: "Other issue" });
    pending.reject(refusal(500));
    await waitFor(() => expect(commentComposer.isSending("native:aaaa")).toBe(false));
    update({ issueId: "native:aaaa" });
    await waitFor(() => expect(fieldNow().value).toBe("come back"));
    expect(fieldNow().readOnly).toBe(false);
  });

  it("closing the panel during the send: a refusal is said by the board and the draft stays", async () => {
    const pending = deferred<NativeIssue>();
    api.commentIssue.mockReturnValue(pending.promise);
    const { unmount, props } = await mountOnActivity();
    type("closing");
    ctrlEnter();
    await waitFor(() => expect(api.commentIssue).toHaveBeenCalledTimes(1));
    unmount();
    pending.reject(refusal(500));
    await waitFor(() =>
      expect(props.onStaleWriteFailed).toHaveBeenCalledWith(
        "Could not send the comment to “Fix the login”: Could not save: server error.",
      ),
    );
    expect(commentComposer.draftOf("native:aaaa")).toBe("closing");
  });

  it("closing the panel during the send: a success clears the draft and says nothing", async () => {
    const pending = deferred<NativeIssue>();
    api.commentIssue.mockReturnValue(pending.promise);
    const { unmount, props } = await mountOnActivity();
    type("closing ok");
    ctrlEnter();
    await waitFor(() => expect(api.commentIssue).toHaveBeenCalledTimes(1));
    unmount();
    pending.resolve(issue({ comments: [stored("c1", "closing ok")] }));
    await waitFor(() => expect(commentComposer.draftOf("native:aaaa")).toBe(""));
    expect(props.onStaleWriteFailed).not.toHaveBeenCalled();
  });
});

describe("comment field — the slash-command hint", () => {
  const hintOf = () => document.querySelector("[data-comment-composer] [role='status']")!;

  it("has its container in the markup from the start, empty", async () => {
    useServerInfoStore.setState({ info: { mode: "local" } } as never);
    await mountOnActivity();
    expect(hintOf().textContent).toBe("");
  });

  it("local mode: '/' shows 'may launch a bot', erasing the '/' removes it", async () => {
    useServerInfoStore.setState({ info: { mode: "local" } } as never);
    await mountOnActivity();
    type("/");
    expect(hintOf().textContent).toBe("A /command may launch a bot and move this issue to Ready");
    type("");
    expect(hintOf().textContent).toBe("");
  });

  it("cloud mode: the cloud wording", async () => {
    useServerInfoStore.setState({ info: { mode: "cloud" } } as never);
    await mountOnActivity();
    type("/revi");
    expect(hintOf().textContent).toBe("In cloud mode a /command does not launch a bot");
  });

  it("an unknown mode shows no hint, and the hint never blocks sending", async () => {
    api.commentIssue.mockResolvedValue(issue({ comments: [stored("c1", "/revi")] }));
    await mountOnActivity();
    type("/revi");
    expect(hintOf().textContent).toBe("");
    expect(sendButton().disabled).toBe(false);
    useServerInfoStore.setState({ info: { mode: "local" } } as never);
    await waitFor(() => expect(hintOf().textContent).not.toBe(""));
    ctrlEnter();
    await waitFor(() => expect(api.commentIssue).toHaveBeenCalledWith("native:aaaa", "/revi"));
  });

  it.each([
    ["  /x y", true],
    ["> цитата\n/x", true],
    ["текст\n/x", false],
    ["", false],
  ])("the text %j → hint shown: %s", async (text, shown) => {
    useServerInfoStore.setState({ info: { mode: "local" } } as never);
    await mountOnActivity();
    type(text);
    expect(hintOf().textContent !== "").toBe(shown);
  });
});

describe("comment field — accessibility", () => {
  const waiver = [
    {
      rule: "focus-order-semantics",
      node: "role=separator",
      reason:
        "the panel's width grip is a window splitter (role=separator with aria-valuenow is a widget, ARIA 1.2) — the same primitive and the same waiver as the /pipelines drawer; its keyboard contract is pinned by the width tests",
    },
  ];

  it("has no axe violations with the field, a hint and a refusal showing", async () => {
    useServerInfoStore.setState({ info: { mode: "cloud" } } as never);
    api.commentIssue.mockRejectedValue(refusal(503, "", "native_store_busy"));
    await mountOnActivity();
    type("/x");
    ctrlEnter();
    await screen.findByRole("alert");
    await expectNoViolationsStrict(document.body, "board task panel, comment field", waiver);
  });

  it("has no axe violations in the 'deleted' state with the field unavailable", async () => {
    commentComposer.setDraft("native:aaaa", "draft");
    api.commentIssue.mockRejectedValue(refusal(404, "issue not found"));
    await mountOnActivity();
    ctrlEnter();
    await screen.findByText("This issue was deleted");
    await expectNoViolationsStrict(
      document.body,
      "board task panel, deleted comment field",
      waiver,
    );
  });
});
