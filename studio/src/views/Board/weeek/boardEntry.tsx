// The small entry points of the WEEEK sync on the existing board screens
// (spec/screens.md, "Точки входа и связь с доской", "Карточка нативной доски"):
// the status chip in the board header, the "move refused" badge on a card in a
// column and the "WEEEK" section of the card window. All of them read ONE
// shared reading of the binding state (the same store the sync page polls), so
// they never disagree and never multiply requests.
//
// Rules of the places:
//   - The chip reads the state document once when the board opens and on the
//     board's "Refresh"; it never polls. Any failure — no support on the
//     server, no right, no network, an old reading — keeps it silently hidden:
//     the chip must never hinder the board and never shows an error.
//   - A card's badge and the section's refusal show only for an ACTIVE link
//     (the link's board equals the binding's board) that carries a `conflict`:
//     a link of a previous board may keep its block forever, and a badge on it
//     would be a false alarm.
//   - The section only reads: the link and the refusal are never edited here.

import { createContext, useContext } from "react";
import { Link } from "wouter";
import { AlertTriangle, PowerOff, RefreshCw } from "lucide-react";

import type { BoardLink } from "@/api/native";
import type { WeeekStateDocument } from "@/api/weeek";
import { Badge } from "@/components/ui/Badge";
import { InlineBanner } from "@/components/ui/InlineBanner";

import type { StatusSnapshot } from "./statusStore";
import { t } from "./texts";
import { absoluteWhen, relativeWhen } from "./weeekTime";

/** The path of the sync page. */
export const WEEEK_PAGE_PATH = "/board/weeek";

/** The `kind` of a card link written by the WEEEK integration. */
export const WEEEK_LINK_KIND = "weeek";

// --- the shared reading, as the board places need it --------------------------

/** What the card places know of the binding. */
export interface WeeekReading {
  /** The shared reading succeeded and there is a binding. */
  known: boolean;
  /** The board the binding syncs; null while unknown. */
  boundBoardId: number | null;
  /** The bound board's name, when the document carries it. */
  boundBoardName: string | null;
}

export const UNKNOWN_READING: WeeekReading = {
  known: false,
  boundBoardId: null,
  boundBoardName: null,
};

export const WeeekReadingContext = createContext<WeeekReading>(UNKNOWN_READING);

export function useWeeekReading(): WeeekReading {
  return useContext(WeeekReadingContext);
}

/**
 * The document of a successful reading of this key, or null. A snapshot of
 * another key, one that has not been read yet, a failed first read and an old
 * document kept after a failed re-read (`stale`) are all "the reading did not
 * succeed".
 */
export function goodDocument(snap: StatusSnapshot, key: string | null): WeeekStateDocument | null {
  if (key === null || snap.key !== key) return null;
  if (snap.phase !== "ready" || snap.stale) return null;
  return snap.doc;
}

/** The reading the card places use. */
export function readingOf(snap: StatusSnapshot, key: string | null): WeeekReading {
  const binding = goodDocument(snap, key)?.binding;
  if (!binding) return UNKNOWN_READING;
  return {
    known: true,
    boundBoardId: binding.board_id,
    boundBoardName: binding.board_name ? binding.board_name : null,
  };
}

// --- the chip ----------------------------------------------------------------

export type ChipTone = "neutral" | "warning";
export interface ChipView {
  tone: ChipTone;
  textKey: "board.chip.on" | "board.chip.off" | "board.chip.attention";
}

/** The chip for a state document; null hides it (no binding). */
export function chipFor(doc: WeeekStateDocument | null): ChipView | null {
  const binding = doc?.binding;
  if (!doc || !binding) return null;
  if (binding.health === "disabled") return { tone: "neutral", textKey: "board.chip.off" };
  const calm =
    (binding.health === "ok" || binding.health === "waiting") &&
    !binding.degraded &&
    !(typeof binding.cards_with_conflict === "number" && binding.cards_with_conflict > 0) &&
    doc.token_set !== false;
  return calm
    ? { tone: "neutral", textKey: "board.chip.on" }
    : { tone: "warning", textKey: "board.chip.attention" };
}

const CHIP_ICON = {
  "board.chip.on": RefreshCw,
  "board.chip.off": PowerOff,
  "board.chip.attention": AlertTriangle,
} as const;

/** The status chip of the board header; renders nothing when the reading did not succeed. */
export function WeeekStatusChip({
  snap,
  keyOfBinding,
}: {
  snap: StatusSnapshot;
  keyOfBinding: string | null;
}) {
  const view = chipFor(goodDocument(snap, keyOfBinding));
  if (!view) return null;
  const Icon = CHIP_ICON[view.textKey];
  return (
    <Link
      href={WEEEK_PAGE_PATH}
      data-testid="weeek-chip"
      data-tone={view.tone}
      className="inline-flex rounded-full focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
    >
      <Badge
        variant={view.tone}
        size="md"
        leadingIcon={<Icon className="h-3 w-3 shrink-0" aria-hidden="true" />}
      >
        {t(view.textKey)}
      </Badge>
    </Link>
  );
}

// --- the link of a card ---------------------------------------------------------

/** The link is a WEEEK link (only those get a section). */
export function isWeeekLink(link: BoardLink | undefined | null): link is BoardLink {
  return !!link && link.kind === WEEEK_LINK_KIND;
}

/** The link is to a task of the bound board: it is syncing. */
export function isActiveLink(link: BoardLink, reading: WeeekReading): boolean {
  return reading.known && reading.boundBoardId !== null && link.board_id === reading.boundBoardId;
}

/** An active link that carries a refused move: the badge and the banner show. */
export function hasRefusedMove(link: BoardLink | undefined | null, reading: WeeekReading): boolean {
  return isWeeekLink(link) && !!link.conflict && isActiveLink(link, reading);
}

/** The text of the refusal's reason: by the table, an unknown text as is. */
export function refusalReasonText(reason: string): string {
  switch (reason) {
    case "terminal exit from done: reopen the card in iterion":
      return t("reason.fromDone");
    case "terminal exit refused: the task is completed in WEEEK":
      return t("reason.completed");
    case "terminal exit refused: the card also moved since the last pass":
      return t("reason.alsoMoved");
    case "terminal exit refused: the board refused the reopen":
      return t("reason.boardRefused");
    default:
      return reason;
  }
}

/** The badge of a card in a column; the caller shows it only when `hasRefusedMove`. */
export function RefusedMoveBadge({ cardId, onOpen }: { cardId: string; onOpen: () => void }) {
  const text = t("board.badge.refused");
  return (
    <button
      type="button"
      data-testid="weeek-refused-badge"
      aria-label={`${text} — ${cardId}`}
      title={text}
      className="rounded-full cursor-pointer focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      onClick={(e) => {
        e.stopPropagation();
        onOpen();
      }}
    >
      <Badge
        variant="warning"
        size="sm"
        leadingIcon={<AlertTriangle className="h-3 w-3 shrink-0" aria-hidden="true" />}
      >
        {text}
      </Badge>
    </button>
  );
}

// --- the section of the card window ---------------------------------------------

/**
 * The "WEEEK" section of the card window. No section for a card without a
 * link of kind `weeek`; a link with the binding unknown shows the link only; an
 * active link shows the link (and the refused move when it carries one); a link
 * of another board is inert.
 */
export function WeeekCardSection({ link }: { link: BoardLink | undefined | null }) {
  const reading = useWeeekReading();
  if (!isWeeekLink(link)) return null;

  const active = isActiveLink(link, reading);
  const inert = reading.known && !active;
  const board =
    active && reading.boundBoardName ? reading.boundBoardName : String(link.board_id);
  const refused = active && link.conflict ? link.conflict : null;

  return (
    <section className="space-y-2" data-testid="weeek-card-section" aria-labelledby="weeek-card-h">
      <h3 id="weeek-card-h" className="text-xs font-medium text-fg-muted">
        WEEEK
      </h3>
      {inert ? (
        <p className="text-sm text-fg-muted">{t("card.inert")}</p>
      ) : (
        <p className="text-sm text-fg-default">
          {t("card.link", { task: link.task_id, board })}
        </p>
      )}
      {refused && (
        <InlineBanner tone="warning" layout="inline" title={t("card.refused")}>
          {refused.reason ? <span className="block">{refusalReasonText(refused.reason)}</span> : null}
          {refused.at ? (
            <span className="block text-caption">
              {t("card.refused.at", {
                when: `${relativeWhen(refused.at)} (${absoluteWhen(refused.at)})`,
              })}
            </span>
          ) : null}
        </InlineBanner>
      )}
    </section>
  );
}

// --- the pointer of the integrations page ---------------------------------------

/**
 * The pointer line of the integrations page's "Project board" tab: the catalog
 * sentence with the page's name as the link to the sync page. A sentence that
 * does not contain the name (a translation) links as a whole.
 */
export function WeeekPointer() {
  const text = t("integrations.pointer");
  const label = t("page.title");
  const at = text.lastIndexOf(label);
  return (
    <InlineBanner tone="info" layout="inline">
      <span data-testid="weeek-pointer">
        {at >= 0 ? (
          <>
            {text.slice(0, at)}
            <Link href={WEEEK_PAGE_PATH} className="underline">
              {label}
            </Link>
            {text.slice(at + label.length)}
          </>
        ) : (
          <Link href={WEEEK_PAGE_PATH} className="underline">
            {text}
          </Link>
        )}
      </span>
    </InlineBanner>
  );
}
