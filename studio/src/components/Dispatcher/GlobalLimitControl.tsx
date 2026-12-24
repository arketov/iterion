import LimitControl from "./LimitControl";
import { useQuickLimit } from "./useQuickLimit";

/** The dispatcher's global limit, `agent.max_concurrent`, in the dispatcher bar. */
export default function GlobalLimitControl() {
  const limit = useQuickLimit({ kind: "global" });
  return (
    // Marked so that a column control that disappears with its column can hand
    // the focus here.
    <span className="contents" data-global-limit="">
      <LimitControl {...limit} min={1} allowNoLimit={false} />
    </span>
  );
}
