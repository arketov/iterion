import { describe, expect, it } from "vitest";

import type { NativeBoard, NativeIssue } from "@/api/native";

import {
  buildEditPatch,
  conflictKeys,
  dirtyKeys,
  formFromIssue,
  mergeLive,
  resolveKeys,
} from "./issueDraftDiff";

const board = {
  states: [{ name: "todo" }],
  fields: [{ name: "est", type: "number" }],
} as unknown as NativeBoard;

const issue: NativeIssue = {
  id: "i1",
  title: "  T  ",
  body: "text\n",
  state: "todo",
  labels: ["a"],
  priority: 1,
  assignee: "bob",
  bot: "b",
  bot_args: { x: "1" },
  fields: { est: 3 },
  created_at: "2026-12-03T10:00:00Z",
  updated_at: "2026-12-03T10:00:00Z",
};

const base = () => formFromIssue(issue, board, "");

describe("buildEditPatch", () => {
  it("sends only priority when only priority changed", () => {
    const form = { ...base(), priority: 5 };
    const patch = buildEditPatch(form, base(), board);
    expect(Object.keys(patch)).toEqual(["priority"]);
    expect(patch.priority).toBe(5);
  });

  it("sends nothing for an untouched form even with untrimmed title/body", () => {
    expect(buildEditPatch(base(), base(), board)).toEqual({});
  });

  it("trims a changed title and body on send", () => {
    const form = { ...base(), title: " new ", body: "b\n" };
    expect(buildEditPatch(form, base(), board)).toEqual({ title: "new", body: "b" });
  });

  it("sends a cleared assignee as an empty string and cleared bot_args as {}", () => {
    const form = { ...base(), assignee: "", botArgs: {} };
    expect(buildEditPatch(form, base(), board)).toEqual({ assignee: "", bot_args: {} });
  });

  it("sends only the changed board field, typed", () => {
    const form = { ...base(), fields: { est: "7" } };
    expect(buildEditPatch(form, base(), board)).toEqual({ fields: { est: 7 } });
  });

  it("sends external only when the repo choice changed", () => {
    const external = { provider: "github", connection_id: "c", repo: "o/r" };
    expect(buildEditPatch(base(), base(), board, { external })).toEqual({});
    const form = { ...base(), repoKey: "c::o/r" };
    expect(buildEditPatch(form, base(), board, { external })).toEqual({ external });
  });
});

describe("conflictKeys", () => {
  it("flags a key the operator edited and the server changed to something else", () => {
    const form = { ...base(), labels: ["a", "mine"] };
    const live = { ...base(), labels: ["a", "bot"] };
    expect(conflictKeys(form, base(), live)).toEqual(["labels"]);
  });

  it("does not flag a key when live equals what the operator typed", () => {
    const form = { ...base(), labels: ["a", "x"] };
    const live = { ...base(), labels: ["a", "x"] };
    expect(conflictKeys(form, base(), live)).toEqual([]);
  });

  it("does not flag a key the operator did not touch", () => {
    const live = { ...base(), labels: ["a", "bot"] };
    expect(conflictKeys(base(), base(), live)).toEqual([]);
  });
});

describe("mergeLive / resolveKeys", () => {
  it("takes live values for untouched keys and keeps the operator's edits", () => {
    const form = { ...base(), priority: 9 };
    const live = { ...base(), labels: ["a", "b"], botArgs: { x: "1", y: "2" }, priority: 4 };
    const merged = mergeLive(form, base(), live)!;
    expect(merged.form.labels).toEqual(["a", "b"]);
    expect(merged.form.botArgs).toEqual({ x: "1", y: "2" });
    expect(merged.form.priority).toBe(9);
    expect(dirtyKeys(merged.form, merged.baseline)).toEqual(["priority"]);
  });

  it("returns null when live adds nothing", () => {
    expect(mergeLive(base(), base(), base())).toBeNull();
  });

  it("keepMine rebases onto live but keeps the key dirty; take replaces it", () => {
    const form = { ...base(), labels: ["mine"] };
    const live = { ...base(), labels: ["bot"] };
    const kept = resolveKeys(form, base(), live, ["labels"], true);
    expect(kept.form.labels).toEqual(["mine"]);
    expect(dirtyKeys(kept.form, kept.baseline)).toEqual(["labels"]);
    const taken = resolveKeys(form, base(), live, ["labels"], false);
    expect(taken.form.labels).toEqual(["bot"]);
    expect(dirtyKeys(taken.form, taken.baseline)).toEqual([]);
  });
});
