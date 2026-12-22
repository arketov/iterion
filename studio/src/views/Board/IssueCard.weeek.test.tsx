// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { BoardLink, NativeIssue } from "@/api/native";

import { IssueCard } from "./IssueCard";
import { WeeekReadingContext, type WeeekReading } from "./weeek/boardEntry";
import { t } from "./weeek/texts";

// C13 (part): the badge of a card in a column shows only for the active link
// that carries a refused move, and opens the card window.

vi.mock("./PushToForge", () => ({ PushToForgeButton: () => null }));

const ACTIVE: WeeekReading = { known: true, boundBoardId: 202, boundBoardName: null };
const UNKNOWN: WeeekReading = { known: false, boundBoardId: null, boundBoardName: null };

const CONFLICT = {
  from: "done",
  to: "in_progress",
  reason: "terminal exit from done: reopen the card in iterion",
};

function issue(board_link?: BoardLink): NativeIssue {
  return {
    id: "native:abc12345",
    title: "Fix rounding of VAT",
    state: "done",
    created_at: "2026-11-27T10:00:00Z",
    updated_at: "2026-11-27T10:00:00Z",
    board_link,
  };
}

function renderCard(
  iss: NativeIssue,
  reading: WeeekReading | null,
  handlers: { onOpen?: () => void; onClick?: () => void } = {},
) {
  const card = (
    <IssueCard
      iss={iss}
      selected={false}
      activeLabels={new Set()}
      onClick={handlers.onClick ?? (() => {})}
      onOpen={handlers.onOpen ?? (() => {})}
      onDragStart={() => {}}
      onLabelClick={() => {}}
      onCancelRun={() => {}}
      onOpenRun={() => {}}
      onShowRetryDetails={() => {}}
    />
  );
  return render(
    reading ? <WeeekReadingContext.Provider value={reading}>{card}</WeeekReadingContext.Provider> : card,
  );
}

const refusedLink = (over: Partial<BoardLink> = {}): BoardLink => ({
  kind: "weeek",
  board_id: 202,
  task_id: 1,
  state: "done",
  conflict: CONFLICT,
  ...over,
});

afterEach(cleanup);

describe("IssueCard WEEEK badge", () => {
  it("shows the badge for an active link with a refused move", () => {
    renderCard(issue(refusedLink()), ACTIVE);
    expect(screen.getByRole("button", { name: new RegExp(t("board.badge.refused")) })).toBeTruthy();
  });

  it("opens the card window on press, without selecting the card", () => {
    const onOpen = vi.fn();
    const onClick = vi.fn();
    renderCard(issue(refusedLink()), ACTIVE, { onOpen, onClick });
    fireEvent.click(screen.getByTestId("weeek-refused-badge"));
    expect(onOpen).toHaveBeenCalledTimes(1);
    expect(onClick).not.toHaveBeenCalled();
  });

  it("has no badge for an active link without a conflict", () => {
    renderCard(issue(refusedLink({ conflict: undefined })), ACTIVE);
    expect(screen.queryByTestId("weeek-refused-badge")).toBeNull();
  });

  it("has no badge for a link of a previous board, even with a conflict block left", () => {
    renderCard(issue(refusedLink({ board_id: 7 })), ACTIVE);
    expect(screen.queryByTestId("weeek-refused-badge")).toBeNull();
  });

  it("has no badge while the shared reading is unknown", () => {
    renderCard(issue(refusedLink()), UNKNOWN);
    expect(screen.queryByTestId("weeek-refused-badge")).toBeNull();
  });

  it("has no badge on a board that has no WEEEK reading at all", () => {
    renderCard(issue(refusedLink()), null);
    expect(screen.queryByTestId("weeek-refused-badge")).toBeNull();
  });
});
