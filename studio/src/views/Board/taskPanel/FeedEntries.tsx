import type { ReactNode } from "react";

import { formatDateTime } from "@/lib/format";

import type { FeedEntry } from "./activityFeed";
import { CommentEntry } from "./CommentEntry";
import { FeedTime } from "./FeedTime";
import { usePanel } from "./panelContext";
import { IssueLink, type Related } from "./Relations";
import { RunEntry } from "./RunEntry";
import { gaveUpSentence } from "./RunState";

// The feed's entries, one renderer per kind (activity-tab.md, "Записи по
// видам"). The column in an entry is the board column's label (`display`), or
// the raw value when the board has no such column; an issue named in an entry
// is resolved by the Details tab's rule (the board's list, else one request per
// opening of the issue and id; "deleted" without a link).

function useColumnLabel(): (name: string) => string {
  const { board } = usePanel();
  return (name) => board.states.find((s) => s.name === name)?.display ?? name;
}

function Col({ name }: { name: string }) {
  const label = useColumnLabel();
  return <strong className="font-semibold">{label(name)}</strong>;
}

// FeedIssueLink: a related issue named in an entry. Found: its name as a link
// that opens it in the panel; deleted: the id with "deleted" and no link;
// anything else (not asked yet, the request failed): the id as a link.
function FeedIssueLink({ id }: { id: string }) {
  const { resolveRelated } = usePanel();
  const related: Related = resolveRelated(id);
  if (related.kind === "deleted") {
    return (
      <span className="break-words">
        <span className="font-mono text-fg-subtle">{id}</span>{" "}
        <span className="text-warning-fg">deleted</span>
      </span>
    );
  }
  if (related.kind === "found") {
    return <IssueLink id={related.issue.id}>{related.issue.title || related.issue.id}</IssueLink>;
  }
  return (
    <IssueLink id={id}>
      <span className="font-mono">{id}</span>
    </IssueLink>
  );
}

type Tone = "none" | "info" | "ok" | "warn" | "bad" | "accent";

const DOT: Record<Tone, string> = {
  none: "border-border-strong",
  info: "border-info",
  ok: "border-success",
  warn: "border-warning",
  bad: "border-danger",
  accent: "border-accent",
};

function Row({
  tone,
  time,
  line,
  children,
  entryKey,
}: {
  tone: Tone;
  time: string | null;
  line?: ReactNode;
  children?: ReactNode;
  entryKey: string;
}) {
  return (
    <li className="relative flex gap-2" data-feed-entry={entryKey}>
      <span
        aria-hidden="true"
        className={`relative z-[1] mt-0.5 h-[15px] w-[15px] flex-none rounded-full border-2 bg-surface-1 ${DOT[tone]}`}
      />
      <div className="min-w-0 flex-1 text-xs text-fg-default">
        {line !== undefined && (
          <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
            <span className="min-w-0 break-words">{line}</span>
            <FeedTime iso={time} />
          </div>
        )}
        {children}
      </div>
    </li>
  );
}

function Sub({ children }: { children: ReactNode }) {
  return <div className="mt-0.5 break-words text-micro text-fg-muted">{children}</div>;
}

export function FeedEntryView({ entry }: { entry: FeedEntry }) {
  const label = useColumnLabel();
  switch (entry.kind) {
    case "created":
      return (
        <Row
          tone="accent"
          entryKey={entry.key}
          time={entry.time}
          line={
            entry.state ? (
              <>
                Issue created in <Col name={entry.state} />
              </>
            ) : (
              "Issue created"
            )
          }
        />
      );
    case "moved":
      return (
        <Row
          tone="none"
          entryKey={entry.key}
          time={entry.time}
          line={
            <>
              {entry.reopened ? "Reopened — moved from " : "Moved from "}
              <Col name={entry.from} /> to <Col name={entry.to} />
            </>
          }
        >
          {entry.reason && <Sub>Reason: {entry.reason}</Sub>}
        </Row>
      );
    case "run":
      return (
        <Row tone="info" entryKey={entry.key} time={entry.time}>
          <RunEntry runId={entry.runId} workdir={entry.workdir} time={entry.time} />
        </Row>
      );
    case "comment":
      return (
        <Row tone="none" entryKey={entry.key} time={entry.time}>
          <CommentEntry comment={entry.comment} time={entry.time} />
        </Row>
      );
    case "gave_up":
      return (
        <Row tone="bad" entryKey={entry.key} time={entry.time} line={gaveUpSentence(entry.attempts)}>
          {entry.reason && <Sub>Reason: {entry.reason}</Sub>}
          {entry.state && <Sub>Column: {label(entry.state)}</Sub>}
          {entry.runId && (
            <Sub>
              Run <code className="font-mono">{entry.runId.slice(0, 12)}</code>
            </Sub>
          )}
        </Row>
      );
    case "launch_hook":
      return (
        <Row
          tone="bad"
          entryKey={entry.key}
          time={entry.time}
          line={
            entry.hook
              ? `Did not start: the ${entry.hook} hook failed.`
              : "Did not start: a lifecycle hook failed."
          }
        />
      );
    case "launch_refused":
      return (
        <Row
          tone="bad"
          entryKey={entry.key}
          time={entry.time}
          line="Did not start: the launch was refused."
        >
          {entry.attempts > 0 && <Sub>Attempts: {entry.attempts}</Sub>}
          {entry.reason && <Sub>Reason: {entry.reason}</Sub>}
          {entry.notBefore && (
            <Sub>
              Next attempt not before <FeedTimeInline iso={entry.notBefore} />
            </Sub>
          )}
        </Row>
      );
    case "blockers":
      return (
        <Row
          tone="none"
          entryKey={entry.key}
          time={entry.time}
          line={
            entry.blockers.length === 0 ? (
              "Blockers removed"
            ) : (
              <>
                Blocked by{" "}
                {entry.blockers.map((b, i) => (
                  <span key={`${b}-${i}`}>
                    {i > 0 && ", "}
                    <FeedIssueLink id={b} />
                  </span>
                ))}
              </>
            )
          }
        />
      );
    case "unblocked":
      return (
        <Row
          tone="ok"
          entryKey={entry.key}
          time={entry.time}
          line={
            <>
              Unblocked automatically: moved from <Col name={entry.from} /> to{" "}
              <Col name={entry.to} /> because{" "}
              {entry.closedBlocker ? <FeedIssueLink id={entry.closedBlocker} /> : "a blocker"} was
              closed.
            </>
          }
        />
      );
  }
}

// A time inside a sentence ("Next attempt not before …"): the same `time`
// element, without the right-aligned layout of an entry's own time.
function FeedTimeInline({ iso }: { iso: string }) {
  return (
    <time dateTime={iso} title={iso}>
      {formatDateTime(iso)}
    </time>
  );
}
