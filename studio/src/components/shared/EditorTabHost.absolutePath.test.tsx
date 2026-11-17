// @vitest-environment jsdom
//
// A tab named by an absolute string — a run's file the console could not
// reduce, a tab saved by an earlier version, an external link — loads by that
// string, and the open route names the file under the project folder by its
// path relative to it (ТС-5.37…ТС-5.40). The server's answer is replaced here:
// the absolute string is answered with the relative `path`.
//
// The tab is rebound once, on load, before any edit: its label follows, and
// the address of the tab on screen is rewritten to the new `file` with its
// other parameters (`node`, `from`); a tab off screen leaves the address
// alone. Two tabs of one file stay two. A refusal with the code
// `outside_project` is the load error state like any refusal.
//
// The router is the real wouter on jsdom's history, so the address the tests
// read is the one the app would show.
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const addToast = vi.fn();
const noop = () => {};
vi.mock("@/store/ui", () => ({
  useUIStore: (sel: (s: unknown) => unknown) =>
    sel({
      addToast,
      openDiagnosticsPanel: noop,
      toggleLibraryPanel: noop,
      libraryExpanded: false,
      setFilePickerOpen: noop,
      activeWorkflowName: null,
      setActiveWorkflowName: noop,
    }),
}));
vi.mock("@/api/runs/artifacts", () => ({ findDraftBotSource: vi.fn().mockResolvedValue(null) }));
const openFile = vi.fn();
vi.mock("@/api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/client")>();
  return {
    ...actual,
    openFile: (...a: unknown[]) => openFile(...a),
    parseSource: vi.fn(),
    listExampleEntries: vi.fn(),
    parseBotSourceEditorPath: () => null,
  };
});
vi.mock("@/components/EditorView", () => ({ default: () => <div /> }));

import { ApiError } from "@/api/client";
import { createEmptyDocument } from "@/lib/defaults";
import { useBotsStore } from "@/store/bots";
import { getOrCreateDocumentStore } from "@/store/document";
import { useTabsStore } from "@/store/tabs";

import EditorTabHost from "./EditorTabHost";

const ABS = "/home/me/proj/bots/flow.bot";
const REL = "bots/flow.bot";

function Host({ tabId }: { tabId: string }) {
  const tab = useTabsStore((s) => s.tabs.find((t) => t.id === tabId));
  return <EditorTabHost tabId={tabId} file={tab?.params.file} draft={tab?.params.draft} />;
}

function mount(tabId: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  return render(
    <QueryClientProvider client={qc}>
      <Host tabId={tabId} />
    </QueryClientProvider>,
  );
}

const answer = (path: string, source = "ON DISK") => ({
  source,
  document: createEmptyDocument(),
  diagnostics: [],
  path,
});
const tabOf = (id: string) => useTabsStore.getState().tabs.find((t) => t.id === id);
const state = (id: string) => getOrCreateDocumentStore(id).getState();

beforeEach(() => {
  addToast.mockClear();
  openFile.mockReset();
  useBotsStore.setState({ bots: [], loading: false, error: null, discoveryErrors: [] });
  useTabsStore.setState({ tabs: [], activeEditorTabId: null, activeRunTabId: null });
  window.history.replaceState(null, "", "/");
});
afterEach(cleanup);

describe("a tab named by an absolute string, answered by the path relative to the project", () => {
  it("rebinds the tab on screen, renames it, and keeps node and from in the address", async () => {
    window.history.replaceState(null, "", `/editor?file=${encodeURIComponent(ABS)}&node=plan&from=run-1`);
    const tabId = useTabsStore.getState().openTab("editor", { file: ABS }, "Run view");
    expect(useTabsStore.getState().activeEditorTabId).toBe(tabId);
    openFile.mockResolvedValue(answer(REL));

    mount(tabId);

    await waitFor(() => expect(tabOf(tabId)?.params.file).toBe(REL));
    await waitFor(() => expect(tabOf(tabId)?.label).toBe("flow.bot"));
    expect(state(tabId).currentFilePath).toBe(REL);
    expect(state(tabId).currentSource).toBe("ON DISK");
    const search = new URLSearchParams(window.location.search);
    expect(search.get("file")).toBe(REL);
    expect(search.get("node")).toBe("plan");
    expect(search.get("from")).toBe("run-1");
    // Read once: the rebound tab does not fetch the file again.
    await new Promise((r) => setTimeout(r, 20));
    expect(openFile).toHaveBeenCalledTimes(1);
    expect(openFile).toHaveBeenCalledWith(ABS);
  });

  it("rebinds a tab that is not on screen and leaves the address alone", async () => {
    const background = useTabsStore.getState().openTab("editor", { file: ABS }, "Run view");
    const other = useTabsStore.getState().openTab("editor", { file: "bots/other.bot" }, "other.bot");
    expect(useTabsStore.getState().activeEditorTabId).toBe(other);
    const address = `/editor?file=${encodeURIComponent("bots/other.bot")}&node=n9&from=run-9`;
    window.history.replaceState(null, "", address);
    openFile.mockResolvedValue(answer(REL));

    mount(background);

    await waitFor(() => expect(tabOf(background)?.params.file).toBe(REL));
    await waitFor(() => expect(tabOf(background)?.label).toBe("flow.bot"));
    expect(window.location.pathname + window.location.search).toBe(address);
    expect(useTabsStore.getState().activeEditorTabId).toBe(other);
  });

  it("keeps two tabs of one file as two, with the edits of both in place", async () => {
    const first = useTabsStore.getState().openTab("editor", { file: REL }, "flow.bot");
    state(first).setCurrentSource("FIRST TAB EDIT");
    const second = useTabsStore.getState().openTab("editor", { file: ABS }, "Run view");
    openFile.mockResolvedValue(answer(REL, "SECOND TAB FROM DISK"));

    mount(second);

    await waitFor(() => expect(tabOf(second)?.params.file).toBe(REL));
    const files = useTabsStore.getState().tabs.map((t) => t.params.file);
    expect(files).toEqual([REL, REL]);
    expect(useTabsStore.getState().tabs).toHaveLength(2);
    expect(state(first).currentSource).toBe("FIRST TAB EDIT");
    expect(state(second).currentSource).toBe("SECOND TAB FROM DISK");
  });

  it("shows the load error state with Retry and Close for outside_project, and changes neither the tab nor the address", async () => {
    const address = `/editor?file=${encodeURIComponent("/elsewhere/flow.bot")}&node=plan&from=run-1`;
    window.history.replaceState(null, "", address);
    const tabId = useTabsStore.getState().openTab("editor", { file: "/elsewhere/flow.bot" }, "Run view");
    openFile.mockRejectedValue(
      new ApiError(400, "API error 400: path is outside the project folder", "outside_project"),
    );

    mount(tabId);

    await waitFor(() => expect(screen.getByText(/couldn't reload/i)).toBeTruthy());
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Close tab" })).toBeTruthy();
    expect(tabOf(tabId)?.params).toEqual({ file: "/elsewhere/flow.bot" });
    expect(tabOf(tabId)?.label).toBe("Run view");
    expect(window.location.pathname + window.location.search).toBe(address);

    // Retry asks again, with the same string.
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(openFile).toHaveBeenCalledTimes(2));
    expect(openFile).toHaveBeenLastCalledWith("/elsewhere/flow.bot");
  });
});
