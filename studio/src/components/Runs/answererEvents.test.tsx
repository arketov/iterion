// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { asRunEvent, type RunEvent, type RunSnapshot, type WireWorkflow } from "@/api/runs";
import { messagesFromEvents } from "@/lib/runChat/messagesFromEvents";
import { irKindResolver } from "@/lib/runChat/nodeKindResolver";
import { buildExecutionsAt, timelineMarks } from "@/lib/snapshotReducer";
import { runStore } from "@/store/run";
import { reduceEvents } from "@/store/run/reducer";

import { PauseTab } from "./detail/PauseTab";
import { EventRow } from "./eventLog/EventRow";
import { useAnnotatedEvents } from "./eventLog/useAnnotatedEvents";

vi.mock("@/store/document", () => ({
  useDocumentStore: (
    select: (state: { currentSource: string | null }) => unknown,
  ) => select({ currentSource: null }),
}));

// The answerer journal of an llm / llm_or_human node: four event types of its
// own, plus an escalation that is an ordinary human_input_requested carrying
// more keys. None of the four changes what the run console says the run is
// doing, and the escalation is answered like an ask_user pause.

afterEach(cleanup);

const NEW_TYPES = [
  "interaction_context_degraded",
  "interaction_auto_answered",
  "ask_channel_unavailable",
  "interaction_limit_exceeded",
];

function wire(seq: number, type: string, nodeId?: string, data?: Record<string, unknown>): RunEvent {
  return asRunEvent({
    seq,
    timestamp: `2026-01-01T00:00:${String(seq).padStart(2, "0")}Z`,
    type,
    run_id: "run_1",
    node_id: nodeId,
    data,
  });
}

const ESCALATION_KEYS = {
  escalated_by_answerer: true,
  handoff_reason: "limit_cost",
  question_key: "e5e7f729",
  chain_depth: 1,
  answerer_model: "anthropic/claude-haiku-4-5",
  answer_cost_usd: 0.31,
  context_level: "agent",
};

const pauseData = (questions: Record<string, unknown>) => ({
  interaction_id: "run_1_review",
  questions,
  source: "delegate",
  backend: "claw",
});

function stream(questions: Record<string, unknown>): RunEvent[] {
  return [
    wire(1, "node_started", "plan", { kind: "agent", iteration: 0 }),
    wire(2, "interaction_context_degraded", "plan", {
      question_key: "9c1e0d3f",
      chain_depth: 0,
      iteration: 0,
      context_level: "agent",
      degraded_reason: "backend_unsupported",
      backend: "codex",
    }),
    wire(3, "interaction_auto_answered", "plan", {
      interaction_id: "run_1_plan_auto_27234dcf",
      question_key: "27234dcf",
      chain_depth: 0,
      iteration: 0,
      questions: { q1: "Which branch?" },
      answers: { q1: "main" },
      answerer_model: "anthropic/claude-haiku-4-5",
      answer_cost_usd: 0.0123,
      context_level: "digest",
      history_truncated: true,
    }),
    wire(4, "node_finished", "plan", { output: { summary: "planned" } }),
    wire(5, "node_started", "review", { kind: "agent", iteration: 0 }),
    wire(6, "ask_channel_unavailable", "review", {
      backend: "codex",
      channel_case: "backend_without_sync_ask",
      iteration: 0,
    }),
    wire(7, "interaction_limit_exceeded", "review", {
      question_key: "e5e7f729",
      chain_depth: 1,
      iteration: 0,
      limit: "interaction_max_cost_usd",
      limit_value: 0.3,
      outcome: "escalated",
    }),
    wire(8, "human_input_requested", "review", { ...pauseData(questions), ...ESCALATION_KEYS }),
    wire(9, "run_paused", "review"),
  ];
}

const without = (events: RunEvent[]) => events.filter((e) => !NEW_TYPES.includes(e.type));

const emptySnapshot = {
  run: { id: "run_1", status: "running" },
  executions: [],
  last_seq: 0,
} as unknown as RunSnapshot;

/** The live store's state after the events, minus the event list itself. */
function foldStore(events: RunEvent[]) {
  const base = { ...runStore.getState(), snapshot: emptySnapshot };
  const { events: _appended, ...state } = { ...base, ...reduceEvents(base, events) };
  return state;
}

const workflow: WireWorkflow = {
  name: "wf",
  entry: "plan",
  nodes: [
    { id: "plan", kind: "agent" },
    { id: "review", kind: "agent" },
  ],
  edges: [],
};

const chat = (events: RunEvent[]) =>
  messagesFromEvents({ resolver: irKindResolver(workflow), events, snapshot: null });

const ASK_USER = { ask_user_response: "Which credentials may I use?" };

describe("answerer journal events in the run console", () => {
  const events = stream(ASK_USER);

  it("leave the live store's run state as the stream without them", () => {
    expect(without(events)).toHaveLength(events.length - NEW_TYPES.length);
    expect(foldStore(events)).toEqual(foldStore(without(events)));
  });

  it("change nothing when they are the latest events", () => {
    const before = { ...runStore.getState(), snapshot: emptySnapshot };
    const running = { ...before, ...reduceEvents(before, [events[0]!]) };
    const late = events
      .filter((e) => NEW_TYPES.includes(e.type))
      .map((e, i) => ({ ...e, seq: 100 + i }));
    const diff = reduceEvents(running, late);
    expect(Object.keys(diff).sort()).toEqual(["events", "snapshot"]);
    expect(diff.snapshot?.run).toBe(running.snapshot?.run);
    expect(diff.snapshot?.executions).toBe(running.snapshot?.executions);
  });

  it("leave the replayed snapshot and the timeline marks unchanged", () => {
    expect(buildExecutionsAt(events, 9)).toEqual(buildExecutionsAt(without(events), 9));
    expect(timelineMarks(events)).toEqual(timelineMarks(without(events)));
  });

  it("leave the chat transcript unchanged", () => {
    expect(chat(events)).toEqual(chat(without(events)));
  });

  it("show as event log rows naming their type and node", () => {
    function Rows() {
      const { annotated } = useAnnotatedEvents(events);
      return (
        <>
          {annotated.map((ann) => (
            <EventRow key={ann.event.seq} ann={ann} />
          ))}
        </>
      );
    }
    render(<Rows />);
    for (const type of NEW_TYPES) {
      const row = screen.getByText(type).closest("button");
      expect(row?.textContent).toContain(events.find((e) => e.type === type)!.node_id);
      expect(row?.textContent).toContain("iteration=0");
    }
  });
});

describe.each([
  ["a native ask_user question", ASK_USER],
  ["a fallback-protocol question", { q1: "Which credentials may I use?" }],
])("an escalation carrying %s", (_name, questions) => {
  const events = stream(questions);
  // The same pause with no answerer behind it.
  const plain = events.map((e) =>
    e.type === "human_input_requested" ? wire(e.seq, e.type, e.node_id, pauseData(questions)) : e,
  );

  it("is a pending blocking question, like an ask_user pause", () => {
    const state = foldStore(events);
    expect(state.pendingHumanInput).toMatchObject({
      interaction_id: "run_1_review",
      node_id: "review",
      questions,
    });
    expect(state.executionsById.get("exec:main:review:0")?.status).toBe("paused_waiting_human");
    expect(state.snapshot?.run.status).toBe("paused_waiting_human");

    const asked = chat(events).filter((m) => m.kind === "human-question");
    expect(asked).toHaveLength(1);
    expect(asked[0]).toMatchObject({ status: "pending", nodeId: "review", questions });
    expect(asked).toEqual(chat(plain).filter((m) => m.kind === "human-question"));
  });

  it("offers an answer form without showing the hand-off code", () => {
    render(<PauseTab runId="run_1" matching={events.filter((e) => e.node_id === "review")} />);
    expect(screen.getByRole("textbox")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Submit & Resume" })).toBeTruthy();
    expect(screen.getByText("Which credentials may I use?")).toBeTruthy();
    expect(screen.queryByText(/limit_cost/)).toBeNull();
  });
});
