// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { t } from "@/views/Board/weeek/texts";

import ProjectBoardTab from "./ProjectBoardTab";

// C13 (part): the pointer line to /board/weeek on the "Project board" tab —
// always there, with or without a GitHub binding.

const h = vi.hoisted(() => ({ binding: null as unknown }));

vi.mock("@/api/boardBinding", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/boardBinding")>();
  return { ...actual, getBoardBinding: vi.fn(async () => h.binding) };
});
vi.mock("@/api/forgeConnections", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/forgeConnections")>();
  return { ...actual, listForgeConnections: vi.fn(async () => []) };
});

afterEach(() => {
  cleanup();
  h.binding = null;
});

function mount(canManage: boolean) {
  return render(
    <QueryClientProvider client={new QueryClient()}>
      <Router hook={memoryLocation({ path: "/integrations" }).hook}>
        <ProjectBoardTab teamID="team-1" canManage={canManage} />
      </Router>
    </QueryClientProvider>,
  );
}

describe("ProjectBoardTab WEEEK pointer", () => {
  it("shows the pointer sentence with a link to the sync page, before the binding loads", () => {
    mount(true);
    const pointer = screen.getByTestId("weeek-pointer");
    expect(pointer.textContent).toBe(t("integrations.pointer"));
    const link = screen.getByRole("link", { name: t("page.title") });
    expect(link.getAttribute("href")).toBe("/board/weeek");
  });

  it("shows the pointer for a team without a GitHub binding and a read-only member", async () => {
    mount(false);
    expect(await screen.findByText(/No project board is bound/)).toBeTruthy();
    expect(screen.getByTestId("weeek-pointer")).toBeTruthy();
  });

  it("shows the pointer next to an existing GitHub binding", async () => {
    h.binding = {
      owner: "acme",
      number: 3,
      owner_kind: "org",
      connection_id: "c1",
      project_title: "Delivery roadmap",
      sync_every_seconds: 120,
      status_mapping: [],
    };
    mount(true);
    expect(await screen.findByText("Delivery roadmap")).toBeTruthy();
    expect(screen.getByTestId("weeek-pointer")).toBeTruthy();
  });
});
