// @vitest-environment jsdom

import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { NativeIssue } from "@/api/native";

import { useIssueActions } from "./useIssueActions";

const api = vi.hoisted(() => ({
  createIssue: vi.fn(),
  deleteIssue: vi.fn(),
  patchIssue: vi.fn(),
}));
vi.mock("@/api/native", () => api);

describe("useIssueActions onSave", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    api.patchIssue.mockResolvedValue({});
  });

  it("PATCHes only the keys the modal sent", async () => {
    const { result } = renderHook(() =>
      useIssueActions({
        refresh: vi.fn().mockResolvedValue(undefined),
        setError: vi.fn(),
        confirm: vi.fn(),
        setSelectedIds: vi.fn(),
        setAnchorId: vi.fn(),
      }),
    );
    act(() => result.current.setEditing({ id: "id", title: "t", state: "todo" } as NativeIssue));
    await act(() => result.current.onSave({ priority: 5 }));

    expect(api.patchIssue).toHaveBeenCalledTimes(1);
    const [id, body] = api.patchIssue.mock.calls[0] as [string, unknown];
    expect(id).toBe("id");
    expect(JSON.parse(JSON.stringify(body))).toEqual({ priority: 5 });
  });

  it("passes a cleared assignee and bot_args through as sent", async () => {
    const { result } = renderHook(() =>
      useIssueActions({
        refresh: vi.fn().mockResolvedValue(undefined),
        setError: vi.fn(),
        confirm: vi.fn(),
        setSelectedIds: vi.fn(),
        setAnchorId: vi.fn(),
      }),
    );
    act(() => result.current.setEditing({ id: "id", title: "t", state: "todo" } as NativeIssue));
    await act(() => result.current.onSave({ assignee: "", bot_args: {} }));

    const [, body] = api.patchIssue.mock.calls[0] as [string, unknown];
    expect(JSON.parse(JSON.stringify(body))).toEqual({ assignee: "", bot_args: {} });
  });
});
