import { describe, expect, it } from "vitest";

import type { ActionRulesCard } from "./cardPredicates";
import { resolvePanelActions } from "./primaryAction";

// Cards carry only the rules' fields — what the one-task route answers with.
function card(partial: Partial<ActionRulesCard>): ActionRulesCard {
  return {
    kind: "run",
    column_id: "in_progress",
    issue_id: "native:1",
    run_id: "r1",
    ...partial,
  };
}

function labels(c: ActionRulesCard, hasBot = true): string[] {
  return resolvePanelActions(c, hasBot).map((a) => a.label);
}

const resumableFailure = card({
  column_id: "needs_attention",
  status: "failed_resumable",
  failed: true,
  bot_id: "feature-dev",
});

describe("resolvePanelActions", () => {
  it.each([
    [
      "a failed pipeline in Closed",
      card({ column_id: "closed", status: "cancelled", failed: true }),
      ["Retry", "Retry from zero"],
    ],
    [
      "a finished pipeline in Closed",
      card({ column_id: "closed", status: "finished" }),
      [],
    ],
    [
      "a give-up before the first run",
      card({ kind: "task", column_id: "needs_attention", run_id: undefined }),
      ["Close"],
    ],
    [
      "a resumable failure",
      resumableFailure,
      ["Retry", "Retry from zero", "Resume from checkpoint", "Reset", "Close"],
    ],
    [
      "any other failure that needs attention",
      card({ column_id: "needs_attention", status: "failed", failed: true }),
      ["Retry", "Retry from zero", "Reset", "Close"],
    ],
    [
      "a pausable running run",
      card({ status: "running", pausable: true }),
      ["Pause", "Reset", "Close"],
    ],
    [
      "a run paused by the operator",
      card({ status: "paused_operator" }),
      ["Resume", "Reset", "Close"],
    ],
    [
      "a running run with an unanswered question",
      card({
        status: "running",
        pausable: true,
        pending_reviews: [{ run_id: "child", node_id: "gate" }],
      }),
      ["Pause", "Reset", "Close"],
    ],
    [
      "a paused run with an unanswered question",
      card({
        status: "paused_operator",
        pending_reviews: [{ run_id: "child", node_id: "gate" }],
      }),
      ["Resume", "Reset", "Close"],
    ],
    [
      "a run this server cannot pause",
      card({ status: "running" }),
      ["Reset", "Close"],
    ],
    [
      "a queued run",
      card({ column_id: "opened", status: "queued" }),
      ["Close"],
    ],
    [
      "a task blocked by dependencies",
      card({
        kind: "task",
        column_id: "opened",
        run_id: undefined,
        open_blocker_count: 1,
      }),
      ["Close"],
    ],
    [
      "a lane this build does not know",
      card({ column_id: "someday", status: "running" }),
      ["Close"],
    ],
  ])("offers %s its run actions in the panel's order", (_name, c, want) => {
    expect(labels(c)).toEqual(want);
  });

  it("marks Reset, Retry from zero and Close as dangerous, the rest as plain", () => {
    expect(
      resolvePanelActions(resumableFailure, true).map((a) => [
        a.kind,
        !!a.danger,
      ]),
    ).toEqual([
      ["retry", false],
      ["retry_fresh", true],
      ["resume", false],
      ["reset", true],
      ["close", true],
    ]);
  });

  it("drops Reset and Retry from zero for a task with no bot", () => {
    expect(labels(resumableFailure, false)).toEqual([
      "Retry",
      "Resume from checkpoint",
      "Close",
    ]);
    expect(labels(card({ status: "paused_operator" }), false)).toEqual([
      "Resume",
      "Close",
    ]);
  });

  it("takes the bot from the task, not from the card's bot_id", () => {
    // A run card names the run's bot even when the task has none.
    expect(labels(resumableFailure, false)).not.toContain("Reset");
    expect(labels(card({ status: "running" }), true)).toContain("Reset");
  });
});
