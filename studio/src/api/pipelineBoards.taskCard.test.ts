import { afterEach, describe, expect, it, vi } from "vitest";

import { getPipelineTaskCard } from "./pipelineBoards";

afterEach(() => {
  vi.unstubAllGlobals();
});

function stubFetch(body: string, status = 200) {
  const fetch = vi.fn().mockResolvedValue(
    new Response(body, { status, headers: { "Content-Type": "application/json" } }),
  );
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

const card = { kind: "run", column_id: "in_progress", issue_id: "native:aaaa", run_id: "run-1" };

describe("getPipelineTaskCard", () => {
  it("reads one task's card and its current run id", async () => {
    const fetch = stubFetch(JSON.stringify({ card, current_run_id: "run-1", later_field: 1 }));
    await expect(getPipelineTaskCard("native:aaaa")).resolves.toEqual({
      card,
      current_run_id: "run-1",
    });
    expect(String(fetch.mock.calls[0]?.[0])).toContain(
      "/api/v1/pipeline-board/tasks/native%3Aaaaa",
    );
  });

  it("reads an empty current_run_id as no current run", async () => {
    stubFetch(JSON.stringify({ card, current_run_id: "" }));
    await expect(getPipelineTaskCard("native:aaaa")).resolves.toMatchObject({
      current_run_id: "",
    });
  });

  it.each([
    ["a 404 of a server without the route", JSON.stringify({ error: "no such API endpoint" }), 404],
    ["a 405", "", 405],
    ["a 500", JSON.stringify({ error: "boom" }), 500],
    ["a 200 without a card", JSON.stringify({ current_run_id: "run-1" }), 200],
    ["a 200 that is not JSON", "<!doctype html>", 200],
  ])("says the card was not received on %s", async (_name, body, status) => {
    stubFetch(body, status);
    await expect(getPipelineTaskCard("native:aaaa")).rejects.toThrow();
  });
});
