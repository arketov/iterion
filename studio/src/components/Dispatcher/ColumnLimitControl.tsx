// The limit of one board column, `agent.max_concurrent_by_state`, for the
// column's header slot. Rendered only where the column has a limit control (see
// hasColumnLimit); what it holds — a draft, the failure of a write — is gone
// with it.

import { useLayoutEffect, useRef } from "react";

import LimitControl from "./LimitControl";
import { hasColumnLimit } from "./quickLimits";
import { useQuickLimit, useSavedConfig } from "./useQuickLimit";

interface Props {
  /** The board state the limit is keyed by. */
  name: string;
  /** The column's title as its header shows it. */
  label: string;
  eligible: boolean;
}

export default function ColumnLimitControl({ name, label, eligible }: Props) {
  const config = useSavedConfig();
  if (!hasColumnLimit(config, name, eligible)) return null;
  return <ColumnLimit key={name} name={name} label={label} />;
}

function ColumnLimit({ name, label }: Pick<Props, "name" | "label">) {
  const limit = useQuickLimit({ kind: "column", name });
  const focus = useFocusHandOff();
  return (
    // React's focus events reach here from the popover's portal too.
    <span
      ref={focus.ref}
      className="contents"
      onFocus={focus.onFocus}
      onBlur={focus.onBlur}
    >
      <LimitControl {...limit} columnLabel={label} min={0} allowNoLimit />
    </span>
  );
}

/**
 * When the control goes away holding the focus — on its chip or in its popover —
 * the focus moves to the column's options button, or to the global limit's chip
 * when the column went with it. An operator who has moved on is left alone.
 */
function useFocusHandOff() {
  const ref = useRef<HTMLSpanElement>(null);
  // Not asked of the document on the way out: the popover sits in a portal, and
  // may have left before the chip does.
  const held = useRef(false);
  useLayoutEffect(() => {
    const node = ref.current;
    return () => {
      if (!held.current) return;
      const heirs = [
        node?.closest("[data-column-header]")?.querySelector<HTMLElement>("[data-column-options]"),
        document.querySelector<HTMLElement>("[data-global-limit] button"),
      ];
      // After the commit, when it is known which of the two is still there.
      queueMicrotask(() => {
        const active = document.activeElement;
        if (active && active !== document.body) return;
        heirs.find((heir) => heir?.isConnected)?.focus();
      });
    };
  }, []);
  return {
    ref,
    onFocus: () => {
      held.current = true;
    },
    onBlur: () => {
      held.current = false;
    },
  };
}
