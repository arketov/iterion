// @vitest-environment jsdom
//
// «Open in editor» from the run header (ТС-5.34, ТС-5.36). The server records
// a run's file as an absolute path; the open route names a file under the
// project folder by its path relative to it. The header makes the same
// reduction before it navigates, so the editor tab and the address carry the
// name the route will answer with and `from` stays in the address. A path
// outside the project folder stays absolute.
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const store: Record<string, unknown> = {};
const setLocation = vi.hoisted(() => vi.fn());

vi.mock("wouter", () => ({
  useLocation: () => ["/", setLocation],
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
vi.mock("./ForkDialog", () => ({ default: () => <div /> }));
vi.mock("./RewindDialog", () => ({ default: () => <div /> }));
vi.mock("./ResumeDialog", () => ({ default: () => <div /> }));
vi.mock("./RunShellPanel", () => ({ default: () => <div /> }));
vi.mock("./runHeader/AssistantWatchBadge", () => ({ default: () => <div /> }));
vi.mock("./runHeader/BackendsUsedRow", () => ({ default: () => <div /> }));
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

function runWithFile(filePath: string) {
  return {
    id: "run-7",
    status: "finished",
    name: "Demo run",
    workflow_name: "wf",
    file_path: filePath,
    created_at: new Date().toISOString(),
  } as unknown as RunHeaderType;
}

function jump(filePath: string) {
  render(<RunHeader run={runWithFile(filePath)} active={false} wsState="open" />);
  fireEvent.click(screen.getByTitle(`Open ${filePath} in the editor`));
}

describe("Open in editor from the run header", () => {
  beforeEach(() => {
    for (const k of Object.keys(store)) delete store[k];
    store.requestWsReconnect = vi.fn();
    store.applySnapshot = vi.fn();
    store.resultLinks = [];
    setLocation.mockClear();
  });
  afterEach(cleanup);

  it("names the file by its path relative to the project folder and keeps from in the address", () => {
    store.info = { mode: "local", work_dir: "/home/me/proj" };
    jump("/home/me/proj/bots/flow.bot");
    expect(setLocation).toHaveBeenCalledWith("/editor?file=bots%2Fflow.bot&from=run-7");
  });

  it("reduces a Windows path whose drive letter is in another case", () => {
    store.info = { mode: "local", work_dir: "C:\\Users\\Me\\Proj" };
    jump("c:/users/me/proj/bots/flow.bot");
    expect(setLocation).toHaveBeenCalledWith("/editor?file=bots%2Fflow.bot&from=run-7");
  });

  it("keeps a path outside the project folder absolute, with from in the address", () => {
    store.info = { mode: "local", work_dir: "/home/me/proj" };
    jump("/elsewhere/flow.bot");
    expect(setLocation).toHaveBeenCalledWith("/editor?file=%2Felsewhere%2Fflow.bot&from=run-7");
  });

  it("keeps the recorded path when the server told no project folder", () => {
    store.info = { mode: "cloud" };
    jump("/home/me/proj/bots/flow.bot");
    expect(setLocation).toHaveBeenCalledWith("/editor?file=%2Fhome%2Fme%2Fproj%2Fbots%2Fflow.bot&from=run-7");
  });
});
