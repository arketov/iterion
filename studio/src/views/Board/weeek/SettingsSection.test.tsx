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

// The five settings blocks of the WEEEK sync screen, as the checks of
// spec/screens.md number them: С2 (states by role), С3 (connection), С4 (import
// rules), С5 (the column name choice), С6 (the assignee filter), С7 (statuses),
// С8 (tags), С9 (comments), С10 (dialogs), С12 (edits over polls, no read on
// open), С13 (errors), С15 (accessibility), С17 (what the screen reaches), with
// the acceptance lines ФТ-2.6, ФТ-3.5, ФТ-5.3, ФТ-5.6 and ФТ-20.6.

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
  return { ...actual, getBoard: vi.fn(), listLabels: vi.fn() };
});
vi.mock("@/api/weeek", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/weeek")>();
  return {
    ...actual,
    getWeeekState: vi.fn(),
    putWeeekToken: vi.fn(),
    listWeeekProjects: vi.fn(),
    listWeeekColumns: vi.fn(),
    listWeeekMembers: vi.fn(),
    listWeeekTags: vi.fn(),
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
const listColumns = vi.mocked(api.listWeeekColumns);
const listMembers = vi.mocked(api.listWeeekMembers);
const listTags = vi.mocked(api.listWeeekTags);
const create = vi.mocked(api.createWeeekBinding);
const replace = vi.mocked(api.replaceWeeekSettings);
const enable = vi.mocked(api.enableWeeekBinding);
const disable = vi.mocked(api.disableWeeekBinding);
const remove = vi.mocked(api.deleteWeeekBinding);
const getBoardStates = vi.mocked(native.getBoard);
const getLabels = vi.mocked(native.listLabels);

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
const SPRINT: [number, string] = [202, "Sprint board"];
const BUGS: [number, string] = [203, "Bugs board"];
const column = (name: string, ...boards: [number, string, number?][]): api.WeeekColumn => ({
  name,
  duplicate: boards.some(([, , count]) => (count ?? 1) > 1),
  boards: boards.map(([id, title, count]) => ({ id, name: title, count: count ?? 1 })),
});
const columnsOf = (...columns: api.WeeekColumn[]): api.WeeekColumns => ({
  columns,
  complete: true,
  unread_boards: [],
});
// "In review" is on one board of two (ФТ-5.6); "Ready" is twice on the sprint board (ФТ-5.3).
const COLUMNS_101 = columnsOf(
  column("Backlog", SPRINT, BUGS),
  column("Bugs", BUGS),
  column("Done", SPRINT, BUGS),
  column("In review", SPRINT),
  column("Ready", [202, "Sprint board", 2], BUGS),
);
const COLUMNS_102 = columnsOf(column("Backlog", [210, "Support board"]));
const OWNER = { id: "user-owner-0001", name: "Alex", owner: true };
const KIM = { id: "user-kim-000002", name: "Kim", owner: false };
const TAGS: api.WeeekTag[] = [
  { id: 7, title: "Defect" },
  { id: 8, title: "Urgent" },
];

function binding(over: Partial<WeeekBinding> = {}): WeeekBinding {
  return {
    project_id: 101,
    project_name: "Platform Delivery",
    import_rules: [{ column_name: "Bugs", state: "inbox" }],
    assignee_filter: true,
    assignee_members: [{ id: OWNER.id, name: OWNER.name }],
    status_map: [{ state: "backlog", column_name: "Backlog" }],
    tag_map: [],
    mark_completed_on_done: false,
    close_on_completed: true,
    comments_from_weeek: false,
    comments_to_weeek: false,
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
function remount() {
  cleanup();
  store = new WeeekStatusStore();
}

beforeEach(() => {
  for (const fn of [get, putToken, listProjects, listColumns, listMembers, listTags, create, replace, enable, disable, remove, getBoardStates, getLabels]) {
    fn.mockReset();
  }
  // The popover of the searchable lists measures itself; jsdom has no observer.
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  h.auth = { activeTeam: { team_id: "team-1", team_name: "Platform" }, activeTeamID: "team-1" };
  h.manages = true;
  useServerInfoStore.setState({ info: { mode: "cloud" } as never, loading: false });
  store = new WeeekStatusStore();
  queryClient = new QueryClient();
  routerHook = memoryLocation({ path: "/board/weeek" }).hook;
  listProjects.mockResolvedValue(PROJECTS);
  listColumns.mockImplementation(async (_key, projectID) => (projectID === 101 ? COLUMNS_101 : COLUMNS_102));
  listMembers.mockResolvedValue([OWNER, KIM]);
  listTags.mockResolvedValue(TAGS);
  getBoardStates.mockResolvedValue({ states: STATES, updated_at: "2026-11-27T10:00:00.000Z" });
  getLabels.mockResolvedValue([{ label: "bug" }, { label: "urgent" }] as never);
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

const region = (name: string) => screen.getByRole("region", { name });
const importBlock = () => within(region("Import"));
const statusesBlock = () => within(region("Statuses"));
const tagsBlock = () => within(region("Tags ↔ labels"));
const commentsBlock = () => within(region("Comments"));
const actions = () => within(region("Actions"));
const button = (name: string) => screen.getByRole("button", { name }) as HTMLButtonElement;
const saveButton = () => button("Save settings");
const addRule = () => importBlock().getByRole("button", { name: "Add rule" }) as HTMLButtonElement;
const addStatus = () => statusesBlock().getByRole("button", { name: "Add row" }) as HTMLButtonElement;
const addTag = () => tagsBlock().getByRole("button", { name: "Add row" }) as HTMLButtonElement;
const dialog = () => within(screen.getByRole("dialog"));
const change = (el: HTMLElement, value: string) => fireEvent.change(el, { target: { value } });
const projectField = () => screen.getByRole("combobox", { name: "Project" }) as HTMLButtonElement;
const intervalField = () => screen.getByLabelText("Check WEEEK every") as HTMLSelectElement;
const checkbox = (name: string) => screen.getByRole("checkbox", { name }) as HTMLInputElement;
const prefixField = () => screen.getByLabelText("Prefix template") as HTMLInputElement;

const rule = (n: number) => importBlock().getByRole("group", { name: `Rule ${n}` });
const ruleColumn = (n: number) =>
  within(rule(n)).getByRole("combobox", { name: `Rule ${n} WEEEK column name` }) as HTMLButtonElement;
const ruleState = (n: number) =>
  within(rule(n)).getByRole("combobox", { name: `Rule ${n} iterion state` }) as HTMLSelectElement;
const statusRow = (n: number) => statusesBlock().getByRole("group", { name: `Row ${n}` });
const statusColumn = (n: number) =>
  within(statusRow(n)).getByRole("combobox", { name: `Row ${n} WEEEK column name` }) as HTMLButtonElement;
const statusState = (n: number) =>
  within(statusRow(n)).getByRole("combobox", { name: `Row ${n} iterion state` }) as HTMLSelectElement;
const tagRow = (n: number) => tagsBlock().getByRole("group", { name: `Row ${n}` });
const tagPicker = (n: number) =>
  within(tagRow(n)).getByRole("combobox", { name: `Row ${n} WEEEK tag` }) as HTMLButtonElement;
const tagLabel = (n: number) => within(tagRow(n)).getByLabelText(/iterion label$/) as HTMLInputElement;

/** Opens a searchable list and takes an option of it. */
async function choose(control: HTMLElement, option: RegExp) {
  fireEvent.click(control);
  const list = await screen.findByRole("listbox");
  fireEvent.click(within(list).getByRole("option", { name: option }));
}

/** Types a column name the list does not have and takes it. */
async function typeName(control: HTMLElement, name: string) {
  fireEvent.click(control);
  change(await screen.findByRole("combobox", { name: "Search…" }), name);
  fireEvent.click(
    within(screen.getByRole("listbox")).getByRole("option", { name: `Use the typed name ${name} (not in the list)` }),
  );
}

/** Waits until every list asked for has answered. */
const listsIn = () => waitFor(() => expect(screen.queryByText(/^Loading/)).toBeNull());

/** "Edit settings", then waits until the lists are in and the tables are editable. */
async function openEdit() {
  fireEvent.click(button("Edit settings"));
  await waitFor(() => expect(addRule().disabled).toBe(false));
  await listsIn();
}

/** A creation form with the lists read and a project chosen. */
async function openCreate(project: RegExp = /Platform Delivery/) {
  const view = await mountWith({ token_set: true, binding: null });
  fireEvent.click(button("Load projects"));
  await waitFor(() => expect(listProjects).toHaveBeenCalled());
  await listsIn();
  await choose(projectField(), project);
  await waitFor(() => expect(addRule().disabled).toBe(false));
  await listsIn();
  return view;
}

/** Confirms the open dialog by its confirm button. */
async function confirmDialog(name: string) {
  fireEvent.click(await within(await screen.findByRole("dialog")).findByRole("button", { name }));
}

/** Saves and returns the body of the R7 it sent. */
async function savedBody(): Promise<api.WeeekSettings> {
  replace.mockResolvedValue(docOf());
  fireEvent.click(saveButton());
  await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
  return replace.mock.calls[0]![1];
}

// =============================================================================================
describe("the summaries and the locked form by role (С2)", () => {
  it("summarises the saved settings of the five blocks", async () => {
    await mountWith(
      docOf({
        interval_seconds: 300,
        status_map: [
          { state: "backlog", column_name: "Backlog" },
          { state: "done", column_name: "Done" },
        ],
        tag_map: [{ tag_id: 7, tag_title: "Defect", label: "bug" }],
        mark_completed_on_done: true,
      }),
    );
    expect(screen.getByTestId("weeek-project-summary").textContent).toBe("Platform Delivery");
    expect(within(region("Connection")).getByText("5 minutes")).toBeTruthy();
    const rules = importBlock().getByRole("list", { name: "Rules: column → state" });
    expect(rules.textContent).toContain("Bugs");
    expect(rules.textContent).toContain("inbox");
    expect(importBlock().getByText("Filter on: Alex")).toBeTruthy();
    expect(statusesBlock().getByRole("list", { name: "Statuses" }).textContent).toContain("Backlog");
    expect(statusesBlock().getAllByText("Completion column")).toHaveLength(1);
    expect(statusesBlock().getAllByText("on", { selector: "dd *" })).toHaveLength(2);
    expect(tagsBlock().getByRole("list", { name: "Tags ↔ labels" }).textContent).toContain("Defect");
    expect(commentsBlock().getByText("Comments are not synced.")).toBeTruthy();
  });

  it("falls back to 'Project #id' and '#id' of a tag when the names were not recorded", async () => {
    await mountWith(docOf({ project_name: undefined, tag_map: [{ tag_id: 7, label: "bug" }] }));
    expect(screen.getByTestId("weeek-project-summary").textContent).toBe("Project #101");
    expect(tagsBlock().getByText("#7")).toBeTruthy();
  });

  it("says that empty rules, an empty map and empty tags are empty", async () => {
    await mountWith(docOf({ import_rules: [], status_map: [] }));
    expect(importBlock().getByText(/No rules: no task is imported/)).toBeTruthy();
    expect(statusesBlock().getByText(/The map is empty: nothing moves between columns/)).toBeTruthy();
    expect(tagsBlock().getByText("The map is empty: tags and labels are not synced.")).toBeTruthy();
  });

  it("offers 'Edit settings', 'Disable sync' and 'Remove binding…' for an enabled binding, no 'Enable sync'", async () => {
    await mountWith(docOf());
    expect(button("Edit settings")).toBeTruthy();
    expect(button("Disable sync")).toBeTruthy();
    expect(button("Remove binding…")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Enable sync" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Save settings" })).toBeNull();
  });

  it("V2: a member sees the summaries with no control", async () => {
    h.manages = false;
    await mountWith(docOf({ last_pass: PASS }));
    expect(screen.getByTestId("weeek-project-summary")).toBeTruthy();
    for (const name of ["Import", "Statuses", "Tags ↔ labels", "Comments"]) expect(region(name)).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Actions" })).toBeNull();
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByRole("combobox")).toBeNull();
    expect(screen.queryByRole("checkbox")).toBeNull();
  });

  it("V1: a member of a team with no binding sees no settings block", async () => {
    h.manages = false;
    await mountWith({ token_set: false, binding: null });
    for (const name of ["Connection", "Import", "Statuses", "Tags ↔ labels", "Comments"]) {
      expect(screen.queryByRole("region", { name })).toBeNull();
    }
  });

  it("M1: without a token every block is locked and offers no control", async () => {
    await mountWith({ token_set: false, binding: null });
    expect(within(region("Connection")).getByText("Save a token to load projects.")).toBeTruthy();
    for (const name of ["Import", "Statuses", "Tags ↔ labels", "Comments"]) {
      expect(within(region(name)).getByText("Save a token first.")).toBeTruthy();
    }
    expect(screen.queryByRole("combobox")).toBeNull();
    expect(screen.queryByRole("button", { name: "Create binding" })).toBeNull();
    expect(getBoardStates).not.toHaveBeenCalled();
  });

  it("reads no list on open and while polling (С12)", async () => {
    await mountWith(docOf());
    await act(async () => {
      await store.read();
      await store.read();
    });
    for (const fn of [listProjects, listColumns, listMembers, listTags, getBoardStates, getLabels, putToken]) {
      expect(fn).not.toHaveBeenCalled();
    }
  });
});

// =============================================================================================
describe("the forced-done text and the counter hints", () => {
  it("shows the whole rule in the statuses block, in the summary and in the form", async () => {
    await mountWith(docOf());
    const block = screen.getByTestId("weeek-forced-done");
    expect(region("Statuses").contains(block)).toBe(true);
    expect(block.textContent).toContain("Done in WEEEK first.");
    expect(block.textContent).toContain("the card is force-closed: it moves to done with the reason weeek_completed");
    expect(block.textContent).toContain("To put the card back to work, reopen it in iterion.");
    await openEdit();
    expect(screen.getByTestId("weeek-forced-done").textContent).toContain("Done in WEEEK first.");
  });

  it("links the 'Force-closed' counter to the text: the link moves focus and leaves the address alone", async () => {
    await mountWith(docOf({ last_pass: PASS }));
    const dt = screen.getByText("Force-closed", { selector: "dt" });
    const link = within(dt.parentElement as HTMLElement).getByRole("link", { name: "Details" });
    const before = window.location.href;
    fireEvent.click(link);
    expect(document.activeElement).toBe(screen.getByTestId("weeek-forced-done"));
    expect(window.location.href).toBe(before);
  });
});

// =============================================================================================
describe("the connection block (С3)", () => {
  it("has no board to choose and says the sync works with every board", async () => {
    await mountWith(docOf());
    await openEdit();
    expect(screen.queryByRole("combobox", { name: /board/i })).toBeNull();
    expect(within(region("Connection")).getByText(/works with every board of the project/)).toBeTruthy();
  });

  it("'Edit settings' reads the lists and the native board, and again on every entry", async () => {
    await mountWith(docOf());
    await openEdit();
    expect(listProjects).toHaveBeenCalledWith("team-1");
    expect(listMembers).toHaveBeenCalledWith("team-1");
    expect(listTags).toHaveBeenCalledWith("team-1");
    expect(listColumns).toHaveBeenCalledWith("team-1", 101);
    expect(getBoardStates).toHaveBeenCalledTimes(1);
    expect(getLabels).toHaveBeenCalledTimes(1);
    fireEvent.click(button("Cancel"));
    await screen.findByRole("button", { name: "Edit settings" });
    await openEdit();
    expect(listProjects).toHaveBeenCalledTimes(2);
    expect(listColumns).toHaveBeenCalledTimes(2);
  });

  it("keeps a saved project that WEEEK no longer lists chosen and marks it", async () => {
    listProjects.mockResolvedValue([PROJECTS[1]!]);
    await mountWith(docOf());
    await openEdit();
    expect(projectField().textContent).toContain("Platform Delivery");
    expect(within(region("Connection")).getByText("not found in WEEEK")).toBeTruthy();
    expect(projectField().getAttribute("aria-invalid")).toBe("true");
  });

  it("shows the explaining text for an empty list of projects", async () => {
    listProjects.mockResolvedValue([]);
    await mountWith(docOf());
    await openEdit();
    expect(screen.getByText("The token's owner sees no projects in WEEEK.")).toBeTruthy();
  });

  it("a failed list shows its own error with 'Retry', which reads that list only", async () => {
    listProjects.mockRejectedValueOnce(new ApiError(422, "API error 422: x", "token_rejected"));
    await mountWith(docOf());
    await openEdit();
    expect(screen.getByText("The list could not be loaded.")).toBeTruthy();
    expect(screen.getByText(/Token not accepted\. WEEEK did not accept the token/)).toBeTruthy();
    expect(projectField().disabled).toBe(true);
    fireEvent.click(button("Retry"));
    await waitFor(() => expect(screen.queryByText("The list could not be loaded.")).toBeNull());
    expect(listProjects).toHaveBeenCalledTimes(2);
    expect(listColumns).toHaveBeenCalledTimes(1);
    expect(listMembers).toHaveBeenCalledTimes(1);
  });

  it("in the creation form 'Retry' of the project list reads the projects only", async () => {
    listProjects.mockRejectedValueOnce(new ApiError(502, "API error 502: x", "weeek_unavailable"));
    await mountWith({ token_set: true, binding: null });
    fireEvent.click(button("Load projects"));
    const connection = within(region("Connection"));
    expect(await connection.findByText("The list could not be loaded.")).toBeTruthy();
    await listsIn();
    fireEvent.click(connection.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(connection.queryByText("The list could not be loaded.")).toBeNull());
    expect(listProjects).toHaveBeenCalledTimes(2);
    expect(listMembers).toHaveBeenCalledTimes(1);
    expect(listTags).toHaveBeenCalledTimes(1);
  });

  it("when the states of the native board cannot be read, the rules and the map are not editable and are saved unchanged", async () => {
    getBoardStates.mockRejectedValueOnce(new Error("boom"));
    await mountWith(docOf());
    fireEvent.click(button("Edit settings"));
    const unavailable = /The states of the native board could not be read, so the import rules/;
    expect(await importBlock().findByText(unavailable)).toBeTruthy();
    expect(statusesBlock().getByText(unavailable)).toBeTruthy();
    expect(importBlock().getByRole("button", { name: "Retry" })).toBeTruthy();
    expect(statusesBlock().getByRole("button", { name: "Retry" })).toBeTruthy();
    await listsIn();
    expect(importBlock().queryByRole("button", { name: "Add rule" })).toBeNull();
    expect(statusesBlock().queryByRole("button", { name: "Add row" })).toBeNull();
    expect(importBlock().queryByRole("group", { name: "Rule 1" })).toBeNull();
    expect(statusesBlock().queryByRole("group", { name: "Row 1" })).toBeNull();
    // The other blocks work.
    expect(intervalField().disabled).toBe(false);
    expect(addTag().disabled).toBe(false);
    expect(checkbox("From iterion to WEEEK").disabled).toBe(false);
    change(intervalField(), "300");
    const body = await savedBody();
    expect(body.import_rules).toEqual([{ column_name: "Bugs", state: "inbox" }]);
    expect(body.status_map).toEqual([{ state: "backlog", column_name: "Backlog" }]);
    expect(body.interval_seconds).toBe(300);
  });

  it("'Retry' reads the states of the native board again and opens the rules and the map", async () => {
    getBoardStates.mockRejectedValueOnce(new Error("boom"));
    await mountWith(docOf());
    fireEvent.click(button("Edit settings"));
    fireEvent.click(await importBlock().findByRole("button", { name: "Retry" }));
    await waitFor(() => expect(addRule().disabled).toBe(false));
    expect(addStatus().disabled).toBe(false);
    expect(rule(1)).toBeTruthy();
    expect(statusRow(1)).toBeTruthy();
    expect(getBoardStates).toHaveBeenCalledTimes(2);
  });

  it("does not retry a failed list by itself", async () => {
    listMembers.mockRejectedValue(new ApiError(429, "API error 429: x", "weeek_rate_limited"));
    await mountWith(docOf());
    await openEdit();
    expect(importBlock().getByText("The list could not be loaded.")).toBeTruthy();
    await act(async () => {
      await Promise.resolve();
    });
    expect(listMembers).toHaveBeenCalledTimes(1);
  });

  it("offers exactly the set of intervals and keeps a saved value outside it, sent unchanged", async () => {
    await mountWith(docOf({ interval_seconds: 90 }));
    await openEdit();
    expect(Array.from(intervalField().options).map((o) => o.value)).toEqual([
      "90",
      "60",
      "120",
      "300",
      "900",
      "1800",
      "3600",
    ]);
    expect(intervalField().value).toBe("90");
    fireEvent.click(checkbox("Set the completion mark in WEEEK when a card goes to done"));
    expect((await savedBody()).interval_seconds).toBe(90);
  });
});

// =============================================================================================
describe("a saved token and no project yet (С2, B2)", () => {
  it("locks only the column name fields, saying that a project is needed", async () => {
    await mountWith({ token_set: true, binding: null });
    fireEvent.click(button("Load projects"));
    await waitFor(() => expect(addRule().disabled).toBe(false));
    await listsIn();
    expect(importBlock().getByText("Choose a project first.")).toBeTruthy();
    expect(statusesBlock().getByText("Choose a project first.")).toBeTruthy();
    expect(tagsBlock().queryByText("Choose a project first.")).toBeNull();
    expect(commentsBlock().queryByText("Choose a project first.")).toBeNull();

    fireEvent.click(addRule());
    expect(ruleColumn(1).disabled).toBe(true);
    expect(ruleState(1).disabled).toBe(false);
    fireEvent.click(addStatus());
    expect(statusColumn(1).disabled).toBe(true);
    expect(statusState(1).disabled).toBe(false);
    fireEvent.click(addTag());
    expect(tagPicker(1).disabled).toBe(false);
    expect(tagLabel(1).disabled).toBe(false);
    expect(checkbox("From WEEEK to iterion").disabled).toBe(false);
    expect(checkbox("From iterion to WEEEK").disabled).toBe(false);

    expect(checkbox("Filter by assignee").disabled).toBe(false);
    expect(importBlock().getByRole("list", { name: "Members" }).textContent).toContain("Alex");
    expect(listColumns).not.toHaveBeenCalled();
  });
});

// =============================================================================================
describe("the import rules (С4)", () => {
  it("adds a rule with focus on its column, and sends the rows in the order shown", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(addRule());
    await waitFor(() => expect(document.activeElement).toBe(ruleColumn(2)));
    await choose(ruleColumn(2), /^In review/);
    change(ruleState(2), "ready");
    // A rule with a new column widens the import: the save asks (D3).
    replace.mockResolvedValue(docOf());
    fireEvent.click(saveButton());
    await confirmDialog("Save");
    await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
    expect(replace.mock.calls[0]![1].import_rules).toEqual([
      { column_name: "Bugs", state: "inbox" },
      { column_name: "In review", state: "ready" },
    ]);
  });

  it("changes the order with the arrows, keeps focus on the pressed button and sends the new order", async () => {
    await mountWith(
      docOf({
        import_rules: [
          { column_name: "Bugs", state: "inbox" },
          { column_name: "In review", state: "ready" },
        ],
      }),
    );
    await openEdit();
    fireEvent.click(button("Move rule 2 up"));
    await waitFor(() => expect(document.activeElement).toBe(button("Move rule 1 up")));
    expect(button("Move rule 1 up").getAttribute("aria-disabled")).toBe("true");
    expect((await savedBody()).import_rules).toEqual([
      { column_name: "In review", state: "ready" },
      { column_name: "Bugs", state: "inbox" },
    ]);
    // Reordering alone does not widen the import.
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("ФТ-2.6: a second rule for the same column, in another case, blocks the save and writes nothing", async () => {
    await mountWith(docOf({ import_rules: [{ column_name: "Баги", state: "inbox" }] }));
    await openEdit();
    fireEvent.click(addRule());
    await typeName(ruleColumn(2), "баги");
    change(ruleState(2), "ready");
    const message = "Column баги repeats rule 1 (state inbox): one column cannot give two states.";
    expect(within(rule(2)).getByText(message)).toBeTruthy();
    expect(within(rule(1)).queryByText(/repeats rule/)).toBeNull();
    expect(ruleColumn(2).getAttribute("aria-invalid")).toBe("true");
    expect(importBlock().getByText("Problems in this block: 1")).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
    fireEvent.click(saveButton());
    expect(replace).not.toHaveBeenCalled();
  });

  it("calls a half-filled rule incomplete; removing it unblocks the save", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(addRule());
    change(ruleState(2), "ready");
    expect(within(rule(2)).getByText("Choose both a column name and a state, or remove the rule.")).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
    fireEvent.click(button("Remove rule 2: — → ready"));
    expect(importBlock().queryByRole("group", { name: "Rule 2" })).toBeNull();
    fireEvent.click(button("Remove rule 1: Bugs → inbox"));
    expect(saveButton().disabled).toBe(false);
    expect((await savedBody()).import_rules).toEqual([]);
  });

  it("keeps the rules by name when the project changes and marks a name the new project has not", async () => {
    await mountWith(docOf());
    await openEdit();
    await choose(projectField(), /Customer Success/);
    await waitFor(() => expect(listColumns).toHaveBeenCalledWith("team-1", 102));
    await listsIn();
    expect(ruleColumn(1).textContent).toContain("Bugs");
    expect(
      within(rule(1)).getByText("The chosen project has no column with this name: the rule would do nothing."),
    ).toBeTruthy();
    // A mark never blocks the save.
    expect(saveButton().disabled).toBe(false);
  });
});

// =============================================================================================
describe("the column name choice (С5, ФТ-5.6)", () => {
  it("shows one list of names with where each is, and marks a board with two of one name", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(statusColumn(1));
    const list = within(await screen.findByRole("listbox"));
    expect(list.getAllByRole("option")).toHaveLength(5);
    expect(list.getByRole("option", { name: /^Backlog/ }).textContent).toContain("on every board");
    expect(list.getByRole("option", { name: /^In review/ }).textContent).toContain("on 1 of 2 boards");
    expect(list.getByRole("option", { name: /^Ready/ }).textContent).toContain(
      "Two or more columns with this name on board Sprint board",
    );
  });

  it("ФТ-5.6: a row whose column a board has not says which boards have it and which have not", async () => {
    await mountWith(docOf({ status_map: [{ state: "ready", column_name: "In review" }] }));
    await openEdit();
    expect(
      within(statusRow(1)).getByText("Acts on boards: Sprint board. There is no column with this name on: Bugs board."),
    ).toBeTruthy();
    expect(saveButton().disabled).toBe(true); // no edit yet, no violation either
    expect(statusesBlock().queryByText(/Problems in this block/)).toBeNull();
  });

  it("names the unread boards of an incomplete list", async () => {
    listColumns.mockResolvedValue({
      columns: COLUMNS_101.columns,
      complete: false,
      unread_boards: [{ id: 204, name: "Old board", error_code: "weeek_unavailable" }],
    });
    await mountWith(docOf());
    await openEdit();
    expect(screen.getAllByText(/these boards were not read: Old board \(WEEEK unavailable/).length).toBeGreaterThan(0);
  });

  it("lets a name be typed while the list cannot be read, and leaves the rows as they are", async () => {
    listColumns.mockRejectedValue(new ApiError(502, "API error 502: x", "weeek_unavailable"));
    await mountWith(docOf());
    await openEdit();
    expect(statusesBlock().getByText("The list could not be loaded.")).toBeTruthy();
    expect(within(statusRow(1)).getByText(/The name could not be checked/)).toBeTruthy();
    await typeName(statusColumn(1), "QA");
    expect(statusColumn(1).textContent).toContain("QA");
    expect((await savedBody()).status_map).toEqual([{ state: "backlog", column_name: "QA" }]);
  });

  it("is usable from the keyboard: arrows and Enter take a name, Escape returns to the control", async () => {
    await mountWith(docOf());
    await openEdit();
    const control = statusColumn(1);
    control.focus();
    fireEvent.click(control); // Enter or Space on a focused button is a click
    const search = await screen.findByRole("combobox", { name: "Search…" });
    fireEvent.keyDown(search, { key: "ArrowDown" });
    fireEvent.keyDown(search, { key: "Enter" });
    expect(statusColumn(1).textContent).toContain("Bugs");
    // Opened again, the list stands on the chosen name: Enter at once keeps it.
    fireEvent.click(statusColumn(1));
    fireEvent.keyDown(await screen.findByRole("combobox", { name: "Search…" }), { key: "Enter" });
    expect(statusColumn(1).textContent).toContain("Bugs");
    fireEvent.click(statusColumn(1));
    fireEvent.keyDown(await screen.findByRole("combobox", { name: "Search…" }), { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(statusColumn(1)));
  });
});

// =============================================================================================
describe("the assignee filter (С6)", () => {
  it("ФТ-3.5: a new binding has the filter on with the token's owner chosen, and sends it", async () => {
    await openCreate();
    expect(checkbox("Filter by assignee").checked).toBe(true);
    const chips = importBlock().getByRole("list", { name: "Members" });
    expect(chips.textContent).toContain("Alex");
    expect(chips.textContent).toContain("token owner");
    create.mockResolvedValue(docOf({ enabled: false, health: "disabled" }));
    fireEvent.click(button("Create binding"));
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
    expect(create.mock.calls[0]![1]).toMatchObject({
      assignee_filter: true,
      assignee_members: [{ id: OWNER.id }],
    });
  });

  it("leaves the members out of a creation when their list could not be read", async () => {
    listMembers.mockRejectedValue(new ApiError(502, "API error 502: x", "weeek_unavailable"));
    await openCreate();
    expect(importBlock().getByText("The token owner is chosen when the binding is created.")).toBeTruthy();
    create.mockResolvedValue(docOf({ enabled: false, health: "disabled" }));
    fireEvent.click(button("Create binding"));
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
    expect(create.mock.calls[0]![1]).not.toHaveProperty("assignee_members");
  });

  it("says so when the token owner is not a member, leaves the members out and shows the server's refusal", async () => {
    listMembers.mockResolvedValue([KIM]);
    await openCreate();
    expect(importBlock().getByText(/The token owner is not among the workspace members/)).toBeTruthy();
    create.mockRejectedValue(
      new ApiError(400, "API error 400: x", "validation_failed", "the settings are invalid", {
        violations: [{ code: "member_not_found", field: "assignee_members", message: "m" }],
      }),
    );
    fireEvent.click(button("Create binding"));
    expect(
      await importBlock().findByText(
        "The token owner is not among the workspace members: choose members or save an empty list.",
      ),
    ).toBeTruthy();
    expect(create.mock.calls[0]![1]).not.toHaveProperty("assignee_members");
  });

  it("sends the members the operator chose when the token owner is not a member", async () => {
    listMembers.mockResolvedValue([KIM]);
    await openCreate();
    await choose(button("Add a member"), /^Kim/);
    create.mockResolvedValue(docOf({ enabled: false, health: "disabled" }));
    fireEvent.click(button("Create binding"));
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
    expect(create.mock.calls[0]![1].assignee_members).toEqual([{ id: KIM.id }]);
  });

  it("allows an empty choice, saying that nothing is imported", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(button("Remove member Alex"));
    expect(importBlock().getByText(/The filter is on and no member is chosen/)).toBeTruthy();
    expect((await savedBody()).assignee_members).toEqual([]);
  });

  it("keeps a member that left the workspace, marked", async () => {
    await mountWith(docOf({ assignee_members: [{ id: "user-gone-0009", name: "Sam" }] }));
    await openEdit();
    const chips = importBlock().getByRole("list", { name: "Members" });
    expect(chips.textContent).toContain("Sam");
    expect(chips.textContent).toContain("not in the WEEEK workspace");
  });

  it("keeps the chosen members when the filter is turned off", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(checkbox("Filter by assignee"));
    expect(importBlock().getByText(/The filter is off/)).toBeTruthy();
    replace.mockResolvedValue(docOf({ assignee_filter: false }));
    fireEvent.click(saveButton());
    await confirmDialog("Save");
    await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
    expect(replace.mock.calls[0]![1]).toMatchObject({
      assignee_filter: false,
      assignee_members: [{ id: OWNER.id }],
    });
  });
});

// =============================================================================================
describe("the statuses block (С7)", () => {
  it("marks BOTH rows of a repeated state and of a repeated column, and blocks the save", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(addStatus());
    await waitFor(() => expect(document.activeElement).toBe(statusState(2)));
    change(statusState(2), "backlog");
    await choose(statusColumn(2), /^Done/);
    expect(within(statusRow(1)).getByText("State backlog is already mapped to column Done.")).toBeTruthy();
    expect(within(statusRow(2)).getByText("State backlog is already mapped to column Backlog.")).toBeTruthy();
    expect(statusState(1).getAttribute("aria-invalid")).toBe("true");
    change(statusState(2), "ready");
    await choose(statusColumn(2), /^Backlog/);
    expect(within(statusRow(1)).getByText("Column Backlog is already mapped to state ready.")).toBeTruthy();
    expect(within(statusRow(2)).getByText("Column Backlog is already mapped to state backlog.")).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
  });

  it("calls a half-filled row incomplete and allows an empty map", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(addStatus());
    change(statusState(2), "ready");
    expect(within(statusRow(2)).getByText("Choose both a state and a column name, or remove the row.")).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
    fireEvent.click(button("Remove row ready ↔ —"));
    fireEvent.click(button("Remove row backlog ↔ Backlog"));
    expect((await savedBody()).status_map).toEqual([]);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("marks the completion row, and says so when no row is mapped to done", async () => {
    await mountWith(docOf());
    await openEdit();
    expect(statusesBlock().getByText(/No column is mapped to done/)).toBeTruthy();
    fireEvent.click(addStatus());
    change(statusState(2), "done");
    await choose(statusColumn(2), /^Done/);
    expect(within(statusRow(2)).getByText("Completion column")).toBeTruthy();
    expect(statusesBlock().queryByText(/No column is mapped to done/)).toBeNull();
  });

  it("lists the states without a column and the column names without a state", async () => {
    await mountWith(docOf());
    await openEdit();
    const items = (name: string) =>
      within(statusesBlock().getByRole("list", { name }))
        .getAllByRole("listitem")
        .map((li) => li.textContent);
    expect(items("States without a column")).toEqual(["inbox", "ready", "in_progress", "done"]);
    expect(items("Column names without a state")).toEqual(["Bugs", "Done", "In review", "Ready"]);
  });

  it("has two checkboxes with the defaults of a new binding and sends them", async () => {
    await openCreate();
    const mark = checkbox("Set the completion mark in WEEEK when a card goes to done");
    const close = checkbox("Close the card when the task is completed in WEEEK");
    expect(mark.checked).toBe(false);
    expect(close.checked).toBe(true);
    fireEvent.click(mark);
    fireEvent.click(close);
    create.mockResolvedValue(docOf({ enabled: false, health: "disabled" }));
    fireEvent.click(button("Create binding"));
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
    expect(create.mock.calls[0]![1]).toMatchObject({ mark_completed_on_done: true, close_on_completed: false });
  });

  it("ФТ-5.3: warns of two columns of one name on a board and lists the move the last pass skipped", async () => {
    await mountWith(
      docOf({
        status_map: [{ state: "ready", column_name: "Ready" }],
        degraded: {
          skips: [{ task_id: 55, board_title: "Sprint board", column_name: "Ready", reason: "column_ambiguous" }],
        },
      }),
    );
    expect(screen.getByTestId("weeek-skips").textContent).toContain(
      "Task #55, board «Sprint board», column «Ready»: the board has two or more such columns",
    );
    await openEdit();
    expect(
      within(statusRow(1)).getByText(
        "Two or more columns with this name on board Sprint board: moving a task there is skipped.",
      ),
    ).toBeTruthy();
  });

  it("shows ten skipped moves and the rest behind 'Show all'", async () => {
    const skips = Array.from({ length: 12 }, (_, i) => ({
      task_id: i + 1,
      board_title: "Sprint board",
      column_name: "Ready",
      reason: "column_absent",
    }));
    await mountWith(docOf({ degraded: { skips } }));
    const list = within(screen.getByTestId("weeek-skips"));
    expect(list.getAllByRole("listitem")).toHaveLength(10);
    fireEvent.click(list.getByRole("button", { name: "Show all: 12" }));
    expect(list.getAllByRole("listitem")).toHaveLength(12);
  });

  it("ФТ-20.6: a renamed column leaves its rows marked 'no column' with their counts, and nothing is dropped", async () => {
    await mountWith(
      docOf({
        import_rules: [{ column_name: "QA", state: "inbox" }],
        status_map: [{ state: "ready", column_name: "QA" }],
        degraded: {
          rows: [
            { list: "import_rules", state: "inbox", column_name: "QA", reason: "column_missing", affected: 0 },
            { list: "status_map", state: "ready", column_name: "QA", reason: "column_missing", affected: 3 },
          ],
        },
      }),
    );
    expect(importBlock().getByText(/No column named QA on any board of the project: the rule does nothing/)).toBeTruthy();
    expect(
      statusesBlock().getByText(/No column named QA on any board: the row is inert\. Cards in state ready without a column: 3\./),
    ).toBeTruthy();
    await openEdit();
    expect(statusColumn(1).textContent).toContain("QA");
    expect(within(statusRow(1)).getByText(/Cards in state ready without a column: 3/)).toBeTruthy();
    // The note is the server's about the SAVED row: an edited row loses it.
    await choose(statusColumn(1), /^Done/);
    expect(within(statusRow(1)).queryByText(/without a column: 3/)).toBeNull();
  });
});

// =============================================================================================
describe("the tags block (С8)", () => {
  async function addTagRow(n: number, tag: RegExp | null, label: string) {
    fireEvent.click(addTag());
    if (tag) await choose(tagPicker(n), tag);
    if (label) change(tagLabel(n), label);
  }

  it("maps a tag to a label, suggests the board's labels and sends ids, not titles", async () => {
    await mountWith(docOf());
    await openEdit();
    await addTagRow(1, /^Defect/, "bug");
    await waitFor(() =>
      expect(Array.from(document.querySelectorAll("datalist option")).map((o) => o.getAttribute("value"))).toEqual([
        "bug",
        "urgent",
      ]),
    );
    expect((await savedBody()).tag_map).toEqual([{ tag_id: 7, label: "bug" }]);
  });

  it("marks both rows of a repeated tag or label, and an incomplete row, and blocks the save", async () => {
    await mountWith(docOf({ tag_map: [{ tag_id: 7, tag_title: "Defect", label: "bug" }] }));
    await openEdit();
    await addTagRow(2, /^Urgent/, "bug");
    expect(within(tagRow(1)).getByText("Label bug is already mapped to tag Urgent.")).toBeTruthy();
    expect(within(tagRow(2)).getByText("Label bug is already mapped to tag Defect.")).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
    await choose(tagPicker(2), /^Defect/);
    expect(within(tagRow(1)).getByText("Tag Defect is already mapped to label bug.")).toBeTruthy();
    change(tagLabel(2), "");
    expect(within(tagRow(2)).getByText("Choose both a tag and a label, or remove the row.")).toBeTruthy();
  });

  it("marks a tag the workspace no longer has, once the list is read", async () => {
    await mountWith(docOf({ tag_map: [{ tag_id: 99, tag_title: "Old", label: "old" }] }));
    expect(tagsBlock().queryByText(/The tag is not in the WEEEK workspace/)).toBeNull();
    await openEdit();
    expect(within(tagRow(1)).getByText(/The tag is not in the WEEEK workspace/)).toBeTruthy();
  });

  it("warns of the labels that start a bot and keeps the standing note", async () => {
    await mountWith(
      docOf({
        tag_map: [
          { tag_id: 7, tag_title: "Defect", label: "triage:auto" },
          { tag_id: 8, tag_title: "Urgent", label: "needs:approval" },
        ],
      }),
    );
    expect(tagsBlock().getAllByText(/starts a bot: any tag set in WEEEK/)).toHaveLength(2);
    expect(tagsBlock().getByText(/A subscription that consumes the label is safer/)).toBeTruthy();
    // A warning never blocks: the form of another field saves.
    await openEdit();
    fireEvent.click(checkbox("Set the completion mark in WEEEK when a card goes to done"));
    expect(saveButton().disabled).toBe(false);
  });
});

// =============================================================================================
describe("the comments block (С9)", () => {
  it("is off in both directions on a new binding and says who writes to WEEEK", async () => {
    await openCreate();
    expect(checkbox("From WEEEK to iterion").checked).toBe(false);
    expect(checkbox("From iterion to WEEEK").checked).toBe(false);
    expect(commentsBlock().getByText(/written to the task in WEEEK on behalf of the token's owner/)).toBeTruthy();
    expect(commentsBlock().queryByText(/Comments written since/)).toBeNull();
    expect(commentsBlock().getByText(/The prefix applies only to comments sent to WEEEK/)).toBeTruthy();
  });

  it("shows since when only under a direction that is on", async () => {
    await mountWith(docOf({ comments_from_weeek: true, comments_from_weeek_since: "2026-11-27T10:00:00.000Z" }));
    await openEdit();
    expect(commentsBlock().getAllByText(/Comments written since/)).toHaveLength(1);
    fireEvent.click(checkbox("From WEEEK to iterion"));
    expect(commentsBlock().queryByText(/Comments written since/)).toBeNull();
  });

  it("inserts a variable at the cursor and sends the template as typed", async () => {
    await mountWith(docOf());
    await openEdit();
    change(prefixField(), "ab ");
    prefixField().setSelectionRange(1, 1);
    fireEvent.click(button("Insert {{bot}}"));
    expect(prefixField().value).toBe("a{{bot}}b ");
    expect((await savedBody()).comment_prefix).toBe("a{{bot}}b ");
  });

  it("allows an empty template: it is the default and is not sent", async () => {
    await mountWith(docOf({ comment_prefix: "[x] " }));
    await openEdit();
    change(prefixField(), "");
    expect(prefixField().placeholder).toBe("[iterion · {{bot}}] ");
    expect(await savedBody()).not.toHaveProperty("comment_prefix");
  });

  it("shows the server's refusal of the template at the field", async () => {
    await mountWith(docOf());
    await openEdit();
    change(prefixField(), "{{nope}}");
    replace.mockRejectedValue(
      new ApiError(400, "API error 400: x", "validation_failed", "x", {
        violations: [{ code: "comment_prefix_invalid", field: "comment_prefix", message: "unknown variable nope" }],
      }),
    );
    fireEvent.click(saveButton());
    expect(await commentsBlock().findByText("The prefix template is invalid: unknown variable nope")).toBeTruthy();
    expect(prefixField().getAttribute("aria-invalid")).toBe("true");
    change(prefixField(), "ok ");
    expect(commentsBlock().queryByText(/The prefix template is invalid/)).toBeNull();
  });
});

// =============================================================================================
describe("the confirmations (С10)", () => {
  async function enableOf(over: Partial<WeeekBinding>) {
    await mountWith(docOf({ enabled: false, health: "disabled", ...over }));
    fireEvent.click(button("Enable sync"));
    await screen.findByRole("dialog");
    return dialog();
  }

  it("D1: the first enable names the project, the rules and the filter; cancelling sends nothing", async () => {
    const d = await enableOf({ comments_from_weeek: true });
    expect(d.getByText("Start importing tasks from project «Platform Delivery»?")).toBeTruthy();
    expect(d.getByText(/every board of the project.*Rules: Bugs → inbox\. Filter on: Alex\./)).toBeTruthy();
    expect(d.getByText("The comments of each task are copied to its new card.")).toBeTruthy();
    fireEvent.click(d.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(enable).not.toHaveBeenCalled();
  });

  it("D1: without rules, and with an empty active filter, says no card is created", async () => {
    const noRules = await enableOf({ import_rules: [] });
    expect(noRules.getByText(/No import rules are set, so no card is created/)).toBeTruthy();
    remount();
    const noMembers = await enableOf({ assignee_members: [] });
    expect(noMembers.getByText(/The assignee filter is on and no member is chosen/)).toBeTruthy();
  });

  it("D1: confirming sends R8; a binding that has passed enables with no question", async () => {
    enable.mockResolvedValue(docOf({ health: "waiting" }));
    await enableOf({});
    await confirmDialog("Enable");
    await waitFor(() => expect(enable).toHaveBeenCalledWith("team-1"));
    remount();
    enable.mockClear();
    await mountWith(docOf({ enabled: false, health: "disabled", last_pass: PASS }));
    fireEvent.click(button("Enable sync"));
    await waitFor(() => expect(enable).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("D2: a change of the project asks first; cancelling keeps the form, confirming sends the new project", async () => {
    await mountWith(docOf());
    await openEdit();
    await choose(projectField(), /Customer Success/);
    fireEvent.click(saveButton());
    expect(await screen.findByText("Switch to project «Customer Success»?")).toBeTruthy();
    expect(dialog().getByText(/Cards of the previous project stay on the native board/)).toBeTruthy();
    fireEvent.click(dialog().getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(replace).not.toHaveBeenCalled();
    replace.mockResolvedValue(docOf({ project_id: 102, project_name: "Customer Success" }));
    fireEvent.click(saveButton());
    await confirmDialog("Save and switch");
    await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
    expect(replace.mock.calls[0]![1].project_id).toBe(102);
  });

  it.each([
    ["the filter turned off", "the assignee filter is turned off"],
    ["a member added", "members are added to the filter"],
    ["a rule added", "import rules are added"],
  ])("D3: asks when a save widens the import: %s", async (kind, reason) => {
    await mountWith(docOf());
    await openEdit();
    if (kind === "the filter turned off") fireEvent.click(checkbox("Filter by assignee"));
    else if (kind === "a member added") await choose(button("Add a member"), /^Kim/);
    else {
      fireEvent.click(addRule());
      await choose(ruleColumn(2), /^In review/);
      change(ruleState(2), "ready");
    }
    fireEvent.click(saveButton());
    expect(await screen.findByText("Import more tasks?")).toBeTruthy();
    expect(dialog().getByRole("listitem").textContent).toBe(reason);
    fireEvent.click(dialog().getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(replace).not.toHaveBeenCalled();
  });

  it("D3: a narrowing and other edits save with no question", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(button("Remove member Alex"));
    change(ruleState(1), "backlog");
    change(intervalField(), "300");
    await savedBody();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("D4: turning comments to WEEEK on asks first", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(checkbox("From iterion to WEEEK"));
    fireEvent.click(saveButton());
    expect(await screen.findByText("Write comments to WEEEK?")).toBeTruthy();
    fireEvent.click(dialog().getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(replace).not.toHaveBeenCalled();
  });

  it("asks two questions of one save in one dialog with one confirmation", async () => {
    await mountWith(docOf());
    await openEdit();
    fireEvent.click(checkbox("Filter by assignee"));
    fireEvent.click(checkbox("From iterion to WEEEK"));
    fireEvent.click(saveButton());
    await screen.findByRole("dialog");
    expect(dialog().getByText("the assignee filter is turned off")).toBeTruthy();
    expect(dialog().getByText(/new comments of linked cards/)).toBeTruthy();
    replace.mockResolvedValue(docOf());
    await confirmDialog("Save");
    await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("'Remove binding…' asks, naming what goes and what stays; confirming returns to the first setup", async () => {
    await mountWith(docOf());
    fireEvent.click(button("Remove binding…"));
    expect(await screen.findByText("Remove the WEEEK binding?")).toBeTruthy();
    expect(dialog().getByText(/Cards and their links to WEEEK tasks stay on the board/)).toBeTruthy();
    fireEvent.click(dialog().getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(remove).not.toHaveBeenCalled();
    remove.mockResolvedValue(undefined);
    get.mockResolvedValue({ token_set: false, binding: null });
    fireEvent.click(button("Remove binding…"));
    await confirmDialog("Remove binding");
    expect(await screen.findByText("No token is saved.")).toBeTruthy();
    expect(screen.queryByText("The WEEEK binding was removed by someone else.")).toBeNull();
    expect(within(region("Connection")).getByText("Save a token to load projects.")).toBeTruthy();
  });

  it("'Cancel' asks before dropping edits, and leaves at once without them", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    fireEvent.click(button("Cancel"));
    expect(await screen.findByText("Discard unsaved changes?")).toBeTruthy();
    fireEvent.click(dialog().getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(intervalField().value).toBe("300");
    fireEvent.click(button("Cancel"));
    await confirmDialog("Discard");
    await screen.findByRole("button", { name: "Edit settings" });
    expect(replace).not.toHaveBeenCalled();
    await openEdit();
    expect(intervalField().value).toBe("120");
    fireEvent.click(button("Cancel"));
    await screen.findByRole("button", { name: "Edit settings" });
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});

// =============================================================================================
describe("unavailable buttons and their reasons", () => {
  it("'Enable sync' without a token is unavailable and says why; with an unknown token flag it is available", async () => {
    await mountWith(docOf({ enabled: false, health: "disabled" }, false));
    expect(button("Enable sync").disabled).toBe(true);
    expect(actions().getByText("Save a token first.")).toBeTruthy();
    expect(button("Enable sync").getAttribute("aria-describedby")).toBeTruthy();
    remount();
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
  });

  it("with unsaved edits 'Enable sync' of a disabled binding is unavailable too", async () => {
    await mountWith(docOf({ enabled: false, health: "disabled" }));
    await openEdit();
    expect(button("Enable sync").disabled).toBe(false);
    change(intervalField(), "300");
    expect(button("Enable sync").disabled).toBe(true);
    expect(screen.getByText("Save or cancel the changes first.")).toBeTruthy();
    expect(button("Enable sync").getAttribute("aria-describedby")).toBeTruthy();
  });

  it("blocks the buttons and the fields while a save runs, and sends one request", async () => {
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
    expect(projectField().disabled).toBe(true);
    fireEvent.click(saveButton());
    expect(replace).toHaveBeenCalledTimes(1);
    release(docOf({ interval_seconds: 300 }));
    expect(await screen.findByText("Settings saved. They apply from the next pass.")).toBeTruthy();
  });

  it("'Create binding' waits for a project and says so", async () => {
    await mountWith({ token_set: true, binding: null });
    expect(button("Create binding").disabled).toBe(true);
    expect(actions().getByText("Choose a project first.")).toBeTruthy();
    expect(button("Create binding").getAttribute("aria-describedby")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Enable sync" })).toBeNull();
  });
});

// =============================================================================================
describe("edits over polls and the order of answers (С12)", () => {
  it("a poll erases no edit and warns only when the saved settings changed; an untouched field follows", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    get.mockResolvedValue(docOf({ health: "pass_error", failure_streak: 1, last_pass: PASS }));
    await act(async () => {
      await store.read();
    });
    expect(intervalField().value).toBe("300");
    expect(screen.queryByText(/changed elsewhere/)).toBeNull();
    get.mockResolvedValue(docOf({ close_on_completed: false }));
    await act(async () => {
      await store.read();
    });
    expect(
      await screen.findByText("The binding was changed elsewhere while you were editing. Saving replaces those changes."),
    ).toBeTruthy();
    expect(intervalField().value).toBe("300");
    expect(checkbox("Close the card when the task is completed in WEEEK").checked).toBe(false);
  });

  it("a poll that started before a save and ends after it does not roll the saved answer back", async () => {
    await mountWith(docOf());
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
    expect(within(region("Connection")).getByText("5 minutes")).toBeTruthy();
  });

  it("drops the form, the edits and the lists when the active team changes", async () => {
    const view = await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    h.auth = { activeTeam: { team_id: "team-2", team_name: "Other" }, activeTeamID: "team-2" };
    get.mockResolvedValue(docOf());
    view.rerender(tree());
    await screen.findByRole("button", { name: "Edit settings" });
    expect(screen.queryByLabelText("Check WEEEK every", { selector: "select" })).toBeNull();
    await openEdit();
    expect(intervalField().value).toBe("120");
    expect(listProjects).toHaveBeenLastCalledWith("team-2");
  });
});

// =============================================================================================
describe("rights", () => {
  it("a team manager and local mode get the form", async () => {
    await mountWith(docOf());
    expect(button("Edit settings")).toBeTruthy();
    remount();
    useServerInfoStore.setState({ info: { mode: "local" } as never, loading: false });
    h.manages = false;
    await mountWith(docOf());
    expect(button("Edit settings")).toBeTruthy();
    expect(get).toHaveBeenLastCalledWith("local");
  });

  it("S3: a 403 on a save shows 'no access' and drops the form to read-only", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    replace.mockRejectedValue(new ApiError(403, "API error 403: admin or owner required"));
    fireEvent.click(saveButton());
    await waitFor(() => expect(screen.queryByRole("button", { name: "Save settings" })).toBeNull());
    expect(screen.getAllByText(/You do not have access to this/).length).toBeGreaterThan(0);
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByTestId("weeek-project-summary")).toBeTruthy();
  });
});

// =============================================================================================
describe("errors of an operation: text, place, focus (С13)", () => {
  const cases: [string, ApiError | TypeError, RegExp][] = [
    ["400 invalid_request", new ApiError(400, "API error 400: x", "invalid_request", "unknown field foo"), /The request was not accepted: unknown field foo/],
    ["403 without a code", new ApiError(403, "API error 403: admin or owner required"), /You do not have access to this/],
    ["404 unknown_team", new ApiError(404, "API error 404: x", "unknown_team"), /This team does not exist\./],
    ["404 binding_not_found", new ApiError(404, "API error 404: x", "binding_not_found"), /The binding no longer exists\. The screen was refreshed and your input is kept\./],
    ["404 weeek_not_found", new ApiError(404, "API error 404: x", "weeek_not_found"), /Not found\. WEEEK has no such project\./],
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
    get.mockResolvedValue(docOf());
    const save = saveButton();
    save.focus();
    fireEvent.click(save);
    const found = await screen.findAllByText(text);
    const banner = found.map((el) => el.closest("[role=alert]")).find((el) => el !== null) as HTMLElement | undefined;
    expect(banner, `${name}: a danger banner`).toBeTruthy();
    if (name.startsWith("403")) return; // the page drops to read-only: no button to focus
    // over the form, not in the actions block
    expect(actions().queryByText(text)).toBeNull();
    await waitFor(() => expect(screen.queryByRole("button", { name: "Save settings" })?.hasAttribute("disabled")).toBe(false));
    if (name === "409 token_not_set") {
      expect(document.activeElement).toBe(region("WEEEK token"));
    } else {
      expect(document.activeElement).toBe(saveButton());
    }
  });

  it("a 401 is the studio's end of session: nothing is reported", async () => {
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

  it("binding_not_found: the form moves to creation and keeps what was typed", async () => {
    await mountWith(docOf());
    await openEdit();
    change(intervalField(), "300");
    fireEvent.click(addStatus());
    change(statusState(2), "ready");
    await choose(statusColumn(2), /^In review/);
    replace.mockRejectedValue(new ApiError(404, "API error 404: x", "binding_not_found"));
    get.mockResolvedValue({ token_set: true, binding: null });
    fireEvent.click(saveButton());
    expect(await screen.findByRole("button", { name: "Create binding" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Save settings" })).toBeNull();
    expect(screen.getByText("The WEEEK binding was removed by someone else.")).toBeTruthy();
    expect(screen.getAllByText(/The binding no longer exists/).length).toBeGreaterThan(0);
    await waitFor(() => expect(statusState(2).value).toBe("ready"));
    expect(statusColumn(2).textContent).toContain("In review");
    expect(intervalField().value).toBe("300");
    expect(projectField().textContent).toContain("Platform Delivery");
  });

  it("binding_exists on a creation: the form moves to a change of the existing binding, input kept", async () => {
    await openCreate();
    change(intervalField(), "900");
    create.mockRejectedValue(new ApiError(409, "API error 409: x", "binding_exists"));
    get.mockResolvedValue(docOf());
    fireEvent.click(button("Create binding"));
    expect(await screen.findByRole("button", { name: "Save settings" })).toBeTruthy();
    expect(screen.getAllByText(/This team already has a WEEEK binding/).length).toBeGreaterThan(0);
    expect(intervalField().value).toBe("900");
  });

  it("validation_failed: 'Problems: N' over the form and each violation at its field, row or member", async () => {
    await mountWith(docOf({ tag_map: [{ tag_id: 7, tag_title: "Defect", label: "bug" }] }));
    await openEdit();
    change(intervalField(), "300");
    replace.mockRejectedValue(
      new ApiError(400, "API error 400: x", "validation_failed", "the settings are invalid", {
        violations: [
          { code: "project_not_found", field: "project_id", message: "p" },
          { code: "interval_too_long", field: "interval_seconds", message: "i" },
          { code: "a_rule_code", field: "import_rules[0].column_name", message: "the rule is refused" },
          { code: "state_not_on_board", field: "status_map[0].state", message: "s" },
          { code: "tag_not_found", field: "tag_map[0].tag_id", message: "t" },
          { code: "member_not_found", field: "assignee_members[0].id", message: "m" },
          { code: "a_future_code", field: "mystery", message: "the server's own text" },
        ],
      }),
    );
    fireEvent.click(saveButton());
    expect(await screen.findByText("The settings were not saved. Problems: 7")).toBeTruthy();
    const connection = within(region("Connection"));
    expect(connection.getByText("The selected project is not in the list of projects for this token.")).toBeTruthy();
    expect(connection.getByText("The interval is above the server limit of 315360000 seconds.")).toBeTruthy();
    expect(projectField().getAttribute("aria-invalid")).toBe("true");
    expect(intervalField().getAttribute("aria-invalid")).toBe("true");
    expect(within(rule(1)).getByText("the rule is refused")).toBeTruthy();
    expect(within(statusRow(1)).getByText("State backlog is not on the native board.")).toBeTruthy();
    expect(within(tagRow(1)).getByText("Tag Defect is not in the WEEEK workspace.")).toBeTruthy();
    expect(importBlock().getByText("Member Alex is not in the WEEEK workspace.")).toBeTruthy();
    expect(importBlock().getByText("Problems in this block: 2")).toBeTruthy();
    expect(screen.getByText("the server's own text")).toBeTruthy();
    // Editing a row drops its stale problem.
    change(statusState(1), "ready");
    expect(statusesBlock().queryByText(/is not on the native board/)).toBeNull();
  });

  it("puts a violation of index 1 on the second row of each table, not on the first", async () => {
    await mountWith(
      docOf({
        import_rules: [
          { column_name: "Bugs", state: "inbox" },
          { column_name: "Ready", state: "ready" },
        ],
        status_map: [
          { state: "backlog", column_name: "Backlog" },
          { state: "done", column_name: "Done" },
        ],
        tag_map: [
          { tag_id: 7, tag_title: "Defect", label: "bug" },
          { tag_id: 8, tag_title: "Urgent", label: "urgent" },
        ],
      }),
    );
    await openEdit();
    change(intervalField(), "300");
    replace.mockRejectedValue(
      new ApiError(400, "API error 400: x", "validation_failed", "the settings are invalid", {
        violations: [
          { code: "a_rule_code", field: "import_rules[1].column_name", message: "the rule is refused" },
          { code: "state_not_on_board", field: "status_map[1].state", message: "s" },
          { code: "tag_not_found", field: "tag_map[1].tag_id", message: "t" },
        ],
      }),
    );
    fireEvent.click(saveButton());
    expect(await screen.findByText("The settings were not saved. Problems: 3")).toBeTruthy();
    expect(within(rule(2)).getByText("the rule is refused")).toBeTruthy();
    expect(within(rule(1)).queryByText("the rule is refused")).toBeNull();
    expect(within(statusRow(2)).getByText("State done is not on the native board.")).toBeTruthy();
    expect(within(statusRow(1)).queryByText(/is not on the native board/)).toBeNull();
    expect(within(tagRow(2)).getByText("Tag Urgent is not in the WEEEK workspace.")).toBeTruthy();
    expect(within(tagRow(1)).queryByText(/is not in the WEEEK workspace/)).toBeNull();
  });

  it("R8, R9 and R10 refusals are told in the actions block, and the binding stays", async () => {
    await mountWith(docOf({ enabled: false, health: "disabled", last_pass: PASS }));
    enable.mockRejectedValue(new ApiError(503, "API error 503: x", "store_unavailable"));
    const enableButton = button("Enable sync");
    enableButton.focus();
    fireEvent.click(enableButton);
    expect(await actions().findByText(/The binding store is unavailable/)).toBeTruthy();
    await waitFor(() => expect(button("Enable sync").disabled).toBe(false));
    expect(document.activeElement).toBe(button("Enable sync"));
    remove.mockRejectedValue(new ApiError(503, "API error 503: x", "secrets_unavailable"));
    fireEvent.click(button("Remove binding…"));
    await confirmDialog("Remove binding");
    expect(await actions().findByText(/The secret store is unavailable/)).toBeTruthy();
    expect(region("Status")).toBeTruthy();
    remount();
    await mountWith(docOf());
    disable.mockRejectedValue(new ApiError(503, "API error 503: x", "binding_file_busy"));
    fireEvent.click(button("Disable sync"));
    expect(await actions().findByText(/The binding file is busy/)).toBeTruthy();
  });

  it("R8 refused with token_not_set gives the token block focus", async () => {
    await mountWith(docOf({ enabled: false, health: "disabled", last_pass: PASS }));
    enable.mockRejectedValue(new ApiError(409, "API error 409: x", "token_not_set"));
    const enableButton = button("Enable sync");
    enableButton.focus();
    fireEvent.click(enableButton);
    await actions().findByText(/No WEEEK token is saved for this team/);
    expect(document.activeElement).toBe(region("WEEEK token"));
  });
});

// =============================================================================================
describe("the creation form and the operator's scenarios", () => {
  it("token → project → rules → map → create → enable, by the screen's own actions only", async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal("fetch", fetchSpy);
    await mountWith({ token_set: false, binding: null });
    putToken.mockResolvedValue({ token_set: true, binding: null });
    change(screen.getByLabelText("Token"), "wk_synthetic_9d2f-scenario");
    fireEvent.click(button("Check and save"));
    expect(await screen.findByText("The token was checked and saved.")).toBeTruthy();
    // The lists load by themselves after the accepted token.
    await waitFor(() => expect(listProjects).toHaveBeenCalledTimes(1));
    await listsIn();
    expect(screen.queryByRole("button", { name: "Load projects" })).toBeNull();
    await choose(projectField(), /Platform Delivery/);
    await waitFor(() => expect(addRule().disabled).toBe(false));
    await listsIn();
    fireEvent.click(addRule());
    await choose(ruleColumn(1), /^Bugs/);
    change(ruleState(1), "inbox");
    fireEvent.click(addStatus());
    change(statusState(1), "backlog");
    await choose(statusColumn(1), /^Backlog/);
    fireEvent.click(addStatus());
    change(statusState(2), "done");
    await choose(statusColumn(2), /^Done/);
    create.mockResolvedValue(
      docOf({
        enabled: false,
        health: "disabled",
        status_map: [
          { state: "backlog", column_name: "Backlog" },
          { state: "done", column_name: "Done" },
        ],
      }),
    );
    fireEvent.click(button("Create binding"));
    expect(await screen.findByText("The binding is created and off. Enable it to start the first pass.")).toBeTruthy();
    expect(create).toHaveBeenCalledWith("team-1", {
      project_id: 101,
      import_rules: [{ column_name: "Bugs", state: "inbox" }],
      assignee_filter: true,
      assignee_members: [{ id: OWNER.id }],
      status_map: [
        { state: "backlog", column_name: "Backlog" },
        { state: "done", column_name: "Done" },
      ],
      tag_map: [],
      mark_completed_on_done: false,
      close_on_completed: true,
      comments_from_weeek: false,
      comments_to_weeek: false,
      interval_seconds: 120,
    });
    expect(screen.getByTestId("weeek-reading").textContent).toContain("Off");
    enable.mockResolvedValue(docOf({ health: "waiting" }));
    fireEvent.click(button("Enable sync"));
    await confirmDialog("Enable");
    await waitFor(() => expect(screen.getByTestId("weeek-reading").textContent).toContain("Waiting for a pass"));
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it("M2: 'Load projects' is the only door to WEEEK on a page opened with a saved token", async () => {
    await mountWith({ token_set: true, binding: null });
    expect(listProjects).not.toHaveBeenCalled();
    expect(listMembers).not.toHaveBeenCalled();
    expect(listTags).not.toHaveBeenCalled();
    await waitFor(() => expect(getBoardStates).toHaveBeenCalledTimes(1));
    fireEvent.click(within(region("Connection")).getByRole("button", { name: "Load projects" }));
    await waitFor(() => expect(listProjects).toHaveBeenCalledTimes(1));
    expect(listMembers).toHaveBeenCalledTimes(1);
    expect(listTags).toHaveBeenCalledTimes(1);
  });

  it("replacing the token after a refusal clears the field and keeps the old token; the next try lifts the suspension", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "token" } }));
    const banner = screen.getByText(/Suspended: WEEEK did not accept the token/).closest("[role=alert]") as HTMLElement;
    fireEvent.click(within(banner).getByRole("button", { name: "Replace token…" }));
    const field = (await screen.findByLabelText("Token")) as HTMLInputElement;
    expect(screen.getByTestId("weeek-token-warning")).toBeTruthy();
    putToken.mockRejectedValueOnce(new ApiError(422, "API error 422: x", "token_rejected"));
    change(field, "wk_synthetic_first-try");
    fireEvent.click(button("Check and save"));
    expect(await screen.findByText(/Token not accepted\. WEEEK did not accept the token/)).toBeTruthy();
    expect((screen.getByLabelText("Token") as HTMLInputElement).value).toBe("");
    putToken.mockResolvedValueOnce(docOf({ health: "waiting" }));
    change(screen.getByLabelText("Token"), "wk_synthetic_second-try");
    fireEvent.click(button("Check and save"));
    expect(
      await screen.findByText("The token was checked and saved. The suspension is lifted and the next pass runs soon."),
    ).toBeTruthy();
    expect(document.body.innerHTML).not.toContain("wk_synthetic");
  });

  it("resuming after 'project unavailable': change the project, confirm, then resume by hand", async () => {
    listProjects.mockResolvedValue([PROJECTS[1]!]);
    await mountWith(docOf({ health: "suspended", suspended: { reason: "project_unavailable" } }));
    const banner = () =>
      screen
        .getByText(/the selected project is no longer in the list WEEEK returns/)
        .closest("[role=alert]") as HTMLElement;
    // The banner's button enters the form with focus on the project list.
    fireEvent.click(within(banner()).getByRole("button", { name: "Change project" }));
    await waitFor(() => expect(document.activeElement).toBe(projectField()));
    await listsIn();
    await choose(projectField(), /Customer Success/);
    const moved = { project_id: 102, project_name: "Customer Success" };
    replace.mockResolvedValue(docOf({ ...moved, health: "suspended", suspended: { reason: "project_unavailable" } }));
    fireEvent.click(saveButton());
    await confirmDialog("Save and switch");
    expect(await screen.findByText("Settings saved. The sync is still suspended: resume it.")).toBeTruthy();
    enable.mockResolvedValue(docOf({ ...moved, health: "waiting" }));
    const resume = () => within(banner()).getByRole("button", { name: "Resume sync" }) as HTMLButtonElement;
    await waitFor(() => expect(resume().disabled).toBe(false));
    fireEvent.click(resume());
    await waitFor(() => expect(screen.getByTestId("weeek-reading").textContent).toContain("Waiting for a pass"));
  });
});

// =============================================================================================
describe("what the screen reaches (С17)", () => {
  it("a session of editing, saving and disabling uses no other route and writes nothing to the browser", async () => {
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
    expect(queryClient.getQueryCache().getAll()).toHaveLength(0);
    expect(window.location.search + window.location.hash).toBe("");
    setItem.mockRestore();
  });
});

// =============================================================================================
describe("accessibility of the settings blocks (С15)", () => {
  const FULL: Partial<WeeekBinding> = {
    status_map: [{ state: "done", column_name: "Done" }],
    tag_map: [{ tag_id: 7, tag_title: "Defect", label: "triage:auto" }],
    last_pass: PASS,
  };

  it("passes axe in the summary and in the locked form", async () => {
    const view = await mountWith(docOf(FULL));
    await expectNoViolationsStrict(view.container, "WEEEK sync settings, view");
    remount();
    const locked = await mountWith({ token_set: false, binding: null });
    await expectNoViolationsStrict(locked.container, "WEEEK sync settings, locked");
  });

  it("passes axe in the form with violations", async () => {
    const view = await mountWith(docOf(FULL));
    await openEdit();
    fireEvent.click(addRule());
    fireEvent.click(addStatus());
    change(statusState(2), "done");
    fireEvent.click(addTag());
    await expectNoViolationsStrict(view.container, "WEEEK sync settings, form with violations");
  });

  it("passes axe in the creation form", async () => {
    const view = await openCreate();
    await expectNoViolationsStrict(view.container, "WEEEK sync settings, creation");
  });

  it("gives the row buttons of the three tables names that tell the rows apart", async () => {
    await mountWith(
      docOf({
        import_rules: [
          { column_name: "Bugs", state: "inbox" },
          { column_name: "In review", state: "ready" },
        ],
        status_map: [
          { state: "backlog", column_name: "Backlog" },
          { state: "done", column_name: "Done" },
        ],
      }),
    );
    await openEdit();
    for (const name of ["Import", "Tags ↔ labels"]) {
      expectUniqueAccessibleNames(region(name), `${name} buttons`, { roles: [{ role: "button" }], atLeast: 1 });
    }
    expectUniqueAccessibleNames(region("Statuses"), "Statuses buttons", { roles: [{ role: "button" }], atLeast: 3 });
  });

  it("the first setup is possible with the keyboard alone", async () => {
    await mountWith({ token_set: false, binding: null });
    putToken.mockResolvedValue({ token_set: true, binding: null });
    const token = screen.getByLabelText("Token") as HTMLInputElement;
    token.focus();
    change(token, "wk_synthetic_keyboard");
    const check = button("Check and save");
    check.focus();
    fireEvent.click(check); // Enter or Space on a focused button is a click
    await waitFor(() => expect(listProjects).toHaveBeenCalled());
    await listsIn();
    projectField().focus();
    fireEvent.click(projectField());
    const search = await screen.findByRole("combobox", { name: "Search…" });
    await waitFor(() => expect(document.activeElement).toBe(search));
    fireEvent.keyDown(search, { key: "Enter" });
    expect(projectField().textContent).toContain("Platform Delivery");
    await waitFor(() => expect(addRule().disabled).toBe(false));
    for (const el of [projectField(), intervalField(), addRule(), addStatus(), addTag(), button("Create binding")]) {
      expect(el.tabIndex).toBeGreaterThanOrEqual(0);
      el.focus();
      expect(document.activeElement).toBe(el);
    }
  });

  it("announces a change of the reading once even while the form is open", async () => {
    await mountWith(docOf());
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
