// Shared by the tests of the quick limits: the fixtures of the feature's test
// plan (docs/features/board-dispatcher-quick-controls/spec/tests.md,
// «Фикстуры») and the fake dispatcher server behind a mocked
// `@/api/dispatcher`. No DOM here, so a Node test may import it.

import { QueryClient } from "@tanstack/react-query";
import { vi } from "vitest";

import type {
  AgentConfig,
  DispatcherConfig,
  DispatcherSnapshot,
  ManagerState,
  ManagerStatus,
} from "@/api/dispatcher";
import type { NativeIssue, NativeState } from "@/api/native";

/** K-1: the native board, a global limit of 3 and keys the control must keep. */
export function k1(): DispatcherConfig {
  return {
    workflow: "bots/main.bot",
    tracker: { kind: "native" },
    agent: { max_concurrent: 3, max_turns: 20, unknown_to_studio: "kept" } as AgentConfig,
  };
}

/** K-2: K-1 with no global limit. */
export function k2(): DispatcherConfig {
  const cfg = k1();
  delete cfg.agent!.max_concurrent;
  return cfg;
}

function withColumnLimits(limits: Record<string, number>): DispatcherConfig {
  const cfg = k1();
  cfg.agent!.max_concurrent_by_state = limits;
  return cfg;
}

/** K-3: K-1 with a limit on `blocked`, a column that is not eligible. */
export const k3 = () => withColumnLimits({ blocked: 2 });

/** K-4: K-1 with a limit on `ready` and one on a column the board lacks. */
export const k4 = () => withColumnLimits({ ready: 2, ghost: 1 });

/** K-GL: K-1 on an external tracker, its token masked as the server sends it. */
export function kGL(): DispatcherConfig {
  return {
    ...k1(),
    tracker: {
      kind: "gitlab",
      gitlab: { host: "gitlab.example.com", repo: "group/project", token: "***" },
    },
  };
}

/** D-1: the columns of the board. */
export const D1_STATES: NativeState[] = [
  { name: "ready", eligible: true },
  { name: "review" },
  { name: "blocked" },
  { name: "done", terminal: true },
];

/** D-1: its card in a column the board does not have. */
export const D1_UNMAPPED_ISSUE: NativeIssue = {
  id: "i-unmapped",
  title: "A card in an unknown column",
  state: "parked",
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
};

/** What GET /state answers while no dispatcher runs: no slots at all. */
export function idleSnapshot(): DispatcherSnapshot {
  return {
    name: "",
    tracker: "",
    generated_at: "2026-12-01T00:00:00Z",
    polling_interval_seconds: 0,
    stall_timeout_seconds: 0,
    paused: false,
    running: null,
    retries: null,
    slots: { global_max: 0, global_used: 0 },
  };
}

/** S-1: two slots in use, one of them counted against `ready`. */
export function s1(): DispatcherSnapshot {
  return {
    ...idleSnapshot(),
    name: "default",
    tracker: "native",
    polling_interval_seconds: 30,
    stall_timeout_seconds: 600,
    running: [],
    retries: [],
    slots: { global_max: 4, global_used: 2, per_state_used: { ready: 1 } },
  };
}

export type Endpoint = "getStatus" | "getState" | "getConfig" | "saveConfig";

/** How the test releases a request it holds. */
export interface Held {
  /** Answers with `value`, or with what the server holds now. */
  answer: (value?: unknown) => void;
  /** Rejects with this text; a write is not stored. */
  fail: (error: string) => void;
  /** Stores a write and loses the answer. */
  lose: (error: string) => void;
}

interface Release {
  value?: unknown;
  error?: string;
  lost?: boolean;
}

/** Each answer is a fresh copy through JSON, as off the wire: a `__proto__` key
 *  comes back as an own property. */
function copy<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

/**
 * The saved config, the dispatcher's state and its snapshot, as the server holds
 * them. A test changes the fields to stand for a change made elsewhere.
 */
export function createFakeServer(
  initial: {
    config: DispatcherConfig | null;
    state?: ManagerState;
    snapshot?: DispatcherSnapshot;
  },
) {
  const held: Record<Endpoint, Promise<Release>[]> = {
    getStatus: [],
    getState: [],
    getConfig: [],
    saveConfig: [],
  };

  async function call<T>(endpoint: Endpoint, respond: () => T): Promise<T> {
    const release: Release = (await held[endpoint].shift()) ?? {};
    if (release.error !== undefined && !release.lost) throw new Error(release.error);
    const answer = respond();
    if (release.error !== undefined) throw new Error(release.error);
    return copy(release.value === undefined ? answer : (release.value as T));
  }

  const server = {
    config: initial.config,
    state: initial.state ?? ("idle" as ManagerState),
    snapshot: initial.snapshot ?? idleSnapshot(),

    /** Holds the next request to `endpoint` until the test releases it. */
    hold(endpoint: Endpoint): Held {
      let release!: (r: Release) => void;
      held[endpoint].push(new Promise<Release>((resolve) => (release = resolve)));
      return {
        answer: (value) => release({ value }),
        fail: (error) => release({ error }),
        lose: (error) => release({ error, lost: true }),
      };
    },

    /** Puts the server behind the mocked calls of `@/api/dispatcher`. */
    serve(api: Record<Endpoint, ReturnType<typeof vi.fn>>) {
      api.getStatus.mockImplementation(() =>
        call<ManagerStatus>("getStatus", () => ({
          state: server.state,
          has_config: server.config !== null,
        })),
      );
      api.getState.mockImplementation(() => call("getState", () => server.snapshot));
      api.getConfig.mockImplementation(() => call("getConfig", () => server.config));
      api.saveConfig.mockImplementation((sent: DispatcherConfig) => {
        const stored = copy(sent);
        return call("saveConfig", () => (server.config = stored));
      });
    },
  };
  return server;
}

/** A client of one test: no retry, and no defaults for mutations — the queue,
 *  the retry and the network mode have to come from the control. */
export function newQueryClient(): QueryClient {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } });
}

/** Radix positions a popover and a tooltip with ResizeObserver, which jsdom lacks. */
export function stubResizeObserver(): void {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
}
