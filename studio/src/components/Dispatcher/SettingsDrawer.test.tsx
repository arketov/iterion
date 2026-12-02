// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

import type { DispatcherConfig } from "@/api/dispatcher";
import type { NativeBoard, NativeState } from "@/api/native";

import SettingsDrawer from "./SettingsDrawer";

const api = vi.hoisted(() => ({
  getConfig: vi.fn(),
  saveConfig: vi.fn(),
  applyDefaults: vi.fn(),
}));
// The board client: the form uses `getBoard` and nothing else from it. The
// factory returns only that call, so reaching for any other export fails the
// test — an accidental second request does not pass quietly.
const nativeApi = vi.hoisted(() => ({
  getBoard: vi.fn(),
}));

vi.mock("@/api/dispatcher", () => api);
vi.mock("@/api/native", () => nativeApi);
// The drawer chrome is not under test: render its body and footer inline.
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
// The bot picker's data source: an empty, already-loaded catalogue.
vi.mock("@/store/bots", () => ({
  useAllBots: () => [],
  useBotsStore: (select: (s: { bots: unknown[]; fetch: () => void }) => unknown) =>
    select({ bots: [], fetch: () => {} }),
}));

// A key the form has no type for: a newer server may send it, and saving the
// form must hand it back unchanged. Spread in, so the typed literal below does
// not reject it.
const UNKNOWN_AGENT_KEY = { future_knob: "keep-me" };

// A saved config that carries every field the form has no — or only a recently
// added — control for. Saving the form must hand all of them back unchanged.
// This is fixture CFG-1 of the test plan.
const saved: DispatcherConfig = {
  name: "iterion-default",
  workflow: "",
  require_assignee: true,
  bots: { paths: ["/proj/bots", "/proj/examples"] },
  assignee_dispatch: { "feature-dev": { vars: { task: "{{issue.title}}" } } },
  ticket_router: { enabled: true, implement_bot: "feature-dev" },
  limits: { max_cost_per_day_usd: 5 },
  tracker: { kind: "gitlab", gitlab: { host: "https://gitlab.example", repo: "o/r", token: "***" } },
  agent: {
    max_concurrent: 2,
    max_attempts: -1,
    running_state: "none",
    merged_state: "merged",
    ...UNKNOWN_AGENT_KEY,
    max_concurrent_by_state: { ghost: 3, review: 0 },
  },
  polling: { interval_ms: 30000 },
};

// ── Fixtures of the test plan ────────────────────────────────────────────
// A config is the answer of the config load; a test takes a copy (`copyOf`).

/** CFG-0: the base config the others are written as "CFG-0 + …". */
export const CFG_0: DispatcherConfig = {
  workflow: "",
  require_assignee: true,
  tracker: { kind: "native" },
  agent: { max_concurrent: 2 },
};
/** CFG-1: the config the existing test calls `saved`. */
export const CFG_1: DispatcherConfig = saved;
/** CFG-2: CFG-1 on the native tracker (no gitlab block, no token). */
export const CFG_2: DispatcherConfig = { ...saved, tracker: { kind: "native" } };
/** CFG-3: CFG-1 with `max_attempts: 0` and `completed_state: ""`. */
export const CFG_3: DispatcherConfig = {
  ...saved,
  agent: { ...saved.agent, max_attempts: 0, completed_state: "" },
};
/** CFG-4: CFG-3 on the native tracker. */
export const CFG_4: DispatcherConfig = { ...CFG_3, tracker: { kind: "native" } };

export function copyOf<T>(fixture: T): T {
  return structuredClone(fixture);
}

const states = (...rows: Array<[string, Partial<NativeState>?]>): NativeState[] =>
  rows.map(([name, flags]) => ({ name, ...flags }));
const boardOf = (list: NativeState[]): NativeBoard => ({ states: list, updated_at: "" });

/** BRD-3: `ready` (eligible), `review`, `done`. */
export const BRD_3: NativeBoard = boardOf(states(["ready", { eligible: true }], ["review"], ["done"]));
/** BRD-A: ready and in_progress eligible; review, testing not; wrapup eligible and terminal; done terminal. */
export const BRD_A: NativeBoard = boardOf(
  states(
    ["ready", { eligible: true }],
    ["in_progress", { eligible: true }],
    ["review"],
    ["testing"],
    ["wrapup", { eligible: true, terminal: true }],
    ["done", { terminal: true }],
  ),
);
/** BRD-B: BRD-A where `review` is eligible too. */
export const BRD_B: NativeBoard = boardOf(
  BRD_A.states.map((s) => (s.name === "review" ? { ...s, eligible: true } : s)),
);

// ── Board client modes (a test picks one) ────────────────────────────────

/** Answer: the call returns the board at once. */
export function boardAnswers(board: NativeBoard = BRD_3): void {
  nativeApi.getBoard.mockResolvedValue(copyOf(board));
}
/** Never settles: the promise is never resolved. */
export function boardNeverSettles(): void {
  nativeApi.getBoard.mockReturnValue(new Promise(() => {}));
}
/** Refusal: the promise rejects with "board not available". */
export function boardRefuses(): void {
  nativeApi.getBoard.mockRejectedValue(new Error("board not available"));
}
/** Controlled: the test settles every answer itself, in the order it wants. */
export function boardControlled(): {
  resolve: (call: number, board?: NativeBoard) => void;
  reject: (call: number) => void;
} {
  const pending: Array<{
    resolve: (b: NativeBoard) => void;
    reject: (e: Error) => void;
  }> = [];
  nativeApi.getBoard.mockImplementation(
    () => new Promise<NativeBoard>((resolve, reject) => pending.push({ resolve, reject })),
  );
  return {
    resolve: (call, board = BRD_3) => pending[call]!.resolve(copyOf(board)),
    reject: (call) => pending[call]!.reject(new Error("board not available")),
  };
}

beforeEach(() => {
  api.getConfig.mockReset();
  api.saveConfig.mockReset();
  api.applyDefaults.mockReset();
  api.saveConfig.mockResolvedValue(saved);
  nativeApi.getBoard.mockReset();
  boardAnswers(BRD_3);
});
afterEach(cleanup);

// ── Assertion helpers ────────────────────────────────────────────────────

/** The config handed to Save: the first call by default, else the N-th (1-based). */
export function sentConfig(n = 1): DispatcherConfig {
  return api.saveConfig.mock.calls[n - 1]![0] as DispatcherConfig;
}

/** "The key is absent" means: the object has no OWN property of that name. */
export function hasKey(obj: object | undefined, key: string): boolean {
  return obj !== undefined && Object.prototype.hasOwnProperty.call(obj, key);
}

/**
 * The two conditions the server checks in this part of the config:
 * `agent.max_concurrent` absent or >= 0, and every value of
 * `agent.max_concurrent_by_state` a whole number >= 0. They stand in for the
 * server's 400.
 */
export function expectServerAccepts(cfg: DispatcherConfig): void {
  const max = cfg.agent?.max_concurrent;
  if (max !== undefined) expect(max).toBeGreaterThanOrEqual(0);
  for (const v of Object.values(cfg.agent?.max_concurrent_by_state ?? {})) {
    expect(Number.isInteger(v)).toBe(true);
    expect(v).toBeGreaterThanOrEqual(0);
  }
}

/** The values of the suggestion list tied to a field by its `list` attribute. */
export function suggestionsOf(field: HTMLElement): string[] {
  const id = field.getAttribute("list");
  if (!id) return [];
  const list = document.getElementById(id);
  if (!list) throw new Error(`list="${id}" points at no element`);
  return Array.from(list.querySelectorAll("option")).map((o) => o.getAttribute("value") ?? "");
}

/**
 * The texts of the elements the field's `aria-describedby` points at, in the
 * order given. Every id must lead to an existing element with text.
 */
export function descriptionOf(field: HTMLElement): string[] {
  const ids = (field.getAttribute("aria-describedby") ?? "").split(/\s+/).filter(Boolean);
  return ids.map((id) => {
    const el = document.getElementById(id);
    if (!el) throw new Error(`aria-describedby id "${id}" points at no element`);
    const text = el.textContent ?? "";
    if (text.trim() === "") throw new Error(`aria-describedby id "${id}" points at an element with no text`);
    return text;
  });
}

/** An object whose OWN key is `__proto__` (an object literal would set the prototype instead). */
export function withOwnProtoKey<V>(value: V, others: Record<string, V> = {}): Record<string, V> {
  return Object.fromEntries([...Object.entries(others), ["__proto__", value]]);
}

async function openAndSave(): Promise<DispatcherConfig> {
  render(<SettingsDrawer open onClose={() => {}} onSaved={() => {}} />);
  await screen.findByText("Routing");
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(api.saveConfig).toHaveBeenCalledTimes(1));
  return api.saveConfig.mock.calls[0]![0] as DispatcherConfig;
}

describe("SettingsDrawer saves what it shows and what it does not show", () => {
  it("TC-39 keeps require_assignee, bots.paths, assignee_dispatch and the fields without a control", async () => {
    await openForm(CFG_1);
    // `running_state: "none"` is shown, not changed: the box is on and the text field is inactive.
    const none = screen.getByRole("checkbox", { name: "none (disabled) for running state" }) as HTMLInputElement;
    expect(none.checked).toBe(true);
    expect((screen.getByLabelText("Running state") as HTMLInputElement).disabled).toBe(true);

    // Nothing was edited: the first Save hands CFG-1 back strictly (an undefined value would not pass).
    const first = await save();
    expect(first).toStrictEqual(CFG_1);
    expect(first.agent!.max_concurrent_by_state).toStrictEqual({ ghost: 3, review: 0 });
    expect(first.agent!.max_attempts).toBe(-1);
    expect(first.agent!.running_state).toBe("none");
    expect(first.agent!.merged_state).toBe("merged");
    expect(first.agent).toHaveProperty("future_knob", "keep-me");
    expect(first.tracker.gitlab!.token).toBe("***");

    // A second Save in the same opening sends the same config.
    const second = await save();
    expect(second).toStrictEqual(CFG_1);
  });

  it("shows require_assignee as a checkbox and saves the toggle", async () => {
    api.getConfig.mockResolvedValue(structuredClone(saved));
    render(<SettingsDrawer open onClose={() => {}} onSaved={() => {}} />);
    const box = (await screen.findByRole("checkbox", {
      name: /only run cards assigned to a project bot/i,
    })) as HTMLInputElement;
    expect(box.checked).toBe(true);
    fireEvent.click(box);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.saveConfig).toHaveBeenCalledTimes(1));
    expect((api.saveConfig.mock.calls[0]![0] as DispatcherConfig).require_assignee).toBe(false);
  });

  it("lists the bot folders and drops an emptied row on save", async () => {
    api.getConfig.mockResolvedValue(structuredClone(saved));
    render(<SettingsDrawer open onClose={() => {}} onSaved={() => {}} />);
    const first = (await screen.findByLabelText("Bot folder 1")) as HTMLInputElement;
    expect(first.value).toBe("/proj/bots");
    expect((screen.getByLabelText("Bot folder 2") as HTMLInputElement).value).toBe("/proj/examples");
    fireEvent.change(first, { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.saveConfig).toHaveBeenCalledTimes(1));
    expect((api.saveConfig.mock.calls[0]![0] as DispatcherConfig).bots?.paths).toEqual(["/proj/examples"]);
  });

  it("shows the per-bot vars row", async () => {
    api.getConfig.mockResolvedValue(structuredClone(saved));
    render(<SettingsDrawer open onClose={() => {}} onSaved={() => {}} />);
    const name = (await screen.findByLabelText("Bot name for vars row 1")) as HTMLInputElement;
    expect(name.value).toBe("feature-dev");
  });

  it("warns when a dispatch var name is a template, and still saves it", async () => {
    const swapped: DispatcherConfig = {
      ...structuredClone(saved),
      dispatch: { vars: { "{{issue.title}}": "" } },
    };
    api.getConfig.mockResolvedValue(structuredClone(swapped));
    render(<SettingsDrawer open onClose={() => {}} onSaved={() => {}} />);
    const name = (await screen.findByLabelText("Dispatch variable name")) as HTMLInputElement;
    expect(name.value).toBe("{{issue.title}}");
    expect(screen.getByRole("alert").textContent).toMatch(/looks like a template/i);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.saveConfig).toHaveBeenCalledTimes(1));
    expect((api.saveConfig.mock.calls[0]![0] as DispatcherConfig).dispatch?.vars).toEqual({
      "{{issue.title}}": "",
    });
  });

  it("does not warn about a valid dispatch var name", async () => {
    api.getConfig.mockResolvedValue({
      ...structuredClone(saved),
      dispatch: { vars: { task: "{{issue.title}}" } },
    });
    render(<SettingsDrawer open onClose={() => {}} onSaved={() => {}} />);
    await screen.findByLabelText("Dispatch variable name");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("shows a saved gitlab tracker with its kind selected and its fields, and saves edits into tracker.gitlab", async () => {
    api.getConfig.mockResolvedValue(structuredClone(saved));
    render(<SettingsDrawer open onClose={() => {}} onSaved={() => {}} />);
    const kind = (await screen.findByDisplayValue("gitlab")) as HTMLSelectElement;
    expect(kind.value).toBe("gitlab");
    const host = screen.getByDisplayValue("https://gitlab.example");
    expect((screen.getByDisplayValue("o/r") as HTMLInputElement).value).toBe("o/r");
    fireEvent.change(host, { target: { value: "https://gitlab.internal" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.saveConfig).toHaveBeenCalledTimes(1));
    const tracker = (api.saveConfig.mock.calls[0]![0] as DispatcherConfig).tracker;
    expect(tracker.kind).toBe("gitlab");
    expect(tracker.gitlab).toEqual({ host: "https://gitlab.internal", repo: "o/r", token: "***" });
  });

  it("starts a new dispatcher with require_assignee on", async () => {
    api.getConfig.mockResolvedValue(null);
    const sent = await openAndSave();
    expect(sent.require_assignee).toBe(true);
    expect(sent.workflow).toBe("");
  });
});

describe("stall detection hint", () => {
  it("TC-48 extended stall timeout hint is the field's description, not part of its name", async () => {
    api.getConfig.mockResolvedValue(copyOf(CFG_0));
    render(<SettingsDrawer open onClose={() => {}} onSaved={() => {}} />);
    // A string name is matched whole: the hint is not in the accessible name.
    const field = await screen.findByRole("spinbutton", { name: "Timeout (ms)" });
    const description = descriptionOf(field).join(" ");
    // The two original sentences stay word for word.
    expect(description).toContain(
      "If a run is silent for this long, the dispatcher cancels and retries it.",
    );
    expect(description).toContain(
      "0 (or any negative value) disables stall detection; the default is 600 000 ms.",
    );
    // The two added facts.
    expect(description).toContain("heartbeat");
    expect(description).toContain("max attempts");
    expect(description).toContain("disables stall detection");
    // This hint carries no apply phrase.
    expect(description).not.toContain("Applies on save, no restart needed");
  });
});

// ── Per-column limits table (group 1 of the plan) ────────────────────────

const LIMITS_GROUP = "Per-column limits";
const LIMIT_ERROR = "row not saved: the limit must be a whole number, 0 or more";
const NAME_REQUIRED = "row not saved: enter a column name";
const ZERO_NOTE = "0 — dispatcher never takes cards from this column";
const DUPLICATE = "duplicate column";
const APPLY_PHRASE = "Applies on save, no restart needed";

/** CFG-0 plus a saved max_concurrent_by_state. */
const withLimits = (limits: Record<string, number>): DispatcherConfig => ({
  ...copyOf(CFG_0),
  agent: { ...CFG_0.agent, max_concurrent_by_state: limits },
});

/** Show the panel with the config the server "returned" (null: no config yet) and wait for the form. */
async function openForm(cfg: DispatcherConfig | null): Promise<HTMLElement> {
  api.getConfig.mockResolvedValue(cfg === null ? null : copyOf(cfg));
  render(<SettingsDrawer open onClose={() => {}} onSaved={() => {}} />);
  return screen.findByRole("group", { name: LIMITS_GROUP });
}

/** Save, wait for the call to settle and return the config it carried (one open, many Saves allowed). */
async function save(): Promise<DispatcherConfig> {
  const before = api.saveConfig.mock.calls.length;
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(api.saveConfig).toHaveBeenCalledTimes(before + 1));
  await waitFor(() =>
    expect(screen.getByRole("button", { name: "Save" }).hasAttribute("disabled")).toBe(false),
  );
  return sentConfig(before + 1);
}

const rowCount = () => screen.queryAllByLabelText(/^Column name for row \d+$/).length;
const nameField = (row: number) => screen.getByLabelText(`Column name for row ${row}`) as HTMLInputElement;
const limitField = (row: number) => screen.getByLabelText(`Limit for row ${row}`) as HTMLInputElement;

/**
 * Start over inside one test: drop what is rendered and forget the calls made so
 * far, so a case that covers several values opens a fresh form for each.
 */
function freshForm() {
  cleanup();
  api.saveConfig.mockClear();
  nativeApi.getBoard.mockClear();
}

/** One change event of a field with the given value (not typed character by character). */
const enter = (field: HTMLElement, value: string) => fireEvent.change(field, { target: { value } });

/** Add a row and fill it. An empty text is left untouched, like a field the operator skipped. */
function addRow(name: string, limit: string) {
  fireEvent.click(screen.getByRole("button", { name: "Add column limit" }));
  const n = rowCount();
  if (name !== "") enter(nameField(n), name);
  if (limit !== "") enter(limitField(n), limit);
}

const byKey = (o: Record<string, number>) =>
  Object.entries(o).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));

/**
 * The key of the table in a sent config: absent means the agent object has no
 * such own property; present is compared entry by entry (an own `__proto__` key counts).
 * The server conditions are applied to the config too.
 */
function expectLimits(sent: DispatcherConfig, want: Record<string, number> | undefined) {
  if (want === undefined) {
    expect(hasKey(sent.agent, "max_concurrent_by_state")).toBe(false);
  } else {
    expect(hasKey(sent.agent, "max_concurrent_by_state")).toBe(true);
    expect(byKey(sent.agent!.max_concurrent_by_state!)).toEqual(byKey(want));
  }
  expectServerAccepts(sent);
}

describe("per-column limits table", () => {
  it("TC-01 reads the rows, edits a limit, adds a row, removes a row and saves what is left", async () => {
    await openForm(withLimits({ ready: 4, review: 1 }));
    expect(nameField(1).value).toBe("ready");
    expect(limitField(1).value).toBe("4");
    expect(nameField(2).value).toBe("review");
    expect(limitField(2).value).toBe("1");

    enter(limitField(1), "3");
    addRow("testing", "2");
    fireEvent.click(screen.getByRole("button", { name: "Remove review" }));
    const sent = await save();

    expectLimits(sent, { ready: 3, testing: 2 });
    expect(sent.agent!.max_concurrent).toBe(2);
  });

  it("TC-02 with every row removed the key is gone and the rest of agent stays", async () => {
    await openForm(withLimits({ ready: 4, review: 1 }));
    fireEvent.click(screen.getByRole("button", { name: "Remove ready" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove review" }));
    const sent = await save();

    expectLimits(sent, undefined);
    expect(sent.agent).toEqual({ max_concurrent: 2 });
    expect(screen.queryByText("Column")).toBeNull();
    expect(screen.queryByText("Limit")).toBeNull();
    const group = screen.getByRole("group", { name: LIMITS_GROUP });
    expect(descriptionOf(group).join(" ")).toContain("A limit of 0 closes the column.");
    expect(screen.getByRole("button", { name: "Add column limit" })).toBeTruthy();
  });

  it("TC-03 the table stands in the section between Max concurrent dispatches and Max retry backoff", async () => {
    const group = await openForm(CFG_0);
    const max = screen.getByRole("spinbutton", { name: "Max concurrent dispatches" });
    const backoff = screen.getByRole("spinbutton", { name: /^Max retry backoff \(ms\)/ });
    const stall = screen.getByText("Stall detection");
    const follows = (a: Node, b: Node) =>
      Boolean(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
    const section = group.closest("section");
    expect(section).not.toBeNull();
    expect(max.closest("section")).toBe(section);
    expect(backoff.closest("section")).toBe(section);
    expect(section!.querySelector("h3")!.textContent).toBe("Concurrency & retry");
    expect(follows(max, group)).toBe(true);
    expect(follows(group, backoff)).toBe(true);
    // The "Stall detection" section comes after the whole of this one.
    expect(follows(backoff, stall)).toBe(true);
    expect(stall.closest("section")).not.toBe(section);
  });

  it("TC-04 a limit of 0 is saved as 0 and explained", async () => {
    await openForm(CFG_0);
    addRow("a", "0");
    expect(screen.getByText(ZERO_NOTE)).toBeTruthy();
    expect(screen.queryByText(LIMIT_ERROR)).toBeNull();
    const sent = await save();
    expectLimits(sent, { a: 0 });
    expect(sent.agent!.max_concurrent_by_state!.a).toBe(0);
  });

  it("TC-05 limits that are negative, fractional or empty are flagged and not sent", async () => {
    await openForm(CFG_0);
    addRow("a", "-1");
    addRow("a", "1.5");
    addRow("a", "");
    addRow("b", ""); // a row with only a name typed
    expect(screen.getAllByText(LIMIT_ERROR)).toHaveLength(4);
    for (const n of [1, 2, 3, 4]) {
      expect(limitField(n).getAttribute("aria-invalid")).toBe("true");
      expect(descriptionOf(limitField(n))).toEqual([LIMIT_ERROR]);
    }
    const sent = await save();
    expectLimits(sent, undefined);
  });

  const LIMIT_CASES: Array<{ entry: string; want: number | null; why: string }> = [
    { entry: "0", want: 0, why: "0 is the zero limit" },
    { entry: "5", want: 5, why: "5" },
    { entry: "007", want: 7, why: "leading zeros are dropped" },
    { entry: "9007199254740991", want: 9007199254740991, why: "the largest allowed" },
    { entry: "9007199254740992", want: null, why: "above the largest allowed" },
    { entry: "99999999999999999999", want: null, why: "far above the largest allowed" },
    { entry: "", want: null, why: "empty" },
    { entry: "   ", want: null, why: "spaces only" },
    { entry: " 5 ", want: null, why: "spaces around a number" },
    { entry: "-1", want: null, why: "minus sign" },
    { entry: "-0", want: null, why: "minus zero" },
    { entry: "+5", want: null, why: "plus sign" },
    { entry: "1.5", want: null, why: "fraction" },
    { entry: "1.0", want: null, why: "a number written with a point" },
    { entry: "1e2", want: null, why: "exponent" },
    { entry: "0x10", want: null, why: "not decimal digits" },
  ];
  it.each(LIMIT_CASES)("TC-06 limit entry: $why", async ({ entry, want }) => {
    await openForm(CFG_0);
    addRow("a", entry);
    const sent = await save();
    if (want === null) {
      expectLimits(sent, undefined);
      expect(screen.getByText(LIMIT_ERROR)).toBeTruthy();
    } else {
      expectLimits(sent, { a: want });
      expect(sent.agent!.max_concurrent_by_state!.a).toBe(want);
      expect(screen.queryByText(LIMIT_ERROR)).toBeNull();
    }
  });

  it("TC-08 a repeated name is flagged on both rows and the last row wins; an errored row takes no part", async () => {
    await openForm(CFG_0);
    addRow("ready", "3");
    addRow("ready", "5");
    expect(screen.getAllByText(DUPLICATE)).toHaveLength(2);
    expect(descriptionOf(nameField(1))).toEqual([DUPLICATE]);
    expectLimits(await save(), { ready: 5 });

    enter(limitField(1), "");
    expect(screen.queryByText(DUPLICATE)).toBeNull();
    expect(screen.getByText(LIMIT_ERROR)).toBeTruthy();
    expectLimits(await save(), { ready: 5 });
  });

  const NAME_CASES: Array<{
    row: string;
    names: string[];
    limits?: string[];
    want: Record<string, number> | undefined;
    unnamed?: number;
  }> = [
    { row: "ready", names: ["ready"], want: { ready: 1 } },
    { row: "ready with spaces around", names: ["  ready  "], want: { ready: 1 } },
    { row: "Ready and a separate ready", names: ["Ready", "ready"], want: { Ready: 1, ready: 1 } },
    { row: "a b", names: ["a b"], want: { "a b": 1 } },
    { row: "none is an ordinary name", names: ["none"], want: { none: 1 } },
    { row: "__proto__ is an ordinary name", names: ["__proto__"], want: withOwnProtoKey(1) },
    { row: "10 and 007", names: ["10", "007"], want: { "10": 1, "007": 1 } },
    { row: "empty or spaces", names: ["", "   "], want: undefined, unnamed: 2 },
    { row: "ready in two rows", names: ["ready", "ready"], limits: ["1", "2"], want: { ready: 2 } },
  ];
  it.each(NAME_CASES)("TC-12 column name: $row", async ({ names, limits, want, unnamed }) => {
    await openForm(CFG_0);
    names.forEach((name, i) => addRow(name, limits?.[i] ?? "1"));
    const sent = await save();
    expectLimits(sent, want);
    expect(screen.queryAllByText(NAME_REQUIRED)).toHaveLength(unnamed ?? 0);
    if (want && Object.prototype.hasOwnProperty.call(want, "__proto__")) {
      expect(Object.keys(sent.agent!.max_concurrent_by_state!)).toContain("__proto__");
    }
  });

  type Op = ["add", string, string] | ["limit", number, string] | ["remove", string];
  const ROW_CASES: Array<{
    rows: string;
    initial?: Record<string, number>;
    ops: Op[];
    want: Record<string, number> | undefined;
    duplicates?: number;
    errors?: number;
    unnamed?: number;
  }> = [
    {
      rows: "ready 4 and review 1, ready set to 3, testing 2 added, review removed",
      initial: { ready: 4, review: 1 },
      ops: [
        ["limit", 1, "3"],
        ["add", "testing", "2"],
        ["remove", "review"],
      ],
      want: { ready: 3, testing: 2 },
    },
    {
      rows: "all rows removed",
      initial: { ready: 4, review: 1 },
      ops: [
        ["remove", "ready"],
        ["remove", "review"],
      ],
      want: undefined,
    },
    {
      rows: "ready 3 and ready 5",
      ops: [
        ["add", "ready", "3"],
        ["add", "ready", "5"],
      ],
      want: { ready: 5 },
      duplicates: 2,
    },
    {
      rows: "ready 3 then ready with an empty limit",
      ops: [
        ["add", "ready", "3"],
        ["add", "ready", ""],
      ],
      want: { ready: 3 },
      errors: 1,
    },
    {
      rows: "ready with limit -1, the only row",
      ops: [["add", "ready", "-1"]],
      want: undefined,
      errors: 1,
    },
    {
      rows: "ready with spaces around 2, then ready 7",
      ops: [
        ["add", "  ready ", "2"],
        ["add", "ready", "7"],
      ],
      want: { ready: 7 },
      duplicates: 2,
    },
    { rows: "no name, limit 3", ops: [["add", "", "3"]], want: undefined, unnamed: 1 },
    { rows: "a 0", ops: [["add", "a", "0"]], want: { a: 0 } },
    { rows: "nope 2, a column that is not in any list", ops: [["add", "nope", "2"]], want: { nope: 2 } },
    {
      rows: "Ready 1 and ready 2",
      ops: [
        ["add", "Ready", "1"],
        ["add", "ready", "2"],
      ],
      want: { Ready: 1, ready: 2 },
    },
  ];
  it.each(ROW_CASES)(
    "TC-13 rows together: $rows",
    async ({ initial, ops, want, duplicates, errors, unnamed }) => {
      await openForm(initial ? withLimits(initial) : CFG_0);
      for (const op of ops) {
        if (op[0] === "add") addRow(op[1], op[2]);
        else if (op[0] === "limit") enter(limitField(op[1]), op[2]);
        else fireEvent.click(screen.getByRole("button", { name: `Remove ${op[1]}` }));
      }
      const sent = await save();
      expectLimits(sent, want);
      expect(screen.queryAllByText(DUPLICATE)).toHaveLength(duplicates ?? 0);
      expect(screen.queryAllByText(LIMIT_ERROR)).toHaveLength(errors ?? 0);
      expect(screen.queryAllByText(NAME_REQUIRED)).toHaveLength(unnamed ?? 0);
    },
  );

  it("TC-14 the table hint says how the limit is counted, and Max concurrent dispatches points at the table", async () => {
    const group = await openForm(CFG_0);
    expect(rowCount()).toBe(0); // the hint does not depend on there being rows
    const hint = descriptionOf(group).join(" ");
    for (const part of [
      "column the card is taken from",
      "Max concurrent dispatches",
      "cannot exceed",
      "no row",
      APPLY_PHRASE,
    ]) {
      expect(hint).toContain(part);
    }
    const max = screen.getByRole("spinbutton", { name: "Max concurrent dispatches" });
    expect(descriptionOf(max).join(" ")).toContain("per-column limits");
    expect(descriptionOf(max).join(" ")).not.toContain(APPLY_PHRASE);
    expect(max.getAttribute("min")).toBe("1");
  });

  it("TC-45 with no config, no agent, or an empty table, nothing is added that the operator did not set", async () => {
    // (1) No config yet: the starter holds none of the table's key.
    await openForm(null);
    expectLimits(await save(), undefined);
    cleanup();
    api.saveConfig.mockClear();

    // (2) A config without agent: Save leaves it out; a neighbour edit creates it with that key
    // only; the table edit adds the table's key and nothing else.
    const noAgent: DispatcherConfig = copyOf(CFG_0);
    delete noAgent.agent;
    await openForm(noAgent);
    const first = await save();
    expect(hasKey(first, "agent")).toBe(false);
    enter(screen.getByRole("spinbutton", { name: /^Max retry backoff \(ms\)/ }), "1500");
    const second = await save();
    expect(Object.keys(second.agent!)).toEqual(["max_retry_backoff_ms"]);
    addRow("a", "1");
    const third = await save();
    expect(Object.keys(third.agent!).sort()).toEqual(["max_concurrent_by_state", "max_retry_backoff_ms"]);
    expectLimits(third, { a: 1 });
    cleanup();
    api.saveConfig.mockClear();

    // (3) An empty saved object: no rows, and Save returns it as read.
    await openForm(withLimits({}));
    expect(rowCount()).toBe(0);
    const sent = await save();
    expect(hasKey(sent.agent, "max_concurrent_by_state")).toBe(true);
    expect(sent.agent!.max_concurrent_by_state).toEqual({});
  });
});

// ── Column-name source and the board (group 2 of the plan, labels of FT-4) ──

const OFF_BOARD = "not on the board";
const OFF_MAPPING = "not in state_mapping";

type TrackerOf = DispatcherConfig["tracker"];

/** A `state_mapping` object with the given keys. */
const mappingOf = (keys: string[]) =>
  Object.fromEntries(keys.map((k) => [k, { labels_include: [k] }]));

/** A tracker of the given kind; for an external kind its block carries the `state_mapping` keys. */
function trackerOf(kind: string, keys?: string[]): TrackerOf {
  const external = kind === "github" || kind === "forgejo" || kind === "gitlab";
  const block = {
    host: "https://tracker.example",
    repo: "o/r",
    ...(keys ? { state_mapping: mappingOf(keys) } : {}),
  };
  return (external ? { kind, [kind]: block } : { kind }) as unknown as TrackerOf;
}

/** CFG-0 on the given tracker, with the given saved column limits. */
const cfgOn = (tracker: TrackerOf, limits?: Record<string, number>): DispatcherConfig => ({
  ...copyOf(CFG_0),
  tracker,
  agent: { ...CFG_0.agent, ...(limits ? { max_concurrent_by_state: limits } : {}) },
});

const boardCalls = () => nativeApi.getBoard.mock.calls.length;
const waitForBoardCalls = (n: number) => waitFor(() => expect(boardCalls()).toBe(n));
/** Wait until the suggestion list of the first name field holds exactly these names. */
const waitForSuggestions = (names: string[]) =>
  waitFor(() => expect(suggestionsOf(nameField(1))).toEqual(names));
const noBanner = () => {
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.queryByText("loading…")).toBeNull();
};
/** The tracker kind select: the one `<select>` that offers "native", whatever kind it shows now. */
const kindSelect = () =>
  screen
    .getAllByRole("combobox")
    .find(
      (el): el is HTMLSelectElement =>
        el instanceof HTMLSelectElement && Array.from(el.options).some((o) => o.value === "native"),
    )!;
const switchKind = (kind: string) => fireEvent.change(kindSelect(), { target: { value: kind } });

describe("column-name source: the board for native, state_mapping for the other trackers", () => {
  it("TC-09 a name that is not on the board gets the label and is still saved", async () => {
    await openForm(CFG_0);
    addRow("nope", "2");
    expect(await screen.findByText(OFF_BOARD)).toBeTruthy();
    expect(descriptionOf(nameField(1))).toEqual([OFF_BOARD]);
    expect(nameField(1).getAttribute("aria-invalid")).toBeNull();
    const sent = await save();
    expectLimits(sent, { nope: 2 });
  });

  it.each([
    { mode: "refused", arrange: boardRefuses },
    { mode: "never answers", arrange: boardNeverSettles },
  ])("TC-10 with no suggestion list ($mode) there is no label, and the row is saved", async ({ arrange }) => {
    arrange();
    await openForm(CFG_0);
    await waitForBoardCalls(1);
    addRow("nope", "2");
    const sent = await save();
    expect(screen.queryByText(OFF_BOARD)).toBeNull();
    expect(screen.queryByText(OFF_MAPPING)).toBeNull();
    expectLimits(sent, { nope: 2 });
  });

  // Rows of the table "Метки строки лимита" of spec/column-source.md; the row
  // number is in the title. Rows 5, 10, 11 and 12 are the special ones below.
  const GH_MAP = ["todo", "doing"];
  const BOARD_NAMES = ["ready", "review", "done"];
  const LABEL_CASES: Array<{
    row: number;
    cfg: () => DispatcherConfig;
    expected: string | null;
    wait: string[];
  }> = [
    { row: 1, cfg: () => cfgOn(trackerOf("native"), { ready: 1 }), expected: null, wait: BOARD_NAMES },
    { row: 2, cfg: () => cfgOn(trackerOf("native"), { nope: 1 }), expected: OFF_BOARD, wait: BOARD_NAMES },
    { row: 3, cfg: () => cfgOn(trackerOf("native"), { Ready: 1 }), expected: OFF_BOARD, wait: BOARD_NAMES },
    { row: 4, cfg: () => cfgOn(trackerOf("native"), { " ready ": 1 }), expected: null, wait: BOARD_NAMES },
    { row: 6, cfg: () => cfgOn(trackerOf("github", GH_MAP), { todo: 1 }), expected: null, wait: GH_MAP },
    { row: 7, cfg: () => cfgOn(trackerOf("github", GH_MAP), { nope: 1 }), expected: OFF_MAPPING, wait: GH_MAP },
    { row: 8, cfg: () => cfgOn(trackerOf("github", []), { nope: 1 }), expected: null, wait: [] },
    { row: 9, cfg: () => cfgOn(trackerOf(""), { nope: 1 }), expected: null, wait: [] },
  ];
  it.each(LABEL_CASES)("TC-11 label of row $row of the table", async ({ cfg, expected, wait }) => {
    await openForm(cfg());
    await waitForSuggestions(wait);
    if (expected === null) {
      expect(screen.queryByText(OFF_BOARD)).toBeNull();
      expect(screen.queryByText(OFF_MAPPING)).toBeNull();
    } else {
      expect(screen.getAllByText(expected)).toHaveLength(1);
      expect(screen.queryByText(expected === OFF_BOARD ? OFF_MAPPING : OFF_BOARD)).toBeNull();
    }
  });

  it("TC-11 label of row 10 of the table: an empty name has no label", async () => {
    await openForm(CFG_0);
    addRow("", "1");
    await waitForSuggestions(BOARD_NAMES);
    expect(screen.getByText(NAME_REQUIRED)).toBeTruthy();
    expect(screen.queryByText(OFF_BOARD)).toBeNull();
    expect(screen.queryByText(OFF_MAPPING)).toBeNull();
  });

  it("TC-11 label of row 5 of the table: no list, no label while the request never answers, or after it is refused", async () => {
    for (const arrange of [boardNeverSettles, boardRefuses]) {
      freshForm();
      arrange();
      await openForm(cfgOn(trackerOf("native"), { nope: 1 }));
      await waitForBoardCalls(1);
      expect(suggestionsOf(nameField(1))).toEqual([]);
      expect(screen.queryByText(OFF_BOARD)).toBeNull();
      expect(screen.queryByText(OFF_MAPPING)).toBeNull();
    }
  });

  it("TC-11 label of row 11 of the table: the kind switched to github with no state_mapping leaves no label", async () => {
    const tracker = { kind: "native", github: { repo: "o/r" } } as TrackerOf;
    await openForm(cfgOn(tracker, { ready: 1 }));
    await waitForSuggestions(BOARD_NAMES);
    switchKind("github");
    await waitForSuggestions([]);
    expect(screen.queryByText(OFF_BOARD)).toBeNull();
    expect(screen.queryByText(OFF_MAPPING)).toBeNull();
    expect(boardCalls()).toBe(1);
  });

  it("TC-11 label of row 12 of the table: the kind switched to github whose state_mapping lacks the name labels it", async () => {
    const tracker = {
      kind: "native",
      github: { repo: "o/r", state_mapping: mappingOf(["todo"]) },
    } as TrackerOf;
    await openForm(cfgOn(tracker, { ready: 1 }));
    await waitForSuggestions(BOARD_NAMES);
    expect(screen.queryByText(OFF_BOARD)).toBeNull();
    switchKind("github");
    await waitForSuggestions(["todo"]);
    expect(screen.getByText(OFF_MAPPING)).toBeTruthy();
    expect(screen.queryByText(OFF_BOARD)).toBeNull();
  });

  it("TC-15 on native the suggestions are the columns of the board, in its order, from one request", async () => {
    await openForm(withLimits({ ready: 1 }));
    await waitForSuggestions(BOARD_NAMES);
    expect(boardCalls()).toBe(1);
  });

  it.each(["github", "forgejo", "gitlab"] as const)(
    "TC-16 on %s the suggestions are the keys of that tracker's state_mapping and the board is not asked",
    async (kind) => {
      const tracker = trackerOf(kind, ["todo", "doing"]) as unknown as Record<string, unknown>;
      // Blocks of the other kinds stay in the config and are not read.
      for (const other of ["github", "forgejo", "gitlab"]) {
        if (other !== kind) tracker[other] = { host: "h", repo: "r", state_mapping: mappingOf(["other"]) };
      }
      await openForm(cfgOn(tracker as unknown as TrackerOf, { todo: 1 }));
      expect(suggestionsOf(nameField(1))).toEqual(["todo", "doing"]);
      expect(boardCalls()).toBe(0);
    },
  );

  it.each([
    { what: "empty", kind: "" },
    { what: "unknown", kind: "bogus" },
  ])("TC-17 a $what tracker kind has no suggestions, no board request, and rows are added and saved", async ({ kind }) => {
    await openForm(cfgOn(trackerOf(kind)));
    addRow("a", "1");
    expect(suggestionsOf(nameField(1))).toEqual([]);
    const sent = await save();
    expect(boardCalls()).toBe(0);
    expect(screen.queryByText(OFF_BOARD)).toBeNull();
    expect(screen.queryByText(OFF_MAPPING)).toBeNull();
    expectLimits(sent, { a: 1 });
  });

  it("TC-18 a refused board leaves the form open and saveable, with no suggestions and no banner", async () => {
    boardRefuses();
    await openForm(withLimits({ ready: 2 }));
    await waitForBoardCalls(1);
    enter(limitField(1), "3");
    const sent = await save();
    expect(suggestionsOf(nameField(1))).toEqual([]);
    noBanner();
    expectLimits(sent, { ready: 3 });
  });

  it("TC-19 a board that never answers does not hold the form or Save", async () => {
    boardNeverSettles();
    await openForm(withLimits({ ready: 2 }));
    await waitForBoardCalls(1);
    expect(screen.getByRole("button", { name: "Save" }).hasAttribute("disabled")).toBe(false);
    enter(limitField(1), "3");
    const sent = await save();
    expect(suggestionsOf(nameField(1))).toEqual([]);
    noBanner();
    expectLimits(sent, { ready: 3 });
  });

  it("TC-20 an answer that comes after the operator's edits keeps them and only adds suggestions and labels", async () => {
    const board = boardControlled();
    await openForm(withLimits({ ready: 2 }));
    await waitForBoardCalls(1);
    enter(limitField(1), "5");
    addRow("nope", "1");
    expect(screen.queryByText(OFF_BOARD)).toBeNull();
    await act(async () => board.resolve(0, BRD_3));
    expect(await screen.findByText(OFF_BOARD)).toBeTruthy();
    expect(suggestionsOf(nameField(1))).toEqual(BOARD_NAMES);
    expect(limitField(1).value).toBe("5");
    expect(nameField(2).value).toBe("nope");
    enter(limitField(2), "2");
    const sent = await save();
    expectLimits(sent, { ready: 5, nope: 2 });
  });

  it("TC-21 switching the kind before the answer discards the answer and a return to native asks again", async () => {
    const board = boardControlled();
    const tracker = {
      kind: "native",
      github: { repo: "o/r", state_mapping: mappingOf(["todo"]) },
    } as TrackerOf;
    await openForm(cfgOn(tracker, { ready: 1 }));
    await waitForBoardCalls(1);
    switchKind("github");
    await waitForSuggestions(["todo"]);
    await act(async () => board.resolve(0, BRD_3));
    expect(suggestionsOf(nameField(1))).toEqual(["todo"]);
    expect(screen.getByText(OFF_MAPPING)).toBeTruthy();
    expect(screen.queryByText(OFF_BOARD)).toBeNull();
    expect(boardCalls()).toBe(1);

    switchKind("native");
    await waitForBoardCalls(2);
    expect(suggestionsOf(nameField(1))).toEqual([]);
    await act(async () => board.resolve(1, BRD_3));
    await waitForSuggestions(BOARD_NAMES);
    expect(boardCalls()).toBe(2);
  });

  it("TC-22 closing the panel before the answer discards the answer and a re-opened panel asks again", async () => {
    const board = boardControlled();
    api.getConfig.mockResolvedValue(copyOf(withLimits({ ready: 1 })));
    const panel = (open: boolean) => <SettingsDrawer open={open} onClose={() => {}} onSaved={() => {}} />;
    const view = render(panel(true));
    await screen.findByRole("group", { name: LIMITS_GROUP });
    await waitForBoardCalls(1);

    view.rerender(panel(false));
    await act(async () => board.resolve(0, BRD_3));
    noBanner();
    expect(boardCalls()).toBe(1);

    view.rerender(panel(true));
    await waitForBoardCalls(2);
    expect(api.getConfig).toHaveBeenCalledTimes(2);
    expect(suggestionsOf(await screen.findByLabelText("Column name for row 1"))).toEqual([]);
    noBanner();
    await act(async () => board.resolve(1, BRD_3));
    await waitForSuggestions(BOARD_NAMES);
    expect(boardCalls()).toBe(2);
  });

  it("TC-44 hand-written table entries come back as read, the labels are shown, and a table edit drops only the bad entry", async () => {
    const handWritten = { " ready ": 2, ready: 7, bad: -1, ghost: 3, done: 0 };
    await openForm(withLimits(handWritten));
    await waitForSuggestions(BOARD_NAMES);

    expect(nameField(1).value).toBe(" ready ");
    expect(descriptionOf(limitField(3))).toEqual([LIMIT_ERROR]);
    expect(descriptionOf(nameField(4))).toEqual([OFF_BOARD]);
    expect(descriptionOf(limitField(5))).toEqual([ZERO_NOTE]);
    expect(nameField(5).getAttribute("aria-describedby")).toBeNull();

    // Table untouched: both Saves send the entries as read, the second with the edited neighbour.
    const first = await save();
    expect(first).toEqual(withLimits(handWritten));
    enter(screen.getByRole("spinbutton", { name: /^Max retry backoff \(ms\)/ }), "1500");
    const second = await save();
    expect(second).toEqual({
      ...withLimits(handWritten),
      agent: { ...withLimits(handWritten).agent, max_retry_backoff_ms: 1500 },
    });

    // Table edited: names merge after trimming, the bad entry is gone, the off-board and zero entries stay.
    addRow("a", "1");
    const third = await save();
    expectLimits(third, { ready: 7, ghost: 3, done: 0, a: 1 });
  });
});

// ── Max attempts (group 3 of the plan) ───────────────────────────────────

const attemptsField = () => screen.getByRole("spinbutton", { name: "Max attempts" }) as HTMLInputElement;
const noLimitBox = () => screen.getByRole("checkbox", { name: "No limit" }) as HTMLInputElement;

/** CFG-0 plus a saved max_attempts; the value is any JSON, as a hand-written config may hold. */
const withAttempts = (value: unknown): DispatcherConfig => ({
  ...copyOf(CFG_0),
  agent: { ...CFG_0.agent, max_attempts: value as number },
});

describe("max attempts", () => {
  it("TC-07 the min attributes: the table limit 0, Max attempts 1, Max concurrent dispatches 1", async () => {
    await openForm(withLimits({ ready: 1 }));
    const limit = limitField(1);
    const max = screen.getByRole("spinbutton", { name: "Max concurrent dispatches" }) as HTMLInputElement;
    expect(limit.type).toBe("number");
    expect(limit.getAttribute("min")).toBe("0");
    expect(max.getAttribute("min")).toBe("1");
    expect(attemptsField().type).toBe("number");
    expect(attemptsField().getAttribute("min")).toBe("1");
  });

  // The four rows of the table "Как читаются сохранённые значения" for the control
  // "Max attempts": one case per row, every value the row covers is read in turn.
  type AttemptsRead = { saved: unknown; text: string; noLimit: boolean };
  const empty = (saved: unknown): AttemptsRead => ({ saved, text: "", noLimit: false });
  const READ_CASES: Array<{ row: string; values: AttemptsRead[] }> = [
    { row: "no key or 0 is an empty field", values: [empty(undefined), empty(0)] },
    {
      row: "a negative number turns No limit on",
      values: [-1, -3].map((saved) => ({ saved, text: "", noLimit: true })),
    },
    {
      row: "a whole number from 1 up to the largest is shown as written",
      values: [1, 10, 9007199254740991].map((saved) => ({ saved, text: String(saved), noLimit: false })),
    },
    {
      row: "a fraction, a non-number or a value above the limit is an empty field",
      values: [empty(1.5), empty(9007199254740992), empty("five"), empty(null)],
    },
  ];
  it.each(READ_CASES)("TC-23 reads the saved value: $row", async ({ values }) => {
    for (const { saved: value, text, noLimit } of values) {
      freshForm();
      const cfg = value === undefined ? copyOf(CFG_0) : withAttempts(value);
      await openForm(cfg);
      expect(attemptsField().value, String(value)).toBe(text);
      expect(noLimitBox().checked, String(value)).toBe(noLimit);
      expect(attemptsField().disabled, String(value)).toBe(noLimit);
      // Untouched: Save hands the value back as read, a 0 stays 0 and a missing key stays missing.
      const sent = await save();
      expect(sent, String(value)).toEqual(cfg);
      expect(hasKey(sent.agent, "max_attempts"), String(value)).toBe(value !== undefined);
    }
  });

  it("TC-24 typing a number, switching No limit on and clearing the field give 5, -1 and no key", async () => {
    await openForm(CFG_0);
    enter(attemptsField(), "5");
    const first = await save();
    expect(first.agent!.max_attempts).toBe(5);
    expect(first.agent!.max_concurrent).toBe(2);

    fireEvent.click(noLimitBox());
    expect((await save()).agent!.max_attempts).toBe(-1);

    fireEvent.click(noLimitBox());
    enter(attemptsField(), "");
    const third = await save();
    expect(hasKey(third.agent, "max_attempts")).toBe(false);
    expect(third.agent).toEqual({ max_concurrent: 2 });
  });

  // The rows of the table "Max attempts" except the last three (TC-26): what is
  // typed with No limit off, and the key that follows. One case per row; a row
  // with a list of entries checks them in turn, each with its own Save.
  const noKey = (...entries: string[]) => entries.map((entry) => ({ entry, want: null }));
  const ENTRY_CASES: Array<{ row: string; entries: Array<{ entry: string; want: number | null }> }> = [
    { row: "5", entries: [{ entry: "5", want: 5 }] },
    { row: "10, the server default, is written explicitly", entries: [{ entry: "10", want: 10 }] },
    { row: "1", entries: [{ entry: "1", want: 1 }] },
    { row: "leading zeros are dropped", entries: [{ entry: "007", want: 7 }] },
    { row: "an emptied field has no key", entries: noKey("") },
    { row: "0 and 00 have no key", entries: noKey("0", "00") },
    { row: "a negative number is not No limit", entries: noKey("-3") },
    { row: "a fraction, a point, an exponent, a plus sign or spaces have no key", entries: noKey("1.5", "1.0", "1e1", "+2", " 4 ") },
    { row: "the largest whole number", entries: [{ entry: "9007199254740991", want: 9007199254740991 }] },
    { row: "one above the largest whole number has no key", entries: noKey("9007199254740992") },
  ];
  it.each(ENTRY_CASES)("TC-25 entry: $row", async ({ entries }) => {
    for (const { entry, want } of entries) {
      freshForm();
      await openForm(CFG_0);
      // A valid number first, so that a text the number field turns into an empty one is a real change.
      if (entry !== "5") enter(attemptsField(), "5");
      enter(attemptsField(), entry);
      const sent = await save();
      if (want === null) {
        expect(hasKey(sent.agent, "max_attempts"), JSON.stringify(entry)).toBe(false);
      } else {
        expect(sent.agent!.max_attempts, entry).toBe(want);
      }
      // No label, no error: only the hint describes the field.
      expect(attemptsField().getAttribute("aria-invalid")).toBeNull();
      expect(descriptionOf(attemptsField())).toHaveLength(1);
      expect(sent.agent!.max_concurrent).toBe(2);
    }
  });

  it("TC-26 a typed number comes back when No limit is switched off again", async () => {
    await openForm(CFG_0);
    enter(attemptsField(), "5");
    fireEvent.click(noLimitBox());
    fireEvent.click(noLimitBox());
    expect(attemptsField().value).toBe("5");
    expect((await save()).agent!.max_attempts).toBe(5);
  });

  it("TC-26 an empty field stays empty and sends no key after No limit goes on and off", async () => {
    await openForm(CFG_0);
    fireEvent.click(noLimitBox());
    fireEvent.click(noLimitBox());
    expect(attemptsField().value).toBe("");
    const sent = await save();
    expect(hasKey(sent.agent, "max_attempts")).toBe(false);
  });

  it("TC-26 with No limit on the field is inactive, empty and without a placeholder, and the key is -1", async () => {
    await openForm(CFG_0);
    enter(attemptsField(), "7");
    fireEvent.click(noLimitBox());
    expect(noLimitBox().checked).toBe(true);
    expect(attemptsField().disabled).toBe(true);
    expect(attemptsField().value).toBe("");
    expect(attemptsField().getAttribute("placeholder")).toBeNull();
    expect((await save()).agent!.max_attempts).toBe(-1);
  });

  it("TC-27 the hint says what happens when attempts run out and is the field's description; the placeholder is 10", async () => {
    await openForm(CFG_0);
    const description = descriptionOf(attemptsField()).join(" ");
    expect(description).toContain("failed state");
    expect(description).toContain("none");
    expect(description).toContain(APPLY_PHRASE);
    // The hint is not part of the name.
    expect(screen.queryByRole("spinbutton", { name: "Max attempts" })).toBe(attemptsField());
    expect(attemptsField().getAttribute("placeholder")).toBe("10");
    expect(noLimitBox().checked).toBe(false);
    // The hint stays when No limit is on.
    fireEvent.click(noLimitBox());
    expect(descriptionOf(attemptsField()).join(" ")).toContain("failed state");
  });
});

// ── Card states and the completed_state warning (group 4 of the plan) ────

type StateKeyName = "running_state" | "completed_state" | "failed_state";
interface StateSpec {
  key: StateKeyName;
  label: string;
  noun: string;
  placeholder: string;
  meaning: string;
}
const STATES: StateSpec[] = [
  { key: "running_state", label: "Running state", noun: "running state", placeholder: "in_progress", meaning: "stays in its queue column" },
  { key: "completed_state", label: "Completed state", noun: "completed state", placeholder: "review", meaning: "not moved after a successful run" },
  { key: "failed_state", label: "Failed state", noun: "failed state", placeholder: "blocked", meaning: "retries continue without limit" },
];
const [RUNNING, COMPLETED, FAILED] = STATES as [StateSpec, StateSpec, StateSpec];

const stateText = (s: StateSpec) => screen.getByLabelText(s.label) as HTMLInputElement;
const noneBox = (s: StateSpec) =>
  screen.getByRole("checkbox", { name: `none (disabled) for ${s.noun}` }) as HTMLInputElement;
const WARNING_TEXT = /takes cards from/;
const warningNode = () => screen.queryByText(WARNING_TEXT);

/** CFG-0 plus the given saved values of the state keys (a key left out stays missing). */
const withStates = (values: Partial<Record<StateKeyName, unknown>>): DispatcherConfig => ({
  ...copyOf(CFG_0),
  agent: { ...CFG_0.agent, ...(values as Record<string, string>) },
});

/** Wait until the suggestion list of the Completed state field holds exactly these names. */
const waitForStateSuggestions = (names: string[]) =>
  waitFor(() => expect(suggestionsOf(stateText(COMPLETED))).toEqual(names));
const namesOf = (board: NativeBoard) => board.states.map((s) => s.name);

describe("card states", () => {
  it("shows the three fields in a group named Card states, after Max attempts", async () => {
    await openForm(CFG_0);
    const group = screen.getByRole("group", { name: "Card states" });
    for (const s of STATES) {
      expect(group.contains(stateText(s))).toBe(true);
      expect(group.contains(noneBox(s))).toBe(true);
    }
    // Max attempts stands before the group in the section.
    const attempts = attemptsField();
    expect(attempts.compareDocumentPosition(group) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(group.contains(attempts)).toBe(false);
  });

  // The rows of the table "Как читаются сохранённые значения" for the control
  // "Поле состояния": what is saved, and the editor after the build.
  // The four rows of the table for the control: one case per row; every value the
  // row covers is read for each of the three keys in turn.
  type StateRead = { saved: unknown; text: string; none: boolean; keyKept: boolean };
  const plain = (saved: unknown): StateRead => ({ saved, text: "", none: false, keyKept: true });
  const READ_CASES: Array<{ row: string; values: StateRead[] }> = [
    {
      row: "no key or an empty string is an empty field",
      values: [{ saved: undefined, text: "", none: false, keyKept: false }, plain("")],
    },
    { row: "none turns the box on and leaves the text empty", values: [{ saved: "none", text: "", none: true, keyKept: true }] },
    {
      row: "any other string is shown as written, without trimming",
      values: ["testing", "  testing ", "None"].map((saved) => ({ saved, text: saved, none: false, keyKept: true })),
    },
    { row: "a non-string is an empty field", values: [plain(5), plain(null), plain(true)] },
  ];
  it.each(READ_CASES)("TC-28 reads a state field: $row", async ({ values }) => {
    for (const s of STATES) {
      for (const { saved: value, text, none, keyKept } of values) {
        freshForm();
        const label = `${s.key} ${JSON.stringify(value) ?? "no key"}`;
        const cfg = value === undefined ? copyOf(CFG_0) : withStates({ [s.key]: value } as Partial<Record<StateKeyName, unknown>>);
        await openForm(cfg);
        expect(stateText(s).value, label).toBe(text);
        expect(noneBox(s).checked, label).toBe(none);
        expect(stateText(s).disabled, label).toBe(none);
        // Untouched: Save hands the value back as read, "" and none included.
        const sent = await save();
        expect(sent, label).toEqual(cfg);
        expect(hasKey(sent.agent, s.key), label).toBe(keyKept);
        if (keyKept) expect((sent.agent as Record<string, unknown>)[s.key], label).toEqual(value);
      }
    }
  });

  it("TC-29 a column picked from the suggestions is saved, and clearing the field removes the key", async () => {
    boardAnswers(BRD_A);
    await openForm(withStates({ completed_state: "review" }));
    await waitForStateSuggestions(namesOf(BRD_A));
    expect(suggestionsOf(stateText(COMPLETED))).toContain("testing");
    // A pick is the same change event as typing.
    enter(stateText(COMPLETED), "testing");
    expect((await save()).agent!.completed_state).toBe("testing");

    enter(stateText(COMPLETED), "");
    const cleared = await save();
    expect(hasKey(cleared.agent, "completed_state")).toBe(false);
    expect(cleared.agent!.max_concurrent).toBe(2);
  });

  // The rows of the table "Поля состояний": the text, whether the box is on,
  // and the key that follows. The steps lead to the state of the row.
  const TEXT_CASES: Array<{ why: string; steps: (s: StateSpec) => void; want: string | null }> = [
    { why: "testing", steps: (s) => enter(stateText(s), "testing"), want: "testing" },
    { why: "spaces around the name are trimmed", steps: (s) => enter(stateText(s), "  testing "), want: "testing" },
    { why: "the case is kept", steps: (s) => enter(stateText(s), "Testing"), want: "Testing" },
    { why: "an inner space is kept", steps: (s) => enter(stateText(s), "a b"), want: "a b" },
    { why: "none typed as text is none", steps: (s) => enter(stateText(s), "none"), want: "none" },
    { why: "None stays None", steps: (s) => enter(stateText(s), "None"), want: "None" },
    {
      why: "an emptied field has no key",
      steps: (s) => {
        enter(stateText(s), "x");
        enter(stateText(s), "");
      },
      want: null,
    },
    {
      why: "only spaces have no key",
      steps: (s) => {
        enter(stateText(s), "x");
        enter(stateText(s), "   ");
      },
      want: null,
    },
    {
      why: "the box on writes none whatever the text",
      steps: (s) => {
        enter(stateText(s), "x");
        fireEvent.click(noneBox(s));
      },
      want: "none",
    },
    {
      why: "the text comes back when the box goes off",
      steps: (s) => {
        enter(stateText(s), "x");
        fireEvent.click(noneBox(s));
        fireEvent.click(noneBox(s));
      },
      want: "x",
    },
  ];
  // One case per row; the row is carried out on each of the three fields in turn.
  it.each(TEXT_CASES)("TC-30 state field: $why", async ({ steps, want }) => {
    for (const s of STATES) {
      freshForm();
      await openForm(CFG_0);
      steps(s);
      const sent = await save();
      if (want === null) {
        expect(hasKey(sent.agent, s.key), s.key).toBe(false);
      } else {
        expect((sent.agent as Record<string, unknown>)[s.key], s.key).toBe(want);
      }
      // Only the key of the edited field is written; no other state key appears.
      for (const other of STATES) {
        if (other.key !== s.key) expect(hasKey(sent.agent, other.key), `${s.key} / ${other.key}`).toBe(false);
      }
      expect(sent.agent!.max_concurrent).toBe(2);
      expectServerAccepts(sent);
    }
  });

  it("TC-31 the placeholders are the server defaults and go away with none (disabled)", async () => {
    await openForm(CFG_0);
    for (const s of STATES) expect(stateText(s).getAttribute("placeholder")).toBe(s.placeholder);
    fireEvent.click(noneBox(RUNNING));
    expect(stateText(RUNNING).value).toBe("");
    expect(stateText(RUNNING).disabled).toBe(true);
    expect(stateText(RUNNING).getAttribute("placeholder")).toBeNull();
    // The other two fields are not touched by it.
    expect(stateText(COMPLETED).getAttribute("placeholder")).toBe("review");
    expect(stateText(FAILED).getAttribute("placeholder")).toBe("blocked");
  });

  it.each(STATES)("TC-32 the hint of $label says what none means for it and is its description", async (s) => {
    await openForm(CFG_0);
    const description = descriptionOf(stateText(s)).join(" ");
    expect(description).toContain("none (disabled)");
    expect(description).toContain(s.meaning);
    expect(description).toContain(APPLY_PHRASE);
    // The hint is not part of the name: the label alone finds the field.
    expect(screen.getByLabelText(s.label)).toBe(stateText(s));
    // The hint stays when the box is on.
    fireEvent.click(noneBox(s));
    expect(descriptionOf(stateText(s)).join(" ")).toContain(s.meaning);
  });

  it("TC-32 the apply phrase stands in the hints of the table, Max attempts and the three states, five times", async () => {
    await openForm(CFG_0);
    const holders = [
      screen.getByRole("group", { name: LIMITS_GROUP }),
      attemptsField(),
      ...STATES.map(stateText),
    ];
    const hits = holders.filter((el) => descriptionOf(el).join(" ").includes(APPLY_PHRASE));
    expect(hits).toHaveLength(5);
  });
});

describe("completed_state warning", () => {
  type Mode = "a" | "b";
  const BOTH: Mode[] = ["a", "b"];
  // The rows of the table "Таблица случаев" of spec/column-source.md; the row
  // number is in the title. Rows 13 and 15 are the special ones below.
  const CASES: Array<{
    row: number;
    kind: "native" | "github";
    board: NativeBoard;
    completed: string | null;
    running: string | null;
    warn: boolean;
    modes?: Mode[];
  }> = [
    { row: 1, kind: "native", board: BRD_A, completed: null, running: null, warn: false },
    { row: 2, kind: "native", board: BRD_B, completed: null, running: null, warn: true },
    { row: 3, kind: "native", board: BRD_B, completed: "review", running: null, warn: true },
    { row: 4, kind: "native", board: BRD_A, completed: "ready", running: null, warn: true },
    { row: 5, kind: "native", board: BRD_A, completed: "in_progress", running: null, warn: false },
    { row: 6, kind: "native", board: BRD_A, completed: "in_progress", running: "none", warn: true },
    { row: 7, kind: "native", board: BRD_B, completed: null, running: "review", warn: false },
    { row: 8, kind: "native", board: BRD_B, completed: "none", running: null, warn: false },
    { row: 9, kind: "native", board: BRD_B, completed: "none", running: "none", warn: false },
    { row: 10, kind: "native", board: BRD_A, completed: "testing", running: null, warn: false },
    { row: 11, kind: "native", board: BRD_A, completed: "wrapup", running: null, warn: true },
    { row: 12, kind: "native", board: BRD_A, completed: "Ready", running: null, warn: false },
    { row: 14, kind: "github", board: BRD_A, completed: "review", running: null, warn: false },
    // The saved config holds `ready` and the field is not touched: what goes to the config counts.
    { row: 16, kind: "native", board: BRD_A, completed: "ready", running: null, warn: true, modes: ["a"] },
  ];

  // One case per row; both ways — (a) the config holds the values, (b) the operator enters them — run inside it.
  it.each(CASES)("TC-33 row $row: the warning shows $warn", async ({ kind, board, completed, running, warn, modes }) => {
    for (const mode of modes ?? BOTH) {
      freshForm();
      boardAnswers(board);
      const tracker = kind === "native" ? trackerOf("native") : trackerOf("github", ["review"]);
      const savedStates: Record<string, string> = {};
      if (mode === "a") {
        // (a) the config holds the values, the fields are not touched. "Empty" is no key.
        if (completed !== null) savedStates.completed_state = completed;
        if (running !== null) savedStates.running_state = running;
      } else {
        // (b) the config holds another name, the operator then enters the values.
        savedStates.completed_state = "testing";
        savedStates.running_state = "testing";
      }
      await openForm({ ...withStates(savedStates), tracker });
      await waitForStateSuggestions(kind === "native" ? namesOf(board) : ["review"]);
      if (mode === "b") {
        for (const [s, value] of [[COMPLETED, completed], [RUNNING, running]] as const) {
          if (value === "none") fireEvent.click(noneBox(s));
          else enter(stateText(s), value ?? "");
        }
      }
      expect(screen.queryAllByText(WARNING_TEXT), `way (${mode})`).toHaveLength(warn ? 1 : 0);
    }
  });

  it("TC-33 row 13 the board is not loaded, no warning: the request never answers, or is refused", async () => {
    for (const arrange of [boardNeverSettles, boardRefuses]) {
      freshForm();
      arrange();
      await openForm(withStates({ completed_state: "ready" }));
      await waitForBoardCalls(1);
      expect(suggestionsOf(stateText(COMPLETED))).toEqual([]);
      expect(warningNode()).toBeNull();
    }
  });

  it("TC-33 row 15 the kind switched to gitlab and back: no warning until the second answer comes", async () => {
    const board = boardControlled();
    const tracker = {
      kind: "native",
      gitlab: { host: "https://gitlab.example", repo: "o/r" },
    } as TrackerOf;
    await openForm({ ...withStates({ completed_state: "ready" }), tracker });
    await waitForBoardCalls(1);
    expect(warningNode()).toBeNull();
    await act(async () => board.resolve(0, BRD_A));
    await waitForStateSuggestions(namesOf(BRD_A));
    expect(warningNode()).not.toBeNull();

    switchKind("gitlab");
    expect(warningNode()).toBeNull();
    switchKind("native");
    await waitForBoardCalls(2);
    expect(warningNode()).toBeNull();
    await act(async () => board.resolve(1, BRD_A));
    await waitForStateSuggestions(namesOf(BRD_A));
    expect(warningNode()).not.toBeNull();
    expect(boardCalls()).toBe(2);
  });

  it("TC-34 the warning does not stop Save and the value is not changed", async () => {
    boardAnswers(BRD_B);
    await openForm(CFG_0);
    expect(await screen.findByText(WARNING_TEXT)).toBeTruthy();
    const sent = await save();
    expect(api.saveConfig).toHaveBeenCalledTimes(1);
    expect(hasKey(sent.agent, "completed_state")).toBe(false);
    expect(sent).toEqual(CFG_0);
  });

  it("TC-35 the text names the effective column, is the first description of the field and goes with none (disabled)", async () => {
    boardAnswers(BRD_B);
    await openForm(CFG_0);
    const warning = await screen.findByText(WARNING_TEXT);
    expect(warning.textContent).toContain("“review”");
    expect(warning.textContent).toContain("another column and back");
    // Not a live region: it changes with every keystroke.
    expect(warning.getAttribute("role")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
    // The field has no error mark: a warning does not forbid Save.
    expect(stateText(COMPLETED).getAttribute("aria-invalid")).toBeNull();

    const description = descriptionOf(stateText(COMPLETED));
    expect(description).toHaveLength(2);
    expect(description[0]).toBe(warning.textContent);
    expect(description[1]).toContain(APPLY_PHRASE);

    // The text follows the effective value: a typed name replaces the default.
    enter(stateText(COMPLETED), "ready");
    expect(screen.getByText(WARNING_TEXT).textContent).toContain("“ready”");

    fireEvent.click(noneBox(COMPLETED));
    expect(warningNode()).toBeNull();
    expect(descriptionOf(stateText(COMPLETED))).toHaveLength(1);
  });
});

// ── Applying without a restart (group 5 of the plan) ─────────────────────

/** How many times a text occurs in everything the form shows (case-insensitive for a pattern). */
const occurrences = (text: string, needle: string | RegExp): number =>
  needle instanceof RegExp
    ? (text.match(new RegExp(needle.source, "gi")) ?? []).length
    : text.split(needle).length - 1;
const pageText = () => document.body.textContent ?? "";

const backoffField = () => screen.getByRole("spinbutton", { name: /^Max retry backoff \(ms\)/ });

describe("applying without a restart", () => {
  it("TC-36 the apply phrase stands in exactly five descriptions and nowhere else on the form", async () => {
    await openForm(CFG_0);
    const withPhrase: Array<[string, HTMLElement]> = [
      ["the table", screen.getByRole("group", { name: LIMITS_GROUP })],
      ["Max attempts", attemptsField()],
      ["Running state", stateText(RUNNING)],
      ["Completed state", stateText(COMPLETED)],
      ["Failed state", stateText(FAILED)],
    ];
    for (const [what, field] of withPhrase) {
      expect(descriptionOf(field).join(" "), what).toContain(APPLY_PHRASE);
    }
    const without: Array<[string, HTMLElement]> = [
      ["Max concurrent dispatches", screen.getByRole("spinbutton", { name: "Max concurrent dispatches" })],
      ["Max retry backoff (ms)", backoffField()],
      ["Timeout (ms)", screen.getByRole("spinbutton", { name: "Timeout (ms)" })],
    ];
    for (const [what, field] of without) {
      expect(descriptionOf(field).join(" "), what).not.toContain(APPLY_PHRASE);
    }
    expect(occurrences(pageText(), APPLY_PHRASE)).toBe(5);
  });

  it("TC-37 a server refusal at Save shows the banner, keeps the form and its rows, and a second Save sends the same config", async () => {
    api.saveConfig.mockRejectedValue(new Error("max_concurrent_by_state[ready] must be >= 0"));
    await openForm(withLimits({ ready: 2 }));
    const limit = limitField(1);
    enter(limit, "3");

    const first = await save();
    expect((await screen.findByRole("alert")).textContent).toContain("max_concurrent_by_state[ready] must be >= 0");
    // The form was not rebuilt: the very same field stands there with the edited value.
    expect(limitField(1)).toBe(limit);
    expect(nameField(1).value).toBe("ready");
    expect(limit.value).toBe("3");
    expect(rowCount()).toBe(1);
    expectLimits(first, { ready: 3 });

    const second = await save();
    expect(second).toStrictEqual(first);
    expect((await screen.findByRole("alert")).textContent).toContain("must be >= 0");
    expect(limitField(1).value).toBe("3");
  });

  it("TC-38 editing the new fields and saving brings no request to restart", async () => {
    await openForm(CFG_0);
    const before = occurrences(pageText(), /restart/);
    expect(before).toBeGreaterThan(0);

    addRow("testing", "2");
    enter(attemptsField(), "5");
    for (const s of STATES) enter(stateText(s), "testing");
    const sent = await save();

    expect(api.saveConfig).toHaveBeenCalledTimes(1);
    expect(sent.agent!.max_attempts).toBe(5);
    expect(occurrences(pageText(), /restart/)).toBe(before);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
  });
});

// ── Saving what the form does not change (group 6 of the plan) ───────────

/** A copy of a fixture with its `agent` changed: keys set, or removed when the value is undefined. */
function agentOf(cfg: DispatcherConfig, changes: Record<string, unknown>): DispatcherConfig {
  const next = copyOf(cfg);
  const agent = next.agent as Record<string, unknown>;
  for (const [k, v] of Object.entries(changes)) {
    if (v === undefined) delete agent[k];
    else agent[k] = v;
  }
  return next;
}

describe("saving what the form does not change", () => {
  it("TC-40 on a native tracker the off-board label is shown and does not reach the saved config", async () => {
    await openForm(CFG_2);
    await waitFor(() => expect(descriptionOf(nameField(1))).toEqual([OFF_BOARD]));
    expect(nameField(1).value).toBe("ghost");
    const sent = await save();
    expect(sent).toStrictEqual(CFG_2);
    expect(JSON.stringify(sent)).not.toContain(OFF_BOARD);
  });

  it('TC-41 max_attempts: 0 and completed_state: "" go back as written (gitlab, no board)', async () => {
    await openForm(CFG_3);
    expect(attemptsField().value).toBe("");
    expect(stateText(COMPLETED).value).toBe("");
    const sent = await save();
    expect(sent).toStrictEqual(CFG_3);
    expect(hasKey(sent.agent, "max_attempts")).toBe(true);
    expect(sent.agent!.max_attempts).toBe(0);
    expect(hasKey(sent.agent, "completed_state")).toBe(true);
    expect(sent.agent!.completed_state).toBe("");
    expect(boardCalls()).toBe(0);
  });

  it('TC-41 max_attempts: 0 and completed_state: "" go back as written (native: the warning shows and does not stop Save)', async () => {
    // The saved `review: 0` row has a note that also says "takes cards from": match the warning alone.
    const warning = /is a column the dispatcher takes cards from/;
    boardAnswers(BRD_B);
    await openForm(CFG_4);
    expect(await screen.findByText(warning)).toBeTruthy();
    expect(attemptsField().value).toBe("");
    expect(stateText(COMPLETED).value).toBe("");
    const sent = await save();
    expect(sent).toStrictEqual(CFG_4);
    expect(sent.agent!.max_attempts).toBe(0);
    expect(sent.agent!.completed_state).toBe("");
    expect(screen.getByText(warning)).toBeTruthy();
  });

  it.each([
    { cfg: "CFG-1", fixture: CFG_1 },
    { cfg: "CFG-3", fixture: CFG_3 },
  ])("TC-42 editing only Max retry backoff leaves every other key of $cfg as read", async ({ fixture }) => {
    await openForm(fixture);
    enter(backoffField(), "1500");
    const sent = await save();
    expect(sent).toStrictEqual(agentOf(fixture, { max_retry_backoff_ms: 1500 }));
    // The hand-written values the form shows differently are among the untouched ones.
    expect(sent.agent!.max_attempts).toBe(fixture.agent!.max_attempts);
    expect(sent.agent!.running_state).toBe("none");
    expect(sent.agent!.max_concurrent_by_state).toStrictEqual({ ghost: 3, review: 0 });
    expect(sent.agent!.merged_state).toBe("merged");
    expect(sent.agent).toHaveProperty("future_knob", "keep-me");
    expect(sent.tracker.gitlab!.token).toBe("***");
    expect(hasKey(sent.agent, "completed_state")).toBe(hasKey(fixture.agent, "completed_state"));
    expect(sent.agent!.completed_state).toBe(fixture.agent!.completed_state);
  });

  describe("TC-43 the first edit recomputes only its own control", () => {
    it("CFG-3, Max attempts: typing 5 and clearing removes the key", async () => {
      await openForm(CFG_3);
      enter(attemptsField(), "5");
      enter(attemptsField(), "");
      const sent = await save();
      expect(hasKey(sent.agent, "max_attempts")).toBe(false);
      expect(sent).toStrictEqual(agentOf(CFG_3, { max_attempts: undefined }));
    });

    it("CFG-1, Max attempts: switching No limit off over an empty field removes the key", async () => {
      await openForm(CFG_1);
      expect(noLimitBox().checked).toBe(true);
      fireEvent.click(noLimitBox());
      const sent = await save();
      expect(hasKey(sent.agent, "max_attempts")).toBe(false);
      expect(sent).toStrictEqual(agentOf(CFG_1, { max_attempts: undefined }));
    });

    it("CFG-1, Running state: switching none (disabled) off over an empty text removes the key", async () => {
      await openForm(CFG_1);
      expect(noneBox(RUNNING).checked).toBe(true);
      fireEvent.click(noneBox(RUNNING));
      const sent = await save();
      expect(hasKey(sent.agent, "running_state")).toBe(false);
      expect(sent).toStrictEqual(agentOf(CFG_1, { running_state: undefined }));
    });

    it("CFG-3, Completed state: typing testing writes it, clearing removes the key", async () => {
      await openForm(CFG_3);
      enter(stateText(COMPLETED), "testing");
      const typed = await save();
      expect(typed).toStrictEqual(agentOf(CFG_3, { completed_state: "testing" }));
      enter(stateText(COMPLETED), "");
      const cleared = await save();
      expect(hasKey(cleared.agent, "completed_state")).toBe(false);
      expect(cleared).toStrictEqual(agentOf(CFG_3, { completed_state: undefined }));
    });
  });

  it("TC-46 a refused reset to default settings leaves the form as it was and Save sends its rows", async () => {
    api.applyDefaults.mockRejectedValue(new Error("reset refused by the server"));
    await openForm(withLimits({ ready: 4 }));
    const limit = limitField(1);

    fireEvent.click(await screen.findByRole("button", { name: "Reset to default settings" }));
    expect(await screen.findByText("Reset dispatcher settings?")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Reset" }));

    expect((await screen.findByRole("alert")).textContent).toContain("reset refused by the server");
    expect(api.applyDefaults).toHaveBeenCalledTimes(1);
    // Not rebuilt: the same field, the same row.
    expect(limitField(1)).toBe(limit);
    expect(nameField(1).value).toBe("ready");
    expect(limit.value).toBe("4");
    expect(rowCount()).toBe(1);

    const sent = await save();
    expectLimits(sent, { ready: 4 });
  });

  it("TC-47 a re-opened panel builds the form again from a new load, and asks the board again", async () => {
    const cfg = withLimits({ ready: 4 });
    api.getConfig.mockImplementation(async () => copyOf(cfg));
    const view = render(<SettingsDrawer open onClose={() => {}} onSaved={() => {}} />);
    await screen.findByRole("group", { name: LIMITS_GROUP });
    await waitForBoardCalls(1);
    enter(limitField(1), "9");
    expect(limitField(1).value).toBe("9");

    // Closed without Save.
    view.rerender(<SettingsDrawer open={false} onClose={() => {}} onSaved={() => {}} />);
    expect(screen.queryByRole("group", { name: LIMITS_GROUP })).toBeNull();

    view.rerender(<SettingsDrawer open onClose={() => {}} onSaved={() => {}} />);
    await waitFor(() => expect(limitField(1).value).toBe("4"));
    expect(api.getConfig).toHaveBeenCalledTimes(2);
    await waitForBoardCalls(2);
    expect(api.saveConfig).not.toHaveBeenCalled();
  });
});

// ── Accessibility and keyboard (group 8 of the plan) ─────────────────────

/** Every element a field points at through `aria-describedby` must exist and carry text. */
function expectEveryDescriptionResolves() {
  const described = Array.from(document.querySelectorAll<HTMLElement>("[aria-describedby]"));
  expect(described.length).toBeGreaterThan(0);
  for (const el of described) expect(descriptionOf(el).length).toBeGreaterThan(0);
}

/** The elements a field's `aria-describedby` names, in the order given. */
function describingElements(field: HTMLElement): HTMLElement[] {
  return (field.getAttribute("aria-describedby") ?? "")
    .split(/\s+/)
    .filter(Boolean)
    .map((id) => document.getElementById(id)!);
}

/** Not a live region: neither the element nor anything around it is an alert or a status. */
function expectNoLiveRegion(el: HTMLElement) {
  expect(el.getAttribute("role")).toBeNull();
  expect(el.closest('[role="alert"], [role="status"]')).toBeNull();
}

const addButton = () => screen.getByRole("button", { name: "Add column limit" });

describe("accessibility of the new controls", () => {
  it("TC-49 every new control has an accessible name; rows are named by number or by column", async () => {
    const group = await openForm(withLimits({ ready: 4 }));
    expect(group).toBe(screen.getByRole("group", { name: LIMITS_GROUP }));
    expect(screen.getByRole("group", { name: "Card states" })).toBeTruthy();
    // A string name is matched whole: a hint folded into the name would not be found.
    expect(screen.getByRole("spinbutton", { name: "Max concurrent dispatches" })).toBeTruthy();
    expect(screen.getByLabelText("Column name for row 1")).toBeTruthy();
    expect(screen.getByRole("spinbutton", { name: "Limit for row 1" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Remove ready" })).toBeTruthy();
    expect(addButton()).toBeTruthy();
    expect(screen.getByRole("spinbutton", { name: "Max attempts" })).toBeTruthy();
    expect(screen.getByRole("checkbox", { name: "No limit" })).toBeTruthy();
    for (const s of STATES) {
      expect(screen.getByLabelText(s.label), s.label).toBeTruthy();
      expect(screen.getByRole("checkbox", { name: `none (disabled) for ${s.noun}` }), s.noun).toBeTruthy();
    }

    // Two added, still empty rows are told apart by their number.
    cleanup();
    await openForm(CFG_0);
    fireEvent.click(addButton());
    fireEvent.click(addButton());
    expect(screen.getByLabelText("Column name for row 1")).toBeTruthy();
    expect(screen.getByLabelText("Column name for row 2")).toBeTruthy();
    expect(screen.getByRole("spinbutton", { name: "Limit for row 2" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Remove row 1" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Remove row 2" })).toBeTruthy();

    // Two rows with the same column name give two buttons with the same name, one per row.
    cleanup();
    await openForm(withLimits({ ready: 4 }));
    addRow("ready", "5");
    expect(screen.getAllByRole("button", { name: "Remove ready" })).toHaveLength(2);
  });

  it("TC-50 the controls are native: buttons, checkboxes and inputs, and no tabindex above zero", async () => {
    await openForm(withLimits({ ready: 4 }));
    const isInput = (el: HTMLElement, type: string) =>
      el.tagName === "INPUT" && (el as HTMLInputElement).type === type;

    expect(addButton().tagName).toBe("BUTTON");
    expect(screen.getByRole("button", { name: "Remove ready" }).tagName).toBe("BUTTON");
    expect(isInput(noLimitBox(), "checkbox")).toBe(true);
    for (const s of STATES) expect(isInput(noneBox(s), "checkbox"), s.noun).toBe(true);

    expect(isInput(nameField(1), "text")).toBe(true);
    expect(isInput(limitField(1), "number")).toBe(true);
    expect(isInput(attemptsField(), "number")).toBe(true);
    for (const s of STATES) expect(isInput(stateText(s), "text"), s.label).toBe(true);

    for (const el of Array.from(document.querySelectorAll<HTMLElement>("[tabindex]"))) {
      expect(el.tabIndex, el.outerHTML).toBeLessThanOrEqual(0);
    }
  });

  it("TC-51 each description points at an existing text, and only a saved-row error marks a field invalid", async () => {
    await openForm(withLimits({ nope: 2, ready: 3 }));
    addRow("ready", "5");
    addRow("a", "");
    addRow("b", "0");
    addRow("", "7");
    // Rows: 1 nope 2, 2 ready 3, 3 ready 5, 4 a (no limit), 5 b 0, 6 no name, limit 7.
    await waitFor(() => expect(descriptionOf(nameField(1))).toEqual([OFF_BOARD]));

    expect(limitField(1).hasAttribute("aria-describedby")).toBe(false);
    expect(descriptionOf(nameField(2))).toEqual([DUPLICATE]);
    expect(descriptionOf(nameField(3))).toEqual([DUPLICATE]);
    expect(descriptionOf(nameField(4))).toEqual([OFF_BOARD]);
    expect(descriptionOf(limitField(4))).toEqual([LIMIT_ERROR]);
    expect(descriptionOf(nameField(5))).toEqual([OFF_BOARD]);
    expect(descriptionOf(limitField(5))).toEqual([ZERO_NOTE]);
    expect(descriptionOf(nameField(6))).toEqual([NAME_REQUIRED]);
    expect(limitField(6).hasAttribute("aria-describedby")).toBe(false);
    expectEveryDescriptionResolves();

    // Only the fields whose row is "not saved: …" are marked invalid; duplicate, label and zero note are not.
    const invalid = new Set<HTMLElement>([limitField(4), nameField(6)]);
    for (let row = 1; row <= 6; row++) {
      for (const field of [nameField(row), limitField(row)]) {
        expect(field.getAttribute("aria-invalid"), field.getAttribute("aria-label") ?? "").toBe(
          invalid.has(field) ? "true" : null,
        );
      }
    }

    // None of the row messages is a live region.
    const rowMessages = [1, 2, 3, 4, 5, 6].flatMap((row) => [
      ...describingElements(nameField(row)),
      ...describingElements(limitField(row)),
    ]);
    expect(rowMessages).toHaveLength(8);
    rowMessages.forEach(expectNoLiveRegion);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("TC-51 the completed_state warning is described before the hint, carries no error mark and is not a live region", async () => {
    boardAnswers(BRD_B);
    await openForm(CFG_0);
    const warning = await screen.findByText(WARNING_TEXT);
    const completed = stateText(COMPLETED);

    const description = descriptionOf(completed);
    expect(description).toHaveLength(2);
    expect(description[0]).toBe(warning.textContent);
    expect(description[1]).toContain(APPLY_PHRASE);
    expect(describingElements(completed)[0]).toBe(warning);
    expect(completed.getAttribute("aria-invalid")).toBeNull();
    expectNoLiveRegion(warning);
    expect(screen.queryByRole("alert")).toBeNull();
    expectEveryDescriptionResolves();
  });
});

describe("focus and keyboard", () => {
  // Tab onto a button with a tooltip opens it, and Radix positioning needs
  // ResizeObserver, which jsdom lacks.
  beforeAll(() => {
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
  });
  afterAll(() => {
    vi.unstubAllGlobals();
  });

  /** The focus is inside the table group: not on the document, not outside the form. */
  const expectFocusInTable = () => {
    const active = document.activeElement;
    expect(active).not.toBe(document.body);
    expect(screen.getByRole("group", { name: LIMITS_GROUP }).contains(active)).toBe(true);
  };

  it("TC-52 after a row is added or removed the focus stays in the form, on the row that took the place", async () => {
    await openForm(withLimits({ a: 1, b: 2, c: 3 }));

    fireEvent.click(screen.getByRole("button", { name: "Remove b" }));
    expect(rowCount()).toBe(2);
    expect(document.activeElement).toBe(nameField(2));
    expect(nameField(2).value).toBe("c");
    expectFocusInTable();

    fireEvent.click(screen.getByRole("button", { name: "Remove c" }));
    expect(rowCount()).toBe(1);
    expect(document.activeElement).toBe(nameField(1));
    expect(nameField(1).value).toBe("a");
    expectFocusInTable();

    fireEvent.click(screen.getByRole("button", { name: "Remove a" }));
    expect(rowCount()).toBe(0);
    expect(document.activeElement).toBe(addButton());
    expectFocusInTable();

    fireEvent.click(addButton());
    expect(rowCount()).toBe(1);
    expect(document.activeElement).toBe(nameField(1));
    expect(nameField(1).value).toBe("");
    expectFocusInTable();
  });

  /** Tab from `from` until `until` has the focus (or the guard runs out); returns the stops by the names in `known`. */
  async function tabStops(
    user: ReturnType<typeof userEvent.setup>,
    from: HTMLElement,
    until: HTMLElement,
    known: Array<[string, HTMLElement]>,
  ): Promise<string[]> {
    act(() => from.focus());
    const stops: string[] = [];
    for (let i = 0; i < 40 && document.activeElement !== until; i++) {
      await user.tab();
      const el = document.activeElement as HTMLElement;
      stops.push(known.find(([, e]) => e === el)?.[0] ?? `unexpected <${el.tagName.toLowerCase()} ${el.id}>`);
    }
    return stops;
  }

  const rowStops = (row: number, column: string): Array<[string, HTMLElement]> => [
    [`Column name for row ${row}`, nameField(row)],
    [`Limit for row ${row}`, limitField(row)],
    [`Remove ${column}`, screen.getByRole("button", { name: `Remove ${column}` })],
  ];
  const concurrentField = () => screen.getByRole("spinbutton", { name: "Max concurrent dispatches" });

  it("TC-53 Tab walks the section in its order: the rows, Add column limit, backoff, attempts, No limit, the three states", async () => {
    const user = userEvent.setup();
    await openForm(withLimits({ a: 1, b: 2 }));
    const known: Array<[string, HTMLElement]> = [
      ...rowStops(1, "a"),
      ...rowStops(2, "b"),
      ["Add column limit", addButton()],
      ["Max retry backoff (ms)", backoffField()],
      ["Max attempts", attemptsField()],
      ["No limit", noLimitBox()],
      ...STATES.flatMap((s): Array<[string, HTMLElement]> => [
        [s.label, stateText(s)],
        [`none (disabled) for ${s.noun}`, noneBox(s)],
      ]),
    ];
    expect(await tabStops(user, concurrentField(), noneBox(FAILED), known)).toEqual(known.map(([name]) => name));
  });

  it("TC-53 with No limit and none (disabled) on, the inactive fields drop out of the order", async () => {
    const user = userEvent.setup();
    const cfg = withLimits({ a: 1, b: 2 });
    cfg.agent = { ...cfg.agent, max_attempts: -1, failed_state: "none" };
    await openForm(cfg);
    expect(noLimitBox().checked).toBe(true);
    expect(noneBox(FAILED).checked).toBe(true);
    // The inactive "Max attempts" and "Failed state" are not among the stops.
    expect(attemptsField().disabled).toBe(true);
    expect(stateText(FAILED).disabled).toBe(true);

    const known: Array<[string, HTMLElement]> = [
      ...rowStops(1, "a"),
      ...rowStops(2, "b"),
      ["Add column limit", addButton()],
      ["Max retry backoff (ms)", backoffField()],
      ["No limit", noLimitBox()],
      [RUNNING.label, stateText(RUNNING)],
      [`none (disabled) for ${RUNNING.noun}`, noneBox(RUNNING)],
      [COMPLETED.label, stateText(COMPLETED)],
      [`none (disabled) for ${COMPLETED.noun}`, noneBox(COMPLETED)],
      [`none (disabled) for ${FAILED.noun}`, noneBox(FAILED)],
    ];
    expect(await tabStops(user, concurrentField(), noneBox(FAILED), known)).toEqual(known.map(([name]) => name));
  });

  it("TC-54 the whole keyboard scenario: add a row, fill it, remove it, switch No limit on and off", async () => {
    // No pointer and no click sent by hand: Enter and Space reach the controls only through the keyboard.
    const user = userEvent.setup();
    await openForm(CFG_0);
    const focusable = document.querySelectorAll("input, button, select, textarea, a[href]").length;

    // 1. Tab until the focus is on "Add column limit"; Enter adds row 1 and moves the focus into its name.
    const add = addButton();
    let tabs = 0;
    while (document.activeElement !== add && tabs < focusable) {
      await user.tab();
      tabs++;
    }
    expect(document.activeElement).toBe(add);
    await user.keyboard("{Enter}");
    expect(rowCount()).toBe(1);
    expect(document.activeElement).toBe(nameField(1));

    // 2. Type the name, Tab to the limit, type 2; the next Tab leads to "Remove testing".
    await user.keyboard("testing");
    expect(nameField(1).value).toBe("testing");
    await user.tab();
    expect(document.activeElement).toBe(limitField(1));
    await user.keyboard("2");
    expect(limitField(1).value).toBe("2");
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Remove testing" }));

    // 3. Enter on "Remove testing": the table is empty, the focus is on "Add column limit", inside the form.
    await user.keyboard("{Enter}");
    expect(rowCount()).toBe(0);
    expect(document.activeElement).toBe(addButton());
    expectFocusInTable();

    // 4. Tab to "No limit" through the backoff and the attempts fields; Space switches it on.
    await user.tab();
    expect(document.activeElement).toBe(backoffField());
    await user.tab();
    expect(document.activeElement).toBe(attemptsField());
    await user.tab();
    expect(document.activeElement).toBe(noLimitBox());
    await user.keyboard(" ");
    expect(noLimitBox().checked).toBe(true);
    expect(attemptsField().disabled).toBe(true);

    // 5. A second Space switches it off; the focus stays on the box and the field is active again.
    await user.keyboard(" ");
    expect(noLimitBox().checked).toBe(false);
    expect(document.activeElement).toBe(noLimitBox());
    expect(attemptsField().disabled).toBe(false);
  });
});
