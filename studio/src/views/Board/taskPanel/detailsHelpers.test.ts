// @vitest-environment jsdom
import { describe, expect, it } from "vitest";

import type { NativeIssue } from "@/api/native";

import { fromLocalInput, toLocalInput } from "./fields";
import { sameIssueRef } from "./Relations";
import { gaveUpCurrent, lastRunIdOf, lastRunRecord } from "./RunState";

const issue = (partial: Partial<NativeIssue> = {}): NativeIssue => ({
  id: "native:aaaa",
  title: "T",
  state: "review",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...partial,
});

describe("lastRunRecord — 'Last run result' (FT-9)", () => {
  it("is built from the issue's own fields when it has a last_run_status", () => {
    const rec = lastRunRecord(
      issue({
        last_run_id: "run-1",
        last_run_status: "failed",
        last_run_error: "boom",
        last_run_error_code: "tool_failed",
        last_run_at: "2026-07-13T11:00:00Z",
      }),
      null,
    );
    expect(rec).toMatchObject({
      last_run_id: "run-1",
      last_run_status: "failed",
      last_run_error: "boom",
      last_run_error_code: "tool_failed",
      last_run_at: "2026-07-13T11:00:00Z",
    });
  });

  it("falls back to the run record when last_run_status is empty (a local issue older than the local outcome write)", () => {
    const rec = lastRunRecord(issue({ last_run_id: "run-1" }), {
      id: "run-1",
      status: "failed",
      error: "tool exploded",
      failure_code: "tool_failed",
      finished_at: "2026-07-13T12:00:00Z",
    });
    expect(rec).toEqual({
      last_run_id: "run-1",
      last_run_status: "failed",
      last_run_error: "tool exploded",
      last_run_error_code: "tool_failed",
      last_run_at: "2026-07-13T12:00:00Z",
    });
  });

  it("takes the newest entry of the history when there is no last_run_id", () => {
    const i = issue({
      runs: [
        { run_id: "run-1", at: "2026-07-13T10:00:00Z" },
        { run_id: "run-2", at: "2026-07-13T11:00:00Z" },
      ],
    });
    expect(lastRunIdOf(i)).toBe("run-2");
    expect(lastRunRecord(i, { id: "run-2", status: "cancelled" })?.last_run_status).toBe(
      "cancelled",
    );
  });

  it("is absent without data, without a record, or for a run that is not over", () => {
    expect(lastRunRecord(issue(), null)).toBeNull();
    expect(lastRunRecord(issue({ last_run_id: "run-1" }), null)).toBeNull();
    expect(lastRunRecord(issue({ last_run_id: "run-1" }), { id: "run-1", status: "running" })).toBeNull();
    expect(
      lastRunRecord(issue({ last_run_id: "run-1" }), { id: "run-1", status: "paused_waiting_human" }),
    ).toBeNull();
  });

  it("disappears when the run was resumed, even though the issue's fields still say failed_resumable", () => {
    const i = issue({ last_run_id: "run-1", last_run_status: "failed_resumable" });
    expect(lastRunRecord(i, { id: "run-1", status: "failed_resumable" })).not.toBeNull();
    expect(lastRunRecord(i, { id: "run-1", status: "running" })).toBeNull();
  });

  it("keeps the block built from the fields when the status request failed", () => {
    const i = issue({ last_run_id: "run-1", last_run_status: "failed" });
    expect(lastRunRecord(i, null)?.last_run_status).toBe("failed");
  });

  it("ignores a record of another run", () => {
    expect(lastRunRecord(issue({ last_run_id: "run-1" }), { id: "run-0", status: "failed" })).toBeNull();
  });
});

describe("gaveUpCurrent — 'Dispatcher gave up'", () => {
  it("is current while the card sits in the column the stamp wrote and the stamp names the last run", () => {
    const i = issue({ state: "blocked", last_run_id: "run-1", gave_up: { state: "blocked", run_id: "run-1", attempts: 3 } });
    expect(gaveUpCurrent(i)).toBe(true);
  });

  it("is current for a launch give-up whatever the last run", () => {
    expect(gaveUpCurrent(issue({ state: "blocked", last_run_id: "run-9", gave_up: { state: "blocked", launch: true } }))).toBe(true);
  });

  it("is stale once the card moved on or points at another run", () => {
    expect(gaveUpCurrent(issue({ state: "ready", gave_up: { state: "blocked", launch: true } }))).toBe(false);
    expect(
      gaveUpCurrent(issue({ state: "blocked", last_run_id: "run-2", gave_up: { state: "blocked", run_id: "run-1" } })),
    ).toBe(false);
    expect(gaveUpCurrent(issue())).toBe(false);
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
