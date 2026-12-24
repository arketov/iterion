// @vitest-environment jsdom

import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useIssueActions } from "./useIssueActions";

const api = vi.hoisted(() => ({ createIssue: vi.fn(), deleteIssue: vi.fn() }));
vi.mock("@/api/native", () => api);

function render() {
  const refresh = vi.fn().mockResolvedValue(undefined);
  const setError = vi.fn();
  const view = renderHook(() =>
    useIssueActions({
      refresh,
      setError,
      confirm: vi.fn().mockResolvedValue(true),
      setSelectedIds: vi.fn(),
      setAnchorId: vi.fn(),
    }),
  );
  return { ...view, refresh, setError };
}

beforeEach(() => {
  vi.resetAllMocks();
});
afterEach(cleanup);

describe("useIssueActions — where the new card is created", () => {
  it("starts with the dialog closed and no column", () => {
    const { result } = render();
    expect(result.current.creating).toBe(false);
    expect(result.current.createState).toBeNull();
  });

  it("opens the dialog with no column on setCreating(true)", () => {
    const { result } = render();
    act(() => result.current.setCreating(true));
    expect(result.current.creating).toBe(true);
    expect(result.current.createState).toBeNull();
  });

  it("opens the dialog for the named column on openCreateIn", () => {
    const { result } = render();
    act(() => result.current.openCreateIn("review"));
    expect(result.current.creating).toBe(true);
    expect(result.current.createState).toBe("review");
  });

  it("forgets the column when the dialog is closed", () => {
    const { result } = render();
    act(() => result.current.openCreateIn("review"));
    act(() => result.current.setCreating(false));
    expect(result.current.creating).toBe(false);
    expect(result.current.createState).toBeNull();

    act(() => result.current.setCreating(true));
    expect(result.current.createState).toBeNull();
  });

  it("closes the dialog, forgets the column and refreshes after a create", async () => {
    api.createIssue.mockResolvedValue({ id: "i1" });
    const { result, refresh, setError } = render();
    act(() => result.current.openCreateIn("review"));

    await act(() => result.current.onCreate({ title: "New card", state: "review" }));

    expect(api.createIssue).toHaveBeenCalledWith(
      expect.objectContaining({ title: "New card", state: "review" }),
    );
    expect(result.current.creating).toBe(false);
    expect(result.current.createState).toBeNull();
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(setError).not.toHaveBeenCalled();
  });

  it("keeps the dialog and its column when the create is refused", async () => {
    api.createIssue.mockRejectedValue(new Error("issue: unknown state"));
    const { result, refresh, setError } = render();
    act(() => result.current.openCreateIn("review"));

    await act(() => result.current.onCreate({ title: "New card", state: "review" }));

    expect(setError).toHaveBeenCalledWith("issue: unknown state");
    expect(result.current.creating).toBe(true);
    expect(result.current.createState).toBe("review");
    expect(refresh).not.toHaveBeenCalled();
  });
});
