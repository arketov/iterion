// @vitest-environment jsdom
//
// The `openRequest` seam of the shared core: an entry point that owns how the
// server's open is made (the File menu runs it as a replacement) is handed the
// dialog's string as it came, and its failures are shown like the default's.
import { afterEach, describe, expect, it, vi } from "vitest";

import * as client from "@/api/client";
import { pickWorkflowFileViaShell } from "@/lib/desktopFilePicker";
import { createEmptyDocument } from "@/lib/defaults";

import { pickAndOpenFromDisk } from "./openFromDisk";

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

const SELECTED = "C:\\Users\\me\\My Projects\\bots\\flow.bot";

afterEach(() => {
  vi.resetAllMocks();
});

describe("pickAndOpenFromDisk with an openRequest", () => {
  it("uses it instead of the plain open, with the dialog's string untouched", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(SELECTED);
    const openRequest = vi.fn(async () => opened("bots/flow.bot"));
    const out = await pickAndOpenFromDisk({ workDir: "", addToast: vi.fn(), isActive: () => true, openRequest });
    expect(openRequest).toHaveBeenCalledWith(SELECTED);
    expect(client.openFile).not.toHaveBeenCalled();
    expect(out).toEqual({ kind: "open", result: expect.objectContaining({ path: "bots/flow.bot" }) });
  });

  it("treats null as everything already done: nothing to finish, nothing shown", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(SELECTED);
    const addToast = vi.fn();
    const out = await pickAndOpenFromDisk({ workDir: "", addToast, isActive: () => true, openRequest: async () => null });
    expect(out).toEqual({ kind: "handled" });
    expect(addToast).not.toHaveBeenCalled();
  });

  it("shows a refusal it throws like the plain open's: outside_project is the warning", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce(SELECTED);
    const addToast = vi.fn();
    const out = await pickAndOpenFromDisk({
      workDir: "",
      addToast,
      isActive: () => true,
      openRequest: async () => {
        throw new client.ApiError(400, "API error 400: outside", "outside_project");
      },
    });
    expect(out).toEqual({ kind: "handled" });
    expect(addToast).toHaveBeenCalledTimes(1);
    expect(addToast.mock.calls[0]?.[0]).toContain("flow.bot is outside this project");
    expect(addToast.mock.calls[0]?.[1]).toBe("warning");
  });

  it("is not called at all when the dialog was cancelled", async () => {
    vi.mocked(pickWorkflowFileViaShell).mockResolvedValueOnce("");
    const openRequest = vi.fn(async () => null);
    await pickAndOpenFromDisk({ workDir: "", addToast: vi.fn(), isActive: () => true, openRequest });
    expect(openRequest).not.toHaveBeenCalled();
  });
});
