// @vitest-environment jsdom
//
// File → "Open from disk…". The shell's dialog request is replaced, the
// availability flag goes through the pane channel's own test seam, and the
// server's open-by-path is replaced (200 with a relative `path`, 400 with an
// `error_code`, ...). The common error toast and the confirm dialog are the
// real ones. Every File-menu scenario runs on a document with unsaved edits
// unless it says otherwise, so "no confirm" is a claim with something to lose.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({
  openFile: vi.fn(),
  listExamples: vi.fn(async () => [] as string[]),
}));
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  ...api,
}));
const navigate = vi.hoisted(() => vi.fn());
vi.mock("wouter", () => ({
  useLocation: () => ["/editor", navigate],
  useSearch: () => "",
  Link: ({ children }: { children: React.ReactNode }) => <span>{children}</span>,
}));
vi.mock("@/auth/AuthContext", () => ({
  useAuth: () => ({ activeTeamID: "t" }),
  useMaybeAuth: () => null,
}));
vi.mock("@/components/Editor/BundleFilesDrawer", () => ({ default: () => null }));
vi.mock("@/components/shared/ShortcutsHelp", () => ({
  default: ({ open }: { open: boolean }) => (open ? <div /> : null),
}));
vi.mock("@/lib/desktopFilePicker", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/desktopFilePicker")>();
  return { ...actual, pickWorkflowFileViaShell: vi.fn() };
});

import { ApiError } from "@/api/client";
import type { ServerInfo } from "@/api/types";
import { EditorTabActiveContext } from "@/components/Editor/editorTabActive";
import { createEmptyDocument } from "@/lib/defaults";
import {
  FileDialogError,
  pickWorkflowFileViaShell,
  setFilePickerEnvForTest,
  type FilePickerWindow,
} from "@/lib/desktopFilePicker";
import { REPLACE_DEADLINE_MS } from "@/lib/replaceDocument";
import { DocumentStoreProvider, getOrCreateDocumentStore, type DocumentStore } from "@/store/document";
import { useRecentsStore } from "@/store/recents";
import { useServerInfoStore } from "@/store/serverInfo";
import { useTabsStore } from "@/store/tabs";
import { useUIStore } from "@/store/ui";

import Toolbar from "./Toolbar";

type Opened = Awaited<ReturnType<typeof api.openFile>>;
const opened = (path?: string, source = "workflow from_disk:\n"): Opened =>
  ({ path, source, document: createEmptyDocument(), diagnostics: [] }) as unknown as Opened;

const ABS = "C:\\Users\\me\\proj\\bots\\flow.bot";
const REL = "bots/flow.bot";
const WORK_DIR = "C:\\Users\\me\\proj";
const ACTIVE = "bots/active.bot";

const postMessage = vi.fn();

// An environment seen by canOpenFromDisk: a pane of the desktop or not.
function setEnv(desktopPane: boolean) {
  const win = {
    parent: { postMessage },
    location: { origin: "http://wails.localhost" },
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    setTimeout: vi.fn(() => 0),
    clearTimeout: vi.fn(),
  } as unknown as FilePickerWindow;
  setFilePickerEnvForTest({ window: win, isDesktopPane: () => desktopPane });
}

// `workDir: null` = server info without a work_dir (`undefined` would pick the default).
function setInfo(mode: string | null, workDir: string | null = WORK_DIR) {
  useServerInfoStore.setState({
    info: mode === null ? null : ({ mode, work_dir: workDir ?? undefined } as unknown as ServerInfo),
    loading: false,
    error: null,
  });
}

/** The active editor tab, bound to ACTIVE; with unsaved edits unless `dirty` is false. */
function activeTab({ dirty = true, file = ACTIVE }: { dirty?: boolean; file?: string } = {}) {
  const id = useTabsStore.getState().openTab("editor", { file }, file);
  const store = getOrCreateDocumentStore(id);
  store.getState().setDocument(createEmptyDocument());
  store.getState().setCurrentFilePath(file);
  store.getState().setCurrentSource("workflow active:\n");
  store.getState().markSaved();
  if (dirty) {
    store.getState().setDocument(createEmptyDocument());
    expect(store.getState().hasUnsavedWork()).toBe(true);
  }
  return { id, store };
}

function mountToolbar(store: DocumentStore) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <DocumentStoreProvider store={store}>
        <EditorTabActiveContext.Provider value={true}>
          <main>
            <Toolbar />
          </main>
        </EditorTabActiveContext.Provider>
      </DocumentStoreProvider>
    </QueryClientProvider>,
  );
}

async function openMenu(): Promise<HTMLElement[]> {
  fireEvent.keyDown(screen.getByRole("button", { name: "File menu" }), { key: "Enter" });
  return screen.findAllByRole("menuitem");
}
const diskItem = () => screen.queryByRole("menuitem", { name: /Open from disk…/ });

async function chooseDisk() {
  await openMenu();
  const item = diskItem();
  expect(item).toBeTruthy();
  await act(async () => {
    fireEvent.click(item as HTMLElement);
  });
}

const toastTexts = () => useUIStore.getState().toasts.map((t) => t.message);
const editorTabs = () => useTabsStore.getState().tabs.filter((t) => t.kind === "editor");
const discardPrompt = () => screen.queryByText("Discard unsaved changes?");

beforeEach(() => {
  window.history.replaceState({}, "", "/");
  useUIStore.setState({ filePickerOpen: false, toasts: [] });
  useTabsStore.setState({ tabs: [], activeEditorTabId: null, currentProjectKey: null });
  useRecentsStore.setState({ recents: ["kept.bot"] });
  setEnv(true);
  setInfo("local");
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  setFilePickerEnvForTest(null);
  useServerInfoStore.setState({ info: null, loading: false, error: null });
  vi.mocked(pickWorkflowFileViaShell).mockReset();
  api.openFile.mockReset();
  navigate.mockReset();
  postMessage.mockReset();
});

describe("File menu: showing the item (ФТ-1, ФТ-9, ФТ-10)", () => {
  it("puts Open from disk… between Open… and Import copy from disk…, with no shortcut label (ТС-5.1)", async () => {
    mountToolbar(activeTab().store);
    const items = (await openMenu()).map((i) => i.textContent ?? "");
    const open = items.findIndex((t) => /^Open…/.test(t));
    expect(open).toBeGreaterThanOrEqual(0);
    expect(items[open + 1]).toBe("Open from disk…");
    expect(items[open + 2]).toBe("Import copy from disk…");
    expect(items[open]).toContain("Ctrl+O");
  });

  it.each([
    ["the cloud server", true, "cloud"],
    ["an ordinary browser", false, "local"],
    ["a browser workspace pane", false, "local"],
    ["the server info not loaded", true, null],
  ] as const)("has no item for %s, and Open… and Import copy from disk… stay (ТС-5.3)", async (_label, desktopPane, mode) => {
    setEnv(desktopPane);
    setInfo(mode);
    mountToolbar(activeTab().store);
    const items = (await openMenu()).map((i) => i.textContent ?? "");
    expect(diskItem()).toBeNull();
    expect(items.some((t) => /^Open…/.test(t))).toBe(true);
    expect(items).toContain("Import copy from disk…");
  });

  it("appears once the server info loads as local (ТС-5.4)", async () => {
    setInfo(null);
    mountToolbar(activeTab().store);
    await openMenu();
    expect(diskItem()).toBeNull();
    act(() => setInfo("local"));
    expect(diskItem()).toBeTruthy();
  });

  it("leaves Ctrl+O answering with the searchable picker and never asks the shell (ТС-5.5)", () => {
    mountToolbar(activeTab().store);
    fireEvent.keyDown(window, { key: "o", ctrlKey: true });
    expect(useUIStore.getState().filePickerOpen).toBe(true);
    expect(pickWorkflowFileViaShell).not.toHaveBeenCalled();
  });
});

describe("File menu: the request to the shell (ТС-5.6)", () => {
  it("asks once with the work_dir of the server info", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("");
    mountToolbar(activeTab().store);
    await chooseDisk();
    expect(pickWorkflowFileViaShell).toHaveBeenCalledTimes(1);
    expect(pickWorkflowFileViaShell).toHaveBeenCalledWith(WORK_DIR);
  });

  it("asks with an empty string when the server info has no work_dir", async () => {
    setInfo("local", null);
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("");
    mountToolbar(activeTab().store);
    await chooseDisk();
    expect(pickWorkflowFileViaShell).toHaveBeenCalledWith("");
  });
});

describe("File menu: outcomes that open nothing (ТС-5.7…ТС-5.15)", () => {
  /** The document, the tabs, the recents and the confirm are as they were. */
  function expectNothingChanged(store: DocumentStore) {
    expect(store.getState().currentFilePath).toBe(ACTIVE);
    expect(store.getState().currentSource).toBe("workflow active:\n");
    expect(store.getState().hasUnsavedWork()).toBe(true);
    expect(editorTabs()).toHaveLength(1);
    expect(useRecentsStore.getState().recents).toEqual(["kept.bot"]);
    expect(discardPrompt()).toBeNull();
  }

  it("cancel: no open request, no message, no confirm (ТС-5.7)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("");
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    expect(api.openFile).not.toHaveBeenCalled();
    expect(toastTexts()).toEqual([]);
    expectNothingChanged(store);
  });

  it.each([
    ["dialog crashed", "Open from disk failed: dialog crashed"],
    ["permission denied", "Open from disk failed: Permission denied"],
  ])("a dialog failure with %j is the error toast, no open request, no confirm (ТС-5.8)", async (text, expected) => {
    vi.mocked(pickWorkflowFileViaShell).mockRejectedValueOnce(new FileDialogError("dialog_failed", text));
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    expect(toastTexts()).toEqual([expected]);
    expect(api.openFile).not.toHaveBeenCalled();
    expectNothingChanged(store);
  });

  it.each([
    ["not_local", "Open from disk is available for local projects only"],
    ["unsupported_version", "The desktop shell does not support this request version"],
    ["no_response", "The desktop shell did not respond"],
    ["not_available", "Not available in browser mode"],
  ] as const)("the channel's %s failure shows its text word for word (ТС-5.9)", async (code, text) => {
    vi.mocked(pickWorkflowFileViaShell).mockRejectedValueOnce(new FileDialogError(code));
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    expect(toastTexts()).toEqual([`Open from disk failed: ${text}`]);
    expect(api.openFile).not.toHaveBeenCalled();
    expectNothingChanged(store);
  });

  it("busy shows nothing and changes nothing (ТС-5.10)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockRejectedValueOnce(new FileDialogError("busy"));
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    expect(toastTexts()).toEqual([]);
    expect(api.openFile).not.toHaveBeenCalled();
    expectNothingChanged(store);
  });

  it("outside_project is the warning with the file's name and Import copy…, and no confirm (ТС-5.11)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    api.openFile.mockRejectedValueOnce(new ApiError(400, "API error 400: outside", "outside_project"));
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    await waitFor(() => expect(toastTexts()).toHaveLength(1));
    expect(toastTexts()[0]).toBe(
      "flow.bot is outside this project, so it was not opened. Use Import copy… to open a copy of it.",
    );
    expect(useUIStore.getState().toasts[0]?.type).toBe("warning");
    expectNothingChanged(store);
  });

  it("not_workflow_file is the warning without a word about recents; the recents are untouched (ТС-5.12)", async () => {
    const dotEnv = "C:\\Users\\me\\proj\\.env";
    useRecentsStore.setState({ recents: ["kept.bot", dotEnv] });
    const push = vi.spyOn(useRecentsStore.getState(), "pushRecent");
    const remove = vi.spyOn(useRecentsStore.getState(), "removeRecent");
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(dotEnv);
    api.openFile.mockRejectedValueOnce(new ApiError(400, "API error 400: not a workflow", "not_workflow_file"));
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    await waitFor(() => expect(toastTexts()).toHaveLength(1));
    expect(toastTexts()[0]).toBe(".env is not a workflow file, so it was not opened. Only .bot files open here.");
    expect(toastTexts()[0]).not.toMatch(/recent|недавн/i);
    expect(push).not.toHaveBeenCalled();
    expect(remove).not.toHaveBeenCalled();
    expect(useRecentsStore.getState().recents).toEqual(["kept.bot", dotEnv]);
    expect(store.getState().currentSource).toBe("workflow active:\n");
    expect(discardPrompt()).toBeNull();
    push.mockRestore();
    remove.mockRestore();
  });

  it.each([
    [404, "API error 404: gone", "Open failed: Not found"],
    [403, "API error 403: no", "Open failed: Refused or rate-limited"],
    [500, "API error 500: boom", "Open failed: Server error"],
  ])("status %i is the error toast 'Open failed' (ТС-5.13)", async (status, message, expected) => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    api.openFile.mockRejectedValueOnce(new ApiError(status, message));
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    await waitFor(() => expect(toastTexts()).toEqual([expected]));
    expect(toastTexts()[0]).not.toMatch(/recent/i);
    expectNothingChanged(store);
  });

  it.each([
    ["Failed to fetch", "Open failed: Network unreachable"],
    ["connection refused", "Open failed: Can't reach the server"],
  ])("a network error %j is the error toast 'Open failed' (ТС-5.14)", async (text, expected) => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    api.openFile.mockRejectedValueOnce(new TypeError(text));
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    await waitFor(() => expect(toastTexts()).toEqual([expected]));
    expectNothingChanged(store);
  });

  it("a 400 without a code is an error toast, not the 'outside project' warning (ТС-5.15)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    api.openFile.mockRejectedValueOnce(new ApiError(400, "API error 400: invalid path"));
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    await waitFor(() => expect(toastTexts()).toHaveLength(1));
    expect(toastTexts()[0]).toMatch(/^Open failed:.*invalid path/);
    expect(toastTexts()[0]).not.toContain("outside this project");
    expectNothingChanged(store);
  });

  it("a 200 without a path opens nothing and asks nothing (ТС-5.15)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    api.openFile.mockResolvedValueOnce(opened(undefined));
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    await waitFor(() => expect(toastTexts()).toEqual(["Open failed: the answer has no file path"]));
    expectNothingChanged(store);
  });
});

describe("File menu: a file inside the project (ТС-5.26…ТС-5.32)", () => {
  it("replaces a saved document at once, bound to the answered path, with the path in the recents and no confirm (ТС-5.26)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    api.openFile.mockResolvedValueOnce(opened(REL, "workflow from_disk:\n"));
    const { store } = activeTab({ dirty: false });
    mountToolbar(store);
    await chooseDisk();
    await waitFor(() => expect(store.getState().currentFilePath).toBe(REL));

    expect(api.openFile.mock.calls[0]?.[0]).toBe(ABS);
    expect(store.getState().currentSource).toBe("workflow from_disk:\n");
    expect(store.getState().hasUnsavedWork()).toBe(false);
    expect(useRecentsStore.getState().recents).toEqual([REL, "kept.bot"]);
    expect(JSON.stringify(useRecentsStore.getState().recents)).not.toContain("Users");
    expect(discardPrompt()).toBeNull();
    expect(toastTexts()).toEqual([]);
  });

  it("asks only after the server has answered: shell, open by path, then the confirm (ТС-5.27)", async () => {
    const calls: string[] = [];
    vi.mocked(pickWorkflowFileViaShell).mockImplementationOnce(async () => {
      calls.push("shell");
      return ABS;
    });
    let answer: (o: Opened) => void = () => {};
    api.openFile.mockImplementationOnce(
      () =>
        new Promise<Opened>((resolve) => {
          calls.push("open");
          answer = resolve;
        }),
    );
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    await waitFor(() => expect(calls).toEqual(["shell", "open"]));
    // the dialog is gone and the server has not answered: nothing to ask yet
    expect(discardPrompt()).toBeNull();
    await act(async () => {
      answer(opened(REL));
    });
    expect(await screen.findByText("Discard unsaved changes?")).toBeTruthy();
    expect(store.getState().currentFilePath).toBe(ACTIVE);
  });

  it("replaces the document and records the path when the author discards (ТС-5.28)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    api.openFile.mockResolvedValueOnce(opened(REL, "workflow from_disk:\n"));
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    fireEvent.click(await screen.findByRole("button", { name: "Discard" }));
    await waitFor(() => expect(store.getState().currentFilePath).toBe(REL));
    expect(store.getState().currentSource).toBe("workflow from_disk:\n");
    expect(store.getState().hasUnsavedWork()).toBe(false);
    expect(useRecentsStore.getState().recents).toEqual([REL, "kept.bot"]);
  });

  it("changes nothing, records nothing and says nothing when the author declines (ТС-5.29)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    api.openFile.mockResolvedValueOnce(opened(REL));
    const { store } = activeTab();
    mountToolbar(store);
    await chooseDisk();
    fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(discardPrompt()).toBeNull());
    expect(store.getState().currentFilePath).toBe(ACTIVE);
    expect(store.getState().hasUnsavedWork()).toBe(true);
    expect(useRecentsStore.getState().recents).toEqual(["kept.bot"]);
    expect(toastTexts()).toEqual([]);
  });

  it("asks about edits made while the server was answering, and does not lose them quietly (ТС-5.30)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    let answer: (o: Opened) => void = () => {};
    api.openFile.mockImplementationOnce(() => new Promise<Opened>((resolve) => (answer = resolve)));
    const { store } = activeTab({ dirty: false });
    mountToolbar(store);
    await chooseDisk();
    await waitFor(() => expect(api.openFile).toHaveBeenCalled());
    // typed while the server answers
    act(() => store.getState().setDocument(createEmptyDocument()));
    await act(async () => {
      answer(opened(REL));
    });
    expect(await screen.findByText("Discard unsaved changes?")).toBeTruthy();
    expect(store.getState().currentFilePath).toBe(ACTIVE);
    expect(store.getState().hasUnsavedWork()).toBe(true);
    expect(toastTexts()).toEqual([]);
  });

  it("just activates the other tab that holds the file: no confirm, its document and the recents stay (ТС-5.31)", async () => {
    const other = useTabsStore.getState().openTab("editor", { file: REL }, "flow.bot");
    getOrCreateDocumentStore(other).getState().setCurrentSource("unsaved work");
    const { id, store } = activeTab();
    expect(useTabsStore.getState().activeEditorTabId).toBe(id);
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    api.openFile.mockResolvedValueOnce(opened(REL, "fresh from disk"));
    mountToolbar(store);
    await chooseDisk();
    await waitFor(() => expect(useTabsStore.getState().activeEditorTabId).toBe(other));

    expect(navigate).toHaveBeenCalledWith(`/editor?file=${encodeURIComponent(REL)}`);
    expect(discardPrompt()).toBeNull();
    expect(editorTabs()).toHaveLength(2);
    expect(getOrCreateDocumentStore(other).getState().currentSource).toBe("unsaved work");
    expect(store.getState().currentFilePath).toBe(ACTIVE);
    expect(store.getState().hasUnsavedWork()).toBe(true);
    expect(useRecentsStore.getState().recents).toEqual(["kept.bot"]);
    expect(toastTexts()).toEqual([]);
  });

  it("does nothing when the file is the active tab's own: edits stay, no confirm, no second reading applied (ТС-5.32)", async () => {
    const { id, store } = activeTab({ file: REL });
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    api.openFile.mockResolvedValueOnce(opened(REL, "fresh from disk"));
    mountToolbar(store);
    await chooseDisk();
    await waitFor(() => expect(api.openFile).toHaveBeenCalled());
    await act(async () => {});

    expect(discardPrompt()).toBeNull();
    expect(useTabsStore.getState().activeEditorTabId).toBe(id);
    expect(navigate).not.toHaveBeenCalled();
    expect(editorTabs()).toHaveLength(1);
    expect(store.getState().currentSource).toBe("workflow active:\n");
    expect(store.getState().hasUnsavedWork()).toBe(true);
    expect(useRecentsStore.getState().recents).toEqual(["kept.bot"]);
    expect(toastTexts()).toEqual([]);
  });
});

describe("File menu: waiting for the server", () => {
  it("shows the toolbar's Loading… only while the server answers, not while the dialog is open", async () => {
    let pick: (p: string) => void = () => {};
    vi.mocked(pickWorkflowFileViaShell).mockImplementationOnce(() => new Promise<string>((r) => (pick = r)));
    let answer: (o: Opened) => void = () => {};
    api.openFile.mockImplementationOnce(() => new Promise<Opened>((resolve) => (answer = resolve)));
    const { store } = activeTab({ dirty: false });
    mountToolbar(store);
    await chooseDisk();
    expect(screen.queryByText("Loading…")).toBeNull();
    await act(async () => {
      pick(ABS);
    });
    await waitFor(() => expect(screen.getByText("Loading…")).toBeTruthy());
    await act(async () => {
      answer(opened(REL));
    });
    await waitFor(() => expect(screen.queryByText("Loading…")).toBeNull());
  });

  it("gives up after the same 60 s as Open…: the document is unchanged and the toast names the file (ТС-5.26 error path)", async () => {
    vi.useFakeTimers();
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    api.openFile.mockImplementationOnce(() => new Promise<Opened>(() => {}));
    const { store } = activeTab();
    mountToolbar(store);
    // Not chooseDisk(): its findBy… polls on timers, which are fake here.
    fireEvent.keyDown(screen.getByRole("button", { name: "File menu" }), { key: "Enter" });
    fireEvent.click(screen.getByRole("menuitem", { name: /Open from disk…/ }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REPLACE_DEADLINE_MS + 1);
    });
    expect(toastTexts()).toHaveLength(1);
    expect(toastTexts()[0]).toMatch(/^Open failed: .*did not answer the request for flow\.bot within 60 s/);
    expect(store.getState().currentFilePath).toBe(ACTIVE);
    expect(store.getState().hasUnsavedWork()).toBe(true);
    expect(discardPrompt()).toBeNull();
    expect(useRecentsStore.getState().recents).toEqual(["kept.bot"]);
  });

  it("drops the answer of an earlier pick when a later one was made, quietly", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(`${WORK_DIR}\\a.bot`).mockResolvedValueOnce(`${WORK_DIR}\\b.bot`);
    const answers: Array<(o: Opened) => void> = [];
    api.openFile.mockImplementation(() => new Promise<Opened>((resolve) => answers.push(resolve)));
    const { store } = activeTab({ dirty: false });
    mountToolbar(store);
    await chooseDisk();
    await chooseDisk();
    await waitFor(() => expect(answers).toHaveLength(2));
    await act(async () => {
      answers[0]?.(opened("a.bot"));
    });
    expect(store.getState().currentFilePath).toBe(ACTIVE);
    await act(async () => {
      answers[1]?.(opened("b.bot"));
    });
    await waitFor(() => expect(store.getState().currentFilePath).toBe("b.bot"));
    expect(useRecentsStore.getState().recents).toEqual(["b.bot", "kept.bot"]);
    expect(toastTexts()).toEqual([]);
  });
});

describe("File menu: the toolbar goes away before the dialog answers (ТС-5.33)", () => {
  it("sends no open request, shows nothing and changes nothing", async () => {
    let answer: (path: string) => void = () => {};
    vi.mocked(pickWorkflowFileViaShell).mockImplementation(() => new Promise<string>((resolve) => (answer = resolve)));
    const { store } = activeTab();
    const { unmount } = mountToolbar(store);
    await chooseDisk();
    unmount();
    await act(async () => {
      answer(ABS);
    });
    expect(api.openFile).not.toHaveBeenCalled();
    expect(toastTexts()).toEqual([]);
    expect(store.getState().currentFilePath).toBe(ACTIVE);
    expect(useRecentsStore.getState().recents).toEqual(["kept.bot"]);
  });
});
