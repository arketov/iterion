// desktopFilePicker.ts — the pane side of the native "open file" dialog.
//
// A workspace pane (iframe at /x/<id>/) must never touch window.go: a Wails
// binding's result is delivered into the MAIN frame, so a call from the iframe
// would never settle. The pane instead asks the desktop shell (its parent
// window) over postMessage; the shell shows the dialog through the
// PickWorkflowFile binding and answers the window that asked.
//
//   pane  → shell  { source: "iterion-pane",  type: "open-file-dialog",
//                    version: 1, projectId, requestId, initialDir }
//   shell → pane   { source: "iterion-shell", type: "open-file-dialog-reply",
//                    version: 1, requestId, status, path | code + error }
//
// status: "accepted" (non-final), "done" (path, "" = cancelled), "failed" /
// "rejected" (code + error). Nothing here reads or calls window.go.

import { isScopedPane, scopePrefix } from "./scope";

export const OPEN_FILE_DIALOG_REQUEST = "open-file-dialog";
export const OPEN_FILE_DIALOG_REPLY = "open-file-dialog-reply";
export const OPEN_FILE_DIALOG_VERSION = 1;
// How long the pane waits for the shell's first reply (any status). The shell
// answers "accepted" synchronously, so silence means no shell. The author's
// choice in the dialog itself is not limited.
export const OPEN_FILE_DIALOG_ACK_TIMEOUT_MS = 5_000;

export type FileDialogErrorCode =
  | "dialog_failed"
  | "not_local"
  | "busy"
  | "unsupported_version"
  | "no_response"
  | "not_available";

const CODE_MESSAGES: Record<FileDialogErrorCode, string> = {
  dialog_failed: "open dialog failed",
  not_local: "Open from disk is available for local projects only",
  busy: "A file dialog is already open",
  unsupported_version: "The desktop shell does not support this request version",
  no_response: "The desktop shell did not respond",
  not_available: "Not available in browser mode",
};

function isErrorCode(code: unknown): code is FileDialogErrorCode {
  return typeof code === "string" && Object.prototype.hasOwnProperty.call(CODE_MESSAGES, code);
}

export class FileDialogError extends Error {
  readonly code: FileDialogErrorCode;
  constructor(code: FileDialogErrorCode, message?: string) {
    super(message || CODE_MESSAGES[code]);
    this.name = "FileDialogError";
    this.code = code;
  }
}

export interface FilePickerWindow {
  parent: { postMessage: (message: unknown, targetOrigin: string) => void };
  location: { origin: string; protocol?: string; host?: string };
  addEventListener: (type: "message", listener: (event: MessageEvent) => void) => void;
  removeEventListener: (type: "message", listener: (event: MessageEvent) => void) => void;
  setTimeout: (handler: () => void, timeout: number) => number;
  clearTimeout: (id: number) => void;
}

// FilePickerEnv is the test seam shared by pickWorkflowFileViaShell and
// canOpenFromDisk: one substitution changes the environment of both.
export interface FilePickerEnv {
  window?: FilePickerWindow;
  // "In a desktop pane": scope /x/<id>, a Wails origin, a parent window other
  // than the document itself.
  isDesktopPane: (win: FilePickerWindow) => boolean;
  // The connection id of this pane (from the /x/<id> scope).
  projectId: () => string;
  requestId: () => string;
  ackTimeoutMs: number;
}

function generatedRequestId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return `${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

function defaultIsDesktopPane(win: FilePickerWindow): boolean {
  if (!isScopedPane()) return false;
  const host = win.location.host;
  const wails = win.location.protocol === "wails:" || host === "wails" || host === "wails.localhost";
  return wails && win.parent !== (win as unknown);
}

function defaultEnv(): FilePickerEnv {
  return {
    window: typeof window !== "undefined" ? (window as unknown as FilePickerWindow) : undefined,
    isDesktopPane: defaultIsDesktopPane,
    projectId: () => scopePrefix().slice(3),
    requestId: generatedRequestId,
    ackTimeoutMs: OPEN_FILE_DIALOG_ACK_TIMEOUT_MS,
  };
}

let envOverride: Partial<FilePickerEnv> | null = null;
// The one request of this document that is still waiting for the shell.
let inFlight = false;

// setFilePickerEnvForTest replaces parts of the environment; null restores the
// defaults and forgets any request in flight.
export function setFilePickerEnvForTest(env: Partial<FilePickerEnv> | null): void {
  envOverride = env;
  inFlight = false;
}

function currentEnv(): FilePickerEnv {
  return { ...defaultEnv(), ...(envOverride ?? {}) };
}

function inDesktopPane(env: FilePickerEnv): boolean {
  return !!env.window && env.isDesktopPane(env.window);
}

// canOpenFromDisk reports whether "Open from disk…" is offered: only in a
// desktop pane whose server runs in local mode. A UI hint, not a guard — the
// shell refuses a non-local connection by itself.
export function canOpenFromDisk(serverMode?: string): boolean {
  return serverMode === "local" && inDesktopPane(currentEnv());
}

// pickWorkflowFileViaShell asks the desktop shell for the native open-file
// dialog. Resolves with the absolute path, or "" when the author cancelled
// (not an error); rejects with a FileDialogError carrying a `code`.
export function pickWorkflowFileViaShell(initialDir: string): Promise<string> {
  const env = currentEnv();
  const win = env.window;
  if (!win || !inDesktopPane(env)) {
    return Promise.reject(new FileDialogError("not_available"));
  }
  if (inFlight) return Promise.reject(new FileDialogError("busy"));
  inFlight = true;

  const requestId = env.requestId();
  return new Promise<string>((resolve, reject) => {
    let timer = 0;
    const settle = () => {
      win.removeEventListener("message", onMessage);
      win.clearTimeout(timer);
      inFlight = false;
    };
    const onMessage = (event: MessageEvent) => {
      const d = event.data as {
        source?: unknown;
        type?: unknown;
        version?: unknown;
        requestId?: unknown;
        status?: unknown;
        path?: unknown;
        code?: unknown;
        error?: unknown;
      } | null;
      if (
        event.origin !== win.location.origin ||
        event.source !== (win.parent as unknown) ||
        !d ||
        d.source !== "iterion-shell" ||
        d.type !== OPEN_FILE_DIALOG_REPLY ||
        d.version !== OPEN_FILE_DIALOG_VERSION ||
        d.requestId !== requestId
      ) {
        return;
      }
      switch (d.status) {
        case "accepted":
          // The shell is alive and took the request: the author's choice is
          // not limited from here on.
          win.clearTimeout(timer);
          return;
        case "done":
          settle();
          resolve(typeof d.path === "string" ? d.path : "");
          return;
        case "failed":
        case "rejected": {
          const code = isErrorCode(d.code) ? d.code : "dialog_failed";
          settle();
          reject(new FileDialogError(code, typeof d.error === "string" ? d.error : undefined));
          return;
        }
        default:
          return;
      }
    };

    win.addEventListener("message", onMessage);
    timer = win.setTimeout(() => {
      settle();
      reject(new FileDialogError("no_response"));
    }, env.ackTimeoutMs);
    win.parent.postMessage(
      {
        source: "iterion-pane",
        type: OPEN_FILE_DIALOG_REQUEST,
        version: OPEN_FILE_DIALOG_VERSION,
        projectId: env.projectId(),
        requestId,
        initialDir,
      },
      win.location.origin,
    );
  });
}
