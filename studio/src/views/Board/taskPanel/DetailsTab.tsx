import { useId, useState, type ReactNode } from "react";

import { Select } from "@/components/ui/Select";
import { formatDateTime } from "@/lib/format";

import { PullRequestsSection } from "../issueModal/PullRequestsSection";
import { WeeekCardSection } from "../weeek/boardEntry";

import { BotBlock } from "./BotBlock";
import {
  AssigneeField,
  BoardFieldBlock,
  DescriptionField,
  EditableText,
  FieldShell,
  LabelsField,
} from "./fields";
import type { LaunchControls } from "./DidNotStart";
import { usePanel } from "./panelContext";
import { BlockedByBlock, BlocksBlock, ParentBlock } from "./Relations";
import { RepositoryBlock, RunStateBlocks } from "./RunState";

// The Details tab (details-tab.md): the closed list of the issue's facts and
// the per-field editors. Nothing here takes focus on open — a focused field
// would cost the board its arrow keys. While the issue is "deleted" the whole
// tab is one disabled fieldset: data stays, nothing can be written.

const WHOLE = /^-?\d+$/;

function ColumnPriorityRow() {
  const { issue, board, write, changeColumn } = usePanel();
  const columnId = useId();
  const [to, setTo] = useState<string | null>(null);
  const known = board.states.some((s) => s.name === issue.state);
  const current = to ?? issue.state;
  return (
    <div className="grid grid-cols-2 gap-3">
      <FieldShell id={columnId} label="Column">
        <Select
          id={columnId}
          size="md"
          aria-label="Column"
          value={current}
          disabled={to !== null}
          onChange={async (e) => {
            const next = e.target.value;
            if (next === issue.state) return;
            setTo(next);
            try {
              await changeColumn(next);
            } finally {
              setTo(null);
            }
          }}
        >
          {board.states.map((s) => (
            <option key={s.name} value={s.name}>
              {s.display ?? s.name}
            </option>
          ))}
          {!known && <option value={issue.state}>{issue.state}</option>}
        </Select>
      </FieldShell>
      <EditableText
        label="Priority"
        help="Higher numbers rank higher — columns sort by priority descending (presets go up to P30). 0 = unprioritized."
        type="number"
        prefix="P"
        value={String(issue.priority ?? 0)}
        normalize={(s) => (s.trim() === "" ? "0" : s.trim())}
        validate={(t) => (WHOLE.test(t) ? null : "Priority must be a whole number.")}
        same={(a, b) => a === b || (WHOLE.test(a) && WHOLE.test(b) && Number(a) === Number(b))}
        onCommit={(t) => write({ priority: parseInt(t, 10) })}
      />
    </div>
  );
}

// A date row: shown only when the server's time is not the zero time (year 1,
// how the server serialises a card without the value).
function DateRow({ label, iso }: { label: string; iso?: string }) {
  if (!iso) return null;
  const t = Date.parse(iso);
  if (Number.isNaN(t) || iso.startsWith("0001-")) return null;
  return (
    <div className="flex items-baseline gap-2">
      <dt className="text-fg-subtle">{label}</dt>
      <dd>
        <time dateTime={iso} title={iso}>
          {formatDateTime(iso)}
        </time>
      </dd>
    </div>
  );
}

export function DetailsTab({
  runActions,
  launch,
}: {
  runActions?: ReactNode;
  launch: LaunchControls;
}) {
  const {
    issue,
    board,
    deleted,
    write,
    assigneeOptions,
    refreshSignal,
    resolveRelated: resolve,
  } = usePanel();
  const fields = board.fields ?? [];
  return (
    <fieldset disabled={deleted} className="m-0 min-w-0 space-y-4 border-0 p-0">
      <legend className="sr-only">Issue details</legend>
      <EditableText
        label="Title"
        required
        value={issue.title}
        validate={(t) => (t === "" ? "Title is required." : null)}
        onCommit={(t) => write({ title: t })}
      />
      <ColumnPriorityRow />
      <RunStateBlocks runActions={runActions} launch={launch} />
      <DescriptionField issue={issue} />
      <div className="grid grid-cols-2 gap-3">
        <LabelsField issue={issue} />
        <AssigneeField issue={issue} options={assigneeOptions} />
      </div>
      <RepositoryBlock />
      {fields.map((f) => (
        <BoardFieldBlock key={f.name} field={f} issue={issue} />
      ))}
      <BotBlock />
      <BlockedByBlock resolve={resolve} />
      <BlocksBlock />
      <ParentBlock resolve={resolve} />
      <PullRequestsSection issue={issue} refreshSignal={refreshSignal} />
      <WeeekCardSection link={issue.board_link} />
      <dl className="space-y-0.5 text-xs">
        <DateRow label="Created" iso={issue.created_at} />
        <DateRow label="Updated" iso={issue.updated_at} />
        <DateRow label="Column changed" iso={issue.state_at} />
      </dl>
    </fieldset>
  );
}
