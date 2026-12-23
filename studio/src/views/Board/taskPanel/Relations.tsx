import { useEffect, useMemo, useRef, useState } from "react";

import { is404 } from "@/api/client";
import { getIssue, type NativeBoard, type NativeIssue } from "@/api/native";
import { Combobox, type ComboboxOption } from "@/components/ui/Combobox";

import { shortID } from "../labelPalette";

import { BlockHeading } from "./fields";
import { usePanel } from "./panelContext";
import { refusalText } from "./writeRefusal";

// Related issues (details-tab.md, "Связи"): "Blocked by" (editable), "Blocks"
// and "Parent" (read-only). A related issue's name and column come from the
// board's whole list whatever the filters; an id the list does not hold is
// asked for ONCE per opening of the issue (a 404 is "deleted", any other
// failure shows the id as a link without a title).

export type Related =
  | { kind: "found"; issue: NativeIssue }
  | { kind: "deleted" }
  | { kind: "unknown" }
  | { kind: "pending" };

// A blocker is written as a full id or a bare uuid; one issue, both spellings.
export function sameIssueRef(ref: string, id: string): boolean {
  if (ref === id) return true;
  const colon = id.indexOf(":");
  return colon >= 0 && ref === id.slice(colon + 1);
}

export function useRelatedIssues(
  ownerId: string,
  refs: string[],
  boardIssues: NativeIssue[],
): (ref: string) => Related {
  const [fetched, setFetched] = useState<Record<string, Related>>({});
  const attempted = useRef<{ owner: string; seen: Set<string> }>({
    owner: ownerId,
    seen: new Set(),
  });
  const key = refs.join("\u0000");

  useEffect(() => {
    if (attempted.current.owner !== ownerId) {
      attempted.current = { owner: ownerId, seen: new Set() };
      setFetched({});
    }
    for (const ref of refs) {
      if (boardIssues.some((i) => sameIssueRef(ref, i.id))) continue;
      if (attempted.current.seen.has(ref)) continue;
      attempted.current.seen.add(ref);
      const owner = ownerId;
      void getIssue(ref).then(
        (iss) => {
          if (attempted.current.owner !== owner) return;
          setFetched((cur) => ({ ...cur, [ref]: { kind: "found", issue: iss } }));
        },
        (err: unknown) => {
          if (attempted.current.owner !== owner) return;
          setFetched((cur) => ({
            ...cur,
            [ref]: is404(err) ? { kind: "deleted" } : { kind: "unknown" },
          }));
        },
      );
    }
    // refs is carried by `key`.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ownerId, key, boardIssues]);

  return (ref: string): Related => {
    const onBoard = boardIssues.find((i) => sameIssueRef(ref, i.id));
    if (onBoard) return { kind: "found", issue: onBoard };
    return fetched[ref] ?? { kind: "pending" };
  };
}

function columnLabel(board: NativeBoard, state: string): string {
  const s = board.states.find((x) => x.name === state);
  return s?.display ?? state;
}

// IssueLink opens the related issue in the panel — even one the board's
// filters hide; a modified click keeps the browser's own link behaviour.
export function IssueLink({ id, children }: { id: string; children: React.ReactNode }) {
  const { openIssue } = usePanel();
  return (
    <a
      href={`/board?issue=${encodeURIComponent(id)}`}
      className="text-accent-text underline underline-offset-2 break-words"
      onClick={(e) => {
        if (e.ctrlKey || e.metaKey || e.shiftKey || e.button !== 0) return;
        e.preventDefault();
        openIssue(id);
      }}
    >
      {children}
    </a>
  );
}

function RelatedRow({ id, related }: { id: string; related: Related }) {
  const { board } = usePanel();
  if (related.kind === "deleted") {
    return (
      <span className="min-w-0 break-words text-xs">
        <span className="font-mono text-fg-subtle">{id}</span>{" "}
        <span className="text-warning-fg">deleted</span>
      </span>
    );
  }
  if (related.kind === "found") {
    return (
      <span className="min-w-0 text-xs">
        <IssueLink id={related.issue.id}>{related.issue.title || related.issue.id}</IssueLink>{" "}
        <span className="text-fg-subtle">· {columnLabel(board, related.issue.state)}</span>
      </span>
    );
  }
  return (
    <span className="min-w-0 text-xs">
      <IssueLink id={id}>
        <span className="font-mono">{id}</span>
      </IssueLink>
    </span>
  );
}

export function BlockedByBlock({
  resolve,
}: {
  resolve: (ref: string) => Related;
}) {
  const { issue, board, boardIssues, write, setActionError, deleted } = usePanel();
  const [busy, setBusy] = useState(false);
  const refocus = useRef(false);
  const addId = `blocker-add-${issue.id}`;
  const blockers = issue.blockers ?? [];

  const candidates = useMemo<ComboboxOption<string>[]>(
    () =>
      boardIssues
        .filter((i) => i.id !== issue.id && !blockers.some((b) => sameIssueRef(b, i.id)))
        .map((i) => ({
          value: i.id,
          label: i.title || i.id,
          description: `${shortID(i.id)} · ${columnLabel(board, i.state)}`,
          searchHaystack: `${i.title} ${i.id}`,
        })),
    [boardIssues, issue.id, blockers, board],
  );

  const save = async (next: string[], after?: "refocus") => {
    if (busy || deleted) return;
    setBusy(true);
    try {
      await write({ blockers: next });
      setActionError(null);
      if (after === "refocus") refocus.current = true;
    } catch (e) {
      setActionError(refusalText(e));
    } finally {
      setBusy(false);
    }
  };

  // After a removal the focus goes to "Add blocker" — once the block is
  // enabled again (a disabled control cannot take it).
  useEffect(() => {
    if (!busy && refocus.current) {
      refocus.current = false;
      document.getElementById(addId)?.focus();
    }
  }, [busy, addId]);

  return (
    <div className="space-y-1.5">
      <BlockHeading>Blocked by</BlockHeading>
      {blockers.length === 0 ? (
        <p className="text-xs text-fg-subtle">No blockers</p>
      ) : (
        <ul className="space-y-1">
          {blockers.map((ref) => {
            const related = resolve(ref);
            const name =
              related.kind === "found" ? related.issue.title || related.issue.id : ref;
            return (
              <li key={ref} className="flex items-start justify-between gap-2">
                <RelatedRow id={ref} related={related} />
                <button
                  type="button"
                  className="shrink-0 text-xs text-fg-muted hover:text-danger-fg disabled:opacity-50"
                  aria-label={`Remove blocker ${name}`}
                  disabled={busy}
                  onClick={() =>
                    void save(
                      blockers.filter((b) => b !== ref),
                      "refocus",
                    )
                  }
                >
                  Remove
                </button>
              </li>
            );
          })}
        </ul>
      )}
      <Combobox<string>
        id={addId}
        value=""
        options={candidates}
        placeholder="Add blocker"
        size="md"
        disabled={busy}
        onChange={(v) => {
          if (v) void save([...blockers, v]);
        }}
      />
    </div>
  );
}

export function BlocksBlock() {
  const { issue, board, boardIssues } = usePanel();
  const blocked = boardIssues.filter((i) =>
    (i.blockers ?? []).some((b) => sameIssueRef(b, issue.id)),
  );
  if (blocked.length === 0) return null;
  return (
    <div className="space-y-1.5">
      <BlockHeading>Blocks</BlockHeading>
      <ul className="space-y-1">
        {blocked.map((i) => (
          <li key={i.id} className="text-xs">
            <IssueLink id={i.id}>{i.title || i.id}</IssueLink>{" "}
            <span className="text-fg-subtle">· {columnLabel(board, i.state)}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

export function ParentBlock({ resolve }: { resolve: (ref: string) => Related }) {
  const { issue } = usePanel();
  if (!issue.parent_id) return null;
  return (
    <div className="space-y-1.5">
      <BlockHeading>Parent</BlockHeading>
      <RelatedRow id={issue.parent_id} related={resolve(issue.parent_id)} />
    </div>
  );
}
