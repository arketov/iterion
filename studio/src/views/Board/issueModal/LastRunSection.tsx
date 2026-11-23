import { useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "wouter";

import BranchDiffModal from "@/components/Runs/BranchDiffModal";
import HumanPromptForm from "@/components/Runs/conversation/HumanPromptForm";
import { discardRunBranch, getRun } from "@/api/runs";
import { ApiError, is404 } from "@/api/client";
import { rehydratePendingHumanInput } from "@/store/run/reducer";
import { Button } from "@/components/ui/Button";
import { Badge } from "@/components/ui/Badge";
import { CopyButton } from "@/components/ui/CopyButton";
import ConfirmDialog from "@/components/shared/ConfirmDialog";
import { useRunChildren } from "@/hooks/useRunChildren";
import { childLabel } from "@/components/Runs/runHeader/RunChildrenPanel";
import { useServerInfoStore } from "@/store/serverInfo";
import {
  STATUS_VARIANT,
  labelForStatus,
} from "@/components/Runs/runStatusMeta";
import type { RunRef } from "@/api/native";

// ChildrenDisclosure lets a run row in the card history expand to its
// shard/fork subtree — so an operator sees a card's pipeline tree
// without leaving the board. Lazy: the useRunChildren fetch is gated on
// `open`, so a collapsed history list makes ZERO children requests (no
// N+1 across the card's runs); the fetch only fires when the operator
// clicks a specific row open.
function ChildrenDisclosure({ runID }: { runID: string }) {
  const [open, setOpen] = useState(false);
  const { data: children } = useRunChildren(runID, open);
  return (
    <div className="text-xs">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="text-fg-muted hover:text-fg-default"
        title="Show this run's shard/fork children"
      >
        {open ? "▾" : "▸"} Children
        {open && children.length > 0 ? ` (${children.length})` : ""}
      </button>
      {open && children.length === 0 && (
        <span className="ml-1 text-fg-subtle">— none</span>
      )}
      {open && children.length > 0 && (
        <ul className="mt-1 space-y-1 pl-3">
          {children.map((c) => (
            <li key={c.id} className="flex items-center gap-1.5">
              <Link
                href={`/runs/${encodeURIComponent(c.id)}`}
                className="font-mono text-accent-text hover:underline"
                title={`Open child run ${c.id}`}
              >
                {childLabel(c)}
              </Link>
              <Badge variant={STATUS_VARIANT[c.status]} className="ml-auto">
                {labelForStatus(c.status)}
              </Badge>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

// BOARD_RUN_POLL_MS is the run-status poll period: one request per run per
// period while a record is shown (the panel's period, FT-21).
export const BOARD_RUN_POLL_MS = 5000;

// useBoardRun reads one run's record — the ONE status mechanism of the panel
// (task-panel.md, "Статусы запусков"): every reader of a run's status — the
// waiting-for-input strip, the "Last run result" block, the run entry and its
// answer form — shares this query key, so one request per run feeds them all.
//
// The rule: `finished` is the only status polled once per opening (a finished
// run never comes back: resume takes pauses, failed_resumable, cancelled and
// queued; rewind takes the others; a fork leaves the record cancelled). EVERY
// other status — running, queued, paused_waiting_human, paused_operator,
// failed, failed_resumable, cancelled — and an unknown one (the first request
// has not answered, or failed) is polled each period, so a resume, rewind,
// fork or pause done outside the panel (run console, `iterion resume`,
// another operator) shows up within the period. A hidden browser tab stops
// the polling (react-query pauses an interval in the background) and coming
// back refreshes at once — except a finished run, which stays as read.
export function useBoardRun(runID: string) {
  return useQuery({
    queryKey: ["board-last-run", runID],
    queryFn: ({ signal }) => getRun(runID, { signal }),
    // A run that does not exist will not appear by asking again.
    enabled: runID !== "",
    retry: (count, err) => !is404(err) && count < 2,
    refetchInterval: (q) =>
      q.state.data?.run?.status === "finished" ? false : BOARD_RUN_POLL_MS,
    refetchOnWindowFocus: (q) => q.state.data?.run?.status !== "finished",
  });
}

// AwaitingInput reads the stamped last run and, when it is paused on a
// human node, renders the answer affordance inline on the card — so an
// operator can respond to a paused pipeline directly from the board
// instead of detouring through the run console (issue #125, point 4).
//
// It reuses HumanPromptForm — the SAME schema-driven form the run console
// renders — so a paused human node's real answer fields (its output
// schema: enums, checkboxes, text) show, not the checkpoint's context
// vars. rehydratePendingHumanInput (shared, runtime-narrows the opaque
// checkpoint, gates on paused_waiting_human) yields the paused node id +
// questions map the form needs. sourceOverride={null} sends NO source so
// the server resumes against the run's persisted FilePath (the operator
// isn't editing this run's workflow); onResumed refetches the board view
// instead of the run-console WS machinery.
function AwaitingInput({ runID }: { runID: string }) {
  const { data, refetch } = useBoardRun(runID);
  const pending = data?.run ? rehydratePendingHumanInput(data) : null;
  // The form resets its draft (and the wizard its step) whenever the
  // `questions` identity changes. rehydratePendingHumanInput builds a fresh
  // `{}` when the checkpoint carries no questions, and every re-render (the
  // 5s poll included) would hand the form a new object. Rebuild the map only
  // when its content changes, so a poll returning the same pause is a no-op.
  const questionsKey = JSON.stringify(pending?.questions ?? {});
  const questions = useMemo<Record<string, unknown>>(
    () => JSON.parse(questionsKey),
    [questionsKey],
  );
  if (!pending || !pending.node_id) return null;
  return (
    <div
      className="rounded border border-warning/40 bg-warning-soft p-2 space-y-2"
      data-run-answer={runID}
    >
      <div className="text-micro uppercase tracking-wide text-warning-fg">
        ⏸ Awaiting input
      </div>
      <HumanPromptForm
        runId={runID}
        nodeId={pending.node_id}
        questions={questions}
        sourceOverride={null}
        onResumed={() => void refetch()}
      />
    </div>
  );
}

// Final statuses — the server refuses a branch discard on anything else
// (failed_resumable included: the run can still be resumed), so the button
// is only offered on these.
const DISCARDABLE_STATUSES = new Set(["finished", "failed", "cancelled"]);

// RunPanel renders one run's surfaces (paused answer affordance, run
// console link, branch diff, worktree links). It is the single-run unit
// the run-history list repeats — and the same body the back-compat
// single-last-run fallback renders.
//
// Renders nothing when neither runID nor workdir is set.
function RunPanel({
  runID,
  workdir,
  issueID,
}: {
  runID?: string;
  workdir?: string;
  issueID?: string;
}) {
  const cloud = useServerInfoStore((s) => s.info?.mode === "cloud");
  const [diffOpen, setDiffOpen] = useState(false);
  // Same query AwaitingInput issues (shared cache entry): a run the server
  // does not know — a dispatch whose lifecycle hook failed before the run was
  // created, or a deleted run — must not offer a console link or a diff.
  const { data: runData, error: runError } = useBoardRun(runID ?? "");
  const queryClient = useQueryClient();
  // Unmerged-commits message while the operator is asked to confirm the
  // forced discard; null when no confirmation is pending.
  const [confirmUnmerged, setConfirmUnmerged] = useState<string | null>(null);
  const [discardError, setDiscardError] = useState<string | null>(null);
  const [discarding, setDiscarding] = useState(false);
  if (!runID && !workdir) return null;
  const runLabel = runID ? runID.slice(0, 12) : "";
  if (runID && runError && is404(runError)) {
    return (
      <div className="text-xs space-y-1" data-testid="run-missing">
        <div className="flex items-center gap-1.5">
          <span className="text-fg-muted">Run:</span>
          <span className="font-mono text-fg-subtle" title={runID}>
            {runLabel}
          </span>
          <Badge variant="warning" className="ml-1">
            did not start or was deleted
          </Badge>
        </div>
        <div className="text-fg-subtle">
          No run record exists for this entry (a failed setup hook leaves none).
          See the Retry queue on the Dispatcher page for the reason.
        </div>
      </div>
    );
  }
  // With `worktree: auto` the run's directory is removed when the run is
  // finalized and only the iterion/run/<id> branch is left, so the path (and
  // a VS Code link to it) is shown only while it still exists. Until the run
  // loads there is no answer yet, so no link flashes up and dies.
  const run = runData?.run;
  const worktreeAlive = !runID || run?.worktree_available === true;
  const branch = !cloud && run && !run.worktree_available ? run.final_branch : undefined;
  const canDiscard = branch && DISCARDABLE_STATUSES.has(run?.status ?? "");

  const discard = async (force: boolean) => {
    if (!runID) return;
    setDiscarding(true);
    setDiscardError(null);
    try {
      await discardRunBranch(runID, { force });
      setConfirmUnmerged(null);
      await queryClient.invalidateQueries({ queryKey: ["board-last-run", runID] });
    } catch (e) {
      if (!force && e instanceof ApiError && e.errorCode === "branch_unmerged") {
        setConfirmUnmerged(e.detail ?? e.message);
      } else {
        setConfirmUnmerged(null);
        setDiscardError(e instanceof Error ? e.message : String(e));
      }
    } finally {
      setDiscarding(false);
    }
  };

  return (
    <div className="space-y-1.5">
      {runID && <AwaitingInput runID={runID} />}
      {runID && (
        <div className="flex items-center gap-1.5 text-xs">
          <span className="text-fg-muted">Run:</span>
          <Link
            href={`/runs/${encodeURIComponent(runID)}${issueID ? `?from=${encodeURIComponent(issueID)}` : ""}`}
            className="font-mono text-accent-text hover:underline"
            title={`Open run ${runID}`}
          >
            {runLabel}
          </Link>
          <CopyButton value={runID} variant="icon" label="Copy run id" />
          <Button
            variant="secondary"
            size="sm"
            onClick={() => setDiffOpen(true)}
            className="ml-auto"
            title="View this run's full branch diff without leaving the board"
          >
            View diff
          </Button>
        </div>
      )}
      {runID && <ChildrenDisclosure runID={runID} />}
      {runID && (
        <BranchDiffModal
          runId={runID}
          open={diffOpen}
          onClose={() => setDiffOpen(false)}
        />
      )}
      {/* The workdir is a host filesystem path. In cloud it lives inside
          the runner pod — copying it or opening it in VS Code is pure
          misdirection, so the row is local/desktop-only. */}
      {workdir && !cloud && worktreeAlive && (
        <div className="flex items-center gap-1.5 text-xs">
          <span className="text-fg-muted">Worktree:</span>
          <code
            className="flex-1 min-w-0 truncate bg-surface-2 px-1 py-0.5 rounded text-micro"
            title={workdir}
          >
            {workdir}
          </code>
          <CopyButton value={workdir} variant="icon" label="Copy worktree path" />
          <a
            href={`vscode://file/${workdir}`}
            className="text-micro px-1.5 py-0.5 rounded border border-border-default hover:bg-surface-2 text-fg-default"
            title="Open the worktree in VS Code (vscode:// URL handler)"
          >
            VS Code
          </a>
        </div>
      )}
      {runID && branch && (
        <div className="space-y-1" data-testid="run-branch-row">
          <div className="flex items-center gap-1.5 text-xs">
            <span className="text-fg-muted">Branch:</span>
            <code
              className="flex-1 min-w-0 truncate bg-surface-2 px-1 py-0.5 rounded text-micro"
              title={branch}
            >
              {branch}
            </code>
            <CopyButton value={branch} variant="icon" label="Copy branch name" />
            {canDiscard && (
              <Button
                variant="secondary"
                size="sm"
                loading={discarding}
                onClick={() => void discard(false)}
                title="Delete this run's branch from the repository"
              >
                Discard
              </Button>
            )}
          </div>
          {discardError && (
            <div className="text-micro text-danger-fg" role="alert">
              {discardError}
            </div>
          )}
        </div>
      )}
      <ConfirmDialog
        open={confirmUnmerged !== null}
        title="Discard unmerged branch?"
        message={`${confirmUnmerged ?? ""} Deleting the branch discards these commits for good.`}
        confirmLabel="Discard anyway"
        confirmVariant="danger"
        onConfirm={() => void discard(true)}
        onCancel={() => setConfirmUnmerged(null)}
      />
    </div>
  );
}

// LastRunSection renders the issue's run history inside the Ticket tab.
// When `runs` has entries it renders them as a LIST (newest-last, one
// RunPanel per row) so an operator sees every run that touched the card,
// with the paused-run answer affordance live on each. When `runs` is
// absent (records written before run history was tracked) it falls back
// to the single last-run pointer (runID/workdir).
//
// Renders nothing when there is no history and no single-run pointer;
// callers gate the mount on that condition too.
export function LastRunSection({
  runID,
  workdir,
  runs,
  issueID,
}: {
  runID?: string;
  workdir?: string;
  runs?: RunRef[];
  // The card the history belongs to; carried to the run page so its
  // "not found" state can link back.
  issueID?: string;
}) {
  const hasHistory = runs != null && runs.length > 0;
  if (!hasHistory && !runID && !workdir) return null;
  return (
    <div className="rounded border border-border-default bg-surface-1 p-2 space-y-1.5">
      <div className="text-micro uppercase tracking-wide text-fg-subtle">
        {hasHistory && runs.length > 1 ? "Run history" : "Last run"}
      </div>
      {hasHistory ? (
        <div className="space-y-2">
          {runs.map((r, i) => (
            <div
              key={r.run_id || i}
              className={
                i > 0 ? "border-t border-border-default pt-2" : undefined
              }
            >
              <RunPanel runID={r.run_id} workdir={r.workdir} issueID={issueID} />
            </div>
          ))}
        </div>
      ) : (
        <RunPanel runID={runID} workdir={workdir} issueID={issueID} />
      )}
    </div>
  );
}
