// @vitest-environment jsdom
//
// The shared core of "Open from disk…": the shell's dialog and the server's
// open-by-path are replaced; the common error toast is NOT (the bodies of the
// error toasts are what it gives for the replaced error).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import * as client from "@/api/client";
import { FileDialogError, pickWorkflowFileViaShell } from "@/lib/desktopFilePicker";
import { createEmptyDocument } from "@/lib/defaults";
import { useRecentsStore } from "@/store/recents";
import { useTabsStore } from "@/store/tabs";

import { dialogFileName, pickAndOpenFromDisk } from "./openFromDisk";

vi.mock("@/api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/client")>();
  return { ...actual, openFile: vi.fn() };
});
vi.mock("@/lib/desktopFilePicker", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/desktopFilePicker")>();
  return { ...actual, pickWorkflowFileViaShell: vi.fn() };
});

type Opened = Awaited<ReturnType<typeof client.openFile>>;
const opened = (path?: string): Opened =>
  ({ path, source: "", document: createEmptyDocument(), diagnostics: [] }) as unknown as Opened;

const WIN = "C:\\Users\\me\\My Projects\\bots\\flow.bot";
const POSIX = "/home/me/proj/bots/flow.bot";

function setup(isActive = () => true, workDir = "/home/me/proj") {
  const addToast = vi.fn();
  const run = () => pickAndOpenFromDisk({ workDir, addToast, isActive });
  return { addToast, run };
}

const toasts = (addToast: ReturnType<typeof vi.fn>) => addToast.mock.calls.map((c) => c[0] as string);

let pushRecent: ReturnType<typeof makeRecentSpy>;
let removeRecent: ReturnType<typeof makeRecentSpy>;
function makeRecentSpy() {
  return vi.fn((_path: string) => {});
}

beforeEach(() => {
  pushRecent = makeRecentSpy();
  removeRecent = makeRecentSpy();
  useRecentsStore.setState({ recents: ["kept.bot"], pushRecent, removeRecent });
  useTabsStore.setState({ tabs: [], activeEditorTabId: null, currentProjectKey: null });
});
afterEach(() => {
  vi.resetAllMocks();
});

function untouched() {
  expect(pushRecent).not.toHaveBeenCalled();
  expect(removeRecent).not.toHaveBeenCalled();
  expect(useRecentsStore.getState().recents).toEqual(["kept.bot"]);
  expect(useTabsStore.getState().tabs).toHaveLength(0);
}

describe("pickAndOpenFromDisk: the request to the shell (ТС-5.6)", () => {
  it("asks the shell once with the server's work_dir", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("");
    await setup(() => true, "/home/me/proj").run();
    expect(pickWorkflowFileViaShell).toHaveBeenCalledTimes(1);
    expect(pickWorkflowFileViaShell).toHaveBeenCalledWith("/home/me/proj");
  });

  it("asks with an empty string when the server has no work_dir", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("");
    await setup(() => true, "").run();
    expect(pickWorkflowFileViaShell).toHaveBeenCalledTimes(1);
    expect(pickWorkflowFileViaShell).toHaveBeenCalledWith("");
  });
});

describe("pickAndOpenFromDisk: cancel and dialog failures", () => {
  it("cancel (empty string) opens nothing and says nothing (ТС-5.7)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("");
    const { run, addToast } = setup();
    expect(await run()).toEqual({ kind: "handled" });
    expect(client.openFile).not.toHaveBeenCalled();
    expect(addToast).not.toHaveBeenCalled();
    untouched();
  });

  it("a string of blanks is a path, not a cancel: it goes to the server as it is", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("   ");
    vi.mocked(client.openFile).mockRejectedValueOnce(new client.ApiError(400, "API error 400: invalid path"));
    await setup().run();
    expect(client.openFile).toHaveBeenCalledWith("   ");
  });

  it("a dialog failure is the error toast 'Open from disk failed' with the channel's text (ТС-5.8)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockRejectedValueOnce(new FileDialogError("dialog_failed", "dialog crashed"));
    const { run, addToast } = setup();
    expect(await run()).toEqual({ kind: "handled" });
    expect(toasts(addToast)).toEqual(["Open from disk failed: dialog crashed"]);
    expect(addToast.mock.calls[0]?.[1]).toBe("error");
    expect(client.openFile).not.toHaveBeenCalled();
    untouched();
  });

  it("a dialog failure text the common toast has a rule for gets that rule's title (ТС-5.8)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockRejectedValueOnce(
      new FileDialogError("dialog_failed", "permission denied"),
    );
    const { run, addToast } = setup();
    await run();
    expect(toasts(addToast)).toEqual(["Open from disk failed: Permission denied"]);
  });

  it.each([
    ["not_local", "Open from disk is available for local projects only"],
    ["unsupported_version", "The desktop shell does not support this request version"],
    ["no_response", "The desktop shell did not respond"],
    ["not_available", "Not available in browser mode"],
  ] as const)("the channel code %s shows its text verbatim and opens nothing (ТС-5.9)", async (code, text) => {
    vi.mocked(pickWorkflowFileViaShell).mockRejectedValueOnce(new FileDialogError(code));
    const { run, addToast } = setup();
    expect(await run()).toEqual({ kind: "handled" });
    expect(toasts(addToast)).toEqual([`Open from disk failed: ${text}`]);
    expect(client.openFile).not.toHaveBeenCalled();
    untouched();
  });

  it("busy shows nothing and changes nothing (ТС-5.10)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockRejectedValueOnce(new FileDialogError("busy"));
    const { run, addToast } = setup();
    expect(await run()).toEqual({ kind: "handled" });
    expect(addToast).not.toHaveBeenCalled();
    expect(client.openFile).not.toHaveBeenCalled();
    untouched();
  });
});

describe("pickAndOpenFromDisk: the server's refusals", () => {
  it("outside_project is a warning naming the file and pointing to Import copy… (ТС-5.11)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(POSIX);
    vi.mocked(client.openFile).mockRejectedValueOnce(
      new client.ApiError(400, "API error 400: path is outside the project folder", "outside_project"),
    );
    const { run, addToast } = setup();
    expect(await run()).toEqual({ kind: "handled" });
    expect(addToast).toHaveBeenCalledTimes(1);
    expect(addToast).toHaveBeenCalledWith(
      "flow.bot is outside this project, so it was not opened. Use Import copy… to open a copy of it.",
      "warning",
    );
    untouched();
  });

  it("not_workflow_file is a warning without a word about recents, and recents are not touched (ТС-5.12)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("/home/me/proj/.env");
    vi.mocked(client.openFile).mockRejectedValueOnce(
      new client.ApiError(400, "API error 400: not a workflow file", "not_workflow_file"),
    );
    const { run, addToast } = setup();
    await run();
    expect(addToast).toHaveBeenCalledTimes(1);
    const [text, type] = addToast.mock.calls[0] ?? [];
    expect(type).toBe("warning");
    expect(text).toBe(".env is not a workflow file, so it was not opened. Only .bot files open here.");
    expect(text).not.toMatch(/recent|недавн/i);
    untouched();
  });

  it.each([
    [404, "API error 404: gone", "Open failed: Not found"],
    [403, "API error 403: no", "Open failed: Refused or rate-limited"],
    [500, "API error 500: boom", "Open failed: Server error"],
  ])("status %i is the error toast 'Open failed' (ТС-5.13)", async (status, message, expected) => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(POSIX);
    vi.mocked(client.openFile).mockRejectedValueOnce(new client.ApiError(status, message));
    const { run, addToast } = setup();
    await run();
    expect(toasts(addToast)).toEqual([expected]);
    expect(addToast.mock.calls[0]?.[1]).toBe("error");
    expect(toasts(addToast)[0]).not.toMatch(/recent/i);
    untouched();
  });

  it.each([
    ["Failed to fetch", "Open failed: Network unreachable"],
    ["connection refused", "Open failed: Can't reach the server"],
  ])("a network error (%s) is the error toast 'Open failed' (ТС-5.14)", async (message, expected) => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(POSIX);
    vi.mocked(client.openFile).mockRejectedValueOnce(new TypeError(message));
    const { run, addToast } = setup();
    await run();
    expect(toasts(addToast)).toEqual([expected]);
    untouched();
  });

  it("a 400 without a code is a plain open failure, not 'outside this project' (ТС-5.15)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(POSIX);
    vi.mocked(client.openFile).mockRejectedValueOnce(new client.ApiError(400, "API error 400: invalid path"));
    const { run, addToast } = setup();
    await run();
    expect(addToast).toHaveBeenCalledTimes(1);
    const [text, type] = addToast.mock.calls[0] ?? [];
    expect(type).toBe("error");
    expect(text).toMatch(/^Open failed:/);
    expect(text).toContain("invalid path");
    expect(text).not.toContain("outside this project");
    untouched();
  });

  it("a 200 without a path opens nothing (ТС-5.15)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(POSIX);
    vi.mocked(client.openFile).mockResolvedValueOnce(opened(undefined));
    const { run, addToast } = setup();
    expect(await run()).toEqual({ kind: "handled" });
    expect(addToast).toHaveBeenCalledWith("Open failed: the answer has no file path", "error");
    untouched();
  });

  it("does not log the dialog's path to the console", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const log = vi.spyOn(console, "log").mockImplementation(() => {});
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(POSIX);
    vi.mocked(client.openFile).mockRejectedValueOnce(new client.ApiError(404, "API error 404: gone"));
    await setup().run();
    for (const spy of [error, warn, log]) expect(spy).not.toHaveBeenCalled();
    for (const spy of [error, warn, log]) spy.mockRestore();
  });
});

describe("pickAndOpenFromDisk: the path from the dialog", () => {
  it("a file the server refuses as outside, though it lies under work_dir by spelling, is not opened (ТС-5.17)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("/home/me/proj/link-out/secret.bot");
    vi.mocked(client.openFile).mockRejectedValueOnce(
      new client.ApiError(400, "API error 400: outside", "outside_project"),
    );
    const { run, addToast } = setup();
    expect(await run()).toEqual({ kind: "handled" });
    expect(toasts(addToast)[0]).toContain("is outside this project");
  });

  it("a file outside work_dir by spelling (other drive letter, other case) is still sent: the studio does not decide (ТС-5.18)", async () => {
    const selected = "D:\\OTHER\\Proj\\a.bot";
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(selected);
    vi.mocked(client.openFile).mockResolvedValueOnce(opened("a.bot"));
    const { run, addToast } = setup(() => true, "C:\\proj");
    const outcome = await run();
    expect(client.openFile).toHaveBeenCalledWith(selected);
    expect(outcome.kind).toBe("open");
    expect(addToast).not.toHaveBeenCalled();
  });

  it.each([
    ["a Windows path with backslashes and spaces", WIN],
    ["a POSIX path", POSIX],
  ])("sends %s to the server character for character (ТС-5.19)", async (_label, selected) => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(selected);
    vi.mocked(client.openFile).mockResolvedValueOnce(opened("bots/flow.bot"));
    await setup().run();
    expect(client.openFile).toHaveBeenCalledTimes(1);
    expect(vi.mocked(client.openFile).mock.calls[0]?.[0]).toBe(selected);
  });

  it("hands the answer, with the path the server named, to the entry point", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(POSIX);
    const answer = opened("bots/flow.bot");
    vi.mocked(client.openFile).mockResolvedValueOnce(answer);
    const outcome = await setup().run();
    expect(outcome.kind).toBe("open");
    if (outcome.kind === "open") {
      expect(outcome.result.path).toBe("bots/flow.bot");
      expect(outcome.result.document).toBe(answer.document);
    }
  });

  it.each([
    ["a Windows path", WIN, "C:\\Users\\me\\My Projects\\bots"],
    ["a POSIX path", POSIX, "/home/me/proj/bots"],
  ])("names the file in the warning by its last component, never the whole path: %s (ТС-5.20)", async (_l, selected, dir) => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(selected);
    vi.mocked(client.openFile).mockRejectedValueOnce(
      new client.ApiError(400, "API error 400: outside", "outside_project"),
    );
    const { run, addToast } = setup();
    await run();
    const text = toasts(addToast)[0] ?? "";
    expect(text.startsWith("flow.bot is outside this project")).toBe(true);
    expect(text).not.toContain(dir);
  });

  it("falls back to the whole string when the last component is empty", () => {
    expect(dialogFileName("/")).toBe("/");
    expect(dialogFileName("C:\\")).toBe("C:\\");
    expect(dialogFileName("/a/b.bot/")).toBe("/a/b.bot/");
    expect(dialogFileName("/a/b.bot")).toBe("b.bot");
  });
});

describe("pickAndOpenFromDisk: the entry point's life", () => {
  it("an entry point gone before the dialog answers sends no open request and says nothing (ТС-5.33)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(POSIX);
    const { run, addToast } = setup(() => false);
    expect(await run()).toEqual({ kind: "handled" });
    expect(client.openFile).not.toHaveBeenCalled();
    expect(addToast).not.toHaveBeenCalled();
    untouched();
  });

  it("an entry point gone before a dialog failure arrives shows nothing (ТС-5.33)", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockRejectedValueOnce(new FileDialogError("dialog_failed", "x"));
    const { run, addToast } = setup(() => false);
    await run();
    expect(addToast).not.toHaveBeenCalled();
  });
});
