import { describe, expect, it } from "vitest";

import { editorUrlWithFile } from "./editorDeepLink";

describe("editorUrlWithFile", () => {
  it("replaces file and keeps node, from and the other parameters", () => {
    expect(editorUrlWithFile("?file=%2Fabs%2Fa.bot&node=n1&from=run-1&focus=presets", "bots/a.bot")).toBe(
      "/editor?file=bots%2Fa.bot&node=n1&from=run-1&focus=presets",
    );
  });

  it("builds a bare file address when the current one has nothing else", () => {
    expect(editorUrlWithFile("", "bots/a.bot")).toBe("/editor?file=bots%2Fa.bot");
    expect(editorUrlWithFile("?file=%2Fabs%2Fa.bot", "bots/a.bot")).toBe("/editor?file=bots%2Fa.bot");
  });
});
