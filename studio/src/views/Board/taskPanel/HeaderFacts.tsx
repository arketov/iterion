import type { NativeBoard, NativeIssue } from "@/api/native";
import { Badge } from "@/components/ui/Badge";
import { ClampText } from "@/components/ui/ClampText";

import { labelPalette } from "../labelPalette";

// HeaderFacts is the header's one read-only line (header-description-bot.md,
// "Шапка"): column, priority, bot, assignee, labels — server values only, an
// empty one is left out. Nothing here takes focus or reacts to a click; a value
// longer than the line is clipped, whole in its tooltip.

// A value that may be long: the clipped text is for the eye, the named one for
// the screen reader.
function Fact({ shown, spoken }: { shown: string; spoken: string }) {
  return (
    <>
      <span aria-hidden="true" className="flex min-w-0">
        <ClampText text={shown} focusable={false} className="leading-normal" />
      </span>
      <span className="sr-only">{spoken}</span>
    </>
  );
}

export function HeaderFacts({ issue, board }: { issue: NativeIssue; board: NativeBoard }) {
  const column = board.states.find((s) => s.name === issue.state)?.display ?? issue.state;
  const priority = issue.priority ?? 0;
  const labels = issue.labels ?? [];
  return (
    <div
      data-header-facts
      className="mt-1 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-fg-subtle"
    >
      <span className="flex min-w-0 max-w-full" title={column}>
        <ClampText text={column} focusable={false} />
      </span>
      {priority > 0 && (
        <Badge variant="warning" title={`Priority ${priority} — higher numbers sort first`}>
          <span aria-hidden="true">P{priority}</span>
          <span className="sr-only">Priority {priority}</span>
        </Badge>
      )}
      {issue.bot && (
        <Badge variant="accent" className="min-w-0 max-w-full font-mono" title={`Bot: ${issue.bot}`}>
          <Fact shown={`🤖 ${issue.bot}`} spoken={`Bot ${issue.bot}`} />
        </Badge>
      )}
      {issue.assignee && (
        <span className="flex min-w-0 max-w-full" title={`Assignee: ${issue.assignee}`}>
          <Fact shown={`@${issue.assignee}`} spoken={`Assignee ${issue.assignee}`} />
        </span>
      )}
      {labels.length > 0 && (
        <ul aria-label="Labels" className="flex min-w-0 max-w-full flex-wrap gap-1">
          {labels.map((label, i) => (
            <li key={`${label}-${i}`} className="flex min-w-0 max-w-full">
              <span
                className="flex min-w-0 max-w-full rounded px-1.5 py-0.5 text-caption"
                style={labelPalette(label)}
                title={label}
              >
                <ClampText text={label} focusable={false} />
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
