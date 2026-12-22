import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  classifyWeeekFailure,
  createWeeekBinding,
  deleteWeeekBinding,
  disableWeeekBinding,
  enableWeeekBinding,
  getWeeekState,
  listWeeekColumns,
  listWeeekMembers,
  listWeeekProjects,
  listWeeekTags,
  putWeeekToken,
  replaceWeeekSettings,
  violationsOf,
  WeeekUnsupportedError,
} from "./weeek";
import { ApiError } from "./client";

// C1 — the client of R1–R3 and R5–R12: paths, methods, bodies; the token only in the
// body of R2; a 404 without a code on R1 is "unsupported"; violations are read;
// unknown fields and enum values are tolerated. C15 (part) — it reaches no route
// outside the weeek-binding family.

type Call = { url: string; init?: RequestInit };
let calls: Call[] = [];

function reply(status: number, body?: unknown) {
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: "",
    headers: new Headers(),
    text: async () => (body === undefined ? "" : JSON.stringify(body)),
    json: async () => body,
  };
}

function mockFetch(status: number, body?: unknown) {
  globalThis.fetch = vi.fn(async (url: string, init?: RequestInit) => {
    calls.push({ url, init });
    return reply(status, body);
  }) as unknown as typeof fetch;
}

const DOC = { token_set: true, binding: null };

beforeEach(() => {
  calls = [];
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("the WEEEK client paths, methods and bodies (R1–R3, R5–R12)", () => {
  it("addresses every route under the team's weeek-binding family with the right method", async () => {
    mockFetch(200, {});
    const settings = {
      project_id: 101,
      import_rules: [{ column_name: "Bugs", state: "inbox" }],
      status_map: [{ state: "backlog", column_name: "Backlog" }],
      tag_map: [{ tag_id: 7, label: "bug" }],
      interval_seconds: 120,
    };
    await getWeeekState("team-1");
    await putWeeekToken("team-1", "synthetic-token-1");
    await listWeeekProjects("team-1");
    await listWeeekColumns("team-1", 101);
    await listWeeekMembers("team-1");
    await listWeeekTags("team-1");
    await createWeeekBinding("team-1", settings);
    await replaceWeeekSettings("team-1", settings);
    await enableWeeekBinding("team-1");
    await disableWeeekBinding("team-1");
    mockFetch(204);
    await deleteWeeekBinding("team-1");

    const seen = calls.map((c) => `${c.init?.method ?? "GET"} ${c.url.replace(/^.*\/api/, "")}`);
    expect(seen).toEqual([
      "GET /teams/team-1/weeek-binding",
      "PUT /teams/team-1/weeek-binding/token",
      "GET /teams/team-1/weeek-binding/projects",
      "GET /teams/team-1/weeek-binding/columns?project_id=101",
      "GET /teams/team-1/weeek-binding/members",
      "GET /teams/team-1/weeek-binding/tags",
      "POST /teams/team-1/weeek-binding",
      "PUT /teams/team-1/weeek-binding",
      "POST /teams/team-1/weeek-binding/enable",
      "POST /teams/team-1/weeek-binding/disable",
      "DELETE /teams/team-1/weeek-binding",
    ]);
  });

  it("encodes the team key in the path and uses the literal local key as is", async () => {
    mockFetch(200, DOC);
    await getWeeekState("a b/c");
    await getWeeekState("local");
    expect(calls[0]!.url).toContain("/teams/a%20b%2Fc/weeek-binding");
    expect(calls[1]!.url).toContain("/teams/local/weeek-binding");
  });

  it("sends the settings of R6 and R7 as given, with ids as JSON numbers", async () => {
    mockFetch(201, DOC);
    const settings = { project_id: 9007199254740991, import_rules: [], interval_seconds: 60 };
    await createWeeekBinding("t", settings);
    const sent = JSON.parse(String(calls[0]!.init!.body)) as typeof settings;
    expect(sent).toEqual(settings);
    expect(typeof sent.project_id).toBe("number");
  });

  it("sends no body on the bodiless routes", async () => {
    mockFetch(200, DOC);
    await enableWeeekBinding("t");
    await disableWeeekBinding("t");
    mockFetch(204);
    await deleteWeeekBinding("t");
    for (const c of calls) expect(c.init?.body).toBeUndefined();
  });

  it("answers an empty list for a list body without its array", async () => {
    mockFetch(200, {});
    expect(await listWeeekProjects("t")).toEqual([]);
    expect(await listWeeekColumns("t", 1)).toEqual({ columns: [], complete: true, unread_boards: [] });
    expect(await listWeeekMembers("t")).toEqual([]);
    expect(await listWeeekTags("t")).toEqual([]);
  });

  it("keeps the unread boards of an incomplete column list (R5)", async () => {
    const body = {
      columns: [{ name: "Ready", duplicate: false, boards: [{ id: 1, name: "Sprint", count: 1 }] }],
      complete: false,
      unread_boards: [{ id: 2, name: "Old", error_code: "weeek_unavailable" }],
    };
    mockFetch(200, body);
    await expect(listWeeekColumns("t", 101)).resolves.toEqual(body);
  });
});

describe("the token (R2) travels in the body only and is never kept", () => {
  it("carries the value in the JSON body of R2 and nowhere else in the request", async () => {
    mockFetch(200, DOC);
    const token = "wk_synthetic_9f3a71c2-not-a-real-token";
    await putWeeekToken("team-1", token);
    const call = calls[0]!;
    expect(call.init?.method).toBe("PUT");
    expect(JSON.parse(String(call.init?.body))).toEqual({ token });
    expect(call.url).not.toContain(token);
    const headers = JSON.stringify([...new Headers(call.init?.headers).entries()]);
    expect(headers).not.toContain(token);
  });

  it("passes the value through untouched: no trimming, no change", async () => {
    mockFetch(200, DOC);
    await putWeeekToken("t", "  spaced-synthetic  ");
    expect(JSON.parse(String(calls[0]!.init?.body))).toEqual({ token: "  spaced-synthetic  " });
  });

  it("never puts the value into the error of a refused token", async () => {
    const token = "wk_synthetic_value_for_error_check";
    mockFetch(422, { error: "WEEEK did not accept the token", error_code: "token_rejected" });
    const err = await putWeeekToken("t", token).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(String((err as Error).message)).not.toContain(token);
    expect(JSON.stringify(classifyWeeekFailure(err))).not.toContain(token);
  });

  it("does not write the value to the browser's storage or the console", async () => {
    const token = "wk_synthetic_storage_probe";
    const log = vi.spyOn(console, "log").mockImplementation(() => {});
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    const store = new Map<string, string>();
    const setItem = vi.fn((k: string, v: string) => void store.set(k, v));
    vi.stubGlobal("localStorage", { getItem: (k: string) => store.get(k) ?? null, setItem, removeItem: vi.fn() });
    vi.stubGlobal("sessionStorage", { getItem: () => null, setItem, removeItem: vi.fn() });
    mockFetch(200, DOC);
    await putWeeekToken("t", token);
    expect(JSON.stringify([...store.entries()])).not.toContain(token);
    for (const spy of [log, warn, error]) {
      expect(JSON.stringify(spy.mock.calls)).not.toContain(token);
    }
  });
});

describe("a 404 without an error_code on R1 means the server has no integration", () => {
  it("throws WeeekUnsupportedError for the shared-code 404", async () => {
    mockFetch(404, { error: "no such API endpoint: /api/teams/t/weeek-binding" });
    const err = await getWeeekState("t").catch((e: unknown) => e);
    expect(err).toBeInstanceOf(WeeekUnsupportedError);
    expect(classifyWeeekFailure(err)).toEqual({ kind: "unsupported" });
  });

  it("keeps a 404 with a code an ordinary coded refusal", async () => {
    mockFetch(404, { error: "unknown team", error_code: "unknown_team" });
    const err = await getWeeekState("other").catch((e: unknown) => e);
    expect(err).not.toBeInstanceOf(WeeekUnsupportedError);
    expect(classifyWeeekFailure(err)).toMatchObject({ kind: "http", status: 404, code: "unknown_team" });
  });

  it("reads 200 with binding null as 'no binding', never as 'unsupported'", async () => {
    mockFetch(200, { token_set: false, binding: null });
    await expect(getWeeekState("t")).resolves.toEqual({ token_set: false, binding: null });
  });

  it("does not treat a 404 without a code on a writing route as 'unsupported'", async () => {
    mockFetch(404, { error: "unknown team x" });
    const err = await enableWeeekBinding("t").catch((e: unknown) => e);
    expect(err).not.toBeInstanceOf(WeeekUnsupportedError);
    expect(classifyWeeekFailure(err)).toMatchObject({ kind: "http", status: 404, code: undefined });
  });
});

describe("failures are told apart by status and error_code", () => {
  const cases: [number, string | undefined, string][] = [
    [403, undefined, "not a member"],
    [409, "binding_exists", "x"],
    [422, "token_rejected", "x"],
    [429, "weeek_rate_limited", "x"],
    [502, "weeek_unavailable", "internal server error"],
    [503, "secrets_unavailable", "internal server error"],
  ];
  it.each(cases)("classifies %i %s", async (status, code, message) => {
    mockFetch(status, { error: message, ...(code ? { error_code: code } : {}) });
    const err = await getWeeekState("t").catch((e: unknown) => e);
    expect(classifyWeeekFailure(err)).toMatchObject({ kind: "http", status, code });
  });

  it("reads retryable off a 5xx body", async () => {
    mockFetch(502, { error: "internal server error", error_code: "weeek_unavailable", retryable: true });
    const err = await getWeeekState("t").catch((e: unknown) => e);
    expect(classifyWeeekFailure(err)).toMatchObject({ retryable: true });
  });

  it("classifies a thrown transport error as a network failure", () => {
    expect(classifyWeeekFailure(new TypeError("Failed to fetch"))).toEqual({
      kind: "network",
      message: "Failed to fetch",
    });
  });
});

describe("validation violations are read from the structured error body", () => {
  it("reads every violation with its code, field and message", async () => {
    mockFetch(400, {
      error: "the settings are invalid: 2 violations",
      error_code: "validation_failed",
      violations: [
        { code: "state_duplicated", field: "mapping[1].state", message: "state repeats" },
        { code: "interval_too_short", field: "interval_seconds", message: "too short" },
      ],
    });
    const err = await createWeeekBinding("t", { project_id: 1 }).catch((e: unknown) => e);
    const failure = classifyWeeekFailure(err);
    expect(failure).toMatchObject({ kind: "http", status: 400, code: "validation_failed" });
    if (failure.kind !== "http") throw new Error("unreachable");
    expect(failure.violations).toEqual([
      { code: "state_duplicated", field: "mapping[1].state", message: "state repeats" },
      { code: "interval_too_short", field: "interval_seconds", message: "too short" },
    ]);
  });

  it("ignores malformed entries and a missing list", () => {
    expect(violationsOf(undefined)).toEqual([]);
    expect(violationsOf({ violations: "nope" })).toEqual([]);
    expect(violationsOf({ violations: [null, 3, { code: "x" }, { code: "a", field: "f" }] })).toEqual([
      { code: "a", field: "f", message: "" },
    ]);
  });
});

describe("unknown fields and enum values are tolerated", () => {
  it("returns a document with fields and readings the client does not know, untouched", async () => {
    const doc = {
      token_set: null,
      future_field: { a: 1 },
      binding: {
        project_id: 101,
        health: "brand_new_reading",
        suspended: { reason: "a_new_reason", since: "2026-11-27T10:00:00.000Z" },
        last_error: { class: "a_new_class", message: "m", at: "2026-11-27T10:00:00.000Z" },
        degraded: {
          rows: [{ list: "status_map", state: "x", column_name: "X", reason: "a_new_degradation", affected: 1 }],
        },
        cards_with_conflict: null,
        status_map: [],
        something_new: true,
      },
    };
    mockFetch(200, doc);
    await expect(getWeeekState("t")).resolves.toEqual(doc);
  });

  it("carries ids up to 2^53-1 as numbers through a read", async () => {
    mockFetch(200, { token_set: true, binding: { project_id: 9007199254740991 } });
    const res = await getWeeekState("t");
    expect(res.binding?.project_id).toBe(9007199254740991);
  });
});

describe("C15 — the client reaches no route outside the weeek-binding family", () => {
  it("every request of every exported operation stays under /teams/{id}/weeek-binding", async () => {
    mockFetch(200, {});
    await getWeeekState("t");
    await putWeeekToken("t", "x");
    await listWeeekProjects("t");
    await listWeeekColumns("t", 1);
    await listWeeekMembers("t");
    await listWeeekTags("t");
    await createWeeekBinding("t", { project_id: 1 });
    await replaceWeeekSettings("t", { project_id: 1 });
    await enableWeeekBinding("t");
    await disableWeeekBinding("t");
    await deleteWeeekBinding("t");
    expect(calls).toHaveLength(11);
    for (const c of calls) expect(c.url).toMatch(/\/api\/teams\/t\/weeek-binding(\/|\?|$)/);
  });
});
