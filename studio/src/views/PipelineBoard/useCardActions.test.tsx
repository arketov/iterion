// @vitest-environment jsdom
import { cleanup, renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/api/client";
import { WORKFLOW_SOURCE_CHANGED_ERROR_CODE } from "@/api/runs/lifecycle";
import type { ConfirmOptions } from "@/hooks/useConfirm";

// Mocked at the transport, so each case checks the request that leaves the
// studio: path, method and body.
const { apiRequestMock } = vi.hoisted(() => ({ apiRequestMock: vi.fn() }));
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  apiRequest: apiRequestMock,
}));

import { useCardActions, type ActionCard } from "./useCardActions";

const card: ActionCard = {
  kind: "run",
  column_id: "needs_attention",
  issue_id: "native:1",
  run_id: "r1",
};

const TASKS = "/api/v1/pipeline-board/tasks/native%3A1";

// A board stand-in: records the order of questions and requests, and keeps
// what the action ended with.
function setup(answer = true) {
  const log: string[] = [];
  const outcomes: Promise<unknown>[] = [];
  const confirm = vi.fn(async (options: ConfirmOptions) => {
    log.push(`ask ${options.title}`);
    return answer;
  });
  const { result } = renderHook(() =>
    useCardActions({
      confirm,
      execute: (action) => {
        const outcome = action((request) => {
          log.push("send");
          return request();
        });
        outcomes.push(outcome);
        return outcome.catch(() => {});
      },
    }),
  );
  return { actions: result.current, confirm, log, outcomes };
}

type Action = keyof ReturnType<typeof setup>["actions"];

async function press(
  s: ReturnType<typeof setup>,
  name: Action,
  on: ActionCard = card,
) {
  s.actions[name](on);
  // Let the dialog's answer and the requests settle.
  await new Promise((resolve) => setTimeout(resolve, 0));
}

function text(node: ReactNode): string {
  const host = document.createElement("div");
  host.innerHTML = renderToStaticMarkup(<>{node}</>);
  return host.textContent ?? "";
}

function paragraphs(node: ReactNode): string[] {
  const host = document.createElement("div");
  host.innerHTML = renderToStaticMarkup(<>{node}</>);
  return [...host.querySelectorAll("p, li")].map((el) => el.textContent ?? "");
}

beforeEach(() => {
  apiRequestMock.mockReset();
  apiRequestMock.mockResolvedValue({});
});
afterEach(cleanup);

describe("useCardActions", () => {
  it.each<[Action, string, RequestInit]>([
    ["onPause", "/api/runs/r1/pause", { method: "POST" }],
    ["onResume", "/api/runs/r1/resume", { method: "POST", body: "{}" }],
    ["onRetry", `${TASKS}/ready`, { method: "POST", body: '{"ready":true}' }],
  ])("%s sends its request without asking", async (name, path, init) => {
    const s = setup();

    await press(s, name);

    expect(s.confirm).not.toHaveBeenCalled();
    expect(apiRequestMock.mock.calls).toEqual([[path, init]]);
    expect(s.log).toEqual(["send"]);
  });

  const confirmed: [Action, string, string, string, RequestInit][] = [
    [
      "onStop",
      "Stop this pipeline?",
      "Stop",
      "/api/runs/r1/cancel",
      { method: "POST" },
    ],
    [
      "onReset",
      "Reset this ticket?",
      "Reset",
      `${TASKS}/reset`,
      { method: "POST", body: '{"fresh":false}' },
    ],
    [
      "onRetryFromZero",
      "Retry from zero?",
      "Retry from zero",
      `${TASKS}/reset`,
      { method: "POST", body: '{"fresh":true}' },
    ],
    [
      "onDelete",
      "Delete this ticket?",
      "Delete",
      TASKS,
      { method: "DELETE" },
    ],
    [
      "onClose",
      "Close this pipeline?",
      "Close",
      `${TASKS}/close`,
      { method: "POST", body: "{}" },
    ],
  ];

  it.each(confirmed)(
    "%s asks first, then sends its request",
    async (name, title, confirmLabel, path, init) => {
      const s = setup();

      await press(s, name);

      expect(s.confirm).toHaveBeenCalledWith(
        expect.objectContaining({
          title,
          confirmLabel,
          confirmVariant: "danger",
        }),
      );
      expect(s.log).toEqual([`ask ${title}`, "send"]);
      expect(apiRequestMock.mock.calls).toEqual([[path, init]]);
    },
  );

  it.each(confirmed)("%s sends nothing when the dialog is cancelled", async (name) => {
    const s = setup(false);

    await press(s, name);

    expect(s.confirm).toHaveBeenCalledOnce();
    expect(apiRequestMock).not.toHaveBeenCalled();
    expect(s.log).not.toContain("send");
  });

  it("words the Stop, Reset and Delete dialogs as before", async () => {
    const s = setup(false);

    await press(s, "onStop");
    await press(s, "onReset");
    await press(s, "onDelete");

    expect(s.confirm.mock.calls.map(([o]) => o.message)).toEqual([
      "The run is cancelled at the next safe boundary and lands in Closed as failed, with its partial work preserved.",
      "The current run (and its sub-runs) are cancelled, then the ticket is restaged to Ready and starts over from zero.",
      "This removes it from the board and cannot be undone.",
    ]);
  });

  it("names the run Retry from zero stops pointing at", async () => {
    const s = setup(false);

    await press(s, "onRetryFromZero");

    expect(paragraphs(s.confirm.mock.calls[0]![0].message)).toEqual([
      "The ticket stops pointing at r1, so the next launch starts from the beginning instead of resuming that checkpoint — whichever process picks the ticket up.",
      "The run itself is kept: its history, artifacts and logs stay readable in the run console. Use Resume from checkpoint instead to continue it.",
    ]);
  });

  it("tells Close about the released slot and the first five waiting cards", async () => {
    const s = setup(false);
    const blocking = Array.from({ length: 7 }, (_, i) => ({
      id: `b${i}`,
      title: `Waiting ${i}`,
    }));

    await press(s, "onClose", { ...card, reserves_slot: true, blocking });

    expect(paragraphs(s.confirm.mock.calls[0]![0].message)).toEqual([
      "Any run still alive under it is cancelled, and the ticket is filed as abandoned. The concurrency slot it holds is released.",
      "7 cards were waiting on this one. They will stay waiting:",
      "Waiting 0",
      "Waiting 1",
      "Waiting 2",
      "Waiting 3",
      "Waiting 4",
      "…and 2 more",
    ]);
  });

  it("says only what applies when Close frees no slot and one card waits", async () => {
    const s = setup(false);

    await press(s, "onClose", {
      ...card,
      blocking: [{ id: "native:9" }],
    });

    const message = s.confirm.mock.calls[0]![0].message;
    expect(text(message)).not.toContain("concurrency slot");
    expect(paragraphs(message).slice(1)).toEqual([
      "1 card was waiting on this one. It will stay waiting:",
      "native:9",
    ]);
  });

  it("asks between the two resume requests when the workflow changed", async () => {
    apiRequestMock.mockRejectedValueOnce(
      new ApiError(400, "refused", WORKFLOW_SOURCE_CHANGED_ERROR_CODE),
    );
    const s = setup();

    await press(s, "onResume");

    expect(s.log).toEqual([
      "send",
      "ask Workflow changed since this run started",
      "send",
    ]);
    expect(s.confirm.mock.calls[0]![0]).toEqual({
      title: "Workflow changed since this run started",
      message:
        "Resume from the saved checkpoint using the current workflow source?",
      confirmLabel: "Resume with updated workflow",
    });
    expect(apiRequestMock.mock.calls.map(([, init]) => init.body)).toEqual([
      "{}",
      '{"force":true}',
    ]);
  });

  it("ends a declined force-resume quietly after the one request", async () => {
    apiRequestMock.mockRejectedValueOnce(
      new ApiError(400, "refused", WORKFLOW_SOURCE_CHANGED_ERROR_CODE),
    );
    const s = setup(false);

    await press(s, "onResume");

    expect(apiRequestMock).toHaveBeenCalledOnce();
    await expect(s.outcomes[0]).resolves.toBeUndefined();
  });

  it("hands a refused request's error to the board", async () => {
    const refusal = new ApiError(409, "run is held by another process");
    apiRequestMock.mockRejectedValueOnce(refusal);
    const s = setup();

    await press(s, "onReset");

    await expect(s.outcomes[0]).rejects.toBe(refusal);
  });
});
