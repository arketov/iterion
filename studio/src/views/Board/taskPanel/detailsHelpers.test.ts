// @vitest-environment jsdom
import { describe, expect, it } from "vitest";

import type { NativeIssue } from "@/api/native";

import { fromLocalInput, toLocalInput } from "./fields";
import { sameIssueRef } from "./Relations";
import { gaveUpCurrent } from "./RunState";

const issue = (partial: Partial<NativeIssue> = {}): NativeIssue => ({
  id: "native:aaaa",
  title: "T",
  state: "review",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...partial,
});

describe("gaveUpCurrent — 'Dispatcher gave up'", () => {
  it("is current while the card sits in the column the stamp wrote and the stamp names the current run", () => {
    const i = issue({ state: "blocked", gave_up: { state: "blocked", run_id: "run-1", attempts: 3 } });
    expect(gaveUpCurrent(i, "run-1")).toBe(true);
  });

  it("is current for a launch give-up whatever the current run", () => {
    expect(gaveUpCurrent(issue({ state: "blocked", gave_up: { state: "blocked", launch: true } }), "run-9")).toBe(true);
  });

  it("is stale once the card moved on or another run is current", () => {
    expect(gaveUpCurrent(issue({ state: "ready", gave_up: { state: "blocked", launch: true } }), "")).toBe(false);
    expect(
      gaveUpCurrent(issue({ state: "blocked", gave_up: { state: "blocked", run_id: "run-1" } }), "run-2"),
    ).toBe(false);
    // A stamp that names no run is not matched by the absence of a current one.
    expect(gaveUpCurrent(issue({ state: "blocked", gave_up: { state: "blocked", run_id: "" } }), "")).toBe(false);
    expect(gaveUpCurrent(issue(), "run-1")).toBe(false);
  });
});

describe("sameIssueRef — a blocker is a full id or a bare uuid", () => {
  it("matches both spellings of one issue and nothing else", () => {
    expect(sameIssueRef("native:1234", "native:1234")).toBe(true);
    expect(sameIssueRef("1234", "native:1234")).toBe(true);
    expect(sameIssueRef("12345", "native:1234")).toBe(false);
    expect(sameIssueRef("native:9999", "native:1234")).toBe(false);
  });
});

describe("the date field reads the browser's local time (ОВ-10)", () => {
  it("sends the typed local time as the same moment in UTC (…:00Z)", () => {
    const expected = new Date(2026, 6, 15, 10, 30).toISOString().replace(".000Z", "Z");
    expect(fromLocalInput("2026-07-15T10:30")).toBe(expected);
    expect(expected.endsWith(":00Z")).toBe(true);
  });

  it("shows a stored UTC moment in local time with minute precision, and reads it back unchanged", () => {
    const stored = "2026-07-15T08:30:00Z";
    const shown = toLocalInput(stored);
    expect(shown).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/);
    expect(fromLocalInput(shown)).toBe(stored);
  });

  it("treats a non-date as empty or invalid", () => {
    expect(toLocalInput(undefined)).toBe("");
    expect(toLocalInput("not a date")).toBe("");
    expect(fromLocalInput("")).toBeNull();
  });
});
