// @vitest-environment jsdom
//
// The quick limits for an operator of a keyboard and a screen reader: axe over
// the dispatcher bar and a column header with the popover closed and open, the
// whole way by keyboard, and where the focus goes. The test names carry the
// numbers of the feature's test plan
// (docs/features/board-dispatcher-quick-controls/spec/tests.md).
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

import type { DispatcherConfig } from "@/api/dispatcher";
import type { NativeState } from "@/api/native";
import { expectNoViolationsStrict } from "@/__tests__/a11y/axeHelpers";

import {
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
  k3,
  k4,
  newQueryClient,
  stubResizeObserver,
} from "./quickLimitsTestKit";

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

const ready = columnTarget("ready");
const blocked = columnTarget("blocked");

beforeAll(stubResizeObserver);
afterAll(() => {
  vi.unstubAllGlobals();
});
beforeEach(() => {
  Object.values(api).forEach((m) => m.mockReset());
});
afterEach(cleanup);

// ── The scene ──────────────────────────────────────────────────────────────

/** A fake server behind the mocked calls, holding K-4 unless told otherwise. */
function serve(config: DispatcherConfig | null = k4()) {
  const server = createFakeServer({ config });
  server.serve(api);
  return server;
}

/** The bar and the columns of D-1. No poll falls due within a test: a change
 *  made elsewhere arrives when the test reads the config again. */
function show() {
  const client = newQueryClient();
  const scene = (columns: NativeState[]) => (
    <QuickLimitScene client={client} columns={columns} pollIntervalMs={60_000} />
  );
  const view = render(scene(D1_STATES));
  return {
    readConfigAgain: () =>
      act(() => client.refetchQueries({ queryKey: ["dispatcher-config"] })),
    removeColumn: (name: string) =>
      view.rerender(scene(D1_STATES.filter((s) => s.name !== name))),
  };
}

/** The config and the dispatcher's state are read: the chips take a press. */
async function read() {
  await waitFor(() => {
    expect(GLOBAL.chip().textContent).not.toBe("Limit –");
    expect(GLOBAL.chip().getAttribute("aria-disabled")).toBeNull();
  });
}

/** Time for what Radix and the queries leave for a later task. */
const tick = () => act(() => new Promise<void>((resolve) => setTimeout(resolve, 20)));

const dialogGone = () => waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
const focusOn = (element: () => Element) =>
  waitFor(() => expect(document.activeElement).toBe(element()));

const field = (target: Target) => popover(target).getByRole<HTMLInputElement>("spinbutton");
const button = (target: Target, verb: "Apply" | "Decrease" | "Increase") =>
  popover(target).getByRole("button", { name: `${verb} ${target.subject}` });
const checkbox = (target: Target) => popover(target).getByRole<HTMLInputElement>("checkbox");
const options = (column: string) =>
  screen.getByRole("button", { name: `Manage ${column} column` });

// ── axe ────────────────────────────────────────────────────────────────────

/**
 * While a popover is open Radix keeps a focus guard at each end of <body>: an
 * empty tabbable span that hands the focus back. A modal dialog hides them from
 * assistive technology with the rest of the page, and the audit knows them so
 * (its vendor sentinel). A popover that leaves the page usable leaves them
 * bare, which axe reports as focus stops without a role. They are the
 * library's nodes, not the control's: they are hidden here as a modal dialog
 * hides them, and no rule is waived.
 */
function hideFocusGuards() {
  const guards = document.querySelectorAll("[data-radix-focus-guard]");
  expect(guards).toHaveLength(2);
  guards.forEach((guard) => guard.setAttribute("aria-hidden", "true"));
}

/** The popover is drawn outside its surface: the whole document is judged. */
async function expectCleanDocument(label: string) {
  hideFocusGuards();
  await expectNoViolationsStrict(document.body, label);
}

describe("axe", () => {
  it("TC-34 the bar, popover closed", async () => {
    serve();
    show();
    await read();
    await expectNoViolationsStrict(surface("bar"), "the dispatcher bar");
  });

  it("TC-34 the bar, popover open", async () => {
    serve();
    show();
    await read();
    fireEvent.click(GLOBAL.chip());
    expect(field(GLOBAL).value).toBe("3");
    await expectCleanDocument("the bar with the global limit open");
  });

  it("TC-34 the bar, the chip unavailable", async () => {
    serve(null);
    show();
    await waitFor(() =>
      expect(describedText(GLOBAL.chip())).toBe("Save a config in Settings first"),
    );
    await expectNoViolationsStrict(surface("bar"), "the bar without a saved config");
  });

  it("TC-34 the bar, popover open on a refused write", async () => {
    const server = serve();
    show();
    await read();
    server.hold("saveConfig").fail("write refused");
    fireEvent.click(GLOBAL.chip());
    fireEvent.change(field(GLOBAL), { target: { value: "5" } });
    fireEvent.click(button(GLOBAL, "Apply"));
    expect(await popover(GLOBAL).findByText("Save failed: write refused")).toBeTruthy();
    await expectCleanDocument("the bar with a refused write");
  });

  it("TC-34 a column header, popover closed", async () => {
    serve();
    show();
    await read();
    expect(ready.chip().textContent).toBe("2");
    await expectNoViolationsStrict(surface("column ready"), "the ready column");
  });

  it("TC-34 a column header, popover open", async () => {
    serve();
    show();
    await read();
    fireEvent.click(ready.chip());
    expect(field(ready).value).toBe("2");
    await expectCleanDocument("the ready limit open");
  });

  it("TC-34 a column header, popover open with «No limit»", async () => {
    serve(k1());
    show();
    await read();
    fireEvent.click(ready.chip());
    expect(checkbox(ready).checked).toBe(true);
    await expectCleanDocument("the ready limit open with no limit");
  });

  it("TC-34 a column header, popover open with a wrong value", async () => {
    serve();
    show();
    await read();
    fireEvent.click(ready.chip());
    fireEvent.change(field(ready), { target: { value: "abc" } });
    expect(popover(ready).getByText("Enter a whole number, 0 or more.")).toBeTruthy();
    await expectCleanDocument("the ready limit open with a wrong value");
  });
});

// ── The keyboard ───────────────────────────────────────────────────────────

describe("by keyboard alone", () => {
  type User = ReturnType<typeof userEvent.setup>;

  async function tabTo(user: User, element: Element) {
    for (let i = 0; i < 20 && document.activeElement !== element; i++) await user.tab();
    expect(document.activeElement).toBe(element);
  }

  function expectSelected(input: HTMLInputElement) {
    expect(document.activeElement).toBe(input);
    expect(input.selectionStart).toBe(0);
    expect(input.selectionEnd).toBe(input.value.length);
  }

  it.each([
    {
      where: "the bar",
      target: GLOBAL,
      name: "Global dispatch limit 3",
      start: "3",
      // What Tab reaches after the field, in order, until it comes round.
      round: () => [
        button(GLOBAL, "Increase"),
        button(GLOBAL, "Apply"),
        button(GLOBAL, "Decrease"),
        field(GLOBAL),
      ],
      written: { max_concurrent: 4 },
    },
    {
      where: "a column header",
      target: ready,
      name: "Dispatch limit for ready: 2",
      start: "2",
      round: () => [
        button(ready, "Increase"),
        popover(ready).getByRole("checkbox", { name: "No limit for ready" }),
        button(ready, "Apply"),
        button(ready, "Decrease"),
        field(ready),
      ],
      written: { max_concurrent_by_state: { ready: 3, ghost: 1 } },
    },
  ])("TC-35 $where", async ({ target, name, start, round, written }) => {
    const user = userEvent.setup();
    const server = serve();
    show();
    await read();

    await tabTo(user, target.chip());
    expect(nameOf(target)).toBe(name);
    await user.keyboard("{Enter}");
    // The dialog is named by the popover's title.
    expect(screen.getByRole("dialog", { name: target.title })).toBeTruthy();
    expect(target.chip().getAttribute("aria-expanded")).toBe("true");
    expectSelected(field(target));

    await user.keyboard("{ArrowUp}");
    expect(field(target).value).toBe(String(Number(start) + 1));
    await user.keyboard("{ArrowDown}");
    expect(field(target).value).toBe(start);

    for (const next of round()) {
      await user.tab();
      expect(document.activeElement).toBe(next);
    }

    await user.keyboard("{ArrowUp}{Enter}");
    await dialogGone();
    await focusOn(target.chip);
    expect(api.saveConfig).toHaveBeenCalledTimes(1);
    expect(server.config!.agent).toEqual({ ...k4().agent, ...written });

    await user.keyboard(" ");
    expectSelected(field(target));
    await user.keyboard("{ArrowUp}{Escape}");
    await dialogGone();
    await focusOn(target.chip);
    await tick();
    expect(api.saveConfig).toHaveBeenCalledTimes(1);
  });

  it("TC-35 a column limit is removed with Space and Enter", async () => {
    const user = userEvent.setup();
    const server = serve();
    show();
    await read();

    await tabTo(user, ready.chip());
    await user.keyboard("{Enter}");
    await tabTo(user, checkbox(ready));
    await user.keyboard(" ");
    expect(checkbox(ready).checked).toBe(true);
    await user.keyboard("{Enter}");

    await dialogGone();
    await focusOn(ready.chip);
    expect(api.saveConfig).toHaveBeenCalledTimes(1);
    expect(server.config!.agent!.max_concurrent_by_state).toEqual({ ghost: 1 });
  });
});

// ── The focus ──────────────────────────────────────────────────────────────

describe("where the focus goes", () => {
  it.each([
    { what: "the global limit", target: GLOBAL },
    { what: "a column limit", target: ready },
  ])("TC-36 opened: the field of $what, its text selected", async ({ target }) => {
    const user = userEvent.setup();
    serve();
    show();
    await read();

    await user.click(target.chip());
    const input = field(target);
    await focusOn(() => input);
    expect(input.selectionStart).toBe(0);
    expect(input.selectionEnd).toBe(input.value.length);
  });

  it("TC-36 opened with «No limit» on: the checkbox", async () => {
    const user = userEvent.setup();
    serve(k1());
    show();
    await read();

    await user.click(ready.chip());
    await focusOn(() => checkbox(ready));
  });

  it.each([
    { how: "with a write", target: GLOBAL, keys: "5{Enter}", writes: 1 },
    { how: "without one", target: GLOBAL, keys: "{Enter}", writes: 0 },
    { how: "with a write", target: ready, keys: "5{Enter}", writes: 1 },
    { how: "without one", target: ready, keys: "{Enter}", writes: 0 },
  ])(
    "TC-36 confirmed $how: the chip of the $target.subject",
    async ({ target, keys, writes }) => {
      const user = userEvent.setup();
      serve();
      show();
      await read();

      await user.click(target.chip());
      await user.keyboard(keys);
      await dialogGone();
      await focusOn(target.chip);
      expect(api.saveConfig).toHaveBeenCalledTimes(writes);
    },
  );

  it.each([
    { from: "the field", confirm: "{Enter}", stays: () => field(GLOBAL) },
    { from: "Apply", confirm: null, stays: () => button(GLOBAL, "Apply") },
  ])("TC-36 a refused write leaves it on $from", async ({ confirm, stays }) => {
    const user = userEvent.setup();
    const server = serve();
    show();
    await read();
    server.hold("saveConfig").fail("write refused");

    await user.click(GLOBAL.chip());
    await user.keyboard("5");
    if (confirm) await user.keyboard(confirm);
    else await user.click(button(GLOBAL, "Apply"));

    expect(await popover(GLOBAL).findByText("Save failed: write refused")).toBeTruthy();
    await tick();
    expect(document.activeElement).toBe(stays());
  });

  it.each([
    { by: "Esc", close: (user: ReturnType<typeof userEvent.setup>) => user.keyboard("{Escape}") },
    {
      by: "a second click on the chip",
      close: (user: ReturnType<typeof userEvent.setup>) => user.click(GLOBAL.chip()),
    },
  ])("TC-36 closed by $by: the chip", async ({ close }) => {
    const user = userEvent.setup();
    serve();
    show();
    await read();

    await user.click(GLOBAL.chip());
    await tick();
    await close(user);
    await dialogGone();
    await tick();
    expect(document.activeElement).toBe(GLOBAL.chip());
  });

  it("TC-36 closed by a click outside: where the click was", async () => {
    const user = userEvent.setup();
    serve();
    show();
    render(<button type="button">Elsewhere</button>);
    await read();

    await user.click(ready.chip());
    await tick();
    await user.click(screen.getByRole("button", { name: "Elsewhere" }));
    await dialogGone();
    await tick();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Elsewhere" }));
  });

  it.each(["on its chip", "in its popover"])(
    "TC-36 the column's control goes while the focus is %s: the column's options button",
    async (where) => {
      const server = serve(k3());
      const scene = show();
      await read();
      if (where === "on its chip") act(() => blocked.chip().focus());
      else fireEvent.click(blocked.chip());

      server.config = k1();
      await scene.readConfigAgain();

      await focusOn(() => options("blocked"));
      await tick();
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(document.activeElement).toBe(options("blocked"));
    },
  );

  it("TC-36 the operator's own «No limit» takes the control away: the column's options button", async () => {
    const user = userEvent.setup();
    serve(k3());
    show();
    await read();

    await user.click(blocked.chip());
    await user.click(checkbox(blocked));
    await user.click(button(blocked, "Apply"));

    await focusOn(() => options("blocked"));
    await tick();
    expect(document.activeElement).toBe(options("blocked"));
  });

  it.each(["on its chip", "in its popover"])(
    "TC-36 the column goes while the focus is %s: the global chip",
    async (where) => {
      serve();
      const scene = show();
      await read();
      if (where === "on its chip") act(() => ready.chip().focus());
      else fireEvent.click(ready.chip());

      scene.removeColumn("ready");

      await focusOn(GLOBAL.chip);
      await tick();
      expect(document.activeElement).toBe(GLOBAL.chip());
    },
  );

  it("TC-36 moved away before the answer: the answer leaves it there", async () => {
    const user = userEvent.setup();
    const server = serve();
    show();
    render(<button type="button">Elsewhere</button>);
    await read();
    const write = server.hold("saveConfig");
    const elsewhere = screen.getByRole("button", { name: "Elsewhere" });

    await user.click(GLOBAL.chip());
    await user.keyboard("5{Enter}");
    await tick();
    await user.click(elsewhere);
    await dialogGone();
    write.answer();
    await waitFor(() => expect(GLOBAL.chip().textContent).toBe("Limit 5"));
    await tick();

    expect(document.activeElement).toBe(elsewhere);
  });

  it.each([
    { to: "another button", there: <button type="button">Elsewhere</button> },
    { to: "plain text", there: <p>Elsewhere</p> },
  ])(
    "TC-36 moved away to $to before the answer: the chip goes and the focus stays",
    async ({ there }) => {
      const user = userEvent.setup();
      const server = serve(k3());
      show();
      render(there);
      await read();
      const write = server.hold("saveConfig");

      await user.click(blocked.chip());
      await user.click(checkbox(blocked));
      await user.click(button(blocked, "Apply"));
      await tick();
      await user.click(screen.getByText("Elsewhere"));
      await dialogGone();
      const moved = document.activeElement;
      write.answer();
      await waitFor(() =>
        expect(
          screen.queryByRole("button", { name: /^Dispatch limit for blocked:/ }),
        ).toBeNull(),
      );
      await tick();

      expect(document.activeElement).toBe(moved);
      expect(document.activeElement).not.toBe(options("blocked"));
    },
  );

  it("TC-36 moved away before a change made elsewhere: the chip goes and the focus stays", async () => {
    const user = userEvent.setup();
    const server = serve(k3());
    const scene = show();
    render(<button type="button">Elsewhere</button>);
    await read();
    const elsewhere = screen.getByRole("button", { name: "Elsewhere" });

    act(() => blocked.chip().focus());
    await user.click(elsewhere);
    server.config = k1();
    await scene.readConfigAgain();
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: /^Dispatch limit for blocked:/ })).toBeNull(),
    );
    await tick();

    expect(document.activeElement).toBe(elsewhere);
  });
});
