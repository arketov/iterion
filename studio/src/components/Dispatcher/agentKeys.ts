import type { AgentConfig, DispatcherConfig } from "@/api/dispatcher";

// Helpers for the controls that own one key of `agent` (the per-column limits
// table, and the max attempts and card-state fields after it). A control that
// has not been touched never calls these: its key stays as it was read. After
// its first change event every event rebuilds only its own key in a copy of
// `agent` (spec/form-state.md, "Событие изменения").

/** The sentence the hints of these fields end with; the apply-on-save promise of ФТ-9. */
export const APPLIES_ON_SAVE = "Applies on save, no restart needed.";

/**
 * A copy of `agent` with `key` set to `value`, or with the key removed when
 * `value` is undefined. Removal means the object has no such property — not an
 * undefined value, not an empty string. The read object is never changed. An
 * absent `agent` is treated as empty.
 */
export function withAgentKey<K extends keyof AgentConfig>(
  agent: AgentConfig | undefined,
  key: K,
  value: AgentConfig[K] | undefined,
): AgentConfig {
  const next: Record<string, unknown> = { ...(agent ?? {}) };
  if (value === undefined) delete next[key];
  else next[key] = value;
  return next as AgentConfig;
}

/**
 * The config after a control writes (or removes) its `agent` key. `agent` is
 * not created just to remove a key: with no `agent` and nothing to write, the
 * same config object comes back. With a value to write, `agent` is created.
 */
export function setAgentKey<K extends keyof AgentConfig>(
  cfg: DispatcherConfig,
  key: K,
  value: AgentConfig[K] | undefined,
): DispatcherConfig {
  if (cfg.agent === undefined && value === undefined) return cfg;
  return { ...cfg, agent: withAgentKey(cfg.agent, key, value) };
}
