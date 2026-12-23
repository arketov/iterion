// @vitest-environment jsdom
//
// Pause is offered only when the server says this process can deliver it
// (`pausable`): a detached or cloud run is "running" and active in the
// studio's eyes, yet POST /api/runs/{id}/pause would answer 409.
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// The run store is a selector hook; the tests answer every selection
// from one mutable object they reshape per case.
const store: Record<string, unknown> = {};

vi.mock("wouter", () => ({
  useLocation: () => ["/", vi.fn()],
}));
vi.mock("@/api/runs", () => ({
  cancelRun: vi.fn(),
  deleteRun: vi.fn(),
  getRun: vi.fn(),
  loadEvents: vi.fn(),
  pauseRun: vi.fn(),
  renameRun: vi.fn(),
}));
vi.mock("@/hooks/useConfirm", () => ({
  useConfirm: () => ({ confirm: vi.fn(async () => true), dialog: <div /> }),
}));
vi.mock("@/store/run", () => ({
  useRunStore: (select: (s: Record<string, unknown>) => unknown) => select(store),
}));
vi.mock("@/store/serverInfo", () => ({
  useServerInfoStore: (select: (s: Record<string, unknown>) => unknown) => select(store),
}));
// The dialogs and the side rows are heavy or fetch on mount and are
// irrelevant: this is about which action affordances the header offers.
vi.mock("./ForkDialog", () => ({ default: () => <div /> }));
vi.mock("./RewindDialog", () => ({ default: () => <div /> }));
vi.mock("./ResumeDialog", () => ({ default: () => <div /> }));
vi.mock("./RunShellPanel", () => ({ default: () => <div /> }));
vi.mock("./runHeader/AssistantWatchBadge", () => ({ default: () => <div /> }));
vi.mock("./runHeader/BackendsUsedRow", () => ({ default: () => <div /> }));
vi.mock("./runHeader/BotChip", () => ({ default: () => <div /> }));
vi.mock("./runHeader/DeploymentRow", () => ({ default: () => <div /> }));
vi.mock("./runHeader/ErrorHintRow", () => ({ default: () => <div /> }));
vi.mock("./runHeader/FallbacksUsedRow", () => ({ default: () => <div /> }));
vi.mock("./runHeader/FinalizationRow", () => ({ default: () => <div /> }));
vi.mock("./runHeader/ForkedFromRow", () => ({ default: () => <div /> }));
vi.mock("./runHeader/RunChildrenPanel", () => ({ default: () => <div /> }));
vi.mock("./runHeader/NotesRow", () => ({ default: () => <div /> }));
vi.mock("./runHeader/ResultLinksRow", () => ({ default: () => <div /> }));
vi.mock("./runHeader/DeliverablesRow", () => ({ default: () => <div /> }));
vi.mock("./runHeader/RunTagsRow", () => ({ default: () => <div /> }));
vi.mock("./runHeader/RunInformationAccordion", () => ({ default: () => <div /> }));
vi.mock("./runHeader/SourceTicketRow", () => ({ default: () => <div /> }));
vi.mock("@/components/shared/WSStatusDot", () => ({ default: () => <div /> }));

import type { RunHeader as RunHeaderType } from "@/api/runs";

import RunHeader from "./RunHeader";

function runningRun(extra: Partial<RunHeaderType>): RunHeaderType {
  return {
    id: "run-1",
    status: "running",
    name: "Demo run",
    workflow_name: "wf",
    created_at: new Date().toISOString(),
    ...extra,
  } as unknown as RunHeaderType;
}

describe("RunHeader offers Pause only when this server can deliver it", () => {
  beforeEach(() => {
    for (const k of Object.keys(store)) delete store[k];
    store.requestWsReconnect = vi.fn();
    store.applySnapshot = vi.fn();
    store.resultLinks = [];
  });
  afterEach(cleanup);

  it("shows Pause for a running run the server reports pausable", () => {
    render(<RunHeader run={runningRun({ pausable: true })} active wsState="open" />);
    expect(screen.queryByRole("button", { name: "Pause" })).not.toBeNull();
  });

  it("hides Pause for a running, active run that is not pausable (detached / cloud)", () => {
    render(<RunHeader run={runningRun({ pausable: false })} active wsState="open" />);
    expect(screen.queryByRole("button", { name: "Pause" })).toBeNull();
  });

  it("hides Pause when the server sent no pausable flag", () => {
    render(<RunHeader run={runningRun({})} active wsState="open" />);
    expect(screen.queryByRole("button", { name: "Pause" })).toBeNull();
  });
});
