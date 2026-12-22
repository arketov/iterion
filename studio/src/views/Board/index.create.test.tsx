// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import {
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
} from "vitest";

import type { NativeBoard, NativeIssue } from "@/api/native";

import BoardView from "./index";

vi.mock("wouter", () => ({
  useLocation: () => ["/board", () => {}],
  useSearch: () => "",
  Link: ({
    href,
    children,
    ...rest
  }: React.AnchorHTMLAttributes<HTMLAnchorElement> & { href: string }) => (
    <a href={href} {...rest}>
      {children}
    </a>
  ),
}));

const api = vi.hoisted(() => ({
  getBoard: vi.fn(),
  listIssues: vi.fn(),
  createIssue: vi.fn(),
}));
vi.mock("@/api/native", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/native")>()),
  ...api,
}));

vi.mock("./board/useDispatcherPoll", () => ({
  useDispatcherPoll: () => ({
    runningByIssue: new Map(),
    retryingByIssue: new Map(),
    skipByIssue: new Map(),
    trackerError: null,
    dispatcherPaused: false,
  }),
}));
vi.mock("@/components/Dispatcher/SettingsDrawer", () => ({ default: () => null }));
// The filter bar is reduced to the one control the swimlane test needs.
vi.mock("./board/BoardFilterBar", () => ({
  BoardFilterBar: ({
    filters,
  }: {
    filters: { setGroupMode: (m: "priority") => void };
  }) => (
    <button type="button" onClick={() => filters.setGroupMode("priority")}>
      Group by priority
    </button>
  ),
}));
// The header actions live in the app shell's slot, which is not mounted here:
// keep the element the board hands over, to press its "+ New issue".
const header = vi.hoisted(() => ({
  right: null as { props: { onNewIssue: () => void } } | null,
}));
vi.mock("@/components/shared/useHeaderSlot", () => ({
  useHeaderSlot: ({ right }: { right: typeof header.right }) => {
    header.right = right;
  },
}));
vi.mock("./board/ColumnDialogHost", () => ({ ColumnDialogHost: () => null }));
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

const board = {
  states: [
    { name: "inbox", display: "Inbox" },
    { name: "review", display: "Review", eligible: true },
    { name: "done", display: "Done", terminal: true },
  ],
  fields: [],
} as unknown as NativeBoard;

const card = (id: string, title: string, state: string): NativeIssue => ({
  id,
  title,
  state,
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
});
const alpha = card("native:aaaa", "Alpha", "inbox");
const stray = card("native:ssss", "Stray", "gone");

beforeAll(() => {
  // Radix positioning (floating-ui) needs ResizeObserver, which jsdom lacks.
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});

beforeEach(() => {
  window.localStorage.clear();
  Object.values(api).forEach((m) => m.mockReset());
  api.getBoard.mockResolvedValue(board);
  api.listIssues.mockResolvedValue([alpha, stray]);
});
afterEach(cleanup);

async function mountBoard() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <BoardView />
    </QueryClientProvider>,
  );
  await screen.findByRole("button", { name: "Manage Inbox column" });
}

const newIssueDialog = () => screen.findByRole("dialog", { name: "New issue" });
const stateSelect = (dialog: HTMLElement) =>
  within(dialog)
    .getByRole("option", { name: "Inbox" })
    .closest("select") as HTMLSelectElement;

async function openFromColumn(display: string) {
  fireEvent.click(screen.getByRole("button", { name: `Manage ${display} column` }));
  fireEvent.click(await screen.findByRole("button", { name: "New issue here…" }));
  return newIssueDialog();
}

async function closeDialog(dialog: HTMLElement) {
  fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
  await waitFor(() =>
    expect(screen.queryByRole("dialog", { name: "New issue" })).toBeNull(),
  );
}

function submit(dialog: HTMLElement, title: string) {
  fireEvent.change(within(dialog).getAllByRole("textbox")[0]!, {
    target: { value: title },
  });
  fireEvent.click(within(dialog).getByRole("button", { name: "Create" }));
}

describe("board — creating a card from a column menu", () => {
  it.each([
    ["Inbox", "inbox"],
    ["Review", "review"],
    ["Done", "done"],
  ])("opens the dialog on the %s column, State still editable", async (display, state) => {
    await mountBoard();
    const dialog = await openFromColumn(display);
    expect(screen.queryByText("New issue here…")).toBeNull();
    expect(stateSelect(dialog).value).toBe(state);
    expect(stateSelect(dialog).disabled).toBe(false);
  });

  it("puts the focus in the Title field, not back on the column menu", async () => {
    await mountBoard();
    const dialog = await openFromColumn("Review");
    // Radix returns the focus from the closing menu in a 0 ms timer.
    await act(() => new Promise<void>((resolve) => setTimeout(resolve, 0)));

    expect(document.activeElement).toBe(
      within(dialog).getAllByRole("textbox")[0],
    );
  });

  it("creates the card there and shows it in that column", async () => {
    const made = card("native:nnnn", "New card", "review");
    api.createIssue.mockResolvedValue(made);
    await mountBoard();
    const dialog = await openFromColumn("Review");
    api.listIssues.mockResolvedValue([alpha, stray, made]);

    submit(dialog, "New card");

    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: "New issue" })).toBeNull(),
    );
    expect(api.createIssue).toHaveBeenCalledWith(
      expect.objectContaining({ title: "New card", state: "review" }),
    );
    const column = screen
      .getByRole("button", { name: "Manage Review column" })
      .closest<HTMLElement>(".w-72")!;
    expect(await within(column).findByRole("button", { name: "New card" })).toBeTruthy();
  });

  it("shows a server refusal on the board and keeps the dialog on the column", async () => {
    api.createIssue.mockRejectedValue(new Error("issue: unknown state"));
    await mountBoard();
    const dialog = await openFromColumn("Review");

    submit(dialog, "New card");

    expect(await screen.findByText("issue: unknown state")).toBeTruthy();
    expect(stateSelect(await newIssueDialog()).value).toBe("review");
  });

  it("the header button still starts in the first column after a column was picked", async () => {
    await mountBoard();
    await closeDialog(await openFromColumn("Review"));

    act(() => header.right!.props.onNewIssue());

    expect(stateSelect(await newIssueDialog()).value).toBe("inbox");
  });

  it("the c shortcut still starts in the first column after a column was picked", async () => {
    await mountBoard();
    await closeDialog(await openFromColumn("Review"));

    fireEvent.keyDown(document.body, { key: "c" });

    expect(stateSelect(await newIssueDialog()).value).toBe("inbox");
  });

  it("the empty-board banner starts in the first column", async () => {
    api.listIssues.mockResolvedValue([]);
    await mountBoard();
    await closeDialog(await openFromColumn("Review"));

    fireEvent.click(screen.getByRole("button", { name: "+ Create issue" }));

    expect(stateSelect(await newIssueDialog()).value).toBe("inbox");
  });

  it("gives the unmapped column no menu", async () => {
    await mountBoard();
    expect(screen.getByRole("button", { name: "Stray" })).toBeTruthy();
    expect(
      screen.queryByRole("button", { name: "Manage Unmapped column" }),
    ).toBeNull();
  });

  it("gives swimlane columns no menu", async () => {
    await mountBoard();
    fireEvent.click(screen.getByRole("button", { name: "Group by priority" }));

    expect(
      await screen.findByText("Column editing is available with Group: none."),
    ).toBeTruthy();
    expect(
      screen.queryByRole("button", { name: /^Manage .* column$/ }),
    ).toBeNull();
  });
});
