import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// Pane side of the native open-file dialog (lib/desktopFilePicker.ts). The
// window, the "in a desktop pane" check, the requestId generator and the
// first-reply timeout all go through the module's one seam, so no Wails and no
// DOM are needed: the window is a hand-made fake with a controllable clock.
import {
  canOpenFromDisk,
  pickWorkflowFileViaShell,
  setFilePickerEnvForTest,
  type FileDialogError,
  type FilePickerWindow,
} from "@/lib/desktopFilePicker";

const ORIGIN = "http://wails.localhost";

interface FakeWindow extends FilePickerWindow {
  parentPostMessage: ReturnType<typeof vi.fn>;
  deliver: (data: unknown, from?: { origin?: string; source?: unknown }) => void;
  advance: (ms: number) => void;
}

function makeWindow(): FakeWindow {
  const listeners = new Set<(e: MessageEvent) => void>();
  const timers = new Map<number, { at: number; fn: () => void }>();
  let now = 0;
  let nextTimer = 1;
  const parentWindow = { postMessage: vi.fn() };
  return {
    parent: parentWindow,
    parentPostMessage: parentWindow.postMessage,
    location: { origin: ORIGIN },
    addEventListener: (_type, listener) => void listeners.add(listener),
    removeEventListener: (_type, listener) => void listeners.delete(listener),
    setTimeout: (fn, ms) => {
      const id = nextTimer++;
      timers.set(id, { at: now + ms, fn });
      return id;
    },
    clearTimeout: (id) => void timers.delete(id),
    deliver: (data, from = {}) => {
      const event = {
        data,
        origin: from.origin ?? ORIGIN,
        source: "source" in from ? from.source : parentWindow,
      } as unknown as MessageEvent;
      for (const l of [...listeners]) l(event);
    },
    advance: (ms) => {
      now += ms;
      for (const [id, t] of [...timers]) {
        if (t.at <= now) {
          timers.delete(id);
          t.fn();
        }
      }
    },
  };
}

let win: FakeWindow;
let ids: number;
let inPane: boolean;

beforeEach(() => {
  win = makeWindow();
  ids = 0;
  inPane = true;
  setFilePickerEnvForTest({
    window: win,
    isDesktopPane: () => inPane,
    projectId: () => "conn-1",
    requestId: () => `req-${++ids}`,
  });
});

afterEach(() => {
  setFilePickerEnvForTest(null);
});

const reply = (status: string, extra: Record<string, unknown> = {}, requestId = "req-1") => ({
  source: "iterion-shell",
  type: "open-file-dialog-reply",
  version: 1,
  requestId,
  status,
  ...extra,
});

// isPending reports whether a promise is still unsettled after the microtask
// queue and one macrotask have drained.
async function isPending(p: Promise<unknown>): Promise<boolean> {
  let done = false;
  p.then(
    () => (done = true),
    () => (done = true),
  );
  await new Promise((r) => setTimeout(r, 0));
  return !done;
}

// errorOf awaits a promise that must reject and returns its error.
async function errorOf(p: Promise<unknown>): Promise<FileDialogError> {
  try {
    await p;
  } catch (err) {
    return err as FileDialogError;
  }
  throw new Error("expected the promise to reject");
}

describe("pickWorkflowFileViaShell", () => {
  it("TM-4.1 sends exactly one well-formed request to the parent, aimed at the window origin, and waits", async () => {
    const p = pickWorkflowFileViaShell("/proj");
    expect(win.parentPostMessage).toHaveBeenCalledTimes(1);
    expect(win.parentPostMessage).toHaveBeenCalledWith(
      {
        source: "iterion-pane",
        type: "open-file-dialog",
        version: 1,
        projectId: "conn-1",
        requestId: "req-1",
        initialDir: "/proj",
      },
      ORIGIN,
    );
    expect(await isPending(p)).toBe(true);
  });

  it("TM-4.2 resolves with the path of a done reply that follows accepted", async () => {
    const p = pickWorkflowFileViaShell("");
    win.deliver(reply("accepted"));
    win.deliver(reply("done", { path: "/proj/a.bot" }));
    expect(await p).toBe("/proj/a.bot");
  });

  it("TM-4.3 resolves with an empty string, not an error, when the author cancelled", async () => {
    const p = pickWorkflowFileViaShell("");
    win.deliver(reply("accepted"));
    win.deliver(reply("done", { path: "" }));
    expect(await p).toBe("");
  });

  it("TM-4.4 rejects a failed reply with its text and code dialog_failed", async () => {
    const p = pickWorkflowFileViaShell("");
    win.deliver(reply("accepted"));
    win.deliver(reply("failed", { code: "dialog_failed", error: "open dialog: boom" }));
    const err = await errorOf(p);
    expect(err.message).toBe("open dialog: boom");
    expect(err.code).toBe("dialog_failed");
  });

  it.each([
    ["not_local", "Open from disk is available for local projects only"],
    ["busy", "A file dialog is already open"],
    ["unsupported_version", "The desktop shell does not support this request version"],
  ])("TM-4.5 rejects a rejected reply with code %s and the shell's text", async (code, text) => {
    const p = pickWorkflowFileViaShell("");
    win.deliver(reply("rejected", { code, error: text }));
    const err = await errorOf(p);
    expect(err.message).toBe(text);
    expect(err.code).toBe(code);
  });

  it("TM-4.6 rejects with no_response after 5 seconds without a reply, and forgets the request", async () => {
    const p = pickWorkflowFileViaShell("");
    win.advance(4_999);
    expect(await isPending(p)).toBe(true);
    win.advance(1);
    const err = await errorOf(p);
    expect(err.code).toBe("no_response");
    expect(err.message).toBe("The desktop shell did not respond");

    // The next call sends a fresh request with another id.
    void pickWorkflowFileViaShell("");
    expect(win.parentPostMessage).toHaveBeenCalledTimes(2);
    expect(win.parentPostMessage.mock.calls[1]?.[0]).toMatchObject({ requestId: "req-2" });
  });

  it("TM-4.7 keeps waiting for the author's choice for an hour after accepted, then done resolves", async () => {
    const p = pickWorkflowFileViaShell("");
    win.deliver(reply("accepted"));
    win.advance(3_600_000);
    expect(await isPending(p)).toBe(true);
    win.deliver(reply("done", { path: "/x.bot" }));
    expect(await p).toBe("/x.bot");
  });

  it.each([
    ["is not from the parent window", reply("done", { path: "/x" }), { source: { postMessage: vi.fn() } }],
    ["has another origin", reply("done", { path: "/x" }), { origin: "https://evil.example" }],
    ["has another requestId", reply("done", { path: "/x" }, "req-99"), {}],
    ["has another type", { ...reply("done", { path: "/x" }), type: "workspace-switch-result" }, {}],
    ["is not from iterion-shell", { ...reply("done", { path: "/x" }), source: "iterion-pane" }, {}],
    ["has another version", { ...reply("done", { path: "/x" }), version: 2 }, {}],
  ])("TM-4.8 ignores a message that %s", async (_name, data, from) => {
    const p = pickWorkflowFileViaShell("");
    win.deliver(data, from);
    expect(await isPending(p)).toBe(true);
  });

  it("TM-4.8 ignores a reply to a request already forgotten after no_response", async () => {
    const first = pickWorkflowFileViaShell("");
    win.advance(5_000);
    await errorOf(first);
    const second = pickWorkflowFileViaShell("");
    win.deliver(reply("done", { path: "/late" }, "req-1"));
    expect(await isPending(second)).toBe(true);
  });

  it("TM-4.9 rejects a second call with busy while one is in flight, sends nothing, and keeps the first alive", async () => {
    const first = pickWorkflowFileViaShell("");
    const err = await errorOf(pickWorkflowFileViaShell(""));
    expect(err.code).toBe("busy");
    expect(err.message).toBe("A file dialog is already open");
    expect(win.parentPostMessage).toHaveBeenCalledTimes(1);

    win.deliver(reply("accepted"));
    // Still busy after accepted, and the first request is unharmed.
    expect((await errorOf(pickWorkflowFileViaShell(""))).code).toBe("busy");
    expect(win.parentPostMessage).toHaveBeenCalledTimes(1);
    win.deliver(reply("done", { path: "/one.bot" }));
    expect(await first).toBe("/one.bot");
  });

  it("TM-4.10 ignores a second final reply without side effects", async () => {
    const p = pickWorkflowFileViaShell("");
    win.deliver(reply("done", { path: "/one.bot" }));
    expect(await p).toBe("/one.bot");
    expect(() => win.deliver(reply("failed", { code: "dialog_failed", error: "late" }))).not.toThrow();
    expect(() => win.deliver(reply("done", { path: "/two.bot" }))).not.toThrow();
    // The slot is free again.
    void pickWorkflowFileViaShell("");
    expect(win.parentPostMessage).toHaveBeenCalledTimes(2);
  });

  it.each([
    ["a plain browser"],
    ["a browser workspace pane"],
    ["the shell itself"],
  ])("TM-4.11 rejects with not_available and sends nothing in %s", async () => {
    inPane = false; // the seam's "in a desktop pane" check says no for all three
    const err = await errorOf(pickWorkflowFileViaShell("/proj"));
    expect(err.code).toBe("not_available");
    expect(err.message).toBe("Not available in browser mode");
    expect(win.parentPostMessage).not.toHaveBeenCalled();
  });

  it("TM-4.11 rejects with not_available by the default check when the document is not scoped", async () => {
    setFilePickerEnvForTest({ window: { ...win, location: { origin: ORIGIN, protocol: "http:", host: "wails.localhost" } } });
    const err = await errorOf(pickWorkflowFileViaShell("/proj"));
    expect(err.code).toBe("not_available");
    expect(win.parentPostMessage).not.toHaveBeenCalled();
  });

  it("TM-4.12 never reads or calls window.go, even when the binding is set", async () => {
    const binding = vi.fn().mockResolvedValue("/never");
    const goRead = vi.fn(() => ({ main: { App: { PickWorkflowFile: binding } } }));
    const g = globalThis as unknown as { window?: object };
    const previous = g.window;
    g.window = Object.defineProperty(win, "go", { get: goRead, enumerable: true });
    try {
      const p = pickWorkflowFileViaShell("/proj");
      win.deliver(reply("done", { path: "/p.bot" }));
      expect(await p).toBe("/p.bot");
      canOpenFromDisk("local");
    } finally {
      if (previous === undefined) delete g.window;
      else g.window = previous;
    }
    expect(goRead).not.toHaveBeenCalled();
    expect(binding).not.toHaveBeenCalled();
  });
});

describe("canOpenFromDisk", () => {
  const wailsLocation = { origin: ORIGIN, protocol: "http:", host: "wails.localhost" };
  const scope = globalThis as unknown as { __ITERION_SCOPE__?: string };

  afterEach(() => {
    delete scope.__ITERION_SCOPE__;
  });

  it("TM-4.13 is true in a desktop pane whose server runs in local mode", () => {
    expect(canOpenFromDisk("local")).toBe(true);
  });

  it("TM-4.13 is false in a desktop pane whose server runs in cloud mode", () => {
    expect(canOpenFromDisk("cloud")).toBe(false);
  });

  it("TM-4.13 is false in a desktop pane while the server info is not loaded", () => {
    expect(canOpenFromDisk(undefined)).toBe(false);
  });

  it("TM-4.13 is false in a plain browser, even in local mode", () => {
    inPane = false;
    expect(canOpenFromDisk("local")).toBe(false);
  });

  it("TM-4.13 is false in a browser workspace pane (scoped, origin is not Wails), even in local mode", () => {
    scope.__ITERION_SCOPE__ = "/x/conn-1";
    setFilePickerEnvForTest({
      window: { ...win, location: { origin: "http://localhost:8080", protocol: "http:", host: "localhost:8080" } },
    });
    expect(canOpenFromDisk("local")).toBe(false);
  });

  it("TM-4.13 is true by the default check for a scoped pane on the Wails origin with a parent", () => {
    scope.__ITERION_SCOPE__ = "/x/conn-1";
    setFilePickerEnvForTest({ window: { ...win, location: wailsLocation } });
    expect(canOpenFromDisk("local")).toBe(true);
  });

  it("TM-4.13 is false by the default check in the shell itself (Wails origin, no scope)", () => {
    setFilePickerEnvForTest({ window: { ...win, location: wailsLocation } });
    expect(canOpenFromDisk("local")).toBe(false);
  });
});
