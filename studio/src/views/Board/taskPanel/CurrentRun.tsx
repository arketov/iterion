import type { ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { Link } from "wouter";

import type { RunStatus } from "@/api/runs";
import { STATUS_VARIANT, labelForStatus } from "@/components/Runs/runStatusMeta";
import { Badge } from "@/components/ui/Badge";
import { formatDateTime } from "@/lib/format";
import { runErrorCode, runErrorHint } from "@/lib/runErrorHints";

import { usableTime } from "./activityFeed";
import {
  currentRunOutcome,
  runCostText,
  runDurationText,
  type CurrentRunOutcome,
} from "./currentRunRules";
import { BlockHeading } from "./fields";
import { usePanel } from "./panelContext";

// The Details tab's place for the task's current run: "Current run", or "No
// current run" once the pointer was reset (screens/current-run.md). `actions`
// is the row of run actions: the last row of either block, and alone when
// there is neither.
export function CurrentRunBlock({ actions }: { actions?: ReactNode }) {
  const { issue, currentRunId, currentRun, cardRunId, showActivity } = usePanel();
  const outcome = currentRunOutcome(issue, currentRunId, currentRun);
  if (outcome) return <RunFacts outcome={outcome} actions={actions} />;

  const history = issue.runs?.length ?? 0;
  // Only an answered card can say there is no unfinished run.
  if (!issue.last_run_id && cardRunId === "" && history > 0) {
    return (
      <div className="space-y-2" data-testid="no-current-run">
        <BlockHeading>No current run</BlockHeading>
        <button
          type="button"
          onClick={showActivity}
          className="inline-flex items-center gap-1 text-xs text-accent-text underline underline-offset-2"
        >
          Runs in history: {history}
          <ChevronRight className="h-3 w-3" aria-hidden="true" />
        </button>
        {actions}
      </div>
    );
  }
  return <>{actions}</>;
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 items-baseline gap-2">
      <dt className="w-14 shrink-0 text-fg-subtle">{label}</dt>
      <dd className="min-w-0 break-words text-fg-default [overflow-wrap:anywhere]">{children}</dd>
    </div>
  );
}

function RunFacts({ outcome, actions }: { outcome: CurrentRunOutcome; actions?: ReactNode }) {
  const { currentRunId, currentRun, currentRunMissing, currentRunReadAt } = usePanel();
  const { status, failureCode, error } = outcome;
  const code = runErrorCode({ failure_code: failureCode, error });
  // The hint answers a cause: without a code and a message there is none.
  const hint = code || error ? runErrorHint(code, { error }) : null;
  const bot =
    currentRun?.bundle_display_name?.trim() ||
    currentRun?.bundle_name?.trim() ||
    currentRun?.workflow_name?.trim();
  const started = currentRun ? usableTime(currentRun.created_at) : null;

  return (
    <div className="space-y-2" data-testid="current-run">
      <BlockHeading>Current run</BlockHeading>
      <div>
        <Badge variant={STATUS_VARIANT[status as RunStatus] ?? "neutral"}>
          {labelForStatus(status as RunStatus)}
        </Badge>
      </div>
      <dl className="space-y-0.5 text-xs">
        <Fact label="Bot">{bot || "—"}</Fact>
        <Fact label="Started">
          {started ? (
            <time dateTime={started} title={started}>
              {formatDateTime(started)}
            </time>
          ) : (
            "—"
          )}
        </Fact>
        <Fact label="Duration">
          {/* Recounted with every read of the record: no ticker of its own. */}
          {currentRun ? runDurationText(currentRun, currentRunReadAt) : "—"}
        </Fact>
        <Fact label="Cost">{runCostText(currentRun?.checkpoint)}</Fact>
      </dl>
      {(code || error || hint) && (
        <div className="min-w-0 space-y-1 text-caption text-warning-fg">
          {code && <span className="font-mono">{code}</span>}
          {error && <p className="whitespace-pre-wrap [overflow-wrap:anywhere]">{error}</p>}
          {hint && <p>{hint}</p>}
        </div>
      )}
      {!currentRunMissing && (
        <Link
          href={`/runs/${encodeURIComponent(currentRunId)}`}
          className="inline-block text-caption text-accent-text underline underline-offset-2"
        >
          View run
        </Link>
      )}
      {actions}
    </div>
  );
}
