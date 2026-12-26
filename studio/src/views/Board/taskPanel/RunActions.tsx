import { Button } from "@/components/ui/Button";

import type { PanelAction } from "../../PipelineBoard/primaryAction";

// The row of run actions (screens/run-actions.md): which buttons, and in what
// order, the shared rules decided. An empty set takes no room at all.
export function RunActions({
  actions,
  disabled,
  onPress,
}: {
  actions: PanelAction[];
  disabled: boolean;
  onPress: (action: PanelAction) => void;
}) {
  if (actions.length === 0) return null;
  return (
    <div
      role="group"
      aria-label="Run actions"
      data-run-actions
      className="flex flex-wrap items-center gap-2"
    >
      {actions.map((action) => (
        <Button
          key={action.label}
          size="sm"
          variant={action.danger ? "danger" : "secondary"}
          className="max-w-full"
          disabled={disabled}
          onClick={() => onPress(action)}
        >
          {action.label}
        </Button>
      ))}
    </div>
  );
}
