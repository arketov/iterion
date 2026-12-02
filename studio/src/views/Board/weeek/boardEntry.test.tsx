// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { expectNoViolationsStrict, setupMatchMedia } from "@/__tests__/a11y/axeHelpers";
import { ApiError } from "@/api/client";
import type { BoardLink } from "@/api/native";
import type { WeeekBinding, WeeekStateDocument } from "@/api/weeek";
import { WeeekUnsupportedError } from "@/api/weeek";

import {
  WeeekCardSection,
  WeeekReadingContext,
  WeeekStatusChip,
  chipFor,
  hasRefusedMove,
  readingOf,
  refusalReasonText,
  type WeeekReading,
} from "./boardEntry";
import { WeeekStatusStore, type StatusDeps, type StatusSnapshot } from "./statusStore";
import { t } from "./texts";
import { useWeeekStatus } from "./useWeeekStatus";
import { absoluteWhen } from "./weeekTime";

// C13 (part): the chip by the table of conditions and its silence on a failure,
// the badge/section conditions of an active link, the section by the table of
// states of the card window. The chip's reads go through the shared store.

setupMatchMedia();
afterEach(cleanup);

function binding(over: Partial<WeeekBinding> = {}): WeeekBinding {
  return {
    project_id: 101,
    board_id: 202,
    project_name: "Platform Delivery",
    board_name: "Sprint board",
    mapping: [],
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

describe("chipFor (the table of conditions)", () => {
  it("is hidden without a binding", () => {
    expect(chipFor({ token_set: true, binding: null })).toBeNull();
    expect(chipFor(null)).toBeNull();
  });

  it("is neutral and off when the binding is disabled, whatever else the document says", () => {
    expect(chipFor(docOf({ health: "disabled" }))).toEqual({ tone: "neutral", textKey: "board.chip.off" });
    expect(chipFor(docOf({ health: "disabled", cards_with_conflict: 3 }, false))).toEqual({
      tone: "neutral",
      textKey: "board.chip.off",
    });
  });

  it.each(["ok", "waiting"])("is neutral and on for health %s with nothing wrong", (health) => {
    expect(chipFor(docOf({ health }))).toEqual({ tone: "neutral", textKey: "board.chip.on" });
  });

  it("treats an unknown conflict count (null) and an unknown token (null) as nothing wrong", () => {
    expect(chipFor(docOf({ cards_with_conflict: null }, null))).toEqual({
      tone: "neutral",
      textKey: "board.chip.on",
    });
  });

  it.each([
    ["suspended", docOf({ health: "suspended" })],
    ["a pass error", docOf({ health: "pass_error" })],
    ["a degradation", docOf({ degraded: { rows: [] } as never })],
    ["refused moves", docOf({ cards_with_conflict: 2 })],
    ["no token", docOf({}, false)],
    ["a health reading the screen does not know", docOf({ health: "something_new" })],
  ])("is a warning that needs attention for %s", (_name, doc) => {
    expect(chipFor(doc)).toEqual({ tone: "warning", textKey: "board.chip.attention" });
  });
});

// --- the chip through the shared store ---------------------------------------

function makeStore(fetchState: StatusDeps["fetchState"]) {
  const setTimer = vi.fn(() => 1);
  const deps: StatusDeps = {
    fetchState,
    now: () => Date.parse("2026-11-27T12:00:00.000Z"),
    isHidden: () => false,
    setTimer,
    clearTimer: () => {},
  };
  return { store: new WeeekStatusStore(deps), setTimer };
}

function ChipHarness({ store, keyOf }: { store: WeeekStatusStore; keyOf: string | null }) {
  const snap = useWeeekStatus(keyOf, { poll: false, store });
  const [hook] = useState(() => memoryLocation({ path: "/board" }).hook);
  return (
    <Router hook={hook}>
      <WeeekStatusChip snap={snap} keyOfBinding={keyOf} />
    </Router>
  );
}

describe("WeeekStatusChip", () => {
  it("shows the neutral 'on' chip linking to the sync page after one read, and never polls", async () => {
    const fetchState = vi.fn().mockResolvedValue(docOf());
    const { store, setTimer } = makeStore(fetchState);
    render(<ChipHarness store={store} keyOf="team-1" />);

    const chip = await screen.findByTestId("weeek-chip");
    expect(chip.textContent).toContain(t("board.chip.on"));
    expect(chip.getAttribute("data-tone")).toBe("neutral");
    expect(chip.getAttribute("href")).toBe("/board/weeek");
    expect(fetchState).toHaveBeenCalledTimes(1);
    expect(setTimer).not.toHaveBeenCalled();
  });

  it("shows the warning chip for a suspended binding", async () => {
    const { store } = makeStore(vi.fn().mockResolvedValue(docOf({ health: "suspended" })));
    render(<ChipHarness store={store} keyOf="team-1" />);
    const chip = await screen.findByTestId("weeek-chip");
    expect(chip.textContent).toContain(t("board.chip.attention"));
    expect(chip.getAttribute("data-tone")).toBe("warning");
  });

  it("reads again on the board's Refresh and shows the new state", async () => {
    const fetchState = vi
      .fn()
      .mockResolvedValueOnce(docOf())
      .mockResolvedValueOnce(docOf({ health: "pass_error" }));
    const { store } = makeStore(fetchState);
    render(<ChipHarness store={store} keyOf="team-1" />);
    expect((await screen.findByTestId("weeek-chip")).textContent).toContain(t("board.chip.on"));

    await store.read();
    await waitFor(() =>
      expect(screen.getByTestId("weeek-chip").textContent).toContain(t("board.chip.attention")),
    );
    expect(fetchState).toHaveBeenCalledTimes(2);
  });

  it("is hidden when the team has no binding", async () => {
    const fetchState = vi.fn().mockResolvedValue({ token_set: false, binding: null });
    const { store } = makeStore(fetchState);
    render(<ChipHarness store={store} keyOf="team-1" />);
    await waitFor(() => expect(fetchState).toHaveBeenCalled());
    await Promise.resolve();
    expect(screen.queryByTestId("weeek-chip")).toBeNull();
  });

  it("stays silent when no binding key is known", () => {
    const fetchState = vi.fn();
    const { store } = makeStore(fetchState);
    render(<ChipHarness store={store} keyOf={null} />);
    expect(screen.queryByTestId("weeek-chip")).toBeNull();
    expect(fetchState).not.toHaveBeenCalled();
  });

  it.each([
    [
      "the server has no integration (404 without a code)",
      () => new WeeekUnsupportedError(new ApiError(404, "not found")),
    ],
    ["the caller has no right (403)", () => new ApiError(403, "forbidden")],
    ["the server fails (500)", () => new ApiError(500, "boom")],
    ["the network is down", () => new TypeError("Failed to fetch")],
  ])("stays silent — no chip and no alert — when %s", async (_name, make) => {
    const fetchState = vi.fn().mockRejectedValue(make());
    const { store } = makeStore(fetchState);
    const { container } = render(<ChipHarness store={store} keyOf="team-1" />);
    await waitFor(() => expect(fetchState).toHaveBeenCalled());
    await Promise.resolve();
    await Promise.resolve();
    expect(screen.queryByTestId("weeek-chip")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(container.textContent).toBe("");
  });

  it("hides an old document once a re-read fails", async () => {
    const fetchState = vi
      .fn()
      .mockResolvedValueOnce(docOf())
      .mockRejectedValueOnce(new ApiError(500, "boom"));
    const { store } = makeStore(fetchState);
    render(<ChipHarness store={store} keyOf="team-1" />);
    await screen.findByTestId("weeek-chip");

    await store.read();
    await waitFor(() => expect(screen.queryByTestId("weeek-chip")).toBeNull());
  });

  it("has no accessibility violations", async () => {
    const { store } = makeStore(vi.fn().mockResolvedValue(docOf({ health: "suspended" })));
    const { container } = render(<ChipHarness store={store} keyOf="team-1" />);
    await screen.findByTestId("weeek-chip");
    await expectNoViolationsStrict(container, "WEEEK status chip");
  });
});

describe("readingOf", () => {
  const snap = (over: Partial<StatusSnapshot>): StatusSnapshot => ({
    key: "team-1",
    phase: "ready",
    doc: docOf(),
    lastOkAt: 1,
    stale: false,
    failure: null,
    removedElsewhere: false,
    forbiddenOnWrite: false,
    ...over,
  });

  it("knows the bound board after a good read", () => {
    expect(readingOf(snap({}), "team-1")).toEqual({
      known: true,
      boundBoardId: 202,
      boundBoardName: "Sprint board",
    });
  });

  it.each([
    ["no binding", snap({ doc: { token_set: true, binding: null } })],
    ["a failed first read", snap({ phase: "error", doc: null })],
    ["an unsupported server", snap({ phase: "unsupported", doc: null })],
    ["a stale reading", snap({ stale: true })],
    ["the reading of another key", snap({ key: "team-2" })],
    ["still loading", snap({ phase: "loading", doc: null })],
  ])("does not know the binding for %s", (_name, s) => {
    expect(readingOf(s, "team-1")).toEqual({ known: false, boundBoardId: null, boundBoardName: null });
  });
});

// --- the link of a card ------------------------------------------------------

const ACTIVE: WeeekReading = { known: true, boundBoardId: 202, boundBoardName: "Sprint board" };
const UNKNOWN: WeeekReading = { known: false, boundBoardId: null, boundBoardName: null };

function link(over: Partial<BoardLink> = {}): BoardLink {
  return { kind: "weeek", board_id: 202, task_id: 1043, state: "done", ...over };
}
const REFUSAL = {
  from: "done",
  to: "in_progress",
  reason: "terminal exit from done: reopen the card in iterion",
  at: "2026-11-27T14:32:08.000Z",
};

describe("hasRefusedMove (the badge's conditions)", () => {
  it("is true only for an active link that carries a conflict", () => {
    expect(hasRefusedMove(link({ conflict: REFUSAL }), ACTIVE)).toBe(true);
  });
  it("is false for an active link without a conflict", () => {
    expect(hasRefusedMove(link(), ACTIVE)).toBe(false);
  });
  it("is false for a link of another board even with a conflict block left over", () => {
    expect(hasRefusedMove(link({ board_id: 7, conflict: REFUSAL }), ACTIVE)).toBe(false);
  });
  it("is false while the binding is unknown", () => {
    expect(hasRefusedMove(link({ conflict: REFUSAL }), UNKNOWN)).toBe(false);
  });
  it("is false for a link of another integration and for no link", () => {
    expect(hasRefusedMove(link({ kind: "other", conflict: REFUSAL }), ACTIVE)).toBe(false);
    expect(hasRefusedMove(undefined, ACTIVE)).toBe(false);
  });
});

describe("refusalReasonText", () => {
  it.each([
    ["terminal exit from done: reopen the card in iterion", "reason.fromDone"],
    ["terminal exit refused: the task is completed in WEEEK", "reason.completed"],
    ["terminal exit refused: the card also moved since the last pass", "reason.alsoMoved"],
    ["terminal exit refused: the board refused the reopen", "reason.boardRefused"],
  ] as const)("maps %s to its catalog text", (reason, key) => {
    expect(refusalReasonText(reason)).toBe(t(key));
  });

  it("shows an unknown text as it is", () => {
    expect(refusalReasonText("a reason of a newer server")).toBe("a reason of a newer server");
  });
});

// --- the section of the card window ---------------------------------------------

function section(l: BoardLink | undefined, reading: WeeekReading) {
  return render(
    <WeeekReadingContext.Provider value={reading}>
      <WeeekCardSection link={l} />
    </WeeekReadingContext.Provider>,
  );
}

describe("WeeekCardSection (the table of states)", () => {
  it("has no section for a card without a link", () => {
    const { container } = section(undefined, ACTIVE);
    expect(container.textContent).toBe("");
  });

  it("has no section for a link of another integration", () => {
    const { container } = section(link({ kind: "other" }), ACTIVE);
    expect(container.textContent).toBe("");
  });

  it("shows the link only, with no conclusion about activity and no refusal, while the binding is unknown", () => {
    section(link({ conflict: REFUSAL }), UNKNOWN);
    expect(screen.getByRole("heading", { name: "WEEEK" })).toBeTruthy();
    expect(screen.getByText(t("card.link", { task: 1043, board: 202 }))).toBeTruthy();
    expect(screen.queryByText(t("card.inert"))).toBeNull();
    expect(screen.queryByText(t("card.refused"))).toBeNull();
  });

  it("shows an active link with the bound board's name", () => {
    section(link(), ACTIVE);
    expect(screen.getByText(t("card.link", { task: 1043, board: "Sprint board" }))).toBeTruthy();
    expect(screen.queryByText(t("card.inert"))).toBeNull();
    expect(screen.queryByText(t("card.refused"))).toBeNull();
  });

  it("shows an inert link as inert, without the refusal a previous board left", () => {
    section(link({ board_id: 7, conflict: REFUSAL }), ACTIVE);
    expect(screen.getByText(t("card.inert"))).toBeTruthy();
    expect(screen.queryByText(t("card.link", { task: 1043, board: 7 }))).toBeNull();
    expect(screen.queryByText(t("card.refused"))).toBeNull();
  });

  it("shows the refused move: the banner, the reason by its key and when it was noticed", () => {
    section(link({ conflict: REFUSAL }), ACTIVE);
    expect(screen.getByText(t("card.refused"))).toBeTruthy();
    expect(screen.getByText(t("reason.fromDone"))).toBeTruthy();
    const noticed = screen.getByText(/^Noticed /);
    expect(noticed.textContent).toContain(absoluteWhen(REFUSAL.at));
    // The section only reads: nothing to press.
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("shows an unknown reason as it is", () => {
    section(link({ conflict: { ...REFUSAL, reason: "something a newer server writes" } }), ACTIVE);
    expect(screen.getByText("something a newer server writes")).toBeTruthy();
  });

  it("shows a refusal without a reason or a time as the title alone", () => {
    section(link({ conflict: { from: "done", to: "in_progress" } }), ACTIVE);
    expect(screen.getByText(t("card.refused"))).toBeTruthy();
    expect(screen.queryByText(/^Noticed /)).toBeNull();
  });

  it("has no accessibility violations", async () => {
    const { container } = section(link({ conflict: REFUSAL }), ACTIVE);
    await expectNoViolationsStrict(container, "WEEEK card section");
  });
});
