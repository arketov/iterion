// @vitest-environment jsdom
//
// What the rebinding of a tab to the path relative to the project does not
// touch (ТС-5.42). The documents of nested bots are kept by the string that
// was asked, whatever name the answer carries; and the file watcher, whose
// events name files by paths relative to the project, reloads a tab whose
// document sits under that same relative path.
import { cleanup, render, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({ openFile: vi.fn() }));
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  ...api,
}));

const ws = vi.hoisted(() => {
  const handlers = new Set<(e: unknown) => void>();
  return {
    fileWatcher: {
      connect: vi.fn(),
      disconnect: vi.fn(),
      subscribe: vi.fn((fn: (e: unknown) => void) => {
        handlers.add(fn);
        return () => {
          handlers.delete(fn);
        };
      }),
    },
    emit: (e: unknown) => {
      for (const h of [...handlers]) h(e);
    },
  };
});
vi.mock("@/api/ws", () => ({ fileWatcher: ws.fileWatcher }));

import type { IterDocument } from "@/api/types";
import { createEmptyDocument } from "@/lib/defaults";
import { applyOpenedFile, type OpenedFile } from "@/lib/openedFile";
import { DocumentStoreProvider, createDocumentStore } from "@/store/document";
import { useUIStore } from "@/store/ui";

import { useFileWatcher } from "./useFileWatcher";
import { useSubbotDocuments } from "./useSubbotDocuments";

const REL = "bots/flow.bot";

const opened = (path: string, source = "workflow w:\n"): OpenedFile =>
  ({ path, source, document: createEmptyDocument(), diagnostics: [], bindable: true }) as unknown as OpenedFile;

beforeEach(() => {
  vi.resetAllMocks();
  useUIStore.setState({ toasts: [] });
});
afterEach(cleanup);

describe("documents of nested bots", () => {
  it("are kept by the string that was asked, not by the name the answer carries", async () => {
    // The answer names the child by another path than the one asked for.
    api.openFile.mockResolvedValue({ ...opened("somewhere/else.bot") });
    const parent = {
      ...createEmptyDocument(),
      subbots: [{ name: "child", source: "child.bot" }],
    } as unknown as IterDocument;
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={qc}>{children}</QueryClientProvider>
    );

    // The parent tab is named by its path relative to the project, as a
    // rebound tab is.
    const { result } = renderHook(() => useSubbotDocuments(parent, REL), { wrapper });

    await waitFor(() => expect(result.current.get("bots/child.bot")?.doc).toBeTruthy());
    expect(api.openFile).toHaveBeenCalledWith("bots/child.bot");
    expect([...result.current.keys()]).toEqual(["bots/child.bot"]);
  });
});

function Watcher() {
  useFileWatcher();
  return null;
}

describe("reload by the file watcher", () => {
  it("applies an event naming the path relative to the project to the tab bound to that path", async () => {
    const store = createDocumentStore();
    applyOpenedFile(opened(REL, "workflow w: old\n"), store.getState());
    render(
      <DocumentStoreProvider store={store}>
        <Watcher />
      </DocumentStoreProvider>,
    );
    api.openFile.mockResolvedValue(opened(REL, "workflow w: new\n"));

    ws.emit({ type: "file_modified", path: REL });

    await waitFor(() => expect(api.openFile).toHaveBeenCalledWith(REL), { timeout: 2000 });
    await waitFor(() => expect(store.getState().currentSource).toBe("workflow w: new\n"), { timeout: 2000 });
  });
});
