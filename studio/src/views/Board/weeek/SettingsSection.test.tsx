// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { expectNoViolationsStrict, expectUniqueAccessibleNames, setupMatchMedia } from "@/__tests__/a11y/axeHelpers";
import { ApiError } from "@/api/client";
import * as native from "@/api/native";
import * as api from "@/api/weeek";
import type { WeeekBinding, WeeekStateDocument } from "@/api/weeek";
import { useServerInfoStore } from "@/store/serverInfo";
import { WeeekStatusStore } from "./statusStore";
import { WeeekSyncScreen } from "./index";

// The settings blocks of the WEEEK sync screen: C2 (E1–E5 and the rest of the M
// states with their settings), C4 (the map), C5 (the interval), C6 (the bulk
// import warning), C7 (edits over polls), C8 (the order of answers), C9 (rights),
// C10 (errors by code), C12 (axe, unique names, the first setup by keyboard),
// C14 (the forced-done text and the counter hints), C15 (what the screen
// reaches), and the operator's scenarios (ФТ-2.1, ФТ-3.3, ФТ-3.4, ФТ-4.1).

const h = vi.hoisted(() => ({
  auth: { activeTeam: { team_id: "team-1", team_name: "Platform" }, activeTeamID: "team-1" } as {
    activeTeam: { team_id: string; team_name: string } | undefined;
    activeTeamID: string;
  },
  manages: true,
}));

vi.mock("@/auth/AuthContext", () => ({ useAuth: () => h.auth }));
vi.mock("@/hooks/useCanManageTeam", () => ({ useCanManageTeam: () => h.manages }));
vi.mock("@/api/native", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/native")>();
  return { ...actual, getBoard: vi.fn() };
});
vi.mock("@/api/weeek", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/weeek")>();
  return {
    ...actual,
    getWeeekState: vi.fn(),
    putWeeekToken: vi.fn(),
    listWeeekProjects: vi.fn(),
    listWeeekBoards: vi.fn(),
    listWeeekColumns: vi.fn(),
    createWeeekBinding: vi.fn(),
    replaceWeeekSettings: vi.fn(),
    enableWeeekBinding: vi.fn(),
    disableWeeekBinding: vi.fn(),
    deleteWeeekBinding: vi.fn(),
  };
});

setupMatchMedia();

const get = vi.mocked(api.getWeeekState);
const putToken = vi.mocked(api.putWeeekToken);
const listProjects = vi.mocked(api.listWeeekProjects);
const listBoards = vi.mocked(api.listWeeekBoards);
const listColumns = vi.mocked(api.listWeeekColumns);
const create = vi.mocked(api.createWeeekBinding);
const replace = vi.mocked(api.replaceWeeekSettings);
const enable = vi.mocked(api.enableWeeekBinding);
const disable = vi.mocked(api.disableWeeekBinding);
const remove = vi.mocked(api.deleteWeeekBinding);
const getBoardStates = vi.mocked(native.getBoard);

const STATES: native.NativeState[] = [
  { name: "inbox" },
  { name: "backlog" },
  { name: "ready", display: "Planned" },
  { name: "in_progress" },
  { name: "done", terminal: true },
];
const PROJECTS: api.WeeekProject[] = [
  { id: 101, name: "Platform Delivery" },
  { id: 102, name: "Customer Success" },
];
const BOARDS_101: api.WeeekBoard[] = [
  { id: 202, name: "Sprint board", project_id: 101, is_private: false },
  { id: 203, name: "Backlog board", project_id: 101, is_private: true },
];
const COLUMNS_202: api.WeeekColumn[] = [
  { id: 301, name: "Backlog", board_id: 202 },
  { id: 302, name: "To do", board_id: 202 },
  { id: 304, name: "Done", board_id: 202 },
];
// The other board has a column named like one of the first board's: nothing is matched by name.
const COLUMNS_203: api.WeeekColumn[] = [
  { id: 501, name: "Backlog", board_id: 203 },
  { id: 502, name: "Ideas", board_id: 203 },
];

function binding(over: Partial<WeeekBinding> = {}): WeeekBinding {
  return {
    project_id: 101,
    board_id: 202,
    project_name: "Platform Delivery",
    board_name: "Sprint board",
    mapping: [{ state: "backlog", column_id: 301, column_name: "Backlog" }],
    entry_state: "inbox",
    interval_seconds: 120,
    enabled: true,
    health: "ok",
    failure_streak: 0,
    cards_with_conflict: 0,
    created_at: "2026-11-27T10:00:00.000Z",
    updated_at: "2026-11-27T10:00:00.000Z",
    ...over,
  };
}
function docOf(over: Partial<WeeekBinding> = {}, tokenSet: boolean | null = true): WeeekStateDocument {
  return { token_set: tokenSet, binding: binding(over) };
}
const PASS = {
  started_at: "2026-11-27T11:59:00.000Z",
  finished_at: "2026-11-27T11:59:12.000Z",
  outcome: "ok",
  counters: { created: 4, moved: 3, forced_done: 2, conflicts: 1, refused: 5, errors: 0 },
};

let store: WeeekStatusStore;
let queryClient: QueryClient;
let routerHook: ReturnType<typeof memoryLocation>["hook"];

function tree() {
  return (
    <QueryClientProvider client={queryClient}>
      <Router hook={routerHook}>
        <WeeekSyncScreen store={store} />
      </Router>
    </QueryClientProvider>
  );
}
async function mountWith(doc: WeeekStateDocument) {
  get.mockResolvedValue(doc);
  const view = render(tree());
  await screen.findByRole("region", { name: "WEEEK token" });
  return view;
}

beforeEach(() => {
  for (const fn of [get, putToken, listProjects, listBoards, listColumns, create, replace, enable, disable, remove, getBoardStates]) {
    fn.mockReset();
  }
  h.auth = { activeTeam: { team_id: "team-1", team_name: "Platform" }, activeTeamID: "team-1" };
  h.manages = true;
  useServerInfoStore.setState({ info: { mode: "cloud" } as never, loading: false });
  store = new WeeekStatusStore();
  queryClient = new QueryClient();
  routerHook = memoryLocation({ path: "/board/weeek" }).hook;
  listProjects.mockResolvedValue(PROJECTS);
  listBoards.mockImplementation(async (_key, projectID) => (projectID === 101 ? BOARDS_101 : []));
  listColumns.mockImplementation(async (_key, boardID) =>
    boardID === 202 ? COLUMNS_202 : boardID === 203 ? COLUMNS_203 : [],
  );
  getBoardStates.mockResolvedValue({ states: STATES, updated_at: "2026-11-27T10:00:00.000Z" });
  vi.setSystemTime(new Date("2026-11-27T12:00:00.000Z"));
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  localStorage.clear();
  sessionStorage.clear();
});

// --- helpers ------------------------------------------------------------------------------

const projectField = () => screen.getByLabelText("Project") as HTMLSelectElement;
const boardField = () => screen.getByLabelText("Board") as HTMLSelectElement;
const entryField = () => screen.getByLabelText("Entry state for new cards") as HTMLSelectElement;
const intervalField = () => screen.getByLabelText("Check WEEEK every") as HTMLSelectElement;
const saveButton = () => screen.getByRole("button", { name: "Save settings" }) as HTMLButtonElement;
const button = (name: string) => screen.getByRole("button", { name }) as HTMLButtonElement;
const rowGroup = (n: number) => screen.getByRole("group", { name: `Row ${n}` });
const stateOf = (group: HTMLElement) => within(group).getByLabelText("iterion state") as HTMLSelectElement;
const columnOf = (group: HTMLElement) => within(group).getByLabelText("WEEEK column") as HTMLSelectElement;
const change = (el: HTMLElement, value: string) => fireEvent.change(el, { target: { value } });
const dialog = () => within(screen.getByRole("dialog"));
const actions = () => within(screen.getByRole("region", { name: "Actions" }));

/** "Edit settings", then waits until the lists are in and the map is editable. */
async function openEdit() {
  fireEvent.click(button("Edit settings"));
  await screen.findByRole("button", { name: "Add row" });
}

/** Adds a row and fills it. */
async function addRow(n: number, state: string, column: string) {
  fireEvent.click(button("Add row"));
  const group = await screen.findByRole("group", { name: `Row ${n}` });
  if (state) change(stateOf(group), state);
  if (column) change(columnOf(group), column);
  return group;
}

// =============================================================================================
describe("the settings blocks in view mode (C2: M3–M9, V2)", () => {
  it("summarises the saved settings: project → board, the rows, the entry state and the interval", async () => {
    await mountWith(
      docOf({
        interval_seconds: 300,
        mapping: [
          { state: "backlog", column_id: 301, column_name: "Backlog" },
          { state: "done", column_id: 304, column_name: "Done" },
        ],
      }),
    );
    expect(screen.getByTestId("weeek-address-summary").textContent).toBe("Platform Delivery → Sprint board");
    const map = screen.getByRole("region", { name: "Column map" });
    expect(within(map).getByText("backlog")).toBeTruthy();
    expect(within(map).getByText("Backlog")).toBeTruthy();
    expect(within(map).getByText("Done")).toBeTruthy();
    const entry = screen.getByRole("region", { name: "Entry state and interval" });
    expect(within(entry).getByText("inbox")).toBeTruthy();
    expect(within(entry).getByText("5 minutes")).toBeTruthy();
  });

  it("falls back to 'Project #id', 'Board #id' and 'Column #id' when the names were not recorded", async () => {
    await mountWith(
      docOf({
        project_name: undefined,
        board_name: undefined,
        mapping: [{ state: "backlog", column_id: 301 }],
      }),
    );
    expect(screen.getByTestId("weeek-address-summary").textContent).toBe("Project #101 → Board #202");
    expect(within(screen.getByRole("region", { name: "Column map" })).getByText("Column #301")).toBeTruthy();
  });

  it("marks the completion row, and says so when no row is mapped to done", async () => {
    await mountWith(
      docOf({
        mapping: [
          { state: "backlog", column_id: 301, column_name: "Backlog" },
          { state: "done", column_id: 304, column_name: "Done" },
        ],
      }),
    );
    expect(screen.getAllByText("Completion column")).toHaveLength(1);
    expect(screen.queryByText(/No column is mapped to done/)).toBeNull();
    cleanup();
    store = new WeeekStatusStore();
    await mountWith(docOf());
    expect(screen.queryByText("Completion column")).toBeNull();
    expect(screen.getByText(/No column is mapped to done/)).toBeTruthy();
  });

  it("says that an empty map is empty, and that it is allowed", async () => {
    await mountWith(docOf({ mapping: [] }));
    expect(screen.getByText(/The map is empty: tasks are imported/)).toBeTruthy();
    expect(screen.queryByText(/No column is mapped to done/)).toBeNull();
  });

  it("marks a row whose column is gone from WEEEK and one whose state is gone, each with its count", async () => {
    await mountWith(
      docOf({
        mapping: [
          { state: "review", column_id: 7, column_name: "QA" },
          { state: "blocked", column_id: 8, column_name: "Stuck" },
        ],
        degraded: {
          rows: [
            { state: "review", column_id: 7, column_name: "QA", reason: "column_missing", affected: 3 },
            { state: "blocked", column_id: 8, column_name: "Stuck", reason: "state_missing", affected: 2 },
          ],
        },
      }),
    );
    const map = screen.getByRole("region", { name: "Column map" });
    expect(within(map).getByText("column missing in WEEEK · 3")).toBeTruthy();
    expect(within(map).getByText("state not on the native board · 2")).toBeTruthy();
  });

  it("marks an entry state that is not on the board (degradation) next to its value", async () => {
    await mountWith(docOf({ entry_state: "archived", degraded: { entry: { reason: "state_missing" } } }));
    const entry = screen.getByRole("region", { name: "Entry state and interval" });
    expect(within(entry).getByText("archived")).toBeTruthy();
    expect(within(entry).getByText("not on the native board")).toBeTruthy();
  });

  it("shows a saved interval outside the set as it is", async () => {
    await mountWith(docOf({ interval_seconds: 90 }));
    expect(within(screen.getByRole("region", { name: "Entry state and interval" })).getByText("90 s (current)")).toBeTruthy();
  });

  it("offers 'Edit settings', 'Disable sync' and 'Remove binding…' for an enabled binding, no 'Enable sync'", async () => {
    await mountWith(docOf({ health: "ok" }));
    expect(button("Edit settings")).toBeTruthy();
    expect(button("Disable sync")).toBeTruthy();
    expect(button("Remove binding…")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Enable sync" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Save settings" })).toBeNull();
  });

  it("offers 'Enable sync' (and not 'Disable sync') for a disabled binding", async () => {
    await mountWith(docOf({ enabled: false, health: "disabled" }));
    expect(button("Enable sync")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Disable sync" })).toBeNull();
  });

  it("reads no list on open and while polling: no R3–R5 and no read of the native board", async () => {
    await mountWith(docOf());
    await act(async () => {
      await store.read();
      await store.read();
    });
    expect(listProjects).not.toHaveBeenCalled();
    expect(listBoards).not.toHaveBeenCalled();
    expect(listColumns).not.toHaveBeenCalled();
    expect(getBoardStates).not.toHaveBeenCalled();
  });

  it("V2: a member sees the summaries of address, map, entry state and interval, with no control", async () => {
    h.manages = false;
    await mountWith(docOf({ interval_seconds: 300, last_pass: PASS }));
    expect(screen.getByTestId("weeek-address-summary")).toBeTruthy();
    expect(screen.getByRole("region", { name: "Column map" })).toBeTruthy();
    expect(screen.getByRole("region", { name: "Entry state and interval" })).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Actions" })).toBeNull();
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByRole("combobox")).toBeNull();
  });

  it("V1: a member of a team with no binding sees no settings block", async () => {
    h.manages = false;
    await mountWith({ token_set: false, binding: null });
    expect(screen.queryByRole("region", { name: "Project and board" })).toBeNull();
    expect(screen.queryByRole("region", { name: "Column map" })).toBeNull();
  });

  it("M1: the three settings blocks are locked with 'Save a token to load projects.' and offer no control", async () => {
    await mountWith({ token_set: false, binding: null });
    for (const name of ["Project and board", "Column map", "Entry state and interval"]) {
      const region = screen.getByRole("region", { name });
      expect(within(region).getByText("Save a token to load projects.")).toBeTruthy();
    }
    expect(screen.queryByRole("combobox")).toBeNull();
    expect(screen.queryByRole("button", { name: "Create binding" })).toBeNull();
    expect(getBoardStates).not.toHaveBeenCalled();
  });
});

// =============================================================================================
describe("the forced-done text and the counter hints (C14)", () => {
  it("shows the whole rule in the map block, always visible, in view mode", async () => {
    await mountWith(docOf());
    const block = screen.getByTestId("weeek-forced-done");
    expect(block.textContent).toContain("Done in WEEEK first.");
    expect(block.textContent).toContain("the card is force-closed: it moves to done with the reason weeek_completed");
    expect(block.textContent).toContain("To put the card back to work, reopen it in iterion.");
  });

  it("shows the same text in edit mode", async () => {
    await mountWith(docOf());
    await openEdit();
    expect(screen.getByTestId("weeek-forced-done").textContent).toContain("Done in WEEEK first.");
  });

  it("puts the short hint at the 'Force-closed' counter, with a link to the text; the link moves focus and leaves the address alone", async () => {
    await mountWith(docOf({ last_pass: PASS }));
    const dt = screen.getByText("Force-closed", { selector: "dt" });
    const group = dt.parentElement as HTMLElement;
    expect(within(group).getByText("Cards closed because the task was completed in WEEEK first.")).toBeTruthy();
    const link = within(group).getByRole("link", { name: "Details" });
    const before = window.location.href;
    fireEvent.click(link);
    expect(document.activeElement).toBe(screen.getByTestId("weeek-forced-done"));
    expect(window.location.href).toBe(before);
  });

  it("puts the other two counter hints where the spec has them, and a 'Details' link only at 'Force-closed'", async () => {
    await mountWith(docOf({ last_pass: PASS }));
    expect(screen.getByText("Both sides moved since the last pass; the newer change won.")).toBeTruthy();
    expect(screen.getAllByRole("link", { name: "Details" })).toHaveLength(1);
  });
});

// =============================================================================================
describe("entering the form (E1) and the lists", () => {
  it("'Edit settings' reads the projects, the boards of the saved project, the columns of the saved board and the board's states", async () => {
    await mountWith(docOf());
    await openEdit();
    expect(listProjects).toHaveBeenCalledWith("team-1");
    expect(listBoards).toHaveBeenCalledWith("team-1", 101);
    expect(listColumns).toHaveBeenCalledWith("team-1", 202);
    expect(getBoardStates).toHaveBeenCalledTimes(1);
  });

  it("shows the saved values in the fields", async () => {
    await mountWith(docOf({ interval_seconds: 300, entry_state: "ready" }));
    await openEdit();
    expect(projectField().value).toBe("101");
    expect(boardField().value).toBe("202");
    expect(stateOf(rowGroup(1)).value).toBe("backlog");
    expect(columnOf(rowGroup(1)).value).toBe("301");
    expect(entryField().value).toBe("ready");
    expect(intervalField().value).toBe("300");
  });

  it("reads the lists again on every entry: nothing is cached between entries", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(button("Cancel"));
    await screen.findByRole("button", { name: "Edit settings" });
    await openEdit();
    expect(listProjects).toHaveBeenCalledTimes(2);
    expect(listColumns).toHaveBeenCalledTimes(2);
    expect(getBoardStates).toHaveBeenCalledTimes(2);
  });

  it("keeps a saved project that WEEEK no longer lists selected and marks it 'not found in WEEEK'", async () => {
    listProjects.mockResolvedValue([PROJECTS[1]!]);
    await mountWith(docOf());
    await openEdit();
    expect(projectField().value).toBe("101");
    expect(within(projectField()).getByText("Platform Delivery (not found in WEEEK)")).toBeTruthy();
    expect(screen.getByText("not found in WEEEK")).toBeTruthy();
    expect(projectField().getAttribute("aria-invalid")).toBe("true");
  });

  it("keeps a saved board that is no longer in the project selected and marks it", async () => {
    listBoards.mockResolvedValue([BOARDS_101[1]!]);
    await mountWith(docOf());
    await openEdit();
    expect(boardField().value).toBe("202");
    expect(within(boardField()).getByText("Sprint board (not found in WEEEK)")).toBeTruthy();
  });

  it("marks private boards", async () => {
    await mountWith(docOf());
    await openEdit();
    expect(within(boardField()).getByText("Backlog board (private)")).toBeTruthy();
  });

  it("shows the explaining text for an empty list of projects", async () => {
    listProjects.mockResolvedValue([]);
    await mountWith(docOf());
    await openEdit();
    expect(screen.getByText("The token's creator sees no projects in WEEEK.")).toBeTruthy();
  });

  it("shows the explaining text for a project with no boards", async () => {
    listBoards.mockResolvedValue([]);
    await mountWith(docOf());
    await openEdit();
    expect(screen.getByText("This project has no boards visible to the token's creator.")).toBeTruthy();
  });

  it("a failed list shows its own error with 'Retry' and the others keep working; Retry reads that list only", async () => {
    listProjects.mockRejectedValueOnce(new ApiError(422, "API error 422: x", "token_rejected"));
    await mountWith(docOf());
    fireEvent.click(button("Edit settings"));
    expect(await screen.findByText("The list could not be loaded.")).toBeTruthy();
    expect(screen.getByText(/Token not accepted\. WEEEK did not accept the token/)).toBeTruthy();
    // the boards and the columns of the saved choices were read all the same
    await screen.findByRole("button", { name: "Add row" });
    expect(boardField().value).toBe("202");
    listProjects.mockClear();
    fireEvent.click(button("Retry"));
    await waitFor(() => expect(listProjects).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.queryByText("The list could not be loaded.")).toBeNull());
    expect(listBoards).toHaveBeenCalledTimes(1);
  });

  it("does not retry a failed list by itself", async () => {
    listBoards.mockRejectedValue(new ApiError(404, "API error 404: x", "weeek_not_found"));
    await mountWith(docOf());
    fireEvent.click(button("Edit settings"));
    expect(await screen.findByText("Not found. WEEEK has no such project or board.")).toBeTruthy();
    await act(async () => {
      await Promise.resolve();
    });
    expect(listBoards).toHaveBeenCalledTimes(1);
  });

  it("when the states of the native board cannot be read, blocks the map and the entry state with 'Retry'", async () => {
    getBoardStates.mockRejectedValueOnce(new Error("boom"));
    await mountWith(docOf());
    fireEvent.click(button("Edit settings"));
    expect(await screen.findByText(/The states of the native board could not be read/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Add row" })).toBeNull();
    expect(entryField().disabled).toBe(true);
    fireEvent.click(button("Retry"));
    expect(await screen.findByRole("button", { name: "Add row" })).toBeTruthy();
    expect(entryField().disabled).toBe(false);
    expect(getBoardStates).toHaveBeenCalledTimes(2);
  });

  it("when the columns cannot be read, shows the map for viewing only with 'Retry'; the interval can still be saved and the map goes unchanged", async () => {
    listColumns.mockRejectedValueOnce(new ApiError(502, "API error 502: x", "weeek_unavailable"));
    await mountWith(docOf());
    fireEvent.click(button("Edit settings"));
    expect(await screen.findByText("The list could not be loaded.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Add row" })).toBeNull();
    expect(screen.queryByRole("group", { name: "Row 1" })).toBeNull();
    await waitFor(() => expect(entryField().disabled).toBe(false));
    change(intervalField(), "300");
    replace.mockResolvedValue(docOf({ interval_seconds: 300 }));
    fireEvent.click(saveButton());
    await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
    expect(replace.mock.calls[0]![1].mapping).toEqual([{ state: "backlog", column_id: 301 }]);
  });
});

// =============================================================================================
describe("the map in the form (C4)", () => {
  it("'Save settings' is unavailable without edits and becomes available with one; an edit put back is no edit", async () => {
    await mountWith(docOf());
    await openEdit();
    expect(saveButton().disabled).toBe(true);
    change(intervalField(), "300");
    expect(saveButton().disabled).toBe(false);
    change(intervalField(), "120");
    expect(saveButton().disabled).toBe(true);
  });

  it("marks BOTH rows when a state is chosen twice, blocks saving, and clears the mark when fixed", async () => {
    await mountWith(docOf());
    await openEdit();
    await addRow(2, "backlog", "302");
    const first = rowGroup(1);
    const second = rowGroup(2);
    expect(within(first).getByText("State backlog is already mapped to column To do.")).toBeTruthy();
    expect(within(second).getByText("State backlog is already mapped to column Backlog.")).toBeTruthy();
    expect(stateOf(first).getAttribute("aria-invalid")).toBe("true");
    expect(stateOf(second).getAttribute("aria-invalid")).toBe("true");
    expect(stateOf(second).getAttribute("aria-describedby")).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
    change(stateOf(second), "ready");
    expect(screen.queryByText(/is already mapped to column/)).toBeNull();
    expect(saveButton().disabled).toBe(false);
  });

  it("marks BOTH rows when a column is chosen twice and blocks saving", async () => {
    await mountWith(docOf());
    await openEdit();
    await addRow(2, "ready", "301");
    expect(within(rowGroup(1)).getByText("Column Backlog is already mapped to state ready.")).toBeTruthy();
    expect(within(rowGroup(2)).getByText("Column Backlog is already mapped to state backlog.")).toBeTruthy();
    expect(columnOf(rowGroup(2)).getAttribute("aria-invalid")).toBe("true");
    expect(saveButton().disabled).toBe(true);
  });

  it("does not disable a taken value in the lists: the violation is explained, not forbidden", async () => {
    await mountWith(docOf());
    await openEdit();
    await addRow(2, "", "");
    const taken = within(stateOf(rowGroup(2))).getByRole("option", { name: "backlog" }) as HTMLOptionElement;
    expect(taken.disabled).toBe(false);
  });

  it("calls a row with one side chosen incomplete, blocks saving, and the row can be removed", async () => {
    await mountWith(docOf());
    await openEdit();
    await addRow(2, "ready", "");
    expect(within(rowGroup(2)).getByText("Choose both a state and a column, or remove the row.")).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
    fireEvent.click(button("Remove row ready ↔ —"));
    expect(screen.queryByRole("group", { name: "Row 2" })).toBeNull();
    expect(screen.queryByText(/Choose both a state and a column/)).toBeNull();
  });

  it("allows an empty map: removing the last row enables saving and the map goes empty to the server", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(button("Remove row backlog ↔ Backlog"));
    expect(screen.getByText(/The map is empty: tasks are imported/)).toBeTruthy();
    expect(saveButton().disabled).toBe(false);
    replace.mockResolvedValue(docOf({ mapping: [] }));
    fireEvent.click(saveButton());
    await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
    expect(replace.mock.calls[0]![1].mapping).toEqual([]);
    // the address did not change: no dialog
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("names every remove button by its row's state and column, so the buttons differ", async () => {
    await mountWith(docOf());
    await openEdit();
    await addRow(2, "ready", "302");
    expect(button("Remove row backlog ↔ Backlog")).toBeTruthy();
    expect(button("Remove row ready ↔ To do")).toBeTruthy();
  });

  it("sends the rows in the order shown, without gaps, and no names", async () => {
    await mountWith(docOf());
    await openEdit();
    await addRow(2, "ready", "302");
    await addRow(3, "done", "304");
    replace.mockResolvedValue(docOf());
    fireEvent.click(saveButton());
    await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
    expect(replace).toHaveBeenCalledWith("team-1", {
      project_id: 101,
      board_id: 202,
      mapping: [
        { state: "backlog", column_id: 301 },
        { state: "ready", column_id: 302 },
        { state: "done", column_id: 304 },
      ],
      entry_state: "inbox",
      interval_seconds: 120,
    });
  });

  it("'Add row' adds an empty row and puts focus on its state list", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(button("Add row"));
    const group = await screen.findByRole("group", { name: "Row 2" });
    expect(stateOf(group).value).toBe("");
    expect(columnOf(group).value).toBe("");
    expect(document.activeElement).toBe(stateOf(group));
  });

  it("lists the states in the board's order with display names and marks the terminal state", async () => {
    await mountWith(docOf());
    await openEdit();
    const options = within(stateOf(rowGroup(1)))
      .getAllByRole("option")
      .map((o) => o.textContent);
    expect(options).toEqual(["Choose…", "inbox", "backlog", "Planned (ready)", "in_progress", "done · terminal"]);
  });

  it("marks the completion row with its hint, and shows the 'no done' note when there is none", async () => {
    await mountWith(docOf());
    await openEdit();
    expect(screen.getByText(/No column is mapped to done/)).toBeTruthy();
    await addRow(2, "done", "304");
    expect(within(rowGroup(2)).getByText("Completion column")).toBeTruthy();
    expect(within(rowGroup(2)).getByText(/Tasks lying in this column count as done in WEEEK/)).toBeTruthy();
    expect(screen.queryByText(/No column is mapped to done/)).toBeNull();
  });

  it("lists the states without a column and the columns without a state, with the inert hint", async () => {
    await mountWith(docOf());
    await openEdit();
    const states = screen.getByText("States without a column").parentElement as HTMLElement;
    expect(within(states).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "inbox",
      "ready",
      "in_progress",
      "done",
    ]);
    const columns = screen.getByText("Columns without a state").parentElement as HTMLElement;
    expect(within(columns).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["To do", "Done"]);
    expect(screen.getByText(/Unmapped states and columns are inert/)).toBeTruthy();
    await addRow(2, "ready", "302");
    expect(within(screen.getByText("States without a column").parentElement as HTMLElement).queryByText("ready")).toBeNull();
    expect(within(screen.getByText("Columns without a state").parentElement as HTMLElement).queryByText("To do")).toBeNull();
  });

  it("keeps a row whose state or column is gone, marked, and does not drop or retarget it", async () => {
    await mountWith(
      docOf({
        mapping: [
          { state: "review", column_id: 7, column_name: "QA" },
          { state: "backlog", column_id: 301, column_name: "Backlog" },
        ],
      }),
    );
    await openEdit();
    expect(stateOf(rowGroup(1)).value).toBe("review");
    expect(within(stateOf(rowGroup(1))).getByText("review (state not on the native board)")).toBeTruthy();
    expect(columnOf(rowGroup(1)).value).toBe("7");
    expect(within(columnOf(rowGroup(1))).getByText("QA (not found in WEEEK)")).toBeTruthy();
  });

  it("on a board change keeps the rows and their states but clears every column, and never matches by name", async () => {
    await mountWith(docOf());
    await openEdit();
    change(boardField(), "203");
    await waitFor(() => expect(listColumns).toHaveBeenCalledWith("team-1", 203));
    const group = await screen.findByRole("group", { name: "Row 1" });
    expect(stateOf(group).value).toBe("backlog");
    // the new board has a column named "Backlog" (501): it is NOT chosen for the row
    expect(columnOf(group).value).toBe("");
    expect(within(group).getByText("Choose both a state and a column, or remove the row.")).toBeTruthy();
    expect(screen.getByText(/The map belongs to the previous board\./)).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
  });

  it("on a project change clears the board and the columns too", async () => {
    await mountWith(docOf());
    await openEdit();
    change(projectField(), "102");
    expect(boardField().value).toBe("");
    expect(saveButton().disabled).toBe(true);
    await waitFor(() => expect(listBoards).toHaveBeenCalledWith("team-1", 102));
    expect(screen.getByText("This project has no boards visible to the token's creator.")).toBeTruthy();
  });

  it("lists the rows' problems by the server's index: mapping[1] is row 2", async () => {
    await mountWith(docOf());
    await openEdit();
    await addRow(2, "ready", "302");
    replace.mockRejectedValue(
      new ApiError(400, "API error 400: x", "validation_failed", "the settings are invalid: 1 violation", {
        violations: [{ code: "column_not_on_board", field: "mapping[1].column_id", message: "column 302 is not on board 202" }],
      }),
    );
    fireEvent.click(saveButton());
    expect(await screen.findByText("Column To do is not on the selected board.")).toBeTruthy();
    expect(within(rowGroup(2)).getByText("Column To do is not on the selected board.")).toBeTruthy();
    expect(within(rowGroup(1)).queryByText(/is not on the selected board/)).toBeNull();
    // editing the row drops its stale problem
    change(columnOf(rowGroup(2)), "304");
    expect(screen.queryByText("Column To do is not on the selected board.")).toBeNull();
  });
});

// =============================================================================================
describe("the entry state and the interval (C5)", () => {
  it("offers exactly the set of 1, 2, 5, 15, 30 and 60 minutes, none below the floor of 60 seconds", async () => {
    await mountWith(docOf());
    await openEdit();
    const options = Array.from(intervalField().options);
    expect(options.map((o) => o.value)).toEqual(["60", "120", "300", "900", "1800", "3600"]);
    expect(options.map((o) => o.textContent)).toEqual([
      "1 minute (minimum)",
      "2 minutes (default)",
      "5 minutes",
      "15 minutes",
      "30 minutes",
      "60 minutes",
    ]);
    expect(options.every((o) => Number(o.value) >= 60)).toBe(true);
  });

  it("keeps a saved value outside the set: first option, selected, and sent unchanged by an unrelated save", async () => {
    await mountWith(docOf({ interval_seconds: 90 }));
    await openEdit();
    expect(intervalField().value).toBe("90");
    expect(intervalField().options[0]!.textContent).toBe("90 s (current)");
    await addRow(2, "ready", "302");
    replace.mockResolvedValue(docOf({ interval_seconds: 90 }));
    fireEvent.click(saveButton());
    await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
    expect(replace.mock.calls[0]![1].interval_seconds).toBe(90);
  });

  it("drops the 'current' option once the operator picks a value of the set", async () => {
    await mountWith(docOf({ interval_seconds: 90 }));
    await openEdit();
    change(intervalField(), "300");
    expect(intervalField().value).toBe("300");
    expect(saveButton().disabled).toBe(false);
  });

  it("shows the hint of the interval and of the entry state as the fields' descriptions", async () => {
    await mountWith(docOf());
    await openEdit();
    const intervalHint = screen.getByText(/A change on one side reaches the other at the next pass/);
    expect(intervalField().getAttribute("aria-describedby")).toContain(intervalHint.id);
    const entryHint = screen.getByText(/Cards created from new WEEEK tasks start here/);
    expect(entryField().getAttribute("aria-describedby")).toContain(entryHint.id);
  });

  it("shows a note, and does not block saving, when a terminal state is chosen as the entry state", async () => {
    await mountWith(docOf());
    await openEdit();
    change(entryField(), "done");
    expect(screen.getByText("done is a terminal state: new cards start there and leave it only by a reopen.")).toBeTruthy();
    expect(saveButton().disabled).toBe(false);
  });

  it("keeps a saved entry state that is not on the board selected and marked", async () => {
    await mountWith(docOf({ entry_state: "archived" }));
    await openEdit();
    expect(entryField().value).toBe("archived");
    expect(within(entryField()).getByText("archived (not on the native board)")).toBeTruthy();
    expect(screen.getAllByText("not on the native board").length).toBeGreaterThan(0);
  });

  it("shows a violation of the interval at its field and drops it when the field is edited", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "60");
    replace.mockRejectedValue(
      new ApiError(400, "API error 400: x", "validation_failed", "x", {
        violations: [{ code: "interval_too_long", field: "interval_seconds", message: "interval too long" }],
      }),
    );
    fireEvent.click(saveButton());
    const text = await screen.findByText("The interval is above the server limit of 315360000 seconds.");
    expect(intervalField().closest("div.space-y-1")?.contains(text)).toBe(true);
    expect(intervalField().getAttribute("aria-invalid")).toBe("true");
    change(intervalField(), "300");
    expect(screen.queryByText("The interval is above the server limit of 315360000 seconds.")).toBeNull();
  });
});

// =============================================================================================
describe("the bulk import warning and the other confirmations (C6, D1–D5)", () => {
  async function pickAnotherBoardAndClearTheMap() {
    await mountWith(docOf());
    await openEdit();
    change(boardField(), "203");
    await screen.findByRole("group", { name: "Row 1" });
    fireEvent.click(button("Remove row backlog ↔ —"));
    await waitFor(() => expect(saveButton().disabled).toBe(false));
  }

  it("D2: saving a changed board asks first, names the board, and cancelling sends nothing and keeps the form", async () => {
    await pickAnotherBoardAndClearTheMap();
    fireEvent.click(saveButton());
    expect(await screen.findByText("Create cards from every open task on this board?")).toBeTruthy();
    const d = dialog();
    expect(d.getByText(/You are switching to board «Backlog board»\. Cards of the previous board stay on the native board/)).toBeTruthy();
    expect(d.getByText(/a task that is on both boards gets a second card/)).toBeTruthy();
    expect(d.getByText(/The sync writes to WEEEK on behalf of the token's creator/)).toBeTruthy();
    fireEvent.click(d.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(replace).not.toHaveBeenCalled();
    expect(boardField().value).toBe("203");
    expect(saveButton().disabled).toBe(false);
  });

  it("D2: confirming sends R7 with the new address", async () => {
    await pickAnotherBoardAndClearTheMap();
    replace.mockResolvedValue(docOf({ board_id: 203, board_name: "Backlog board", mapping: [] }));
    fireEvent.click(saveButton());
    fireEvent.click(await within(await screen.findByRole("dialog")).findByRole("button", { name: "Save and continue" }));
    await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
    expect(replace.mock.calls[0]![1]).toMatchObject({ project_id: 101, board_id: 203, mapping: [] });
  });

  it("D2: a change of the project alone warns too, naming the new board", async () => {
    listBoards.mockImplementation(async (_key, projectID) =>
      projectID === 101
        ? BOARDS_101
        : projectID === 102
          ? [{ id: 210, name: "Support board", project_id: 102, is_private: false }]
          : [],
    );
    await mountWith(docOf());
    await openEdit();
    change(projectField(), "102");
    await screen.findByRole("option", { name: "Support board" });
    change(boardField(), "210");
    await waitFor(() => expect(listColumns).toHaveBeenCalledWith("team-1", 210));
    await screen.findByRole("group", { name: "Row 1" });
    fireEvent.click(button("Remove row backlog ↔ —"));
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    fireEvent.click(saveButton());
    expect(await screen.findByText("Create cards from every open task on this board?")).toBeTruthy();
    expect(dialog().getByText(/You are switching to board «Support board»/)).toBeTruthy();
    expect(replace).not.toHaveBeenCalled();
  });

  it("an ordinary edit (map, entry state, interval) saves with no dialog", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    replace.mockResolvedValue(docOf({ interval_seconds: 300 }));
    fireEvent.click(saveButton());
    await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(await screen.findByText("Settings saved. They apply from the next pass.")).toBeTruthy();
  });

  it("D1: the first enable (no pass yet) asks first and names the board and the entry state; cancelling sends nothing", async () => {
    await mountWith(docOf({ enabled: false, health: "disabled" }));
    fireEvent.click(button("Enable sync"));
    expect(await screen.findByText("Create cards from every open task on this board?")).toBeTruthy();
    const d = dialog();
    expect(d.getByText(/The first pass creates a card in inbox for every unfinished task of board «Sprint board», subtasks included/)).toBeTruthy();
    expect(d.getByText(/There is no preview/)).toBeTruthy();
    fireEvent.click(d.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(enable).not.toHaveBeenCalled();
  });

  it("D1: confirming sends R8 and shows the answer's reading", async () => {
    await mountWith(docOf({ enabled: false, health: "disabled" }));
    enable.mockResolvedValue(docOf({ health: "waiting" }));
    fireEvent.click(button("Enable sync"));
    fireEvent.click(await within(await screen.findByRole("dialog")).findByRole("button", { name: "Enable" }));
    await waitFor(() => expect(enable).toHaveBeenCalledWith("team-1"));
    await waitFor(() => expect(screen.getByTestId("weeek-reading").textContent).toContain("Waiting for a pass"));
  });

  it("enables again with no warning once a pass exists", async () => {
    await mountWith(docOf({ enabled: false, health: "disabled", last_pass: PASS }));
    enable.mockResolvedValue(docOf({ health: "waiting" }));
    fireEvent.click(button("Enable sync"));
    await waitFor(() => expect(enable).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("'Disable sync' asks nothing and sends R9", async () => {
    await mountWith(docOf({ health: "ok", last_pass: PASS }));
    disable.mockResolvedValue(docOf({ enabled: false, health: "disabled", last_pass: PASS }));
    fireEvent.click(button("Disable sync"));
    await waitFor(() => expect(disable).toHaveBeenCalledWith("team-1"));
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(screen.getByTestId("weeek-reading").textContent).toContain("Off"));
    expect(button("Enable sync")).toBeTruthy();
  });

  it("D5: 'Cancel' with edits asks 'Discard unsaved changes?'; keeping them leaves the form as it is", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    fireEvent.click(button("Cancel"));
    expect(await screen.findByText("Discard unsaved changes?")).toBeTruthy();
    const d = dialog();
    fireEvent.click(d.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(intervalField().value).toBe("300");
  });

  it("D5: discarding leaves the form, drops the edits and sends nothing", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    fireEvent.click(button("Cancel"));
    fireEvent.click(await within(await screen.findByRole("dialog")).findByRole("button", { name: "Discard" }));
    await screen.findByRole("button", { name: "Edit settings" });
    expect(replace).not.toHaveBeenCalled();
    await openEdit();
    expect(intervalField().value).toBe("120");
  });

  it("'Cancel' without edits leaves at once, with no question", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(button("Cancel"));
    await screen.findByRole("button", { name: "Edit settings" });
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("D3: 'Remove binding…' asks, naming what goes and what stays; cancelling sends nothing", async () => {
    await mountWith(docOf());
    fireEvent.click(button("Remove binding…"));
    expect(await screen.findByText("Remove the WEEEK binding?")).toBeTruthy();
    const d = dialog();
    expect(d.getByText(/The binding and the saved token are deleted and the sync stops\. Cards and their links to WEEEK tasks stay on the board/)).toBeTruthy();
    fireEvent.click(d.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(remove).not.toHaveBeenCalled();
  });

  it("D3: confirming sends R10 and the page returns to the first setup with no 'removed elsewhere' notice", async () => {
    await mountWith(docOf());
    remove.mockResolvedValue(undefined);
    get.mockResolvedValue({ token_set: false, binding: null });
    fireEvent.click(button("Remove binding…"));
    fireEvent.click(await within(await screen.findByRole("dialog")).findByRole("button", { name: "Remove binding" }));
    await waitFor(() => expect(remove).toHaveBeenCalledWith("team-1"));
    expect(await screen.findByText("No token is saved.")).toBeTruthy();
    expect(screen.queryByText("The WEEEK binding was removed by someone else.")).toBeNull();
    expect(screen.queryByRole("region", { name: "Status" })).toBeNull();
    expect(within(screen.getByRole("region", { name: "Project and board" })).getByText("Save a token to load projects.")).toBeTruthy();
  });
});

// =============================================================================================
describe("unavailable buttons and their reasons", () => {
  it("'Enable sync' without a token is unavailable and says why; with an unknown token flag it is available", async () => {
    await mountWith(docOf({ enabled: false, health: "disabled" }, false));
    expect(button("Enable sync").disabled).toBe(true);
    expect(screen.getByText("Save a token first.")).toBeTruthy();
    expect(button("Enable sync").getAttribute("aria-describedby")).toBeTruthy();
    cleanup();
    store = new WeeekStatusStore();
    await mountWith(docOf({ enabled: false, health: "disabled" }, null));
    expect(button("Enable sync").disabled).toBe(false);
  });

  it("with unsaved edits 'Disable sync' and 'Resume sync' are unavailable and say why", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "write_unconfirmed" } }));
    await openEdit();
    expect(button("Disable sync").disabled).toBe(false);
    expect(button("Resume sync").disabled).toBe(false);
    change(intervalField(), "300");
    expect(button("Disable sync").disabled).toBe(true);
    expect(button("Resume sync").disabled).toBe(true);
    expect(screen.getAllByText("Save or cancel the changes first.").length).toBeGreaterThan(0);
    expect(button("Resume sync").getAttribute("aria-describedby")).toBeTruthy();
    expect(button("Disable sync").getAttribute("aria-describedby")).toBeTruthy();
  });

  it("with unsaved edits 'Enable sync' of a disabled binding is unavailable too", async () => {
    await mountWith(docOf({ enabled: false, health: "disabled" }));
    await openEdit();
    change(intervalField(), "300");
    expect(button("Enable sync").disabled).toBe(true);
    expect(screen.getByText("Save or cancel the changes first.")).toBeTruthy();
  });

  it("blocks every button of the block and the fields while a save runs, and shows progress on 'Save settings'", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    let release!: (d: WeeekStateDocument) => void;
    replace.mockReturnValue(
      new Promise<WeeekStateDocument>((r) => {
        release = r;
      }),
    );
    fireEvent.click(saveButton());
    await waitFor(() => expect(saveButton().disabled).toBe(true));
    expect(button("Cancel").disabled).toBe(true);
    expect(button("Disable sync").disabled).toBe(true);
    expect(button("Remove binding…").disabled).toBe(true);
    expect(intervalField().disabled).toBe(true);
    // a second click sends nothing
    fireEvent.click(saveButton());
    expect(replace).toHaveBeenCalledTimes(1);
    release(docOf({ interval_seconds: 300 }));
    expect(await screen.findByText("Settings saved. They apply from the next pass.")).toBeTruthy();
  });

  it("says the sync is still suspended after saving the settings of a suspended binding", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "board_unavailable" } }));
    await openEdit();
    change(intervalField(), "300");
    replace.mockResolvedValue(docOf({ interval_seconds: 300, health: "suspended", suspended: { reason: "board_unavailable" } }));
    fireEvent.click(saveButton());
    expect(await screen.findByText("Settings saved. The sync is still suspended: resume it.")).toBeTruthy();
  });
});

// =============================================================================================
describe("edits over polls and the order of answers (C7, C8, E5)", () => {
  it("a poll does not erase the edits and does not show a warning when the settings did not change", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    get.mockResolvedValue(
      docOf({
        health: "pass_error",
        failure_streak: 1,
        last_pass: PASS,
        last_error: { class: "weeek_unavailable", message: "x", at: "2026-11-27T11:59:12.000Z" },
      }),
    );
    await act(async () => {
      await store.read();
    });
    expect(screen.getByTestId("weeek-reading").textContent).toContain("Last pass failed");
    expect(intervalField().value).toBe("300");
    expect(saveButton().disabled).toBe(false);
    expect(screen.queryByText(/changed elsewhere/)).toBeNull();
  });

  it("E5: warns, above the form, when the settings changed elsewhere while editing, and keeps the edits", async () => {
    await mountWith(docOf());
    await openEdit();
    change(entryField(), "backlog");
    get.mockResolvedValue(docOf({ interval_seconds: 900 }));
    await act(async () => {
      await store.read();
    });
    expect(
      await screen.findByText("The binding was changed elsewhere while you were editing. Saving replaces those changes."),
    ).toBeTruthy();
    expect(entryField().value).toBe("backlog");
  });

  it("a field that was not edited follows the saved value that arrived by a poll", async () => {
    await mountWith(docOf());
    await openEdit();
    change(entryField(), "backlog");
    get.mockResolvedValue(docOf({ interval_seconds: 900 }));
    await act(async () => {
      await store.read();
    });
    expect(intervalField().value).toBe("900");
  });

  it("C8: a poll that started before a save and ends after it does not roll the saved answer back", async () => {
    await mountWith(docOf({ interval_seconds: 120 }));
    await openEdit();
    let releasePoll!: (d: WeeekStateDocument) => void;
    get.mockReturnValueOnce(
      new Promise<WeeekStateDocument>((r) => {
        releasePoll = r;
      }),
    );
    let poll!: Promise<void>;
    act(() => {
      poll = store.read();
    });
    change(intervalField(), "300");
    replace.mockResolvedValue(docOf({ interval_seconds: 300 }));
    fireEvent.click(saveButton());
    expect(await screen.findByText("Settings saved. They apply from the next pass.")).toBeTruthy();
    await act(async () => {
      releasePoll(docOf({ interval_seconds: 120 }));
      await poll;
    });
    const entry = screen.getByRole("region", { name: "Entry state and interval" });
    expect(within(entry).getByText("5 minutes")).toBeTruthy();
    expect(within(entry).queryByText("2 minutes (default)")).toBeNull();
  });

  it("drops the form, the edits and the lists when the active team changes", async () => {
    const view = await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    h.auth = { activeTeam: { team_id: "team-2", team_name: "Other" }, activeTeamID: "team-2" };
    get.mockResolvedValue(docOf());
    view.rerender(tree());
    await screen.findByRole("button", { name: "Edit settings" });
    expect(screen.queryByLabelText("Check WEEEK every")).toBeNull();
    await openEdit();
    expect(intervalField().value).toBe("120");
    expect(listProjects).toHaveBeenLastCalledWith("team-2");
  });
});

// =============================================================================================
describe("rights (C9)", () => {
  it("a team manager and local mode get the form; a member does not", async () => {
    await mountWith(docOf());
    expect(button("Edit settings")).toBeTruthy();
    cleanup();
    store = new WeeekStatusStore();
    useServerInfoStore.setState({ info: { mode: "local" } as never, loading: false });
    h.manages = false;
    await mountWith(docOf());
    expect(button("Edit settings")).toBeTruthy();
    expect(get).toHaveBeenLastCalledWith("local");
  });

  it("S3: a 403 on a save shows 'no access' and drops the form to read-only; the reading goes on", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    replace.mockRejectedValue(new ApiError(403, "API error 403: admin or owner required"));
    fireEvent.click(saveButton());
    await waitFor(() => expect(screen.queryByRole("button", { name: "Save settings" })).toBeNull());
    expect(screen.getAllByText(/You do not have access to this/).length).toBeGreaterThan(0);
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByTestId("weeek-address-summary")).toBeTruthy();
    await waitFor(() => expect(get.mock.calls.length).toBeGreaterThanOrEqual(2));
  });
});

// =============================================================================================
describe("errors of an operation: text, place, focus (C10)", () => {
  const cases: [string, ApiError | TypeError, RegExp][] = [
    ["400 invalid_request", new ApiError(400, "API error 400: x", "invalid_request", "unknown field foo"), /The request was not accepted: unknown field foo/],
    ["403 without a code", new ApiError(403, "API error 403: admin or owner required"), /You do not have access to this/],
    ["404 unknown_team", new ApiError(404, "API error 404: x", "unknown_team"), /This team does not exist\./],
    ["404 binding_not_found", new ApiError(404, "API error 404: x", "binding_not_found"), /The binding no longer exists\. The screen was refreshed and your input is kept\./],
    ["404 weeek_not_found", new ApiError(404, "API error 404: x", "weeek_not_found"), /Not found\. WEEEK has no such project or board\./],
    ["404 without a code", new ApiError(404, "API error 404: unknown team x", undefined, "unknown team x"), /unknown team x/],
    ["409 token_not_set", new ApiError(409, "API error 409: x", "token_not_set"), /No WEEEK token is saved for this team: save one first\./],
    ["422 token_rejected", new ApiError(422, "API error 422: x", "token_rejected"), /Token not accepted\. WEEEK did not accept the token/],
    ["422 weeek_forbidden", new ApiError(422, "API error 422: x", "weeek_forbidden"), /No access\. The token has no access to this in WEEEK/],
    ["422 token_unreadable", new ApiError(422, "API error 422: x", "token_unreadable"), /The saved token cannot be opened: save it again\./],
    ["422 api_address_mismatch", new ApiError(422, "API error 422: x", "api_address_mismatch"), /The WEEEK API address differs from the one the token was saved for/],
    ["429 weeek_rate_limited", new ApiError(429, "API error 429: x", "weeek_rate_limited"), /Rate limit\./],
    ["502 weeek_unavailable", new ApiError(502, "API error 502: x", "weeek_unavailable"), /WEEEK unavailable: network, timeout or a server error\./],
    ["502 weeek_bad_response", new ApiError(502, "API error 502: x", "weeek_bad_response"), /Unexpected response\./],
    ["503 secrets_unavailable", new ApiError(503, "API error 503: x", "secrets_unavailable"), /The secret store is unavailable/],
    ["503 store_unavailable", new ApiError(503, "API error 503: x", "store_unavailable"), /The binding store is unavailable/],
    ["503 native_board_unavailable", new ApiError(503, "API error 503: x", "native_board_unavailable"), /The states of the native board could not be read, so nothing was saved: try again\./],
    ["503 binding_file_busy", new ApiError(503, "API error 503: x", "binding_file_busy"), /The binding file is busy/],
    ["503 binding_file_unreadable", new ApiError(503, "API error 503: x", "binding_file_unreadable"), /The binding file cannot be read, or it was written by a newer version\./],
    ["no answer", new TypeError("Failed to fetch"), /The server could not be reached\. The action may have been applied/],
    ["an unknown code", new ApiError(418, "API error 418: x", "a_code_from_the_future", "something new happened"), /something new happened/],
  ];

  it.each(cases)("R7 refused with %s: its text over the form, focus back on 'Save settings' (or on the token block)", async (name, failure, text) => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    replace.mockRejectedValue(failure);
    // After a refusal that makes the screen reread, the document stays as it was.
    get.mockResolvedValue(docOf());
    const save = saveButton();
    save.focus();
    fireEvent.click(save);
    const found = await screen.findAllByText(text);
    const banner = found.map((el) => el.closest("[role=alert]")).find((el) => el !== null) as HTMLElement | undefined;
    expect(banner, `${name}: a danger banner`).toBeTruthy();
    if (!name.startsWith("403")) {
      // over the form, not in the actions block
      expect(within(screen.getByRole("region", { name: "Actions" })).queryByText(text)).toBeNull();
    }
    if (name.startsWith("403")) return; // the page drops to read-only: no button to focus
    await waitFor(() => expect(screen.queryByRole("button", { name: "Save settings" })?.hasAttribute("disabled")).toBe(false));
    if (name === "409 token_not_set") {
      expect(document.activeElement).toBe(screen.getByRole("region", { name: "WEEEK token" }));
    } else {
      expect(document.activeElement).toBe(saveButton());
    }
  });

  it("a 401 is the studio's end of session: it is not shown as a refused token and nothing is reported", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    replace.mockRejectedValue(new ApiError(401, "API error 401: unauthorized"));
    fireEvent.click(saveButton());
    await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    expect(screen.queryByText(/Token not accepted/)).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("a refusal with no answer rereads the state at once", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    replace.mockRejectedValue(new TypeError("Failed to fetch"));
    const before = get.mock.calls.length;
    fireEvent.click(saveButton());
    await screen.findByText(/The server could not be reached/);
    await waitFor(() => expect(get.mock.calls.length).toBeGreaterThan(before));
  });

  it("binding_not_found: the screen rereads, the form moves to creation, and what was typed is kept", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    await addRow(2, "ready", "302");
    replace.mockRejectedValue(new ApiError(404, "API error 404: x", "binding_not_found"));
    get.mockResolvedValue({ token_set: true, binding: null });
    fireEvent.click(saveButton());
    expect(await screen.findByRole("button", { name: "Create binding" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Save settings" })).toBeNull();
    expect(screen.getByText("The WEEEK binding was removed by someone else.")).toBeTruthy();
    expect(screen.getAllByText(/The binding no longer exists/).length).toBeGreaterThan(0);
    await screen.findByRole("group", { name: "Row 2" });
    expect(intervalField().value).toBe("300");
    expect(projectField().value).toBe("101");
    expect(stateOf(rowGroup(2)).value).toBe("ready");
  });

  it("binding_exists on a creation: the screen rereads, the form moves to a change of the existing binding, input kept", async () => {
    await mountWith({ token_set: true, binding: null });
    fireEvent.click(button("Load projects"));
    await screen.findByRole("option", { name: "Platform Delivery" });
    change(projectField(), "101");
    await screen.findByRole("option", { name: "Sprint board" });
    change(boardField(), "202");
    await screen.findByRole("button", { name: "Add row" });
    change(intervalField(), "900");
    create.mockRejectedValue(new ApiError(409, "API error 409: x", "binding_exists"));
    get.mockResolvedValue(docOf());
    fireEvent.click(button("Create binding"));
    expect(await screen.findByRole("button", { name: "Save settings" })).toBeTruthy();
    expect(screen.getAllByText(/This team already has a WEEEK binding/).length).toBeGreaterThan(0);
    expect(intervalField().value).toBe("900");
    expect(boardField().value).toBe("202");
  });

  it("validation_failed: 'Problems: N' over the form and each violation at its field", async () => {
    await mountWith(docOf());
    await openEdit();
    await addRow(2, "ready", "302");
    replace.mockRejectedValue(
      new ApiError(400, "API error 400: x", "validation_failed", "the settings are invalid: 4 violations", {
        violations: [
          { code: "project_not_found", field: "project_id", message: "p" },
          { code: "board_not_in_project", field: "board_id", message: "b" },
          { code: "state_not_on_board", field: "entry_state", message: "e" },
          { code: "state_not_on_board", field: "mapping[1].state", message: "s" },
          { code: "a_future_code", field: "mystery", message: "the server's own text" },
        ],
      }),
    );
    fireEvent.click(saveButton());
    expect(await screen.findByText("The settings were not saved. Problems: 5")).toBeTruthy();
    const place = (el: HTMLElement) => el.closest("div.space-y-1") as HTMLElement;
    expect(within(place(projectField())).getByText("The selected project is not in the list of projects for this token.")).toBeTruthy();
    expect(within(place(boardField())).getByText("The selected board is not in the selected project.")).toBeTruthy();
    expect(within(place(entryField())).getByText("State inbox is not on the native board.")).toBeTruthy();
    expect(within(rowGroup(2)).getByText("State ready is not on the native board.")).toBeTruthy();
    // a violation the form does not know where to put is listed with the banner, as the server wrote it
    expect(screen.getByText("the server's own text")).toBeTruthy();
    expect(projectField().getAttribute("aria-invalid")).toBe("true");
  });

  it("R8 refused: the text is in the actions block, and focus stays on 'Enable sync'", async () => {
    await mountWith(docOf({ enabled: false, health: "disabled", last_pass: PASS }));
    enable.mockRejectedValue(new ApiError(503, "API error 503: x", "store_unavailable"));
    const enableButton = button("Enable sync");
    enableButton.focus();
    fireEvent.click(enableButton);
    expect(await actions().findByText(/The binding store is unavailable/)).toBeTruthy();
    expect(actions().getByText(/The binding store is unavailable/).closest("[role=alert]")).toBeTruthy();
    await waitFor(() => expect(button("Enable sync").disabled).toBe(false));
    expect(document.activeElement).toBe(button("Enable sync"));
  });

  it("R9 refused: the text is in the actions block", async () => {
    await mountWith(docOf({ health: "ok" }));
    disable.mockRejectedValue(new ApiError(503, "API error 503: x", "binding_file_busy"));
    fireEvent.click(button("Disable sync"));
    expect(await actions().findByText(/The binding file is busy/)).toBeTruthy();
  });

  it("R10 refused: the text is in the actions block, and the binding stays", async () => {
    await mountWith(docOf());
    remove.mockRejectedValue(new ApiError(503, "API error 503: x", "secrets_unavailable"));
    fireEvent.click(button("Remove binding…"));
    fireEvent.click(await within(await screen.findByRole("dialog")).findByRole("button", { name: "Remove binding" }));
    expect(await actions().findByText(/The secret store is unavailable/)).toBeTruthy();
    expect(screen.getByRole("region", { name: "Status" })).toBeTruthy();
  });

  it("R8 refused with token_not_set gives the token block focus", async () => {
    await mountWith(docOf({ enabled: false, health: "disabled", last_pass: PASS }));
    enable.mockRejectedValue(new ApiError(409, "API error 409: x", "token_not_set"));
    const enableButton = button("Enable sync");
    enableButton.focus();
    fireEvent.click(enableButton);
    await actions().findByText(/No WEEEK token is saved for this team/);
    expect(document.activeElement).toBe(screen.getByRole("region", { name: "WEEEK token" }));
  });
});

// =============================================================================================
describe("the creation form and the operator's scenarios (ФТ-2.1, ФТ-3.3, ФТ-3.4, ФТ-4.1)", () => {
  it("ФТ-2.1: token → project → board → map → create → enable, by the screen's own actions only", async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal("fetch", fetchSpy);
    await mountWith({ token_set: false, binding: null });
    // 1. the token
    putToken.mockResolvedValue({ token_set: true, binding: null });
    fireEvent.change(screen.getByLabelText("Token"), { target: { value: "wk_synthetic_9d2f-scenario" } });
    fireEvent.click(button("Check and save"));
    expect(await screen.findByText("The token was checked and saved.")).toBeTruthy();
    // 2. the projects load by themselves after the accepted token
    await screen.findByRole("option", { name: "Platform Delivery" });
    expect(listProjects).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("button", { name: "Load projects" })).toBeNull();
    // 3. the project, then the board
    change(projectField(), "101");
    await screen.findByRole("option", { name: "Sprint board" });
    change(boardField(), "202");
    await waitFor(() => expect(listColumns).toHaveBeenCalledWith("team-1", 202));
    // 4. the map: states of the native board were read for the form
    expect(getBoardStates).toHaveBeenCalled();
    expect(entryField().value).toBe("inbox");
    expect(intervalField().value).toBe("120");
    await screen.findByRole("button", { name: "Add row" });
    await addRow(1, "backlog", "301");
    await addRow(2, "done", "304");
    // 5. create: the body is the settings, with the binding created off
    create.mockResolvedValue(
      docOf({
        enabled: false,
        health: "disabled",
        mapping: [
          { state: "backlog", column_id: 301, column_name: "Backlog" },
          { state: "done", column_id: 304, column_name: "Done" },
        ],
      }),
    );
    fireEvent.click(button("Create binding"));
    expect(await screen.findByText("The binding is created and off. Enable it to start the first pass.")).toBeTruthy();
    expect(create).toHaveBeenCalledWith("team-1", {
      project_id: 101,
      board_id: 202,
      mapping: [
        { state: "backlog", column_id: 301 },
        { state: "done", column_id: 304 },
      ],
      entry_state: "inbox",
      interval_seconds: 120,
    });
    expect(screen.getByTestId("weeek-reading").textContent).toContain("Off");
    // 6. enable: the first-enable warning, then R8
    enable.mockResolvedValue(docOf({ health: "waiting", last_pass: undefined }));
    fireEvent.click(button("Enable sync"));
    fireEvent.click(await within(await screen.findByRole("dialog")).findByRole("button", { name: "Enable" }));
    await waitFor(() => expect(enable).toHaveBeenCalledWith("team-1"));
    await waitFor(() => expect(screen.getByTestId("weeek-reading").textContent).toContain("Waiting for a pass"));
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it("the creation form stays closed to a binding that is enabled: no way to create it on", async () => {
    await mountWith({ token_set: true, binding: null });
    expect(screen.queryByRole("button", { name: "Enable sync" })).toBeNull();
    expect(button("Create binding").disabled).toBe(true);
  });

  it("M2: 'Load projects' is the only door to R3 on a page opened with a saved token", async () => {
    await mountWith({ token_set: true, binding: null });
    expect(listProjects).not.toHaveBeenCalled();
    expect(within(screen.getByRole("region", { name: "Project and board" })).getByRole("button", { name: "Load projects" })).toBeTruthy();
    await waitFor(() => expect(getBoardStates).toHaveBeenCalledTimes(1));
    fireEvent.click(button("Load projects"));
    await waitFor(() => expect(listProjects).toHaveBeenCalledTimes(1));
    await screen.findByRole("option", { name: "Customer Success" });
  });

  it("an empty map is a valid creation: only the project and the board are required", async () => {
    await mountWith({ token_set: true, binding: null });
    fireEvent.click(button("Load projects"));
    await screen.findByRole("option", { name: "Platform Delivery" });
    expect(button("Create binding").disabled).toBe(true);
    change(projectField(), "101");
    await screen.findByRole("option", { name: "Sprint board" });
    change(boardField(), "202");
    await waitFor(() => expect(button("Create binding").disabled).toBe(false));
    expect(screen.getByText(/The map is empty: tasks are imported/)).toBeTruthy();
  });

  it("when the board has no 'inbox' nothing is chosen as the entry state and creating is blocked until one is", async () => {
    getBoardStates.mockResolvedValue({
      states: [{ name: "backlog" }, { name: "done", terminal: true }],
      updated_at: "2026-11-27T10:00:00.000Z",
    });
    await mountWith({ token_set: true, binding: null });
    fireEvent.click(button("Load projects"));
    await screen.findByRole("option", { name: "Platform Delivery" });
    change(projectField(), "101");
    await screen.findByRole("option", { name: "Sprint board" });
    change(boardField(), "202");
    await waitFor(() => expect(entryField().value).toBe(""));
    expect(entryField().getAttribute("aria-invalid")).toBe("true");
    expect(button("Create binding").disabled).toBe(true);
    change(entryField(), "backlog");
    await waitFor(() => expect(button("Create binding").disabled).toBe(false));
  });

  it("'Create binding' is blocked by a duplicate in the map as well", async () => {
    await mountWith({ token_set: true, binding: null });
    fireEvent.click(button("Load projects"));
    await screen.findByRole("option", { name: "Platform Delivery" });
    change(projectField(), "101");
    await screen.findByRole("option", { name: "Sprint board" });
    change(boardField(), "202");
    await screen.findByRole("button", { name: "Add row" });
    await addRow(1, "backlog", "301");
    await addRow(2, "backlog", "302");
    expect(button("Create binding").disabled).toBe(true);
    expect(within(rowGroup(1)).getByText(/State backlog is already mapped to column/)).toBeTruthy();
  });

  it("after creating, a binding that is off offers 'Enable sync' as the main action", async () => {
    await mountWith({ token_set: true, binding: null });
    fireEvent.click(button("Load projects"));
    await screen.findByRole("option", { name: "Platform Delivery" });
    change(projectField(), "101");
    await screen.findByRole("option", { name: "Sprint board" });
    change(boardField(), "202");
    create.mockResolvedValue(docOf({ enabled: false, health: "disabled", mapping: [] }));
    await waitFor(() => expect(button("Create binding").disabled).toBe(false));
    fireEvent.click(button("Create binding"));
    await screen.findByText(/The binding is created and off/);
    expect(button("Enable sync").disabled).toBe(false);
    expect(screen.queryByRole("button", { name: "Create binding" })).toBeNull();
  });

  it("ФТ-3.3/3.4: replacing the token after a refusal — the refusal clears the field and keeps the old token; the next try lifts the suspension", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "token" } }));
    const banner = screen.getByText(/Suspended: WEEEK did not accept the token/).closest("[role=alert]") as HTMLElement;
    fireEvent.click(within(banner).getByRole("button", { name: "Replace token…" }));
    const field = (await screen.findByLabelText("Token")) as HTMLInputElement;
    expect(screen.getByTestId("weeek-token-warning")).toBeTruthy();
    putToken.mockRejectedValueOnce(new ApiError(422, "API error 422: x", "token_rejected"));
    fireEvent.change(field, { target: { value: "wk_synthetic_first-try" } });
    fireEvent.click(button("Check and save"));
    expect(await screen.findByText(/Token not accepted\. WEEEK did not accept the token/)).toBeTruthy();
    expect((screen.getByLabelText("Token") as HTMLInputElement).value).toBe("");
    expect(screen.getByTestId("weeek-reading").textContent).toContain("Suspended: token");
    putToken.mockResolvedValueOnce(docOf({ health: "waiting" }));
    fireEvent.change(screen.getByLabelText("Token"), { target: { value: "wk_synthetic_second-try" } });
    fireEvent.click(button("Check and save"));
    expect(
      await screen.findByText("The token was checked and saved. The suspension is lifted and the next pass runs soon."),
    ).toBeTruthy();
    expect(document.body.innerHTML).not.toContain("wk_synthetic");
  });

  it("resuming after 'project or board unavailable': change the board, confirm the import warning, then resume by hand", async () => {
    listBoards.mockResolvedValue([BOARDS_101[1]!]);
    await mountWith(docOf({ health: "suspended", suspended: { reason: "board_unavailable", since: "2026-11-27T11:50:00.000Z" } }));
    // the banner's button enters the form with focus on the project list
    const banner = screen.getByText(/the selected project or board is no longer in the list WEEEK returns/).closest("[role=alert]") as HTMLElement;
    fireEvent.click(within(banner).getByRole("button", { name: "Change project or board" }));
    await screen.findByRole("button", { name: "Add row" });
    expect(document.activeElement).toBe(projectField());
    // the board is gone from WEEEK: it stays selected, marked; the operator chooses another
    expect(boardField().value).toBe("202");
    expect(within(boardField()).getByText("Sprint board (not found in WEEEK)")).toBeTruthy();
    change(boardField(), "203");
    await waitFor(() => expect(listColumns).toHaveBeenCalledWith("team-1", 203));
    await screen.findByRole("group", { name: "Row 1" });
    change(columnOf(rowGroup(1)), "501");
    replace.mockResolvedValue(
      docOf({ board_id: 203, board_name: "Backlog board", health: "suspended", suspended: { reason: "board_unavailable" } }),
    );
    fireEvent.click(saveButton());
    fireEvent.click(await within(await screen.findByRole("dialog")).findByRole("button", { name: "Save and continue" }));
    expect(await screen.findByText("Settings saved. The sync is still suspended: resume it.")).toBeTruthy();
    enable.mockResolvedValue(docOf({ board_id: 203, board_name: "Backlog board", health: "waiting" }));
    const resumeInBanner = () =>
      within(
        screen.getByText(/the selected project or board is no longer in the list WEEEK returns/).closest("[role=alert]") as HTMLElement,
      ).getByRole("button", { name: "Resume sync" }) as HTMLButtonElement;
    // the saved form no longer holds edits, so the banner's button frees itself
    await waitFor(() => expect(resumeInBanner().disabled).toBe(false));
    fireEvent.click(resumeInBanner());
    await waitFor(() => expect(screen.getByTestId("weeek-reading").textContent).toContain("Waiting for a pass"));
  });

  it("'Resume sync' with the same cause is allowed and warns that it may suspend again", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "token" } }));
    expect(screen.getByText("If the cause is still there, the sync suspends again at the next pass.")).toBeTruthy();
    enable.mockResolvedValue(docOf({ health: "waiting" }));
    fireEvent.click(button("Resume sync"));
    await waitFor(() => expect(enable).toHaveBeenCalledTimes(1));
  });
});

// =============================================================================================
describe("what the screen reaches (C15)", () => {
  it("a whole session of editing, saving, enabling and disabling touches no route outside R1–R10 and the board's states", async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal("fetch", fetchSpy);
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    replace.mockResolvedValue(docOf({ interval_seconds: 300 }));
    fireEvent.click(saveButton());
    await screen.findByText("Settings saved. They apply from the next pass.");
    disable.mockResolvedValue(docOf({ enabled: false, health: "disabled", last_pass: PASS }));
    fireEvent.click(button("Disable sync"));
    await screen.findByRole("button", { name: "Enable sync" });
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(setItem).not.toHaveBeenCalled();
    expect(getBoardStates).toHaveBeenCalled();
    setItem.mockRestore();
  });

  it("keeps the edits out of the browser's storage, the address and the request cache", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    await addRow(2, "ready", "302");
    expect(JSON.stringify(Object.entries(localStorage))).toBe("[]");
    expect(JSON.stringify(Object.entries(sessionStorage))).toBe("[]");
    expect(window.location.search + window.location.hash).toBe("");
    expect(queryClient.getQueryCache().getAll()).toHaveLength(0);
  });
});

// =============================================================================================
describe("accessibility of the settings blocks (C12)", () => {
  it("passes axe in view mode", async () => {
    const { container } = await mountWith(docOf({ last_pass: PASS, mapping: [{ state: "done", column_id: 304, column_name: "Done" }] }));
    await expectNoViolationsStrict(container, "WEEEK sync settings, view");
  });

  it("passes axe in the form with a map that has violations, and with the creation form", async () => {
    const edit = await mountWith(docOf());
    await openEdit();
    await addRow(2, "backlog", "302");
    await expectNoViolationsStrict(edit.container, "WEEEK sync settings, form with violations");
    cleanup();
    store = new WeeekStatusStore();
    const created = await mountWith({ token_set: true, binding: null });
    fireEvent.click(button("Load projects"));
    await screen.findByRole("option", { name: "Platform Delivery" });
    await expectNoViolationsStrict(created.container, "WEEEK sync settings, creation");
  });

  it("gives every button of the form a different accessible name, the remove buttons included", async () => {
    const { container } = await mountWith(docOf());
    await openEdit();
    await addRow(2, "ready", "302");
    await addRow(3, "done", "304");
    expectUniqueAccessibleNames(container, "WEEEK sync form buttons", {
      roles: [{ role: "button" }],
      atLeast: 8,
    });
  });

  it("gives every field a visible label and a row a group named 'Row N'", async () => {
    await mountWith(docOf());
    await openEdit();
    for (const label of ["Project", "Board", "Entry state for new cards", "Check WEEEK every"]) {
      expect(screen.getByLabelText(label)).toBeTruthy();
    }
    expect(rowGroup(1)).toBeTruthy();
    expect(within(rowGroup(1)).getByLabelText("iterion state")).toBeTruthy();
    expect(within(rowGroup(1)).getByLabelText("WEEEK column")).toBeTruthy();
  });

  it("the first setup is possible with the keyboard alone: every control is a native focusable one, in reading order", async () => {
    await mountWith({ token_set: false, binding: null });
    putToken.mockResolvedValue({ token_set: true, binding: null });
    const token = screen.getByLabelText("Token") as HTMLInputElement;
    token.focus();
    expect(document.activeElement).toBe(token);
    fireEvent.change(token, { target: { value: "wk_synthetic_keyboard" } });
    const check = button("Check and save");
    check.focus();
    fireEvent.click(check); // Enter or Space on a focused button is a click
    await screen.findByRole("option", { name: "Platform Delivery" });
    change(projectField(), "101");
    await screen.findByRole("option", { name: "Sprint board" });
    change(boardField(), "202");
    await screen.findByRole("button", { name: "Add row" });

    const order = Array.from(document.querySelectorAll<HTMLElement>("input, select, button, a[href]"))
      .filter((el) => !(el as HTMLButtonElement).disabled && el.tabIndex >= 0)
      .map((el) => el.getAttribute("aria-label") ?? el.textContent ?? el.id);
    const labelOf = (el: HTMLElement) => document.querySelector(`label[for="${el.id}"]`)?.textContent;
    const fields = [projectField(), boardField(), entryField(), intervalField()];
    const positions = fields.map((el) => Array.from(document.querySelectorAll("select")).indexOf(el as HTMLSelectElement));
    expect(positions).toEqual([...positions].sort((a, b) => a - b));
    expect(fields.map(labelOf)).toEqual(["Project", "Board", "Entry state for new cards", "Check WEEEK every"]);
    expect(order).toContain("Add row");
    for (const el of [...fields, button("Add row")]) {
      expect(el.tabIndex).toBeGreaterThanOrEqual(0);
      el.focus();
      expect(document.activeElement).toBe(el);
    }
  });

  it("announces a change of the reading once even while the form is open", async () => {
    await mountWith(docOf({ health: "ok" }));
    await openEdit();
    get.mockResolvedValue(docOf({ health: "suspended", suspended: { reason: "token" } }));
    await act(async () => {
      await store.read();
    });
    await waitFor(() =>
      expect(screen.getByTestId("weeek-live-region").textContent).toBe("Status changed: Suspended: token"),
    );
  });
});
