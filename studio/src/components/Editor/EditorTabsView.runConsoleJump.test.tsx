// @vitest-environment jsdom
//
// A jump from the run console again (ТС-5.35). The console names the run's file
// by its path relative to the project folder (runFileEditorUrl), which is the
// name a tab opened from the file list carries — so the jump finds that tab,
// activates it, and opens no new one; `node` and `from` stay in the address.
import { cleanup, render } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { runFileEditorUrl } from "@/lib/runFilePath";
import { useTabsStore } from "@/store/tabs";

import EditorTabsView from "./EditorTabsView";

vi.mock("@/components/shared/EditorTabHost", () => ({
  default: ({ tabId }: { tabId: string }) => <div data-testid={`host-${tabId}`} />,
}));
vi.mock("@/components/Home/RecentFilesPanel", () => ({ default: () => <div /> }));
vi.mock("./ProjectFilesPanel", () => ({ default: () => <div /> }));

let search = "";
vi.mock("wouter", () => ({
  useSearch: () => search,
  useLocation: () => ["/editor", vi.fn()],
  Link: ({ children }: { children: React.ReactNode }) => <span>{children}</span>,
}));

const activeParams = () => {
  const s = useTabsStore.getState();
  return s.tabs.find((t) => t.id === s.activeEditorTabId)?.params ?? null;
};

beforeEach(() => {
  useTabsStore.setState({ tabs: [], activeEditorTabId: null, activeRunTabId: null, currentProjectKey: null });
  search = "";
});
afterEach(cleanup);

describe("a repeated jump from the run console", () => {
  it("activates the tab of the same file opened from the list and opens no new one", () => {
    const store = useTabsStore.getState();
    const fromList = store.openTab("editor", { file: "bots/flow.bot" }, "flow.bot");
    store.openTab("editor", { file: "bots/other.bot" }, "other.bot");
    expect(useTabsStore.getState().activeEditorTabId).not.toBe(fromList);

    const url = runFileEditorUrl("/home/me/proj/bots/flow.bot", "/home/me/proj", "run-1", "plan");
    const query = url.slice(url.indexOf("?"));
    expect(new URLSearchParams(query).get("node")).toBe("plan");
    expect(new URLSearchParams(query).get("from")).toBe("run-1");
    search = query;

    render(<EditorTabsView />);

    expect(useTabsStore.getState().activeEditorTabId).toBe(fromList);
    expect(useTabsStore.getState().tabs).toHaveLength(2);
    expect(activeParams()).toEqual({ file: "bots/flow.bot" });
  });
});
