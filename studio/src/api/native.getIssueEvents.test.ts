import { beforeEach, describe, expect, it, vi } from "vitest";

import { getIssueEvents } from "./native";

const client = vi.hoisted(() => ({ apiRequest: vi.fn() }));
vi.mock("./client", () => client);

const event = (seq: number, type: string) => ({
  seq,
  timestamp: "2026-07-13T10:00:00Z",
  type,
  issue_id: "native:aaaa",
});

describe("getIssueEvents (issue-events-api.md, client part)", () => {
  beforeEach(() => {
    vi.resetAllMocks();
  });

  it("reads the whole journal from GET /issues/{id}/events with the id encoded, no query string", async () => {
    client.apiRequest.mockResolvedValue({ events: [] });
    await getIssueEvents("native:aaaa");
    expect(client.apiRequest).toHaveBeenCalledTimes(1);
    expect(client.apiRequest.mock.calls[0]?.[0]).toBe("/api/v1/native/issues/native%3Aaaaa/events");
    expect(client.apiRequest.mock.calls[0]?.[1]).toBeUndefined();
  });

  it("returns the events in the order of the response, not sorted by seq or timestamp", async () => {
    const events = [event(7, "issue_created"), event(2, "issue_state_changed"), event(2, "issue_state_changed")];
    client.apiRequest.mockResolvedValue({ events });
    expect(await getIssueEvents("native:aaaa")).toEqual(events);
  });

  it("keeps an event of a kind it does not know (the feed ignores it)", async () => {
    const events = [event(1, "some_future_kind")];
    client.apiRequest.mockResolvedValue({ events });
    expect(await getIssueEvents("native:aaaa")).toEqual(events);
  });

  it("takes a missing or null events array as an empty journal", async () => {
    client.apiRequest.mockResolvedValue({ events: null });
    expect(await getIssueEvents("native:aaaa")).toEqual([]);
    client.apiRequest.mockResolvedValue({});
    expect(await getIssueEvents("native:aaaa")).toEqual([]);
  });

  it("passes a refusal on to the caller", async () => {
    client.apiRequest.mockRejectedValue(new Error("API error 404"));
    await expect(getIssueEvents("native:aaaa")).rejects.toThrow("API error 404");
  });
});
