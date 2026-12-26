import { describe, expect, it } from "vitest";

import type { LaunchFailure, NativeIssue } from "@/api/native";

import {
  attemptsText,
  hookRowLines,
  launchRows,
  nextAttemptAt,
  refusalRowLines,
  retryLaunchMode,
  type LaunchRow,
} from "./didNotStartRules";
import { gaveUpCurrent } from "./RunState";

// The rules of the "Did not start" block
// (docs/features/board-panel-run-actions/screens/did-not-start.md).

const failure = (at: string, over: Partial<LaunchFailure> = {}): LaunchFailure => ({
  at,
  hook: "after_create",
  exit_code: 128,
  error: "hook after_create: exit status 128",
  ...over,
});

const issue = (over: Partial<NativeIssue> = {}): NativeIssue => ({
  id: "native:aaaa",
  title: "Fix the login",
  state: "blocked",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...over,
});

const summary = (rows: LaunchRow[]) =>
  rows.map((r) => ({ kind: r.kind, attempts: r.attempts, time: r.time }));

describe("launchRows — groups of identical refusals", () => {
  it("makes one row of three identical refusals, with the time of the third", () => {
    const rows = launchRows(
      issue({
        launch_failures: [
          failure("2026-12-26T10:00:00Z", { stderr: "first" }),
          failure("2026-12-26T11:00:00Z", { stderr: "second" }),
          failure("2026-12-26T12:00:00Z", { stderr: "third", run_id: "run-3" }),
        ],
      }),
    );
    expect(summary(rows)).toEqual([
      { kind: "hooks", attempts: 3, time: "2026-12-26T12:00:00Z" },
    ]);
    expect(rows[0]).toMatchObject({ last: { stderr: "third", run_id: "run-3" } });
  });

  it.each([
    ["another exit code", { exit_code: 1 }],
    ["another hook", { hook: "before_run" }],
    ["another error, by one character", { error: "hook after_create: exit status 128 " }],
  ])("keeps %s in its own row", (_, over) => {
    const rows = launchRows(
      issue({
        launch_failures: [
          failure("2026-12-26T10:00:00Z"),
          failure("2026-12-26T11:00:00Z", over),
        ],
      }),
    );
    expect(rows).toHaveLength(2);
  });

  it("tells an absent exit code from exit code 0", () => {
    const rows = launchRows(
      issue({
        launch_failures: [
          failure("2026-12-26T10:00:00Z", { exit_code: undefined }),
          failure("2026-12-26T11:00:00Z", { exit_code: 0 }),
        ],
      }),
    );
    expect(rows).toHaveLength(2);
    expect(new Set(rows.map((r) => r.key)).size).toBe(2);
  });

  it("takes the record that stands later in the list, whatever its time", () => {
    const [row] = launchRows(
      issue({
        launch_failures: [
          failure("2026-12-26T12:00:00Z", { stderr: "earlier in the list" }),
          failure("2026-12-26T11:00:00Z", { stderr: "later in the list" }),
        ],
      }),
    );
    expect(row).toMatchObject({
      time: "2026-12-26T11:00:00Z",
      last: { stderr: "later in the list" },
    });
  });

  it("counts the records the task keeps: 20 after 25 refusals", () => {
    const rows = launchRows(
      issue({
        launch_failures: Array.from({ length: 20 }, (_, i) =>
          failure(`2026-12-26T10:${String(i).padStart(2, "0")}:00Z`),
        ),
      }),
    );
    expect(attemptsText(rows[0]!.attempts)).toBe("20 attempts");
    expect(attemptsText(1)).toBe("1 attempt");
  });
});

describe("launchRows — order", () => {
  const refusal = { attempts: 3, last_at: "2026-12-26T12:00:00Z" };

  it("puts the service refusal between the hook groups by time", () => {
    const rows = launchRows(
      issue({
        launch_failures: [
          failure("2026-12-26T11:00:00Z"),
          failure("2026-12-26T13:00:00Z", { hook: "before_run" }),
        ],
        launch_refusal: refusal,
      }),
    );
    expect(rows.map((r) => r.time)).toEqual([
      "2026-12-26T13:00:00Z",
      "2026-12-26T12:00:00Z",
      "2026-12-26T11:00:00Z",
    ]);
    expect(rows[1]).toMatchObject({ kind: "refusal", attempts: 3 });
  });

  it("at equal times leads with the service refusal, then the group standing later", () => {
    const at = "2026-12-26T12:00:00Z";
    const rows = launchRows(
      issue({
        launch_failures: [failure(at), failure(at, { hook: "before_run" })],
        launch_refusal: refusal,
      }),
    );
    expect(rows.map((r) => (r.kind === "refusal" ? "refusal" : r.last.hook))).toEqual([
      "refusal",
      "before_run",
      "after_create",
    ]);
  });

  it("puts a row with a zero or unreadable time last and shows no time on it", () => {
    const rows = launchRows(
      issue({
        launch_failures: [
          failure("0001-01-01T00:00:00Z", { hook: "zero" }),
          failure("2026-12-26T11:00:00Z"),
        ],
        launch_refusal: { attempts: 1, last_at: "" },
      }),
    );
    expect(rows.map((r) => r.time)).toEqual(["2026-12-26T11:00:00Z", null, null]);
    expect(rows[1]?.kind).toBe("refusal");
  });

  it("is empty for a task with neither", () => {
    expect(launchRows(issue())).toEqual([]);
  });
});

describe("visible lines", () => {
  const ten = Array.from({ length: 10 }, (_, i) => `line ${i + 1}`).join("\n");

  it("shows the last three lines of stderr", () => {
    expect(hookRowLines({ stderr: ten, error: "boom" })).toEqual(["line 8", "line 9", "line 10"]);
  });

  it("skips blank lines and reads CRLF endings", () => {
    expect(hookRowLines({ stderr: "a\r\n   \r\nb\r\n\r\nc\r\n\r\n", error: "boom" })).toEqual([
      "a",
      "b",
      "c",
    ]);
  });

  it.each([undefined, "", "  \n \r\n"])(
    "shows the first three lines of the error when stderr is %j",
    (stderr) => {
      expect(hookRowLines({ stderr, error: "one\n\ntwo\nthree\nfour" })).toEqual([
        "one",
        "two",
        "three",
      ]);
    },
  );

  it("shows fewer lines when there are fewer, none when there are none", () => {
    expect(hookRowLines({ error: "only" })).toEqual(["only"]);
    expect(hookRowLines({ error: "  " })).toEqual([]);
    expect(refusalRowLines(undefined)).toEqual([]);
    expect(refusalRowLines("1\n2\n3\n4\n5")).toEqual(["1", "2", "3"]);
  });
});

describe("nextAttemptAt — 'Next attempt not before'", () => {
  const now = Date.parse("2026-12-26T12:00:00Z");
  const later = "2026-12-26T12:10:00Z";
  const waiting = (over: Partial<NativeIssue> = {}) =>
    issue({
      state: "ready",
      bot: "implement",
      launch_refusal: { attempts: 3, last_at: "2026-12-26T11:55:00Z", not_before: later },
      ...over,
    });

  it("names the time while the cloud dispatcher still launches by itself", () => {
    expect(nextAttemptAt(waiting(), false, now)).toBe(later);
  });

  it.each([
    ["the card left ready", waiting({ state: "blocked" }), false, now],
    ["the card names no bot", waiting({ bot: undefined }), false, now],
    ["the time has passed", waiting(), false, Date.parse(later)],
    ["the dispatcher gave up", waiting(), true, now],
    [
      "not_before is the zero time",
      waiting({
        launch_refusal: {
          attempts: 1,
          last_at: "2026-12-26T11:55:00Z",
          not_before: "0001-01-01T00:00:00Z",
        },
      }),
      false,
      now,
    ],
    [
      "not_before is absent",
      waiting({ launch_refusal: { attempts: 1, last_at: "2026-12-26T11:55:00Z" } }),
      false,
      now,
    ],
  ])("names none when %s", (_, task, gaveUp, at) => {
    expect(nextAttemptAt(task, gaveUp, at)).toBeNull();
  });
});

describe("retryLaunchMode", () => {
  it("retries a queued task at once, a given-up one through 'ready', others not at all", () => {
    expect(retryLaunchMode(true, false)).toBe("queue");
    expect(retryLaunchMode(true, true)).toBe("queue");
    expect(retryLaunchMode(false, true)).toBe("ready");
    expect(retryLaunchMode(false, false)).toBeNull();
  });
});

describe("gaveUpCurrent — a give-up of attempts that never became a run", () => {
  const stamped = (runId: string) =>
    issue({
      gave_up: { state: "blocked", run_id: runId },
      launch_failures: [
        failure("2026-12-26T10:00:00Z", { run_id: "attempt-1" }),
        failure("2026-12-26T11:00:00Z", { run_id: "attempt-2" }),
      ],
    });

  it("is current when it names the newest refusal, with no run at all", () => {
    expect(gaveUpCurrent(stamped("attempt-2"), "")).toBe(true);
  });

  it("is not for an older refusal or another run", () => {
    expect(gaveUpCurrent(stamped("attempt-1"), "")).toBe(false);
    expect(gaveUpCurrent(stamped("run-other"), "run-9")).toBe(false);
  });
});
