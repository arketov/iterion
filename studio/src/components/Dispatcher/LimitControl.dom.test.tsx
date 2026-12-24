// @vitest-environment jsdom
//
// The quick limit's presentation: the chip and its popover, driven by props
// alone. The test names carry the numbers of the feature's test plan
// (docs/features/board-dispatcher-quick-controls/spec/tests.md).
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";

import LimitControl, { type LimitControlProps } from "./LimitControl";

// Radix positions the popover and the tooltip with ResizeObserver, which jsdom
// lacks.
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
afterEach(cleanup);

const MAX = "9007199254740991";
const SLOTS_HINT =
  "Slots are counted against the column a card was taken from, even if the card has since moved.";

const GLOBAL = { columnLabel: undefined, min: 1, allowNoLimit: false } as const;
const COLUMN = { columnLabel: "Ready", min: 0, allowNoLimit: true } as const;

type Props = Partial<LimitControlProps>;

function mount(over: Props = {}) {
  const onApply = vi.fn<LimitControlProps["onApply"]>(() => Promise.resolve());
  const onClose = vi.fn<LimitControlProps["onClose"]>();
  let props: LimitControlProps = {
    ...GLOBAL,
    value: 3,
    showUsed: false,
    used: null,
    unavailable: null,
    readError: null,
    saving: false,
    saveError: null,
    onApply,
    onClose,
    ...over,
  };
  const view = render(<LimitControl {...props} />);
  const update = (next: Props) => {
    props = { ...props, ...next };
    view.rerender(<LimitControl {...props} />);
  };
  return { ...view, onApply, onClose, update };
}

const chip = () => document.querySelector<HTMLButtonElement>('button[aria-haspopup="dialog"]')!;
const open = () => fireEvent.click(chip());
const dialog = () => screen.getByRole("dialog");
const field = () => screen.getByRole<HTMLInputElement>("spinbutton");
const type = (text: string) => fireEvent.change(field(), { target: { value: text } });
const applyButton = () => screen.getByRole("button", { name: /^(Apply|Saving) / });
const minus = () => screen.getByRole("button", { name: /^Decrease / });
const plus = () => screen.getByRole("button", { name: /^Increase / });
const noLimit = () => screen.getByRole<HTMLInputElement>("checkbox");
const isUnavailable = (el: Element) => el.getAttribute("aria-disabled") === "true";
/** Lets a resolved or rejected write reach the control. */
const settle = () => act(async () => {});
const describedText = (el: Element) => {
  const id = el.getAttribute("aria-describedby");
  return id === null ? null : document.getElementById(id)?.textContent;
};

function confirmWith(how: "Apply" | "Enter", target: () => HTMLElement = field) {
  if (how === "Apply") fireEvent.click(applyButton());
  else fireEvent.keyDown(target(), { key: "Enter" });
}

const WAYS = ["Apply", "Enter"] as const;

describe("accepted input", () => {
  // One row per row of the table «Какой ввод принимается»: what each target
  // writes for a typed text, or null where it writes nothing.
  const inputs: [text: string, global: number | null, column: number | null][] = [
    ["", null, null],
    ["-1", null, null],
    ["1.5", null, null],
    ["1e3", null, null],
    ["abc", null, null],
    [" 5", null, null],
    ["0", null, 0],
    ["1", 1, 1],
    ["007", 7, 7],
    [MAX, Number(MAX), Number(MAX)],
    ["9007199254740992", null, null],
  ];
  const cases = inputs.flatMap(([text, global, column]) =>
    WAYS.flatMap((how) => [
      { target: "global", props: GLOBAL, min: 1, text, written: global, how },
      { target: "column", props: COLUMN, min: 0, text, written: column, how },
    ]),
  );

  it.each(cases)(
    "TC-04 $target limit, «$text» confirmed by $how",
    async ({ props, min, text, written, how }) => {
      const { onApply } = mount(props);
      open();
      type(text);
      confirmWith(how);
      await settle();

      if (written !== null) {
        expect(onApply.mock.calls).toEqual([[written]]);
        return;
      }
      expect(onApply).not.toHaveBeenCalled();
      expect(isUnavailable(applyButton())).toBe(true);
      expect(field().getAttribute("aria-invalid")).toBe("true");
      const message =
        text === "9007199254740992"
          ? `The limit can be at most ${MAX}.`
          : `Enter a whole number, ${min} or more.`;
      expect(describedText(field())).toBe(message);
    },
  );

  it.each(["abc", ""].flatMap((text) => WAYS.map((how) => ({ text, how }))))(
    "TC-04 column with «No limit» on and «$text» in the field removes the limit by $how",
    async ({ text, how }) => {
      const { onApply } = mount({ ...COLUMN, value: 2 });
      open();
      type(text);
      fireEvent.click(noLimit());
      confirmWith(how, noLimit);
      await settle();

      expect(onApply.mock.calls).toEqual([[null]]);
    },
  );

  it("TC-04 the global limit has no «No limit» box", () => {
    mount();
    open();
    expect(screen.queryByRole("checkbox")).toBeNull();
  });
});

describe("steps and the «No limit» box", () => {
  it.each([
    { target: "global", props: { ...GLOBAL, value: 1 } },
    { target: "column", props: { ...COLUMN, value: 0 } },
  ])("TC-05 «−» is unavailable at the least $target limit", ({ props }) => {
    mount(props);
    open();
    expect(isUnavailable(minus())).toBe(true);
    const before = field().value;
    fireEvent.click(minus());
    expect(field().value).toBe(before);
    expect(isUnavailable(plus())).toBe(false);
  });

  it("TC-05 «+» is unavailable at the largest limit", () => {
    mount({ value: Number(MAX) });
    open();
    expect(isUnavailable(plus())).toBe(true);
    fireEvent.click(plus());
    expect(field().value).toBe(MAX);
  });

  it("TC-05 «+», «−» and the arrow keys change a valid draft by 1", () => {
    const { onApply } = mount({ value: 3 });
    open();
    fireEvent.click(plus());
    expect(field().value).toBe("4");
    fireEvent.click(minus());
    fireEvent.click(minus());
    expect(field().value).toBe("2");
    fireEvent.keyDown(field(), { key: "ArrowUp" });
    expect(field().value).toBe("3");
    fireEvent.keyDown(field(), { key: "ArrowDown" });
    expect(field().value).toBe("2");
    expect(field().getAttribute("aria-valuenow")).toBe("2");
    expect(onApply).not.toHaveBeenCalled();
  });

  it.each(["", "abc"])("TC-05 on «%s» «+» puts 1 and «−» is unavailable", (text) => {
    mount({ ...COLUMN, value: 3 });
    open();
    type(text);
    expect(isUnavailable(minus())).toBe(true);
    expect(field().getAttribute("aria-valuenow")).toBeNull();
    fireEvent.click(plus());
    expect(field().value).toBe("1");
  });

  it("TC-05 «No limit» blocks the field and the steps, and gives the typed text back", () => {
    const { onApply } = mount({ ...COLUMN, value: 3 });
    open();
    type("12");
    fireEvent.click(noLimit());
    expect(field().disabled).toBe(true);
    expect(isUnavailable(minus())).toBe(true);
    expect(isUnavailable(plus())).toBe(true);
    fireEvent.click(plus());

    fireEvent.click(noLimit());
    expect(field().disabled).toBe(false);
    expect(field().value).toBe("12");
    expect(onApply).not.toHaveBeenCalled();
  });
});

const IDLE = { showUsed: false, used: null };
const running = (used: number) => ({ showUsed: true, used });
const NO_SNAPSHOT = { showUsed: true, used: null };

describe("chip value", () => {
  // Every cell of the table «Текст значения», then an occupancy equal to the
  // limit and one over it.
  it.each([
    ["global, idle", { ...GLOBAL, value: 4, ...IDLE }, "Limit 4"],
    ["global, running", { ...GLOBAL, value: 4, ...running(2) }, "Limit 2/4"],
    ["global, no snapshot", { ...GLOBAL, value: 4, ...NO_SNAPSHOT }, "Limit –/4"],
    ["column, idle", { ...COLUMN, value: 4, ...IDLE }, "4"],
    ["column, running", { ...COLUMN, value: 4, ...running(1) }, "1/4"],
    ["column, no snapshot", { ...COLUMN, value: 4, ...NO_SNAPSHOT }, "–/4"],
    ["closed column, idle", { ...COLUMN, value: 0, ...IDLE }, "closed"],
    ["closed column, running", { ...COLUMN, value: 0, ...running(1) }, "1/0 closed"],
    ["closed column, no snapshot", { ...COLUMN, value: 0, ...NO_SNAPSHOT }, "–/0 closed"],
    ["column without a limit, idle", { ...COLUMN, value: null, ...IDLE }, "no limit"],
    ["column without a limit, running", { ...COLUMN, value: null, ...running(1) }, "1 · no limit"],
    ["column without a limit, no snapshot", { ...COLUMN, value: null, ...NO_SNAPSHOT }, "– · no limit"],
    ["unknown value, idle", { ...GLOBAL, value: undefined, ...IDLE }, "Limit –"],
    ["unknown value, running", { ...GLOBAL, value: undefined, ...running(2) }, "Limit –"],
    ["unknown value, no snapshot", { ...GLOBAL, value: undefined, ...NO_SNAPSHOT }, "Limit –"],
    ["as many as the limit", { ...COLUMN, value: 2, ...running(2) }, "2/2"],
    ["over the limit", { ...COLUMN, value: 2, ...running(3) }, "3/2"],
  ] as [string, Props, string][])("TC-06 %s", (_case, props, text) => {
    mount(props);
    expect(chip().textContent).toBe(text);
  });
});

/** The markup of the chip's two icons, for one set of props. */
function icons(props: Props) {
  mount(props);
  const read = (slot: string) => {
    const places = chip().querySelectorAll(`[data-slot="${slot}"]`);
    if (places.length === 0) return null;
    expect(places).toHaveLength(1);
    expect(places[0]!.children).toHaveLength(1);
    expect(places[0]!.getAttribute("aria-hidden")).toBe("true");
    return places[0]!.innerHTML;
  };
  const found = { lead: read("lead"), attention: read("attention") };
  cleanup();
  return found;
}

const SPINNER = { ...COLUMN, value: 2, saving: true };
const LOCK: Props = { ...COLUMN, value: 2, unavailable: "loading" };
const CLOSED = { ...COLUMN, value: 0 };
const GAUGE = { ...COLUMN, value: 2 };
const FAILED = { ...COLUMN, value: 2, saveError: "boom" };
const OVER = { ...COLUMN, value: 2, ...running(3) };

describe("chip icons", () => {
  const reference = () => ({
    spinner: icons(SPINNER).lead,
    lock: icons(LOCK).lead,
    closed: icons(CLOSED).lead,
    gauge: icons(GAUGE).lead,
    failed: icons(FAILED).attention,
    over: icons(OVER).attention,
  });
  type Icon = keyof ReturnType<typeof reference>;

  it("TC-07 each row of the table has its own shape", () => {
    const shapes = Object.values(reference());
    expect(shapes).not.toContain(null);
    expect(new Set(shapes).size).toBe(shapes.length);
  });

  // The rows of «Значки чипа», then the pairs that claim the same place.
  it.each([
    ["a write is running", SPINNER, "spinner", null],
    ["the element is unavailable", LOCK, "lock", null],
    ["the column is closed", CLOSED, "closed", null],
    ["anything else", GAUGE, "gauge", null],
    ["a refused write", FAILED, "gauge", "failed"],
    ["a failed read", { ...GAUGE, readError: "down" }, "gauge", "failed"],
    ["more in use than the limit", OVER, "gauge", "over"],
    ["a write on a closed column", { ...CLOSED, saving: true }, "spinner", null],
    ["a write on an unavailable element", { ...LOCK, saving: true }, "spinner", null],
    ["a closed column that is unavailable", { ...LOCK, value: 0 }, "lock", null],
    ["a refusal over the limit", { ...OVER, saveError: "boom" }, "gauge", "failed"],
    ["a failed read over the limit", { ...OVER, readError: "down" }, "gauge", "failed"],
  ] as [string, Props, Icon, Icon | null][])("TC-07 %s", (_case, props, lead, attention) => {
    const known = reference();
    expect(icons(props)).toEqual({
      lead: known[lead],
      attention: attention === null ? null : known[attention],
    });
  });
});

describe("accessible name and hint", () => {
  it.each([
    ["the global limit", { ...GLOBAL, value: 4 }, "Global dispatch limit 4"],
    ["a column", CLOSED, "Dispatch limit for Ready: closed"],
    ["an unknown value", { value: undefined, unavailable: "loading" }, "Global dispatch limit, value unknown"],
    ["slots in use", { value: 4, ...running(2) }, "Global dispatch limit 2/4, 2 in use"],
    ["no snapshot", { value: 4, ...NO_SNAPSHOT }, "Global dispatch limit –/4, slots in use unknown"],
    ["over the limit", OVER, "Dispatch limit for Ready: 3/2, 3 in use, over limit"],
    ["a write", { saving: true }, "Global dispatch limit 3, saving"],
    ["a refusal", { saveError: "boom" }, "Global dispatch limit 3, save failed"],
    ["a failed reread", { readError: "down" }, "Global dispatch limit 3, settings not refreshed"],
    [
      "a failed read on an unavailable element",
      { unavailable: "read-failed", readError: "down" },
      "Global dispatch limit 3",
    ],
    [
      "every part at once",
      { ...OVER, saving: true, saveError: "boom", readError: "down" },
      "Dispatch limit for Ready: 3/2, 3 in use, over limit, saving, save failed, settings not refreshed",
    ],
  ] as [string, Props, string][])("TC-08 the name says %s", (_case, props, name) => {
    mount(props);
    expect(chip().getAttribute("aria-label")).toBe(name);
  });

  it.each([
    ["an available global chip", {}, ["Global dispatch limit"]],
    ["an available column chip", GAUGE, ["Dispatch limit for Ready", SLOTS_HINT]],
    [
      "a column with a refusal and a failed reread",
      { ...GAUGE, saveError: "boom", readError: "down" },
      [
        "Dispatch limit for Ready",
        "Save failed: boom",
        "Couldn't refresh dispatcher settings: down",
        SLOTS_HINT,
      ],
    ],
    [
      "settings still loading",
      { unavailable: "loading" },
      ["Global dispatch limit", "Loading dispatcher settings…"],
    ],
    [
      "a first read that failed",
      { unavailable: "read-failed", readError: "down" },
      ["Global dispatch limit", "Couldn't read dispatcher settings: down"],
    ],
    [
      "a config that is gone and cannot be reread",
      { unavailable: "no-config", readError: "down" },
      [
        "Global dispatch limit",
        "Save a config in Settings first",
        "Couldn't refresh dispatcher settings: down",
      ],
    ],
  ] as [string, Props, string[]][])("TC-08 hint and description of %s", (_case, props, lines) => {
    mount(props);
    act(() => chip().focus());
    // The tooltip holds its lines and, drawn as an svg, its arrow.
    const shown = Array.from(screen.getByRole("tooltip").children)
      .filter((child) => !child.querySelector("svg"))
      .map((line) => line.textContent);
    expect(shown).toEqual(lines);
    // The first line is the name's to say; with no other there is no
    // description, the tooltip being open or not.
    expect(describedText(chip())).toBe(lines.length > 1 ? lines.slice(1).join(" ") : null);
  });

  it("TC-08 no hint while the popover is open", () => {
    mount(GAUGE);
    act(() => chip().focus());
    expect(screen.queryByRole("tooltip")).not.toBeNull();
    open();
    expect(screen.queryByRole("tooltip")).toBeNull();
    act(() => chip().focus());
    expect(screen.queryByRole("tooltip")).toBeNull();
  });
});

describe("texts of the popover", () => {
  it.each([
    {
      target: "global",
      props: GLOBAL,
      title: "Global dispatch limit",
      subject: "global dispatch limit",
    },
    {
      target: "column",
      props: COLUMN,
      title: "Dispatch limit for Ready",
      subject: "dispatch limit for Ready",
    },
  ])("TC-09 titles and names of the $target popover", ({ props, title, subject }) => {
    const { update } = mount(props);
    expect(chip().getAttribute("aria-expanded")).toBe("false");
    open();
    expect(chip().getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByRole("dialog", { name: title })).toBe(dialog());
    expect(screen.getByRole("heading", { name: title })).not.toBeNull();
    expect(screen.getByRole("spinbutton", { name: title })).toBe(field());
    expect(minus().textContent).toBe("−");
    expect(minus().getAttribute("aria-label")).toBe(`Decrease ${subject}`);
    expect(plus().textContent).toBe("+");
    expect(plus().getAttribute("aria-label")).toBe(`Increase ${subject}`);
    expect(applyButton().textContent).toBe("Apply");
    expect(applyButton().getAttribute("aria-label")).toBe(`Apply ${subject}`);
    if (props.allowNoLimit) {
      expect(within(dialog()).getByText("No limit")).not.toBeNull();
      expect(noLimit().getAttribute("aria-label")).toBe("No limit for Ready");
    }

    update({ saving: true });
    expect(applyButton().textContent).toBe("Saving…");
    expect(applyButton().getAttribute("aria-label")).toBe(`Saving ${subject}`);
  });

  it.each([
    ["loading", null, "Loading dispatcher settings…"],
    ["read-failed", "down", "Couldn't read dispatcher settings: down"],
    ["no-config", null, "Save a config in Settings first"],
  ] as const)("TC-09 an open popover says why it is blocked: %s", (unavailable, readError, text) => {
    const { update } = mount();
    open();
    update({ unavailable, readError });
    expect(within(dialog()).getByText(text)).not.toBeNull();
  });

  it("TC-09 a failed reread is said in the popover, which stays usable", async () => {
    const { onApply } = mount({ readError: "down" });
    open();
    expect(within(dialog()).getByText("Couldn't refresh dispatcher settings: down")).not.toBeNull();
    fireEvent.click(applyButton());
    await settle();
    expect(onApply.mock.calls).toEqual([[3]]);
  });

  it("TC-09 a typed zero of a column says that it closes it", () => {
    mount({ ...COLUMN, value: 0 });
    open();
    expect(describedText(field())).toBe("0 closes the column.");
    fireEvent.click(noLimit());
    expect(screen.queryByText("0 closes the column.")).toBeNull();
  });

  it("TC-09 a refusal is announced once, by one region that was there before it", () => {
    const { update } = mount(GAUGE);
    const region = screen.getByRole("alert");
    expect(region.textContent).toBe("");
    update({ saveError: "boom" });
    expect(screen.getByRole("alert")).toBe(region);
    expect(region.textContent).toBe("Save failed: boom");
    open();
    // The message in the popover is read, not announced a second time.
    expect(within(dialog()).getByText("Save failed: boom")).not.toBeNull();
    expect(screen.getAllByRole("alert")).toEqual([region]);
  });

  describe.each([
    { state: "a write runs", blocked: { saving: true } },
    { state: "the element became unavailable", blocked: { unavailable: "no-config" } as Props },
  ])("while $state", ({ blocked }) => {
    it("TC-09 the controls say they are unavailable and keep the focus and the draft", async () => {
      const { update, onApply } = mount({ ...COLUMN, value: 3 });
      open();
      type("5");
      act(() => plus().focus());
      const focused = plus();
      update(blocked);

      expect(document.activeElement).toBe(focused);
      expect(field().readOnly).toBe(true);
      expect(field().disabled).toBe(false);
      for (const control of [minus(), plus(), noLimit(), applyButton()]) {
        expect(isUnavailable(control)).toBe(true);
        expect(control.hasAttribute("disabled")).toBe(false);
      }
      fireEvent.click(plus());
      fireEvent.click(minus());
      fireEvent.keyDown(field(), { key: "ArrowUp" });
      fireEvent.click(noLimit());
      type("9");
      expect(field().value).toBe("5");
      expect(noLimit().checked).toBe(false);

      fireEvent.keyDown(field(), { key: "Enter" });
      fireEvent.keyDown(noLimit(), { key: "Enter" });
      fireEvent.click(applyButton());
      await settle();
      expect(onApply).not.toHaveBeenCalled();
    });

    it("TC-09 the controls stay in the Tab order", async () => {
      const user = userEvent.setup();
      const { update } = mount({ ...COLUMN, value: 3 });
      open();
      update(blocked);
      act(() => minus().focus());
      for (const next of [field(), plus(), noLimit(), applyButton(), minus()]) {
        await user.tab();
        expect(document.activeElement).toBe(next);
      }
    });
  });

  it.each(["loading", "read-failed", "no-config"] as const)(
    "TC-09 an unavailable chip (%s) stays focusable and opens nothing",
    async (unavailable) => {
      const user = userEvent.setup();
      mount({ unavailable });
      expect(chip().getAttribute("aria-disabled")).toBe("true");
      await user.tab();
      expect(document.activeElement).toBe(chip());
      await user.keyboard("{Enter}");
      await user.keyboard(" ");
      await user.click(chip());
      expect(screen.queryByRole("dialog")).toBeNull();
    },
  );
});

describe("a saved value that changes under an open popover", () => {
  const notice = () => screen.queryByText(/^Saved limit changed to /);

  it("TC-10 keeps the draft and says the new value politely", async () => {
    const { update, onApply } = mount({ value: 3 });
    open();
    type("5");
    expect(notice()).toBeNull();
    update({ value: 6 });
    expect(field().value).toBe("5");
    expect(notice()?.textContent).toBe("Saved limit changed to 6.");
    expect(notice()?.closest("[aria-live]")?.getAttribute("aria-live")).toBe("polite");
    expect(chip().textContent).toBe("Limit 6");

    fireEvent.click(applyButton());
    await settle();
    expect(onApply.mock.calls).toEqual([[5]]);
  });

  it.each([
    ["the draft", 5],
    ["the value the popover opened on", 3],
  ])("TC-10 says nothing when the new value equals %s", (_case, value) => {
    const { update } = mount({ value: 3 });
    open();
    type("5");
    update({ value: 6 });
    update({ value });
    expect(notice()).toBeNull();
  });

  it.each([
    [0, "Saved limit changed to 0 (closed)."],
    [null, "Saved limit changed to no limit."],
  ])("TC-10 names a column's new value %s", (value, text) => {
    const { update } = mount({ ...COLUMN, value: 3 });
    open();
    type("");
    update({ value });
    expect(notice()?.textContent).toBe(text);
  });

  it("TC-10 takes the draft from the new value when opened again", () => {
    const { update } = mount({ value: 3 });
    open();
    type("5");
    update({ value: 6 });
    open(); // the chip closes it
    expect(screen.queryByRole("dialog")).toBeNull();
    open();
    expect(field().value).toBe("6");
    expect(notice()).toBeNull();
  });
});

describe("the six states told apart without colour", () => {
  const icon = (slot: "lead" | "attention") =>
    chip().querySelector(`[data-slot="${slot}"]`)?.innerHTML ?? null;
  const name = () => chip().getAttribute("aria-label");

  // A row of «Шесть состояний НФТ-3»: its props, the text it names and the
  // place of the icon it names, if it names one.
  it.each([
    ["a closed column", CLOSED, () => expect(chip().textContent).toContain("closed"), "lead"],
    [
      "a column without a limit",
      { ...COLUMN, value: null },
      () => expect(chip().textContent).toContain("no limit"),
      null,
    ],
    ["more in use than the limit", OVER, () => expect(name()).toContain("over limit"), "attention"],
    [
      "an unavailable element",
      LOCK,
      () => {
        expect(chip().getAttribute("aria-disabled")).toBe("true");
        expect(describedText(chip())).toContain("Loading dispatcher settings…");
      },
      "lead",
    ],
    ["a running write", SPINNER, () => expect(name()).toContain("saving"), "lead"],
    ["a failure", FAILED, () => expect(describedText(chip())).toContain("Save failed: boom"), "attention"],
  ] as [string, Props, () => void, "lead" | "attention" | null][])(
    "TC-11 %s",
    (_case, props, said, slot) => {
      const ordinary = icons(GAUGE);
      mount(props);
      said();
      if (slot) {
        expect(icon(slot)).not.toBeNull();
        expect(icon(slot)).not.toBe(ordinary[slot]);
      }
    },
  );

  it("TC-11 a running write says Saving… in the popover", () => {
    const { update } = mount(GAUGE);
    open();
    update({ saving: true });
    expect(applyButton().textContent).toBe("Saving…");
  });
});

describe("confirming and closing", () => {
  it("closes, reports it once and returns the focus to the chip when the write succeeds", async () => {
    const user = userEvent.setup();
    const { onApply, onClose } = mount({ value: 3 });
    await user.tab();
    await user.keyboard("{Enter}");
    expect(document.activeElement).toBe(field());
    expect([field().selectionStart, field().selectionEnd]).toEqual([0, 1]);
    await user.keyboard("{ArrowUp}{Enter}");
    await settle();

    expect(onApply.mock.calls).toEqual([[4]]);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(onClose).toHaveBeenCalledTimes(1);
    await vi.waitFor(() => expect(document.activeElement).toBe(chip()));
  });

  it("starts on the «No limit» box when it is on", () => {
    mount({ ...COLUMN, value: null });
    open();
    expect(noLimit().checked).toBe(true);
    expect(field().value).toBe("");
    expect(document.activeElement).toBe(noLimit());
  });

  it("closes on Esc without writing", async () => {
    const user = userEvent.setup();
    const { onApply, onClose } = mount();
    open();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onApply).not.toHaveBeenCalled();
    await vi.waitFor(() => expect(document.activeElement).toBe(chip()));
  });

  it("stays open with the draft and the focus when the write is refused", async () => {
    const { onApply, onClose, update } = mount();
    onApply.mockImplementation(() => Promise.reject(new Error("boom")));
    open();
    type("5");
    fireEvent.keyDown(field(), { key: "Enter" });
    await settle();
    update({ saveError: "boom" });

    expect(field().value).toBe("5");
    expect(document.activeElement).toBe(field());
    expect(within(dialog()).getByText("Save failed: boom")).not.toBeNull();
    expect(onClose).not.toHaveBeenCalled();
  });

  it("does not close a popover opened again while the write was running", async () => {
    let saved = () => {};
    const { onApply, onClose } = mount();
    onApply.mockImplementation(() => new Promise<void>((resolve) => (saved = resolve)));
    open();
    fireEvent.click(applyButton());
    open(); // closed by its chip while the write runs
    open();
    await act(async () => saved());

    expect(screen.queryByRole("dialog")).not.toBeNull();
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

describe("the control's events and the board", () => {
  /** The control inside what stands for the board: its window keys, the area
   *  that clears the selection and the column that is dragged and dropped on. */
  function onBoard() {
    const board = {
      click: vi.fn(),
      dragStart: vi.fn(),
      dragOver: vi.fn(),
      drop: vi.fn(),
      key: vi.fn(),
    };
    window.addEventListener("keydown", board.key);
    const view = render(
      <div
        onClick={board.click}
        onDragStart={board.dragStart}
        onDragOver={board.dragOver}
        onDrop={board.drop}
      >
        <LimitControl
          {...COLUMN}
          value={2}
          showUsed={false}
          used={null}
          unavailable={null}
          readError={null}
          saving={false}
          saveError={null}
          onApply={() => new Promise<void>(() => {})}
          onClose={() => {}}
        />
      </div>,
    );
    return {
      ...view,
      board,
      done: () => window.removeEventListener("keydown", board.key),
    };
  }

  it("keeps Enter and Space of the chip from the board's keys", () => {
    const { board, done } = onBoard();
    fireEvent.keyDown(chip(), { key: "Enter" });
    fireEvent.keyDown(chip(), { key: " " });
    expect(board.key).not.toHaveBeenCalled();
    fireEvent.keyDown(chip(), { key: "ArrowDown" });
    expect(board.key).toHaveBeenCalledTimes(1);
    done();
  });

  it("keeps its clicks from the board area", () => {
    const { board, done } = onBoard();
    open();
    for (const target of [plus(), minus(), noLimit(), noLimit(), field(), dialog(), applyButton()]) {
      fireEvent.click(target);
    }
    fireEvent.click(chip());
    expect(board.click).not.toHaveBeenCalled();
    done();
  });

  it("starts no column drag from the chip or the popover", () => {
    const { board, done } = onBoard();
    // fireEvent answers false for an event whose default was prevented.
    expect(chip().getAttribute("draggable")).toBe("true");
    expect(fireEvent.dragStart(chip())).toBe(false);
    open();
    fireEvent.dragStart(field());
    expect(board.dragStart).not.toHaveBeenCalled();
    done();
  });

  it("takes no drop into the popover for the column", () => {
    const { board, done } = onBoard();
    open();
    const heading = screen.getByRole("heading");
    fireEvent.dragOver(heading);
    expect(fireEvent.drop(heading)).toBe(false);
    expect(board.dragOver).not.toHaveBeenCalled();
    expect(board.drop).not.toHaveBeenCalled();
    done();
  });
});
