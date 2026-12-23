// @vitest-environment jsdom
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/api/client";
import type { NativeIssue } from "@/api/native";

import { TASK_PANEL_POLL_MS, useTaskPanelIssue } from "./useTaskPanelIssue";

const api = vi.hoisted(() => ({ getIssue: vi.fn(), getIssueEvents: vi.fn() }));
vi.mock("@/api/native", () => api);

const issue = (partial: Partial<NativeIssue> = {}): NativeIssue => ({
  id: "native:aaaa",
  title: "Original",
  state: "inbox",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...partial,
});

const failure = (status: number, detail = "") =>
  new ApiError(status, `API error ${status}: ${detail}`, undefined, detail);

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const advance = (ms: number) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });

function setVisibility(state: "visible" | "hidden") {
  Object.defineProperty(document, "visibilityState", { value: state, configurable: true });
  document.dispatchEvent(new Event("visibilitychange"));
}

beforeEach(() => {
  vi.useFakeTimers();
  api.getIssue.mockReset();
  api.getIssueEvents.mockReset().mockResolvedValue([]);
  setVisibility("visible");
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

async function mount(id = "native:aaaa", seed: NativeIssue | null = null) {
  const utils = renderHook(({ id: forId }) => useTaskPanelIssue({ id: forId, seed }), {
    initialProps: { id },
  });
  await advance(0);
  return utils;
}

describe("useTaskPanelIssue — polling", () => {
  it("polls the issue once per period while the tab is visible", async () => {
    api.getIssue.mockResolvedValue(issue());
    const { result } = await mount();
    expect(result.current.phase).toBe("ready");
    expect(api.getIssue).toHaveBeenCalledTimes(1);

    await advance(TASK_PANEL_POLL_MS - 1);
    expect(api.getIssue).toHaveBeenCalledTimes(1);
    await advance(1);
    expect(api.getIssue).toHaveBeenCalledTimes(2);
    await advance(TASK_PANEL_POLL_MS);
    expect(api.getIssue).toHaveBeenCalledTimes(3);
  });

  it("shows what another process changed within one period", async () => {
    api.getIssue.mockResolvedValueOnce(issue({ title: "Original" }));
    const { result } = await mount();
    api.getIssue.mockResolvedValue(issue({ title: "Renamed by the CLI" }));
    await advance(TASK_PANEL_POLL_MS);
    expect(result.current.issue?.title).toBe("Renamed by the CLI");
  });

  it("stands still while the browser tab is hidden and refreshes at once when it returns", async () => {
    api.getIssue.mockResolvedValue(issue());
    await mount();
    setVisibility("hidden");
    await advance(TASK_PANEL_POLL_MS * 4);
    expect(api.getIssue).toHaveBeenCalledTimes(1);

    setVisibility("visible");
    await advance(0);
    expect(api.getIssue).toHaveBeenCalledTimes(2);
    await advance(TASK_PANEL_POLL_MS);
    expect(api.getIssue).toHaveBeenCalledTimes(3);
  });

  it("a refresh (the board's Refresh, a transition) restarts the period", async () => {
    api.getIssue.mockResolvedValue(issue());
    const { result } = await mount();
    await advance(3000);
    act(() => result.current.refreshNow());
    await advance(0);
    expect(api.getIssue).toHaveBeenCalledTimes(2);
    await advance(TASK_PANEL_POLL_MS - 1);
    expect(api.getIssue).toHaveBeenCalledTimes(2);
    await advance(1);
    expect(api.getIssue).toHaveBeenCalledTimes(3);
  });

  it("stops polling once the issue is found deleted (404)", async () => {
    api.getIssue.mockResolvedValueOnce(issue());
    const { result } = await mount();
    api.getIssue.mockRejectedValue(failure(404, "not found"));
    await advance(TASK_PANEL_POLL_MS);
    expect(result.current.phase).toBe("deleted");
    expect(result.current.issue?.title).toBe("Original");
    await advance(TASK_PANEL_POLL_MS * 3);
    expect(api.getIssue).toHaveBeenCalledTimes(2);
  });

  it("keeps the data and the period when a refresh fails, and clears the warning on the next success", async () => {
    api.getIssue.mockResolvedValueOnce(issue());
    const { result } = await mount();
    api.getIssue.mockRejectedValueOnce(failure(500));
    await advance(TASK_PANEL_POLL_MS);
    expect(result.current.refreshFailing).toBe(true);
    expect(result.current.phase).toBe("ready");
    expect(result.current.issue?.title).toBe("Original");

    api.getIssue.mockResolvedValue(issue({ title: "Back" }));
    await advance(TASK_PANEL_POLL_MS);
    expect(result.current.refreshFailing).toBe(false);
    expect(result.current.issue?.title).toBe("Back");
  });
});

describe("useTaskPanelIssue — first load", () => {
  it("an address the board never knew that answers 404 is 'not found'", async () => {
    api.getIssue.mockRejectedValue(failure(404, "not found"));
    const { result } = await mount("native:zzzz", null);
    expect(result.current.phase).toBe("unavailable");
    expect(result.current.unavailable).toBe("not_found");
  });

  it("a card the board shows that answers 404 was deleted behind its back", async () => {
    api.getIssue.mockRejectedValue(failure(404, "not found"));
    const { result } = await mount("native:aaaa", issue());
    expect(result.current.phase).toBe("deleted");
  });

  it("an ambiguous prefix (400) is 'ambiguous'", async () => {
    api.getIssue.mockRejectedValue(failure(400, "ambiguous"));
    const { result } = await mount("native:9c2f4e1a", null);
    expect(result.current.unavailable).toBe("ambiguous");
  });

  it("any other failure is an error with the server's text, and Retry reads again", async () => {
    api.getIssue.mockRejectedValueOnce(failure(500, "disk full"));
    const { result } = await mount();
    expect(result.current.phase).toBe("error");
    expect(result.current.loadError).toBe("disk full");
    // no poll while the first load failed
    await advance(TASK_PANEL_POLL_MS * 2);
    expect(api.getIssue).toHaveBeenCalledTimes(1);

    api.getIssue.mockResolvedValue(issue());
    act(() => result.current.retry());
    await advance(0);
    expect(result.current.phase).toBe("ready");
    expect(api.getIssue).toHaveBeenCalledTimes(2);
  });

  it("loads the new issue when the address changes, and does not show the old one under it", async () => {
    api.getIssue.mockImplementation(async (id: string) =>
      issue({ id, title: id === "native:bbbb" ? "Second" : "First" }),
    );
    const { result, rerender } = await mount("native:aaaa");
    expect(result.current.issue?.title).toBe("First");

    api.getIssue.mockReturnValueOnce(deferred<NativeIssue>().promise);
    rerender({ id: "native:bbbb" });
    expect(result.current.issue).toBeNull();
    expect(result.current.phase).toBe("loading");
  });

  it("an address spelled as a prefix and rewritten to the full id is not a new load", async () => {
    api.getIssue.mockResolvedValue(issue({ id: "native:aaaa-full" }));
    const { rerender, result } = await mount("native:aaaa");
    expect(result.current.issue?.id).toBe("native:aaaa-full");
    rerender({ id: "native:aaaa-full" });
    await advance(0);
    expect(api.getIssue).toHaveBeenCalledTimes(1);
    expect(result.current.phase).toBe("ready");
  });
});

describe("useTaskPanelIssue — order of answers", () => {
  it("drops a poll answer whose request started before the panel's own write answered", async () => {
    api.getIssue.mockResolvedValueOnce(issue({ title: "Original" }));
    const { result } = await mount();
    const late = deferred<NativeIssue>();
    api.getIssue.mockReturnValueOnce(late.promise);
    await advance(TASK_PANEL_POLL_MS); // the poll is now in flight

    act(() => result.current.accept(issue({ title: "Written" })));
    expect(result.current.issue?.title).toBe("Written");

    await act(async () => {
      late.resolve(issue({ title: "Old (read before the write)" }));
      await Promise.resolve();
    });
    expect(result.current.issue?.title).toBe("Written");
  });

  it("drops an answer started before an answer already taken", async () => {
    api.getIssue.mockResolvedValueOnce(issue({ title: "Original" }));
    const { result } = await mount();
    const first = deferred<NativeIssue>();
    const second = deferred<NativeIssue>();
    api.getIssue.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    act(() => result.current.refreshNow());
    act(() => result.current.refreshNow());

    await act(async () => {
      second.resolve(issue({ title: "Newer" }));
      await Promise.resolve();
    });
    expect(result.current.issue?.title).toBe("Newer");
    await act(async () => {
      first.resolve(issue({ title: "Older" }));
      await Promise.resolve();
    });
    expect(result.current.issue?.title).toBe("Newer");
  });

  it("ignores a write answer for another issue", async () => {
    api.getIssue.mockResolvedValueOnce(issue({ title: "Original" }));
    const { result } = await mount();
    act(() => result.current.accept(issue({ id: "native:other", title: "Not mine" })));
    expect(result.current.issue?.title).toBe("Original");
  });
});
