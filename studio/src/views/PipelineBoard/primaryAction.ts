import {
  canCloseCard,
  canDeleteTicket,
  canMarkReady,
  canPauseRun,
  canResetTicket,
  canResumeRun,
  canRetryFromZero,
  canStopRun,
  canUnmarkReady,
  isTicketEditable,
} from "./cardCapabilities";
import { cardBlocked, type ActionRulesCard } from "./cardPredicates";

export type PrimaryKind =
  | "mark_ready"
  | "unmark_ready"
  | "view_deps"
  | "answer_review"
  | "resume"
  | "open_run"
  | "details"
  | "retry";

export interface PrimaryAction {
  kind: PrimaryKind;
  label: string;
  danger?: boolean;
}

export type MenuItemKind =
  | PrimaryKind
  | "edit"
  | "delete"
  | "pause"
  | "stop"
  | "reset"
  // retry_fresh is Retry with the last-run pointer dropped first, so the
  // relaunch cannot be turned into a resume by whoever claims the ticket.
  | "retry_fresh"
  | "close"
  | "full_page"
  | "edit_bot"
  | "details";

export interface MenuItem {
  kind: MenuItemKind;
  label: string;
  danger?: boolean;
}

export function resolvePrimaryAction(card: ActionRulesCard): PrimaryAction {
  if (card.column_id === "opened") {
    if (cardBlocked(card)) {
      return { kind: "view_deps", label: "View deps" };
    }
    if (canUnmarkReady(card)) {
      return { kind: "unmark_ready", label: "Unmark ready" };
    }
    if (canMarkReady(card)) {
      return { kind: "mark_ready", label: "Mark ready" };
    }
    return { kind: "details", label: "Details" };
  }

  if (card.column_id === "in_progress") {
    if ((card.pending_reviews?.length ?? 0) > 0) {
      return { kind: "answer_review", label: "Answer" };
    }
    if (canResumeRun(card)) {
      return { kind: "resume", label: "Resume" };
    }
    if (card.run_id) {
      return { kind: "open_run", label: "Open run" };
    }
    return { kind: "details", label: "Details" };
  }

  if (card.column_id === "needs_attention") {
    // Retry is the primary, NOT Resume — even for a resumable run. Resume
    // re-enters a run without passing through the concurrency gate (the
    // launch queue only admits fresh root launches), so making it the
    // one-click action would routinely push true concurrency past the cap.
    // Retry goes through the gate and consumes this card's own reservation.
    if (canMarkReady(card)) {
      return { kind: "retry", label: "Retry" };
    }
    if (card.run_id) {
      return { kind: "open_run", label: "Open run" };
    }
    return { kind: "details", label: "Details" };
  }

  if (card.failed && canMarkReady(card)) {
    return { kind: "retry", label: "Retry" };
  }
  return { kind: "details", label: "Details" };
}

/** Secondary actions for the ⋯ menu (excludes the primary kind). */
export function resolveMenuItems(
  card: ActionRulesCard,
  primary: PrimaryKind,
): MenuItem[] {
  const items: MenuItem[] = [];
  const add = (item: MenuItem) => {
    if (item.kind === primary) return;
    if (items.some((i) => i.kind === item.kind)) return;
    items.push(item);
  };

  if (card.column_id === "opened") {
    if (canMarkReady(card) && cardBlocked(card)) {
      add({ kind: "mark_ready", label: "Mark ready (park if deps open)" });
    }
    if (canUnmarkReady(card)) {
      add({ kind: "unmark_ready", label: "Unmark ready" });
    }
    if (isTicketEditable(card)) {
      add({ kind: "edit", label: "Edit" });
    }
    if (canDeleteTicket(card)) {
      add({ kind: "delete", label: "Delete", danger: true });
    }
    // "Edit bot" opens the BOT's main.bot in the editor — distinct from
    // "Edit", which edits this TICKET. Only offered when the card names a
    // bot; whether that bot is an editable bundle is resolved at render
    // time against the catalog (a loose .bot has no rel_path).
    if (card.bot_id) {
      add({ kind: "edit_bot", label: "Edit bot" });
    }
  }

  if (card.column_id === "in_progress") {
    if (canPauseRun(card)) add({ kind: "pause", label: "Pause" });
    if (canResumeRun(card)) add({ kind: "resume", label: "Resume" });
    if (canResetTicket(card)) add({ kind: "reset", label: "Reset", danger: true });
    if (canStopRun(card)) add({ kind: "stop", label: "Stop", danger: true });
    if (card.run_id) add({ kind: "open_run", label: "Open run console" });
  }

  if (card.column_id === "needs_attention") {
    if (canMarkReady(card)) add({ kind: "retry", label: "Retry" });
    // The two DELIBERATE exits sit side by side and say exactly what they
    // do: from zero (the pointer is discarded first, so nothing can resume
    // it) or from the checkpoint. Plain Retry above leaves the choice to
    // whoever claims the ticket.
    if (canRetryFromZero(card)) {
      add({ kind: "retry_fresh", label: "Retry from zero", danger: true });
    }
    // Resume picks the run back up at its checkpoint instead of re-running
    // from zero — only meaningful when the engine actually saved one.
    if (card.status === "failed_resumable" && card.run_id) {
      add({ kind: "resume", label: "Resume from checkpoint" });
    }
    if (canResetTicket(card)) add({ kind: "reset", label: "Reset", danger: true });
    if (isTicketEditable(card)) add({ kind: "edit", label: "Edit" });
    if (card.bot_id) add({ kind: "edit_bot", label: "Edit bot" });
    if (card.run_id) add({ kind: "open_run", label: "Open run console" });
  }

  if (card.column_id === "closed") {
    if (card.failed && canMarkReady(card)) {
      add({ kind: "retry", label: "Retry" });
    }
    if (canRetryFromZero(card)) {
      add({ kind: "retry_fresh", label: "Retry from zero", danger: true });
    }
    if (isTicketEditable(card)) add({ kind: "edit", label: "Edit" });
    if (card.run_id) add({ kind: "open_run", label: "Open run console" });
  }

  // Close is offered on every non-terminal lane. It is the only way to end a
  // TICKET-backed pipeline for good — Stop is run-only, and Reset restages
  // the ticket so the admission loop relaunches it immediately. In the
  // needs-attention lane it is also what releases the card's reserved slot.
  if (canCloseCard(card)) {
    add({ kind: "close", label: "Close", danger: true });
  }

  add({ kind: "details", label: "Details" });
  add({ kind: "full_page", label: "Open full page" });

  return items;
}

export type PanelActionKind =
  | "pause"
  | "resume"
  | "retry"
  | "retry_fresh"
  | "reset"
  | "close";

export interface PanelAction {
  kind: PanelActionKind;
  label: string;
  danger?: boolean;
}

// The seven run actions of the task panel, in the order it shows them. Listed
// by label: "Resume from checkpoint" is a "resume" with a place of its own.
const PANEL_ACTIONS: readonly string[] = [
  "Pause",
  "Resume",
  "Retry",
  "Retry from zero",
  "Resume from checkpoint",
  "Reset",
  "Close",
];

/**
 * The task panel's set: the card's primary button and ⋯ menu, narrowed to the
 * run actions. It holds no rule of its own about lanes or statuses. A task
 * with no bot cannot be restaged from zero, so it gets neither "Reset" nor
 * "Retry from zero"; `hasBot` is the task's, not the card's `bot_id`.
 */
export function resolvePanelActions(
  card: ActionRulesCard,
  hasBot: boolean,
): PanelAction[] {
  const primary = resolvePrimaryAction(card);
  return [primary, ...resolveMenuItems(card, primary.kind)]
    .filter((a): a is PanelAction => PANEL_ACTIONS.includes(a.label))
    .filter((a) => hasBot || (a.kind !== "reset" && a.kind !== "retry_fresh"))
    .sort(
      (a, b) => PANEL_ACTIONS.indexOf(a.label) - PANEL_ACTIONS.indexOf(b.label),
    );
}

export function isCardSelectable(card: ActionRulesCard): boolean {
  return card.column_id === "opened" && !!card.issue_id && card.kind === "task";
}
