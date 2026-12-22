// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { expectNoViolationsStrict, expectUniqueAccessibleNames, setupMatchMedia } from "@/__tests__/a11y/axeHelpers";
import { ApiError } from "@/api/client";
import * as api from "@/api/weeek";
import type { WeeekBinding, WeeekStateDocument } from "@/api/weeek";
import { useServerInfoStore } from "@/store/serverInfo";
import { WeeekStatusStore } from "./statusStore";
import { WeeekSyncScreen } from "./index";

// C2 (the states built by this slice: P1, P2, P4, P5, P6, M1–M9, V1, V2, S1–S3),
// C3 (the token field), C9 (rights), C12 (part: axe, unique names, the live
// region), C15 (the screen reaches only R1 and the token/enable/delete routes
// of an operator, never R3–R7, R11 or R12 on its own), and С11 (what the
// status block says of the second format: partial, the unprocessed items, the
// project suspension, the degradation banners, the comment cursor).

const h = vi.hoisted(() => ({
  auth: { activeTeam: { team_id: "team-1", team_name: "Platform" }, activeTeamID: "team-1" } as {
    activeTeam: { team_id: string; team_name: string } | undefined;
    activeTeamID: string;
  },
  manages: true,
}));

vi.mock("@/auth/AuthContext", () => ({ useAuth: () => h.auth }));
vi.mock("@/hooks/useCanManageTeam", () => ({ useCanManageTeam: () => h.manages }));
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
const enable = vi.mocked(api.enableWeeekBinding);

function binding(over: Partial<WeeekBinding> = {}): WeeekBinding {
  return {
    project_id: 101,
    project_name: "Platform Delivery",
    import_rules: [{ column_name: "Bugs", state: "inbox" }],
    assignee_filter: true,
    assignee_members: [{ id: "user-owner-0001", name: "Alex" }],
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

const MISSING_ROW = {
  list: "status_map",
  state: "review",
  column_name: "QA",
  reason: "column_missing",
  affected: 3,
};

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

function mount() {
  return render(tree());
}

async function mountWith(doc: WeeekStateDocument) {
  get.mockResolvedValue(doc);
  const view = mount();
  await screen.findByRole("region", { name: "WEEEK token" });
  return view;
}

beforeEach(() => {
  h.auth = { activeTeam: { team_id: "team-1", team_name: "Platform" }, activeTeamID: "team-1" };
  h.manages = true;
  useServerInfoStore.setState({ info: { mode: "cloud" } as never, loading: false });
  store = new WeeekStatusStore();
  queryClient = new QueryClient();
  routerHook = memoryLocation({ path: "/board/weeek" }).hook;
  vi.clearAllMocks();
  vi.setSystemTime(new Date("2026-11-27T12:00:00.000Z"));
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  localStorage.clear();
  sessionStorage.clear();
});

describe("page states (C2: P1, P2, P4, P5)", () => {
  it("P1 shows the loading text while the first read runs", async () => {
    get.mockReturnValue(new Promise(() => {}));
    mount();
    expect(await screen.findByText("Loading the WEEEK sync status")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "WEEEK token" })).toBeNull();
  });

  it("P2 says the server does not support the integration, on a 404 without a code", async () => {
    get.mockRejectedValue(new api.WeeekUnsupportedError(new ApiError(404, "API error 404: no such API endpoint")));
    mount();
    expect(await screen.findByText(/WEEEK sync is not available on this server/)).toBeTruthy();
    expect(screen.queryByRole("region", { name: "WEEEK token" })).toBeNull();
  });

  it("P4 asks for a team in the cloud when none is active, and reads nothing", async () => {
    h.auth = { activeTeam: undefined, activeTeamID: "" };
    mount();
    expect(await screen.findByText("Select a team to set up WEEEK sync.")).toBeTruthy();
    expect(get).not.toHaveBeenCalled();
  });

  it("P5 shows the error text with Retry after a failed first read, and Retry reads again", async () => {
    get.mockRejectedValueOnce(new ApiError(503, "API error 503: x", "store_unavailable"));
    mount();
    expect(await screen.findByText("The binding store is unavailable: try again later.")).toBeTruthy();
    get.mockResolvedValueOnce(docOf());
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByRole("region", { name: "WEEEK token" })).toBeTruthy();
  });

  it("P5 says 'no access' when the first read is refused with 403", async () => {
    get.mockRejectedValueOnce(new ApiError(403, "API error 403: not a member"));
    mount();
    expect(await screen.findByText(/You do not have access to this/)).toBeTruthy();
  });

  it("P5 says the server could not be reached on a network failure", async () => {
    get.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    mount();
    expect(await screen.findByText(/The server could not be reached/)).toBeTruthy();
  });

  it("starts with the page title, the way back and the lead; GitHub note and link in the cloud", async () => {
    await mountWith(docOf());
    expect(screen.getByRole("heading", { level: 1, name: "WEEEK sync" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Back to the board" }).getAttribute("href")).toBe("/board");
    expect(screen.getByText(/Keeps one WEEEK project and the native board in step/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "GitHub project board settings" }).getAttribute("href")).toContain(
      "/integrations",
    );
  });

  it("shows no GitHub note locally and reads the key 'local'", async () => {
    useServerInfoStore.setState({ info: { mode: "local" } as never, loading: false });
    await mountWith(docOf());
    expect(screen.queryByText(/GitHub Projects binding/)).toBeNull();
    expect(get).toHaveBeenCalledWith("local");
  });
});

describe("ready page by document and role (C2: M1–M9, V1, V2)", () => {
  it("M1: no binding and no token — the token field, no status block", async () => {
    await mountWith({ token_set: false, binding: null });
    expect(screen.getByText("No token is saved.")).toBeTruthy();
    expect(screen.getByLabelText("Token")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Check and save" })).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Status" })).toBeNull();
  });

  it("M2: no binding and a token — the indicator, 'Replace token…' and 'Delete the saved token…'", async () => {
    await mountWith({ token_set: true, binding: null });
    expect(screen.getByText("A token is saved. It is not shown again.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Replace token…" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Delete the saved token…" })).toBeTruthy();
    expect(screen.queryByLabelText("Token")).toBeNull();
  });

  it("M3: a disabled binding shows 'Off', the pass as history, no warning or danger banner", async () => {
    await mountWith(
      docOf({
        enabled: false,
        health: "disabled",
        last_pass: { ...PASS, outcome: "error" },
        last_error: { class: "rate_limited", message: "429", at: "2026-11-27T11:59:12.000Z" },
        degraded: { rows: [MISSING_ROW] },
      }),
    );
    expect(screen.getByTestId("weeek-reading").textContent).toContain("Off");
    expect(screen.getByText("Recorded before the sync was turned off")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
    // The count stays as a line of the history, not as a banner.
    expect(screen.getByText(/Rows without a column or a state: 1\./).closest("[role=status], [role=alert]")).toBeNull();
  });

  it("M4: waiting for a pass with no pass yet", async () => {
    await mountWith(docOf({ health: "waiting" }));
    expect(screen.getByTestId("weeek-reading").textContent).toContain("Waiting for a pass");
    expect(screen.getByText("No pass yet")).toBeTruthy();
  });

  it("M5: synced — the last pass with a clock-safe duration and the six counters with their hints", async () => {
    await mountWith(docOf({ health: "ok", last_pass: PASS }));
    expect(screen.getByTestId("weeek-reading").textContent).toContain("Synced");
    expect(screen.getByText(/Last pass: .*12s/)).toBeTruthy();
    for (const [label, value] of [
      ["Created", "4"], ["Moved", "3"], ["Force-closed", "2"], ["Conflicts", "1"], ["Refused moves", "5"], ["Errors", "0"],
    ] as const) {
      const dt = screen.getByText(label, { selector: "dt" });
      expect(dt.parentElement?.querySelector("dd")?.textContent).toBe(value);
    }
    expect(screen.getByText("Cards closed because the task was completed in WEEEK first.")).toBeTruthy();
    expect(screen.getByText("Both sides moved since the last pass; the newer change won.")).toBeTruthy();
  });

  it("shows a reversed pass as 'duration unknown'", async () => {
    await mountWith(
      docOf({ last_pass: { ...PASS, started_at: "2026-11-27T11:59:30.000Z", finished_at: "2026-11-27T11:59:12.000Z" } }),
    );
    expect(screen.getByText(/duration unknown/)).toBeTruthy();
  });

  it("M6: a pass error — the text of the last error's class, next attempt, streak, retries by itself", async () => {
    await mountWith(
      docOf({
        health: "pass_error",
        failure_streak: 2,
        retry_not_before: "2026-11-27T12:05:00.000Z",
        last_pass: { ...PASS, outcome: "error" },
        last_error: { class: "rate_limited", message: "429 too many requests", at: "2026-11-27T11:59:12.000Z" },
      }),
    );
    // the banner and the last-error field both carry it
    expect(screen.getAllByText(/Rate limit\. WEEEK rate limit reached/).length).toBeGreaterThan(0);
    expect(screen.getByText(/Next attempt not earlier than/)).toBeTruthy();
    expect(screen.getByText(/Failed passes in a row: 2/)).toBeTruthy();
    expect(screen.getByText("The sync retries on its own.")).toBeTruthy();
    expect(screen.getAllByText("429 too many requests").length).toBeGreaterThan(0);
  });

  it("shows an unknown last-error class by its identifier with the server's message", async () => {
    await mountWith(
      docOf({
        health: "pass_error",
        last_error: { class: "a_class_from_the_future", message: "something new", at: "2026-11-27T11:59:12.000Z" },
      }),
    );
    expect(screen.getAllByText("a_class_from_the_future").length).toBeGreaterThan(0);
    expect(screen.getAllByText("something new").length).toBeGreaterThan(0);
  });

  it("a pause already in the past reads 'now'", async () => {
    await mountWith(
      docOf({
        health: "pass_error",
        retry_not_before: "2026-11-27T11:00:00.000Z",
        last_error: { class: "weeek_unavailable", message: "x", at: "2026-11-27T11:59:12.000Z" },
      }),
    );
    expect(screen.getByText(/Next attempt not earlier than now/)).toBeTruthy();
  });

  it("M7: suspended by the token — danger banner, 'Replace token…', 'Resume sync', and the same-cause note", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "token", since: "2026-11-27T11:50:00.000Z" } }));
    const banner = screen.getByText(/Suspended: WEEEK did not accept the token/).closest("[role=alert]") as HTMLElement;
    expect(banner).toBeTruthy();
    expect(within(banner).getByRole("button", { name: "Replace token…" })).toBeTruthy();
    expect(within(banner).getByRole("button", { name: "Resume sync" })).toBeTruthy();
    expect(within(banner).getByText("If the cause is still there, the sync suspends again at the next pass.")).toBeTruthy();
    expect(screen.getByTestId("weeek-reading").textContent).toContain("Suspended: token");
  });

  it("'Replace token…' in the suspension banner opens the field with the warning and focuses it", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "token", since: "2026-11-27T11:50:00.000Z" } }));
    expect(screen.queryByLabelText("Token")).toBeNull();
    const banner = screen.getByText(/Suspended: WEEEK did not accept the token/).closest("[role=alert]") as HTMLElement;
    fireEvent.click(within(banner).getByRole("button", { name: "Replace token…" }));
    const field = await screen.findByLabelText("Token");
    expect(document.activeElement).toBe(field);
    expect(screen.getByTestId("weeek-token-warning")).toBeTruthy();
  });

  it("M8: suspended, project unavailable — banner with 'Change project' and 'Resume sync'", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "project_unavailable" } }));
    const banner = screen
      .getByText(/the selected project is no longer in the list WEEEK returns/)
      .closest("[role=alert]") as HTMLElement;
    expect(within(banner).getByRole("button", { name: "Change project" })).toBeTruthy();
    expect(within(banner).getByRole("button", { name: "Resume sync" })).toBeTruthy();
    expect(screen.getByTestId("weeek-reading").textContent).toContain("Suspended: project unavailable");
  });

  it("M9: suspended, write not accepted — banner and 'Resume sync'", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "write_unconfirmed" } }));
    expect(screen.getByText(/WEEEK confirmed writes but the changes were not visible when read back/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Resume sync" })).toBeTruthy();
  });

  it("shows an unknown reading and an unknown suspension reason as they are, without an error", async () => {
    await mountWith(docOf({ health: "brand_new_reading" }));
    expect(screen.getByTestId("weeek-reading").textContent).toContain("brand_new_reading");
    cleanup();
    store = new WeeekStatusStore();
    await mountWith(docOf({ health: "suspended", suspended: { reason: "a_new_reason" } }));
    expect(screen.getByTestId("weeek-reading").textContent).toContain("Suspended: a_new_reason");
  });

  it("overlays: degraded rows, skipped moves, refused moves, skipped links, unconfirmed write, missing token", async () => {
    await mountWith(
      docOf(
        {
          health: "ok",
          degraded: {
            rows: [
              MISSING_ROW,
              { list: "import_rules", state: "blocked", column_name: "Stuck", reason: "state_missing", affected: 2 },
            ],
            skips: [{ task_id: 55, board_title: "Sprint board", column_name: "Ready", reason: "column_absent" }],
          },
          cards_with_conflict: 2,
          unconfirmed: { streak: 2 },
          last_pass: {
            ...PASS,
            blocker_skips: {
              total: 25,
              items: Array.from({ length: 20 }, (_, i) => ({ task_id: 1000 + i, parent_task_id: 900 + i, reason: "cycle" })),
            },
          },
        },
        false,
      ),
    );
    expect(screen.getByText(/Rows without a column or a state: 2\. They are inert and marked/)).toBeTruthy();
    expect(screen.getByText(/Moves skipped because a board has no such column, or two: 1\./)).toBeTruthy();
    expect(screen.getByText(/Cards with a refused move: 2\./)).toBeTruthy();
    expect(screen.getByText("Skipped «subtask blocks parent» links: 25.")).toBeTruthy();
    expect(screen.getByText("and more: 5")).toBeTruthy();
    expect(screen.getAllByText(/dependency cycle, the parent already depends/)).toHaveLength(20);
    expect(screen.getByText("WEEEK did not confirm a write: attempt 2 of 3")).toBeTruthy();
    expect(screen.getByText("The binding has no token: passes fail until you save one.")).toBeTruthy();
  });

  it("С11: a partial pass says so, and lists every unprocessed item with its reason", async () => {
    await mountWith(
      docOf({
        health: "partial",
        last_pass: {
          ...PASS,
          outcome: "partial",
          comment_cursor: 77,
          failures: [
            { kind: "board", operation: "board.read", board_title: "Old board", class: "weeek_unavailable", message: "502 from WEEEK" },
            { kind: "task", operation: "task.update", task_id: 12, class: "rate_limited", message: "" },
            { kind: "comments", operation: "comments.read", task_id: 13, class: "forbidden", message: "" },
            { kind: "capability", operation: "tags.set", class: "contract_violation", message: "" },
            { kind: "resource", operation: "tags.list", class: "a_class_from_the_future", message: "" },
            { kind: "a_new_kind", operation: "a.new.operation", class: "not_found", message: "" },
          ],
        },
      }),
    );
    expect(screen.getByTestId("weeek-reading").textContent).toContain("Synced with gaps");
    expect(screen.getByText(/The last pass did not process everything: 6\./)).toBeTruthy();
    const failures = within(screen.getByTestId("weeek-failures"));
    expect(failures.getByText("Board «Old board» was not read.")).toBeTruthy();
    expect(failures.getByText("A write to task #12 failed.")).toBeTruthy();
    expect(failures.getByText("Comments of task #13 were not read or written.")).toBeTruthy();
    expect(failures.getByText(/The call tags\.set is switched off for this pass/)).toBeTruthy();
    expect(failures.getByText(/The list of WEEEK tags was not read/)).toBeTruthy();
    expect(failures.getByText("a_new_kind: a.new.operation")).toBeTruthy();
    expect(failures.getByText("Reason: Class a_class_from_the_future")).toBeTruthy();
    expect(failures.getByText("Server message: 502 from WEEEK")).toBeTruthy();
    expect(screen.getByText("The comment step did not finish task #77; the next pass continues from it.")).toBeTruthy();
  });

  it("С11: a long list of unprocessed items shows ten until 'Show all'", async () => {
    await mountWith(
      docOf({
        health: "partial",
        last_pass: {
          ...PASS,
          outcome: "partial",
          failures: Array.from({ length: 14 }, (_, i) => ({
            kind: "task",
            operation: "task.update",
            task_id: i + 1,
            class: "rate_limited",
            message: "",
          })),
        },
      }),
    );
    const failures = within(screen.getByTestId("weeek-failures"));
    expect(failures.getAllByRole("listitem")).toHaveLength(10);
    fireEvent.click(failures.getByRole("button", { name: "Show all: 14" }));
    expect(failures.getAllByRole("listitem")).toHaveLength(14);
  });

  it("shows null cards_with_conflict as 'unknown' and a null token flag with the field", async () => {
    await mountWith(docOf({ cards_with_conflict: null }, null));
    expect(screen.getByText("Cards with a refused move:").parentElement?.textContent).toContain("unknown");
    expect(screen.getByText(/Whether a token is saved is unknown/)).toBeTruthy();
    expect(screen.getByLabelText("Token")).toBeTruthy();
    expect(screen.queryByText(/A task was moved out of Done or Blocked in WEEEK/)).toBeNull();
  });

  it("V1: a member sees 'not set up' and the token indicator, no field and no buttons", async () => {
    h.manages = false;
    await mountWith({ token_set: false, binding: null });
    expect(screen.getByText("WEEEK sync is not set up for this team. A team admin can set it up.")).toBeTruthy();
    expect(screen.getByText("No token is saved.")).toBeTruthy();
    expect(screen.queryByLabelText("Token")).toBeNull();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("V2: a member sees the whole status block and the token indicator, with no controls", async () => {
    h.manages = false;
    await mountWith(docOf({ health: "suspended", suspended: { reason: "token" }, last_pass: PASS }));
    expect(screen.getByRole("region", { name: "Status" })).toBeTruthy();
    expect(screen.getByText(/Suspended: WEEEK did not accept the token/)).toBeTruthy();
    expect(screen.getByText("A token is saved. It is not shown again.")).toBeTruthy();
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByLabelText("Token")).toBeNull();
  });
});

describe("rights (C9)", () => {
  it("a team manager gets the field and the buttons", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "token" } }));
    expect(screen.getByRole("button", { name: "Resume sync" })).toBeTruthy();
    // the suspension banner and the token block each offer it, as in the mockup
    expect(screen.getAllByRole("button", { name: "Replace token…" })).toHaveLength(2);
  });

  it("local mode has all rights, whatever the team-role hook says", async () => {
    useServerInfoStore.setState({ info: { mode: "local" } as never, loading: false });
    h.manages = false;
    await mountWith({ token_set: false, binding: null });
    expect(screen.getByRole("button", { name: "Check and save" })).toBeTruthy();
  });

  it("S3: a 403 on a writing request shows 'no access', drops the controls and rereads", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "write_unconfirmed" } }));
    enable.mockRejectedValue(new ApiError(403, "API error 403: admin or owner required"));
    fireEvent.click(screen.getByRole("button", { name: "Resume sync" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Resume sync" })).toBeNull());
    expect(screen.getAllByText(/You do not have access to this/).length).toBeGreaterThan(0);
    await waitFor(() => expect(get.mock.calls.length).toBeGreaterThanOrEqual(2));
  });

  it("shows the failure of 'Resume sync' in the block and keeps the controls", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "write_unconfirmed" } }));
    enable.mockRejectedValue(new ApiError(404, "API error 404: none", "binding_not_found"));
    fireEvent.click(screen.getByRole("button", { name: "Resume sync" }));
    expect(await screen.findByText(/The binding no longer exists/)).toBeTruthy();
  });

  it("'Resume sync' takes the answer's document and reads nothing more", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "write_unconfirmed" } }));
    enable.mockResolvedValue(docOf({ health: "waiting" }));
    fireEvent.click(screen.getByRole("button", { name: "Resume sync" }));
    await waitFor(() => expect(screen.getByTestId("weeek-reading").textContent).toContain("Waiting for a pass"));
    expect(get).toHaveBeenCalledTimes(1);
  });
});

describe("background states (C2: S1, S2)", () => {
  it("S1: a failed poll after a good read keeps the data and shows the time of the last good read", async () => {
    await mountWith(docOf({ health: "ok" }));
    get.mockRejectedValue(new TypeError("Failed to fetch"));
    await act(async () => {
      await store.read();
    });
    expect(await screen.findByText(/Showing the status as of .*: it could not be refreshed\./)).toBeTruthy();
    expect(screen.getByTestId("weeek-reading").textContent).toContain("Synced");
  });

  it("S2: the binding disappears under a page that showed it — 'removed by someone else' and the token block", async () => {
    await mountWith(docOf({ health: "ok" }));
    get.mockResolvedValue({ token_set: true, binding: null });
    await act(async () => {
      await store.read();
    });
    expect(await screen.findByText("The WEEEK binding was removed by someone else.")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Status" })).toBeNull();
    expect(screen.getByText("A token is saved. It is not shown again.")).toBeTruthy();
  });
});

describe("the token field (C3)", () => {
  const TOKEN = "wk_synthetic_4b1d7e90-test-value";

  async function typeToken(value: string) {
    const field = (await screen.findByLabelText("Token")) as HTMLInputElement;
    fireEvent.change(field, { target: { value } });
    return field;
  }

  it("is a password field with no name, autocomplete off, no show button", async () => {
    await mountWith({ token_set: false, binding: null });
    const field = screen.getByLabelText("Token") as HTMLInputElement;
    expect(field.type).toBe("password");
    expect(field.getAttribute("name")).toBeNull();
    expect(field.getAttribute("autocomplete")).toBe("off");
    expect(screen.queryByRole("button", { name: /show|reveal|copy/i })).toBeNull();
  });

  it("shows the warning above the field, as its description, with no way to close it", async () => {
    await mountWith({ token_set: false, binding: null });
    const field = screen.getByLabelText("Token");
    const warning = screen.getByTestId("weeek-token-warning");
    expect(warning.textContent).toContain("Write operations in WEEEK are performed on behalf of the token's creator");
    expect(field.getAttribute("aria-describedby")).toContain(warning.id);
    expect(warning.compareDocumentPosition(field) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(warning.parentElement as HTMLElement).queryByRole("button", { name: /dismiss|close/i })).toBeNull();
  });

  it("shows the warning whenever the field is visible: first entry and replacement", async () => {
    await mountWith({ token_set: true, binding: null });
    expect(screen.queryByTestId("weeek-token-warning")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Replace token…" }));
    expect(await screen.findByTestId("weeek-token-warning")).toBeTruthy();
    expect(screen.getByLabelText("Token")).toBeTruthy();
  });

  it("sends the value exactly as typed, untrimmed, in the body of R2 only", async () => {
    await mountWith({ token_set: false, binding: null });
    putToken.mockResolvedValue({ token_set: true, binding: null });
    await typeToken(`  ${TOKEN}  `);
    fireEvent.click(screen.getByRole("button", { name: "Check and save" }));
    await waitFor(() => expect(putToken).toHaveBeenCalledTimes(1));
    expect(putToken).toHaveBeenCalledWith("team-1", `  ${TOKEN}  `);
  });

  it("locks the field and the button while the check runs and shows the checking text", async () => {
    await mountWith({ token_set: false, binding: null });
    let release!: (d: WeeekStateDocument) => void;
    putToken.mockReturnValue(
      new Promise<WeeekStateDocument>((r) => {
        release = r;
      }),
    );
    const field = await typeToken(TOKEN);
    fireEvent.click(screen.getByRole("button", { name: "Check and save" }));
    expect(await screen.findByText("Checking the token in WEEEK…")).toBeTruthy();
    expect((screen.getByLabelText("Token") as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "Check and save" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.submit(field.closest("form") as HTMLFormElement);
    expect(putToken).toHaveBeenCalledTimes(1);
    release({ token_set: true, binding: null });
    await screen.findByText("The token was checked and saved.");
  });

  it("clears and hides the field after a success and says the token was saved", async () => {
    await mountWith({ token_set: false, binding: null });
    putToken.mockResolvedValue({ token_set: true, binding: null });
    await typeToken(TOKEN);
    fireEvent.click(screen.getByRole("button", { name: "Check and save" }));
    expect(await screen.findByText("The token was checked and saved.")).toBeTruthy();
    expect(screen.queryByLabelText("Token")).toBeNull();
    expect(document.body.innerHTML).not.toContain(TOKEN);
  });

  it("says the suspension was lifted when the token replaced a suspended binding's", async () => {
    await mountWith(docOf({ health: "suspended", suspended: { reason: "token" } }));
    putToken.mockResolvedValue(docOf({ health: "waiting" }));
    const banner = screen.getByText(/Suspended: WEEEK did not accept the token/).closest("[role=alert]") as HTMLElement;
    fireEvent.click(within(banner).getByRole("button", { name: "Replace token…" }));
    await typeToken(TOKEN);
    fireEvent.click(screen.getByRole("button", { name: "Check and save" }));
    expect(
      await screen.findByText("The token was checked and saved. The suspension is lifted and the next pass runs soon."),
    ).toBeTruthy();
  });

  const refusals: [string, ApiError | TypeError, RegExp][] = [
    ["a form refusal", new ApiError(400, "API error 400: bad", "token_shape_invalid"), /The token has an invalid form: /],
    ["a rejected token", new ApiError(422, "API error 422: x", "token_rejected"), /Token not accepted\. WEEEK did not accept the token/],
    ["no access in WEEEK", new ApiError(422, "API error 422: x", "weeek_forbidden"), /No access\. The token has no access to this in WEEEK/],
    ["WEEEK unavailable", new ApiError(502, "API error 502: x", "weeek_unavailable"), /WEEEK unavailable: network, timeout or a server error\./],
    ["a rate limit", new ApiError(429, "API error 429: x", "weeek_rate_limited"), /Rate limit\./],
    ["an unreadable secret store", new ApiError(503, "API error 503: x", "secrets_unavailable"), /The secret store is unavailable/],
    ["no answer", new TypeError("Failed to fetch"), /The server could not be reached/],
  ];
  it.each(refusals)("clears the field after %s and shows its text under the field", async (_name, failure, text) => {
    await mountWith({ token_set: false, binding: null });
    putToken.mockRejectedValue(failure);
    await typeToken(TOKEN);
    fireEvent.click(screen.getByRole("button", { name: "Check and save" }));
    const alert = await screen.findByText(text);
    expect(alert.closest("[role=alert]")).toBeTruthy();
    const field = screen.getByLabelText("Token") as HTMLInputElement;
    expect(field.value).toBe("");
    expect(field.getAttribute("aria-invalid")).toBe("true");
    expect(document.body.innerHTML).not.toContain(TOKEN);
  });

  it("keeps the token out of the browser's storage, the address and the request cache", async () => {
    await mountWith({ token_set: false, binding: null });
    putToken.mockResolvedValue({ token_set: true, binding: null });
    await typeToken(TOKEN);
    fireEvent.click(screen.getByRole("button", { name: "Check and save" }));
    await screen.findByText("The token was checked and saved.");
    expect(JSON.stringify(Object.entries(localStorage))).not.toContain(TOKEN);
    expect(JSON.stringify(Object.entries(sessionStorage))).not.toContain(TOKEN);
    expect(window.location.href).not.toContain(TOKEN);
    expect(queryClient.getQueryCache().getAll()).toHaveLength(0);
    expect(queryClient.getMutationCache().getAll()).toHaveLength(0);
    expect(JSON.stringify(store.getSnapshot())).not.toContain(TOKEN);
  });

  it("drops a typed token when the active team changes", async () => {
    const view = await mountWith({ token_set: false, binding: null });
    const typed = (await screen.findByLabelText("Token")) as HTMLInputElement;
    fireEvent.change(typed, { target: { value: TOKEN } });
    expect(typed.value).toBe(TOKEN);
    h.auth = { activeTeam: { team_id: "team-2", team_name: "Other" }, activeTeamID: "team-2" };
    get.mockResolvedValue({ token_set: false, binding: null });
    view.rerender(tree());
    const field = (await screen.findByLabelText("Token")) as HTMLInputElement;
    expect(field).not.toBe(typed);
    expect(field.value).toBe("");
    expect(get).toHaveBeenLastCalledWith("team-2");
    expect(document.body.innerHTML).not.toContain(TOKEN);
  });

  it("'Delete the saved token…' asks first, and cancelling sends nothing", async () => {
    await mountWith({ token_set: true, binding: null });
    fireEvent.click(screen.getByRole("button", { name: "Delete the saved token…" }));
    expect(await screen.findByText("Delete the saved WEEEK token?")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByText("Delete the saved WEEEK token?")).toBeNull());
    expect(vi.mocked(api.deleteWeeekBinding)).not.toHaveBeenCalled();
  });

  it("'Delete the saved token…' confirmed sends R10 and rereads without a 'removed elsewhere' notice", async () => {
    await mountWith({ token_set: true, binding: null });
    vi.mocked(api.deleteWeeekBinding).mockResolvedValue(undefined);
    get.mockResolvedValue({ token_set: false, binding: null });
    fireEvent.click(screen.getByRole("button", { name: "Delete the saved token…" }));
    fireEvent.click(await screen.findByRole("button", { name: "Delete token" }));
    await waitFor(() => expect(vi.mocked(api.deleteWeeekBinding)).toHaveBeenCalledWith("team-1"));
    expect(await screen.findByText("No token is saved.")).toBeTruthy();
    expect(screen.queryByText("The WEEEK binding was removed by someone else.")).toBeNull();
  });
});

describe("the invisible live region (C12)", () => {
  it("is polite, present from the start and silent at first", async () => {
    await mountWith(docOf({ health: "ok" }));
    const region = screen.getByTestId("weeek-live-region");
    expect(region.getAttribute("role")).toBe("status");
    expect(region.getAttribute("aria-live")).toBe("polite");
    expect(region.className).toContain("sr-only");
    expect(region.textContent).toBe("");
  });

  it("announces a change of the reading once, and stays quiet on an unchanged poll", async () => {
    await mountWith(docOf({ health: "ok" }));
    const region = screen.getByTestId("weeek-live-region");
    get.mockResolvedValue(docOf({ health: "pass_error", last_error: { class: "weeek_unavailable", message: "x", at: "2026-11-27T11:59:12.000Z" } }));
    await act(async () => {
      await store.read();
    });
    await waitFor(() => expect(region.textContent).toBe("Status changed: Last pass failed"));
    const node = region.firstChild;
    await act(async () => {
      await store.read();
    });
    expect(region.textContent).toBe("Status changed: Last pass failed");
    expect(region.firstChild).toBe(node);
  });

  it("names a suspension with its reason", async () => {
    await mountWith(docOf({ health: "ok" }));
    get.mockResolvedValue(docOf({ health: "suspended", suspended: { reason: "token" } }));
    await act(async () => {
      await store.read();
    });
    await waitFor(() =>
      expect(screen.getByTestId("weeek-live-region").textContent).toBe("Status changed: Suspended: token"),
    );
  });
});

describe("accessibility (C12)", () => {
  it("passes axe on a suspended page with every banner and the replace field open", async () => {
    const { container } = await mountWith(
      docOf({
        health: "suspended",
        suspended: { reason: "token", since: "2026-11-27T11:50:00.000Z" },
        degraded: { rows: [MISSING_ROW] },
        cards_with_conflict: 1,
        last_pass: PASS,
      }),
    );
    fireEvent.click(screen.getAllByRole("button", { name: "Replace token…" })[0]!);
    await screen.findByLabelText("Token");
    await expectNoViolationsStrict(container, "WEEEK sync, suspended");
  });

  it("passes axe on the first-setup page and on the read-only page", async () => {
    const first = await mountWith({ token_set: false, binding: null });
    await expectNoViolationsStrict(first.container, "WEEEK sync, first setup");
    cleanup();
    h.manages = false;
    store = new WeeekStatusStore();
    const viewer = await mountWith(docOf({ health: "ok", last_pass: PASS }));
    await expectNoViolationsStrict(viewer.container, "WEEEK sync, read-only");
  });

  it("gives every button of the page a different accessible name", async () => {
    const { container } = await mountWith(docOf({ health: "suspended", suspended: { reason: "token" } }));
    // "Replace token…" appears twice by design (banner and token block): one action, two doors.
    expectUniqueAccessibleNames(container, "WEEEK sync buttons", {
      roles: [{ role: "button", repeatable: [/^Replace token…$/] }],
      atLeast: 2,
    });
  });

  it("is reachable with the keyboard alone: label, field, then the button, in that order", async () => {
    await mountWith({ token_set: false, binding: null });
    // the button is enabled only once something is typed
    fireEvent.change(screen.getByLabelText("Token"), { target: { value: "synthetic-keyboard-probe" } });
    const focusables = Array.from(document.querySelectorAll<HTMLElement>("a[href], button, input")).filter(
      (el) => !(el as HTMLButtonElement).disabled,
    );
    const names = focusables.map((el) => el.tagName.toLowerCase());
    expect(names.indexOf("input")).toBeLessThan(names.lastIndexOf("button"));
  });
});

describe("what the screen reaches (C15)", () => {
  it("opening the page and polling call R1 only: no WEEEK read (R3, R5, R11, R12), no write (R6, R7)", async () => {
    await mountWith(docOf({ health: "ok" }));
    await act(async () => {
      await store.read();
      await store.read();
    });
    expect(get.mock.calls.length).toBeGreaterThanOrEqual(2);
    for (const fn of [
      api.listWeeekProjects, api.listWeeekColumns, api.listWeeekMembers, api.listWeeekTags, api.createWeeekBinding,
      api.replaceWeeekSettings, api.putWeeekToken, api.enableWeeekBinding, api.disableWeeekBinding,
      api.deleteWeeekBinding,
    ]) {
      expect(vi.mocked(fn)).not.toHaveBeenCalled();
    }
  });

  it("never touches the native board or the browser's storage", async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal("fetch", fetchSpy);
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    await mountWith(docOf({ health: "ok" }));
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(setItem).not.toHaveBeenCalled();
    setItem.mockRestore();
    vi.unstubAllGlobals();
  });
});

describe("a binding with a mismatched key", () => {
  it("does not show the previous team's reading for the new key", async () => {
    get.mockResolvedValueOnce(docOf({ health: "ok" }));
    const first = mount();
    await screen.findByRole("region", { name: "Status" });
    first.unmount();
    h.auth = { activeTeam: { team_id: "team-2", team_name: "Other" }, activeTeamID: "team-2" };
    get.mockReturnValue(new Promise(() => {}));
    mount();
    expect(await screen.findByText("Loading the WEEEK sync status")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Status" })).toBeNull();
    expect(get).toHaveBeenLastCalledWith("team-2");
  });
});
