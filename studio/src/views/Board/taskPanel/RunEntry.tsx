import { useEffect, useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "wouter";

import { ApiError, is404 } from "@/api/client";
import { discardRunBranch } from "@/api/runs";
import BranchDiffModal from "@/components/Runs/BranchDiffModal";
import { clearAnswerDraft } from "@/components/Runs/conversation/answerDrafts";
import HumanPromptForm from "@/components/Runs/conversation/HumanPromptForm";
import { childLabel } from "@/components/Runs/runHeader/RunChildrenPanel";
import { STATUS_VARIANT, labelForStatus } from "@/components/Runs/runStatusMeta";
import ConfirmDialog from "@/components/shared/ConfirmDialog";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { ClampText } from "@/components/ui/ClampText";
import { CopyButton } from "@/components/ui/CopyButton";
import { useRunChildren } from "@/hooks/useRunChildren";
import { rehydratePendingHumanInput } from "@/store/run/reducer";
import { useServerInfoStore } from "@/store/serverInfo";

import { useBoardRun } from "../issueModal/useBoardRun";

import { FeedTime } from "./FeedTime";
import { useFeedFlag } from "./feedState";
import { usePanel } from "./panelContext";

// The run entry of the feed (activity-tab.md, "Запись запуска"): what the
// window before the feature showed for a run — short id as a link to the run
// console, status, copy, "View diff", the answer form of a run waiting for a
// human, "Children" (asked for only when opened) and the worktree — plus the
// run's time. Its status comes from the panel's ONE run-status mechanism
// (useBoardRun): one request per run feeds every reader.

// ChildrenDisclosure lets a run entry expand to its shard/fork subtree. Lazy:
// the request is gated on `open`, so a collapsed feed makes ZERO children
// requests (no N+1 across the issue's runs). The opened state is kept while the
// issue is open.
function ChildrenDisclosure({ runId }: { runId: string }) {
  const [open, setOpen] = useFeedFlag(`children:${runId}`);
  const { data: children } = useRunChildren(runId, open);
  return (
    <div className="text-xs">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="text-fg-muted hover:text-fg-default"
        title="Show this run's shard/fork children"
      >
        {open ? "▾" : "▸"} Children
        {open && children.length > 0 ? ` (${children.length})` : ""}
      </button>
      {open && children.length === 0 && <span className="ml-1 text-fg-subtle">— none</span>}
      {open && children.length > 0 && (
        <ul className="mt-1 space-y-1 pl-3">
          {children.map((c) => (
            <li key={c.id} className="flex items-center gap-1.5">
              <Link
                href={`/runs/${encodeURIComponent(c.id)}`}
                className="font-mono text-accent-text underline underline-offset-2"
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

// AwaitingInput: the answer form of a run paused on a human node — the SAME
// schema-driven form the run console renders. `sourceOverride={null}` sends no
// source (the operator is not editing this run's workflow). What the operator
// typed is kept by run id in the page's memory (`rememberAnswers`) and is not
// reset by a poll: the questions map is rebuilt only when its CONTENT changes,
// so a poll that returns the same pause hands the form the same object.
function AwaitingInput({ runId }: { runId: string }) {
  const { refreshNow, pollingStopped } = usePanel();
  const { data, refetch } = useBoardRun(runId, { stopped: pollingStopped });
  const pending = data?.run ? rehydratePendingHumanInput(data) : null;
  const questionsKey = JSON.stringify(pending?.questions ?? {});
  const questions = useMemo<Record<string, unknown>>(
    () => JSON.parse(questionsKey) as Record<string, unknown>,
    [questionsKey],
  );
  if (!pending || !pending.node_id) return null;
  return (
    <div
      className="space-y-2 rounded border border-warning/40 bg-warning-soft p-2"
      data-run-answer={runId}
    >
      <div className="text-micro uppercase tracking-wide text-warning-fg">⏸ Awaiting input</div>
      <HumanPromptForm
        runId={runId}
        nodeId={pending.node_id}
        questions={questions}
        sourceOverride={null}
        rememberAnswers
        // After the answer the run record, the issue and its events are read at once.
        onResumed={() => {
          void refetch();
          refreshNow();
        }}
      />
    </div>
  );
}

// Final statuses — the server refuses a branch discard on anything else
// (failed_resumable included: the run can still be resumed).
const DISCARDABLE_STATUSES = new Set(["finished", "failed", "cancelled"]);

export function RunEntry({
  runId,
  workdir,
  time,
}: {
  runId: string;
  workdir: string;
  time: string | null;
}) {
  const { issue, pollingStopped } = usePanel();
  const cloud = useServerInfoStore((s) => s.info?.mode === "cloud");
  const [diffOpen, setDiffOpen] = useState(false);
  const { data: runData, error: runError } = useBoardRun(runId, { stopped: pollingStopped });
  const queryClient = useQueryClient();
  // Unmerged-commits message while the operator is asked to confirm the forced
  // discard; null when no confirmation is pending.
  const [confirmUnmerged, setConfirmUnmerged] = useState<string | null>(null);
  const [discardError, setDiscardError] = useState<string | null>(null);
  const [discarding, setDiscarding] = useState(false);

  const run = runData?.run;
  const status = run?.status;
  // A run that left "waiting for an answer" (answered elsewhere, continued,
  // cancelled) gives up what was typed into its form.
  useEffect(() => {
    if (status && status !== "paused_waiting_human") clearAnswerDraft(runId);
  }, [status, runId]);

  const label = runId.slice(0, 12);

  if (runError && is404(runError)) {
    return (
      <div className="space-y-1 text-xs" data-testid="run-missing">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-fg-muted">Run:</span>
          <span className="font-mono text-fg-subtle" title={runId}>
            {label}
          </span>
          <Badge variant="warning" className="ml-1">
            did not start or was deleted
          </Badge>
          <FeedTime iso={time} />
        </div>
        <div className="text-fg-subtle">
          No run record exists for this entry (a failed setup hook leaves none). See the Retry
          queue on the Dispatcher page for the reason.
        </div>
      </div>
    );
  }

  // With `worktree: auto` the run's directory is removed when the run is
  // finalized and only the iterion/run/<id> branch is left, so the path (and a
  // VS Code link to it) is shown only while it still exists. Until the run
  // loads there is no answer yet, so no link flashes up and dies.
  const worktreeAlive = run?.worktree_available === true;
  const branch = !cloud && run && !run.worktree_available ? run.final_branch : undefined;
  const canDiscard = branch && DISCARDABLE_STATUSES.has(status ?? "");

  const discard = async (force: boolean) => {
    setDiscarding(true);
    setDiscardError(null);
    try {
      await discardRunBranch(runId, { force });
      setConfirmUnmerged(null);
      await queryClient.invalidateQueries({ queryKey: ["board-last-run", runId] });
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

  const from = issue.id ? `?from=${encodeURIComponent(issue.id)}` : "";
  return (
    <div className="space-y-1.5" data-run-entry={runId}>
      <AwaitingInput runId={runId} />
      <div className="flex flex-wrap items-center gap-1.5 text-xs">
        <span className="text-fg-muted">Run:</span>
        <Link
          href={`/runs/${encodeURIComponent(runId)}${from}`}
          className="font-mono text-accent-text underline underline-offset-2"
          title={`Open run ${runId}`}
        >
          {label}
        </Link>
        <CopyButton value={runId} variant="icon" label="Copy run id" />
        {status && (
          <Badge variant={STATUS_VARIANT[status] ?? "neutral"}>{labelForStatus(status)}</Badge>
        )}
        <Button
          variant="secondary"
          size="sm"
          onClick={() => setDiffOpen(true)}
          title="View this run's full branch diff without leaving the board"
        >
          View diff
        </Button>
        <FeedTime iso={time} />
      </div>
      <ChildrenDisclosure runId={runId} />
      <BranchDiffModal runId={runId} open={diffOpen} onClose={() => setDiffOpen(false)} />
      {/* The workdir is a host filesystem path. In cloud it lives inside the
          runner pod — copying it or opening it in VS Code is misdirection, so
          the row is local only. */}
      {workdir && !cloud && worktreeAlive && (
        <div className="flex items-center gap-1.5 text-xs">
          <span className="text-fg-muted">Worktree:</span>
          <code
            className="min-w-0 flex-1 rounded bg-surface-2 px-1 py-0.5 text-micro"
            title={workdir}
          >
            <ClampText text={workdir} />
          </code>
          <CopyButton value={workdir} variant="icon" label="Copy worktree path" />
          <a
            href={`vscode://file/${workdir}`}
            className="rounded border border-border-default px-1.5 py-0.5 text-micro text-fg-default hover:bg-surface-2"
            title="Open the worktree in VS Code (vscode:// URL handler)"
          >
            VS Code
          </a>
        </div>
      )}
      {branch && (
        <div className="space-y-1" data-testid="run-branch-row">
          <div className="flex items-center gap-1.5 text-xs">
            <span className="text-fg-muted">Branch:</span>
            <code
              className="min-w-0 flex-1 rounded bg-surface-2 px-1 py-0.5 text-micro"
              title={branch}
            >
              <ClampText text={branch} />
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
