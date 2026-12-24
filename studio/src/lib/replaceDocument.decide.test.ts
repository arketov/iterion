import { afterEach, describe, expect, it } from "vitest";

import { createEmptyDocument } from "@/lib/defaults";
import { createDocumentStore } from "@/store/document";
import { useUIStore } from "@/store/ui";

import { replaceDocument } from "./replaceDocument";

// `decide`: the question a replacement asks AFTER its answer is in (Open from
// disk… in the File menu). It sees the document as it is then.

function openStore() {
  const store = createDocumentStore();
  store.getState().setDocument(createEmptyDocument());
  store.getState().setCurrentFilePath("bots/a.bot");
  store.getState().markSaved();
  return store;
}

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

const applyPath = (answer: string, s: { setCurrentFilePath: (p: string) => void }) => s.setCurrentFilePath(answer);

afterEach(() => useUIStore.setState({ toasts: [] }));

describe("replaceDocument with decide", () => {
  it("applies when decide says yes", async () => {
    const store = openStore();
    const outcome = await replaceDocument(store, "b", async () => "bots/b.bot", applyPath, { decide: () => true });
    expect(outcome).toBe("applied");
    expect(store.getState().currentFilePath).toBe("bots/b.bot");
  });

  it("leaves the document alone and reports kept when decide says no", async () => {
    const store = openStore();
    const outcome = await replaceDocument(store, "b", async () => "bots/b.bot", applyPath, { decide: () => false });
    expect(outcome).toBe("kept");
    expect(store.getState().currentFilePath).toBe("bots/a.bot");
    expect(store.getState()._pendingIntent).toBeNull();
  });

  it("is not refused by an edit made while the answer was awaited, and decide sees that edit", async () => {
    const store = openStore();
    const answer = deferred<string>();
    let sawUnsaved = false;
    const run = replaceDocument(store, "b", () => answer.promise, applyPath, {
      decide: (_a, state) => {
        sawUnsaved = state.hasUnsavedWork();
        return true;
      },
    });
    store.getState().setDocument(createEmptyDocument());
    answer.resolve("bots/b.bot");
    expect(await run).toBe("applied");
    expect(sawUnsaved).toBe(true);
    expect(store.getState().currentFilePath).toBe("bots/b.bot");
    expect(useUIStore.getState().toasts).toEqual([]);
  });

  it("is superseded, with no question asked, when a newer replacement began meanwhile", async () => {
    const store = openStore();
    const answer = deferred<string>();
    let asked = false;
    const run = replaceDocument(store, "b", () => answer.promise, applyPath, {
      decide: () => {
        asked = true;
        return true;
      },
    });
    store.getState().beginReplace();
    answer.resolve("bots/b.bot");
    expect(await run).toBe("superseded");
    expect(asked).toBe(false);
    expect(store.getState().currentFilePath).toBe("bots/a.bot");
  });

  it("is superseded when a newer replacement began while decide was waiting", async () => {
    const store = openStore();
    const decision = deferred<boolean>();
    const run = replaceDocument(store, "b", async () => "bots/b.bot", applyPath, { decide: () => decision.promise });
    await Promise.resolve();
    await Promise.resolve();
    store.getState().beginReplace();
    decision.resolve(true);
    expect(await run).toBe("superseded");
    expect(store.getState().currentFilePath).toBe("bots/a.bot");
  });
});
