import { GitBranch } from "lucide-react";

import { forgeTeamRepoKey } from "@/api/forgeConnections";
import type { NativeIssue } from "@/api/native";
import LastRunOutcome, { type RunOutcomeRecord } from "@/components/shared/LastRunOutcome";
import { LaunchFailureDetails } from "@/components/shared/LaunchFailureDetails";
import { Select } from "@/components/ui/Select";
import { useActiveRepo } from "@/hooks/useActiveRepo";

import { BlockHeading, FieldShell, useInstantWrite } from "./fields";
import { usePanel } from "./panelContext";

// The run-state blocks of the Details tab, in the order of details-tab.md,
// "Состояние запусков": "Last run result", "Dispatcher gave up", "Did not
// start", "Claimed by"; each shows only when it has data. Plus the repository
// block of the cloud mode.

const TERMINAL = new Set(["finished", "failed", "failed_resumable", "cancelled"]);

// The issue's last run: the pointer, else the newest entry of its history.
export function lastRunIdOf(issue: NativeIssue): string {
  if (issue.last_run_id) return issue.last_run_id;
  const runs = issue.runs ?? [];
  return runs.length > 0 ? (runs[runs.length - 1]?.run_id ?? "") : "";
}

// lastRunRecord is the "Last run result" source (FT-9). The issue's own
// `last_run_status` fields win (the card badge reads the same); only without
// them — local issues older than the local outcome write — the block is built
// from the last run's record, and only for a terminal status. A record read as
// NOT terminal (the run was resumed, is queued or paused) removes the block in
// both cases: the result it would show is no longer the run's state. A record
// that failed to load leaves the issue's fields as the source.
export function lastRunRecord(
  issue: NativeIssue,
  run: { id: string; status: string; error?: string; failure_code?: string; finished_at?: string } | null,
): RunOutcomeRecord | null {
  const runId = lastRunIdOf(issue);
  const rec = run && run.id === runId ? run : null;
  if (rec && !TERMINAL.has(rec.status)) return null;
  if (issue.last_run_status?.trim()) {
    return {
      last_run_id: runId || undefined,
      last_run_status: issue.last_run_status,
      last_run_error: issue.last_run_error,
      last_run_error_code: issue.last_run_error_code,
      last_run_at: issue.last_run_at,
    };
  }
  if (rec) {
    return {
      last_run_id: rec.id,
      last_run_status: rec.status,
      last_run_error: rec.error,
      last_run_error_code: rec.failure_code,
      last_run_at: rec.finished_at,
    };
  }
  return null;
}

// The give-up stamp is current while the card sits in the column it wrote and
// either it was made before any run (`launch`) or it names the last run.
export function gaveUpCurrent(issue: NativeIssue): boolean {
  const g = issue.gave_up;
  if (!g) return false;
  if (g.state !== issue.state) return false;
  return !!g.launch || g.run_id === lastRunIdOf(issue);
}

// The first line of the "Dispatcher gave up" block, shared with the Activity
// feed's entry of the same name. 0 attempts counts as absent.
export function gaveUpSentence(attempts?: number): string {
  return `The dispatcher gave up on this issue${attempts ? ` after ${attempts} attempts` : ""}.`;
}

export function RunStateBlocks() {
  const { issue, lastRun } = usePanel();
  const outcome = lastRunRecord(issue, lastRun);
  const failures = issue.launch_failures ?? [];
  return (
    <>
      {outcome && (
        <div className="space-y-1" data-testid="last-run-result">
          <BlockHeading>Last run result</BlockHeading>
          <LastRunOutcome record={outcome} />
        </div>
      )}
      {gaveUpCurrent(issue) && issue.gave_up && (
        <div
          className="space-y-1 rounded border border-warning/40 bg-warning-soft p-2"
          data-testid="gave-up"
        >
          <BlockHeading tone="warning">Dispatcher gave up</BlockHeading>
          <p className="text-xs text-warning-fg">{gaveUpSentence(issue.gave_up.attempts)}</p>
          {issue.gave_up.reason && (
            <p className="text-xs text-fg-muted">Reason: {issue.gave_up.reason}</p>
          )}
        </div>
      )}
      {failures.length > 0 && (
        <div
          className="space-y-2 rounded border border-danger/40 bg-danger-soft p-2"
          data-testid="launch-failures-section"
        >
          <BlockHeading tone="danger">Did not start</BlockHeading>
          {[...failures].reverse().map((f, i) => (
            <div
              key={`${f.at}-${f.run_id ?? ""}-${i}`}
              className={i > 0 ? "border-t border-danger/20 pt-2" : undefined}
            >
              <LaunchFailureDetails failure={f} />
            </div>
          ))}
        </div>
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
