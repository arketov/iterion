// Pure logic of the quick limits: what the global and a column's limit are in a
// saved dispatcher config, the copy of a config with one of them changed, and
// which columns have a limit control. No React and no requests here.
//
// A column name is an arbitrary key — `constructor` and `__proto__` are legal —
// so the maps keyed by it are read through their own properties only, and the
// name is never trimmed.

import type { DispatcherConfig, DispatcherSnapshot } from "@/api/dispatcher";

import { setAgentKey } from "./agentKeys";

/** The global limit in force when the config names none, or 0: the studio's
 *  copy of DefaultMaxConcurrent in pkg/dispatcher/config.go. */
export const DEFAULT_MAX_CONCURRENT = 4;

/** The one limit a control shows and writes. */
export type LimitTarget = { kind: "global" } | { kind: "column"; name: string };

function has(record: object | undefined, key: string): boolean {
  return !!record && Object.prototype.hasOwnProperty.call(record, key);
}

function own<T>(record: Record<string, T> | undefined, key: string): T | undefined {
  return has(record, key) ? record![key] : undefined;
}

/** The limit in force, as read; null is a column with no limit. */
export function effectiveLimit(cfg: DispatcherConfig, target: LimitTarget): number | null {
  if (target.kind === "global") return cfg.agent?.max_concurrent || DEFAULT_MAX_CONCURRENT;
  return own(cfg.agent?.max_concurrent_by_state, target.name) ?? null;
}

/**
 * A copy of `cfg` with the one limit set to `next`, or removed when it is null;
 * everything else is as it was read, and `cfg` is not changed. A column map left
 * with no key is removed altogether.
 */
export function withLimit(
  cfg: DispatcherConfig,
  target: LimitTarget,
  next: number | null,
): DispatcherConfig {
  if (target.kind === "global") return setAgentKey(cfg, "max_concurrent", next ?? undefined);
  // A spread keeps an own `__proto__` property; assigning one would not create it.
  const map = { ...cfg.agent?.max_concurrent_by_state };
  if (next === null) delete map[target.name];
  else {
    Object.defineProperty(map, target.name, {
      value: next,
      enumerable: true,
      writable: true,
      configurable: true,
    });
  }
  return setAgentKey(
    cfg,
    "max_concurrent_by_state",
    Object.keys(map).length > 0 ? map : undefined,
  );
}

/** The slots a snapshot counts as taken against the limit. */
export function usedSlots(snapshot: DispatcherSnapshot, target: LimitTarget): number {
  if (target.kind === "global") return snapshot.slots.global_used;
  return own(snapshot.slots.per_state_used, target.name) ?? 0;
}

/**
 * Whether a board column has a limit control: there is a saved config, it drives
 * the native board, and the column is eligible or already has a saved limit
 * (of any value, 0 included).
 */
export function hasColumnLimit(
  cfg: DispatcherConfig | null | undefined,
  name: string,
  eligible: boolean,
): boolean {
  if (!cfg || cfg.tracker.kind !== "native") return false;
  return eligible || has(cfg.agent?.max_concurrent_by_state, name);
}
