import { describe, expect, it } from "vitest";

import type { WeeekFailure } from "@/api/weeek";
import { errorCodeText, failureClassText, failureText, lastErrorClassText, violationText } from "./errorText";
import { t } from "./texts";

// The table "Соответствие кодов" and the table "Классы последней ошибки" of
// spec/screens.md: every code has its own text, an unknown code or class is
// shown as it is, a 401 is never reported as a refused token.

const http = (status: number, code?: string, message = "server text", violations = []): WeeekFailure => ({
  kind: "http",
  status,
  code,
  message,
  violations,
});

describe("failureText: the status and code of an operation's failure", () => {
  const rows: [number, string, Parameters<typeof t>[0]][] = [
    [404, "unknown_team", "error.unknownTeam"],
    [404, "binding_not_found", "error.bindingNotFound"],
    [404, "weeek_not_found", "problem.not_found"],
    [409, "binding_exists", "error.bindingExists"],
    [409, "token_not_set", "problem.token_not_set"],
    [422, "token_rejected", "problem.token_rejected"],
    [422, "weeek_forbidden", "problem.forbidden"],
    [422, "token_unreadable", "problem.token_unreadable"],
    [422, "api_address_mismatch", "problem.address_mismatch"],
    [429, "weeek_rate_limited", "problem.rate_limited"],
    [502, "weeek_unavailable", "problem.unavailable"],
    [502, "weeek_bad_response", "problem.bad_response"],
    [503, "secrets_unavailable", "problem.secrets_unavailable"],
    [503, "store_unavailable", "problem.store_unavailable"],
    [503, "native_board_unavailable", "problem.native_board_unavailable"],
    [503, "binding_file_busy", "problem.file_busy"],
    [503, "binding_file_unreadable", "problem.file_unreadable"],
  ];
  it.each(rows)("%i %s has its own text", (status, code, key) => {
    expect(failureText(http(status, code))?.text).toBe(t(key));
  });

  it("asks the token block for focus on 409 token_not_set only", () => {
    expect(failureText(http(409, "token_not_set"))?.focusToken).toBe(true);
    expect(failureText(http(422, "token_rejected"))?.focusToken).toBeFalsy();
  });

  it("shows the server's detail where it carries values the code does not", () => {
    expect(failureText(http(400, "token_shape_invalid", "position 3: a space"))?.text).toBe(
      "The token has an invalid form: position 3: a space",
    );
    expect(failureText(http(400, "invalid_request", "unknown field x"))?.text).toBe(
      "The request was not accepted: unknown field x",
    );
  });

  it("counts the violations of a validation failure", () => {
    const violations = [
      { code: "a", field: "f", message: "m" },
      { code: "b", field: "g", message: "n" },
    ];
    expect(failureText(http(400, "validation_failed", "x", violations as never))?.text).toBe(
      "The settings were not saved. Problems: 2",
    );
  });

  it("says 'no access' for a 403 with no code, and the server's text for a 404 with no code", () => {
    expect(failureText(http(403))?.text).toBe(t("error.forbidden"));
    expect(failureText(http(404, undefined, "unknown team x"))?.text).toBe("unknown team x");
  });

  it("says nothing about a 401: that is the end of the studio session, not a refused token", () => {
    expect(failureText(http(401))).toBeNull();
    expect(failureText(http(401, "token_rejected"))).toBeNull();
  });

  it("shows an unknown code with the server's text and does not treat it as a parse error", () => {
    const res = failureText(http(418, "teapot", "I am a teapot"));
    expect(res).toMatchObject({ text: "I am a teapot", unknown: true });
  });

  it("says the server could not be reached when there was no answer", () => {
    expect(failureText({ kind: "network", message: "Failed to fetch" })?.text).toBe(t("error.network"));
    expect(failureText({ kind: "unsupported" })?.text).toBe(t("state.unsupported"));
  });
});

describe("lastErrorClassText: the classes of the last error", () => {
  const rows: [string, Parameters<typeof t>[0]][] = [
    ["token_rejected", "problem.token_rejected"],
    ["forbidden", "problem.forbidden"],
    ["weeek_unavailable", "problem.unavailable"],
    ["rate_limited", "problem.rate_limited"],
    ["not_found", "problem.not_found"],
    ["request_rejected", "problem.request_rejected"],
    ["weeek_refused", "problem.weeek_refused"],
    ["contract_violation", "problem.bad_response"],
    ["write_unconfirmed", "problem.write_unconfirmed"],
    ["project_unavailable", "problem.project_unavailable"],
    // The older name of the same reading.
    ["board_unavailable", "problem.project_unavailable"],
    ["client_misconfigured", "problem.client_misconfigured"],
    ["token_not_set", "problem.token_not_set"],
    ["token_unreadable", "problem.token_unreadable"],
    ["secrets_unavailable", "problem.secrets_unavailable"],
    ["native_board_failed", "problem.native_board_failed"],
    ["internal_error", "problem.internal_error"],
  ];
  it.each(rows)("%s has its text", (cls, key) => {
    expect(lastErrorClassText(cls)).toEqual({ text: t(key), known: true });
  });

  it("shows an unknown class as its identifier", () => {
    expect(lastErrorClassText("from_the_future")).toEqual({ text: "from_the_future", known: false });
  });
});

describe("violationText", () => {
  it("uses the catalog's text for a known code and the server's message otherwise", () => {
    expect(violationText("project_not_found", "x")).toBe(t("violation.project_not_found"));
    expect(violationText("member_not_found", "x", { member: "Alex" })).toBe(
      t("violation.member_not_found", { member: "Alex" }),
    );
    expect(violationText("interval_too_short", "interval below 60 seconds")).toBe("interval below 60 seconds");
  });
});

describe("the reason of an unprocessed item and of an unread board", () => {
  it("uses the class table and names a class outside it", () => {
    expect(failureClassText("rate_limited")).toBe(t("problem.rate_limited"));
    expect(failureClassText("from_the_future")).toBe(t("class.unknown", { class: "from_the_future" }));
    expect(failureClassText("from_the_future")).toContain("from_the_future");
  });

  it("writes the text of an error_code and shows an unknown one as is", () => {
    expect(errorCodeText("weeek_unavailable")).toBe(t("problem.unavailable"));
    expect(errorCodeText("a_new_code")).toBe("a_new_code");
  });
});
