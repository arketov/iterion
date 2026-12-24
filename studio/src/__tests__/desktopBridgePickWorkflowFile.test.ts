import { afterEach, describe, expect, it, vi } from "vitest";

// desktop.pickWorkflowFile: the shell-only wrapper of the PickWorkflowFile
// binding. Like every wrapper it rejects with a stable text outside the shell
// (a browser, or a workspace pane, where Wails may still inject window.go).
// Node mode: a stub `window` is installed on globalThis, as in
// desktopBridge.test.ts.

const g = globalThis as unknown as {
  window?: { go?: unknown };
  __ITERION_SCOPE__?: string;
};

afterEach(() => {
  delete g.window;
  delete g.__ITERION_SCOPE__;
});

function bindingWindow(pick: ReturnType<typeof vi.fn>) {
  return { go: { main: { App: { PickWorkflowFile: pick } } } };
}

describe("desktop.pickWorkflowFile", () => {
  it("TM-4.14 calls the binding once with the initial folder in the desktop shell and returns its path", async () => {
    const pick = vi.fn().mockResolvedValue("/proj/a.bot");
    g.window = bindingWindow(pick);
    const { desktop } = await import("@/lib/desktopBridge");

    await expect(desktop.pickWorkflowFile("/proj")).resolves.toBe("/proj/a.bot");
    expect(pick).toHaveBeenCalledTimes(1);
    expect(pick).toHaveBeenCalledWith("/proj");
  });

  it("TM-4.14 passes the empty initial folder through and returns the empty path of a cancelled dialog", async () => {
    const pick = vi.fn().mockResolvedValue("");
    g.window = bindingWindow(pick);
    const { desktop } = await import("@/lib/desktopBridge");

    await expect(desktop.pickWorkflowFile("")).resolves.toBe("");
    expect(pick).toHaveBeenCalledWith("");
  });

  it("TM-4.14 rejects with the binding's error in the desktop shell", async () => {
    g.window = bindingWindow(vi.fn().mockRejectedValue(new Error("open dialog: boom")));
    const { desktop } = await import("@/lib/desktopBridge");

    await expect(desktop.pickWorkflowFile("")).rejects.toThrow("open dialog: boom");
  });

  it("TM-4.14 rejects with the stable browser-mode text in a browser and does not call the binding", async () => {
    g.window = {};
    const { desktop } = await import("@/lib/desktopBridge");

    await expect(desktop.pickWorkflowFile("/proj")).rejects.toThrow("Not available in browser mode");
  });

  it("TM-4.14 rejects with the stable browser-mode text in a pane, even with window.go injected, and does not call the binding", async () => {
    const pick = vi.fn().mockResolvedValue("/never");
    g.window = bindingWindow(pick);
    g.__ITERION_SCOPE__ = "/x/conn-1";
    const { desktop } = await import("@/lib/desktopBridge");

    await expect(desktop.pickWorkflowFile("/proj")).rejects.toThrow("Not available in browser mode");
    expect(pick).not.toHaveBeenCalled();
  });
});
