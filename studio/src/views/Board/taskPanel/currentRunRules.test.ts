import { describe, expect, it } from "vitest";

import type { NativeIssue } from "@/api/native";

import { buildFeed, type FeedEntry } from "./activityFeed";
import {
  currentRunIdOf,
  currentRunOutcome,
  runCostText,
  runDurationText,
} from "./currentRunRules";

const issue = (partial: Partial<NativeIssue> = {}): NativeIssue => ({
  id: "native:aaaa",
  title: "T",
  state: "review",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...partial,
});

describe("currentRunIdOf — which run the panel shows", () => {
  it("takes the card's current_run_id over the pointer", () => {
    expect(currentRunIdOf(issue({ last_run_id: "run-1" }), "run-2")).toBe("run-2");
  });

  it("takes the pointer before the card answers and when it answers none", () => {
    expect(currentRunIdOf(issue({ last_run_id: "run-1" }), null)).toBe("run-1");
    expect(currentRunIdOf(issue({ last_run_id: "run-1" }), "")).toBe("run-1");
  });

  it("never picks a run from the history", () => {
    const i = issue({ runs: [{ run_id: "run-1", at: "2026-07-13T10:05:00Z" }] });
    expect(currentRunIdOf(i, null)).toBe("");
    expect(currentRunIdOf(i, "")).toBe("");
  });
});

describe("currentRunOutcome — one source for status, code and error", () => {
  const own = issue({
    last_run_id: "run-1",
    last_run_status: "failed",
    last_run_error: "from the task",
    last_run_error_code: "tool_failed",
  });
  const record = (status: string) => ({
    status: status as "failed",
    error: "from the record",
    failure_code: "TIMEOUT",
  });
  const fromTask = { status: "failed", error: "from the task", failureCode: "tool_failed" };

  it.each(["finished", "failed", "failed_resumable", "cancelled"])(
    "keeps the task's fields for the pointer run while its record is %s",
    (status) => {
      expect(currentRunOutcome(own, "run-1", record(status))).toEqual(fromTask);
    },
  );

  it("keeps the task's fields while the record is not loaded", () => {
    expect(currentRunOutcome(own, "run-1", null)).toEqual(fromTask);
  });

  it.each(["running", "queued", "paused_waiting_human", "paused_operator", "a_new_status"])(
    "takes all three from a %s record",
    (status) => {
      expect(currentRunOutcome(own, "run-1", record(status))).toEqual({
        status,
        error: "from the record",
        failureCode: "TIMEOUT",
      });
    },
  );

  it("reads only the record for a run that is not the pointer's", () => {
    expect(currentRunOutcome(own, "run-2", record("finished"))?.error).toBe("from the record");
    expect(currentRunOutcome(own, "run-2", null)).toBeNull();
  });

  it("has nothing to show without a current run, or without a record and a status", () => {
    expect(currentRunOutcome(issue(), "", null)).toBeNull();
    expect(currentRunOutcome(issue({ last_run_id: "run-1" }), "run-1", null)).toBeNull();
  });
});

describe("runCostText — the cost of this run alone", () => {
  it("shows '—' without a checkpoint or a cost, and never '$0'", () => {
    expect(runCostText(undefined)).toBe("—");
    expect(runCostText({})).toBe("—");
    expect(runCostText({ budget_cost_usd: 0, cost_usd_total: 0 })).toBe("—");
  });

  it("prefers budget_cost_usd, else cost_usd_total", () => {
    expect(runCostText({ budget_cost_usd: 0.0042, cost_usd_total: 7 })).toBe("$0.0042");
    expect(runCostText({ cost_usd_total: 12.4 })).toBe("$12.40");
    expect(runCostText({ budget_cost_usd: 0, cost_usd_total: 0.25 })).toBe("$0.250");
  });

  it("says '<$0.0001' for a smaller amount", () => {
    expect(runCostText({ budget_cost_usd: 0.00002 })).toBe("<$0.0001");
  });
});

describe("runDurationText — the time without pauses", () => {
  const now = Date.parse("2026-12-26T14:33:00Z");
  const start = "2026-12-26T14:32:00Z";

  it("shows the base, '—' when there is none", () => {
    expect(runDurationText({ status: "finished", active_duration_ms: 3_912_000 }, now)).toBe("1h05m12s");
    expect(runDurationText({ status: "finished", active_duration_ms: 0 }, now)).toBe("—");
  });

  it("takes the open window of a running run when it is larger than the base", () => {
    const run = { status: "running" as const, current_run_start: start };
    expect(runDurationText({ ...run, active_duration_ms: 0 }, now)).toBe("1m00s");
    expect(runDurationText({ ...run, active_duration_ms: 90_000 }, now)).toBe("1m30s");
  });

  it("ignores the window of a run that is not running, and a clock behind the start", () => {
    expect(
      runDurationText({ status: "paused_operator", active_duration_ms: 5000, current_run_start: start }, now),
    ).toBe("5s");
    expect(
      runDurationText(
        { status: "running", active_duration_ms: 750, current_run_start: "2026-12-26T15:00:00Z" },
        now,
      ),
    ).toBe("750ms");
  });
});

describe("buildFeed — a current run that 'runs' does not record", () => {
  const runsOf = (feed: FeedEntry[]) =>
    feed.flatMap((e) => (e.kind === "run" ? [{ runId: e.runId, time: e.time, workdir: e.workdir }] : []));
  const recorded = { run_id: "run-1", at: "2026-07-13T10:05:00Z", workdir: "/wt/1" };

  it("gets one more entry, last, without a time or a worktree", () => {
    const feed = buildFeed({
      issue: issue({ last_run_id: "run-1", last_workdir: "/wt/1", runs: [recorded] }),
      events: [],
      currentRunId: "run-2",
    });
    expect(runsOf(feed)).toEqual([
      { runId: "run-1", time: recorded.at, workdir: "/wt/1" },
      { runId: "run-2", time: null, workdir: "" },
    ]);
    expect(feed[feed.length - 1]?.key).toBe("run:run-2");
  });

  it("stands after the pointer's entry of a task without 'runs'", () => {
    const feed = buildFeed({
      issue: issue({ last_run_id: "run-1", last_workdir: "/wt/1" }),
      events: [],
      currentRunId: "run-2",
    });
    expect(runsOf(feed)).toEqual([
      { runId: "run-1", time: null, workdir: "/wt/1" },
      { runId: "run-2", time: null, workdir: "" },
    ]);
  });

  it("is not added twice when an entry names it, and keeps its identity once recorded", () => {
    const pointer = buildFeed({
      issue: issue({ last_run_id: "run-1" }),
      events: [],
      currentRunId: "run-1",
    });
    expect(runsOf(pointer)).toHaveLength(1);
    const later = buildFeed({ issue: issue({ runs: [recorded] }), events: [], currentRunId: "run-1" });
    expect(runsOf(later)).toHaveLength(1);
    expect(later.some((e) => e.key === "run:run-1" && e.time === recorded.at)).toBe(true);
  });
});
