// WEEEK sync — the typed client of the binding routes R1–R3 and R5–R12
// (spec/contracts.md, "Маршруты"). Mirrors the REST family
// /api/teams/{id}/weeek-binding served by the integration package; the
// schemas come from the generated ./schema types, never repeated by hand.
//
// What this client is careful about, and why:
//   - `{id}` is the active team's id in the cloud and the literal "local" on a
//     local server; the caller passes it, the client only encodes it.
//   - The token travels in the body of R2 and nowhere else: not in a path, a
//     query, a header, a log line, a cache or the browser's storage. The
//     value is never copied into an error either (the server's refusal names
//     a rule and a position, not the value).
//   - A 404 WITHOUT an error_code on R1 means "this server does not know the
//     routes" (older build, or no board store): it is NOT "no binding" — the
//     absence of a binding is a 200 with `binding: null`. The GitHub binding
//     client reads 404 the other way round; that pattern must not be copied.
//   - Responses are read tolerantly: unknown fields are ignored, an unknown
//     enum value (health, suspended.reason, last_error.class, error_code)
//     stays a plain string for the caller to show as is.
//   - Ids are JSON numbers (≤ 2^53−1), carried as numbers.

import type { components } from "./schema";
import { ApiError, request } from "./client";

type Schemas = components["schemas"];

export type WeeekViolation = Schemas["WeeekViolation"];
export type WeeekPass = Schemas["WeeekPass"];
/** One thing the last pass did not process (the failures list of a pass). */
export type WeeekPassFailure = Schemas["WeeekFailure"];
export type WeeekCounters = Schemas["WeeekCounters"];
export type WeeekError = Schemas["WeeekError"];
export type WeeekBlockerSkipSet = Schemas["WeeekBlockerSkipSet"];
export type WeeekProject = Schemas["WeeekProject"];
export type WeeekColumn = Schemas["WeeekColumn"];
export type WeeekColumnBoard = Schemas["WeeekColumnBoard"];
export type WeeekColumns = Schemas["WeeekColumns"];
export type WeeekUnreadBoard = Schemas["WeeekUnreadBoard"];
export type WeeekMember = Schemas["WeeekMember"];
export type WeeekTag = Schemas["WeeekTag"];
export type WeeekSettings = Schemas["WeeekSettings"];
export type WeeekImportRule = Schemas["WeeekImportRule"];
export type WeeekStatusRow = Schemas["WeeekStatusRow"];
export type WeeekTagRow = Schemas["WeeekTagRow"];
export type WeeekAssignee = Schemas["WeeekAssignee"];
export type WeeekDegraded = Schemas["WeeekDegraded"];
export type WeeekDegradedRow = Schemas["WeeekDegradedRow"];
export type WeeekDegradedSkip = Schemas["WeeekDegradedSkip"];
export type WeeekErrorBody = Schemas["WeeekErrorBody"];

/**
 * The binding as the screen reads it. The generated schema types
 * `cards_with_conflict` as a number; the contract has `null` when the native
 * board did not answer ("unknown", never "zero").
 */
export type WeeekBinding = Omit<Schemas["WeeekBinding"], "cards_with_conflict"> & {
  cards_with_conflict: number | null;
};

/**
 * The state document (R1, R2, R6–R9). The generated schema types `binding`
 * and `token_set` as always present; the contract has `binding: null` for "no
 * binding" and `token_set: null` for "the secret store did not answer".
 */
export interface WeeekStateDocument {
  token_set: boolean | null;
  binding: WeeekBinding | null;
}

/** The health readings the screen knows; any other string is shown as is. */
export const KNOWN_HEALTH = ["disabled", "waiting", "ok", "partial", "pass_error", "suspended"] as const;
export const KNOWN_SUSPEND_REASONS = ["token", "project_unavailable", "write_unconfirmed"] as const;

const base = (teamKey: string) => `/teams/${encodeURIComponent(teamKey)}/weeek-binding`;

/** The server does not serve the integration routes (404 without error_code on R1). */
export class WeeekUnsupportedError extends ApiError {
  constructor(source: ApiError) {
    super(source.status, source.message, undefined, source.detail, source.body);
    this.name = "WeeekUnsupportedError";
  }
}

/** R1 — read the state document. */
export async function getWeeekState(teamKey: string): Promise<WeeekStateDocument> {
  try {
    return await request<WeeekStateDocument>(base(teamKey));
  } catch (e) {
    if (e instanceof ApiError && e.status === 404 && !e.errorCode) {
      throw new WeeekUnsupportedError(e);
    }
    throw e;
  }
}

/**
 * R2 — check the token in WEEEK and save it. The only place a token enters a
 * request, and only as the body. The value is passed through untouched (no
 * trimming, no copying).
 */
export function putWeeekToken(teamKey: string, token: string): Promise<WeeekStateDocument> {
  return request<WeeekStateDocument>(`${base(teamKey)}/token`, {
    method: "PUT",
    body: JSON.stringify({ token }),
  });
}

/** R3 — the projects of the saved token (a read of WEEEK on every call). */
export async function listWeeekProjects(teamKey: string): Promise<WeeekProject[]> {
  const res = await request<{ projects?: WeeekProject[] }>(`${base(teamKey)}/projects`);
  return res.projects ?? [];
}

/**
 * R5 — the column names of every board of a project: one entry per name, with
 * the boards that have it. `complete: false` names the boards that were not
 * read.
 */
export async function listWeeekColumns(teamKey: string, projectID: number): Promise<WeeekColumns> {
  const res = await request<Partial<WeeekColumns>>(
    `${base(teamKey)}/columns?project_id=${encodeURIComponent(String(projectID))}`,
  );
  return { columns: res.columns ?? [], complete: res.complete !== false, unread_boards: res.unread_boards ?? [] };
}

/** R11 — the members of the workspace; `owner` marks the token's owner. */
export async function listWeeekMembers(teamKey: string): Promise<WeeekMember[]> {
  const res = await request<{ members?: WeeekMember[] }>(`${base(teamKey)}/members`);
  return res.members ?? [];
}

/** R12 — the tags of the workspace. */
export async function listWeeekTags(teamKey: string): Promise<WeeekTag[]> {
  const res = await request<{ tags?: WeeekTag[] }>(`${base(teamKey)}/tags`);
  return res.tags ?? [];
}

/** R6 — create the binding, switched off. */
export function createWeeekBinding(teamKey: string, settings: WeeekSettings): Promise<WeeekStateDocument> {
  return request<WeeekStateDocument>(base(teamKey), { method: "POST", body: JSON.stringify(settings) });
}

/** R7 — replace the settings as a whole. */
export function replaceWeeekSettings(teamKey: string, settings: WeeekSettings): Promise<WeeekStateDocument> {
  return request<WeeekStateDocument>(base(teamKey), { method: "PUT", body: JSON.stringify(settings) });
}

/** R8 — enable, or resume from any suspension. */
export function enableWeeekBinding(teamKey: string): Promise<WeeekStateDocument> {
  return request<WeeekStateDocument>(`${base(teamKey)}/enable`, { method: "POST" });
}

/** R9 — disable. */
export function disableWeeekBinding(teamKey: string): Promise<WeeekStateDocument> {
  return request<WeeekStateDocument>(`${base(teamKey)}/disable`, { method: "POST" });
}

/** R10 — delete the token, then the binding. 204 whenever neither is left. */
export async function deleteWeeekBinding(teamKey: string): Promise<void> {
  await request<void>(base(teamKey), { method: "DELETE" });
}

// ---------------------------------------------------------------------------
// Failure classification
// ---------------------------------------------------------------------------

/** How a failed call is told apart (contracts.md, "Каталог ошибок"). */
export type WeeekFailure =
  | { kind: "unsupported" }
  | { kind: "network"; message: string }
  | {
      kind: "http";
      status: number;
      /** The error_code of the body; absent for the shared-code 403/404. */
      code?: string;
      /** The server's own English text; only shown where it carries information. */
      message: string;
      retryable?: boolean;
      violations: WeeekViolation[];
    };

function isViolation(v: unknown): v is WeeekViolation {
  return (
    typeof v === "object" &&
    v !== null &&
    typeof (v as WeeekViolation).code === "string" &&
    typeof (v as WeeekViolation).field === "string"
  );
}

/** Reads the structured violations of a validation_failed body; ignores anything malformed. */
export function violationsOf(body: Record<string, unknown> | undefined): WeeekViolation[] {
  const raw = body?.violations;
  if (!Array.isArray(raw)) return [];
  return raw.filter(isViolation).map((v) => ({
    code: v.code,
    field: v.field,
    message: typeof v.message === "string" ? v.message : "",
  }));
}

/**
 * classifyWeeekFailure folds whatever a client call threw into the closed
 * shape the screen decides on. A thrown value that is not an ApiError is a
 * transport failure (the request never produced an answer).
 */
export function classifyWeeekFailure(err: unknown): WeeekFailure {
  if (err instanceof WeeekUnsupportedError) return { kind: "unsupported" };
  if (err instanceof ApiError) {
    return {
      kind: "http",
      status: err.status,
      code: err.errorCode,
      message: err.detail ?? err.message,
      retryable: typeof err.body?.retryable === "boolean" ? err.body.retryable : undefined,
      violations: violationsOf(err.body),
    };
  }
  return { kind: "network", message: err instanceof Error ? err.message : String(err) };
}
