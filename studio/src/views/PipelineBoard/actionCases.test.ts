import { readFileSync } from "node:fs";

import { describe, expect, it } from "vitest";

import type { PipelineTaskCard } from "@/api/pipelineBoards";

import { resolveMenuItems, resolvePanelActions, resolvePrimaryAction } from "./primaryAction";

// The studio half of the shared action table
// (docs/features/board-panel-run-actions/action-cases.md). The server half,
// pkg/server/pipeline_task_card_cases_test.go, checks that the card route
// answers each case with the card read here.
interface ActionCase {
  id: string;
  has_bot: boolean;
  task: { last_run_id: string };
  card: PipelineTaskCard;
  buttons: string[];
}
const { cases }: { cases: ActionCase[] } = JSON.parse(
  readFileSync(
    new URL("../../../../pkg/server/testdata/board_action_cases.json", import.meta.url),
    "utf8",
  ),
);

const RUN_ACTIONS = [
  "Pause",
  "Resume",
  "Retry",
  "Retry from zero",
  "Resume from checkpoint",
  "Reset",
  "Close",
];

describe("the shared table of run action cases", () => {
  it.each(cases)("$id gives the panel its buttons, in order", (c) => {
    expect(resolvePanelActions(c.card, c.has_bot).map((a) => a.label)).toEqual(c.buttons);
  });

  // For a task with a bot and a pointer the /pipelines board shows the same
  // card: its primary button and ⋯ menu must offer the same run actions.
  const onBothBoards = cases.filter((c) => c.has_bot && c.task.last_run_id !== "");

  it.each(onBothBoards)("$id offers what the /pipelines card offers", (c) => {
    const primary = resolvePrimaryAction(c.card);
    const offered = [primary, ...resolveMenuItems(c.card, primary.kind)]
      .map((a) => a.label)
      .filter((label) => RUN_ACTIONS.includes(label));
    expect([...offered].sort()).toEqual([...c.buttons].sort());
  });
});
