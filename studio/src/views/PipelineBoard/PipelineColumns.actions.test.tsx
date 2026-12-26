// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/api/client";
import type { PipelineBoard, PipelineBoardCard } from "@/api/pipelineBoards";
import { WORKFLOW_SOURCE_CHANGED_ERROR_CODE } from "@/api/runs/lifecycle";

// How the /pipelines board runs the shared card actions: it re-reads the board
// after a success and shows a refusal above it.
const { markReadyMock, resumeRunMock } = vi.hoisted(() => ({
  markReadyMock: vi.fn(),
  resumeRunMock: vi.fn(),
}));
vi.mock("@/api/pipelineBoards", () => ({ markPipelineTaskReady: markReadyMock }));
vi.mock("@/api/runs", () => ({ resumeRun: resumeRunMock }));
vi.mock("@/store/bots", () => ({
  useBotsStore: (sel: (s: unknown) => unknown) =>
    sel({ bots: [], fetch: () => Promise.resolve() }),
}));
vi.mock("@/store/ui", () => ({
  useUIStore: (sel: (s: { addToast: () => void }) => unknown) =>
    sel({ addToast: vi.fn() }),
}));

import { PipelineColumns } from "./PipelineColumns";

function board(partial: Partial<PipelineBoardCard>): PipelineBoard {
  return {
    columns: [],
    cards: [
      {
        id: "c",
        kind: "run",
        column_id: "needs_attention",
        title: "Card",
        issue_id: "iss-1",
        run_id: "r1",
        executed_nodes: 0,
        total_nodes: 0,
        tree_executed_nodes: 0,
        tree_total_nodes: 0,
        created_at: "2026-07-14T09:00:00Z",
        updated_at: "2026-07-14T10:00:00Z",
        ...partial,
      },
    ],
    concurrency: { enabled: false, max: 0, active: 0, waiting: 0 },
  };
}

beforeEach(() => {
  markReadyMock.mockReset();
  resumeRunMock.mockReset();
});
afterEach(cleanup);

describe("PipelineColumns card actions", () => {
  it("restages the ticket on Retry and re-reads the board", async () => {
    markReadyMock.mockResolvedValue(undefined);
    const onRefetch = vi.fn();
    render(
      <PipelineColumns
        board={board({ status: "failed", failed: true })}
        onRefetch={onRefetch}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "Retry: Card" }));

    await waitFor(() => expect(onRefetch).toHaveBeenCalledOnce());
    expect(markReadyMock).toHaveBeenCalledWith("iss-1", true);
  });

  it("shows a refused Retry above the board without re-reading it", async () => {
    markReadyMock.mockRejectedValue(new Error("the ticket has no bot"));
    const onRefetch = vi.fn();
    render(
      <PipelineColumns
        board={board({ status: "failed", failed: true })}
        onRefetch={onRefetch}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "Retry: Card" }));

    expect(await screen.findByText(/the ticket has no bot/)).toBeTruthy();
    expect(onRefetch).not.toHaveBeenCalled();
  });

  it("re-reads the board once, after the confirmed force-resume", async () => {
    resumeRunMock
      .mockRejectedValueOnce(
        new ApiError(400, "refused", WORKFLOW_SOURCE_CHANGED_ERROR_CODE),
      )
      .mockResolvedValueOnce({ run_id: "r1", status: "running" });
    const onRefetch = vi.fn();
    render(
      <PipelineColumns
        board={board({ column_id: "in_progress", status: "paused_operator" })}
        onRefetch={onRefetch}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "Resume: Card" }));
    const force = await screen.findByRole("button", {
      name: "Resume with updated workflow",
    });
    expect(onRefetch).not.toHaveBeenCalled();
    fireEvent.click(force);

    await waitFor(() => expect(onRefetch).toHaveBeenCalledOnce());
    expect(resumeRunMock).toHaveBeenNthCalledWith(2, "r1", { force: true });
  });
});
