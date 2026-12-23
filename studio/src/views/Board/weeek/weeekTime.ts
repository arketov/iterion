// Clock rules of the WEEEK screen (spec/screens.md, "Время, часы и порядок
// ответов"). Every time of the state document is the clock of the replica that
// wrote it; the browser shows it relative to ITS OWN clock and absolutely, in
// the browser's time zone. Skew must never produce nonsense:
//   - a time in the future reads "just now";
//   - a pause (retry_not_before) already in the past reads "now";
//   - a pass that finished before it started has an unknown duration.

import { formatDateTime, formatMs, formatRelative } from "@/lib/format";
import { t } from "./texts";

function parse(iso?: string | null): number | null {
  if (!iso) return null;
  const ms = Date.parse(iso);
  return Number.isNaN(ms) ? null : ms;
}

/** Relative time of a past event; skewed future times read "just now". */
export function relativeWhen(iso: string, nowMs: number = Date.now()): string {
  const ms = parse(iso);
  if (ms === null) return iso;
  if (ms > nowMs) return t("time.justNow");
  return formatRelative(iso);
}

/** Relative time of the next attempt; a pause already in the past reads "now". */
export function relativeUntil(iso: string, nowMs: number = Date.now()): string {
  const ms = parse(iso);
  if (ms === null) return iso;
  if (ms <= nowMs) return t("time.now");
  return formatRelative(iso);
}

/** Absolute time in the browser's time zone. */
export function absoluteWhen(iso: string): string {
  return formatDateTime(iso);
}

/** Pass duration in ms, or null when the stamps are unusable or reversed. */
export function passDurationMs(startedAt?: string, finishedAt?: string): number | null {
  const a = parse(startedAt);
  const b = parse(finishedAt);
  if (a === null || b === null || b < a) return null;
  return b - a;
}

/** The duration as text; "duration unknown" for a reversed or unparsable pass. */
export function passDurationText(startedAt?: string, finishedAt?: string): string {
  const ms = passDurationMs(startedAt, finishedAt);
  return ms === null ? t("status.durationUnknown") : formatMs(ms);
}
