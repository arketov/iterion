// @vitest-environment jsdom
//
// A held control is one element at one place whether it is held or not (rva
// round 3): a hold that lifts — a catalog that loaded, a role that changed —
// while the control has the keyboard focus must leave the focus on it, not
// drop it to the document.
import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";

import HeldControl from "./HeldControl";

afterEach(cleanup);

const control = () => screen.getByRole("button", { name: "Go" });

// A held control that takes the focus opens its tooltip, and Radix positioning
// (floating-ui) needs ResizeObserver, which jsdom lacks.
beforeAll(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});

describe("HeldControl", () => {
  // The tooltip is the same sentence for a mouse and for a keyboard — and it
  // is shown to someone. A hold that lifts while the control has the focus
  // closes it; when the hold falls again with the focus elsewhere, nothing is
  // open over a control nobody is on (rva round 4, F7).
  it("does not show its reason again once the hold lifted and the focus left", async () => {
    const tree = (reason: string | null) => (
      <>
        <HeldControl reason={reason}>
          <button type="button">Go</button>
        </HeldControl>
        <button type="button">Elsewhere</button>
      </>
    );
    const { rerender } = render(tree("not yet"));
    act(() => control().focus());
    expect(screen.queryByRole("tooltip")).not.toBeNull();

    rerender(tree(null));
    expect(screen.queryByRole("tooltip")).toBeNull();
    act(() => screen.getByRole("button", { name: "Elsewhere" }).focus());
    rerender(tree("held again"));
    await act(async () => {});
    expect(document.activeElement?.textContent).toBe("Elsewhere");
    expect(screen.queryByRole("tooltip")).toBeNull();
  });

  it("keeps the control, and its focus, when the hold lifts and when it falls", () => {
    const tree = (reason: string | null) => (
      <HeldControl reason={reason}>
        <button type="button">Go</button>
      </HeldControl>
    );
    const { rerender } = render(tree("not yet"));
    const node = control();
    expect(node.getAttribute("aria-disabled")).toBe("true");
    expect(document.getElementById(node.getAttribute("aria-describedby") ?? "")?.textContent).toBe("not yet");
    node.focus();
    expect(document.activeElement).toBe(node);

    rerender(tree(null));
    expect(control()).toBe(node);
    expect(document.activeElement).toBe(node);
    expect(node.getAttribute("aria-disabled")).toBeNull();
    expect(node.getAttribute("aria-describedby")).toBeNull();

    rerender(tree("held again"));
    expect(control()).toBe(node);
    expect(document.activeElement).toBe(node);
    expect(node.getAttribute("aria-disabled")).toBe("true");
  });

  it("describes the control apart from why it is held, held or not", () => {
    const tree = (reason: string | null) => (
      <HeldControl reason={reason} hint="Said on hover" description="Said of the control">
        <button type="button">Go</button>
      </HeldControl>
    );
    const described = () =>
      document.getElementById(control().getAttribute("aria-describedby") ?? "")?.textContent;
    const { rerender } = render(tree(null));
    expect(control().getAttribute("aria-disabled")).toBeNull();
    expect(described()).toBe("Said of the control");
    act(() => control().focus());
    expect(screen.getByRole("tooltip").textContent).toBe("Said on hover");

    rerender(tree("not yet"));
    expect(control().getAttribute("aria-disabled")).toBe("true");
    expect(described()).toBe("Said of the control");
  });

  it("does not let the hint become the description of a control that has none", () => {
    render(
      <HeldControl reason={null} hint="Said on hover" description="">
        <button type="button">Go</button>
      </HeldControl>,
    );
    act(() => control().focus());
    expect(screen.getByRole("tooltip").textContent).toBe("Said on hover");
    expect(control().getAttribute("aria-describedby")).toBeNull();
  });

  it("shows no tooltip for a null hint, the control still held and described", () => {
    render(
      <HeldControl reason="not yet" hint={null}>
        <button type="button">Go</button>
      </HeldControl>,
    );
    act(() => control().focus());
    expect(screen.queryByRole("tooltip")).toBeNull();
    expect(document.getElementById(control().getAttribute("aria-describedby") ?? "")?.textContent).toBe("not yet");
  });

  // A popover trigger hands its props and its ref to what it wraps.
  it("hands a trigger's props and ref to the control, beside the control's own", () => {
    const seen: string[] = [];
    let node: HTMLElement | null = null;
    render(
      <HeldControl
        reason={null}
        ref={(el) => {
          node = el;
        }}
        aria-expanded={false}
        onClick={() => seen.push("trigger")}
      >
        <button type="button" data-own="kept" onClick={() => seen.push("own")}>
          Go
        </button>
      </HeldControl>,
    );
    expect(node).toBe(control());
    expect(control().getAttribute("aria-expanded")).toBe("false");
    expect(control().getAttribute("data-own")).toBe("kept");
    act(() => control().click());
    expect(seen).toEqual(["own", "trigger"]);
  });
});
