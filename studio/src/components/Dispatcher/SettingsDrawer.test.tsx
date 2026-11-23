// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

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
  it("keeps require_assignee, bots.paths, assignee_dispatch and the fields without a control", async () => {
    api.getConfig.mockResolvedValue(structuredClone(saved));
    const sent = await openAndSave();
    expect(sent).toEqual(saved);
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
