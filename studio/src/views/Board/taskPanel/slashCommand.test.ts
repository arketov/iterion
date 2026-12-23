import { describe, expect, it } from "vitest";

import {
  SLASH_HINT_CLOUD,
  SLASH_HINT_LOCAL,
  hasSlashCandidate,
  slashHint,
} from "./slashCommand";

describe("hasSlashCandidate — the leading-line rule of comments-api.md", () => {
  it.each([
    ["/revi", true],
    ["  /x y", true],
    ["/", true],
    ["/ text", true],
    ["> цитата\n/x", true],
    ["\n\n  \n/x", true],
    ["> a\n>> b\n\n/x\nmore", true],
    ["текст\n/x", false],
    ["", false],
    ["   \n\t\n", false],
    ["> only a quote", false],
    ["hello /x", false],
    ["/x\r\ntext", true],
    ["text\r\n/x", false],
  ])("%j → %s", (text, want) => {
    expect(hasSlashCandidate(text)).toBe(want);
  });
});

describe("slashHint — the text by the page's mode", () => {
  it("says 'may launch a bot' locally, for any mode but cloud", () => {
    expect(slashHint("/revi", "local")).toBe(SLASH_HINT_LOCAL);
    expect(slashHint("/revi", "desktop")).toBe(SLASH_HINT_LOCAL);
    expect(SLASH_HINT_LOCAL).toBe("A /command may launch a bot and move this issue to Ready");
  });

  it("says 'does not launch a bot' in the cloud", () => {
    expect(slashHint("/revi", "cloud")).toBe(SLASH_HINT_CLOUD);
    expect(SLASH_HINT_CLOUD).toBe("In cloud mode a /command does not launch a bot");
  });

  it("shows nothing while the mode is not known, or the text has no candidate", () => {
    expect(slashHint("/revi", undefined)).toBe("");
    expect(slashHint("text\n/revi", "local")).toBe("");
    expect(slashHint("", "cloud")).toBe("");
  });
});
