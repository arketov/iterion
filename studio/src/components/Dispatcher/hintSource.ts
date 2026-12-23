// The source of column-name suggestions of the dispatcher settings form, in one
// place: what the name editors offer and what a row is compared with. Pure
// logic, no React; the rules follow spec/column-source.md ("Источник подсказок",
// "Матрица источников по tracker.kind").

import type { NativeBoard } from "@/api/native";
import type { TrackerConfig } from "@/api/dispatcher";

/**
 * What the name editors read. `names` is the ordered list of column names
 * without repeats; `eligible` the names the dispatcher takes cards from (native
 * only); `loaded` is true only for a native board that has been received.
 */
export interface HintSource {
  names: readonly string[];
  eligible: ReadonlySet<string>;
  loaded: boolean;
}

/** No suggestions, nothing to compare with: the manual-entry-only source. */
export const EMPTY_HINTS: HintSource = {
  names: [],
  eligible: new Set<string>(),
  loaded: false,
};

/** The two things the form keeps of a board answer: a column name and whether it is eligible. */
export interface BoardColumns {
  names: readonly string[];
  eligible: ReadonlySet<string>;
}

/**
 * What the form keeps of a board answer, or null when the answer has no column
 * list (a refusal as far as the form is concerned). Everything else in the
 * answer (labels, colours, terminal flag, fields, views) is not read.
 */
export function boardColumns(board: NativeBoard | null | undefined): BoardColumns | null {
  if (!board || !Array.isArray(board.states)) return null;
  const names: string[] = [];
  const eligible = new Set<string>();
  for (const s of board.states) {
    if (typeof s?.name !== "string") continue;
    names.push(s.name);
    if (s.eligible === true) eligible.add(s.name);
  }
  return { names: uniqueNames(names), eligible };
}

/**
 * Names as they are: no case change, no trimming; a name empty after trimming
 * is skipped, a repeat is dropped (the first one stays), the order is kept.
 */
export function uniqueNames(raw: readonly string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const n of raw) {
    if (n.trim() === "" || seen.has(n)) continue;
    seen.add(n);
    out.push(n);
  }
  return out;
}

/** The keys of `state_mapping` of the block of the current tracker kind only. */
function stateMappingKeys(tracker: TrackerConfig, kind: "github" | "forgejo" | "gitlab"): string[] {
  const mapping: unknown = tracker[kind]?.state_mapping;
  if (typeof mapping !== "object" || mapping === null || Array.isArray(mapping)) return [];
  return Object.keys(mapping);
}

/**
 * The source for the current form state. `board` is the accepted board answer
 * of the live episode (null: none yet, refused, or the episode is over). Only
 * the block of the current `tracker.kind` is read; an empty or unknown kind
 * gives an empty source. The comparison with the kind is exact.
 */
export function buildHintSource(
  tracker: TrackerConfig | undefined,
  board: BoardColumns | null,
): HintSource {
  if (!tracker) return EMPTY_HINTS;
  switch (tracker.kind) {
    case "native":
      return board ? { names: board.names, eligible: board.eligible, loaded: true } : EMPTY_HINTS;
    case "github":
    case "forgejo":
    case "gitlab": {
      const names = uniqueNames(stateMappingKeys(tracker, tracker.kind));
      return names.length > 0 ? { names, eligible: EMPTY_HINTS.eligible, loaded: false } : EMPTY_HINTS;
    }
    default:
      return EMPTY_HINTS;
  }
}

/**
 * Whether a row named `name` gets the "not on the board" / "not in state_mapping"
 * label: the trimmed name is not empty, the source has names, and the trimmed
 * name matches none of them exactly.
 */
export function isOffList(name: string, hints: HintSource, nameSet: ReadonlySet<string>): boolean {
  const trimmed = name.trim();
  return trimmed !== "" && hints.names.length > 0 && !nameSet.has(trimmed);
}

/** The text of the label: the board for native, state_mapping for the other trackers. */
export function offListText(hints: HintSource): string {
  return hints.loaded ? "not on the board" : "not in state_mapping";
}
