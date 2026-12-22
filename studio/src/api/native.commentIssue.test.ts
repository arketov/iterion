import { beforeEach, describe, expect, it, vi } from "vitest";

import { commentIssue } from "./native";

const client = vi.hoisted(() => ({ apiRequest: vi.fn() }));
vi.mock("./client", () => client);

describe("commentIssue (comments-api.md, client part)", () => {
  beforeEach(() => {
    vi.resetAllMocks();
  });

  it("posts to /issues/{id}/comments with the id encoded and a body with the `body` field alone, text as typed", async () => {
    client.apiRequest.mockResolvedValue({ id: "native:aaaa" });
    await commentIssue("native:aaaa", "  /revi  now\n");
    expect(client.apiRequest).toHaveBeenCalledTimes(1);
    const [path, init] = client.apiRequest.mock.calls[0] as [string, RequestInit];
    expect(path).toBe("/api/v1/native/issues/native%3Aaaaa/comments");
    expect(init.method).toBe("POST");
    expect(JSON.parse(init.body as string)).toEqual({ body: "  /revi  now\n" });
  });
});
