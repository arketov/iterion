// @vitest-environment jsdom
//
// «Open in editor» from a node's detail header (ТС-5.34, ТС-5.36): the run's
// absolute file path is reduced to the path relative to the project folder
// when it lies under it, `node` and `from` stay in the address; a path outside
// the folder stays absolute.
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { ExecutionState } from "@/api/runs";
import { useServerInfoStore } from "@/store/serverInfo";

import { DetailHeader } from "./DetailHeader";

const setLocation = vi.hoisted(() => vi.fn());
vi.mock("wouter", () => ({ useLocation: () => ["/", setLocation] }));
vi.mock("@/lib/runChat/useNodeLabel", () => ({
  useNodeLabel: () => (id: string) => `Label ${id}`,
}));
vi.mock("@/components/ui", async () => ({
  ...await import("@/components/ui/IconButton"),
  ...await import("@/components/ui/CopyButton"),
  ...await import("@/components/ui/StatusBadge"),
  ...await import("@/components/ui/LiveDot"),
  ...await import("@/components/ui/Popover"),
}));
vi.mock("../IRNode", () => ({ iterationColor: () => "var(--color-iteration-0)" }));

const exec: ExecutionState = {
  execution_id: "plan-0", ir_node_id: "plan", branch_id: "root",
  loop_iteration: 0, status: "finished", kind: "llm",
  current_event_seq: 2, first_seq: 1, last_seq: 2,
  started_at: "2026-09-13T10:00:00Z", finished_at: "2026-09-13T10:00:02Z",
};

function jump(filePath: string) {
  render(
    <DetailHeader
      runId="run-7" filePath={filePath} exec={exec} executions={[exec]}
      selectedIteration={0} onSelectIteration={vi.fn()} events={[]}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Open in editor" }));
}

function setWorkDir(workDir: string | undefined) {
  useServerInfoStore.setState({ info: { mode: "local", work_dir: workDir } as never });
}

beforeEach(() => setLocation.mockClear());
afterEach(() => {
  cleanup();
  useServerInfoStore.setState({ info: null });
});

describe("Open in editor from a node's detail header", () => {
  it("names the file by its path relative to the project folder, with node and from", () => {
    setWorkDir("/home/me/proj");
    jump("/home/me/proj/bots/flow.bot");
    expect(setLocation).toHaveBeenCalledWith("/editor?file=bots%2Fflow.bot&node=plan&from=run-7");
  });

  it("reduces a Windows path whose drive letter is in another case", () => {
    setWorkDir("C:\\Users\\Me\\Proj");
    jump("c:\\users\\me\\proj\\bots\\flow.bot");
    expect(setLocation).toHaveBeenCalledWith("/editor?file=bots%2Fflow.bot&node=plan&from=run-7");
  });

  it("keeps a path outside the project folder absolute, with node and from", () => {
    setWorkDir("/home/me/proj");
    jump("/elsewhere/flow.bot");
    expect(setLocation).toHaveBeenCalledWith("/editor?file=%2Felsewhere%2Fflow.bot&node=plan&from=run-7");
  });
});
