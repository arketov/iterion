// @vitest-environment jsdom
//
// The global limit chip on the whole Dispatcher page, and what a save of the
// Settings form does to it (TC-44 of the feature's test plan,
// docs/features/board-dispatcher-quick-controls/spec/tests.md).
import { QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

import {
  createFakeServer,
  k1,
  newQueryClient,
  stubResizeObserver,
} from "@/components/Dispatcher/quickLimitsTestKit";

import DispatcherView from "./index";

const api = vi.hoisted(() => ({
  getStatus: vi.fn(),
  getState: vi.fn(),
  getConfig: vi.fn(),
  saveConfig: vi.fn(),
  openWS: vi.fn(),
  start: vi.fn(),
  stop: vi.fn(),
  pause: vi.fn(),
  resume: vi.fn(),
  applyDefaults: vi.fn(),
  refresh: vi.fn(),
  reload: vi.fn(),
  cancelIssue: vi.fn(),
  retryNow: vi.fn(),
  dropRetry: vi.fn(),
}));
vi.mock("@/api/dispatcher", () => api);
vi.mock("@/api/native", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/native")>()),
  listIssues: vi.fn().mockResolvedValue([]),
}));
// The spend-cap banner: never answered, so never shown.
vi.mock("@/api/limits", () => ({
  getCostCapStatus: () => new Promise(() => {}),
  overrideCostCapForToday: vi.fn(),
}));
vi.mock("@/hooks/useProjects", () => ({ useProjects: () => ({ currentProject: null }) }));
// The form is a button that reports a save, while it is open.
vi.mock("@/components/Dispatcher/SettingsDrawer", () => ({
  default: ({ open, onSaved }: { open: boolean; onSaved: () => void }) =>
    open ? (
      <button type="button" onClick={onSaved}>
        Save settings
      </button>
    ) : null,
}));

beforeAll(stubResizeObserver);
afterAll(() => {
  vi.unstubAllGlobals();
});
beforeEach(() => {
  vi.useFakeTimers();
  // The page's WebSocket is never made, so it never reconnects either.
  api.openWS.mockReturnValue(new Promise(() => {}));
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

/** Delivers the answers due within `ms`; no poll falls due under 2000. */
const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

/** The page draws the bar once it has its snapshot, and the bar asks for what
 *  its chip shows only once it is drawn: one step for each. */
async function openPage() {
  await advance(10);
  await advance(10);
}

function savedLimit(limit: number) {
  const cfg = k1();
  cfg.agent!.max_concurrent = limit;
  return cfg;
}

function mount() {
  const server = createFakeServer({ config: k1() });
  server.serve(api);
  render(
    <QueryClientProvider client={newQueryClient()}>
      <DispatcherView />
    </QueryClientProvider>,
  );
  return server;
}

/** The form's Save, reached the way the operator reaches it. */
async function saveSettings() {
  fireEvent.click(screen.getByRole("button", { name: "Dispatcher settings" }));
  fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
  await advance(0);
}

describe("the global limit on the Dispatcher page", () => {
  it("TC-44 shows the saved limit and takes a saved form's at once", async () => {
    const server = mount();
    await openPage();
    expect(screen.getByText("Limit 3")).toBeTruthy();
    expect(screen.queryAllByRole("button", { name: /^Dispatch limit for / })).toHaveLength(0);

    server.config = savedLimit(5);
    await advance(0);
    expect(screen.getByText("Limit 3")).toBeTruthy();

    await saveSettings();
    expect(screen.getByText("Limit 5")).toBeTruthy();
  });

  it("TC-44 drops a first read that was asked for before the save", async () => {
    const server = createFakeServer({ config: k1() });
    server.serve(api);
    const first = server.hold("getConfig");
    render(
      <QueryClientProvider client={newQueryClient()}>
        <DispatcherView />
      </QueryClientProvider>,
    );
    await openPage();
    expect(screen.getByText("Limit –")).toBeTruthy();

    server.config = savedLimit(5);
    await saveSettings();
    expect(screen.getByText("Limit 5")).toBeTruthy();

    first.answer(k1());
    await advance(10);
    expect(screen.getByText("Limit 5")).toBeTruthy();
  });
});
