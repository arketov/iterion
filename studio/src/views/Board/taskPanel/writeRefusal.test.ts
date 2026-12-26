import { describe, expect, it } from "vitest";

import { ApiError } from "@/api/client";

import { describeWriteRefusal, loadErrorText } from "./writeRefusal";

// ApiError as the transport builds it: `detail` is the server's own text
// (`{"error": …}`), empty when the body had none.
const refusal = (status: number, detail = "", errorCode?: string) =>
  new ApiError(status, `API error ${status}: ${detail}`, errorCode, detail);

// One row of task-panel.md, "Показ отказов записи", per case; the first
// matching row wins, specific statuses and codes before the general rows.
describe("describeWriteRefusal — the one table for a refused write", () => {
  it.each([
    ["403 with the server's text", refusal(403, "viewers cannot write"), "message", "viewers cannot write"],
    ["403 without text", refusal(403), "message", "You do not have permission to change this issue."],
    ["404 on a write is the deleted state", refusal(404, "not found"), "deleted", "This issue was deleted"],
    ["409 with text", refusal(409, "issue changed under you"), "message", "issue changed under you"],
    [
      "409 without text falls to the 4xx-without-text row",
      refusal(409),
      "message",
      "Could not save: the server rejected the request (HTTP 409).",
    ],
    [
      "503 native_store_busy on a write",
      refusal(503, "internal server error", "native_store_busy"),
      "message",
      "The board storage is busy. Nothing was saved — try again.",
    ],
    ["other 503", refusal(503, "unavailable", "something_else"), "message", "Could not save: server error."],
    ["500", refusal(500, "boom"), "message", "Could not save: server error."],
    ["502 is a server error here (the pull-request block shows its own text)", refusal(502, "forge said no"), "message", "Could not save: server error."],
    ["other 4xx with text, as is", refusal(400, "blockers: cycle detected"), "message", "blockers: cycle detected"],
    [
      "other 4xx without text",
      refusal(422),
      "message",
      "Could not save: the server rejected the request (HTTP 422).",
    ],
    ["the network is unreachable", new TypeError("Failed to fetch"), "message", "Could not reach the server."],
  ])("%s", (_name, err, kind, message) => {
    expect(describeWriteRefusal(err)).toEqual({ kind, message });
  });

  it("says the comment may have been saved when the storage is busy on a comment", () => {
    expect(
      describeWriteRefusal(refusal(503, "x", "native_store_busy"), { comment: true }),
    ).toEqual({
      kind: "message",
      message:
        "The board storage is busy. The comment may have been saved — check the feed before sending again.",
    });
  });

  it("keeps the comment wording for the busy row only", () => {
    expect(describeWriteRefusal(refusal(500), { comment: true }).message).toBe(
      "Could not save: server error.",
    );
  });
});

// screens/run-actions.md, "Отказы": where a run action differs from a write.
describe("describeWriteRefusal — a run action", () => {
  const busy = refusal(503, "x", "native_store_busy");

  it.each([
    [
      "404 on a route that names the run",
      refusal(404, "run not found"),
      "run",
      "This run could not be found. It may have been deleted.",
    ],
    ["404 on a task route, with the server's text", refusal(404, "no such ticket"), "task", "no such ticket"],
    [
      "404 on a task route without text",
      refusal(404),
      "task",
      "Could not save: the server rejected the request (HTTP 404).",
    ],
    [
      "busy storage on a run route",
      busy,
      "run",
      "The board storage is busy. Part of the action may already be done — check the task and try again.",
    ],
    [
      "busy storage on a task route",
      busy,
      "task",
      "The board storage is busy. Part of the action may already be done — check the task and try again.",
    ],
    ["403 as the server said it", refusal(403, "viewers cannot write"), "task", "viewers cannot write"],
    ["409 as the server said it", refusal(409, "run is still active"), "task", "run is still active"],
  ] as const)("%s, never the deleted state", (_name, err, action, message) => {
    expect(describeWriteRefusal(err, { action })).toEqual({ kind: "message", message });
  });
});

describe("loadErrorText", () => {
  it("quotes the server's text, else the HTTP status", () => {
    expect(loadErrorText(refusal(500, "disk full"))).toBe("disk full");
    expect(loadErrorText(refusal(500))).toBe("HTTP 500");
  });
});
