import { describe, expect, it } from "vitest";

import type { WeeekColumn, WeeekDegradedRow } from "@/api/weeek";
import { columnMarks, savedRowNote, tagMarks } from "./rowMarks";
import type { NameRow, SettingsValues } from "./settingsModel";
import { savedValues } from "./settingsModel";
import { t } from "./texts";
import type { ColumnsState } from "./useSettingsLists";

// The marks under a row (spec/screens.md, "Отметки строки"): a column that is
// gone, ambiguous or only on some boards (С5, С7, ФТ-20.6), a tag that is gone
// and a label that starts a bot. A mark never blocks a save.

const row = (state: string, column: string, key = -1): NameRow => ({ key, state, column });

const column = (name: string, ...boards: [number, string, number?][]): WeeekColumn => ({
  name,
  duplicate: boards.some(([, , count]) => (count ?? 1) > 1),
  boards: boards.map(([id, title, count]) => ({ id, name: title, count: count ?? 1 })),
});

const list = (items: WeeekColumn[], over: Partial<ColumnsState> = {}): ColumnsState => ({
  status: "ok",
  items,
  failure: null,
  forId: 101,
  complete: true,
  unread: [],
  ...over,
});

const marks = (
  r: NameRow,
  columns: ColumnsState | null,
  note?: WeeekDegradedRow,
  kind: "import_rules" | "status_map" = "status_map",
) => columnMarks({ kind, row: r, note, columns, projectId: 101 });

const missing: WeeekDegradedRow = {
  list: "status_map",
  state: "review",
  column_name: "In review",
  reason: "column_missing",
  affected: 3,
};

describe("the note of the state document belongs to a saved row", () => {
  const saved: SettingsValues = {
    ...savedValues(null),
    projectId: 101,
    statusMap: [row("review", "In review")],
  };

  it("is shown on the row as saved", () => {
    expect(savedRowNote([missing], "status_map", row("review", "In review"), saved, saved)).toBe(missing);
  });

  it("is dropped from an edited row and from every row once the project is changed", () => {
    expect(savedRowNote([missing], "status_map", row("review", "Review"), saved, saved)).toBeUndefined();
    expect(
      savedRowNote([missing], "status_map", row("review", "In review"), { ...saved, projectId: 102 }, saved),
    ).toBeUndefined();
    expect(savedRowNote([missing], "status_map", row("review", "In review", 5), saved, saved)).toBeUndefined();
  });
});

describe("a renamed column leaves the row with 'no column' (ФТ-20.6, С5)", () => {
  it("shows the server's note in the summary, which reads no list", () => {
    const [mark] = marks(row("review", "In review"), null, missing);
    expect(mark).toMatchObject({ id: "noColumn", tone: "warning" });
    expect(mark!.text).toContain("In review");
    expect(mark!.text).toContain("3");
  });

  it("does not add 'not in the project' on top of the note", () => {
    expect(marks(row("review", "In review"), list([column("QA", [1, "Sprint"])]), missing).map((m) => m.id)).toEqual([
      "noColumn",
    ]);
  });

  it("keeps a reason it does not know as it is", () => {
    const [mark] = marks(row("review", "In review"), null, { ...missing, reason: "a_new_reason" });
    expect(mark!.text).toContain("a_new_reason");
  });
});

describe("where the column name is (С7, ФТ-5.6)", () => {
  it("names the boards that have the column and those that have not", () => {
    const columns = list([column("In review", [1, "Sprint"]), column("Ready", [1, "Sprint"], [2, "Bugs"])]);
    const [mark] = marks(row("review", "In review"), columns);
    expect(mark).toMatchObject({
      id: "partialBoards",
      tone: "neutral",
      text: t("rule.partialBoards", { boards: "Sprint", others: "Bugs" }),
    });
    expect(mark!.boards).toBeUndefined();
  });

  it("says a column of every board is on all of them", () => {
    const [mark] = marks(row("ready", "Ready"), list([column("Ready", [1, "Sprint"], [2, "Bugs"])]));
    expect(mark!.text).toBe(t("rule.allBoards", { n: 2 }));
  });

  it("keeps the full list behind 'Show boards' past three titles", () => {
    const columns = list([
      column("Ready", [1, "A"], [2, "B"], [3, "C"], [4, "D"]),
      column("Other", [5, "E"]),
    ]);
    const [mark] = marks(row("ready", "Ready"), columns);
    expect(mark!.text).toContain("A, B, C, …");
    expect(mark!.boards).toContain("D");
  });

  it("warns of two columns of one name on a board in the status map, and only informs in the rules (ФТ-5.3)", () => {
    const columns = list([column("Ready", [1, "Sprint", 2])]);
    const status = marks(row("ready", "Ready"), columns).find((m) => m.id === "duplicate");
    expect(status).toMatchObject({ tone: "warning", text: t("smap.duplicateColumn", { board: "Sprint" }) });
    const rule = marks(row("ready", "Ready"), columns, undefined, "import_rules").find((m) => m.id === "duplicate");
    expect(rule).toMatchObject({ tone: "info" });
  });
});

describe("a name the list cannot confirm", () => {
  it("is unknown in the project when the list is complete", () => {
    expect(marks(row("ready", "Ghost"), list([])).map((m) => m.id)).toEqual(["unknown"]);
  });

  it("is only unverified when a board was not read or the list failed", () => {
    expect(marks(row("ready", "Ghost"), list([], { complete: false })).map((m) => m.id)).toEqual(["unverified"]);
    expect(marks(row("ready", "Ghost"), list([], { status: "error" })).map((m) => m.id)).toEqual(["unverified"]);
  });

  it("is not judged while the list loads, or by the list of another project", () => {
    expect(marks(row("ready", "Ghost"), list([], { status: "loading" }))).toEqual([]);
    expect(marks(row("ready", "Ghost"), list([], { forId: 999 }))).toEqual([]);
    expect(marks(row("ready", ""), list([]))).toEqual([]);
  });
});

describe("the marks of a tag row", () => {
  const tags = { status: "ok" as const, items: [{ id: 7, title: "Defect" }], failure: null };

  it("says a tag the workspace no longer has", () => {
    expect(tagMarks({ key: 1, tagId: 8, label: "bug" }, tags).map((m) => m.id)).toEqual(["gone"]);
    expect(tagMarks({ key: 1, tagId: 7, label: "bug" }, tags)).toEqual([]);
    expect(tagMarks({ key: 1, tagId: 8, label: "bug" }, null)).toEqual([]);
  });

  it("warns of a label that starts a bot, compared exactly", () => {
    expect(tagMarks({ key: 1, tagId: 7, label: " triage:auto " }, tags).map((m) => m.id)).toEqual(["trigger"]);
    expect(tagMarks({ key: 1, tagId: 7, label: "needs:approval" }, null).map((m) => m.id)).toEqual(["trigger"]);
    expect(tagMarks({ key: 1, tagId: 7, label: "Triage:auto" }, tags)).toEqual([]);
  });
});
