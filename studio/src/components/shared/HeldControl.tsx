// A control held for a reason its user must be able to reach. A natively
// disabled button takes no focus, so a reason in its `title` exists for a
// mouse alone. Held here, the control stays in the tab order and says it is
// unavailable (aria-disabled); its description is the reason — a node that is
// always in the tree, so it is announced whether or not the tooltip is open —
// and the tooltip shows the same sentence on hover and on focus. The control's
// own handler does nothing while it is held: that stays the caller's rule.
// The control is one element at one place whether held or not, so a hold that
// lifts while it has the focus leaves the focus on it.
//
// A control with more to say than why it is held gives the tooltip (`hint`)
// and the description (`description`) apart from the reason, which alone
// decides the hold. It can also be the trigger of a popover: the props and the
// ref the trigger hands to HeldControl reach the control itself.

import {
  cloneElement,
  useId,
  useMemo,
  type HTMLAttributes,
  type ReactElement,
  type ReactNode,
  type Ref,
  type RefCallback,
} from "react";

import { Tooltip } from "@/components/ui";

type ControlProps = HTMLAttributes<HTMLElement> & { ref?: Ref<HTMLElement> };

type HeldControlProps = Omit<ControlProps, "children"> & {
  /** Why the control is held; null renders it as it is. */
  reason: string | null;
  /** What the tooltip shows: left out, the reason; null, no tooltip. */
  hint?: ReactNode;
  /** The control's description: left out, the reason; empty, none. */
  description?: string;
  children: ReactElement<ControlProps>;
};

export default function HeldControl({
  reason,
  hint,
  description,
  children,
  ref: outerRef,
  ...outer
}: HeldControlProps) {
  const id = useId();
  const own = children.props;
  const ref = useBothRefs(outerRef, own.ref);
  const said = description ?? reason;
  const props: Record<string, unknown> = handedOn(own, outer);
  if (ref) props.ref = ref;
  if (reason) {
    props["aria-disabled"] = true;
    props.className = [own.className, outer.className, "opacity-50 cursor-not-allowed"]
      .filter(Boolean)
      .join(" ");
  }
  if (said) props["aria-describedby"] = id;
  const control = cloneElement(children, props);
  // Which of the two a caller is does not change while its control is mounted.
  const describedApart = hint !== undefined || description !== undefined;
  // One tree shape whatever the reason: the control keeps its place — and the
  // keyboard focus it may hold — when the hold lifts or falls.
  return (
    <>
      <Tooltip content={hint === undefined ? reason : hint} stable>
        {describedApart ? <TooltipUndescribed>{control}</TooltipUndescribed> : control}
      </Tooltip>
      {said && (
        <span id={id} className="sr-only">
          {said}
        </span>
      )}
    </>
  );
}

/** Stands between the tooltip and a control that is described apart from it.
 *  The tooltip hands its trigger its own id as a description, which Radix adds
 *  to the control's rather than leave it be: it is dropped here, and the rest
 *  reaches the control. */
function TooltipUndescribed({
  children,
  ref: outerRef,
  ...passed
}: Omit<ControlProps, "children"> & { children: ReactElement<ControlProps> }) {
  const ref = useBothRefs(outerRef, children.props.ref);
  const outer = { ...passed };
  delete outer["aria-describedby"];
  const props = handedOn(children.props, outer);
  if (ref) props.ref = ref;
  return cloneElement(children, props);
}

/** What the trigger handed down, as the control takes it: its own attributes
 *  stay, and where both have a handler, both run — its own first. */
function handedOn(own: object, outer: object): Record<string, unknown> {
  const mine = own as Record<string, unknown>;
  const props: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(outer)) {
    const kept = mine[key];
    if (/^on[A-Z]/.test(key) && typeof kept === "function" && typeof value === "function") {
      props[key] = (...args: unknown[]) => {
        kept(...args);
        value(...args);
      };
    } else if (key === "className") {
      props[key] = [kept, value].filter(Boolean).join(" ");
    } else if (kept === undefined) {
      props[key] = value;
    }
  }
  return props;
}

/** One ref for the two holders of the control. Stable while they are: a ref
 *  that changed on every render would detach and attach the control each time. */
function useBothRefs(a: Ref<HTMLElement> | undefined, b: Ref<HTMLElement> | undefined) {
  return useMemo(() => {
    if (!a || !b) return a ?? b;
    const both: RefCallback<HTMLElement> = (node) => {
      for (const ref of [a, b]) {
        if (typeof ref === "function") ref(node);
        else ref.current = node;
      }
    };
    return both;
  }, [a, b]);
}
