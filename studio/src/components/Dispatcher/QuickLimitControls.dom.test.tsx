// @vitest-environment jsdom
//
// The quick limits as a whole: the dispatcher bar and the board columns over one
// fake server — what is written and when, what each state of the data shows and
// how the chips follow the dispatcher. The test names carry the numbers of the
// feature's test plan
// (docs/features/board-dispatcher-quick-controls/spec/tests.md).
import { onlineManager } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

import type {
  AgentConfig,
  DispatcherConfig,
  DispatcherSnapshot,
  ManagerState,
} from "@/api/dispatcher";
import type { NativeIssue, NativeState } from "@/api/native";
import { DRAG_MIME_STATE } from "@/views/Board/boardShared";
import { Column } from "@/views/Board/Column";

import {
  columnChips,
  columnTarget,
  describedText,
  GLOBAL,
  nameOf,
  popover,
  QuickLimitScene,
  surface,
  type Target,
} from "./quickLimitsScene";
import {
  createFakeServer,
  D1_STATES,
  k1,
  k2,
  k3,
  k4,
  newQueryClient,
  s1,
  stubResizeObserver,
  type Endpoint,
  type Held,
} from "./quickLimitsTestKit";
import SettingsDrawer from "./SettingsDrawer";

const api = vi.hoisted(() => ({
  getStatus: vi.fn(),
  getState: vi.fn(),
  getConfig: vi.fn(),
  saveConfig: vi.fn(),
  start: vi.fn(),
  stop: vi.fn(),
  pause: vi.fn(),
  resume: vi.fn(),
  applyDefaults: vi.fn(),
}));
vi.mock("@/api/dispatcher", () => api);

// For the Settings form of TC-12, mocked as its own tests mock it: the board it
// suggests columns from, the drawer chrome and the bot catalogue.
const nativeApi = vi.hoisted(() => ({ getBoard: vi.fn() }));
vi.mock("@/api/native", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/native")>()),
  ...nativeApi,
}));
vi.mock("@/components/ui/Drawer", () => ({
  Drawer: ({
    open,
    children,
    footer,
  }: {
    open: boolean;
    children: React.ReactNode;
    footer?: React.ReactNode;
  }) =>
    open ? (
      <div>
        <div>{children}</div>
        <div>{footer}</div>
      </div>
    ) : null,
}));
vi.mock("@/store/bots", () => ({
  useAllBots: () => [],
  useBotsStore: (select: (s: { bots: unknown[]; fetch: () => void }) => unknown) =>
    select({ bots: [], fetch: () => {} }),
}));
// A card's forge button needs a signed-in user; TC-33 is about the header.
vi.mock("@/views/Board/PushToForge", () => ({ PushToForgeButton: () => null }));

const SAVE_FIRST = "Save a config in Settings first";
const SLOTS_HINT =
  "Slots are counted against the column a card was taken from, even if the card has since moved.";

const ready = columnTarget("ready");
const blocked = columnTarget("blocked");

beforeAll(stubResizeObserver);
afterAll(() => {
  vi.unstubAllGlobals();
});
beforeEach(() => {
  Object.values(api).forEach((m) => m.mockReset());
  nativeApi.getBoard.mockReset();
  nativeApi.getBoard.mockResolvedValue({ states: D1_STATES, fields: [] });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  onlineManager.setOnline(true);
});

// ── The scene ──────────────────────────────────────────────────────────────

/** A fake server behind the mocked calls, holding K-1 unless told otherwise. */
function serve(initial: Partial<Parameters<typeof createFakeServer>[0]> = {}) {
  const server = createFakeServer({ config: k1(), ...initial });
  server.serve(api);
  return server;
}

/** The bar and the columns of D-1, over a client of their own. */
function show({
  columns = D1_STATES,
  bar = true,
  pollIntervalMs,
}: { columns?: NativeState[]; bar?: boolean; pollIntervalMs?: number } = {}) {
  const client = newQueryClient();
  const scene = (shown: NativeState[]) => (
    <QuickLimitScene
      client={client}
      columns={shown}
      bar={bar}
      pollIntervalMs={pollIntervalMs}
    />
  );
  const view = render(scene(columns));
  return {
    client,
    unmount: view.unmount,
    showColumns: (next: NativeState[]) => view.rerender(scene(next)),
  };
}

// ── Time, under fake timers ────────────────────────────────────────────────

/** Delivers the answers due within `ms`; no poll falls due under 2000. */
const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

/** What a read answers is drawn at the end of an `act`, and what is drawn then
 *  asks for more: the config brings the columns, the state the snapshot. */
async function settlePage() {
  await advance(10);
  await advance(10);
  await advance(10);
}

/** Under real timers: time for a write that should not have started to start. */
const pause = () => act(() => new Promise<void>((resolve) => setTimeout(resolve, 20)));

// ── The popover ────────────────────────────────────────────────────────────

function ensureOpen(target: Target) {
  if (!screen.queryByRole("dialog", { name: target.title })) fireEvent.click(target.chip());
  return popover(target);
}
const field = (target: Target) => popover(target).getByRole<HTMLInputElement>("spinbutton");
const applyButton = (target: Target) =>
  popover(target).getByRole("button", {
    name: new RegExp(`^(Apply|Saving) ${target.subject}$`),
  });
const typeInto = (target: Target, text: string) =>
  fireEvent.change(field(target), { target: { value: text } });

/** «Применить N»: opens the popover, types N and presses Apply. A column
 *  without a limit opens with «No limit» on, which is switched off first. */
async function apply(target: Target, text: string) {
  const noLimit = ensureOpen(target).queryByRole<HTMLInputElement>("checkbox");
  if (noLimit?.checked) fireEvent.click(noLimit);
  typeInto(target, text);
  fireEvent.click(applyButton(target));
  await advance(10);
}

/** Presses Apply on the draft as the popover opened it. */
async function applyUnchanged(target: Target) {
  ensureOpen(target);
  fireEvent.click(applyButton(target));
  await advance(10);
}

async function removeLimit(target: Target) {
  fireEvent.click(ensureOpen(target).getByRole("checkbox"));
  fireEvent.click(applyButton(target));
  await advance(10);
}

/** Whether a press of the chip opens a popover; it is closed again. */
function opens(target: Target) {
  fireEvent.click(target.chip());
  const open = screen.queryByRole("dialog") !== null;
  if (open) fireEvent.click(target.chip());
  return open;
}

async function tabTo(user: ReturnType<typeof userEvent.setup>, element: Element) {
  for (let i = 0; i < 20 && document.activeElement !== element; i++) await user.tab();
  expect(document.activeElement).toBe(element);
}

// ── Configs ────────────────────────────────────────────────────────────────

const withAgent = (cfg: DispatcherConfig, patch: AgentConfig): DispatcherConfig => ({
  ...cfg,
  agent: { ...cfg.agent, ...patch },
});

const withColumnLimits = (limits: Record<string, number>) =>
  withAgent(k1(), { max_concurrent_by_state: limits });

/** The config of the N-th `PUT`, as its JSON has it. */
const sentConfig = (n = 0) =>
  JSON.parse(JSON.stringify(api.saveConfig.mock.calls[n]![0])) as DispatcherConfig;

/** S-1 with these slots counted against the columns. */
function s1Using(perState: Record<string, number>): DispatcherSnapshot {
  const snapshot = s1();
  snapshot.slots.per_state_used = perState;
  return snapshot;
}

// ── The tests ──────────────────────────────────────────────────────────────

describe("the global limit and the Settings form", () => {
  it("TC-12 a limit set in the bar is the saved one, and the form shows it", async () => {
    serve();
    show();
    await waitFor(() => expect(GLOBAL.chip().textContent).toBe("Limit 3"));

    fireEvent.click(GLOBAL.chip());
    typeInto(GLOBAL, "5");
    fireEvent.click(applyButton(GLOBAL));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect((await api.getConfig()).agent.max_concurrent).toBe(5);
    await waitFor(() => expect(GLOBAL.chip().textContent).toBe("Limit 5"));

    render(<SettingsDrawer open onClose={() => {}} onSaved={() => {}} />);
    const input = await screen.findByLabelText<HTMLInputElement>("Max concurrent dispatches");
    await waitFor(() => expect(input.value).toBe("5"));
  });
});

describe("only a confirmation writes", () => {
  type User = ReturnType<typeof userEvent.setup>;
  const plus = (user: User, target: Target) =>
    user.click(popover(target).getByRole("button", { name: `Increase ${target.subject}` }));

  const targets = [
    { what: "the global limit", target: GLOBAL, before: "Limit 3", after: "Limit 4" },
    { what: "the ready column", target: ready, before: "2", after: "3" },
  ];
  const ways = [
    {
      how: "two «+» and Esc",
      writes: 0,
      act: async (user: User, target: Target) => {
        await plus(user, target);
        await plus(user, target);
        await user.keyboard("{Escape}");
      },
    },
    {
      how: "«+» and a click outside",
      writes: 0,
      act: async (user: User, target: Target) => {
        await plus(user, target);
        await pause();
        await user.click(screen.getByText("Elsewhere"));
      },
    },
    {
      how: "«+» and Apply",
      writes: 1,
      act: async (user: User, target: Target) => {
        await plus(user, target);
        await user.click(applyButton(target));
      },
    },
    {
      how: "«+» and Enter",
      writes: 1,
      act: async (user: User, target: Target) => {
        await plus(user, target);
        await user.click(field(target));
        await user.keyboard("{Enter}");
      },
    },
    {
      how: "Apply without a change",
      writes: 0,
      act: async (user: User, target: Target) => {
        await user.click(applyButton(target));
      },
    },
  ];

  it.each(targets.flatMap((t) => ways.map((w) => ({ ...t, ...w }))))(
    "TC-13 $what: $how",
    async ({ target, before, after, writes, act: confirm }) => {
      const user = userEvent.setup();
      serve({ config: k4() });
      show();
      render(<p>Elsewhere</p>);
      await waitFor(() => expect(target.chip().textContent).toBe(before));

      await user.click(target.chip());
      await confirm(user, target);
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      await pause();

      expect(api.saveConfig).toHaveBeenCalledTimes(writes);
      expect(target.chip().textContent).toBe(writes ? after : before);
    },
  );

  it("TC-13 the ready column: «No limit» and Esc", async () => {
    const user = userEvent.setup();
    serve({ config: k4() });
    show();
    await waitFor(() => expect(ready.chip().textContent).toBe("2"));

    await user.click(ready.chip());
    await user.click(popover(ready).getByRole("checkbox"));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await pause();

    expect(api.saveConfig).not.toHaveBeenCalled();
    expect(ready.chip().textContent).toBe("2");
  });
});

describe("values of the global limit", () => {
  beforeEach(() => vi.useFakeTimers());

  it("TC-14 no saved key shows 4, and Apply 4 writes nothing", async () => {
    const server = serve({ config: k2() });
    show();
    await settlePage();
    expect(GLOBAL.chip().textContent).toBe("Limit 4");

    await applyUnchanged(GLOBAL);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.saveConfig).not.toHaveBeenCalled();
    expect(server.config).toEqual(k2());
  });

  it.each(["", "0", "-1", "1.5", "abc"])("TC-14 «%s» cannot be applied", async (text) => {
    serve({ config: k2() });
    show();
    await settlePage();

    ensureOpen(GLOBAL);
    typeInto(GLOBAL, text);
    expect(applyButton(GLOBAL).getAttribute("aria-disabled")).toBe("true");
    fireEvent.click(applyButton(GLOBAL));
    fireEvent.keyDown(field(GLOBAL), { key: "Enter" });
    fireEvent.click(GLOBAL.chip());
    await advance(10);

    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.saveConfig).not.toHaveBeenCalled();
  });

  it("TC-14 Apply 1 writes a limit of 1", async () => {
    serve({ config: k2() });
    show();
    await settlePage();

    await apply(GLOBAL, "1");
    expect(sentConfig()).toEqual(withAgent(k2(), { max_concurrent: 1 }));
    expect(GLOBAL.chip().textContent).toBe("Limit 1");
  });
});

describe("values of a column limit", () => {
  beforeEach(() => vi.useFakeTimers());

  // The rows of the card's table.
  it.each([
    {
      row: "K-4, Apply 0",
      config: k4(),
      change: () => apply(ready, "0"),
      sent: withColumnLimits({ ready: 0, ghost: 1 }),
      chip: "closed",
    },
    {
      row: "K-4, «No limit»",
      config: k4(),
      change: () => removeLimit(ready),
      sent: withColumnLimits({ ghost: 1 }),
      chip: "no limit",
    },
    {
      row: "K-1 with a limit on ready alone, «No limit»",
      config: withColumnLimits({ ready: 2 }),
      change: () => removeLimit(ready),
      // No key at all, not an empty map.
      sent: k1(),
      chip: "no limit",
    },
  ])("TC-15 $row", async ({ config, change, sent, chip }) => {
    serve({ config });
    show();
    await settlePage();

    await change();
    expect(api.saveConfig).toHaveBeenCalledTimes(1);
    expect(sentConfig()).toStrictEqual(sent);
    expect(ready.chip().textContent).toBe(chip);
  });
});

describe("a column chip that goes away", () => {
  beforeEach(() => vi.useFakeTimers());

  it("TC-16 goes at once when its limit is removed from a column that is not eligible", async () => {
    const server = serve({ config: k3() });
    show();
    await settlePage();
    expect(blocked.chip().textContent).toBe("2");

    await removeLimit(blocked);
    expect(screen.queryByRole("button", { name: /^Dispatch limit for blocked:/ })).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(server.config).toEqual(k1());
  });

  it("TC-16 goes with its popover when a poll brings a config without the limit", async () => {
    const server = serve({ config: k3() });
    show();
    await settlePage();
    ensureOpen(blocked);
    typeInto(blocked, "7");

    server.config = k1();
    await advance(2000);
    await advance(10);

    expect(screen.queryByRole("button", { name: /^Dispatch limit for blocked:/ })).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.saveConfig).not.toHaveBeenCalled();
  });

  it("TC-16 does not take a confirmed write with it, though it still waits its turn", async () => {
    const server = serve({ config: k4() });
    const { showColumns } = show();
    await settlePage();
    const first = server.hold("saveConfig");
    await apply(GLOBAL, "5");
    await apply(ready, "3");
    expect(api.saveConfig).toHaveBeenCalledTimes(1);

    showColumns(D1_STATES.filter((s) => s.name !== "ready"));
    expect(screen.queryByRole("button", { name: /^Dispatch limit for ready:/ })).toBeNull();
    first.answer();
    await settlePage();

    expect(server.config).toEqual(
      withAgent(k1(), { max_concurrent: 5, max_concurrent_by_state: { ready: 3, ghost: 1 } }),
    );
  });
});

describe("slots in use beside the limit", () => {
  beforeEach(() => vi.useFakeTimers());

  // The rows of the card's table. No card is in the ready column.
  it.each<[string, DispatcherConfig, ManagerState, DispatcherSnapshot, Target, string]>([
    ["a limit of 4, running", withAgent(k1(), { max_concurrent: 4 }), "running", s1(), GLOBAL, "Limit 2/4"],
    ["a limit of 4, idle", withAgent(k1(), { max_concurrent: 4 }), "idle", s1(), GLOBAL, "Limit 4"],
    ["a limit of 5, running", withAgent(k1(), { max_concurrent: 5 }), "running", s1(), GLOBAL, "Limit 2/5"],
    ["ready at 4, running", withColumnLimits({ ready: 4 }), "running", s1(), ready, "1/4"],
    ["ready at 2 with 3 in use, paused", withColumnLimits({ ready: 2 }), "paused", s1Using({ ready: 3 }), ready, "3/2"],
    ["ready without a limit, running", k1(), "running", s1(), ready, "1 · no limit"],
  ])("TC-17 %s", async (_row, config, state, snapshot, target, text) => {
    serve({ config, state, snapshot });
    show();
    await settlePage();
    expect(target.chip().textContent).toBe(text);
  });
});

describe("the hint about slots", () => {
  it.each(["running", "idle"] as const)(
    "TC-18 opens on a column chip reached by Tab, %s",
    async (state) => {
      const user = userEvent.setup();
      serve({ state, snapshot: s1() });
      show();
      const value = state === "running" ? "1 · no limit" : "no limit";
      await waitFor(() => expect(ready.chip().textContent).toBe(value));

      await tabTo(user, ready.chip());
      const hint = await screen.findByRole("tooltip");
      expect(hint.textContent).toContain("Dispatch limit for ready");
      expect(hint.textContent).toContain(SLOTS_HINT);
    },
  );
});

describe("states of the data", () => {
  beforeEach(() => vi.useFakeTimers());

  /** The chip shows `text`, says why it is held and opens nothing. */
  function expectHeld(target: Target, text: string, description: string) {
    expect(target.chip().textContent).toBe(text);
    expect(target.chip().getAttribute("aria-disabled")).toBe("true");
    expect(describedText(target.chip())).toBe(description);
    expect(opens(target)).toBe(false);
  }
  function expectAvailable(target: Target, text: string) {
    expect(target.chip().textContent).toBe(text);
    expect(target.chip().getAttribute("aria-disabled")).toBeNull();
    expect(opens(target)).toBe(true);
  }
  const attention = (target: Target) => target.chip().querySelector('[data-slot="attention"]');

  it("TC-19 while the first config read is out", async () => {
    const server = serve();
    const first = server.hold("getConfig");
    show();
    await settlePage();
    expectHeld(GLOBAL, "Limit –", "Loading dispatcher settings…");
    expect(columnChips()).toEqual([]);

    first.answer();
    await settlePage();
    expectAvailable(GLOBAL, "Limit 3");
  });

  it("TC-19 while the first state read is out", async () => {
    const server = serve();
    const first = server.hold("getStatus");
    show();
    await settlePage();
    expectHeld(GLOBAL, "Limit 3", "Loading dispatcher settings…");
    expectHeld(ready, "no limit", `Loading dispatcher settings… ${SLOTS_HINT}`);

    first.answer();
    await settlePage();
    expectAvailable(GLOBAL, "Limit 3");
    expectAvailable(ready, "no limit");
  });

  it("TC-19 after a failed first config read, through the retry", async () => {
    const server = serve();
    server.hold("getConfig").fail("config down");
    const retry = server.hold("getConfig");
    show();
    await settlePage();
    const reason = "Couldn't read dispatcher settings: config down";
    expectHeld(GLOBAL, "Limit –", reason);
    expect(attention(GLOBAL)).not.toBeNull();

    await advance(2000);
    expect(api.getConfig).toHaveBeenCalledTimes(2);
    expectHeld(GLOBAL, "Limit –", reason);

    retry.answer();
    await settlePage();
    expectAvailable(GLOBAL, "Limit 3");
    expect(describedText(GLOBAL.chip())).toBeNull();
    expect(attention(GLOBAL)).toBeNull();
  });

  it("TC-19 after a failed first state read, through the retry", async () => {
    const server = serve();
    server.hold("getStatus").fail("status down");
    const retry = server.hold("getStatus");
    show();
    await settlePage();
    const reason = "Couldn't read dispatcher settings: status down";
    // The columns come after the failure and do not ask again by themselves.
    expect(api.getStatus).toHaveBeenCalledTimes(1);
    expectHeld(GLOBAL, "Limit 3", reason);
    expectHeld(ready, "no limit", `${reason} ${SLOTS_HINT}`);
    expect(nameOf(ready)).toBe("Dispatch limit for ready: no limit");

    await advance(2000);
    expect(api.getStatus).toHaveBeenCalledTimes(2);
    expectHeld(GLOBAL, "Limit 3", reason);
    expectHeld(ready, "no limit", `${reason} ${SLOTS_HINT}`);

    retry.answer();
    await settlePage();
    expectAvailable(GLOBAL, "Limit 3");
    expectAvailable(ready, "no limit");
  });

  it("TC-19 without a saved config", async () => {
    serve({ config: null });
    show();
    await settlePage();
    expectHeld(GLOBAL, "Limit –", SAVE_FIRST);
    expect(columnChips()).toEqual([]);
  });

  it("TC-19 without a saved config, a failed state read notwithstanding", async () => {
    const server = serve({ config: null });
    server.hold("getStatus").fail("status down");
    show();
    await settlePage();
    expectHeld(GLOBAL, "Limit –", SAVE_FIRST);
  });

  it("TC-19 with the config and the state read", async () => {
    serve();
    show();
    await settlePage();
    expect(describedText(GLOBAL.chip())).toBeNull();
    expect(describedText(ready.chip())).toBe(SLOTS_HINT);
    expectAvailable(GLOBAL, "Limit 3");
    expectAvailable(ready, "no limit");
  });

  it("TC-19 after a failed poll of the config, until one succeeds", async () => {
    const server = serve();
    show();
    await settlePage();
    server.hold("getConfig").fail("config down");
    await advance(2000);
    await advance(10);

    const stale = "Couldn't refresh dispatcher settings: config down";
    expect(nameOf(GLOBAL)).toBe("Global dispatch limit 3, settings not refreshed");
    expect(nameOf(ready)).toBe("Dispatch limit for ready: no limit, settings not refreshed");
    expect(describedText(GLOBAL.chip())).toBe(stale);
    expect(describedText(ready.chip())).toBe(`${stale} ${SLOTS_HINT}`);
    expectAvailable(GLOBAL, "Limit 3");
    expectAvailable(ready, "no limit");

    await advance(2000);
    await advance(10);
    expect(nameOf(GLOBAL)).toBe("Global dispatch limit 3");
    expect(describedText(GLOBAL.chip())).toBeNull();
  });

  it("TC-19 after a failed poll of the state, nothing changes", async () => {
    const server = serve();
    show();
    await settlePage();
    server.hold("getStatus").fail("status down");
    await advance(2000);
    await advance(10);

    expect(nameOf(GLOBAL)).toBe("Global dispatch limit 3");
    expect(describedText(GLOBAL.chip())).toBeNull();
    expectAvailable(GLOBAL, "Limit 3");
    expectAvailable(ready, "no limit");
  });

  // The rows of the occupancy table, on the global chip.
  it.each<{
    row: string;
    state: ManagerState;
    config?: null;
    held?: Endpoint;
    failed?: Endpoint;
    text: string;
  }>([
    { row: "idle", state: "idle", text: "Limit 3" },
    { row: "error", state: "error", text: "Limit 3" },
    { row: "an unknown state", state: "running", held: "getStatus", text: "Limit 3" },
    { row: "a config not read yet", state: "running", held: "getConfig", text: "Limit –" },
    { row: "no config", state: "running", config: null, text: "Limit –" },
    { row: "running, no snapshot yet", state: "running", held: "getState", text: "Limit –/3" },
    { row: "paused, no snapshot yet", state: "paused", held: "getState", text: "Limit –/3" },
    { row: "running, a failed first snapshot", state: "running", failed: "getState", text: "Limit –/3" },
    { row: "running with a snapshot", state: "running", text: "Limit 2/3" },
    { row: "paused with a snapshot", state: "paused", text: "Limit 2/3" },
  ])("TC-19 slots: $row", async ({ state, config, held, failed, text }) => {
    const server = serve({ state, snapshot: s1(), ...(config === null ? { config } : {}) });
    if (held) server.hold(held);
    if (failed) server.hold(failed).fail("down");
    show();
    await settlePage();
    expect(GLOBAL.chip().textContent).toBe(text);
  });

  it("TC-19 slots: a failed poll of the snapshot keeps the last one", async () => {
    const server = serve({ state: "running", snapshot: s1() });
    show();
    await settlePage();
    const reads = api.getState.mock.calls.length;
    server.hold("getState").fail("state down");
    await advance(2000);
    await advance(10);

    expect(api.getState.mock.calls.length).toBeGreaterThan(reads);
    expect(GLOBAL.chip().textContent).toBe("Limit 2/3");
    expect(ready.chip().textContent).toBe("1 · no limit");
    expect(describedText(GLOBAL.chip())).toBeNull();
    expectAvailable(GLOBAL, "Limit 2/3");
  });

  it("TC-19 slots of an earlier run are not shown in the next", async () => {
    const server = serve({ state: "running", snapshot: s1() });
    show();
    await settlePage();
    expect(GLOBAL.chip().textContent).toBe("Limit 2/3");
    expect(ready.chip().textContent).toBe("1 · no limit");

    server.state = "idle";
    await advance(2000);
    await settlePage();
    expect(GLOBAL.chip().textContent).toBe("Limit 3");

    const next = server.hold("getState");
    server.state = "running";
    await advance(2000);
    await settlePage();
    expect(GLOBAL.chip().textContent).toBe("Limit –/3");
    expect(ready.chip().textContent).toBe("– · no limit");

    next.answer();
    await settlePage();
    expect(GLOBAL.chip().textContent).toBe("Limit 2/3");
  });
});

describe("the four states of the dispatcher", () => {
  beforeEach(() => vi.useFakeTimers());

  it.each<ManagerState>(["idle", "running", "paused", "error"])(
    "TC-20 %s: both limits are written and the dispatcher is left as it is",
    async (state) => {
      const server = serve({ state, snapshot: s1() });
      show();
      await settlePage();
      const lifecycle = () =>
        within(surface("bar"))
          .getAllByRole("button")
          .map((b) => b.getAttribute("aria-label")!)
          .filter((name) => !name.startsWith(GLOBAL.title));
      const before = lifecycle();

      await apply(GLOBAL, "5");
      await apply(ready, "1");
      await advance(2000);
      await advance(10);

      expect(api.saveConfig).toHaveBeenCalledTimes(2);
      expect(server.config).toEqual(
        withAgent(k1(), { max_concurrent: 5, max_concurrent_by_state: { ready: 1 } }),
      );
      for (const call of [api.start, api.stop, api.pause, api.resume, api.applyDefaults]) {
        expect(call).not.toHaveBeenCalled();
      }
      expect(lifecycle()).toEqual(before);
    },
  );
});

describe("without a saved config", () => {
  it("TC-21 the chip is reached by Tab, says why it is held and keeps the focus when it lifts", async () => {
    const user = userEvent.setup();
    const server = serve({ config: null });
    show({ pollIntervalMs: 50 });
    await waitFor(() => expect(describedText(GLOBAL.chip())).toBe(SAVE_FIRST));
    const chip = GLOBAL.chip();
    expect(chip.textContent).toBe("Limit –");
    expect(columnChips()).toEqual([]);

    await tabTo(user, chip);
    expect(chip.getAttribute("aria-disabled")).toBe("true");
    expect(chip.hasAttribute("disabled")).toBe(false);
    expect(chip.hasAttribute("title")).toBe(false);
    expect((await screen.findByRole("tooltip")).textContent).toContain(SAVE_FIRST);

    await user.click(chip);
    await user.keyboard("{Enter}");
    await user.keyboard(" ");
    expect(screen.queryByRole("dialog")).toBeNull();

    // The press closed the hint: back to the chip for it.
    act(() => chip.blur());
    act(() => chip.focus());
    expect((await screen.findByRole("tooltip")).textContent).toContain(SAVE_FIRST);

    server.config = k1();
    await waitFor(() => expect(chip.getAttribute("aria-disabled")).toBeNull());
    expect(document.activeElement).toBe(chip);
    expect(describedText(chip)).toBeNull();
    const hint = screen.getByRole("tooltip").textContent;
    expect(hint).toContain("Global dispatch limit");
    expect(hint).not.toContain(SAVE_FIRST);
  });
});

describe("a change made elsewhere before the confirmation", () => {
  beforeEach(() => vi.useFakeTimers());

  it.each([
    {
      what: "the global limit",
      target: GLOBAL,
      text: "5",
      patch: { max_concurrent: 5 } as AgentConfig,
    },
    {
      what: "a column limit",
      target: ready,
      text: "3",
      patch: { max_concurrent_by_state: { ready: 3, ghost: 1 } } as AgentConfig,
    },
  ])("TC-22 is kept by a write of $what", async ({ target, text, patch }) => {
    const server = serve({ config: k4() });
    show();
    await settlePage();
    ensureOpen(target);
    server.config = withAgent(k4(), { max_turns: 99 });

    await apply(target, text);
    const expected = withAgent(k4(), { max_turns: 99, ...patch });
    expect(sentConfig()).toEqual(expected);
    expect(server.config).toEqual(expected);
  });
});

describe("two writes at once", () => {
  beforeEach(() => vi.useFakeTimers());

  it("TC-23 run one after the other, and neither is confirmed twice", async () => {
    const server = serve({ config: k4() });
    const { showColumns } = show();
    await settlePage();
    const first = server.hold("saveConfig");

    await apply(GLOBAL, "5");
    expect(api.saveConfig).toHaveBeenCalledTimes(1);
    const reads = api.getConfig.mock.calls.length;
    await apply(ready, "3");

    // The second has neither written nor read; both chips say they are saving.
    expect(api.saveConfig).toHaveBeenCalledTimes(1);
    expect(api.getConfig).toHaveBeenCalledTimes(reads);
    expect(nameOf(GLOBAL)).toBe("Global dispatch limit 3, saving");
    expect(nameOf(ready)).toBe("Dispatch limit for ready: 2, saving");

    async function confirmAgain(target: Target) {
      ensureOpen(target);
      fireEvent.click(applyButton(target));
      fireEvent.keyDown(field(target), { key: "Enter" });
      await advance(10);
    }
    await confirmAgain(GLOBAL);
    showColumns(D1_STATES.filter((s) => s.name !== "ready"));
    showColumns(D1_STATES);
    await advance(10);
    expect(nameOf(ready)).toBe("Dispatch limit for ready: 2, saving");
    await confirmAgain(ready);

    first.answer();
    await settlePage();
    const both = withAgent(k4(), {
      max_concurrent: 5,
      max_concurrent_by_state: { ready: 3, ghost: 1 },
    });
    expect(api.saveConfig).toHaveBeenCalledTimes(2);
    expect(sentConfig(1)).toEqual(both);
    expect(server.config).toEqual(both);
  });

  it("TC-23 after a refused first write the second runs, and only the first chip says so", async () => {
    const server = serve({ config: k4() });
    show();
    await settlePage();
    const first = server.hold("saveConfig");
    await apply(GLOBAL, "5");
    await apply(ready, "3");

    first.fail("write refused");
    await settlePage();

    expect(api.saveConfig).toHaveBeenCalledTimes(2);
    expect(server.config).toEqual(withColumnLimits({ ready: 3, ghost: 1 }));
    expect(nameOf(GLOBAL)).toBe("Global dispatch limit 3, save failed");
    expect(nameOf(ready)).toBe("Dispatch limit for ready: 3");
  });
});

describe("a poll answered after the write", () => {
  beforeEach(() => vi.useFakeTimers());

  it("TC-24 does not put the old limit back", async () => {
    const server = serve();
    show();
    await settlePage();
    const poll = server.hold("getConfig");
    const reads = api.getConfig.mock.calls.length;
    await advance(2000);
    expect(api.getConfig).toHaveBeenCalledTimes(reads + 1);

    await apply(GLOBAL, "5");
    expect(GLOBAL.chip().textContent).toBe("Limit 5");

    poll.answer(k1());
    await advance(10);
    expect(GLOBAL.chip().textContent).toBe("Limit 5");
  });
});

describe("the comparison with the config just read", () => {
  beforeEach(() => vi.useFakeTimers());

  // The rows of «Что показывается и что пишется» that write nothing.
  it.each<{
    row: string;
    config: DispatcherConfig;
    columns?: NativeState[];
    target: Target;
  }>([
    { row: "the global limit with no key, Apply 4", config: k2(), target: GLOBAL },
    { row: "ready at 2, Apply 2", config: withColumnLimits({ ready: 2 }), target: ready },
    {
      row: "review with no key, Apply «no limit»",
      config: withColumnLimits({ ready: 2 }),
      // Eligible, so that it has a chip with no saved limit.
      columns: D1_STATES.map((s) => (s.name === "review" ? { ...s, eligible: true } : s)),
      target: columnTarget("review"),
    },
  ])("TC-25 $row: read, not written", async ({ config, columns, target }) => {
    serve({ config });
    show({ columns });
    await settlePage();
    const reads = api.getConfig.mock.calls.length;

    await applyUnchanged(target);
    expect(api.getConfig).toHaveBeenCalledTimes(reads + 1);
    expect(api.saveConfig).not.toHaveBeenCalled();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("TC-25 an unchanged draft is written over a newer saved value", async () => {
    const server = serve();
    show();
    await settlePage();
    server.config = withAgent(k1(), { max_concurrent: 4 });
    expect(GLOBAL.chip().textContent).toBe("Limit 3");

    await applyUnchanged(GLOBAL);
    expect(sentConfig()).toEqual(k1());
  });

  it("TC-25 a draft the server already has is not written, and the chip takes it at once", async () => {
    const server = serve();
    show();
    await settlePage();
    server.config = withAgent(k1(), { max_concurrent: 5 });

    await apply(GLOBAL, "5");
    expect(api.saveConfig).not.toHaveBeenCalled();
    expect(GLOBAL.chip().textContent).toBe("Limit 5");
  });
});

describe("a write that fails", () => {
  beforeEach(() => vi.useFakeTimers());

  it("TC-26 refused: the old value, the server's text and no second attempt", async () => {
    const server = serve();
    show();
    await settlePage();
    server.hold("saveConfig").fail("invalid config");

    await apply(GLOBAL, "5");
    expect(popover(GLOBAL).getByText("Save failed: invalid config")).toBeTruthy();
    expect(GLOBAL.chip().textContent).toBe("Limit 3");
    expect(nameOf(GLOBAL)).toBe("Global dispatch limit 3, save failed");

    await advance(10_000);
    expect(api.saveConfig).toHaveBeenCalledTimes(1);
    expect(GLOBAL.chip().textContent).toBe("Limit 3");
  });

  it("TC-26 an answer lost after the save: the poll shows the value and a second Apply writes nothing", async () => {
    const server = serve();
    show();
    await settlePage();
    server.hold("saveConfig").lose("connection lost");

    await apply(GLOBAL, "5");
    expect(popover(GLOBAL).getByText("Save failed: connection lost")).toBeTruthy();
    expect(GLOBAL.chip().textContent).toBe("Limit 3");

    await advance(2000);
    await advance(10);
    expect(GLOBAL.chip().textContent).toBe("Limit 5");

    await applyUnchanged(GLOBAL);
    expect(api.saveConfig).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(nameOf(GLOBAL)).toBe("Global dispatch limit 5");
  });

  it.each([
    {
      read: "fails with a 500",
      answer: (held: Held) => held.fail("API error 500: boom"),
      said: "Save failed: API error 500: boom",
    },
    {
      read: "finds no config",
      answer: (held: Held) => held.answer(null),
      said: `Save failed: ${SAVE_FIRST}`,
    },
  ])("TC-27 nothing is written when the read before it $read", async ({ answer, said }) => {
    const server = serve();
    show();
    await settlePage();
    answer(server.hold("getConfig"));

    await apply(GLOBAL, "5");
    expect(api.saveConfig).not.toHaveBeenCalled();
    expect(popover(GLOBAL).getByText(said)).toBeTruthy();
    expect(server.config).toEqual(k1());
  });
});

describe("how long a failure is told", () => {
  beforeEach(() => vi.useFakeTimers());

  async function refusedApply() {
    const server = serve();
    show();
    await settlePage();
    server.hold("saveConfig").fail("write refused");
    await apply(GLOBAL, "5");
    expect(nameOf(GLOBAL)).toBe("Global dispatch limit 3, save failed");
  }
  const toldInPopover = () => popover(GLOBAL).queryByText("Save failed: write refused");

  it("TC-28 until the next write of the same chip succeeds", async () => {
    await refusedApply();
    fireEvent.click(applyButton(GLOBAL));
    await advance(10);

    expect(screen.queryByRole("dialog")).toBeNull();
    expect(nameOf(GLOBAL)).toBe("Global dispatch limit 5");
    expect(screen.queryByText("Save failed: write refused")).toBeNull();
  });

  it("TC-28 until its popover is closed", async () => {
    await refusedApply();
    fireEvent.click(GLOBAL.chip());
    fireEvent.click(GLOBAL.chip());
    await advance(10);

    expect(toldInPopover()).toBeNull();
    expect(nameOf(GLOBAL)).toBe("Global dispatch limit 3");
  });

  it("TC-28 one that arrives with the popover closed waits for its next opening", async () => {
    const server = serve();
    show();
    await settlePage();
    const held = server.hold("saveConfig");
    await apply(GLOBAL, "5");
    fireEvent.click(GLOBAL.chip());
    await advance(10);
    expect(screen.queryByRole("dialog")).toBeNull();

    held.fail("write refused");
    await advance(10);
    const chip = GLOBAL.chip();
    expect(nameOf(GLOBAL)).toBe("Global dispatch limit 3, save failed");
    expect(chip.querySelector('[data-slot="attention"]')).not.toBeNull();
    act(() => chip.blur());
    act(() => chip.focus());
    expect(screen.getByRole("tooltip").textContent).toContain("Save failed: write refused");

    fireEvent.click(chip);
    expect(toldInPopover()).not.toBeNull();
  });

  it.each(
    [
      { what: "the global limit", target: GLOBAL, text: "5" },
      { what: "a column limit", target: ready, text: "3" },
    ].flatMap((t) => [
      { ...t, popoverIs: "open" },
      { ...t, popoverIs: "closed" },
    ]),
  )(
    "TC-28 is said by exactly one live region: $what, popover $popoverIs",
    async ({ target, text, popoverIs }) => {
      const server = serve({ config: k4() });
      show();
      await settlePage();
      const held = server.hold("saveConfig");
      await apply(target, text);
      if (popoverIs === "closed") {
        fireEvent.click(target.chip());
        await advance(10);
      }
      held.fail("write refused");
      await advance(10);

      expect(screen.queryByRole("dialog") !== null).toBe(popoverIs === "open");
      const regions = Array.from(
        document.querySelectorAll('[role="alert"], [role="status"], [aria-live]'),
      ).filter((region) => region.textContent?.includes("write refused"));
      expect(regions).toHaveLength(1);
    },
  );
});

describe("a browser offline and a page left", () => {
  beforeEach(() => vi.useFakeTimers());

  it("TC-29 a browser that believes itself offline still reads and writes", async () => {
    const server = serve();
    show();
    await settlePage();
    act(() => onlineManager.setOnline(false));
    const reads = api.getConfig.mock.calls.length;

    await apply(GLOBAL, "5");
    expect(api.getConfig).toHaveBeenCalledTimes(reads + 1);
    expect(api.saveConfig).toHaveBeenCalledTimes(1);
    expect(server.config).toEqual(withAgent(k1(), { max_concurrent: 5 }));
  });

  it("TC-29 writes confirmed before leaving reach the server and bring no config back", async () => {
    const server = serve({ config: k4() });
    const { client, unmount } = show();
    await settlePage();
    const first = server.hold("saveConfig");
    await apply(GLOBAL, "5");
    await apply(ready, "3");

    unmount();
    await advance(10);
    expect(client.getQueryState(["dispatcher-config"])).toBeUndefined();
    first.answer();
    await settlePage();

    expect(api.saveConfig).toHaveBeenCalledTimes(2);
    expect(server.config).toEqual(
      withAgent(k1(), { max_concurrent: 5, max_concurrent_by_state: { ready: 3, ghost: 1 } }),
    );
    expect(client.getQueryState(["dispatcher-config"])).toBeUndefined();
  });
});

describe("freshness", () => {
  beforeEach(() => vi.useFakeTimers());

  it("TC-30 shows a change of the limits and of the slots within 5 seconds", async () => {
    const server = serve({ config: k4(), state: "running", snapshot: s1() });
    show();
    await settlePage();
    expect(GLOBAL.chip().textContent).toBe("Limit 2/3");
    expect(ready.chip().textContent).toBe("1/2");

    server.config = withAgent(k4(), {
      max_concurrent: 6,
      max_concurrent_by_state: { ready: 5, ghost: 1 },
    });
    const snapshot = s1Using({ ready: 2 });
    snapshot.slots.global_used = 3;
    server.snapshot = snapshot;
    await advance(5000);

    expect(GLOBAL.chip().textContent).toBe("Limit 3/6");
    expect(ready.chip().textContent).toBe("2/5");
  });
});

describe("requests", () => {
  beforeEach(() => vi.useFakeTimers());

  it("TC-31 three column chips read the config no more often than the bar alone", async () => {
    async function readsInTenSeconds(columns: NativeState[], chips: number) {
      serve({ config: withColumnLimits({ blocked: 2, done: 1 }) });
      // From the mount on, so that a read a column asks for itself counts.
      const before = api.getConfig.mock.calls.length;
      show({ columns });
      await settlePage();
      expect(columnChips()).toHaveLength(chips);
      await advance(10_000);
      const reads = api.getConfig.mock.calls.length - before;
      cleanup();
      return reads;
    }

    const alone = await readsInTenSeconds([], 0);
    expect(alone).toBeGreaterThan(1);
    expect(await readsInTenSeconds(D1_STATES, 3)).toBe(alone);
  });

  it.each<[ManagerState, boolean]>([
    ["running", true],
    ["paused", true],
    ["idle", false],
    ["error", false],
  ])("TC-31 the snapshot in %s is read: %s", async (state, read) => {
    serve({ state, snapshot: s1() });
    show();
    await settlePage();
    await advance(10_000);
    expect(api.getState.mock.calls.length > 0).toBe(read);
  });

  it("TC-31 polls, the popover, «−», «+» and «No limit» write nothing", async () => {
    serve({ state: "running", snapshot: s1() });
    show();
    await settlePage();
    ensureOpen(GLOBAL);
    await advance(10_000);

    for (const target of [GLOBAL, ready]) {
      ensureOpen(target);
      if (target === ready) fireEvent.click(popover(ready).getByRole("checkbox"));
      for (const step of ["Increase", "Decrease"]) {
        fireEvent.click(
          popover(target).getByRole("button", { name: `${step} ${target.subject}` }),
        );
      }
      if (target === ready) fireEvent.click(popover(ready).getByRole("checkbox"));
      fireEvent.click(target.chip());
    }
    await advance(10);

    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.saveConfig).not.toHaveBeenCalled();
  });
});

describe("columns named like members of an object", () => {
  beforeEach(() => vi.useFakeTimers());

  const columns: NativeState[] = [
    { name: "constructor", eligible: true },
    { name: "__proto__", eligible: true },
  ];

  async function applyFirstLimit(name: string) {
    const server = serve({ config: k4(), state: "running", snapshot: s1Using({}) });
    show({ columns });
    await settlePage();
    const target = columnTarget(name);
    expect(target.chip().textContent).toBe("0 · no limit");

    await apply(target, "1");
    return { server, target };
  }
  const limitsOf = (cfg: DispatcherConfig) => cfg.agent!.max_concurrent_by_state!;

  it("TC-32 «constructor» has no limit until one is written under its name", async () => {
    const { target } = await applyFirstLimit("constructor");

    expect(sentConfig()).toEqual(withColumnLimits({ ready: 2, ghost: 1, constructor: 1 }));
    expect(Object.keys(limitsOf(sentConfig()))).toContain("constructor");
    expect(target.chip().textContent).toBe("0/1");
  });

  it("TC-32 «__proto__» is written as a key of its own and survives the polls", async () => {
    const { server, target } = await applyFirstLimit("__proto__");
    await advance(2000);
    await advance(10);
    await advance(2000);
    await advance(10);

    // An object literal would set the prototype instead of this key.
    const expected = JSON.parse('{"ready":2,"ghost":1,"__proto__":1}') as Record<string, number>;
    expect(limitsOf(sentConfig())).toEqual(expected);
    expect(Object.keys(limitsOf(sentConfig()))).toContain("__proto__");
    expect(Object.keys(limitsOf(server.config!))).toContain("__proto__");
    expect(target.chip().textContent).toBe("0/1");
    expect(columnTarget("constructor").chip().textContent).toBe("0 · no limit");
  });
});

describe("a header without a control", () => {
  const card: NativeIssue = {
    id: "native:aaaa",
    title: "Alpha",
    state: "ready",
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
  };

  it("TC-33 has no chip and no empty place, drags the column and opens its menu", () => {
    const noop = () => {};
    render(
      <Column
        name="ready"
        display="ready"
        terminal={false}
        eligible
        color="#888888"
        issues={[card]}
        selectedIds={new Set()}
        runningByIssue={new Map()}
        retryingByIssue={new Map()}
        skipByIssue={new Map()}
        onDrop={noop}
        onClickCard={noop}
        onDragStartCard={noop}
        onOpenCard={noop}
        onSelectColumn={noop}
        onLabelClick={noop}
        activeLabels={new Set()}
        onCancelRun={noop}
        onOpenRun={noop}
        onCreateCard={noop}
        onEditColumn={noop}
        onDeleteColumn={noop}
        onMoveColumn={noop}
        onReorderColumn={noop}
      />,
    );
    const header = document.querySelector<HTMLElement>("[data-column-header]")!;
    const named = (role: string) =>
      within(header)
        .getAllByRole(role)
        .map((el) => el.getAttribute("aria-label"));
    expect(named("button")).toEqual(["Manage ready column"]);
    expect(named("checkbox")).toEqual(["Select all in ready"]);
    // Nothing holds a place for a control: every element of the header has
    // something in it, or is a mark hidden from assistive technology.
    const empty = Array.from(header.querySelectorAll("span, div")).filter(
      (el) => el.childNodes.length === 0 && el.getAttribute("aria-hidden") !== "true",
    );
    expect(empty).toEqual([]);

    const setData = vi.fn();
    fireEvent.dragStart(header, { dataTransfer: { setData, effectAllowed: "" } });
    expect(setData).toHaveBeenCalledWith(DRAG_MIME_STATE, "ready");

    fireEvent.click(screen.getByRole("button", { name: "Manage ready column" }));
    expect(
      within(screen.getByRole("dialog"))
        .getAllByRole("button")
        .map((item) => item.textContent),
    ).toEqual(["New issue here…", "Edit column…", "Move left", "Move right", "Delete column…"]);
  });
});
