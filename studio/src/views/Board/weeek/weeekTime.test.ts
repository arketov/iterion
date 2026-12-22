import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { passDurationMs, passDurationText, relativeUntil, relativeWhen } from "./weeekTime";

// Clock skew must not produce nonsense (spec/screens.md, "Время, часы и порядок ответов").

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-11-27T12:00:00.000Z"));
});
afterEach(() => {
  vi.useRealTimers();
});

describe("the clock rules", () => {
  it("shows a time in the future as 'just now'", () => {
    expect(relativeWhen("2026-11-27T12:05:00.000Z")).toBe("just now");
  });

  it("shows a past time relative to the browser's clock", () => {
    expect(relativeWhen("2026-11-27T11:58:00.000Z")).toBe("2m ago");
  });

  it("shows a pause already in the past as 'now', and a future one relatively", () => {
    expect(relativeUntil("2026-11-27T11:00:00.000Z")).toBe("now");
    expect(relativeUntil("2026-11-27T12:04:00.000Z")).toBe("in 4m");
  });

  it("shows an unparsable time as it came", () => {
    expect(relativeWhen("garbage")).toBe("garbage");
    expect(relativeUntil("garbage")).toBe("garbage");
  });

  it("takes the pass duration as finished minus started", () => {
    expect(passDurationMs("2026-11-27T11:59:00.000Z", "2026-11-27T11:59:12.000Z")).toBe(12_000);
    expect(passDurationText("2026-11-27T11:59:00.000Z", "2026-11-27T11:59:12.000Z")).toBe("12s");
  });

  it("calls a reversed or unparsable pass 'duration unknown'", () => {
    expect(passDurationMs("2026-11-27T11:59:30.000Z", "2026-11-27T11:59:12.000Z")).toBeNull();
    expect(passDurationText("2026-11-27T11:59:30.000Z", "2026-11-27T11:59:12.000Z")).toBe("duration unknown");
    expect(passDurationText("x", "y")).toBe("duration unknown");
    expect(passDurationText(undefined, undefined)).toBe("duration unknown");
  });
});
