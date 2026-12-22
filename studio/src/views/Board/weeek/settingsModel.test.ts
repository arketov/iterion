import { describe, expect, it } from "vitest";

import type { WeeekBinding, WeeekColumn, WeeekDegradedRow } from "@/api/weeek";
import type { NativeState } from "@/api/native";
import {
  applyEdits,
  buildSettings,
  checkRules,
  checkStatus,
  checkTags,
  degradedRowFor,
  doneRowIndex,
  hasClientErrors,
  intervalOptions,
  INTERVAL_SET,
  isDirty,
  isGone,
  memberName,
  nameKey,
  namedMembers,
  placeViolations,
  presenceOf,
  sameSettings,
  savedValues,
  sentRows,
  stateLabel,
  unmappedColumns,
  unmappedStates,
  violationLine,
  wideningReasons,
  type NameRow,
  type SettingsValues,
  type TagDraft,
} from "./settingsModel";
import { t } from "./texts";

// The pure rules of the five blocks (spec/screens.md): the edits layer, the
// request body, the client checks of the three tables (С4, С10), where a column
// name is (С7), what widens the import (С8), the interval set and the places of
// a server violation.

function binding(over: Partial<WeeekBinding> = {}): WeeekBinding {
  return {
    project_id: 101,
    import_rules: [{ column_name: "Bugs", state: "inbox" }],
    assignee_filter: true,
    assignee_members: [{ id: "owner-0001", name: "Alex" }],
    status_map: [
      { state: "backlog", column_name: "Backlog" },
      { state: "done", column_name: "Done" },
    ],
    tag_map: [{ tag_id: 7, tag_title: "Defect", label: "bug" }],
    mark_completed_on_done: false,
    close_on_completed: true,
    comments_from_weeek: false,
    comments_to_weeek: false,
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

const row = (key: number, state: string, column: string): NameRow => ({ key, state, column });
const tag = (key: number, tagId: number | null, label: string): TagDraft => ({ key, tagId, label });
const column = (name: string, ...boards: [number, string, number?][]): WeeekColumn => ({
  name,
  duplicate: boards.some(([, , count]) => (count ?? 1) > 1),
  boards: boards.map(([id, title, count]) => ({ id, name: title, count: count ?? 1 })),
});

describe("the layer of edits", () => {
  const saved = savedValues(binding());

  it("shows the saved value of a field that is not edited", () => {
    const v = applyEdits(saved, {});
    expect(v.projectId).toBe(101);
    expect(v.rules.map((r) => [r.column, r.state])).toEqual([["Bugs", "inbox"]]);
    expect(v.members).toEqual([{ id: "owner-0001", name: "Alex" }]);
    expect(v.tagMap.map((r) => [r.tagId, r.label])).toEqual([[7, "bug"]]);
  });

  it("is not dirty when an edit puts the saved value back, whatever the row keys", () => {
    expect(isDirty(saved, applyEdits(saved, { intervalSeconds: 300 }))).toBe(true);
    expect(isDirty(saved, applyEdits(saved, { intervalSeconds: 120 }))).toBe(false);
    expect(isDirty(saved, applyEdits(saved, { rules: [row(9, "inbox", "Bugs")] }))).toBe(false);
  });

  it("compares the rows in the order shown", () => {
    const swapped = [row(1, "done", "Done"), row(2, "backlog", "Backlog")];
    expect(sameSettings(saved, applyEdits(saved, { statusMap: swapped }))).toBe(false);
  });

  it("does not count a member's cached name as a change", () => {
    expect(isDirty(saved, applyEdits(saved, { members: [{ id: "owner-0001", name: "" }] }))).toBe(false);
  });

  it("starts a new binding with the filter and closing on, the comments off and two minutes", () => {
    expect(savedValues(null)).toMatchObject({
      projectId: null,
      rules: [],
      assigneeFilter: true,
      members: [],
      statusMap: [],
      tagMap: [],
      markCompleted: false,
      closeCompleted: true,
      commentsFrom: false,
      commentsTo: false,
      prefix: "",
      intervalSeconds: 120,
    });
  });
});

describe("the body of R6 / R7", () => {
  const values: SettingsValues = {
    ...savedValues(binding()),
    rules: [row(1, "inbox", " Bugs ")],
    tagMap: [tag(1, 7, " bug ")],
  };

  it("sends the second format: names, ids and switches, with no board and no cached names", () => {
    expect(buildSettings(values)).toEqual({
      project_id: 101,
      import_rules: [{ column_name: "Bugs", state: "inbox" }],
      assignee_filter: true,
      assignee_members: [{ id: "owner-0001" }],
      status_map: [
        { state: "backlog", column_name: "Backlog" },
        { state: "done", column_name: "Done" },
      ],
      tag_map: [{ tag_id: 7, label: "bug" }],
      mark_completed_on_done: false,
      close_on_completed: true,
      comments_from_weeek: false,
      comments_to_weeek: false,
      interval_seconds: 120,
    });
  });

  it("sends the prefix only when there is one", () => {
    expect(buildSettings(values)).not.toHaveProperty("comment_prefix");
    expect(buildSettings({ ...values, prefix: "[{{author}}] " }).comment_prefix).toBe("[{{author}}] ");
  });

  it("leaves the members out when asked, so the server puts the token's owner in", () => {
    expect(buildSettings(values, false)).not.toHaveProperty("assignee_members");
  });
});

describe("the key of a column name", () => {
  it("ignores surrounding spaces and case, in Latin and Cyrillic", () => {
    expect(nameKey("  Ready ")).toBe(nameKey("READY"));
    expect(nameKey("Баги")).toBe(nameKey("БАГИ"));
    expect(nameKey("Ready")).not.toBe(nameKey("Re ady"));
  });
});

describe("the import rules (ФТ-2.6, С4)", () => {
  it("marks the LATER of two rows naming one column, with the number and state of the first", () => {
    const checks = checkRules([row(1, "inbox", "Баги"), row(2, "ready", "баги ")]);
    expect(checks[0]!.duplicateOf).toBeNull();
    expect(checks[1]!.duplicateOf).toEqual({ n: 1, state: "inbox" });
    expect(hasClientErrors({ ...savedValues(null), rules: [row(1, "inbox", "Баги"), row(2, "ready", "Баги")] })).toBe(true);
  });

  it("calls a row with one side or none incomplete", () => {
    const checks = checkRules([row(1, "inbox", ""), row(2, "", "Bugs"), row(3, "", "")]);
    expect(checks.map((c) => c.incomplete)).toEqual([true, true, true]);
  });

  it("lets two columns give one state", () => {
    const rules = [row(1, "inbox", "Bugs"), row(2, "inbox", "Ideas")];
    expect(hasClientErrors({ ...savedValues(null), rules })).toBe(false);
  });
});

describe("the status map (С10)", () => {
  it("marks BOTH rows of a repeated state, naming the other row's column", () => {
    const checks = checkStatus([row(1, "backlog", "Backlog"), row(2, "backlog", "To do")]);
    expect(checks[0]!.stateDuplicate).toEqual({ column: "To do" });
    expect(checks[1]!.stateDuplicate).toEqual({ column: "Backlog" });
    expect(checks[0]!.columnDuplicate).toBeNull();
  });

  it("marks BOTH rows of a repeated column, naming the other row's state", () => {
    const checks = checkStatus([row(1, "backlog", "Ready"), row(2, "ready", "ready")]);
    expect(checks[0]!.columnDuplicate).toEqual({ state: "ready" });
    expect(checks[1]!.columnDuplicate).toEqual({ state: "backlog" });
  });

  it("finds the completion row by its state, never by a separate setting", () => {
    expect(doneRowIndex([{ state: "backlog" }, { state: "done" }])).toBe(1);
    expect(doneRowIndex([{ state: "backlog" }])).toBe(-1);
  });
});

describe("the tag map (С10)", () => {
  it("marks both rows of a repeated tag and of a repeated label", () => {
    const tags = checkTags([tag(1, 7, "bug"), tag(2, 7, "defect")]);
    expect(tags[0]!.tagDuplicate).toEqual({ label: "defect" });
    expect(tags[1]!.tagDuplicate).toEqual({ label: "bug" });
    const labels = checkTags([tag(1, 7, "bug"), tag(2, 8, "bug ")]);
    expect(labels[0]!.labelDuplicate).toEqual({ tagId: 8 });
    expect(labels[1]!.labelDuplicate).toEqual({ tagId: 7 });
  });

  it("compares labels exactly: another case is another label", () => {
    const checks = checkTags([tag(1, 7, "Bug"), tag(2, 8, "bug")]);
    expect(checks.every((c) => c.labelDuplicate === null)).toBe(true);
  });

  it("calls a row without a tag or a label incomplete", () => {
    expect(checkTags([tag(1, null, "bug"), tag(2, 7, "  ")]).map((c) => c.incomplete)).toEqual([true, true]);
  });
});

describe("where a column name is (С7, ФТ-5.3, ФТ-5.6)", () => {
  const columns = [
    column("Ready", [1, "Sprint", 2], [2, "Backlog board"]),
    column("In review", [1, "Sprint"]),
    column("", [3, "Empty"]),
  ];

  it("names the boards that have the column and those that have not, over every board of the list", () => {
    expect(presenceOf("in review", columns)).toEqual({
      found: true,
      on: ["Sprint"],
      off: ["Backlog board", "Empty"],
      total: 3,
      duplicateOn: [],
    });
  });

  it("names the board with two columns of the name", () => {
    expect(presenceOf("Ready", columns).duplicateOn).toEqual(["Sprint"]);
  });

  it("says a name the list does not have is on no board", () => {
    expect(presenceOf("QA", columns)).toMatchObject({ found: false, on: [], duplicateOn: [] });
  });
});

describe("the note of the state document on a saved row", () => {
  const rows: WeeekDegradedRow[] = [
    { list: "status_map", state: "done", column_name: "Done", reason: "column_missing", affected: 2 },
  ];

  it("matches the list, the state and the column name", () => {
    expect(degradedRowFor(rows, "status_map", row(1, "done", "done"))).toBe(rows[0]);
    expect(degradedRowFor(rows, "import_rules", row(1, "done", "Done"))).toBeUndefined();
    expect(degradedRowFor(rows, "status_map", row(1, "ready", "Done"))).toBeUndefined();
    expect(degradedRowFor(undefined, "status_map", row(1, "done", "Done"))).toBeUndefined();
  });
});

describe("the unmapped lists (С10)", () => {
  const states: NativeState[] = [{ name: "inbox" }, { name: "backlog" }, { name: "done", terminal: true }];
  const columns = [column("Backlog", [1, "S"]), column("To do", [1, "S"]), column("", [1, "S"])];

  it("lists the states without a column and the named columns without a state", () => {
    const rows = [row(1, "backlog", "backlog")];
    expect(unmappedStates(states, rows).map((s) => s.name)).toEqual(["inbox", "done"]);
    expect(unmappedColumns(columns, rows).map((c) => c.name)).toEqual(["To do"]);
  });

  it("counts a half-filled row as mapping nothing on its empty side", () => {
    expect(unmappedStates(states, [row(1, "backlog", "")]).map((s) => s.name)).toContain("backlog");
    expect(unmappedColumns(columns, [row(1, "", "Backlog")]).map((c) => c.name)).toContain("Backlog");
  });
});

describe("what widens the import (С8)", () => {
  const saved = savedValues(binding());

  it("tells a filter turned off, a member added and a rule with a new column", () => {
    expect(wideningReasons(saved, { ...saved, assigneeFilter: false })).toEqual(["filterOff"]);
    expect(wideningReasons(saved, { ...saved, members: [...saved.members, { id: "m2", name: "Kim" }] })).toEqual([
      "members",
    ]);
    expect(wideningReasons(saved, { ...saved, rules: [...saved.rules, row(1, "inbox", "Ideas")] })).toEqual(["rules"]);
  });

  it("says nothing for a narrowing or a change of the state of a saved column", () => {
    expect(wideningReasons(saved, { ...saved, members: [] })).toEqual([]);
    expect(wideningReasons(saved, { ...saved, rules: [] })).toEqual([]);
    expect(wideningReasons(saved, { ...saved, rules: [row(1, "ready", "bugs")] })).toEqual([]);
  });
});

describe("state and member labels", () => {
  it("shows the display name with the name when they differ, and marks a terminal state", () => {
    expect(stateLabel({ name: "ready", display: "Planned" })).toBe("Planned (ready)");
    expect(stateLabel({ name: "inbox", display: "inbox" })).toBe("inbox");
    expect(stateLabel({ name: "done", terminal: true })).toBe("done · terminal");
  });

  it("names a member without a name by the short id, and prefers the list's name", () => {
    expect(memberName({ id: "0123456789abcdef" })).toBe(t("filter.unnamed", { id: "01234567" }));
    expect(namedMembers([{ id: "a", name: "Old" }], [{ id: "a", name: "New", owner: false }])).toEqual([
      { id: "a", name: "New" },
    ]);
    expect(namedMembers([{ id: "a", name: "Old" }], null)).toEqual([{ id: "a", name: "Old" }]);
  });
});

describe("the interval", () => {
  it("offers 1, 2, 5, 15, 30 and 60 minutes and nothing below the floor of 60 s", () => {
    expect(INTERVAL_SET.map((o) => o.seconds)).toEqual([60, 120, 300, 900, 1800, 3600]);
    expect(Math.min(...intervalOptions(120).map((o) => o.seconds))).toBe(60);
  });

  it("keeps a saved value outside the set as the first option, unrounded", () => {
    const options = intervalOptions(90);
    expect(options[0]).toEqual({ seconds: 90, label: "90 s (current)" });
    expect(options).toHaveLength(INTERVAL_SET.length + 1);
  });
});

describe("the places of a server violation", () => {
  const values: SettingsValues = {
    ...savedValues(null),
    projectId: 101,
    rules: [row(11, "inbox", "Bugs")],
    statusMap: [row(21, "done", "Done")],
    tagMap: [{ key: 31, tagId: 7, tagTitle: "Defect", label: "bug" }],
    members: [{ id: "m-1", name: "Kim" }],
  };
  const sent = sentRows(values);
  const at = (field: string, code = "a_code", message = "server") =>
    placeViolations([{ field, code, message }], sent)[0]!;

  it("puts an indexed field on the row that was sent at that index", () => {
    expect(at("import_rules[0].column_name").place).toEqual({ at: "rule", key: 11 });
    expect(at("status_map[0].state").place).toEqual({ at: "status", key: 21 });
    expect(at("tag_map[0].label").place).toEqual({ at: "tag", key: 31 });
    expect(at("assignee_members[0].id").place).toEqual({ at: "member", id: "m-1" });
  });

  it("counts the index among the rows as sent, not only the first", () => {
    const two = sentRows({
      ...values,
      rules: [row(11, "inbox", "Bugs"), row(12, "ready", "Ready")],
      statusMap: [row(21, "done", "Done"), row(22, "backlog", "Backlog")],
      tagMap: [...values.tagMap, { key: 32, tagId: 8, tagTitle: "Urgent", label: "urgent" }],
    });
    const place = (field: string) => placeViolations([{ field, code: "a_code", message: "server" }], two)[0]!.place;
    expect(place("import_rules[1].column_name")).toEqual({ at: "rule", key: 12 });
    expect(place("status_map[1].state")).toEqual({ at: "status", key: 22 });
    expect(place("tag_map[1].label")).toEqual({ at: "tag", key: 32 });
  });

  it("puts a scalar field on its field and everything else aside", () => {
    expect(at("project_id").place).toEqual({ at: "field", field: "project_id" });
    expect(at("comment_prefix").place).toEqual({ at: "field", field: "comment_prefix" });
    expect(at("import_rules[5].state").place).toEqual({ at: "other" });
    expect(at("something_new").place).toEqual({ at: "other" });
  });

  it("knows when the row or member a violation speaks of is removed", () => {
    const place = at("import_rules[0].column_name").place;
    expect(isGone(place, values)).toBe(false);
    expect(isGone(place, { ...values, rules: [] })).toBe(true);
    expect(isGone(at("assignee_members[0].id").place, { ...values, members: [] })).toBe(true);
    expect(isGone(at("project_id").place, { ...values, rules: [] })).toBe(false);
  });

  it("writes the catalog's text with the row's values, and the server's message for an unknown code", () => {
    expect(violationLine(at("assignee_members[0].id", "member_not_found"), values)).toBe(
      t("violation.member_not_found", { member: "Kim" }),
    );
    // The server put the token's owner in itself: the violation is on the field.
    expect(violationLine(at("assignee_members", "member_not_found"), values)).toBe(t("violation.owner_not_found"));
    expect(violationLine(at("tag_map[0].tag_id", "tag_not_found"), values)).toContain("Defect");
    expect(violationLine(at("interval_seconds", "a_new_code", "too long"), values)).toBe("too long");
  });
});
