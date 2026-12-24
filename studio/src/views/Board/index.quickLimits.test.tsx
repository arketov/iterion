// @vitest-environment jsdom
//
// The column limit chips on the Board page: where they are, what their events
// leave alone on the board, and what a save of the Settings form does to them
// (TC-37 … TC-43 of the feature's test plan,
// docs/features/board-dispatcher-quick-controls/spec/tests.md). The dispatcher's
// poll of the cards is the real one, over the same fake server as the chips.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

import type { DispatcherConfig, TrackerKind } from "@/api/dispatcher";
import type { NativeBoard, NativeIssue } from "@/api/native";
import type { ServerInfo } from "@/api/types";
import ColumnLimitControl from "@/components/Dispatcher/ColumnLimitControl";
import {
  createFakeServer,
  D1_STATES,
  D1_UNMAPPED_ISSUE,
  k1,
  k3,
  kGL,
  newQueryClient,
  stubResizeObserver,
} from "@/components/Dispatcher/quickLimitsTestKit";
import { useServerInfoStore } from "@/store/serverInfo";

import { BoardColumnsArea } from "./board/BoardColumnsArea";
import type { UseColumnManagementResult } from "./board/useColumnManagement";
import type { Lane } from "./board/useSwimlanes";
import { DRAG_MIME_ISSUE_IDS, DRAG_MIME_STATE } from "./boardShared";
import BoardView from "./index";

// The open card lives in the address, so the router is a small observable store.
const nav = vi.hoisted(() => {
  const state = { search: "" };
  const subs = new Set<() => void>();
  return {
    state,
    subscribe: (f: () => void) => {
      subs.add(f);
      return () => {
        subs.delete(f);
      };
    },
    navigate: (to: string) => {
      state.search = to.split("?")[1] ?? "";
      subs.forEach((f) => f());
    },
  };
});
vi.mock("wouter", async () => {
  const React = await import("react");
  return {
    useLocation: () => ["/board", nav.navigate],
    useSearch: () => React.useSyncExternalStore(nav.subscribe, () => nav.state.search),
    Link: ({
      href,
      children,
      ...rest
    }: React.AnchorHTMLAttributes<HTMLAnchorElement> & { href: string }) => (
      <a href={href} {...rest}>
        {children}
      </a>
    ),
  };
});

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
  cancelIssue: vi.fn(),
}));
vi.mock("@/api/dispatcher", () => api);

const native = vi.hoisted(() => ({
  getBoard: vi.fn(),
  listIssues: vi.fn(),
  transitionIssue: vi.fn(),
  reorderStates: vi.fn(),
}));
vi.mock("@/api/native", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/native")>()),
  ...native,
}));

// The form is a button that reports a save, while it is open.
vi.mock("@/components/Dispatcher/SettingsDrawer", () => ({
  default: ({ open, onSaved }: { open: boolean; onSaved: () => void }) =>
    open ? (
      <button type="button" onClick={onSaved}>
        Save settings
      </button>
    ) : null,
}));
vi.mock("./taskPanel/TaskPanel", () => ({ default: () => <aside aria-label="Task panel" /> }));
vi.mock("./board/BoardFilterBar", () => ({ BoardFilterBar: () => null }));
vi.mock("./board/BoardHeaderActions", () => ({ BoardHeaderActions: () => null }));
vi.mock("./board/ColumnDialogHost", () => ({ ColumnDialogHost: () => null }));
vi.mock("./SelectionToolbar", () => ({
  SelectionToolbar: ({ count }: { count: number }) => (
    <div data-testid="selection">{count} selected</div>
  ),
}));
vi.mock("@/hooks/useActiveRepo", () => ({
  useActiveRepo: () => ({ activeRepo: null, overview: false, repos: [], enabled: false }),
}));
vi.mock("@/store/bots", () => {
  const bots: never[] = [];
  const store = { error: null, fetch: () => Promise.resolve() };
  return {
    useAllBots: () => bots,
    useBotsStore: (select: (s: typeof store) => unknown) => select(store),
  };
});
vi.mock("@/auth/AuthContext", () => ({
  useAuth: () => ({ activeTeam: null, activeTeamID: "" }),
}));
// The WEEEK binding the board header reads once: never answered.
vi.mock("@/api/weeek", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/weeek")>()),
  getWeeekState: () => new Promise(() => {}),
}));

const card = (id: string, title: string): NativeIssue => ({
  id,
  title,
  state: "review",
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
});
const alpha = card("native:aaaa", "Alpha");
const beta = card("native:bbbb", "Beta");

const d1 = { states: D1_STATES, fields: [] } as unknown as NativeBoard;

beforeAll(stubResizeObserver);
afterAll(() => {
  vi.unstubAllGlobals();
});
beforeEach(() => {
  window.localStorage.clear();
  nav.state.search = "";
  Object.values(api).forEach((m) => m.mockReset());
  Object.values(native).forEach((m) => m.mockReset());
  native.getBoard.mockResolvedValue(d1);
  native.listIssues.mockResolvedValue([alpha, beta, D1_UNMAPPED_ISSUE]);
  native.transitionIssue.mockImplementation(async (id: string, to: string) => ({
    ...card(id, id),
    state: to,
  }));
  native.reorderStates.mockResolvedValue(d1);
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  useServerInfoStore.setState({ info: null });
});

/** Delivers the answers due within `ms`; no poll falls due under 2000. */
const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

/** The page draws the bar once it has its board, and the bar asks for what the
 *  chips show only once it is drawn: one step for each. Fake timers only. */
async function settlePage() {
  await advance(10);
  await advance(10);
}

function mountBoard({
  config = k1(),
  dispatcher = true,
}: { config?: DispatcherConfig | null; dispatcher?: boolean } = {}) {
  const server = createFakeServer({ config });
  server.serve(api);
  useServerInfoStore.setState({ info: { dispatcher_enabled: dispatcher } as ServerInfo });
  render(
    <QueryClientProvider client={newQueryClient()}>
      <BoardView />
    </QueryClientProvider>,
  );
  return server;
}

/** The titles of the columns whose header holds a limit chip, left to right. */
function columnChips() {
  return screen.queryAllByRole("button", { name: /^Dispatch limit for / }).map((chip) => {
    expect(chip.closest("[data-column-header]")).toBeTruthy();
    return /^Dispatch limit for (.+?):/.exec(chip.getAttribute("aria-label")!)![1];
  });
}
const columnChip = (title: string) =>
  screen.getByRole("button", { name: new RegExp(`^Dispatch limit for ${title}:`) });
const findColumnChip = (title: string) =>
  screen.findByRole("button", { name: new RegExp(`^Dispatch limit for ${title}:`) });
const panelChip = () => screen.getByRole("button", { name: /^Global dispatch limit/ });
const described = (el: Element) =>
  document.getElementById(el.getAttribute("aria-describedby") ?? "")?.textContent;
const cardEl = (id: string) =>
  document.querySelector<HTMLElement>(`[data-issue-card][data-issue-id="${id}"]`)!;
const selection = () => screen.queryByTestId("selection")?.textContent ?? null;
const taskPanel = () => screen.queryByRole("complementary", { name: "Task panel" });

describe("which columns have a limit chip", () => {
  beforeEach(() => vi.useFakeTimers());

  it("TC-37 the eligible column and the one with a saved limit", async () => {
    mountBoard({ config: k3() });
    await settlePage();
    expect(screen.getByText("Unmapped")).toBeTruthy();
    expect(columnChips()).toEqual(["ready", "blocked"]);
  });

  it("TC-37 a terminal column with a saved limit too, the unmapped one never", async () => {
    const config = k1();
    config.agent!.max_concurrent_by_state = { blocked: 2, done: 1, __unmapped__: 1 };
    mountBoard({ config });
    await settlePage();
    expect(screen.getByText("Unmapped")).toBeTruthy();
    expect(columnChips()).toEqual(["ready", "blocked", "done"]);
  });

  it.each<TrackerKind>(["github", "forgejo", "gitlab"])(
    "TC-37 none on the %s tracker, where the bar keeps its chip",
    async (kind) => {
      const config = kGL();
      config.tracker.kind = kind;
      config.agent!.max_concurrent_by_state = { blocked: 2 };
      mountBoard({ config });
      await settlePage();
      expect(panelChip().textContent).toContain("Limit 3");
      expect(columnChips()).toEqual([]);
    },
  );

  it("TC-37 none without a saved config, where the bar's chip is unavailable", async () => {
    mountBoard({ config: null });
    await settlePage();
    expect(panelChip().getAttribute("aria-disabled")).toBe("true");
    expect(described(panelChip())).toBe("Save a config in Settings first");
    expect(columnChips()).toEqual([]);
  });

  it("TC-37 names a chip by its header's title and writes under the state's name", async () => {
    native.getBoard.mockResolvedValue({
      ...d1,
      states: [{ name: "ready", display: "To do", eligible: true }],
    });
    const server = mountBoard();
    await settlePage();
    expect(columnChips()).toEqual(["To do"]);

    fireEvent.click(columnChip("To do"));
    fireEvent.click(screen.getByRole("checkbox", { name: "No limit for To do" }));
    fireEvent.click(screen.getByRole("button", { name: "Increase dispatch limit for To do" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply dispatch limit for To do" }));
    await advance(10);
    expect(server.config?.agent?.max_concurrent_by_state).toEqual({ ready: 1 });
  });
});

describe("swimlanes", () => {
  it("TC-38 have no column chips, which the flat view of the same data has", async () => {
    const server = createFakeServer({ config: k3() });
    server.serve(api);
    const client = newQueryClient();
    const noop = () => {};
    const columns = {
      onEditColumn: noop,
      onDeleteColumn: noop,
      onMoveColumn: noop,
      onReorderColumn: noop,
    } as unknown as UseColumnManagementResult;
    const lanes: Lane[] = ["p0", "p1"].map((key) => ({
      key,
      label: key,
      byState: new Map(),
      count: 0,
    }));
    const area = (swimlanes: Lane[] | null) => (
      <QueryClientProvider client={client}>
        <BoardColumnsArea
          board={d1}
          byState={new Map()}
          swimlanes={swimlanes}
          selectedIds={new Set()}
          runningByIssue={new Map()}
          retryingByIssue={new Map()}
          skipByIssue={new Map()}
          dispatcherPaused={false}
          activeLabels={new Set()}
          columns={columns}
          renderColumnLimit={(s) => (
            <ColumnLimitControl name={s.name} label={s.name} eligible={!!s.eligible} />
          )}
          onCreateInColumn={noop}
          onColumnDrop={noop}
          onCardClick={noop}
          onCardDragStart={noop}
          onOpenCard={noop}
          onSelectColumn={noop}
          onLabelToggle={noop}
          onCancelRun={noop}
          onOpenRun={noop}
          onClearSelection={noop}
        />
      </QueryClientProvider>
    );

    const view = render(area(null));
    await findColumnChip("ready");
    expect(columnChips()).toEqual(["ready", "blocked"]);

    view.rerender(area(lanes));
    expect(screen.getAllByText("ready")).toHaveLength(2);
    expect(columnChips()).toEqual([]);
  });
});

describe("cloud mode", () => {
  it("TC-39 has no bar, no chips and asks the dispatcher nothing", async () => {
    vi.useFakeTimers();
    mountBoard({ config: k3(), dispatcher: false });
    await settlePage();
    await advance(5000);

    expect(screen.getByRole("button", { name: "Manage ready column" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Dispatcher settings" })).toBeNull();
    expect(screen.queryAllByRole("button", { name: /dispatch limit/i })).toHaveLength(0);
    for (const [name, call] of Object.entries(api)) expect(call, name).not.toHaveBeenCalled();
  });
});

describe("the chips' events and the board", () => {
  /** Focuses the chip and presses the key, as a keyboard operator does. */
  async function press(user: ReturnType<typeof userEvent.setup>, chip: HTMLElement, key: string) {
    act(() => chip.focus());
    await user.keyboard(key);
  }

  const KEYS = ["{Enter}", " "];

  it("TC-40 Enter and Space on a chip open its popover, not the selected card", async () => {
    const user = userEvent.setup();
    mountBoard();
    await findColumnChip("ready");
    // Ctrl-click selects the card without opening it.
    fireEvent.click(cardEl(alpha.id), { ctrlKey: true });
    expect(selection()).toBe("1 selected");

    for (const chip of [columnChip("ready"), panelChip()]) {
      for (const key of KEYS) {
        await press(user, chip, key);
        expect(await screen.findByRole("dialog")).toBeTruthy();
        expect(taskPanel()).toBeNull();
        await user.keyboard("{Escape}");
        await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
        await waitFor(() => expect(document.activeElement).toBe(chip));
      }
    }
    expect(selection()).toBe("1 selected");

    // The board does hear Enter: away from the chips it opens the selected card.
    act(() => (document.activeElement as HTMLElement).blur());
    await user.keyboard("{Enter}");
    expect(taskPanel()).toBeTruthy();
  });

  it("TC-40 on unavailable chips the keys open nothing at all", async () => {
    const user = userEvent.setup();
    const server = createFakeServer({ config: k1() });
    server.serve(api);
    // The dispatcher's state never arrives: the config is read, nothing can be
    // changed yet.
    server.hold("getStatus");
    useServerInfoStore.setState({ info: { dispatcher_enabled: true } as ServerInfo });
    render(
      <QueryClientProvider client={newQueryClient()}>
        <BoardView />
      </QueryClientProvider>,
    );
    await findColumnChip("ready");
    fireEvent.click(cardEl(alpha.id), { ctrlKey: true });

    for (const chip of [columnChip("ready"), panelChip()]) {
      expect(chip.getAttribute("aria-disabled")).toBe("true");
      for (const key of KEYS) {
        await press(user, chip, key);
        expect(screen.queryByRole("dialog")).toBeNull();
        expect(taskPanel()).toBeNull();
      }
    }
    expect(selection()).toBe("1 selected");
  });

  it("TC-41 clicks on a chip and in its popover keep the cards selected", async () => {
    const user = userEvent.setup();
    const server = mountBoard({ config: k3() });
    await findColumnChip("blocked");
    fireEvent.click(cardEl(alpha.id), { ctrlKey: true });
    fireEvent.click(cardEl(beta.id), { ctrlKey: true });
    expect(selection()).toBe("2 selected");

    async function walk(chip: HTMLElement, subject: string, noLimit: boolean) {
      await user.click(chip);
      const popover = await screen.findByRole("dialog");
      const inside = within(popover);
      const plus = inside.getByRole("button", { name: `Increase ${subject}` });
      await user.click(plus);
      await user.click(plus);
      await user.click(inside.getByRole("button", { name: `Decrease ${subject}` }));
      if (noLimit) {
        await user.click(inside.getByRole("checkbox"));
        await user.click(inside.getByRole("checkbox"));
      }
      await user.click(inside.getByRole("spinbutton"));
      await user.click(inside.getByRole("heading"));
      await user.click(popover);
      expect(selection()).toBe("2 selected");
      await user.click(inside.getByRole("button", { name: `Apply ${subject}` }));
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      expect(selection()).toBe("2 selected");
    }

    await walk(columnChip("blocked"), "dispatch limit for blocked", true);
    await walk(panelChip(), "global dispatch limit", false);
    expect(server.config?.agent?.max_concurrent_by_state).toEqual({ blocked: 3 });
    expect(server.config?.agent?.max_concurrent).toBe(4);

    // A click on the board itself does clear the selection.
    fireEvent.click(screen.getAllByText("No issues")[0]!);
    expect(selection()).toBeNull();
  });

  it("TC-42 nothing drags from a chip or its popover, and the column takes no drop there", async () => {
    mountBoard({ config: k3() });
    const chip = await findColumnChip("blocked");
    const header = chip.closest<HTMLElement>("[data-column-header]")!;
    const transfer = (data: Record<string, string> = {}) => ({
      setData: vi.fn(),
      getData: (type: string) => data[type] ?? "",
      effectAllowed: "",
    });

    const started = transfer();
    fireEvent.dragStart(chip, { dataTransfer: started });
    fireEvent.click(chip);
    const popover = await screen.findByRole("dialog");
    const field = within(popover).getByRole("spinbutton");
    fireEvent.dragStart(field, { dataTransfer: started });
    fireEvent.dragStart(popover, { dataTransfer: started });
    expect(started.setData).not.toHaveBeenCalled();

    const column = () => transfer({ [DRAG_MIME_STATE]: "done" });
    const cards = () => transfer({ [DRAG_MIME_ISSUE_IDS]: JSON.stringify([alpha.id]) });
    for (const data of [column, cards]) {
      fireEvent.dragOver(field, { dataTransfer: data() });
      expect(screen.queryByText("Drop here")).toBeNull();
      fireEvent.drop(field, { dataTransfer: data() });
    }
    await act(async () => {});
    expect(native.reorderStates).not.toHaveBeenCalled();
    expect(native.transitionIssue).not.toHaveBeenCalled();

    // The same data is the column's to take from its header.
    fireEvent.dragStart(header, { dataTransfer: started });
    expect(started.setData).toHaveBeenCalledWith(DRAG_MIME_STATE, "blocked");
    fireEvent.drop(header, { dataTransfer: column() });
    fireEvent.drop(header, { dataTransfer: cards() });
    await waitFor(() =>
      expect(native.reorderStates).toHaveBeenCalledWith(["ready", "review", "done", "blocked"]),
    );
    expect(native.transitionIssue).toHaveBeenCalledWith(alpha.id, "blocked");
  });
});

describe("a save of the Settings form", () => {
  it("TC-43 is on the chips at once, without waiting for a poll", async () => {
    vi.useFakeTimers();
    const server = mountBoard();
    await settlePage();
    expect(panelChip().textContent).toContain("Limit 3");
    expect(columnChip("ready").getAttribute("aria-label")).toBe(
      "Dispatch limit for ready: no limit",
    );

    const saved = k1();
    saved.agent!.max_concurrent = 5;
    saved.agent!.max_concurrent_by_state = { ready: 2 };
    server.config = saved;
    await advance(0);
    expect(panelChip().textContent).toContain("Limit 3");

    fireEvent.click(screen.getByRole("button", { name: "Dispatcher settings" }));
    fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
    await advance(0);
    expect(panelChip().textContent).toContain("Limit 5");
    expect(columnChip("ready").getAttribute("aria-label")).toBe("Dispatch limit for ready: 2");
    // The board itself is read again, as before.
    expect(native.getBoard).toHaveBeenCalledTimes(2);
  });
});
