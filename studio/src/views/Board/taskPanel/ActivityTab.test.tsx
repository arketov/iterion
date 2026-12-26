// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { expectNoViolationsStrict, setupMatchMedia } from "@/__tests__/a11y/axeHelpers";
import { ApiError } from "@/api/client";
import type { IssueComment, NativeBoard, NativeIssue, NativeIssueEvent } from "@/api/native";
import { useServerInfoStore } from "@/store/serverInfo";

import { ActivityTab } from "./ActivityTab";
import { PanelContext, type FeedMemory, type PanelContextValue } from "./panelContext";
import type { Related } from "./Relations";

setupMatchMedia();

const runs = vi.hoisted(() => ({
  getRun: vi.fn(),
  getRunChildren: vi.fn(),
  discardRunBranch: vi.fn(),
}));
vi.mock("@/api/runs", () => ({
  getRun: (...a: unknown[]) => runs.getRun(...a),
  getRunChildren: (...a: unknown[]) => runs.getRunChildren(...a),
  discardRunBranch: (...a: unknown[]) => runs.discardRunBranch(...a),
}));
vi.mock("@/components/Runs/BranchDiffModal", () => ({
  default: ({ open }: { open: boolean }) => (open ? <div role="dialog" aria-label="Branch diff" /> : null),
}));
vi.mock("@/components/Runs/conversation/HumanPromptForm", () => ({
  default: () => <input aria-label="Answer field" />,
}));

const board = {
  states: [
    { name: "inbox", display: "Inbox" },
    { name: "ready", display: "Ready" },
    { name: "waiting", display: "Waiting on deps" },
    { name: "review" },
  ],
  fields: [],
} as unknown as NativeBoard;

const baseIssue = (partial: Partial<NativeIssue> = {}): NativeIssue => ({
  id: "native:aaaa",
  title: "Fix the login",
  state: "review",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...partial,
});

let seq = 0;
const ev = (type: string, at: string, payload?: Record<string, unknown>): NativeIssueEvent => ({
  seq: ++seq,
  timestamp: at,
  type,
  issue_id: "native:aaaa",
  ...(payload ? { payload } : {}),
});

const comment = (id: string, body: string, over: Partial<IssueComment> = {}): IssueComment => ({
  id,
  author: "operator",
  body,
  created_at: "2026-07-13T10:30:00Z",
  ...over,
});

function panelValue(over: Partial<PanelContextValue> = {}): PanelContextValue {
  const shown = over.issue ?? baseIssue();
  return {
    issue: baseIssue(),
    board,
    boardIssues: [],
    deleted: false,
    assigneeOptions: [],
    write: vi.fn(),
    setActionError: vi.fn(),
    openIssue: vi.fn(),
    card: null,
    cardRunId: null,
    currentRunId: shown.last_run_id ?? "",
    currentRun: null,
    currentRunMissing: false,
    currentRunReadAt: 0,
    showActivity: vi.fn(),
    refreshSignal: 0,
    changeColumn: vi.fn(),
    events: [],
    eventsLoaded: true,
    eventsFailed: false,
    refreshNow: vi.fn(),
    resolveRelated: (): Related => ({ kind: "pending" }),
    watchRelated: vi.fn(),
    feedMemory: { current: null },
    pollingStopped: false,
    sendComment: vi.fn(),
    ...over,
  };
}

function mountTab(initial: Partial<PanelContextValue> = {}) {
  const memory: { current: FeedMemory | null } = initial.feedMemory ?? { current: null };
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const onAnswerFocused = vi.fn();
  const tree = (over: Partial<PanelContextValue>, focusAnswer = false) => (
    <QueryClientProvider client={client}>
      <PanelContext.Provider value={panelValue({ ...initial, ...over, feedMemory: memory })}>
        <ActivityTab focusAnswer={focusAnswer} onAnswerFocused={onAnswerFocused} />
      </PanelContext.Provider>
    </QueryClientProvider>
  );
  const utils = render(tree({}));
  return {
    ...utils,
    memory,
    onAnswerFocused,
    update: (over: Partial<PanelContextValue>, focusAnswer = false) =>
      utils.rerender(tree(over, focusAnswer)),
  };
}

// jsdom has no layout: scroll geometry and the height of a comment body are
// stubbed. The feed region reports `geometry`; a comment body reports a tall
// height only when its text is long, so the fold is decided by the text.
const geometry = { scrollHeight: 1000, clientHeight: 400 };
const tops = new WeakMap<Element, number>();
const proto = HTMLElement.prototype;
const saved = {
  scrollTop: Object.getOwnPropertyDescriptor(proto, "scrollTop"),
  scrollHeight: Object.getOwnPropertyDescriptor(proto, "scrollHeight"),
  clientHeight: Object.getOwnPropertyDescriptor(proto, "clientHeight"),
};
const isFeed = (el: Element) => el.getAttribute("role") === "region";

beforeEach(() => {
  seq = 0;
  geometry.scrollHeight = 1000;
  geometry.clientHeight = 400;
  Object.defineProperty(proto, "scrollTop", {
    configurable: true,
    get(this: Element) {
      return tops.get(this) ?? 0;
    },
    set(this: Element, v: number) {
      tops.set(this, v);
    },
  });
  Object.defineProperty(proto, "scrollHeight", {
    configurable: true,
    get(this: Element) {
      if (isFeed(this)) return geometry.scrollHeight;
      return (this.textContent?.length ?? 0) > 2000 ? 4000 : 10;
    },
  });
  Object.defineProperty(proto, "clientHeight", {
    configurable: true,
    get(this: Element) {
      return isFeed(this) ? geometry.clientHeight : 0;
    },
  });
  runs.getRun.mockReset().mockResolvedValue({ run: { id: "run-1", status: "finished" } });
  runs.getRunChildren.mockReset().mockResolvedValue([]);
  runs.discardRunBranch.mockReset();
  useServerInfoStore.setState({ info: null } as never);
});
afterEach(() => {
  cleanup();
  for (const [k, d] of Object.entries(saved)) {
    if (d) Object.defineProperty(proto, k, d);
    else delete (proto as unknown as Record<string, unknown>)[k];
  }
});

const feed = () => screen.getByRole("region", { name: "Activity" });
const entry = (key: string) => feed().querySelector<HTMLElement>(`[data-feed-entry="${key}"]`)!;
const commentBox = (id: string) => feed().querySelector<HTMLElement>(`[data-comment="${id}"]`)!;

describe("Activity tab — the feed's kinds, texts and structure", () => {
  it("shows 'Issue created in <column>' first, with the board's label for the column", () => {
    mountTab({ events: [ev("issue_created", "2026-07-13T10:00:00Z", { state: "inbox", title: "Fix the login" })] });
    expect(within(entry("created")).getByText("Issue created in")).toBeTruthy();
    expect(within(entry("created")).getByText("Inbox")).toBeTruthy();
    // The title of the event is not shown.
    expect(within(feed()).queryByText(/Fix the login/)).toBeNull();
  });

  it("names a column without a label by its value, and shows 'Moved from <from> to <to>' with its reason", () => {
    mountTab({
      events: [
        ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "ready", to: "review", reason: "watchdog" }),
      ],
    });
    const row = entry("event:0");
    expect(row.textContent).toContain("Moved from Ready to review");
    expect(row.textContent).toContain("Reason: watchdog");
  });

  it("says 'Reopened — moved from …' for a reopened move", () => {
    mountTab({
      events: [ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "review", to: "ready", reopened: true })],
    });
    expect(entry("event:0").textContent).toContain("Reopened — moved from review to Ready");
  });

  it("shows the unblock pair as ONE 'Unblocked automatically' entry with the closed blocker as a link", () => {
    const found: Related = { kind: "found", issue: baseIssue({ id: "native:bbbb", title: "Add the table" }) };
    const openIssue = vi.fn();
    mountTab({
      openIssue,
      resolveRelated: (ref) => (ref === "native:bbbb" ? found : { kind: "pending" }),
      events: [
        ev("issue_unblocked", "2026-07-13T10:01:00Z", { from: "waiting", to: "ready", closed_blocker: "native:bbbb" }),
        ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "waiting", to: "ready", reason: "unblocked" }),
      ],
    });
    expect(feed().querySelectorAll("li")).toHaveLength(2); // creation + one unblock
    const row = entry("event:0");
    expect(row.textContent).toContain(
      "Unblocked automatically: moved from Waiting on deps to Ready because Add the table was closed.",
    );
    fireEvent.click(within(row).getByRole("link", { name: "Add the table" }));
    expect(openIssue).toHaveBeenCalledWith("native:bbbb");
  });

  it("shows blockers by name, a deleted blocker without a link, and 'Blockers removed' for an empty list", () => {
    mountTab({
      resolveRelated: (ref): Related =>
        ref === "native:bbbb"
          ? { kind: "found", issue: baseIssue({ id: "native:bbbb", title: "Add the table" }) }
          : ref === "native:gone"
            ? { kind: "deleted" }
            : { kind: "pending" },
      events: [
        ev("issue_blockers_updated", "2026-07-13T10:01:00Z", { blockers: ["native:bbbb", "native:gone"] }),
        ev("issue_blockers_updated", "2026-07-13T10:02:00Z", { blockers: [] }),
      ],
    });
    const first = entry("event:0");
    expect(first.textContent).toContain("Blocked by Add the table, native:gone deleted");
    expect(within(first).getAllByRole("link")).toHaveLength(1);
    expect(entry("event:1").textContent).toContain("Blockers removed");
  });

  it("asks the shared resolver about the issues the feed names", () => {
    const watchRelated = vi.fn();
    mountTab({
      watchRelated,
      events: [ev("issue_blockers_updated", "2026-07-13T10:01:00Z", { blockers: ["native:bbbb"] })],
    });
    expect(watchRelated).toHaveBeenCalledWith(["native:bbbb"]);
  });

  it("shows 'Dispatcher gave up' with attempts, reason, column and the short run id", () => {
    mountTab({
      events: [
        ev("issue_gave_up", "2026-07-13T10:01:00Z", {
          gave_up: true,
          run_id: "0123456789abcdef",
          state: "ready",
          attempts: 3,
          reason: "the model refused",
        }),
      ],
    });
    const row = entry("event:0").textContent ?? "";
    expect(row).toContain("The dispatcher gave up on this issue after 3 attempts.");
    expect(row).toContain("Reason: the model refused");
    expect(row).toContain("Column: Ready");
    expect(row).toContain("Run 0123456789ab");
    expect(row).not.toContain("0123456789abc");
  });

  it("leaves 'after …' out when the attempts are 0", () => {
    mountTab({ events: [ev("issue_gave_up", "2026-07-13T10:01:00Z", { gave_up: true, attempts: 0 })] });
    expect(entry("event:0").textContent).toContain("The dispatcher gave up on this issue.");
  });

  it("shows 'Did not start' for a failed hook, naming it, and without a name", () => {
    mountTab({
      events: [
        ev("issue_updated", "2026-07-13T10:01:00Z", { launch_failure: "setup" }),
        ev("issue_updated", "2026-07-13T10:02:00Z", { launch_failure: "" }),
      ],
    });
    expect(entry("event:0").textContent).toContain("Did not start: the setup hook failed.");
    expect(entry("event:1").textContent).toContain("Did not start: a lifecycle hook failed.");
  });

  it("shows the cloud launch refusal with attempts, reason and the next attempt time", () => {
    mountTab({
      events: [
        ev("issue_launch_refused", "2026-07-13T10:01:00Z", {
          refused: true,
          attempts: 4,
          reason: "launch service unavailable",
          not_before: "2026-07-13T10:30:00Z",
        }),
      ],
    });
    const row = entry("event:0");
    expect(row.textContent).toContain("Did not start: the launch was refused.");
    expect(row.textContent).toContain("Attempts: 4");
    expect(row.textContent).toContain("Reason: launch service unavailable");
    expect(row.textContent).toContain("Next attempt not before");
    expect(row.querySelector('time[datetime="2026-07-13T10:30:00Z"]')).toBeTruthy();
  });

  it("gives every timed entry a time element with the RFC 3339 value, and none to an entry without time", () => {
    mountTab({
      issue: baseIssue({ created_at: "0001-01-01T00:00:00Z", last_run_id: "run-old" }),
      events: [ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "inbox", to: "ready" })],
    });
    expect(entry("event:0").querySelector('time[datetime="2026-07-13T10:01:00Z"]')?.getAttribute("title")).toBe(
      "2026-07-13T10:01:00Z",
    );
    expect(entry("created").querySelector("time")).toBeNull();
    expect(entry("run:run-old").querySelector("time")).toBeNull();
  });

  it("is a focusable 'Activity' region holding an ordered list of entries", () => {
    mountTab();
    expect(feed().getAttribute("tabindex")).toBe("0");
    expect(feed().querySelector("ol > li")).toBeTruthy();
  });

  it("has no axe violations", async () => {
    mountTab({
      issue: baseIssue({
        runs: [{ run_id: "run-1", at: "2026-07-13T10:05:00Z" }],
        comments: [comment("c1", "- one\n- two"), comment("c2", "auto", { episode: "run-1:finished" })],
      }),
      events: [ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "inbox", to: "ready" })],
    });
    await screen.findByText("finished");
    await expectNoViolationsStrict(document.body, "activity tab", []);
  });
});

describe("Activity tab — states", () => {
  it("warns that the history is missing when the first events request failed, and drops the warning once they load", () => {
    const { update } = mountTab({ events: null, eventsLoaded: false, eventsFailed: true, issue: baseIssue({ comments: [comment("c1", "hello")] }) });
    expect(screen.getByText("The event history could not be loaded — showing comments and runs only.")).toBeTruthy();
    // The feed still has the creation (by created_at) and the comment.
    expect(entry("created")).toBeTruthy();
    expect(commentBox("c1")).toBeTruthy();
    update({
      events: [ev("issue_created", "2026-07-13T10:00:00Z", { state: "inbox" })],
      eventsLoaded: true,
      eventsFailed: false,
      issue: baseIssue({ comments: [comment("c1", "hello")] }),
    });
    expect(screen.queryByText(/event history could not be loaded/)).toBeNull();
    expect(entry("created").textContent).toContain("Issue created in Inbox");
  });

  it("does not warn while the first events request is still in flight", () => {
    mountTab({ events: null, eventsLoaded: false, eventsFailed: false });
    expect(screen.queryByText(/event history could not be loaded/)).toBeNull();
  });

  it("keeps the events it had after a later failure, with no warning of its own", () => {
    mountTab({
      events: [ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "inbox", to: "ready" })],
      eventsLoaded: true,
      eventsFailed: true,
    });
    expect(screen.queryByText(/event history could not be loaded/)).toBeNull();
    expect(entry("event:0")).toBeTruthy();
  });
});

describe("Activity tab — a comment in the feed", () => {
  const body = (id: string) => within(commentBox(id));

  it("renders a list and a code block", () => {
    mountTab({ issue: baseIssue({ comments: [comment("c1", "- one\n- two\n\n```\nlet x = 1;\n```")] }) });
    expect(body("c1").getAllByRole("listitem")).toHaveLength(2);
    expect(commentBox("c1").querySelector("pre")?.textContent).toContain("let x = 1;");
  });

  it("shows <script> and <img onerror> as text and executes nothing", () => {
    mountTab({
      issue: baseIssue({
        comments: [comment("c1", "<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>")],
      }),
    });
    const box = commentBox("c1");
    expect(box.querySelector("script")).toBeNull();
    expect(box.querySelector("img")).toBeNull();
    expect(box.textContent).toContain("<script>alert(1)</script>");
    expect(box.textContent).toContain("<img src=x onerror=alert(1)>");
  });

  it("shows a javascript: link as text, not a link", () => {
    mountTab({ issue: baseIssue({ comments: [comment("c1", "[click me](javascript:alert(1))")] }) });
    expect(body("c1").queryByRole("link")).toBeNull();
    expect(body("c1").getByText("click me")).toBeTruthy();
  });

  it("opens http, https and mailto links in a new tab without opener or referrer", () => {
    mountTab({
      issue: baseIssue({
        comments: [comment("c1", "[a](https://example.com) [b](http://example.com) [c](mailto:x@example.com)")],
      }),
    });
    const links = body("c1").getAllByRole("link");
    expect(links).toHaveLength(3);
    for (const l of links) {
      expect(l.getAttribute("target")).toBe("_blank");
      expect(l.getAttribute("rel")).toContain("noopener");
      expect(l.getAttribute("rel")).toContain("noreferrer");
    }
  });

  it("keeps a studio path in the same tab and shows other schemes and '//host' as text", () => {
    mountTab({
      issue: baseIssue({
        comments: [comment("c1", "[run](/runs/abc?from=x) [d](data:text/html,x) [f](file:///etc/passwd) [h](//evil.example/x)")],
      }),
    });
    const links = body("c1").getAllByRole("link");
    expect(links).toHaveLength(1);
    expect(links[0]?.getAttribute("href")).toBe("/runs/abc?from=x");
    expect(links[0]?.getAttribute("target")).toBeNull();
    expect(body("c1").getByText("d")).toBeTruthy();
    expect(body("c1").getByText("f")).toBeTruthy();
    expect(body("c1").getByText("h")).toBeTruthy();
  });

  it("never loads an image: it shows a link with the alt text, or the address when alt is empty", () => {
    mountTab({
      issue: baseIssue({
        comments: [comment("c1", "![the logo](https://example.com/a.png)\n\n![](https://example.com/b.png)")],
      }),
    });
    expect(commentBox("c1").querySelector("img")).toBeNull();
    const links = body("c1").getAllByRole("link");
    expect(links.map((l) => l.textContent)).toEqual(["the logo", "https://example.com/b.png"]);
  });

  it("shows Markdown headings as a bold paragraph, not as headings", () => {
    mountTab({ issue: baseIssue({ comments: [comment("c1", "# Big\n\n## Smaller\n\ntext")] }) });
    expect(body("c1").queryByRole("heading")).toBeNull();
    expect(body("c1").getByText("Big").className).toContain("font-semibold");
  });

  it("shows the author, and 'Unknown' for an empty one", () => {
    mountTab({
      issue: baseIssue({
        comments: [comment("c1", "one", { author: "alice@example.com" }), comment("c2", "two", { author: "" })],
      }),
    });
    expect(body("c1").getByText("alice@example.com")).toBeTruthy();
    expect(body("c2").getByText("Unknown")).toBeTruthy();
  });

  it("folds a 16 437-character comment to 15 lines; Show more opens it and Show less folds it again", () => {
    mountTab({ issue: baseIssue({ comments: [comment("long", "word ".repeat(3288).slice(0, 16437))] }) });
    const toggle = body("long").getByRole("button", { name: "Show more" });
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    const folded = document.getElementById(toggle.getAttribute("aria-controls")!)!;
    expect(folded.style.maxHeight).toBe("270px");
    fireEvent.click(toggle);
    const open = body("long").getByRole("button", { name: "Show less" });
    expect(open.getAttribute("aria-expanded")).toBe("true");
    expect(folded.style.maxHeight).toBe("");
    fireEvent.click(open);
    expect(body("long").getByRole("button", { name: "Show more" })).toBeTruthy();
  });

  it("has no toggle on a short comment", () => {
    mountTab({ issue: baseIssue({ comments: [comment("c1", "short")] }) });
    expect(body("c1").queryByRole("button")).toBeNull();
  });

  it("keeps a comment open while the issue is open (the tab is mounted anew), and folds it for another issue", () => {
    const memory = { current: null as FeedMemory | null };
    const long = { issue: baseIssue({ comments: [comment("long", "x".repeat(16437))] }), feedMemory: memory };
    const first = mountTab(long);
    fireEvent.click(body("long").getByRole("button", { name: "Show more" }));
    first.unmount();
    const again = mountTab(long);
    expect(body("long").getByRole("button", { name: "Show less" })).toBeTruthy();
    again.unmount();
    mountTab({
      issue: baseIssue({ id: "native:bbbb", comments: [comment("long", "x".repeat(16437))] }),
      feedMemory: memory,
    });
    expect(body("long").getByRole("button", { name: "Show more" })).toBeTruthy();
  });

  it("tells an auto-comment by its episode key, not by the author 'iterion'", () => {
    mountTab({
      issue: baseIssue({
        comments: [
          comment("auto", "Run finished: [open](/runs/r1)", { author: "someone", episode: "r1:finished" }),
          comment("plain", "I am called iterion", { author: "iterion" }),
        ],
      }),
    });
    expect(body("auto").getByText("Automatic")).toBeTruthy();
    expect(body("auto").getByText("iterion")).toBeTruthy();
    expect(commentBox("auto").getAttribute("data-auto")).toBe("true");
    expect(body("plain").queryByText("Automatic")).toBeNull();
    expect(commentBox("plain").getAttribute("data-auto")).toBeNull();
    // Its link to the run console stays in the studio's own tab.
    expect(body("auto").getByRole("link", { name: "open" }).getAttribute("target")).toBeNull();
  });
});

describe("Activity tab — run entries", () => {
  const withRuns = (over: Partial<NativeIssue> = {}) =>
    baseIssue({ runs: [{ run_id: "0123456789abcdef", at: "2026-07-13T10:05:00Z" }], ...over });

  it("shows the short id as a link to the run console with ?from=<issue>, copy, status, View diff and time", async () => {
    mountTab({ issue: withRuns() });
    const row = entry("run:0123456789abcdef");
    const link = within(row).getByRole("link", { name: "0123456789ab" });
    expect(link.getAttribute("href")).toBe("/runs/0123456789abcdef?from=native%3Aaaaa");
    expect(link.getAttribute("title")).toBe("Open run 0123456789abcdef");
    expect(within(row).getByRole("button", { name: "Copy run id" })).toBeTruthy();
    expect(await within(row).findByText("finished")).toBeTruthy();
    expect(within(row).getByRole("button", { name: "View diff" })).toBeTruthy();
    expect(row.querySelector('time[datetime="2026-07-13T10:05:00Z"]')).toBeTruthy();
  });

  it("shows one entry per run, each with its own status", async () => {
    runs.getRun.mockImplementation(async (id: string) => ({
      run: { id, status: id === "run-a" ? "failed_resumable" : id === "run-b" ? "running" : "finished" },
    }));
    mountTab({
      issue: baseIssue({
        runs: [
          { run_id: "run-a", at: "2026-07-13T10:01:00Z" },
          { run_id: "run-b", at: "2026-07-13T10:02:00Z" },
          { run_id: "run-c", at: "2026-07-13T10:03:00Z" },
        ],
      }),
    });
    expect(await within(entry("run:run-a")).findByText("Failed — resumable")).toBeTruthy();
    expect(await within(entry("run:run-b")).findByText("running")).toBeTruthy();
    expect(await within(entry("run:run-c")).findByText("finished")).toBeTruthy();
  });

  it("opens the branch diff window from View diff", async () => {
    mountTab({ issue: withRuns() });
    fireEvent.click(await screen.findByRole("button", { name: "View diff" }));
    expect(screen.getByRole("dialog", { name: "Branch diff" })).toBeTruthy();
  });

  it("marks a run the store does not know, without a link, View diff or Children", async () => {
    runs.getRun.mockRejectedValue(new ApiError(404, "API error 404: run not found"));
    mountTab({ issue: withRuns() });
    const row = await screen.findByTestId("run-missing");
    expect(within(row).getByText("did not start or was deleted")).toBeTruthy();
    expect(row.textContent).toContain("No run record exists for this entry (a failed setup hook leaves none).");
    expect(within(row).queryByRole("link")).toBeNull();
    expect(screen.queryByRole("button", { name: "View diff" })).toBeNull();
    expect(screen.queryByRole("button", { name: /Children/ })).toBeNull();
  });

  it("shows an entry without a status icon when the status request fails (not a 404), the rest of the feed working", async () => {
    runs.getRun.mockRejectedValue(new ApiError(500, "API error 500"));
    mountTab({ issue: withRuns({ comments: [comment("c1", "still here")] }) });
    await waitFor(() => expect(runs.getRun).toHaveBeenCalled());
    const row = entry("run:0123456789abcdef");
    expect(within(row).getByRole("link", { name: "0123456789ab" })).toBeTruthy();
    expect(within(row).queryByText("finished")).toBeNull();
    expect(commentBox("c1")).toBeTruthy();
  });

  it("asks for the children only when the list is opened", async () => {
    runs.getRunChildren.mockResolvedValue([
      {
        id: "child-aaaaaaaa",
        workflow_name: "fan-out",
        status: "finished",
        created_at: "2026-07-13T10:01:00Z",
        updated_at: "2026-07-13T10:05:00Z",
        active: false,
        shard_count: 2,
      },
    ]);
    mountTab({ issue: withRuns() });
    const toggle = await screen.findByRole("button", { name: /Children/ });
    expect(runs.getRunChildren).not.toHaveBeenCalled();
    fireEvent.click(toggle);
    await waitFor(() => expect(runs.getRunChildren).toHaveBeenCalledWith("0123456789abcdef"));
    expect(await screen.findByText("#1/2")).toBeTruthy();
  });

  it("keeps Children open while the issue is open (the tab is mounted anew)", async () => {
    const memory = { current: null as FeedMemory | null };
    const first = mountTab({ issue: withRuns(), feedMemory: memory });
    fireEvent.click(await screen.findByRole("button", { name: /Children/ }));
    first.unmount();
    mountTab({ issue: withRuns(), feedMemory: memory });
    expect((await screen.findByRole("button", { name: /Children/ })).getAttribute("aria-expanded")).toBe("true");
  });

  it("shows the worktree locally while the directory exists, never in cloud", async () => {
    runs.getRun.mockResolvedValue({ run: { id: "r", status: "running", worktree_available: true } });
    const issue = baseIssue({ runs: [{ run_id: "run-1", at: "2026-07-13T10:05:00Z", workdir: "/wt/run-1" }] });
    const local = mountTab({ issue });
    expect(await screen.findByText("/wt/run-1")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Copy worktree path" })).toBeTruthy();
    local.unmount();
    useServerInfoStore.setState({ info: { mode: "cloud" } } as never);
    mountTab({ issue });
    await screen.findByText("running");
    expect(screen.queryByText("/wt/run-1")).toBeNull();
  });

  describe("the branch of a run whose worktree is gone", () => {
    const gone = {
      run: {
        id: "abc",
        status: "finished",
        checkpoint: {},
        worktree_available: false,
        final_branch: "iterion/run/abc",
      },
      executions: [],
      last_seq: 0,
    };
    const issueWithRun = () =>
      baseIssue({ runs: [{ run_id: "abc", at: "2026-07-13T10:05:00Z", workdir: "/store/worktrees/abc" }] });

    it("shows the branch instead of a dead worktree link", async () => {
      runs.getRun.mockResolvedValue(gone);
      mountTab({ issue: issueWithRun() });
      const row = await screen.findByTestId("run-branch-row");
      expect(row.textContent).toContain("iterion/run/abc");
      expect(document.querySelector('a[href^="vscode://"]')).toBeNull();
      expect(screen.queryByText("/store/worktrees/abc")).toBeNull();
    });

    it("keeps the VS Code link, and no branch row, while the directory exists", async () => {
      runs.getRun.mockResolvedValue({
        run: { id: "abc", status: "running", checkpoint: {}, worktree_available: true },
        executions: [],
        last_seq: 0,
      });
      mountTab({ issue: issueWithRun() });
      await waitFor(() => expect(document.querySelector('a[href^="vscode://"]')).toBeTruthy());
      expect(screen.queryByTestId("run-branch-row")).toBeNull();
    });

    it("discards the branch without force, then retries with force after the operator confirms", async () => {
      runs.getRun.mockResolvedValue(gone);
      runs.discardRunBranch
        .mockRejectedValueOnce(
          new ApiError(
            409,
            "API error 409: unmerged",
            "branch_unmerged",
            "run branch holds unmerged commits: 3 commit(s) are not in HEAD",
          ),
        )
        .mockResolvedValueOnce(undefined);
      mountTab({ issue: issueWithRun() });
      fireEvent.click(await screen.findByRole("button", { name: "Discard" }));
      await waitFor(() => expect(runs.discardRunBranch).toHaveBeenCalledWith("abc", { force: false }));
      fireEvent.click(await screen.findByRole("button", { name: "Discard anyway" }));
      await waitFor(() => expect(runs.discardRunBranch).toHaveBeenLastCalledWith("abc", { force: true }));
    });

    it("offers no Discard in cloud, where the branch row is not shown", async () => {
      useServerInfoStore.setState({ info: { mode: "cloud" } } as never);
      runs.getRun.mockResolvedValue(gone);
      mountTab({ issue: issueWithRun() });
      await screen.findByText("finished");
      expect(screen.queryByTestId("run-branch-row")).toBeNull();
      expect(screen.queryByRole("button", { name: "Discard" })).toBeNull();
    });
  });

  it("builds the entry of an old issue from last_run_id, last, without a time", async () => {
    mountTab({
      issue: baseIssue({ last_run_id: "run-old", comments: [comment("c1", "hello")] }),
      events: [],
    });
    const items = Array.from(feed().querySelectorAll("li[data-feed-entry]")).map((n) =>
      n.getAttribute("data-feed-entry"),
    );
    expect(items).toEqual(["created", "comment:c1", "run:run-old"]);
    expect(entry("run:run-old").querySelector("time")).toBeNull();
    await screen.findByText("finished");
  });
});

describe("Activity tab — 'Answer' focus", () => {
  const paused = {
    run: {
      id: "run-1",
      status: "paused_waiting_human",
      checkpoint: { node_id: "approval", interaction_id: "run-1_approval", interaction_questions: { q: "ok?" } },
    },
    executions: [],
    last_seq: 0,
  };

  it("scrolls to the last run's entry, focuses the first field of its form and says it is done", async () => {
    runs.getRun.mockResolvedValue(paused);
    const scrollIntoView = vi.fn();
    Element.prototype.scrollIntoView = scrollIntoView;
    const issue = baseIssue({ last_run_id: "run-1", runs: [{ run_id: "run-1", at: "2026-07-13T10:05:00Z" }] });
    const { update, onAnswerFocused } = mountTab({ issue });
    await screen.findByText("⏸ Awaiting input");
    update({}, true);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText("Answer field")));
    expect(scrollIntoView).toHaveBeenCalled();
    expect(onAnswerFocused).toHaveBeenCalled();
  });

  it("waits for the form when it is not there yet and focuses it when it arrives", async () => {
    let answer: (v: unknown) => void = () => {};
    runs.getRun.mockImplementation(() => new Promise((res) => (answer = res)));
    const issue = baseIssue({ last_run_id: "run-1", runs: [{ run_id: "run-1", at: "2026-07-13T10:05:00Z" }] });
    const { update } = mountTab({ issue });
    update({}, true);
    expect(screen.queryByLabelText("Answer field")).toBeNull();
    answer(paused);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText("Answer field")));
  });
});

describe("Activity tab — scrolling and 'New activity'", () => {
  const issueWith = (n: number) =>
    baseIssue({ comments: Array.from({ length: n }, (_, i) => comment(`c${i}`, `text ${i}`)) });
  const newActivity = () => screen.queryByRole("button", { name: "New activity" });

  it("shows the end of the feed on first display, with no 'New activity'", () => {
    mountTab({ issue: issueWith(3) });
    expect(feed().scrollTop).toBe(1000);
    expect(newActivity()).toBeNull();
  });

  it("keeps the 'New activity' container in the markup, empty, as a status region", () => {
    mountTab({ issue: issueWith(1) });
    // The comment field's hint is a status region too, under this one.
    const status = screen.getAllByRole("status")[0]!;
    expect(status.textContent).toBe("");
  });

  it("follows new entries to the end while the feed is pinned", () => {
    const { update } = mountTab({ issue: issueWith(3) });
    geometry.scrollHeight = 1400;
    update({ issue: issueWith(4) });
    expect(feed().scrollTop).toBe(1400);
    expect(newActivity()).toBeNull();
  });

  it("does not move a feed scrolled up; it announces 'New activity', and a click goes to the end", () => {
    const { update } = mountTab({ issue: issueWith(3) });
    feed().scrollTop = 0;
    fireEvent.scroll(feed());
    geometry.scrollHeight = 1400;
    update({ issue: issueWith(4) });
    expect(feed().scrollTop).toBe(0);
    const button = newActivity();
    expect(button).toBeTruthy();
    expect(within(screen.getAllByRole("status")[0]!).getByRole("button", { name: "New activity" })).toBe(button);
    fireEvent.click(button!);
    expect(feed().scrollTop).toBe(1400);
    expect(newActivity()).toBeNull();
  });

  it("drops 'New activity' when the operator scrolls to the end by hand", () => {
    const { update } = mountTab({ issue: issueWith(3) });
    feed().scrollTop = 0;
    fireEvent.scroll(feed());
    geometry.scrollHeight = 1400;
    update({ issue: issueWith(4) });
    expect(newActivity()).toBeTruthy();
    feed().scrollTop = 1400 - 400 - 32; // exactly 32 px from the end: still pinned
    fireEvent.scroll(feed());
    expect(newActivity()).toBeNull();
  });

  it("is not pinned further than 32 px from the end", () => {
    const { update } = mountTab({ issue: issueWith(3) });
    feed().scrollTop = 1000 - 400 - 33;
    fireEvent.scroll(feed());
    geometry.scrollHeight = 1400;
    update({ issue: issueWith(4) });
    expect(newActivity()).toBeTruthy();
  });

  it("does not call entries 'new' that only appear because the journal arrived after the issue", () => {
    const { update } = mountTab({ issue: issueWith(1), events: null, eventsLoaded: false });
    feed().scrollTop = 0;
    fireEvent.scroll(feed());
    update({
      issue: issueWith(1),
      eventsLoaded: true,
      events: [
        ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "inbox", to: "ready" }),
        ev("issue_state_changed", "2026-07-13T10:02:00Z", { from: "ready", to: "review" }),
      ],
    });
    expect(newActivity()).toBeNull();
  });

  it("follows a pinned feed to the end when the journal arrives after the issue, with no 'New activity'", () => {
    const { update } = mountTab({ issue: issueWith(1), events: null, eventsLoaded: false });
    expect(feed().scrollTop).toBe(1000);
    geometry.scrollHeight = 1500;
    update({
      issue: issueWith(1),
      eventsLoaded: true,
      events: [
        ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "inbox", to: "ready" }),
        ev("issue_state_changed", "2026-07-13T10:02:00Z", { from: "ready", to: "review" }),
      ],
    });
    expect(feed().scrollTop).toBe(1500);
    expect(newActivity()).toBeNull();
  });

  it("is not reset by a poll that brings nothing new", () => {
    const { update } = mountTab({ issue: issueWith(3) });
    feed().scrollTop = 120;
    fireEvent.scroll(feed());
    update({ issue: issueWith(3) });
    expect(feed().scrollTop).toBe(120);
    expect(newActivity()).toBeNull();
  });

  it("keeps the position through a tab switch, and goes to the end again for another issue", () => {
    const memory = { current: null as FeedMemory | null };
    const first = mountTab({ issue: issueWith(3), feedMemory: memory });
    feed().scrollTop = 120;
    fireEvent.scroll(feed());
    first.unmount();
    const again = mountTab({ issue: issueWith(3), feedMemory: memory });
    expect(feed().scrollTop).toBe(120);
    again.unmount();
    mountTab({ issue: { ...issueWith(3), id: "native:bbbb" }, feedMemory: memory });
    expect(feed().scrollTop).toBe(1000);
  });
});
