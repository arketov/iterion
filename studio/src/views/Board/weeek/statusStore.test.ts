import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from "vitest";

import { ApiError } from "@/api/client";
import { WeeekUnsupportedError, type WeeekBinding, type WeeekStateDocument } from "@/api/weeek";
import {
  POLL_MIN_GAP_MS,
  POLL_PERIOD_MS,
  WeeekStatusStore,
  type StatusDeps,
} from "./statusStore";

// C7 — polling: not more often than every 10 s, 15 s by default, paused on a
// hidden tab, doubled on failures, the form-independent shared reading.
// C8 — order of answers: a late poll never rolls back the answer to an action.
// C1 (part) — a 404 without a code is "unsupported" on the first read and a
// stale reading afterwards.

function doc(health = "ok", extra: Partial<WeeekBinding> = {}): WeeekStateDocument {
  return {
    token_set: true,
    binding: {
      project_id: 1,
      import_rules: [],
      assignee_filter: true,
      assignee_members: [],
      status_map: [],
      tag_map: [],
      mark_completed_on_done: false,
      close_on_completed: true,
      comments_from_weeek: false,
      comments_to_weeek: false,
      interval_seconds: 120,
      enabled: health !== "disabled",
      health,
      failure_streak: 0,
      cards_with_conflict: 0,
      created_at: "2026-11-27T10:00:00.000Z",
      updated_at: "2026-11-27T10:00:00.000Z",
      ...extra,
    },
  };
}

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (v: T) => void;
  reject: (e: unknown) => void;
}
function deferred<T>(): Deferred<T> {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

let hidden = false;
let fetchState: Mock<(key: string) => Promise<WeeekStateDocument>>;

function makeStore(): WeeekStatusStore {
  const deps: StatusDeps = {
    fetchState: (k) => fetchState(k),
    now: () => Date.now(),
    isHidden: () => hidden,
    setTimer: (fn, ms) => setTimeout(fn, ms),
    clearTimer: (h) => clearTimeout(h as ReturnType<typeof setTimeout>),
  };
  return new WeeekStatusStore(deps);
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-11-27T12:00:00.000Z"));
  hidden = false;
  fetchState = vi.fn<(key: string) => Promise<WeeekStateDocument>>();
});
afterEach(() => {
  vi.useRealTimers();
});

async function started(key = "team-1", options: { poll?: boolean } = { poll: true }) {
  const store = makeStore();
  store.attach(key);
  if (options.poll) store.setPolling(true);
  await vi.advanceTimersByTimeAsync(0);
  return store;
}

describe("polling period (C7)", () => {
  it("reads once on attach and then every 15 s from the end of the previous read", async () => {
    fetchState.mockResolvedValue(doc());
    await started();
    expect(fetchState).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS - 1);
    expect(fetchState).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(fetchState).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS);
    expect(fetchState).toHaveBeenCalledTimes(3);
  });

  it("measures the period from the END of a slow read, not its start", async () => {
    const slow = deferred<WeeekStateDocument>();
    fetchState.mockReturnValueOnce(Promise.resolve(doc())).mockReturnValueOnce(slow.promise);
    await started();
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS);
    expect(fetchState).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(8_000); // the second read is still running
    slow.resolve(doc());
    await vi.advanceTimersByTimeAsync(0);
    fetchState.mockResolvedValue(doc());
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS - 1);
    expect(fetchState).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1);
    expect(fetchState).toHaveBeenCalledTimes(3);
  });

  it("never schedules a poll closer than 10 s to the previous read", async () => {
    fetchState.mockResolvedValue(doc());
    const store = await started();
    expect(store.nextDelay()).toBeGreaterThanOrEqual(POLL_MIN_GAP_MS);
    for (let i = 0; i < 12; i++) {
      fetchState.mockRejectedValueOnce(new TypeError("net"));
      await vi.advanceTimersByTimeAsync(60_000);
      expect(store.nextDelay()).toBeGreaterThanOrEqual(POLL_MIN_GAP_MS);
    }
  });

  it("does not poll when polling is off (the chip and badges read once)", async () => {
    fetchState.mockResolvedValue(doc());
    await started("team-1", { poll: false });
    await vi.advanceTimersByTimeAsync(5 * 60_000);
    expect(fetchState).toHaveBeenCalledTimes(1);
  });

  it("doubles the period after failures (30, 60, ceiling 60 s) and returns to 15 s after a good read", async () => {
    fetchState.mockResolvedValueOnce(doc());
    const store = await started();
    fetchState.mockRejectedValue(new TypeError("net"));
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS); // poll 2 fails
    expect(store.nextDelay()).toBe(30_000);
    await vi.advanceTimersByTimeAsync(29_999);
    expect(fetchState).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1); // poll 3 fails
    expect(fetchState).toHaveBeenCalledTimes(3);
    expect(store.nextDelay()).toBe(60_000);
    await vi.advanceTimersByTimeAsync(60_000); // poll 4 fails
    expect(fetchState).toHaveBeenCalledTimes(4);
    expect(store.nextDelay()).toBe(60_000);
    fetchState.mockResolvedValue(doc());
    await vi.advanceTimersByTimeAsync(60_000); // poll 5 succeeds
    expect(fetchState).toHaveBeenCalledTimes(5);
    expect(store.nextDelay()).toBe(POLL_PERIOD_MS);
  });
});

describe("a hidden tab (C7)", () => {
  it("does not poll while hidden and reads at once on return when the last read is older than 10 s", async () => {
    fetchState.mockResolvedValue(doc());
    const store = await started();
    hidden = true;
    store.visibilityChanged();
    await vi.advanceTimersByTimeAsync(10 * 60_000);
    expect(fetchState).toHaveBeenCalledTimes(1);
    hidden = false;
    store.visibilityChanged();
    await vi.advanceTimersByTimeAsync(0);
    expect(fetchState).toHaveBeenCalledTimes(2);
  });

  it("waits out the 10 s floor when the tab returns sooner than that", async () => {
    fetchState.mockResolvedValue(doc());
    const store = await started();
    hidden = true;
    store.visibilityChanged();
    await vi.advanceTimersByTimeAsync(3_000);
    hidden = false;
    store.visibilityChanged();
    await vi.advanceTimersByTimeAsync(0);
    expect(fetchState).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(POLL_MIN_GAP_MS - 3_000);
    expect(fetchState).toHaveBeenCalledTimes(2);
  });

  it("does not start a timer for a tab that is hidden when a read ends", async () => {
    hidden = true;
    fetchState.mockResolvedValue(doc());
    await started();
    await vi.advanceTimersByTimeAsync(5 * 60_000);
    expect(fetchState).toHaveBeenCalledTimes(1);
  });
});

describe("an operator request pauses the poll (C7)", () => {
  it("skips the poll while a request runs and re-arms when it ends", async () => {
    fetchState.mockResolvedValue(doc());
    const store = await started();
    const op = deferred<WeeekStateDocument>();
    const running = store.operate(() => op.promise);
    await vi.advanceTimersByTimeAsync(5 * POLL_PERIOD_MS);
    expect(fetchState).toHaveBeenCalledTimes(1);
    op.resolve(doc("waiting"));
    await running;
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS);
    expect(fetchState).toHaveBeenCalledTimes(2);
  });

  it("takes the document of the operator's answer without a separate read", async () => {
    fetchState.mockResolvedValue(doc("disabled"));
    const store = await started();
    const res = await store.operate(async () => doc("waiting"));
    expect(res.ok).toBe(true);
    expect(store.getSnapshot().doc?.binding?.health).toBe("waiting");
    expect(fetchState).toHaveBeenCalledTimes(1);
  });
});

describe("order of answers (C8)", () => {
  it("a poll started before an action and answering after it does not roll the action's document back", async () => {
    fetchState.mockResolvedValueOnce(doc("disabled"));
    const store = await started("team-1", { poll: false });
    const latePoll = deferred<WeeekStateDocument>();
    fetchState.mockReturnValueOnce(latePoll.promise);
    const polling = store.read();
    // The action starts AFTER the poll and answers before it.
    await store.operate(async () => doc("waiting"));
    expect(store.getSnapshot().doc?.binding?.health).toBe("waiting");
    latePoll.resolve(doc("disabled")); // the stale answer arrives last
    await polling;
    expect(store.getSnapshot().doc?.binding?.health).toBe("waiting");
  });

  it("an action's answer that started earlier does not replace a later poll's document", async () => {
    fetchState.mockResolvedValueOnce(doc("disabled"));
    const store = await started("team-1", { poll: false });
    const slowAction = deferred<WeeekStateDocument>();
    const running = store.operate(() => slowAction.promise);
    fetchState.mockResolvedValueOnce(doc("ok"));
    await store.read(); // started later, answers first
    expect(store.getSnapshot().doc?.binding?.health).toBe("ok");
    slowAction.resolve(doc("waiting"));
    await running;
    expect(store.getSnapshot().doc?.binding?.health).toBe("ok");
  });

  it("keeps the same document reference when an identical document arrives", async () => {
    fetchState.mockResolvedValue(doc());
    const store = await started();
    const first = store.getSnapshot().doc;
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS);
    expect(fetchState).toHaveBeenCalledTimes(2);
    expect(store.getSnapshot().doc).toBe(first);
  });

  it("delivers a changed document", async () => {
    fetchState.mockResolvedValueOnce(doc("ok"));
    const store = await started();
    const first = store.getSnapshot().doc;
    fetchState.mockResolvedValue(doc("pass_error"));
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS);
    expect(store.getSnapshot().doc).not.toBe(first);
    expect(store.getSnapshot().doc?.binding?.health).toBe("pass_error");
  });
});

describe("the first read and failures (C1, C7)", () => {
  it("a 404 without a code on the first read is 'unsupported' and is never polled", async () => {
    fetchState.mockRejectedValue(new WeeekUnsupportedError(new ApiError(404, "API error 404: no such API endpoint")));
    const store = await started();
    expect(store.getSnapshot().phase).toBe("unsupported");
    await vi.advanceTimersByTimeAsync(10 * 60_000);
    expect(fetchState).toHaveBeenCalledTimes(1);
  });

  it("the same 404 after a good read is a stale reading that keeps the document", async () => {
    fetchState.mockResolvedValueOnce(doc());
    const store = await started();
    fetchState.mockRejectedValue(new WeeekUnsupportedError(new ApiError(404, "API error 404: no such API endpoint")));
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS);
    const snap = store.getSnapshot();
    expect(snap.phase).toBe("ready");
    expect(snap.stale).toBe(true);
    expect(snap.doc?.binding?.health).toBe("ok");
    // and the reading is not lost: the next good read clears the flag
    fetchState.mockResolvedValue(doc());
    await vi.advanceTimersByTimeAsync(30_000);
    expect(store.getSnapshot().stale).toBe(false);
  });

  it("a failed first read is phase error with its failure, and 'read' retries it", async () => {
    fetchState.mockRejectedValueOnce(new ApiError(503, "API error 503: x", "store_unavailable"));
    const store = await started();
    expect(store.getSnapshot().phase).toBe("error");
    expect(store.getSnapshot().failure).toMatchObject({ kind: "http", status: 503, code: "store_unavailable" });
    await vi.advanceTimersByTimeAsync(5 * 60_000);
    expect(fetchState).toHaveBeenCalledTimes(1);
    fetchState.mockResolvedValueOnce(doc());
    await store.read();
    expect(store.getSnapshot().phase).toBe("ready");
  });

  it("a network failure on the first read is phase error", async () => {
    fetchState.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    const store = await started();
    expect(store.getSnapshot()).toMatchObject({ phase: "error", failure: { kind: "network" } });
  });

  it("a 403 after a good read is phase error, not a stale reading (the team is gone)", async () => {
    fetchState.mockResolvedValueOnce(doc());
    const store = await started();
    fetchState.mockRejectedValue(new ApiError(403, "API error 403: not a member"));
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS);
    expect(store.getSnapshot().phase).toBe("error");
  });

  it("any other failure after a good read keeps the documents and marks the reading stale", async () => {
    fetchState.mockResolvedValueOnce(doc("ok"));
    const store = await started();
    fetchState.mockRejectedValue(new TypeError("Failed to fetch"));
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS);
    expect(store.getSnapshot()).toMatchObject({ phase: "ready", stale: true });
    expect(store.getSnapshot().doc?.binding?.health).toBe("ok");
    expect(store.getSnapshot().lastOkAt).not.toBeNull();
  });
});

describe("the binding disappearing (S2) and a role lowered (S3)", () => {
  it("flags 'removed elsewhere' when the binding vanishes under a page that showed it", async () => {
    fetchState.mockResolvedValueOnce(doc());
    const store = await started();
    fetchState.mockResolvedValue({ token_set: true, binding: null });
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS);
    expect(store.getSnapshot().removedElsewhere).toBe(true);
    fetchState.mockResolvedValue(doc());
    await vi.advanceTimersByTimeAsync(POLL_PERIOD_MS);
    expect(store.getSnapshot().removedElsewhere).toBe(false);
  });

  it("does not flag the operator's own removal (R10)", async () => {
    fetchState.mockResolvedValueOnce(doc());
    const store = await started();
    fetchState.mockResolvedValue({ token_set: false, binding: null });
    await store.operate(async () => undefined, { removesBinding: true });
    await vi.advanceTimersByTimeAsync(0);
    expect(store.getSnapshot().doc?.binding).toBeNull();
    expect(store.getSnapshot().removedElsewhere).toBe(false);
  });

  it("a 403 on a writing request lowers the page to read-only and rereads", async () => {
    fetchState.mockResolvedValue(doc());
    const store = await started();
    const res = await store.operate(async () => {
      throw new ApiError(403, "API error 403: admin or owner required");
    });
    expect(res.ok).toBe(false);
    expect(store.getSnapshot().forbiddenOnWrite).toBe(true);
    await vi.advanceTimersByTimeAsync(0);
    expect(fetchState).toHaveBeenCalledTimes(2);
  });

  it("rereads at once after a request that got no answer, and after binding_exists / binding_not_found", async () => {
    fetchState.mockResolvedValue(doc());
    const store = await started();
    await store.operate(async () => {
      throw new TypeError("Failed to fetch");
    });
    await vi.advanceTimersByTimeAsync(0);
    expect(fetchState).toHaveBeenCalledTimes(2);
    await store.operate(async () => {
      throw new ApiError(409, "API error 409: exists", "binding_exists");
    });
    await vi.advanceTimersByTimeAsync(0);
    expect(fetchState).toHaveBeenCalledTimes(3);
    await store.operate(async () => {
      throw new ApiError(404, "API error 404: none", "binding_not_found");
    });
    await vi.advanceTimersByTimeAsync(0);
    expect(fetchState).toHaveBeenCalledTimes(4);
  });

  it("does not reread after an ordinary coded refusal", async () => {
    fetchState.mockResolvedValue(doc());
    const store = await started();
    const res = await store.operate(async () => {
      throw new ApiError(422, "API error 422: no", "token_rejected");
    });
    await vi.advanceTimersByTimeAsync(0);
    expect(res).toMatchObject({ ok: false, failure: { kind: "http", code: "token_rejected" } });
    expect(fetchState).toHaveBeenCalledTimes(1);
  });
});

describe("a change of team (edges of the life cycle)", () => {
  it("drops the previous team's reading and never shows it for the new key", async () => {
    fetchState.mockResolvedValueOnce(doc("ok"));
    const store = await started("team-a");
    expect(store.getSnapshot().doc).not.toBeNull();
    const pending = deferred<WeeekStateDocument>();
    fetchState.mockReturnValueOnce(pending.promise);
    store.attach("team-b");
    expect(store.getSnapshot()).toMatchObject({ key: "team-b", phase: "loading", doc: null });
    expect(fetchState).toHaveBeenLastCalledWith("team-b");
  });

  it("ignores a late answer of the previous team", async () => {
    const late = deferred<WeeekStateDocument>();
    fetchState.mockReturnValueOnce(late.promise);
    const store = makeStore();
    store.attach("team-a");
    fetchState.mockReturnValueOnce(new Promise(() => {}));
    store.attach("team-b");
    late.resolve(doc("ok"));
    await vi.advanceTimersByTimeAsync(0);
    expect(store.getSnapshot()).toMatchObject({ key: "team-b", doc: null, phase: "loading" });
  });

  it("goes idle with no key and reads nothing", async () => {
    const store = makeStore();
    store.attach(null);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(store.getSnapshot().phase).toBe("idle");
    expect(fetchState).not.toHaveBeenCalled();
  });

  it("refuses an operator request without a key", async () => {
    const store = makeStore();
    store.attach(null);
    const res = await store.operate(async () => doc());
    expect(res.ok).toBe(false);
  });
});

describe("the store notifies subscribers", () => {
  it("calls a subscriber on a change and stops after unsubscribe", async () => {
    fetchState.mockResolvedValue(doc());
    const store = makeStore();
    const listener = vi.fn();
    const off = store.subscribe(listener);
    store.attach("t");
    await vi.advanceTimersByTimeAsync(0);
    expect(listener).toHaveBeenCalled();
    off();
    listener.mockClear();
    store.attach("other");
    expect(listener).not.toHaveBeenCalled();
  });
});
