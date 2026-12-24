// @vitest-environment jsdom
//
// "Open from disk…" on the editor start pane. The shell's dialog request is
// replaced, the availability flag is switched through the pane-channel's own
// test seam, and the server's open-by-path is replaced (200 with a relative
// `path`, 400 with an `error_code`, ...). The common error toast is not.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

import * as client from "@/api/client";
import type { ServerInfo } from "@/api/types";
import { createEmptyDocument } from "@/lib/defaults";
import {
  FileDialogError,
  pickWorkflowFileViaShell,
  setFilePickerEnvForTest,
  type FilePickerWindow,
} from "@/lib/desktopFilePicker";
import { getOrCreateDocumentStore } from "@/store/document";
import { useRecentsStore } from "@/store/recents";
import { useServerInfoStore } from "@/store/serverInfo";
import { useTabsStore } from "@/store/tabs";
import { useUIStore } from "@/store/ui";

import ProjectFilesPanel from "./ProjectFilesPanel";

vi.mock("@/api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/client")>();
  return {
    ...actual,
    listFilesPage: vi.fn(async () => ({ files: [{ name: "bots/flow.bot", size: 10 }] })),
    openFile: vi.fn(),
  };
});
vi.mock("@/lib/desktopFilePicker", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/desktopFilePicker")>();
  return { ...actual, pickWorkflowFileViaShell: vi.fn() };
});

type Opened = Awaited<ReturnType<typeof client.openFile>>;
const opened = (path?: string, source = "workflow w:\n"): Opened =>
  ({ path, source, document: createEmptyDocument(), diagnostics: [] }) as unknown as Opened;

const ABS = "C:\\Users\\me\\proj\\bots\\flow.bot";
const REL = "bots/flow.bot";
const WORK_DIR = "C:\\Users\\me\\proj";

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

function renderPanel() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <ProjectFilesPanel />
    </QueryClientProvider>,
  );
}

const diskButton = () => screen.queryByRole("button", { name: /Open from disk…/ });
const toastTexts = () => useUIStore.getState().toasts.map((t) => t.message);
const editorTabs = () => useTabsStore.getState().tabs.filter((t) => t.kind === "editor");

async function clickDisk() {
  const btn = diskButton();
  expect(btn).toBeTruthy();
  await act(async () => {
    fireEvent.click(btn as HTMLElement);
  });
}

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
  setFilePickerEnvForTest(null);
  useServerInfoStore.setState({ info: null, loading: false, error: null });
  vi.mocked(pickWorkflowFileViaShell).mockReset();
  vi.mocked(client.openFile).mockReset();
  postMessage.mockReset();
});

describe("start pane: showing the button (ФТ-1, ФТ-9, ФТ-10)", () => {
  it("shows Open from disk… between Open… and Import copy… in a desktop pane on a local server (ТС-5.2)", async () => {
    renderPanel();
    await screen.findByText(REL);
    const names = screen.getAllByRole("button").map((b) => b.textContent ?? "");
    const open = names.findIndex((n) => /^Open…/.test(n));
    const disk = names.findIndex((n) => /Open from disk…/.test(n));
    const importCopy = names.findIndex((n) => /Import copy…/.test(n));
    expect(open).toBeGreaterThanOrEqual(0);
    expect(disk).toBe(open + 1);
    expect(importCopy).toBe(disk + 1);
    expect(diskButton()?.getAttribute("title")).toBe(
      "Pick a .bot file of this project in the system dialog and open it in a new tab. Save writes over that file.",
    );
  });

  it.each([
    ["the cloud server", true, "cloud"],
    ["an ordinary browser", false, "local"],
    ["a browser workspace pane", false, "local"],
    ["the server info not loaded", true, null],
  ] as const)("has no button for %s, and Open… and Import copy… stay (ТС-5.3)", async (_label, desktopPane, mode) => {
    setEnv(desktopPane);
    setInfo(mode);
    renderPanel();
    await screen.findByText(REL);
    expect(diskButton()).toBeNull();
    expect(screen.getByRole("button", { name: /^Open…/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: /Import copy…/ })).toBeTruthy();
  });

  it("appears once the server info loads as local (ТС-5.4)", async () => {
    setInfo(null);
    renderPanel();
    await screen.findByText(REL);
    expect(diskButton()).toBeNull();
    act(() => setInfo("local"));
    expect(diskButton()).toBeTruthy();
  });

  it("leaves Ctrl+O answering with the searchable picker and never asks the shell (ТС-5.5)", async () => {
    renderPanel();
    await screen.findByText(REL);
    fireEvent.keyDown(window, { key: "o", ctrlKey: true });
    expect(await screen.findByText("Open workflow")).toBeTruthy();
    expect(pickWorkflowFileViaShell).not.toHaveBeenCalled();
  });
});

describe("start pane: the request to the shell (ТС-5.6)", () => {
  it("asks once with the work_dir of the server info", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("");
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    expect(pickWorkflowFileViaShell).toHaveBeenCalledTimes(1);
    expect(pickWorkflowFileViaShell).toHaveBeenCalledWith(WORK_DIR);
  });

  it("asks with an empty string when the server info has no work_dir", async () => {
    setInfo("local", null);
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("");
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    expect(pickWorkflowFileViaShell).toHaveBeenCalledWith("");
  });
});

describe("start pane: outcomes that open nothing (ТС-5.7…ТС-5.15)", () => {
  function expectNothingChanged() {
    expect(editorTabs()).toHaveLength(0);
    expect(useRecentsStore.getState().recents).toEqual(["kept.bot"]);
  }

  it("cancel: no open request, no message (ТС-5.7)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("");
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    expect(client.openFile).not.toHaveBeenCalled();
    expect(toastTexts()).toEqual([]);
    expectNothingChanged();
  });

  it("a dialog failure is the error toast with the channel's text (ТС-5.8)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockRejectedValueOnce(new FileDialogError("dialog_failed", "dialog crashed"));
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    expect(toastTexts()).toEqual(["Open from disk failed: dialog crashed"]);
    expect(client.openFile).not.toHaveBeenCalled();
    expectNothingChanged();
  });

  it("busy shows nothing (ТС-5.10)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockRejectedValueOnce(new FileDialogError("busy"));
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    expect(toastTexts()).toEqual([]);
    expect(client.openFile).not.toHaveBeenCalled();
    expectNothingChanged();
  });

  it("outside_project is the warning with the file's name and Import copy… (ТС-5.11)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    vi.mocked(client.openFile).mockRejectedValueOnce(
      new client.ApiError(400, "API error 400: outside", "outside_project"),
    );
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    await waitFor(() => expect(toastTexts()).toHaveLength(1));
    expect(toastTexts()[0]).toBe(
      "flow.bot is outside this project, so it was not opened. Use Import copy… to open a copy of it.",
    );
    expect(useUIStore.getState().toasts[0]?.type).toBe("warning");
    expectNothingChanged();
  });

  it("not_workflow_file is the warning without a word about recents (ТС-5.12)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("C:\\Users\\me\\proj\\.env");
    vi.mocked(client.openFile).mockRejectedValueOnce(
      new client.ApiError(400, "API error 400: not a workflow", "not_workflow_file"),
    );
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    await waitFor(() => expect(toastTexts()).toHaveLength(1));
    expect(toastTexts()[0]).toBe(".env is not a workflow file, so it was not opened. Only .bot files open here.");
    expect(toastTexts()[0]).not.toMatch(/recent|недавн/i);
    expectNothingChanged();
  });

  it.each([
    [404, "API error 404: gone", "Open failed: Not found"],
    [403, "API error 403: no", "Open failed: Refused or rate-limited"],
    [500, "API error 500: boom", "Open failed: Server error"],
  ])("status %i is the error toast 'Open failed' (ТС-5.13)", async (status, message, expected) => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    vi.mocked(client.openFile).mockRejectedValueOnce(new client.ApiError(status, message));
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    await waitFor(() => expect(toastTexts()).toEqual([expected]));
    expectNothingChanged();
  });

  it("a network error is the error toast 'Open failed' (ТС-5.14)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    vi.mocked(client.openFile).mockRejectedValueOnce(new TypeError("Failed to fetch"));
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    await waitFor(() => expect(toastTexts()).toEqual(["Open failed: Network unreachable"]));
    expectNothingChanged();
  });

  it("a 400 without a code and a 200 without a path both open nothing (ТС-5.15)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValue(ABS);
    vi.mocked(client.openFile)
      .mockRejectedValueOnce(new client.ApiError(400, "API error 400: invalid path"))
      .mockResolvedValueOnce(opened(undefined));
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    await waitFor(() => expect(toastTexts()).toHaveLength(1));
    expect(toastTexts()[0]).toMatch(/^Open failed:.*invalid path/);
    expect(toastTexts()[0]).not.toContain("outside this project");
    await clickDisk();
    await waitFor(() => expect(toastTexts()).toHaveLength(2));
    expect(toastTexts()[1]).toBe("Open failed: the answer has no file path");
    expectNothingChanged();
  });
});

describe("start pane: the path from the dialog (ТС-5.16, ТС-5.18, ТС-5.19)", () => {
  it("another local project's file: the warning, and nothing but the dialog request goes to the shell (ТС-5.16)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("D:\\other\\proj\\x.bot");
    vi.mocked(client.openFile).mockRejectedValueOnce(
      new client.ApiError(400, "API error 400: outside", "outside_project"),
    );
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    await waitFor(() => expect(toastTexts()).toHaveLength(1));
    expect(toastTexts()[0]).toContain("x.bot is outside this project");
    expect(postMessage).not.toHaveBeenCalled();
    expect(editorTabs()).toHaveLength(0);
  });

  it("a file outside work_dir by spelling is sent anyway and opened when the server accepts it (ТС-5.18)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("c:\\USERS\\ME\\PROJ\\bots\\flow.bot");
    vi.mocked(client.openFile).mockResolvedValueOnce(opened(REL));
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    await waitFor(() => expect(editorTabs()).toHaveLength(1));
    expect(client.openFile).toHaveBeenCalledWith("c:\\USERS\\ME\\PROJ\\bots\\flow.bot");
  });

  it("sends the dialog's string as it came (ТС-5.19)", async () => {
    const selected = "C:\\Users\\me\\My Projects\\bots\\flow.bot";
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(selected);
    vi.mocked(client.openFile).mockResolvedValueOnce(opened(REL));
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    await waitFor(() => expect(client.openFile).toHaveBeenCalled());
    expect(vi.mocked(client.openFile).mock.calls[0]?.[0]).toBe(selected);
  });
});

describe("start pane: a file inside the project (ТС-5.21…ТС-5.25)", () => {
  it("opens a new tab bound to the path of the answer and writes that path, not the dialog's string, to the recents (ТС-5.21)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    vi.mocked(client.openFile).mockResolvedValueOnce(opened(REL, "workflow from_disk:\n"));
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    await waitFor(() => expect(editorTabs()).toHaveLength(1));

    expect(client.openFile).toHaveBeenCalledWith(ABS);
    const tab = editorTabs()[0];
    if (!tab) throw new Error("no tab was opened");
    expect(tab.params.file).toBe(REL);
    const state = getOrCreateDocumentStore(tab.id).getState();
    expect(state.currentFilePath).toBe(REL);
    expect(state.currentSource).toBe("workflow from_disk:\n");
    expect(useRecentsStore.getState().recents).toEqual([REL, "kept.bot"]);
    expect(JSON.stringify(useTabsStore.getState().tabs)).not.toContain("Users");
    expect(window.location.search).not.toContain("Users");
    expect(toastTexts()).toEqual([]);
  });

  it("a file already open from the list is only activated: edits stay, nothing is read, no recent entry (ТС-5.22)", async () => {
    const existing = useTabsStore.getState().openTab("editor", { file: REL }, "flow.bot");
    getOrCreateDocumentStore(existing).getState().setCurrentSource("unsaved work");
    const other = useTabsStore.getState().openTab("editor", { file: "other.bot" }, "other.bot");
    expect(useTabsStore.getState().activeEditorTabId).toBe(other);
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    vi.mocked(client.openFile).mockResolvedValueOnce(opened(REL, "fresh from disk"));
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    await waitFor(() => expect(useTabsStore.getState().activeEditorTabId).toBe(existing));

    expect(editorTabs()).toHaveLength(2);
    expect(getOrCreateDocumentStore(existing).getState().currentSource).toBe("unsaved work");
    expect(useRecentsStore.getState().recents).toEqual(["kept.bot"]);
    expect(toastTexts()).toEqual([]);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("a file opened from the dialog and then chosen in the list is the same tab (ТС-5.23)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(ABS);
    vi.mocked(client.openFile).mockResolvedValueOnce(opened(REL));
    renderPanel();
    await screen.findByText("flow.bot");
    await clickDisk();
    await waitFor(() => expect(editorTabs()).toHaveLength(1));
    const fromDialog = editorTabs()[0]?.id ?? "";
    // another tab takes the focus, then the same file is chosen in the list
    const other = useTabsStore.getState().openTab("editor", { file: "other.bot" }, "other.bot");
    expect(useTabsStore.getState().activeEditorTabId).toBe(other);
    fireEvent.click(screen.getByText("flow.bot"));
    await waitFor(() => expect(useTabsStore.getState().activeEditorTabId).toBe(fromDialog));
    expect(editorTabs()).toHaveLength(2);
  });

  it("the same file chosen twice in a row makes one tab and one recent entry (ТС-5.24)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValue(ABS);
    vi.mocked(client.openFile).mockResolvedValue(opened(REL));
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    await waitFor(() => expect(editorTabs()).toHaveLength(1));
    await clickDisk();
    await waitFor(() => expect(client.openFile).toHaveBeenCalledTimes(2));
    expect(editorTabs()).toHaveLength(1);
    expect(useRecentsStore.getState().recents.filter((r) => r === REL)).toHaveLength(1);
  });

  it("a second pick while the server has not answered the first, same file, makes one tab (ТС-5.25)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValue(ABS);
    const resolvers: Array<(o: Opened) => void> = [];
    vi.mocked(client.openFile).mockImplementation(
      () => new Promise<Opened>((resolve) => resolvers.push(resolve)),
    );
    renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    await clickDisk();
    await waitFor(() => expect(resolvers).toHaveLength(2));
    await act(async () => {
      resolvers[0]?.(opened(REL));
      resolvers[1]?.(opened(REL));
    });
    await waitFor(() => expect(editorTabs()).toHaveLength(1));
    expect(useRecentsStore.getState().recents.filter((r) => r === REL)).toHaveLength(1);
  });
});

describe("start pane: the pane goes away before the dialog answers (ТС-5.33)", () => {
  it("sends no open request, shows nothing and changes nothing", async () => {
    let answer: (path: string) => void = () => {};
    vi.mocked(pickWorkflowFileViaShell).mockImplementation(
      () => new Promise<string>((resolve) => (answer = resolve)),
    );
    const { unmount } = renderPanel();
    await screen.findByText(REL);
    await clickDisk();
    unmount();
    await act(async () => {
      answer(ABS);
    });
    expect(client.openFile).not.toHaveBeenCalled();
    expect(toastTexts()).toEqual([]);
    expect(editorTabs()).toHaveLength(0);
    expect(useRecentsStore.getState().recents).toEqual(["kept.bot"]);
  });
});
