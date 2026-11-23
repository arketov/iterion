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
  return renderHook(() => useBoardRun("run-1"), { wrapper });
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
    const { result } = mount();
    await advance(0);
    expect(result.current.data?.run.status).toBe("failed_resumable");
    // react-query hands a fresh answer to its observers on a zero-delay timer
    // set after the answer lands: let it run before reading the result.
    await advance(BOARD_RUN_POLL_MS);
    await advance(0);
    expect(result.current.data?.run.status).toBe("running");
    await advance(BOARD_RUN_POLL_MS);
    await advance(0);
    expect(result.current.data?.run.status).toBe("paused_waiting_human");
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
});
