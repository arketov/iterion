# 🔍 What a review gate shows

A human gate approves work. The question it has to answer for the operator is
*which* work — and the answer that holds up is **everything the run changed
since the previous gate**.

## Why the range, and not a declared list

The obvious design is to let the gate name the nodes it covers
(`review_nodes: [implement, write_docs]`). It does not survive contact with the
graph:

- A per-node range needs per-node boundary refs, and only nodes that go through
  the main executor path record them. Subbots, fan-out branches, `compute`,
  routers and `emit`/`wait` record none — and a pipeline delegates its
  implementation to subbots.
- A declared list is a thing an author maintains. Forget to add a node and the
  review silently misses its work. For a panel whose output is an *approval*,
  a silent omission is a defect, not an approximation.

A gate-to-gate range is a **workspace before/after**. Nothing a run did can fall
outside it — not a subbot's writes, not a parallel branch's, not a `Bash`
command's. Attribution to individual nodes becomes presentation on top of a
complete set, and whatever cannot be attributed is shown under *Other changes*
rather than dropped.

## How the range is anchored

Every human pause takes a **real capture** of the workspace rather than
aliasing the last node boundary: the node before a gate may have been specially
dispatched, in which case the remembered anchor was deliberately invalidated
and aliasing would miss that node's work. An in-place run with
[workspace tracking off](#runs-with-workspace-tracking-off) takes no capture and
numbers no gate.

```
gate/0 ─── implement ─── (subbot) ─── write_docs ─── gate/1
   ▲                                                    ▲
   base of the range                       what the reviewer approves
```

Two backends, same contract:

| Run mode | Gate anchor | Diff |
|---|---|---|
| `worktree: auto` | git ref `refs/iterion/runs/<id>/gate/<seq>` | `git diff` between refs |
| in place (`worktree: none`, or git cannot give a worktree) | workspacetrack label `gate:<seq>` | path→hash compare of snapshots |

Gate 0's base is the run's start state: `BaseCommit` on a worktree run, the
root of the snapshot chain on an in-place run. Grouping uses the per-node
`pre:`/`post:` boundaries where they exist, with the latest boundary winning
when two nodes touched the same file — the reviewer cares who left it in the
state under review.

A worktree node that leaves the tree clean (a bot committing in stride) writes
no snapshot commit, so its `post` ref is anchored at `HEAD` instead. Without
that fallback `pre..post` would not resolve for exactly those nodes.

In-place runs honour **`.iterionignore`** (falling back to `.gitignore`), so a
media pipeline can version `runs/**/exports/*.mp4` without forcing those paths
into git. See [workspace-versioning.md](workspace-versioning.md).

## API

```
GET /api/runs/{id}/review/scope[?gate=N]   → range + groups + total_files
GET /api/runs/{id}/review/diff?path=…[&gate=N]  → one file's before/after
```

Refs / snapshot ids are resolved server-side from the gate number, never taken
from the caller.

`available: false` always carries a `reason` in the operator's terms. A panel
that shows nothing without saying why is worse than no panel.

When a run is `paused_waiting_human` but predates `gate:<seq>` labels, the
panel falls back to "everything since the first workspace capture" so a
mid-flight upgrade does not strand the operator with an empty range.

## Runs with workspace tracking off

An in-place run records no snapshot while its mode is off —
`workspace_tracking: off` in the workflow, or `ITERION_WORKSPACE_TRACK=off`
([turning it off](workspace-versioning.md#turning-it-off)). The panel never
presents a range that misses such a stretch as the change under review. For an
in-place run whose folder is on this host, on a server with a tracker, it
answers `available: false`, with the `reason`, when:

- the event log cannot be read, so the stretches are unknown;
- the run had a stretch without captures and recorded no snapshot at all;
- no `gate` is requested (or the run has no recorded gate), and either the
  current execution has tracking off or the latest recorded gate cannot be shown
  to come after the last stretch without captures;
- the range would start at the start of the run (the first gate, or the
  fallback for a paused run without gate labels) and the run started with
  tracking off.

A gate is shown to come after a stretch by the first pause that announces its
number (`review_gate_seq`). The pause of an `interaction: review` gate carries
none, so once a run had a stretch such a gate is read with `?gate=N` only.

An answer of this kind has no range: empty `groups`, `base_ref` and `head_ref`,
no `backend`, and `gate_seq` equal to the requested gate, else 0.
`…/review/diff` then answers 409 `no review range: <reason>`, and
`/api/runs/{id}/workspace-files/{path}` still serves a file that is in the
folder but answers 404 for a deleted one.

Otherwise the range is served: two recorded snapshots are a before/after of the
folder whatever happened between them, and a recorded gate requested with
`?gate=N` stays readable. What a process reads does not depend on its own
`ITERION_WORKSPACE_TRACK`. A `worktree: auto` run uses git refs and is not
affected.

## What it cannot show

| | |
|---|---|
| Paths excluded by `.iterionignore` / `.gitignore` (in-place) | the tracker never captured them |
| Gitignored files on a **worktree** run | `git add -A` honours ignore rules |
| Binary / oversized files | flagged, not rendered (5 MiB blob cap on the per-file diff) |
| Cloud runs without a surviving store | the runner's clone is recycled and the snapshots die with the pod |
| A node resumed after failure | its boundary is re-written against the post-failure tree, so the group shows the last attempt |

**Grouping is per-node; the rendered diff is not.** When two nodes touched the
same file, the later boundary wins the file's *group membership* — that is the
"latest boundary wins" rule. But clicking the file always renders the whole
gate range for that path (`gate/N-1..gate/N`), including every later node's
edit to it: the diff endpoint resolves the gate range, and there is no per-node
ref pair in the diff path. So a file listed under `implement` shows what the
gate as a whole did to it, not `implement`'s slice of it. A per-node diff would
need the boundary pair threaded through `/review/diff` — worth doing, not done.

The gate still merges the whole branch (worktree path).
