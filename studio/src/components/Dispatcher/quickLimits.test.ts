// The pure rules of the quick limits. The test names carry the numbers of the
// feature's test plan
// (docs/features/board-dispatcher-quick-controls/spec/tests.md).
import { describe, expect, it } from "vitest";

import type { AgentConfig, DispatcherConfig, TrackerKind } from "@/api/dispatcher";

import {
  effectiveLimit,
  hasColumnLimit,
  usedSlots,
  withLimit,
  type LimitTarget,
} from "./quickLimits";
import { k1, k2, k4, kGL, s1 } from "./quickLimitsTestKit";

const GLOBAL: LimitTarget = { kind: "global" };
const column = (name: string): LimitTarget => ({ kind: "column", name });

/** K-1 with exactly this `agent`, or with none. */
function withAgent(agent: AgentConfig | undefined): DispatcherConfig {
  const cfg = k1();
  if (agent === undefined) delete cfg.agent;
  else cfg.agent = agent;
  return cfg;
}

/** As a config is read: JSON, so that a `__proto__` key is an own property. */
const byState = (json: string) =>
  withAgent({ max_concurrent_by_state: JSON.parse(json) as Record<string, number> });

const written = (cfg: DispatcherConfig) => JSON.stringify(cfg.agent);

describe("the limit in force and the copy that changes it", () => {
  // One case per row of the table «Что показывается и что пишется».
  it("TC-01 a global limit that is absent or 0 reads as 4", () => {
    expect(effectiveLimit(k2(), GLOBAL)).toBe(4);
    expect(effectiveLimit(withAgent({ max_concurrent: 0 }), GLOBAL)).toBe(4);
    expect(effectiveLimit(withAgent(undefined), GLOBAL)).toBe(4);
  });

  it("TC-01 confirming the default over an absent key changes nothing to write", () => {
    expect(effectiveLimit(k2(), GLOBAL)).toBe(4);
    expect(k2().agent).not.toHaveProperty("max_concurrent");
  });

  it("TC-01 a global limit of 1 is written over an absent key", () => {
    expect(withLimit(k2(), GLOBAL, 1).agent?.max_concurrent).toBe(1);
  });

  it("TC-01 a global limit creates an absent agent", () => {
    expect(withLimit(withAgent(undefined), GLOBAL, 5).agent).toEqual({ max_concurrent: 5 });
  });

  it("TC-01 the largest number is read as it is", () => {
    const cfg = withAgent({ max_concurrent: Number.MAX_SAFE_INTEGER });
    expect(effectiveLimit(cfg, GLOBAL)).toBe(9007199254740991);
  });

  it.each([
    ["0 closes the column", '{"ready":2,"ghost":1}', "ready", 0, '{"ready":0,"ghost":1}'],
    ["no limit removes its key alone", '{"ready":2,"ghost":1}', "ready", null, '{"ghost":1}'],
    ["a new column is added", '{"ready":2}', "blocked", 3, '{"ready":2,"blocked":3}'],
    ["__proto__ becomes a key of its own", '{"ready":2}', "__proto__", 1, '{"ready":2,"__proto__":1}'],
    ["a name is not trimmed", '{"ready ":2,"ready":1}', "ready ", 3, '{"ready ":3,"ready":1}'],
  ] as const)("TC-01 %s", (_, saved, name, next, result) => {
    const copy = withLimit(byState(saved), column(name), next);
    expect(written(copy)).toBe(`{"max_concurrent_by_state":${result}}`);
    expect(effectiveLimit(copy, column(name))).toBe(next);
  });

  it("TC-01 removing the last column limit removes the map", () => {
    const copy = withLimit(byState('{"ready":2}'), column("ready"), null);
    expect(copy.agent).not.toHaveProperty("max_concurrent_by_state");
  });

  it.each([
    ["the limit already saved", "ready", 2],
    ["no limit on a column that has none", "review", null],
  ] as const)("TC-01 confirming %s is nothing to write", (_, name, next) => {
    expect(effectiveLimit(byState('{"ready":2}'), column(name))).toBe(next);
  });

  it("TC-01 a column named like an object member has no limit until one is saved", () => {
    expect(effectiveLimit(byState('{"ready":2}'), column("constructor"))).toBeNull();
    expect(effectiveLimit(byState('{"ready":2}'), column("__proto__"))).toBeNull();
    expect(effectiveLimit(byState('{"__proto__":1}'), column("__proto__"))).toBe(1);
  });

  it("TC-01 the slots in use are read by the column's own name", () => {
    expect(usedSlots(s1(), GLOBAL)).toBe(2);
    expect(usedSlots(s1(), column("ready"))).toBe(1);
    expect(usedSlots(s1(), column("review"))).toBe(0);
    expect(usedSlots(s1(), column("constructor"))).toBe(0);
  });
});

describe("the copy leaves the rest alone", () => {
  const spaced = (cfg: DispatcherConfig) => {
    cfg.agent!.max_concurrent_by_state = {
      ghost: 1,
      ...cfg.agent!.max_concurrent_by_state,
      "in review ": 5,
    };
    return cfg;
  };

  it.each([
    ["K-4", () => spaced(k4())],
    ["K-GL", () => spaced(kGL())],
  ])("TC-02 %s: one key differs and the read config is untouched", (_, read) => {
    const cfg = read();
    const before = JSON.stringify(cfg);

    const global = withLimit(cfg, GLOBAL, 7);
    expect(JSON.stringify(cfg)).toBe(before);
    expect(global).toEqual({ ...read(), agent: { ...read().agent, max_concurrent: 7 } });

    const limits = read().agent!.max_concurrent_by_state;
    const both = withLimit(global, column("in review "), 6);
    expect(JSON.stringify(cfg)).toBe(before);
    expect(both).toEqual({
      ...read(),
      agent: {
        ...read().agent,
        max_concurrent: 7,
        max_concurrent_by_state: { ...limits, "in review ": 6 },
      },
    });
    expect(global.agent!.max_concurrent_by_state).toEqual(limits);
  });
});

describe("which column has a limit control", () => {
  const on = (kind: TrackerKind, limits?: Record<string, number>): DispatcherConfig => ({
    ...k1(),
    tracker: { kind },
    agent: { max_concurrent_by_state: limits },
  });

  it("TC-03 none without a saved config", () => {
    expect(hasColumnLimit(null, "ready", true)).toBe(false);
    expect(hasColumnLimit(undefined, "ready", true)).toBe(false);
  });

  it.each(["github", "forgejo", "gitlab"] as const)("TC-03 none on the %s tracker", (kind) => {
    expect(hasColumnLimit(on(kind), "ready", true)).toBe(false);
    expect(hasColumnLimit(on(kind, { ready: 2 }), "ready", true)).toBe(false);
  });

  it.each<[string, boolean, Record<string, number> | undefined, boolean]>([
    ["eligible with no limit", true, undefined, true],
    ["not eligible with no limit", false, undefined, false],
    ["not eligible with a limit of 2", false, { done: 2 }, true],
    ["not eligible with a limit of 0", false, { done: 0 }, true],
    ["terminal with a limit", false, { done: 1 }, true],
    ["terminal with no limit", false, { ready: 1 }, false],
  ])("TC-03 native, %s", (_, eligible, limits, expected) => {
    expect(hasColumnLimit(on("native", limits), "done", eligible)).toBe(expected);
  });

  it("TC-03 a column named like an object member has no saved limit of its own", () => {
    expect(hasColumnLimit(on("native", {}), "constructor", false)).toBe(false);
  });
});
