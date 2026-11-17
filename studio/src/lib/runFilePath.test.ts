// The path the run console hands to the editor: the absolute path the server
// recorded for a run, reduced to the path relative to the project folder when
// it lies under it — by the very comparison Open… applies to a typed path.
import { describe, expect, it } from "vitest";

import { normalizeWorkflowPath } from "./openByPath";
import { runFileEditorPath, runFileEditorUrl } from "./runFilePath";

describe("runFileEditorPath", () => {
  it("reduces a path under the project folder to the path relative to it", () => {
    expect(runFileEditorPath("/home/me/proj/bots/flow.bot", "/home/me/proj")).toBe("bots/flow.bot");
  });

  it("reduces a Windows path with the drive letter in another case, in slash form", () => {
    expect(runFileEditorPath("c:\\Users\\Me\\Proj\\bots\\flow.bot", "C:\\Users\\Me\\Proj")).toBe(
      "bots/flow.bot",
    );
    expect(runFileEditorPath("C:/Users/me/proj/bots/Flow.bot", "c:/users/ME/Proj/")).toBe("bots/Flow.bot");
  });

  it("keeps a path outside the project folder absolute", () => {
    expect(runFileEditorPath("/elsewhere/flow.bot", "/home/me/proj")).toBe("/elsewhere/flow.bot");
    expect(runFileEditorPath("/home/me/project2/flow.bot", "/home/me/proj")).toBe("/home/me/project2/flow.bot");
  });

  it("keeps the path as it is when the server told no project folder", () => {
    expect(runFileEditorPath("/home/me/proj/flow.bot", undefined)).toBe("/home/me/proj/flow.bot");
    expect(runFileEditorPath("/home/me/proj/flow.bot", null)).toBe("/home/me/proj/flow.bot");
  });

  it("does not touch a path that is already relative", () => {
    expect(runFileEditorPath("bots/flow.bot", "/home/me/proj")).toBe("bots/flow.bot");
  });

  it("agrees with the reduction Open… applies to a typed path", () => {
    const workDir = "C:\\Work\\Proj";
    for (const p of ["c:\\work\\proj\\bots\\a.bot", "C:/Work/Proj/b.bot", "/etc/c.bot", "D:\\x\\d.bot"]) {
      const typed = normalizeWorkflowPath(p, workDir);
      expect(runFileEditorPath(p, workDir)).toBe(typed.ok ? typed.path : p);
    }
  });
});

describe("runFileEditorUrl", () => {
  it("names the reduced file, the node and the run", () => {
    expect(runFileEditorUrl("/p/bots/a b.bot", "/p", "run-1", "n/1")).toBe(
      "/editor?file=bots%2Fa%20b.bot&node=n%2F1&from=run-1",
    );
  });

  it("leaves the node out when none is given and the path absolute when it is outside", () => {
    expect(runFileEditorUrl("/q/a.bot", "/p", "run-1")).toBe("/editor?file=%2Fq%2Fa.bot&from=run-1");
  });
});
