import { describe, expect, it } from "vitest";

import { TEXT_KEYS, WEEEK_CATALOG, fill, hasText, t, weeekText } from "./texts";

// C11 — the catalog: the key sets of `en` and `ru` are equal, the placeholders
// match, an unknown key is never empty. C3 (part) — the token warning equals
// the text of the token document in both languages.

const placeholders = (s: string) => [...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]!).sort();

describe("the text catalog (C11)", () => {
  it("has the same key set in en and ru", () => {
    const en = Object.keys(WEEEK_CATALOG.en).sort();
    const ru = Object.keys(WEEEK_CATALOG.ru).sort();
    expect(ru).toEqual(en);
    expect(TEXT_KEYS).toHaveLength(en.length);
    expect(en.length).toBeGreaterThan(150);
  });

  it("names every key weeek.<group>.<name> or weeek.<name>", () => {
    for (const key of Object.keys(WEEEK_CATALOG.en)) expect(key).toMatch(/^weeek\.[\w]+(\.[\w]+)*$/);
  });

  it("substitutes the same placeholders in both languages for every key", () => {
    for (const key of Object.keys(WEEEK_CATALOG.en)) {
      expect(placeholders(WEEEK_CATALOG.ru[key]!), key).toEqual(placeholders(WEEEK_CATALOG.en[key]!));
    }
  });

  it("has no empty text in either language", () => {
    for (const lang of ["en", "ru"] as const) {
      for (const [key, text] of Object.entries(WEEEK_CATALOG[lang])) {
        expect(text.trim(), `${lang} ${key}`).not.toBe("");
      }
    }
  });

  it("answers an unknown key with the key itself, never an empty string", () => {
    expect(weeekText("en", "no.such.key")).toBe("weeek.no.such.key");
    expect(weeekText("ru", "no.such.key")).toBe("weeek.no.such.key");
    expect(hasText("no.such.key")).toBe(false);
  });

  it("leaves a placeholder without a value visible instead of blank", () => {
    expect(fill("Team: {team}", {})).toBe("Team: {team}");
    expect(fill("Team: {team}", { team: "Platform" })).toBe("Team: Platform");
    expect(fill("{n} of {n}", { n: 3 })).toBe("3 of 3");
  });

  it("uses no plural forms in Russian: numbers follow a colon", () => {
    expect(weeekText("ru", "status.streak", { n: 3 })).toBe("Подряд не удалось проходов: 3");
    expect(weeekText("ru", "banner.refused", { n: 2 })).toContain("Карточек с отказанным перемещением: 2.");
  });

  it("carries every group the screen needs under the spec's names", () => {
    const required = [
      "page.title", "page.lead", "page.back", "page.team", "page.localScope", "page.githubNote", "page.githubLink",
      "board.menu", "board.chip.on", "board.chip.off", "board.chip.attention", "board.badge.refused",
      "integrations.pointer",
      "state.loading", "state.unsupported", "state.noTeam", "state.noBindingViewer", "state.stale",
      "state.removedElsewhere", "state.changedElsewhere",
      "status.asOf", "status.neverPassed", "status.lastPass", "status.durationUnknown", "status.nextAttempt",
      "status.streak", "status.unconfirmed", "status.retrying", "status.unknown", "status.history",
      "health.disabled", "health.waiting", "health.ok", "health.pass_error", "health.suspended",
      "suspend.token", "suspend.project_unavailable", "suspend.write_unconfirmed",
      "counter.created", "counter.moved", "counter.forced_done", "counter.conflicts", "counter.refused",
      "counter.errors", "counter.forced_done.hint", "counter.conflicts.hint", "counter.refused.hint",
      "banner.suspended.token", "banner.suspended.project", "banner.suspended.write", "resume.sameCause",
      "banner.partial", "banner.degradedRows", "banner.skips", "banner.refused",
      "banner.blockerSkips", "banner.blockerSkips.item", "banner.blockerSkips.more", "token.missingWithBinding",
      "token.heading", "token.set", "token.notSet", "token.unknown", "token.warning", "token.field", "token.check",
      "token.replace", "token.checking", "token.saved", "token.savedResumed",
      "action.create", "action.save", "action.edit", "action.cancel", "action.enable", "action.disable",
      "action.resume", "action.unbind", "action.deleteToken", "action.loadProjects", "action.retry",
      "action.details", "action.enableNeedsToken", "action.enableNeedsSave",
      "created.next", "saved", "saved.stillSuspended",
      "address.needsToken", "map.terminal", "conn.project", "conn.change",
      "interval.label", "interval.1", "interval.60", "interval.current", "interval.hint",
      "problem.token_rejected", "problem.internal_error", "problem.native_board_unavailable",
      "error.tokenShape", "error.network", "error.unknownCode",
      "violation.interval_too_long", "violation.state_not_on_board",
      "card.link", "card.labels", "card.comments", "card.refused", "card.refused.at",
      "reason.fromDone", "reason.completed", "reason.alsoMoved", "reason.boardRefused",
      "dialog.enable.title", "dialog.enable.confirm", "dialog.unbind.title", "dialog.unbind.confirm",
      "dialog.deleteToken.title", "dialog.deleteToken.confirm",
      "hint.forcedDone", "hint.forcedDone.title", "dialog.unbind", "dialog.deleteToken",
      "block.connection", "block.import", "block.statuses", "block.tags", "block.comments",
      "list.loading", "list.showAll", "list.showLess", "states.unavailable",
      "rule.heading", "union.duplicate", "filter.checkbox", "smap.heading", "skips.heading", "tags.heading",
      "comments.prefix", "health.partial", "failures.heading", "class.unknown", "status.cursor",
      "dialog.project.title", "dialog.widen.title", "dialog.commentsTo.title",
      "violation.member_not_found", "violation.owner_not_found", "violation.tag_not_found",
      "violation.comment_prefix_invalid",
    ];
    const missing = required.filter((k) => !hasText(k));
    expect(missing).toEqual([]);
  });

  it("has no key of the removed board, mapping and entry texts", () => {
    const removed = [
      "address.board", "address.boardsEmpty", "address.private", "address.unnamedBoard", "address.heading",
      "address.change", "map.heading", "map.remove", "map.boardChanged", "map.row",
      "entry.label", "banner.suspended.board", "banner.degradedColumn", "banner.degradedState",
      "banner.degradedEntry", "suspend.board_unavailable", "problem.board_unavailable",
      "violation.board_not_in_project", "violation.column_not_on_board", "dialog.import.title",
      "dialog.import.firstEnable", "dialog.import.boardChange", "card.inert",
    ];
    expect(removed.filter((k) => hasText(k))).toEqual([]);
  });

  it("shows the English set today", () => {
    expect(t("page.title")).toBe("WEEEK sync");
    expect(t("page.team", { team: "Platform" })).toBe("Team: Platform");
  });
});

describe("the token warning equals the token document's text (C3)", () => {
  // The texts of spec/token-secrets.md, "Предупреждение «от имени создателя токена»".
  const DOC_EN =
    "Write operations in WEEEK are performed on behalf of the token's creator and with their permissions. Boards and projects the creator cannot access are not visible. The token is not shown after it is saved: to change it, enter a new one.";
  const DOC_RU =
    "Операции записи в WEEEK выполняются от имени создателя токена и с его правами. Доски и проекты, недоступные ему, не видны. После сохранения токен не показывается: чтобы сменить его, введите новый.";

  it("matches in English and in Russian", () => {
    expect(weeekText("en", "token.warning")).toBe(DOC_EN);
    expect(weeekText("ru", "token.warning")).toBe(DOC_RU);
  });
});

describe("the long texts of the spec's catalog carry their substitutions", () => {
  it("fills the enable and project-change dialogs", () => {
    expect(weeekText("en", "dialog.enable.title", { project: "Delivery" })).toContain("Delivery");
    expect(weeekText("ru", "dialog.project.title", { project: "Поставка" })).toContain("Поставка");
  });

  it("names the column, state and count of a degraded row in both languages", () => {
    const params = { column: "QA", state: "review", n: 2, when: "5 minutes ago" };
    for (const lang of ["en", "ru"] as const) {
      const text = weeekText(lang, "smap.noColumn", params);
      expect(text).toContain("QA");
      expect(text).not.toMatch(/\{\w+\}/);
    }
  });
});
