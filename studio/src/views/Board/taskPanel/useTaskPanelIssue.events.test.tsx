// @vitest-environment jsdom
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/api/client";
import type { NativeIssue, NativeIssueEvent } from "@/api/native";

import { TASK_PANEL_POLL_MS, useTaskPanelIssue } from "./useTaskPanelIssue";

// The journal rides the same period as the issue (task-panel.md, "Опрос"): one
// request of each per period, none while the browser tab is hidden, the order of
// the response kept, a failure keeping what was held.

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

const event = (n: number): NativeIssueEvent => ({
  seq: n,
  timestamp: `2026-07-13T10:0${n}:00Z`,
  type: "issue_state_changed",
  issue_id: "native:aaaa",
  payload: { from: "a", to: "b" },
});

const failure = (status: number, detail = "") =>
  new ApiError(status, `API error ${status}: ${detail}`, undefined, detail);

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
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
  api.getIssueEvents.mockReset();
  setVisibility("visible");
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

async function mount(id = "native:aaaa") {
  const utils = renderHook(({ id: forId }) => useTaskPanelIssue({ id: forId, seed: null }), {
    initialProps: { id },
  });
  await advance(0);
  return utils;
}

describe("useTaskPanelIssue — the event journal", () => {
  it("asks for the events with the issue: one request of each per period, not more", async () => {
    api.getIssue.mockResolvedValue(issue());
    api.getIssueEvents.mockResolvedValue([event(1)]);
    const { result } = await mount();
    expect(api.getIssueEvents).toHaveBeenCalledTimes(1);
    expect(api.getIssueEvents).toHaveBeenCalledWith("native:aaaa");
    expect(result.current.eventsLoaded).toBe(true);
    expect(result.current.events).toEqual([event(1)]);

    await advance(TASK_PANEL_POLL_MS - 1);
    expect(api.getIssueEvents).toHaveBeenCalledTimes(1);
    await advance(1);
    expect(api.getIssue).toHaveBeenCalledTimes(2);
    expect(api.getIssueEvents).toHaveBeenCalledTimes(2);
    await advance(TASK_PANEL_POLL_MS);
    expect(api.getIssue).toHaveBeenCalledTimes(3);
    expect(api.getIssueEvents).toHaveBeenCalledTimes(3);
  });

  it("does not ask for the events while the browser tab is hidden, and asks at once when it returns", async () => {
    api.getIssue.mockResolvedValue(issue());
    api.getIssueEvents.mockResolvedValue([]);
    await mount();
    setVisibility("hidden");
    await advance(TASK_PANEL_POLL_MS * 4);
    expect(api.getIssueEvents).toHaveBeenCalledTimes(1);
    setVisibility("visible");
    await advance(0);
    expect(api.getIssueEvents).toHaveBeenCalledTimes(2);
  });

  it("stops asking for the events once the issue is found deleted", async () => {
    api.getIssue.mockResolvedValueOnce(issue());
    api.getIssueEvents.mockResolvedValue([]);
    await mount();
    api.getIssue.mockRejectedValue(failure(404, "not found"));
    await advance(TASK_PANEL_POLL_MS);
    const asked = api.getIssueEvents.mock.calls.length;
    await advance(TASK_PANEL_POLL_MS * 3);
    expect(api.getIssueEvents).toHaveBeenCalledTimes(asked);
  });

  it("keeps the order of the response, not seq and not timestamp", async () => {
    api.getIssue.mockResolvedValue(issue());
    const late = { ...event(1), seq: 9, timestamp: "2026-07-13T12:00:00Z" };
    const early = { ...event(2), seq: 1, timestamp: "2026-07-13T09:00:00Z" };
    api.getIssueEvents.mockResolvedValue([late, early]);
    const { result } = await mount();
    expect(result.current.events).toEqual([late, early]);
  });

  it("reads the events at once after the panel's own write and on refreshNow, then one period later", async () => {
    api.getIssue.mockResolvedValue(issue());
    api.getIssueEvents.mockResolvedValue([]);
    const { result } = await mount();
    act(() => result.current.accept(issue({ title: "Written" })));
    await advance(0);
    expect(api.getIssueEvents).toHaveBeenCalledTimes(2);
    act(() => result.current.refreshNow());
    await advance(0);
    expect(api.getIssueEvents).toHaveBeenCalledTimes(3);
    await advance(TASK_PANEL_POLL_MS);
    expect(api.getIssueEvents).toHaveBeenCalledTimes(4);
  });

  it("keeps the events it held when a later request fails, and says 'Could not refresh'", async () => {
    api.getIssue.mockResolvedValue(issue());
    api.getIssueEvents.mockResolvedValueOnce([event(1)]);
    const { result } = await mount();
    api.getIssueEvents.mockRejectedValueOnce(failure(500));
    await advance(TASK_PANEL_POLL_MS);
    expect(result.current.events).toEqual([event(1)]);
    expect(result.current.refreshFailing).toBe(true);
    api.getIssueEvents.mockResolvedValue([event(1), event(2)]);
    await advance(TASK_PANEL_POLL_MS);
    expect(result.current.refreshFailing).toBe(false);
    expect(result.current.events).toHaveLength(2);
  });

  it("shows the issue with no events when the first events request fails, and flags it for the tab", async () => {
    api.getIssue.mockResolvedValue(issue());
    api.getIssueEvents.mockRejectedValue(failure(500));
    const { result } = await mount();
    expect(result.current.phase).toBe("ready");
    expect(result.current.events).toBeNull();
    expect(result.current.eventsLoaded).toBe(false);
    expect(result.current.eventsFailed).toBe(true);
    // Before the first answer the tab warns by itself; the frame's line is for later failures.
    expect(result.current.refreshFailing).toBe(false);
    api.getIssueEvents.mockResolvedValue([event(1)]);
    await advance(TASK_PANEL_POLL_MS);
    expect(result.current.eventsLoaded).toBe(true);
    expect(result.current.eventsFailed).toBe(false);
  });

  it("treats an events 404 on an existing issue as a failed refresh, not as 'deleted'", async () => {
    api.getIssue.mockResolvedValue(issue());
    api.getIssueEvents.mockResolvedValueOnce([]);
    const { result } = await mount();
    api.getIssueEvents.mockRejectedValue(failure(404, "issue not found"));
    await advance(TASK_PANEL_POLL_MS);
    expect(result.current.phase).toBe("ready");
    expect(result.current.refreshFailing).toBe(true);
  });

  it("drops an events answer started before one already taken", async () => {
    api.getIssue.mockResolvedValue(issue());
    api.getIssueEvents.mockResolvedValueOnce([]);
    const { result } = await mount();
    const first = deferred<NativeIssueEvent[]>();
    const second = deferred<NativeIssueEvent[]>();
    api.getIssueEvents.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    act(() => result.current.refreshNow());
    act(() => result.current.refreshNow());
    await act(async () => {
      second.resolve([event(1), event(2)]);
      await Promise.resolve();
    });
    await act(async () => {
      first.resolve([event(1)]);
      await Promise.resolve();
    });
    expect(result.current.events).toHaveLength(2);
  });

  it("forgets the events of the previous issue when the panel moves to another", async () => {
    api.getIssue.mockImplementation(async (id: string) => issue({ id }));
    api.getIssueEvents.mockResolvedValueOnce([event(1)]);
    const { result, rerender } = await mount("native:aaaa");
    expect(result.current.events).toHaveLength(1);
    api.getIssueEvents.mockReturnValueOnce(deferred<NativeIssueEvent[]>().promise);
    rerender({ id: "native:bbbb" });
    await advance(0);
    expect(result.current.events).toBeNull();
    expect(api.getIssueEvents).toHaveBeenLastCalledWith("native:bbbb");
  });
});
