import { ApiError } from "@/api/client";

// The task panel's ONE table for showing a refused write (task-panel.md,
// "Показ отказов записи"): field edits, the bot block, blockers, the column,
// "Let's go", "Delete", "Approve & triage", the comment and the run actions all
// read their refusal through describeWriteRefusal, so the same server answer
// never says two different things on two controls. The first matching row wins, specific
// statuses and codes before the general rows. A 401 is not handled here: the
// session machinery of the api client owns it. The pull-request block is the
// one exception by design — it shows the server's own text (a forge refusal
// arrives as a 502 with a meaningful sentence the "other 5xx" row would hide).

export const NATIVE_STORE_BUSY = "native_store_busy";
export const DELETED_MESSAGE = "This issue was deleted";

export type WriteRefusal =
  /** 404 on a write: the issue is gone — the panel's "deleted" state. */
  | { kind: "deleted"; message: string }
  | { kind: "message"; message: string };

function serverText(err: ApiError): string {
  return (err.detail ?? "").trim();
}

// A run action is a write too, but its 404 never says the issue is gone: on a
// route that names a run it says the run is missing, on the retry queue's that
// the task left it, on a task route it reads like any other 4xx. Whether the
// issue was deleted is its own re-read's to say.
export type RunActionRoute = "run" | "task" | "queue";

// describeWriteRefusal maps whatever a write threw to what the panel shows.
// `comment` and `action` select the busy-storage wording of the routes that
// write several steps, where "nothing was saved" would be false.
export function describeWriteRefusal(
  err: unknown,
  opts: { comment?: boolean; action?: RunActionRoute } = {},
): WriteRefusal {
  if (!(err instanceof ApiError)) {
    return { kind: "message", message: "Could not reach the server." };
  }
  const text = serverText(err);
  const status = err.status;
  if (status === 403) {
    return {
      kind: "message",
      message: text || "You do not have permission to change this issue.",
    };
  }
  if (status === 404) {
    if (!opts.action) return { kind: "deleted", message: DELETED_MESSAGE };
    if (opts.action === "run") {
      return { kind: "message", message: "This run could not be found. It may have been deleted." };
    }
    if (opts.action === "queue") {
      return {
        kind: "message",
        message:
          "This issue is no longer in the retry queue. Check its current state before retrying.",
      };
    }
  }
  if (status === 503 && err.errorCode === NATIVE_STORE_BUSY) {
    let message = "The board storage is busy. Nothing was saved — try again.";
    if (opts.comment) {
      message =
        "The board storage is busy. The comment may have been saved — check the feed before sending again.";
    } else if (opts.action) {
      message =
        "The board storage is busy. Part of the action may already be done — check the task and try again.";
    }
    return { kind: "message", message };
  }
  if (status >= 500) {
    return { kind: "message", message: "Could not save: server error." };
  }
  // 409 and every other 4xx: the server's own words when it has some.
  return {
    kind: "message",
    message:
      text || `Could not save: the server rejected the request (HTTP ${status}).`,
  };
}

// refusalText is the message alone, for a caller that only shows it.
export function refusalText(err: unknown, opts: { comment?: boolean } = {}): string {
  return describeWriteRefusal(err, opts).message;
}

// loadErrorText is what "Could not load this issue: …" quotes: the server's
// own text, else the HTTP status.
export function loadErrorText(err: unknown): string {
  if (err instanceof ApiError) {
    return serverText(err) || `HTTP ${err.status}`;
  }
  return err instanceof Error && err.message ? err.message : "Could not reach the server.";
}
