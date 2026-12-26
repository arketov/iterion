import type { ReactNode } from "react";
import { GitBranch } from "lucide-react";

import { forgeTeamRepoKey } from "@/api/forgeConnections";
import type { NativeIssue } from "@/api/native";
import { Select } from "@/components/ui/Select";
import { useActiveRepo } from "@/hooks/useActiveRepo";
import { latestLaunchFailure } from "@/lib/launchFailure";

import { CurrentRunBlock } from "./CurrentRun";
import { DidNotStartBlock, LaunchButtons, type LaunchControls } from "./DidNotStart";
import { launchRows, nextAttemptAt, retryLaunchMode } from "./didNotStartRules";
import { BlockHeading, FieldShell, useInstantWrite } from "./fields";
import { usePanel } from "./panelContext";

// The run-state blocks of the Details tab, in the order of details-tab.md,
// "Состояние запусков": "Current run" / "No current run", "Dispatcher gave up",
// "Did not start", "Claimed by"; each shows only when it has data. Plus the
// repository block of the cloud mode.

// The give-up stamp is current while the card sits in the column it wrote and
// either it was made before any run (`launch`), or it names the current run or
// the attempt of the newest hook refusal.
export function gaveUpCurrent(issue: NativeIssue, currentRunId: string): boolean {
  const g = issue.gave_up;
  if (!g) return false;
  if (g.state !== issue.state) return false;
  if (g.launch) return true;
  const newestAttempt = latestLaunchFailure(issue)?.run_id;
  return !!g.run_id && (g.run_id === currentRunId || g.run_id === newestAttempt);
}

// The first line of the "Dispatcher gave up" block, shared with the Activity
// feed's entry of the same name. 0 attempts counts as absent.
export function gaveUpSentence(attempts?: number): string {
  return `The dispatcher gave up on this issue${attempts ? ` after ${attempts} attempts` : ""}.`;
}

export function RunStateBlocks({
  runActions,
  launch,
}: {
  runActions?: ReactNode;
  launch: LaunchControls;
}) {
  const { issue, currentRunId } = usePanel();
  const gaveUp = gaveUpCurrent(issue, currentRunId);
  const rows = launchRows(issue);
  const mode = retryLaunchMode(launch.queued, gaveUp);
  return (
    <>
      <CurrentRunBlock actions={runActions} />
      {gaveUp && issue.gave_up && (
        <div
          className="space-y-1 rounded border border-warning/40 bg-warning-soft p-2"
          data-testid="gave-up"
        >
          <BlockHeading tone="warning">Dispatcher gave up</BlockHeading>
          <p className="text-xs text-warning-fg">{gaveUpSentence(issue.gave_up.attempts)}</p>
          {issue.gave_up.reason && (
            <p className="text-xs text-fg-muted">Reason: {issue.gave_up.reason}</p>
          )}
          {/* With no "Did not start" block, a give-up made before any run is
              retried from here. */}
          {rows.length === 0 && issue.gave_up.launch && (
            <LaunchButtons mode={mode} onRetryFromZero={null} launch={launch} />
          )}
        </div>
      )}
      {rows.length > 0 && (
        <DidNotStartBlock
          rows={rows}
          // Judged at every refresh of the panel: no ticker of its own.
          nextAttempt={nextAttemptAt(issue, gaveUp, Date.now())}
          mode={mode}
          launch={launch}
        />
      )}
      {issue.claim && (
        <p
          className="text-xs text-warning-fg"
          title="The dispatcher holds the claim until the run finishes."
        >
          Claimed by {issue.claim}
        </p>
      )}
    </>
  );
}

// RepositoryBlock: cloud only, and only with connected repositories or an
// existing link. A card synced from its forge (number or url) is read-only;
// the rest pick a repository (no way back to "No repository": the server
// cannot unlink). A repository since disconnected stays selectable so the
// link is not erased.
export function RepositoryBlock() {
  const { issue, write } = usePanel();
  const { repos, enabled } = useActiveRepo();
  const ex = issue.external;
  const serverKey = ex?.connection_id && ex.repo ? `${ex.connection_id}::${ex.repo}` : "";
  const { shown, error, commit } = useInstantWrite<string>(serverKey);
  if (!enabled) return null;
  if (repos.length === 0 && !ex) return null;

  const synced = ex && (ex.number > 0 || ex.url) ? ex : null;
  if (synced) {
    return (
      <div className="space-y-1">
        <BlockHeading>Repository</BlockHeading>
        <div className="flex items-center gap-2 rounded-md border border-border-default bg-surface-1 px-2.5 py-2 text-xs text-fg-muted">
          <GitBranch className="h-3.5 w-3.5 shrink-0 opacity-70" aria-hidden="true" />
          <span className="font-medium text-fg-default">{synced.repo}</span>
          {synced.number > 0 && (
            <span className="font-mono text-fg-subtle">#{synced.number}</span>
          )}
          <span className="ml-auto italic text-fg-subtle">synced from {synced.provider}</span>
        </div>
      </div>
    );
  }

  const inList = repos.some((r) => forgeTeamRepoKey(r) === shown);
  return (
    <FieldShell id="task-panel-repository" label="Repository" error={error}>
      <Select
        id="task-panel-repository"
        size="md"
        aria-label="Repository"
        value={shown}
        onChange={(e) => {
          const key = e.target.value;
          const picked = repos.find((r) => forgeTeamRepoKey(r) === key);
          if (picked) {
            void commit(key, () =>
              write({
                external: {
                  provider: picked.provider,
                  connection_id: picked.connection_id,
                  repo: picked.repo_full_name,
                },
              }),
            );
          }
        }}
      >
        {!ex && <option value="">No repository</option>}
        {repos.map((r) => (
          <option key={forgeTeamRepoKey(r)} value={forgeTeamRepoKey(r)}>
            {r.repo_full_name}
          </option>
        ))}
        {ex && !inList && (
          <option value={serverKey}>{ex.repo} (disconnected)</option>
        )}
      </Select>
    </FieldShell>
  );
}
