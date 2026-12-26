import type { IssueComment, NativeIssue, NativeIssueEvent } from "@/api/native";

// The Activity feed (activity-tab.md, "Сборка ленты"): a closed list of nine
// entry kinds built from three sources — the event journal, the issue's
// `runs` (or its `last_run_id` pointer, plus a current run neither names) and
// its `comments`. Pure: the same
// inputs always give the same entries, so an entry's identity (`key`) is
// stable between polls.

export type FeedEntry =
  | { kind: "created"; key: string; time: string | null; state: string }
  | {
      kind: "moved";
      key: string;
      time: string | null;
      from: string;
      to: string;
      reason: string;
      reopened: boolean;
    }
  | { kind: "run"; key: string; time: string | null; runId: string; workdir: string }
  | { kind: "comment"; key: string; time: string | null; comment: IssueComment }
  | {
      kind: "gave_up";
      key: string;
      time: string | null;
      runId: string;
      state: string;
      attempts: number;
      reason: string;
    }
  | { kind: "launch_hook"; key: string; time: string | null; hook: string }
  | {
      kind: "launch_refused";
      key: string;
      time: string | null;
      attempts: number;
      reason: string;
      notBefore: string | null;
    }
  | { kind: "blockers"; key: string; time: string | null; blockers: string[] }
  | {
      kind: "unblocked";
      key: string;
      time: string | null;
      from: string;
      to: string;
      closedBlocker: string;
    };

type Payload = Record<string, unknown>;

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function num(v: unknown): number {
  return typeof v === "number" && Number.isFinite(v) ? v : 0;
}

// The zero time (year 1) is how the server writes a time that was never set.
function isZeroTime(iso: string): boolean {
  return iso.startsWith("0001-");
}

// A time the browser can read, as a string; otherwise null. Future and past
// values are never corrected or dropped (clocks of different processes
// disagree).
export function readableTime(iso: unknown): string | null {
  if (typeof iso !== "string" || iso === "") return null;
  return Number.isNaN(Date.parse(iso)) ? null : iso;
}

function eventTime(ev: NativeIssueEvent): string | null {
  return readableTime(ev.timestamp);
}

// "not_before": a zero or missing time means "no next attempt time".
export function usableTime(iso: unknown): string | null {
  const t = readableTime(iso);
  return t && !isZeroTime(t) ? t : null;
}

function payloadOf(ev: NativeIssueEvent): Payload {
  const p = ev.payload;
  return p !== null && typeof p === "object" && !Array.isArray(p) ? p : {};
}

// absorbedUnblockMoves picks the column changes the feed folds into an
// automatic-unblock record. Among the events of kinds "column change" and
// "unblocked" (in response order; other kinds in between do not matter) a
// change with reason `unblocked` is absorbed by an `issue_unblocked` that
// is its NEIGHBOUR in that sequence with the same from and to — in either
// order (local: unblocked, change; cloud: change, unblocked). Left to right,
// every event takes part in at most one pair.
function absorbedUnblockMoves(events: NativeIssueEvent[]): Set<number> {
  const seq: number[] = [];
  events.forEach((ev, i) => {
    if (ev.type === "issue_state_changed" || ev.type === "issue_unblocked") seq.push(i);
  });
  const isUnblockMove = (i: number) =>
    events[i]?.type === "issue_state_changed" && str(payloadOf(events[i]!).reason) === "unblocked";
  const isUnblocked = (i: number) => events[i]?.type === "issue_unblocked";
  const same = (a: number, b: number) => {
    const pa = payloadOf(events[a]!);
    const pb = payloadOf(events[b]!);
    return str(pa.from) === str(pb.from) && str(pa.to) === str(pb.to);
  };
  const absorbed = new Set<number>();
  const used = new Set<number>();
  for (let k = 0; k < seq.length - 1; k++) {
    const a = seq[k]!;
    const b = seq[k + 1]!;
    if (used.has(a) || used.has(b)) continue;
    if (isUnblocked(a) && isUnblockMove(b) && same(a, b)) {
      absorbed.add(b);
      used.add(a);
      used.add(b);
    } else if (isUnblockMove(a) && isUnblocked(b) && same(a, b)) {
      absorbed.add(a);
      used.add(a);
      used.add(b);
    }
  }
  return absorbed;
}

// entryOfEvent maps one journal record to a feed entry, or null for every
// record outside the closed list (and for any kind this studio does not know).
function entryOfEvent(ev: NativeIssueEvent, index: number): FeedEntry | null {
  const key = `event:${index}`;
  const time = eventTime(ev);
  const p = payloadOf(ev);
  switch (ev.type) {
    case "issue_state_changed":
      return {
        kind: "moved",
        key,
        time,
        from: str(p.from),
        to: str(p.to),
        reason: str(p.reason),
        reopened: p.reopened === true,
      };
    case "issue_gave_up":
      if (p.gave_up !== true) return null;
      return {
        kind: "gave_up",
        key,
        time,
        runId: str(p.run_id),
        state: str(p.state),
        attempts: num(p.attempts),
        reason: str(p.reason),
      };
    case "issue_updated":
      // Only an update that carries the name of the failed hook is a "did not
      // start"; every other update is a field edit, which the feed omits.
      if (p.launch_failure === undefined || p.launch_failure === null) return null;
      return { kind: "launch_hook", key, time, hook: str(p.launch_failure) };
    case "issue_launch_refused":
      if (p.refused !== true) return null;
      return {
        kind: "launch_refused",
        key,
        time,
        attempts: num(p.attempts),
        reason: str(p.reason),
        notBefore: usableTime(p.not_before),
      };
    case "issue_blockers_updated":
      return {
        kind: "blockers",
        key,
        time,
        blockers: Array.isArray(p.blockers)
          ? p.blockers.filter((b): b is string => typeof b === "string")
          : [],
      };
    case "issue_unblocked":
      return {
        kind: "unblocked",
        key,
        time,
        from: str(p.from),
        to: str(p.to),
        closedBlocker: str(p.closed_blocker),
      };
    default:
      return null;
  }
}

// Which list wins when two heads carry the same time: an event, then a run
// entry, then a comment.
const RANK = { event: 0, run: 1, comment: 2 } as const;
type Source = keyof typeof RANK;

// mergeLists merges three ordered lists by time. The order INSIDE a list is
// never broken, even when its times do not ascend; an entry whose time cannot
// be read leaves as soon as it heads its list.
function mergeLists(lists: Record<Source, FeedEntry[]>): FeedEntry[] {
  const heads: Record<Source, number> = { event: 0, run: 0, comment: 0 };
  const sources = Object.keys(RANK) as Source[];
  const out: FeedEntry[] = [];
  for (;;) {
    const live = sources.filter((s) => heads[s] < lists[s].length);
    if (live.length === 0) return out;
    let pick: Source | null = null;
    // Unreadable time: out at once, in the tie-break order.
    for (const s of live) {
      if (lists[s][heads[s]]!.time === null) {
        pick = s;
        break;
      }
    }
    if (pick === null) {
      let best = Infinity;
      for (const s of live) {
        const t = Date.parse(lists[s][heads[s]]!.time!);
        if (t < best) {
          best = t;
          pick = s;
        }
      }
    }
    out.push(lists[pick!][heads[pick!]++]!);
  }
}

export interface BuildFeedInput {
  issue: NativeIssue;
  /** The journal in response order; null when it has not loaded yet. */
  events: NativeIssueEvent[] | null;
  /** The panel's current run; "" or absent for none. */
  currentRunId?: string;
}

// buildFeed returns the feed top to bottom: "Created" first always, then the
// merge of events, runs and comments by time, then the runs that have no time
// and so stand after every timed entry: the one known only by the
// `last_run_id` pointer, then a current run that no entry above names.
export function buildFeed({ issue, events, currentRunId }: BuildFeedInput): FeedEntry[] {
  const journal = events ?? [];

  // "Created": the first issue_created event, else the issue's created_at.
  const createdIdx = journal.findIndex((e) => e.type === "issue_created");
  const createdEvent = createdIdx >= 0 ? journal[createdIdx]! : null;
  const createdRaw = createdEvent ? eventTime(createdEvent) : issue.created_at;
  const createdTime = createdRaw && readableTime(createdRaw) && !isZeroTime(createdRaw) ? createdRaw : null;
  const created: FeedEntry = {
    kind: "created",
    key: "created",
    time: createdTime,
    state: createdEvent ? str(payloadOf(createdEvent).state) : "",
  };

  const absorbed = absorbedUnblockMoves(journal);
  const eventEntries: FeedEntry[] = [];
  journal.forEach((ev, i) => {
    if (absorbed.has(i)) return;
    const entry = entryOfEvent(ev, i);
    if (entry) eventEntries.push(entry);
  });

  const runs = issue.runs ?? [];
  const runEntries: FeedEntry[] = runs.map((r) => ({
    kind: "run",
    key: `run:${r.run_id}`,
    time: readableTime(r.at),
    runId: r.run_id,
    workdir: r.workdir ?? "",
  }));

  const commentEntries: FeedEntry[] = (issue.comments ?? []).map((c, i) => ({
    kind: "comment",
    key: `comment:${c.id || `#${i}`}`,
    time: readableTime(c.created_at),
    comment: c,
  }));

  const merged = mergeLists({ event: eventEntries, run: runEntries, comment: commentEntries });

  // Without `runs` the pointer stands in; with them it is not added again.
  const tail: FeedEntry[] =
    runs.length === 0 && issue.last_run_id
      ? [
          {
            kind: "run",
            key: `run:${issue.last_run_id}`,
            time: null,
            runId: issue.last_run_id,
            workdir: issue.last_workdir ?? "",
          },
        ]
      : [];

  // A task's run that `runs` does not record still has its entry, where
  // "Answer" finds its form. No history entry, so no worktree of its own.
  if (currentRunId && ![...runEntries, ...tail].some((e) => e.key === `run:${currentRunId}`)) {
    tail.push({
      kind: "run",
      key: `run:${currentRunId}`,
      time: null,
      runId: currentRunId,
      workdir: "",
    });
  }

  return [created, ...merged, ...tail];
}

// The ids of the issues a feed names (its blockers entries, the closed blocker
// of an unblock record): what the tab asks the shared resolver about.
export function relatedRefsOf(entries: FeedEntry[]): string[] {
  const refs = new Set<string>();
  for (const e of entries) {
    if (e.kind === "blockers") for (const b of e.blockers) refs.add(b);
    if (e.kind === "unblocked" && e.closedBlocker) refs.add(e.closedBlocker);
  }
  return [...refs];
}
