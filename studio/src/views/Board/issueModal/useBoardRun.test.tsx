// @vitest-environment jsdom
import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { BOARD_RUN_POLL_MS, useBoardRun } from "./useBoardRun";

const api = vi.hoisted(() => ({ getRun: vi.fn() }));
vi.mock("@/api/runs", () => api);

const snapshot = (status: string) => ({ run: { id: "run-1", status } });

const advance = (ms: number) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });

function setVisibility(state: "visible" | "hidden") {
  Object.defineProperty(document, "visibilityState", { value: state, configurable: true });
  document.dispatchEvent(new Event("visibilitychange"));
}

function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const view = renderHook(() => useBoardRun("run-1"), { wrapper });
  // The status as the query cache holds it: it changes the moment an answer
  // lands, while the hook's result follows on react-query's notify timer.
  const cachedStatus = () =>
    client.getQueryData<ReturnType<typeof snapshot>>(["board-last-run", "run-1"])?.run.status;
  return { ...view, cachedStatus };
}

beforeEach(() => {
  vi.useFakeTimers();
  api.getRun.mockReset();
  setVisibility("visible");
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

// task-panel.md, "Статусы запусков": ONE rule — only `finished` is read once
// per opening; every other status, and a status not yet known, is read every
// period while the record is shown.
describe("useBoardRun — the run status polling rule", () => {
  it("reads a finished run once and never again", async () => {
    api.getRun.mockResolvedValue(snapshot("finished"));
    mount();
    await advance(0);
    expect(api.getRun).toHaveBeenCalledTimes(1);
    await advance(BOARD_RUN_POLL_MS * 4);
    expect(api.getRun).toHaveBeenCalledTimes(1);
  });

  it.each([
    "running",
    "queued",
    "paused_waiting_human",
    "paused_operator",
    "failed",
    "failed_resumable",
    "cancelled",
  ])("keeps reading a run in %s every period", async (status) => {
    api.getRun.mockResolvedValue(snapshot(status));
    mount();
    await advance(0);
    expect(api.getRun).toHaveBeenCalledTimes(1);
    await advance(BOARD_RUN_POLL_MS);
    expect(api.getRun).toHaveBeenCalledTimes(2);
    await advance(BOARD_RUN_POLL_MS);
    expect(api.getRun).toHaveBeenCalledTimes(3);
  });

  it("follows a resume done outside the panel: failed_resumable → running → paused_waiting_human", async () => {
    api.getRun
      .mockResolvedValueOnce(snapshot("failed_resumable"))
      .mockResolvedValueOnce(snapshot("running"))
      .mockResolvedValue(snapshot("paused_waiting_human"));
    const { cachedStatus } = mount();
    await advance(0);
    expect(cachedStatus()).toBe("failed_resumable");
    await advance(BOARD_RUN_POLL_MS);
    expect(cachedStatus()).toBe("running");
    await advance(BOARD_RUN_POLL_MS);
    expect(cachedStatus()).toBe("paused_waiting_human");
  });

  it("stops reading once the run reaches finished", async () => {
    api.getRun
      .mockResolvedValueOnce(snapshot("running"))
      .mockResolvedValue(snapshot("finished"));
    mount();
    await advance(0);
    await advance(BOARD_RUN_POLL_MS);
    expect(api.getRun).toHaveBeenCalledTimes(2);
    await advance(BOARD_RUN_POLL_MS * 3);
    expect(api.getRun).toHaveBeenCalledTimes(2);
  });

  it("does not read while the browser tab is hidden", async () => {
    api.getRun.mockResolvedValue(snapshot("running"));
    mount();
    await advance(0);
    setVisibility("hidden");
    await advance(BOARD_RUN_POLL_MS * 4);
    expect(api.getRun).toHaveBeenCalledTimes(1);
  });

  it("does not ask for a run that is not named", async () => {
    const client = new QueryClient();
    renderHook(() => useBoardRun(""), {
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    });
    await advance(BOARD_RUN_POLL_MS * 2);
    expect(api.getRun).not.toHaveBeenCalled();
  });

  it("does not ask again for a run the store does not know (404, no retries)", async () => {
    const { ApiError } = await import("@/api/client");
    api.getRun.mockRejectedValue(new ApiError(404, "API error 404: run not found"));
    mount();
    await advance(BOARD_RUN_POLL_MS * 4);
    expect(api.getRun).toHaveBeenCalledTimes(1);
  });

  it("asks again every period while the first request keeps failing (status not known yet)", async () => {
    const { ApiError } = await import("@/api/client");
    api.getRun.mockRejectedValue(new ApiError(500, "API error 500"));
    mount();
    await advance(0);
    const first = api.getRun.mock.calls.length;
    await advance(BOARD_RUN_POLL_MS * 3);
    expect(api.getRun.mock.calls.length).toBeGreaterThan(first);
  });

  it("reads a record once and then stands still when the panel is stopped (the issue is deleted)", async () => {
    api.getRun.mockResolvedValue(snapshot("running"));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    renderHook(() => useBoardRun("run-1", { stopped: true }), {
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    });
    await advance(0);
    expect(api.getRun).toHaveBeenCalledTimes(1);
    await advance(BOARD_RUN_POLL_MS * 4);
    expect(api.getRun).toHaveBeenCalledTimes(1);
  });

  it("two readers of one run share one request per period", async () => {
    api.getRun.mockResolvedValue(snapshot("running"));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    renderHook(
      () => {
        useBoardRun("run-1");
        useBoardRun("run-1");
      },
      {
        wrapper: ({ children }: { children: ReactNode }) => (
          <QueryClientProvider client={client}>{children}</QueryClientProvider>
        ),
      },
    );
    await advance(0);
    expect(api.getRun).toHaveBeenCalledTimes(1);
    await advance(BOARD_RUN_POLL_MS);
    expect(api.getRun).toHaveBeenCalledTimes(2);
  });
});
