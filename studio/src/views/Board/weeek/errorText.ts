// What the screen says about a failed call (spec/screens.md, "Ошибки операций",
// "Соответствие кодов"). The text is built from the status and error_code by
// the table below: a 5xx body carries no text, and the server's English text
// is shown as a detail only where it carries values the code does not
// (token_shape_invalid, invalid_request, an unknown code, a 404 without a code).

import type { WeeekFailure } from "@/api/weeek";
import { hasText, t, type TextKey } from "./texts";

export interface FailureText {
  text: string;
  /** The server's own English text, shown under the message where useful. */
  detail?: string;
  /** The token block gets focus (409 token_not_set). */
  focusToken?: boolean;
  /** The code is not in the table: shown as is, not treated as a parse error. */
  unknown?: boolean;
}

const BY_CODE: Record<string, TextKey> = {
  unknown_team: "error.unknownTeam",
  binding_not_found: "error.bindingNotFound",
  weeek_not_found: "problem.not_found",
  binding_exists: "error.bindingExists",
  token_not_set: "problem.token_not_set",
  token_rejected: "problem.token_rejected",
  weeek_forbidden: "problem.forbidden",
  token_unreadable: "problem.token_unreadable",
  api_address_mismatch: "problem.address_mismatch",
  weeek_rate_limited: "problem.rate_limited",
  weeek_unavailable: "problem.unavailable",
  weeek_bad_response: "problem.bad_response",
  secrets_unavailable: "problem.secrets_unavailable",
  store_unavailable: "problem.store_unavailable",
  native_board_unavailable: "problem.native_board_unavailable",
  binding_file_busy: "problem.file_busy",
  binding_file_unreadable: "problem.file_unreadable",
};

/** The text of an error_code on its own (why a board was not read); an unknown one as is. */
export function errorCodeText(code: string): string {
  return BY_CODE[code] ? t(BY_CODE[code]) : code;
}

/**
 * The message for a failure, or null for a 401: the end of the studio session
 * is handled by the studio itself and is never reported as a refused token
 * (WEEEK's own refusal of a token is 422 token_rejected).
 */
export function failureText(failure: WeeekFailure): FailureText | null {
  switch (failure.kind) {
    case "unsupported":
      return { text: t("state.unsupported") };
    case "network":
      return { text: t("error.network") };
    case "http":
      break;
  }
  if (failure.status === 401) return null;
  const { status, code, message } = failure;
  if (status === 403 && !code) return { text: t("error.forbidden") };
  if (status === 404 && !code) return { text: message };
  switch (code) {
    case "token_shape_invalid":
      return { text: t("error.tokenShape", { detail: message }) };
    case "invalid_request":
      return { text: t("error.invalidRequest", { detail: message }) };
    case "validation_failed":
      return { text: t("error.validation", { n: failure.violations.length }) };
    default:
      break;
  }
  if (code && BY_CODE[code]) {
    return { text: t(BY_CODE[code]), focusToken: code === "token_not_set" };
  }
  if (status === 403) return { text: t("error.forbidden") };
  return { text: t("error.unknownCode", { message }), unknown: true };
}

/** `last_error.class` → catalog key; the table of "Классы последней ошибки". */
const CLASS_KEYS: Record<string, TextKey> = {
  token_rejected: "problem.token_rejected",
  forbidden: "problem.forbidden",
  weeek_unavailable: "problem.unavailable",
  rate_limited: "problem.rate_limited",
  not_found: "problem.not_found",
  request_rejected: "problem.request_rejected",
  weeek_refused: "problem.weeek_refused",
  contract_violation: "problem.bad_response",
  write_unconfirmed: "problem.write_unconfirmed",
  // The older name of the same reading.
  board_unavailable: "problem.project_unavailable",
  project_unavailable: "problem.project_unavailable",
  client_misconfigured: "problem.client_misconfigured",
  token_not_set: "problem.token_not_set",
  token_unreadable: "problem.token_unreadable",
  secrets_unavailable: "problem.secrets_unavailable",
  native_board_failed: "problem.native_board_failed",
  internal_error: "problem.internal_error",
};

/**
 * The text of a last-error class. An unknown class is shown as its identifier
 * (the caller adds the server `message` in the details).
 */
export function lastErrorClassText(errorClass: string): { text: string; known: boolean } {
  const key = CLASS_KEYS[errorClass];
  return key ? { text: t(key), known: true } : { text: errorClass, known: false };
}

/**
 * The reason of one unprocessed item of a pass: the same class table, and a
 * class outside it named as it is — never a parse error.
 */
export function failureClassText(errorClass: string): string {
  const { text, known } = lastErrorClassText(errorClass);
  return known ? text : t("class.unknown", { class: errorClass });
}

/** The text of a violation: the catalog's own where it has one, else the server's message. */
export function violationText(code: string, message: string, params?: Record<string, string>): string {
  const key = `violation.${code}`;
  return hasText(key) ? t(key as TextKey, params) : message;
}
