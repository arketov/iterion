// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { NativeBoard, NativeIssue } from "@/api/native";
import {
  answerDraftSignature,
  readAnswerDraft,
  resetAnswerDrafts,
} from "@/components/Runs/conversation/answerDrafts";

import { ActivityTab } from "./ActivityTab";
import { PanelContext, type FeedMemory, type PanelContextValue } from "./panelContext";

// The answer form of a run waiting for a human, in the Activity tab, with the
// REAL form (activity-tab.md, "Форма ответа"): what the operator typed is not
// reset by a poll, a tab switch or another issue, and is dropped when the run
// leaves the wait.

const runs = vi.hoisted(() => ({
  getRun: vi.fn(),
  getRunWorkflow: vi.fn(),
  resumeRun: vi.fn(),
  getRunChildren: vi.fn(),
  discardRunBranch: vi.fn(),
}));
vi.mock("@/api/runs", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/runs")>()),
  getRun: (...a: unknown[]) => runs.getRun(...a),
  getRunWorkflow: (...a: unknown[]) => runs.getRunWorkflow(...a),
  resumeRun: (...a: unknown[]) => runs.resumeRun(...a),
  getRunChildren: (...a: unknown[]) => runs.getRunChildren(...a),
  discardRunBranch: (...a: unknown[]) => runs.discardRunBranch(...a),
}));
vi.mock("@/store/document", () => ({
  useDocumentStore: (sel: (s: { currentSource: string | null }) => unknown) =>
    sel({ currentSource: "some-other-bot.bot" }),
}));
vi.mock("@/store/run", () => ({
  useRunStore: (sel: (s: Record<string, unknown>) => unknown) =>
    sel({
      setRunStatus: vi.fn(),
      requestWsReconnect: vi.fn(),
      applySnapshot: vi.fn(),
      resyncEventsAfterResume: vi.fn(),
    }),
}));
vi.mock("@/components/Runs/BranchDiffModal", () => ({ default: () => null }));

const board = { states: [{ name: "review" }], fields: [] } as unknown as NativeBoard;
const issue = (over: Partial<NativeIssue> = {}): NativeIssue => ({
  id: "native:aaaa",
  title: "Fix the login",
  state: "review",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  last_run_id: "run-1",
  runs: [{ run_id: "run-1", at: "2026-07-13T10:05:00Z" }],
  ...over,
});

const pausedAt = (nodeId: string, questions?: Record<string, unknown>) => ({
  run: {
    id: "run-1",
    status: "paused_waiting_human",
    checkpoint: {
      node_id: nodeId,
      interaction_id: `run-1_${nodeId}`,
      ...(questions ? { interaction_questions: questions } : {}),
    },
  },
  executions: [],
  last_seq: 0,
});
const finished = { run: { id: "run-1", status: "finished", checkpoint: {} }, executions: [], last_seq: 0 };

const schema = {
  nodes: [
    {
      id: "confirm",
      output_schema: [{ name: "environment", type: "string", enum_values: ["staging", "production"] }],
    },
    {
      id: "other",
      output_schema: [{ name: "environment", type: "string", enum_values: ["staging", "production"] }],
    },
    {
      id: "verdict",
      output_schema: [
        { name: "approved", type: "bool" },
        { name: "notes", type: "string" },
      ],
    },
  ],
  stale_hash: false,
};

// The answer form's own text box: the comment field is a text box too.
const answerBox = async (): Promise<HTMLElement> => {
  const form = await waitFor(() => {
    const f = document.querySelector<HTMLElement>("[data-run-answer]");
    if (!f) throw new Error("the answer form is not on screen yet");
    return f;
  });
  return within(form).findByRole("textbox");
};

const client = () => new QueryClient({ defaultOptions: { queries: { retry: false } } });

function harness(qc: QueryClient, memory: { current: FeedMemory | null }) {
  const refreshNow = vi.fn();
  const tree = (data: NativeIssue) => {
    const value = {
      issue: data,
      board,
      boardIssues: [],
      deleted: false,
      assigneeOptions: [],
      write: vi.fn(),
      setActionError: vi.fn(),
      openIssue: vi.fn(),
      card: null,
      cardRunId: null,
      currentRunId: data.last_run_id ?? "",
      currentRun: null,
      currentRunMissing: false,
      currentRunReadAt: 0,
      showActivity: vi.fn(),
      refreshSignal: 0,
      changeColumn: vi.fn(),
      events: [],
      eventsLoaded: true,
      eventsFailed: false,
      refreshNow,
      resolveRelated: () => ({ kind: "pending" as const }),
      watchRelated: vi.fn(),
      feedMemory: memory,
      pollingStopped: false,
      sendComment: vi.fn(),
    } satisfies PanelContextValue;
    return (
      <QueryClientProvider client={qc}>
        <PanelContext.Provider value={value}>
          <ActivityTab focusAnswer={false} onAnswerFocused={() => {}} />
        </PanelContext.Provider>
      </QueryClientProvider>
    );
  };
  return { refreshNow, tree };
}

const staging = () => screen.findByRole("radio", { name: /staging/i }) as Promise<HTMLInputElement>;
const poll = (qc: QueryClient) => qc.refetchQueries({ queryKey: ["board-last-run", "run-1"] });

beforeEach(() => {
  resetAnswerDrafts();
  runs.getRun.mockReset().mockImplementation(() => Promise.resolve(pausedAt("confirm")));
  runs.getRunWorkflow.mockReset().mockResolvedValue(schema);
  runs.resumeRun.mockReset().mockResolvedValue({ run_id: "run-1", status: "running" });
  runs.getRunChildren.mockReset().mockResolvedValue([]);
});
afterEach(cleanup);

describe("the answer form in the Activity tab", () => {
  it("keeps the operator's choice through several polls, also when the checkpoint carries no questions", async () => {
    const qc = client();
    const { tree } = harness(qc, { current: null });
    const { rerender } = render(tree(issue()));
    fireEvent.click(await staging());
    await waitFor(async () => expect((await staging()).checked).toBe(true));
    for (let i = 0; i < 3; i++) {
      const before = runs.getRun.mock.calls.length;
      await poll(qc);
      expect(runs.getRun.mock.calls.length).toBeGreaterThan(before);
      // A new issue object each time: the tab is re-rendered by the poll too.
      rerender(tree(issue({ updated_at: `2026-07-13T10:0${i}:00Z` })));
      expect((await staging()).checked).toBe(true);
    }
  });

  it("keeps the choice when the poll returns the same questions again", async () => {
    runs.getRun.mockImplementation(() => Promise.resolve(pausedAt("confirm", { q: "which environment?" })));
    const qc = client();
    const { tree } = harness(qc, { current: null });
    const { rerender } = render(tree(issue()));
    fireEvent.click(await staging());
    await poll(qc);
    rerender(tree(issue()));
    expect((await staging()).checked).toBe(true);
  });

  it("keeps the choice when the tab is left and shown again (the form is mounted anew)", async () => {
    const memory = { current: null as FeedMemory | null };
    const qc = client();
    const first = render(harness(qc, memory).tree(issue()));
    fireEvent.click(await staging());
    await waitFor(async () => expect((await staging()).checked).toBe(true));
    first.unmount();
    render(harness(client(), memory).tree(issue()));
    expect((await staging()).checked).toBe(true);
  });

  it("keeps the choice for the same run after the panel moved to another issue and back", async () => {
    const memory = { current: null as FeedMemory | null };
    const first = render(harness(client(), memory).tree(issue()));
    fireEvent.click(await staging());
    await waitFor(async () => expect((await staging()).checked).toBe(true));
    first.unmount();
    const other = render(harness(client(), memory).tree(issue({ id: "native:bbbb", last_run_id: "", runs: [] })));
    other.unmount();
    render(harness(client(), memory).tree(issue()));
    expect((await staging()).checked).toBe(true);
  });

  it("starts clean when the run stops on a new pause (another node)", async () => {
    const qc = client();
    const { tree } = harness(qc, { current: null });
    const { rerender } = render(tree(issue()));
    fireEvent.click(await staging());
    await waitFor(async () => expect((await staging()).checked).toBe(true));
    runs.getRun.mockImplementation(() => Promise.resolve(pausedAt("other")));
    await poll(qc);
    rerender(tree(issue()));
    await waitFor(async () => expect((await staging()).checked).toBe(false));
  });

  it("starts clean when the questions of the same node change", async () => {
    runs.getRun.mockImplementation(() => Promise.resolve(pausedAt("confirm", { q: "first?" })));
    const qc = client();
    const { tree } = harness(qc, { current: null });
    const { rerender } = render(tree(issue()));
    fireEvent.click(await staging());
    await waitFor(async () => expect((await staging()).checked).toBe(true));
    runs.getRun.mockImplementation(() => Promise.resolve(pausedAt("confirm", { q: "second?" })));
    await poll(qc);
    rerender(tree(issue()));
    await waitFor(async () => expect((await staging()).checked).toBe(false));
  });

  it("forgets what was typed once the run leaves the wait (answered elsewhere, continued, cancelled)", async () => {
    const qc = client();
    const { tree } = harness(qc, { current: null });
    const { rerender } = render(tree(issue()));
    fireEvent.click(await staging());
    await waitFor(async () => expect((await staging()).checked).toBe(true));
    const signature = answerDraftSignature("confirm", {});
    expect(readAnswerDraft("run-1", signature)).toBeTruthy();
    runs.getRun.mockImplementation(() => Promise.resolve(finished));
    await poll(qc);
    rerender(tree(issue()));
    await waitFor(() => expect(screen.queryByText("⏸ Awaiting input")).toBeNull());
    expect(readAnswerDraft("run-1", signature)).toBeUndefined();
  });

  it("reads the run, the issue and its events at once after a successful answer", async () => {
    runs.getRun.mockImplementation(() => Promise.resolve(pausedAt("verdict")));
    const qc = client();
    const { tree, refreshNow } = harness(qc, { current: null });
    render(tree(issue()));
    fireEvent.change(await answerBox(), { target: { value: "looks fine" } });
    const before = runs.getRun.mock.calls.length;
    fireEvent.click(await screen.findByRole("button", { name: "Reject" }));
    await waitFor(() => expect(runs.resumeRun).toHaveBeenCalledWith("run-1", expect.objectContaining({
      answers: { approved: false, notes: "looks fine" },
    })));
    await waitFor(() => expect(refreshNow).toHaveBeenCalled());
    await waitFor(() => expect(runs.getRun.mock.calls.length).toBeGreaterThan(before));
  });

  it("keeps what was typed, and shows the form's error, when the answer is refused", async () => {
    runs.getRun.mockImplementation(() => Promise.resolve(pausedAt("verdict")));
    runs.resumeRun.mockRejectedValueOnce(new Error("resume failed"));
    const qc = client();
    const { tree, refreshNow } = harness(qc, { current: null });
    render(tree(issue()));
    fireEvent.change(await answerBox(), { target: { value: "keep me" } });
    fireEvent.click(await screen.findByRole("button", { name: "Reject" }));
    await waitFor(() => expect(runs.resumeRun).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByRole("alert")).toBeTruthy());
    expect(((await answerBox()) as HTMLTextAreaElement).value).toBe("keep me");
    expect(refreshNow).not.toHaveBeenCalled();
  });
});
