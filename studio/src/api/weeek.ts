// WEEEK board sync — the typed client of the binding routes R1–R10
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
export type WeeekCounters = Schemas["WeeekCounters"];
export type WeeekError = Schemas["WeeekError"];
export type WeeekBlockerSkipSet = Schemas["WeeekBlockerSkipSet"];
export type WeeekProject = Schemas["WeeekProject"];
export type WeeekErrorBody = Schemas["WeeekErrorBody"];

// ---------------------------------------------------------------------------
// TEMPORARY: the shapes of the first format of the binding (one board, a map by
// column number), written by hand while the screen still speaks it. The server
// serves the second format (./schema: import rules, status map by column name,
// no list of boards); the change that moves the screen to it removes this block
// and takes these names from ./schema again.
// ---------------------------------------------------------------------------

export interface WeeekMapRow {
  state: string;
  column_id: number;
  column_name?: string;
}

export interface WeeekMapRowInput {
  state: string;
  column_id: number;
}

export interface WeeekDegradedRow {
  state: string;
  column_id: number;
  column_name?: string;
  reason: string;
  affected: number;
  since?: string;
}

export interface WeeekDegraded {
  entry?: { reason: string; since?: string };
  rows?: WeeekDegradedRow[];
}

export interface WeeekSettings {
  project_id: number;
  board_id: number;
  mapping?: WeeekMapRowInput[];
  entry_state?: string;
  interval_seconds?: number;
}

export interface WeeekBoard {
  id: number;
  name: string;
  project_id: number;
  is_private: boolean;
}

export interface WeeekColumn {
  id: number;
  board_id: number;
  name: string;
}

/**
 * The binding as the screen reads it. `cards_with_conflict` is `null` when the
 * native board did not answer ("unknown", never "zero").
 */
export interface WeeekBinding {
  project_id: number;
  project_name?: string;
  board_id: number;
  board_name?: string;
  mapping: WeeekMapRow[];
  entry_state: string;
  interval_seconds: number;
  enabled: boolean;
  health: string;
  suspended?: Schemas["WeeekSuspension"];
  retry_not_before?: string;
  failure_streak: number;
  last_pass?: WeeekPass;
  last_error?: WeeekError;
  unconfirmed?: Schemas["WeeekUnconfirmed"];
  degraded?: WeeekDegraded;
  cards_with_conflict: number | null;
  created_at: string;
  updated_at: string;
}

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
export const KNOWN_HEALTH = ["disabled", "waiting", "ok", "pass_error", "suspended"] as const;
export const KNOWN_SUSPEND_REASONS = ["token", "board_unavailable", "write_unconfirmed"] as const;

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

/** R4 — the boards of a project. */
export async function listWeeekBoards(teamKey: string, projectID: number): Promise<WeeekBoard[]> {
  const res = await request<{ boards?: WeeekBoard[] }>(
    `${base(teamKey)}/boards?project_id=${encodeURIComponent(String(projectID))}`,
  );
  return res.boards ?? [];
}

/** R5 — the columns of a board. */
export async function listWeeekColumns(teamKey: string, boardID: number): Promise<WeeekColumn[]> {
  const res = await request<{ columns?: WeeekColumn[] }>(
    `${base(teamKey)}/columns?board_id=${encodeURIComponent(String(boardID))}`,
  );
  return res.columns ?? [];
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
