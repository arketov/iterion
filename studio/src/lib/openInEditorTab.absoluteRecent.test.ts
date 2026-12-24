// @vitest-environment jsdom
//
// Open recent with an entry an earlier version wrote as an absolute path
// (ТС-5.41). The server's answer is replaced: the absolute string is answered
// with the path relative to the project. The tab is looked for by the entry's
// string, then by the name in the answer; an existing tab of that name is
// activated and not read over, otherwise a new tab takes the answered name. The
// entry in the recents stays as it was written: it is not migrated.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import * as client from "@/api/client";
import { createEmptyDocument } from "@/lib/defaults";
import { getOrCreateDocumentStore } from "@/store/document";
import { useRecentsStore } from "@/store/recents";
import { useTabsStore } from "@/store/tabs";

import { openFileInNewTab } from "./openInEditorTab";

vi.mock("@/api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/client")>();
  return { ...actual, openFile: vi.fn(), parseSource: vi.fn() };
});

type Opened = Awaited<ReturnType<typeof client.openFile>>;
const opened = (path: string, source = "workflow w:\n"): Opened =>
  ({ path, source, document: createEmptyDocument(), diagnostics: [] }) as unknown as Opened;

const ABS = "/home/me/proj/bots/flow.bot";
const REL = "bots/flow.bot";

function deps() {
  return { navigate: vi.fn(), addToast: vi.fn() };
}

beforeEach(() => {
  useTabsStore.setState({ tabs: [], activeEditorTabId: null, currentProjectKey: null });
  useRecentsStore.setState({ recents: [] });
});
afterEach(() => {
  vi.resetAllMocks();
});

describe("Open recent with an absolute entry from an earlier version", () => {
  it("activates the tab already named by the path in the answer, opens no new one and keeps the entry absolute", async () => {
    const existing = useTabsStore.getState().openTab("editor", { file: REL }, "flow.bot");
    getOrCreateDocumentStore(existing).getState().setCurrentSource("edited by the author");
    useTabsStore.getState().openTab("editor", { file: "bots/other.bot" }, "other.bot");
    vi.mocked(client.openFile).mockResolvedValueOnce(opened(REL, "from disk"));
    const d = deps();

    expect(await openFileInNewTab(ABS, d)).toBe("focused");

    expect(client.openFile).toHaveBeenCalledWith(ABS);
    expect(useTabsStore.getState().activeEditorTabId).toBe(existing);
    expect(useTabsStore.getState().tabs.filter((t) => t.kind === "editor")).toHaveLength(2);
    expect(getOrCreateDocumentStore(existing).getState().currentSource).toBe("edited by the author");
    expect(d.navigate).toHaveBeenCalledWith(`/editor?file=${encodeURIComponent(REL)}`);
    expect(useRecentsStore.getState().recents).toEqual([ABS]);
  });

  it("finds a tab still named by the entry's own string before asking the server", async () => {
    const existing = useTabsStore.getState().openTab("editor", { file: ABS }, "flow.bot");

    expect(await openFileInNewTab(ABS, deps())).toBe("focused");

    expect(client.openFile).not.toHaveBeenCalled();
    expect(useTabsStore.getState().activeEditorTabId).toBe(existing);
  });

  it("opens a new tab under the answered name when there is none, and the entry stays absolute", async () => {
    vi.mocked(client.openFile).mockResolvedValueOnce(opened(REL));
    const d = deps();

    expect(await openFileInNewTab(ABS, d)).toBe("opened");

    const tabs = useTabsStore.getState().tabs.filter((t) => t.kind === "editor");
    expect(tabs.map((t) => t.params.file)).toEqual([REL]);
    expect(d.navigate).toHaveBeenCalledWith(`/editor?file=${encodeURIComponent(REL)}`);
    expect(useRecentsStore.getState().recents).toEqual([ABS]);
  });
});
