// @vitest-environment jsdom
//
// The shell side of the native open-file dialog: a pane (iframe) asks over
// postMessage, the shell checks the sender and the connection, shows the
// dialog through the PickWorkflowFile binding (replaced here at the level of
// the desktop wrapper) and answers the window that asked. The dialog is one
// per window; the shell never reads the chosen path.
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi, type MockInstance } from "vitest";

const flags = vi.hoisted(() => ({ browserWorkspace: false }));
const desktop = vi.hoisted(() => ({
  isFirstRunPending: vi.fn(),
  listConnections: vi.fn(),
  getOpenConnections: vi.fn(),
  getCurrentProject: vi.fn(),
  openConnection: vi.fn(),
  closeConnection: vi.fn(),
  pickWorkflowFile: vi.fn(),
}));
vi.mock("@/lib/desktopBridge", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/desktopBridge")>()),
  desktop,
  isBrowserWorkspace: () => flags.browserWorkspace,
  onDesktopEvent: () => () => {},
}));

import WorkspaceShell from "./WorkspaceShell";

const projects = [
  { id: "a", name: "alpha", dir: "/a", kind: "local", runtime_ready: true },
  { id: "b", name: "beta", dir: "/b", kind: "local", runtime_ready: true },
  { id: "c", name: "gamma", dir: "/c", kind: "cloud", runtime_ready: true },
  // No kind: an older config, read as local.
  { id: "d", name: "delta", dir: "/d", runtime_ready: true },
];

interface Pane {
  win: Window;
  posts: MockInstance;
  replies: () => Record<string, unknown>[];
}

const paneOf = (name: string): Pane => {
  const frame = screen.getByTitle(name) as HTMLIFrameElement;
  const win = frame.contentWindow as Window;
  const posts = vi.spyOn(win, "postMessage").mockImplementation(() => undefined);
  return {
    win,
    posts,
    replies: () =>
      posts.mock.calls
        .map((c) => c[0] as Record<string, unknown>)
        .filter((m) => m?.type === "open-file-dialog-reply"),
  };
};

async function boot(open: string[] = ["a", "b", "c", "d"]) {
  desktop.isFirstRunPending.mockResolvedValue(false);
  desktop.listConnections.mockResolvedValue(projects);
  desktop.getOpenConnections.mockResolvedValue(open);
  desktop.closeConnection.mockResolvedValue(undefined);
  render(<WorkspaceShell />);
  await screen.findByTitle("alpha");
}

const request = (over: Record<string, unknown> = {}) => ({
  source: "iterion-pane",
  type: "open-file-dialog",
  version: 1,
  projectId: "a",
  requestId: "r1",
  initialDir: "/a",
  ...over,
});

function send(data: unknown, source: unknown, origin: string = window.location.origin) {
  act(() => {
    const event = new MessageEvent("message", { data, origin });
    // Set after construction: the init dictionary only takes a MessageEventSource.
    Object.defineProperty(event, "source", { value: source });
    window.dispatchEvent(event);
  });
}

// last is the final element (Array.prototype.at is past the studio's lib target).
function last<T>(items: T[]): T | undefined {
  return items[items.length - 1];
}

// A binding the test settles by hand; one call = one pending dialog.
function pendingDialog() {
  const calls: { resolve: (path: string) => void; reject: (e: unknown) => void }[] = [];
  desktop.pickWorkflowFile.mockImplementation(
    () =>
      new Promise<string>((resolve, reject) => {
        calls.push({ resolve, reject });
      }),
  );
  return {
    settle: async (i: number, path: string) => act(async () => calls[i]?.resolve(path)),
    fail: async (i: number, err: unknown) => act(async () => calls[i]?.reject(err)),
  };
}

beforeEach(() => {
  flags.browserWorkspace = false;
});

afterEach(() => {
  cleanup();
  window.sessionStorage.clear();
  vi.restoreAllMocks();
  vi.resetAllMocks();
});

describe("the shell's native open-file dialog channel", () => {
  it("TO-4.1 accepts a request from a local pane's iframe, calls the binding once with initialDir, and sends accepted then done to that window", async () => {
    await boot();
    const dialog = pendingDialog();
    const a = paneOf("alpha");

    send(request(), a.win);
    expect(desktop.pickWorkflowFile).toHaveBeenCalledTimes(1);
    expect(desktop.pickWorkflowFile).toHaveBeenCalledWith("/a");
    expect(a.replies()).toEqual([
      { source: "iterion-shell", type: "open-file-dialog-reply", version: 1, requestId: "r1", status: "accepted" },
    ]);
    // The reply is aimed at the shell's own origin.
    expect(a.posts).toHaveBeenCalledWith(expect.objectContaining({ status: "accepted" }), window.location.origin);

    await dialog.settle(0, "/a/flow.bot");
    expect(a.replies()[1]).toEqual({
      source: "iterion-shell",
      type: "open-file-dialog-reply",
      version: 1,
      requestId: "r1",
      status: "done",
      path: "/a/flow.bot",
    });
    expect(a.replies()).toHaveLength(2);
  });

  it("accepts a request that arrives the moment the pane is on the page", async () => {
    pendingDialog();
    let pane: Pane | undefined;
    const observer = new MutationObserver(() => {
      if (pane || !screen.queryByTitle("alpha")) return;
      pane = paneOf("alpha");
      // Dispatched by hand, not through send(): act() would flush the shell's
      // pending effects first and hide the window this test is about.
      const event = new MessageEvent("message", { data: request(), origin: window.location.origin });
      Object.defineProperty(event, "source", { value: pane.win });
      window.dispatchEvent(event);
    });
    observer.observe(document.body, { childList: true, subtree: true });

    await boot();
    observer.disconnect();

    expect(pane?.replies()).toEqual([expect.objectContaining({ requestId: "r1", status: "accepted" })]);
    expect(desktop.pickWorkflowFile).toHaveBeenCalledTimes(1);
  });

  it("TO-4.2 sends done with an empty path when the binding returns an empty string", async () => {
    await boot();
    desktop.pickWorkflowFile.mockResolvedValue("");
    const a = paneOf("alpha");

    send(request(), a.win);

    await waitFor(() => expect(a.replies()).toHaveLength(2));
    expect(a.replies()[1]).toMatchObject({ status: "done", path: "" });
  });

  it("TO-4.3 sends failed with dialog_failed and the binding's text, and accepts the next request", async () => {
    await boot();
    desktop.pickWorkflowFile.mockRejectedValueOnce(new Error("open dialog: boom")).mockResolvedValueOnce("/a/n.bot");
    const a = paneOf("alpha");

    send(request(), a.win);
    await waitFor(() => expect(a.replies()).toHaveLength(2));
    expect(a.replies()[1]).toMatchObject({
      requestId: "r1",
      status: "failed",
      code: "dialog_failed",
      error: "open dialog: boom",
    });

    send(request({ requestId: "r2" }), a.win);
    await waitFor(() => expect(a.replies()).toHaveLength(4));
    expect(a.replies()[2]).toMatchObject({ requestId: "r2", status: "accepted" });
    expect(a.replies()[3]).toMatchObject({ requestId: "r2", status: "done", path: "/a/n.bot" });
  });

  it("TO-4.3 replaces an empty error text with 'open dialog failed'", async () => {
    await boot();
    desktop.pickWorkflowFile.mockRejectedValue("");
    const a = paneOf("alpha");

    send(request(), a.win);

    await waitFor(() => expect(a.replies()).toHaveLength(2));
    expect(a.replies()[1]).toMatchObject({ status: "failed", code: "dialog_failed", error: "open dialog failed" });
  });

  describe("TO-4.4 ignores a sender that is not the iframe window of the named pane", () => {
    const cases: [string, () => unknown][] = [
      ["the shell's own window", () => window],
      ["a stray window", () => document.body.appendChild(document.createElement("iframe")).contentWindow],
      [
        "a frame nested inside the pane",
        () => {
          const outer = screen.getByTitle("alpha") as HTMLIFrameElement;
          const doc = outer.contentDocument!;
          const inner = doc.createElement("iframe");
          // jsdom gives a frame that has a `src` an empty document: no body.
          (doc.body ?? doc.documentElement ?? doc).appendChild(inner);
          return inner.contentWindow;
        },
      ],
    ];
    it.each(cases)("%s", async (_name, makeSender) => {
      await boot();
      const a = paneOf("alpha");
      const b = paneOf("beta");
      const sender = makeSender() as Window;
      expect(sender).toBeTruthy();
      const senderPost = vi.spyOn(sender, "postMessage").mockImplementation(() => undefined);

      send(request(), sender);

      expect(desktop.pickWorkflowFile).not.toHaveBeenCalled();
      expect(a.replies()).toEqual([]);
      expect(b.replies()).toEqual([]);
      expect(senderPost.mock.calls.filter((c) => (c[0] as { type?: string })?.type === "open-file-dialog-reply")).toEqual([]);
    });
  });

  it("TO-4.5 ignores a message with a foreign origin", async () => {
    await boot();
    const a = paneOf("alpha");

    send(request(), a.win, "https://evil.example");

    expect(desktop.pickWorkflowFile).not.toHaveBeenCalled();
    expect(a.replies()).toEqual([]);
  });

  it("TO-4.6 ignores a pane that names another pane's projectId", async () => {
    await boot();
    const a = paneOf("alpha");
    const b = paneOf("beta");

    send(request({ projectId: "b" }), a.win);

    expect(desktop.pickWorkflowFile).not.toHaveBeenCalled();
    expect(a.replies()).toEqual([]);
    expect(b.replies()).toEqual([]);
  });

  it("TO-4.7 refuses a cloud pane with rejected/not_local to its window only, without calling the binding", async () => {
    await boot();
    const a = paneOf("alpha");
    const c = paneOf("gamma");

    send(request({ projectId: "c" }), c.win);

    expect(desktop.pickWorkflowFile).not.toHaveBeenCalled();
    expect(c.replies()).toEqual([
      {
        source: "iterion-shell",
        type: "open-file-dialog-reply",
        version: 1,
        requestId: "r1",
        status: "rejected",
        code: "not_local",
        error: "Open from disk is available for local projects only",
      },
    ]);
    expect(a.replies()).toEqual([]);
  });

  it("TO-4.8 treats a connection record without a kind as local", async () => {
    await boot();
    desktop.pickWorkflowFile.mockResolvedValue("/d/x.bot");
    const d = paneOf("delta");

    send(request({ projectId: "d", initialDir: "/d" }), d.win);

    await waitFor(() => expect(d.replies()).toHaveLength(2));
    expect(d.replies()[0]).toMatchObject({ status: "accepted" });
    expect(desktop.pickWorkflowFile).toHaveBeenCalledWith("/d");
  });

  it("TO-4.9 answers only the asking pane when two local panes are open", async () => {
    await boot();
    desktop.pickWorkflowFile.mockResolvedValue("/a/x.bot");
    const a = paneOf("alpha");
    const b = paneOf("beta");

    send(request(), a.win);

    await waitFor(() => expect(a.replies()).toHaveLength(2));
    expect(b.replies()).toEqual([]);
  });

  it.each([
    ["the same pane", "a", "alpha"],
    ["a second pane", "b", "beta"],
  ])("TO-4.10 rejects a second request from %s while a dialog is open, then accepts one after it ends", async (_name, secondId, secondTitle) => {
    await boot();
    const dialog = pendingDialog();
    const a = paneOf("alpha");
    const second = secondId === "a" ? a : paneOf(secondTitle);

    send(request(), a.win);
    send(request({ projectId: secondId, requestId: "r2" }), second.win);

    expect(desktop.pickWorkflowFile).toHaveBeenCalledTimes(1);
    expect(last(second.replies())).toMatchObject({
      requestId: "r2",
      status: "rejected",
      code: "busy",
      error: "A file dialog is already open",
    });

    await dialog.settle(0, "/a/x.bot");
    send(request({ projectId: secondId, requestId: "r3" }), second.win);
    expect(desktop.pickWorkflowFile).toHaveBeenCalledTimes(2);
    expect(last(second.replies())).toMatchObject({ requestId: "r3", status: "accepted" });
  });

  it("TO-4.11 ignores a repeat of the live request's requestId: no reply, no second binding call", async () => {
    await boot();
    pendingDialog();
    const a = paneOf("alpha");

    send(request(), a.win);
    send(request(), a.win);

    expect(desktop.pickWorkflowFile).toHaveBeenCalledTimes(1);
    expect(a.replies()).toHaveLength(1);
    expect(a.replies()[0]).toMatchObject({ status: "accepted" });
  });

  it("TO-4.12 rejects a request whose version is not 1 with unsupported_version, without calling the binding", async () => {
    await boot();
    const a = paneOf("alpha");

    send(request({ version: 2 }), a.win);

    expect(desktop.pickWorkflowFile).not.toHaveBeenCalled();
    expect(a.replies()).toEqual([
      expect.objectContaining({
        requestId: "r1",
        status: "rejected",
        code: "unsupported_version",
        error: "The desktop shell does not support this request version",
      }),
    ]);
  });

  it.each([
    ["missing", undefined],
    ["empty", ""],
    ["not a string", 7],
  ])("TO-4.13 ignores a request whose requestId is %s", async (_name, requestId) => {
    await boot();
    const a = paneOf("alpha");

    send(request({ requestId }), a.win);

    expect(desktop.pickWorkflowFile).not.toHaveBeenCalled();
    expect(a.replies()).toEqual([]);
  });

  it("TO-4.14 passes an empty folder to the binding when initialDir is not a string", async () => {
    await boot();
    desktop.pickWorkflowFile.mockResolvedValue("");
    const a = paneOf("alpha");

    send(request({ initialDir: 42 }), a.win);

    expect(desktop.pickWorkflowFile).toHaveBeenCalledWith("");
    expect(a.replies()[0]).toMatchObject({ status: "accepted" });
  });

  it("TO-4.15 sends nothing when the pane was closed before the binding finished, keeps the dialog marked open until then, and works again after", async () => {
    await boot();
    const dialog = pendingDialog();
    const a = paneOf("alpha");
    const b = paneOf("beta");

    send(request(), a.win);
    fireEvent.click(screen.getByLabelText("Close alpha"));
    await waitFor(() => expect(screen.queryByTitle("alpha")).toBeNull());

    // The dialog is still on screen: another pane is refused.
    send(request({ projectId: "b", requestId: "r2" }), b.win);
    expect(last(b.replies())).toMatchObject({ requestId: "r2", status: "rejected", code: "busy" });
    expect(desktop.pickWorkflowFile).toHaveBeenCalledTimes(1);

    await dialog.settle(0, "/a/late.bot");
    // Only the accepted that went out before the close; no done anywhere.
    expect(a.replies().map((m) => m.status)).toEqual(["accepted"]);
    expect(b.replies().map((m) => m.status)).toEqual(["rejected"]);

    send(request({ projectId: "b", requestId: "r3" }), b.win);
    expect(last(b.replies())).toMatchObject({ requestId: "r3", status: "accepted" });
    expect(desktop.pickWorkflowFile).toHaveBeenCalledTimes(2);
  });

  it("TO-4.16 ignores the request in a browser workspace shell", async () => {
    flags.browserWorkspace = true;
    desktop.isFirstRunPending.mockResolvedValue(false);
    desktop.listConnections.mockResolvedValue(projects);
    desktop.getOpenConnections.mockResolvedValue([]);
    desktop.getCurrentProject.mockResolvedValue(projects[0]);
    desktop.openConnection.mockResolvedValue(projects[0]);
    render(<WorkspaceShell />);
    await screen.findByTitle("alpha");
    const a = paneOf("alpha");

    send(request(), a.win);

    expect(desktop.pickWorkflowFile).not.toHaveBeenCalled();
    expect(a.replies()).toEqual([]);
  });
});
