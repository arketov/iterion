// The "Status" block of the WEEEK sync screen (spec/screens.md, "Блок
// «Состояние»"): a section card with a title and "as of" caption, warning
// banners by reading, and a list of fields. Different readings stay separate
// (a degraded row is not a refused move) because the operator needs a
// different action for each. Every banner carries text and an icon — a state is
// never shown by colour alone.

import { memo, type ReactNode } from "react";

import type { WeeekBinding, WeeekPassFailure, WeeekStateDocument } from "@/api/weeek";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { absoluteWhen, passDurationText, relativeUntil, relativeWhen } from "./weeekTime";
import { CollapsibleList } from "./blockParts";
import { failureClassText, lastErrorClassText } from "./errorText";
import { FORCED_DONE_ANCHOR } from "./settingsModel";
import { hasText, t, tDynamic } from "./texts";

const COUNTERS = ["created", "moved", "forced_done", "conflicts", "refused", "errors"] as const;
const COUNTER_HINTS = new Set(["forced_done", "conflicts", "refused"]);
/** The banner lists at most this many skipped links; the rest is "and more". */
const MAX_BLOCKER_ITEMS = 20;

/** The reading as text: a known one translated, an unknown one shown as is. */
export function readingText(binding: WeeekBinding): string {
  if (binding.health === "suspended") {
    const reason = binding.suspended?.reason ?? "";
    const reasonText = hasText(`suspend.${reason}`) ? tDynamic(`suspend.${reason}`) : reason;
    return t("health.suspended", { reason: reasonText });
  }
  const key = `health.${binding.health}`;
  return hasText(key) ? tDynamic(key) : binding.health;
}

const SUSPENSION_BANNER: Record<
  string,
  "banner.suspended.token" | "banner.suspended.project" | "banner.suspended.write"
> = {
  token: "banner.suspended.token",
  project_unavailable: "banner.suspended.project",
  write_unconfirmed: "banner.suspended.write",
};

/** What one unprocessed item of a pass was; an unknown kind is shown as it is. */
function failureLine(f: WeeekPassFailure): string {
  switch (f.kind) {
    case "board":
      return t("failures.board", { board: f.board_title ?? "" });
    case "task":
      return t("failures.task", { task: f.task_id ?? "" });
    case "comments":
      return t("failures.comments", { task: f.task_id ?? "" });
    case "capability":
      return t("failures.capability", { operation: f.operation });
    case "resource":
      return t("failures.resource");
    default:
      return t("failures.unknown", { kind: f.kind, operation: f.operation });
  }
}

/** "Not processed in the last pass": every item, the first ten until "Show all". */
function Failures({ failures, muted }: { failures: WeeekPassFailure[]; muted: boolean }) {
  return (
    <div className={`space-y-1 ${muted ? "text-fg-muted" : ""}`} data-testid="weeek-failures">
      <h3 className="text-micro font-medium text-fg-default">{t("failures.heading")}</h3>
      <CollapsibleList
        label={t("failures.heading")}
        items={failures.map((f, i) => (
          <li key={`${f.kind}-${f.operation}-${i}`} className="rounded border border-border-default px-2 py-1">
            <p>{failureLine(f)}</p>
            <p className="text-micro text-fg-muted">{t("failures.reason", { reason: failureClassText(f.class) })}</p>
            {f.message && (
              <p className="break-words font-mono text-micro text-fg-muted">
                {t("failures.detail", { message: f.message })}
              </p>
            )}
          </li>
        ))}
      />
    </div>
  );
}

export interface StatusBlockProps {
  doc: WeeekStateDocument;
  /** Browser clock (ms) of the last good read, for "Status as of". */
  lastOkAt: number | null;
  canManage: boolean;
  /** The "Replace token…" button of the token suspension. */
  onReplaceToken?: () => void;
  /** The "Change project" button of the project suspension (the settings block). */
  onChangeAddress?: () => void;
  /** "Resume sync" (R8). */
  onResume?: () => void;
  /** An action of this block is running. */
  busy?: boolean;
  /** Why "Resume sync" is unavailable (unsaved edits in the settings form), if it is. */
  resumeBlockedHint?: string | null;
  /** Another request of the page runs: one request at a time, so "Resume sync" waits. */
  otherBusy?: boolean;
  /** The failure of an action of this block (rendered as a danger banner). */
  actionError?: ReactNode;
}

function StatusBlockImpl({
  doc,
  lastOkAt,
  canManage,
  onReplaceToken,
  onChangeAddress,
  onResume,
  busy,
  resumeBlockedHint,
  otherBusy,
  actionError,
}: StatusBlockProps) {
  const binding = doc.binding;
  if (!binding) return null;
  const disabled = binding.health === "disabled";
  const suspended = binding.health === "suspended";
  const asOfIso = lastOkAt === null ? null : new Date(lastOkAt).toISOString();
  const lastPass = binding.last_pass;
  const lastError = binding.last_error;
  const errorIsCurrent = binding.failure_streak > 0;
  const showButtons = canManage;

  const resumeButton = showButtons && onResume && (
    <Button
      size="sm"
      variant="secondary"
      onClick={onResume}
      loading={busy}
      disabled={busy || !!otherBusy || !!resumeBlockedHint}
      aria-describedby={resumeBlockedHint ? "weeek-resume-hint" : undefined}
    >
      {t("action.resume")}
    </Button>
  );

  // ---- banners, top to bottom: suspension, pass error, partial, degradation
  // (rows, then skips), refused, skipped links, unconfirmed write, missing
  // token ------------------------------------------------------------------
  const failures = lastPass?.failures ?? [];
  const degradedRows = binding.degraded?.rows?.length ?? 0;
  const skippedMoves = binding.degraded?.skips?.length ?? 0;
  const banners: ReactNode[] = [];

  if (suspended) {
    const reason = binding.suspended?.reason ?? "";
    const key = SUSPENSION_BANNER[reason];
    const text = key ? t(key) : readingText(binding);
    banners.push(
      <InlineBanner
        key="suspended"
        tone="danger"
        layout="inline"
        action={
          showButtons ? (
            <span className="flex flex-wrap items-center gap-2">
              {reason === "token" && onReplaceToken && (
                <Button size="sm" variant="secondary" onClick={onReplaceToken}>
                  {t("token.replace")}
                </Button>
              )}
              {reason === "project_unavailable" && onChangeAddress && (
                <Button size="sm" variant="secondary" onClick={onChangeAddress}>
                  {t("conn.change")}
                </Button>
              )}
              {resumeButton}
            </span>
          ) : undefined
        }
      >
        <p>{text}</p>
        <p className="mt-1">{t("resume.sameCause")}</p>
        {resumeBlockedHint && (
          <p id="weeek-resume-hint" className="mt-1">
            {resumeBlockedHint}
          </p>
        )}
      </InlineBanner>,
    );
  }

  if (binding.health === "pass_error" && !disabled) {
    const cls = lastError ? lastErrorClassText(lastError.class) : null;
    banners.push(
      <InlineBanner key="pass_error" tone="warning" layout="inline">
        <p>{cls ? cls.text : readingText(binding)}</p>
        {binding.retry_not_before && (
          <p className="mt-1">
            {t("status.nextAttempt", { when: relativeUntil(binding.retry_not_before) })}
            {" · "}
            <time dateTime={binding.retry_not_before}>{absoluteWhen(binding.retry_not_before)}</time>
            {binding.failure_streak > 0 && ` · ${t("status.streak", { n: binding.failure_streak })}`}
          </p>
        )}
        <p className="mt-1">{t("status.retrying")}</p>
        {lastError?.message && (
          <code className="mt-1 block break-words text-micro">{lastError.message}</code>
        )}
      </InlineBanner>,
    );
  }

  if (binding.health === "partial") {
    banners.push(
      <InlineBanner key="partial" tone="warning" layout="inline">
        <p>{t("banner.partial", { n: failures.length })}</p>
        <p className="mt-1">{t("status.retrying")}</p>
      </InlineBanner>,
    );
  }

  if (!disabled && degradedRows > 0) {
    banners.push(
      <InlineBanner key="degraded-rows" tone="warning" layout="inline">
        {t("banner.degradedRows", { n: degradedRows })}
      </InlineBanner>,
    );
  }
  if (!disabled && skippedMoves > 0) {
    banners.push(
      <InlineBanner key="skips" tone="warning" layout="inline">
        {t("banner.skips", { n: skippedMoves })}
      </InlineBanner>,
    );
  }

  if ((binding.cards_with_conflict ?? 0) > 0) {
    banners.push(
      <InlineBanner key="refused" tone="warning" layout="inline">
        {t("banner.refused", { n: binding.cards_with_conflict ?? 0 })}
      </InlineBanner>,
    );
  }

  const skips = lastPass?.blocker_skips;
  if (skips && !disabled) {
    const items = (skips.items ?? []).slice(0, MAX_BLOCKER_ITEMS);
    const more = skips.total - items.length;
    banners.push(
      <InlineBanner key="blocker-skips" tone="info" layout="inline">
        <details>
          <summary className="cursor-pointer">{t("banner.blockerSkips", { n: skips.total })}</summary>
          <ul className="mt-1 list-disc pl-4">
            {items.map((s) => (
              <li key={`${s.task_id}-${s.parent_task_id}`}>
                {t("banner.blockerSkips.item", { task: s.task_id, parent: s.parent_task_id })}
              </li>
            ))}
            {more > 0 && <li>{t("banner.blockerSkips.more", { n: more })}</li>}
          </ul>
        </details>
      </InlineBanner>,
    );
  }

  if (binding.unconfirmed && !suspended) {
    banners.push(
      <InlineBanner key="unconfirmed" tone="warning" layout="inline">
        {t("status.unconfirmed", { n: binding.unconfirmed.streak })}
      </InlineBanner>,
    );
  }

  if (doc.token_set === false && !disabled) {
    banners.push(
      <InlineBanner key="token-missing" tone="warning" layout="inline">
        {t("token.missingWithBinding")}
      </InlineBanner>,
    );
  }

  // ---- fields ---------------------------------------------------------------
  const historyClass = disabled ? "text-fg-muted" : "";
  const lastPassFields = (
    <div className={`space-y-3 ${historyClass}`}>
      {disabled && (lastPass || lastError || binding.degraded) && (
        <p className="text-micro text-fg-muted">{t("status.history")}</p>
      )}
      <div>
        {lastPass ? (
          <p>
            {t("status.lastPass", {
              when: relativeWhen(lastPass.finished_at),
              duration: passDurationText(lastPass.started_at, lastPass.finished_at),
            })}
            {" · "}
            <time dateTime={lastPass.finished_at} className="text-fg-muted">
              {absoluteWhen(lastPass.finished_at)}
            </time>
          </p>
        ) : (
          <p>{t("status.neverPassed")}</p>
        )}
      </div>
      {lastPass && (
        <dl className="grid grid-cols-2 gap-x-4 gap-y-1 sm:grid-cols-3">
          {COUNTERS.map((c) => (
            <div key={c} className="min-w-0">
              <dt className="text-micro text-fg-muted">{tDynamic(`counter.${c}`)}</dt>
              <dd className="font-medium">{lastPass.counters[c]}</dd>
              {COUNTER_HINTS.has(c) && (
                <dd className="text-micro text-fg-muted">{tDynamic(`counter.${c}.hint`)}</dd>
              )}
              {c === "forced_done" && (
                <dd className="text-micro">
                  {/* A link to the text of the rule in the map block: the address does not change. */}
                  <a
                    href={`#${FORCED_DONE_ANCHOR}`}
                    className="underline hover:text-fg-default"
                    onClick={(e) => {
                      e.preventDefault();
                      const target = document.getElementById(FORCED_DONE_ANCHOR);
                      target?.focus();
                      target?.scrollIntoView?.({ block: "nearest" });
                    }}
                  >
                    {t("action.details")}
                  </a>
                </dd>
              )}
            </div>
          ))}
        </dl>
      )}
      {lastError && (
        <div className={errorIsCurrent || disabled ? "" : "text-fg-muted"}>
          <p>{lastErrorClassText(lastError.class).text}</p>
          <p className="text-micro text-fg-muted">
            <code className="break-words">{lastError.message}</code>{" "}
            <time dateTime={lastError.at}>{absoluteWhen(lastError.at)}</time>
          </p>
        </div>
      )}
      {lastPass?.comment_cursor != null && <p>{t("status.cursor", { task: lastPass.comment_cursor })}</p>}
      {disabled && degradedRows > 0 && <p>{t("banner.degradedRows", { n: degradedRows })}</p>}
      {disabled && skippedMoves > 0 && <p>{t("banner.skips", { n: skippedMoves })}</p>}
    </div>
  );

  return (
    <Card role="region" aria-labelledby="weeek-status-heading" className="space-y-3 text-label">
      <header className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 id="weeek-status-heading" className="text-sm font-semibold text-fg-default">
          {t("status.heading")}
        </h2>
        {asOfIso && (
          <time dateTime={asOfIso} className="text-micro text-fg-muted">
            {t("status.asOf", { when: absoluteWhen(asOfIso) })}
          </time>
        )}
      </header>

      {banners.length > 0 && <div className="space-y-2">{banners}</div>}
      {actionError}
      {failures.length > 0 && <Failures failures={failures} muted={disabled} />}

      <div className="space-y-3">
        <p className="font-medium" data-testid="weeek-reading">
          {readingText(binding)}
          {suspended && binding.suspended?.since && (
            <span className="ml-2 font-normal text-fg-muted">
              {t("status.suspendedSince", { when: relativeWhen(binding.suspended.since) })}{" · "}
              <time dateTime={binding.suspended.since}>{absoluteWhen(binding.suspended.since)}</time>
            </span>
          )}
        </p>
        {lastPassFields}
        {!disabled && binding.retry_not_before && binding.health !== "pass_error" && (
          <p>{t("status.nextAttempt", { when: relativeUntil(binding.retry_not_before) })}</p>
        )}
        {!disabled && binding.failure_streak > 0 && binding.health !== "pass_error" && (
          <p>{t("status.streak", { n: binding.failure_streak })}</p>
        )}
        <p>
          <span className="text-fg-muted">{t("status.refusedCards")}: </span>
          {binding.cards_with_conflict === null ? t("status.unknown") : binding.cards_with_conflict}
        </p>
      </div>
    </Card>
  );
}

export const StatusBlock = memo(StatusBlockImpl);
