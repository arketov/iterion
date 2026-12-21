import { describe, expect, it } from "vitest";

import type { WeeekBinding, WeeekColumn } from "@/api/weeek";
import type { NativeState } from "@/api/native";
import {
  addressChanged,
  applyEdits,
  buildSettings,
  checkRows,
  doneRowIndex,
  intervalOptions,
  INTERVAL_SET,
  isDirty,
  placeViolations,
  rowsInvalid,
  sameSettings,
  savedValues,
  stateLabel,
  unmappedColumns,
  unmappedStates,
  violationLine,
  type DraftRow,
} from "./settingsModel";

// C4 (the map: injective by state and by column, incomplete rows, an empty map,
// the completion row, the unmapped lists, the indexes of violations), C5 (the
// interval set, a value outside the set, the floor) and the edits layer
// ("Слой правок") as pure rules.

function binding(over: Partial<WeeekBinding> = {}): WeeekBinding {
  return {
    project_id: 101,
    board_id: 202,
    mapping: [
      { state: "backlog", column_id: 301, column_name: "Backlog" },
      { state: "done", column_id: 304, column_name: "Done" },
    ],
    entry_state: "inbox",
    interval_seconds: 120,
    enabled: true,
    health: "ok",
    failure_streak: 0,
    cards_with_conflict: 0,
    created_at: "2026-11-27T10:00:00.000Z",
    updated_at: "2026-11-27T10:00:00.000Z",
    ...over,
  };
}

const row = (key: number, state: string, columnId: number | null): DraftRow => ({ key, state, columnId });
const COLUMNS: WeeekColumn[] = [
  { id: 301, name: "Backlog", board_id: 202 },
  { id: 302, name: "To do", board_id: 202 },
  { id: 304, name: "Done", board_id: 202 },
];
const NO_NAMES = new Map<number, string>();

describe("the map check (C4)", () => {
  it("accepts rows that are injective by state and by column", () => {
    const checks = checkRows([row(1, "backlog", 301), row(2, "ready", 302)], COLUMNS, NO_NAMES);
    expect(rowsInvalid(checks)).toBe(false);
  });

  it("marks BOTH rows when a state is chosen twice, naming the other row's column", () => {
    const checks = checkRows([row(1, "backlog", 301), row(2, "backlog", 302)], COLUMNS, NO_NAMES);
    expect(checks[0]!.stateDuplicate).toEqual({ column: "To do" });
    expect(checks[1]!.stateDuplicate).toEqual({ column: "Backlog" });
    expect(checks[0]!.columnDuplicate).toBeNull();
    expect(rowsInvalid(checks)).toBe(true);
  });

  it("marks BOTH rows when a column is chosen twice, naming the other row's state", () => {
    const checks = checkRows([row(1, "backlog", 301), row(2, "ready", 301)], COLUMNS, NO_NAMES);
    expect(checks[0]!.columnDuplicate).toEqual({ state: "ready" });
    expect(checks[1]!.columnDuplicate).toEqual({ state: "backlog" });
    expect(checks[0]!.stateDuplicate).toBeNull();
    expect(rowsInvalid(checks)).toBe(true);
  });

  it("calls a row with only one side chosen incomplete, and so a row with none", () => {
    const checks = checkRows([row(1, "backlog", null), row(2, "", 302), row(3, "", null)], COLUMNS, NO_NAMES);
    expect(checks.map((c) => c.incomplete)).toEqual([true, true, true]);
    expect(rowsInvalid(checks)).toBe(true);
  });

  it("accepts an empty map", () => {
    expect(rowsInvalid(checkRows([], COLUMNS, NO_NAMES))).toBe(false);
  });

  it("names a column by the saved name when the column list is not loaded, else by #id", () => {
    const named = checkRows([row(1, "a", 9), row(2, "a", 8)], null, new Map([[8, "Old column"]]));
    expect(named[0]!.stateDuplicate).toEqual({ column: "Old column" });
    expect(named[1]!.stateDuplicate).toEqual({ column: "Column #9" });
  });

  it("finds the completion row by its state, never by a separate setting", () => {
    expect(doneRowIndex([{ state: "backlog" }, { state: "done" }])).toBe(1);
    expect(doneRowIndex([{ state: "backlog" }])).toBe(-1);
  });
});

describe("the unmapped lists (C4)", () => {
  const states: NativeState[] = [{ name: "inbox" }, { name: "backlog" }, { name: "done", terminal: true }];

  it("lists the states without a column and the columns without a state", () => {
    const rows = [row(1, "backlog", 301)];
    expect(unmappedStates(states, rows).map((s) => s.name)).toEqual(["inbox", "done"]);
    expect(unmappedColumns(COLUMNS, rows).map((c) => c.id)).toEqual([302, 304]);
  });

  it("counts a row cleared of its column as having no column", () => {
    const rows = [row(1, "backlog", null)];
    expect(unmappedStates(states, rows).map((s) => s.name)).toContain("backlog");
  });

  it("counts a row without a state as leaving its column unmapped", () => {
    const rows = [row(1, "", 301)];
    expect(unmappedColumns(COLUMNS, rows).map((c) => c.id)).toContain(301);
  });
});

describe("state labels", () => {
  it("shows the display name with the name when they differ, and marks a terminal state", () => {
    expect(stateLabel({ name: "ready", display: "Planned" })).toBe("Planned (ready)");
    expect(stateLabel({ name: "inbox", display: "inbox" })).toBe("inbox");
    expect(stateLabel({ name: "done", terminal: true })).toBe("done · terminal");
  });
});

describe("the interval (C5)", () => {
  it("offers 1, 2, 5, 15, 30 and 60 minutes and nothing below the floor of 60 s", () => {
    expect(INTERVAL_SET.map((o) => o.seconds)).toEqual([60, 120, 300, 900, 1800, 3600]);
    expect(Math.min(...intervalOptions(120).map((o) => o.seconds))).toBe(60);
  });

  it("labels the set by the catalog", () => {
    expect(intervalOptions(120).map((o) => o.label)).toEqual([
      "1 minute (minimum)",
      "2 minutes (default)",
      "5 minutes",
      "15 minutes",
      "30 minutes",
      "60 minutes",
    ]);
  });

  it("keeps a saved value outside the set as the first option, unrounded", () => {
    const options = intervalOptions(90);
    expect(options[0]).toEqual({ seconds: 90, label: "90 s (current)" });
    expect(options).toHaveLength(INTERVAL_SET.length + 1);
  });

  it("keeps a huge saved value too (the server accepts up to 315360000)", () => {
    expect(intervalOptions(315_360_000)[0]!.seconds).toBe(315_360_000);
  });
});

describe("the layer of edits (Слой правок)", () => {
  const saved = savedValues(binding());

  it("shows the saved value of a field that is not edited", () => {
    const v = applyEdits(saved, {});
    expect(v.projectId).toBe(101);
    expect(v.intervalSeconds).toBe(120);
    expect(v.rows.map((r) => [r.state, r.columnId])).toEqual([["backlog", 301], ["done", 304]]);
  });

  it("shows the edit when there is one, and null is an edit too", () => {
    const v = applyEdits(saved, { boardId: null, intervalSeconds: 300 });
    expect(v.boardId).toBeNull();
    expect(v.intervalSeconds).toBe(300);
    expect(v.projectId).toBe(101);
  });

  it("is not dirty when an edit put the saved value back", () => {
    expect(isDirty(saved, applyEdits(saved, { intervalSeconds: 300 }))).toBe(true);
    expect(isDirty(saved, applyEdits(saved, { intervalSeconds: 120 }))).toBe(false);
    expect(isDirty(saved, applyEdits(saved, { rows: [row(7, "backlog", 301), row(8, "done", 304)] }))).toBe(false);
  });

  it("compares by value, not by row keys, and in the order shown", () => {
    const a = applyEdits(saved, {});
    expect(sameSettings(a, applyEdits(saved, { rows: [row(5, "done", 304), row(6, "backlog", 301)] }))).toBe(false);
  });

  it("starts a new binding with inbox, two minutes and no address", () => {
    const fresh = savedValues(null);
    expect(fresh).toMatchObject({ projectId: null, boardId: null, entryState: "inbox", intervalSeconds: 120 });
    expect(fresh.rows).toEqual([]);
  });

  it("tells a changed project or board from other changes", () => {
    expect(addressChanged(saved, applyEdits(saved, { intervalSeconds: 60 }))).toBe(false);
    expect(addressChanged(saved, applyEdits(saved, { boardId: 203 }))).toBe(true);
    expect(addressChanged(saved, applyEdits(saved, { projectId: 102 }))).toBe(true);
  });

  it("builds the body of R6/R7 with the rows in the order shown and no names", () => {
    const body = buildSettings(applyEdits(saved, { rows: [row(1, "done", 304), row(2, "backlog", 301)] }));
    expect(body).toEqual({
      project_id: 101,
      board_id: 202,
      mapping: [
        { state: "done", column_id: 304 },
        { state: "backlog", column_id: 301 },
      ],
      entry_state: "inbox",
      interval_seconds: 120,
    });
  });
});

describe("the places of a server violation", () => {
  it("puts mapping[i] on row i+1 (0-based i), scalar fields on their field, the rest aside", () => {
    const places = placeViolations([
      { code: "column_duplicated", field: "mapping[2].column_id", message: "m1" },
      { code: "state_not_on_board", field: "mapping[0].state", message: "m2" },
      { code: "interval_too_long", field: "interval_seconds", message: "m3" },
      { code: "project_not_found", field: "project_id", message: "m4" },
      { code: "board_not_in_project", field: "board_id", message: "m5" },
      { code: "state_not_on_board", field: "entry_state", message: "m6" },
      { code: "future_code", field: "something_new", message: "m7" },
    ]);
    expect([...places.rows.keys()].sort()).toEqual([0, 2]);
    expect(places.rows.get(2)![0]!.code).toBe("column_duplicated");
    expect(places.fields.get("interval_seconds")).toHaveLength(1);
    expect(places.fields.get("project_id")).toHaveLength(1);
    expect(places.fields.get("board_id")).toHaveLength(1);
    expect(places.fields.get("entry_state")).toHaveLength(1);
    expect(places.other.map((v) => v.code)).toEqual(["future_code"]);
  });

  it("writes the catalog's text for the known codes and the server's message for the rest", () => {
    expect(violationLine({ code: "project_not_found", field: "project_id", message: "server" })).toBe(
      "The selected project is not in the list of projects for this token.",
    );
    expect(violationLine({ code: "column_not_on_board", field: "mapping[0].column_id", message: "server" }, { column: "QA" })).toBe(
      "Column QA is not on the selected board.",
    );
    expect(violationLine({ code: "interval_too_short", field: "interval_seconds", message: "interval 30 s is below the floor of 60 s" })).toBe(
      "interval 30 s is below the floor of 60 s",
    );
  });
});
