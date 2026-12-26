import { useId, type ReactNode } from "react";

import { Button } from "@/components/ui/Button";
import { CopyButton } from "@/components/ui/CopyButton";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { formatDateTime } from "@/lib/format";
import { describeLaunchFailure } from "@/lib/launchFailure";
import { shellLabel } from "@/lib/retryError";

import {
  attemptsText,
  hookRowLines,
  refusalRowLines,
  type LaunchRow,
  type RetryLaunchMode,
} from "./didNotStartRules";
import { BlockHeading } from "./fields";

// The "Did not start" block of the Details tab
// (docs/features/board-panel-run-actions/screens/did-not-start.md): one row per
// kind of refusal, the log opened in place from the fields the task already
// came with, and one row of buttons for the whole block.

/** What the block's buttons do and remember; the panel's frame supplies it. */
export interface LaunchControls {
  /** The task is in the dispatcher's retry queue. */
  queued: boolean;
  /** A run action is under way, or the task is deleted. */
  disabled: boolean;
  /** The retry was queued while the dispatcher is paused. */
  pauseNotice: boolean;
  onRetryLaunch: (mode: RetryLaunchMode) => void;
  /** Null unless the task's set of run actions has "Retry from zero". */
  onRetryFromZero: (() => void) | null;
  openLogs: ReadonlySet<string>;
  onToggleLog: (key: string) => void;
}

// The one row of buttons under the block: "Retry launch", then "Retry from
// zero". A missing one is skipped; with neither there is no row.
export function LaunchButtons({
  mode,
  onRetryFromZero,
  launch,
}: {
  mode: RetryLaunchMode | null;
  onRetryFromZero: (() => void) | null;
  launch: LaunchControls;
}) {
  if (!mode && !onRetryFromZero) return null;
  return (
    <>
      {/* The attribute keeps the focus in the panel when a button goes. */}
      <div data-run-actions className="flex flex-wrap items-center gap-2">
        {mode && (
          <Button
            size="sm"
            variant="secondary"
            className="max-w-full"
            disabled={launch.disabled}
            onClick={() => launch.onRetryLaunch(mode)}
          >
            Retry launch
          </Button>
        )}
        {onRetryFromZero && (
          <Button
            size="sm"
            variant="danger"
            className="max-w-full"
            disabled={launch.disabled}
            onClick={onRetryFromZero}
          >
            Retry from zero
          </Button>
        )}
      </div>
      {mode && launch.pauseNotice && (
        <InlineBanner tone="info" layout="inline" role="status">
          The retry is queued — it runs after you resume the dispatcher.
        </InlineBanner>
      )}
    </>
  );
}

export function DidNotStartBlock({
  rows,
  nextAttempt,
  mode,
  launch,
}: {
  rows: LaunchRow[];
  /** When the dispatcher launches again by itself; null when it will not. */
  nextAttempt: string | null;
  mode: RetryLaunchMode | null;
  launch: LaunchControls;
}) {
  return (
    <div
      className="space-y-2 rounded border border-danger/40 bg-danger-soft p-2"
      data-testid="launch-failures-section"
    >
      <BlockHeading tone="danger">Did not start</BlockHeading>
      {rows.map((row, i) => (
        <div key={row.key} className={i > 0 ? "border-t border-danger/20 pt-2" : undefined}>
          <Row
            row={row}
            nextAttempt={row.kind === "refusal" ? nextAttempt : null}
            open={launch.openLogs.has(row.key)}
            onToggle={() => launch.onToggleLog(row.key)}
          />
        </div>
      ))}
      <LaunchButtons mode={mode} onRetryFromZero={launch.onRetryFromZero} launch={launch} />
    </div>
  );
}

function Time({ iso }: { iso: string }) {
  return (
    <time dateTime={iso} title={iso}>
      {formatDateTime(iso)}
    </time>
  );
}

// Output is shown as text, wrapped and never cut.
function Output({ children, tone = "muted" }: { children: ReactNode; tone?: "muted" | "danger" }) {
  return (
    <pre
      className={`whitespace-pre-wrap rounded bg-surface-2/40 p-1.5 font-mono text-micro [overflow-wrap:anywhere] ${
        tone === "danger" ? "text-danger-fg" : "text-fg-muted"
      }`}
    >
      {children}
    </pre>
  );
}

function Row({
  row,
  nextAttempt,
  open,
  onToggle,
}: {
  row: LaunchRow;
  nextAttempt: string | null;
  open: boolean;
  onToggle: () => void;
}) {
  const logId = useId();
  const failure = row.kind === "hooks" ? row.last : null;
  const reason = row.kind === "refusal" ? row.refusal.last_reason : undefined;
  const shell = failure
    ? shellLabel(failure.shell, failure.shell_path, failure.shell_source)
    : "";
  const lines = failure ? hookRowLines(failure) : refusalRowLines(reason);
  const hasLog = failure
    ? !!(failure.error?.trim() || failure.stderr?.trim())
    : !!reason?.trim();

  return (
    <div className="min-w-0 space-y-1 text-xs" data-testid="launch-failure">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
        <span className="font-semibold text-danger-fg [overflow-wrap:anywhere]">
          {failure ? describeLaunchFailure(failure) : "The launch was refused"}
        </span>
        <span className="text-fg-muted">
          {attemptsText(row.attempts)}
          {row.time && (
            <>
              {" · "}
              <Time iso={row.time} />
            </>
          )}
        </span>
      </div>
      {shell && (
        <div className="text-fg-muted">
          Shell: <code className="break-all">{shell}</code>
        </div>
      )}
      {nextAttempt && (
        <div className="text-fg-muted">
          Next attempt not before <Time iso={nextAttempt} />
        </div>
      )}
      {lines.length > 0 && <Output>{lines.join("\n")}</Output>}
      {hasLog && (
        <>
          <button
            type="button"
            className="text-accent-text underline underline-offset-2"
            aria-expanded={open}
            aria-controls={logId}
            onClick={onToggle}
          >
            {open ? "Hide log" : "Open log"}
          </button>
          <div id={logId} hidden={!open} className="space-y-1">
            {open && failure && (
              <>
                {failure.error && <Output tone="danger">{failure.error}</Output>}
                {failure.stderr && <Output>{failure.stderr}</Output>}
                {failure.run_id && (
                  <div className="text-fg-subtle [overflow-wrap:anywhere]">
                    Attempt id {failure.run_id} — no run was created under it.
                  </div>
                )}
              </>
            )}
            {open && !failure && <Output tone="danger">{reason}</Output>}
          </div>
        </>
      )}
      {failure?.log_path && (
        <div className="flex items-center gap-1.5 text-fg-muted">
          <span>Log:</span>
          <code className="min-w-0 break-all">{failure.log_path}</code>
          <CopyButton value={failure.log_path} variant="icon" label="Copy log path" />
        </div>
      )}
    </div>
  );
}
