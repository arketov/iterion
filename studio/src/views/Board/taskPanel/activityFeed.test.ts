import { describe, expect, it } from "vitest";

import type { IssueComment, NativeIssue, NativeIssueEvent } from "@/api/native";

import { buildFeed, relatedRefsOf, type FeedEntry } from "./activityFeed";

const issue = (partial: Partial<NativeIssue> = {}): NativeIssue => ({
  id: "native:aaaa",
  title: "Fix the login",
  state: "review",
  created_at: "2026-07-13T10:00:00Z",
  updated_at: "2026-07-13T10:00:00Z",
  ...partial,
});

let seq = 0;
const ev = (
  type: string,
  at: string,
  payload?: Record<string, unknown>,
): NativeIssueEvent => ({
  seq: ++seq,
  timestamp: at,
  type,
  issue_id: "native:aaaa",
  ...(payload ? { payload } : {}),
});

const comment = (id: string, at: string, over: Partial<IssueComment> = {}): IssueComment => ({
  id,
  author: "operator",
  body: `body ${id}`,
  created_at: at,
  ...over,
});

const kinds = (entries: FeedEntry[]) => entries.map((e) => e.kind);

describe("buildFeed — the FT-15 acceptance example", () => {
  // Inbox → Ready → In progress → Review, one run, two comments, a title edit.
  const journal = [
    ev("issue_created", "2026-07-13T10:00:00Z", { state: "inbox", title: "Fix the login" }),
    ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "inbox", to: "ready" }),
    ev("issue_updated", "2026-07-13T10:02:00Z", { fields: ["title"] }),
    ev("issue_state_changed", "2026-07-13T10:03:00Z", { from: "ready", to: "in_progress" }),
    ev("issue_last_run_updated", "2026-07-13T10:03:30Z", { run_id: "run-1" }),
    ev("issue_comment_added", "2026-07-13T10:04:00Z", { id: "c1", author: "operator" }),
    ev("issue_state_changed", "2026-07-13T10:05:00Z", { from: "in_progress", to: "review" }),
  ];
  const data = issue({
    runs: [{ run_id: "run-1", at: "2026-07-13T10:04:30Z" }],
    comments: [
      comment("c1", "2026-07-13T10:04:00Z"),
      comment("c2", "2026-07-13T10:06:00Z"),
    ],
  });

  it("shows the creation, three column changes, the run and two comments in time order, with no title edit", () => {
    const feed = buildFeed({ issue: data, events: journal });
    expect(kinds(feed)).toEqual([
      "created",
      "moved",
      "moved",
      "comment",
      "run",
      "moved",
      "comment",
    ]);
    expect(feed.filter((e) => e.kind === "moved")).toHaveLength(3);
  });

  it("takes the creation from the first issue_created event, with its column, and ignores later ones", () => {
    const feed = buildFeed({
      issue: data,
      events: [...journal, ev("issue_created", "2026-07-14T10:00:00Z", { state: "ready" })],
    });
    expect(feed[0]).toMatchObject({ kind: "created", time: "2026-07-13T10:00:00Z", state: "inbox" });
    expect(feed.filter((e) => e.kind === "created")).toHaveLength(1);
  });

  it("puts the creation first whatever the times are", () => {
    const feed = buildFeed({
      issue: data,
      events: [ev("issue_state_changed", "2020-01-01T00:00:00Z", { from: "a", to: "b" }), ...journal],
    });
    expect(feed[0]?.kind).toBe("created");
  });
});

describe("buildFeed — the closed list of kinds", () => {
  it("drops every event outside the list and every unknown kind", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [
        ev("issue_updated", "2026-07-13T10:01:00Z", { fields: ["title", "body"] }),
        ev("issue_comment_added", "2026-07-13T10:02:00Z", { id: "c1" }),
        ev("issue_last_run_updated", "2026-07-13T10:03:00Z", { run_id: "r" }),
        ev("label_rename", "2026-07-13T10:04:00Z", {}),
        ev("some_future_kind", "2026-07-13T10:05:00Z", { x: 1 }),
      ],
    });
    expect(kinds(feed)).toEqual(["created"]);
  });

  it("shows 'gave up' only when the record says the dispatcher gave up", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [
        ev("issue_gave_up", "2026-07-13T10:01:00Z", {
          gave_up: true,
          run_id: "run-9",
          state: "ready",
          attempts: 3,
          reason: "boom",
        }),
        ev("issue_gave_up", "2026-07-13T10:02:00Z", { gave_up: false }),
      ],
    });
    expect(feed.filter((e) => e.kind === "gave_up")).toEqual([
      expect.objectContaining({ runId: "run-9", state: "ready", attempts: 3, reason: "boom" }),
    ]);
  });

  it("keeps 'did not start' (hook) in the feed after a later successful run", () => {
    const feed = buildFeed({
      issue: issue({ runs: [{ run_id: "run-2", at: "2026-07-13T10:05:00Z" }] }),
      events: [ev("issue_updated", "2026-07-13T10:01:00Z", { launch_failure: "setup" })],
    });
    expect(kinds(feed)).toEqual(["created", "launch_hook", "run"]);
    expect(feed[1]).toMatchObject({ hook: "setup" });
  });

  it("does not take an ordinary issue_updated for a failed launch", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [ev("issue_updated", "2026-07-13T10:01:00Z", { waiting_input: true })],
    });
    expect(kinds(feed)).toEqual(["created"]);
  });

  it("builds the cloud launch refusal with its reason, attempts and next attempt time", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [
        ev("issue_launch_refused", "2026-07-13T10:01:00Z", {
          refused: true,
          attempts: 4,
          reason: "the launch service is down",
          not_before: "2026-07-13T10:30:00Z",
        }),
        ev("issue_launch_refused", "2026-07-13T10:02:00Z", { refused: false }),
        ev("issue_launch_refused", "2026-07-13T10:03:00Z", {
          refused: true,
          attempts: 5,
          not_before: "0001-01-01T00:00:00Z",
        }),
      ],
    });
    const refused = feed.filter((e) => e.kind === "launch_refused");
    expect(refused).toEqual([
      expect.objectContaining({
        attempts: 4,
        reason: "the launch service is down",
        notBefore: "2026-07-13T10:30:00Z",
      }),
      expect.objectContaining({ attempts: 5, notBefore: null }),
    ]);
  });

  it("builds the blockers entry, an empty list meaning 'removed'", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [
        ev("issue_blockers_updated", "2026-07-13T10:01:00Z", { blockers: ["native:b", "native:c"] }),
        ev("issue_blockers_updated", "2026-07-13T10:02:00Z", { blockers: [] }),
      ],
    });
    expect(feed.filter((e) => e.kind === "blockers")).toEqual([
      expect.objectContaining({ blockers: ["native:b", "native:c"] }),
      expect.objectContaining({ blockers: [] }),
    ]);
  });

  it("marks a reopened move and carries its reason", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [
        ev("issue_state_changed", "2026-07-13T10:01:00Z", {
          from: "done",
          to: "ready",
          reopened: true,
          reason: "watchdog",
        }),
      ],
    });
    expect(feed[1]).toMatchObject({ kind: "moved", reopened: true, reason: "watchdog" });
  });
});

describe("buildFeed — the unblock pair", () => {
  const unblocked = (at: string, from = "waiting", to = "ready") =>
    ev("issue_unblocked", at, { from, to, closed_blocker: "native:b" });
  const moved = (at: string, from = "waiting", to = "ready", reason = "unblocked") =>
    ev("issue_state_changed", at, { from, to, reason });

  it("folds 'unblocked, move' (local order) into one entry", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [unblocked("2026-07-13T10:01:00Z"), moved("2026-07-13T10:01:00Z")],
    });
    expect(kinds(feed)).toEqual(["created", "unblocked"]);
  });

  it("folds 'move, unblocked' (cloud order) into one entry, standing at the unblock's own place", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [
        moved("2026-07-13T10:01:00Z"),
        unblocked("2026-07-13T10:02:00Z"),
      ],
    });
    expect(kinds(feed)).toEqual(["created", "unblocked"]);
    expect(feed[1]).toMatchObject({ time: "2026-07-13T10:02:00Z", closedBlocker: "native:b" });
  });

  it("lets events of other kinds stand between the pair", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [
        unblocked("2026-07-13T10:01:00Z"),
        ev("issue_comment_added", "2026-07-13T10:01:01Z", { id: "c" }),
        moved("2026-07-13T10:01:02Z"),
      ],
    });
    expect(kinds(feed)).toEqual(["created", "unblocked"]);
  });

  it("shows an unpaired 'unblocked' move as an ordinary move with its reason", () => {
    const feed = buildFeed({ issue: issue(), events: [moved("2026-07-13T10:01:00Z")] });
    expect(feed[1]).toMatchObject({ kind: "moved", reason: "unblocked" });
  });

  it("does not fold when from or to differ", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [unblocked("2026-07-13T10:01:00Z"), moved("2026-07-13T10:01:01Z", "waiting", "review")],
    });
    expect(kinds(feed)).toEqual(["created", "unblocked", "moved"]);
  });

  it("does not fold when another column change stands between them", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [
        unblocked("2026-07-13T10:01:00Z"),
        ev("issue_state_changed", "2026-07-13T10:01:01Z", { from: "x", to: "y" }),
        moved("2026-07-13T10:01:02Z"),
      ],
    });
    expect(kinds(feed)).toEqual(["created", "unblocked", "moved", "moved"]);
  });

  it("keeps two unblockings of one issue as two entries, each with its own pair", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [
        unblocked("2026-07-13T10:01:00Z"),
        moved("2026-07-13T10:01:00Z"),
        ev("issue_blockers_updated", "2026-07-13T10:02:00Z", { blockers: ["native:c"] }),
        ev("issue_state_changed", "2026-07-13T10:02:30Z", { from: "ready", to: "waiting" }),
        unblocked("2026-07-13T10:03:00Z"),
        moved("2026-07-13T10:03:00Z"),
      ],
    });
    expect(kinds(feed)).toEqual(["created", "unblocked", "blockers", "moved", "unblocked"]);
  });

  it("takes each event into at most one pair (cloud order, two in a row)", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [
        moved("2026-07-13T10:01:00Z"),
        unblocked("2026-07-13T10:01:00Z"),
        moved("2026-07-13T10:02:00Z"),
        unblocked("2026-07-13T10:02:00Z"),
      ],
    });
    expect(kinds(feed)).toEqual(["created", "unblocked", "unblocked"]);
  });
});

describe("buildFeed — merging the three sources", () => {
  it("stands an event, then a run, then a comment when their times are equal", () => {
    const at = "2026-07-13T10:05:00Z";
    const feed = buildFeed({
      issue: issue({ runs: [{ run_id: "r1", at }], comments: [comment("c1", at)] }),
      events: [ev("issue_state_changed", at, { from: "a", to: "b" })],
    });
    expect(kinds(feed)).toEqual(["created", "moved", "run", "comment"]);
  });

  it("never reorders inside one source, even when its times do not ascend", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [
        ev("issue_state_changed", "2026-07-13T12:00:00Z", { from: "a", to: "b" }),
        ev("issue_state_changed", "2026-07-13T11:00:00Z", { from: "b", to: "c" }),
        ev("issue_state_changed", "2026-07-13T13:00:00Z", { from: "c", to: "d" }),
      ],
    });
    expect(feed.filter((e) => e.kind === "moved").map((e) => (e as { to: string }).to)).toEqual([
      "b",
      "c",
      "d",
    ]);
  });

  it("orders events by their place in the response, not by seq", () => {
    const a = { ...ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "a", to: "b" }), seq: 9 };
    const b = { ...ev("issue_state_changed", "2026-07-13T10:02:00Z", { from: "b", to: "c" }), seq: 1 };
    const feed = buildFeed({ issue: issue(), events: [a, b] });
    expect(feed.filter((e) => e.kind === "moved").map((e) => (e as { to: string }).to)).toEqual([
      "b",
      "c",
    ]);
  });

  it("lets an entry with an unreadable time out as soon as it heads its list", () => {
    const feed = buildFeed({
      issue: issue({ comments: [comment("c1", "not a time"), comment("c2", "2026-07-13T10:00:30Z")] }),
      events: [ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "a", to: "b" })],
    });
    expect(kinds(feed)).toEqual(["created", "comment", "comment", "moved"]);
    expect(feed[1]).toMatchObject({ time: null });
  });

  it("does not drop or correct a time in the future", () => {
    const feed = buildFeed({
      issue: issue({ comments: [comment("c1", "2099-01-01T00:00:00Z")] }),
      events: [ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "a", to: "b" })],
    });
    expect(kinds(feed)).toEqual(["created", "moved", "comment"]);
    expect(feed[2]).toMatchObject({ time: "2099-01-01T00:00:00Z" });
  });

  it("does not glue equal consecutive events", () => {
    const e = () => ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "a", to: "b" });
    const feed = buildFeed({ issue: issue(), events: [e(), e()] });
    expect(feed.filter((x) => x.kind === "moved")).toHaveLength(2);
  });

  it("stands a run at its `at`: a run recorded again stands below the comment written meanwhile", () => {
    const feed = buildFeed({
      issue: issue({
        runs: [{ run_id: "run-1", at: "2026-07-13T10:10:00Z", workdir: "/wt" }],
        comments: [comment("c1", "2026-07-13T10:05:00Z")],
      }),
      events: [],
    });
    expect(kinds(feed)).toEqual(["created", "comment", "run"]);
  });
});

describe("buildFeed — an issue without a journal", () => {
  it("builds the creation from created_at, then comments by time, then the last_run_id run without a time", () => {
    const feed = buildFeed({
      issue: issue({
        last_run_id: "run-old",
        last_workdir: "/old",
        comments: [comment("c2", "2026-07-13T12:00:00Z"), comment("c1", "2026-07-13T11:00:00Z")],
      }),
      events: null,
    });
    expect(kinds(feed)).toEqual(["created", "comment", "comment", "run"]);
    expect(feed[0]).toMatchObject({ time: "2026-07-13T10:00:00Z", state: "" });
    expect(feed[3]).toMatchObject({ runId: "run-old", time: null, workdir: "/old" });
  });

  it("shows the creation without a time when created_at is the zero time", () => {
    const feed = buildFeed({ issue: issue({ created_at: "0001-01-01T00:00:00Z" }), events: [] });
    expect(feed[0]).toMatchObject({ kind: "created", time: null });
  });

  it("does not add last_run_id when runs is not empty", () => {
    const feed = buildFeed({
      issue: issue({ last_run_id: "run-1", runs: [{ run_id: "run-1", at: "2026-07-13T10:05:00Z" }] }),
      events: [],
    });
    expect(feed.filter((e) => e.kind === "run")).toHaveLength(1);
  });

  it("always has the creation entry: the feed is never empty", () => {
    expect(buildFeed({ issue: issue(), events: [] })).toHaveLength(1);
  });
});

describe("buildFeed — identity between updates", () => {
  it("keys a comment by its id, a run by its id, an event by its place in the response", () => {
    const data = issue({
      runs: [{ run_id: "run-1", at: "2026-07-13T10:05:00Z" }],
      comments: [comment("c1", "2026-07-13T10:06:00Z")],
    });
    const first = [ev("issue_state_changed", "2026-07-13T10:01:00Z", { from: "a", to: "b" })];
    const second = [...first, ev("issue_state_changed", "2026-07-13T10:02:00Z", { from: "b", to: "c" })];
    const k1 = buildFeed({ issue: data, events: first }).map((e) => e.key);
    const k2 = buildFeed({ issue: data, events: second }).map((e) => e.key);
    expect(k1).toContain("comment:c1");
    expect(k1).toContain("run:run-1");
    expect(k1).toContain("event:0");
    for (const k of k1) expect(k2).toContain(k);
    expect(k2).toContain("event:1");
  });

  it("gives a run recorded again with a new `at` the same identity", () => {
    const a = buildFeed({
      issue: issue({ runs: [{ run_id: "run-1", at: "2026-07-13T10:05:00Z" }] }),
      events: [],
    });
    const b = buildFeed({
      issue: issue({ runs: [{ run_id: "run-1", at: "2026-07-13T10:09:00Z", workdir: "/x" }] }),
      events: [],
    });
    expect(a.map((e) => e.key)).toEqual(b.map((e) => e.key));
  });
});

describe("relatedRefsOf", () => {
  it("names the blockers of blockers entries and the closed blocker of an unblock entry", () => {
    const feed = buildFeed({
      issue: issue(),
      events: [
        ev("issue_blockers_updated", "2026-07-13T10:01:00Z", { blockers: ["native:b"] }),
        ev("issue_unblocked", "2026-07-13T10:02:00Z", { from: "w", to: "r", closed_blocker: "native:b" }),
        ev("issue_unblocked", "2026-07-13T10:03:00Z", { from: "w", to: "r", closed_blocker: "native:c" }),
      ],
    });
    expect(relatedRefsOf(feed).sort()).toEqual(["native:b", "native:c"]);
  });
});
