import { ApiError } from "@/api/client";

// The task panel's ONE table for showing a refused write (task-panel.md,
// "Показ отказов записи"): field edits, the bot block, blockers, the column,
// "Let's go", "Delete", "Approve & triage" and the comment all read their
// refusal through describeWriteRefusal, so the same server answer never says
// two different things on two controls. The first matching row wins, specific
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

// describeWriteRefusal maps whatever a write threw to what the panel shows.
// `comment` selects the busy-storage wording for the comment route: it writes
// several steps and the comment is always the first, so "nothing was saved"
// would be false for it.
export function describeWriteRefusal(
  err: unknown,
  opts: { comment?: boolean } = {},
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
  if (status === 404) return { kind: "deleted", message: DELETED_MESSAGE };
  if (status === 503 && err.errorCode === NATIVE_STORE_BUSY) {
    return {
      kind: "message",
      message: opts.comment
        ? "The board storage is busy. The comment may have been saved — check the feed before sending again."
        : "The board storage is busy. Nothing was saved — try again.",
    };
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
