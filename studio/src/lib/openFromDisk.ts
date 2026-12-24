// The entry-point-independent half of "Open from disk…": ask the desktop shell
// for the native dialog, send the chosen path to the server's open-by-path as
// it came, and turn every outcome that is not "a file was opened" into the
// author's message. What happens with a successful answer (a new tab on the
// start pane, a replaced document in the File menu) is the entry point's tail.
//
// The dialog's string is never read here: no trimming, no case or separator
// changes, no comparison with the project root — the server decides what is
// inside the project (ФТ-7). It lives from the shell's answer to the server's
// answer and is stored nowhere: the messages carry only the file's name.
// No React and no window.go in here: the dialog is the pane-to-shell channel.

import * as api from "@/api/client";
import { pickWorkflowFileViaShell } from "@/lib/desktopFilePicker";
import { toastError } from "@/lib/errorHints";

type AddToast = Parameters<typeof toastError>[0];

/** What the server answers for a file it opened. */
export type OpenedDialogFile = Awaited<ReturnType<typeof api.openFile>>;

export interface OpenFromDiskDeps {
  /** The pane server's work_dir; "" when the server info has none. */
  workDir: string;
  addToast: AddToast;
  /** False once the entry point is gone (unmounted) when the dialog answers. */
  isActive: () => boolean;
  /**
   * The server's open, when the entry point owns how it is made (the File menu
   * puts it under a replacement with the 60 s limit). Gets the dialog's string
   * as it came. Resolves with the answer, or `null` when the entry point has
   * already done everything the answer calls for; rejects like `api.openFile`.
   */
  openRequest?: (selected: string) => Promise<OpenedDialogFile | null>;
}

/** `open`: the server opened the file; `result.path` is its name relative to
 *  the project and the entry point finishes the job. `handled`: nothing more
 *  to do (cancelled, refused and told, or the entry point is gone). */
export type OpenFromDiskResult =
  | { kind: "open"; result: OpenedDialogFile & { path: string } }
  | { kind: "handled" };

/** Shown when a 200 answer names no file: a breach of the open contract. */
export const NO_PATH_MESSAGE = "Open failed: the answer has no file path";

const HANDLED: OpenFromDiskResult = { kind: "handled" };
const OUTSIDE_PROJECT_CODE = "outside_project";
const NOT_WORKFLOW_FILE_CODE = "not_workflow_file";

function codeOf(err: unknown): string | undefined {
  if (typeof err !== "object" || err === null) return undefined;
  const e = err as { errorCode?: unknown; code?: unknown };
  return typeof e.errorCode === "string" ? e.errorCode : undefined;
}

function channelCodeOf(err: unknown): unknown {
  return typeof err === "object" && err !== null ? (err as { code?: unknown }).code : undefined;
}

/** The last component of the dialog's string by `\` or `/`; the whole string
 *  when that component is empty. */
export function dialogFileName(selected: string): string {
  // Not format.ts's basename: it trims trailing separators, and "C:\\" must
  // give an empty component (so the whole string is named), not "C:".
  const last = selected.slice(Math.max(selected.lastIndexOf("/"), selected.lastIndexOf("\\")) + 1);
  return last || selected;
}

export function outsideProjectMessage(name: string): string {
  return `${name} is outside this project, so it was not opened. Use Import copy… to open a copy of it.`;
}

export function notWorkflowFileMessage(name: string): string {
  return `${name} is not a workflow file, so it was not opened. Only .bot files open here.`;
}

/**
 * Runs the dialog and the server's open and reports what the entry point must
 * still do. Never rejects: every failure is shown here.
 */
export async function pickAndOpenFromDisk(deps: OpenFromDiskDeps): Promise<OpenFromDiskResult> {
  const { workDir, addToast, isActive, openRequest } = deps;

  let selected: string;
  try {
    selected = await pickWorkflowFileViaShell(workDir);
  } catch (err) {
    // A second request while a dialog is on screen: the author sees that dialog.
    if (channelCodeOf(err) === "busy") return HANDLED;
    if (isActive()) toastError(addToast, err, "Open from disk failed");
    return HANDLED;
  }
  // Cancel is the empty string only: a string of blanks is a path.
  if (selected === "") return HANDLED;
  // The entry point went away while the dialog was open: nothing to apply.
  if (!isActive()) return HANDLED;

  let result: OpenedDialogFile | null;
  try {
    result = openRequest ? await openRequest(selected) : await api.openFile(selected);
  } catch (err) {
    const code = codeOf(err);
    if (code === OUTSIDE_PROJECT_CODE) {
      addToast(outsideProjectMessage(dialogFileName(selected)), "warning");
    } else if (code === NOT_WORKFLOW_FILE_CODE) {
      addToast(notWorkflowFileMessage(dialogFileName(selected)), "warning");
    } else {
      toastError(addToast, err, "Open failed");
    }
    return HANDLED;
  }
  if (result === null) return HANDLED;
  if (!result.path) {
    // A breach of the open contract: binding a tab to the absolute string
    // would be worse than refusing.
    addToast(NO_PATH_MESSAGE, "error");
    return HANDLED;
  }
  return { kind: "open", result: { ...result, path: result.path } };
}
