// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { AgentDecl, AnswererControls, HumanDecl, IterDocument, WorkflowDecl } from "@/api/types";

// Two vendor icon barrels on the agent form's import path resolve their ESM
// subpaths in a way vitest cannot follow (@lobehub/icons via ProviderIcon).
vi.mock("@/components/icons/ProviderIcon", () => ({
  ProviderIcon: () => null,
  ProviderLabel: () => null,
}));

import {
  DocumentStoreProvider,
  createDocumentStore,
  useDocumentStore,
  type DocumentStore,
} from "@/store/document";
import WorkflowSettingsForm from "../WorkflowSettingsForm";
import AgentForm from "./AgentForm";
import HumanForm from "./HumanForm";

// The answerer controls of an llm / llm_or_human interaction. The save POSTs
// the document as JSON, so what these tests read is that JSON: an emptied
// control leaves no key (the node inherits), a typed 0 keeps its key (the
// ceiling is lifted).

afterEach(cleanup);

beforeEach(() => {
  // react-query hooks on the agent form; refuse rather than reach the network.
  globalThis.fetch = vi.fn(async () => {
    throw new Error("no network in this test");
  }) as unknown as typeof fetch;
});

type Owner = "agent" | "judge" | "human" | "workflow";

const DEPTH = "Interaction Max Depth";
const COST = "Interaction Max Cost (USD)";
const TIMEOUT = "Interaction Timeout";
const CONTEXT = "Interaction Context";
const POLICY = "On Ask Channel Missing";
const ALL = [CONTEXT, DEPTH, COST, TIMEOUT, POLICY];

function seed(over: Partial<AgentDecl & HumanDecl & WorkflowDecl>): IterDocument {
  const llmNode = {
    model: "anthropic/claude-opus-5",
    input: "in",
    output: "out",
    system: "s",
    user: "u",
    session: "fresh" as const,
    interaction: "llm_or_human" as const,
  };
  return {
    prompts: [],
    schemas: [],
    agents: [{ ...llmNode, name: "worker", ...over }],
    judges: [{ ...llmNode, name: "verdict", ...over }],
    routers: [],
    humans: [{ name: "gate", input: "in", output: "out", instructions: "", interaction: "llm_or_human", ...over }],
    tools: [],
    computes: [],
    workflows: [{ name: "main", entry: "worker", edges: [], ...over }],
    comments: [],
  };
}

function Inspector({ owner }: { owner: Owner }) {
  const agent = useDocumentStore((s) => s.document?.agents[0]);
  const judge = useDocumentStore((s) => s.document?.judges[0]);
  const human = useDocumentStore((s) => s.document?.humans[0]);
  if (owner === "agent") return agent ? <AgentForm decl={agent} kind="agent" /> : null;
  if (owner === "judge") return judge ? <AgentForm decl={judge} kind="judge" /> : null;
  if (owner === "human") return human ? <HumanForm decl={human} /> : null;
  return <WorkflowSettingsForm />;
}

function mount(owner: Owner, over: Partial<AgentDecl & HumanDecl & WorkflowDecl> = {}) {
  const store: DocumentStore = createDocumentStore();
  store.getState().setDocument(seed(over));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <DocumentStoreProvider store={store}>
        <Inspector owner={owner} />
      </DocumentStoreProvider>
    </QueryClientProvider>,
  );
  const decl = () => {
    const d = store.getState().document!;
    return { agent: d.agents, judge: d.judges, human: d.humans, workflow: d.workflows }[owner][0]!;
  };
  /** The declaration as the save sends it. */
  const saved = () => JSON.parse(JSON.stringify(decl())) as AnswererControls & { interaction?: string };
  return { saved };
}

function queryControl(label: string): HTMLInputElement | HTMLSelectElement | null {
  const row = Array.from(globalThis.document.querySelectorAll("label")).find(
    (l) => l.firstChild?.textContent?.trim() === label,
  );
  return row?.parentElement?.querySelector<HTMLInputElement | HTMLSelectElement>("input, select") ?? null;
}

function control(label: string): HTMLInputElement | HTMLSelectElement {
  const found = queryControl(label);
  if (!found) throw new Error(`no field labelled ${label}`);
  return found;
}

const shown = () => ALL.filter((label) => queryControl(label) !== null);

const type = (label: string, value: string) =>
  fireEvent.change(control(label), { target: { value } });

const optionValues = (label: string) =>
  Array.from(control(label).querySelectorAll("option")).map((o) => o.value);

describe.each<Owner>(["agent", "judge", "workflow"])("answerer controls on the %s form", (owner) => {
  it("shows the five controls with the registry words and the defaults", () => {
    mount(owner);
    expect(shown()).toEqual(ALL);
    expect(optionValues(CONTEXT)).toEqual(["", "none", "digest", "agent"]);
    expect(optionValues(POLICY)).toEqual(["", "fail", "warn"]);
    expect(control(CONTEXT).textContent).toContain("default: none");
    expect(control(POLICY).textContent).toContain("default: fail");
    expect(control(DEPTH).getAttribute("placeholder")).toBe("default: 5");
    expect(control(COST).getAttribute("placeholder")).toBe("default: 0.50");
    expect(control(TIMEOUT).getAttribute("placeholder")).toBe("default: 180s");
  });

  it("keeps a typed 0 and removes the key of an emptied field", () => {
    const { saved } = mount(owner);

    type(DEPTH, "0");
    type(COST, "0");
    type(TIMEOUT, "0");
    expect(saved().interaction_max_depth).toBe(0);
    expect(saved().interaction_max_cost_usd).toBe(0);
    expect(saved().interaction_timeout).toBe("0");
    expect(control(DEPTH).value).toBe("0");
    expect(control(COST).value).toBe("0");

    type(DEPTH, "");
    type(COST, "");
    type(TIMEOUT, "");
    expect(saved()).not.toHaveProperty("interaction_max_depth");
    expect(saved()).not.toHaveProperty("interaction_max_cost_usd");
    expect(saved()).not.toHaveProperty("interaction_timeout");
  });

  it("writes a picked word and removes the key on the unset option", () => {
    const { saved } = mount(owner);

    type(CONTEXT, "none");
    type(POLICY, "warn");
    // `none` is a written value: it overrides the workflow's level.
    expect(saved().interaction_context).toBe("none");
    expect(saved().on_ask_channel_missing).toBe("warn");

    type(CONTEXT, "");
    type(POLICY, "");
    expect(saved()).not.toHaveProperty("interaction_context");
    expect(saved()).not.toHaveProperty("on_ask_channel_missing");
  });
});

describe("answerer controls on the human form", () => {
  it("shows context, cost and timeout — no depth and no channel policy", () => {
    mount("human");
    expect(shown()).toEqual([CONTEXT, COST, TIMEOUT]);
  });

  it("keeps a typed 0 and removes the key of an emptied field", () => {
    const { saved } = mount("human");

    type(COST, "0");
    type(TIMEOUT, "0");
    type(CONTEXT, "digest");
    expect(saved().interaction_max_cost_usd).toBe(0);
    expect(saved().interaction_timeout).toBe("0");
    expect(saved().interaction_context).toBe("digest");

    type(COST, "");
    type(TIMEOUT, "");
    type(CONTEXT, "");
    expect(saved()).not.toHaveProperty("interaction_max_cost_usd");
    expect(saved()).not.toHaveProperty("interaction_timeout");
    expect(saved()).not.toHaveProperty("interaction_context");
  });

  it("preserves the values it has no field for", () => {
    const { saved } = mount("human", {
      interaction_max_depth: 0,
      on_ask_channel_missing: "warn",
    });
    type(COST, "0.25");
    expect(saved()).toMatchObject({
      interaction_max_cost_usd: 0.25,
      interaction_max_depth: 0,
      on_ask_channel_missing: "warn",
    });
  });
});

describe.each<Owner>(["agent", "judge", "human"])("answerer controls the %s form hides", (owner) => {
  const written: AnswererControls = {
    interaction_context: "agent",
    interaction_max_depth: 0,
    interaction_max_cost_usd: 0,
    interaction_timeout: "90s",
    on_ask_channel_missing: "warn",
  };

  it("survive a switch to a mode that shows none of them", () => {
    const { saved } = mount(owner, written);
    type("Interaction", "human");
    expect(shown()).toEqual([]);
    expect(saved()).toMatchObject(written);
  });
});
